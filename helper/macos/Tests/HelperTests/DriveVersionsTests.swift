import Darwin
import Foundation
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore

private let versionContext = DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
private let someID = "QUJDREVGRw=="
private let currentToken = "2026-12-10T20:00:00.123456789Z"

private func router(_ store: FakeDriveStore) -> DriveRouter {
    DriveRouter(store: store, context: versionContext)
}

private func call(_ router: DriveRouter, _ op: RequestOp, _ pairs: [(String, JSONValue)]) throws -> JSONValue {
    try router.handle(Request(token: testToken, domain: DriveDomain.domainName, op: op, args: object(pairs)))
}

private func failure(_ router: DriveRouter, _ op: RequestOp, _ pairs: [(String, JSONValue)]) -> HelperError? {
    do {
        _ = try call(router, op, pairs)
        XCTFail("expected an error for \(op)")
        return nil
    } catch let error as HelperError {
        return error
    } catch {
        XCTFail("unexpected error \(error)")
        return nil
    }
}

private func row(_ id: String, seconds: Int, current: Bool = false) -> DriveVersion {
    DriveVersion(
        versionID: id, modified: DriveModified(seconds: seconds, nanoseconds: 5),
        local: true, conflict: false, current: current
    )
}

private func restored(_ path: String) -> DriveRestore {
    DriveRestore(
        item: DriveItem(
            path: path, name: "a.txt", kind: .file, size: 17,
            modified: DriveModified(seconds: 1_800_000_100, nanoseconds: 7), downloadState: .current
        ),
        bytes: 17
    )
}

final class DriveVersionRouterTests: XCTestCase {
    func testTheOperationsBelongToTheDriveDomainOnly() {
        for op in [RequestOp.listVersions, .readVersion, .restoreVersion] {
            XCTAssertTrue(DriveDomain.operations.contains(op), "\(op)")
        }
        let domain = DriveDomain(store: FakeDriveStore(), context: versionContext)
        XCTAssertTrue(domain.isMutation(.restoreVersion))
        XCTAssertFalse(domain.isMutation(.listVersions))
        XCTAssertFalse(domain.isMutation(.readVersion))
        XCTAssertTrue(domain.isLongRunning(.restoreVersion))
        XCTAssertFalse(domain.isLongRunning(.writeFile))
        XCTAssertFalse(domain.isInteractive(.restoreVersion))
        XCTAssertTrue(RequestOp.restoreVersion.isMutation)
        XCTAssertFalse(RequestOp.listVersions.isMutation)
        XCTAssertFalse(RequestOp.readVersion.isMutation)
    }

    func testListReturnsTheRowsInTheStoreOrder() throws {
        let store = FakeDriveStore()
        store.versionList = DriveVersionList(
            versions: [row("QUJD", seconds: 1_800_000_000, current: true), row("REVG", seconds: 1_700_000_000)],
            truncated: false
        )
        let result = try call(router(store), .listVersions, [("path", .string("/Docs/a.txt"))])
        XCTAssertEqual(field(result, "path")?.stringValue, "/Docs/a.txt")
        XCTAssertEqual(field(result, "truncated"), .bool(false))
        guard case .array(let rows)? = field(result, "versions") else { return XCTFail("no versions") }
        XCTAssertEqual(rows.count, 2)
        XCTAssertEqual(field(rows[0], "current"), .bool(true))
        XCTAssertEqual(field(rows[1], "current"), .bool(false))
        XCTAssertEqual(field(rows[0], "version_id")?.stringValue, "QUJD")
        XCTAssertEqual(field(rows[0], "modified")?.stringValue, "2027-01-15T08:00:00.000000005Z")
        for key in ["local", "conflict"] { XCTAssertNotNil(field(rows[1], key)) }
        XCTAssertNil(field(rows[1], "saving_computer"))
    }

    func testAnEmptyListIsNotAFault() throws {
        let result = try call(router(FakeDriveStore()), .listVersions, [("path", .string("/a.txt"))])
        XCTAssertEqual(field(result, "versions"), .array([]))
        XCTAssertEqual(field(result, "truncated"), .bool(false))
    }

    func testTheListIsCutAtFiftyRowsAndFlagged() throws {
        let store = FakeDriveStore()
        let rows = (0..<80).map { row("QUJD\($0)", seconds: 1_800_000_000 - $0) }
        store.versionList = DriveVersionList(versions: rows, truncated: false)
        let result = try call(router(store), .listVersions, [("path", .string("/a.txt"))])
        guard case .array(let visible)? = field(result, "versions") else { return XCTFail("no versions") }
        XCTAssertEqual(visible.count, DriveLimits.maxVersionRows)
        XCTAssertEqual(DriveLimits.maxVersionRows, 50)
        XCTAssertEqual(field(result, "truncated"), .bool(true))
    }

    func testPathRulesApplyToAllThreeTools() {
        let tools: [(RequestOp, [(String, JSONValue)])] = [
            (.listVersions, []),
            (.readVersion, [("version_id", .string(someID))]),
            (.restoreVersion, [("version_id", .string(someID)), ("modified", .string(currentToken))]),
        ]
        for (op, extra) in tools {
            for bad in ["../x", "/a/../b", "a\u{0}b", "/"] {
                let store = FakeDriveStore()
                let error = failure(router(store), op, [("path", .string(bad))] + extra)
                XCTAssertEqual(error?.code, .validation, "\(op) \(bad.debugDescription)")
                XCTAssertTrue(store.calls.isEmpty, "\(op) \(bad.debugDescription) reached the store")
            }
        }
    }

    func testASymlinkIsRefusedByAllThreeTools() {
        let tools: [(RequestOp, [(String, JSONValue)])] = [
            (.listVersions, []),
            (.readVersion, [("version_id", .string(someID))]),
            (.restoreVersion, [("version_id", .string(someID)), ("modified", .string(currentToken))]),
        ]
        for (op, extra) in tools {
            let store = FakeDriveStore()
            store.failure = .symlinkRefused
            let error = failure(router(store), op, [("path", .string("/link.txt"))] + extra)
            XCTAssertEqual(error?.code, .validation, "\(op)")
            XCTAssertEqual(error?.reason, ErrorReason.symlinkRefused, "\(op)")
        }
    }

