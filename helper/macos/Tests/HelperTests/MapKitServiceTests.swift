import CoreLocation
import Foundation
import MapKit
import XCTest
@testable import MapsDomain

/// A placemark with a location that a test sets. MapKit can return a placemark
/// without a location, and a location with a coordinate outside the valid
/// range. `CLPlacemark` is `@unchecked Sendable`. The compiler asks a subclass
/// to restate that conformance, so the class names it once and the build gives
/// no warning.
private final class StubbedPlacemark: CLPlacemark, @unchecked Sendable {
    private let stub: CLLocation?

    init(location: CLLocation?) {
        stub = location
        super.init(placemark: MKPlacemark(coordinate: CLLocationCoordinate2D(latitude: 1, longitude: 1)))
    }

    required init?(coder: NSCoder) { nil }

    override var location: CLLocation? { stub }
}

/// The mapping of MapKit answers. No test here opens a network connection:
/// each placemark is built in memory.
final class MapKitServiceTests: XCTestCase {
    private func placemark(_ latitude: Double, _ longitude: Double) -> CLPlacemark {
        MKPlacemark(coordinate: CLLocationCoordinate2D(latitude: latitude, longitude: longitude))
    }

    private func mark(_ placemark: CLPlacemark, _ name: String? = nil) -> MapKitService.Mark {
        (placemark: placemark, name: name, category: nil)
    }

    /// A placemark that holds no location. MapKit can return one, and the
    /// mapping must not turn it into the coordinate 0,0 in the Gulf of Guinea.
    private var withoutLocation: CLPlacemark { StubbedPlacemark(location: nil) }

    func testAPlacemarkWithoutALocationIsNotACoordinateAtZero() {
        XCTAssertNil(withoutLocation.location)
        let places = MapKitService.mapPlaces([mark(withoutLocation, "Nowhere")])
        XCTAssertTrue(places.isEmpty, "a row without a location must be dropped, got \(places)")
    }

    func testARowWithoutALocationIsDroppedFromSeveralRows() {
        let places = MapKitService.mapPlaces([
            mark(placemark(45.75, 4.85), "A"),
            mark(withoutLocation, "Nowhere"),
            mark(placemark(45.76, 4.86), "B"),
        ])
        XCTAssertEqual(places.map(\.name), ["A", "B"])
        XCTAssertFalse(places.contains { $0.coordinate == MapsCoordinate(latitude: 0, longitude: 0) })
    }

    /// `CLLocation` accepts any number. A coordinate outside the valid range is
    /// no place, and `CLLocationCoordinate2DIsValid` is the check that drops
    /// it. Without that check the row would reach the model as latitude 91.
    func testAPlacemarkWithAnInvalidCoordinateIsDropped() {
        let invalid: [(Double, Double)] = [
            (91, 10), (-91, 10), (10, 181), (10, -181),
            (.nan, 10), (10, .nan), (.infinity, 10),
        ]
        for (latitude, longitude) in invalid {
            let bad = StubbedPlacemark(location: CLLocation(latitude: latitude, longitude: longitude))
            XCTAssertFalse(
                CLLocationCoordinate2DIsValid(bad.location!.coordinate),
                "the fixture (\(latitude), \(longitude)) must be invalid"
            )
            let places = MapKitService.mapPlaces([mark(bad, "Invalid")])
            XCTAssertTrue(places.isEmpty, "(\(latitude), \(longitude)) must be dropped, got \(places)")
        }
    }

    func testAnInvalidCoordinateLeavesTheValidRowsOfTheList() {
        let bad = StubbedPlacemark(location: CLLocation(latitude: 91, longitude: 0))
        let places = MapKitService.mapPlaces([
            mark(placemark(45.75, 4.85), "A"),
            mark(bad, "Invalid"),
            mark(placemark(45.76, 4.86), "B"),
        ])
        XCTAssertEqual(places.map(\.name), ["A", "B"])
    }

    func testTheEdgesOfTheValidRangeStayPlaces() {
        let edges: [(Double, Double)] = [(90, 180), (-90, -180), (90, -180), (-90, 180)]
        for (latitude, longitude) in edges {
            let edge = StubbedPlacemark(location: CLLocation(latitude: latitude, longitude: longitude))
            XCTAssertEqual(MapKitService.mapPlaces([mark(edge, "Edge")]).count, 1, "(\(latitude), \(longitude))")
        }
    }

    func testARealPlaceAtZeroStaysAPlace() {
        let places = MapKitService.mapPlaces([mark(placemark(0, 0), "Null Island")])
        XCTAssertEqual(places.map(\.name), ["Null Island"])
    }
}
