import DomainSupport
import Foundation
import XCTest

@testable import DriveDomain
@testable import HelperCore

/// The walk of `search_items` on a temporary folder: order, paging, filters,
/// scopes, bounds, and the links and packages that it never enters.
final class DriveSearchStoreTests: XCTestCase {
    private var root: URL!
    private var store: FileDriveStore!
    private let fm = FileManager.default

    override func setUpWithError() throws {
        root = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("drive-search-\(UUID().uuidString)", isDirectory: true)
        try fm.createDirectory(at: root, withIntermediateDirectories: true)
        store = FileDriveStore(root: root)
    }

    override func tearDownWithError() throws {
        // A test that removed the access of a folder gives it back here.
        if let all = fm.enumerator(atPath: root.path) {
            for case let name as String in all where name.hasSuffix("locked") {
                _ = chmod(root.appendingPathComponent(name).path, 0o755)
            }
        }
        try? fm.removeItem(at: root)
    }

    /// Creates folders (a trailing slash) and files, with their parents.
    private func make(_ paths: String...) throws {
        for path in paths {
            let url = root.appendingPathComponent(path)
            if path.hasSuffix("/") {
                try fm.createDirectory(at: url, withIntermediateDirectories: true)
            } else {
                try fm.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
                try Data("x".utf8).write(to: url)
            }
        }
    }

    private func query(
        _ path: String = "/", name: String? = nil, kind: DriveKind? = nil,
        from: DriveModified? = nil, to: DriveModified? = nil,
        scopes: [String]? = nil, limit: Int = 200, after: String? = nil
    ) throws -> DriveSearchQuery {
        DriveSearchQuery(
            root: try DrivePath.parse(path), nameContains: name, kind: kind,
            modifiedFrom: from, modifiedTo: to,
            scopes: try scopes?.map(DrivePath.parse), limit: limit,
            after: try after.map { try DriveSearchCursor.decode($0) }
        )
    }

    private func paths(_ query: DriveSearchQuery) throws -> [String] {
        try store.search(query).items.map(\.path)
    }

    /// Reads every page and checks that each page obeys its limit.
    private func allPages(limit: Int, _ build: (String?) throws -> DriveSearchQuery) throws -> [String] {
        var rows: [String] = []
        var cursor: String?
        for _ in 0..<1000 {
            let page = try store.search(try build(cursor))
            XCTAssertLessThanOrEqual(page.items.count, limit)
            rows += page.items.map(\.path)
            guard let next = page.nextAfter else { return rows }
            XCTAssertNotEqual(next, cursor, "a page made no progress")
            cursor = next
        }
        XCTFail("the paging never ended")
        return rows
    }

    // MARK: - Order and paging

    /// A folder comes before its content, and its content comes before the
    /// next sibling. A flat text order would put "/a b.txt" before "/a/b.txt".
    func testRowsComeInPathOrderComponentByComponent() throws {
        try make("a/c/d.txt", "a b.txt", "a/b.txt", "B.txt", "z/")
        XCTAssertEqual(try paths(query()), ["/B.txt", "/a", "/a/b.txt", "/a/c", "/a/c/d.txt", "/a b.txt", "/z"])
    }

    func testEveryPageSizeReturnsEachMatchOnce() throws {
        try make("a/c/d.txt", "a b.txt", "a/b.txt", "B.txt", "z/1.txt", "z/2.txt", "z/y/3.txt", "zz.txt")
        let whole = try paths(query())
        XCTAssertEqual(whole.count, 12)
        for limit in 1...13 {
            XCTAssertEqual(try allPages(limit: limit) { try query(limit: limit, after: $0) }, whole, "limit \(limit)")
        }
        let filtered = try paths(query(name: ".txt"))
        for limit in 1...9 {
            XCTAssertEqual(
                try allPages(limit: limit) { try query(name: ".txt", limit: limit, after: $0) }, filtered, "limit \(limit)")
        }
    }

    /// The last page of an exact fit is not truncated: the walk looks for one
    /// more match before it reports a next page.
    func testAnExactFitIsNotTruncated() throws {
        try make("1.txt", "2.txt", "other")
        let page = try store.search(query(name: ".txt", limit: 2))
        XCTAssertEqual(page.items.count, 2)
        XCTAssertNil(page.nextAfter)
    }

