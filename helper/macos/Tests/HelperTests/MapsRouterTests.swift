import Foundation
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import MapsDomain

/// A MapKit stand-in. No test in this file opens a network connection.
final class FakeMapsService: MapsService, @unchecked Sendable {
    private let lock = NSLock()
    private var recorded: [String] = []
    var places: [MapsPlace] = [
        MapsPlace(name: "Gare", address: "1 Rue Test, 69000 Lyon", coordinate: MapsCoordinate(latitude: 45.75, longitude: 4.85), category: "publicTransport"),
    ]
    var estimate = TravelEstimate(
        mode: .car, distanceMeters: 4321.4, travelSeconds: 612.6,
        expectedDeparture: Date(timeIntervalSince1970: 1_796_000_000),
        expectedArrival: Date(timeIntervalSince1970: 1_796_000_613)
    )
    /// Errors to throw, one per call, in order. An empty list means success.
    var failures: [Error] = []
    var delay: TimeInterval = 0
    /// Runs at the start of each call, before it answers.
    var onCall: (@Sendable () -> Void)?
    private var cancelledCount = 0

    /// Calls that saw the cancellation of their task while they waited.
    var cancelledCalls: Int {
        lock.lock()
        defer { lock.unlock() }
        return cancelledCount
    }

    private func noteCancellation() {
        lock.lock()
        defer { lock.unlock() }
        cancelledCount += 1
    }

    var calls: [String] {
        lock.lock()
        defer { lock.unlock() }
        return recorded
    }

    private func record(_ name: String) -> (Error?, TimeInterval) {
        lock.lock()
        defer { lock.unlock() }
        recorded.append(name)
        let failure = failures.isEmpty ? nil : failures.removeFirst()
        return (failure, delay)
    }

    private func enter(_ name: String) async throws {
        let (failure, wait) = record(name)
        onCall?()
        if wait > 0 {
            do {
                try await Task.sleep(nanoseconds: UInt64(wait * 1_000_000_000))
            } catch {
                noteCancellation()
                throw error
            }
        }
        if let failure { throw failure }
    }

    func travelTime(_ query: TravelQuery) async throws -> TravelEstimate {
        try await enter("travel")
        return estimate
    }

    func searchPlaces(_ search: PlaceSearch) async throws -> [MapsPlace] {
        try await enter("search")
        return places
    }

    func geocode(address: String) async throws -> [MapsPlace] {
        try await enter("geocode")
        return places
    }

    func reverseGeocode(_ coordinate: MapsCoordinate) async throws -> [MapsPlace] {
        try await enter("reverse")
        return places
    }
}

/// Two clocks that a test moves by hand. `now()` is the wall clock, which a
/// user or a time sync can step. `monotonic()` counts the seconds that really
/// pass, including sleep. `advance` moves both, as real time does.
final class TestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var moment: Date
    private var elapsed: TimeInterval = 0

    init(_ start: Date = Date(timeIntervalSince1970: 1_796_000_000)) { moment = start }

    func now() -> Date {
        lock.lock()
        defer { lock.unlock() }
        return moment
    }

    func monotonic() -> TimeInterval {
        lock.lock()
        defer { lock.unlock() }
        return elapsed
    }

    func advance(_ seconds: TimeInterval) {
        lock.lock()
        defer { lock.unlock() }
        moment = moment.addingTimeInterval(seconds)
        elapsed += seconds
    }

    /// A step of the wall clock that no time passes for.
    func stepWallClock(by seconds: TimeInterval) {
        lock.lock()
        defer { lock.unlock() }
        moment = moment.addingTimeInterval(seconds)
    }
}

/// The budget of a test. It reads the monotonic clock of `clock`.
private func makeBudget(_ clock: TestClock) -> MapsBudget {
    MapsBudget(now: { clock.monotonic() })
}

private let secretAddress = "12 Rue du Secret Absolu, 69002 Lyon"
private let secretText = "cabinet du docteur Secret"

private func mapKitError(_ code: Int, _ text: String = "Directions are not available.") -> NSError {
    NSError(domain: "MKErrorDomain", code: code, userInfo: [NSLocalizedDescriptionKey: text])
}


private func point(_ latitude: Double, _ longitude: Double) -> JSONValue {
    .object(object([("latitude", .number(latitude)), ("longitude", .number(longitude))]))
}

private func addressValue(_ text: String) -> JSONValue {
    .object(object([("address", .string(text))]))
}

