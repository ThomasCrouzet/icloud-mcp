import Foundation
import Photos
import XCTest
@testable import HelperCore
@testable import PhotosDomain

/// Fake of the PhotoKit add backend. It never touches Photos.
final class FakePhotoChangeBackend: PhotoChangeBackend, @unchecked Sendable {
    var assetExists = true
    var albumState: (album: PhotoAlbum, allowsChanges: Bool)? = (
        PhotoAlbum(id: "ALBUM/1", title: "Trips", kind: .album, count: 3),
        true
    )
    var performChangesError: PhotoStoreError?
    /// Returns false in the change block, like a nil change request.
    var changeRequestCreated = true
    var member = true
    /// Returns false in the flags change block, like an asset that vanished.
    var flagsRequestCreated = true
    /// The placeholder identifier of the album creation. Nil: no placeholder.
    var createdAlbumID: String?
    /// Runs after the last read of the add, before the change request.
    var afterReads: (() -> Void)?
    /// Runs after the asset read of updateFlags, before the change request.
    var afterAssetRead: (() -> Void)?
    private(set) var flagsRequests: [String] = []
    private(set) var createdTitles: [String] = []
    private(set) var calls: [String] = []
    private let lock = NSLock()

    func assetExists(_ id: String) -> Bool {
        note("assetExists")
        defer { afterAssetRead?() }
        return assetExists
    }

    /// The album state inside the change block. Nil: the same as outside.
    var albumStateInBlock: (() -> (album: PhotoAlbum, allowsChanges: Bool)?)?
    private(set) var operations: [PHCollectionEditOperation] = []
    private var inBlock = false

