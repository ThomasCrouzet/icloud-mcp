import Darwin
import Foundation
import Security
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore
@testable import RemindersDomain

/// The designated requirement of the test process. The tests connect from
/// the same process, so the real audit token check accepts them with it.
let selfRequirement: String = {
    var code: SecCode?
    var staticCode: SecStaticCode?
    var requirement: SecRequirement?
    var text: CFString?
    guard SecCodeCopySelf(SecCSFlags(), &code) == errSecSuccess, let code,
          SecCodeCopyStaticCode(code, SecCSFlags(), &staticCode) == errSecSuccess, let staticCode,
          SecCodeCopyDesignatedRequirement(staticCode, SecCSFlags(), &requirement) == errSecSuccess, let requirement,
          SecRequirementCopyString(requirement, SecCSFlags(), &text) == errSecSuccess, let text else {
        fatalError("cannot read the designated requirement of the test process")
    }
    return text as String
}()

/// A verifier that refuses every client and counts the checks.
final class RejectingVerifier: ClientVerifying, @unchecked Sendable {
    private let lock = NSLock()
    private var count = 0

    var checks: Int {
        lock.lock()
        defer { lock.unlock() }
        return count
    }

    func verify(_ fd: Int32) -> Bool {
        lock.lock()
        count += 1
        lock.unlock()
        return false
    }
}

let testToken = String(repeating: "ab", count: 32)
let otherToken = String(repeating: "cd", count: 32)
let seededDate = Date(timeIntervalSince1970: 1_796_000_000.456)
let seededToken = DateText.formatTimestamp(seededDate)

/// In-memory store with the write rules of the EventKit store.
final class FakeStore: ReminderStore, @unchecked Sendable {
    private let lock = NSLock()
    private var status: AuthorizationStatus
    private var listRecords: [ListRecord]
    private var items: [String: ReminderRecord] = [:]
    private var nextID = 1
    var clock = Date(timeIntervalSince1970: 1_796_000_000.123)
    var workDelay: TimeInterval = 0
    /// Wait before the authorization status returns, so a request can time
    /// out before it reaches the write queue.
    var accessDelay: TimeInterval = 0
    /// Wait before a create starts.
    var createDelay: TimeInterval = 0
    /// Wait between the precondition check and the save of an update.
    var saveDelay: TimeInterval = 0
    /// A write by another process, applied once between the check and the
    /// save of the next update.
    var externalWrite: ((inout ReminderRecord) -> Void)?
    /// How the store fills an empty start from due, as EventKit does.
    var derivation: StartDerivation = .none
    private(set) var writes = 0

    enum StartDerivation {
        case none
        /// Setting due fills an empty start.
        case dueSetter
        /// A save that changed due fills an empty start.
        case save
    }

    init(status: AuthorizationStatus = .fullAccess, lists: [ListRecord] = FakeStore.defaultLists) {
        self.status = status
        self.listRecords = lists
    }

    static let defaultLists = [
        ListRecord(id: "L1", title: "Home", sourceTitle: "iCloud", sourceType: .caldav, allowsModify: true, isDefault: true),
        ListRecord(id: "L2", title: "Shared", sourceTitle: "iCloud", sourceType: .caldav, allowsModify: false, isDefault: false),
    ]

    func seed(_ record: ReminderRecord) {
        lock.lock()
        items[record.id] = record
        lock.unlock()
    }

    func item(_ id: String) -> ReminderRecord? {
        lock.lock()
        defer { lock.unlock() }
        return items[id]
    }

    func authorizationStatus() -> AuthorizationStatus {
        if accessDelay > 0 { Thread.sleep(forTimeInterval: accessDelay) }
        lock.lock()
        defer { lock.unlock() }
        return status
    }

    func requestAccess(timeout: TimeInterval) -> AuthorizationStatus {
        lock.lock()
        if status == .notDetermined { status = .fullAccess }
        lock.unlock()
        return authorizationStatus()
    }

    func lists() throws -> [ListRecord] {
        if workDelay > 0 { Thread.sleep(forTimeInterval: workDelay) }
        lock.lock()
        defer { lock.unlock() }
        return listRecords
    }

    func reminders(listIDs: [String]?, completed: Bool?) throws -> [ReminderRecord] {
        lock.lock()
        defer { lock.unlock() }
        return Array(items.values)
    }

    func reminder(id: String) throws -> ReminderRecord? {
        item(id)
    }

