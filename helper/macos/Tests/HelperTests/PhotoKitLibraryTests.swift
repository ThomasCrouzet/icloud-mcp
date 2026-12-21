import Foundation
import Photos
import XCTest
@testable import HelperCore
@testable import PhotosDomain

/// Fake of the PhotoKit add backend. It never touches Photos.
final class FakePhotoAddBackend: PhotoAddBackend, @unchecked Sendable {
    var assetExists = true
    var albumState: (album: PhotoAlbum, allowsChanges: Bool)? = (
        PhotoAlbum(id: "ALBUM/1", title: "Trips", kind: .album, count: 3),
        true
    )
    var performChangesError: PhotoStoreError?
    /// Returns false in the change block, like a nil change request.
    var changeRequestCreated = true
    var member = true
    private(set) var calls: [String] = []
    private let lock = NSLock()

    func assetExists(_ id: String) -> Bool {
        note("assetExists")
        return assetExists
    }

    func albumState(_ id: String) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        note("albumState")
        return albumState
    }

    func performChanges(_ changes: @escaping () -> Void) throws {
        note("performChanges")
        if let performChangesError { throw performChangesError }
        changes()
    }

    func addInChangeBlock(assetID: String, albumID: String) -> Bool {
        note("addInChangeBlock")
        return changeRequestCreated
    }

    func isMember(assetID: String, albumID: String) -> Bool {
        note("isMember")
        return member
    }

    private func note(_ name: String) {
        lock.lock()
        calls.append(name)
        lock.unlock()
    }

    func count(_ name: String) -> Int {
        lock.lock()
        defer { lock.unlock() }
        return calls.filter { $0 == name }.count
    }
}

final class PhotoKitLibraryTests: XCTestCase {
    func testTheKindFollowsTheCollectionSubtype() {
        let cases: [(PHAssetCollectionType, PHAssetCollectionSubtype, PhotoAlbum.Kind)] = [
            (.album, .albumRegular, .album),
            (.album, .albumCloudShared, .sharedAlbum),
            (.album, .albumSyncedAlbum, .album),
            (.album, .albumImported, .album),
            (.smartAlbum, .smartAlbumFavorites, .smartAlbum),
            (.smartAlbum, .smartAlbumUserLibrary, .smartAlbum),
        ]
        for (type, subtype, kind) in cases {
            XCTAssertEqual(
                PhotoKitLibrary.kind(type: type, subtype: subtype), kind,
                "\(type.rawValue)/\(subtype.rawValue)"
            )
        }
    }

    func testTheSharedKindHasItsWireSpelling() {
        XCTAssertEqual(PhotoAlbum.Kind.sharedAlbum.rawValue, "shared_album")
        XCTAssertEqual(PhotoAlbum.Kind(rawValue: "shared_album"), .sharedAlbum)
    }

    func testAddToASharedAlbumIsRefusedBeforeAnyChangeRequest() {
        let backend = FakePhotoAddBackend()
        backend.albumState = (
            PhotoAlbum(id: "SHARED/1", title: "icloud-mcp-test-1", kind: .sharedAlbum, count: 1),
            false
        )
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "SHARED/1")) { error in
            XCTAssertEqual(error as? PhotoStoreError, .sharedAlbumReadOnly)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(backend.count("addInChangeBlock"), 0)
        XCTAssertEqual(backend.count("isMember"), 0)
    }

    func testASharedAlbumStaysReadOnlyEvenWhenPhotoKitAllowsTheAdd() {
        let backend = FakePhotoAddBackend()
        backend.albumState = (
            PhotoAlbum(id: "SHARED/1", title: "Family", kind: .sharedAlbum, count: 1),
            true
        )
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "SHARED/1")) { error in
            XCTAssertEqual(error as? PhotoStoreError, .sharedAlbumReadOnly)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testAPersonalAlbumThatRefusesChangesKeepsItsOwnReason() {
        let backend = FakePhotoAddBackend()
        backend.albumState = (PhotoAlbum(id: "ALBUM/1", title: "Trips", kind: .album, count: 3), false)
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1")) { error in
            XCTAssertEqual(error as? PhotoStoreError, .failed("the album does not allow changes"))
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    private func makeLibrary(_ backend: FakePhotoAddBackend) -> PhotoKitLibrary {
        PhotoKitLibrary(requestTimeout: 1, addBackend: backend)
    }

    func testNilChangeRequestIsAnError() {
        let backend = FakePhotoAddBackend()
        backend.changeRequestCreated = false
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1")) { error in
            XCTAssertEqual(error as? PhotoStoreError, .failed("the album does not allow changes"))
        }
        XCTAssertEqual(backend.count("isMember"), 0)
    }

    func testAcceptedChangeWithoutTheAssetIsUnconfirmed() {
        let backend = FakePhotoAddBackend()
        backend.member = false
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1")) { error in
            XCTAssertEqual(error as? PhotoStoreError, .unconfirmed)
        }
        XCTAssertEqual(backend.count("performChanges"), 1)
        XCTAssertEqual(backend.count("isMember"), 1)
    }

    func testAddConfirmsMembershipWithAReadBack() throws {
        let backend = FakePhotoAddBackend()
        let album = try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1")
        XCTAssertEqual(album.id, "ALBUM/1")
        XCTAssertEqual(album.title, "Trips")
        XCTAssertEqual(backend.count("addInChangeBlock"), 1)
        XCTAssertEqual(backend.count("isMember"), 1)
    }
}
