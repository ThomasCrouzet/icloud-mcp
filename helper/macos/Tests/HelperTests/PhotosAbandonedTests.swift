import Foundation
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import PhotosDomain

/// A flag that a test sets while a request runs.
private final class AbandonFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var abandoned = false

    var value: Bool {
        lock.lock()
        defer { lock.unlock() }
        return abandoned
    }

    func set() {
        lock.lock()
        abandoned = true
        lock.unlock()
    }
}

/// The Photos writes, as the helper receives them.
private let photoWrites: [(RequestOp, JSONObject)] = [
    (.updateAsset, object([("id", .string("ASSET/1")), ("favorite", .bool(true))])),
    (.createAlbum, object([("title", .string("Trips"))])),
    (.addToAlbum, object([("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1"))])),
    (.removeFromAlbum, object([("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1"))])),
    (.importAsset, object([
        ("data", .string("AAAA")), ("filename", .string("a.jpg")), ("content_type", .string("image/jpeg")),
    ])),
]

private func photoDomain() -> (PhotosDomain, FakePhotoLibrary) {
    let library = FakePhotoLibrary()
    library.assets["ASSET/1"] = PhotoAsset(
        id: "ASSET/1",
        createdAt: Date(timeIntervalSince1970: 1_800_000_000),
        modifiedAt: Date(timeIntervalSince1970: 1_800_000_100),
        mediaType: .image,
        favorite: false,
        hidden: false,
        width: 4,
        height: 3,
        durationSeconds: nil,
        latitude: nil,
        longitude: nil
    )
    let domain = PhotosDomain(
        library: library,
        context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
    )
    return (domain, library)
}

private func photoRequest(_ op: RequestOp, _ args: JSONObject) -> Request {
    Request(token: testToken, domain: PhotosDomain.domainName, op: op, args: args)
}

/// The Photos domain follows the Reminders domain: a write that the server
/// abandoned stops before its change request, with code timeout and reason
/// work_timeout. A read still answers.
final class PhotosAbandonedTests: XCTestCase {
    func testAbandonedWriteStopsBeforeTheChangeRequest() {
        for (op, args) in photoWrites {
            let (domain, library) = photoDomain()
            XCTAssertThrowsError(try domain.handle(photoRequest(op, args), abandoned: { true }), "\(op)") { error in
                XCTAssertEqual((error as? HelperError)?.code, .timeout, "\(op)")
                XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.workTimeout, "\(op)")
                XCTAssertEqual(
                    (error as? HelperError)?.message,
                    "the change was not made because the request timed out before it started",
                    "\(op)"
                )
            }
            XCTAssertEqual(library.writes, 0, "\(op)")
        }
    }

    func testWriteThatIsNotAbandonedChangesTheLibraryOnce() {
        for (op, args) in photoWrites {
            let (domain, library) = photoDomain()
            XCTAssertNoThrow(try domain.handle(photoRequest(op, args), abandoned: { false }), "\(op)")
            XCTAssertEqual(library.writes, 1, "\(op)")
        }
    }

    /// The abandonment starts after the reads of the write and before its
    /// change request. A check at the start of the request does not see it.
    func testWriteAbandonedAfterTheReadsStopsBeforeTheChangeRequest() {
        for (op, args) in photoWrites {
            let (domain, library) = photoDomain()
            let flag = AbandonFlag()
            library.afterReads = { flag.set() }
            XCTAssertThrowsError(try domain.handle(photoRequest(op, args), abandoned: { flag.value }), "\(op)") { error in
                XCTAssertEqual((error as? HelperError)?.code, .timeout, "\(op)")
                XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.workTimeout, "\(op)")
            }
            XCTAssertEqual(library.readSteps, 1, "\(op) did not reach its reads")
            XCTAssertEqual(library.writes, 0, "\(op)")
        }
    }

    func testReadsStillAnswerAnAbandonedRequest() throws {
        let (domain, library) = photoDomain()
        _ = try domain.handle(photoRequest(.listAlbums, JSONObject()), abandoned: { true })
        XCTAssertEqual(library.count("albums"), 1)
        XCTAssertEqual(library.writes, 0)
    }
}
