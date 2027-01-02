import DomainSupport
import Foundation
import HelperCore

/// Photos access level reported by the helper.
public enum PhotoAuthorization: String, Sendable, Equatable {
    case fullAccess = "full_access"
    /// The person selected a subset of the library. Reads work on that
    /// subset; writes need full access.
    case limited
    case denied
    case restricted
    case notDetermined = "not_determined"

    /// Reads need access of some kind.
    public func readError() -> HelperError? {
        switch self {
        case .fullAccess, .limited:
            return nil
        case .notDetermined:
            return .authorization(
                ErrorReason.tccNotDetermined,
                "the Photos grant was not requested yet; run the helper authorize command"
            )
        case .denied:
            return .authorization(ErrorReason.tccDenied, "Photos access is denied")
        case .restricted:
            return .authorization(ErrorReason.tccRestricted, "Photos access is restricted")
        }
    }

    /// A change needs full access: a limited selection does not name every
    /// album and item that a write can reach.
    public func writeError() -> HelperError? {
        if case .limited = self {
            return .authorization(
                ErrorReason.photosReadOnly,
                "Photos access is limited to a selection; change it to full access in System Settings, Privacy and Security, Photos"
            )
        }
        return readError()
    }
}

/// Media type of one asset, in protocol spelling.
public enum PhotoMediaType: String, Sendable, Equatable {
    case image
    case video
    case other
}

/// One album of the library.
public struct PhotoAlbum: Sendable, Equatable {
    public enum Kind: String, Sendable, Equatable {
        case album
        case smartAlbum = "smart_album"
        /// An iCloud Shared Album (PhotoKit subtype albumCloudShared). It is
        /// read only. PhotoKit names no owner, subscriber, or role for it, so
        /// no field of this type holds one.
        case sharedAlbum = "shared_album"
    }

    public var id: String
    public var title: String
    public var kind: Kind
    /// Estimated item count. nil when the library does not report one.
    public var count: Int?

    public init(id: String, title: String, kind: Kind, count: Int?) {
        self.id = id
        self.title = title
        self.kind = kind
        self.count = count
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["id"] = .string(id)
        object["title"] = .string(title)
        object["kind"] = .string(kind.rawValue)
        if let count {
            object["count"] = .number(Double(count))
        } else {
            object["count"] = .null
        }
        return .object(object)
    }
}

/// Metadata of one photo or video. Location is present only when the caller
/// asked for it.
public struct PhotoAsset: Sendable, Equatable {
    public var id: String
    public var createdAt: Date?
    public var modifiedAt: Date?
    public var mediaType: PhotoMediaType
    public var favorite: Bool
    public var hidden: Bool
    public var width: Int
    public var height: Int
    public var durationSeconds: Double?
    public var latitude: Double?
    public var longitude: Double?

    public init(
        id: String,
        createdAt: Date?,
        modifiedAt: Date?,
        mediaType: PhotoMediaType,
        favorite: Bool,
        hidden: Bool,
        width: Int,
        height: Int,
        durationSeconds: Double? = nil,
        latitude: Double? = nil,
        longitude: Double? = nil
    ) {
        self.id = id
        self.createdAt = createdAt
        self.modifiedAt = modifiedAt
        self.mediaType = mediaType
        self.favorite = favorite
        self.hidden = hidden
        self.width = width
        self.height = height
        self.durationSeconds = durationSeconds
        self.latitude = latitude
        self.longitude = longitude
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["id"] = .string(id)
        object["media_type"] = .string(mediaType.rawValue)
        object["favorite"] = .bool(favorite)
        object["hidden"] = .bool(hidden)
        object["width"] = .number(Double(width))
        object["height"] = .number(Double(height))
        if let createdAt {
            object["created_at"] = .string(TimestampText.text(createdAt))
        } else {
            object["created_at"] = .null
        }
        if let modifiedAt {
            object["modified_at"] = .string(TimestampText.text(modifiedAt))
        } else {
            object["modified_at"] = .null
        }
        if let durationSeconds {
            object["duration_seconds"] = .number(durationSeconds)
        }
        if let latitude, let longitude {
            var location = JSONObject()
            location["latitude"] = .number(latitude)
            location["longitude"] = .number(longitude)
            object["location"] = .object(location)
        }
        return .object(object)
    }
}

/// One search over the library.
public struct PhotoQuery: Sendable, Equatable {
    public var from: Date?
    public var to: Date?
    public var albumID: String?
    public var mediaType: PhotoMediaType?
    public var favorite: Bool?
    public var limit: Int
    public var offset: Int
    public var includeLocation: Bool

    public init(
        from: Date? = nil,
        to: Date? = nil,
        albumID: String? = nil,
        mediaType: PhotoMediaType? = nil,
        favorite: Bool? = nil,
        limit: Int,
        offset: Int,
        includeLocation: Bool
    ) {
        self.from = from
        self.to = to
        self.albumID = albumID
        self.mediaType = mediaType
        self.favorite = favorite
        self.limit = limit
        self.offset = offset
        self.includeLocation = includeLocation
    }
}

/// One downscaled JPEG of an asset.
public struct PhotoExport: Sendable, Equatable {
    public var asset: PhotoAsset
    public var jpeg: Data
    public var width: Int
    public var height: Int

    public init(asset: PhotoAsset, jpeg: Data, width: Int, height: Int) {
        self.asset = asset
        self.jpeg = jpeg
        self.width = width
        self.height = height
    }
}

/// Result of one search: the rows that fit, and whether more exist.
public struct PhotoSearchResult: Sendable, Equatable {
    public var assets: [PhotoAsset]
    public var truncated: Bool
    public var nextOffset: Int?

