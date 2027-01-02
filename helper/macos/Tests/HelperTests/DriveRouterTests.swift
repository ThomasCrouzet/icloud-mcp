import Foundation
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore

/// Fake Drive store: records the calls and returns canned values.
final class FakeDriveStore: DriveStore, @unchecked Sendable {
    var rootAvailable = true
    var listing: [DriveItem] = []
    var items: [String: DriveItem] = [:]
    var text: [String: DriveText] = [:]
    /// Folders that hold entries, so a delete needs `recursive`.
    var nonEmptyFolders: Set<String> = []
    var failure: DriveStoreError?
    /// An error of another type, as a file system call can throw.
    var otherFailure: (any Error)?
    private(set) var calls: [String] = []
    private let lock = NSLock()

    var accessRequests = 0
    var grantOnRequest = false

    func isRootAvailable() -> Bool { rootAvailable }

    func requestRootAccess() -> Bool {
        accessRequests += 1
        if grantOnRequest { rootAvailable = true }
        return rootAvailable
    }

    func items(at path: DrivePath, limit: Int, after: String?) throws -> [DriveItem] {
        note("items")
        if let failure { throw failure }
        if let otherFailure { throw otherFailure }
        return Array(listing.prefix(limit))
    }

    private(set) var searches: [DriveSearchQuery] = []
    var searchPage = DriveSearchPage(items: [], nextAfter: nil, skipped: 0)

    func search(_ query: DriveSearchQuery) throws -> DriveSearchPage {
        note("search")
        if let failure { throw failure }
        searches.append(query)
        return searchPage
    }

    func item(at path: DrivePath) throws -> DriveItem {
        note("item")
        if let failure { throw failure }
        guard let item = items[path.absolute] else { throw DriveStoreError.notFound }
        return item
    }

    func text(at path: DrivePath, maxBytes: Int) throws -> DriveText {
        note("text")
        if let failure { throw failure }
        guard let text = text[path.absolute] else { throw DriveStoreError.notFound }
        return text
    }

    func createFolder(at path: DrivePath) throws -> DriveItem {
        note("createFolder")
        if let failure { throw failure }
        return try item(at: path)
    }

    func writeFile(at path: DrivePath, content: String, ifModified: String?) throws -> DriveItem {
        note("writeFile")
        if let failure { throw failure }
        return DriveItem(
            path: path.absolute, name: path.name, kind: .file,
            size: content.utf8.count, modified: DriveModified(seconds: 1_800_000_000, nanoseconds: 0),
            downloadState: .current
        )
    }

    func move(from source: DrivePath, to destination: DrivePath) throws -> DriveItem {
        note("move")
        if let failure { throw failure }
        return DriveItem(
            path: destination.absolute, name: destination.name, kind: .file,
            size: 1, modified: nil, downloadState: .notUbiquitous
        )
    }

    func remove(at path: DrivePath, recursive: Bool) throws {
        note("remove")
        if let failure { throw failure }
        if nonEmptyFolders.contains(path.absolute), !recursive {
            throw DriveStoreError.directoryNotEmpty
        }
    }

    func download(at path: DrivePath) throws -> DriveItem {
        note("download")
        if let failure { throw failure }
        return try item(at: path)
    }

    func evict(at path: DrivePath) throws -> DriveItem {
        note("evict")
        if let failure { throw failure }
        return try item(at: path)
    }

    var versionList = DriveVersionList(versions: [], truncated: false)
    var versionTextValue: DriveText?
    var restoreResult: DriveRestore?
    var versionDelay: TimeInterval = 0
    private(set) var lastVersionCall: (path: String, versionID: String, modified: String?, wait: TimeInterval?)?

    func versions(at path: DrivePath, limit: Int) throws -> DriveVersionList {
        note("versions")
        if versionDelay > 0 { Thread.sleep(forTimeInterval: versionDelay) }
        if let failure { throw failure }
        return versionList
    }

