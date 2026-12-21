import Foundation

/// The call budget of one helper process: `calls` MapKit calls in any sliding
/// `window`. A call that a retry starts uses the budget like any other call.
/// After MapKit throttles, a cool-down refuses every call for `coolDown`
/// seconds. The budget never sleeps: a refused caller gets the delay and
/// retries on its own, so no call outlives the tool deadline.
public final class MapsBudget: @unchecked Sendable {
    public enum Decision: Equatable, Sendable {
        case granted
        /// The call may not start. `retryAfterSeconds` is the wait, from 1 to
        /// the window length.
        case refused(retryAfterSeconds: Int)
    }

    private let calls: Int
    private let window: TimeInterval
    private let coolDown: TimeInterval
    private let now: @Sendable () -> Date
    private let lock = NSLock()
    private var starts: [Date] = []
    private var coolDownUntil: Date?

    public init(
        calls: Int = MapsLimits.callsPerWindow,
        window: TimeInterval = TimeInterval(MapsLimits.windowSeconds),
        coolDown: TimeInterval = TimeInterval(MapsLimits.retryAfterSeconds),
        now: @escaping @Sendable () -> Date = { Date() }
    ) {
        self.calls = calls
        self.window = window
        self.coolDown = coolDown
        self.now = now
    }

    /// Takes `count` calls from the budget, or refuses all of them.
    public func reserve(_ count: Int = 1) -> Decision {
        lock.lock()
        defer { lock.unlock() }
        let moment = now()
        prune(moment)
        if let until = coolDownUntil, until > moment {
            return .refused(retryAfterSeconds: Self.wholeSeconds(until.timeIntervalSince(moment), cap: window))
        }
        if starts.count + count > calls {
            // The wait ends when enough old calls leave the window.
            let index = min(max(starts.count + count - calls - 1, 0), starts.count - 1)
            let free = starts.isEmpty ? moment : starts[index].addingTimeInterval(window)
            return .refused(retryAfterSeconds: Self.wholeSeconds(free.timeIntervalSince(moment), cap: window))
        }
        for _ in 0..<count { starts.append(moment) }
        return .granted
    }

    /// Calls left in the window.
    public var remaining: Int {
        lock.lock()
        defer { lock.unlock() }
        prune(now())
        return max(calls - starts.count, 0)
    }

    /// True when no call is left in the window.
    public var isSpent: Bool { remaining == 0 }

    /// Refuses every call until the cool-down ends. MapKit asked for it.
    public func startCoolDown() {
        lock.lock()
        defer { lock.unlock() }
        coolDownUntil = now().addingTimeInterval(coolDown)
    }

    /// The delay to report after MapKit throttled a call: the cool-down, and
    /// longer when the window holds no free call by then.
    public func throttleDelaySeconds() -> Int {
        lock.lock()
        defer { lock.unlock() }
        let moment = now()
        prune(moment)
        var wait = coolDown
        if starts.count >= calls, let oldest = starts.first {
            wait = max(wait, oldest.addingTimeInterval(window).timeIntervalSince(moment))
        }
        return Self.wholeSeconds(wait, cap: window)
    }

    private func prune(_ moment: Date) {
        starts.removeAll { moment.timeIntervalSince($0) >= window }
        if let until = coolDownUntil, until <= moment { coolDownUntil = nil }
    }

    private static func wholeSeconds(_ value: TimeInterval, cap: TimeInterval) -> Int {
        Int(min(max(value.rounded(.up), 1), cap))
    }
}
