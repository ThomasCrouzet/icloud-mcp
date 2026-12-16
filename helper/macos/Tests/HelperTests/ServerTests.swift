import Darwin
import Foundation
import XCTest
@testable import DriveDomain
@testable import HelperCore
@testable import RemindersDomain

/// Runs a server on a background thread and records how it stopped.
final class RunningServer: @unchecked Sendable {
    let server: SocketServer
    let path: String
    private let lock = NSLock()
    private var stop: ServerStop?
    private let finished = DispatchSemaphore(value: 0)

    init(
        directory: String,
        store: FakeStore = FakeStore(),
        registry: DomainRegistry? = nil,
        verifier: any ClientVerifying = CodeRequirementVerifier(requirement: selfRequirement),
        configure: (inout ServerConfig) -> Void = { _ in }
    ) throws {
        path = directory + "/helper.sock"
        var config = ServerConfig(socketPath: path, token: testToken, idleInterval: 30)
        configure(&config)
        server = SocketServer(
            config: config,
            handler: DomainRouter(registry: registry ?? makeRegistry(store)),
            verifier: verifier
        )
        try server.bind()
        Thread.detachNewThread { [self] in
            let result = self.server.run()
            self.lock.lock()
            self.stop = result
            self.lock.unlock()
            self.finished.signal()
        }
    }

    /// Waits for the run loop to return.
    func wait(_ timeout: TimeInterval) -> ServerStop? {
        guard finished.wait(timeout: .now() + timeout) == .success else { return nil }
        lock.lock()
        defer { lock.unlock() }
        return stop
    }

    func shutdown() {
        server.stop()
        _ = wait(5)
    }
}

final class ServerTests: XCTestCase {
    private var directory = ""

    override func setUpWithError() throws {
        directory = try makeSocketDirectory()
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(atPath: directory)
    }

    func testRoundTripForTheSameUID() throws {
        let running = try RunningServer(directory: directory)
        defer { running.shutdown() }

        var info = stat()
        XCTAssertEqual(lstat(running.path, &info), 0)
        XCTAssertEqual(info.st_mode & S_IFMT, S_IFSOCK)
        XCTAssertEqual(info.st_mode & 0o777, 0o600)

        let response = parseResponse(try exchange(running.path, requestLine(op: "status")))
        XCTAssertEqual(field(response ?? .null, "ok"), .bool(true))
        XCTAssertEqual(field(response ?? .null, "result", "authorization"), .string("full_access"))

        // One request per connection: a second line is ignored.
        let twice = requestLine(op: "status") + requestLine(op: "list_lists")
        let data = try exchange(running.path, twice)
        XCTAssertEqual(data.filter { $0 == 10 }.count, 1)
    }

    func testOtherUIDIsClosedWithoutReply() throws {
        let running = try RunningServer(directory: directory) { config in
            config.expectedUID = getuid() &+ 1
        }
        defer { running.shutdown() }
        let data = try exchange(running.path, requestLine(op: "status"))
        XCTAssertTrue(data.isEmpty)
    }

    func testWrongTokenIsRefused() throws {
        let running = try RunningServer(directory: directory)
        defer { running.shutdown() }
        for line in [
            requestLine(token: otherToken, op: "list_lists"),
            Data("{\"v\":3,\"domain\":\"reminders\",\"op\":\"list_lists\",\"args\":{}}\n".utf8),
            // An unauthenticated caller does not learn about unknown fields.
            Data("{\"v\":3,\"domain\":\"reminders\",\"token\":\"\(otherToken)\",\"op\":\"list_lists\",\"bogus\":1}\n".utf8),
        ] {
            let response = parseResponse(try exchange(running.path, line)) ?? .null
            XCTAssertEqual(field(response, "ok"), .bool(false))
            XCTAssertEqual(field(response, "error", "code"), .string("authorization"))
            XCTAssertEqual(field(response, "error", "reason"), .string(ErrorReason.badToken))
        }
    }

