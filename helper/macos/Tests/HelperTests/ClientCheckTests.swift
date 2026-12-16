import Darwin
import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

/// The helper checks the code signature of its client before the token.
final class ClientCheckTests: XCTestCase {
    private var directory = ""

    override func setUpWithError() throws {
        directory = try makeSocketDirectory()
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(atPath: directory)
    }

    /// The real audit token check accepts this process with its own
    /// designated requirement.
    func testMatchingSignatureGetsAReply() throws {
        let running = try RunningServer(directory: directory)
        defer { running.shutdown() }
        let response = parseResponse(try exchange(running.path, requestLine(op: "status"))) ?? .null
        XCTAssertEqual(field(response, "ok"), .bool(true))
    }

    /// The release requirement names the signed icloud-mcp binary. The test
    /// process is not that binary, so the real check closes the connection
    /// without a reply, also for request_access and before any store work.
    func testReleaseRequirementRefusesThisProcessWithoutReply() throws {
        let store = FakeStore()
        let running = try RunningServer(
            directory: directory,
            store: store,
            verifier: CodeRequirementVerifier(requirement: ClientRequirement.release)
        )
        defer { running.shutdown() }
        for line in [
            requestLine(op: "status"),
            requestLine(op: "request_access"),
            requestLine(op: "create", args: "{\"list_id\":\"L1\",\"title\":\"x\"}"),
        ] {
            XCTAssertTrue(try exchange(running.path, line).isEmpty)
        }
        XCTAssertEqual(store.writes, 0)
    }

    /// An injected verifier that refuses the client: no reply for a good
    /// token, a bad token, or request_access, so a foreign client learns
    /// nothing, not even bad_token.
    func testNonMatchingClientGetsNoReply() throws {
        let verifier = RejectingVerifier()
        let store = FakeStore()
        let running = try RunningServer(directory: directory, store: store, verifier: verifier)
        defer { running.shutdown() }
        let lines = [
            requestLine(op: "status"),
            requestLine(token: otherToken, op: "list_lists"),
            requestLine(op: "request_access"),
            requestLine(op: "create", args: "{\"list_id\":\"L1\",\"title\":\"x\"}"),
        ]
        for line in lines {
            XCTAssertTrue(try exchange(running.path, line).isEmpty)
        }
        XCTAssertEqual(verifier.checks, lines.count)
        XCTAssertEqual(store.writes, 0)
    }

    func testAnInvalidRequirementRefusesEveryClient() throws {
        let running = try RunningServer(
            directory: directory,
            verifier: CodeRequirementVerifier(requirement: "not a requirement (")
        )
        defer { running.shutdown() }
        XCTAssertTrue(try exchange(running.path, requestLine(op: "status")).isEmpty)
    }

    func testRequirements() {
        XCTAssertEqual(
            ClientRequirement.release,
            "identifier \"io.github.thomascrouzet.icloud-mcp\" and anchor apple generic and certificate leaf[subject.OU] = \"7LJSG2GM3X\" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists"
        )
        let hash = "0123456789abcdef0123456789abcdef01234567"
        XCTAssertEqual(ClientRequirement.development(cdhash: hash), "cdhash H\"\(hash)\"")
        for bad in ["", String(hash.dropLast()), hash.uppercased(), hash + "0", String(hash.dropLast(2)) + "\" "] {
            XCTAssertNil(ClientRequirement.development(cdhash: bad), bad)
        }
    }
}

/// Late workers: a worker that outlives its budget still counts.
final class LateWorkerTests: XCTestCase {
    private var directory = ""

    override func setUpWithError() throws {
        directory = try makeSocketDirectory()
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(atPath: directory)
    }

    private let createLine = requestLine(op: "create", args: "{\"list_id\":\"L1\",\"title\":\"x\"}")

    /// While a timed-out create still runs, a new write gets
    /// unavailable/busy at once instead of a wait on the serial queue. Reads
    /// still work. After the late create ends, writes work again.
    func testTimedOutMutationRefusesNewMutations() throws {
        let store = FakeStore()
        store.createDelay = 1.0
        let running = try RunningServer(directory: directory, store: store) { config in
            config.workTimeout = 0.2
        }
        defer { running.shutdown() }
        let first = parseResponse(try exchange(running.path, createLine)) ?? .null
        XCTAssertEqual(field(first, "error", "reason"), .string(ErrorReason.workTimeout))

        let started = Date()
        for line in [
            createLine,
            requestLine(op: "update", args: "{\"id\":\"R1\",\"if_last_modified\":\"\(seededToken)\",\"title\":\"y\"}"),
            requestLine(op: "delete", args: "{\"id\":\"R1\",\"if_last_modified\":\"\(seededToken)\"}"),
        ] {
            let refused = parseResponse(try exchange(running.path, line)) ?? .null
            XCTAssertEqual(field(refused, "error", "code"), .string("unavailable"))
            XCTAssertEqual(field(refused, "error", "reason"), .string(ErrorReason.busy))
        }
        XCTAssertLessThan(Date().timeIntervalSince(started), 0.6)
        let read = parseResponse(try exchange(running.path, requestLine(op: "list_lists"))) ?? .null
        XCTAssertEqual(field(read, "ok"), .bool(true))

        Thread.sleep(forTimeInterval: 1.2)
        XCTAssertEqual(store.writes, 1)
        store.createDelay = 0
        let later = parseResponse(try exchange(running.path, createLine)) ?? .null
        XCTAssertEqual(field(later, "ok"), .bool(true))
        XCTAssertEqual(store.writes, 2)
    }