    private func list(_ id: String) -> ListRecord? {
        listRecords.first { $0.id == id }
    }

    private func tick() -> Date {
        clock = clock.addingTimeInterval(1.5)
        return clock
    }

    func create(_ draft: ReminderDraft) throws -> ReminderRecord {
        if createDelay > 0 { Thread.sleep(forTimeInterval: createDelay) }
        lock.lock()
        defer { lock.unlock() }
        guard let list = list(draft.listID) else { throw StoreError.listNotFound }
        guard list.allowsModify else { throw StoreError.readOnlyList(list.title) }
        let id = "R\(nextID)"
        nextID += 1
        let now = tick()
        var record = ReminderRecord(
            id: id, externalID: "X\(id)", listID: list.id, listTitle: list.title,
            title: draft.title, notes: draft.notes ?? "", url: draft.url ?? "",
            priority: draft.priority, completed: draft.completed,
            completionDate: draft.completed ? now : nil,
            created: now, lastModified: now
        )
        // Same order as the EventKit store: due, then start.
        setDue(&record, draft.due)
        record.start = draft.start
        record.alarms = draft.alarms
        record.recurrence = draft.recurrence
        record.location = draft.location ?? ""
        if let completionDate = draft.completionDate {
            record.completionDate = completionDate
            record.completed = true
        }
        deriveOnSave(&record, dueChanged: draft.due != nil)
        items[id] = record
        writes += 1
        return record
    }

    private func writable(_ id: String) throws -> ReminderRecord {
        guard let current = items[id] else { throw StoreError.notFound }
        guard let list = list(current.listID), list.allowsModify else {
            throw StoreError.readOnlyList(current.listTitle)
        }
        return current
    }

    private func setDue(_ record: inout ReminderRecord, _ due: ReminderDate?) {
        record.due = due
        if derivation == .dueSetter, record.start == nil, let due { record.start = due }
    }

    private func deriveOnSave(_ record: inout ReminderRecord, dueChanged: Bool) {
        if derivation == .save, dueChanged, record.start == nil { record.start = record.due }
    }

    /// Models EventKit: read a snapshot, run the closure without a lock,
    /// then save. A text field that changed since the snapshot is merged
    /// with the new value, as remindd does for concurrent saves.
    func update(id: String, prepare: (ReminderRecord) throws -> ReminderChanges) throws -> ReminderRecord {
        lock.lock()
        let snapshot: ReminderRecord
        do {
            snapshot = try writable(id)
        } catch {
            lock.unlock()
            throw error
        }
        lock.unlock()

        let changes = try prepare(snapshot)
        if let external = externalWrite {
            externalWrite = nil
            lock.lock()
            if var other = items[id] {
                external(&other)
                other.lastModified = tick()
                items[id] = other
            }
            lock.unlock()
        }
        if saveDelay > 0 { Thread.sleep(forTimeInterval: saveDelay) }

        lock.lock()
        defer { lock.unlock() }
        guard var record = items[id] else { throw StoreError.notFound }
        if let title = changes.title {
            record.title = record.title == snapshot.title ? title : title + record.title
        }
        switch changes.notes {
        case .absent: break
        case .clear: record.notes = ""
        case .set(let value): record.notes = record.notes == snapshot.notes ? value : value + record.notes
        }
        switch changes.url {
        case .absent: break
        case .clear: record.url = ""
        case .set(let value): record.url = value
        }
        switch changes.priority {
        case .absent: break
        case .clear: record.priority = 0
        case .set(let value): record.priority = value
        }
        switch changes.due {
        case .absent: break
        case .clear: setDue(&record, nil)
        case .set(let value): setDue(&record, value)
        }
        switch changes.start {
        case .absent: break
        case .clear: record.start = nil
        case .set(let value): record.start = value
        }
        switch changes.location {
        case .absent: break
        case .clear: record.location = ""
        case .set(let value): record.location = value
        }
        switch changes.alarms {
        case .absent: break
        case .clear: record.alarms = []
        case .set(let value): record.alarms = value
        }
        switch changes.recurrence {
        case .absent: break
        case .clear: record.recurrence = nil
        case .set(let value): record.recurrence = value
        }
        switch changes.completed {
        case .absent: break
        case .clear: break
        case .set(let value):
            record.completed = value
            if !value { record.completionDate = nil }
        }
        // The completion date goes last, as in the EventKit store.
        switch changes.completionDate {
        case .absent: break
        case .clear:
            record.completionDate = nil
            record.completed = false
        case .set(let value):
            record.completionDate = value
            record.completed = true
        }
        deriveOnSave(&record, dueChanged: !changes.due.isAbsent)
        record.lastModified = tick()
        items[id] = record
        writes += 1
        return record
    }