    func testUnknownFieldOverTheSocket() throws {
        let running = try RunningServer(directory: directory)
        defer { running.shutdown() }
        let line = Data("{\"v\":3,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"status\",\"args\":{},\"x\":1}\n".utf8)
        let response = parseResponse(try exchange(running.path, line)) ?? .null
        XCTAssertEqual(field(response, "error", "code"), .string("validation"))
        XCTAssertEqual(field(response, "error", "reason"), .string(ErrorReason.unknownField))
    }

    func testRequestCap() throws {
        let running = try RunningServer(directory: directory)
        defer { running.shutdown() }

        // Exactly one frame before the newline is accepted.
        let prefix = "{\"v\":3,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"search\",\"args\":{\"text\":\"a\"}"
        let padding = String(repeating: " ", count: Limits.maxRequestBytes - prefix.utf8.count - 1)
        let exact = Data((prefix + padding + "}\n").utf8)
        XCTAssertEqual(exact.count, Limits.maxRequestBytes + 1)
        let accepted = parseResponse(try exchange(running.path, exact)) ?? .null
        XCTAssertEqual(field(accepted, "ok"), .bool(true))

        // One byte more is refused.
        let over = Data((prefix + padding + " }\n").utf8)
        let refused = parseResponse(try exchange(running.path, over)) ?? .null
        XCTAssertEqual(field(refused, "error", "code"), .string("payload_too_large"))
        XCTAssertEqual(field(refused, "error", "reason"), .string(ErrorReason.requestTooLarge))

        // A large stream without a newline is refused too.
        let flood = Data(repeating: 0x20, count: Limits.maxRequestBytes + 64 * 1024)
        let flooded = parseResponse(try exchange(running.path, flood)) ?? .null
        XCTAssertEqual(field(flooded, "error", "code"), .string("payload_too_large"))
    }