    func testTheCursorStaysExactWhenItsItemIsGone() throws {
        try make("a.txt", "b/1.txt", "c.txt", "d.txt")
        let first = try store.search(query(limit: 2))
        XCTAssertEqual(first.items.map(\.path), ["/a.txt", "/b"])
        try fm.removeItem(at: root.appendingPathComponent("b"))
        try make("a0.txt")
        XCTAssertEqual(try paths(query(after: first.nextAfter)), ["/c.txt", "/d.txt"])
    }

    // MARK: - Filters

    func testTheNameFilterIgnoresCaseAndFormAndNeverMatchesAFolderOfThePath() throws {
        try make("Report/q3.txt", "REPORT-2.txt", "e\u{301}te\u{301}.txt", "notes.txt")
        XCTAssertEqual(try paths(query(name: "rePort")), ["/REPORT-2.txt", "/Report"])
        XCTAssertEqual(try paths(query(name: "\u{C9}T\u{C9}")), ["/\u{E9}t\u{E9}.txt"])
    }

    func testTheKindFilterCountsAPackageAsAFileAndNeverWalksIntoIt() throws {
        try make("Doc.rtfd/TXT.rtf", "Folder/a.txt")
        XCTAssertEqual(try paths(query(kind: .folder)), ["/Folder"])
        XCTAssertEqual(try paths(query(kind: .file)), ["/Doc.rtfd", "/Folder/a.txt"])
    }

    func testTheDateRangeIncludesBothEnds() throws {
        try make("1", "2", "3", "4")
        for (index, name) in ["1", "2", "3", "4"].enumerated() {
            try fm.setAttributes(
                [.modificationDate: Date(timeIntervalSince1970: TimeInterval(1_800_000_000 + index))],
                ofItemAtPath: root.appendingPathComponent(name).path)
        }
        func at(_ second: Int) -> DriveModified { DriveModified(seconds: 1_800_000_000 + second, nanoseconds: 0) }
        XCTAssertEqual(try paths(query(from: at(1), to: at(2))), ["/2", "/3"])
        XCTAssertEqual(try paths(query(from: at(3))), ["/4"])
        XCTAssertEqual(try paths(query(to: DriveModified(seconds: 1_799_999_999, nanoseconds: 999_999_999))), [])
    }

    func testARowHasTheFieldsOfAListing() throws {
        try make("a/b.txt")
        let row = try store.search(query("/a")).items.first
        XCTAssertEqual(row, try store.items(at: DrivePath.parse("/a"), limit: 1, after: nil).first)
        XCTAssertEqual(row?.size, 1)
    }

    // MARK: - Scopes

    /// Names outside the scope sort first here. A limit before the scope would
    /// return nothing and hide the match.
    func testTheScopeAppliesBeforeTheLimitAndNoOtherFolderIsRead() throws {
        try make("A/1.txt", "B/2.txt", "In/deep/3.txt", "In/4.txt", "Other/x/5.txt", "Top/Sub/6.txt", "Top/7.txt")
        var read: [String] = []
        store.searchReadHook = { read.append($0.lastPathComponent) }
        let page = try store.search(query(name: ".txt", scopes: ["/In", "/Top/Sub"], limit: 1))
        XCTAssertEqual(page.items.map(\.path), ["/In/4.txt"])
        XCTAssertEqual(try paths(query(scopes: ["/In", "/Top/Sub"])), [
            "/In", "/In/4.txt", "/In/deep", "/In/deep/3.txt", "/Top/Sub", "/Top/Sub/6.txt",
        ])
        XCTAssertEqual(Set(read), ["In", "deep", "Sub"], "a folder outside the scope was read")
    }

    func testPagingWithAScopeReturnsEachMatchOnce() throws {
        try make("A/1", "In/1", "In/2", "In/d/3", "Top/Sub/4", "Top/Sub/5", "Top/6")
        let whole = try paths(query(scopes: ["/Top/Sub", "/In"]))
        XCTAssertEqual(whole.count, 8)
        for limit in 1...8 {
            XCTAssertEqual(
                try allPages(limit: limit) { try query(scopes: ["/Top/Sub", "/In"], limit: limit, after: $0) }, whole)
        }
    }

    func testARootOutsideTheScopeIsRefused() throws {
        try make("A/1.txt", "In/2.txt")
        XCTAssertThrowsError(try store.search(query("/A", scopes: ["/In"]))) {
            XCTAssertEqual($0 as? DriveStoreError, .outsideRoot)
        }
        XCTAssertEqual(try paths(query("/In", scopes: ["/In"])), ["/In/2.txt"])
    }

