import Foundation
import HelperCore

/// One request to the Apple Music API. The transport adds the host and both
/// tokens. No caller sets a token header.
public struct MusicHTTPRequest: Sendable, Equatable {
    public var method: String
    public var path: String
    public var query: [String: String]
    public var body: Data?

    public init(method: String, path: String, query: [String: String] = [:], body: Data? = nil) {
        self.method = method
        self.path = path
        self.query = query
        self.body = body
    }
}

/// The answer of the Apple Music API. A non-2xx status is an answer, not a
/// transport error.
public struct MusicHTTPResponse: Sendable, Equatable {
    public var status: Int
    public var body: Data

    public init(status: Int, body: Data = Data()) {
        self.status = status
        self.body = body
    }
}

/// No answer arrived.
public enum MusicTransportError: Error, Sendable, Equatable {
    case timedOut
    case noResponse
}

/// The only code that touches MusicKit. The tests replace it with a fake, so
/// no test opens a network connection.
public protocol MusicTransport: Sendable {
    func authorizationStatus() -> MusicAccess
    func requestAccess(timeout: TimeInterval) -> MusicAccess
    /// nil when the check could not run.
    func hasSubscription() -> Bool?
    /// The two-letter storefront of the account, lower case.
    func storefront() throws -> String
    func send(_ request: MusicHTTPRequest, timeout: TimeInterval) throws -> MusicHTTPResponse
}

/// Time bounds of the library. A test sets the poll interval to zero.
public struct MusicTiming: Sendable {
    public var requestSeconds: TimeInterval
    public var pollSeconds: TimeInterval
    public var readBackAttempts: Int

    public init(requestSeconds: TimeInterval = 3, pollSeconds: TimeInterval = 0.5, readBackAttempts: Int = 6) {
        self.requestSeconds = requestSeconds
        self.pollSeconds = pollSeconds
        self.readBackAttempts = readBackAttempts
    }
}

/// The Apple Music library over the Apple Music API. It sends each write once.
/// After a write it reads the result back. A reply without a body proves
/// nothing, so only a read confirms a change.
public struct RestMusicLibrary: AppleMusicLibrary {
    private let transport: any MusicTransport
    private let timing: MusicTiming

    public init(transport: any MusicTransport, timing: MusicTiming = MusicTiming()) {
        self.transport = transport
        self.timing = timing
    }

    public func authorizationStatus() -> MusicAccess { transport.authorizationStatus() }

    public func requestAccess(timeout: TimeInterval) -> MusicAccess { transport.requestAccess(timeout: timeout) }

    public func hasSubscription() -> Bool? { transport.hasSubscription() }

    // MARK: - Reads

    public func playlists(limit: Int, offset: Int) throws -> MusicPage<MusicPlaylist> {
        let response = try read(MusicHTTPRequest(
            method: "GET",
            path: "/v1/me/library/playlists",
            query: ["limit": String(limit), "offset": String(offset)]
        ))
        let root = Self.object(response.body)
        let rows = Self.dataRows(root).compactMap(Self.playlist)
        return MusicPage(items: rows, nextOffset: Self.next(root, offset: offset, count: rows.count))
    }

    public func playlist(id: String) throws -> MusicPlaylist {
        let response = try read(
            MusicHTTPRequest(method: "GET", path: "/v1/me/library/playlists/\(id)"),
            missing: .playlistMissing
        )
        guard let row = Self.dataRows(Self.object(response.body)).compactMap(Self.playlist).first else {
            throw MusicStoreError.playlistMissing
        }
        return row
    }

    public func tracks(playlistID: String, limit: Int, offset: Int) throws -> MusicPage<MusicEntry> {
        let response = try read(
            MusicHTTPRequest(
                method: "GET",
                path: "/v1/me/library/playlists/\(playlistID)/tracks",
                query: ["limit": String(limit), "offset": String(offset)]
            ),
            missing: .playlistMissing
        )
        let root = Self.object(response.body)
        let rows = Self.dataRows(root).compactMap { Self.entry($0, catalog: false, kind: nil) }
        let total = (root?["meta"] as? [String: Any])?["total"] as? Int
        return MusicPage(items: rows, nextOffset: Self.next(root, offset: offset, count: rows.count), total: total)
    }

    public func searchLibrary(text: String, kind: MusicKind, limit: Int) throws -> [MusicEntry] {
        let response = try read(MusicHTTPRequest(
            method: "GET",
            path: "/v1/me/library/search",
            query: ["term": text, "types": kind.libraryType, "limit": String(limit)]
        ))
        let results = Self.object(response.body)?["results"] as? [String: Any]
        let section = results?[kind.libraryType] as? [String: Any]
        return Self.dataRows(section).compactMap { Self.entry($0, catalog: false, kind: kind) }
    }