    func versionText(at path: DrivePath, versionID: String, maxBytes: Int) throws -> DriveText {
        note("versionText")
        lastVersionCall = (path.absolute, versionID, nil, nil)
        if let failure { throw failure }
        guard let versionTextValue else { throw DriveStoreError.versionNotFound }
        return versionTextValue
    }

    func restoreVersion(
        at path: DrivePath, versionID: String, ifModified: String, uploadWait: TimeInterval
    ) throws -> DriveRestore {
        note("restoreVersion")
        lastVersionCall = (path.absolute, versionID, ifModified, uploadWait)
        if versionDelay > 0 { Thread.sleep(forTimeInterval: versionDelay) }
        if let failure { throw failure }
        guard let restoreResult else { throw DriveStoreError.versionNotFound }
        return restoreResult
    }

    private func note(_ name: String) {
        lock.lock()
        calls.append(name)
        lock.unlock()
    }

    func count(_ name: String) -> Int {
        lock.lock()
        defer { lock.unlock() }
        return calls.filter { $0 == name }.count
    }
}

private let context = DomainContext(
    helperVersion: "test",
    macOSVersion: "14.0.0",
    allowRequestAccess: false
)

private func makeRouter(_ store: FakeDriveStore) -> DriveRouter {
    DriveRouter(store: store, context: context)
}

private func file(_ path: String, size: Int = 10, state: DriveDownloadState = .current) -> DriveItem {
    DriveItem(
        path: path,
        name: (path as NSString).lastPathComponent,
        kind: .file,
        size: size,
        modified: DriveModified(seconds: 1_800_000_000, nanoseconds: 0),
        downloadState: state
    )
}

private func folder(_ path: String) -> DriveItem {
    DriveItem(path: path, name: (path as NSString).lastPathComponent, kind: .folder, size: nil, modified: nil, downloadState: .notUbiquitous)
}

private func routerError(
    _ router: DriveRouter,
    _ op: RequestOp,
    _ args: JSONObject = JSONObject(),
    file: StaticString = #filePath,
    line: UInt = #line
) -> HelperError? {
    do {
        _ = try router.handle(Request(token: testToken, domain: DriveDomain.domainName, op: op, args: args))
        XCTFail("expected an error", file: file, line: line)
        return nil
    } catch let error as HelperError {
        return error
    } catch {
        XCTFail("unexpected error \(error)", file: file, line: line)
        return nil
    }
}

final class DriveRouterTests: XCTestCase {
    func testStatusReportsTheRootState() throws {
        let store = FakeDriveStore()
        var result = try makeRouter(store).handle(Request(token: testToken, op: .status))
        XCTAssertEqual(field(result, "authorization")?.stringValue, "full_access")
        store.rootAvailable = false
        result = try makeRouter(store).handle(Request(token: testToken, op: .status))
        XCTAssertEqual(field(result, "authorization")?.stringValue, "denied")
    }

