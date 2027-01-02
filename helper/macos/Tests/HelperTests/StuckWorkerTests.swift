import Darwin
import Foundation
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore

/// A Drive store whose calls never return until the test releases them. It
/// ignores every cancellation, so it stands for a file coordination that
/// macOS never ends.
final class HangingDriveStore: DriveStore, @unchecked Sendable {
    private let gate = DispatchSemaphore(value: 0)
    private let lock = NSLock()
    private var entered = 0

    /// Releases every blocked call. Tests call it in their cleanup.
    func release() {
        for _ in 0..<64 { gate.signal() }
    }

    var calls: Int {
        lock.lock()
        defer { lock.unlock() }
        return entered
    }

    private func hang() {
        lock.lock()
        entered += 1
        lock.unlock()
        gate.wait()
    }

    func isRootAvailable() -> Bool { true }
    func requestRootAccess() -> Bool { true }

    func items(at path: DrivePath, limit: Int, after: String?) throws -> [DriveItem] {
        hang()
        return []
    }

    func search(_ query: DriveSearchQuery) throws -> DriveSearchPage {
        hang()
        return DriveSearchPage(items: [], nextAfter: nil, skipped: 0)
    }

    func item(at path: DrivePath) throws -> DriveItem {
        hang()
        throw DriveStoreError.notFound
    }

    func text(at path: DrivePath, maxBytes: Int) throws -> DriveText {
        hang()
        throw DriveStoreError.notFound
    }

    func createFolder(at path: DrivePath) throws -> DriveItem {
        hang()
        throw DriveStoreError.notFound
    }

    func writeFile(at path: DrivePath, content: String, ifModified: String?) throws -> DriveItem {
        hang()
        throw DriveStoreError.notFound
    }

    func move(from: DrivePath, to: DrivePath) throws -> DriveItem {
        hang()
        throw DriveStoreError.notFound
    }

    func remove(at path: DrivePath, recursive: Bool) throws {
        hang()
    }

    func download(at path: DrivePath) throws -> DriveItem {
        hang()
        throw DriveStoreError.notFound
    }

    func evict(at path: DrivePath) throws -> DriveItem {
        hang()
        throw DriveStoreError.notFound
    }

    func versions(at path: DrivePath, limit: Int) throws -> DriveVersionList {
        hang()
        throw DriveStoreError.notFound
    }

    func versionText(at path: DrivePath, versionID: String, maxBytes: Int) throws -> DriveText {
        hang()
        throw DriveStoreError.notFound
    }

    func restoreVersion(
        at path: DrivePath, versionID: String, ifModified: String, uploadWait: TimeInterval
    ) throws -> DriveRestore {
        hang()
        throw DriveStoreError.notFound
    }
}

/// Holds a coordinated write on one URL until the test releases it, so a
/// coordinated access of the helper to the same URL blocks.
final class CoordinationHolder: @unchecked Sendable {
    private let held = DispatchSemaphore(value: 0)
    private let gate = DispatchSemaphore(value: 0)
    private let done = DispatchSemaphore(value: 0)

    init(_ url: URL) {
        Thread.detachNewThread { [self] in
            let coordinator = NSFileCoordinator(filePresenter: nil)
            var error: NSError?
            coordinator.coordinate(writingItemAt: url, options: [], error: &error) { _ in
                self.held.signal()
                self.gate.wait()
            }
            self.done.signal()
        }
    }

    func waitUntilHeld() -> Bool {
        held.wait(timeout: .now() + 5) == .success
    }

    private let lock = NSLock()
    private var released = false

    /// Ends the coordination once. A second call does nothing.
    func release() {
        lock.lock()
        let first = !released
        released = true
        lock.unlock()
        guard first else { return }
        gate.signal()
        _ = done.wait(timeout: .now() + 5)
    }
}

private let driveContext = DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)

final class StuckWorkerTests: XCTestCase {
    private var directory = ""
    private var root: URL!
    private var cleanups: [() -> Void] = []

    override func setUpWithError() throws {
        directory = try makeSocketDirectory()
        root = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("drive-stuck-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        for cleanup in cleanups.reversed() { cleanup() }
        cleanups = []
        try? FileManager.default.removeItem(atPath: directory)
        try? FileManager.default.removeItem(at: root)
    }

    private func writeLine(_ path: String, _ content: String) -> Data {
        requestLine(
            domain: DriveDomain.domainName,
            op: "write_file",
            args: "{\"path\":\"\(path)\",\"content\":\(quotedArgument(content))}"
        )
    }

    /// The Drive domain passes the abandon signal to its router, so a request
    /// that the server abandoned never reaches the store.
    func testDriveDomainSkipsAnAbandonedRequest() throws {
        let store = FakeDriveStore()
        let domain = DriveDomain(store: store, context: driveContext)
        let requests: [(RequestOp, JSONObject)] = [
            (.writeFile, object([("path", .string("/a.txt")), ("content", .string("x"))])),
            (.createFolder, object([("path", .string("/Folder"))])),
            (.moveItem, object([("from", .string("/a.txt")), ("to", .string("/b.txt"))])),
            (.delete, object([("path", .string("/a.txt")), ("confirm_name", .string("a.txt"))])),
            (.readFile, object([("path", .string("/a.txt"))])),
            (.listItems, object([])),
        ]
        for (op, args) in requests {
            let request = Request(token: testToken, domain: DriveDomain.domainName, op: op, args: args)
            XCTAssertThrowsError(try domain.handle(request, abandoned: { true }), "\(op)") { error in
                XCTAssertEqual((error as? HelperError)?.code, .timeout, "\(op)")
                XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.workTimeout, "\(op)")
            }
        }
        XCTAssertTrue(store.calls.isEmpty, "\(store.calls)")
    }