final class MapsRouterTests: XCTestCase {
    private let context = DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)

    private func make(
        _ service: FakeMapsService = FakeMapsService(),
        clock: TestClock = TestClock(),
        timeout: TimeInterval = 5,
        cap: TimeInterval = 30,
        realTime: Bool = false
    ) -> (MapsRouter, FakeMapsService, MapsBudget, TestClock) {
        let budget = makeBudget(clock)
        let monotonic: @Sendable () -> TimeInterval
        if realTime {
            monotonic = { MapsBudget.continuousSeconds() }
        } else {
            monotonic = { clock.monotonic() }
        }
        let router = MapsRouter(
            service: service, context: context, budget: budget,
            callTimeout: timeout, requestCap: cap, now: { clock.now() },
            monotonic: monotonic
        )
        return (router, service, budget, clock)
    }

    private func request(_ op: RequestOp, _ pairs: [(String, JSONValue)]) -> Request {
        Request(token: testToken, domain: MapsDomain.domainName, op: op, args: object(pairs))
    }

    private func travel(_ extra: [(String, JSONValue)] = []) -> Request {
        request(.travelTime, [("origin", point(45.75, 4.85)), ("destination", point(45.76, 4.86))] + extra)
    }

    private func failure(_ router: MapsRouter, _ request: Request, file: StaticString = #filePath, line: UInt = #line) -> HelperError? {
        do {
            _ = try router.handle(request)
            XCTFail("the request was accepted", file: file, line: line)
            return nil
        } catch let error as HelperError {
            return error
        } catch {
            XCTFail("unexpected error \(error)", file: file, line: line)
            return nil
        }
    }

    // MARK: - Contract values

    func testTheBoundsOfTheDecision() {
        XCTAssertEqual(MapsLimits.callsPerWindow, 12)
        XCTAssertEqual(MapsLimits.windowSeconds, 60)
        XCTAssertEqual(MapsLimits.callTimeoutSeconds, 30)
        XCTAssertEqual(MapsLimits.retryAfterSeconds, 30)
        XCTAssertEqual(MapsLimits.maxDepartureDays, 7)
        XCTAssertEqual(MapsLimits.maxQueryBytes, 256)
        XCTAssertEqual(MapsLimits.maxAddressBytes, 512)
        XCTAssertEqual(MapsLimits.defaultRadiusMeters, 1500)
        XCTAssertEqual(MapsLimits.maxRadiusMeters, 50_000)
        XCTAssertEqual(MapsLimits.defaultLimit, 10)
        XCTAssertEqual(MapsLimits.maxLimit, 25)
    }

    /// The deadline chain: the MapKit call stops first, then the helper work
    /// budget, and the Go client and the tool deadline sit above both.
    func testTheCallTimeoutFiresBeforeTheWorkBudget() {
        XCTAssertLessThan(MapsLimits.callTimeoutSeconds, MapsLimits.requestCapSeconds)
        XCTAssertLessThan(MapsLimits.requestCapSeconds, MapsLimits.workBudgetSeconds)
        XCTAssertGreaterThan(TimeInterval(MapsLimits.workBudgetSeconds), Limits.eventKitBudgetSeconds)
        // The cool-down and the longest retry delay never exceed the window.
        XCTAssertLessThanOrEqual(MapsLimits.retryAfterSeconds, MapsLimits.windowSeconds)
    }

    func testTheWireCodeAndTheRetryFieldOfARateLimit() {
        let error = HelperError.rateLimited(ErrorReason.appleRateLimit, "slow down", retryAfterSeconds: 30)
        let json = error.json.objectValue
        XCTAssertEqual(json?["code"], .string("rate_limited"))
        XCTAssertEqual(json?["reason"], .string("apple_rate_limit"))
        XCTAssertEqual(json?["retry_after_seconds"], .number(30))
        XCTAssertNil(HelperError.unavailable("x", "y").json.objectValue?["retry_after_seconds"])
        let details = HelperError(
            code: .unavailable, reason: ErrorReason.upstream, message: "m",
            details: ["domain": "MKErrorDomain", "code": "7"]
        ).json.objectValue?["details"]?.objectValue
        XCTAssertEqual(details?["domain"], .string("MKErrorDomain"))
        XCTAssertEqual(details?["code"], .string("7"))
    }

    // MARK: - Domain module

    func testTheDomainReadsOnlyAndNamesItsBudget() {
        let (router, _, _, _) = make()
        let domain = MapsDomain(router: router)
        XCTAssertEqual(domain.name, "maps")
        for op in MapsDomain.operations {
            XCTAssertFalse(domain.isMutation(op), "\(op)")
            XCTAssertFalse(domain.isInteractive(op), "\(op)")
        }
        XCTAssertNil(domain.workBudget(.status))
        for op in [RequestOp.travelTime, .searchPlaces, .geocode, .reverseGeocode] {
            XCTAssertEqual(domain.workBudget(op), TimeInterval(MapsLimits.workBudgetSeconds), "\(op)")
        }
    }

    func testTheDomainRefusesTheOperationsOfAnotherDomain() {
        let (router, service, _, _) = make()
        let domain = MapsDomain(router: router)
        XCTAssertThrowsError(try domain.handle(request(.listAlbums, []), abandoned: { false })) { error in
            XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.unknownOp)
        }
        XCTAssertEqual(service.calls, [])
    }

    func testStatusNeedsNoGrant() throws {
        let (router, service, _, _) = make()
        let result = try router.handle(request(.status, []))
        XCTAssertEqual(result.objectValue?["authorization"], .string("not_required"))
        XCTAssertEqual(service.calls, [])
    }

    func testTheRegistryGivesTheMapsOperationsTheirOwnBudget() throws {
        let (router, _, _, _) = make()
        let registry = DomainRegistry(handlers: [MapsDomain(router: router)], enabled: ["maps"])
        let domainRouter = DomainRouter(registry: registry)
        XCTAssertEqual(
            domainRouter.workBudget(request(.geocode, [("address", .string("x"))])),
            TimeInterval(MapsLimits.workBudgetSeconds)
        )
        XCTAssertFalse(domainRouter.isMutation(request(.geocode, [])))
        let off = DomainRouter(registry: DomainRegistry(handlers: [MapsDomain(router: router)], enabled: []))
        XCTAssertNil(off.workBudget(request(.geocode, [])))
    }

    // MARK: - Validation

    private func assertRefused(
        _ request: Request, reason: String, file: StaticString = #filePath, line: UInt = #line
    ) {
        let (router, service, budget, _) = make()
        let error = failure(router, request, file: file, line: line)
        XCTAssertEqual(error?.code, .validation, file: file, line: line)
        XCTAssertEqual(error?.reason, reason, file: file, line: line)
        XCTAssertEqual(service.calls, [], "a refused request must not reach MapKit", file: file, line: line)
        XCTAssertEqual(budget.remaining, MapsLimits.callsPerWindow, "a refused request must not use the budget", file: file, line: line)
    }

    func testCoordinatesMustBeFiniteAndInRange() {
        for (latitude, longitude) in [
            (90.000001, 0.0), (-90.1, 0.0), (0.0, 180.000001), (0.0, -181.0),
            (Double.nan, 0.0), (0.0, Double.infinity), (-Double.infinity, 0.0),
            (45.1234567, 4.0), (45.0, 4.1234567),
        ] {
            assertRefused(
                request(.reverseGeocode, [("latitude", .number(latitude)), ("longitude", .number(longitude))]),
                reason: ErrorReason.invalidCoordinate
            )
        }
    }

    func testTheCoordinateEdgesAndSixDecimalsPass() throws {
        let (router, _, _, _) = make()
        for (latitude, longitude) in [(90.0, 180.0), (-90.0, -180.0), (48.856614, 2.352222), (0.0, 0.0)] {
            _ = try router.handle(request(.reverseGeocode, [("latitude", .number(latitude)), ("longitude", .number(longitude))]))
        }
    }

    func testCoordinateTypesAreChecked() {
        assertRefused(
            request(.reverseGeocode, [("latitude", .string("45")), ("longitude", .number(4))]),
            reason: ErrorReason.invalidField
        )
        assertRefused(
            request(.reverseGeocode, [("latitude", .number(45))]),
            reason: ErrorReason.missingField
        )
    }

    func testModeMustBeKnown() {
        assertRefused(travel([("mode", .string("bike"))]), reason: ErrorReason.invalidMode)
        assertRefused(travel([("mode", .string("CAR"))]), reason: ErrorReason.invalidMode)
    }

    func testAPlaceNeedsOneKindOfValue() {
        let both = JSONValue.object(object([
            ("address", .string("x")), ("latitude", .number(1)), ("longitude", .number(1)),
        ]))
        assertRefused(
            request(.travelTime, [("origin", both), ("destination", point(1, 1))]),
            reason: ErrorReason.invalidPlace
        )
        assertRefused(
            request(.travelTime, [("origin", .object(JSONObject())), ("destination", point(1, 1))]),
            reason: ErrorReason.invalidPlace
        )
        assertRefused(
            request(.travelTime, [("origin", point(1, 1))]),
            reason: ErrorReason.missingField
        )
        assertRefused(
            request(.travelTime, [("origin", .string("Lyon")), ("destination", point(1, 1))]),
            reason: ErrorReason.invalidPlace
        )
    }

    func testTextAndAddressBounds() {
        let longText = String(repeating: "a", count: MapsLimits.maxQueryBytes + 1)
        assertRefused(
            request(.searchPlaces, [("text", .string(longText)), ("latitude", .number(1)), ("longitude", .number(1))]),
            reason: ErrorReason.fieldTooLarge
        )
        // 128 two-byte characters are 256 bytes and pass; 129 are 258 and fail.
        let wide = String(repeating: "\u{e9}", count: 129)
        assertRefused(
            request(.searchPlaces, [("text", .string(wide)), ("latitude", .number(1)), ("longitude", .number(1))]),
            reason: ErrorReason.fieldTooLarge
        )
        let longAddress = String(repeating: "a", count: MapsLimits.maxAddressBytes + 1)
        assertRefused(request(.geocode, [("address", .string(longAddress))]), reason: ErrorReason.fieldTooLarge)
        assertRefused(request(.geocode, [("address", .string("   "))]), reason: ErrorReason.emptyText)
        assertRefused(request(.geocode, [("address", .string("a\nb"))]), reason: ErrorReason.invalidField)
        assertRefused(
            request(.searchPlaces, [("text", .string("")), ("latitude", .number(1)), ("longitude", .number(1))]),
            reason: ErrorReason.emptyText
        )
    }

    func testTheTextBoundsAreInclusive() throws {
        let (router, _, _, _) = make()
        let text = String(repeating: "\u{e9}", count: 128)
        _ = try router.handle(request(.searchPlaces, [("text", .string(text)), ("latitude", .number(1)), ("longitude", .number(1))]))
        _ = try router.handle(request(.geocode, [("address", .string(String(repeating: "a", count: 512)))]))
    }

    func testRadiusAndLimitBounds() throws {
        func search(_ extra: [(String, JSONValue)]) -> Request {
            request(.searchPlaces, [("text", .string("cafe")), ("latitude", .number(1)), ("longitude", .number(1))] + extra)
        }
        for radius in [0.0, -1.0, 50_001.0] {
            assertRefused(search([("radius_meters", .number(radius))]), reason: ErrorReason.invalidRadius)
        }
        assertRefused(search([("radius_meters", .number(1.5))]), reason: ErrorReason.invalidField)
        for limit in [0.0, -1.0, 26.0] {
            assertRefused(search([("limit", .number(limit))]), reason: ErrorReason.invalidLimit)
        }
        let (router, _, _, _) = make()
        _ = try router.handle(search([("radius_meters", .number(1)), ("limit", .number(1))]))
        _ = try router.handle(search([("radius_meters", .number(50_000)), ("limit", .number(25))]))
    }

    func testUnknownFieldsAreRefused() {
        assertRefused(
            request(.geocode, [("address", .string("x")), ("language", .string("fr"))]),
            reason: ErrorReason.unknownField
        )
        assertRefused(travel([("arrival", .string("2026-12-25T10:00:00Z"))]), reason: ErrorReason.unknownField)
    }

    func testDepartureBounds() throws {
        let clock = TestClock()
        let now = clock.now()
        func at(_ offset: TimeInterval) -> JSONValue {
            .string(TimestampText.text(now.addingTimeInterval(offset)))
        }
        let (router, service, _, _) = make(clock: clock)
        let week: TimeInterval = 7 * 86_400
        _ = try router.handle(travel([("departure", at(week))]))
        _ = try router.handle(travel([("departure", at(0))]))
        _ = try router.handle(travel([("departure", at(-299))]))
        XCTAssertEqual(service.calls.count, 3)
        let tooFar = failure(router, travel([("departure", at(week + 1))]))
        XCTAssertEqual(tooFar?.reason, ErrorReason.departureTooFar)
        XCTAssertEqual(failure(router, travel([("departure", at(-301))]))?.reason, ErrorReason.invalidDeparture)
        XCTAssertEqual(failure(router, travel([("departure", .string("tomorrow"))]))?.reason, ErrorReason.invalidDeparture)
        XCTAssertEqual(failure(router, travel([("departure", .string("2026-12-25T10:00:00"))]))?.reason, ErrorReason.invalidDeparture)
        XCTAssertEqual(service.calls.count, 3, "a refused departure must not reach MapKit")
    }

    // MARK: - Results

    func testTravelTimeAnswersTheModeTheDistanceAndTheTimes() throws {
        let (router, service, _, _) = make()
        let result = try router.handle(travel([("mode", .string("walk"))])).objectValue
        XCTAssertEqual(result?["mode"], .string("car"), "the estimate names the mode MapKit answered")
        XCTAssertEqual(result?["distance_meters"], .number(4321))
        XCTAssertEqual(result?["travel_time_seconds"], .number(613))
        XCTAssertNotNil(result?["expected_departure"]?.stringValue)
        XCTAssertNotNil(result?["expected_arrival"]?.stringValue)
        XCTAssertEqual(service.calls, ["travel"])
    }

    func testAnAddressCostsOneGeocodePerAddress() throws {
        let (router, service, budget, _) = make()
        _ = try router.handle(request(.travelTime, [
            ("origin", addressValue(secretAddress)), ("destination", addressValue("2 Place Test, Lyon")),
        ]))
        XCTAssertEqual(service.calls, ["geocode", "geocode", "travel"])
        XCTAssertEqual(budget.remaining, MapsLimits.callsPerWindow - 3)
    }

    func testSearchPlacesCapsTheLimitAndReportsTruncation() throws {
        let service = FakeMapsService()
        service.places = (0..<5).map {
            MapsPlace(name: "P\($0)", address: nil, coordinate: MapsCoordinate(latitude: 1, longitude: Double($0)))
        }
        let (router, _, _, _) = make(service)
        let result = try router.handle(request(.searchPlaces, [
            ("text", .string("cafe")), ("latitude", .number(1)), ("longitude", .number(1)), ("limit", .number(3)),
        ])).objectValue
        XCTAssertEqual(result?["places"]?.arrayValue?.count, 3)
        XCTAssertEqual(result?["truncated"], .bool(true))
    }

    func testGeocodeAndReverseReturnOnePlace() throws {
        let (router, _, _, _) = make()
        let forward = try router.handle(request(.geocode, [("address", .string("1 Rue Test, Lyon"))])).objectValue
        XCTAssertEqual(forward?["place"]?.objectValue?["address"], .string("1 Rue Test, 69000 Lyon"))
        XCTAssertEqual(forward?["place"]?.objectValue?["latitude"], .number(45.75))
        let reverse = try router.handle(request(.reverseGeocode, [("latitude", .number(45.75)), ("longitude", .number(4.85))])).objectValue
        XCTAssertNotNil(reverse?["place"]?.objectValue)
    }

    // MARK: - Error table

    func testAnEmptyAnswerIsNotFound() {
        let service = FakeMapsService()
        service.places = []
        let (router, _, _, _) = make(service)
        for req in [
            request(.geocode, [("address", .string("x"))]),
            request(.reverseGeocode, [("latitude", .number(1)), ("longitude", .number(1))]),
            request(.searchPlaces, [("text", .string("x")), ("latitude", .number(1)), ("longitude", .number(1))]),
        ] {
            let error = failure(router, req)
            XCTAssertEqual(error?.code, .notFound)
            XCTAssertEqual(error?.reason, ErrorReason.noResult)
        }
    }

    func testCodeFourInsideTheBudgetIsNoDirection() {
        let service = FakeMapsService()
        service.failures = [mapKitError(4)]
        let (router, _, budget, _) = make(service)
        let error = failure(router, travel())
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.noDirection)
        XCTAssertNil(error?.retryAfterSeconds)
        // No cool-down: the next call runs.
        XCTAssertEqual(budget.reserve(), .granted)
    }

    func testCodeFourWithTheBudgetSpentIsARateLimit() throws {
        let service = FakeMapsService()
        let (router, _, budget, clock) = make(service)
        // Eleven calls, then the twelfth fails with code 4.
        for _ in 0..<11 { _ = try router.handle(travel()) }
        service.failures = [mapKitError(4)]
        let error = failure(router, travel())
        XCTAssertEqual(error?.code, .rateLimited)
        XCTAssertEqual(error?.reason, ErrorReason.appleRateLimit)
        XCTAssertGreaterThanOrEqual(error?.retryAfterSeconds ?? 0, MapsLimits.retryAfterSeconds)
        XCTAssertLessThanOrEqual(error?.retryAfterSeconds ?? 0, MapsLimits.windowSeconds)
        XCTAssertEqual(budget.remaining, 0)
        clock.advance(1)
    }

    /// MKErrorDirectionsNotFound is code 5 in MKTypes.h. It is a real answer
    /// of MapKit, so it is `no_direction` and it never starts a cool-down.
    func testCodeFiveIsNoDirectionInsideTheBudget() {
        let service = FakeMapsService()
        service.failures = [mapKitError(5, "No route")]
        let (router, _, budget, _) = make(service)
        let error = failure(router, travel())
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.noDirection)
        XCTAssertNil(error?.retryAfterSeconds)
        XCTAssertEqual(budget.reserve(), .granted, "code 5 must not start a cool-down")
    }

    func testCodeFiveIsNoDirectionWithTheBudgetSpent() throws {
        let service = FakeMapsService()
        let (router, _, budget, clock) = make(service)
        for _ in 0..<6 { _ = try router.handle(travel()) }
        clock.advance(31)
        for _ in 0..<5 { _ = try router.handle(travel()) }
        // The twelfth call spends the budget, and MapKit answers with code 5.
        service.failures = [mapKitError(5, "No route")]
        let error = failure(router, travel())
        XCTAssertEqual(budget.remaining, 0)
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.noDirection)
        XCTAssertNil(error?.retryAfterSeconds)
        // The first six calls leave the window at 60 s, and a cool-down from
        // the 31 s mark would still refuse until 61 s.
        clock.advance(29)
        XCTAssertEqual(budget.reserve(), .granted, "code 5 must not start a cool-down")
    }

    /// Code 5 is `no_direction` for directions only. A geocode, a reverse
    /// geocode, and a search with code 5 are `upstream`, and `details` holds
    /// the domain and the code 5. Parent decision of 2026-12-22.
    func testCodeFiveOnAPlaceCallIsUpstreamNotNoDirection() {
        let calls: [(String, Request)] = [
            ("geocode", request(.geocode, [("address", .string("x"))])),
            ("reverse", request(.reverseGeocode, [("latitude", .number(45.75)), ("longitude", .number(4.85))])),
            ("search", request(.searchPlaces, [("text", .string("x")), ("latitude", .number(45.75)), ("longitude", .number(4.85))])),
        ]
        for (name, call) in calls {
            let service = FakeMapsService()
            service.failures = [mapKitError(5, "No route")]
            let (router, _, budget, _) = make(service)
            let error = failure(router, call)
            XCTAssertEqual(error?.code, .unavailable, name)
            XCTAssertNotEqual(error?.reason, ErrorReason.noDirection, "\(name): code 5 is no_direction for directions only")
            XCTAssertEqual(error?.reason, ErrorReason.upstream, name)
            XCTAssertEqual(error?.details["domain"], "MKErrorDomain", name)
            XCTAssertEqual(error?.details["code"], "5", name)
            XCTAssertNil(error?.retryAfterSeconds, name)
            XCTAssertEqual(budget.reserve(), .granted, "\(name): code 5 must not start a cool-down")
        }
    }

    /// Decision of 2026-12-22: a throttle looks like code 4 and no local check
    /// proves it. The twelfth call, which spends the budget, is refused as a
    /// rate limit when it fails with code 4, even though its own call was inside
    /// the budget. Probe 0008 saw the throttle as code 4, and a call that the
    /// budget refuses never reaches MapKit. The eleventh call is still a
    /// plain `no_direction`.
    func testTheTwelfthCallWithCodeFourStaysARateLimit() throws {
        let service = FakeMapsService()
        let (router, _, budget, _) = make(service)
        for _ in 0..<10 { _ = try router.handle(travel()) }
        service.failures = [mapKitError(4)]
        let eleventh = failure(router, travel())
        XCTAssertEqual(budget.remaining, 1)
        XCTAssertEqual(eleventh?.reason, ErrorReason.noDirection)
        XCTAssertNil(eleventh?.retryAfterSeconds)
        service.failures = [mapKitError(4)]
        let twelfth = failure(router, travel())
        XCTAssertEqual(budget.remaining, 0)
        XCTAssertEqual(twelfth?.code, .rateLimited)
        XCTAssertEqual(twelfth?.reason, ErrorReason.appleRateLimit)
        XCTAssertNotNil(twelfth?.retryAfterSeconds)
        XCTAssertEqual(service.calls.count, 12)
    }

    func testCodeThreeIsARateLimitWithTheFixedDelay() {
        let service = FakeMapsService()
        service.failures = [mapKitError(3, "Loading throttled")]
        let (router, _, _, _) = make(service)
        let error = failure(router, travel())
        XCTAssertEqual(error?.code, .rateLimited)
        XCTAssertEqual(error?.reason, ErrorReason.appleRateLimit)
        XCTAssertEqual(error?.retryAfterSeconds, 30)
    }

    func testOtherMapKitErrorsAreUpstreamWithTheirDomainAndCode() {
        let service = FakeMapsService()
        service.failures = [mapKitError(2, "Server failure for \(secretAddress)")]
        let (router, _, _, _) = make(service)
        let error = failure(router, request(.geocode, [("address", .string(secretAddress))]))
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.upstream)
        XCTAssertEqual(error?.details, ["domain": "MKErrorDomain", "code": "2"])

        let other = FakeMapsService()
        other.failures = [NSError(domain: "Someone Else's \(secretText)", code: 9)]
        let (second, _, _, _) = make(other)
        let unknown = failure(second, request(.geocode, [("address", .string("x"))]))
        XCTAssertEqual(unknown?.details, ["domain": "other", "code": "9"])
    }

    func testCodeFourOfAGeocodeIsNoResult() {
        let service = FakeMapsService()
        service.failures = [mapKitError(4, "placemark not found")]
        let (router, _, _, _) = make(service)
        let error = failure(router, request(.geocode, [("address", .string("x"))]))
        XCTAssertEqual(error?.code, .notFound)
        XCTAssertEqual(error?.reason, ErrorReason.noResult)
    }

    func testGeocodeNoResultOfCoreLocationIsNotFound() {
        let service = FakeMapsService()
        service.failures = [NSError(domain: "kCLErrorDomain", code: 7)]
        let (router, _, _, _) = make(service)
        XCTAssertEqual(failure(router, request(.geocode, [("address", .string("x"))]))?.reason, ErrorReason.noResult)
    }

    func testTheCallTimeoutIsUpstream() {
        let service = FakeMapsService()
        service.delay = 5
        let (router, _, _, _) = make(service, timeout: 0.2)
        let started = Date()
        let error = failure(router, request(.geocode, [("address", .string(secretAddress))]))
        XCTAssertLessThan(Date().timeIntervalSince(started), 2, "the router must stop waiting at the call timeout")
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.upstream)
        XCTAssertEqual(error?.details["code"], "call_timeout")
    }

    func testAnAddressTravelStopsAtTheFirstTimeoutAndStillCountsTheCalls() {
        let service = FakeMapsService()
        service.delay = 5
        let (router, _, budget, _) = make(service, timeout: 0.2)
        let error = failure(router, request(.travelTime, [
            ("origin", addressValue("a")), ("destination", addressValue("b")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.upstream)
        XCTAssertEqual(service.calls, ["geocode"], "no later call starts after a timeout")
        XCTAssertEqual(budget.remaining, MapsLimits.callsPerWindow - 3, "the reservation stays spent")
    }

    func testOneRequestHoldsAtMostTheRequestCapOfWaiting() {
        let service = FakeMapsService()
        service.delay = 0.2
        let (router, _, _, _) = make(service, timeout: 5, cap: 0.3, realTime: true)
        let started = Date()
        let error = failure(router, request(.travelTime, [
            ("origin", addressValue("a")), ("destination", addressValue("b")),
        ]))
        XCTAssertLessThan(Date().timeIntervalSince(started), 1)
        XCTAssertEqual(error?.reason, ErrorReason.upstream)
        XCTAssertEqual(error?.details["code"], "call_timeout")
        XCTAssertEqual(service.calls, ["geocode", "geocode"], "the travel call never starts after the cap")
    }

    // MARK: - Budget

    func testThirteenthCallInTheWindowIsRefusedBeforeMapKit() throws {
        let (router, service, budget, clock) = make()
        for step in 0..<12 {
            _ = try router.handle(request(.reverseGeocode, [("latitude", .number(1)), ("longitude", .number(Double(step)))]))
            clock.advance(1)
        }
        XCTAssertEqual(service.calls.count, 12)
        XCTAssertEqual(budget.remaining, 0)
        let error = failure(router, request(.reverseGeocode, [("latitude", .number(1)), ("longitude", .number(1))]))
        XCTAssertEqual(error?.code, .rateLimited)
        XCTAssertEqual(error?.reason, ErrorReason.appleRateLimit)
        XCTAssertEqual(service.calls.count, 12, "a refused call must not reach MapKit")
        // The first call left the window 60 s after it started, 48 s from now.
        XCTAssertEqual(error?.retryAfterSeconds, 48)
        clock.advance(47)
        XCTAssertNotNil(failure(router, request(.reverseGeocode, [("latitude", .number(1)), ("longitude", .number(1))])))
        clock.advance(1)
        _ = try router.handle(request(.reverseGeocode, [("latitude", .number(1)), ("longitude", .number(1))]))
        XCTAssertEqual(service.calls.count, 13)
    }

    func testTheWindowSlides() {
        let clock = TestClock()
        let budget = makeBudget(clock)
        for _ in 0..<6 { XCTAssertEqual(budget.reserve(), .granted) }
        clock.advance(30)
        for _ in 0..<6 { XCTAssertEqual(budget.reserve(), .granted) }
        XCTAssertEqual(budget.reserve(), .refused(retryAfterSeconds: 30))
        clock.advance(30)
        XCTAssertEqual(budget.remaining, 6)
        XCTAssertEqual(budget.reserve(6), .granted)
        XCTAssertEqual(budget.reserve(), .refused(retryAfterSeconds: 30))
    }

    /// The window counts real seconds. A step of the wall clock moves no call
    /// in or out of the window.
    func testAWallClockStepBackDoesNotKeepTheBudgetSpent() {
        let clock = TestClock()
        let budget = makeBudget(clock)
        XCTAssertEqual(budget.reserve(12), .granted)
        clock.stepWallClock(by: -3600)
        clock.advance(61)
        XCTAssertEqual(budget.remaining, 12, "61 real seconds passed")
        XCTAssertEqual(budget.reserve(), .granted)
    }

    /// The default clock of the budget counts real seconds and never runs back.
    func testTheDefaultBudgetClockCountsRealSeconds() {
        let first = MapsBudget.continuousSeconds()
        Thread.sleep(forTimeInterval: 0.2)
        let second = MapsBudget.continuousSeconds()
        XCTAssertGreaterThanOrEqual(second - first, 0.19)
        XCTAssertLessThan(second - first, 5)
        XCTAssertLessThan(first, 3600 * 24 * 365, "the clock counts from the first use, not from 1970")
    }

    /// The production clock is a `ContinuousClock`, and `continuousSeconds()`
    /// reads it. This test does not look at the default clock of
    /// `MapsBudget.init`: `testAFreshBudgetFreesItsSlotWithTheDefaultClock`
    /// and the Go source test do. What this test cannot prove: that the clock
    /// keeps counting while the Mac sleeps. A test cannot put the Mac to sleep,
    /// and every other test injects its clock, so that part rests on the Apple
    /// documentation of `ContinuousClock` and on the live check on a Mac that
    /// sleeps.
    func testTheProductionBudgetClockIsTheContinuousClock() {
        XCTAssertTrue(
            type(of: MapsBudget.productionClock) == ContinuousClock.self,
            "the budget clock is \(type(of: MapsBudget.productionClock)), not ContinuousClock"
        )
        let direct = MapsBudget.seconds(on: MapsBudget.productionClock, since: MapsBudget.origin)
        let fromDefault = MapsBudget.continuousSeconds()
        XCTAssertEqual(fromDefault, direct, accuracy: 0.05, "the default reading does not come from the production clock")
        XCTAssertGreaterThanOrEqual(fromDefault, direct)
    }

    /// The default `now` of `MapsBudget.init` is a clock that moves. A budget
    /// of one call in a window of 0.3 s is built with no clock argument. The
    /// slot is taken inside the window and free after 0.45 s of real time. A
    /// default of `{ 0 }`, or any other clock that stands still, never frees
    /// the slot and fails here. A wall clock moves too, so this test cannot
    /// tell it from `continuousSeconds()`: the Go source test of
    /// `internal/maps` pins that the default is `MapsBudget.continuousSeconds`.
    /// The test sleeps 0.45 s on purpose, because it needs the real clock.
    func testAFreshBudgetFreesItsSlotWithTheDefaultClock() {
        let budget = MapsBudget(calls: 1, window: 0.3, coolDown: 60)
        XCTAssertEqual(budget.reserve(), .granted)
        XCTAssertNotEqual(budget.reserve(), .granted, "the slot is taken inside the window")
        XCTAssertEqual(budget.remaining, 0)
        Thread.sleep(forTimeInterval: 0.45)
        XCTAssertEqual(budget.remaining, 1, "the default clock did not move: the slot never left the window")
        XCTAssertEqual(budget.reserve(), .granted)
    }

    /// The reading is in whole and fractional seconds of the clock it gets.
    func testTheClockReadingCountsSecondsAndFractions() {
        let clock = ContinuousClock()
        let origin = clock.now.advanced(by: .seconds(-90) + .milliseconds(-500))
        let seconds = MapsBudget.seconds(on: clock, since: origin)
        XCTAssertEqual(seconds, 90.5, accuracy: 0.05)
    }

    /// The cap of one request counts real seconds. A request with two
    /// addresses makes three calls, and the first call uses up the cap.
    func testTheRequestCapCountsRealSecondsAcrossTheCalls() {
        let service = FakeMapsService()
        let (router, _, _, clock) = make(service, timeout: 5, cap: 10)
        service.onCall = { clock.advance(11) }
        let addresses = request(.travelTime, [("origin", addressValue("A")), ("destination", addressValue("B"))])
        let error = failure(router, addresses)
        XCTAssertEqual(error?.reason, ErrorReason.upstream)
        XCTAssertEqual(service.calls.count, 1, "the cap was spent, so no second call starts")
    }

    func testAWallClockStepDoesNotMoveTheRequestCap() throws {
        let service = FakeMapsService()
        let (router, _, _, clock) = make(service, timeout: 5, cap: 10)
        service.onCall = { clock.stepWallClock(by: -3600) }
        let addresses = request(.travelTime, [("origin", addressValue("A")), ("destination", addressValue("B"))])
        _ = try router.handle(addresses)
        XCTAssertEqual(service.calls.count, 3)
    }

    func testAWallClockStepForwardDoesNotFreeTheBudget() {
        let clock = TestClock()
        let budget = makeBudget(clock)
        XCTAssertEqual(budget.reserve(12), .granted)
        clock.advance(10)
        clock.stepWallClock(by: 3600)
        XCTAssertEqual(budget.remaining, 0, "only 10 real seconds passed")
        XCTAssertEqual(budget.reserve(), .refused(retryAfterSeconds: 50))
    }

    func testAWallClockStepDoesNotMoveACoolDown() {
        let clock = TestClock()
        let budget = makeBudget(clock)
        budget.startCoolDown()
        clock.stepWallClock(by: 3600)
        XCTAssertEqual(budget.reserve(), .refused(retryAfterSeconds: MapsLimits.retryAfterSeconds))
        clock.stepWallClock(by: -7200)
        clock.advance(TimeInterval(MapsLimits.retryAfterSeconds))
        XCTAssertEqual(budget.reserve(), .granted)
    }

    /// The router cancels the task of a call that it stopped waiting for. A
    /// fake that waits sees the cancellation, and the test reads it.
    func testTheCallTimeoutCancelsTheTaskOfTheCall() {
        let service = FakeMapsService()
        service.delay = 30
        let (router, _, _, _) = make(service, timeout: 0.2)
        let error = failure(router, request(.geocode, [("address", .string("x"))]))
        XCTAssertEqual(error?.details["code"], "call_timeout")
        let deadline = Date().addingTimeInterval(3)
        while service.cancelledCalls == 0, Date() < deadline { Thread.sleep(forTimeInterval: 0.01) }
        XCTAssertEqual(service.cancelledCalls, 1, "the call kept running after the timeout")
    }

    func testARetryUsesTheBudgetLikeAnyOtherCall() throws {
        let service = FakeMapsService()
        let (router, _, budget, clock) = make(service)
        service.failures = [mapKitError(3)]
        XCTAssertEqual(failure(router, travel())?.code, .rateLimited)
        XCTAssertEqual(budget.remaining, 11, "the throttled call used one call")
        // During the cool-down every call is refused and none uses a call.
        clock.advance(10)
        let during = failure(router, travel())
        XCTAssertEqual(during?.code, .rateLimited)
        XCTAssertEqual(during?.retryAfterSeconds, 20)
        XCTAssertEqual(budget.remaining, 11)
        XCTAssertEqual(service.calls, ["travel"])
        // After the 30 s the one retry runs, and it uses one call.
        clock.advance(20)
        _ = try router.handle(travel())
        XCTAssertEqual(budget.remaining, 10)
        XCTAssertEqual(service.calls, ["travel", "travel"])
    }

    func testARetryAfterASpentBudgetStaysRefusedUntilACallLeavesTheWindow() throws {
        let service = FakeMapsService()
        let (router, _, budget, clock) = make(service)
        for _ in 0..<11 { _ = try router.handle(travel()) }
        service.failures = [mapKitError(4)]
        XCTAssertEqual(failure(router, travel())?.code, .rateLimited)
        clock.advance(31)
        // The cool-down ended, and the window still holds twelve calls.
        let retry = failure(router, travel())
        XCTAssertEqual(retry?.code, .rateLimited)
        XCTAssertEqual(retry?.retryAfterSeconds, 29)
        clock.advance(29)
        _ = try router.handle(travel())
        XCTAssertGreaterThanOrEqual(budget.remaining, 0)
    }

    func testARequestThatNeedsMoreCallsThanLeftIsRefusedWhole() throws {
        let (router, service, budget, _) = make()
        for _ in 0..<10 { _ = try router.handle(travel()) }
        XCTAssertEqual(budget.remaining, 2)
        let error = failure(router, request(.travelTime, [
            ("origin", addressValue("a")), ("destination", addressValue("b")),
        ]))
        XCTAssertEqual(error?.code, .rateLimited)
        XCTAssertEqual(budget.remaining, 2, "a refused request keeps the budget")
        XCTAssertEqual(service.calls.count, 10)
    }

    func testTheBudgetIsSharedByEveryOperation() throws {
        let (router, service, budget, _) = make()
        for _ in 0..<3 {
            _ = try router.handle(request(.geocode, [("address", .string("x"))]))
            _ = try router.handle(request(.reverseGeocode, [("latitude", .number(1)), ("longitude", .number(1))]))
            _ = try router.handle(request(.searchPlaces, [("text", .string("x")), ("latitude", .number(1)), ("longitude", .number(1))]))
            _ = try router.handle(travel())
        }
        XCTAssertEqual(service.calls.count, 12)
        XCTAssertEqual(budget.remaining, 0)
        XCTAssertEqual(failure(router, travel())?.code, .rateLimited)
    }

    // MARK: - Privacy

    /// No error that leaves the router names an address, a search text, or a
    /// coordinate, whatever MapKit puts in its own description.
    func testNoErrorQuotesACallerValue() throws {
        let leaks = [secretAddress, secretText, "Secret", "45.7512", "4.8512"]
        var requests: [Request] = [
            request(.geocode, [("address", .string(secretAddress))]),
            request(.searchPlaces, [("text", .string(secretText)), ("latitude", .number(45.7512)), ("longitude", .number(4.8512))]),
            request(.reverseGeocode, [("latitude", .number(45.7512)), ("longitude", .number(4.8512))]),
            request(.travelTime, [("origin", addressValue(secretAddress)), ("destination", point(45.7512, 4.8512))]),
        ]
        let errors: [Error] = [
            mapKitError(2, "bad \(secretAddress) \(secretText) 45.7512"),
            mapKitError(3, secretAddress),
            mapKitError(4, secretText),
            NSError(domain: "NSURLErrorDomain", code: -1009, userInfo: [NSLocalizedDescriptionKey: secretAddress]),
            NSError(domain: secretAddress, code: 1),
        ]
        for req in requests {
            for error in errors {
                let service = FakeMapsService()
                service.failures = [error, error, error]
                let (router, _, _, _) = make(service)
                guard let failed = failure(router, req) else { continue }
                let text = String(decoding: JSONWriter.encodeLine(Envelope.failure(failed)), as: UTF8.self)
                for leak in leaks {
                    XCTAssertFalse(text.contains(leak), "\(req.op): \(text) quotes \(leak)")
                }
            }
        }
        // A validation failure never quotes the text either.
        requests = [
            request(.geocode, [("address", .string(secretAddress + String(repeating: "x", count: 600)))]),
            request(.searchPlaces, [("text", .string(secretText + String(repeating: "x", count: 300))), ("latitude", .number(1)), ("longitude", .number(1))]),
            request(.searchPlaces, [("text", .string(secretText)), ("latitude", .number(1)), ("longitude", .number(1)), ("radius_meters", .number(0))]),
            request(.geocode, [("address", .string(secretAddress)), (secretText, .number(1))]),
        ]
        let (router, _, _, _) = make()
        for req in requests {
            guard let failed = failure(router, req) else { continue }
            let text = String(decoding: JSONWriter.encodeLine(Envelope.failure(failed)), as: UTF8.self)
            XCTAssertFalse(text.contains(secretAddress), text)
            XCTAssertFalse(text.contains("docteur"), text)
        }
    }
}
