import Foundation
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import MusicDomain

/// A flag that the test or the fake transport flips, as the socket server
/// flips `abandoned` after it stopped waiting for a request.
private final class AbandonFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var value = false
    private var asked = 0

    func set(_ newValue: Bool) { lock.lock(); value = newValue; lock.unlock() }
    func read() -> Bool { lock.lock(); defer { lock.unlock() }; asked += 1; return value }
    var timesAsked: Int { lock.lock(); defer { lock.unlock() }; return asked }
}

private func body(_ value: Any, status: Int = 200) -> MusicHTTPResponse {
    MusicHTTPResponse(status: status, body: (try? JSONSerialization.data(withJSONObject: value)) ?? Data())
}

private let fastTiming = MusicTiming(requestSeconds: 1, pollSeconds: 0, readBackAttempts: 2)

/// A scripted account. `onGet` runs after each read, so a test can abandon the
/// request at an exact point between the reads and the POST.
private func scriptedTransport(onGet: @escaping @Sendable (String) -> Void) -> FakeMusicTransport {
    return FakeMusicTransport { request in
        let playlist: [String: Any] = ["data": [["id": "p.A", "type": "library-playlists", "attributes": ["name": "Road trip", "canEdit": true]]]]
        let created: [String: Any] = ["data": [["id": "p.NEW", "type": "library-playlists", "attributes": ["name": "Mix", "canEdit": true]]]]
        if request.method == "POST" {
            return request.path == "/v1/me/library/playlists" ? body(created, status: 201) : MusicHTTPResponse(status: 204)
        }
        onGet(request.path)
        switch request.path {
        case "/v1/me/library/playlists/p.A", "/v1/me/library/playlists/p.NEW":
            return body(playlist)
        case "/v1/me/library/playlists/p.A/tracks", "/v1/me/library/playlists/p.NEW/tracks":
            return body(["data": [], "meta": ["total": 0]])
        case "/v1/catalog/fr/songs":
            return body(["data": [["id": "100", "type": "songs", "attributes": ["name": "S"]]]])
        default:
            return MusicHTTPResponse(status: 404)
        }
    }
}

private func domain(_ transport: FakeMusicTransport) -> MusicDomain {
    MusicDomain(
        library: RestMusicLibrary(transport: transport, timing: fastTiming),
        context: DomainContext(helperVersion: "t", macOSVersion: "14", allowRequestAccess: false)
    )
}

private func createRequest(_ songs: Bool) -> Request {
    var args: [(String, JSONValue)] = [("name", .string("Mix"))]
    if songs { args.append(("song_ids", .array([.string("100")]))) }
    return Request(token: testToken, domain: "music", op: .createPlaylist, args: object(args))
}

private func addRequest() -> Request {
    Request(token: testToken, domain: "music", op: .addTracks, args: object([("id", .string("p.A")), ("song_ids", .array([.string("100")]))]))
}

/// The Reminders rule for the Music writes: a write that the server stopped
/// waiting for sends no POST. Every test enters through `MusicDomain.handle`.
final class MusicAbandonedTests: XCTestCase {
    private func assertWorkTimeout(_ body: () throws -> JSONValue, _ label: String, file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertThrowsError(try body(), label, file: file, line: line) { error in
            let helper = error as? HelperError
            XCTAssertEqual(helper?.code, .timeout, label, file: file, line: line)
            XCTAssertEqual(helper?.reason, ErrorReason.workTimeout, label, file: file, line: line)
        }
    }

    func testAnAbandonedWriteSendsNoPost() {
        for (label, request) in [("create", createRequest(false)), ("create with songs", createRequest(true)), ("add", addRequest())] {
            let transport = scriptedTransport { _ in }
            assertWorkTimeout({ try domain(transport).handle(request, abandoned: { true }) }, label)
            XCTAssertEqual(transport.posts().count, 0, "\(label): no POST after the server stopped waiting")
        }
    }

    func testAbandonmentThatStartsAfterTheReadsAndBeforeThePostSendsNoPost() {
        // Create with songs: the last read before the POST is the catalog check.
        let createFlag = AbandonFlag()
        let createTransport = scriptedTransport { path in
            if path == "/v1/catalog/fr/songs" { createFlag.set(true) }
        }
        assertWorkTimeout({ try domain(createTransport).handle(createRequest(true), abandoned: { createFlag.read() }) }, "create")
        XCTAssertEqual(createTransport.count(method: "GET", path: "/v1/catalog/fr/songs"), 1, "the reads ran first")
        XCTAssertEqual(createTransport.posts().count, 0)

        // Add: the last read before the POST is the track count.
        let addFlag = AbandonFlag()
        let addTransport = scriptedTransport { path in
            if path == "/v1/me/library/playlists/p.A/tracks" { addFlag.set(true) }
        }
        assertWorkTimeout({ try domain(addTransport).handle(addRequest(), abandoned: { addFlag.read() }) }, "add")
        XCTAssertEqual(addTransport.count(method: "GET", path: "/v1/me/library/playlists/p.A/tracks"), 1, "the reads ran first")
        XCTAssertEqual(addTransport.posts().count, 0)
    }

    func testAWriteThatIsNotAbandonedSendsOnePost() throws {
        for (label, request) in [("create", createRequest(true)), ("add", addRequest())] {
            let transport = scriptedTransport { _ in }
            let result = try domain(transport).handle(request, abandoned: { false })
            XCTAssertNotNil(field(result, "playlist"), label)
            XCTAssertEqual(transport.posts().count, 1, label)
        }
    }

    func testTheCheckRunsOnceAndOnlyBeforeThePost() throws {
        // An abandonment after the POST does not turn a sent write into an error:
        // the read-back that follows is not a write.
        for (label, request) in [("create", createRequest(true)), ("add", addRequest())] {
            let flag = AbandonFlag()
            let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 404) }
            let scripted = scriptedTransport { _ in }
            transport.handler = { request in
                let response = try scripted.handler(request)
                if request.method == "POST" { flag.set(true) }
                return response
            }
            let result = try domain(transport).handle(request, abandoned: { flag.read() })
            XCTAssertNotNil(field(result, "playlist"), label)
            XCTAssertEqual(transport.posts().count, 1, label)
            XCTAssertEqual(flag.timesAsked, 1, "\(label): one check, immediately before the POST")
        }
    }

    func testReadsDoNotAskForAbandonment() throws {
        let transport = scriptedTransport { _ in }
        let flag = AbandonFlag()
        let request = Request(token: testToken, domain: "music", op: .getPlaylist, args: object([("id", .string("p.A"))]))
        _ = try domain(transport).handle(request, abandoned: { flag.read() })
        XCTAssertEqual(flag.timesAsked, 0)
    }
}
