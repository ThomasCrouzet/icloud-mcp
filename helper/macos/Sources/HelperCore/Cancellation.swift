import Foundation

/// Cancellation of one helper worker. The server cancels it when it stops
/// waiting for the worker. Code on the worker thread reads it through
/// `current` and registers cleanup, such as `NSFileCoordinator.cancel()`, that
/// ends a blocked call.
public final class WorkCancellation: @unchecked Sendable {
    private static let key = "icloud-mcp.work-cancellation"

    private let lock = NSLock()
    private var cancelled = false
    private var actions: [Int: @Sendable () -> Void] = [:]
    private var nextID = 0

    public init() {}

    /// The cancellation of the worker that runs on the current thread, or nil
    /// outside a worker.
    public static var current: WorkCancellation? {
        Thread.current.threadDictionary[key] as? WorkCancellation
    }

    public var isCancelled: Bool {
        lock.lock()
        defer { lock.unlock() }
        return cancelled
    }

    /// Runs `body` with this cancellation as `current` on this thread.
    public func run<Result>(_ body: () throws -> Result) rethrows -> Result {
        let dictionary = Thread.current.threadDictionary
        let previous = dictionary[Self.key]
        dictionary[Self.key] = self
        defer { dictionary[Self.key] = previous }
        return try body()
    }

    /// Registers `action` to run once on cancel. It runs at once when the
    /// work is already cancelled. The returned function removes the action.
    public func onCancel(_ action: @escaping @Sendable () -> Void) -> () -> Void {
        lock.lock()
        if cancelled {
            lock.unlock()
            action()
            return {}
        }
        let id = nextID
        nextID += 1
        actions[id] = action
        lock.unlock()
        return { [self] in
            self.lock.lock()
            self.actions[id] = nil
            self.lock.unlock()
        }
    }

    /// Marks the work cancelled and runs the registered actions.
    public func cancel() {
        lock.lock()
        guard !cancelled else {
            lock.unlock()
            return
        }
        cancelled = true
        let pending = Array(actions.values)
        actions = [:]
        lock.unlock()
        for action in pending { action() }
    }
}
