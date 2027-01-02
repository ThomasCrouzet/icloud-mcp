import Darwin
import Dispatch
import Foundation

public struct ServerConfig: Sendable {
    public var socketPath: String
    public var token: String
    /// Peer uid that the server accepts. The helper uses its own uid.
    public var expectedUID: uid_t
    public var idleInterval: TimeInterval
    public var readTimeout: TimeInterval
    public var writeTimeout: TimeInterval
    public var workTimeout: TimeInterval
    public var requestAccessTimeout: TimeInterval
    /// Work cap of a request that waits for an upload.
    public var longWorkTimeout: TimeInterval
    public var maxRequestBytes: Int
    public var maxResponseBytes: Int
    public var maxConnections: Int
    /// A late worker that runs past this multiple of its budget stops the
    /// helper with `ServerStop.stuckWorker`.
    public var lateWorkerCeiling: Double

    public init(
        socketPath: String,
        token: String,
        expectedUID: uid_t = getuid(),
        idleInterval: TimeInterval = Limits.idleExitSeconds,
        readTimeout: TimeInterval = Limits.readTimeoutSeconds,
        writeTimeout: TimeInterval = Limits.writeTimeoutSeconds,
        workTimeout: TimeInterval = Limits.eventKitBudgetSeconds,
        requestAccessTimeout: TimeInterval = Limits.requestAccessBudgetSeconds,
        longWorkTimeout: TimeInterval = Limits.restoreWorkBudgetSeconds,
        maxRequestBytes: Int = Limits.maxRequestBytes,
        maxResponseBytes: Int = Limits.maxResponseBytes,
        maxConnections: Int = Limits.maxConcurrentConnections,
        lateWorkerCeiling: Double = Limits.lateWorkerCeiling
    ) {
        self.socketPath = socketPath
        self.token = token
        self.expectedUID = expectedUID
        self.idleInterval = idleInterval
        self.readTimeout = readTimeout
        self.writeTimeout = writeTimeout
        self.workTimeout = workTimeout
        self.requestAccessTimeout = requestAccessTimeout
        self.longWorkTimeout = longWorkTimeout
        self.maxRequestBytes = maxRequestBytes
        self.maxResponseBytes = maxResponseBytes
        self.maxConnections = maxConnections
        self.lateWorkerCeiling = lateWorkerCeiling
    }
}

public enum ServerStop: Sendable, Equatable {
    case idle
    case stopped
    case failed(String)
    /// A late worker passed the ceiling, or late workers filled every
    /// connection slot. The helper exits, so the client starts a new one.
    case stuckWorker

    /// Exit status of the helper process for this stop.
    public var exitStatus: Int32 {
        switch self {
        case .idle, .stopped: return 0
        case .failed: return 1
        case .stuckWorker: return 4
        }
    }
}

/// Unix domain socket server. One request per connection, no network
/// listener. Every connection runs on its own worker, so a slow client
/// does not block the others.
public final class SocketServer: @unchecked Sendable {
    private let config: ServerConfig
    private let handler: any RequestHandling
    private let verifier: any ClientVerifying
    private let lock = NSLock()
    private var listenFD: Int32 = -1
    private var socketIdentity: (dev: dev_t, ino: ino_t)?
    private var active = 0
    /// Workers that still run after their connection got a timeout reply,
    /// with the time at which each one passes the ceiling. They count toward
    /// maxConnections and keep the helper from its idle exit.
    private var lateDeadlines: [ObjectIdentifier: Date] = [:]
    private var lateWorkers: Int { lateDeadlines.count }
    /// Create, update, and delete requests that run now, late ones
    /// included. At most one runs at a time.
    private var mutationsInFlight = 0
    private var lastActivity = Date()
    private var stopRequested = false

    /// `verifier` checks the code signature of each client before the
    /// server reads its request.
    public init(config: ServerConfig, handler: any RequestHandling, verifier: any ClientVerifying) {
        self.config = config
        self.handler = handler
        self.verifier = verifier
    }

    // MARK: - Start

