import Foundation
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore

/// Exercises the FileManager store against a temporary folder, so the real
/// file checks run without iCloud Drive.
final class FileDriveStoreTests: XCTestCase {
    private var root: URL!
    private var store: FileDriveStore!

    override func setUpWithError() throws {
        root = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("drive-store-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        store = FileDriveStore(root: root)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: root)
    }

    func testRootIsAvailable() {
        XCTAssertTrue(store.isRootAvailable())
        XCTAssertFalse(FileDriveStore(root: root.appendingPathComponent("absent")).isRootAvailable())
    }

    func testCreateFolderListAndReadBack() throws {
        let folderPath = try DrivePath.parse("/Reports")
        let created = try store.createFolder(at: folderPath)
        XCTAssertEqual(created.kind, .folder)
        XCTAssertEqual(created.path, "/Reports")

        let filePath = try DrivePath.parse("/Reports/q3.txt")
        let written = try store.writeFile(at: filePath, content: "quarter three", ifModified: nil)
        XCTAssertEqual(written.kind, .file)
        XCTAssertEqual(written.size, 13)

        let rows = try store.items(at: folderPath, limit: 10, after: nil)
        XCTAssertEqual(rows.map(\.name), ["q3.txt"])

        let text = try store.text(at: filePath, maxBytes: 1024)
        XCTAssertEqual(text.content, "quarter three")
        XCTAssertEqual(text.bytes, 13)
        XCTAssertFalse(text.truncated)
        XCTAssertEqual(text.downloadState, .notUbiquitous)
    }

    func testTextReportsTruncation() throws {
        let path = try DrivePath.parse("long.txt")
        _ = try store.writeFile(at: path, content: String(repeating: "a", count: 100), ifModified: nil)
        let text = try store.text(at: path, maxBytes: 10)
        XCTAssertEqual(text.bytes, 10)
        XCTAssertEqual(text.size, 100)
        XCTAssertTrue(text.truncated)
    }

    func testTextReportsAnExactReadAsComplete() throws {
        let path = try DrivePath.parse("exact.txt")
        _ = try store.writeFile(at: path, content: String(repeating: "a", count: 10), ifModified: nil)
        let text = try store.text(at: path, maxBytes: 10)
        XCTAssertEqual(text.bytes, 10)
        XCTAssertEqual(text.size, 10)
        XCTAssertFalse(text.truncated)
    }

    func testTextCutsAnIncompleteCharacterAndReportsTruncation() throws {
        let path = try DrivePath.parse("accents.txt")
        // Three two-byte characters.
        _ = try store.writeFile(at: path, content: "\u{e9}\u{e9}\u{e9}", ifModified: nil)
        // Five bytes cut the second character: the helper returns four bytes
        // of text and reports the rest.
        let text = try store.text(at: path, maxBytes: 5)
        XCTAssertEqual(text.content, "\u{e9}\u{e9}")
        XCTAssertEqual(text.bytes, 4)
        XCTAssertTrue(text.truncated)
    }

    func testBinaryFileIsRefused() throws {
        let url = root.appendingPathComponent("blob.bin")
        try Data([0x00, 0x01, 0x02, 0xFF]).write(to: url)
        XCTAssertThrowsError(try store.text(at: DrivePath.parse("/blob.bin"), maxBytes: 1024)) { error in
            XCTAssertEqual(error as? DriveStoreError, .notText)
        }
    }

    func testWriteRefusesAnExistingFileWithoutAToken() throws {
        let path = try DrivePath.parse("note.txt")
        let first = try store.writeFile(at: path, content: "one", ifModified: nil)
        XCTAssertThrowsError(try store.writeFile(at: path, content: "two", ifModified: nil)) { error in
            XCTAssertEqual(error as? DriveStoreError, .alreadyExists)
        }
        guard let token = first.modified?.text else {
            return XCTFail("the file has no modification date")
        }
        let replaced = try store.writeFile(at: path, content: "two", ifModified: token)
        XCTAssertEqual(try store.text(at: path, maxBytes: 32).content, "two")
        XCTAssertNotNil(replaced.modified)
    }

    func testStaleTokenIsAConflictWithTheCurrentValue() throws {
        let path = try DrivePath.parse("note.txt")
        _ = try store.writeFile(at: path, content: "one", ifModified: nil)
        XCTAssertThrowsError(try store.writeFile(at: path, content: "two", ifModified: "2020-01-01T00:00:00.000Z")) { error in
            guard case .stale(let current)? = error as? DriveStoreError else {
                return XCTFail("expected a stale conflict, got \(error)")
            }
            XCTAssertNotEqual(current, "2020-01-01T00:00:00.000Z")
        }
    }

    /// The `modified` value of one item, as the caller reads it in a reply.
    private func modifiedValue(_ item: DriveItem) -> String? {
        field(item.json, "modified")?.stringValue
    }

    /// Sets the modification time of one file with an explicit attribute.
    private func setModified(_ date: Date, of url: URL) throws {
        try FileManager.default.setAttributes([.modificationDate: date], ofItemAtPath: url.path)
    }

    /// A change in the same millisecond as the read still changes the
    /// `modified` value, so the write is a conflict (#374).
    func testChangeInsideOneMillisecondIsStale() throws {
        let path = try DrivePath.parse("note.txt")
        let target = root.appendingPathComponent("note.txt")
        _ = try store.writeFile(at: path, content: "one", ifModified: nil)
        // Both times fall inside millisecond .100 of the same second.
        try setModified(Date(timeIntervalSince1970: 1_900_000_000.100_100), of: target)
        guard let token = modifiedValue(try store.item(at: path)) else {
            return XCTFail("the file has no modified value")
        }
        try Data("other writer".utf8).write(to: target)
        try setModified(Date(timeIntervalSince1970: 1_900_000_000.100_400), of: target)
        XCTAssertThrowsError(try store.writeFile(at: path, content: "mine", ifModified: token)) { error in
            guard case .stale(let current)? = error as? DriveStoreError else {
                return XCTFail("expected a stale conflict, got \(error)")
            }
            XCTAssertNotEqual(current, token)
        }
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "other writer")
    }

