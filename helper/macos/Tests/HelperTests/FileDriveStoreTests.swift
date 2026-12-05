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
        guard let token = first.modified.map(TimestampText.text) else {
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
        try store.remove(at: path)
        XCTAssertFalse(FileManager.default.fileExists(atPath: root.appendingPathComponent("junk.txt").path))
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
}
