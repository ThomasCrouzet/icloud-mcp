import Foundation
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import PhotosDomain

/// Fake photo library: records the calls and returns canned values.
final class FakePhotoLibrary: PhotoLibrary, @unchecked Sendable {
    var authorization: PhotoAuthorization = .fullAccess
    var albumRows: [PhotoAlbum] = []
    var searchResult = PhotoSearchResult(assets: [], truncated: false, nextOffset: nil)
    var assets: [String: PhotoAsset] = [:]
    var export: PhotoExport?
    var failure: PhotoStoreError?
    /// An error of another type, as a PhotoKit call can throw.
    var otherFailure: (any Error)?
    var lastQuery: PhotoQuery?
    /// The kind filter of the last album listing. nil means no filter.
    var lastAlbumKind: PhotoAlbum.Kind?
    /// The limit of the last album listing.
    var lastAlbumLimit: Int?
    private(set) var calls: [String] = []
    /// Changes that reached the library change request. A write counts here
    /// only after its reads and after its abandon check.
    private(set) var writes = 0
    /// Reads that a write made before its change request.
    private(set) var readSteps = 0
    /// Runs after the reads of a write and before its abandon check. A test
    /// uses it to start the abandonment at that moment.
    var afterReads: (() -> Void)?
    private let lock = NSLock()

    func authorizationStatus() -> PhotoAuthorization { authorization }

    func requestAccess(timeout: TimeInterval) -> PhotoAuthorization {
        authorization
    }

    func albums(limit: Int, kind: PhotoAlbum.Kind?) throws -> [PhotoAlbum] {
        note("albums")
        lastAlbumKind = kind
        lastAlbumLimit = limit
        if let failure { throw failure }
        if let otherFailure { throw otherFailure }
        let rows = kind.map { wanted in albumRows.filter { $0.kind == wanted } } ?? albumRows
        return Array(rows.prefix(limit))
    }

    func assets(_ query: PhotoQuery) throws -> PhotoSearchResult {
        note("assets")
        lastQuery = query
        if let failure { throw failure }
        return searchResult
    }

    func asset(id: String, includeLocation: Bool) throws -> PhotoAsset {
        note("asset")
        if let failure { throw failure }
        guard var asset = assets[id] else { throw PhotoStoreError.assetMissing }
        if !includeLocation {
            asset.latitude = nil
            asset.longitude = nil
        }
        return asset
    }

    func jpeg(id: String, maxPixels: Int) throws -> PhotoExport {
        note("jpeg")
        if let failure { throw failure }
        guard let export else { throw PhotoStoreError.assetMissing }
        return export
    }

    func updateFlags(id: String, favorite: Bool?, hidden: Bool?, abandoned: () -> Bool) throws -> PhotoAsset {
        note("updateFlags")
        if let failure { throw failure }
        guard var asset = assets[id] else { throw PhotoStoreError.assetMissing }
        didRead()
        if let favorite { asset.favorite = favorite }
        if let hidden { asset.hidden = hidden }
        try didWrite(abandoned)
        return asset
    }

    func createAlbum(title: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        note("createAlbum")
        if let failure { throw failure }
        didRead()
        try didWrite(abandoned)
        return PhotoAlbum(id: "ALBUM/1", title: title, kind: .album, count: 0)
    }

    func addAsset(id: String, toAlbum albumID: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        note("addAsset")
        if let failure { throw failure }
        didRead()
        try didWrite(abandoned)
        return PhotoAlbum(id: albumID, title: "Trips", kind: .album, count: 4)
    }

    private(set) var imported: PhotoImport?

    func removeAsset(id: String, fromAlbum albumID: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        note("removeAsset \(id) \(albumID)")
        if let failure { throw failure }
        didRead()
        try didWrite(abandoned)
        return PhotoAlbum(id: albumID, title: "Trips", kind: .album, count: 2)
    }

    func importMedia(_ item: PhotoImport, abandoned: () -> Bool) throws -> PhotoImportResult {
        note("importMedia")
        imported = item
        if let failure { throw failure }
        didRead()
        try didWrite(abandoned)
        return PhotoImportResult(
            asset: PhotoAsset(
                id: "NEW/1", createdAt: nil, modifiedAt: nil, mediaType: item.type.mediaType,
                favorite: false, hidden: false, width: 4, height: 3
            ),
            album: item.albumID.map { PhotoAlbum(id: $0, title: "Trips", kind: .album, count: 1) }
        )
    }

    private func didRead() {
        lock.lock()
        readSteps += 1
        lock.unlock()
        afterReads?()
    }