    /// The store checks the cancellation inside the coordination block, so a
    /// write that the server abandoned changes nothing.
    func testFileStoreSkipsACancelledCoordination() throws {
        let store = FileDriveStore(root: root)
        let cancellation = WorkCancellation()
        cancellation.cancel()
        let path = try DrivePath.parse("/late.txt")
        XCTAssertThrowsError(try cancellation.run { try store.writeFile(at: path, content: "late", ifModified: nil) }) { error in
            XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.workTimeout)
        }
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("late.txt").path))
        // Without a cancellation the same write runs.
        XCTAssertNoThrow(try store.writeFile(at: path, content: "now", ifModified: nil))
    }

    /// A Drive write that blocks on a file coordination past its budget
    /// releases the write slot: the server cancels the coordinator, so the
    /// next write runs instead of failing with busy. The cancelled write
    /// never runs later.
    func testBlockedDriveWriteReleasesTheWriteSlot() throws {
        let store = FileDriveStore(root: root)
        let blocked = root.appendingPathComponent("blocked.txt")
        let holder = CoordinationHolder(blocked)
        cleanups.append { holder.release() }
        XCTAssertTrue(holder.waitUntilHeld())

        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store)) { config in
            config.workTimeout = 0.3
            config.lateWorkerCeiling = 1000
        }
        cleanups.append { running.shutdown() }

        let first = parseResponse(try exchange(running.path, writeLine("/blocked.txt", "late"))) ?? .null
        XCTAssertEqual(field(first, "error", "code"), .string("timeout"))
        XCTAssertEqual(field(first, "error", "reason"), .string(ErrorReason.workTimeout))

        // The coordination of the test still holds the file. The next write
        // goes to another file and must not see busy.
        var second: JSONValue = .null
        let deadline = Date().addingTimeInterval(3)
        repeat {
            second = parseResponse(try exchange(running.path, writeLine("/other.txt", "now"))) ?? .null
            if field(second, "error", "reason") != .string(ErrorReason.busy) { break }
            Thread.sleep(forTimeInterval: 0.05)
        } while Date() < deadline
        XCTAssertEqual(field(second, "ok"), .bool(true), "\(second)")

        // The abandoned write never runs, even after the other coordination
        // ends.
        holder.release()
        Thread.sleep(forTimeInterval: 0.5)
        XCTAssertFalse(FileManager.default.fileExists(atPath: blocked.path))
    }

    /// A store that never returns: the helper stops at the ceiling, removes
    /// its socket, and reports the distinct stop, so the client starts a new
    /// helper on the next request.
    func testStoreThatNeverReturnsStopsTheHelperAtTheCeiling() throws {
        let store = HangingDriveStore()
        cleanups.append { store.release() }
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store)) { config in
            config.workTimeout = 0.2
            config.lateWorkerCeiling = 3
        }
        // The run loop returns by itself; stop() covers a failed test.
        cleanups.append { running.server.stop() }

        let started = Date()
        let response = parseResponse(try exchange(running.path, writeLine("/a.txt", "x"))) ?? .null
        XCTAssertEqual(field(response, "error", "code"), .string("timeout"))
        XCTAssertEqual(field(response, "error", "reason"), .string(ErrorReason.workTimeout))

        XCTAssertEqual(running.wait(5), .stuckWorker)
        // The ceiling is three budgets; the poll step of the run loop adds
        // at most a quarter second.
        XCTAssertLessThan(Date().timeIntervalSince(started), 2)
        var info = stat()
        XCTAssertNotEqual(lstat(running.path, &info), 0)
        XCTAssertFalse(SocketServer.isLive(running.path))
        XCTAssertEqual(ServerStop.stuckWorker.exitStatus, 4)
        XCTAssertEqual(ServerStop.idle.exitStatus, 0)
        // The write ran once and was never repeated.
        XCTAssertEqual(store.calls, 1)
    }

    /// Late workers that fill every connection slot stop the helper at once.
    func testLateWorkersThatFillEverySlotStopTheHelper() throws {
        let store = HangingDriveStore()
        cleanups.append { store.release() }
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store)) { config in
            config.workTimeout = 0.2
            config.lateWorkerCeiling = 1000
            config.maxConnections = 2
        }
        // The run loop returns by itself; stop() covers a failed test.
        cleanups.append { running.server.stop() }

        let group = DispatchGroup()
        for _ in 0..<2 {
            group.enter()
            Thread.detachNewThread {
                let line = requestLine(domain: DriveDomain.domainName, op: "list_items", args: "{}")
                _ = try? exchange(running.path, line)
                group.leave()
            }
        }
        XCTAssertEqual(group.wait(timeout: .now() + 5), .success)
        XCTAssertEqual(running.wait(3), .stuckWorker)
        XCTAssertFalse(SocketServer.isLive(running.path))
    }

    /// One late read below the ceiling does not stop the helper.
    func testOneLateWorkerBelowTheCeilingKeepsServing() throws {
        let store = HangingDriveStore()
        cleanups.append { store.release() }
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store)) { config in
            config.workTimeout = 0.2
            config.lateWorkerCeiling = 1000
        }
        cleanups.append { running.shutdown() }
        let line = requestLine(domain: DriveDomain.domainName, op: "list_items", args: "{}")
        let late = parseResponse(try exchange(running.path, line)) ?? .null
        XCTAssertEqual(field(late, "error", "code"), .string("timeout"))
        XCTAssertNil(running.wait(0.5))
        let status = parseResponse(try exchange(running.path, requestLine(op: "status"))) ?? .null
        XCTAssertEqual(field(status, "ok"), .bool(true))
    }
}