    func testVersionIDIsOpaqueAndBounded() {
        let long = String(repeating: "A", count: DriveLimits.maxVersionIDBytes + 1)
        let exact = String(repeating: "A", count: DriveLimits.maxVersionIDBytes)
        for bad in ["", long, "not base64!", "a b", "../x", "QUJD\u{0}"] {
            for op in [RequestOp.readVersion, .restoreVersion] {
                let store = FakeDriveStore()
                var pairs: [(String, JSONValue)] = [("path", .string("/a.txt")), ("version_id", .string(bad))]
                if op == .restoreVersion { pairs.append(("modified", .string(currentToken))) }
                let error = failure(router(store), op, pairs)
                XCTAssertEqual(error?.code, .validation, "\(op) \(bad.prefix(12))")
                XCTAssertEqual(error?.reason, ErrorReason.invalidField, "\(op) \(bad.prefix(12))")
                XCTAssertTrue(store.calls.isEmpty)
            }
        }
        let store = FakeDriveStore()
        store.versionTextValue = DriveText(
            path: "/a.txt", content: "x", size: 1, bytes: 1, truncated: false, downloadState: .current
        )
        XCTAssertNoThrow(try call(router(store), .readVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(exact)),
        ]))
        // The router hands the identifier to the store unchanged.
        XCTAssertEqual(store.lastVersionCall?.versionID, exact)
    }

    func testVersionNotFoundAndVersionNotForItemAreDistinct() {
        let missing = FakeDriveStore()
        missing.failure = .versionNotFound
        let notFound = failure(router(missing), .readVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)),
        ])
        XCTAssertEqual(notFound?.code, .notFound)
        XCTAssertEqual(notFound?.reason, ErrorReason.versionNotFound)

        let foreign = FakeDriveStore()
        foreign.failure = .versionNotForItem
        let notForItem = failure(router(foreign), .restoreVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(currentToken)),
        ])
        XCTAssertEqual(notForItem?.code, .validation)
        XCTAssertEqual(notForItem?.reason, ErrorReason.versionNotForItem)
    }

    func testReadReturnsBoundedTextAndUsesTheReadBound() throws {
        let store = FakeDriveStore()
        store.versionTextValue = DriveText(
            path: "/a.txt", content: "old text", size: 8, bytes: 8, truncated: false, downloadState: .current
        )
        let result = try call(router(store), .readVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)),
        ])
        XCTAssertEqual(field(result, "content")?.stringValue, "old text")
        XCTAssertEqual(field(result, "truncated"), .bool(false))
        XCTAssertEqual(DriveLimits.maxReadBytes, 262_144)
        // No max_bytes argument exists: the bound is fixed.
        let error = failure(router(store), .readVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)), ("max_bytes", .number(10)),
        ])
        XCTAssertEqual(error?.reason, ErrorReason.unknownField)
    }

    func testReadMapsAnEvictedVersionAndBinaryContent() {
        let cases: [(DriveStoreError, ErrorCode, String)] = [
            (.notDownloaded, .unavailable, ErrorReason.notDownloaded),
            (.notText, .unavailable, ErrorReason.notText),
        ]
        for (storeError, code, reason) in cases {
            let store = FakeDriveStore()
            store.failure = storeError
            let error = failure(router(store), .readVersion, [
                ("path", .string("/a.txt")), ("version_id", .string(someID)),
            ])
            XCTAssertEqual(error?.code, code)
            XCTAssertEqual(error?.reason, reason)
        }
    }

    func testRestoreSendsTheTokenAndTheUploadWaitAndReturnsTheNewModified() throws {
        let store = FakeDriveStore()
        store.restoreResult = restored("/a.txt")
        let result = try call(router(store), .restoreVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(currentToken)),
        ])
        XCTAssertEqual(field(result, "bytes"), .number(17))
        XCTAssertEqual(field(result, "item", "modified")?.stringValue, "2027-01-15T08:01:40.000000007Z")
        XCTAssertEqual(field(result, "local_restored"), .bool(true), "the store read the text back")
        XCTAssertEqual(
            field(result, "upload_state")?.stringValue, "unconfirmed",
            "no macOS signal proves the upload of this change"
        )
        XCTAssertEqual(store.lastVersionCall?.modified, currentToken)
        XCTAssertEqual(store.lastVersionCall?.wait, 120)
        XCTAssertEqual(Limits.restoreUploadWaitSeconds, 120)
        XCTAssertEqual(store.count("restoreVersion"), 1)
    }

    func testRestoreNeedsAnExactModifiedValue() {
        for bad in ["", "yesterday", "2026-12-10T20:00:00Z"] {
            let store = FakeDriveStore()
            let error = failure(router(store), .restoreVersion, [
                ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(bad)),
            ])
            XCTAssertEqual(error?.code, .validation, bad)
            XCTAssertEqual(store.count("restoreVersion"), 0, bad)
        }
        let store = FakeDriveStore()
        let missing = failure(router(store), .restoreVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)),
        ])
        XCTAssertEqual(missing?.code, .validation)
        XCTAssertEqual(store.count("restoreVersion"), 0)
    }

    func testRestoreRefusesAStaleModifiedValueWithTheCurrentOne() {
        let store = FakeDriveStore()
        store.failure = .stale(current: "2026-12-10T20:05:00.000000001Z")
        let error = failure(router(store), .restoreVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(currentToken)),
        ])
        XCTAssertEqual(error?.code, .conflict)
        XCTAssertEqual(error?.reason, ErrorReason.stale)
        XCTAssertEqual(error?.currentLastModified, "2026-12-10T20:05:00.000000001Z")
    }

    func testAnUnconfirmedUploadReportsTheTimeoutCodeSoTheClientAnswersUnknown() {
        let store = FakeDriveStore()
        store.failure = .uploadUnconfirmed
        let error = failure(router(store), .restoreVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(currentToken)),
        ])
        XCTAssertEqual(error?.code, .timeout)
        XCTAssertEqual(error?.reason, ErrorReason.changeUnconfirmed)
        XCTAssertEqual(store.count("restoreVersion"), 1)
    }

    func testRestoringTheCurrentVersionChangesNothing() {
        let store = FakeDriveStore()
        store.failure = .versionIsCurrent
        let error = failure(router(store), .restoreVersion, [
            ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(currentToken)),
        ])
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.versionIsCurrent)
    }

    func testAnAbandonedRequestMakesNoVersionCall() {
        let store = FakeDriveStore()
        let domain = DriveDomain(store: store, context: versionContext)
        let requests: [(RequestOp, JSONObject)] = [
            (.listVersions, object([("path", .string("/a.txt"))])),
            (.readVersion, object([("path", .string("/a.txt")), ("version_id", .string(someID))])),
            (.restoreVersion, object([
                ("path", .string("/a.txt")), ("version_id", .string(someID)), ("modified", .string(currentToken)),
            ])),
        ]
        for (op, args) in requests {
            let request = Request(token: testToken, domain: DriveDomain.domainName, op: op, args: args)
            XCTAssertThrowsError(try domain.handle(request, abandoned: { true }), "\(op)") { error in
                XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.workTimeout, "\(op)")
            }
        }
        XCTAssertTrue(store.calls.isEmpty, "\(store.calls)")
    }
}

/// The long work budget: a restore keeps running past the normal work budget,
/// and every other operation stays under it.
final class DriveVersionBudgetTests: XCTestCase {
    private var directory = ""
    private var cleanups: [() -> Void] = []

    override func setUpWithError() throws {
        directory = try makeSocketDirectory()
    }

    override func tearDownWithError() throws {
        for cleanup in cleanups.reversed() { cleanup() }
        cleanups = []
        try? FileManager.default.removeItem(atPath: directory)
    }

    func testARestoreGetsTheLongBudgetAndAListDoesNot() throws {
        let store = FakeDriveStore()
        store.versionDelay = 0.6
        store.restoreResult = restored("/a.txt")
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store)) { config in
            config.workTimeout = 0.2
            config.longWorkTimeout = 5
            config.lateWorkerCeiling = 1000
        }
        cleanups.append { running.shutdown() }

        let list = parseResponse(try exchange(running.path, requestLine(
            domain: DriveDomain.domainName, op: "list_versions", args: "{\"path\":\"/a.txt\"}"
        ))) ?? .null
        XCTAssertEqual(field(list, "error", "reason"), .string(ErrorReason.workTimeout), "\(list)")

        // The abandoned list may still hold the worker; wait for the slot.
        var restore: JSONValue = .null
        let deadline = Date().addingTimeInterval(4)
        repeat {
            restore = parseResponse(try exchange(running.path, requestLine(
                domain: DriveDomain.domainName, op: "restore_version",
                args: "{\"path\":\"/a.txt\",\"version_id\":\"\(someID)\",\"modified\":\"\(currentToken)\"}"
            ), timeout: 8)) ?? .null
            if field(restore, "error", "reason") != .string(ErrorReason.busy) { break }
            Thread.sleep(forTimeInterval: 0.05)
        } while Date() < deadline
        XCTAssertEqual(field(restore, "ok"), .bool(true), "\(restore)")
        XCTAssertEqual(store.count("restoreVersion"), 1)
    }

    func testTheLongBudgetStillEndsAndNeverRepeatsTheRestore() throws {
        let store = FakeDriveStore()
        store.versionDelay = 1.0
        store.restoreResult = restored("/a.txt")
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store)) { config in
            config.workTimeout = 0.1
            config.longWorkTimeout = 0.3
            config.lateWorkerCeiling = 1000
        }
        cleanups.append { running.shutdown() }
        let response = parseResponse(try exchange(running.path, requestLine(
            domain: DriveDomain.domainName, op: "restore_version",
            args: "{\"path\":\"/a.txt\",\"version_id\":\"\(someID)\",\"modified\":\"\(currentToken)\"}"
        ), timeout: 8)) ?? .null
        XCTAssertEqual(field(response, "error", "code"), .string("timeout"), "\(response)")
        XCTAssertEqual(store.count("restoreVersion"), 1)
    }

    func testTheLimitsKeepTheirOrder() {
        XCTAssertEqual(Limits.restoreUploadWaitSeconds, 120)
        XCTAssertGreaterThan(Limits.restoreWorkBudgetSeconds, Limits.restoreUploadWaitSeconds)
        XCTAssertGreaterThan(Limits.restoreWorkBudgetSeconds, Limits.eventKitBudgetSeconds)
        XCTAssertEqual(ServerConfig(socketPath: "/x", token: testToken).longWorkTimeout, Limits.restoreWorkBudgetSeconds)
    }
}

