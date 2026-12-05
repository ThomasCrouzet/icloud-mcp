import DomainSupport
import Foundation
import HelperCore

/// FileManager implementation of `DriveStore`. Every access is a coordinated
/// read or write, and every path is checked against the root first, so a
/// symbolic link cannot move an operation outside the iCloud Drive folder.
///
/// The root defaults to `~/Library/Mobile Documents/com~apple~CloudDocs`. The
/// tests point it at a temporary folder, so they exercise the real file system
/// without iCloud Drive.
public final class FileDriveStore: DriveStore, @unchecked Sendable {
    /// The iCloud Drive folder of the logged-in user.
    public static var defaultRoot: URL {
        URL(fileURLWithPath: NSHomeDirectory(), isDirectory: true)
            .appendingPathComponent("Library/Mobile Documents/com~apple~CloudDocs", isDirectory: true)
    }

    private let root: URL
    private let resolvedRoot: String

    public init(root: URL = FileDriveStore.defaultRoot) {
        let standardized = root.standardizedFileURL
        self.root = standardized
        self.resolvedRoot = standardized.resolvingSymlinksInPath().path
    }

    // MARK: - Root and resolution

    public func isRootAvailable() -> Bool {
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: root.path, isDirectory: &isDirectory) else {
            return false
        }
        guard isDirectory.boolValue else { return false }
        return FileManager.default.isReadableFile(atPath: root.path)
    }

    /// Builds the file URL of a canonical path. It refuses a path that goes
    /// through a symbolic link, and, when `followLast` is true, a path that
    /// ends in one. It also refuses a parent that resolves outside the root.
    private func url(for path: DrivePath, followLast: Bool) throws -> URL {
        var url = root
        let components = path.components
        for (index, component) in components.enumerated() {
            url.appendPathComponent(component)
            guard index < components.count - 1 || followLast else { continue }
            let values = try? url.resourceValues(forKeys: [.isSymbolicLinkKey])
            if values?.isSymbolicLink == true {
                throw DriveStoreError.symlinkRefused
            }
        }
        let parent = components.isEmpty ? root : url.deletingLastPathComponent()
        let resolvedParent = parent.resolvingSymlinksInPath().path
        guard resolvedParent == resolvedRoot || resolvedParent.hasPrefix(resolvedRoot + "/") else {
            throw DriveStoreError.outsideRoot
        }
        return url
    }

    // MARK: - Reads

    public func items(at path: DrivePath, limit: Int, after: String?) throws -> [DriveItem] {
        let directory = try url(for: path, followLast: true)
        let contents: [URL]
        do {
            contents = try FileManager.default.contentsOfDirectory(
                at: directory,
                includingPropertiesForKeys: Self.resourceKeys,
                options: []
            )
        } catch {
            throw map(error, path: path)
        }
        var items: [DriveItem] = []
        items.reserveCapacity(contents.count)
        for child in contents {
            items.append(record(child, parent: path))
        }
        items.sort { lhs, rhs in
            if lhs.name != rhs.name { return lhs.name < rhs.name }
            return lhs.path < rhs.path
        }
        if let after {
            items = items.filter { $0.name > after }
        }
        if items.count > limit {
            items = Array(items.prefix(limit))
        }
        return items
    }

    public func item(at path: DrivePath) throws -> DriveItem {
        let target = try url(for: path, followLast: false)
        guard FileManager.default.fileExists(atPath: target.path) else {
            throw DriveStoreError.notFound
        }
        let values = try? target.resourceValues(forKeys: Set(Self.resourceKeys))
        return record(values, name: path.name, path: path.absolute)
    }

    public func text(at path: DrivePath, maxBytes: Int) throws -> DriveText {
        let item = try item(at: path)
        if item.kind == .symlink { throw DriveStoreError.symlinkRefused }
        guard item.kind == .file else { throw DriveStoreError.notFile }
        guard item.downloadState != .notDownloaded else {
            throw DriveStoreError.notDownloaded
        }
        let target = try url(for: path, followLast: true)
        let data = try coordinatedRead(target) { url in
            let handle: FileHandle
            do {
                handle = try FileHandle(forReadingFrom: url)
            } catch {
                throw DriveStoreError.notFound
            }
            defer { try? handle.close() }
            do {
                return try handle.read(upToCount: maxBytes) ?? Data()
            } catch {
                throw DriveStoreError.failed("the file could not be read")
            }
        }
        guard !data.contains(0) else { throw DriveStoreError.notText }
        guard let content = String(data: data, encoding: .utf8) else {
            throw DriveStoreError.notText
        }
        let size = item.size ?? data.count
        return DriveText(
            path: path.absolute,
            content: content,
            size: size,
            bytes: data.count,
            truncated: size > data.count,
            downloadState: item.downloadState
        )
    }

    // MARK: - Writes

    public func createFolder(at path: DrivePath) throws -> DriveItem {
        guard !path.isRoot else { throw DriveStoreError.alreadyExists }
        let target = try url(for: path, followLast: true)
        if FileManager.default.fileExists(atPath: target.path) {
            throw DriveStoreError.alreadyExists
        }
        let parent = target.deletingLastPathComponent()
        guard FileManager.default.fileExists(atPath: parent.path) else {
            throw DriveStoreError.notFound
        }
        try coordinatedWrite(target, options: []) { url in
            do {
                try FileManager.default.createDirectory(at: url, withIntermediateDirectories: false)
            } catch {
                throw DriveStoreError.failed("the folder could not be created")
            }
        }
        return try item(at: path)
    }

    public func writeFile(at path: DrivePath, content: String, ifModified: String?) throws -> DriveItem {
        guard !path.isRoot else { throw DriveStoreError.alreadyExists }
        let target = try url(for: path, followLast: true)
        let exists = FileManager.default.fileExists(atPath: target.path)
        if exists {
            guard let ifModified else { throw DriveStoreError.alreadyExists }
            let current = try item(at: path)
            guard let modified = current.modified else {
                throw DriveStoreError.stale(current: nil)
            }
            let token = TimestampText.text(modified)
            guard token == ifModified else {
                throw DriveStoreError.stale(current: token)
            }
        } else {
            guard ifModified == nil else { throw DriveStoreError.notFound }
            let parent = target.deletingLastPathComponent()
            guard FileManager.default.fileExists(atPath: parent.path) else {
                throw DriveStoreError.notFound
            }
        }
        let data = Data(content.utf8)
        try coordinatedWrite(target, options: exists ? .forReplacing : []) { url in
            do {
                try data.write(to: url, options: .atomic)
            } catch {
                throw DriveStoreError.failed("the file could not be written")
            }
        }
        return try item(at: path)
    }

    public func move(from source: DrivePath, to destination: DrivePath) throws -> DriveItem {
        guard !source.isRoot, !destination.isRoot else {
            throw DriveStoreError.outsideRoot
        }
        let origin = try url(for: source, followLast: true)
        let target = try url(for: destination, followLast: true)
        guard FileManager.default.fileExists(atPath: origin.path) else {
            throw DriveStoreError.notFound
        }
        if FileManager.default.fileExists(atPath: target.path) {
            throw DriveStoreError.alreadyExists
        }
        let parent = target.deletingLastPathComponent()
        guard FileManager.default.fileExists(atPath: parent.path) else {
            throw DriveStoreError.notFound
        }
        let coordinator = NSFileCoordinator(filePresenter: nil)
        var coordinationError: NSError?
        var failure: DriveStoreError?
        coordinator.coordinate(
            writingItemAt: origin,
            options: .forMoving,
            writingItemAt: target,
            options: .forReplacing,
            error: &coordinationError
        ) { sourceURL, targetURL in
            do {
                try FileManager.default.moveItem(at: sourceURL, to: targetURL)
            } catch {
                failure = .failed("the item could not be moved")
            }
        }
        if let failure { throw failure }
        if coordinationError != nil { throw DriveStoreError.failed("the item could not be moved") }
        return try item(at: destination)
    }

    public func remove(at path: DrivePath) throws {
        guard !path.isRoot else { throw DriveStoreError.outsideRoot }
        // A symbolic link is deleted as a link: the target stays untouched.
        let target = try url(for: path, followLast: false)
        guard FileManager.default.fileExists(atPath: target.path) else {
            throw DriveStoreError.notFound
        }
        try coordinatedWrite(target, options: .forDeleting) { url in
            do {
                _ = try FileManager.default.trashItem(at: url, resultingItemURL: nil)
            } catch {
                throw DriveStoreError.failed("the item could not be moved to the trash")
            }
        }
    }

    public func download(at path: DrivePath) throws -> DriveItem {
        let target = try url(for: path, followLast: false)
        let item = try item(at: path)
        guard item.downloadState != .notUbiquitous else {
            throw DriveStoreError.notUbiquitous
        }
        do {
            try FileManager.default.startDownloadingUbiquitousItem(at: target)
        } catch {
            throw map(error, path: path)
        }
        return try self.item(at: path)
    }

    public func evict(at path: DrivePath) throws -> DriveItem {
        let target = try url(for: path, followLast: false)
        let item = try item(at: path)
        guard item.downloadState != .notUbiquitous else {
            throw DriveStoreError.notUbiquitous
        }
        do {
            try FileManager.default.evictUbiquitousItem(at: target)
        } catch {
            throw map(error, path: path)
        }
        return try self.item(at: path)
    }

    // MARK: - Records

    private static let resourceKeys: [URLResourceKey] = [
        .isDirectoryKey, .isRegularFileKey, .isSymbolicLinkKey, .fileSizeKey,
        .contentModificationDateKey, .isUbiquitousItemKey,
        .ubiquitousItemDownloadingStatusKey, .ubiquitousItemIsDownloadingKey,
    ]

    /// Builds the record of one directory entry from its URL.
    private func record(_ url: URL, parent: DrivePath) -> DriveItem {
        let values = try? url.resourceValues(forKeys: Set(Self.resourceKeys))
        let name = url.lastPathComponent.precomposedStringWithCanonicalMapping
        let path = parent.isRoot ? "/" + name : parent.absolute + "/" + name
        return record(values, name: name, path: path)
    }

    private func record(_ values: URLResourceValues?, name: String, path: String) -> DriveItem {
        DriveItem(
            path: path,
            name: name,
            kind: Self.kind(values),
            size: values?.fileSize,
            modified: values?.contentModificationDate,
            downloadState: Self.downloadState(values)
        )
    }

    private static func kind(_ values: URLResourceValues?) -> DriveKind {
        guard let values else { return .other }
        if values.isSymbolicLink == true { return .symlink }
        if values.isDirectory == true { return .folder }
        if values.isRegularFile == true { return .file }
        return .other
    }

    private static func downloadState(_ values: URLResourceValues?) -> DriveDownloadState {
        guard let values, values.isUbiquitousItem == true else { return .notUbiquitous }
        if values.ubiquitousItemIsDownloading == true { return .downloading }
        let status = values.ubiquitousItemDownloadingStatus
        if status == .current { return .current }
        if status == .downloaded { return .downloaded }
        return .notDownloaded
    }

    // MARK: - Coordination

    private func coordinatedRead<Result>(_ url: URL, _ body: (URL) throws -> Result) throws -> Result {
        let coordinator = NSFileCoordinator(filePresenter: nil)
        var coordinationError: NSError?
        var outcome: Result?
        var failure: Error?
        coordinator.coordinate(readingItemAt: url, options: [], error: &coordinationError) { readURL in
            do {
                outcome = try body(readURL)
            } catch {
                failure = error
            }
        }
        if let failure { throw failure }
        if coordinationError != nil { throw DriveStoreError.failed("the file could not be read") }
        guard let outcome else { throw DriveStoreError.notFound }
        return outcome
    }

    private func coordinatedWrite(
        _ url: URL,
        options: NSFileCoordinator.WritingOptions,
        _ body: (URL) throws -> Void
    ) throws {
        let coordinator = NSFileCoordinator(filePresenter: nil)
        var coordinationError: NSError?
        var failure: Error?
        coordinator.coordinate(writingItemAt: url, options: options, error: &coordinationError) { writeURL in
            do {
                try body(writeURL)
            } catch {
                failure = error
            }
        }
        if let failure { throw failure }
        if coordinationError != nil { throw DriveStoreError.failed("the item could not be written") }
    }

    // MARK: - Errors

    private func map(_ error: Error, path: DrivePath) -> DriveStoreError {
        guard let cocoa = error as? CocoaError else {
            return .failed("the file system refused the operation")
        }
        switch cocoa.code {
        case .fileReadNoSuchFile, .fileNoSuchFile:
            return .notFound
        case .fileWriteFileExists:
            return .alreadyExists
        case .fileReadNoPermission, .fileWriteNoPermission:
            return path.isRoot ? .denied : .failed("access to the item is denied")
        case .fileReadCorruptFile:
            return .notText
        default:
            return .failed("the file system refused the operation")
        }
    }
}
