import Darwin
import DomainSupport
import Foundation
import HelperCore

/// One metadata search. Decision 0020 holds the design and the measurements.
public struct DriveSearchQuery: Sendable, Equatable {
    /// The folder to search. It is never a row of its own search.
    public var root: DrivePath
    /// Text that the item name has to hold, without regard to case.
    public var nameContains: String?
    /// `file` or `folder`. Nil also returns links and other items.
    public var kind: DriveKind?
    /// Both ends of the modification range are part of it.
    public var modifiedFrom: DriveModified?
    public var modifiedTo: DriveModified?
    /// The folders that the caller may read. Nil means no restriction.
    public var scopes: [DrivePath]?
    public var limit: Int
    /// The components of the last examined path of the page before.
    public var after: [String]?

    public init(
        root: DrivePath, nameContains: String?, kind: DriveKind?,
        modifiedFrom: DriveModified?, modifiedTo: DriveModified?,
        scopes: [DrivePath]?, limit: Int, after: [String]?
    ) {
        self.root = root
        self.nameContains = nameContains
        self.kind = kind
        self.modifiedFrom = modifiedFrom
        self.modifiedTo = modifiedTo
        self.scopes = scopes
        self.limit = limit
        self.after = after
    }
}

/// One page of a search.
public struct DriveSearchPage: Sendable, Equatable {
    public var items: [DriveItem]
    /// Present when the walk stopped before the end of the tree, for any
    /// reason. It names the last examined item, which is not always a row.
    public var nextAfter: String?
    /// Items that the walk could not look at: a folder that macOS refuses, or a
    /// path above the path limits. An item at the end of a page counts on the
    /// next page only.
    public var skipped: Int

    public init(items: [DriveItem], nextAfter: String?, skipped: Int) {
        self.items = items
        self.nextAfter = nextAfter
        self.skipped = skipped
    }
}

/// The cursor of a search: the standard base64 of an absolute path. The walk
/// only compares it with other paths and never opens it.
public enum DriveSearchCursor {
    public static let maxBytes = 2048

    public static func encode(_ components: [String]) -> String {
        Data(("/" + components.joined(separator: "/")).utf8).base64EncodedString()
    }

    public static func decode(_ text: String) throws -> [String] {
        guard text.utf8.count <= maxBytes, let data = Data(base64Encoded: text),
              let path = String(data: data, encoding: .utf8), path.hasPrefix("/")
        else { throw refused }
        let components = path.dropFirst().split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard components.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." }) else { throw refused }
        return components
    }

    static var refused: HelperError {
        HelperError.validation(
            ErrorReason.invalidField, "after must be a next_after value of a search with the same root")
    }
}

extension FileDriveStore {
    /// The bounds of one search call, and the clock that measures it. Tests
    /// make them small. Production code keeps the defaults.
    struct SearchBounds {
        /// New names that one call reads, and names of any one folder. The
        /// folders that the cursor passes through were read by a page before,
        /// so their names do not count together with the new ones. Then a stop
        /// without progress always means one folder above this bound.
        /// Decision 0020 measured the names pass.
        var items = 200_000
        /// Seconds of one walk. It stays below the work budget of the helper,
        /// so the page that the walk has found still reaches the caller.
        var seconds: TimeInterval = 8
        var now: () -> TimeInterval = { ProcessInfo.processInfo.systemUptime }
    }

    public func search(_ query: DriveSearchQuery) throws -> DriveSearchPage {
        let directory = try url(for: query.root, followLast: true)
        guard let info = Self.fileInfo(directory.path) else { throw DriveStoreError.notFound }
        guard info.st_mode & S_IFMT == S_IFDIR else { throw DriveStoreError.notDirectory }
        // The walk never enters a package, so a root inside one is refused too.
        var folder = directory
        for _ in query.root.components {
            guard !Self.isPackage(folder) else { throw DriveStoreError.notDirectory }
            folder.deleteLastPathComponent()
        }
        searchRootHook?()
        guard let real = Self.realPath(directory) else { throw DriveStoreError.notFound }
        // The walk trusts this real path. A link that took the place of a
        // folder of the path after the first check changes it, so the root and
        // the links are checked again after the read.
        guard Self.insideRoot(real, root: resolvedRoot) else { throw DriveStoreError.outsideRoot }
        _ = try url(for: query.root, followLast: true)
        var walk = DriveSearchWalk(store: self, query: query)
        return try walk.run(directory, real: real)
    }

    /// What lstat reports, which never follows a link, or nil.
    static func fileInfo(_ path: String) -> stat? {
        var info = stat()
        return lstat(path, &info) == 0 ? info : nil
    }

    /// True for a folder that the Finder shows as one file.
    static func isPackage(_ url: URL) -> Bool {
        (try? url.resourceValues(forKeys: [.isPackageKey]))?.isPackage == true
    }
}

/// The walk of one search: depth first, each folder before its content, and
/// the names of a folder in order. So the rows are in path order, compared
/// component by component, and the walk never holds more than the names of the
/// folders on the current path.
private struct DriveSearchWalk {
    private enum Stop: Error {
        /// One more match exists after a full page.
        case page
        case items
        case time
    }

