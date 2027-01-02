import DomainSupport
import Foundation
import HelperCore

/// Bounds of the Drive domain.
public enum DriveLimits {
    public static let maxListLimit = 200
    public static let defaultListLimit = 100
    public static let maxReadBytes = 256 * 1024
    public static let defaultReadBytes = 64 * 1024
    /// A read refuses a file above this size before it reads a byte.
    public static let readCeilingBytes = 4 * 1024 * 1024
    public static let maxWriteBytes = 256 * 1024
    public static let maxCursorBytes = 255
    /// Room for the path, the sizes, and the fixed fields of one read reply.
    /// The text has to fit in the response frame beside them.
    public static let readReplyOverheadBytes = 4 * 1024
    /// Rows of one version list. The helper cuts the list here.
    public static let maxVersionRows = 50
    /// Longest version_id. The helper refuses a longer value before any work.
    public static let maxVersionIDBytes = 1024
    /// Longest name text of a search, the bound of one path component.
    public static let maxSearchNameBytes = 255
    /// Folders of one scope list. The server accepts no longer list.
    public static let maxScopes = 64
}

/// Request router of the Drive domain. Pure logic over the store protocol, so
/// the tests drive it with a fake store and never touch iCloud Drive.
public struct DriveRouter: Sendable {
    private let store: any DriveStore
    private let context: DomainContext

    public init(store: any DriveStore, context: DomainContext) {
        self.store = store
        self.context = context
    }

    public func handle(_ request: Request) throws -> JSONValue {
        try handle(request, abandoned: { false })
    }

