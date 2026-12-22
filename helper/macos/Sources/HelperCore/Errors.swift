import Foundation

/// Protocol error codes, verbatim from the contract.
public enum ErrorCode: String, Sendable, Equatable {
    case validation
    case notFound = "not_found"
    case conflict
    case authorization
    case unavailable
    case payloadTooLarge = "payload_too_large"
    case timeout
    /// The upstream service limits the calls. The error carries a retry delay.
    case rateLimited = "rate_limited"
    case internalError = "internal"
}

/// Stable reason strings. The contract lists a few; these are the ones this
/// helper emits.
public enum ErrorReason {
    public static let badToken = "bad_token"
    public static let notAllowed = "not_allowed"
    public static let listReadOnly = "list_read_only"
    public static let stale = "stale"
    public static let tccNotDetermined = "tcc_not_determined"
    public static let tccDenied = "tcc_denied"
    public static let tccRestricted = "tcc_restricted"
    public static let tccWriteOnly = "tcc_write_only"
    public static let tooManyResults = "too_many_results"
    public static let unknownOp = "unknown_op"
    public static let unknownField = "unknown_field"
    public static let missingField = "missing_field"
    public static let invalidField = "invalid_field"
    public static let fieldTooLarge = "field_too_large"
    public static let insecureTokenFile = "insecure_token_file"
    public static let eventKitError = "eventkit_error"
    /// A PhotoKit call failed. The Photos domain uses it in place of eventkit_error.
    public static let photoKitError = "photokit_error"
    /// A file system call failed. The Drive domain uses it in place of eventkit_error.
    public static let fileError = "file_error"
    public static let badRequest = "bad_request"
    public static let unknownDomain = "unknown_domain"
    public static let domainNotEnabled = "domain_not_enabled"
    public static let requestTooLarge = "request_too_large"
    public static let responseTooLarge = "response_too_large"
    public static let readTimeout = "read_timeout"
    public static let workTimeout = "work_timeout"
    public static let busy = "busy"
    public static let missing = "missing"
    public static let listMissing = "list_missing"
    public static let listExists = "list_exists"
    public static let defaultList = "default_list"
    public static let listNotEmpty = "list_not_empty"

    // iCloud Drive reasons.
    public static let outsideRoot = "outside_root"
    public static let symlinkRefused = "symlink_refused"
    public static let notDirectory = "not_a_directory"
    public static let alreadyExists = "already_exists"
    public static let notDownloaded = "not_downloaded"
    public static let notUbiquitous = "not_ubiquitous"
    public static let notText = "not_text"
    public static let rootUnavailable = "root_unavailable"
    public static let directoryNotEmpty = "directory_not_empty"

    // Photos reasons.
    public static let albumMissing = "album_missing"
    public static let assetMissing = "asset_missing"
    public static let assetNotLocal = "asset_not_local"
    public static let photosReadOnly = "photos_read_only"
    /// An album write that targets an iCloud Shared Album. PhotoKit reports no
    /// edit capability on it, so the helper refuses before any change request.
    public static let sharedAlbumReadOnly = "shared_album_read_only"
    /// The library did not confirm a change in time. The change can still
    /// land, so the client answers outcome_unknown for a mutation.
    public static let changeUnconfirmed = "change_unconfirmed"
    /// A version_id that resolves to no version of any file the helper checked.
    public static let versionNotFound = "version_not_found"
    /// A version_id that belongs to another file than the path.
    public static let versionNotForItem = "version_not_for_item"
    /// A restore of the version that is already the current content.
    public static let versionIsCurrent = "version_is_current"
    public static let versionIsConflict = "version_is_conflict"

    // Maps reasons. The tools send their text to Apple, so no reason or
    // message names a caller value.
    /// The call budget is spent, or MapKit refused the call as a throttle.
    public static let appleRateLimit = "apple_rate_limit"
    /// A search or a geocode found nothing.
    public static let noResult = "no_result"
    /// MapKit has no route for the pair, or it declined to answer.
    public static let noDirection = "no_direction"
    /// Another MapKit error, or the call timeout.
    public static let upstream = "upstream"
    public static let invalidMode = "invalid_mode"
    public static let invalidCoordinate = "invalid_coordinate"
    public static let invalidPlace = "invalid_place"
    public static let invalidRadius = "invalid_radius"
    public static let invalidLimit = "invalid_limit"
    public static let invalidDeparture = "invalid_departure"
    public static let departureTooFar = "departure_too_far"
    public static let emptyText = "empty_text"