    private enum Scope { case inside, above, outside }

    private struct Entry {
        var name: String
        /// Name on the disk. It differs for a stand-in file.
        var file: String
    }

    private let store: FileDriveStore
    private let query: DriveSearchQuery
    private let needle: String?
    private let scopes: [[String]]?
    private let bounds: FileDriveStore.SearchBounds
    private let deadline: TimeInterval
    private let cancellation = WorkCancellation.current

    private var rows: [DriveItem] = []
    /// Rows from `confirmed` on belong to the folder of `unconfirmed`.
    private var confirmed = 0
    private var unconfirmed: (folder: URL, real: String)?
    private var read = 0
    private var skipped = 0
    /// `skipped` at the last examined path. After a stop, the next page looks
    /// again at everything behind that path, so only this part is reported and
    /// each item counts on one page.
    private var settled = 0
    /// The last examined path. Everything before it is done.
    private var position: [String]?

    init(store: FileDriveStore, query: DriveSearchQuery) {
        self.store = store
        self.query = query
        needle = query.nameContains.map(Self.folded)
        scopes = query.scopes?.map(\.components)
        bounds = store.searchBounds
        deadline = bounds.now() + bounds.seconds
        position = query.after
    }

    mutating func run(_ directory: URL, real: String) throws -> DriveSearchPage {
        let root = query.root.components
        var resume: ArraySlice<String> = []
        if let after = query.after {
            guard after.count > root.count, after.starts(with: root) else { throw DriveSearchCursor.refused }
            resume = after[root.count...]
        }
        guard scope(of: root) != .outside else { throw DriveStoreError.outsideRoot }
        do {
            try visit(root, directory, real: real, resume: resume)
        } catch let stop as Stop {
            _ = confirmRows()
            guard let position, position != query.after else {
                // The walk did not pass one item, so another page would stop
                // at the same place.
                if stop == .time {
                    throw HelperError.timeout(
                        ErrorReason.workTimeout, "the search reached no new item in time; search a smaller folder")
                }
                throw DriveStoreError.searchTooLarge
            }
            return DriveSearchPage(items: rows, nextAfter: DriveSearchCursor.encode(position), skipped: settled)
        }
        return DriveSearchPage(items: rows, nextAfter: nil, skipped: skipped)
    }

    /// Walks one folder. `resume` holds the rest of the cursor below it.
    private mutating func visit(
        _ folder: [String], _ url: URL, real: String, resume: ArraySlice<String>
    ) throws {
        let inside = scope(of: folder) == .inside
        let entries = inside
            ? try names(
                url, real: real, isRoot: folder.count == query.root.components.count, passing: !resume.isEmpty)
            : scopeNames(below: folder)
        for entry in entries {
            if let first = resume.first, entry.name < first { continue }
            try check()
            let path = folder + [entry.name]
            let child = url.appendingPathComponent(entry.file)
            let passed = entry.name == resume.first
            guard let info = FileDriveStore.fileInfo(child.path) else {
                // An item that is gone is not an item that was not readable.
                if errno != ENOENT, !passed { skipped += 1 }
                continue
            }
            let allowed = scope(of: path) == .inside
            if allowed, path.count > DrivePath.maxComponents || Self.bytes(path) > DrivePath.maxBytes {
                // No Drive tool takes such a path, so the walk stops here.
                if !passed { skipped += 1 }
                continue
            }
            // A stand-in is a file. A folder keeps its name, whatever it is.
            let isFolder = info.st_mode & S_IFMT == S_IFDIR && !FileDriveStore.isPackage(child)
            if allowed, !passed {
                if try examine(path, child, info: info, isFolder: isFolder) { unconfirmed = (url, real) }
                position = path
                settled = skipped
            }
            guard isFolder else { continue }
            guard confirmRows() else { return }
            try visit(path, child, real: real + "/" + entry.file, resume: passed ? resume.dropFirst() : [])
        }
        _ = confirmRows()
    }

    /// Checks that the folder of the last rows still has its real path. A link
    /// that took its place during the walk can give the size and the date of an
    /// item outside the root, so those rows are dropped, and the folder counts
    /// as skipped. The check comes after the values are read and before the
    /// rows leave the walk: at each child folder, at the end of the folder, and
    /// at a stop. One check for each row would cost 12 to 26 percent in a local
    /// folder of 2,000 files. A link that comes and goes between two checks is
    /// not seen.
    private mutating func confirmRows() -> Bool {
        guard let (folder, real) = unconfirmed else { return true }
        unconfirmed = nil
        if let now = FileDriveStore.realPath(folder), Self.samePath(now, real) {
            confirmed = rows.count
            return true
        }
        rows.removeSubrange(confirmed...)
        countReplacedFolder()
        return false
    }

    /// The next page sees a link there and not a folder, so it does not count
    /// this folder again.
    private mutating func countReplacedFolder() {
        skipped += 1
        settled += 1
    }

