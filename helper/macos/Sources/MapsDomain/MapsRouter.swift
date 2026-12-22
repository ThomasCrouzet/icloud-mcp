import DomainSupport
import Foundation
import HelperCore
import MapKit

/// Request router of the Maps domain. It validates every argument before it
/// uses the call budget, runs each MapKit call under the call timeout, and
/// maps every failure to the error table of decision 0011.
///
/// Privacy rule: an address, a coordinate, and a search text go to Apple and
/// nowhere else. No message, reason, or detail below holds a caller value,
/// and a MapKit error contributes its domain and code only.
public struct MapsRouter: Sendable {
    private let service: any MapsService
    private let context: DomainContext
    private let budget: MapsBudget
    private let callTimeout: TimeInterval
    private let requestCap: TimeInterval
    private let now: @Sendable () -> Date
    private let monotonic: @Sendable () -> TimeInterval

    public init(
        service: any MapsService,
        context: DomainContext,
        budget: MapsBudget = MapsBudget(),
        callTimeout: TimeInterval = TimeInterval(MapsLimits.callTimeoutSeconds),
        requestCap: TimeInterval = TimeInterval(MapsLimits.requestCapSeconds),
        now: @escaping @Sendable () -> Date = { Date() },
        monotonic: @escaping @Sendable () -> TimeInterval = MapsBudget.continuousSeconds
    ) {
        self.service = service
        self.context = context
        self.budget = budget
        self.callTimeout = callTimeout
        self.requestCap = requestCap
        self.now = now
        self.monotonic = monotonic
    }

