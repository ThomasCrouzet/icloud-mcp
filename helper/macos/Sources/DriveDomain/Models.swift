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

/// Metadata of one item. `path` is the canonical absolute path inside the
/// root, so a caller can pass it back to another tool.
public struct DriveItem: Sendable, Equatable {
    public var path: String
    public var name: String
    public var kind: DriveKind
    public var size: Int?
    public var modified: Date?
    public var downloadState: DriveDownloadState

    public init(
        path: String,
        name: String,
        kind: DriveKind,
        size: Int?,
        modified: Date?,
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
            object["modified"] = .string(TimestampText.text(modified))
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
}
