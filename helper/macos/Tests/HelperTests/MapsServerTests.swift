import Foundation
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import MapsDomain

/// The socket server gives a Maps request its own work budget, so a call that
/// takes longer than the default budget still answers.
final class MapsServerTests: XCTestCase {
    private var directory = ""
    private var cleanups: [() -> Void] = []

    override func setUpWithError() throws {
        directory = try makeSocketDirectory()
    }

    override func tearDownWithError() throws {
        for cleanup in cleanups.reversed() { cleanup() }
        cleanups = []
        try? FileManager.default.removeItem(atPath: directory)
    }

    private func registry(_ service: FakeMapsService) -> DomainRegistry {
        let context = DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
        let router = MapsRouter(service: service, context: context, callTimeout: 5)
        return DomainRegistry(handlers: [MapsDomain(router: router)], enabled: ["maps"])
    }

    func testAMapsCallLongerThanTheDefaultBudgetStillAnswers() throws {
        let service = FakeMapsService()
        service.delay = 0.6
        let running = try RunningServer(directory: directory, registry: registry(service)) { config in
            config.workTimeout = 0.2
            config.lateWorkerCeiling = 1000
        }
        cleanups.append { running.shutdown() }
        let line = requestLine(domain: "maps", op: "geocode", args: "{\"address\":\"1 Rue Test\"}")
        let response = parseResponse(try exchange(running.path, line)) ?? .null
        XCTAssertEqual(field(response, "ok"), .bool(true), "\(response)")
        XCTAssertEqual(field(response, "result", "place", "latitude"), .number(45.75))
    }

    func testTheStatusCallKeepsTheDefaultBudget() throws {
        let service = FakeMapsService()
        let running = try RunningServer(directory: directory, registry: registry(service)) { config in
            config.workTimeout = 0.2
        }
        cleanups.append { running.shutdown() }
        let line = requestLine(domain: "maps", op: "status", args: "{}")
        let response = parseResponse(try exchange(running.path, line)) ?? .null
        XCTAssertEqual(field(response, "result", "authorization"), .string("not_required"), "\(response)")
    }

    func testARateLimitReachesTheWireWithItsDelay() throws {
        let service = FakeMapsService()
        service.failures = [NSError(domain: "MKErrorDomain", code: 3)]
        let running = try RunningServer(directory: directory, registry: registry(service))
        cleanups.append { running.shutdown() }
        let line = requestLine(domain: "maps", op: "geocode", args: "{\"address\":\"1 Rue Test\"}")
        let response = parseResponse(try exchange(running.path, line)) ?? .null
        XCTAssertEqual(field(response, "ok"), .bool(false))
        XCTAssertEqual(field(response, "error", "code"), .string("rate_limited"))
        XCTAssertEqual(field(response, "error", "reason"), .string("apple_rate_limit"))
        XCTAssertEqual(field(response, "error", "retry_after_seconds"), .number(30))
    }
}
