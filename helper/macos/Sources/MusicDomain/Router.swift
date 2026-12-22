import DomainSupport
import Foundation
import HelperCore

/// Bounds of the Music domain. The page sizes follow the documented limits of
/// the Apple Music API and stay unverified until the live probe of issue 340.
public enum MusicLimits {
    public static let defaultPlaylistLimit = 25
    public static let maxPlaylistLimit = 100
    public static let defaultTrackLimit = 100
    public static let maxTrackLimit = 100
    public static let defaultSearchLimit = 10
    public static let maxSearchLimit = 25
    public static let defaultRecentLimit = 10
    public static let maxRecentLimit = 30
    public static let maxSongIDs = 50
    public static let maxOffset = 100_000
    public static let maxNameBytes = 256
    public static let maxDescriptionBytes = 1024
    public static let maxSearchTextBytes = 256
    public static let maxIdentifierBytes = 64
    public static let maxCursorBytes = 16
    /// Work budget of one network Music call in seconds. It sits below the
    /// 15 s default exchange timeout of the server, so the helper reports
    /// work_timeout before the client ends the exchange. It covers the default
    /// of 10 s and the read back that follows a write.
    public static let workBudgetSeconds: TimeInterval = 12
}

/// Request router of the Music domain. Pure logic over the library protocol,
/// so the tests drive it with a fake library and never touch the network.
public struct MusicRouter: Sendable {
    private let library: any AppleMusicLibrary
    private let context: DomainContext

    public init(library: any AppleMusicLibrary, context: DomainContext) {
        self.library = library
        self.context = context
    }

    public func handle(_ request: Request) throws -> JSONValue {
        try handle(request, abandoned: { false })
    }

    /// `abandoned` returns true after the server stopped waiting for this
    /// request. A write checks it once, immediately before its POST, and does
    /// not send when it is true. This is the rule of the Reminders domain.
    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        switch request.op {
        case .status:
            try request.args.rejectUnknown(allowed: [])
            return statusResult()
        case .requestAccess:
            try request.args.rejectUnknown(allowed: [])
            guard context.allowRequestAccess else {
                throw HelperError.authorization(
                    ErrorReason.notAllowed,
                    "the helper was not started with --request-access"
                )
            }
            return statusResult(library.requestAccess(timeout: Limits.requestAccessSeconds))
        case .listPlaylists:
            try request.args.rejectUnknown(allowed: ["limit", "cursor"])
            try requireAccess()
            return try listPlaylists(request.args)
        case .getPlaylist:
            try request.args.rejectUnknown(allowed: ["id", "limit", "cursor"])
            try requireAccess()
            return try getPlaylist(request.args)
        case .searchLibrary:
            try request.args.rejectUnknown(allowed: ["text", "kind", "limit"])
            try requireAccess()
            return try search(request.args, catalog: false)
        case .searchCatalog:
            try request.args.rejectUnknown(allowed: ["text", "kind", "limit"])
            try requireAccess()
            return try search(request.args, catalog: true)
        case .recentlyPlayed:
            try request.args.rejectUnknown(allowed: ["limit"])
            try requireAccess()
            return try recentlyPlayed(request.args)
        case .createPlaylist:
            try request.args.rejectUnknown(allowed: ["name", "description", "song_ids"])
            try requireAccess()
            return try createPlaylist(request.args, abandoned: abandoned)
        case .addTracks:
            try request.args.rejectUnknown(allowed: ["id", "song_ids"])
            try requireAccess()
            return try addTracks(request.args, abandoned: abandoned)
        default:
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
    }

    // MARK: - Operations

    private func statusResult(_ access: MusicAccess? = nil) -> JSONValue {
        var object = JSONObject()
        object["helper_version"] = .string(context.helperVersion)
        object["macos_version"] = .string(context.macOSVersion)
        object["authorization"] = .string((access ?? library.authorizationStatus()).rawValue)
        return .object(object)
    }

    private func listPlaylists(_ args: JSONObject) throws -> JSONValue {
        let limit = try boundedLimit(args, default: MusicLimits.defaultPlaylistLimit, max: MusicLimits.maxPlaylistLimit)
        let offset = try cursorOffset(args)
        let page = try map { try library.playlists(limit: limit, offset: offset) }
        var object = JSONObject()
        object["playlists"] = .array(page.items.map(\.json))
        pageFields(&object, next: page.nextOffset)
        return .object(object)
    }

