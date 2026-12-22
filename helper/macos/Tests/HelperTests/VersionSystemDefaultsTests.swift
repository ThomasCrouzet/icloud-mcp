import Darwin
import Foundation
import ObjectiveC
import XCTest
@testable import DriveDomain

// N2, N4, N5. The production defaults of `VersionSystem` that a plain local
// file cannot tell from a wrong default:
//
// - `hasLocalContents` is false only for an iCloud version that is not on this
//   Mac, and `isConflict` is true only for a conflict version. A local test
//   file has neither. A default of `{ _ in true }` or `{ _ in false }` would
//   pass every test that uses a real local version.
// - The ubiquity keys of a local file have no value, and the system refuses a
//   temporary value for them. The effect of `removeAllCachedResourceValues`
//   is therefore not visible in the result. The call itself is visible.
//
// The tests use two Objective-C runtime techniques, and only inside this test
// target. The product code uses neither.
//
// - `object_setClass` gives one real `NSFileVersion` the class of a subclass
//   that overrides one property. The subclasses add no stored property, so
//   the class swap keeps the layout of the object. An `NSFileVersion` cannot
//   be made with an initializer, so a swap is the only way to get a version
//   that answers `isConflict` or `hasLocalContents` in a way that a local
//   file never does.
// - `method_setImplementation` counts the calls of `-[NSURL
//   removeAllCachedResourceValues]` for the length of one test.
//
// These tests prove that each default reads the system property, or clears the
// cache. They do not show what a real conflict version or a real remote state
// looks like. The live check on a real iCloud Drive file covers that.

private final class ConflictVersion: NSFileVersion {
    override var isConflict: Bool { true }
}

private final class RemoteVersion: NSFileVersion {
    override var hasLocalContents: Bool { false }
}

private final class CallCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var value = 0
    func increment() { lock.lock(); value += 1; lock.unlock() }
    var count: Int { lock.lock(); defer { lock.unlock() }; return value }
}

final class VersionSystemDefaultsTests: XCTestCase {
    private var root: URL!

    override func setUpWithError() throws {
        root = URL(fileURLWithPath: NSTemporaryDirectory(), isDirectory: true)
            .appendingPathComponent("version-defaults-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: root)
    }

    /// A real version of a real local file: local, and not a conflict.
    private func realVersion() throws -> NSFileVersion {
        let url = root.appendingPathComponent("v.txt")
        try "ONE".write(to: url, atomically: true, encoding: .utf8)
        do {
            _ = try NSFileVersion.addOfItem(at: url, withContentsOf: url, options: [])
        } catch {
            throw XCTSkip("this volume keeps no file versions: \(error)")
        }
        try "TWO".write(to: url, atomically: true, encoding: .utf8)
        return try XCTUnwrap(NSFileVersion.otherVersionsOfItem(at: url)?.first)
    }

    func testTheDefaultIsConflictReadsTheSystemProperty() throws {
        let version = try realVersion()
        XCTAssertFalse(VersionSystem().isConflict(version))
        object_setClass(version, ConflictVersion.self)
        XCTAssertTrue(version.isConflict, "the swapped class answers true")
        XCTAssertTrue(VersionSystem().isConflict(version), "the default isConflict does not read the system property")
    }

    func testTheDefaultHasLocalContentsReadsTheSystemProperty() throws {
        let version = try realVersion()
        XCTAssertTrue(VersionSystem().hasLocalContents(version))
        object_setClass(version, RemoteVersion.self)
        XCTAssertFalse(version.hasLocalContents, "the swapped class answers false")
        XCTAssertFalse(VersionSystem().hasLocalContents(version), "the default hasLocalContents does not read the system property")
    }

    /// Two default reads must clear the cached resource values of the URL
    /// twice, once per read. The original implementation stays in place and
    /// runs after the count, and `defer` puts it back.
    func testTheDefaultUploadStateClearsTheUrlCacheOnEveryRead() throws {
        let url = root.appendingPathComponent("u.txt")
        try "x".write(to: url, atomically: true, encoding: .utf8)
        let selector = NSSelectorFromString("removeAllCachedResourceValues")
        let method = try XCTUnwrap(class_getInstanceMethod(NSURL.self, selector))
        let original = method_getImplementation(method)
        let counter = CallCounter()
        typealias Original = @convention(c) (AnyObject, Selector) -> Void
        let replacement: @convention(block) (AnyObject) -> Void = { object in
            counter.increment()
            unsafeBitCast(original, to: Original.self)(object, selector)
        }
        method_setImplementation(method, imp_implementationWithBlock(replacement))
        defer { method_setImplementation(method, original) }
        _ = try VersionSystem().uploadState(url)
        _ = try VersionSystem().uploadState(url)
        XCTAssertGreaterThanOrEqual(counter.count, 2, "the default upload state does not clear the URL cache on each read")
    }
}