    func testAScopeThatIsALinkIsNotEntered() throws {
        try make("Real/1.txt", "Top/")
        try fm.createSymbolicLink(
            at: root.appendingPathComponent("Top/In"), withDestinationURL: root.appendingPathComponent("Real"))
        XCTAssertEqual(try paths(query(name: "1.txt", scopes: ["/Top/In"])), [])
        XCTAssertEqual(try paths(query(name: "1.txt", scopes: ["/Top/In/Sub"])), [])
    }

    // MARK: - What the walk never enters

    func testALinkIsReportedAndNeverFollowed() throws {
        let outside = fm.temporaryDirectory.appendingPathComponent("drive-search-out-\(UUID().uuidString)")
        try fm.createDirectory(at: outside, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: outside) }
        try Data("x".utf8).write(to: outside.appendingPathComponent("secret.txt"))
        try make("a.txt")
        try fm.createSymbolicLink(at: root.appendingPathComponent("link"), withDestinationURL: outside)
        let page = try store.search(query())
        XCTAssertEqual(page.items.map(\.path), ["/a.txt", "/link"])
        XCTAssertEqual(page.items.last?.kind, .symlink)
        XCTAssertThrowsError(try store.search(query("/link"))) {
            XCTAssertEqual($0 as? DriveStoreError, .symlinkRefused)
        }
    }

    /// Another process replaces a folder with a link after the walk looked at
    /// it. The names behind the link are dropped. The link can also take the
    /// place of a folder above, where the system follows it without an error.
    func testAFolderThatBecomesALinkDuringTheWalkGivesNoName() throws {
        let outside = fm.temporaryDirectory.appendingPathComponent("drive-search-out-\(UUID().uuidString)")
        try fm.createDirectory(at: outside.appendingPathComponent("sub"), withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: outside) }
        try Data("x".utf8).write(to: outside.appendingPathComponent("secret.txt"))
        try Data("x".utf8).write(to: outside.appendingPathComponent("sub/secret.txt"))
        for read in ["dir", "sub"] {
            try make("dir/sub/inside.txt", "other/b.txt")
            let directory = root.appendingPathComponent("dir")
            store.searchReadHook = { [fm] url in
                guard url.lastPathComponent == read else { return }
                try? fm.removeItem(at: directory)
                try? fm.createSymbolicLink(at: directory, withDestinationURL: outside)
            }
            let page = try store.search(query(name: ".txt"))
            XCTAssertEqual(page.items.map(\.path), ["/other/b.txt"], read)
            XCTAssertEqual(page.skipped, 1, read)
            try fm.removeItem(at: directory)
        }
    }

    /// The swap comes after the walk read the names of the folder. An item
    /// behind the link can have a name that is also inside, and its size and
    /// date must not become a row.
    func testAFolderThatBecomesALinkAfterItsNamesGivesNoRow() throws {
        let outside = fm.temporaryDirectory.appendingPathComponent("drive-search-out-\(UUID().uuidString)")
        try fm.createDirectory(at: outside, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: outside) }
        for name in ["y.txt", "z.txt"] {
            try Data(count: 4242).write(to: outside.appendingPathComponent(name))
        }
        let directory = root.appendingPathComponent("dir")
        store.searchReadHook = { [fm] url in
            guard url.lastPathComponent == "a" else { return }
            try? fm.removeItem(at: directory)
            try? fm.createSymbolicLink(at: directory, withDestinationURL: outside)
        }
        for limit in [1, 2, 3, 200] {
            try make("dir/0.txt", "dir/a/inside.txt", "dir/y.txt", "dir/z.txt", "other.txt")
            // The row from before the swap stays. With a small limit, the page
            // ends inside the folder that changed.
            XCTAssertEqual(
                try allPages(limit: limit) { try query(name: ".txt", limit: limit, after: $0) },
                ["/dir/0.txt", "/other.txt"], "limit \(limit)")
            try fm.removeItem(at: directory)
        }
        // The next page sees a link and counts nothing, so this page counts the
        // folder a, and the rest of its parent when it read a row there.
        for (limit, skipped) in [(1, 1), (2, 2), (200, 2)] {
            try make("dir/0.txt", "dir/a/inside.txt", "dir/y.txt", "dir/z.txt")
            let page = try store.search(query(name: ".txt", limit: limit))
            XCTAssertEqual(page.skipped, skipped, "limit \(limit)")
            XCTAssertEqual(page.nextAfter == nil, limit == 200)
            try fm.removeItem(at: directory)
        }
    }

    /// A folder above the root becomes a link between the path check of the
    /// root and the walk, so macOS follows it without an error. The link leads
    /// out of iCloud Drive, or to a folder that the scope does not hold.
    func testARootThatBecomesALinkIsRefused() throws {
        let outside = fm.temporaryDirectory.appendingPathComponent("drive-search-out-\(UUID().uuidString)")
        try fm.createDirectory(at: outside.appendingPathComponent("In"), withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: outside) }
        try Data("x".utf8).write(to: outside.appendingPathComponent("In/secret.txt"))
        try make("Private/In/secret.txt")
        for (target, want) in [
            (outside, DriveStoreError.outsideRoot), (root.appendingPathComponent("Private"), .symlinkRefused),
        ] {
            try make("Up/In/a.txt")
            let directory = root.appendingPathComponent("Up")
            store.searchRootHook = { [fm] in
                try? fm.removeItem(at: directory)
                try? fm.createSymbolicLink(at: directory, withDestinationURL: target)
            }
            XCTAssertThrowsError(try store.search(query("/Up/In", scopes: ["/Up/In"])), target.lastPathComponent) {
                XCTAssertEqual($0 as? DriveStoreError, want)
            }
            try fm.removeItem(at: directory)
        }
    }

    func testARootThatIsMissingAFileOrAPackageIsRefused() throws {
        try make("a.txt", "Doc.rtfd/TXT.rtf", "Doc.rtfd/sub/deep/b.txt", "Folder/sub/c.txt")
        for (path, want) in [
            ("/none", DriveStoreError.notFound), ("/a.txt", .notDirectory), ("/Doc.rtfd", .notDirectory),
            ("/Doc.rtfd/sub", .notDirectory), ("/Doc.rtfd/sub/deep", .notDirectory),
        ] {
            XCTAssertThrowsError(try store.search(query(path)), path) { XCTAssertEqual($0 as? DriveStoreError, want) }
        }
        XCTAssertEqual(try paths(query("/Folder/sub")), ["/Folder/sub/c.txt"])
        // A scope does not open a package either.
        XCTAssertEqual(try paths(query(scopes: ["/Doc.rtfd/sub"])), [])
    }

    func testAHiddenItemIsNotListedAndNotEntered() throws {
        try make(".hidden/a.txt", ".b.txt", "c.txt")
        XCTAssertEqual(try paths(query()), ["/c.txt"])
    }

    /// An old macOS keeps a stand-in file for an item that is only in iCloud.
    func testAStandInHasTheRealNameAndAFolderWithThatSuffixKeepsItsName() throws {
        try make("report.pdf.icloud", "both.txt", "both.txt.icloud", "Folder.icloud/a.txt")
        let page = try store.search(query())
        XCTAssertEqual(page.items.map(\.path), ["/Folder.icloud", "/Folder.icloud/a.txt", "/both.txt", "/report.pdf"])
        XCTAssertEqual(page.items.map(\.kind), [.folder, .file, .file, .file])
        XCTAssertEqual(page.items.last?.downloadState, .notDownloaded)
        XCTAssertEqual(page.items[2].downloadState, .notUbiquitous)
        XCTAssertEqual(try paths(query(name: ".icloud")), ["/Folder.icloud"])
    }

    func testAFolderThatMacOSRefusesIsCounted() throws {
        try make("a/locked/x.txt", "a/z.txt")
        XCTAssertEqual(chmod(root.appendingPathComponent("a/locked").path, 0), 0)
        let page = try store.search(query())
        XCTAssertEqual(page.items.map(\.path), ["/a", "/a/locked", "/a/z.txt"])
        XCTAssertEqual(page.skipped, 1)
        XCTAssertNil(page.nextAfter)
        XCTAssertThrowsError(try store.search(query("/a/locked")), "a refused root is an error, not an empty page")
    }

    /// A page can end right after a folder that macOS refuses, or after an item
    /// that no tool can name. The next page looks at the same place again, and
    /// only one of the two pages counts it.
    func testASkippedItemCountsOnOnePage() throws {
        try make("a/locked/x.txt", "b/locked/x.txt", "b1", "b2", "c/locked/x.txt")
        for folder in ["a", "b", "c"] {
            XCTAssertEqual(chmod(root.appendingPathComponent("\(folder)/locked").path, 0), 0)
        }
        for limit in 1...9 {
            var skipped = 0
            var cursor: String?
            repeat {
                let page = try store.search(query(limit: limit, after: cursor))
                skipped += page.skipped
                cursor = page.nextAfter
            } while cursor != nil
            XCTAssertEqual(skipped, 3, "limit \(limit)")
        }
    }

    /// The access to a folder ends after the walk read its names. Each item
    /// left is counted. An item that is only gone is not.
    func testAnItemThatMacOSRefusesIsCountedAndAGoneItemIsNot() throws {
        try make("locked/1/", "locked/2.txt", "locked/3.txt", "z.txt")
        let locked = root.appendingPathComponent("locked")
        store.searchReadHook = { url in
            if url.lastPathComponent == "1" { _ = chmod(locked.path, 0o444) }
        }
        let page = try store.search(query(name: ".txt"))
        XCTAssertEqual(page.items.map(\.path), ["/z.txt"])
        XCTAssertEqual(page.skipped, 3)

        XCTAssertEqual(chmod(locked.path, 0o755), 0)
        store.searchReadHook = { [fm] url in
            if url.lastPathComponent == "1" { try? fm.removeItem(at: locked.appendingPathComponent("2.txt")) }
        }
        let next = try store.search(query(name: ".txt"))
        XCTAssertEqual(next.items.map(\.path), ["/locked/3.txt", "/z.txt"])
        XCTAssertEqual(next.skipped, 0)
    }

    /// The other Drive tools refuse a path above 64 components, so the walk
    /// counts such an item and does not return it.
    func testAnItemBelowTheDepthLimitIsCounted() throws {
        try make(Array(repeating: "d", count: 66).joined(separator: "/") + "/")
        let page = try store.search(query())
        XCTAssertEqual(page.items.count, 64)
        XCTAssertEqual(page.skipped, 1)
    }

    // MARK: - Bounds

    /// The item bound cuts the walk. Each page says so, a page can be empty,
    /// and the pages together still hold every match.
    func testTheItemBoundCutsTheWalkAndThePagesStayComplete() throws {
        for folder in 0..<6 { for file in 0..<5 { try make("d\(folder)/f\(file)") } }
        try make("d5/match.txt")
        store.searchBounds.items = 14
        let first = try store.search(query(name: "match"))
        XCTAssertEqual(first.items, [])
        XCTAssertNotNil(first.nextAfter)
        XCTAssertEqual(try allPages(limit: 200) { try query(name: "match", after: $0) }, ["/d5/match.txt"])
        let all = try allPages(limit: 200) { try query(after: $0) }
        XCTAssertEqual(all.count, 37)
        XCTAssertEqual(Set(all).count, 37)
    }

    func testAFolderAboveTheItemBoundIsAnErrorNotAnEndlessPage() throws {
        for index in 0..<9 { try make("big/\(index)") }
        store.searchBounds.items = 5
        XCTAssertThrowsError(try store.search(query("/big"))) {
            XCTAssertEqual($0 as? DriveStoreError, .searchTooLarge)
        }
        // From the root, the walk first reports the folder, then cannot pass it.
        let page = try store.search(query())
        XCTAssertEqual(page.items.map(\.path), ["/big"])
        XCTAssertThrowsError(try store.search(query(after: page.nextAfter))) {
            XCTAssertEqual($0 as? DriveStoreError, .searchTooLarge)
        }
    }

    /// Each folder holds fewer names than the bound, and the folders of one
    /// path hold more together. The walk reads the folders above the cursor
    /// again on each page, and these names do not count.
    func testNestedFoldersBelowTheBoundAreReadToTheEnd() throws {
        for index in 0..<4 { try make("a/f\(index)", "a/n/g\(index)", "a/n/o/h\(index)") }
        try make("a/z.txt", "z.txt")
        let whole = try paths(query())
        XCTAssertEqual(whole.count, 17)
        store.searchBounds.items = 6
        XCTAssertNotNil(try store.search(query()).nextAfter, "the folders together are above the bound")
        for limit in [1, 2, 3, 200] {
            XCTAssertEqual(try allPages(limit: limit) { try query(limit: limit, after: $0) }, whole, "limit \(limit)")
        }
        XCTAssertEqual(
            try allPages(limit: 200) { try query(name: ".txt", after: $0) }, ["/a/z.txt", "/z.txt"])
    }

    /// The names above the cursor do not count together, but one folder above
    /// the bound is still an error, and the time covers the work.
    func testAFolderThatTheCursorPassesKeepsItsOwnBoundAndTheTimeBound() throws {
        for index in 10..<40 { try make("big/\(index)") }
        let inside = DriveSearchCursor.encode(["big", "39"])
        XCTAssertEqual(try store.search(query("/big", after: inside)).items, [])
        store.searchBounds.items = 29
        XCTAssertThrowsError(try store.search(query("/big", after: inside))) {
            XCTAssertEqual($0 as? DriveStoreError, .searchTooLarge)
        }
        store.searchBounds.items = 30
        XCTAssertNoThrow(try store.search(query("/big", after: inside)))
        var now: TimeInterval = 0
        store.searchBounds.now = { now += 1; return now }
        store.searchBounds.seconds = 20
        XCTAssertThrowsError(try store.search(query("/big", after: inside))) {
            XCTAssertEqual(($0 as? HelperError)?.code, .timeout)
        }
    }

    func testTheTimeBoundCutsTheWalkAndThePagesStayComplete() throws {
        for folder in 0..<4 { for file in 0..<4 { try make("d\(folder)/f\(file)") } }
        let whole = try paths(query())
        // The clock moves one second at each look.
        var now: TimeInterval = 0
        store.searchBounds.now = { now += 1; return now }
        store.searchBounds.seconds = 25
        XCTAssertNotNil(try store.search(query()).nextAfter)
        XCTAssertEqual(try allPages(limit: 200) { try query(after: $0) }, whole)
        store.searchBounds.seconds = 2
        XCTAssertThrowsError(try store.search(query())) {
            XCTAssertEqual(($0 as? HelperError)?.code, .timeout)
        }
    }

    /// A cancel stops the walk at the next item, in both loops.
    func testACancelStopsTheWalk() throws {
        for index in 0..<50 { try make("d/\(index)") }
        for stopAt in [10, 70] {
            let cancellation = WorkCancellation()
            var looks = 0
            store.searchBounds.now = {
                looks += 1
                if looks == stopAt { cancellation.cancel() }
                return 0
            }
            XCTAssertThrowsError(try cancellation.run { try store.search(query("/d")) }) {
                XCTAssertEqual(($0 as? HelperError)?.reason, ErrorReason.workTimeout)
            }
            XCTAssertLessThanOrEqual(looks, stopAt + 1)
        }
    }

    func testTheProductionBounds() {
        let bounds = FileDriveStore.SearchBounds()
        XCTAssertEqual(bounds.items, 200_000)
        XCTAssertEqual(bounds.seconds, 8)
        XCTAssertLessThan(bounds.seconds, Limits.eventKitBudgetSeconds, "the partial page has to leave before the work budget ends")
    }
}

