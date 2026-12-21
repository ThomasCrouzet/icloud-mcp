import Foundation

/// One point on the globe. The router checks that both values are finite and
/// in range before a service sees them.
public struct MapsCoordinate: Sendable, Equatable {
    public var latitude: Double
    public var longitude: Double

    public init(latitude: Double, longitude: Double) {
        self.latitude = latitude
        self.longitude = longitude
    }
}

/// A place that a search or a geocode returned.
public struct MapsPlace: Sendable, Equatable {
    public var name: String?
    public var address: String?
    public var coordinate: MapsCoordinate
    public var category: String?

    public init(name: String? = nil, address: String? = nil, coordinate: MapsCoordinate, category: String? = nil) {
        self.name = name
        self.address = address
        self.coordinate = coordinate
        self.category = category
    }
}

public enum TravelMode: String, Sendable, Equatable, CaseIterable {
    case car
    case walk
    case transit
}

/// A travel time request between two coordinates. The router geocodes an
/// address before it builds this value.
public struct TravelQuery: Sendable, Equatable {
    public var origin: MapsCoordinate
    public var destination: MapsCoordinate
    public var mode: TravelMode
    public var departure: Date?

    public init(origin: MapsCoordinate, destination: MapsCoordinate, mode: TravelMode, departure: Date? = nil) {
        self.origin = origin
        self.destination = destination
        self.mode = mode
        self.departure = departure
    }
}

/// What MapKit answered for a travel time request.
public struct TravelEstimate: Sendable, Equatable {
    public var mode: TravelMode
    public var distanceMeters: Double
    public var travelSeconds: Double
    public var expectedDeparture: Date?
    public var expectedArrival: Date?

    public init(
        mode: TravelMode, distanceMeters: Double, travelSeconds: Double,
        expectedDeparture: Date? = nil, expectedArrival: Date? = nil
    ) {
        self.mode = mode
        self.distanceMeters = distanceMeters
        self.travelSeconds = travelSeconds
        self.expectedDeparture = expectedDeparture
        self.expectedArrival = expectedArrival
    }
}

public struct PlaceSearch: Sendable, Equatable {
    public var text: String
    public var center: MapsCoordinate
    public var radiusMeters: Int
    public var limit: Int

    public init(text: String, center: MapsCoordinate, radiusMeters: Int, limit: Int) {
        self.text = text
        self.center = center
        self.radiusMeters = radiusMeters
        self.limit = limit
    }
}

/// The MapKit calls of this domain. The real implementation talks to Apple.
/// Every test uses a fake, so no test opens a network connection. A failure
/// is any `Error`: the router reads `NSError.domain` and `NSError.code`, and
/// never the description, because a description can quote the caller text.
public protocol MapsService: Sendable {
    func travelTime(_ query: TravelQuery) async throws -> TravelEstimate
    func searchPlaces(_ search: PlaceSearch) async throws -> [MapsPlace]
    func geocode(address: String) async throws -> [MapsPlace]
    func reverseGeocode(_ coordinate: MapsCoordinate) async throws -> [MapsPlace]
}