    public func searchCatalog(text: String, kind: MusicKind, limit: Int) throws -> [MusicEntry] {
        let storefront = try self.storefront()
        let response = try read(MusicHTTPRequest(
            method: "GET",
            path: "/v1/catalog/\(storefront)/search",
            query: ["term": text, "types": kind.catalogType, "limit": String(limit)]
        ))
        let results = Self.object(response.body)?["results"] as? [String: Any]
        let section = results?[kind.catalogType] as? [String: Any]
        return Self.dataRows(section).compactMap { Self.entry($0, catalog: true, kind: kind) }
    }

    public func recentlyPlayed(limit: Int) throws -> [MusicEntry] {
        let response = try read(MusicHTTPRequest(
            method: "GET",
            path: "/v1/me/recent/played/tracks",
            query: ["limit": String(limit), "types": "songs,library-songs"]
        ))
        return Self.dataRows(Self.object(response.body)).compactMap { Self.entry($0, catalog: false, kind: nil) }
    }

    // MARK: - Writes

    public func createPlaylist(
        name: String, description: String?, songIDs: [String], beforeWrite: () throws -> Void
    ) throws -> MusicWriteResult {
        // Reads first. The live probe of 2026-12-22 saw status 500 and code
        // 50001 for an unknown catalog identifier, and the count did not
        // change. Another response is possible, so the check stays before the
        // write and the call stops before any write.
        try requireKnownSongs(songIDs)

        var attributes: [String: Any] = ["name": name]
        if let description { attributes["description"] = description }
        var body: [String: Any] = ["attributes": attributes]
        if !songIDs.isEmpty {
            body["relationships"] = ["tracks": ["data": songIDs.map { ["id": $0, "type": "songs"] }]]
        }
        let response = try write(MusicHTTPRequest(
            method: "POST",
            path: "/v1/me/library/playlists",
            body: try Self.encode(body)
        ), beforeWrite: beforeWrite)
        // The create call takes no client token and returns no outcome that a
        // retry could check. Without an identifier there is nothing to read
        // back, so the outcome stays unknown.
        guard let created = Self.dataRows(Self.object(response.body)).compactMap(Self.playlist).first else {
            throw MusicStoreError.unconfirmed
        }
        let (seen, count) = readBack(playlistID: created.id, expectCount: songIDs.isEmpty ? nil : songIDs.count)
        var playlist = seen ?? created
        playlist.trackCount = count ?? (songIDs.isEmpty ? nil : playlist.trackCount)
        let confirmed = seen != nil && (songIDs.isEmpty || count == songIDs.count)
        return MusicWriteResult(playlist: playlist, added: songIDs.count, confirmed: confirmed)
    }

    public func addTracks(playlistID: String, songIDs: [String], beforeWrite: () throws -> Void) throws -> MusicWriteResult {
        let current = try playlist(id: playlistID)
        // Apple staff advise a canEdit check before an add. A playlist that
        // does not report canEdit counts as not editable.
        guard current.canEdit == true else { throw MusicStoreError.playlistNotEditable }
        try requireKnownSongs(songIDs)
        let before: Int? = try? trackTotal(playlistID: playlistID)

        let body: [String: Any] = ["data": songIDs.map { ["id": $0, "type": "songs"] }]
        _ = try write(MusicHTTPRequest(
            method: "POST",
            path: "/v1/me/library/playlists/\(playlistID)/tracks",
            body: try Self.encode(body)
        ), beforeWrite: beforeWrite)
        // 202 and 204 carry no body. Only a read shows the change.
        var confirmed = false
        var after: Int?
        if let known = before {
            let (_, count) = readBack(playlistID: playlistID, expectCount: known + songIDs.count)
            after = count
            confirmed = count == known + songIDs.count
        }
        var result = current
        result.trackCount = after
        return MusicWriteResult(playlist: result, added: songIDs.count, confirmed: confirmed)
    }

    // MARK: - Helpers

    private func requireKnownSongs(_ ids: [String]) throws {
        guard !ids.isEmpty else { return }
        let storefront = try self.storefront()
        let response = try read(MusicHTTPRequest(
            method: "GET",
            path: "/v1/catalog/\(storefront)/songs",
            query: ["ids": ids.joined(separator: ",")]
        ))
        let found = Set(Self.dataRows(Self.object(response.body)).compactMap { $0["id"] as? String })
        let unknown = ids.filter { !found.contains($0) }
        if !unknown.isEmpty { throw MusicStoreError.unknownCatalogIDs(count: unknown.count) }
    }

    private func storefront() throws -> String {
        let code: String
        do {
            code = try transport.storefront().lowercased()
        } catch {
            throw MusicStoreError.unavailable
        }
        guard code.utf8.count == 2, code.utf8.allSatisfy({ $0 >= 0x61 && $0 <= 0x7A }) else {
            throw MusicStoreError.failed("Apple Music returned a storefront that is not valid")
        }
        return code
    }

