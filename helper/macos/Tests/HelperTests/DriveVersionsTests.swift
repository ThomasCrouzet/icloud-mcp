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
}
