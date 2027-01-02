import DomainSupport
import Foundation
import HelperCore

/// Kind of one item in iCloud Drive.
public enum DriveKind: String, Sendable, Equatable {
    case file
    case folder
    /// A symbolic link. The helper reports it and never follows it.
    case symlink
    case other
}

/// iCloud download state of one item, from
/// `URLResourceValues.ubiquitousItemDownloadingStatus` plus the downloading
/// flag. A plain local folder reports `not_ubiquitous`.
public enum DriveDownloadState: String, Sendable, Equatable {
    case current
    case downloaded
    case notDownloaded = "not_downloaded"
    case downloading
    case notUbiquitous = "not_ubiquitous"
}

/// Modification time of one item at the full precision of the file system.
/// APFS keeps nanoseconds. A Date holds binary seconds and loses them, so the
/// store reads the time with lstat and keeps the two integer parts.
public struct DriveModified: Sendable, Equatable, Comparable {
    public var seconds: Int
    public var nanoseconds: Int

    public init(seconds: Int, nanoseconds: Int) {
        self.seconds = seconds
        self.nanoseconds = nanoseconds
    }

    /// The modification time of one path, read without a cache and without
    /// following a final symbolic link, or nil when the path is absent.
    public init?(path: String) {
        var info = stat()
        guard lstat(path, &info) == 0 else { return nil }
        self.init(seconds: Int(info.st_mtimespec.tv_sec), nanoseconds: Int(info.st_mtimespec.tv_nsec))
    }

    public static func < (lhs: DriveModified, rhs: DriveModified) -> Bool {
        (lhs.seconds, lhs.nanoseconds) < (rhs.seconds, rhs.nanoseconds)
    }

    /// Reads the nanosecond wire text of a valid moment, or returns nil.
    public static func parse(_ value: String) -> DriveModified? {
        guard value.utf8.count == 30, isExact(value), let nanoseconds = Int(value.dropLast().suffix(9)),
              let moment = TimestampText.parse(String(value.prefix(19)) + ".000Z")
        else { return nil }
        return DriveModified(seconds: Int(moment.timeIntervalSince1970.rounded()), nanoseconds: nanoseconds)
    }

    /// Wire text: UTC with nanoseconds, YYYY-MM-DDTHH:MM:SS.nnnnnnnnnZ. The
    /// text has a fixed width, so text order is time order.
    public var text: String {
        var time = time_t(seconds)
        var parts = tm()
        gmtime_r(&time, &parts)
        return String(
            format: "%04d-%02d-%02dT%02d:%02d:%02d.%09dZ",
            parts.tm_year + 1900, parts.tm_mon + 1, parts.tm_mday,
            parts.tm_hour, parts.tm_min, parts.tm_sec, Int32(nanoseconds)
        )
    }

    /// True for the nanosecond wire text of a valid moment, or for the
    /// millisecond text of an earlier release. A millisecond value never
    /// equals the current text, so the store returns stale with the new value.
    public static func isExact(_ value: String) -> Bool {
        if TimestampText.isExact(value) { return true }
        let bytes = Array(value.utf8)
        guard bytes.count == 30, bytes[19] == UInt8(ascii: "."), bytes[29] == UInt8(ascii: "Z") else {
            return false
        }
        let digits = UInt8(ascii: "0")...UInt8(ascii: "9")
        guard bytes[20..<29].allSatisfy({ digits.contains($0) }) else { return false }
        return TimestampText.isExact(String(value.prefix(19)) + ".000Z")
    }
}

/// Metadata of one item. `path` is the canonical absolute path inside the
/// root, so a caller can pass it back to another tool.
public struct DriveItem: Sendable, Equatable {
    public var path: String
    public var name: String
    public var kind: DriveKind
    public var size: Int?
    public var modified: DriveModified?
    public var downloadState: DriveDownloadState

    public init(
        path: String,
        name: String,
        kind: DriveKind,
        size: Int?,
        modified: DriveModified?,
        downloadState: DriveDownloadState
    ) {
        self.path = path
        self.name = name
        self.kind = kind
        self.size = size
        self.modified = modified
        self.downloadState = downloadState
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["path"] = .string(path)
        object["name"] = .string(name)
        object["kind"] = .string(kind.rawValue)
        if let size {
            object["size"] = .number(Double(size))
        } else {
            object["size"] = .null
        }
        if let modified {
            object["modified"] = .string(modified.text)
        } else {
            object["modified"] = .null
        }
        object["download_state"] = .string(downloadState.rawValue)
        return .object(object)
    }
}

/// Text content of one file, with the byte count that the helper read.
public struct DriveText: Sendable, Equatable {
    public var path: String
    public var content: String
    /// Bytes of the file, from the file system, before the read bound.
    public var size: Int
    /// Bytes actually returned in `content`.
    public var bytes: Int
    public var truncated: Bool
    public var downloadState: DriveDownloadState