    private func getPlaylist(_ args: JSONObject) throws -> JSONValue {
        let id = try identifier(args, "id")
        let limit = try boundedLimit(args, default: MusicLimits.defaultTrackLimit, max: MusicLimits.maxTrackLimit)
        let offset = try cursorOffset(args)
        var playlist = try map { try library.playlist(id: id) }
        let page = try map { try library.tracks(playlistID: id, limit: limit, offset: offset) }
        if let total = page.total { playlist.trackCount = total }
        var object = JSONObject()
        object["playlist"] = playlist.json
        object["tracks"] = .array(page.items.map(\.json))
        pageFields(&object, next: page.nextOffset)
        return .object(object)
    }

    private func search(_ args: JSONObject, catalog: Bool) throws -> JSONValue {
        let text = try searchText(args)
        let kind = try kindArgument(args)
        let limit = try boundedLimit(args, default: MusicLimits.defaultSearchLimit, max: MusicLimits.maxSearchLimit)
        let rows = try map {
            catalog
                ? try library.searchCatalog(text: text, kind: kind, limit: limit)
                : try library.searchLibrary(text: text, kind: kind, limit: limit)
        }
        var object = JSONObject()
        object["items"] = .array(rows.prefix(limit).map(\.json))
        return .object(object)
    }

    private func recentlyPlayed(_ args: JSONObject) throws -> JSONValue {
        let limit = try boundedLimit(args, default: MusicLimits.defaultRecentLimit, max: MusicLimits.maxRecentLimit)
        let rows = try map { try library.recentlyPlayed(limit: limit) }
        var object = JSONObject()
        object["items"] = .array(rows.prefix(limit).map(\.json))
        return .object(object)
    }

    private func createPlaylist(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        let name = try playlistName(args)
        let description = try args.optionalText("description", limit: MusicLimits.maxDescriptionBytes)
        let songIDs = try songIdentifiers(args, required: false)
        return writeResult(try map {
            try library.createPlaylist(name: name, description: description, songIDs: songIDs) {
                try Self.requireNotAbandoned(abandoned)
            }
        })
    }

    private func addTracks(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        let id = try identifier(args, "id")
        let songIDs = try songIdentifiers(args, required: true)
        return writeResult(try map {
            try library.addTracks(playlistID: id, songIDs: songIDs) {
                try Self.requireNotAbandoned(abandoned)
            }
        })
    }

    // MARK: - Argument helpers

    /// The same error and text as the Reminders write queue.
    private static func requireNotAbandoned(_ abandoned: () -> Bool) throws {
        guard !abandoned() else {
            throw HelperError.timeout(
                ErrorReason.workTimeout,
                "the change was not made because the request timed out before it started"
            )
        }
    }

    private func requireAccess() throws {
        if let error = library.authorizationStatus().error() { throw error }
    }

    private func pageFields(_ object: inout JSONObject, next: Int?) {
        object["truncated"] = .bool(next != nil)
        if let next {
            object["next_cursor"] = .string("c\(next)")
        }
    }

    private func boundedLimit(_ args: JSONObject, default fallback: Int, max: Int) throws -> Int {
        let limit = try args.optionalInt("limit") ?? fallback
        guard (1...max).contains(limit) else {
            throw HelperError.validation(ErrorReason.invalidField, "limit must be between 1 and \(max)")
        }
        return limit
    }

    /// A cursor is the text "c" and a decimal offset, as the helper issued it.
    private func cursorOffset(_ args: JSONObject) throws -> Int {
        guard let cursor = try args.optionalString("cursor") else { return 0 }
        guard Truncation.byteCount(cursor) <= MusicLimits.maxCursorBytes,
              cursor.hasPrefix("c"),
              let offset = Int(cursor.dropFirst()),
              (0...MusicLimits.maxOffset).contains(offset),
              String(offset) == String(cursor.dropFirst())
        else {
            throw HelperError.validation(ErrorReason.invalidField, "cursor is not one that this tool returned")
        }
        return offset
    }

    /// An Apple Music identifier goes into a request path, so it holds only
    /// letters, digits, dot, underscore, and dash.
    static func isIdentifier(_ text: String) -> Bool {
        guard !text.isEmpty, Truncation.byteCount(text) <= MusicLimits.maxIdentifierBytes else { return false }
        return text.utf8.allSatisfy { byte in
            (byte >= 0x30 && byte <= 0x39) || (byte >= 0x41 && byte <= 0x5A)
                || (byte >= 0x61 && byte <= 0x7A) || byte == 0x2E || byte == 0x5F || byte == 0x2D
        }
    }