    /// The advertised write bound reaches the Drive router over the real
    /// socket framing, including the worst case of JSON escaping.
    func testDriveWriteAtTheAdvertisedBoundOverTheSocket() throws {
        let store = FakeDriveStore()
        store.items["/big.txt"] = DriveItem(
            path: "/big.txt", name: "big.txt", kind: .file, size: DriveLimits.maxWriteBytes,
            modified: DriveModified(seconds: 1_800_000_000, nanoseconds: 0), downloadState: .current
        )
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store))
        defer { running.shutdown() }

        let cases: [(String, String)] = [
            ("70 KiB", String(repeating: "x", count: 70 * 1024)),
            ("200 KiB", String(repeating: "x", count: 200 * 1024)),
            ("maximum", String(repeating: "x", count: DriveLimits.maxWriteBytes)),
            // One content byte of a control character escapes to six bytes.
            ("escaped maximum", String(repeating: "\u{01}", count: DriveLimits.maxWriteBytes)),
            ("quotes", String(repeating: "\"", count: DriveLimits.maxWriteBytes)),
        ]
        for (label, content) in cases {
            let args = "{\"path\":\"/big.txt\",\"content\":\(quotedArgument(content))}"
            let line = requestLine(domain: DriveDomain.domainName, op: "write_file", args: args)
            XCTAssertGreaterThan(line.count, 64 * 1024, label)
            let response = parseResponse(try exchange(running.path, line)) ?? .null
            XCTAssertEqual(field(response, "ok"), .bool(true), label)
            XCTAssertEqual(field(response, "result", "item", "path"), .string("/big.txt"), label)
        }

        // One byte over the advertised bound is refused before the store runs.
        let overContent = String(repeating: "x", count: DriveLimits.maxWriteBytes + 1)
        let overArgs = "{\"path\":\"/big.txt\",\"content\":\(quotedArgument(overContent))}"
        let over = parseResponse(try exchange(
            running.path,
            requestLine(domain: DriveDomain.domainName, op: "write_file", args: overArgs)
        )) ?? .null
        XCTAssertEqual(field(over, "error", "code"), .string("validation"))
        XCTAssertEqual(field(over, "error", "reason"), .string(ErrorReason.fieldTooLarge))
    }

    /// A read whose text escapes above the reply frame returns
    /// payload_too_large with the Drive hint, not the framing failure.
    func testDriveReadBoundsTheReplyByEncodedSize() throws {
        let store = FakeDriveStore()
        for (path, content) in [
            ("/plain.txt", String(repeating: "x", count: DriveLimits.maxReadBytes)),
            ("/control.txt", String(repeating: "\u{01}", count: DriveLimits.maxReadBytes)),
        ] {
            store.items[path] = DriveItem(
                path: path, name: String(path.dropFirst()), kind: .file, size: content.utf8.count,
                modified: DriveModified(seconds: 1_800_000_000, nanoseconds: 0), downloadState: .current
            )
            store.text[path] = DriveText(
                path: path, content: content, size: content.utf8.count, bytes: content.utf8.count,
                truncated: false, downloadState: .current
            )
        }
        let running = try RunningServer(directory: directory, registry: makeDriveRegistry(store))
        defer { running.shutdown() }

        let plain = parseResponse(try exchange(
            running.path,
            requestLine(domain: DriveDomain.domainName, op: "read_file", args: "{\"path\":\"/plain.txt\",\"max_bytes\":\(DriveLimits.maxReadBytes)}")
        )) ?? .null
        XCTAssertEqual(field(plain, "ok"), .bool(true))
        XCTAssertEqual(field(plain, "result", "bytes"), .number(Double(DriveLimits.maxReadBytes)))

        let control = parseResponse(try exchange(
            running.path,
            requestLine(domain: DriveDomain.domainName, op: "read_file", args: "{\"path\":\"/control.txt\",\"max_bytes\":\(DriveLimits.maxReadBytes)}")
        )) ?? .null
        XCTAssertEqual(field(control, "error", "code"), .string("payload_too_large"))
        XCTAssertEqual(field(control, "error", "reason"), .string(ErrorReason.fieldTooLarge))
        let message = field(control, "error", "message")?.stringValue ?? ""
        XCTAssertTrue(message.contains("Mac"), message)
    }

    func testResponseCap() throws {
        let store = FakeStore()
        let notes = String(repeating: "x", count: 30 * 1024)
        for index in 0..<40 {
            store.seed(reminder("R\(index)", title: "big", notes: notes))
        }
        let running = try RunningServer(directory: directory, store: store)
        defer { running.shutdown() }
        let response = parseResponse(try exchange(running.path, requestLine(op: "search", args: "{\"limit\":200}"))) ?? .null
        XCTAssertEqual(field(response, "error", "code"), .string("payload_too_large"))
        XCTAssertEqual(field(response, "error", "reason"), .string(ErrorReason.responseTooLarge))
    }

    func testReadTimeout() throws {
        let running = try RunningServer(directory: directory) { config in
            config.readTimeout = 0.3
        }
        defer { running.shutdown() }
        let started = Date()
        let response = parseResponse(try exchange(running.path, Data("{\"v\":1".utf8))) ?? .null
        XCTAssertEqual(field(response, "error", "code"), .string("timeout"))
        XCTAssertLessThan(Date().timeIntervalSince(started), 3)
    }

    func testWorkTimeout() throws {
        let store = FakeStore()
        store.workDelay = 1.0
        let running = try RunningServer(directory: directory, store: store) { config in
            config.workTimeout = 0.2
        }
        defer { running.shutdown() }
        let response = parseResponse(try exchange(running.path, requestLine(op: "list_lists"))) ?? .null
        XCTAssertEqual(field(response, "error", "code"), .string("timeout"))
        XCTAssertEqual(field(response, "error", "reason"), .string(ErrorReason.workTimeout))
    }

    func testIdleExitRemovesSocket() throws {
        let running = try RunningServer(directory: directory) { config in
            config.idleInterval = 0.4
        }
        // A connection resets the idle clock.
        Thread.sleep(forTimeInterval: 0.2)
        _ = try exchange(running.path, requestLine(op: "status"))
        XCTAssertEqual(running.wait(5), .idle)
        var info = stat()
        XCTAssertNotEqual(lstat(running.path, &info), 0)
        XCTAssertFalse(SocketServer.isLive(running.path))
    }

    func testLiveSocketRefusesSecondHelper() throws {
        let running = try RunningServer(directory: directory)
        defer { running.shutdown() }
        let second = SocketServer(config: ServerConfig(socketPath: running.path, token: testToken), handler: makeRouter(FakeStore()), verifier: RejectingVerifier())
        XCTAssertThrowsError(try second.bind()) { error in
            XCTAssertEqual(error as? StartupError, .socketLive)
            XCTAssertEqual((error as? StartupError)?.exitStatus, 3)
        }
        // The first helper still answers.
        XCTAssertEqual(field(parseResponse(try exchange(running.path, requestLine(op: "status"))) ?? .null, "ok"), .bool(true))
    }

    /// A stale socket file at the path belongs to another process: the
    /// helper refuses to start and leaves the file in place.
    func testExistingSocketFileIsNeverRemoved() throws {
        let path = directory + "/helper.sock"
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        var address = try SocketAddress.make(path)
        let bound = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size)) }
        }
        XCTAssertEqual(bound, 0)
        close(fd)
        let server = SocketServer(config: ServerConfig(socketPath: path, token: testToken), handler: makeRouter(FakeStore()), verifier: RejectingVerifier())
        XCTAssertThrowsError(try server.bind()) { error in
            XCTAssertEqual((error as? StartupError)?.exitStatus, 2)
        }
        var info = stat()
        XCTAssertEqual(lstat(path, &info), 0)
        XCTAssertEqual(info.st_mode & S_IFMT, S_IFSOCK)
    }

    func testRefusesUnsafePaths() throws {
        let file = directory + "/plain"
        FileManager.default.createFile(atPath: file, contents: Data())
        let onFile = SocketServer(config: ServerConfig(socketPath: file, token: testToken), handler: makeRouter(FakeStore()), verifier: RejectingVerifier())
        XCTAssertThrowsError(try onFile.bind()) { error in
            XCTAssertEqual((error as? StartupError)?.exitStatus, 2)
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: file))

        chmod(directory, 0o755)
        defer { chmod(directory, 0o700) }
        let open = SocketServer(config: ServerConfig(socketPath: directory + "/helper.sock", token: testToken), handler: makeRouter(FakeStore()), verifier: RejectingVerifier())
        XCTAssertThrowsError(try open.bind()) { error in
            guard case .insecureDirectory = error as? StartupError else {
                return XCTFail("unexpected error \(error)")
            }
        }
    }

    func testTokenFileIsReadOnceAndDeleted() throws {
        let path = directory + "/token"
        FileManager.default.createFile(atPath: path, contents: Data((testToken + "\n").utf8), attributes: [.posixPermissions: 0o600])
        XCTAssertEqual(try TokenFile.readOnce(path: path), testToken)
        XCTAssertFalse(FileManager.default.fileExists(atPath: path))
        XCTAssertThrowsError(try TokenFile.readOnce(path: path))
    }

    func testTokenFileChecks() throws {
        let path = directory + "/token"
        let cases: [(Data, Int16)] = [
            (Data(testToken.utf8), 0o644),
            (Data("not hex".utf8), 0o600),
            (Data((testToken + testToken).utf8), 0o600),
        ]
        for (content, mode) in cases {
            FileManager.default.createFile(atPath: path, contents: content, attributes: [.posixPermissions: mode])
            XCTAssertThrowsError(try TokenFile.readOnce(path: path)) { error in
                XCTAssertEqual((error as? StartupError)?.exitStatus, 2)
            }
            // Deleted even when refused: the token is single use.
            XCTAssertFalse(FileManager.default.fileExists(atPath: path))
        }

        let target = directory + "/real"
        FileManager.default.createFile(atPath: target, contents: Data(testToken.utf8), attributes: [.posixPermissions: 0o600])
        XCTAssertEqual(symlink(target, path), 0)
        XCTAssertThrowsError(try TokenFile.readOnce(path: path))
        XCTAssertTrue(FileManager.default.fileExists(atPath: target))
        XCTAssertEqual(try TokenFile.readOnce(path: target, uid: getuid()), testToken)
        let wrongOwner = directory + "/owner"
        FileManager.default.createFile(atPath: wrongOwner, contents: Data(testToken.utf8), attributes: [.posixPermissions: 0o600])
        XCTAssertThrowsError(try TokenFile.readOnce(path: wrongOwner, uid: getuid() &+ 1))
    }
}