    /// The check of a write, as the real library does it: after the reads and
    /// before the change request.
    private func didWrite(_ abandoned: () -> Bool) throws {
        try PhotoKitLibrary.beforeChange(abandoned)
        lock.lock()
        writes += 1
        lock.unlock()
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

private func makeRouter(_ library: FakePhotoLibrary, allowRequestAccess: Bool = false) -> PhotosRouter {
    PhotosRouter(
        library: library,
        context: DomainContext(
            helperVersion: "test",
            macOSVersion: "14.0.0",
            allowRequestAccess: allowRequestAccess
        )
    )
}

private func sampleAsset(id: String = "ASSET/1", located: Bool = true) -> PhotoAsset {
    PhotoAsset(
        id: id,
        createdAt: Date(timeIntervalSince1970: 1_800_000_000),
        modifiedAt: Date(timeIntervalSince1970: 1_800_000_100),
        mediaType: .image,
        favorite: false,
        hidden: false,
        width: 4032,
        height: 3024,
        durationSeconds: nil,
        latitude: located ? 45.7640 : nil,
        longitude: located ? 4.8357 : nil
    )
}

private func photoError(
    _ router: PhotosRouter,
    _ op: RequestOp,
    _ args: JSONObject = JSONObject(),
    file: StaticString = #filePath,
    line: UInt = #line
) -> HelperError? {
    do {
        _ = try router.handle(Request(token: testToken, domain: PhotosDomain.domainName, op: op, args: args))
        XCTFail("expected an error", file: file, line: line)
        return nil
    } catch let error as HelperError {
        return error
    } catch {
        XCTFail("unexpected error \(error)", file: file, line: line)
        return nil
    }
}

final class PhotosRouterTests: XCTestCase {
    func testStatusReportsTheAuthorization() throws {
        let library = FakePhotoLibrary()
        library.authorization = .limited
        let result = try makeRouter(library).handle(Request(token: testToken, op: .status))
        XCTAssertEqual(field(result, "authorization")?.stringValue, "limited")
    }

    func testRequestAccessNeedsTheLaunchFlag() throws {
        let library = FakePhotoLibrary()
        let error = photoError(makeRouter(library), .requestAccess)
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.notAllowed)
        let allowed = try makeRouter(library, allowRequestAccess: true).handle(Request(token: testToken, op: .requestAccess))
        XCTAssertEqual(field(allowed, "authorization")?.stringValue, "full_access")
    }

    func testReadsFailClosedWithoutTheGrant() {
        for authorization in [PhotoAuthorization.notDetermined, .denied, .restricted] {
            let library = FakePhotoLibrary()
            library.authorization = authorization
            let error = photoError(makeRouter(library), .listAlbums)
            XCTAssertEqual(error?.code, .authorization, "\(authorization)")
            XCTAssertEqual(library.count("albums"), 0, "\(authorization)")
        }
    }

    func testLimitedAccessStillReads() throws {
        let library = FakePhotoLibrary()
        library.authorization = .limited
        _ = try makeRouter(library).handle(Request(token: testToken, op: .listAlbums))
        XCTAssertEqual(library.count("albums"), 1)
    }

    func testWritesNeedFullAccess() {
        let library = FakePhotoLibrary()
        library.authorization = .limited
        library.assets["ASSET/1"] = sampleAsset()
        let error = photoError(makeRouter(library), .updateAsset, object([("id", .string("ASSET/1")), ("favorite", .bool(true))]))
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.photosReadOnly)
        XCTAssertEqual(library.count("updateFlags"), 0)
    }

    func testAlbumsReportTruncation() throws {
        let library = FakePhotoLibrary()
        library.albumRows = (0..<4).map { PhotoAlbum(id: "A/\($0)", title: "Album \($0)", kind: .album, count: 2) }
        let result = try makeRouter(library).handle(Request(
            token: testToken, op: .listAlbums, args: object([("limit", .number(2))])
        ))
        XCTAssertEqual(field(result, "albums")?.arrayValue?.count, 2)
        XCTAssertEqual(field(result, "truncated")?.boolValue, true)
    }

    private func sampleAlbums() -> [PhotoAlbum] {
        [
            PhotoAlbum(id: "A/1", title: "Trips", kind: .album, count: 2),
            PhotoAlbum(id: "S/1", title: "Family", kind: .smartAlbum, count: 5),
            PhotoAlbum(id: "SHARED/1", title: "icloud-mcp-test-1", kind: .sharedAlbum, count: 1),
            PhotoAlbum(id: "SHARED/2", title: "icloud-mcp-test-2", kind: .sharedAlbum, count: nil),
        ]
    }