    func testReadsFailClosedWithoutTheRoot() {
        let store = FakeDriveStore()
        store.rootAvailable = false
        let error = routerError(makeRouter(store), .listItems)
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.rootUnavailable)
        XCTAssertEqual(store.count("items"), 0)
    }

    func testRequestAccessNeedsTheRequestAccessFlag() {
        let store = FakeDriveStore()
        let error = routerError(makeRouter(store), .requestAccess)
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.notAllowed)
        XCTAssertEqual(store.accessRequests, 0)
    }

    func testRequestAccessReadsTheRootAndReportsTheGrant() throws {
        let store = FakeDriveStore()
        store.rootAvailable = false
        store.grantOnRequest = true
        let router = DriveRouter(
            store: store,
            context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: true)
        )
        let result = try router.handle(Request(token: testToken, domain: DriveDomain.domainName, op: .requestAccess))
        XCTAssertEqual(store.accessRequests, 1)
        guard case .object(let object) = result else { return XCTFail("result is not an object") }
        XCTAssertEqual(object["authorization"], .string("full_access"))
    }

    func testUnknownFieldIsRefused() {
        let error = routerError(makeRouter(FakeDriveStore()), .listItems, object([("folder", .string("/"))]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.unknownField)
    }

    func testListReportsTruncationAndCursor() throws {
        let store = FakeDriveStore()
        store.listing = (0..<5).map { file("/f\($0).txt") }
        let result = try makeRouter(store).handle(Request(
            token: testToken, op: .listItems,
            args: object([("limit", .number(2))])
        ))
        XCTAssertEqual(field(result, "items")?.arrayValue?.count, 2)
        XCTAssertEqual(field(result, "truncated")?.boolValue, true)
        XCTAssertEqual(field(result, "next_after")?.stringValue, "f1.txt")
    }

    func testListLimitBounds() {
        for limit in [0, 201] {
            let error = routerError(makeRouter(FakeDriveStore()), .listItems, object([("limit", .number(Double(limit)))]))
            XCTAssertEqual(error?.code, .validation, "\(limit)")
        }
    }

    func testListSkipsTheRootPathInTheResult() throws {
        let store = FakeDriveStore()
        let result = try makeRouter(store).handle(Request(
            token: testToken, op: .listItems,
            args: object([("path", .string("/Reports"))])
        ))
        XCTAssertEqual(field(result, "path")?.stringValue, "/Reports")
    }

    func testReadRefusesACloudOnlyFile() {
        let store = FakeDriveStore()
        store.items["/note.txt"] = file("/note.txt", state: .notDownloaded)
        let error = routerError(makeRouter(store), .readFile, object([("path", .string("/note.txt"))]))
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.notDownloaded)
        XCTAssertEqual(store.count("text"), 0)
    }

    func testReadRefusesAFileAboveTheCeiling() {
        let store = FakeDriveStore()
        store.items["/big.txt"] = file("/big.txt", size: DriveLimits.readCeilingBytes + 1)
        let error = routerError(makeRouter(store), .readFile, object([("path", .string("/big.txt"))]))
        XCTAssertEqual(error?.code, .payloadTooLarge)
        XCTAssertEqual(store.count("text"), 0)
    }

    func testReadRefusesAFolder() {
        let store = FakeDriveStore()
        store.items["/Reports"] = folder("/Reports")
        let error = routerError(makeRouter(store), .readFile, object([("path", .string("/Reports"))]))
        XCTAssertEqual(error?.code, .validation)
    }

    func testReadReportsContentAndTruncation() throws {
        let store = FakeDriveStore()
        store.items["/note.txt"] = file("/note.txt", size: 100)
        store.text["/note.txt"] = DriveText(
            path: "/note.txt", content: "hello", size: 100, bytes: 5, truncated: true, downloadState: .current
        )
        let result = try makeRouter(store).handle(Request(
            token: testToken, op: .readFile,
            args: object([("path", .string("/note.txt")), ("max_bytes", .number(5))])
        ))
        XCTAssertEqual(field(result, "content")?.stringValue, "hello")
        XCTAssertEqual(field(result, "bytes")?.intValue, 5)
        XCTAssertEqual(field(result, "truncated")?.boolValue, true)
        XCTAssertEqual(field(result, "download_state")?.stringValue, "current")
    }

    func testReadMaxBytesBounds() {
        let store = FakeDriveStore()
        store.items["/note.txt"] = file("/note.txt")
        for value in [0, DriveLimits.maxReadBytes + 1] {
            let error = routerError(makeRouter(store), .readFile, object([
                ("path", .string("/note.txt")), ("max_bytes", .number(Double(value))),
            ]))
            XCTAssertEqual(error?.code, .validation, "\(value)")
        }
    }

    func testWriteNeedsAnExactModifiedToken() {
        let store = FakeDriveStore()
        for token in ["2026-12-05T20:54:06Z", "yesterday", "2026-12-05T20:54:06.38910040Z", "2026-12-05T20:54:06.3891004001Z"] {
            let error = routerError(makeRouter(store), .writeFile, object([
                ("path", .string("/note.txt")),
                ("content", .string("x")),
                ("if_modified", .string(token)),
            ]))
            XCTAssertEqual(error?.code, .validation, token)
        }
        XCTAssertEqual(store.count("writeFile"), 0)
    }

    func testWritePassesTheTokenAndReturnsTheItem() throws {
        let store = FakeDriveStore()
        let result = try makeRouter(store).handle(Request(
            token: testToken, op: .writeFile,
            args: object([
                ("path", .string("/note.txt")),
                ("content", .string("hello")),
                ("if_modified", .string("2027-01-15T08:00:00.000Z")),
            ])
        ))
        XCTAssertEqual(field(result, "item", "path")?.stringValue, "/note.txt")
        XCTAssertEqual(field(result, "item", "size")?.intValue, 5)
        XCTAssertEqual(store.count("writeFile"), 1)
    }

    func testWritePassesANanosecondToken() throws {
        let store = FakeDriveStore()
        _ = try makeRouter(store).handle(Request(
            token: testToken, op: .writeFile,
            args: object([
                ("path", .string("/note.txt")),
                ("content", .string("hello")),
                ("if_modified", .string("2027-01-15T08:00:00.100100400Z")),
            ])
        ))
        XCTAssertEqual(store.count("writeFile"), 1)
    }

    func testWriteConflictCarriesTheCurrentToken() {
        let store = FakeDriveStore()
        store.failure = .stale(current: "2027-01-15T08:00:00.000Z")
        let error = routerError(makeRouter(store), .writeFile, object([
            ("path", .string("/note.txt")),
            ("content", .string("hello")),
            ("if_modified", .string("2027-01-15T07:00:00.000Z")),
        ]))
        XCTAssertEqual(error?.code, .conflict)
        XCTAssertEqual(error?.reason, ErrorReason.stale)
        XCTAssertEqual(error?.currentLastModified, "2027-01-15T08:00:00.000Z")
    }

    func testExistingItemWithoutATokenIsAConflict() {
        let store = FakeDriveStore()
        store.failure = .alreadyExists
        let error = routerError(makeRouter(store), .writeFile, object([
            ("path", .string("/note.txt")), ("content", .string("hello")),
        ]))
        XCTAssertEqual(error?.code, .conflict)
        XCTAssertEqual(error?.reason, ErrorReason.alreadyExists)
    }

    func testWriteSizeBound() {
        let store = FakeDriveStore()
        let content = String(repeating: "a", count: DriveLimits.maxWriteBytes + 1)
        let error = routerError(makeRouter(store), .writeFile, object([
            ("path", .string("/note.txt")), ("content", .string(content)),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.fieldTooLarge)
    }

    func testWriteRefusesTheRoot() {
        let error = routerError(makeRouter(FakeDriveStore()), .writeFile, object([
            ("path", .string("/")), ("content", .string("x")),
        ]))
        XCTAssertEqual(error?.code, .validation)
    }

    func testDeleteNeedsTheExactName() {
        let store = FakeDriveStore()
        store.items["/Reports/q3.txt"] = file("/Reports/q3.txt")
        let error = routerError(makeRouter(store), .delete, object([
            ("path", .string("/Reports/q3.txt")), ("confirm_name", .string("q3")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(store.count("remove"), 0)
    }

    func testDeleteWithTheExactNameReachesTheStore() throws {
        let store = FakeDriveStore()
        store.items["/Reports/q3.txt"] = file("/Reports/q3.txt")
        let result = try makeRouter(store).handle(Request(
            token: testToken, op: .delete,
            args: object([
                ("path", .string("/Reports/q3.txt")), ("confirm_name", .string("q3.txt")),
            ])
        ))
        XCTAssertEqual(field(result, "deleted")?.boolValue, true)
        XCTAssertEqual(store.count("remove"), 1)
    }

    func testDeleteRefusesANonEmptyFolderWithoutRecursive() {
        let store = FakeDriveStore()
        store.items["/Reports"] = folder("/Reports")
        store.nonEmptyFolders = ["/Reports"]
        let error = routerError(makeRouter(store), .delete, object([
            ("path", .string("/Reports")), ("confirm_name", .string("Reports")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.directoryNotEmpty)
    }

    func testDeleteWithRecursiveReachesTheStore() throws {
        let store = FakeDriveStore()
        store.items["/Reports"] = folder("/Reports")
        store.nonEmptyFolders = ["/Reports"]
        let result = try makeRouter(store).handle(Request(
            token: testToken, op: .delete,
            args: object([
                ("path", .string("/Reports")), ("confirm_name", .string("Reports")),
                ("recursive", .bool(true)),
            ])
        ))
        XCTAssertEqual(field(result, "deleted")?.boolValue, true)
    }

    func testDeleteRefusesARecursiveFlagOfTheWrongType() {
        let store = FakeDriveStore()
        store.items["/Reports"] = folder("/Reports")
        store.nonEmptyFolders = ["/Reports"]
        let error = routerError(makeRouter(store), .delete, object([
            ("path", .string("/Reports")), ("confirm_name", .string("Reports")),
            ("recursive", .string("true")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(store.count("remove"), 0)
    }

    func testMoveRefusesTheRoot() {
        let store = FakeDriveStore()
        store.items["/a.txt"] = file("/a.txt")
        let error = routerError(makeRouter(store), .moveItem, object([
            ("from", .string("/a.txt")), ("to", .string("/")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(store.count("move"), 0)
    }

    func testDownloadAndEvictReportTheItem() throws {
        let store = FakeDriveStore()
        store.items["/a.txt"] = file("/a.txt", state: .notDownloaded)
        let downloaded = try makeRouter(store).handle(Request(
            token: testToken, op: .downloadItem, args: object([("path", .string("/a.txt"))])
        ))
        XCTAssertEqual(field(downloaded, "item", "download_state")?.stringValue, "not_downloaded")
        let evicted = try makeRouter(store).handle(Request(
            token: testToken, op: .evictItem, args: object([("path", .string("/a.txt"))])
        ))
        XCTAssertEqual(field(evicted, "item", "path")?.stringValue, "/a.txt")
        XCTAssertEqual(store.count("download"), 1)
        XCTAssertEqual(store.count("evict"), 1)
    }

    func testNotUbiquitousItemIsRefused() {
        let store = FakeDriveStore()
        store.failure = .notUbiquitous
        let error = routerError(makeRouter(store), .downloadItem, object([("path", .string("/a.txt"))]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.notUbiquitous)
    }

    /// The protocol contract names the reason of a failed file system call.
    /// The Go side pins the same value in drive.ReasonFileError.
    func testAStoreFailureNamesTheFileSystem() {
        let store = FakeDriveStore()
        store.failure = .failed("the iCloud Drive store failed")
        let error = routerError(makeRouter(store), .listItems)
        XCTAssertEqual(error?.code, .internalError)
        XCTAssertEqual(error?.reason, "file_error")

        let other = FakeDriveStore()
        other.otherFailure = NSError(domain: NSCocoaErrorDomain, code: NSFileReadUnknownError)
        let unknown = routerError(makeRouter(other), .listItems)
        XCTAssertEqual(unknown?.code, .internalError)
        XCTAssertEqual(unknown?.reason, "file_error")
        XCTAssertNotEqual(unknown?.reason, ErrorReason.eventKitError)
    }

    func testOtherDomainOperationsAreRefused() {
        let router = DriveRouter(store: FakeDriveStore(), context: context)
        let error = routerError(router, .listLists)
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.unknownOp)
    }
}
