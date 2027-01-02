import Darwin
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
    let resolvedRoot: String

    /// Test hook: runs at the start of a coordinated write, before the
    /// precondition check. Tests use it to place a concurrent change between
    /// the caller's read and the write. Production code leaves it nil.
    var writeCheckHook: (() throws -> Void)?

    /// Test seam: the system calls behind the version tools. Production code
    /// keeps the defaults, so a test can only replace what the temporary
    /// folder cannot produce, such as an iCloud upload state or a version that
    /// is not on this Mac.
    var versionSystem = VersionSystem()

    /// Test seams of the search: its bounds and clock, and a hook that runs
    /// before the walk reads one folder. Production code keeps the defaults.
    var searchBounds = SearchBounds()
    var searchReadHook: ((URL) -> Void)?
    /// Runs after the path check of a search root, before its real path is read.
    var searchRootHook: (() -> Void)?

    public init(root: URL = FileDriveStore.defaultRoot) {
        let standardized = root.standardizedFileURL
        self.root = standardized
        self.resolvedRoot = Self.realPath(standardized) ?? standardized.resolvingSymlinksInPath().path
    }

    // MARK: - Root and resolution

    public func requestRootAccess() -> Bool {
        // access(2) never shows the privacy prompt; reading the folder does.
        _ = try? FileManager.default.contentsOfDirectory(atPath: root.path)
        return isRootAvailable()
    }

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
    func url(for path: DrivePath, followLast: Bool) throws -> URL {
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
        let resolvedParent = Self.realPath(parent) ?? parent.resolvingSymlinksInPath().path
        guard Self.insideRoot(resolvedParent, root: resolvedRoot) else {
            throw DriveStoreError.outsideRoot
        }
        return url
    }

    /// Reports whether one absolute path is the root or sits inside it. Both
    /// values must use the same spelling, so every caller compares real paths.
    static func insideRoot(_ path: String, root: String) -> Bool {
        path == root || path.hasPrefix(root + "/")
    }

    /// The real path of one URL: every symbolic link resolved, in the true
    /// absolute form, so `/var/x` becomes `/private/var/x`. It returns nil when
    /// the path does not exist.
    static func realPath(_ url: URL) -> String? {
        guard let resolved = url.path.withCString({ realpath($0, nil) }) else { return nil }
        defer { free(resolved) }
        return String(cString: resolved)
    }

    /// Checks the path of an opened descriptor against the root, so a symbolic
    /// link that another process puts in place between the path check and the
    /// open cannot move the read outside the root. `F_GETPATH` reports the real
    /// path of the open file, which is the same spelling as `resolvedRoot`.
    private func openedInsideRoot(_ handle: FileHandle) -> Bool {
        var buffer = [CChar](repeating: 0, count: Int(MAXPATHLEN))
        guard fcntl(handle.fileDescriptor, F_GETPATH, &buffer) >= 0 else { return false }
        return Self.insideRoot(String(cString: buffer), root: resolvedRoot)
    }

    // MARK: - Reads

    public func items(at path: DrivePath, limit: Int, after: String?) throws -> [DriveItem] {
        let directory = try url(for: path, followLast: true)
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: directory.path, isDirectory: &isDirectory) else {
            throw DriveStoreError.notFound
        }
        guard isDirectory.boolValue else {
            throw DriveStoreError.notDirectory
        }
        guard FileManager.default.isReadableFile(atPath: directory.path) else {
            throw path.isRoot ? DriveStoreError.denied : DriveStoreError.failed("access to the folder is denied")
        }
        guard let enumerator = FileManager.default.enumerator(
            at: directory,
            includingPropertiesForKeys: Self.resourceKeys,
            options: [.skipsSubdirectoryDescendants],
            errorHandler: nil
        ) else {
            throw DriveStoreError.notDirectory
        }
        // The store streams the folder and keeps at most `limit` rows, so a
        // folder of any size lists in bounded memory. It keeps the smallest
        // names of the folder, which keeps the `after` cursor exact.
        var rows: [DriveItem] = []
        rows.reserveCapacity(limit)
        for case let child as URL in enumerator {
            guard let item = record(child, parent: path.absolute) else { continue }
            if let after, item.name <= after { continue }
            Self.keep(item, in: &rows, limit: limit)
        }
        return rows
    }

    public func item(at path: DrivePath) throws -> DriveItem {
        let target = try url(for: path, followLast: false)
        guard FileManager.default.fileExists(atPath: target.path) else {
            throw DriveStoreError.notFound
        }
        let values = try? target.resourceValues(forKeys: Set(Self.resourceKeys))
        return record(values, modified: DriveModified(path: target.path), name: path.name, path: path.absolute)
    }

    public func text(at path: DrivePath, maxBytes: Int) throws -> DriveText {
        let item = try item(at: path)
        if item.kind == .symlink { throw DriveStoreError.symlinkRefused }
        guard item.kind == .file else { throw DriveStoreError.notFile }
        guard item.downloadState != .notDownloaded else {
            throw DriveStoreError.notDownloaded
        }
        let target = try url(for: path, followLast: true)
        let read = try coordinatedRead(target) { url in
            let handle: FileHandle
            do {
                handle = try FileHandle(forReadingFrom: url)
            } catch {
                throw DriveStoreError.notFound
            }
            defer { try? handle.close() }
            guard openedInsideRoot(handle) else {
                throw DriveStoreError.outsideRoot
            }
            do {
                // One byte above the bound separates a bounded read of a
                // longer file from an exact read, even when the item reports
                // no size.
                return try handle.read(upToCount: maxBytes + 1) ?? Data()
            } catch {
                throw DriveStoreError.failed("the file could not be read")
            }
        }
        let truncated = read.count > maxBytes
        let data = truncated ? Self.trimmedUTF8(Data(read.prefix(maxBytes))) : read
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
            truncated: truncated || size > data.count,
            downloadState: item.downloadState
        )
    }

    /// Drops an incomplete UTF-8 sequence at the end of a bounded read, so a
    /// cut inside a character reports truncated text, not a binary file.
    private static func trimmedUTF8(_ data: Data) -> Data {
        let bytes = [UInt8](data)
        guard let last = bytes.last, last >= 0x80 else { return data }
        var index = bytes.count - 1
        var steps = 0
        while index >= 0, steps < 3, bytes[index] >= 0x80, bytes[index] < 0xC0 {
            index -= 1
            steps += 1
        }
        guard index >= 0 else { return data }
        let expected: Int
        switch bytes[index] {
        case 0xC0..<0xE0: expected = 2
        case 0xE0..<0xF0: expected = 3
        case 0xF0..<0xF8: expected = 4
        default: return data
        }
        guard bytes.count - index < expected else { return data }
        return Data(bytes[0..<index])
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
        let data = Data(content.utf8)
        // The precondition runs inside the coordination, so a change that
        // lands after the caller read the item is a conflict, and a create
        // never replaces a file that another writer put there.
        try coordinatedWrite(target, options: exists ? .forReplacing : []) { url in
            try self.writeCheckHook?()
            try self.writeChecked(url, data: data, ifModified: ifModified)
        }
        return try item(at: path)
    }

    /// Writes one file inside the coordinated write. A create needs an
    /// exclusive open, so it fails instead of replacing a file that appeared
    /// since the check.
    private func writeChecked(_ url: URL, data: Data, ifModified: String?) throws {
        if FileManager.default.fileExists(atPath: url.path) {
            guard let ifModified else { throw DriveStoreError.alreadyExists }
            guard let modified = DriveModified(path: url.path) else {
                throw DriveStoreError.stale(current: nil)
            }
            let token = modified.text
            guard token == ifModified else {
                throw DriveStoreError.stale(current: token)
            }
            do {
                try data.write(to: url, options: .atomic)
            } catch {
                throw DriveStoreError.failed("the file could not be written")
            }
            return
        }
        guard ifModified == nil else { throw DriveStoreError.notFound }
        let parent = url.deletingLastPathComponent()
        guard FileManager.default.fileExists(atPath: parent.path) else {
            throw DriveStoreError.notFound
        }
        try createExclusively(url, data: data)
    }

    /// Creates one file without replacing an existing one. The content goes to
    /// a temporary file in the same folder, which then takes the name with an
    /// exclusive rename, so a reader never sees a partial file and a file that
    /// appeared since the check is never replaced.
    private func createExclusively(_ url: URL, data: Data) throws {
        let temporary = url.deletingLastPathComponent()
            .appendingPathComponent(".icloud-mcp-\(UUID().uuidString).tmp")
        let descriptor = open(temporary.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0o644)
        guard descriptor >= 0 else {
            throw DriveStoreError.failed("the file could not be written")
        }
        let handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
        do {
            try handle.write(contentsOf: data)
            try handle.synchronize()
            try handle.close()
        } catch {
            try? FileManager.default.removeItem(at: temporary)
            throw DriveStoreError.failed("the file could not be written")
        }
        guard renamex_np(temporary.path, url.path, UInt32(RENAME_EXCL)) == 0 else {
            let failure = errno
            try? FileManager.default.removeItem(at: temporary)
            if failure == EEXIST { throw DriveStoreError.alreadyExists }
            throw DriveStoreError.failed("the file could not be written")
        }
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
        var failure: Error?
        try cancellable(coordinator) { cancellation in
            coordinator.coordinate(
                writingItemAt: origin,
                options: .forMoving,
                writingItemAt: target,
                options: .forReplacing,
                error: &coordinationError
            ) { sourceURL, targetURL in
                do {
                    try Self.checkNotCancelled(cancellation)
                    try FileManager.default.moveItem(at: sourceURL, to: targetURL)
                } catch let error as HelperError {
                    failure = error
                } catch {
                    failure = DriveStoreError.failed("the item could not be moved")
                }
            }
        }
        if let failure { throw failure }
        if coordinationError != nil { throw DriveStoreError.failed("the item could not be moved") }
        return try item(at: destination)
    }

    public func remove(at path: DrivePath, recursive: Bool) throws {
        guard !path.isRoot else { throw DriveStoreError.outsideRoot }
        // A symbolic link is deleted as a link: the target stays untouched.
        let target = try url(for: path, followLast: false)
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: target.path, isDirectory: &isDirectory) else {
            throw DriveStoreError.notFound
        }
        if isDirectory.boolValue, !recursive, holdsEntries(target) {
            throw DriveStoreError.directoryNotEmpty
        }
        try coordinatedWrite(target, options: .forDeleting) { url in
            do {
                _ = try FileManager.default.trashItem(at: url, resultingItemURL: nil)
            } catch {
                throw DriveStoreError.failed("the item could not be moved to the trash")
            }
        }
    }

    /// Reports whether one folder holds at least one entry. A folder that the
    /// helper cannot read counts as non-empty, so a delete fails closed.
    private func holdsEntries(_ url: URL) -> Bool {
        guard let contents = try? FileManager.default.contentsOfDirectory(atPath: url.path) else {
            return true
        }
        return !contents.isEmpty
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

    // MARK: - File versions

    /// Longest wait for the download of a version body, in seconds. It stays
    /// below the work budget of a read.
    static let versionDownloadWaitSeconds: TimeInterval = 8
    /// Pause between two polls of one iCloud state.
    static let pollIntervalSeconds: TimeInterval = 0.5
    /// Siblings that the store checks to tell "another file" from "no version".
    private static let siblingCheckLimit = 64

    /// The file behind a version call. The path rules of every Drive call
    /// apply: a path that goes through or ends in a symbolic link is refused,
    /// and the target has to be a regular file.
    private func versionTarget(_ path: DrivePath) throws -> (url: URL, item: DriveItem) {
        guard !path.isRoot else { throw DriveStoreError.notFile }
        let target = try url(for: path, followLast: true)
        let found = try item(at: path)
        if found.kind == .symlink { throw DriveStoreError.symlinkRefused }
        guard found.kind == .file else { throw DriveStoreError.notFile }
        return (target, found)
    }

    /// The version_id of one version: standard base64 of the archived
    /// persistent identifier. The archive is only written here, never read
    /// back by an unsafe decoder.
    private static func versionID(of version: NSFileVersion) -> String? {
        guard let data = try? NSKeyedArchiver.archivedData(
            withRootObject: version.persistentIdentifier, requiringSecureCoding: false
        ) else { return nil }
        return data.base64EncodedString()
    }

    private static func modified(of date: Date) -> DriveModified {
        let interval = date.timeIntervalSince1970
        let whole = interval.rounded(.down)
        let nanos = Int(((interval - whole) * 1_000_000_000).rounded())
        if nanos >= 1_000_000_000 {
            return DriveModified(seconds: Int(whole) + 1, nanoseconds: 0)
        }
        return DriveModified(seconds: Int(whole), nanoseconds: max(0, nanos))
    }

    /// Every version of one file that the system keeps, the current one first.
    private static func allVersions(at url: URL) -> [(version: NSFileVersion, current: Bool)] {
        var rows: [(NSFileVersion, Bool)] = []
        if let current = NSFileVersion.currentVersionOfItem(at: url) {
            rows.append((current, true))
        }
        for other in NSFileVersion.otherVersionsOfItem(at: url) ?? [] {
            rows.append((other, false))
        }
        return rows
    }

    public func versions(at path: DrivePath, limit: Int) throws -> DriveVersionList {
        let target = try versionTarget(path)
        var rows: [DriveVersion] = []
        if let modified = target.item.modified,
           let current = NSFileVersion.currentVersionOfItem(at: target.url),
           let id = Self.versionID(of: current) {
            // The current row carries the token of get_drive_item, so a
            // caller can pass it to a restore as `modified`.
            rows.append(DriveVersion(
                versionID: id, modified: modified,
                local: current.hasLocalContents, conflict: versionSystem.isConflict(current), current: true
            ))
        }
        let others = (NSFileVersion.otherVersionsOfItem(at: target.url) ?? [])
            .compactMap { version -> (Date, DriveVersion)? in
                guard let date = version.modificationDate, let id = Self.versionID(of: version) else {
                    return nil
                }
                return (date, DriveVersion(
                    versionID: id, modified: Self.modified(of: date),
                    local: version.hasLocalContents, conflict: versionSystem.isConflict(version), current: false
                ))
            }
            .sorted { lhs, rhs in
                lhs.0 != rhs.0 ? lhs.0 > rhs.0 : lhs.1.versionID < rhs.1.versionID
            }
        rows.append(contentsOf: others.map(\.1))
        let truncated = rows.count > limit
        return DriveVersionList(versions: Array(rows.prefix(limit)), truncated: truncated)
    }

    /// Finds the version that one version_id names for one file. It matches
    /// the identifier against the versions of that file as text, so no
    /// decoder runs on caller input. When nothing matches, it checks the
    /// siblings to tell a version of another file from an unknown one.
    private func resolve(
        _ versionID: String, for target: URL
    ) throws -> (version: NSFileVersion, current: Bool) {
        for row in Self.allVersions(at: target) where Self.versionID(of: row.version) == versionID {
            return row
        }
        let folder = target.deletingLastPathComponent()
        let siblings = (try? FileManager.default.contentsOfDirectory(
            at: folder, includingPropertiesForKeys: nil, options: [.skipsHiddenFiles]
        )) ?? []
        for sibling in siblings.prefix(Self.siblingCheckLimit) where sibling != target {
            let values = try? sibling.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey])
            guard values?.isRegularFile == true, values?.isSymbolicLink != true else { continue }
            if Self.allVersions(at: sibling).contains(where: { Self.versionID(of: $0.version) == versionID }) {
                throw DriveStoreError.versionNotForItem
            }
        }
        throw DriveStoreError.versionNotFound
    }

    /// Waits until the body of a version is on this Mac, or the bound ends.
    private func ensureLocal(_ version: NSFileVersion) throws {
        guard !versionSystem.hasLocalContents(version) else { return }
        do {
            try versionSystem.startDownload(version.url)
        } catch {
            throw DriveStoreError.notDownloaded
        }
        let deadline = Date().addingTimeInterval(versionSystem.downloadWaitSeconds)
        while Date() < deadline {
            try Self.checkNotCancelled(WorkCancellation.current)
            if versionSystem.hasLocalContents(version) { return }
            Thread.sleep(forTimeInterval: versionSystem.pollIntervalSeconds)
        }
        throw DriveStoreError.notDownloaded
    }

    public func versionText(at path: DrivePath, versionID: String, maxBytes: Int) throws -> DriveText {
        let target = try versionTarget(path)
        let resolved = try resolve(versionID, for: target.url)
        try ensureLocal(resolved.version)
        let bodyURL = resolved.version.url
        // A symbolic link in the version store never leaves the version.
        if (try? bodyURL.resourceValues(forKeys: [.isSymbolicLinkKey]))?.isSymbolicLink == true {
            throw DriveStoreError.symlinkRefused
        }
        let read = try coordinatedRead(bodyURL) { url in
            let handle: FileHandle
            do {
                handle = try self.versionSystem.openBody(url)
            } catch {
                throw DriveStoreError.versionNotFound
            }
            defer { try? handle.close() }
            do {
                return try handle.read(upToCount: maxBytes + 1) ?? Data()
            } catch {
                throw DriveStoreError.failed("the version could not be read")
            }
        }
        let truncated = read.count > maxBytes
        let data = truncated ? Self.trimmedUTF8(Data(read.prefix(maxBytes))) : read
        guard !data.contains(0) else { throw DriveStoreError.notText }
        guard let content = String(data: data, encoding: .utf8) else {
            throw DriveStoreError.notText
        }
        let size = (try? FileManager.default.attributesOfItem(atPath: bodyURL.path)[.size] as? Int) ?? data.count
        return DriveText(
            path: path.absolute,
            content: content,
            size: size,
            bytes: data.count,
            truncated: truncated || size > data.count,
            downloadState: target.item.downloadState
        )
    }

    public func restoreVersion(
        at path: DrivePath, versionID: String, ifModified: String, uploadWait: TimeInterval
    ) throws -> DriveRestore {
        let target = try versionTarget(path)
        let resolved = try resolve(versionID, for: target.url)
        if resolved.current { throw DriveStoreError.versionIsCurrent }
        // ADR 0013 ships no conflict resolution. A conflict version is shown by
        // list and read, and a restore refuses it before any download or write.
        if versionSystem.isConflict(resolved.version) { throw DriveStoreError.versionIsConflict }
        // Apple documents that the replace gives the file the name extension of
        // the version when the types differ. The file then has another name,
        // and a file that already has that name loses its text without an
        // error. So a restore needs the same extension. Only the case can
        // differ: the system then keeps the name.
        guard resolved.version.url.pathExtension.lowercased() == target.url.pathExtension.lowercased() else {
            throw DriveStoreError.versionTypeDiffers
        }
        try ensureLocal(resolved.version)
        let bytes = (try? FileManager.default.attributesOfItem(atPath: resolved.version.url.path)[.size] as? Int) ?? 0
        // The modification time of the restored text, read in the coordination
        // and before the compare.
        var restored: DriveModified?
        // The stale check runs inside the coordination, on the nanosecond
        // token, so a change that lands after the caller read the file is a
        // conflict and the version never replaces newer content.
        try coordinatedWrite(target.url, options: .forReplacing) { url in
            try self.writeCheckHook?()
            guard let modified = DriveModified(path: url.path) else {
                throw DriveStoreError.stale(current: nil)
            }
            guard modified.text == ifModified else {
                throw DriveStoreError.stale(current: modified.text)
            }
            // Rule: the state of the file decides, never the result of the
            // system call alone. Apple documents an in-place overwrite and
            // names no state after a throw. The state is read again here, in
            // the same coordination, so no other writer can change it between
            // the call and the read.
            //
            //   - The call threw: "unchanged" is proven only when the inode,
            //     size, modification date, and change date are all equal to
            //     the values from before. The change date moves on every
            //     write, so any sign of a write is an unknown outcome. A
            //     proven unchanged file keeps the plain failure, and the
            //     caller may retry. A state that cannot be read is an unknown
            //     outcome too.
            //   - The call returned: the bytes decide. The file has to hold
            //     exactly the text of the version. This read-back is what the
            //     result reports as local_restored. Any other bytes are an
            //     unknown outcome, and the upload wait never runs for them.
            //
            // The read-back takes a time that grows with the file size, and
            // the coordination blocks other writers for that time. It stops
            // when the server abandons the work.
            let before = FileState(path: url.path)
            var replaceFailed = false
            do {
                try self.versionSystem.replace(resolved.version, url)
            } catch {
                replaceFailed = true
            }
            let after = FileState(path: url.path)
            if replaceFailed {
                if before != nil, before == after {
                    throw DriveStoreError.failed("the version could not be restored")
                }
                throw DriveStoreError.restoreResultUnknown
            }
            guard let after, try self.versionSystem.sameContent(url, resolved.version.url) else {
                throw DriveStoreError.restoreResultUnknown
            }
            // A writer without a file coordination can change a part that the
            // compare already passed. So the state from before the compare has
            // to hold after it. The change date is left out: an attribute
            // change moves it and does not change the text.
            guard let compared = FileState(path: url.path), compared.holdsContent(of: after) else {
                throw DriveStoreError.restoreResultUnknown
            }
            restored = after.modified
        }
        // The file changed on this Mac. From here every failure is an unknown
        // outcome, and the helper never repeats the write.
        do {
            try waitForUpload(target.url, seconds: uploadWait)
            let final = try item(at: path)
            // A file that changed again during the wait no longer holds the
            // text that the read-back saw, and the result must not say so.
            guard let restored, final.modified == restored else {
                throw DriveStoreError.restoreResultUnknown
            }
            return DriveRestore(item: final, bytes: bytes)
        } catch DriveStoreError.uploadUnconfirmed {
            throw DriveStoreError.uploadUnconfirmed
        } catch let error as HelperError where error.code == .timeout {
            // A cancel or a work timeout reaches the caller as a timeout.
            throw error
        } catch {
            throw DriveStoreError.restoreResultUnknown
        }
    }

    /// Bytes that the read-back of a restore compares at a time.
    private static let compareChunkBytes = 1024 * 1024

    /// True when two items hold the same bytes. It compares regular files in
    /// chunks, so it uses bounded memory and stops on a cancel. A package is a
    /// folder, and FileManager compares it as a whole.
    static func sameContent(_ lhs: URL, _ rhs: URL) throws -> Bool {
        var isDirectory: ObjCBool = false
        if FileManager.default.fileExists(atPath: lhs.path, isDirectory: &isDirectory), isDirectory.boolValue {
            return FileManager.default.contentsEqual(atPath: lhs.path, andPath: rhs.path)
        }
        guard let left = try? FileHandle(forReadingFrom: lhs) else { return false }
        defer { try? left.close() }
        guard let right = try? FileHandle(forReadingFrom: rhs) else { return false }
        defer { try? right.close() }
        while true {
            try checkNotCancelled(WorkCancellation.current)
            // The chunks are released on each turn.
            let more: Bool? = autoreleasepool {
                guard let a = try? left.read(upToCount: compareChunkBytes) ?? Data(),
                      let b = try? right.read(upToCount: compareChunkBytes) ?? Data(),
                      a == b
                else { return nil }
                return !a.isEmpty
            }
            guard let more else { return false }
            if !more { return true }
        }
    }

    /// Polls the upload state of one file until iCloud reports it uploaded.
    ///
    /// Only an explicit `isUbiquitousItem == false` skips the wait: such a file
    /// has no upload. A state that cannot be read, or that lacks a value, is
    /// never a confirmed upload, so the wait keeps polling and ends as
    /// `uploadUnconfirmed`. A transient error is normal here: the probe saw
    /// one before the upload landed.
    ///
    /// The end of this wait never proves the upload of the restored text.
    /// Decision 0013 records the measurement of 2027-01-02: the flag belongs to
    /// the item, it kept its old value for up to 0.75 seconds after a restore,
    /// and no public call names the content that reached iCloud. So a restore
    /// always reports upload_state unconfirmed. The wait only tells a file that
    /// iCloud reports as uploaded from one that it does not.
    ///
    /// Apple says not to poll the key inside a coordination block. This wait
    /// polls outside any coordination block.
    ///
    /// A file that macOS does not report as an iCloud item reports no
    /// `isUbiquitousItem` value (nil, not false) on the test Mac. That is not
    /// an explicit answer, so such a file waits the full `seconds` (120 s for a
    /// restore), holds the single change slot of the helper, and ends as
    /// `uploadUnconfirmed`, with the restored text already in the file. The
    /// `false` of `FileManager.isUbiquitousItem(at:)` is no shortcut, because
    /// it can also mean "unknown". In the live check for 1.15.0, a restore of
    /// a real iCloud Drive file did not wait, so this rule stays.
    private func waitForUpload(_ url: URL, seconds: TimeInterval) throws {
        let deadline = Date().addingTimeInterval(seconds)
        while true {
            try Self.checkNotCancelled(WorkCancellation.current)
            let state = try? versionSystem.uploadState(url)
            if state?.isUbiquitousItem == false { return }
            if state?.isUbiquitousItem == true, state?.isUploaded == true { return }
            if Date() >= deadline { throw DriveStoreError.uploadUnconfirmed }
            Thread.sleep(forTimeInterval: versionSystem.pollIntervalSeconds)
        }
    }

    // MARK: - Records

    private static let resourceKeys: [URLResourceKey] = [
        .isDirectoryKey, .isRegularFileKey, .isSymbolicLinkKey, .isPackageKey, .fileSizeKey,
        .isUbiquitousItemKey,
        .ubiquitousItemDownloadingStatusKey, .ubiquitousItemIsDownloadingKey,
    ]

    /// Suffix of the stand-in file that iCloud keeps for an item that is not
    /// downloaded. `report.pdf.icloud` is the stand-in of `report.pdf`.
    private static let placeholderSuffix = ".icloud"

    /// True for a stand-in file. A folder can have any name, so a folder with
    /// this suffix is a folder.
    private static func isPlaceholder(_ url: URL) -> Bool {
        let name = url.lastPathComponent
        guard name.hasSuffix(placeholderSuffix), name.count > placeholderSuffix.count else { return false }
        return fileInfo(url.path).map { $0.st_mode & S_IFMT == S_IFREG } ?? false
    }

    /// The name that a caller sees: Unicode NFC, without the stand-in suffix.
    static func visibleName(_ url: URL) -> String {
        var name = url.lastPathComponent
        if isPlaceholder(url) { name = String(name.dropLast(placeholderSuffix.count)) }
        name = name.precomposedStringWithCanonicalMapping
        name.makeContiguousUTF8()
        return name
    }

    /// Builds the record of one directory entry from its URL. A hidden entry
    /// returns nil: it is not part of the listing. An iCloud stand-in returns
    /// the record of the real name, marked not downloaded.
    func record(_ url: URL, parent: String) -> DriveItem? {
        if url.lastPathComponent.hasPrefix(".") { return nil }
        let name = Self.visibleName(url)
        let values = try? url.resourceValues(forKeys: Set(Self.resourceKeys))
        var kind = Self.kind(values)
        var size = values?.fileSize
        var downloadState = Self.downloadState(values)
        if Self.isPlaceholder(url) {
            kind = .file
            size = nil
            downloadState = .notDownloaded
        }
        let path = parent == "/" ? "/" + name : parent + "/" + name
        return DriveItem(
            path: path,
            name: name,
            kind: kind,
            size: size,
            modified: DriveModified(path: url.path),
            downloadState: downloadState
        )
    }

    private func record(
        _ values: URLResourceValues?, modified: DriveModified?, name: String, path: String
    ) -> DriveItem {
        DriveItem(
            path: path,
            name: name,
            kind: Self.kind(values),
            size: values?.fileSize,
            modified: modified,
            downloadState: Self.downloadState(values)
        )
    }

    /// Orders two rows the way a listing reports them: by name, then by path.
    private static func ordered(_ lhs: DriveItem, before rhs: DriveItem) -> Bool {
        if lhs.name != rhs.name { return lhs.name < rhs.name }
        return lhs.path < rhs.path
    }

    /// Inserts one row into the bounded page, dropping the largest name when
    /// the page is full. The page stays sorted, so the result is the smallest
    /// `limit` rows of the folder.
    private static func keep(_ item: DriveItem, in rows: inout [DriveItem], limit: Int) {
        if rows.count >= limit, let last = rows.last, !ordered(item, before: last) {
            return
        }
        var low = 0
        var high = rows.count
        while low < high {
            let middle = (low + high) / 2
            if ordered(rows[middle], before: item) {
                low = middle + 1
            } else {
                high = middle
            }
        }
        rows.insert(item, at: low)
        if rows.count > limit {
            rows.removeLast()
        }
    }

    private static func kind(_ values: URLResourceValues?) -> DriveKind {
        guard let values else { return .other }
        if values.isSymbolicLink == true { return .symlink }
        if values.isDirectory == true {
            // A package is a folder that the Finder shows as one item, so a
            // listing reports it as a file and never walks into it.
            return values.isPackage == true ? .file : .folder
        }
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

    /// Ends a coordination when the server abandons the work. It checks the
    /// cancellation of the worker before the coordination starts and cancels
    /// the coordinator when the budget ends, so a blocked coordination
    /// returns instead of holding the worker. A cancelled coordination maps
    /// to the work timeout, never to a file system failure.
    private func cancellable(_ coordinator: NSFileCoordinator, _ body: (WorkCancellation?) throws -> Void) throws {
        let cancellation = WorkCancellation.current
        try Self.checkNotCancelled(cancellation)
        let box = CoordinatorBox(coordinator)
        let remove = cancellation?.onCancel { box.coordinator.cancel() } ?? {}
        defer { remove() }
        // A cancel can arrive between the first check and the registration.
        // The action then ran before the coordination started, so check again.
        try Self.checkNotCancelled(cancellation)
        try body(cancellation)
        try Self.checkNotCancelled(cancellation)
    }

    static func checkNotCancelled(_ cancellation: WorkCancellation?) throws {
        if cancellation?.isCancelled == true {
            throw HelperError.timeout(
                ErrorReason.workTimeout,
                "the iCloud Drive work stopped because the request timed out"
            )
        }
    }

    private func coordinatedRead<Result>(_ url: URL, _ body: (URL) throws -> Result) throws -> Result {
        let coordinator = NSFileCoordinator(filePresenter: nil)
        var coordinationError: NSError?
        var outcome: Result?
        var failure: Error?
        try cancellable(coordinator) { cancellation in
            coordinator.coordinate(readingItemAt: url, options: [], error: &coordinationError) { readURL in
                do {
                    try Self.checkNotCancelled(cancellation)
                    outcome = try body(readURL)
                } catch {
                    failure = error
                }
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
        try cancellable(coordinator) { cancellation in
            coordinator.coordinate(writingItemAt: url, options: options, error: &coordinationError) { writeURL in
                do {
                    try Self.checkNotCancelled(cancellation)
                    try body(writeURL)
                } catch {
                    failure = error
                }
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

/// Carries a file coordinator to the cancel action of the worker.
/// `NSFileCoordinator.cancel()` is safe to call from another thread.
private final class CoordinatorBox: @unchecked Sendable {
    let coordinator: NSFileCoordinator

    init(_ coordinator: NSFileCoordinator) {
        self.coordinator = coordinator
    }
}

/// What `lstat` reports about one file, without a cache and without following
/// a final symbolic link. Two equal states are the proof that a file did not
/// change. The change date cannot be set by a caller and moves on every write.
struct FileState: Equatable {
    var inode: UInt64
    var size: Int64
    var modifiedSeconds: Int
    var modifiedNanoseconds: Int
    var changedSeconds: Int
    var changedNanoseconds: Int

    var modified: DriveModified {
        DriveModified(seconds: modifiedSeconds, nanoseconds: modifiedNanoseconds)
    }

    /// True when no write changed the file between the two states: the same
    /// inode, size, and modification date. The change date can differ.
    func holdsContent(of other: FileState) -> Bool {
        inode == other.inode && size == other.size && modified == other.modified
    }

    /// Nil when the path cannot be read.
    init?(path: String) {
        var info = stat()
        guard lstat(path, &info) == 0 else { return nil }
        inode = UInt64(info.st_ino)
        size = Int64(info.st_size)
        modifiedSeconds = Int(info.st_mtimespec.tv_sec)
        modifiedNanoseconds = Int(info.st_mtimespec.tv_nsec)
        changedSeconds = Int(info.st_ctimespec.tv_sec)
        changedNanoseconds = Int(info.st_ctimespec.tv_nsec)
    }
}

/// The iCloud upload state of one file, as the system reports it. A value is
/// nil when the system did not report it.
struct UploadState: Equatable {
    var isUbiquitousItem: Bool?
    var isUploaded: Bool?
}

/// The system calls behind the version tools. See `versionSystem`.
struct VersionSystem {
    /// True when the body of a version is on this Mac.
    var hasLocalContents: (NSFileVersion) -> Bool = { $0.hasLocalContents }
    /// True when a version is an unresolved conflict version.
    var isConflict: (NSFileVersion) -> Bool = { $0.isConflict }
    /// Asks iCloud to download the body of a version.
    var startDownload: (URL) throws -> Void = {
        try FileManager.default.startDownloadingUbiquitousItem(at: $0)
    }
    /// Replaces the file with the body of a version, in place. Production
    /// keeps the system call. The result of the call is not used: the state
    /// of the file decides.
    var replace: (NSFileVersion, URL) throws -> Void = { version, url in
        _ = try version.replaceItem(at: url, options: [])
    }
    /// Compares the restored file with the body of the version.
    var sameContent: (URL, URL) throws -> Bool = { try FileDriveStore.sameContent($0, $1) }
    /// Opens the body of a version for reading.
    var openBody: (URL) throws -> FileHandle = { try FileHandle(forReadingFrom: $0) }
    /// Reads the upload state of a file without a cached value.
    var uploadState: (URL) throws -> UploadState = { url in
        var fresh = url
        fresh.removeAllCachedResourceValues()
        let values = try fresh.resourceValues(forKeys: [
            .isUbiquitousItemKey, .ubiquitousItemIsUploadedKey,
        ])
        return UploadState(
            isUbiquitousItem: values.isUbiquitousItem,
            isUploaded: values.ubiquitousItemIsUploaded
        )
    }
    var downloadWaitSeconds: TimeInterval = FileDriveStore.versionDownloadWaitSeconds
    var pollIntervalSeconds: TimeInterval = FileDriveStore.pollIntervalSeconds
}