    func testAlbumsReportTheSharedAlbumKind() throws {
        let library = FakePhotoLibrary()
        library.albumRows = sampleAlbums()
        let result = try makeRouter(library).handle(Request(token: testToken, op: .listAlbums))
        let kinds = field(result, "albums")?.arrayValue?.compactMap { field($0, "kind")?.stringValue }
        XCTAssertEqual(kinds, ["album", "smart_album", "shared_album", "shared_album"])
        XCTAssertNil(library.lastAlbumKind)
    }

    func testAlbumRowsNameNoOwnerSubscriberOrRole() throws {
        let library = FakePhotoLibrary()
        library.albumRows = sampleAlbums()
        let result = try makeRouter(library).handle(Request(token: testToken, op: .listAlbums))
        for row in field(result, "albums")?.arrayValue ?? [] {
            XCTAssertEqual(
                Set(row.objectValue?.keys.map { $0 } ?? []),
                ["id", "title", "kind", "count"]
            )
        }
    }

    func testAlbumKindFilterReachesTheLibrary() throws {
        let library = FakePhotoLibrary()
        library.albumRows = sampleAlbums()
        let cases: [(String, PhotoAlbum.Kind, [String])] = [
            ("album", .album, ["A/1"]),
            ("smart_album", .smartAlbum, ["S/1"]),
            ("shared_album", .sharedAlbum, ["SHARED/1", "SHARED/2"]),
        ]
        for (text, kind, ids) in cases {
            let result = try makeRouter(library).handle(Request(
                token: testToken, op: .listAlbums, args: object([("kind", .string(text))])
            ))
            XCTAssertEqual(library.lastAlbumKind, kind, text)
            let got = field(result, "albums")?.arrayValue?.compactMap { field($0, "id")?.stringValue }
            XCTAssertEqual(got, ids, text)
        }
    }

    func testAlbumKindFilterAppliesBeforeTheLimit() throws {
        let library = FakePhotoLibrary()
        library.albumRows = sampleAlbums()
        let result = try makeRouter(library).handle(Request(
            token: testToken, op: .listAlbums,
            args: object([("kind", .string("shared_album")), ("limit", .number(1))])
        ))
        // The first album of the library is a personal album. A filter that
        // ran after the limit would return it, or nothing.
        let ids = field(result, "albums")?.arrayValue?.compactMap { field($0, "id")?.stringValue }
        XCTAssertEqual(ids, ["SHARED/1"])
        XCTAssertEqual(field(result, "truncated")?.boolValue, true)
        // The router asks for one row more than the limit, with the filter.
        XCTAssertEqual(library.lastAlbumKind, .sharedAlbum)
        XCTAssertEqual(library.lastAlbumLimit, 2)
    }

    func testUnknownAlbumKindIsRefusedBeforeTheLibrary() {
        let library = FakePhotoLibrary()
        for value: JSONValue in [.string("shared"), .string(""), .string("Album"), .number(1), .bool(true)] {
            let error = photoError(makeRouter(library), .listAlbums, object([("kind", value)]))
            XCTAssertEqual(error?.code, .validation, "\(value)")
            XCTAssertEqual(error?.reason, ErrorReason.invalidField, "\(value)")
        }
        XCTAssertEqual(library.count("albums"), 0)
    }

    func testAlbumLimitBounds() {
        for limit in [0, PhotoLimits.maxAlbumsReturned + 1] {
            let error = photoError(makeRouter(FakePhotoLibrary()), .listAlbums, object([("limit", .number(Double(limit)))]))
            XCTAssertEqual(error?.code, .validation, "\(limit)")
        }
    }

