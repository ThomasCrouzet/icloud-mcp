import Foundation
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import MusicDomain

/// Fake Apple Music library: records the calls and returns canned values. No
/// test in this file uses MusicKit or the network.
final class FakeAppleMusicLibrary: AppleMusicLibrary, @unchecked Sendable {
    var access: MusicAccess = .authorized
    var subscription: Bool? = true
    var playlistRows: [MusicPlaylist] = []
    var nextOffset: Int?
    var trackRows: [MusicEntry] = []
    var trackTotal: Int?
    var entries: [MusicEntry] = []
    var failure: MusicStoreError?
    var otherFailure: (any Error)?
    private(set) var calls: [String] = []
    private(set) var lastOffset: Int?
    private(set) var lastLimit: Int?
    private(set) var lastSongIDs: [String] = []
    private let lock = NSLock()

    func authorizationStatus() -> MusicAccess { access }
    func requestAccess(timeout: TimeInterval) -> MusicAccess { access }
    func hasSubscription() -> Bool? { subscription }

    func playlists(limit: Int, offset: Int) throws -> MusicPage<MusicPlaylist> {
        note("playlists")
        lastLimit = limit
        lastOffset = offset
        try fail()
        return MusicPage(items: playlistRows, nextOffset: nextOffset)
    }

    func playlist(id: String) throws -> MusicPlaylist {
        note("playlist")
        try fail()
        return playlistRows.first { $0.id == id } ?? MusicPlaylist(id: id, name: "Road trip", canEdit: true)
    }

    func tracks(playlistID: String, limit: Int, offset: Int) throws -> MusicPage<MusicEntry> {
        note("tracks")
        lastLimit = limit
        lastOffset = offset
        try fail()
        return MusicPage(items: trackRows, nextOffset: nextOffset, total: trackTotal)
    }

    func searchLibrary(text: String, kind: MusicKind, limit: Int) throws -> [MusicEntry] {
        note("searchLibrary")
        lastLimit = limit
        try fail()
        return entries
    }

    func searchCatalog(text: String, kind: MusicKind, limit: Int) throws -> [MusicEntry] {
        note("searchCatalog")
        lastLimit = limit
        try fail()
        return entries
    }

    func recentlyPlayed(limit: Int) throws -> [MusicEntry] {
        note("recentlyPlayed")
        lastLimit = limit
        try fail()
        return entries
    }

    func createPlaylist(
        name: String, description: String?, songIDs: [String], beforeWrite: () throws -> Void
    ) throws -> MusicWriteResult {
        note("createPlaylist")
        lastSongIDs = songIDs
        try beforeWrite()
        try fail()
        return MusicWriteResult(
            playlist: MusicPlaylist(id: "p.NEW", name: name, description: description, canEdit: true),
            added: songIDs.count,
            confirmed: true
        )
    }

    func addTracks(playlistID: String, songIDs: [String], beforeWrite: () throws -> Void) throws -> MusicWriteResult {
        note("addTracks")
        lastSongIDs = songIDs
        try beforeWrite()
        try fail()
        return MusicWriteResult(
            playlist: MusicPlaylist(id: playlistID, name: "Road trip", canEdit: true, trackCount: songIDs.count),
            added: songIDs.count,
            confirmed: true
        )
    }

    private func fail() throws {
        if let failure { throw failure }
        if let otherFailure { throw otherFailure }
    }

    private func note(_ name: String) {
        lock.lock()
        calls.append(name)
        lock.unlock()
    }

    func count(_ name: String) -> Int {
        lock.lock()
        defer { lock.unlock() }
        return calls.filter { $0 == name }.count
    }

    var total: Int {
        lock.lock()
        defer { lock.unlock() }
        return calls.count
    }
}

private func musicRouter(_ library: FakeAppleMusicLibrary, allowRequestAccess: Bool = false) -> MusicRouter {
    MusicRouter(
        library: library,
        context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: allowRequestAccess)
    )
}

