import Foundation
import XCTest
@testable import HelperCore
@testable import MusicDomain

/// Fake transport: it answers from a script and records every request. No
/// test here loads MusicKit or opens a connection.
final class FakeMusicTransport: MusicTransport, @unchecked Sendable {
    typealias Handler = @Sendable (MusicHTTPRequest) throws -> MusicHTTPResponse
    var access: MusicAccess = .authorized
    var subscription: Bool? = true
    var storefrontResult: Result<String, MusicTransportError> = .success("fr")
    var handler: Handler
    private(set) var requests: [MusicHTTPRequest] = []
    private let lock = NSLock()

    init(_ handler: @escaping Handler) { self.handler = handler }

    func authorizationStatus() -> MusicAccess { access }
    func requestAccess(timeout: TimeInterval) -> MusicAccess { access }
    func hasSubscription() -> Bool? { subscription }
    func storefront() throws -> String { try storefrontResult.get() }

    func send(_ request: MusicHTTPRequest, timeout: TimeInterval) throws -> MusicHTTPResponse {
        lock.lock()
        requests.append(request)
        lock.unlock()
        return try handler(request)
    }

    func posts() -> [MusicHTTPRequest] { requests.filter { $0.method == "POST" } }
    func count(method: String, path: String) -> Int { requests.filter { $0.method == method && $0.path == path }.count }
}

private let fast = MusicTiming(requestSeconds: 1, pollSeconds: 0, readBackAttempts: 3)

private func json(_ value: Any, status: Int = 200) -> MusicHTTPResponse {
    MusicHTTPResponse(status: status, body: (try? JSONSerialization.data(withJSONObject: value)) ?? Data())
}

private func playlistBody(_ id: String, canEdit: Bool?) -> Any {
    var attributes: [String: Any] = ["name": "Road trip"]
    if let canEdit { attributes["canEdit"] = canEdit }
    return ["data": [["id": id, "type": "library-playlists", "attributes": attributes]]]
}

private func tracksBody(total: Int) -> Any {
    ["data": total > 0 ? [["id": "i.1", "type": "library-songs", "attributes": ["name": "One"]]] : [], "meta": ["total": total]]
}

private func songsBody(_ ids: [String]) -> Any {
    ["data": ids.map { ["id": $0, "type": "songs", "attributes": ["name": "S"]] }]
}

/// A scripted Apple Music account: a playlist that holds `tracks` songs, a
/// catalog that knows `catalog`, and a reply to each kind of write.
private final class Account: @unchecked Sendable {
    var tracks = 1
    var canEdit: Bool? = true
    var catalog: [String] = ["100", "200"]
    var addReply: MusicHTTPResponse = MusicHTTPResponse(status: 204)
    var addLands = true
    var createReply: MusicHTTPResponse?
    var createLands = true
    var created = false
    private let lock = NSLock()

    func handle(_ request: MusicHTTPRequest) throws -> MusicHTTPResponse {
        lock.lock()
        defer { lock.unlock() }
        switch (request.method, request.path) {
        case ("GET", "/v1/me/library/playlists/p.A"):
            return json(playlistBody("p.A", canEdit: canEdit))
        case ("GET", "/v1/me/library/playlists/p.NEW"):
            return created ? json(playlistBody("p.NEW", canEdit: true)) : MusicHTTPResponse(status: 404)
        case ("GET", "/v1/me/library/playlists/p.A/tracks"), ("GET", "/v1/me/library/playlists/p.NEW/tracks"):
            return json(tracksBody(total: tracks))
        case ("GET", "/v1/catalog/fr/songs"):
            let asked = (request.query["ids"] ?? "").split(separator: ",").map(String.init)
            return json(songsBody(asked.filter { catalog.contains($0) }))
        case ("POST", "/v1/me/library/playlists/p.A/tracks"):
            if addLands { tracks += (try? Self.count(request)) ?? 0 }
            return addReply
        case ("POST", "/v1/me/library/playlists"):
            if createLands { created = true; tracks = (try? Self.count(request)) ?? 0 }
            return createReply ?? json(playlistBody("p.NEW", canEdit: true), status: 201)
        default:
            return MusicHTTPResponse(status: 404)
        }
    }