    private func identifier(_ args: JSONObject, _ key: String) throws -> String {
        let text = try args.requiredString(key)
        guard !text.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "\(key) must not be empty")
        }
        guard Truncation.byteCount(text) <= MusicLimits.maxIdentifierBytes else {
            throw HelperError.validation(ErrorReason.fieldTooLarge, "\(key) is too long")
        }
        guard Self.isIdentifier(text) else {
            throw HelperError.validation(ErrorReason.invalidField, "\(key) is not an Apple Music identifier")
        }
        return text
    }

    private func songIdentifiers(_ args: JSONObject, required: Bool) throws -> [String] {
        guard let value = args["song_ids"] else {
            if required {
                throw HelperError.validation(ErrorReason.missingField, "song_ids is required")
            }
            return []
        }
        guard case .array(let rows) = value else {
            throw HelperError.validation(ErrorReason.invalidField, "song_ids must be an array of strings")
        }
        if required && rows.isEmpty {
            throw HelperError.validation(ErrorReason.invalidField, "song_ids must not be empty")
        }
        guard rows.count <= MusicLimits.maxSongIDs else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "song_ids holds at most \(MusicLimits.maxSongIDs) identifiers"
            )
        }
        var seen = Set<String>()
        var result: [String] = []
        for row in rows {
            guard let text = row.stringValue, Self.isIdentifier(text) else {
                throw HelperError.validation(ErrorReason.invalidField, "song_ids holds an identifier that is not valid")
            }
            guard seen.insert(text).inserted else {
                throw HelperError.validation(ErrorReason.invalidField, "song_ids repeats an identifier")
            }
            result.append(text)
        }
        return result
    }

    private func playlistName(_ args: JSONObject) throws -> String {
        let name = try args.requiredText("name", limit: MusicLimits.maxNameBytes)
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "name must not be blank")
        }
        return trimmed
    }

    private func searchText(_ args: JSONObject) throws -> String {
        let text = try args.requiredText("text", limit: MusicLimits.maxSearchTextBytes)
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "text must not be blank")
        }
        return trimmed
    }

    private func kindArgument(_ args: JSONObject) throws -> MusicKind {
        guard let text = try args.optionalString("kind") else { return .song }
        guard let kind = MusicKind(rawValue: text) else {
            throw HelperError.validation(ErrorReason.invalidField, "kind must be song, album, or artist")
        }
        return kind
    }

    private func writeResult(_ result: MusicWriteResult) -> JSONValue {
        var object = JSONObject()
        object["playlist"] = result.playlist.json
        object["added"] = .number(Double(result.added))
        object["confirmed"] = .bool(result.confirmed)
        return .object(object)
    }

    /// Runs one library call and maps its failure to a protocol error.
    private func map<Result>(_ body: () throws -> Result) throws -> Result {
        do {
            return try body()
        } catch let error as MusicStoreError {
            throw Self.helperError(error)
        } catch let error as HelperError {
            throw error
        } catch {
            throw HelperError.internalFailure("the Apple Music call failed", reason: ErrorReason.musicError)
        }
    }

    public static func helperError(_ error: MusicStoreError) -> HelperError {
        switch error {
        case .access(let access):
            return access.error()
                ?? .internalFailure("the Apple Music call failed", reason: ErrorReason.musicError)
        case .subscriptionRequired:
            return .authorization(
                ErrorReason.subscriptionRequired,
                "the Apple Account has no Apple Music subscription with a cloud library"
            )
        case .playlistMissing:
            return .notFound("the playlist does not exist", reason: ErrorReason.playlistMissing)
        case .playlistNotEditable:
            return .authorization(
                ErrorReason.playlistNotEditable,
                "Apple Music does not allow edits to this playlist"
            )
        case .unknownCatalogIDs(let count):
            return .validation(
                ErrorReason.unknownCatalogID,
                "\(count) song identifier(s) are not in the Apple Music catalog; nothing was added"
            )
        case .rejected(let status):
            return .internalFailure(
                "Apple Music refused the call with status \(status)",
                reason: ErrorReason.musicError
            )
        case .rateLimited:
            return .unavailable(ErrorReason.musicRateLimited, "Apple Music asked the helper to slow down")
        case .unconfirmed:
            // The helper stops waiting but cannot cancel the change, so it
            // reports the timeout code. The client turns that into
            // outcome_unknown for a mutation.
            return .timeout(
                ErrorReason.changeUnconfirmed,
                "Apple Music did not confirm the change in time; read the playlist again before a retry"
            )
        case .unavailable:
            return .unavailable(ErrorReason.musicUnreachable, "Apple Music did not answer in time")
        case .failed(let message):
            return .internalFailure(message, reason: ErrorReason.musicError)
        }
    }
}