    public init(assets: [PhotoAsset], truncated: Bool, nextOffset: Int?) {
        self.assets = assets
        self.truncated = truncated
        self.nextOffset = nextOffset
    }
}

/// The file types that an import accepts, in protocol spelling.
public enum PhotoImportType: String, Sendable, Equatable, CaseIterable {
    case jpeg = "image/jpeg"
    case heic = "image/heic"
    case png = "image/png"
    case mp4 = "video/mp4"
    case quickTime = "video/quicktime"

    public var mediaType: PhotoMediaType {
        switch self {
        case .jpeg, .heic, .png: return .image
        case .mp4, .quickTime: return .video
        }
    }

    var uniformType: String {
        switch self {
        case .jpeg: return "public.jpeg"
        case .heic: return "public.heic"
        case .png: return "public.png"
        case .mp4: return "public.mpeg-4"
        case .quickTime: return "com.apple.quicktime-movie"
        }
    }

    var fileExtension: String {
        switch self {
        case .jpeg: return "jpg"
        case .heic: return "heic"
        case .png: return "png"
        case .mp4: return "mp4"
        case .quickTime: return "mov"
        }
    }
}

/// One image or video to import. The album is optional.
public struct PhotoImport: Sendable, Equatable {
    public var data: Data
    public var filename: String
    public var type: PhotoImportType
    public var albumID: String?

    public init(data: Data, filename: String, type: PhotoImportType, albumID: String?) {
        self.data = data
        self.filename = filename
        self.type = type
        self.albumID = albumID
    }
}

/// The asset that one import created, and its album when the caller named one.
public struct PhotoImportResult: Sendable, Equatable {
    public var asset: PhotoAsset
    public var album: PhotoAlbum?

    public init(asset: PhotoAsset, album: PhotoAlbum?) {
        self.asset = asset
        self.album = album
    }
}

/// Failures of the photo library, mapped to protocol errors by the router.
public enum PhotoStoreError: Error, Sendable, Equatable {
    case notDetermined
    case denied
    case restricted
    case limited
    case albumMissing
    case assetMissing
    case assetNotLocal
    case notAnImage
    case tooLarge
    /// The target is an iCloud Shared Album, which the helper never changes.
    case sharedAlbumReadOnly
    /// A removal or an import names an album that is not a personal album, or
    /// that PhotoKit does not let the helper change.
    case albumNotEditable
    /// The content of an import is not a complete file of its declared type.
    case invalidMedia(String)
    /// The server stopped waiting for the request before its change request,
    /// so the library was not changed.
    case abandoned
    /// The library did not confirm a change in time, so the change can still
    /// land. The client reports outcome_unknown, not a failure.
    case unconfirmed
    case failed(String)
}

/// Collects the rows of one album listing. The kind filter runs before the
/// limit, so rows of another kind never use a place of the limit. The PhotoKit
/// enumeration feeds this type, and the tests feed it directly.
struct AlbumCollector {
    let limit: Int
    let kind: PhotoAlbum.Kind?
    private(set) var rows: [PhotoAlbum] = []

    init(limit: Int, kind: PhotoAlbum.Kind?) {
        self.limit = limit
        self.kind = kind
    }

    /// True when the next row cannot find a place.
    var isFull: Bool { rows.count >= limit }

    /// Keeps the row when it has the wanted kind and a place is left.
    mutating func offer(_ row: PhotoAlbum) {
        guard !isFull else { return }
        if let kind, row.kind != kind { return }
        rows.append(row)
    }
}

/// The PhotoKit surface behind a protocol, so the router tests use a fake
/// library and never touch real photos.
public protocol PhotoLibrary: Sendable {
    func authorizationStatus() -> PhotoAuthorization
    func requestAccess(timeout: TimeInterval) -> PhotoAuthorization
    /// Lists albums, optionally only one kind. The filter applies before
    /// the limit, so a filtered listing is not cut by rows of other kinds.
    func albums(limit: Int, kind: PhotoAlbum.Kind?) throws -> [PhotoAlbum]
    func assets(_ query: PhotoQuery) throws -> PhotoSearchResult
    func asset(id: String, includeLocation: Bool) throws -> PhotoAsset
    func jpeg(id: String, maxPixels: Int) throws -> PhotoExport
    /// The writes check `abandoned` after their reads and immediately
    /// before the change request. They throw `PhotoStoreError.abandoned` and
    /// change nothing when it is true.
    func updateFlags(id: String, favorite: Bool?, hidden: Bool?, abandoned: () -> Bool) throws -> PhotoAsset
    func createAlbum(title: String, abandoned: () -> Bool) throws -> PhotoAlbum
    func addAsset(id: String, toAlbum albumID: String, abandoned: () -> Bool) throws -> PhotoAlbum
    /// Takes the asset out of a personal album. The asset stays in the library.
    func removeAsset(id: String, fromAlbum albumID: String, abandoned: () -> Bool) throws -> PhotoAlbum
    func importMedia(_ item: PhotoImport, abandoned: () -> Bool) throws -> PhotoImportResult
    /// True while an import that outlived its request still uses a file of
    /// this process.
    var holdsHelper: Bool { get }
}

public extension PhotoLibrary {
    var holdsHelper: Bool { false }
}

/// What one import asked PhotoKit for in its change block.
enum PhotoImportRequest: Sendable, Equatable {
    /// No change request exists, so nothing can land.
    case refused
    /// The creation request exists, so the asset can land. PhotoKit gave no
    /// placeholder when the identifier is nil.
    case requested(placeholder: String?)
}
