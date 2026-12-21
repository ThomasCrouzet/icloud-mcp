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
    /// Runs after the last read of the add, before the change request.
    var afterReads: (() -> Void)?
    private(set) var calls: [String] = []
    private let lock = NSLock()

    func assetExists(_ id: String) -> Bool {
        note("assetExists")
        return assetExists
    }

    func albumState(_ id: String) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        note("albumState")
        defer { afterReads?() }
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

    /// A subtype that this build does not know, and a smart album with an
    /// odd subtype, still map by type and by the shared subtype only.
    func testTheKindOfAnUnknownSubtype() {
        let unknown = PHAssetCollectionSubtype(rawValue: 9999)!
        XCTAssertEqual(PhotoKitLibrary.kind(type: .album, subtype: unknown), .album)
        XCTAssertEqual(PhotoKitLibrary.kind(type: .album, subtype: .any), .album)
        XCTAssertEqual(PhotoKitLibrary.kind(type: .smartAlbum, subtype: .any), .smartAlbum)
        XCTAssertEqual(PhotoKitLibrary.kind(type: .smartAlbum, subtype: unknown), .smartAlbum)
        XCTAssertEqual(PhotoKitLibrary.kind(type: .smartAlbum, subtype: .albumCloudShared), .smartAlbum)
    }

    private func rows() -> [PhotoAlbum] {
        [
            PhotoAlbum(id: "A/1", title: "Trips", kind: .album, count: 2),
            PhotoAlbum(id: "S/1", title: "Favorites", kind: .smartAlbum, count: 5),
            PhotoAlbum(id: "SHARED/1", title: "icloud-mcp-test-1", kind: .sharedAlbum, count: 1),
            PhotoAlbum(id: "SHARED/2", title: "icloud-mcp-test-2", kind: .sharedAlbum, count: nil),
        ]
    }

    private func collect(limit: Int, kind: PhotoAlbum.Kind?) -> [String] {
        var collector = AlbumCollector(limit: limit, kind: kind)
        for row in rows() where !collector.isFull {
            collector.offer(row)
        }
        return collector.rows.map(\.id)
    }

    /// The enumeration of PhotoKitLibrary.albums feeds this collector, so the
    /// order of filter and limit is tested without a PhotoKit fetch.
    func testTheKindFilterRunsBeforeTheLimit() {
        XCTAssertEqual(collect(limit: 1, kind: .sharedAlbum), ["SHARED/1"])
        XCTAssertEqual(collect(limit: 2, kind: .sharedAlbum), ["SHARED/1", "SHARED/2"])
        XCTAssertEqual(collect(limit: 3, kind: .sharedAlbum), ["SHARED/1", "SHARED/2"])
        XCTAssertEqual(collect(limit: 1, kind: .smartAlbum), ["S/1"])
        XCTAssertEqual(collect(limit: 1, kind: .album), ["A/1"])
    }

    func testWithoutAKindTheLimitCutsTheFirstRows() {
        XCTAssertEqual(collect(limit: 2, kind: nil), ["A/1", "S/1"])
        XCTAssertEqual(collect(limit: 10, kind: nil), ["A/1", "S/1", "SHARED/1", "SHARED/2"])
    }

    func testTheCollectorStopsAtTheLimit() {
        var collector = AlbumCollector(limit: 2, kind: nil)
        XCTAssertFalse(collector.isFull)
        for row in rows() { collector.offer(row) }
        XCTAssertTrue(collector.isFull)
        XCTAssertEqual(collector.rows.count, 2)
    }

    /// A stand-in for PHAssetCollection. It never touches Photos.
    private struct FakeCollection: AlbumSource {
        var localIdentifier = "C/1"
        var localizedTitle: String? = "Family"
        var assetCollectionType: PHAssetCollectionType = .album
        var assetCollectionSubtype: PHAssetCollectionSubtype = .albumCloudShared
        var estimatedAssetCount = 3
        var addAllowed = false

        func canPerform(_ editOperation: PHCollectionEditOperation) -> Bool { addAllowed }
    }

    /// PhotoKitAddBackend.albumState builds its album from the collection by
    /// the shared mapping. A state that hard-codes the kind to album would
    /// let the shared album pass the refusal of addAsset.
    func testTheAddBackendStateCarriesTheSharedKind() {
        let shared = PhotoKitAddBackend.state(of: FakeCollection())
        XCTAssertEqual(shared.album.kind, .sharedAlbum)
        XCTAssertEqual(shared.album.id, "C/1")
        XCTAssertEqual(shared.album.count, 3)
        XCTAssertFalse(shared.allowsChanges)

        let personal = PhotoKitAddBackend.state(of: FakeCollection(
            assetCollectionSubtype: .albumRegular, addAllowed: true
        ))
        XCTAssertEqual(personal.album.kind, .album)
        XCTAssertTrue(personal.allowsChanges)

        let smart = PhotoKitAddBackend.state(of: FakeCollection(
            assetCollectionType: .smartAlbum, assetCollectionSubtype: .smartAlbumFavorites
        ))
        XCTAssertEqual(smart.album.kind, .smartAlbum)
    }

    /// The album state of the real backend feeds addAsset. A shared album
    /// is refused even when the fake PhotoKit answers canPerform with true.
    func testASharedCollectionIsRefusedThroughTheBackendState() {
        let backend = FakePhotoAddBackend()
        backend.albumState = PhotoKitAddBackend.state(of: FakeCollection(addAllowed: true))
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "C/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .sharedAlbumReadOnly)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testAbandonedAddStopsBeforeTheChangeRequest() {
        let backend = FakePhotoAddBackend()
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { true })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(backend.count("addInChangeBlock"), 0)
    }

    func testAddAbandonedAfterTheReadsStopsBeforeTheChangeRequest() {
        let backend = FakePhotoAddBackend()
        var abandoned = false
        backend.afterReads = { abandoned = true }
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { abandoned })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("albumState"), 1, "the add did not reach its reads")
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testAddThatIsNotAbandonedMakesOneChangeRequest() throws {
        let backend = FakePhotoAddBackend()
        _ = try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })
        XCTAssertEqual(backend.count("performChanges"), 1)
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
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "SHARED/1", abandoned: { false })) { error in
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
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "SHARED/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .sharedAlbumReadOnly)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testAPersonalAlbumThatRefusesChangesKeepsItsOwnReason() {
        let backend = FakePhotoAddBackend()
        backend.albumState = (PhotoAlbum(id: "ALBUM/1", title: "Trips", kind: .album, count: 3), false)
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })) { error in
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
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .failed("the album does not allow changes"))
        }
        XCTAssertEqual(backend.count("isMember"), 0)
    }

    func testAcceptedChangeWithoutTheAssetIsUnconfirmed() {
        let backend = FakePhotoAddBackend()
        backend.member = false
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .unconfirmed)
        }
        XCTAssertEqual(backend.count("performChanges"), 1)
        XCTAssertEqual(backend.count("isMember"), 1)
    }

    func testAddConfirmsMembershipWithAReadBack() throws {
        let backend = FakePhotoAddBackend()
        let album = try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })
        XCTAssertEqual(album.id, "ALBUM/1")
        XCTAssertEqual(album.title, "Trips")
        XCTAssertEqual(backend.count("addInChangeBlock"), 1)
        XCTAssertEqual(backend.count("isMember"), 1)
    }
}