private func callMusic(_ router: MusicRouter, _ op: RequestOp, _ args: JSONObject = JSONObject()) throws -> JSONValue {
    try router.handle(Request(token: testToken, domain: MusicDomain.domainName, op: op, args: args))
}

private func musicError(
    _ router: MusicRouter,
    _ op: RequestOp,
    _ args: JSONObject = JSONObject(),
    file: StaticString = #filePath,
    line: UInt = #line
) -> HelperError? {
    do {
        _ = try callMusic(router, op, args)
        XCTFail("expected an error", file: file, line: line)
        return nil
    } catch let error as HelperError {
        return error
    } catch {
        XCTFail("unexpected error \(error)", file: file, line: line)
        return nil
    }
}

private func ids(_ values: String...) -> JSONValue {
    .array(values.map { .string($0) })
}

final class MusicRouterTests: XCTestCase {
    func testNetworkCallsGetAWorkBudgetBelowTheExchangeTimeout() {
        let domain = MusicDomain(
            library: FakeAppleMusicLibrary(),
            context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: true)
        )
        XCTAssertNil(domain.workBudget(.status))
        XCTAssertNil(domain.workBudget(.requestAccess))
        for op in [RequestOp.listPlaylists, .getPlaylist, .searchLibrary, .searchCatalog,
                   .recentlyPlayed, .createPlaylist, .addTracks] {
            XCTAssertEqual(domain.workBudget(op), MusicLimits.workBudgetSeconds, "\(op.rawValue)")
        }
        // The server keeps the 15 s default helper exchange timeout for Music.
        XCTAssertLessThanOrEqual(MusicLimits.workBudgetSeconds, 12)
        XCTAssertLessThan(MusicLimits.workBudgetSeconds, 15)
    }

    func testStatusReportsTheAuthorization() throws {
        let library = FakeAppleMusicLibrary()
        library.access = .notDetermined
        let result = try callMusic(musicRouter(library), .status)
        XCTAssertEqual(field(result, "authorization")?.stringValue, "not_determined")
        XCTAssertEqual(field(result, "helper_version")?.stringValue, "test")
        XCTAssertEqual(library.total, 0)
    }

    func testRequestAccessIsRefusedWithoutTheFlag() {
        let error = musicError(musicRouter(FakeAppleMusicLibrary()), .requestAccess)
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.notAllowed)
    }

    func testRequestAccessReportsTheNewStatus() throws {
        let library = FakeAppleMusicLibrary()
        library.access = .authorized
        let result = try callMusic(musicRouter(library, allowRequestAccess: true), .requestAccess)
        XCTAssertEqual(field(result, "authorization")?.stringValue, "authorized")
    }

    // MARK: - Authorization and subscription are distinct reasons

    func testEachAccessStateHasItsOwnReason() {
        var reasons = Set<String>()
        for access in [MusicAccess.notDetermined, .denied, .restricted] {
            let library = FakeAppleMusicLibrary()
            library.access = access
            let error = musicError(musicRouter(library), .listPlaylists)
            XCTAssertEqual(error?.code, .authorization)
            reasons.insert(error?.reason ?? "")
            // The router stops before it calls the library.
            XCTAssertEqual(library.total, 0)
        }
        XCTAssertEqual(reasons, [ErrorReason.tccNotDetermined, ErrorReason.tccDenied, ErrorReason.tccRestricted])
    }

    func testMissingSubscriptionHasADistinctReason() {
        let library = FakeAppleMusicLibrary()
        library.failure = .subscriptionRequired
        let error = musicError(musicRouter(library), .listPlaylists)
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.subscriptionRequired)
        XCTAssertNotEqual(error?.reason, ErrorReason.tccDenied)
    }

    func testAnAccessFailureInsideACallKeepsItsReason() {
        let library = FakeAppleMusicLibrary()
        library.failure = .access(.denied)
        XCTAssertEqual(musicError(musicRouter(library), .listPlaylists)?.reason, ErrorReason.tccDenied)
    }

    func testEveryWriteChecksAccessFirst() {
        let library = FakeAppleMusicLibrary()
        library.access = .denied
        let router = musicRouter(library)
        XCTAssertEqual(musicError(router, .createPlaylist, object([("name", .string("Mix"))]))?.reason, ErrorReason.tccDenied)
        XCTAssertEqual(
            musicError(router, .addTracks, object([("id", .string("p.A")), ("song_ids", ids("1"))]))?.reason,
            ErrorReason.tccDenied
        )
        XCTAssertEqual(library.total, 0)
    }

    // MARK: - Error mapping

    func testStoreErrorsMapToProtocolErrors() {
        let table: [(MusicStoreError, ErrorCode, String)] = [
            (.playlistMissing, .notFound, ErrorReason.playlistMissing),
            (.playlistNotEditable, .authorization, ErrorReason.playlistNotEditable),
            (.unknownCatalogIDs(count: 2), .validation, ErrorReason.unknownCatalogID),
            (.rejected(status: 400), .internalError, ErrorReason.musicError),
            (.rateLimited, .unavailable, ErrorReason.musicRateLimited),
            (.unavailable, .unavailable, ErrorReason.musicUnreachable),
            (.unconfirmed, .timeout, ErrorReason.changeUnconfirmed),
            (.failed("x"), .internalError, ErrorReason.musicError),
        ]
        for (store, code, reason) in table {
            let mapped = MusicRouter.helperError(store)
            XCTAssertEqual(mapped.code, code, "\(store)")
            XCTAssertEqual(mapped.reason, reason, "\(store)")
        }
    }

    func testAnUnknownErrorTypeBecomesAnInternalErrorWithoutItsText() {
        struct Leaky: Error, CustomStringConvertible { var description: String { "Secret Song Title" } }
        let library = FakeAppleMusicLibrary()
        library.otherFailure = Leaky()
        let error = musicError(musicRouter(library), .listPlaylists)
        XCTAssertEqual(error?.code, .internalError)
        XCTAssertEqual(error?.reason, ErrorReason.musicError)
        XCTAssertFalse(error?.message.contains("Secret") ?? true)
    }

    func testAnUnconfirmedWriteIsAWriteOnceTimeout() {
        let library = FakeAppleMusicLibrary()
        library.failure = .unconfirmed
        let router = musicRouter(library)
        let error = musicError(router, .addTracks, object([("id", .string("p.A")), ("song_ids", ids("1"))]))
        XCTAssertEqual(error?.code, .timeout)
        XCTAssertEqual(error?.reason, ErrorReason.changeUnconfirmed)
        XCTAssertEqual(library.count("addTracks"), 1)

        let created = musicError(router, .createPlaylist, object([("name", .string("Mix"))]))
        XCTAssertEqual(created?.reason, ErrorReason.changeUnconfirmed)
        XCTAssertEqual(library.count("createPlaylist"), 1)
    }

    // MARK: - Reads: bounds and cursors

    func testListPlaylistsUsesTheDefaultAndTheMaximumLimit() throws {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        _ = try callMusic(router, .listPlaylists)
        XCTAssertEqual(library.lastLimit, MusicLimits.defaultPlaylistLimit)
        XCTAssertEqual(library.lastOffset, 0)
        _ = try callMusic(router, .listPlaylists, object([("limit", .number(100))]))
        XCTAssertEqual(library.lastLimit, 100)
        for bad in [0, -1, 101] {
            let error = musicError(router, .listPlaylists, object([("limit", .number(Double(bad)))]))
            XCTAssertEqual(error?.reason, ErrorReason.invalidField, "limit \(bad)")
        }
    }

    func testACursorRoundTrips() throws {
        let library = FakeAppleMusicLibrary()
        library.playlistRows = [MusicPlaylist(id: "p.A", name: "A", canEdit: true)]
        library.nextOffset = 25
        let router = musicRouter(library)
        let first = try callMusic(router, .listPlaylists)
        XCTAssertEqual(field(first, "next_cursor")?.stringValue, "c25")
        XCTAssertEqual(field(first, "truncated")?.boolValue, true)
        library.nextOffset = nil
        let second = try callMusic(router, .listPlaylists, object([("cursor", .string("c25"))]))
        XCTAssertEqual(library.lastOffset, 25)
        XCTAssertNil(field(second, "next_cursor"))
        XCTAssertEqual(field(second, "truncated")?.boolValue, false)
    }

    func testACursorThatTheToolDidNotIssueIsRefused() {
        let router = musicRouter(FakeAppleMusicLibrary())
        for bad in ["25", "c-1", "c01", "cx", "c", "c100001", "c1234567890123456", " c5"] {
            let error = musicError(router, .listPlaylists, object([("cursor", .string(bad))]))
            XCTAssertEqual(error?.code, .validation, bad)
        }
    }

    func testGetPlaylistReturnsTracksAndTheTotal() throws {
        let library = FakeAppleMusicLibrary()
        library.trackRows = [MusicEntry(id: "i.1", kind: .song, title: "One", artist: "A", album: "B", durationSeconds: 61, catalogID: "123")]
        library.trackTotal = 9
        let result = try callMusic(musicRouter(library), .getPlaylist, object([("id", .string("p.ABC"))]))
        XCTAssertEqual(field(result, "playlist", "track_count")?.intValue, 9)
        XCTAssertEqual(field(result, "tracks")?.arrayValue?.count, 1)
        XCTAssertEqual(library.lastLimit, MusicLimits.defaultTrackLimit)
    }

    func testSearchBoundsAndKinds() throws {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        _ = try callMusic(router, .searchLibrary, object([("text", .string("blue"))]))
        XCTAssertEqual(library.lastLimit, MusicLimits.defaultSearchLimit)
        _ = try callMusic(router, .searchCatalog, object([("text", .string("blue")), ("kind", .string("album")), ("limit", .number(25))]))
        XCTAssertEqual(library.lastLimit, 25)
        for args in [
            object([("text", .string("blue")), ("limit", .number(26))]),
            object([("text", .string("blue")), ("kind", .string("playlist"))]),
            object([("text", .string("   "))]),
            object([("text", .string(String(repeating: "a", count: 257)))]),
            object([("kind", .string("song"))]),
        ] {
            XCTAssertEqual(musicError(router, .searchCatalog, args)?.code, .validation)
        }
        XCTAssertEqual(library.count("searchCatalog"), 2 - 1 + 0 + 0, "only the valid catalog search reached the library")
    }

    func testRecentlyPlayedBounds() throws {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        _ = try callMusic(router, .recentlyPlayed)
        XCTAssertEqual(library.lastLimit, MusicLimits.defaultRecentLimit)
        _ = try callMusic(router, .recentlyPlayed, object([("limit", .number(30))]))
        XCTAssertEqual(library.lastLimit, 30)
        XCTAssertEqual(musicError(router, .recentlyPlayed, object([("limit", .number(31))]))?.code, .validation)
    }

    func testUnknownFieldsAreRefused() {
        let router = musicRouter(FakeAppleMusicLibrary())
        XCTAssertEqual(musicError(router, .listPlaylists, object([("offset", .number(1))]))?.reason, ErrorReason.unknownField)
        XCTAssertEqual(musicError(router, .status, object([("x", .null)]))?.reason, ErrorReason.unknownField)
        XCTAssertEqual(
            musicError(router, .createPlaylist, object([("name", .string("Mix")), ("rename", .bool(true))]))?.reason,
            ErrorReason.unknownField
        )
    }

    // MARK: - Writes: validation

    func testIdentifiersThatCouldEditARequestPathAreRefused() {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        for bad in ["", "p.A/tracks", "../me", "p.A?x=1", "p A", "p.\u{e9}", String(repeating: "a", count: 65)] {
            XCTAssertEqual(musicError(router, .getPlaylist, object([("id", .string(bad))]))?.code, .validation, bad)
            XCTAssertEqual(
                musicError(router, .addTracks, object([("id", .string(bad)), ("song_ids", ids("1"))]))?.code,
                .validation,
                bad
            )
        }
        XCTAssertEqual(library.total, 0)
    }

    func testCreateValidatesBeforeAnyCall() {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        let tooMany = JSONValue.array((0..<51).map { .string(String($0)) })
        for args in [
            object([]),
            object([("name", .string("  "))]),
            object([("name", .string(String(repeating: "n", count: 257)))]),
            object([("name", .string("Mix")), ("description", .string(String(repeating: "d", count: 1025)))]),
            object([("name", .string("Mix")), ("song_ids", .string("1"))]),
            object([("name", .string("Mix")), ("song_ids", ids("1", "1"))]),
            object([("name", .string("Mix")), ("song_ids", ids("1/2"))]),
            object([("name", .string("Mix")), ("song_ids", tooMany)]),
        ] {
            XCTAssertEqual(musicError(router, .createPlaylist, args)?.code, .validation)
        }
        XCTAssertEqual(library.total, 0)
    }

    func testAddNeedsSongIdentifiers() {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        XCTAssertEqual(musicError(router, .addTracks, object([("id", .string("p.A"))]))?.reason, ErrorReason.missingField)
        XCTAssertEqual(
            musicError(router, .addTracks, object([("id", .string("p.A")), ("song_ids", .array([]))]))?.reason,
            ErrorReason.invalidField
        )
        XCTAssertEqual(library.total, 0)
    }

    func testCreateAndAddReturnTheConfirmationFlag() throws {
        let library = FakeAppleMusicLibrary()
        let router = musicRouter(library)
        let created = try callMusic(router, .createPlaylist, object([
            ("name", .string("  Road trip  ")), ("description", .string("d")), ("song_ids", ids("100", "200")),
        ]))
        XCTAssertEqual(field(created, "playlist", "name")?.stringValue, "Road trip")
        XCTAssertEqual(field(created, "added")?.intValue, 2)
        XCTAssertEqual(field(created, "confirmed")?.boolValue, true)
        XCTAssertEqual(library.lastSongIDs, ["100", "200"])
        let added = try callMusic(router, .addTracks, object([("id", .string("p.A")), ("song_ids", ids("300"))]))
        XCTAssertEqual(field(added, "added")?.intValue, 1)
        XCTAssertEqual(library.count("createPlaylist"), 1)
        XCTAssertEqual(library.count("addTracks"), 1)
    }

    // MARK: - Module

    func testOnlyTheTwoWritesAreMutations() {
        let domain = MusicDomain(library: FakeAppleMusicLibrary(), context: DomainContext(helperVersion: "t", macOSVersion: "14", allowRequestAccess: false))
        for op in MusicDomain.operations {
            XCTAssertEqual(domain.isMutation(op), op == .createPlaylist || op == .addTracks, op.rawValue)
            XCTAssertEqual(domain.isMutation(op), op.isMutation, op.rawValue)
        }
        XCTAssertTrue(domain.isInteractive(.requestAccess))
        XCTAssertFalse(domain.isInteractive(.listPlaylists))
        XCTAssertEqual(MusicDomain.operations.count, 9)
    }

    func testTheModuleRefusesTheOperationsOfOtherDomains() {
        let domain = MusicDomain(library: FakeAppleMusicLibrary(), context: DomainContext(helperVersion: "t", macOSVersion: "14", allowRequestAccess: false))
        for op in [RequestOp.listAlbums, .readFile, .create, .delete] {
            do {
                _ = try domain.handle(Request(token: testToken, domain: "music", op: op), abandoned: { false })
                XCTFail("expected a refusal for \(op)")
            } catch let error as HelperError {
                XCTAssertEqual(error.reason, ErrorReason.unknownOp)
            } catch {
                XCTFail("unexpected \(error)")
            }
        }
    }

    func testNoRenameRemoveOrDeleteOperationExists() {
        let names = Set(MusicDomain.operations.map(\.rawValue))
        for forbidden in ["rename_playlist", "remove_tracks", "delete_playlist", "update_playlist", "play", "artwork"] {
            XCTAssertFalse(names.contains(forbidden))
        }
    }
}