    public func handle(_ request: Request) throws -> JSONValue {
        // One request holds at most `requestCap` seconds of MapKit waiting in
        // total, whatever the number of calls: an address pair needs three.
        let allowance = Allowance(until: monotonic() + requestCap, clock: monotonic)
        switch request.op {
        case .status:
            try request.args.rejectUnknownFieldNames(allowed: [])
            return statusResult()
        case .travelTime:
            try request.args.rejectUnknownFieldNames(allowed: ["origin", "destination", "mode", "departure"])
            return try travelTime(request.args, allowance)
        case .searchPlaces:
            try request.args.rejectUnknownFieldNames(allowed: ["text", "latitude", "longitude", "radius_meters", "limit"])
            return try searchPlaces(request.args, allowance)
        case .geocode:
            try request.args.rejectUnknownFieldNames(allowed: ["address"])
            return try geocode(request.args, allowance)
        case .reverseGeocode:
            try request.args.rejectUnknownFieldNames(allowed: ["latitude", "longitude"])
            return try reverseGeocode(request.args, allowance)
        default:
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
    }

    // MARK: - Operations

    private func statusResult() -> JSONValue {
        var object = JSONObject()
        object["helper_version"] = .string(context.helperVersion)
        object["macos_version"] = .string(context.macOSVersion)
        // MapKit needs no privacy grant and no Location Services.
        object["authorization"] = .string("not_required")
        return .object(object)
    }

    private enum Endpoint {
        case address(String)
        case coordinate(MapsCoordinate)
    }

    private func travelTime(_ args: JSONObject, _ allowance: Allowance) throws -> JSONValue {
        let origin = try endpoint(args, "origin")
        let destination = try endpoint(args, "destination")
        let mode = try travelMode(args)
        let departure = try departureDate(args)
        // Every address costs one geocode call, and the estimate costs one.
        let needed = 1 + [origin, destination].filter { if case .address = $0 { return true }; return false }.count
        try reserve(needed)
        let from = try resolve(origin, allowance)
        let to = try resolve(destination, allowance)
        let query = TravelQuery(origin: from, destination: to, mode: mode, departure: departure)
        let estimate: TravelEstimate
        do {
            estimate = try perform(allowance) { try await service.travelTime(query) }
        } catch {
            throw failure(error, emptyReason: .direction)
        }
        var object = JSONObject()
        object["mode"] = .string(estimate.mode.rawValue)
        object["distance_meters"] = .number(Double(Int(estimate.distanceMeters.rounded())))
        object["travel_time_seconds"] = .number(Double(Int(estimate.travelSeconds.rounded())))
        if let date = estimate.expectedDeparture { object["expected_departure"] = .string(TimestampText.text(date)) }
        if let date = estimate.expectedArrival { object["expected_arrival"] = .string(TimestampText.text(date)) }
        object["origin"] = coordinateJSON(from)
        object["destination"] = coordinateJSON(to)
        return .object(object)
    }

    private func searchPlaces(_ args: JSONObject, _ allowance: Allowance) throws -> JSONValue {
        let text = try searchText(args)
        let center = try coordinate(args)
        let radius = try args.optionalInt("radius_meters") ?? MapsLimits.defaultRadiusMeters
        guard (1...MapsLimits.maxRadiusMeters).contains(radius) else {
            throw HelperError.validation(
                ErrorReason.invalidRadius,
                "radius_meters must be between 1 and \(MapsLimits.maxRadiusMeters)"
            )
        }
        let limit = try args.optionalInt("limit") ?? MapsLimits.defaultLimit
        guard (1...MapsLimits.maxLimit).contains(limit) else {
            throw HelperError.validation(
                ErrorReason.invalidLimit,
                "limit must be between 1 and \(MapsLimits.maxLimit)"
            )
        }
        try reserve(1)
        let search = PlaceSearch(text: text, center: center, radiusMeters: radius, limit: limit)
        let places: [MapsPlace]
        do {
            places = try perform(allowance) { try await service.searchPlaces(search) }
        } catch {
            throw failure(error, emptyReason: .place)
        }
        guard !places.isEmpty else { throw noResult() }
        let kept = Array(places.prefix(limit))
        var object = JSONObject()
        object["places"] = .array(kept.map(placeJSON))
        object["truncated"] = .bool(places.count > kept.count)
        return .object(object)
    }

    private func geocode(_ args: JSONObject, _ allowance: Allowance) throws -> JSONValue {
        let address = try addressText(args, "address")
        try reserve(1)
        let places: [MapsPlace]
        do {
            places = try perform(allowance) { try await service.geocode(address: address) }
        } catch {
            throw failure(error, emptyReason: .place)
        }
        guard let first = places.first else { throw noResult() }
        var object = JSONObject()
        object["place"] = placeJSON(first)
        return .object(object)
    }

    private func reverseGeocode(_ args: JSONObject, _ allowance: Allowance) throws -> JSONValue {
        let point = try coordinate(args)
        try reserve(1)
        let places: [MapsPlace]
        do {
            places = try perform(allowance) { try await service.reverseGeocode(point) }
        } catch {
            throw failure(error, emptyReason: .place)
        }
        guard let first = places.first else { throw noResult() }
        var object = JSONObject()
        object["place"] = placeJSON(first)
        return .object(object)
    }

    // MARK: - Arguments

    private func endpoint(_ args: JSONObject, _ key: String) throws -> Endpoint {
        guard let value = args[key] else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: \(key)")
        }
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.invalidPlace, "field \(key) must be an object")
        }
        try object.rejectUnknownFieldNames(allowed: ["address", "latitude", "longitude"])
        let hasAddress = object.contains("address")
        let hasPoint = object.contains("latitude") || object.contains("longitude")
        guard hasAddress != hasPoint else {
            throw HelperError.validation(
                ErrorReason.invalidPlace,
                "field \(key) needs an address or a latitude and longitude, not both and not neither"
            )
        }
        if hasAddress { return .address(try addressText(object, "address")) }
        return .coordinate(try coordinate(object))
    }

    private func resolve(_ endpoint: Endpoint, _ allowance: Allowance) throws -> MapsCoordinate {
        switch endpoint {
        case .coordinate(let point):
            return point
        case .address(let address):
            let places: [MapsPlace]
            do {
                places = try perform(allowance) { try await service.geocode(address: address) }
            } catch {
                throw failure(error, emptyReason: .place)
            }
            guard let first = places.first else { throw noResult() }
            return first.coordinate
        }
    }

    private func travelMode(_ args: JSONObject) throws -> TravelMode {
        guard let text = try args.optionalString("mode") else { return .car }
        guard let mode = TravelMode(rawValue: text) else {
            throw HelperError.validation(ErrorReason.invalidMode, "mode must be car, walk, or transit")
        }
        return mode
    }

    private func departureDate(_ args: JSONObject) throws -> Date? {
        guard let text = try args.optionalString("departure") else { return nil }
        guard let date = MomentText.parse(text) else {
            throw HelperError.validation(
                ErrorReason.invalidDeparture,
                "departure must be an RFC 3339 time with an offset"
            )
        }
        let moment = now()
        let latest = moment.addingTimeInterval(TimeInterval(MapsLimits.maxDepartureDays * 86_400))
        guard date <= latest else {
            throw HelperError.validation(
                ErrorReason.departureTooFar,
                "departure must be at most \(MapsLimits.maxDepartureDays) days ahead"
            )
        }
        guard date >= moment.addingTimeInterval(-TimeInterval(MapsLimits.departureSkewSeconds)) else {
            throw HelperError.validation(ErrorReason.invalidDeparture, "departure must not lie in the past")
        }
        return date
    }

    private func searchText(_ args: JSONObject) throws -> String {
        let text = try args.requiredText("text", limit: MapsLimits.maxQueryBytes)
        return try oneLine(text, "text")
    }

    private func addressText(_ args: JSONObject, _ key: String) throws -> String {
        let text = try args.requiredText(key, limit: MapsLimits.maxAddressBytes)
        return try oneLine(text, key)
    }

    /// One non-empty line without control characters. The messages name the
    /// field and never the text.
    private func oneLine(_ text: String, _ key: String) throws -> String {
        let trimmed = text.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else {
            throw HelperError.validation(ErrorReason.emptyText, "field \(key) must not be empty")
        }
        guard !trimmed.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be one line of text")
        }
        return trimmed
    }

    private func coordinate(_ args: JSONObject) throws -> MapsCoordinate {
        let latitude = try number(args, "latitude")
        let longitude = try number(args, "longitude")
        guard latitude.isFinite, longitude.isFinite,
              (-90.0...90.0).contains(latitude), (-180.0...180.0).contains(longitude),
              hasAtMostSixDecimals(latitude), hasAtMostSixDecimals(longitude)
        else {
            throw HelperError.validation(
                ErrorReason.invalidCoordinate,
                "latitude must lie in -90 to 90 and longitude in -180 to 180, with at most "
                    + "\(MapsLimits.maxCoordinateDecimals) decimals"
            )
        }
        return MapsCoordinate(latitude: latitude, longitude: longitude)
    }

    private func number(_ args: JSONObject, _ key: String) throws -> Double {
        guard let value = args[key] else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: \(key)")
        }
        guard case .number(let number) = value else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a number")
        }
        return number
    }

    private func hasAtMostSixDecimals(_ value: Double) -> Bool {
        let scaled = value * 1_000_000
        return abs(scaled - scaled.rounded()) < 1e-3
    }

    // MARK: - Budget, timeout, errors

    /// Takes `count` calls from the budget or refuses the whole request.
    private func reserve(_ count: Int) throws {
        if case .refused(let seconds) = budget.reserve(count) {
            throw rateLimit(seconds)
        }
    }

    private func rateLimit(_ seconds: Int) -> HelperError {
        HelperError.rateLimited(
            ErrorReason.appleRateLimit,
            "the Maps call budget is spent; retry later",
            retryAfterSeconds: seconds
        )
    }

    private func noResult() -> HelperError {
        HelperError.notFound("the search found no result", reason: ErrorReason.noResult)
    }

    private enum Empty { case direction, place }

    /// Runs one MapKit call and stops waiting after the call timeout. The
    /// call gets a cancellation at that time.
    private func perform<T: Sendable>(_ allowance: Allowance, _ work: @escaping @Sendable () async throws -> T) throws -> T {
        // A request that spent its cap starts no further MapKit call.
        let wait = min(callTimeout, allowance.remaining)
        if wait <= 0 { throw CallTimedOut() }
        let box = OutcomeBox<T>()
        let done = DispatchSemaphore(value: 0)
        let task = Task {
            do {
                box.set(.success(try await work()))
            } catch {
                box.set(.failure(error))
            }
            done.signal()
        }
        if done.wait(timeout: .now() + wait) == .timedOut {
            task.cancel()
            throw CallTimedOut()
        }
        guard let outcome = box.get() else { throw CallTimedOut() }
        return try outcome.get()
    }

    /// The error table of decision 0011. The domain and the code of a MapKit
    /// error are the only values that leave this function.
    private func failure(_ error: Error, emptyReason: Empty) -> HelperError {
        if let helper = error as? HelperError { return helper }
        if error is CallTimedOut {
            return HelperError(
                code: .unavailable, reason: ErrorReason.upstream,
                message: "Apple Maps did not answer in time",
                details: ["domain": "helper", "code": "call_timeout"]
            )
        }
        let native = error as NSError
        let domain = native.domain
        let code = native.code
        if domain == MKError.errorDomain {
            switch UInt(exactly: code).flatMap(MKError.Code.init(rawValue:)) {
            case .loadingThrottled:
                budget.startCoolDown()
                return rateLimit(budget.throttleDelaySeconds())
            case .directionsNotFound:
                // MapKit found no route. This is a real answer, never a
                // throttle, so it holds with or without budget left and it
                // starts no cool-down. A geocode or a search never gets it.
                if emptyReason == .direction {
                    return HelperError.unavailable(ErrorReason.noDirection, "Apple Maps has no direction for this request")
                }
            case .placemarkNotFound:
                switch emptyReason {
                case .place:
                    return noResult()
                case .direction:
                    // Probe 0008 saw MapKit throttle a burst as code 4, and
                    // no local check proves a throttle. Only a spent budget
                    // turns code 4 into a rate limit. The call that spends the
                    // last free call counts as spent: its own call was inside
                    // the budget, but it is the one that filled the window,
                    // and a refused call never reaches MapKit, so a code 4 at
                    // that point is more likely the throttle than a missing
                    // route. A wrong guess costs one retry after the delay.
                    // The eleventh call is still `no_direction`.
                    if budget.isSpent {
                        budget.startCoolDown()
                        return rateLimit(budget.throttleDelaySeconds())
                    }
                    return HelperError.unavailable(ErrorReason.noDirection, "Apple Maps has no direction for this request")
                }
            default:
                break
            }
        }
        if domain == "kCLErrorDomain", code == 7, emptyReason == .place {
            return noResult()
        }
        return HelperError(
            code: .unavailable, reason: ErrorReason.upstream,
            message: "Apple Maps returned an error",
            details: ["domain": Self.safeDomain(domain), "code": String(code)]
        )
    }

    private static func safeDomain(_ domain: String) -> String {
        ["MKErrorDomain", "kCLErrorDomain", "NSURLErrorDomain"].contains(domain) ? domain : "other"
    }

    // MARK: - Output

    private func placeJSON(_ place: MapsPlace) -> JSONValue {
        var object = JSONObject()
        if let name = place.name, !name.isEmpty { object["name"] = .string(name) }
        if let address = place.address, !address.isEmpty { object["address"] = .string(address) }
        object["latitude"] = .number(Self.rounded(place.coordinate.latitude))
        object["longitude"] = .number(Self.rounded(place.coordinate.longitude))
        if let category = place.category, !category.isEmpty { object["category"] = .string(category) }
        return .object(object)
    }

    private func coordinateJSON(_ point: MapsCoordinate) -> JSONValue {
        var object = JSONObject()
        object["latitude"] = .number(Self.rounded(point.latitude))
        object["longitude"] = .number(Self.rounded(point.longitude))
        return .object(object)
    }

    private static func rounded(_ value: Double) -> Double {
        (value * 1_000_000).rounded() / 1_000_000
    }
}