    // Apple Music reasons.
    /// An Apple Music call failed. The Music domain uses it in place of eventkit_error.
    public static let musicError = "music_error"
    public static let subscriptionRequired = "subscription_required"
    public static let playlistMissing = "playlist_missing"
    public static let playlistNotEditable = "playlist_not_editable"
    public static let unknownCatalogID = "unknown_catalog_id"
    public static let musicRateLimited = "music_rate_limited"
    public static let musicUnreachable = "music_unreachable"
}

public struct HelperError: Error, Sendable, Equatable {
    public let code: ErrorCode
    public let reason: String
    public let message: String
    public let currentLastModified: String?
    /// Seconds before a caller retries. Only a rate limit sets it.
    public let retryAfterSeconds: Int?
    /// Short machine values that name an upstream failure, for example the
    /// error domain and code. Never a caller value.
    public let details: [String: String]

    public init(
        code: ErrorCode,
        reason: String,
        message: String,
        currentLastModified: String? = nil,
        retryAfterSeconds: Int? = nil,
        details: [String: String] = [:]
    ) {
        self.code = code
        self.reason = reason
        self.message = message
        self.currentLastModified = currentLastModified
        self.retryAfterSeconds = retryAfterSeconds
        self.details = details
    }

    public static func validation(_ reason: String, _ message: String) -> HelperError {
        HelperError(code: .validation, reason: reason, message: message)
    }

    public static func notFound(_ message: String, reason: String = ErrorReason.missing) -> HelperError {
        HelperError(code: .notFound, reason: reason, message: message)
    }

    public static func conflict(_ reason: String, _ message: String, current: String?) -> HelperError {
        HelperError(code: .conflict, reason: reason, message: message, currentLastModified: current)
    }

    public static func authorization(_ reason: String, _ message: String) -> HelperError {
        HelperError(code: .authorization, reason: reason, message: message)
    }

    public static func unavailable(_ reason: String, _ message: String) -> HelperError {
        HelperError(code: .unavailable, reason: reason, message: message)
    }

    public static func payloadTooLarge(_ reason: String, _ message: String) -> HelperError {
        HelperError(code: .payloadTooLarge, reason: reason, message: message)
    }

    public static func timeout(_ reason: String, _ message: String) -> HelperError {
        HelperError(code: .timeout, reason: reason, message: message)
    }

    public static func rateLimited(
        _ reason: String, _ message: String, retryAfterSeconds: Int
    ) -> HelperError {
        HelperError(
            code: .rateLimited, reason: reason, message: message,
            retryAfterSeconds: retryAfterSeconds
        )
    }

    /// The reason defaults to eventkit_error for the Reminders domain. Other
    /// domains name the reason of their own framework.
    public static func internalFailure(
        _ message: String, reason: String = ErrorReason.eventKitError
    ) -> HelperError {
        HelperError(code: .internalError, reason: reason, message: message)
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["code"] = .string(code.rawValue)
        object["reason"] = .string(reason)
        object["message"] = .string(message)
        if let currentLastModified {
            object["current_last_modified"] = .string(currentLastModified)
        }
        if let retryAfterSeconds {
            object["retry_after_seconds"] = .number(Double(retryAfterSeconds))
        }
        if !details.isEmpty {
            var detailObject = JSONObject()
            for key in details.keys.sorted() {
                detailObject[key] = .string(details[key] ?? "")
            }
            object["details"] = .object(detailObject)
        }
        return .object(object)
    }
}

/// Errors raised by a store implementation. The router maps them to protocol
/// errors.
public enum StoreError: Error, Sendable, Equatable {
    case notFound
    case listNotFound
    case listExists
    case readOnlyList(String)
    case failed(String)
    case unavailable(String)
}
