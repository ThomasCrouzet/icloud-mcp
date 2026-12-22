import Foundation
import XCTest

@testable import HelperCore
@testable import RemindersDomain

/// The helper serves only the domains that this build knows and that the
/// launching client enabled.
final class RegistryTests: XCTestCase {
    func testEnabledDomainAnswers() throws {
        let router = DomainRouter(registry: makeRegistry(FakeStore()))
        let result = try router.handle(Request(
            token: testToken,
            domain: RemindersDomain.domainName,
            op: .listLists
        ))
        XCTAssertNotNil(result.objectValue?["lists"])
    }

    func testUnknownDomainIsRefused() {
        let router = DomainRouter(registry: makeRegistry(FakeStore()))
        do {
            _ = try router.handle(Request(token: testToken, domain: "drive", op: .status))
            XCTFail("an unknown domain was accepted")
        } catch let error as HelperError {
            XCTAssertEqual(error.code, .validation)
            XCTAssertEqual(error.reason, ErrorReason.unknownDomain)
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    func testDisabledDomainIsRefused() {
        let router = DomainRouter(registry: makeRegistry(FakeStore(), enabled: []))
        do {
            _ = try router.handle(Request(token: testToken, domain: RemindersDomain.domainName, op: .status))
            XCTFail("a domain that the client did not enable was accepted")
        } catch let error as HelperError {
            XCTAssertEqual(error.code, .authorization)
            XCTAssertEqual(error.reason, ErrorReason.domainNotEnabled)
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }

    func testRegistryListsKnownDomains() {
        let registry = makeRegistry(FakeStore())
        XCTAssertEqual(registry.known, [RemindersDomain.domainName])
    }

    func testDomainMutationAndPromptClassification() {
        let router = DomainRouter(registry: makeRegistry(FakeStore()))
        for op in [RequestOp.create, .update, .delete] {
            XCTAssertTrue(router.isMutation(Request(token: testToken, domain: RemindersDomain.domainName, op: op)))
            XCTAssertFalse(router.isInteractive(Request(token: testToken, domain: RemindersDomain.domainName, op: op)))
        }
        for op in [RequestOp.status, .listLists, .search, .get] {
            XCTAssertFalse(router.isMutation(Request(token: testToken, domain: RemindersDomain.domainName, op: op)))
        }
        XCTAssertTrue(router.isInteractive(Request(token: testToken, domain: RemindersDomain.domainName, op: .requestAccess)))
        XCTAssertFalse(router.isInteractive(Request(token: testToken, domain: RemindersDomain.domainName, op: .listLists)))
    }

    func testLaunchListsTheDomainsThatThisBuildDoesNotServe() {
        let registry = makeRegistry(FakeStore())
        XCTAssertEqual(registry.unserved(["reminders", "photos", "drive"]), ["drive", "photos"])
        XCTAssertEqual(registry.unserved([RemindersDomain.domainName]), [])
        XCTAssertEqual(registry.unserved([]), [])
    }

    /// A launch can name a domain of a newer client. The helper still serves
    /// the domains it knows and refuses the other one by name.
    func testALaunchWithAnUnservedDomainServesTheOthers() throws {
        let router = DomainRouter(registry: makeRegistry(
            FakeStore(),
            enabled: [RemindersDomain.domainName, "photos"]
        ))
        XCTAssertNoThrow(try router.handle(Request(
            token: testToken, domain: RemindersDomain.domainName, op: .listLists
        )))
        XCTAssertThrowsError(try router.handle(Request(token: testToken, domain: "photos", op: .status))) { error in
            XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.unknownDomain)
        }
    }

    func testUnclassifiedDomainCountsAsAChange() {
        // A domain that this build does not know has no module to classify its
        // operation, so the request takes the single-change slot.
        let router = DomainRouter(registry: makeRegistry(FakeStore()))
        XCTAssertTrue(router.isMutation(Request(token: testToken, domain: "drive", op: .status)))
        XCTAssertTrue(router.isMutation(Request(token: testToken, domain: "drive", op: .get)))
    }

    func testDisabledDomainCountsAsAChange() {
        let router = DomainRouter(registry: makeRegistry(FakeStore(), enabled: []))
        XCTAssertTrue(router.isMutation(Request(
            token: testToken,
            domain: RemindersDomain.domainName,
            op: .listLists
        )))
    }

    func testDomainOverTheSocket() throws {
        let directory = try makeSocketDirectory()
        defer { try? FileManager.default.removeItem(atPath: directory) }
        let path = directory + "/domain.sock"
        let server = SocketServer(
            config: ServerConfig(socketPath: path, token: testToken, idleInterval: 30),
            handler: DomainRouter(registry: makeRegistry(FakeStore())),
            verifier: SelfAcceptingVerifier()
        )
        try server.bind()
        Thread.detachNewThread { _ = server.run() }
        defer {
            server.stop()
            Thread.sleep(forTimeInterval: 0.2)
        }

        let good = parseResponse(try exchange(path, requestLine(op: "status"))) ?? .null
        XCTAssertEqual(field(good, "ok"), .bool(true))

        let unknown = parseResponse(try exchange(path, requestLine(domain: "photos", op: "status"))) ?? .null
        XCTAssertEqual(field(unknown, "error", "code"), .string("validation"))
        XCTAssertEqual(field(unknown, "error", "reason"), .string(ErrorReason.unknownDomain))
    }
}

/// Accepts every peer, so a test can drive the socket without a signed client.
final class SelfAcceptingVerifier: ClientVerifying, @unchecked Sendable {
    func verify(_ fd: Int32) -> Bool { true }
}