/// The time that one request may still spend on MapKit calls. It counts on
/// the monotonic clock of the budget, so a step of the wall clock cannot
/// shorten or stretch the cap.
final class Allowance: @unchecked Sendable {
    private let until: TimeInterval
    private let clock: @Sendable () -> TimeInterval

    init(until: TimeInterval, clock: @escaping @Sendable () -> TimeInterval) {
        self.until = until
        self.clock = clock
    }

    var remaining: TimeInterval { until - clock() }
}

/// The call timeout, or the cap of the request, fired.
struct CallTimedOut: Error {}

/// Holds the outcome of one call for the thread that waits for it.
final class OutcomeBox<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var outcome: Result<T, Error>?

    func set(_ value: Result<T, Error>) {
        lock.lock()
        defer { lock.unlock() }
        if outcome == nil { outcome = value }
    }

    func get() -> Result<T, Error>? {
        lock.lock()
        defer { lock.unlock() }
        return outcome
    }
}

extension JSONObject {
    /// Like `rejectUnknown`, but the message never quotes the key: a caller
    /// key can hold any text, and Maps text must not reach an error.
    func rejectUnknownFieldNames(allowed: Set<String>) throws {
        if keys.contains(where: { !allowed.contains($0) }) {
            throw HelperError.validation(ErrorReason.unknownField, "the request holds an unknown field")
        }
    }
}
