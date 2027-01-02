import DomainSupport
import Foundation
import HelperCore

/// Bounds of the Photos domain.
public enum PhotoLimits {
    public static let maxAlbumsReturned = 500
    public static let defaultSearchLimit = 50
    public static let maxSearchLimit = 200
    public static let maxTitleBytes = 255
    public static let maxIdentifierBytes = 1024
    public static let defaultMaxPixels = 512
    public static let minMaxPixels = 64
    public static let maxMaxPixels = 1024
    /// One imported file. Its base64 form fits in `Limits.maxRequestBytes`.
    public static let maxImportBytes = 1024 * 1024
    public static let maxFilenameBytes = 255
}

/// Request router of the Photos domain. Pure logic over the library protocol,
/// so the tests drive it with a fake library and never touch real photos.
public struct PhotosRouter: Sendable {
    private let library: any PhotoLibrary
    private let context: DomainContext

    public init(library: any PhotoLibrary, context: DomainContext) {
        self.library = library
        self.context = context
    }

    var holdsHelper: Bool { library.holdsHelper }

    public func handle(_ request: Request) throws -> JSONValue {
        try handle(request, abandoned: { false })
    }

    /// `abandoned` is true when the server stopped waiting for the request.
    /// Each write checks it right before its change request.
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
        case .listAlbums:
            try request.args.rejectUnknown(allowed: ["limit", "kind"])
            try requireRead()
            return try listAlbums(request.args)
        case .searchAssets:
            try request.args.rejectUnknown(allowed: [
                "from", "to", "album_id", "media_type", "favorite",
                "limit", "offset", "include_location",
            ])
            try requireRead()
            return try searchAssets(request.args)
        case .getAsset:
            try request.args.rejectUnknown(allowed: ["id", "include_location"])
            try requireRead()
            return try getAsset(request.args)
        case .exportAsset:
            try request.args.rejectUnknown(allowed: ["id", "max_pixels"])
            try requireRead()
            return try exportAsset(request.args)
        case .updateAsset:
            try request.args.rejectUnknown(allowed: ["id", "favorite", "hidden"])
            try requireWrite()
            return try updateAsset(request.args, abandoned: abandoned)
        case .createAlbum:
            try request.args.rejectUnknown(allowed: ["title"])
            try requireWrite()
            let title = try albumTitle(request.args)
            return albumResult(try map { try library.createAlbum(title: title, abandoned: abandoned) })
        case .addToAlbum:
            try request.args.rejectUnknown(allowed: ["id", "album_id"])
            try requireWrite()
            let id = try identifier(request.args, "id")
            let albumID = try identifier(request.args, "album_id")
            return albumResult(try map { try library.addAsset(id: id, toAlbum: albumID, abandoned: abandoned) })
        case .removeFromAlbum:
            try request.args.rejectUnknown(allowed: ["id", "album_id"])
            try requireWrite()
            let id = try identifier(request.args, "id")
            let albumID = try identifier(request.args, "album_id")
            return albumResult(try map { try library.removeAsset(id: id, fromAlbum: albumID, abandoned: abandoned) })
        case .importAsset:
            try request.args.rejectUnknown(allowed: ["data", "filename", "content_type", "album_id"])
            try requireWrite()
            return try importAsset(request.args, abandoned: abandoned)
        default:
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
    }

    // MARK: - Operations

    private func statusResult(_ status: PhotoAuthorization? = nil) -> JSONValue {
        var object = JSONObject()
        object["helper_version"] = .string(context.helperVersion)
        object["macos_version"] = .string(context.macOSVersion)
        object["authorization"] = .string((status ?? library.authorizationStatus()).rawValue)
        return .object(object)
    }

    private func listAlbums(_ args: JSONObject) throws -> JSONValue {
        let limit = try args.optionalInt("limit") ?? PhotoLimits.maxAlbumsReturned
        guard (1...PhotoLimits.maxAlbumsReturned).contains(limit) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "limit must be between 1 and \(PhotoLimits.maxAlbumsReturned)"
            )
        }
        var kind: PhotoAlbum.Kind?
        if let text = try args.optionalString("kind") {
            guard let parsed = PhotoAlbum.Kind(rawValue: text) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "kind must be album, smart_album, or shared_album"
                )
            }
            kind = parsed
        }
        let rows = try map { try library.albums(limit: limit + 1, kind: kind) }
        let truncated = rows.count > limit
        let visible = truncated ? Array(rows.prefix(limit)) : rows
        var object = JSONObject()
        object["albums"] = .array(visible.map(\.json))
        object["truncated"] = .bool(truncated)
        return .object(object)
    }

    private func searchAssets(_ args: JSONObject) throws -> JSONValue {
        let from = try moment(args, "from")
        let to = try moment(args, "to")
        if let from, let to, from > to {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "from must not be after to"
            )
        }
        var query = PhotoQuery(
            from: from,
            to: to,
            limit: PhotoLimits.defaultSearchLimit,
            offset: 0,
            includeLocation: try args.optionalBool("include_location") ?? false
        )
        if let albumID = try args.optionalString("album_id") {
            query.albumID = try albumIdentifier(albumID)
        }
        if let mediaType = try args.optionalString("media_type") {
            guard let parsed = PhotoMediaType(rawValue: mediaType) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "media_type must be image, video, or other"
                )
            }
            query.mediaType = parsed
        }
        query.favorite = try args.optionalBool("favorite")
        let limit = try args.optionalInt("limit") ?? PhotoLimits.defaultSearchLimit
        guard (1...PhotoLimits.maxSearchLimit).contains(limit) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "limit must be between 1 and \(PhotoLimits.maxSearchLimit)"
            )
        }
        query.limit = limit
        let offset = try args.optionalInt("offset") ?? 0
        guard (0...1_000_000).contains(offset) else {
            throw HelperError.validation(ErrorReason.invalidField, "offset must not be negative")
        }
        query.offset = offset

        let result = try map { try library.assets(query) }
        var object = JSONObject()
        object["assets"] = .array(result.assets.map(\.json))
        object["truncated"] = .bool(result.truncated)
        if let next = result.nextOffset {
            object["next_offset"] = .number(Double(next))
        }
        return .object(object)
    }

    private func getAsset(_ args: JSONObject) throws -> JSONValue {
        let id = try identifier(args, "id")
        let includeLocation = try args.optionalBool("include_location") ?? false
        let asset = try map { try library.asset(id: id, includeLocation: includeLocation) }
        var object = JSONObject()
        object["asset"] = asset.json
        return .object(object)
    }

    private func exportAsset(_ args: JSONObject) throws -> JSONValue {
        let id = try identifier(args, "id")
        let maxPixels = try args.optionalInt("max_pixels") ?? PhotoLimits.defaultMaxPixels
        guard (PhotoLimits.minMaxPixels...PhotoLimits.maxMaxPixels).contains(maxPixels) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "max_pixels must be between \(PhotoLimits.minMaxPixels) and \(PhotoLimits.maxMaxPixels)"
            )
        }
        let export = try map { try library.jpeg(id: id, maxPixels: maxPixels) }
        var object = JSONObject()
        object["asset"] = export.asset.json
        object["mime_type"] = .string("image/jpeg")
        object["bytes"] = .number(Double(export.jpeg.count))
        object["width"] = .number(Double(export.width))
        object["height"] = .number(Double(export.height))
        object["downscaled"] = .bool(true)
        object["image_base64"] = .string(export.jpeg.base64EncodedString())
        return .object(object)
    }

    private func updateAsset(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        let id = try identifier(args, "id")
        let favorite = try args.optionalBool("favorite")
        let hidden = try args.optionalBool("hidden")
        guard favorite != nil || hidden != nil else {
            throw HelperError.validation(
                ErrorReason.missingField,
                "update_asset needs favorite or hidden"
            )
        }
        let asset = try map { try library.updateFlags(id: id, favorite: favorite, hidden: hidden, abandoned: abandoned) }
        var object = JSONObject()
        object["asset"] = asset.json
        return .object(object)
    }

    private func importAsset(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        let filename = try importFilename(args)
        guard let type = PhotoImportType(rawValue: try args.requiredString("content_type")) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "content_type must be one of \(PhotoImportType.allCases.map(\.rawValue).joined(separator: ", "))"
            )
        }
        let albumID = try args.optionalString("album_id").map(albumIdentifier)
        let encoded = try args.requiredString("data")
        // The encoded length bounds the decoded buffer before it exists.
        guard Truncation.byteCount(encoded) <= (PhotoLimits.maxImportBytes + 2) / 3 * 4 else {
            throw importTooLarge()
        }
        guard let data = Data(base64Encoded: encoded), !data.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "data must be standard padded base64")
        }
        guard data.count <= PhotoLimits.maxImportBytes else { throw importTooLarge() }
        let item = PhotoImport(data: data, filename: filename, type: type, albumID: albumID)
        let result = try map { try library.importMedia(item, abandoned: abandoned) }
        var object = JSONObject()
        object["asset"] = result.asset.json
        if let album = result.album { object["album"] = album.json }
        return .object(object)
    }

    private func importTooLarge() -> HelperError {
        .payloadTooLarge(ErrorReason.fieldTooLarge, "the file is larger than \(PhotoLimits.maxImportBytes) bytes")
    }

    // MARK: - Argument helpers

    /// PhotoKit stores any file name unchanged, a path included, so the name
    /// is checked here. The colon is a separator in the macOS file dialogs. A
    /// format character is invisible or reorders the text. The Go client
    /// applies the same rule, and both test suites read the table
    /// Tests/Fixtures/photo_filenames.json.
    private func importFilename(_ args: JSONObject) throws -> String {
        let name = try args.requiredText("filename", limit: PhotoLimits.maxFilenameBytes)
        let scalars = name.unicodeScalars
        let refused = scalars.contains { scalar in
            switch scalar.properties.generalCategory {
            case .control, .format, .lineSeparator, .paragraphSeparator: return true
            default: return scalar == "/" || scalar == "\\" || scalar == ":"
            }
        }
        guard !refused, let first = scalars.first, let last = scalars.last, name != ".", name != "..",
              !first.properties.isWhitespace, !last.properties.isWhitespace else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "filename must be a plain name without a path separator, a control or format character, or outer white space"
            )
        }
        return name
    }

    private func requireRead() throws {
        if let error = library.authorizationStatus().readError() { throw error }
    }

    private func requireWrite() throws {
        if let error = library.authorizationStatus().writeError() { throw error }
    }

    /// A caller identifier. The asset and album identifiers of PhotoKit hold
    /// upper- and lower-case letters, digits, and `._:@+=/-`.
    private func identifier(_ args: JSONObject, _ key: String) throws -> String {
        let text = try args.requiredString(key)
        guard !text.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "\(key) must not be empty")
        }
        guard Truncation.byteCount(text) <= PhotoLimits.maxIdentifierBytes else {
            throw HelperError.validation(ErrorReason.fieldTooLarge, "\(key) is too long")
        }
        return text
    }

    private func albumIdentifier(_ text: String) throws -> String {
        guard !text.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "album_id must not be empty")
        }
        guard Truncation.byteCount(text) <= PhotoLimits.maxIdentifierBytes else {
            throw HelperError.validation(ErrorReason.fieldTooLarge, "album_id is too long")
        }
        return text
    }

    private func albumTitle(_ args: JSONObject) throws -> String {
        let title = try args.requiredText("title", limit: PhotoLimits.maxTitleBytes)
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "title must not be blank")
        }
        return trimmed
    }

    private func moment(_ args: JSONObject, _ key: String) throws -> Date? {
        guard let text = try args.optionalString(key) else { return nil }
        guard let moment = MomentText.parse(text) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "\(key) must be an RFC 3339 date-time with an offset, for example 2026-07-01T00:00:00Z"
            )
        }
        return moment
    }

    private func albumResult(_ album: PhotoAlbum) -> JSONValue {
        var object = JSONObject()
        object["album"] = album.json
        return .object(object)
    }

    /// Runs one library call and maps its failure to a protocol error.
    private func map<Result>(_ body: () throws -> Result) throws -> Result {
        do {
            return try body()
        } catch let error as PhotoStoreError {
            throw Self.helperError(error)
        } catch let error as HelperError {
            throw error
        } catch {
            throw HelperError.internalFailure("the Photos library call failed", reason: ErrorReason.photoKitError)
        }
    }

    public static func helperError(_ error: PhotoStoreError) -> HelperError {
        switch error {
        case .notDetermined:
            return .authorization(
                ErrorReason.tccNotDetermined,
                "the Photos grant was not requested yet; run the helper authorize command"
            )
        case .denied:
            return .authorization(ErrorReason.tccDenied, "Photos access is denied")
        case .restricted:
            return .authorization(ErrorReason.tccRestricted, "Photos access is restricted")
        case .limited:
            return .authorization(
                ErrorReason.photosReadOnly,
                "Photos access is limited to a selection; change it to full access in System Settings, Privacy and Security, Photos"
            )
        case .albumMissing:
            return .notFound("the album does not exist", reason: ErrorReason.albumMissing)
        case .assetMissing:
            return .notFound("the photo does not exist", reason: ErrorReason.assetMissing)
        case .assetNotLocal:
            return .unavailable(
                ErrorReason.assetNotLocal,
                "the photo is in iCloud only; the helper never downloads a full original"
            )
        case .notAnImage:
            return .validation(ErrorReason.invalidField, "the asset is not a photo")
        case .tooLarge:
            return .payloadTooLarge(
                ErrorReason.fieldTooLarge,
                "the thumbnail is larger than the export bound"
            )
        case .unconfirmed:
            // The helper stops waiting but cannot cancel the change, so it
            // reports the timeout code. The client turns that into
            // outcome_unknown for a mutation.
            return .timeout(
                ErrorReason.changeUnconfirmed,
                "the Photos library did not confirm the change in time; read the album or photo again before a retry"
            )
        case .sharedAlbumReadOnly:
            return .validation(
                ErrorReason.sharedAlbumReadOnly,
                "the album is an iCloud Shared Album, which is read only"
            )
        case .albumNotEditable:
            return .validation(ErrorReason.albumNotEditable, "the album is not a personal album that allows this change")
        case .invalidMedia(let message):
            return .validation(ErrorReason.invalidMedia, message)
        case .abandoned:
            // The message and the code are those of the Reminders domain.
            return .timeout(
                ErrorReason.workTimeout,
                "the change was not made because the request timed out before it started"
            )
        case .failed(let message):
            return .internalFailure(message, reason: ErrorReason.photoKitError)
        }
    }
}
