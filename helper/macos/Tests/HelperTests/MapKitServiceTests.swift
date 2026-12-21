import CoreLocation
import Foundation
import MapKit
import XCTest
@testable import MapsDomain

/// A placemark that holds no location, as MapKit can return one.
private final class PlacemarkWithoutLocation: CLPlacemark {
    init() {
        super.init(placemark: MKPlacemark(coordinate: CLLocationCoordinate2D(latitude: 1, longitude: 1)))
    }

    required init?(coder: NSCoder) { nil }

    override var location: CLLocation? { nil }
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
    private var withoutLocation: CLPlacemark { PlacemarkWithoutLocation() }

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

    func testARealPlaceAtZeroStaysAPlace() {
        let places = MapKitService.mapPlaces([mark(placemark(0, 0), "Null Island")])
        XCTAssertEqual(places.map(\.name), ["Null Island"])
    }
}