    /// Two writes at the same time: while write A runs (within its budget),
    /// write B gets unavailable/busy at once and never reaches the store.
    func testConcurrentWriteGetsBusyAndNeverWrites() throws {
        let store = FakeStore()
        store.seed(reminder("R9", title: "seed", lastModified: seededDate))
        store.createDelay = 0.8
        let running = try RunningServer(directory: directory, store: store) { config in
            config.workTimeout = 5
        }
        defer { running.shutdown() }
        let firstDone = DispatchSemaphore(value: 0)
        let firstReply = ResultBox()
        let path = running.path
        let line = createLine
        DispatchQueue.global().async {
            if let data = try? exchange(path, line), let value = parseResponse(data) {
                firstReply.set(value)
            }
            firstDone.signal()
        }
        Thread.sleep(forTimeInterval: 0.3)
        let started = Date()
        for line in [
            createLine,
            requestLine(op: "update", args: "{\"id\":\"R9\",\"if_last_modified\":\"\(seededToken)\",\"title\":\"y\"}"),
            requestLine(op: "delete", args: "{\"id\":\"R9\",\"if_last_modified\":\"\(seededToken)\"}"),
        ] {
            let refused = parseResponse(try exchange(running.path, line)) ?? .null
            XCTAssertEqual(field(refused, "error", "code"), .string("unavailable"))
            XCTAssertEqual(field(refused, "error", "reason"), .string(ErrorReason.busy))
        }
        XCTAssertLessThan(Date().timeIntervalSince(started), 0.4)
        XCTAssertEqual(firstDone.wait(timeout: .now() + 5), .success)
        XCTAssertEqual(field(firstReply.get() ?? .null, "ok"), .bool(true))
        Thread.sleep(forTimeInterval: 0.3)
        XCTAssertEqual(store.writes, 1)
        XCTAssertEqual(store.item("R9")?.title, "seed")

        store.createDelay = 0
        let later = parseResponse(try exchange(running.path, createLine)) ?? .null
        XCTAssertEqual(field(later, "ok"), .bool(true))
        XCTAssertEqual(store.writes, 2)
    }

    /// A write that times out before it reaches the write queue does no
    /// work when the queue reaches it: its client already got a timeout.
    func testAbandonedWriteDoesNoWorkAtTheQueue() throws {
        let store = FakeStore()
        store.accessDelay = 0.6
        let running = try RunningServer(directory: directory, store: store) { config in
            config.workTimeout = 0.2
        }
        defer { running.shutdown() }
        let first = parseResponse(try exchange(running.path, createLine)) ?? .null
        XCTAssertEqual(field(first, "error", "reason"), .string(ErrorReason.workTimeout))
        Thread.sleep(forTimeInterval: 1.0)
        XCTAssertEqual(store.writes, 0)

        store.accessDelay = 0
        let later = parseResponse(try exchange(running.path, createLine)) ?? .null
        XCTAssertEqual(field(later, "ok"), .bool(true))
        XCTAssertEqual(store.writes, 1)
    }

    /// A late worker holds a connection slot until it returns. The ceiling
    /// is high here, so the late worker does not stop the helper.
    func testLateWorkerCountsTowardMaxConnections() throws {
        let store = FakeStore()
        store.workDelay = 1.0
        let running = try RunningServer(directory: directory, store: store) { config in
            config.workTimeout = 0.2
            config.maxConnections = 2
            config.lateWorkerCeiling = 1000
        }
        defer { running.shutdown() }
        let first = parseResponse(try exchange(running.path, requestLine(op: "list_lists"))) ?? .null
        XCTAssertEqual(field(first, "error", "reason"), .string(ErrorReason.workTimeout))
        // A silent connection takes the second slot: the late worker and it
        // fill both, so the next connection closes without a reply.
        let silent = socket(AF_UNIX, SOCK_STREAM, 0)
        defer { close(silent) }
        var address = try SocketAddress.make(running.path)
        let connected = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { raw in
                connect(silent, raw, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        XCTAssertEqual(connected, 0)
        Thread.sleep(forTimeInterval: 0.1)
        XCTAssertTrue(try exchange(running.path, requestLine(op: "status")).isEmpty)
        Thread.sleep(forTimeInterval: 1.2)
        let later = parseResponse(try exchange(running.path, requestLine(op: "status"))) ?? .null
        XCTAssertEqual(field(later, "ok"), .bool(true))
    }

    /// The helper does not take its idle exit while a late worker runs.
    func testLateWorkerDelaysTheIdleExit() throws {
        let store = FakeStore()
        store.workDelay = 1.2
        let running = try RunningServer(directory: directory, store: store) { config in
            config.workTimeout = 0.1
            config.idleInterval = 0.3
            config.lateWorkerCeiling = 1000
        }
        let first = parseResponse(try exchange(running.path, requestLine(op: "list_lists"))) ?? .null
        XCTAssertEqual(field(first, "error", "reason"), .string(ErrorReason.workTimeout))
        XCTAssertNil(running.wait(0.7))
        XCTAssertEqual(running.wait(5), .idle)
    }
}