/// The wire of `search_items`: arguments, cursor, and reply.
final class DriveSearchRouterTests: XCTestCase {
    private func call(_ store: FakeDriveStore, _ args: [(String, JSONValue)]) throws -> JSONValue {
        let context = DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
        return try DriveDomain(store: store, context: context).handle(
            Request(token: testToken, domain: DriveDomain.domainName, op: .searchItems, args: object(args)),
            abandoned: { false })
    }

    func testTheOperationIsARead() {
        let context = DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
        let domain = DriveDomain(store: FakeDriveStore(), context: context)
        XCTAssertFalse(RequestOp.searchItems.isMutation)
        XCTAssertFalse(domain.isMutation(.searchItems))
        XCTAssertFalse(domain.isLongRunning(.searchItems))
    }

    func testTheQueryReachesTheStore() throws {
        let store = FakeDriveStore()
        _ = try call(store, [
            ("root", .string("Docs//")), ("name_contains", .string("E\u{301}t")), ("kind", .string("file")),
            ("modified_from", .string("2027-01-02T03:04:05.000000006Z")),
            ("modified_to", .string("2027-01-02T03:04:05.000000007Z")),
            ("limit", .number(7)), ("after", .string(Data("/Docs/a/b".utf8).base64EncodedString())),
            ("scopes", .array([.string("/Docs"), .string("/Other")])),
        ])
        XCTAssertEqual(store.searches, [DriveSearchQuery(
            root: try DrivePath.parse("/Docs"), nameContains: "E\u{301}t", kind: .file,
            modifiedFrom: DriveModified(seconds: 1_798_859_045, nanoseconds: 6),
            modifiedTo: DriveModified(seconds: 1_798_859_045, nanoseconds: 7),
            scopes: [try DrivePath.parse("/Docs"), try DrivePath.parse("/Other")], limit: 7, after: ["Docs", "a", "b"]
        )])
        _ = try call(store, [("root", .string("/"))])
        XCTAssertEqual(store.searches.last, DriveSearchQuery(
            root: .root, nameContains: nil, kind: nil, modifiedFrom: nil, modifiedTo: nil, scopes: nil, limit: 100, after: nil))
    }

