import Foundation

/// Operations of the domains that this helper serves. A new domain adds its
/// operations here on purpose: the envelope rejects an operation that no
/// domain declares.
public enum RequestOp: String, Sendable, CaseIterable {
    case status
    case requestAccess = "request_access"
    case listLists = "list_lists"
    case search
    case get
    case create
    case update
    case delete
    case createList = "create_list"
    case updateList = "update_list"
    case deleteList = "delete_list"

    // iCloud Drive operations. A path names an item inside the iCloud Drive
    // root, never the root itself for a write.
    case listItems = "list_items"
    case readFile = "read_file"
    case createFolder = "create_folder"
    case writeFile = "write_file"
    case moveItem = "move_item"
    case downloadItem = "download_item"
    case evictItem = "evict_item"
    case listVersions = "list_versions"
    case readVersion = "read_version"
    case restoreVersion = "restore_version"

    // Photos operations.
    case listAlbums = "list_albums"
    case searchAssets = "search_assets"
    case getAsset = "get_asset"
    case exportAsset = "export_asset"
    case updateAsset = "update_asset"
    case createAlbum = "create_album"
    case addToAlbum = "add_to_album"

    // Maps operations. Each one sends its text to Apple and writes nothing.
    case travelTime = "travel_time"
    case searchPlaces = "search_places"
    case geocode
    case reverseGeocode = "reverse_geocode"

    // Apple Music operations.
    case listPlaylists = "list_playlists"
    case getPlaylist = "get_playlist"
    case searchLibrary = "search_library"
    case searchCatalog = "search_catalog"
    case recentlyPlayed = "recently_played"
    case createPlaylist = "create_playlist"
    case addTracks = "add_tracks"

    /// True for the operations that change user data. One mutation runs at a
    /// time in the helper.
    public var isMutation: Bool {
        switch self {
        case .create, .update, .delete,
             .createList, .updateList, .deleteList,
             .createFolder, .writeFile, .moveItem, .evictItem, .restoreVersion,
             .updateAsset, .createAlbum, .addToAlbum,
             .createPlaylist, .addTracks:
            return true
        case .status, .requestAccess, .listLists, .search, .get,
             .listItems, .readFile, .downloadItem, .listVersions, .readVersion,
             .listAlbums, .searchAssets, .getAsset, .exportAsset,
             .travelTime, .searchPlaces, .geocode, .reverseGeocode,
             .listPlaylists, .getPlaylist, .searchLibrary, .searchCatalog, .recentlyPlayed:
            return false
        }
    }
}

public struct Request: Sendable, Equatable {
    public var token: String
    /// Domain module that serves the request, for example "reminders".
    public var domain: String
    public var op: RequestOp
    public var args: JSONObject

    public init(token: String, domain: String = "", op: RequestOp, args: JSONObject = JSONObject()) {
        self.token = token
        self.domain = domain
        self.op = op
        self.args = args
    }
}

/// Envelope codec. Unknown fields are rejected at the envelope and at the
/// argument level. Version 2 added the domain field; version 3 added the
/// alarm, recurrence, location, and completion fields and the list
/// operations.
public enum Envelope {
    public static let version = 3
    public static let tokenLength = 64
    public static let maxDomainBytes = 64

    public static let allowedKeys: Set<String> = ["v", "domain", "token", "op", "args"]

    public static func decodeRequest(_ body: Data) throws -> Request {
        let value: JSONValue
        do {
            value = try JSONParser.parse(body)
        } catch {
            throw HelperError.validation(ErrorReason.badRequest, "request is not valid JSON")
        }
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.badRequest, "request must be a JSON object")
        }
        return try decodeRequest(object: object)
    }

    public static func decodeRequest(object: JSONObject) throws -> Request {
        for key in object.keys where !allowedKeys.contains(key) {
            throw HelperError.validation(ErrorReason.unknownField, "unknown envelope field: \(key)")
        }
        guard let version = object["v"]?.intValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: v")
        }
        guard version == self.version else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "unsupported version: \(version); this helper speaks version \(self.version)"
            )
        }
        guard let tokenValue = object["token"]?.stringValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: token")
        }
        guard isTokenText(tokenValue) else {
            throw HelperError.validation(ErrorReason.invalidField, "token must be 64 hex characters")
        }
        guard let domainValue = object["domain"]?.stringValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: domain")
        }
        guard isDomainText(domainValue) else {
            throw HelperError.validation(ErrorReason.invalidField, "domain must be a lower-case name")
        }
        guard let opValue = object["op"]?.stringValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: op")
        }
        guard let operation = RequestOp(rawValue: opValue) else {
            throw HelperError.validation(ErrorReason.unknownOp, "unknown op: \(opValue)")
        }
        var args = JSONObject()
        if let argsValue = object["args"] {
            guard let argsObject = argsValue.objectValue else {
                throw HelperError.validation(ErrorReason.invalidField, "args must be an object")
            }
            args = argsObject
        }
        return Request(token: tokenValue, domain: domainValue, op: operation, args: args)
    }

    public static func success(_ result: JSONValue) -> JSONValue {
        var object = JSONObject()
        object["v"] = .number(Double(version))
        object["ok"] = .bool(true)
        object["result"] = result
        return .object(object)
    }

    public static func failure(_ error: HelperError) -> JSONValue {
        var object = JSONObject()
        object["v"] = .number(Double(version))
        object["ok"] = .bool(false)
        object["error"] = error.json
        return .object(object)
    }

    public static func isTokenText(_ text: String) -> Bool {
        let bytes = Array(text.utf8)
        guard bytes.count == tokenLength else { return false }
        return bytes.allSatisfy { byte in
            (byte >= 48 && byte <= 57) || (byte >= 65 && byte <= 70) || (byte >= 97 && byte <= 102)
        }
    }

    /// A domain name is 1 to 64 lower-case letters, digits, and underscores.
    public static func isDomainText(_ text: String) -> Bool {
        let bytes = Array(text.utf8)
        guard !bytes.isEmpty, bytes.count <= maxDomainBytes else { return false }
        return bytes.allSatisfy { byte in
            (byte >= 97 && byte <= 122) || (byte >= 48 && byte <= 57) || byte == 95
        }
    }
}