    public init(
        path: String,
        content: String,
        size: Int,
        bytes: Int,
        truncated: Bool,
        downloadState: DriveDownloadState
    ) {
        self.path = path
        self.content = content
        self.size = size
        self.bytes = bytes
        self.truncated = truncated
        self.downloadState = downloadState
    }
}

/// One row of a version list. `versionID` is the standard base64 of the
/// archived persistent identifier. It is opaque to every caller.
public struct DriveVersion: Sendable, Equatable {
    public var versionID: String
    public var modified: DriveModified
    /// False when a read downloads the version first.
    public var local: Bool
    /// Read only. The helper never resolves a conflict.
    public var conflict: Bool
    public var current: Bool

    public init(versionID: String, modified: DriveModified, local: Bool, conflict: Bool, current: Bool) {
        self.versionID = versionID
        self.modified = modified
        self.local = local
        self.conflict = conflict
        self.current = current
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["version_id"] = .string(versionID)
        object["modified"] = .string(modified.text)
        object["local"] = .bool(local)
        object["conflict"] = .bool(conflict)
        object["current"] = .bool(current)
        return .object(object)
    }
}

/// The versions that exist for one file, cut at the row bound.
public struct DriveVersionList: Sendable, Equatable {
    public var versions: [DriveVersion]
    public var truncated: Bool

    public init(versions: [DriveVersion], truncated: Bool) {
        self.versions = versions
        self.truncated = truncated
    }
}

/// The file after a restore, and the size of the restored content. The store
/// returns it only when a read-back found the text of the version in the file.
public struct DriveRestore: Sendable, Equatable {
    public var item: DriveItem
    public var bytes: Int

    public init(item: DriveItem, bytes: Int) {
        self.item = item
        self.bytes = bytes
    }
}

/// Failures of the Drive store, mapped to protocol errors by the router.
public enum DriveStoreError: Error, Sendable, Equatable {
    case rootUnavailable
    case denied
    case notFound
    case notDirectory
    case notFile
    case alreadyExists
    /// The item changed since the caller read it. `current` is the new
    /// modification token.
    case stale(current: String?)
    case outsideRoot
    case symlinkRefused
    /// A folder that holds entries needs an explicit recursive delete.
    case directoryNotEmpty
    case notDownloaded
    case notUbiquitous
    case notText
    /// The version_id resolves to no version of the file.
    case versionNotFound
    /// The version_id belongs to another file.
    case versionNotForItem
    /// The version is the current content, so a restore changes nothing.
    case versionIsCurrent
    case versionIsConflict
    /// The version has another file name extension than the file. The system
    /// call would rename the file and could replace another file.
    case versionTypeDiffers
    /// The restore replaced the file, but the helper could not finish the
    /// steps after the replace. The file changed, so the outcome is unknown.
    case restoreResultUnknown
    /// The restore replaced the file, but iCloud did not report the file as uploaded in the
    /// bound. The change can still land.
    case uploadUnconfirmed
    /// One folder holds more names than one search call reads.
    case searchTooLarge
    case failed(String)
}

/// The file system surface behind a protocol, so the router tests use a fake
/// store and the path rules are tested without iCloud Drive.
public protocol DriveStore: Sendable {
    /// True when the helper can enumerate the root.
    func isRootAvailable() -> Bool
    /// Enumerates the root once so macOS shows the iCloud Drive prompt, then
    /// reports whether the helper can read the root. Only the authorize
    /// command calls it.
    func requestRootAccess() -> Bool
    func items(at path: DrivePath, limit: Int, after: String?) throws -> [DriveItem]
    func item(at path: DrivePath) throws -> DriveItem
    /// One page of the items below a folder that match, in path order.
    func search(_ query: DriveSearchQuery) throws -> DriveSearchPage
    func text(at path: DrivePath, maxBytes: Int) throws -> DriveText
    func createFolder(at path: DrivePath) throws -> DriveItem
    /// Creates the file, or replaces it only when the current modification
    /// token equals `ifModified`.
    func writeFile(at path: DrivePath, content: String, ifModified: String?) throws -> DriveItem
    func move(from: DrivePath, to: DrivePath) throws -> DriveItem
    /// Moves the item to the Trash. A folder that holds entries needs
    /// `recursive`, and the whole subtree then goes to the Trash.
    func remove(at path: DrivePath, recursive: Bool) throws
    func download(at path: DrivePath) throws -> DriveItem
    func evict(at path: DrivePath) throws -> DriveItem
    /// The versions that exist for one file: the current file first, then the
    /// others, newest first, at most `limit` rows in all.
    func versions(at path: DrivePath, limit: Int) throws -> DriveVersionList
    /// The UTF-8 text of one version, bounded by `maxBytes`.
    func versionText(at path: DrivePath, versionID: String, maxBytes: Int) throws -> DriveText
    /// Replaces the current content with one version, only when the current
    /// modification token equals `ifModified`, then waits at most `uploadWait`
    /// seconds for the upload.
    func restoreVersion(
        at path: DrivePath, versionID: String, ifModified: String, uploadWait: TimeInterval
    ) throws -> DriveRestore
}