    func testTheReplyHasTheRowsAndTheCursor() throws {
        let store = FakeDriveStore()
        let row = DriveItem(path: "/a.txt", name: "a.txt", kind: .file, size: 1, modified: nil, downloadState: .current)
        store.searchPage = DriveSearchPage(items: [row], nextAfter: DriveSearchCursor.encode(["a.txt"]), skipped: 2)
        let result = try call(store, [("root", .string("/"))])
        XCTAssertEqual(field(result, "root"), .string("/"))
        XCTAssertEqual(field(result, "items"), .array([row.json]))
        XCTAssertEqual(field(result, "truncated"), .bool(true))
        XCTAssertEqual(field(result, "next_after"), .string("L2EudHh0"))
        XCTAssertEqual(field(result, "skipped"), .number(2))
        store.searchPage = DriveSearchPage(items: [], nextAfter: nil, skipped: 0)
        let last = try call(store, [("root", .string("/"))])
        XCTAssertEqual(field(last, "truncated"), .bool(false))
        XCTAssertNil(field(last, "next_after"))
    }

    func testABadArgumentNeverReachesTheStore() {
        func cursor(_ text: String) -> JSONValue { .string(Data(text.utf8).base64EncodedString()) }
        let root: (String, JSONValue) = ("root", .string("/Docs"))
        let cases: [(String, [(String, JSONValue)])] = [
            ("no root", []),
            ("parent segment", [("root", .string("/a/../b"))]),
            ("unknown field", [root, ("path", .string("/"))]),
            ("empty name", [root, ("name_contains", .string(""))]),
            ("long name", [root, ("name_contains", .string(String(repeating: "a", count: 256)))]),
            ("kind", [root, ("kind", .string("symlink"))]),
            ("date form", [root, ("modified_from", .string("2027-01-02"))]),
            ("reversed range", [
                root, ("modified_from", .string("2027-01-02T00:00:00.000000001Z")),
                ("modified_to", .string("2027-01-02T00:00:00.000000000Z")),
            ]),
            ("limit 0", [root, ("limit", .number(0))]),
            ("limit 201", [root, ("limit", .number(201))]),
            ("cursor not base64", [root, ("after", .string("%%%"))]),
            ("cursor empty", [root, ("after", .string(""))]),
            ("cursor relative", [root, ("after", cursor("Docs/a"))]),
            ("cursor outside", [root, ("after", cursor("/Docs2/a"))]),
            ("cursor is the root", [root, ("after", cursor("/Docs"))]),
            ("cursor parent segment", [root, ("after", cursor("/Docs/../a"))]),
            ("cursor too long", [root, ("after", cursor("/Docs/" + String(repeating: "a", count: 1600)))]),
            ("scopes not a list", [root, ("scopes", .string("/Docs"))]),
            ("scopes empty", [root, ("scopes", .array([]))]),
            ("scope not text", [root, ("scopes", .array([.number(1)]))]),
            ("too many scopes", [root, ("scopes", .array((0..<65).map { .string("/\($0)") }))]),
        ]
        for (name, args) in cases {
            let store = FakeDriveStore()
            XCTAssertThrowsError(try call(store, args), name) {
                XCTAssertEqual(($0 as? HelperError)?.code, .validation, name)
            }
            XCTAssertEqual(store.searches, [], name)
        }
    }

    func testAFolderAboveTheBoundNamesItsReason() {
        let error = DriveRouter.helperError(.searchTooLarge)
        XCTAssertEqual(error.code, .payloadTooLarge)
        XCTAssertEqual(error.reason, ErrorReason.tooManyResults)
    }
}