    func testSearchRejectsAnOffsetlessMoment() {
        let error = photoError(makeRouter(FakePhotoLibrary()), .searchAssets, object([("from", .string("2026-01-01T00:00:00"))]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
    }

    func testSearchRejectsAReversedRange() {
        let error = photoError(makeRouter(FakePhotoLibrary()), .searchAssets, object([
            ("from", .string("2026-02-01T00:00:00Z")), ("to", .string("2026-01-01T00:00:00Z")),
        ]))
        XCTAssertEqual(error?.code, .validation)
    }

    func testSearchRejectsAnUnknownMediaType() {
        let error = photoError(makeRouter(FakePhotoLibrary()), .searchAssets, object([("media_type", .string("audio"))]))
        XCTAssertEqual(error?.code, .validation)
    }

    func testSearchPassesTheFiltersAndTheCursor() throws {
        let library = FakePhotoLibrary()
        library.searchResult = PhotoSearchResult(assets: [sampleAsset()], truncated: true, nextOffset: 3)
        let result = try makeRouter(library).handle(Request(
            token: testToken, op: .searchAssets,
            args: object([
                ("from", .string("2026-01-01T00:00:00Z")),
                ("to", .string("2026-01-31T23:59:59.500Z")),
                ("media_type", .string("image")),
                ("favorite", .bool(true)),
                ("album_id", .string("ALBUM/1")),
                ("limit", .number(2)),
                ("offset", .number(1)),
                ("include_location", .bool(true)),
            ])
        ))
        XCTAssertEqual(field(result, "truncated")?.boolValue, true)
        XCTAssertEqual(field(result, "next_offset")?.intValue, 3)
        let query = library.lastQuery
        XCTAssertEqual(query?.mediaType, .image)
        XCTAssertEqual(query?.favorite, true)
        XCTAssertEqual(query?.albumID, "ALBUM/1")
        XCTAssertEqual(query?.limit, 2)
        XCTAssertEqual(query?.offset, 1)
        XCTAssertEqual(query?.includeLocation, true)
        XCTAssertNotNil(query?.from)
    }

    func testSearchLimitAndOffsetBounds() {
        for args in [
            object([("limit", .number(0))]),
            object([("limit", .number(Double(PhotoLimits.maxSearchLimit + 1)))]),
            object([("offset", .number(-1))]),
        ] {
            let error = photoError(makeRouter(FakePhotoLibrary()), .searchAssets, args)
            XCTAssertEqual(error?.code, .validation)
        }
    }

    func testMetadataHidesLocationUnlessAsked() throws {
        let library = FakePhotoLibrary()
        library.assets["ASSET/1"] = sampleAsset()
        let hidden = try makeRouter(library).handle(Request(
            token: testToken, op: .getAsset, args: object([("id", .string("ASSET/1"))])
        ))
        XCTAssertNil(field(hidden, "asset", "location"))
        let shown = try makeRouter(library).handle(Request(
            token: testToken, op: .getAsset,
            args: object([("id", .string("ASSET/1")), ("include_location", .bool(true))])
        ))
        XCTAssertEqual(field(shown, "asset", "location", "latitude"), .number(45.7640))
    }

    func testExportReturnsABase64JPEG() throws {
        let library = FakePhotoLibrary()
        library.export = PhotoExport(
            asset: sampleAsset(), jpeg: Data([0xFF, 0xD8, 0xFF, 0xE0]), width: 512, height: 384
        )
        let result = try makeRouter(library).handle(Request(
            token: testToken, op: .exportAsset, args: object([("id", .string("ASSET/1"))])
        ))
        XCTAssertEqual(field(result, "mime_type")?.stringValue, "image/jpeg")
        XCTAssertEqual(field(result, "bytes")?.intValue, 4)
        XCTAssertEqual(field(result, "width")?.intValue, 512)
        XCTAssertEqual(field(result, "image_base64")?.stringValue, Data([0xFF, 0xD8, 0xFF, 0xE0]).base64EncodedString())
    }

    func testExportPixelBounds() {
        for value in [PhotoLimits.minMaxPixels - 1, PhotoLimits.maxMaxPixels + 1] {
            let error = photoError(makeRouter(FakePhotoLibrary()), .exportAsset, object([
                ("id", .string("ASSET/1")), ("max_pixels", .number(Double(value))),
            ]))
            XCTAssertEqual(error?.code, .validation, "\(value)")
        }
    }

    func testCloudOnlyAssetIsReported() {
        let library = FakePhotoLibrary()
        library.failure = .assetNotLocal
        let error = photoError(makeRouter(library), .exportAsset, object([("id", .string("ASSET/1"))]))
        XCTAssertEqual(error?.code, .unavailable)
        XCTAssertEqual(error?.reason, ErrorReason.assetNotLocal)
    }

    func testUpdateNeedsOneFlag() {
        let error = photoError(makeRouter(FakePhotoLibrary()), .updateAsset, object([("id", .string("ASSET/1"))]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.missingField)
    }

    func testUpdateChangesTheFlag() throws {
        let library = FakePhotoLibrary()
        library.assets["ASSET/1"] = sampleAsset()
        let result = try makeRouter(library).handle(Request(
            token: testToken, op: .updateAsset,
            args: object([("id", .string("ASSET/1")), ("favorite", .bool(true))])
        ))
        XCTAssertEqual(field(result, "asset", "favorite")?.boolValue, true)
        XCTAssertEqual(library.count("updateFlags"), 1)
    }

    func testCreateAlbumChecksTheTitle() {
        let library = FakePhotoLibrary()
        let blank = photoError(makeRouter(library), .createAlbum, object([("title", .string("   "))]))
        XCTAssertEqual(blank?.code, .validation)
        let tooLong = String(repeating: "a", count: PhotoLimits.maxTitleBytes + 1)
        let error = photoError(makeRouter(library), .createAlbum, object([("title", .string(tooLong))]))
        XCTAssertEqual(error?.reason, ErrorReason.fieldTooLarge)
        XCTAssertEqual(library.count("createAlbum"), 0)
    }

    func testCreateAlbumReachesTheLibrary() throws {
        let result = try makeRouter(FakePhotoLibrary()).handle(Request(
            token: testToken, op: .createAlbum, args: object([("title", .string("Trips"))])
        ))
        XCTAssertEqual(field(result, "album", "title")?.stringValue, "Trips")
        // The album of the answer is the album that the library created, never
        // one that a title lookup finds.
        XCTAssertEqual(field(result, "album", "id")?.stringValue, "ALBUM/1")
    }

    func testAnUnconfirmedChangeAnswersTheTimeoutCode() {
        let cases: [(RequestOp, JSONObject)] = [
            (.createAlbum, object([("title", .string("Trips"))])),
            (.updateAsset, object([("id", .string("ASSET/1")), ("favorite", .bool(true))])),
            (.addToAlbum, object([("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1"))])),
            (.removeFromAlbum, object([("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1"))])),
            (.importAsset, importArgs()),
        ]
        for (op, args) in cases {
            let library = FakePhotoLibrary()
            library.failure = .unconfirmed
            let error = photoError(makeRouter(library), op, args)
            XCTAssertEqual(error?.code, .timeout, "\(op.rawValue)")
            XCTAssertEqual(error?.reason, ErrorReason.changeUnconfirmed, "\(op.rawValue)")
        }
    }

    func testAddToAlbumChecksBothIdentifiers() {
        let library = FakePhotoLibrary()
        let error = photoError(makeRouter(library), .addToAlbum, object([("id", .string("ASSET/1"))]))
        XCTAssertEqual(error?.reason, ErrorReason.missingField)
        XCTAssertEqual(library.count("addAsset"), 0)
    }

    func testAddToAlbumReportsTheAlbum() throws {
        let result = try makeRouter(FakePhotoLibrary()).handle(Request(
            token: testToken, op: .addToAlbum,
            args: object([("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1"))])
        ))
        XCTAssertEqual(field(result, "album", "count")?.intValue, 4)
    }

