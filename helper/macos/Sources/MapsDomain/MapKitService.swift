import CoreLocation
import Foundation
import MapKit

/// The MapKit implementation of the Maps calls. It uses a public framework
/// only, asks for no authorization, and never reads the device location: a
/// geocode and a search take their points from the caller.
public struct MapKitService: MapsService {
    public init() {}

    public func travelTime(_ query: TravelQuery) async throws -> TravelEstimate {
        let request = MKDirections.Request()
        request.source = Self.mapItem(query.origin)
        request.destination = Self.mapItem(query.destination)
        request.requestsAlternateRoutes = false
        switch query.mode {
        case .car: request.transportType = .automobile
        case .walk: request.transportType = .walking
        case .transit: request.transportType = .transit
        }
        if let departure = query.departure { request.departureDate = departure }
        let directions = Cancellable(MKDirections(request: request))
        let response = try await withTaskCancellationHandler {
            try await directions.value.calculateETA()
        } onCancel: {
            directions.value.cancel()
        }
        return TravelEstimate(
            mode: query.mode,
            distanceMeters: response.distance,
            travelSeconds: response.expectedTravelTime,
            expectedDeparture: response.expectedDepartureDate,
            expectedArrival: response.expectedArrivalDate
        )
    }

    public func searchPlaces(_ search: PlaceSearch) async throws -> [MapsPlace] {
        let request = MKLocalSearch.Request()
        request.naturalLanguageQuery = search.text
        let span = Double(search.radiusMeters) * 2
        request.region = MKCoordinateRegion(
            center: CLLocationCoordinate2D(latitude: search.center.latitude, longitude: search.center.longitude),
            latitudinalMeters: span,
            longitudinalMeters: span
        )
        let local = Cancellable(MKLocalSearch(request: request))
        let response = try await withTaskCancellationHandler {
            try await local.value.start()
        } onCancel: {
            local.value.cancel()
        }
        return Self.mapPlaces(response.mapItems.map { item in
            (placemark: item.placemark, name: item.name, category: item.pointOfInterestCategory?.rawValue)
        })
    }

    public func geocode(address: String) async throws -> [MapsPlace] {
        let geocoder = Cancellable(CLGeocoder())
        let marks = try await withTaskCancellationHandler {
            try await geocoder.value.geocodeAddressString(address)
        } onCancel: {
            geocoder.value.cancelGeocode()
        }
        return Self.mapPlaces(marks.map { (placemark: $0, name: nil, category: nil) })
    }

    public func reverseGeocode(_ coordinate: MapsCoordinate) async throws -> [MapsPlace] {
        let geocoder = Cancellable(CLGeocoder())
        let location = CLLocation(latitude: coordinate.latitude, longitude: coordinate.longitude)
        let marks = try await withTaskCancellationHandler {
            try await geocoder.value.reverseGeocodeLocation(location)
        } onCancel: {
            geocoder.value.cancelGeocode()
        }
        return Self.mapPlaces(marks.map { (placemark: $0, name: $0.name, category: nil) })
    }

    // MARK: - Mapping

    private static func mapItem(_ point: MapsCoordinate) -> MKMapItem {
        // The placemark initializer is deprecated on macOS 26. The package
        // deploys to macOS 14, and the deprecated form compiles for both.
        MKMapItem(placemark: MKPlacemark(
            coordinate: CLLocationCoordinate2D(latitude: point.latitude, longitude: point.longitude)
        ))
    }

    typealias Mark = (placemark: CLPlacemark, name: String?, category: String?)

    /// Maps the rows of one answer. A placemark without a valid location is
    /// no place: it is dropped, never turned into the coordinate 0,0. When
    /// every row is dropped the answer is empty, and the router reports
    /// `no_result`.
    static func mapPlaces(_ marks: [Mark]) -> [MapsPlace] {
        marks.compactMap { place(placemark: $0.placemark, name: $0.name, category: $0.category) }
    }

    private static func place(placemark: CLPlacemark, name: String?, category: String?) -> MapsPlace? {
        guard let coordinate = placemark.location?.coordinate, CLLocationCoordinate2DIsValid(coordinate) else {
            return nil
        }
        return MapsPlace(
            name: name,
            address: address(of: placemark),
            coordinate: MapsCoordinate(latitude: coordinate.latitude, longitude: coordinate.longitude),
            category: category.map(categoryName)
        )
    }

    static func address(of placemark: CLPlacemark) -> String? {
        let street = [placemark.subThoroughfare, placemark.thoroughfare]
            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
        let city = [placemark.postalCode, placemark.locality]
            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
        let parts = [street, city, placemark.administrativeArea ?? "", placemark.country ?? ""]
            .filter { !$0.isEmpty }
        return parts.isEmpty ? nil : parts.joined(separator: ", ")
    }

    /// `MKPOICategoryRestaurant` becomes `restaurant`.
    static func categoryName(_ raw: String) -> String {
        let prefix = "MKPOICategory"
        let trimmed = raw.hasPrefix(prefix) ? String(raw.dropFirst(prefix.count)) : raw
        guard let first = trimmed.first else { return trimmed }
        return first.lowercased() + trimmed.dropFirst()
    }
}

/// Carries a MapKit object into the cancellation handler. The framework
/// documents `cancel()` as callable from any thread.
private final class Cancellable<T>: @unchecked Sendable {
    let value: T
    init(_ value: T) { self.value = value }
}