    /// Adds the item to the page when it matches. The name and the state from
    /// lstat decide first, so only a row costs the iCloud values. It returns
    /// true for a new row.
    private mutating func examine(_ path: [String], _ url: URL, info: stat, isFolder: Bool) throws -> Bool {
        let name = path[path.count - 1]
        if let needle, Self.folded(name).range(of: needle, options: .literal) == nil { return false }
        let modified = DriveModified(
            seconds: Int(info.st_mtimespec.tv_sec), nanoseconds: Int(info.st_mtimespec.tv_nsec))
        guard matches(kind: Self.kind(info, isFolder: isFolder), modified: modified) else { return false }
        let parent = "/" + path.dropLast().joined(separator: "/")
        // The item can change between the two looks, so the row decides again.
        guard let item = store.record(url, parent: parent), let modified = item.modified,
              matches(kind: item.kind, modified: modified)
        else { return false }
        guard rows.count < query.limit else { throw Stop.page }
        rows.append(item)
        return true
    }

    private func matches(kind: DriveKind, modified: DriveModified) -> Bool {
        if let wanted = query.kind, wanted != kind { return false }
        if let from = query.modifiedFrom, modified < from { return false }
        if let to = query.modifiedTo, to < modified { return false }
        return true
    }

    private static func kind(_ info: stat, isFolder: Bool) -> DriveKind {
        switch info.st_mode & S_IFMT {
        case S_IFDIR: return isFolder ? .folder : .file
        case S_IFREG: return .file
        case S_IFLNK: return .symlink
        default: return .other
        }
    }

    /// Stops on a cancel and at the end of the time. It runs for each item.
    private func check() throws {
        try FileDriveStore.checkNotCancelled(cancellation)
        if bounds.now() >= deadline { throw Stop.time }
    }

    // MARK: - Names

    /// The visible names of one folder in order, with no other value. A stop
    /// inside this read drops the names, and the cursor stays at the folder.
    /// `passing` is true for a folder that the cursor leads through.
    private mutating func names(_ url: URL, real: String, isRoot: Bool, passing: Bool) throws -> [Entry] {
        store.searchReadHook?(url)
        var failed = false
        let enumerator = FileManager.default.enumerator(
            at: url, includingPropertiesForKeys: nil, options: [.skipsSubdirectoryDescendants],
            errorHandler: { _, _ in
                failed = true
                return true
            })
        var entries: [Entry] = []
        var count = read
        if let enumerator {
            for case let child as URL in enumerator {
                try check()
                count += 1
                guard count <= bounds.items else { throw Stop.items }
                let file = child.lastPathComponent
                guard !file.hasPrefix(".") else { continue }
                entries.append(Entry(name: FileDriveStore.visibleName(child), file: file))
            }
        } else {
            failed = true
        }
        // The walk reads the folders above the cursor first, so nothing counts yet
        // when it reads them.
        if !passing { read = count }
        // A link that took the place of the folder during the walk leads to
        // another real path. Its names are dropped.
        guard let now = FileDriveStore.realPath(url), Self.samePath(now, real) else {
            countReplacedFolder()
            return []
        }
        if failed {
            if isRoot {
                throw query.root.isRoot ? DriveStoreError.denied : DriveStoreError.failed("access to the folder is denied")
            }
            skipped += 1
        }
        entries.sort { $0.name == $1.name ? $0.file < $1.file : $0.name < $1.name }
        // A stand-in and the real file share one name. The real file sorts
        // first, because its name on the disk is shorter.
        var unique: [Entry] = []
        unique.reserveCapacity(entries.count)
        for entry in entries where entry.name != unique.last?.name { unique.append(entry) }
        return unique
    }

    /// The names that lead from a folder above the scopes to the scopes. The
    /// folder itself is never read, so no name outside the scopes is seen.
    private func scopeNames(below folder: [String]) -> [Entry] {
        let next = (scopes ?? []).filter { $0.count > folder.count && $0.starts(with: folder) }.map { $0[folder.count] }
        return Set(next).sorted().map { Entry(name: $0, file: $0) }
    }

    private func scope(of path: [String]) -> Scope {
        guard let scopes else { return .inside }
        if scopes.contains(where: { path.starts(with: $0) }) { return .inside }
        return scopes.contains(where: { $0.starts(with: path) }) ? .above : .outside
    }

    // MARK: - Text

    private static func folded(_ text: String) -> String {
        text.precomposedStringWithCanonicalMapping.lowercased().precomposedStringWithCanonicalMapping
    }

    /// UTF-8 bytes of the absolute path.
    private static func bytes(_ path: [String]) -> Int {
        path.reduce(0) { $0 + 1 + $1.utf8.count }
    }

    /// The disk reports its own spelling of a name, which can differ from the
    /// spelling of the caller in case and in Unicode form.
    private static func samePath(_ lhs: String, _ rhs: String) -> Bool {
        lhs == rhs || folded(lhs) == folded(rhs)
    }
}