    static func count(_ request: MusicHTTPRequest) throws -> Int {
        let object = try JSONSerialization.jsonObject(with: request.body ?? Data()) as? [String: Any]
        if let data = object?["data"] as? [Any] { return data.count }
        let tracks = ((object?["relationships"] as? [String: Any])?["tracks"] as? [String: Any])?["data"] as? [Any]
        return tracks?.count ?? 0
    }
}

private func makeLibrary(_ account: Account) -> (RestMusicLibrary, FakeMusicTransport) {
    let transport = FakeMusicTransport { try account.handle($0) }
    return (RestMusicLibrary(transport: transport, timing: fast), transport)
}

final class MusicRestLibraryTests: XCTestCase {
    // MARK: - A write is never repeated

    func testATimeoutOnAnAddIsOneRequestAndAnUnconfirmedError() {
        let account = Account()
        let transport = FakeMusicTransport { request in
            if request.method == "POST" { throw MusicTransportError.timedOut }
            return try account.handle(request)
        }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .unconfirmed)
        }
        XCTAssertEqual(transport.posts().count, 1, "the helper must not repeat a write")
    }

    func testATimeoutOnACreateIsOneRequestAndAnUnconfirmedError() {
        let account = Account()
        let transport = FakeMusicTransport { request in
            if request.method == "POST" { throw MusicTransportError.timedOut }
            return try account.handle(request)
        }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.createPlaylist(name: "Mix", description: nil, songIDs: [])) { error in
            XCTAssertEqual(error as? MusicStoreError, .unconfirmed)
        }
        XCTAssertEqual(transport.posts().count, 1)
    }

    func testAServerErrorOnAWriteIsUnconfirmedAndNotRepeated() {
        for status in [500, 502, 503] {
            let account = Account()
            account.addReply = MusicHTTPResponse(status: status)
            let (library, transport) = makeLibrary(account)
            XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"])) { error in
                XCTAssertEqual(error as? MusicStoreError, .unconfirmed, "status \(status)")
            }
            XCTAssertEqual(transport.posts().count, 1, "status \(status)")
        }
    }

    func testAClientErrorOnAWriteIsRejectedNotUnknown() {
        let account = Account()
        account.addReply = MusicHTTPResponse(status: 400)
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .rejected(status: 400))
        }
        XCTAssertEqual(transport.posts().count, 1)
    }

    func testARateLimitOnAWriteIsReportedAndNotRepeated() {
        let account = Account()
        account.addReply = MusicHTTPResponse(status: 429)
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .rateLimited)
        }
        XCTAssertEqual(transport.posts().count, 1)
    }

    func testAReadTimeoutMeansUnavailableAndNothingChanged() {
        let transport = FakeMusicTransport { _ in throw MusicTransportError.timedOut }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.playlists(limit: 5, offset: 0)) { error in
            XCTAssertEqual(error as? MusicStoreError, .unavailable)
        }
    }

    // MARK: - 202 and 204 are not a confirmation

    func testA204WithoutABodyIsConfirmedOnlyByTheReadBack() throws {
        let account = Account()
        account.addReply = MusicHTTPResponse(status: 204)
        let (library, transport) = makeLibrary(account)
        let result = try library.addTracks(playlistID: "p.A", songIDs: ["100"])
        XCTAssertTrue(result.confirmed)
        XCTAssertEqual(result.playlist.trackCount, 2)
        XCTAssertEqual(transport.posts().count, 1)
    }

    func testA204ThatNeverLandsIsNotReportedAsConfirmed() throws {
        for status in [202, 204] {
            let account = Account()
            account.addLands = false
            account.addReply = MusicHTTPResponse(status: status)
            let (library, transport) = makeLibrary(account)
            let result = try library.addTracks(playlistID: "p.A", songIDs: ["100"])
            XCTAssertFalse(result.confirmed, "status \(status)")
            XCTAssertEqual(result.playlist.trackCount, 1, "status \(status)")
            XCTAssertEqual(transport.posts().count, 1, "status \(status)")
            // The read-back polls the track list the configured number of times.
            XCTAssertGreaterThanOrEqual(transport.count(method: "GET", path: "/v1/me/library/playlists/p.A/tracks"), 3)
        }
    }

    func testACreateReplyWithoutABodyHasNoIdentifierAndStaysUnconfirmed() {
        for status in [202, 204] {
            let account = Account()
            account.createReply = MusicHTTPResponse(status: status)
            let (library, transport) = makeLibrary(account)
            XCTAssertThrowsError(try library.createPlaylist(name: "Mix", description: nil, songIDs: [])) { error in
                XCTAssertEqual(error as? MusicStoreError, .unconfirmed, "status \(status)")
            }
            XCTAssertEqual(transport.posts().count, 1)
        }
    }

    func testACreateIsConfirmedByAReadOfTheNewPlaylist() throws {
        let account = Account()
        let (library, _) = makeLibrary(account)
        let result = try library.createPlaylist(name: "Mix", description: "d", songIDs: ["100", "200"])
        XCTAssertTrue(result.confirmed)
        XCTAssertEqual(result.added, 2)
        XCTAssertEqual(result.playlist.trackCount, 2)
    }

    func testACreateThatDoesNotShowInTheReadBackIsNotConfirmed() throws {
        let account = Account()
        account.createLands = false
        let (library, _) = makeLibrary(account)
        let result = try library.createPlaylist(name: "Mix", description: nil, songIDs: [])
        XCTAssertFalse(result.confirmed)
    }

    func testACreateWithTracksThatMissInTheReadBackIsNotConfirmed() throws {
        let account = Account()
        account.tracks = 0
        let transport = FakeMusicTransport { request in
            if request.method == "POST" { account.created = true; return json(playlistBody("p.NEW", canEdit: true), status: 201) }
            if request.path.hasSuffix("/tracks") { return json(tracksBody(total: 0)) }
            return try account.handle(request)
        }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        let result = try library.createPlaylist(name: "Mix", description: nil, songIDs: ["100"])
        XCTAssertFalse(result.confirmed)
    }

    func testWhenTheCountBeforeTheAddIsUnknownTheAddIsNotConfirmed() throws {
        let account = Account()
        let transport = FakeMusicTransport { request in
            if request.method == "GET", request.path.hasSuffix("/tracks") {
                return json(["data": [["id": "i.1", "type": "library-songs"]], "next": "/v1/x"])
            }
            return try account.handle(request)
        }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        let result = try library.addTracks(playlistID: "p.A", songIDs: ["100"])
        XCTAssertFalse(result.confirmed)
        XCTAssertEqual(transport.posts().count, 1)
    }

    // MARK: - Unknown catalog identifiers

    func testAnUnknownCatalogIdentifierStopsTheAddBeforeAnyWrite() {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100", "999"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .unknownCatalogIDs(count: 1))
        }
        XCTAssertEqual(transport.posts().count, 0)
    }

    func testAnUnknownCatalogIdentifierStopsTheCreateBeforeAnyWrite() {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.createPlaylist(name: "Mix", description: nil, songIDs: ["999", "888"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .unknownCatalogIDs(count: 2))
        }
        XCTAssertEqual(transport.posts().count, 0)
    }

    func testTheCatalogCheckUsesTheStorefrontOfTheAccount() throws {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        _ = try library.addTracks(playlistID: "p.A", songIDs: ["100"])
        XCTAssertEqual(transport.count(method: "GET", path: "/v1/catalog/fr/songs"), 1)
    }

    func testAnInvalidStorefrontIsRefused() {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        transport.storefrontResult = .success("fr/../me")
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"]))
        XCTAssertEqual(transport.posts().count, 0)
    }

    // MARK: - canEdit

    func testCanEditIsReadBeforeAnAddAndFalseStopsTheWrite() {
        let account = Account()
        account.canEdit = false
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .playlistNotEditable)
        }
        XCTAssertEqual(transport.posts().count, 0)
        XCTAssertEqual(transport.count(method: "GET", path: "/v1/me/library/playlists/p.A"), 1)
    }

    func testAMissingCanEditFailsClosed() {
        let account = Account()
        account.canEdit = nil
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.A", songIDs: ["100"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .playlistNotEditable)
        }
        XCTAssertEqual(transport.posts().count, 0)
    }

    func testAMissingPlaylistIsNotFound() {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        XCTAssertThrowsError(try library.addTracks(playlistID: "p.GONE", songIDs: ["100"])) { error in
            XCTAssertEqual(error as? MusicStoreError, .playlistMissing)
        }
        XCTAssertEqual(transport.posts().count, 0)
    }

    // MARK: - Authorization and subscription

    func test401WithADeniedGrantIsAnAccessError() {
        let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 401) }
        transport.access = .denied
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.playlists(limit: 1, offset: 0)) { error in
            XCTAssertEqual(error as? MusicStoreError, .access(.denied))
        }
    }

    func test401WithAnAuthorizedGrantIsAPlainRefusalWithOrWithoutASubscription() {
        for subscription in [true, false] {
            let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 401) }
            transport.access = .authorized
            transport.subscription = subscription
            let library = RestMusicLibrary(transport: transport, timing: fast)
            XCTAssertThrowsError(try library.playlists(limit: 1, offset: 0), "subscription \(subscription)") { error in
                XCTAssertEqual(error as? MusicStoreError, .rejected(status: 401), "subscription \(subscription)")
            }
            XCTAssertThrowsError(try library.createPlaylist(name: "Mix", description: nil, songIDs: [])) { error in
                XCTAssertEqual(error as? MusicStoreError, .rejected(status: 401), "write, subscription \(subscription)")
            }
            XCTAssertEqual(transport.posts().count, 1)
        }
    }

    func test401NamesTheGrantStateWhateverTheSubscription() {
        for access in [MusicAccess.denied, .restricted, .notDetermined] {
            for subscription in [true, false] {
                let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 401) }
                transport.access = access
                transport.subscription = subscription
                let library = RestMusicLibrary(transport: transport, timing: fast)
                XCTAssertThrowsError(try library.playlists(limit: 1, offset: 0), "\(access)") { error in
                    XCTAssertEqual(error as? MusicStoreError, .access(access), "\(access)")
                }
            }
        }
    }

    func test403WithoutASubscriptionIsASubscriptionError() {
        let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 403) }
        transport.subscription = false
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.playlists(limit: 1, offset: 0)) { error in
            XCTAssertEqual(error as? MusicStoreError, .subscriptionRequired)
        }
    }

    func test403WithASubscriptionIsAPlainRefusal() {
        let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 403) }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.playlists(limit: 1, offset: 0)) { error in
            XCTAssertEqual(error as? MusicStoreError, .rejected(status: 403))
        }
    }

    func test403WithAnUnknownSubscriptionIsAPlainRefusalOnReadAndWrite() {
        let transport = FakeMusicTransport { _ in MusicHTTPResponse(status: 403) }
        transport.subscription = nil
        let library = RestMusicLibrary(transport: transport, timing: fast)
        XCTAssertThrowsError(try library.playlists(limit: 1, offset: 0)) { error in
            XCTAssertEqual(error as? MusicStoreError, .rejected(status: 403))
        }
        XCTAssertThrowsError(try library.createPlaylist(name: "Mix", description: nil, songIDs: [])) { error in
            XCTAssertEqual(error as? MusicStoreError, .rejected(status: 403))
        }
        XCTAssertEqual(transport.posts().count, 1)
    }

    func testTheTwoFailuresMapToDifferentReasons() {
        let denied = MusicRouter.helperError(.access(.denied))
        let subscription = MusicRouter.helperError(.subscriptionRequired)
        XCTAssertNotEqual(denied.reason, subscription.reason)
        XCTAssertEqual(denied.reason, ErrorReason.tccDenied)
        XCTAssertEqual(subscription.reason, ErrorReason.subscriptionRequired)
    }

    // MARK: - Pages, parsing, secrets

    func testAPageOfPlaylistsCarriesTheNextOffset() throws {
        let transport = FakeMusicTransport { request in
            XCTAssertEqual(request.query["limit"], "2")
            XCTAssertEqual(request.query["offset"], "4")
            return json([
                "data": [
                    ["id": "p.1", "attributes": ["name": "One", "canEdit": true, "description": ["standard": "d"]]],
                    ["id": "p.2", "attributes": ["name": "Two", "canEdit": false]],
                ],
                "next": "/v1/me/library/playlists?offset=6",
            ])
        }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        let page = try library.playlists(limit: 2, offset: 4)
        XCTAssertEqual(page.items.map(\.id), ["p.1", "p.2"])
        XCTAssertEqual(page.items.map(\.canEdit), [true, false])
        XCTAssertEqual(page.items[0].description, "d")
        XCTAssertEqual(page.nextOffset, 6)
    }

    func testTheLastPageHasNoNextOffset() throws {
        let transport = FakeMusicTransport { _ in json(["data": [["id": "p.1", "attributes": ["name": "One"]]]]) }
        let page = try RestMusicLibrary(transport: transport, timing: fast).playlists(limit: 5, offset: 0)
        XCTAssertNil(page.nextOffset)
    }

    func testSearchTextTravelsAsAQueryValueNotAPath() throws {
        let transport = FakeMusicTransport { _ in json(["results": ["songs": ["data": [["id": "1", "type": "songs", "attributes": ["name": "S", "artistName": "A", "durationInMillis": 61000.0]]]]]]) }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        let rows = try library.searchCatalog(text: "a/b?c", kind: .song, limit: 3)
        XCTAssertEqual(transport.requests.last?.path, "/v1/catalog/fr/search")
        XCTAssertEqual(transport.requests.last?.query["term"], "a/b?c")
        XCTAssertEqual(rows.first?.durationSeconds, 61)
        XCTAssertEqual(rows.first?.catalogID, "1")
        XCTAssertEqual(rows.first?.catalog, true)
    }

    // MARK: - The request that reaches Apple (real transport request builder)

    func testTheTransportBuildsOnlyHttpsRequestsToTheAppleMusicHost() throws {
        let requests = [
            MusicHTTPRequest(method: "GET", path: "/v1/me/library/playlists", query: ["limit": "5"]),
            MusicHTTPRequest(method: "POST", path: "/v1/me/library/playlists", body: Data("{}".utf8)),
            MusicHTTPRequest(method: "GET", path: "/v1/catalog/fr/search", query: ["term": "http://evil.example/@x"]),
            MusicHTTPRequest(method: "GET", path: "/v1/me/library/playlists/p.A"),
        ]
        for request in requests {
            let built = try XCTUnwrap(MusicKitTransport.urlRequest(for: request, timeout: 3))
            let url = try XCTUnwrap(built.url)
            XCTAssertEqual(url.scheme, "https")
            XCTAssertEqual(url.host, "api.music.apple.com")
            XCTAssertNil(url.port)
            XCTAssertNil(url.user)
            XCTAssertEqual(built.httpMethod, request.method)
            XCTAssertEqual(built.timeoutInterval, 3)
            XCTAssertNil(built.value(forHTTPHeaderField: "Authorization"))
            XCTAssertNil(built.value(forHTTPHeaderField: "Music-User-Token"))
            XCTAssertEqual(built.httpBody, request.body)
        }
    }

    func testAPlusSignInSearchTextIsEncodedSoAppleDoesNotReadASpace() throws {
        let request = MusicHTTPRequest(
            method: "GET",
            path: "/v1/catalog/fr/search",
            query: ["term": "AC+DC & Co a=b#c", "types": "songs", "limit": "5"]
        )
        let built = try XCTUnwrap(MusicKitTransport.urlRequest(for: request, timeout: 3))
        let query = try XCTUnwrap(built.url?.query(percentEncoded: true))
        XCTAssertTrue(query.contains("term=AC%2BDC%20%26%20Co%20a%3Db%23c"), query)
        XCTAssertFalse(query.contains("+"), "a raw plus sign reads as a space at Apple")
        // The decoded value is what the caller sent.
        let items = URLComponents(url: try XCTUnwrap(built.url), resolvingAgainstBaseURL: false)?.queryItems
        XCTAssertEqual(items?.first { $0.name == "term" }?.value, "AC+DC & Co a=b#c")
        XCTAssertEqual(items?.first { $0.name == "types" }?.value, "songs")
        XCTAssertEqual(items?.first { $0.name == "limit" }?.value, "5")
    }

    func testTheEncodedQueryKeepsTheKeyOrderAndNonAsciiText() throws {
        let request = MusicHTTPRequest(method: "GET", path: "/v1/me/library/search", query: ["term": "Beyonc\u{e9} / 100%", "limit": "3"])
        let built = try XCTUnwrap(MusicKitTransport.urlRequest(for: request, timeout: 3))
        XCTAssertEqual(built.url?.query(percentEncoded: true), "limit=3&term=Beyonc%C3%A9%20%2F%20100%25")
    }

    func testTheQueryKeyIsEncodedLikeTheValue() throws {
        let request = MusicHTTPRequest(method: "GET", path: "/v1/catalog/fr/search", query: ["ids[songs]": "1", "a+b": "2"])
        let built = try XCTUnwrap(MusicKitTransport.urlRequest(for: request, timeout: 3))
        XCTAssertEqual(built.url?.query(percentEncoded: true), "a%2Bb=2&ids%5Bsongs%5D=1")
        let items = URLComponents(url: try XCTUnwrap(built.url), resolvingAgainstBaseURL: false)?.queryItems
        XCTAssertEqual(items?.first { $0.name == "ids[songs]" }?.value, "1")
        XCTAssertEqual(items?.first { $0.name == "a+b" }?.value, "2")
    }

    func testAPostBodyTravelsAsJsonAndAReadCarriesNoContentType() throws {
        let post = MusicHTTPRequest(method: "POST", path: "/v1/me/library/playlists", body: Data("{}".utf8))
        let builtPost = try XCTUnwrap(MusicKitTransport.urlRequest(for: post, timeout: 3))
        XCTAssertEqual(builtPost.value(forHTTPHeaderField: "Content-Type"), "application/json")
        XCTAssertEqual(builtPost.httpBody, Data("{}".utf8))
        let get = MusicHTTPRequest(method: "GET", path: "/v1/me/library/playlists", query: ["limit": "5"])
        let builtGet = try XCTUnwrap(MusicKitTransport.urlRequest(for: get, timeout: 3))
        XCTAssertNil(builtGet.value(forHTTPHeaderField: "Content-Type"))
        XCTAssertNil(builtGet.httpBody)
    }

    func testNoRequestCarriesATokenOrAHeader() throws {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        _ = try library.addTracks(playlistID: "p.A", songIDs: ["100"])
        _ = try? library.playlists(limit: 1, offset: 0)
        // The request type has no header field: MusicKit adds both tokens.
        let names = Mirror(reflecting: transport.requests[0]).children.compactMap(\.label).sorted()
        XCTAssertEqual(names, ["body", "method", "path", "query"])
        for request in transport.requests {
            let text = String(decoding: request.body ?? Data(), as: UTF8.self).lowercased()
            XCTAssertFalse(text.contains("token") || text.contains("authorization"))
        }
    }

    func testAWriteOnlyReachesTheTwoLibraryPaths() throws {
        let account = Account()
        let (library, transport) = makeLibrary(account)
        _ = try library.addTracks(playlistID: "p.A", songIDs: ["100"])
        _ = try library.createPlaylist(name: "Mix", description: nil, songIDs: [])
        for request in transport.requests where request.method != "GET" {
            XCTAssertEqual(request.method, "POST")
            XCTAssertTrue(
                request.path == "/v1/me/library/playlists" || request.path == "/v1/me/library/playlists/p.A/tracks",
                request.path
            )
        }
    }

    func testNoMessageHoldsAnArgumentValue() {
        let secrets = ["Secret Song Title", "Hidden Playlist Name"]
        let transport = FakeMusicTransport { _ in throw MusicTransportError.noResponse }
        let library = RestMusicLibrary(transport: transport, timing: fast)
        let router = MusicRouter(library: library, context: .init(helperVersion: "t", macOSVersion: "14", allowRequestAccess: false))
        for (op, args) in [
            (RequestOp.searchCatalog, object([("text", .string(secrets[0]))])),
            (RequestOp.createPlaylist, object([("name", .string(secrets[1]))])),
        ] {
            do {
                _ = try router.handle(Request(token: testToken, op: op, args: args))
                XCTFail("expected an error")
            } catch let error as HelperError {
                for secret in secrets {
                    XCTAssertFalse(error.message.contains(secret))
                    XCTAssertFalse(String(describing: error).contains(secret))
                }
            } catch {
                XCTFail("unexpected \(error)")
            }
        }
    }
}