    /// `abandoned` returns true after the server stopped waiting for this
    /// request. The router checks it before each store call, so an
    /// abandoned request does no more file work.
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
            _ = store.requestRootAccess()
            return statusResult()
        case .listItems, .searchItems, .get, .readFile, .createFolder, .writeFile,
             .moveItem, .delete, .downloadItem, .evictItem,
             .listVersions, .readVersion, .restoreVersion:
            break
        default:
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }

        try requireRoot()

        switch request.op {
        case .listItems:
            try request.args.rejectUnknown(allowed: ["path", "limit", "after"])
            return try listItems(request.args, abandoned)
        case .searchItems:
            try request.args.rejectUnknown(allowed: [
                "root", "name_contains", "kind", "modified_from", "modified_to", "limit", "after", "scopes",
            ])
            return try searchItems(request.args, abandoned)
        case .get:
            try request.args.rejectUnknown(allowed: ["path"])
            let path = try DrivePath.parse(try request.args.requiredString("path"))
            return itemResult(try item(path, abandoned))
        case .readFile:
            try request.args.rejectUnknown(allowed: ["path", "max_bytes"])
            return try readFile(request.args, abandoned)
        case .createFolder:
            try request.args.rejectUnknown(allowed: ["path"])
            let path = try requireWritable(try request.args.requiredString("path"))
            return itemResult(try map(abandoned) { try store.createFolder(at: path) })
        case .writeFile:
            try request.args.rejectUnknown(allowed: ["path", "content", "if_modified"])
            return try writeFile(request.args, abandoned)
        case .moveItem:
            try request.args.rejectUnknown(allowed: ["from", "to"])
            let from = try requireWritable(try request.args.requiredString("from"))
            let to = try requireWritable(try request.args.requiredString("to"))
            return itemResult(try map(abandoned) { try store.move(from: from, to: to) })
        case .delete:
            try request.args.rejectUnknown(allowed: ["path", "confirm_name", "recursive"])
            return try delete(request.args, abandoned)
        case .downloadItem:
            try request.args.rejectUnknown(allowed: ["path"])
            let path = try DrivePath.parse(try request.args.requiredString("path"))
            return itemResult(try map(abandoned) { try store.download(at: path) })
        case .evictItem:
            try request.args.rejectUnknown(allowed: ["path"])
            let path = try DrivePath.parse(try request.args.requiredString("path"))
            return itemResult(try map(abandoned) { try store.evict(at: path) })
        case .listVersions:
            try request.args.rejectUnknown(allowed: ["path"])
            return try listVersions(request.args, abandoned)
        case .readVersion:
            try request.args.rejectUnknown(allowed: ["path", "version_id"])
            return try readVersion(request.args, abandoned)
        case .restoreVersion:
            try request.args.rejectUnknown(allowed: ["path", "version_id", "modified"])
            return try restoreVersion(request.args, abandoned)
        default:
            throw HelperError.validation(ErrorReason.unknownOp, "unreachable operation")
        }
    }

    // MARK: - Operations

    private func statusResult() -> JSONValue {
        var object = JSONObject()
        object["helper_version"] = .string(context.helperVersion)
        object["macos_version"] = .string(context.macOSVersion)
        object["authorization"] = .string(store.isRootAvailable() ? "full_access" : "denied")
        return .object(object)
    }

    /// Refuses every read and write when the helper cannot enumerate the root.
    /// The macOS grant belongs to the helper app, so the message names it.
    private func requireRoot() throws {
        guard store.isRootAvailable() else {
            throw HelperError.authorization(
                ErrorReason.rootUnavailable,
                "the helper cannot read iCloud Drive; grant iCloud Drive access to IcloudMcpHelper in System Settings, Privacy and Security, Files and Folders"
            )
        }
    }

    private func searchItems(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let query = try searchQuery(args)
        let page = try map(abandoned) { try store.search(query) }
        var object = JSONObject()
        object["root"] = .string(query.root.absolute)
        object["items"] = .array(page.items.map(\.json))
        // A page is cut exactly when it has a cursor, so a caller that follows
        // the cursor to the end has seen every match.
        object["truncated"] = .bool(page.nextAfter != nil)
        if let next = page.nextAfter {
            object["next_after"] = .string(next)
        }
        object["skipped"] = .number(Double(page.skipped))
        return .object(object)
    }

    private func searchQuery(_ args: JSONObject) throws -> DriveSearchQuery {
        func invalid(_ message: String) -> HelperError { .validation(ErrorReason.invalidField, message) }
        let root = try DrivePath.parse(try args.requiredString("root"))
        let name = try args.optionalText("name_contains", limit: DriveLimits.maxSearchNameBytes)
        guard name != "" else { throw invalid("name_contains must not be empty") }
        let kind = try args.optionalString("kind").map { text -> DriveKind in
            guard let kind = DriveKind(rawValue: text), kind == .file || kind == .folder else {
                throw invalid("kind must be file or folder")
            }
            return kind
        }
        func moment(_ key: String) throws -> DriveModified? {
            try args.optionalString(key).map { text in
                guard let moment = DriveModified.parse(text) else {
                    throw invalid("\(key) must be a UTC moment with nanoseconds")
                }
                return moment
            }
        }
        let from = try moment("modified_from")
        let to = try moment("modified_to")
        if let from, let to, to < from { throw invalid("modified_from must not be after modified_to") }
        let limit = try args.optionalInt("limit") ?? DriveLimits.defaultListLimit
        guard (1...DriveLimits.maxListLimit).contains(limit) else {
            throw invalid("limit must be between 1 and \(DriveLimits.maxListLimit)")
        }
        let after = try args.optionalString("after").map(DriveSearchCursor.decode)
        if let after {
            guard after.count > root.components.count, after.starts(with: root.components) else {
                throw DriveSearchCursor.refused
            }
        }
        var scopes: [DrivePath]?
        if let value = args["scopes"] {
            guard let list = value.arrayValue, (1...DriveLimits.maxScopes).contains(list.count) else {
                throw invalid("scopes must be a list of 1 to \(DriveLimits.maxScopes) folders")
            }
            scopes = try list.map { entry in
                guard let text = entry.stringValue else { throw invalid("scopes must hold text") }
                return try DrivePath.parse(text)
            }
        }
        return DriveSearchQuery(
            root: root, nameContains: name, kind: kind, modifiedFrom: from, modifiedTo: to,
            scopes: scopes, limit: limit, after: after
        )
    }

    private func listItems(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let path: DrivePath
        if let text = try args.optionalString("path") {
            path = try DrivePath.parse(text)
        } else {
            path = .root
        }
        let limit = try args.optionalInt("limit") ?? DriveLimits.defaultListLimit
        guard (1...DriveLimits.maxListLimit).contains(limit) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "limit must be between 1 and \(DriveLimits.maxListLimit)"
            )
        }
        let after = try args.optionalText("after", limit: DriveLimits.maxCursorBytes)
        if let after, after.isEmpty {
            throw HelperError.validation(ErrorReason.invalidField, "after must not be empty")
        }
        // One extra row tells the router whether the listing was cut.
        let rows = try map(abandoned) { try store.items(at: path, limit: limit + 1, after: after) }
        let truncated = rows.count > limit
        let visible = truncated ? Array(rows.prefix(limit)) : rows
        var object = JSONObject()
        object["path"] = .string(path.absolute)
        object["items"] = .array(visible.map(\.json))
        object["truncated"] = .bool(truncated)
        if truncated, let last = visible.last {
            object["next_after"] = .string(last.name)
        }
        return .object(object)
    }

    private func readFile(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let path = try DrivePath.parse(try args.requiredString("path"))
        let maxBytes = try args.optionalInt("max_bytes") ?? DriveLimits.defaultReadBytes
        guard (1...DriveLimits.maxReadBytes).contains(maxBytes) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "max_bytes must be between 1 and \(DriveLimits.maxReadBytes)"
            )
        }
        let item = try item(path, abandoned)
        guard item.kind == .file else {
            if item.kind == .symlink {
                throw HelperError.validation(
                    ErrorReason.symlinkRefused,
                    "the path is a symbolic link; the helper never follows one"
                )
            }
            throw HelperError.validation(ErrorReason.invalidField, "the path is not a regular file")
        }
        if let size = item.size, size > DriveLimits.readCeilingBytes {
            throw HelperError.payloadTooLarge(
                ErrorReason.fieldTooLarge,
                "the file is larger than \(DriveLimits.readCeilingBytes) bytes; read it on the Mac"
            )
        }
        guard item.downloadState != .notDownloaded else {
            throw HelperError.unavailable(
                ErrorReason.notDownloaded,
                "the file is in iCloud only; run download_drive_item first, then read it again"
            )
        }
        let text = try map(abandoned) { try store.text(at: path, maxBytes: maxBytes) }
        // The reply frame counts the escaped text, not the file bytes. A text
        // of control characters grows six times, so it is refused here with a
        // message that names the fix, instead of losing the whole reply to the
        // frame bound of the server.
        let encoded = JSONWriter.quotedByteCount(text.content) + DriveLimits.readReplyOverheadBytes
        guard encoded <= Limits.maxResponseBytes else {
            throw HelperError.payloadTooLarge(
                ErrorReason.fieldTooLarge,
                "the text needs \(encoded) bytes in the helper reply, above the \(Limits.maxResponseBytes) byte bound; open the file on the Mac, or read a smaller range with max_bytes"
            )
        }
        var object = JSONObject()
        object["path"] = .string(text.path)
        object["content"] = .string(text.content)
        object["size"] = .number(Double(text.size))
        object["bytes"] = .number(Double(text.bytes))
        object["truncated"] = .bool(text.truncated)
        object["download_state"] = .string(text.downloadState.rawValue)
        return .object(object)
    }

    private func writeFile(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let path = try requireWritable(try args.requiredString("path"))
        let content = try args.requiredText("content", limit: DriveLimits.maxWriteBytes)
        var ifModified: String?
        if let token = try args.optionalString("if_modified") {
            guard DriveModified.isExact(token) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "if_modified must be a modified value from get_drive_item"
                )
            }
            ifModified = token
        }
        return itemResult(try map(abandoned) {
            try store.writeFile(at: path, content: content, ifModified: ifModified)
        })
    }

    private func delete(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let text = try args.requiredString("path")
        let confirmation = try args.requiredString("confirm_name")
        let recursive = try args.optionalBool("recursive") ?? false
        let path = try requireWritable(text)
        guard confirmation == path.name else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "confirm_name must repeat the name of the item exactly"
            )
        }
        _ = try item(path, abandoned)
        try map(abandoned) { try store.remove(at: path, recursive: recursive) }
        var object = JSONObject()
        object["deleted"] = .bool(true)
        object["path"] = .string(path.absolute)
        return .object(object)
    }

    // MARK: - File versions

    /// The path of a version tool: a file inside the root, never the root.
    private func versionPath(_ args: JSONObject) throws -> DrivePath {
        try requireWritable(try args.requiredString("path"))
    }

    /// The version_id stays opaque. The router checks its length and alphabet
    /// and never decodes it; the store matches it.
    private func versionID(_ args: JSONObject) throws -> String {
        let value = try args.requiredString("version_id")
        guard !value.isEmpty, value.utf8.count <= DriveLimits.maxVersionIDBytes,
              value.utf8.allSatisfy(Self.isBase64Byte)
        else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "version_id must come from list_drive_file_versions"
            )
        }
        return value
    }

    private static func isBase64Byte(_ byte: UInt8) -> Bool {
        switch byte {
        case UInt8(ascii: "A")...UInt8(ascii: "Z"), UInt8(ascii: "a")...UInt8(ascii: "z"),
             UInt8(ascii: "0")...UInt8(ascii: "9"), UInt8(ascii: "+"), UInt8(ascii: "/"), UInt8(ascii: "="):
            return true
        default:
            return false
        }
    }

    private func listVersions(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let path = try versionPath(args)
        let list = try map(abandoned) { try store.versions(at: path, limit: DriveLimits.maxVersionRows) }
        let rows = Array(list.versions.prefix(DriveLimits.maxVersionRows))
        var object = JSONObject()
        object["path"] = .string(path.absolute)
        object["versions"] = .array(rows.map(\.json))
        object["truncated"] = .bool(list.truncated || list.versions.count > rows.count)
        return .object(object)
    }

    private func readVersion(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let path = try versionPath(args)
        let id = try versionID(args)
        let text = try map(abandoned) {
            try store.versionText(at: path, versionID: id, maxBytes: DriveLimits.maxReadBytes)
        }
        let encoded = JSONWriter.quotedByteCount(text.content) + DriveLimits.readReplyOverheadBytes
        guard encoded <= Limits.maxResponseBytes else {
            throw HelperError.payloadTooLarge(
                ErrorReason.fieldTooLarge,
                "the text needs \(encoded) bytes in the helper reply, above the \(Limits.maxResponseBytes) byte bound; open the version on the Mac"
            )
        }
        var object = JSONObject()
        object["path"] = .string(text.path)
        object["content"] = .string(text.content)
        object["size"] = .number(Double(text.size))
        object["bytes"] = .number(Double(text.bytes))
        object["truncated"] = .bool(text.truncated)
        object["download_state"] = .string(text.downloadState.rawValue)
        return .object(object)
    }

    private func restoreVersion(_ args: JSONObject, _ abandoned: () -> Bool) throws -> JSONValue {
        let path = try versionPath(args)
        let id = try versionID(args)
        let token = try args.requiredString("modified")
        guard DriveModified.isExact(token) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "modified must be the current modified value from get_drive_item"
            )
        }
        let restore = try map(abandoned) {
            try store.restoreVersion(
                at: path, versionID: id, ifModified: token,
                uploadWait: Limits.restoreUploadWaitSeconds
            )
        }
        var object = JSONObject()
        object["item"] = restore.item.json
        object["bytes"] = .number(Double(restore.bytes))
        // The store returns only after it read the file back and found the
        // text of the version. Every other end of a restore is an error.
        object["local_restored"] = .bool(true)
        // Decision 0013: no macOS signal names the content of one change, so
        // the upload of this restore is never reported as confirmed.
        object["upload_state"] = .string("unconfirmed")
        return .object(object)
    }

    // MARK: - Helpers

    /// Refuses the root as the target of a write, and rejects a path that is
    /// not representable.
    private func requireWritable(_ text: String) throws -> DrivePath {
        let path = try DrivePath.parse(text)
        guard !path.isRoot else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "the iCloud Drive root is not a target for a write"
            )
        }
        return path
    }

    private func item(_ path: DrivePath, _ abandoned: () -> Bool) throws -> DriveItem {
        try map(abandoned) { try store.item(at: path) }
    }

    private func itemResult(_ item: DriveItem) -> JSONValue {
        var object = JSONObject()
        object["item"] = item.json
        return .object(object)
    }

    /// Runs one store call and maps its failure to a protocol error. A
    /// request that the server abandoned makes no store call.
    private func map<Result>(_ abandoned: () -> Bool, _ body: () throws -> Result) throws -> Result {
        guard !abandoned() else {
            throw HelperError.timeout(
                ErrorReason.workTimeout,
                "the iCloud Drive work stopped because the request timed out"
            )
        }
        do {
            return try body()
        } catch let error as DriveStoreError {
            throw Self.helperError(error)
        } catch let error as HelperError {
            throw error
        } catch {
            throw HelperError.internalFailure("the iCloud Drive store failed", reason: ErrorReason.fileError)
        }
    }

    public static func helperError(_ error: DriveStoreError) -> HelperError {
        switch error {
        case .rootUnavailable:
            return .authorization(
                ErrorReason.rootUnavailable,
                "the helper cannot read iCloud Drive; grant iCloud Drive access to IcloudMcpHelper in System Settings, Privacy and Security, Files and Folders"
            )
        case .denied:
            return .authorization(
                ErrorReason.tccDenied,
                "macOS refused access to the iCloud Drive folder; check Privacy and Security, Files and Folders"
            )
        case .notFound:
            return .notFound("the item does not exist")
        case .notDirectory:
            return .notFound("the folder does not exist")
        case .notFile:
            return .validation(ErrorReason.invalidField, "the path is not a regular file")
        case .alreadyExists:
            return .conflict(ErrorReason.alreadyExists, "the item already exists", current: nil)
        case .stale(let current):
            return .conflict(
                ErrorReason.stale,
                "the item changed since it was read; read it again before a retry",
                current: current
            )
        case .outsideRoot:
            return .validation(
                ErrorReason.outsideRoot,
                "the path leaves the iCloud Drive folder"
            )
        case .symlinkRefused:
            return .validation(
                ErrorReason.symlinkRefused,
                "the path goes through a symbolic link; the helper never follows one"
            )
        case .directoryNotEmpty:
            return .validation(
                ErrorReason.directoryNotEmpty,
                "the folder holds entries; pass recursive true to move the folder and its content to the Trash"
            )
        case .notDownloaded:
            return .unavailable(
                ErrorReason.notDownloaded,
                "the item is in iCloud only; run download_drive_item first"
            )
        case .notUbiquitous:
            return .validation(
                ErrorReason.notUbiquitous,
                "the item is not an iCloud item, so it has no download state"
            )
        case .notText:
            return .unavailable(ErrorReason.notText, "the file is not UTF-8 text")
        case .versionNotFound:
            return .notFound("the version does not exist", reason: ErrorReason.versionNotFound)
        case .versionNotForItem:
            return .validation(
                ErrorReason.versionNotForItem,
                "the version belongs to another file; list the versions of this file again"
            )
        case .versionIsCurrent:
            return .validation(
                ErrorReason.versionIsCurrent,
                "the version is the current content; pick another version"
            )
        case .versionIsConflict:
            return .validation(
                ErrorReason.versionIsConflict,
                "the version is a conflict version; a restore never uses it, so the file stays as it is"
            )
        case .versionTypeDiffers:
            return .validation(
                ErrorReason.versionTypeDiffers,
                "the version has another file name extension, so a restore would rename the file; read the version, then write its text to the file"
            )
        case .restoreResultUnknown:
            // The file was replaced, but the helper could not finish the
            // steps after the replace. The timeout code makes the client
            // answer outcome_unknown for a mutation.
            return .timeout(
                ErrorReason.changeUnconfirmed,
                "the restore changed the file, but the helper could not confirm the restored text; read the file again before a retry"
            )
        case .uploadUnconfirmed:
            // The helper stops waiting but cannot cancel the change, so it
            // reports the timeout code. The client turns that into
            // outcome_unknown for a mutation.
            return .timeout(
                ErrorReason.changeUnconfirmed,
                "the restore replaced the file, but iCloud did not report the file as uploaded in time; read the file again before a retry"
            )
        case .searchTooLarge:
            return .payloadTooLarge(
                ErrorReason.tooManyResults,
                "one folder holds more items than one search reads; search a folder below it, or list it with list_drive_items"
            )
        case .failed(let message):
            return .internalFailure(message, reason: ErrorReason.fileError)
        }
    }
}