/// The FileManager store against a temporary folder. NSFileVersion needs a
/// volume that keeps versions, so a test that cannot add one skips.
final class FileDriveVersionStoreTests: XCTestCase {
    private var root: URL!
    private var store: FileDriveStore!

    override func setUpWithError() throws {
        root = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("drive-versions-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        store = FileDriveStore(root: root)
        // A temporary folder is not an iCloud item, and the system then reports
        // no value for isUbiquitousItem. A restore test says explicitly that
        // the file is not an iCloud item, unless it tests the upload wait.
        store.versionSystem.uploadState = { _ in UploadState(isUbiquitousItem: false, isUploaded: nil) }
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: root)
    }

    func testAllThreeCallsRefuseASymlinkAndAPathOutsideTheRoot() throws {
        let outside = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("outside-\(UUID().uuidString).txt")
        try "secret".write(to: outside, atomically: true, encoding: .utf8)
        defer { try? FileManager.default.removeItem(at: outside) }
        try FileManager.default.createSymbolicLink(at: root.appendingPathComponent("link.txt"), withDestinationURL: outside)
        try FileManager.default.createSymbolicLink(at: root.appendingPathComponent("dir"), withDestinationURL: outside.deletingLastPathComponent())
        let direct = try DrivePath.parse("/link.txt")
        let through = try DrivePath.parse("/dir/x.txt")
        for path in [direct, through] {
            XCTAssertThrowsError(try store.versions(at: path, limit: 50)) {
                XCTAssertEqual($0 as? DriveStoreError, .symlinkRefused)
            }
            XCTAssertThrowsError(try store.versionText(at: path, versionID: someID, maxBytes: 100)) {
                XCTAssertEqual($0 as? DriveStoreError, .symlinkRefused)
            }
            XCTAssertThrowsError(try store.restoreVersion(
                at: path, versionID: someID, ifModified: currentToken, uploadWait: 1
            )) {
                XCTAssertEqual($0 as? DriveStoreError, .symlinkRefused)
            }
        }
        XCTAssertEqual(try String(contentsOf: outside, encoding: .utf8), "secret")
    }

    func testAFolderAndAMissingFileAreRefused() throws {
        _ = try store.createFolder(at: try DrivePath.parse("/Folder"))
        XCTAssertThrowsError(try store.versions(at: try DrivePath.parse("/Folder"), limit: 50)) {
            XCTAssertEqual($0 as? DriveStoreError, .notFile)
        }
        XCTAssertThrowsError(try store.versions(at: try DrivePath.parse("/none.txt"), limit: 50)) {
            XCTAssertEqual($0 as? DriveStoreError, .notFound)
        }
    }