    /// A millisecond value from an earlier release cannot prove that the file
    /// is unchanged. The write is a conflict that carries the current value.
    func testMillisecondValueFromAnEarlierReleaseIsStale() throws {
        let path = try DrivePath.parse("note.txt")
        let target = root.appendingPathComponent("note.txt")
        _ = try store.writeFile(at: path, content: "one", ifModified: nil)
        try setModified(Date(timeIntervalSince1970: 1_900_000_000.100_100), of: target)
        let current = modifiedValue(try store.item(at: path))
        XCTAssertThrowsError(
            try store.writeFile(at: path, content: "mine", ifModified: "2030-03-17T17:46:40.100Z")
        ) { error in
            guard case .stale(let reported)? = error as? DriveStoreError else {
                return XCTFail("expected a stale conflict, got \(error)")
            }
            XCTAssertEqual(reported, current)
        }
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "one")
    }

    func testTokenNeedsAnExistingFile() throws {
        XCTAssertThrowsError(
            try store.writeFile(at: DrivePath.parse("/absent.txt"), content: "x", ifModified: "2020-01-01T00:00:00.000Z")
        ) { error in
            XCTAssertEqual(error as? DriveStoreError, .notFound)
        }
    }

    func testMoveRenamesInsideTheRoot() throws {
        let source = try DrivePath.parse("a.txt")
        _ = try store.writeFile(at: source, content: "x", ifModified: nil)
        _ = try store.createFolder(at: try DrivePath.parse("folder"))
        let moved = try store.move(from: source, to: try DrivePath.parse("folder/b.txt"))
        XCTAssertEqual(moved.path, "/folder/b.txt")
        XCTAssertThrowsError(try store.item(at: source))
    }

    func testMoveRefusesAnExistingTarget() throws {
        _ = try store.writeFile(at: try DrivePath.parse("a.txt"), content: "x", ifModified: nil)
        _ = try store.writeFile(at: try DrivePath.parse("b.txt"), content: "y", ifModified: nil)
        XCTAssertThrowsError(
            try store.move(from: try DrivePath.parse("a.txt"), to: try DrivePath.parse("b.txt"))
        ) { error in
            XCTAssertEqual(error as? DriveStoreError, .alreadyExists)
        }
    }

    func testDeleteMovesTheItemOutOfTheRoot() throws {
        let path = try DrivePath.parse("junk.txt")
        _ = try store.writeFile(at: path, content: "x", ifModified: nil)
        try store.remove(at: path, recursive: false)
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("junk.txt").path))
    }

    func testDeleteRefusesANonEmptyFolderWithoutRecursive() throws {
        _ = try store.createFolder(at: try DrivePath.parse("Reports"))
        _ = try store.writeFile(at: try DrivePath.parse("Reports/q3.txt"), content: "x", ifModified: nil)
        XCTAssertThrowsError(try store.remove(at: DrivePath.parse("Reports"), recursive: false)) { error in
            XCTAssertEqual(error as? DriveStoreError, .directoryNotEmpty)
        }
        XCTAssertEqual(try store.item(at: DrivePath.parse("Reports")).kind, .folder)
        try store.remove(at: DrivePath.parse("Reports"), recursive: true)
        XCTAssertThrowsError(try store.item(at: DrivePath.parse("Reports")))
    }

    func testDeleteRemovesAnEmptyFolderWithoutRecursive() throws {
        _ = try store.createFolder(at: try DrivePath.parse("Empty"))
        try store.remove(at: DrivePath.parse("Empty"), recursive: false)
        XCTAssertThrowsError(try store.item(at: DrivePath.parse("Empty")))
    }

    func testSymlinkIsReportedAndNeverFollowed() throws {
        let outside = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("outside-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: outside, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: outside) }
        let target = outside.appendingPathComponent("secret.txt")
        try "secret".write(to: target, atomically: true, encoding: .utf8)

        try FileManager.default.createSymbolicLink(
            at: root.appendingPathComponent("link"),
            withDestinationURL: outside
        )
        let item = try store.item(at: DrivePath.parse("/link"))
        XCTAssertEqual(item.kind, .symlink)
        XCTAssertThrowsError(try store.text(at: DrivePath.parse("/link/secret.txt"), maxBytes: 64)) { error in
            XCTAssertEqual(error as? DriveStoreError, .symlinkRefused)
        }
        XCTAssertThrowsError(try store.items(at: DrivePath.parse("/link"), limit: 10, after: nil)) { error in
            XCTAssertEqual(error as? DriveStoreError, .symlinkRefused)
        }
    }

    func testRootEscapingSymlinkIsRefused() throws {
        // A root that is itself a link: the resolved parent must stay inside
        // the resolved root.
        let linkRoot = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("drive-link-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createSymbolicLink(at: linkRoot, withDestinationURL: root)
        defer { try? FileManager.default.removeItem(at: linkRoot) }
        let linked = FileDriveStore(root: linkRoot)
        XCTAssertTrue(linked.isRootAvailable())
        _ = try linked.writeFile(at: DrivePath.parse("in.txt"), content: "x", ifModified: nil)
        XCTAssertEqual(try linked.text(at: DrivePath.parse("in.txt"), maxBytes: 8).content, "x")
    }

    func testFolderBoundsAreChecked() throws {
        XCTAssertThrowsError(try store.createFolder(at: try DrivePath.parse("/")))
        XCTAssertThrowsError(try store.createFolder(at: try DrivePath.parse("/missing/child")))
        _ = try store.createFolder(at: try DrivePath.parse("/once"))
        XCTAssertThrowsError(try store.createFolder(at: try DrivePath.parse("/once"))) { error in
            XCTAssertEqual(error as? DriveStoreError, .alreadyExists)
        }
    }

    func testDownloadAndEvictRefuseALocalItem() throws {
        _ = try store.writeFile(at: try DrivePath.parse("a.txt"), content: "x", ifModified: nil)
        XCTAssertThrowsError(try store.download(at: DrivePath.parse("a.txt"))) { error in
            XCTAssertEqual(error as? DriveStoreError, .notUbiquitous)
        }
        XCTAssertThrowsError(try store.evict(at: DrivePath.parse("a.txt"))) { error in
            XCTAssertEqual(error as? DriveStoreError, .notUbiquitous)
        }
    }

    func testListingUsesTheNameOrderAndTheCursor() throws {
        for name in ["b.txt", "a.txt", "c.txt"] {
            _ = try store.writeFile(at: try DrivePath.parse(name), content: "x", ifModified: nil)
        }
        let first = try store.items(at: DrivePath.root, limit: 2, after: nil)
        XCTAssertEqual(first.map(\.name), ["a.txt", "b.txt"])
        let second = try store.items(at: DrivePath.root, limit: 2, after: "b.txt")
        XCTAssertEqual(second.map(\.name), ["c.txt"])
    }

    func testListingSkipsHiddenEntries() throws {
        for name in ["visible.txt", ".hidden.txt", ".DS_Store"] {
            _ = try store.writeFile(at: try DrivePath.parse(name), content: "x", ifModified: nil)
        }
        let rows = try store.items(at: DrivePath.root, limit: 10, after: nil)
        XCTAssertEqual(rows.map(\.name), ["visible.txt"])
    }

    func testListingReportsAnICloudPlaceholderAsNotDownloaded() throws {
        let url = root.appendingPathComponent("q3.pdf.icloud")
        try Data("placeholder".utf8).write(to: url)
        let rows = try store.items(at: DrivePath.root, limit: 10, after: nil)
        XCTAssertEqual(rows.map(\.name), ["q3.pdf"])
        XCTAssertEqual(rows.first?.kind, .file)
        XCTAssertNil(rows.first?.size)
        XCTAssertEqual(rows.first?.downloadState, .notDownloaded)
    }

    func testListingReportsAPackageAsAFile() throws {
        try FileManager.default.createDirectory(
            at: root.appendingPathComponent("Deck.app"),
            withIntermediateDirectories: false
        )
        try FileManager.default.createDirectory(
            at: root.appendingPathComponent("Reports"),
            withIntermediateDirectories: false
        )
        let rows = try store.items(at: DrivePath.root, limit: 10, after: nil)
        XCTAssertEqual(rows.map(\.name), ["Deck.app", "Reports"])
        XCTAssertEqual(rows.first?.kind, .file)
        XCTAssertEqual(rows.last?.kind, .folder)
    }

    func testListingKeepsTheSmallestNamesOfALargeFolder() throws {
        // The store keeps at most `limit` rows in memory, so a folder is never
        // materialized as a whole.
        for index in (0..<300).reversed() {
            let name = String(format: "f%03d.txt", index)
            _ = try store.writeFile(at: try DrivePath.parse(name), content: "x", ifModified: nil)
        }
        let rows = try store.items(at: DrivePath.root, limit: 3, after: nil)
        XCTAssertEqual(rows.map(\.name), ["f000.txt", "f001.txt", "f002.txt"])
        let next = try store.items(at: DrivePath.root, limit: 2, after: "f001.txt")
        XCTAssertEqual(next.map(\.name), ["f002.txt", "f003.txt"])
    }

    func testListingRefusesATargetThatIsNotAFolder() throws {
        _ = try store.writeFile(at: try DrivePath.parse("a.txt"), content: "x", ifModified: nil)
        XCTAssertThrowsError(try store.items(at: try DrivePath.parse("a.txt"), limit: 10, after: nil)) { error in
            XCTAssertEqual(error as? DriveStoreError, .notDirectory)
        }
        XCTAssertThrowsError(try store.items(at: try DrivePath.parse("absent"), limit: 10, after: nil)) { error in
            XCTAssertEqual(error as? DriveStoreError, .notFound)
        }
    }

    /// A create checks the target inside the coordinated write, so a file that
    /// appeared since the caller looked is refused instead of replaced.
    func testCreateRaceReportsAlreadyExists() throws {
        let path = try DrivePath.parse("note.txt")
        let target = root.appendingPathComponent("note.txt")
        store.writeCheckHook = {
            // The concurrent writer wins the race after the caller looked.
            try Data("other writer".utf8).write(to: target)
        }
        XCTAssertThrowsError(try store.writeFile(at: path, content: "mine", ifModified: nil)) { error in
            XCTAssertEqual(error as? DriveStoreError, .alreadyExists)
        }
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "other writer")
    }

    /// A replace compares the modification token inside the coordinated write,
    /// so a change that lands after the caller read the item is a conflict and
    /// never a silent lost update.
    func testUpdateRaceReportsStale() throws {
        let path = try DrivePath.parse("note.txt")
        let target = root.appendingPathComponent("note.txt")
        let first = try store.writeFile(at: path, content: "one", ifModified: nil)
        guard let token = first.modified?.text else {
            return XCTFail("the file has no modification date")
        }
        let later = Date(timeIntervalSince1970: 1_900_000_000)
        var hookRan = false
        store.writeCheckHook = {
            hookRan = true
            try Data("other writer".utf8).write(to: target)
            try FileManager.default.setAttributes([.modificationDate: later], ofItemAtPath: target.path)
        }
        XCTAssertThrowsError(try store.writeFile(at: path, content: "mine", ifModified: token)) { error in
            guard case .stale(let current)? = error as? DriveStoreError else {
                return XCTFail("expected a stale conflict, got \(error)")
            }
            XCTAssertEqual(current, "2030-03-17T17:46:40.000000000Z")
        }
        XCTAssertTrue(hookRan, "the hook did not run")
        XCTAssertEqual(try String(contentsOf: target, encoding: .utf8), "other writer")
    }

    func testTheRootCheckNeedsAWholeComponentPrefix() {
        XCTAssertTrue(FileDriveStore.insideRoot("/root", root: "/root"))
        XCTAssertTrue(FileDriveStore.insideRoot("/root/a/b.txt", root: "/root"))
        XCTAssertFalse(FileDriveStore.insideRoot("/rooted/a.txt", root: "/root"))
        XCTAssertFalse(FileDriveStore.insideRoot("/other/a.txt", root: "/root"))
        XCTAssertFalse(FileDriveStore.insideRoot("/", root: "/root"))
    }
}
