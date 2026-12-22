import DomainSupport
import Foundation
import HelperCore

/// The Maps domain module. It serves four read operations through MapKit. It
/// needs no privacy grant, no entitlement, and no Location Services. Every
/// call sends its addresses, coordinates, or search text to Apple.
public struct MapsDomain: DomainHandling {
    /// Wire name of this domain.
    public static let domainName = "maps"

    /// The operations that this domain serves.
    public static let operations: Set<RequestOp> = [
        .status, .travelTime, .searchPlaces, .geocode, .reverseGeocode,
    ]

    private let router: MapsRouter

    public var name: String { MapsDomain.domainName }

    public init(service: any MapsService, context: DomainContext, budget: MapsBudget = MapsBudget()) {
        router = MapsRouter(service: service, context: context, budget: budget)
    }

    /// Init for tests that need another call timeout or clock.
    init(router: MapsRouter) {
        self.router = router
    }

    /// Nothing in this domain changes user data.
    public func isMutation(_ op: RequestOp) -> Bool { false }

    /// A Maps request may wait for Apple up to the call timeout, so it gets a
    /// work budget above the default of 10 s. The status call keeps the
    /// default.
    public func workBudget(_ op: RequestOp) -> TimeInterval? {
        op == .status ? nil : TimeInterval(MapsLimits.workBudgetSeconds)
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        guard MapsDomain.operations.contains(request.op) else {
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
        return try router.handle(request)
    }
}