    func delete(id: String, check: (ReminderRecord) throws -> Void) throws {
        lock.lock()
        defer { lock.unlock() }
        let record = try writable(id)
        try check(record)
        items[id] = nil
        writes += 1
    }

    // MARK: - Lists

    /// When set, the store keeps the old color of a list, as iCloud does
    /// with a calDAV list.
    var ignoreColorChanges = false
    private var nextListID = 3

    func createList(_ draft: ListDraft) throws -> ListRecord {
        lock.lock()
        defer { lock.unlock() }
        guard !listRecords.contains(where: { $0.title == draft.title }) else {
            throw StoreError.listExists
        }
        let record = ListRecord(
            id: "L\(nextListID)",
            title: draft.title,
            sourceTitle: "iCloud",
            sourceType: .caldav,
            allowsModify: true,
            isDefault: false,
            color: draft.color
        )
        nextListID += 1
        listRecords.append(record)
        writes += 1
        return record
    }

    func updateList(id: String, prepare: (ListRecord) throws -> ListChanges) throws -> ListRecord {
        lock.lock()
        defer { lock.unlock() }
        guard var record = listRecords.first(where: { $0.id == id }) else {
            throw StoreError.listNotFound
        }
        guard record.allowsModify else {
            throw StoreError.readOnlyList(record.title)
        }
        let changes = try prepare(record)
        if let title = changes.title {
            guard !listRecords.contains(where: { $0.id != id && $0.title == title }) else {
                throw StoreError.listExists
            }
            record.title = title
        }
        if let color = changes.color, !ignoreColorChanges {
            record.color = color
        }
        listRecords = listRecords.map { $0.id == id ? record : $0 }
        writes += 1
        return record
    }

    func deleteList(id: String, check: (ListRecord, Int) throws -> Void) throws -> Int {
        lock.lock()
        defer { lock.unlock() }
        guard let record = listRecords.first(where: { $0.id == id }) else {
            throw StoreError.listNotFound
        }
        guard record.allowsModify else {
            throw StoreError.readOnlyList(record.title)
        }
        let count = items.values.filter { $0.listID == id }.count
        try check(record, count)
        listRecords.removeAll { $0.id == id }
        items = items.filter { $0.value.listID != id }
        writes += 1
        return count
    }
}

func makeRouter(_ store: FakeStore, allowRequestAccess: Bool = false, zone: String = "Europe/Paris") -> RequestRouter {
    RequestRouter(
        store: store,
        context: RouterContext(
            helperVersion: "test",
            macOSVersion: "14.0.0",
            allowRequestAccess: allowRequestAccess,
            defaultTimeZone: zone
        )
    )
}

/// The domain modules of a test helper. Every domain is enabled by default.
func makeRegistry(
    _ store: FakeStore,
    allowRequestAccess: Bool = false,
    zone: String = "Europe/Paris",
    enabled: Set<String> = [RemindersDomain.domainName]
) -> DomainRegistry {
    DomainRegistry(
        handlers: [
            RemindersDomain(
                store: store,
                context: RouterContext(
                    helperVersion: "test",
                    macOSVersion: "14.0.0",
                    allowRequestAccess: allowRequestAccess,
                    defaultTimeZone: zone
                )
            ),
        ],
        enabled: enabled
    )
}

func object(_ pairs: [(String, JSONValue)]) -> JSONObject {
    JSONObject(pairs)
}

/// The domain modules of a test helper with a Drive store, so the socket tests
/// drive the real Drive router.
func makeDriveRegistry(
    _ store: any DriveStore,
    restoreBudget: TimeInterval = Limits.restoreWorkBudgetSeconds
) -> DomainRegistry {
    DomainRegistry(
        handlers: [
            RemindersDomain(
                store: FakeStore(),
                context: RouterContext(
                    helperVersion: "test",
                    macOSVersion: "14.0.0",
                    allowRequestAccess: false,
                    defaultTimeZone: "Europe/Paris"
                )
            ),
            DriveDomain(
                store: store,
                context: DomainContext(
                    helperVersion: "test",
                    macOSVersion: "14.0.0",
                    allowRequestAccess: false
                ),
                restoreBudget: restoreBudget
            ),
        ],
        enabled: [RemindersDomain.domainName, DriveDomain.domainName]
    )
}

