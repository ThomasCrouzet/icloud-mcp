import DomainSupport
import Foundation
import HelperCore

/// Apple Music access level reported by the helper. MusicKit calls the same
/// states `MusicAuthorization.Status`.
public enum MusicAccess: String, Sendable, Equatable {
    case authorized
    case denied
    case restricted
    case notDetermined = "not_determined"

    /// Every read and write needs the grant.
    public func error() -> HelperError? {
        switch self {
        case .authorized:
            return nil
        case .notDetermined:
            return .authorization(
                ErrorReason.tccNotDetermined,
                "the Apple Music grant was not requested yet; run the helper authorize command"
            )
        case .denied:
            return .authorization(ErrorReason.tccDenied, "Apple Music access is denied")
        case .restricted:
            return .authorization(ErrorReason.tccRestricted, "Apple Music access is restricted")
        }
    }
}

/// Kind of a library or catalog item, in protocol spelling.
public enum MusicKind: String, Sendable, Equatable, CaseIterable {
    case song
    case album
    case artist

    /// Result key of a library search response.
    var libraryType: String { "library-\(rawValue)s" }
    /// Result key of a catalog search response.
    var catalogType: String { "\(rawValue)s" }
}

/// One library playlist. A playlist that the user cannot edit stays readable.
public struct MusicPlaylist: Sendable, Equatable {
    public var id: String
    public var name: String
    public var description: String?
    public var canEdit: Bool?
    public var dateAdded: String?
    public var lastModified: String?
    /// nil when Apple Music does not report a count.
    public var trackCount: Int?

    public init(
        id: String,
        name: String,
        description: String? = nil,
        canEdit: Bool? = nil,
        dateAdded: String? = nil,
        lastModified: String? = nil,
        trackCount: Int? = nil
    ) {
        self.id = id
        self.name = name
        self.description = description
        self.canEdit = canEdit
        self.dateAdded = dateAdded
        self.lastModified = lastModified
        self.trackCount = trackCount
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["id"] = .string(id)
        object["name"] = .string(name)
        object["description"] = description.map { .string($0) } ?? .null
        object["can_edit"] = canEdit.map { .bool($0) } ?? .null
        object["date_added"] = dateAdded.map { .string($0) } ?? .null
        object["last_modified"] = lastModified.map { .string($0) } ?? .null
        object["track_count"] = trackCount.map { .number(Double($0)) } ?? .null
        return .object(object)
    }
}

/// One song, album, or artist, from the library, the catalog, or the history.
public struct MusicEntry: Sendable, Equatable {
    public var id: String
    public var kind: MusicKind
    public var title: String
    public var artist: String?
    public var album: String?
    public var durationSeconds: Double?
    /// The catalog identifier of a library song, when Apple Music names one.
    public var catalogID: String?
    /// True for an item of the catalog, false for an item of the library.
    public var catalog: Bool

    public init(
        id: String,
        kind: MusicKind,
        title: String,
        artist: String? = nil,
        album: String? = nil,
        durationSeconds: Double? = nil,
        catalogID: String? = nil,
        catalog: Bool = false
    ) {
        self.id = id
        self.kind = kind
        self.title = title
        self.artist = artist
        self.album = album
        self.durationSeconds = durationSeconds
        self.catalogID = catalogID
        self.catalog = catalog
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["id"] = .string(id)
        object["kind"] = .string(kind.rawValue)
        object["title"] = .string(title)
        object["artist"] = artist.map { .string($0) } ?? .null
        object["album"] = album.map { .string($0) } ?? .null
        object["duration_seconds"] = durationSeconds.map { .number($0) } ?? .null
        object["catalog_id"] = catalogID.map { .string($0) } ?? .null
        object["source"] = .string(catalog ? "catalog" : "library")
        return .object(object)
    }
}

/// One page of a list. `nextOffset` is nil on the last page.
public struct MusicPage<Item: Sendable & Equatable>: Sendable, Equatable {
    public var items: [Item]
    public var nextOffset: Int?
    /// The count of all items, when Apple Music reports it.
    public var total: Int?

    public init(items: [Item], nextOffset: Int?, total: Int? = nil) {
        self.items = items
        self.nextOffset = nextOffset
        self.total = total
    }
}

/// The result of a write. `confirmed` is true only when a read after the
/// write showed the change.
public struct MusicWriteResult: Sendable, Equatable {
    public var playlist: MusicPlaylist
    public var added: Int
    public var confirmed: Bool

    public init(playlist: MusicPlaylist, added: Int, confirmed: Bool) {
        self.playlist = playlist
        self.added = added
        self.confirmed = confirmed
    }
}

/// Failures of a library call. The router maps each one to a protocol error.
public enum MusicStoreError: Error, Sendable, Equatable {
    case access(MusicAccess)
    /// The account has no Apple Music subscription, or no cloud library.
    case subscriptionRequired
    case playlistMissing
    /// `canEdit` is false or absent.
    case playlistNotEditable
    /// The live probe of 2026-12-22 saw status 500 and code 50001 for an
    /// unknown catalog identifier, with no change to the count. Another
    /// response is possible, so the library refuses the call before the write.
    case unknownCatalogIDs(count: Int)
    /// Apple Music refused the call. `status` is the HTTP status.
    case rejected(status: Int)
    case rateLimited
    /// No answer arrived, or the answer does not prove the outcome. The
    /// change can still land.
    case unconfirmed
    /// A read found no answer in time. Nothing changed.
    case unavailable
    case failed(String)
}

/// Everything that the Music router needs from Apple Music. The real library
/// talks to Apple Music through MusicKit; the tests use a fake.
public protocol AppleMusicLibrary: Sendable {
    func authorizationStatus() -> MusicAccess
    func requestAccess(timeout: TimeInterval) -> MusicAccess
    /// nil when the check could not run.
    func hasSubscription() -> Bool?

    func playlists(limit: Int, offset: Int) throws -> MusicPage<MusicPlaylist>
    func playlist(id: String) throws -> MusicPlaylist
    func tracks(playlistID: String, limit: Int, offset: Int) throws -> MusicPage<MusicEntry>
    func searchLibrary(text: String, kind: MusicKind, limit: Int) throws -> [MusicEntry]
    func searchCatalog(text: String, kind: MusicKind, limit: Int) throws -> [MusicEntry]
    func recentlyPlayed(limit: Int) throws -> [MusicEntry]

    /// Sends one write. It never retries. `beforeWrite` runs once, immediately
    /// before the POST and after every read of the call. It throws to stop the
    /// write, as the router does when the server stopped waiting.
    func createPlaylist(
        name: String, description: String?, songIDs: [String], beforeWrite: () throws -> Void
    ) throws -> MusicWriteResult
    /// Sends one write. It never retries. See `createPlaylist`.
    func addTracks(playlistID: String, songIDs: [String], beforeWrite: () throws -> Void) throws -> MusicWriteResult
}

public extension AppleMusicLibrary {
    /// A write with no abandonment check, for callers that have no request.
    func createPlaylist(name: String, description: String?, songIDs: [String]) throws -> MusicWriteResult {
        try createPlaylist(name: name, description: description, songIDs: songIDs, beforeWrite: {})
    }

    func addTracks(playlistID: String, songIDs: [String]) throws -> MusicWriteResult {
        try addTracks(playlistID: playlistID, songIDs: songIDs, beforeWrite: {})
    }
}
