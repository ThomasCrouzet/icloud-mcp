import Foundation
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore

final class DrivePathTests: XCTestCase {
    func testRootForms() throws {
        for text in ["", "/", "///"] {
            let path = try DrivePath.parse(text)
            XCTAssertTrue(path.isRoot, text)
            XCTAssertEqual(path.absolute, "/", text)
            XCTAssertEqual(path.relative, "", text)
        }
    }

    func testAbsoluteAndRelativeAreTheSamePath() throws {
        let absolute = try DrivePath.parse("/Reports/q3.txt")
        let relative = try DrivePath.parse("Reports/q3.txt")
        XCTAssertEqual(absolute, relative)
        XCTAssertEqual(absolute.absolute, "/Reports/q3.txt")
        XCTAssertEqual(absolute.name, "q3.txt")
    }

    func testEmptySegmentsCollapse() throws {
        XCTAssertEqual(try DrivePath.parse("a//b///c").absolute, "/a/b/c")
        XCTAssertEqual(try DrivePath.parse("/a//b/").absolute, "/a/b")
    }

    func testDotAndDotDotAreRefused() {
        for text in ["..", "../x", "/a/../b", "/a/./b", ".", "./a"] {
            XCTAssertThrowsError(try DrivePath.parse(text), text)
        }
    }

    func testControlCharactersAreRefused() {
        for text in ["a\u{0000}b", "a\nb", "a\rb", "a\tb"] {
            XCTAssertThrowsError(try DrivePath.parse(text), text.debugDescription)
        }
    }

    func testNameIsUnicodeNFC() throws {
        let decomposed = "cafe\u{0301}.txt"
        let composed = "caf\u{00E9}.txt"
        let path = try DrivePath.parse(decomposed)
        XCTAssertEqual(path.name, composed)
        XCTAssertEqual(path.relative, composed)
        XCTAssertEqual(path, try DrivePath.parse(composed))
    }

    func testComponentAndLengthBounds() {
        XCTAssertThrowsError(try DrivePath.parse(String(repeating: "a", count: 256)))
        XCTAssertNoThrow(try DrivePath.parse(String(repeating: "a", count: 255)))
        XCTAssertThrowsError(
            try DrivePath.parse(Array(repeating: "dir", count: 65).joined(separator: "/")),
            "more than 64 components"
        )
        let long = (0..<40).map { _ in String(repeating: "b", count: 30) }.joined(separator: "/")
        XCTAssertThrowsError(try DrivePath.parse(long), "more than 1024 bytes")
    }

    func testIsInside() throws {
        let root = try DrivePath.parse("/")
        let reports = try DrivePath.parse("/Reports")
        let quarter = try DrivePath.parse("/Reports/q3.txt")
        let other = try DrivePath.parse("/Reports2/q3.txt")
        XCTAssertTrue(reports.isInside(root))
        XCTAssertTrue(quarter.isInside(reports))
        XCTAssertTrue(reports.isInside(reports))
        XCTAssertFalse(reports.isInside(quarter))
        XCTAssertFalse(other.isInside(reports))
    }
}