    func testAFileWithNoVersionObjectListsTheCurrentRowOnlyAndAnIDThatMatchesNothingIsNotFound() throws {
        let path = try DrivePath.parse("/a.txt")
        _ = try store.writeFile(at: path, content: "one", ifModified: nil)
        let list = try store.versions(at: path, limit: 50)
        XCTAssertLessThanOrEqual(list.versions.count, 1)
        XCTAssertFalse(list.truncated)
        XCTAssertTrue(list.versions.allSatisfy { $0.current })
        XCTAssertThrowsError(try store.versionText(at: path, versionID: someID, maxBytes: 100)) {
            XCTAssertEqual($0 as? DriveStoreError, .versionNotFound)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: path, versionID: someID, ifModified: currentToken, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .versionNotFound)
        }
    }

    /// A version id that names a version of another file is refused as such,
    /// and a restore with it changes neither file.
    func testAVersionOfAnotherFileIsNotForThisItem() throws {
        let first = try DrivePath.parse("/a.txt")
        let second = try DrivePath.parse("/b.txt")
        _ = try store.writeFile(at: first, content: "first", ifModified: nil)
        _ = try store.writeFile(at: second, content: "second", ifModified: nil)
        let firstURL = root.appendingPathComponent("a.txt")
        do {
            _ = try NSFileVersion.addOfItem(at: firstURL, withContentsOf: firstURL, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        let rows = try store.versions(at: first, limit: 50).versions
        guard let foreign = rows.first(where: { !$0.current }) else {
            throw XCTSkip("the volume reported no non-current version")
        }
        XCTAssertThrowsError(try store.versionText(at: second, versionID: foreign.versionID, maxBytes: 100)) {
            XCTAssertEqual($0 as? DriveStoreError, .versionNotForItem)
        }
        let before = try store.item(at: second)
        XCTAssertThrowsError(try store.restoreVersion(
            at: second, versionID: foreign.versionID,
            ifModified: before.modified?.text ?? currentToken, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .versionNotForItem)
        }
        XCTAssertEqual(try store.item(at: second), before)
    }

    func testRestoreRefusesAStaleValueBeforeItReplacesAnything() throws {
        let path = try DrivePath.parse("/a.txt")
        _ = try store.writeFile(at: path, content: "kept", ifModified: nil)
        let url = root.appendingPathComponent("a.txt")
        do {
            _ = try NSFileVersion.addOfItem(at: url, withContentsOf: url, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        let rows = try store.versions(at: path, limit: 50).versions
        guard let older = rows.first(where: { !$0.current }) else {
            throw XCTSkip("the volume reported no non-current version")
        }
        let stale = "2020-01-01T00:00:00.000000001Z"
        XCTAssertThrowsError(try store.restoreVersion(
            at: path, versionID: older.versionID, ifModified: stale, uploadWait: 1
        )) { error in
            guard case .stale(let current)? = error as? DriveStoreError else {
                return XCTFail("\(error)")
            }
            XCTAssertNotNil(current)
        }
        XCTAssertEqual(try String(contentsOf: url, encoding: .utf8), "kept")
    }

    func testARestoreOfTheCurrentRowIsRefused() throws {
        let path = try DrivePath.parse("/a.txt")
        _ = try store.writeFile(at: path, content: "now", ifModified: nil)
        let rows = try store.versions(at: path, limit: 50).versions
        guard let current = rows.first(where: { $0.current }) else {
            throw XCTSkip("the volume reported no current version")
        }
        let item = try store.item(at: path)
        XCTAssertThrowsError(try store.restoreVersion(
            at: path, versionID: current.versionID,
            ifModified: item.modified?.text ?? currentToken, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .versionIsCurrent)
        }
    }

    func testACancelledRestoreReplacesNothing() throws {
        let path = try DrivePath.parse("/a.txt")
        _ = try store.writeFile(at: path, content: "kept", ifModified: nil)
        let url = root.appendingPathComponent("a.txt")
        do {
            _ = try NSFileVersion.addOfItem(at: url, withContentsOf: url, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        let rows = try store.versions(at: path, limit: 50).versions
        guard let older = rows.first(where: { !$0.current }) else {
            throw XCTSkip("the volume reported no non-current version")
        }
        let token = try store.item(at: path).modified?.text ?? currentToken
        let cancellation = WorkCancellation()
        cancellation.cancel()
        XCTAssertThrowsError(try cancellation.run {
            try store.restoreVersion(at: path, versionID: older.versionID, ifModified: token, uploadWait: 1)
        }) {
            XCTAssertEqual(($0 as? HelperError)?.reason, ErrorReason.workTimeout)
        }
        XCTAssertEqual(try String(contentsOf: url, encoding: .utf8), "kept")
    }

    // MARK: - Data loss, upload wait, and download seams

    /// One file with a restorable earlier version. The file holds `NEWER` and
    /// the version holds `OLD`.
    private struct Fixture {
        let path: DrivePath
        let url: URL
        let versionID: String
        let token: String
    }

    private func addVersion(to url: URL, contents source: URL? = nil) throws {
        _ = try NSFileVersion.addOfItem(at: url, withContentsOf: source ?? url, options: [])
    }

    private func fixture(versionSource: URL? = nil) throws -> Fixture {
        let path = try DrivePath.parse("/a.txt")
        _ = try store.writeFile(at: path, content: "OLD", ifModified: nil)
        let url = root.appendingPathComponent("a.txt")
        try addVersion(to: url, contents: versionSource)
        let id = try XCTUnwrap(store.versions(at: path, limit: 50).versions.first { !$0.current }).versionID
        _ = try store.writeFile(at: path, content: "NEWER", ifModified: try store.item(at: path).modified?.text)
        let token = try XCTUnwrap(try store.item(at: path).modified?.text)
        return Fixture(path: path, url: url, versionID: id, token: token)
    }

    /// F1. Another writer changes the file after the caller read the token,
    /// inside the coordination. The stale check has to run there, so the
    /// restore refuses and the other writer's text stays.
    func testAChangeInsideTheCoordinationIsStaleAndKeepsTheOtherWritersText() throws {
        let f = try fixture()
        store.writeCheckHook = {
            try "CHANGED-BY-OTHER-WRITER".write(to: f.url, atomically: false, encoding: .utf8)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            guard case .stale? = $0 as? DriveStoreError else { return XCTFail("\($0)") }
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "CHANGED-BY-OTHER-WRITER")
    }

    /// F10 probe kept as a test: the target becomes a symbolic link inside the
    /// coordination, and the file behind it carries the same modification time.
    func testASwapToASymlinkInsideTheCoordinationLeavesTheOutsideFileAlone() throws {
        let f = try fixture()
        var info = stat()
        XCTAssertEqual(stat(f.url.path, &info), 0)
        let outside = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("outside-\(UUID().uuidString).txt")
        try "OUTSIDE-ORIGINAL".write(to: outside, atomically: true, encoding: .utf8)
        defer { try? FileManager.default.removeItem(at: outside) }
        let mtime = info.st_mtimespec
        store.writeCheckHook = {
            try FileManager.default.removeItem(at: f.url)
            try FileManager.default.createSymbolicLink(at: f.url, withDestinationURL: outside)
            var times = [timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)), mtime]
            XCTAssertEqual(utimensat(AT_FDCWD, outside.path, &times, 0), 0)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        ))
        XCTAssertEqual(try String(contentsOf: outside, encoding: .utf8), "OUTSIDE-ORIGINAL")
    }

    /// Counts the polls of the upload state and answers from a script.
    private final class UploadScript: @unchecked Sendable {
        private let lock = NSLock()
        private var polls = 0
        private let answer: (Int) throws -> UploadState
        init(_ answer: @escaping (Int) throws -> UploadState) { self.answer = answer }
        var count: Int { lock.lock(); defer { lock.unlock() }; return polls }
        func next() throws -> UploadState {
            lock.lock()
            polls += 1
            let n = polls
            lock.unlock()
            return try answer(n)
        }
    }

    private struct ScriptFailure: Error {}

    private func useUpload(_ script: UploadScript) {
        store.versionSystem.uploadState = { _ in try script.next() }
        store.versionSystem.pollIntervalSeconds = 0.02
    }

    /// F2, S2. A file that iCloud has not uploaded ends as an unconfirmed
    /// upload, after the replace. The text of the version is in the file.
    func testARestoreOfAFileThatIsNotUploadedEndsUnconfirmedAfterTheReplace() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: false) }
        useUpload(script)
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 0.3
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .uploadUnconfirmed)
        }
        XCTAssertGreaterThan(script.count, 2, "the wait polled the upload state")
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    /// F2, S2. The wait ends as soon as iCloud reports the upload.
    func testTheWaitEndsWhenTheUploadIsConfirmed() throws {
        let f = try fixture()
        let script = UploadScript { n in UploadState(isUbiquitousItem: true, isUploaded: n >= 3) }
        useUpload(script)
        let result = try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 5
        )
        XCTAssertEqual(script.count, 3)
        XCTAssertEqual(result.item.path, "/a.txt")
        XCTAssertEqual(result.bytes, 3)
    }

    /// F2, S9. A cancel after the replace ends the wait as a work timeout, so
    /// the client answers outcome_unknown. The change stays in place.
    func testACancelDuringTheUploadWaitEndsAsAWorkTimeout() throws {
        let f = try fixture()
        let cancellation = WorkCancellation()
        let script = UploadScript { n in
            if n == 2 { cancellation.cancel() }
            return UploadState(isUbiquitousItem: true, isUploaded: false)
        }
        useUpload(script)
        XCTAssertThrowsError(try cancellation.run {
            try store.restoreVersion(at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 3)
        }) {
            XCTAssertEqual(($0 as? HelperError)?.code, .timeout)
            XCTAssertEqual(($0 as? HelperError)?.reason, ErrorReason.workTimeout)
        }
        XCTAssertLessThan(script.count, 10, "the cancel stopped the wait")
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    /// F2, S8. A version that is not on this Mac is downloaded before the
    /// read, and the read then returns its text.
    func testAnEvictedVersionIsDownloadedBeforeItIsRead() throws {
        let f = try fixture()
        var downloaded: [URL] = []
        store.versionSystem.hasLocalContents = { _ in !downloaded.isEmpty }
        store.versionSystem.startDownload = { downloaded.append($0) }
        store.versionSystem.pollIntervalSeconds = 0.02
        let text = try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 100)
        XCTAssertEqual(downloaded.count, 1, "one download request")
        XCTAssertEqual(text.content, "OLD")
    }

    func testAnEvictedVersionIsDownloadedBeforeARestore() throws {
        let f = try fixture()
        var downloaded: [URL] = []
        store.versionSystem.hasLocalContents = { _ in !downloaded.isEmpty }
        store.versionSystem.startDownload = { downloaded.append($0) }
        store.versionSystem.pollIntervalSeconds = 0.02
        _ = try store.restoreVersion(at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1)
        XCTAssertEqual(downloaded.count, 1)
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    func testADownloadThatNeverLandsIsNotDownloadedAndChangesNothing() throws {
        let f = try fixture()
        var requests = 0
        store.versionSystem.hasLocalContents = { _ in false }
        store.versionSystem.startDownload = { _ in requests += 1 }
        store.versionSystem.downloadWaitSeconds = 0.2
        store.versionSystem.pollIntervalSeconds = 0.02
        XCTAssertThrowsError(try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 100)) {
            XCTAssertEqual($0 as? DriveStoreError, .notDownloaded)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .notDownloaded)
        }
        XCTAssertEqual(requests, 2)
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
    }

    func testADownloadThatCannotStartIsNotDownloaded() throws {
        let f = try fixture()
        store.versionSystem.hasLocalContents = { _ in false }
        store.versionSystem.startDownload = { _ in throw ScriptFailure() }
        XCTAssertThrowsError(try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 100)) {
            XCTAssertEqual($0 as? DriveStoreError, .notDownloaded)
        }
    }

    /// A pipe that holds `count` bytes and stays open for `holdSeconds`. A read
    /// that asks for the end of the file blocks until the pipe closes; a
    /// bounded read returns as soon as it has its bytes.
    private final class HeldPipe: @unchecked Sendable {
        let readEnd: Int32
        private let writeEnd: Int32
        private let lock = NSLock()
        private let release = DispatchSemaphore(value: 0)
        private var closedByWriter = false
        init(count: Int, holdSeconds: Double) {
            var ends: [Int32] = [0, 0]
            precondition(pipe(&ends) == 0)
            readEnd = ends[0]
            writeEnd = ends[1]
            // The reader closes its end after the bounded read. A write that is
            // still in progress then fails with EPIPE and does not stop the
            // test process with SIGPIPE.
            precondition(fcntl(ends[1], F_SETNOSIGPIPE, 1) == 0)
            let payload = [UInt8](repeating: UInt8(ascii: "a"), count: count)
            let descriptor = writeEnd
            Thread.detachNewThread { [self] in
                payload.withUnsafeBytes { buffer in
                    var offset = 0
                    while offset < buffer.count {
                        let n = write(descriptor, buffer.baseAddress! + offset, buffer.count - offset)
                        if n <= 0 { break }
                        offset += n
                    }
                }
                _ = release.wait(timeout: .now() + holdSeconds)
                lock.lock()
                closedByWriter = true
                lock.unlock()
                close(descriptor)
            }
        }
        var writerClosed: Bool { lock.lock(); defer { lock.unlock() }; return closedByWriter }
        func finish() { release.signal() }
    }

    /// F2, S6. A version above the bound is read with a bounded read: the read
    /// returns while the source still has more bytes and is still open. A
    /// whole-file read would wait for the end, and would pass the size of the
    /// version to the process memory. The reply is cut and flagged.
    func testAVersionAboveTheBoundIsReadWithABoundedRead() throws {
        let source = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("big-\(UUID().uuidString).txt")
        try String(repeating: "a", count: 300_000).write(to: source, atomically: true, encoding: .utf8)
        defer { try? FileManager.default.removeItem(at: source) }
        let f = try fixture(versionSource: source)
        let held = HeldPipe(count: 300_000, holdSeconds: 6)
        defer { held.finish() }
        store.versionSystem.openBody = { _ in
            FileHandle(fileDescriptor: held.readEnd, closeOnDealloc: true)
        }
        let maxBytes = 262_144
        let text = try store.versionText(at: f.path, versionID: f.versionID, maxBytes: maxBytes)
        XCTAssertFalse(held.writerClosed, "the read waited for the end of the source")
        XCTAssertTrue(text.truncated)
        XCTAssertEqual(text.bytes, maxBytes)
        XCTAssertEqual(text.content.utf8.count, maxBytes)
        XCTAssertEqual(text.size, 300_000)
    }

    func testAVersionIsTruncatedOnlyAboveTheBound() throws {
        let source = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("edge-\(UUID().uuidString).txt")
        try String(repeating: "b", count: 100).write(to: source, atomically: true, encoding: .utf8)
        defer { try? FileManager.default.removeItem(at: source) }
        let f = try fixture(versionSource: source)
        let atBound = try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 100)
        XCTAssertFalse(atBound.truncated)
        XCTAssertEqual(atBound.bytes, 100)
        let below = try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 99)
        XCTAssertTrue(below.truncated)
        XCTAssertEqual(below.bytes, 99)
    }

    // MARK: - P1: an upload state that cannot be read is never an upload

    /// P1. The state read fails on every poll. The wait must keep polling and
    /// end as an unconfirmed upload, never as a confirmed restore.
    func testAnUploadStateThatCannotBeReadIsNeverAConfirmedUpload() throws {
        let f = try fixture()
        let script = UploadScript { _ in throw ScriptFailure() }
        useUpload(script)
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 0.3
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .uploadUnconfirmed)
        }
        XCTAssertGreaterThan(script.count, 2, "a failed read keeps the wait polling")
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    func testAMissingIsUbiquitousValueIsNeverAConfirmedUpload() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: nil, isUploaded: true) }
        useUpload(script)
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 0.3
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .uploadUnconfirmed)
        }
        XCTAssertGreaterThan(script.count, 2)
    }

    func testAMissingUploadedValueOnAnICloudItemIsNeverAConfirmedUpload() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: nil) }
        useUpload(script)
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 0.3
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .uploadUnconfirmed)
        }
    }

    func testAFailedReadThatRecoversEndsConfirmedOnTheFirstGoodRead() throws {
        let f = try fixture()
        let script = UploadScript { n in
            if n < 3 { throw ScriptFailure() }
            return UploadState(isUbiquitousItem: true, isUploaded: true)
        }
        useUpload(script)
        _ = try store.restoreVersion(at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 5)
        XCTAssertEqual(script.count, 3)
    }

    /// Only an explicit answer that the file is not an iCloud item skips the
    /// wait.
    func testAnExplicitNotUbiquitousAnswerSkipsTheWait() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: false, isUploaded: nil) }
        useUpload(script)
        _ = try store.restoreVersion(at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 5)
        XCTAssertEqual(script.count, 1)
    }

    // MARK: - After the replace, every failure is an unknown outcome

    /// The file is gone when the helper reads the result. The file changed, so
    /// the failure has to reach the caller as the timeout code with the
    /// change_unconfirmed reason, which the client turns into outcome_unknown.
    func testAnItemReadFailureAfterTheWaitIsAnUnknownOutcome() throws {
        let f = try fixture()
        store.versionSystem.uploadState = { [url = f.url] _ in
            try FileManager.default.removeItem(at: url)
            return UploadState(isUbiquitousItem: true, isUploaded: true)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        let mapped = DriveRouter.helperError(.restoreResultUnknown)
        XCTAssertEqual(mapped.code, .timeout)
        XCTAssertEqual(mapped.reason, ErrorReason.changeUnconfirmed)
    }

    func testTheUploadTimeoutAfterTheReplaceMapsToTheTimeoutCode() {
        let mapped = DriveRouter.helperError(.uploadUnconfirmed)
        XCTAssertEqual(mapped.code, .timeout)
        XCTAssertEqual(mapped.reason, ErrorReason.changeUnconfirmed)
    }

    // MARK: - F7: a restore refuses a conflict version before any write

    func testARestoreRefusesAConflictVersionAndChangesNothing() throws {
        let f = try fixture()
        store.versionSystem.isConflict = { _ in true }
        var writes = 0
        store.writeCheckHook = { writes += 1 }
        let script = UploadScript { _ in UploadState(isUbiquitousItem: false, isUploaded: nil) }
        useUpload(script)
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .versionIsConflict)
        }
        XCTAssertEqual(writes, 0, "the refusal came before the coordinated write")
        XCTAssertEqual(script.count, 0)
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
        let mapped = DriveRouter.helperError(.versionIsConflict)
        XCTAssertEqual(mapped.code, .validation)
        XCTAssertEqual(mapped.reason, ErrorReason.versionIsConflict)
    }

    // MARK: - A restore never changes the name of the file

    /// The system call gives the file the name extension of the version. The
    /// file then has another name, and a file that already has that name loses
    /// its text. These tests use the real system call.
    private func assertARestoreIsRefused(
        name: String, versionName: String, sibling: String, line: UInt = #line
    ) throws {
        let url = root.appendingPathComponent(name)
        let old = root.appendingPathComponent(versionName)
        let other = root.appendingPathComponent(sibling)
        try "OLD".write(to: old, atomically: true, encoding: .utf8)
        try "NEWER".write(to: url, atomically: true, encoding: .utf8)
        do {
            _ = try NSFileVersion.addOfItem(at: url, withContentsOf: old, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        try FileManager.default.removeItem(at: old)
        try "SIBLING".write(to: other, atomically: true, encoding: .utf8)

        let path = try DrivePath.parse("/" + name)
        let row = try XCTUnwrap(try store.versions(at: path, limit: 50).versions.first { !$0.current }, line: line)
        let token = try XCTUnwrap(try store.item(at: path).modified?.text, line: line)
        XCTAssertThrowsError(try store.restoreVersion(
            at: path, versionID: row.versionID, ifModified: token, uploadWait: 1
        ), line: line) {
            XCTAssertEqual($0 as? DriveStoreError, .versionTypeDiffers, line: line)
        }
        XCTAssertEqual(try? String(contentsOf: url, encoding: .utf8), "NEWER", line: line)
        XCTAssertEqual(try? String(contentsOf: other, encoding: .utf8), "SIBLING", line: line)
        // The text stays available, so the caller can write it with write_drive_file.
        let text = try store.versionText(at: path, versionID: row.versionID, maxBytes: 100)
        XCTAssertEqual(text.content, "OLD", line: line)
    }

    func testARestoreRefusesAVersionWithAnotherNameExtension() throws {
        try assertARestoreIsRefused(name: "a.txt", versionName: "old.md", sibling: "a.md")
        try assertARestoreIsRefused(name: "b.txt", versionName: "old", sibling: "b")
        try assertARestoreIsRefused(name: "c", versionName: "old.txt", sibling: "c.txt")
        let mapped = DriveRouter.helperError(.versionTypeDiffers)
        XCTAssertEqual(mapped.code, .validation)
        XCTAssertEqual(mapped.reason, ErrorReason.versionTypeDiffers)
    }

    /// A version with another extension is refused before any download, even
    /// when the body is not on this Mac.
    func testAVersionWithAnotherNameExtensionIsRefusedBeforeAnyDownload() throws {
        let url = root.appendingPathComponent("a.txt")
        let old = root.appendingPathComponent("old.md")
        try "OLD".write(to: old, atomically: true, encoding: .utf8)
        try "NEWER".write(to: url, atomically: true, encoding: .utf8)
        do {
            _ = try NSFileVersion.addOfItem(at: url, withContentsOf: old, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        let path = try DrivePath.parse("/a.txt")
        let row = try XCTUnwrap(try store.versions(at: path, limit: 50).versions.first { !$0.current })
        let token = try XCTUnwrap(try store.item(at: path).modified?.text)
        var downloads = 0
        store.versionSystem.hasLocalContents = { _ in false }
        store.versionSystem.startDownload = { _ in downloads += 1 }
        store.versionSystem.downloadWaitSeconds = 0.2
        store.versionSystem.pollIntervalSeconds = 0.02
        XCTAssertThrowsError(try store.restoreVersion(
            at: path, versionID: row.versionID, ifModified: token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .versionTypeDiffers)
        }
        XCTAssertEqual(downloads, 0, "no download for a version that the restore refuses")
        XCTAssertEqual(try String(contentsOf: url, encoding: .utf8), "NEWER")
    }

    /// The system call keeps the name when only the case differs.
    func testARestoreAcceptsANameExtensionInAnotherCase() throws {
        let url = root.appendingPathComponent("a.txt")
        let old = root.appendingPathComponent("old.TXT")
        try "OLD".write(to: old, atomically: true, encoding: .utf8)
        try "NEWER".write(to: url, atomically: true, encoding: .utf8)
        do {
            _ = try NSFileVersion.addOfItem(at: url, withContentsOf: old, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        let path = try DrivePath.parse("/a.txt")
        let row = try XCTUnwrap(try store.versions(at: path, limit: 50).versions.first { !$0.current })
        let token = try XCTUnwrap(try store.item(at: path).modified?.text)
        _ = try store.restoreVersion(at: path, versionID: row.versionID, ifModified: token, uploadWait: 1)
        XCTAssertEqual(try String(contentsOf: url, encoding: .utf8), "OLD")
    }

    func testAConflictVersionStaysVisibleToListAndRead() throws {
        let f = try fixture()
        store.versionSystem.isConflict = { _ in true }
        let rows = try store.versions(at: f.path, limit: 50).versions
        XCTAssertTrue(rows.allSatisfy(\.conflict))
        XCTAssertEqual(try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 100).content, "OLD")
    }

    /// P1 against the real system call. A file outside iCloud makes the system
    /// report no isUbiquitousItem value on this macOS. That is not an explicit
    /// "not an iCloud item", so a restore there ends unconfirmed.
    func testTheRealSystemStateOfAFileOutsideICloudIsNotAConfirmedUpload() throws {
        let f = try fixture()
        let real = VersionSystem()
        let state = try real.uploadState(f.url)
        XCTAssertNotEqual(state.isUbiquitousItem, true)
        store.versionSystem.uploadState = real.uploadState
        store.versionSystem.pollIntervalSeconds = 0.02
        if state.isUbiquitousItem == nil {
            XCTAssertThrowsError(try store.restoreVersion(
                at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 0.2
            )) {
                XCTAssertEqual($0 as? DriveStoreError, .uploadUnconfirmed)
            }
        }
    }

    // MARK: - N3, N7, N9: the state of the file decides after the replace

    private func otherVersion(of f: Fixture) throws -> NSFileVersion {
        try XCTUnwrap(NSFileVersion.otherVersionsOfItem(at: f.url)?.first)
    }

    private func mapped(_ error: DriveStoreError) -> HelperError {
        DriveRouter.helperError(error)
    }

    /// N3. A replace that throws with the file proven untouched keeps the
    /// plain failure. Nothing changed, so the caller may retry after a read.
    func testAReplaceThatFailsWithTheFileUntouchedKeepsThePlainError() throws {
        let f = try fixture()
        store.versionSystem.replace = { _, _ in throw ScriptFailure() }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .failed("the version could not be restored"))
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
        XCTAssertEqual(try store.item(at: f.path).modified?.text, f.token)
        let answer = mapped(.failed("the version could not be restored"))
        XCTAssertEqual(answer.code, .internalError)
        XCTAssertEqual(answer.reason, ErrorReason.fileError)
    }

    /// N7. The replace writes part of the file in place and then throws. The
    /// file changed, so the outcome is unknown and never a plain failure.
    func testAReplaceThatFailsAfterAChangeIsAnUnknownOutcome() throws {
        let f = try fixture()
        store.versionSystem.replace = { _, url in
            try "HALF".write(to: url, atomically: false, encoding: .utf8)
            throw ScriptFailure()
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "HALF")
        let answer = mapped(.restoreResultUnknown)
        XCTAssertEqual(answer.code, .timeout)
        XCTAssertEqual(answer.reason, ErrorReason.changeUnconfirmed)
    }

    /// N7. A change that keeps the size and the modification date is still a
    /// change: the change date of the file moves.
    func testAThrowAfterAChangeWithTheSameSizeAndDateIsAnUnknownOutcome() throws {
        let f = try fixture()
        var info = stat()
        XCTAssertEqual(stat(f.url.path, &info), 0)
        let mtime = info.st_mtimespec
        store.versionSystem.replace = { _, url in
            try "OLDER".write(to: url, atomically: false, encoding: .utf8)
            var times = [timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)), mtime]
            XCTAssertEqual(utimensat(AT_FDCWD, url.path, &times, 0), 0)
            throw ScriptFailure()
        }
        XCTAssertEqual(try store.item(at: f.path).modified?.text, f.token)
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(try store.item(at: f.path).modified?.text, f.token, "the date did not move")
    }

    /// N7. A state that cannot be read after the throw is not proof of an
    /// unchanged file.
    func testAThrowThatLeavesNoReadableFileIsAnUnknownOutcome() throws {
        let f = try fixture()
        store.versionSystem.replace = { _, url in
            try FileManager.default.removeItem(at: url)
            throw ScriptFailure()
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
    }

    /// N9. The replace returns without an error and the file did not change.
    /// The restore never reports a success, and it never waits for an upload.
    func testAReplaceThatReturnsAndChangesNothingIsAnUnknownOutcome() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: true) }
        useUpload(script)
        store.versionSystem.replace = { _, _ in }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
        XCTAssertEqual(script.count, 0, "no upload wait for a file that did not change")
    }

    /// N9. The replace returns without an error and the file cannot be read
    /// afterwards. A state that cannot be read never proves a success.
    /// The upload wait never runs for it: without the check, a later read of
    /// the item would give the same error, but only after a wait.
    func testAReplaceThatReturnsAndLeavesNoReadableFileIsAnUnknownOutcome() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: true) }
        useUpload(script)
        store.versionSystem.replace = { _, url in
            try FileManager.default.removeItem(at: url)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(script.count, 0, "no upload wait for a file that cannot be read")
    }

    /// R3-1. The replace returns without an error and without the text of the
    /// version. Only an extended attribute changed, as Spotlight or a
    /// quarantine tag does. The change date moves, and the content does not.
    /// The change date alone never proves a restore: the outcome is unknown.
    func testAReplaceThatReturnsAfterOnlyAnAttributeChangeIsAnUnknownOutcome() throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: true) }
        useUpload(script)
        store.versionSystem.replace = { _, url in
            XCTAssertEqual(setxattr(url.path, "com.icloud-mcp.test", "x", 1, 0, 0), 0)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
        XCTAssertEqual(script.count, 0, "no upload wait for a file whose text did not change")
    }

    /// R3-1. The replace returns, the size and the date are as before, and the
    /// bytes differ from the version. The change date moved. The content
    /// signals are equal, so the bytes decide: unknown.
    func testAReplaceThatReturnsWithOtherBytesOfTheSameSizeAndDateIsAnUnknownOutcome() throws {
        let source = root.appendingPathComponent("same-size-source.txt")
        try "OLDER".write(to: source, atomically: true, encoding: .utf8)
        let f = try fixture(versionSource: source)
        var info = stat()
        XCTAssertEqual(stat(f.url.path, &info), 0)
        let mtime = info.st_mtimespec
        store.versionSystem.replace = { _, url in
            try "OTHER".write(to: url, atomically: false, encoding: .utf8)
            var times = [timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)), mtime]
            XCTAssertEqual(utimensat(AT_FDCWD, url.path, &times, 0), 0)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
    }

    /// R3-1, no false alarm. The version has the size of the file, and the
    /// replace keeps the date of the file. The inode, the size, and the date
    /// are equal, so the bytes decide, and they equal the version: success.
    func testAReplaceThatReturnsTheTextOfTheVersionWithTheSameSizeAndDateIsASuccess() throws {
        let source = root.appendingPathComponent("same-size-source.txt")
        try "OLDER".write(to: source, atomically: true, encoding: .utf8)
        let f = try fixture(versionSource: source)
        var info = stat()
        XCTAssertEqual(stat(f.url.path, &info), 0)
        let mtime = info.st_mtimespec
        store.versionSystem.replace = { _, url in
            try "OLDER".write(to: url, atomically: false, encoding: .utf8)
            var times = [timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)), mtime]
            XCTAssertEqual(utimensat(AT_FDCWD, url.path, &times, 0), 0)
        }
        let result = try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )
        XCTAssertEqual(result.item.modified?.text, f.token, "the date equals the date before")
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLDER")
    }

    /// A return proves nothing by itself. A change of the inode, the size, or
    /// the modification date shows a write, not the text of the version, so
    /// other bytes are an unknown outcome and the upload wait never runs. Each
    /// test moves exactly one of the three signs.
    private func aReturnedReplaceWithOtherBytesIsUnknown(
        _ change: @escaping (URL, timespec) throws -> Void
    ) throws {
        let f = try fixture()
        let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: true) }
        useUpload(script)
        var info = stat()
        XCTAssertEqual(stat(f.url.path, &info), 0)
        let mtime = info.st_mtimespec
        store.versionSystem.replace = { _, url in try change(url, mtime) }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(script.count, 0, "no upload wait for a text that is not the version")
    }

    private func keepTheDate(_ url: URL, _ mtime: timespec) {
        var times = [timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)), mtime]
        XCTAssertEqual(utimensat(AT_FDCWD, url.path, &times, 0), 0)
    }

    func testAReturnedReplaceThatOnlyMovesTheInodeIsAnUnknownOutcome() throws {
        try aReturnedReplaceWithOtherBytesIsUnknown { url, mtime in
            try "OTHER".write(to: url, atomically: true, encoding: .utf8)
            self.keepTheDate(url, mtime)
        }
    }

    func testAReturnedReplaceThatOnlyMovesTheSizeIsAnUnknownOutcome() throws {
        try aReturnedReplaceWithOtherBytesIsUnknown { url, mtime in
            try "OTHERS".write(to: url, atomically: false, encoding: .utf8)
            self.keepTheDate(url, mtime)
        }
    }

    func testAReturnedReplaceThatOnlyMovesTheModificationDateIsAnUnknownOutcome() throws {
        try aReturnedReplaceWithOtherBytesIsUnknown { url, mtime in
            var times = [
                timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)),
                timespec(tv_sec: mtime.tv_sec - 100, tv_nsec: mtime.tv_nsec),
            ]
            XCTAssertEqual(utimensat(AT_FDCWD, url.path, &times, 0), 0)
        }
    }

    /// The read-back covers the whole file, past the first chunk. Only the
    /// last byte of a 3 MiB text differs here.
    func testTheReadBackComparesTheWholeFile() throws {
        let text = String(repeating: "v", count: 3 * 1024 * 1024)
        let source = root.appendingPathComponent("large-source.txt")
        try text.write(to: source, atomically: true, encoding: .utf8)
        let f = try fixture(versionSource: source)
        store.versionSystem.replace = { _, url in
            try (String(text.dropLast()) + "x").write(to: url, atomically: false, encoding: .utf8)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        store.versionSystem.replace = VersionSystem().replace
        let token = try XCTUnwrap(try store.item(at: f.path).modified?.text)
        let result = try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: token, uploadWait: 1
        )
        XCTAssertEqual(result.bytes, text.utf8.count)
    }

    /// A writer without a file coordination changes the file after the compare
    /// read it. The equal bytes are then old, so the restore never says that the
    /// file holds the version. Each case moves one value only.
    func testAChangeDuringTheReadBackIsAnUnknownOutcome() throws {
        let cases: [(String, (URL, timespec) throws -> Void)] = [
            ("in place, new date", { url, _ in try "XXX".write(to: url, atomically: false, encoding: .utf8) }),
            ("inode", { url, mtime in
                try "XXX".write(to: url, atomically: true, encoding: .utf8)
                self.keepTheDate(url, mtime)
            }),
            ("size", { url, mtime in
                try "XXXX".write(to: url, atomically: false, encoding: .utf8)
                self.keepTheDate(url, mtime)
            }),
            ("gone", { url, _ in try FileManager.default.removeItem(at: url) }),
        ]
        for (name, change) in cases {
            let f = try fixture()
            let script = UploadScript { _ in UploadState(isUbiquitousItem: true, isUploaded: true) }
            useUpload(script)
            store.versionSystem.sameContent = { file, version in
                let same = try FileDriveStore.sameContent(file, version)
                XCTAssertTrue(same, name)
                var info = stat()
                XCTAssertEqual(lstat(file.path, &info), 0)
                try change(file, info.st_mtimespec)
                return same
            }
            XCTAssertThrowsError(try store.restoreVersion(
                at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
            ), name) {
                XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown, name)
            }
            XCTAssertEqual(script.count, 0, "no upload wait for a file that changed: \(name)")
            try? FileManager.default.removeItem(at: f.url)
        }
    }

    /// An attribute change moves the change date and not the text, so it does
    /// not hide a restore that worked.
    func testAnAttributeChangeDuringTheReadBackIsASuccess() throws {
        let f = try fixture()
        store.versionSystem.sameContent = { file, version in
            XCTAssertEqual(setxattr(file.path, "com.icloud-mcp.test", "x", 1, 0, 0), 0)
            return try FileDriveStore.sameContent(file, version)
        }
        XCTAssertNoThrow(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1))
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    /// The read-back of a large file stops when the server abandons the work.
    func testTheReadBackStopsOnACancel() throws {
        let url = root.appendingPathComponent("same.txt")
        try "same".write(to: url, atomically: true, encoding: .utf8)
        XCTAssertTrue(try FileDriveStore.sameContent(url, url))
        let cancellation = WorkCancellation()
        cancellation.cancel()
        XCTAssertThrowsError(try cancellation.run { try FileDriveStore.sameContent(url, url) }) {
            XCTAssertEqual(($0 as? HelperError)?.reason, ErrorReason.workTimeout)
        }
    }

    /// Another writer changes the file while the helper waits for the upload
    /// state. The read-back is then older than the file, so the result never
    /// says that the file holds the restored text.
    func testAChangeDuringTheUploadWaitIsAnUnknownOutcome() throws {
        let f = try fixture()
        store.versionSystem.uploadState = { [url = f.url] _ in
            try "NEWEST".write(to: url, atomically: true, encoding: .utf8)
            return UploadState(isUbiquitousItem: true, isUploaded: true)
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWEST")
    }

    /// R3-2. A throw keeps the change date in the comparison. An attribute
    /// change before the throw is a sign of a write: unknown, never a plain
    /// failure that invites a retry.
    func testAThrowAfterOnlyAnAttributeChangeIsAnUnknownOutcome() throws {
        let f = try fixture()
        store.versionSystem.replace = { _, url in
            XCTAssertEqual(setxattr(url.path, "com.icloud-mcp.test", "x", 1, 0, 0), 0)
            throw ScriptFailure()
        }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .restoreResultUnknown)
        }
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
    }

    private func restoreOfAVersionWithTheSameText(
        replace: @escaping (NSFileVersion, URL) throws -> Void
    ) throws {
        let source = root.appendingPathComponent("same-source.txt")
        try "NEWER".write(to: source, atomically: true, encoding: .utf8)
        let f = try fixture(versionSource: source)
        store.versionSystem.replace = replace
        let result = try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )
        XCTAssertEqual(result.item.path, "/a.txt")
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
    }

    /// N9, no false alarm. The version holds the text that the file holds
    /// already. A replace that has nothing to change is a success.
    func testARestoreOfAVersionWithTheSameTextIsASuccessWhenTheReplaceChangesNothing() throws {
        try restoreOfAVersionWithTheSameText { _, _ in }
    }

    func testARestoreOfAVersionWithTheSameTextIsASuccessWithTheRealReplace() throws {
        try restoreOfAVersionWithTheSameText(replace: VersionSystem().replace)
    }

    /// N9, no false alarm. A restore that lands the text of the version with
    /// the modification date that the file had before is a success: the text
    /// changed.
    func testARestoreThatKeepsTheDateOfTheFileIsASuccess() throws {
        let f = try fixture()
        var info = stat()
        XCTAssertEqual(stat(f.url.path, &info), 0)
        let mtime = info.st_mtimespec
        store.versionSystem.replace = { version, url in
            try Data(contentsOf: version.url).write(to: url)
            var times = [timespec(tv_sec: 0, tv_nsec: Int(UTIME_OMIT)), mtime]
            XCTAssertEqual(utimensat(AT_FDCWD, url.path, &times, 0), 0)
        }
        let result = try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )
        XCTAssertEqual(result.item.modified?.text, f.token, "the date equals the date before")
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    /// N3. The production default of the replace is the system call: it puts
    /// the text of the version into the file.
    func testTheDefaultReplaceRestoresTheTextOfTheVersion() throws {
        let f = try fixture()
        let version = try otherVersion(of: f)
        try VersionSystem().replace(version, f.url)
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
    }

    /// R3-3. The production default of the replace keeps the version in the
    /// version store, so the user can go back. A call with `.byMoving` moves
    /// the version out of the store. The test runs the whole restore with the
    /// real call and counts the versions before and after.
    func testTheDefaultReplaceKeepsTheRestoredVersionInTheVersionStore() throws {
        let f = try fixture()
        let before = NSFileVersion.otherVersionsOfItem(at: f.url)?.count ?? -1
        XCTAssertGreaterThan(before, 0)
        let listedBefore = try store.versions(at: f.path, limit: 50).versions.filter { !$0.current }.map(\.versionID)
        XCTAssertTrue(listedBefore.contains(f.versionID))
        _ = try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "OLD")
        let after = NSFileVersion.otherVersionsOfItem(at: f.url)?.count ?? -1
        XCTAssertGreaterThanOrEqual(after, before, "the restore consumed a version")
        let listedAfter = try store.versions(at: f.path, limit: 50).versions.filter { !$0.current }.map(\.versionID)
        XCTAssertTrue(listedAfter.contains(f.versionID), "the restored version is no longer listed")
    }

    // MARK: - N1, N2, N4, N5, N6: the refusal order and the production defaults

    /// N1. A conflict version is refused before any download, even when the
    /// body is not on this Mac. The count of download requests stays 0.
    func testAConflictVersionIsRefusedBeforeAnyDownload() throws {
        let f = try fixture()
        var downloads = 0
        var writes = 0
        store.versionSystem.hasLocalContents = { _ in false }
        store.versionSystem.isConflict = { _ in true }
        store.versionSystem.startDownload = { _ in downloads += 1 }
        store.versionSystem.downloadWaitSeconds = 0.2
        store.versionSystem.pollIntervalSeconds = 0.02
        store.writeCheckHook = { writes += 1 }
        XCTAssertThrowsError(try store.restoreVersion(
            at: f.path, versionID: f.versionID, ifModified: f.token, uploadWait: 1
        )) {
            XCTAssertEqual($0 as? DriveStoreError, .versionIsConflict)
        }
        XCTAssertEqual(downloads, 0, "no download for a version that the restore refuses")
        XCTAssertEqual(writes, 0)
        XCTAssertEqual(try String(contentsOf: f.url, encoding: .utf8), "NEWER")
    }

    /// N6. The production default of the download request is the system call.
    /// A file outside iCloud is no ubiquitous item, so the system refuses the
    /// request. A default that does nothing would not throw.
    func testTheDefaultDownloadRequestIsRefusedForAFileOutsideICloud() throws {
        let f = try fixture()
        XCTAssertThrowsError(try VersionSystem().startDownload(f.url))
        // With the default request, a version that is not local ends at once
        // as not downloaded, and the file stays as it was.
        store.versionSystem.hasLocalContents = { _ in false }
        store.versionSystem.downloadWaitSeconds = 30
        store.versionSystem.pollIntervalSeconds = 0.02
        let started = Date()
        XCTAssertThrowsError(try store.versionText(at: f.path, versionID: f.versionID, maxBytes: 100)) {
            XCTAssertEqual($0 as? DriveStoreError, .notDownloaded)
        }
        XCTAssertLessThan(Date().timeIntervalSince(started), 5, "the request failed, so the wait never ran")
    }

    /// N2, N4, N5. The defaults that a plain local file shows. A version that
    /// `addOfItem` makes is local and not a conflict, and the upload state of a
    /// file outside iCloud has no value. A plain local file cannot tell a
    /// default of `hasLocalContents` that is always true, a default of
    /// `isConflict` that is always false, or a stale cache in the default
    /// upload state from the system call. `VersionSystemDefaultsTests` pins
    /// those three with runtime techniques. This test pins what a local file
    /// shows.
    func testTheDefaultsAreTheSystemCallsWhereALocalFileShowsThem() throws {
        let f = try fixture()
        let version = try otherVersion(of: f)
        let real = VersionSystem()
        XCTAssertEqual(real.hasLocalContents(version), version.hasLocalContents)
        XCTAssertTrue(real.hasLocalContents(version))
        XCTAssertEqual(real.isConflict(version), version.isConflict)
        XCTAssertFalse(real.isConflict(version))
        let handle = try real.openBody(f.url)
        defer { try? handle.close() }
        XCTAssertEqual(try handle.readToEnd(), Data("NEWER".utf8))
        XCTAssertThrowsError(try real.openBody(root.appendingPathComponent("missing.txt")))
        XCTAssertEqual(real.downloadWaitSeconds, FileDriveStore.versionDownloadWaitSeconds)
        XCTAssertEqual(real.pollIntervalSeconds, FileDriveStore.pollIntervalSeconds)
        let first = try real.uploadState(f.url)
        try "TOUCHED".write(to: f.url, atomically: false, encoding: .utf8)
        let second = try real.uploadState(f.url)
        XCTAssertEqual(first, second)
        XCTAssertNotEqual(first.isUbiquitousItem, true)
    }
}