/// Encodes one string as a JSON string for a request argument.
func quotedArgument(_ text: String) -> String {
    JSONWriter.quote(text)
}

func reminder(
    _ id: String,
    title: String,
    due: ReminderDate? = nil,
    list: String = "L1",
    notes: String = "",
    completed: Bool = false,
    lastModified: Date? = seededDate
) -> ReminderRecord {
    ReminderRecord(
        id: id, externalID: "X\(id)", listID: list, listTitle: list == "L1" ? "Home" : "Shared",
        title: title, notes: notes, url: "", priority: 0, completed: completed,
        due: due, lastModified: lastModified
    )
}

/// Runs a request through the router and returns the error, or fails.
func routerError(
    _ router: RequestRouter,
    _ op: RequestOp,
    _ args: JSONObject,
    file: StaticString = #filePath,
    line: UInt = #line
) -> HelperError? {
    do {
        _ = try router.handle(Request(token: testToken, op: op, args: args))
        XCTFail("expected an error", file: file, line: line)
        return nil
    } catch let error as HelperError {
        return error
    } catch {
        XCTFail("unexpected error \(error)", file: file, line: line)
        return nil
    }
}

func field(_ value: JSONValue, _ path: String...) -> JSONValue? {
    var current: JSONValue? = value
    for key in path {
        current = current?.objectValue?[key]
    }
    return current
}

/// A short private directory for sockets. sun_path holds 104 bytes, and the
/// tests must not write outside the package, so the directory lives under
/// the package `.build` folder when that path is short enough.
func makeSocketDirectory(file: StaticString = #filePath) throws -> String {
    let packageRoot = URL(fileURLWithPath: "\(file)")
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()
    var base = packageRoot.appendingPathComponent(".build/t").path
    if base.utf8.count + "/s.XXXXXX/helper.sock".utf8.count >= SocketAddress.maxPathBytes {
        base = NSTemporaryDirectory()
    }
    try FileManager.default.createDirectory(atPath: base, withIntermediateDirectories: true)
    var template = Array("\(base)/s.XXXXXX".utf8CString)
    guard let created = mkdtemp(&template) else {
        throw NSError(domain: "test", code: Int(errno))
    }
    let path = String(cString: created)
    chmod(path, 0o700)
    return path
}

/// Minimal client: connect, send bytes, read until EOF.
func exchange(_ path: String, _ payload: Data, timeout: TimeInterval = 5) throws -> Data {
    let fd = socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else { throw NSError(domain: "test", code: Int(errno)) }
    defer { close(fd) }
    var one: Int32 = 1
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
    var time = timeval(tv_sec: Int(timeout), tv_usec: 0)
    setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &time, socklen_t(MemoryLayout<timeval>.size))
    var address = try SocketAddress.make(path)
    let connected = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { raw in
            connect(fd, raw, socklen_t(MemoryLayout<sockaddr_un>.size))
        }
    }
    guard connected == 0 else { throw NSError(domain: "test.connect", code: Int(errno)) }
    payload.withUnsafeBytes { raw in
        var offset = 0
        while offset < raw.count {
            let count = write(fd, raw.baseAddress! + offset, raw.count - offset)
            if count <= 0 { break }
            offset += count
        }
    }
    var result = Data()
    var buffer = [UInt8](repeating: 0, count: 64 * 1024)
    while true {
        let count = buffer.withUnsafeMutableBytes { raw in read(fd, raw.baseAddress, raw.count) }
        if count <= 0 { break }
        result.append(contentsOf: buffer[0..<count])
    }
    return result
}

func requestLine(
    token: String = testToken,
    domain: String = RemindersDomain.domainName,
    op: String,
    args: String = "{}"
) -> Data {
    Data("{\"v\":3,\"domain\":\"\(domain)\",\"token\":\"\(token)\",\"op\":\"\(op)\",\"args\":\(args)}\n".utf8)
}

func parseResponse(_ data: Data, file: StaticString = #filePath, line: UInt = #line) -> JSONValue? {
    guard data.last == 10 else {
        XCTFail("response does not end with a newline", file: file, line: line)
        return nil
    }
    return try? JSONParser.parse(data.dropLast())
}