    func albumState(_ id: String, for operation: PHCollectionEditOperation) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        note("albumState")
        operations.append(operation)
        if inBlock, let albumStateInBlock { return albumStateInBlock() }
        defer { afterReads?() }
        return albumState
    }

    /// Keeps the end signal of the change back, like a change that PhotoKit
    /// still runs after the wait ended.
    var holdsTheEnd = false
    private(set) var heldEnd: (@Sendable () -> Void)?

    func performChanges(_ changes: @escaping () -> Void, finished: @escaping @Sendable () -> Void) throws {
        note("performChanges")
        if holdsTheEnd { heldEnd = finished }
        defer { if !holdsTheEnd { finished() } }
        if let performChangesError { throw performChangesError }
        inBlock = true
        changes()
        inBlock = false
        afterChange?()
    }

    /// Runs after the change, before the read-back.
    var afterChange: (() -> Void)?
    /// Returns false in the change block, like a nil change request.
    var removeRequestCreated = true
    /// The placeholder identifier of an import. Nil: no change request.
    var importedID: String? = "NEW/1"
    var record: PhotoAsset? = PhotoAsset(
        id: "NEW/1", createdAt: nil, modifiedAt: nil, mediaType: .image,
        favorite: false, hidden: false, width: 4, height: 3
    )
    private(set) var imports: [(item: PhotoImport, file: URL?, fileExisted: Bool)] = []

    func removeInChangeBlock(assetID: String, albumID: String) -> Bool {
        note("removeInChangeBlock")
        return removeRequestCreated
    }

    func importInChangeBlock(_ item: PhotoImport, file: URL?) -> String? {
        note("importInChangeBlock")
        imports.append((item, file, file.map { FileManager.default.fileExists(atPath: $0.path) } ?? false))
        return importedID
    }

    func assetRecord(_ id: String) -> PhotoAsset? {
        note("assetRecord")
        return record
    }

    func addInChangeBlock(assetID: String, albumID: String) -> Bool {
        note("addInChangeBlock")
        return changeRequestCreated
    }

    func setFlagsInChangeBlock(assetID: String, favorite: Bool?, hidden: Bool?) -> Bool {
        note("setFlagsInChangeBlock")
        lock.lock()
        flagsRequests.append("\(assetID) favorite=\(String(describing: favorite)) hidden=\(String(describing: hidden))")
        lock.unlock()
        return flagsRequestCreated
    }

    func createAlbumInChangeBlock(title: String) -> String? {
        note("createAlbumInChangeBlock")
        lock.lock()
        createdTitles.append(title)
        lock.unlock()
        return createdAlbumID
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
    fileprivate struct FakeCollection: AlbumSource {
        var localIdentifier = "C/1"
        var localizedTitle: String? = "Family"
        var assetCollectionType: PHAssetCollectionType = .album
        var assetCollectionSubtype: PHAssetCollectionSubtype = .albumCloudShared
        var estimatedAssetCount = 3
        var addAllowed = false

        func canPerform(_ editOperation: PHCollectionEditOperation) -> Bool { addAllowed }
    }

    /// PhotoKitChangeBackend.albumState builds its album from the collection by
    /// the shared mapping. A state that hard-codes the kind to album would
    /// let the shared album pass the refusal of addAsset.
    func testTheChangeBackendStateCarriesTheSharedKind() {
        let shared = PhotoKitChangeBackend.state(of: FakeCollection())
        XCTAssertEqual(shared.album.kind, .sharedAlbum)
        XCTAssertEqual(shared.album.id, "C/1")
        XCTAssertEqual(shared.album.count, 3)
        XCTAssertFalse(shared.allowsChanges)

        let personal = PhotoKitChangeBackend.state(of: FakeCollection(
            assetCollectionSubtype: .albumRegular, addAllowed: true
        ))
        XCTAssertEqual(personal.album.kind, .album)
        XCTAssertTrue(personal.allowsChanges)

        let smart = PhotoKitChangeBackend.state(of: FakeCollection(
            assetCollectionType: .smartAlbum, assetCollectionSubtype: .smartAlbumFavorites
        ))
        XCTAssertEqual(smart.album.kind, .smartAlbum)
    }

    /// The album state of the real backend feeds addAsset. A shared album
    /// is refused even when the fake PhotoKit answers canPerform with true.
    func testASharedCollectionIsRefusedThroughTheBackendState() {
        let backend = FakePhotoChangeBackend()
        backend.albumState = PhotoKitChangeBackend.state(of: FakeCollection(addAllowed: true))
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "C/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .sharedAlbumReadOnly)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testAbandonedAddStopsBeforeTheChangeRequest() {
        let backend = FakePhotoChangeBackend()
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { true })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(backend.count("addInChangeBlock"), 0)
    }

    func testAddAbandonedAfterTheReadsStopsBeforeTheChangeRequest() {
        let backend = FakePhotoChangeBackend()
        var abandoned = false
        backend.afterReads = { abandoned = true }
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { abandoned })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("albumState"), 1, "the add did not reach its reads")
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    // MARK: updateFlags and createAlbum through the change backend

    func testAbandonedUpdateFlagsStopsBeforeTheChangeRequest() {
        let backend = FakePhotoChangeBackend()
        XCTAssertThrowsError(try makeLibrary(backend).updateFlags(id: "ASSET/1", favorite: true, hidden: nil, abandoned: { true })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(backend.count("setFlagsInChangeBlock"), 0)
    }

    /// The abandon signal flips after the asset read. A check placed before
    /// that read would not see it, and the change request would run.
    func testUpdateFlagsAbandonedAfterTheReadStopsBeforeTheChangeRequest() {
        let backend = FakePhotoChangeBackend()
        var abandoned = false
        backend.afterAssetRead = { abandoned = true }
        XCTAssertThrowsError(try makeLibrary(backend).updateFlags(id: "ASSET/1", favorite: true, hidden: nil, abandoned: { abandoned })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("assetExists"), 1, "updateFlags did not reach its read")
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(backend.count("setFlagsInChangeBlock"), 0)
    }

    func testUpdateFlagsOfAMissingAssetIsReportedBeforeTheAbandonCheck() {
        let backend = FakePhotoChangeBackend()
        backend.assetExists = false
        XCTAssertThrowsError(try makeLibrary(backend).updateFlags(id: "ASSET/1", favorite: true, hidden: nil, abandoned: { true })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .assetMissing)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testUpdateFlagsWithoutAFlagMakesNoRead() {
        let backend = FakePhotoChangeBackend()
        XCTAssertThrowsError(try makeLibrary(backend).updateFlags(id: "ASSET/1", favorite: nil, hidden: nil, abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .failed("no flag to change"))
        }
        XCTAssertEqual(backend.count("assetExists"), 0)
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    /// The change request runs once, with the flags of the call. An asset
    /// that vanishes in the change block is a missing asset.
    func testUpdateFlagsAsksTheBackendOnceForTheFlagsOfTheCall() {
        let backend = FakePhotoChangeBackend()
        backend.flagsRequestCreated = false
        XCTAssertThrowsError(try makeLibrary(backend).updateFlags(id: "ASSET/1", favorite: true, hidden: false, abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .assetMissing)
        }
        XCTAssertEqual(backend.count("performChanges"), 1)
        XCTAssertEqual(backend.flagsRequests, ["ASSET/1 favorite=Optional(true) hidden=Optional(false)"])
    }

    func testAbandonedCreateAlbumStopsBeforeTheChangeRequest() {
        let backend = FakePhotoChangeBackend()
        XCTAssertThrowsError(try makeLibrary(backend).createAlbum(title: "Trips", abandoned: { true })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .abandoned)
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(backend.count("createAlbumInChangeBlock"), 0)
    }

    /// One request carries the title of the call. Without a placeholder the
    /// album stays unconfirmed, so a caller never creates a second one.
    func testCreateAlbumAsksTheBackendOnceForTheTitleOfTheCall() {
        let backend = FakePhotoChangeBackend()
        XCTAssertThrowsError(try makeLibrary(backend).createAlbum(title: "Trips", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .unconfirmed)
        }
        XCTAssertEqual(backend.count("performChanges"), 1)
        XCTAssertEqual(backend.createdTitles, ["Trips"])
    }

    // MARK: Album enumeration and backend state glue

    /// The enumeration walks the user albums first, then the smart albums.
    func testTheAlbumTypesRunInListingOrder() {
        var types: [PHAssetCollectionType] = []
        let rows = PhotoKitLibrary.collectAlbums(limit: 10, kind: nil) { type, visit in
            types.append(type)
            let collection = type == .album
                ? FakeCollection(localIdentifier: "A/1", assetCollectionSubtype: .albumRegular)
                : FakeCollection(localIdentifier: "S/1", assetCollectionType: .smartAlbum, assetCollectionSubtype: .smartAlbumFavorites)
            _ = visit(collection)
        }
        XCTAssertEqual(types, [.album, .smartAlbum])
        XCTAssertEqual(rows.map(\.id), ["A/1", "S/1"])
    }

    func testTheAlbumEnumerationAppliesTheKindBeforeTheLimitAndStopsWhenFull() {
        var visited = 0
        let rows = PhotoKitLibrary.collectAlbums(limit: 1, kind: .sharedAlbum) { type, visit in
            let collections: [FakeCollection] = type == .album
                ? [
                    FakeCollection(localIdentifier: "A/1", assetCollectionSubtype: .albumRegular),
                    FakeCollection(localIdentifier: "SHARED/1"),
                    FakeCollection(localIdentifier: "SHARED/2"),
                    FakeCollection(localIdentifier: "SHARED/3"),
                ]
                : [FakeCollection(localIdentifier: "S/1", assetCollectionType: .smartAlbum, assetCollectionSubtype: .smartAlbumFavorites)]
            for collection in collections {
                visited += 1
                if !visit(collection) { return }
            }
        }
        XCTAssertEqual(rows.map(\.id), ["SHARED/1"])
        XCTAssertEqual(rows.first?.kind, .sharedAlbum)
        // SHARED/2 meets a full collector and stops the walk of the user albums.
        // The smart album walk starts, meets the full collector, and stops too.
        XCTAssertEqual(visited, 4)
    }

    /// The album state of the real backend maps the collection that it finds
    /// through `state(of:)`. A state built another way would drop the shared
    /// kind and let the shared album pass the refusal of addAsset. The lookup
    /// of the real PHAssetCollection needs PhotoKit and stays a live check.
    func testTheBackendAlbumStateMapsTheFoundCollectionByTheSharedMapping() {
        var asked: [String] = []
        let found = PhotoKitChangeBackend.albumState(id: "C/1") { id -> FakeCollection? in
            asked.append(id)
            return FakeCollection(addAllowed: true)
        }
        XCTAssertEqual(asked, ["C/1"])
        XCTAssertEqual(found?.album.kind, .sharedAlbum)
        XCTAssertEqual(found?.album.title, "Family")
        XCTAssertEqual(found?.album.count, 3)
        XCTAssertEqual(found?.allowsChanges, true)

        let smart = PhotoKitChangeBackend.albumState(id: "S/1") { _ -> FakeCollection? in
            FakeCollection(assetCollectionType: .smartAlbum, assetCollectionSubtype: .smartAlbumFavorites)
        }
        XCTAssertEqual(smart?.album.kind, .smartAlbum)
        XCTAssertEqual(smart?.allowsChanges, false)
    }

    func testTheBackendAlbumStateOfAMissingCollectionIsNil() {
        let found = PhotoKitChangeBackend.albumState(id: "GONE") { _ -> FakeCollection? in nil }
        XCTAssertNil(found)
    }

    func testAddThatIsNotAbandonedMakesOneChangeRequest() throws {
        let backend = FakePhotoChangeBackend()
        _ = try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })
        XCTAssertEqual(backend.count("performChanges"), 1)
    }

    func testTheSharedKindHasItsWireSpelling() {
        XCTAssertEqual(PhotoAlbum.Kind.sharedAlbum.rawValue, "shared_album")
        XCTAssertEqual(PhotoAlbum.Kind(rawValue: "shared_album"), .sharedAlbum)
    }

    func testAddToASharedAlbumIsRefusedBeforeAnyChangeRequest() {
        let backend = FakePhotoChangeBackend()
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
        let backend = FakePhotoChangeBackend()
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
        let backend = FakePhotoChangeBackend()
        backend.albumState = (PhotoAlbum(id: "ALBUM/1", title: "Trips", kind: .album, count: 3), false)
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .failed("the album does not allow changes"))
        }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    private func makeLibrary(_ backend: FakePhotoChangeBackend) -> PhotoKitLibrary {
        PhotoKitLibrary(requestTimeout: 1, changeBackend: backend)
    }

    func testNilChangeRequestIsAnError() {
        let backend = FakePhotoChangeBackend()
        backend.changeRequestCreated = false
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .failed("the album does not allow changes"))
        }
        XCTAssertEqual(backend.count("isMember"), 0)
    }

    func testAcceptedChangeWithoutTheAssetIsUnconfirmed() {
        let backend = FakePhotoChangeBackend()
        backend.member = false
        XCTAssertThrowsError(try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })) { error in
            XCTAssertEqual(error as? PhotoStoreError, .unconfirmed)
        }
        XCTAssertEqual(backend.count("performChanges"), 1)
        XCTAssertEqual(backend.count("isMember"), 1)
    }

    func testAddConfirmsMembershipWithAReadBack() throws {
        let backend = FakePhotoChangeBackend()
        let album = try makeLibrary(backend).addAsset(id: "ASSET/1", toAlbum: "ALBUM/1", abandoned: { false })
        XCTAssertEqual(album.id, "ALBUM/1")
        XCTAssertEqual(album.title, "Trips")
        XCTAssertEqual(backend.count("addInChangeBlock"), 1)
        XCTAssertEqual(backend.count("isMember"), 1)
    }
}