    /// Binds the socket. Throws `StartupError.socketLive` when another
    /// process serves the path.
    public func bind() throws {
        let path = config.socketPath
        guard path.utf8.count < SocketAddress.maxPathBytes else {
            throw StartupError.socketPath("the path is too long")
        }
        try Self.checkDirectory((path as NSString).deletingLastPathComponent, uid: getuid())

        // The client names a new socket path for each helper. An existing
        // file belongs to another process: never remove it.
        var existing = stat()
        if lstat(path, &existing) == 0 {
            guard (existing.st_mode & S_IFMT) == S_IFSOCK else {
                throw StartupError.socketPath("the path exists and is not a socket")
            }
            if Self.isLive(path) {
                throw StartupError.socketLive
            }
            throw StartupError.socketPath("a socket file that this helper did not create exists at the path")
        }

        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { throw StartupError.system("socket failed (errno \(errno))") }
        _ = fcntl(fd, F_SETFD, FD_CLOEXEC)

        var address = try SocketAddress.make(path)
        let previousMask = umask(0o177)
        let bound = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { raw in
                Darwin.bind(fd, raw, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        let bindErrno = errno
        umask(previousMask)
        guard bound == 0 else {
            close(fd)
            if bindErrno == EADDRINUSE { throw StartupError.socketLive }
            throw StartupError.system("bind failed (errno \(bindErrno))")
        }
        guard chmod(path, 0o600) == 0 else {
            close(fd)
            unlink(path)
            throw StartupError.system("chmod failed (errno \(errno))")
        }
        guard Darwin.listen(fd, 32) == 0 else {
            close(fd)
            unlink(path)
            throw StartupError.system("listen failed (errno \(errno))")
        }
        let flags = fcntl(fd, F_GETFL)
        _ = fcntl(fd, F_SETFL, flags | O_NONBLOCK)

        var info = stat()
        lock.lock()
        if lstat(path, &info) == 0 {
            socketIdentity = (info.st_dev, info.st_ino)
        }
        listenFD = fd
        lastActivity = Date()
        lock.unlock()
    }

    /// The socket directory must belong to the uid and deny group and other.
    static func checkDirectory(_ directory: String, uid: uid_t) throws {
        var info = stat()
        guard lstat(directory, &info) == 0 else {
            throw StartupError.insecureDirectory("cannot stat the directory")
        }
        guard (info.st_mode & S_IFMT) == S_IFDIR else {
            throw StartupError.insecureDirectory("not a directory")
        }
        guard info.st_uid == uid else {
            throw StartupError.insecureDirectory("wrong owner")
        }
        guard (info.st_mode & 0o077) == 0 else {
            throw StartupError.insecureDirectory("group or other can access the directory")
        }
    }

    /// True when a process accepts connections on the path.
    public static func isLive(_ path: String) -> Bool {
        guard var address = try? SocketAddress.make(path) else { return false }
        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else { return false }
        defer { close(fd) }
        let result = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { raw in
                connect(fd, raw, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        return result == 0
    }

    // MARK: - Run

    /// Accepts connections until the idle interval passes with no
    /// connection and the handler does not hold the helper, or until
    /// `stop()`. Removes the socket file on return.
    public func run() -> ServerStop {
        lock.lock()
        let fd = listenFD
        lock.unlock()
        guard fd >= 0 else { return .failed("the server is not bound") }
        defer { shutdownListener() }

        while true {
            lock.lock()
            let stop = stopRequested
            let now = Date()
            let idleFor = now.timeIntervalSince(lastActivity)
            let busy = active > 0 || lateWorkers > 0
            let stuck = lateWorkers >= config.maxConnections
                || lateDeadlines.values.contains { $0 <= now }
            lock.unlock()
            if stop { return .stopped }
            if stuck { return stopStuck() }
            let idle = !busy && idleFor >= config.idleInterval
            if idle, !handler.holdsHelper { return .idle }

            let remaining = busy || idle ? 0.25 : min(0.25, config.idleInterval - idleFor)
            var descriptor = pollfd(fd: fd, events: Int16(POLLIN), revents: 0)
            let ready = poll(&descriptor, 1, Int32(max(1, (remaining * 1000).rounded(.up))))
            if ready < 0 {
                if errno == EINTR { continue }
                return .failed("poll failed (errno \(errno))")
            }
            if ready == 0 { continue }

            let client = accept(fd, nil, nil)
            if client < 0 {
                if errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR || errno == ECONNABORTED {
                    continue
                }
                return .failed("accept failed (errno \(errno))")
            }
            Self.prepareClient(client)

            lock.lock()
            lastActivity = Date()
            let accepted = active + lateWorkers < config.maxConnections
            if accepted { active += 1 }
            lock.unlock()
            guard accepted else {
                close(client)
                continue
            }

            let thread = Thread { [self] in
                self.serve(client)
                self.lock.lock()
                self.active -= 1
                self.lastActivity = Date()
                self.lock.unlock()
            }
            thread.start()
        }
    }

    public func stop() {
        lock.lock()
        stopRequested = true
        lock.unlock()
    }

    /// A late worker passed the ceiling, or late workers hold every slot. A
    /// blocked worker cannot be stopped from inside the process, so the
    /// helper stops serving: it removes its socket at once, lets the
    /// connections that still run send their replies, and returns. The
    /// process then exits, which ends the blocked work, and the client
    /// starts a new helper on the next request.
    private func stopStuck() -> ServerStop {
        shutdownListener()
        while true {
            lock.lock()
            let running = active
            lock.unlock()
            if running == 0 { break }
            Thread.sleep(forTimeInterval: 0.05)
        }
        return .stuckWorker
    }

    private func shutdownListener() {
        lock.lock()
        let fd = listenFD
        listenFD = -1
        let identity = socketIdentity
        socketIdentity = nil
        lock.unlock()
        if fd >= 0 { close(fd) }
        // Remove the socket only if it is still the one this server bound.
        var info = stat()
        if let identity, lstat(config.socketPath, &info) == 0,
           info.st_dev == identity.dev, info.st_ino == identity.ino {
            unlink(config.socketPath)
        }
    }

    private static func prepareClient(_ fd: Int32) {
        _ = fcntl(fd, F_SETFD, FD_CLOEXEC)
        let flags = fcntl(fd, F_GETFL)
        _ = fcntl(fd, F_SETFL, flags & ~O_NONBLOCK)
        var one: Int32 = 1
        _ = setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
    }

    /// Returns the peer uid from LOCAL_PEERCRED, or nil.
    public static func peerUID(_ fd: Int32) -> uid_t? {
        var credentials = xucred()
        var length = socklen_t(MemoryLayout<xucred>.size)
        let result = getsockopt(fd, SOL_LOCAL, LOCAL_PEERCRED, &credentials, &length)
        guard result == 0, credentials.cr_version == XUCRED_VERSION else { return nil }
        return credentials.cr_uid
    }

    // MARK: - Connection

    private func serve(_ fd: Int32) {
        guard let uid = Self.peerUID(fd), uid == config.expectedUID else {
            // Wrong peer: close without a reply.
            close(fd)
            return
        }
        guard verifier.verify(fd) else {
            // Not the signed client: close without a reply, before the
            // token check, for every operation.
            close(fd)
            return
        }
        let response: JSONValue
        switch readRequest(fd) {
        case .closed:
            close(fd)
            return
        case .timeout:
            response = Envelope.failure(.timeout(ErrorReason.readTimeout, "the request did not arrive in time"))
        case .tooLarge:
            response = Envelope.failure(.payloadTooLarge(
                ErrorReason.requestTooLarge,
                "the request is larger than \(config.maxRequestBytes) bytes"
            ))
        case .line(let body):
            response = respond(to: body)
        }
        writeResponse(fd, encode(response))
        finish(fd)
    }

    /// Decodes, authenticates, and runs one request. Public for tests.
    public func respond(to body: Data) -> JSONValue {
        let value: JSONValue
        do {
            value = try JSONParser.parse(body)
        } catch {
            return Envelope.failure(.validation(ErrorReason.badRequest, "request is not valid JSON"))
        }
        guard let object = value.objectValue else {
            return Envelope.failure(.validation(ErrorReason.badRequest, "request must be a JSON object"))
        }
        // Check the token before any other field, so an unauthenticated
        // caller learns nothing about the request schema.
        let provided = object["token"]?.stringValue ?? ""
        guard TokenCompare.equal(provided, config.token) else {
            return Envelope.failure(.authorization(ErrorReason.badToken, "the token does not match"))
        }
        let request: Request
        do {
            request = try Envelope.decodeRequest(object: object)
        } catch let error as HelperError {
            return Envelope.failure(error)
        } catch {
            return Envelope.failure(.validation(ErrorReason.badRequest, "request is not valid"))
        }
        if handler.isMutation(request) {
            // One write at a time. A second write would wait behind the first
            // on the serial queue and could run after its client gave up;
            // refuse it instead. A timed-out write still counts until its
            // worker returns.
            lock.lock()
            let blocked = mutationsInFlight > 0
            if !blocked { mutationsInFlight += 1 }
            lock.unlock()
            if blocked {
                return Envelope.failure(.unavailable(
                    ErrorReason.busy,
                    "an earlier change still runs; try again later"
                ))
            }
        }
        let budget: TimeInterval
        if handler.isInteractive(request) {
            budget = config.requestAccessTimeout
        } else if handler.isLongRunning(request) {
            budget = config.longWorkTimeout
        } else {
            budget = config.workTimeout
        }
        return runBounded(request, budget: budget)
    }

    /// Runs the handler on a worker and stops waiting after `budget`.
    /// EventKit calls cannot be cancelled, so a late worker finishes in the
    /// background and its result is dropped. When the budget ends, the
    /// server cancels the work, which ends a blocked file coordination.
    /// A worker that outlives its budget counts as a late worker until it
    /// returns. A late worker that still runs at `lateWorkerCeiling` times
    /// its budget stops the helper.
    private func runBounded(_ request: Request, budget: TimeInterval) -> JSONValue {
        let box = ResultBox()
        let state = WorkerState()
        let cancellation = WorkCancellation()
        let done = DispatchSemaphore(value: 0)
        let handler = self.handler
        let mutation = handler.isMutation(request)
        let started = Date()
        let worker = Thread { [self] in
            let result: JSONValue
            do {
                result = Envelope.success(try cancellation.run {
                    try handler.handle(request, abandoned: {
                        self.lock.lock()
                        defer { self.lock.unlock() }
                        return state.abandoned
                    })
                })
            } catch let error as HelperError {
                result = Envelope.failure(error)
            } catch {
                result = Envelope.failure(.internalFailure("the request failed"))
            }
            box.set(result)
            self.lock.lock()
            state.finished = true
            if mutation { self.mutationsInFlight -= 1 }
            if state.abandoned {
                self.lateDeadlines[ObjectIdentifier(state)] = nil
                self.lastActivity = Date()
            }
            self.lock.unlock()
            done.signal()
        }
        worker.start()
        if done.wait(timeout: .now() + budget) == .timedOut {
            lock.lock()
            let late = !state.finished
            if late {
                state.abandoned = true
                lateDeadlines[ObjectIdentifier(state)] = started.addingTimeInterval(budget * config.lateWorkerCeiling)
            }
            lock.unlock()
            if late {
                cancellation.cancel()
                return Envelope.failure(.timeout(ErrorReason.workTimeout, "the helper work did not finish in time"))
            }
        }
        return box.get() ?? Envelope.failure(.internalFailure("the request gave no result"))
    }

    /// Encodes the response line and replaces a response above the cap.
    public func encode(_ response: JSONValue) -> Data {
        let data = JSONWriter.encodeLine(response)
        guard data.count <= config.maxResponseBytes else {
            return JSONWriter.encodeLine(Envelope.failure(.payloadTooLarge(
                ErrorReason.responseTooLarge,
                "the response is larger than \(config.maxResponseBytes) bytes; narrow the query"
            )))
        }
        return data
    }

    enum ReadOutcome {
        case line(Data)
        case tooLarge
        case timeout
        case closed
    }

    private func readRequest(_ fd: Int32) -> ReadOutcome {
        let deadline = Date().addingTimeInterval(config.readTimeout)
        var buffer = Data()
        var chunk = [UInt8](repeating: 0, count: 16 * 1024)
        while true {
            let remaining = deadline.timeIntervalSinceNow
            if remaining <= 0 { return .timeout }
            var descriptor = pollfd(fd: fd, events: Int16(POLLIN), revents: 0)
            let ready = poll(&descriptor, 1, Int32(max(1, (remaining * 1000).rounded(.up))))
            if ready < 0 {
                if errno == EINTR { continue }
                return .closed
            }
            if ready == 0 { return .timeout }
            let count = chunk.withUnsafeMutableBytes { raw in
                read(fd, raw.baseAddress, raw.count)
            }
            if count < 0 {
                if errno == EINTR || errno == EAGAIN { continue }
                return .closed
            }
            if count == 0 {
                // A client may half-close instead of sending the newline.
                return buffer.isEmpty ? .closed : (buffer.count > config.maxRequestBytes ? .tooLarge : .line(buffer))
            }
            let received = chunk[0..<count]
            if let newline = received.firstIndex(of: 10) {
                buffer.append(contentsOf: received[received.startIndex..<newline])
                return buffer.count > config.maxRequestBytes ? .tooLarge : .line(buffer)
            }
            buffer.append(contentsOf: received)
            if buffer.count > config.maxRequestBytes { return .tooLarge }
        }
    }

    private func writeResponse(_ fd: Int32, _ data: Data) {
        let deadline = Date().addingTimeInterval(config.writeTimeout)
        data.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return }
            var offset = 0
            while offset < raw.count {
                let remaining = deadline.timeIntervalSinceNow
                if remaining <= 0 { return }
                var descriptor = pollfd(fd: fd, events: Int16(POLLOUT), revents: 0)
                let ready = poll(&descriptor, 1, Int32(max(1, (remaining * 1000).rounded(.up))))
                if ready < 0, errno == EINTR { continue }
                if ready <= 0 { return }
                let count = write(fd, base + offset, raw.count - offset)
                if count < 0 {
                    if errno == EINTR || errno == EAGAIN { continue }
                    return
                }
                offset += count
            }
        }
    }

    /// Half-closes, drains unread input for a short time so the peer reads
    /// the reply before a reset, then closes.
    private func finish(_ fd: Int32) {
        shutdown(fd, SHUT_WR)
        let deadline = Date().addingTimeInterval(0.5)
        var chunk = [UInt8](repeating: 0, count: 16 * 1024)
        var drained = 0
        while drained < config.maxResponseBytes {
            let remaining = deadline.timeIntervalSinceNow
            if remaining <= 0 { break }
            var descriptor = pollfd(fd: fd, events: Int16(POLLIN), revents: 0)
            let ready = poll(&descriptor, 1, Int32(max(1, (remaining * 1000).rounded(.up))))
            if ready <= 0 { break }
            let count = chunk.withUnsafeMutableBytes { raw in
                read(fd, raw.baseAddress, raw.count)
            }
            if count <= 0 { break }
            drained += count
        }
        close(fd)
    }
}

/// Completion flags of one worker. The server lock guards both fields.
final class WorkerState: @unchecked Sendable {
    var finished = false
    var abandoned = false
}

/// Thread-safe slot for a worker result.
final class ResultBox: @unchecked Sendable {
    private let lock = NSLock()
    private var value: JSONValue?

    func set(_ newValue: JSONValue) {
        lock.lock()
        value = newValue
        lock.unlock()
    }

    func get() -> JSONValue? {
        lock.lock()
        defer { lock.unlock() }
        return value
    }
}

public enum SocketAddress {
    /// Size of `sockaddr_un.sun_path`, terminator included.
    public static let maxPathBytes = MemoryLayout.size(ofValue: sockaddr_un().sun_path)

    public static func make(_ path: String) throws -> sockaddr_un {
        let bytes = Array(path.utf8)
        guard !bytes.isEmpty, bytes.count < maxPathBytes else {
            throw StartupError.socketPath("the path is empty or too long")
        }
        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
        withUnsafeMutableBytes(of: &address.sun_path) { raw in
            raw.copyBytes(from: bytes)
        }
        return address
    }
}