    func testMissingAlbumIsNotFound() {
        let library = FakePhotoLibrary()
        library.failure = .albumMissing
        let error = photoError(makeRouter(library), .addToAlbum, object([
            ("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1")),
        ]))
        XCTAssertEqual(error?.code, .notFound)
        XCTAssertEqual(error?.reason, ErrorReason.albumMissing)
    }

    /// The protocol contract names the reason of a failed PhotoKit call. The
    /// Go side pins the same value in photos.ReasonPhotoKitError.
    func testALibraryFailureNamesPhotoKit() {
        let library = FakePhotoLibrary()
        library.failure = .failed("the album does not allow changes")
        let error = photoError(makeRouter(library), .addToAlbum, object([
            ("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1")),
        ]))
        XCTAssertEqual(error?.code, .internalError)
        XCTAssertEqual(error?.reason, "photokit_error")
        XCTAssertEqual(error?.message, "the album does not allow changes")

        let other = FakePhotoLibrary()
        other.otherFailure = NSError(domain: "PHPhotosErrorDomain", code: 3300)
        let unknown = photoError(makeRouter(other), .listAlbums)
        XCTAssertEqual(unknown?.code, .internalError)
        XCTAssertEqual(unknown?.reason, "photokit_error")
        XCTAssertNotEqual(unknown?.reason, ErrorReason.eventKitError)
    }

    /// The Go client pins the same reason in photos.ReasonSharedAlbumReadOnly.
    func testASharedAlbumWriteIsAValidationError() {
        let library = FakePhotoLibrary()
        library.failure = .sharedAlbumReadOnly
        let error = photoError(makeRouter(library), .addToAlbum, object([
            ("id", .string("ASSET/1")), ("album_id", .string("SHARED/1")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, "shared_album_read_only")
        XCTAssertEqual(error?.reason, ErrorReason.sharedAlbumReadOnly)
        XCTAssertFalse((error?.message ?? "").isEmpty)
    }

    func testDriveOperationIsRefused() {
        let error = photoError(makeRouter(FakePhotoLibrary()), .listItems)
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.unknownOp)
    }
}