    /// The number of tracks of a playlist, or nil when Apple Music reports
    /// neither a total nor a complete page.
    private func trackTotal(playlistID: String) throws -> Int? {
        let page = try tracks(playlistID: playlistID, limit: 1, offset: 0)
        if let total = page.total { return total }
        return page.nextOffset == nil ? page.items.count : nil
    }

    /// Reads the playlist until it shows. With `expectCount` it also waits for
    /// the track count. It returns what the last read showed.
    private func readBack(playlistID: String, expectCount: Int?) -> (MusicPlaylist?, Int?) {
        var seen: MusicPlaylist?
        var count: Int?
        for attempt in 0..<max(1, timing.readBackAttempts) {
            if attempt > 0 && timing.pollSeconds > 0 { Thread.sleep(forTimeInterval: timing.pollSeconds) }
            if seen == nil { seen = try? playlist(id: playlistID) }
            guard seen != nil else { continue }
            guard let expectCount else { return (seen, nil) }
            count = try? trackTotal(playlistID: playlistID)
            if count == expectCount { return (seen, count) }
        }
        return (seen, count)
    }

    private func read(_ request: MusicHTTPRequest, missing: MusicStoreError? = nil) throws -> MusicHTTPResponse {
        let response: MusicHTTPResponse
        do {
            response = try transport.send(request, timeout: timing.requestSeconds)
        } catch {
            throw MusicStoreError.unavailable
        }
        if (200..<300).contains(response.status) { return response }
        if response.status == 404, let missing { throw missing }
        throw classify(response.status, ambiguous: false)
    }

    /// Sends a write once. A timeout or a 5xx answer leaves the outcome unknown.
    /// `beforeWrite` runs immediately before the POST, so an error from it
    /// means that nothing was sent.
    private func write(_ request: MusicHTTPRequest, beforeWrite: () throws -> Void) throws -> MusicHTTPResponse {
        try beforeWrite()
        let response: MusicHTTPResponse
        do {
            response = try transport.send(request, timeout: timing.requestSeconds)
        } catch {
            throw MusicStoreError.unconfirmed
        }
        if (200..<300).contains(response.status) { return response }
        throw classify(response.status, ambiguous: true)
    }

    private func classify(_ status: Int, ambiguous: Bool) -> MusicStoreError {
        switch status {
        case 401:
            let access = transport.authorizationStatus()
            return access == .authorized ? .rejected(status: status) : .access(access)
        case 403:
            return transport.hasSubscription() == false ? .subscriptionRequired : .rejected(status: status)
        case 429:
            return .rateLimited
        case 500...599:
            return ambiguous ? .unconfirmed : .unavailable
        default:
            return .rejected(status: status)
        }
    }

    private static func encode(_ body: [String: Any]) throws -> Data {
        do {
            return try JSONSerialization.data(withJSONObject: body, options: [.sortedKeys])
        } catch {
            throw MusicStoreError.failed("the request body could not be encoded")
        }
    }

    // MARK: - Parsing

    private static func object(_ data: Data) -> [String: Any]? {
        guard !data.isEmpty else { return nil }
        return (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
    }

    private static func dataRows(_ root: [String: Any]?) -> [[String: Any]] {
        (root?["data"] as? [[String: Any]]) ?? []
    }

    private static func next(_ root: [String: Any]?, offset: Int, count: Int) -> Int? {
        guard root?["next"] != nil, count > 0 else { return nil }
        return offset + count
    }

    private static func playlist(_ row: [String: Any]) -> MusicPlaylist? {
        guard let id = row["id"] as? String else { return nil }
        let attributes = row["attributes"] as? [String: Any] ?? [:]
        var description = (attributes["description"] as? [String: Any])?["standard"] as? String
        if description == nil { description = attributes["description"] as? String }
        return MusicPlaylist(
            id: id,
            name: attributes["name"] as? String ?? "",
            description: description,
            canEdit: attributes["canEdit"] as? Bool,
            dateAdded: attributes["dateAdded"] as? String,
            lastModified: attributes["lastModifiedDate"] as? String
        )
    }

    private static func entry(_ row: [String: Any], catalog: Bool, kind: MusicKind?) -> MusicEntry? {
        guard let id = row["id"] as? String else { return nil }
        let type = row["type"] as? String ?? ""
        let resolved: MusicKind
        if let kind {
            resolved = kind
        } else if type.hasSuffix("songs") {
            resolved = .song
        } else {
            return nil
        }
        let attributes = row["attributes"] as? [String: Any] ?? [:]
        let millis = attributes["durationInMillis"] as? Double
        let play = attributes["playParams"] as? [String: Any]
        return MusicEntry(
            id: id,
            kind: resolved,
            title: attributes["name"] as? String ?? "",
            artist: attributes["artistName"] as? String,
            album: attributes["albumName"] as? String,
            durationSeconds: millis.map { $0 / 1000 },
            catalogID: catalog ? id : play?["catalogId"] as? String,
            catalog: catalog || type == "songs" || type == "albums" || type == "artists"
        )
    }
}
