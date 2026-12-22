import Foundation

/// The call budget of one helper process: `calls` MapKit calls in any sliding
/// `window`. A call that a retry starts uses the budget like any other call.
/// After MapKit throttles, a cool-down refuses every call for `coolDown`
/// seconds. The budget never sleeps: a refused caller gets the delay and
/// retries on its own, so no call outlives the tool deadline.
///
/// The clock counts seconds on a monotonic scale that also runs while the Mac
/// sleeps. A step of the wall clock, by a user or by a time sync, moves no
/// call in or out of the window. The clock is injected so a test moves it by
/// hand.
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
    private let now: @Sendable () -> TimeInterval
    private let lock = NSLock()
    private var starts: [TimeInterval] = []
    private var coolDownUntil: TimeInterval?

    public init(
        calls: Int = MapsLimits.callsPerWindow,
        window: TimeInterval = TimeInterval(MapsLimits.windowSeconds),
        coolDown: TimeInterval = TimeInterval(MapsLimits.retryAfterSeconds),
        now: @escaping @Sendable () -> TimeInterval = MapsBudget.continuousSeconds
    ) {
        self.calls = calls
        self.window = window
        self.coolDown = coolDown
        self.now = now
    }

    /// The clock of the production budget. It is a `ContinuousClock`: this
    /// clock keeps counting while the Mac sleeps and ignores the wall clock.
    /// `SuspendingClock` and the system uptime stop during sleep, so old calls
    /// would not leave the window while the Mac sleeps.
    ///
    /// Limit of the tests: no unit test can prove the sleep behavior, because a
    /// test cannot put the Mac to sleep and every other test injects its own
    /// clock. The tests prove smaller things: the type of this clock, that
    /// `continuousSeconds()` reads this clock, that a budget built with no
    /// clock argument moves its window, and (in the Go contract test of
    /// `internal/maps`) that this file names no other clock source and that the
    /// default of `init` is `continuousSeconds`.
    /// "Counts while the Mac sleeps" rests on the Apple documentation of
    /// `ContinuousClock` and on the live check on a Mac that sleeps.
    static let productionClock = ContinuousClock()

    /// The first reading of `productionClock`, the zero of the budget scale.
    static let origin = productionClock.now

    /// Seconds since the first use of the budget clock.
    @Sendable public static func continuousSeconds() -> TimeInterval {
        seconds(on: productionClock, since: origin)
    }

    /// The seconds that `clock` counted since `origin`.
    static func seconds<C: Clock>(on clock: C, since origin: C.Instant) -> TimeInterval where C.Duration == Duration {
        let elapsed = origin.duration(to: clock.now).components
        return TimeInterval(elapsed.seconds) + TimeInterval(elapsed.attoseconds) / 1e18
    }

    /// Takes `count` calls from the budget, or refuses all of them.
    public func reserve(_ count: Int = 1) -> Decision {
        lock.lock()
        defer { lock.unlock() }
        let moment = now()
        prune(moment)
        if let until = coolDownUntil, until > moment {
            return .refused(retryAfterSeconds: Self.wholeSeconds(until - moment, cap: window))
        }
        if starts.count + count > calls {
            // The wait ends when enough old calls leave the window.
            let index = min(max(starts.count + count - calls - 1, 0), starts.count - 1)
            let free = starts.isEmpty ? moment : starts[index] + window
            return .refused(retryAfterSeconds: Self.wholeSeconds(free - moment, cap: window))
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
        coolDownUntil = now() + coolDown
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
            wait = max(wait, oldest + window - moment)
        }
        return Self.wholeSeconds(wait, cap: window)
    }

    private func prune(_ moment: TimeInterval) {
        starts.removeAll { moment - $0 >= window }
        if let until = coolDownUntil, until <= moment { coolDownUntil = nil }
    }

    private static func wholeSeconds(_ value: TimeInterval, cap: TimeInterval) -> Int {
        Int(min(max(value.rounded(.up), 1), cap))
    }
}
