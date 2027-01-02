import AppKit
import DomainSupport
import Foundation
import HelperCore
import Photos

/// PhotoKit implementation of `PhotoLibrary`. The helper reads metadata and a
/// bounded thumbnail with public API only. It never asks Photos to download a
/// full original: a cloud-only asset is reported, not fetched.
///
/// The class is `@unchecked Sendable` because PhotoKit is thread safe and every
/// mutable value that crosses a callback lives in a locked box.
public final class PhotoKitLibrary: PhotoLibrary, @unchecked Sendable {
    /// Bound of one asynchronous PhotoKit call. It stays below the helper work
    /// budget, so the helper answers before its client stops waiting.
    private let requestTimeout: TimeInterval
    /// Bound of one encoded JPEG.
    private let maxJPEGBytes = 128 * 1024
    /// PhotoKit calls of the writes. Tests replace this seam.
    private let changeBackend: any PhotoChangeBackend
    /// Private files of a video import. Nil: macOS has no per-user directory.
    private let importFiles: ImportFileStore?

    public init(requestTimeout: TimeInterval = 8) {
        self.requestTimeout = requestTimeout
        self.changeBackend = PhotoKitChangeBackend(requestTimeout: requestTimeout)
        self.importFiles = ImportFileStore.system()
    }

    init(
        requestTimeout: TimeInterval = 8,
        changeBackend: any PhotoChangeBackend,
        importFiles: ImportFileStore? = nil
    ) {
        self.requestTimeout = requestTimeout
        self.changeBackend = changeBackend
        self.importFiles = importFiles
    }

    public var holdsHelper: Bool { importFiles?.holdsHelper ?? false }

    // MARK: - Authorization

    public func authorizationStatus() -> PhotoAuthorization {
        Self.map(PHPhotoLibrary.authorizationStatus(for: .readWrite))
    }

    public func requestAccess(timeout: TimeInterval) -> PhotoAuthorization {
        let done = DispatchSemaphore(value: 0)
        PHPhotoLibrary.requestAuthorization(for: .readWrite) { _ in
            done.signal()
        }
        _ = done.wait(timeout: .now() + timeout)
        return authorizationStatus()
    }

    // MARK: - Reads

    public func albums(limit: Int, kind: PhotoAlbum.Kind?) throws -> [PhotoAlbum] {
        Self.collectAlbums(limit: limit, kind: kind) { type, visit in
            let fetch = PHAssetCollection.fetchAssetCollections(with: type, subtype: .any, options: nil)
            // enumerateObjects ends before it returns, so `visit` never escapes.
            withoutActuallyEscaping(visit) { visit in
                fetch.enumerateObjects { collection, _, stop in
                    if !visit(collection) { stop.pointee = true }
                }
            }
        }
    }

    /// The collection types of a listing, in listing order: user albums first.
    static let albumTypes: [PHAssetCollectionType] = [.album, .smartAlbum]

    /// Walks the types in `albumTypes` order. `enumerate` calls `visit` once
    /// per collection of one type and stops when `visit` answers false, which
    /// it does once the collector is full. PhotoKit supplies `enumerate`, and
    /// the tests supply a fake, so the order and the stop run without a fetch.
    static func collectAlbums(
        limit: Int,
        kind: PhotoAlbum.Kind?,
        enumerate: (PHAssetCollectionType, (any AlbumSource) -> Bool) -> Void
    ) -> [PhotoAlbum] {
        var collector = AlbumCollector(limit: limit, kind: kind)
        for type in albumTypes {
            enumerate(type) { collection in
                guard !collector.isFull else { return false }
                collector.offer(album(collection))
                return true
            }
        }
        return collector.rows
    }

    public func assets(_ query: PhotoQuery) throws -> PhotoSearchResult {
        let options = PHFetchOptions()
        options.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: false)]
        var predicates: [NSPredicate] = []
        if let from = query.from {
            predicates.append(NSPredicate(format: "creationDate >= %@", from as NSDate))
        }
        if let to = query.to {
            predicates.append(NSPredicate(format: "creationDate <= %@", to as NSDate))
        }
        switch query.mediaType {
        case .some(.image):
            predicates.append(NSPredicate(format: "mediaType == %d", PHAssetMediaType.image.rawValue))
        case .some(.video):
            predicates.append(NSPredicate(format: "mediaType == %d", PHAssetMediaType.video.rawValue))
        case .some(.other):
            predicates.append(NSPredicate(
                format: "mediaType == %d",
                PHAssetMediaType.unknown.rawValue
            ))
        case .none:
            break
        }
        if let favorite = query.favorite {
            predicates.append(NSPredicate(format: "favorite == %@", NSNumber(value: favorite)))
        }
        if !predicates.isEmpty {
            options.predicate = NSCompoundPredicate(andPredicateWithSubpredicates: predicates)
        }

        let fetch: PHFetchResult<PHAsset>
        if let albumID = query.albumID {
            guard let collection = Self.collection(id: albumID) else {
                throw PhotoStoreError.albumMissing
            }
            fetch = PHAsset.fetchAssets(in: collection, options: options)
        } else {
            fetch = PHAsset.fetchAssets(with: options)
        }

        let total = fetch.count
        guard query.offset < total else {
            return PhotoSearchResult(assets: [], truncated: false, nextOffset: nil)
        }
        let end = min(total, query.offset + query.limit)
        var rows: [PhotoAsset] = []
        rows.reserveCapacity(end - query.offset)
        for index in query.offset..<end {
            rows.append(Self.record(fetch.object(at: index), includeLocation: query.includeLocation))
        }
        let truncated = end < total
        return PhotoSearchResult(assets: rows, truncated: truncated, nextOffset: truncated ? end : nil)
    }

    public func asset(id: String, includeLocation: Bool) throws -> PhotoAsset {
        guard let asset = Self.asset(id: id) else { throw PhotoStoreError.assetMissing }
        return Self.record(asset, includeLocation: includeLocation)
    }

    public func jpeg(id: String, maxPixels: Int) throws -> PhotoExport {
        guard let asset = Self.asset(id: id) else { throw PhotoStoreError.assetMissing }
        guard asset.mediaType == .image else { throw PhotoStoreError.notAnImage }
        let options = PHImageRequestOptions()
        options.deliveryMode = .highQualityFormat
        options.resizeMode = .exact
        options.version = .current
        options.isSynchronous = false
        // A cloud-only asset stays in the cloud: the helper never downloads a
        // full original for a thumbnail.
        options.isNetworkAccessAllowed = false

        let box = ImageBox()
        let done = DispatchSemaphore(value: 0)
        PHImageManager.default().requestImage(
            for: asset,
            targetSize: CGSize(width: maxPixels, height: maxPixels),
            contentMode: .aspectFit,
            options: options
        ) { image, info in
            box.set(image: image, info: info)
            done.signal()
        }

        let deadline = Date().addingTimeInterval(requestTimeout)
        var outcome: (image: NSImage?, info: [AnyHashable: Any]?)?
        while true {
            let remaining = deadline.timeIntervalSinceNow
            guard remaining > 0 else { break }
            guard done.wait(timeout: .now() + remaining) == .success else { break }
            let value = box.take()
            if let info = value.info, (info[PHImageResultIsDegradedKey] as? Bool) == true {
                continue
            }
            outcome = value
            break
        }
        guard let outcome else {
            throw PhotoStoreError.failed("the thumbnail request did not finish in time")
        }
        if let info = outcome.info {
            if (info[PHImageResultIsInCloudKey] as? Bool) == true {
                throw PhotoStoreError.assetNotLocal
            }
            if info[PHImageErrorKey] != nil {
                throw PhotoStoreError.failed("Photos refused the thumbnail request")
            }
        }
        guard let image = outcome.image else {
            throw PhotoStoreError.assetNotLocal
        }
        guard let encoded = Self.encode(image, quality: 0.6) else {
            throw PhotoStoreError.failed("the thumbnail could not be encoded")
        }
        var jpeg = encoded
        if encoded.jpeg.count > maxJPEGBytes {
            guard let smaller = Self.encode(image, quality: 0.35), smaller.jpeg.count <= maxJPEGBytes else {
                throw PhotoStoreError.tooLarge
            }
            jpeg = smaller
        }
        let record = Self.record(asset, includeLocation: false)
        return PhotoExport(asset: record, jpeg: jpeg.jpeg, width: jpeg.width, height: jpeg.height)
    }

    // MARK: - Writes

    public func updateFlags(id: String, favorite: Bool?, hidden: Bool?, abandoned: () -> Bool) throws -> PhotoAsset {
        guard favorite != nil || hidden != nil else {
            throw PhotoStoreError.failed("no flag to change")
        }
        guard changeBackend.assetExists(id) else { throw PhotoStoreError.assetMissing }
        let backend = changeBackend
        let changed = ChangeFlag()
        try Self.beforeChange(abandoned)
        try backend.performChanges {
            changed.set(backend.setFlagsInChangeBlock(assetID: id, favorite: favorite, hidden: hidden))
        }
        // The asset vanished between the read and the change block.
        guard changed.value else { throw PhotoStoreError.assetMissing }
        guard let updated = Self.asset(id: id) else { throw PhotoStoreError.assetMissing }
        return Self.record(updated, includeLocation: false)
    }

    public func createAlbum(title: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        // The change request names the album that this call created, so a
        // second album with the same title can never answer for it.
        let box = PlaceholderBox()
        let backend = changeBackend
        try Self.beforeChange(abandoned)
        try backend.performChanges {
            if let identifier = backend.createAlbumInChangeBlock(title: title) {
                box.set(identifier: identifier)
            }
        }
        guard let identifier = box.identifier else {
            throw PhotoStoreError.unconfirmed
        }
        guard let collection = Self.collection(id: identifier) else {
            // The change was accepted, so the album can exist. The caller reads
            // the albums again instead of creating a second one.
            throw PhotoStoreError.unconfirmed
        }
        return Self.album(collection)
    }

    public func addAsset(id: String, toAlbum albumID: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        guard changeBackend.assetExists(id) else { throw PhotoStoreError.assetMissing }
        guard let target = changeBackend.albumState(albumID) else {
            throw PhotoStoreError.albumMissing
        }
        // A shared album refuses before any change request, and before the
        // canPerform answer, so the caller gets a reason that names the case.
        guard target.album.kind != .sharedAlbum else {
            throw PhotoStoreError.sharedAlbumReadOnly
        }
        guard target.allowsChanges else {
            throw PhotoStoreError.failed("the album does not allow changes")
        }
        let added = ChangeFlag()
        let backend = changeBackend
        try Self.beforeChange(abandoned)
        try backend.performChanges {
            added.set(backend.addInChangeBlock(assetID: id, albumID: albumID))
        }
        guard added.value else {
            throw PhotoStoreError.failed("the album does not allow changes")
        }
        guard changeBackend.isMember(assetID: id, albumID: albumID) else {
            throw PhotoStoreError.unconfirmed
        }
        // Read the album again so the count reflects the add.
        return changeBackend.albumState(albumID)?.album ?? target.album
    }

    public func removeAsset(id: String, fromAlbum albumID: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        let backend = changeBackend
        let album = try Self.personalAlbum(backend, albumID, for: .removeContent)
        guard backend.assetExists(id) else { throw PhotoStoreError.assetMissing }
        // The wanted state already holds, so no change request runs.
        guard backend.isMember(assetID: id, albumID: albumID) else { return album }
        let refusal = RefusalBox()
        try Self.beforeChange(abandoned)
        try backend.performChanges {
            refusal.capture {
                _ = try Self.personalAlbum(backend, albumID, for: .removeContent)
                guard backend.removeInChangeBlock(assetID: id, albumID: albumID) else {
                    throw PhotoStoreError.albumNotEditable
                }
            }
        }
        if let error = refusal.error { throw error }
        // An album that is gone holds no asset either, so the album state is
        // part of the confirmation. The asset must still be in the library.
        guard let after = backend.albumState(albumID, for: .removeContent),
              !backend.isMember(assetID: id, albumID: albumID),
              backend.assetExists(id) else {
            throw PhotoStoreError.unconfirmed
        }
        return after.album
    }

    public func importMedia(_ item: PhotoImport, abandoned: () -> Bool) throws -> PhotoImportResult {
        let backend = changeBackend
        if let albumID = item.albumID {
            _ = try Self.personalAlbum(backend, albumID, for: .addContent)
        }
        var file: ImportFile?
        // After the dispatch, PhotoKit owns the file until it reports the end
        // of the change, which can be after the wait below.
        var dispatched = false
        defer { if !dispatched { file?.remove() } }
        if item.type.mediaType == .video {
            guard let importFiles else {
                throw PhotoStoreError.failed("macOS reports no private temporary directory")
            }
            let created = try importFiles.create(item.data, fileExtension: item.type.fileExtension)
            file = created
            try MediaCheck.video(item.data, at: created.url, type: item.type)
        } else {
            try MediaCheck.image(item.data, type: item.type)
        }

        let refusal = RefusalBox()
        let placeholder = PlaceholderBox()
        let source = file
        try Self.beforeChange(abandoned)
        dispatched = true
        try backend.performChanges({
            refusal.capture {
                // Without this check, an album that is gone leaves the asset
                // in the library, outside every album.
                if let albumID = item.albumID {
                    _ = try Self.personalAlbum(backend, albumID, for: .addContent)
                }
                switch backend.importInChangeBlock(item, file: source?.url) {
                case .refused: throw PhotoStoreError.albumNotEditable
                // Without a placeholder, no read-back can prove the import,
                // and the guard below reports it as unconfirmed.
                case .requested(let identifier?): placeholder.set(identifier: identifier)
                case .requested(nil): break
                }
            }
        }, finished: { source?.remove() })
        if let error = refusal.error { throw error }

        guard let identifier = placeholder.identifier,
              let asset = backend.assetRecord(identifier),
              asset.mediaType == item.type.mediaType else {
            throw PhotoStoreError.unconfirmed
        }
        guard let albumID = item.albumID else { return PhotoImportResult(asset: asset, album: nil) }
        guard backend.isMember(assetID: identifier, albumID: albumID),
              let after = backend.albumState(albumID, for: .addContent) else {
            throw PhotoStoreError.unconfirmed
        }
        return PhotoImportResult(asset: asset, album: after.album)
    }

    /// The album of a removal or an import: a personal album that allows the
    /// operation. It runs before the change request and again in the change
    /// block. PhotoKit makes a change request for a smart or a shared album
    /// too, so a nil request is not a sufficient guard.
    private static func personalAlbum(
        _ backend: any PhotoChangeBackend,
        _ id: String,
        for operation: PHCollectionEditOperation
    ) throws -> PhotoAlbum {
        guard let state = backend.albumState(id, for: operation) else { throw PhotoStoreError.albumMissing }
        guard state.album.kind != .sharedAlbum else { throw PhotoStoreError.sharedAlbumReadOnly }
        guard state.album.kind == .album, state.allowsChanges else { throw PhotoStoreError.albumNotEditable }
        return state.album
    }

    // MARK: - PhotoKit helpers

    /// The last step before a change request. A request that the server
    /// abandoned must not change the library: its caller already got a timeout.
    static func beforeChange(_ abandoned: () -> Bool) throws {
        guard !abandoned() else { throw PhotoStoreError.abandoned }
    }

    private static func asset(id: String) -> PHAsset? {
        guard !id.isEmpty else { return nil }
        return PHAsset.fetchAssets(withLocalIdentifiers: [id], options: nil).firstObject
    }

    private static func collection(id: String) -> PHAssetCollection? {
        guard !id.isEmpty else { return nil }
        return PHAssetCollection.fetchAssetCollections(
            withLocalIdentifiers: [id],
            options: nil
        ).firstObject
    }

    /// Maps a collection to its public kind. PhotoKit reports an iCloud Shared
    /// Album as a user album with the subtype albumCloudShared.
    static func kind(type: PHAssetCollectionType, subtype: PHAssetCollectionSubtype) -> PhotoAlbum.Kind {
        if type == .smartAlbum { return .smartAlbum }
        return subtype == .albumCloudShared ? .sharedAlbum : .album
    }

    static func album(_ collection: some AlbumSource) -> PhotoAlbum {
        let estimated = collection.estimatedAssetCount
        return PhotoAlbum(
            id: collection.localIdentifier,
            title: collection.localizedTitle ?? "",
            kind: kind(type: collection.assetCollectionType, subtype: collection.assetCollectionSubtype),
            count: estimated == NSNotFound ? nil : estimated
        )
    }

    static func record(_ asset: PHAsset, includeLocation: Bool) -> PhotoAsset {
        var latitude: Double?
        var longitude: Double?
        if includeLocation, let location = asset.location {
            latitude = location.coordinate.latitude
            longitude = location.coordinate.longitude
        }
        return PhotoAsset(
            id: asset.localIdentifier,
            createdAt: asset.creationDate,
            modifiedAt: asset.modificationDate,
            mediaType: map(asset.mediaType),
            favorite: asset.isFavorite,
            hidden: asset.isHidden,
            width: asset.pixelWidth,
            height: asset.pixelHeight,
            durationSeconds: asset.mediaType == .video ? asset.duration : nil,
            latitude: latitude,
            longitude: longitude
        )
    }

    private static func map(_ type: PHAssetMediaType) -> PhotoMediaType {
        switch type {
        case .image: return .image
        case .video: return .video
        default: return .other
        }
    }

    static func map(_ status: PHAuthorizationStatus) -> PhotoAuthorization {
        switch status {
        case .authorized: return .fullAccess
        case .limited: return .limited
        case .denied: return .denied
        case .restricted: return .restricted
        case .notDetermined: return .notDetermined
        @unknown default: return .notDetermined
        }
    }

    /// Encodes one image as JPEG and reports its pixel size.
    private static func encode(_ image: NSImage, quality: Double) -> (jpeg: Data, width: Int, height: Int)? {
        guard let tiff = image.tiffRepresentation, let bitmap = NSBitmapImageRep(data: tiff) else {
            return nil
        }
        guard let data = bitmap.representation(using: .jpeg, properties: [.compressionFactor: quality]) else {
            return nil
        }
        return (data, bitmap.pixelsWide, bitmap.pixelsHigh)
    }
}

/// The properties of an album collection that the helper reads. PHAssetCollection
/// conforms, and tests use a stand-in, so the mapping from a collection to an
/// album runs without a PhotoKit fetch.
protocol AlbumSource {
    var localIdentifier: String { get }
    var localizedTitle: String? { get }
    var assetCollectionType: PHAssetCollectionType { get }
    var assetCollectionSubtype: PHAssetCollectionSubtype { get }
    var estimatedAssetCount: Int { get }
    func canPerform(_ editOperation: PHCollectionEditOperation) -> Bool
}

extension PHAssetCollection: AlbumSource {}

/// PhotoKit operations of the Photos writes: the flags of an asset, a new
/// album, an album add or removal, and an import. Every change request of the library goes
/// through `performChanges`, so a test sees each request and the order of the
/// abandon check. The protocol is internal so tests inject a fake and never
/// touch real photos.
protocol PhotoChangeBackend: Sendable {
    func assetExists(_ id: String) -> Bool
    /// The album, and whether PhotoKit allows `operation` on it.
    func albumState(_ id: String, for operation: PHCollectionEditOperation) -> (album: PhotoAlbum, allowsChanges: Bool)?
    /// Runs `changes` as one change request. `finished` runs when PhotoKit
    /// reports the end of the change, also after this call stopped waiting.
    func performChanges(_ changes: @escaping () -> Void, finished: @escaping @Sendable () -> Void) throws
    /// Returns false when PhotoKit makes no change request for the album.
    func addInChangeBlock(assetID: String, albumID: String) -> Bool
    /// Reads back whether the album contains the asset.
    func isMember(assetID: String, albumID: String) -> Bool
    /// Sets the flags in the change block. Returns false when the asset is gone.
    func setFlagsInChangeBlock(assetID: String, favorite: Bool?, hidden: Bool?) -> Bool
    /// Requests a new album in the change block and returns its placeholder identifier.
    func createAlbumInChangeBlock(title: String) -> String?
    /// Returns false when PhotoKit makes no change request for the album.
    func removeInChangeBlock(assetID: String, albumID: String) -> Bool
    /// Requests the new asset. A video comes from `file`. Returns `refused`,
    /// and requests nothing, when the item names an album that PhotoKit makes
    /// no change request for.
    func importInChangeBlock(_ item: PhotoImport, file: URL?) -> PhotoImportRequest
    /// Reads back one asset, without its location.
    func assetRecord(_ id: String) -> PhotoAsset?
}

extension PhotoChangeBackend {
    func albumState(_ id: String) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        albumState(id, for: .addContent)
    }

    func performChanges(_ changes: @escaping () -> Void) throws {
        try performChanges(changes, finished: {})
    }
}

/// PhotoKit default of the change backend.
struct PhotoKitChangeBackend: PhotoChangeBackend {
    let requestTimeout: TimeInterval

    func assetExists(_ id: String) -> Bool {
        guard !id.isEmpty else { return false }
        return PHAsset.fetchAssets(withLocalIdentifiers: [id], options: nil).firstObject != nil
    }

    func albumState(_ id: String, for operation: PHCollectionEditOperation) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        Self.albumState(id: id, for: operation, find: Self.collection(id:))
    }

    /// The state of the collection that `find` returns, built by `state(of:)`.
    /// PhotoKit supplies `find`, and the tests supply a fake collection, so a
    /// state built another way fails a test. The real fetch stays a live check.
    static func albumState<Collection: AlbumSource>(
        id: String,
        for operation: PHCollectionEditOperation = .addContent,
        find: (String) -> Collection?
    ) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        guard let collection = find(id) else { return nil }
        return state(of: collection, for: operation)
    }

    /// The album and the permission for one operation. The album comes
    /// from the shared mapping, so a shared album keeps its kind and the
    /// refusal of `addAsset` sees it.
    static func state(
        of collection: some AlbumSource,
        for operation: PHCollectionEditOperation = .addContent
    ) -> (album: PhotoAlbum, allowsChanges: Bool) {
        (PhotoKitLibrary.album(collection), collection.canPerform(operation))
    }

    func performChanges(_ changes: @escaping () -> Void, finished: @escaping @Sendable () -> Void) throws {
        let box = FailureBox()
        let done = DispatchSemaphore(value: 0)
        PHPhotoLibrary.shared().performChanges(changes) { success, error in
            box.set(success: success, error: error)
            finished()
            done.signal()
        }
        guard done.wait(timeout: .now() + requestTimeout) == .success else {
            // PhotoKit cannot cancel a change that it accepted, so the change
            // can still commit. The caller must read back before any retry.
            throw PhotoStoreError.unconfirmed
        }
        if let message = box.failure() {
            throw PhotoStoreError.failed(message)
        }
    }

    func addInChangeBlock(assetID: String, albumID: String) -> Bool {
        guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [assetID], options: nil).firstObject,
              let collection = Self.collection(id: albumID),
              let request = PHAssetCollectionChangeRequest(for: collection) else {
            return false
        }
        request.addAssets([asset] as NSArray)
        return true
    }

    func removeInChangeBlock(assetID: String, albumID: String) -> Bool {
        guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [assetID], options: nil).firstObject,
              let collection = Self.collection(id: albumID),
              let request = PHAssetCollectionChangeRequest(for: collection) else {
            return false
        }
        // removeAssets takes the asset out of the album only. The request
        // that deletes from the library is PHAssetChangeRequest.deleteAssets.
        request.removeAssets([asset] as NSArray)
        return true
    }

    func importInChangeBlock(_ item: PhotoImport, file: URL?) -> PhotoImportRequest {
        var album: PHAssetCollectionChangeRequest?
        if let albumID = item.albumID {
            guard let collection = Self.collection(id: albumID),
                  let request = PHAssetCollectionChangeRequest(for: collection) else {
                return .refused
            }
            album = request
        }
        let options = PHAssetResourceCreationOptions()
        options.originalFilename = item.filename
        options.uniformTypeIdentifier = item.type.uniformType
        let request = PHAssetCreationRequest.forAsset()
        if let file {
            request.addResource(with: .video, fileURL: file, options: options)
        } else {
            request.addResource(with: .photo, data: item.data, options: options)
        }
        guard let placeholder = request.placeholderForCreatedAsset else { return .requested(placeholder: nil) }
        album?.addAssets([placeholder] as NSArray)
        return .requested(placeholder: placeholder.localIdentifier)
    }

    func assetRecord(_ id: String) -> PhotoAsset? {
        PHAsset.fetchAssets(withLocalIdentifiers: [id], options: nil).firstObject
            .map { PhotoKitLibrary.record($0, includeLocation: false) }
    }

    func setFlagsInChangeBlock(assetID: String, favorite: Bool?, hidden: Bool?) -> Bool {
        guard let asset = PHAsset.fetchAssets(withLocalIdentifiers: [assetID], options: nil).firstObject else {
            return false
        }
        let request = PHAssetChangeRequest(for: asset)
        if let favorite { request.isFavorite = favorite }
        if let hidden { request.isHidden = hidden }
        return true
    }

    func createAlbumInChangeBlock(title: String) -> String? {
        PHAssetCollectionChangeRequest.creationRequestForAssetCollection(withTitle: title)
            .placeholderForCreatedAssetCollection.localIdentifier
    }

    func isMember(assetID: String, albumID: String) -> Bool {
        guard let collection = Self.collection(id: albumID) else { return false }
        let options = PHFetchOptions()
        // Ask for a hidden member too, so a removal cannot report success for
        // an asset that became hidden. While macOS locks the Hidden album, it
        // returns no hidden asset to an app, also with this option.
        options.includeHiddenAssets = true
        options.predicate = NSPredicate(format: "localIdentifier == %@", assetID)
        return PHAsset.fetchAssets(in: collection, options: options).count > 0
    }

    private static func collection(id: String) -> PHAssetCollection? {
        guard !id.isEmpty else { return nil }
        return PHAssetCollection.fetchAssetCollections(
            withLocalIdentifiers: [id],
            options: nil
        ).firstObject
    }
}

/// Carries the change-block outcome across the change callback.
private final class ChangeFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var flag = false

    func set(_ value: Bool) {
        lock.lock()
        flag = value
        lock.unlock()
    }

    var value: Bool {
        lock.lock()
        defer { lock.unlock() }
        return flag
    }
}

/// Carries the refusal of a change block across the change callback. A block
/// that refuses requests no change.
private final class RefusalBox: @unchecked Sendable {
    private let lock = NSLock()
    private var refusal: PhotoStoreError?

    func capture(_ body: () throws -> Void) {
        do {
            try body()
        } catch {
            lock.lock()
            refusal = error as? PhotoStoreError ?? .failed("Photos refused the change")
            lock.unlock()
        }
    }

    var error: PhotoStoreError? {
        lock.lock()
        defer { lock.unlock() }
        return refusal
    }
}

/// Carries one thumbnail result across a PhotoKit callback.
private final class ImageBox: @unchecked Sendable {
    private let lock = NSLock()
    private var image: NSImage?
    private var info: [AnyHashable: Any]?
    private var pending = false

    func set(image: NSImage?, info: [AnyHashable: Any]?) {
        lock.lock()
        self.image = image
        self.info = info
        pending = true
        lock.unlock()
    }

    func take() -> (image: NSImage?, info: [AnyHashable: Any]?) {
        lock.lock()
        defer { lock.unlock() }
        guard pending else { return (nil, nil) }
        pending = false
        return (image, info)
    }
}

/// Carries the identifier of the album or asset that one change request created.
private final class PlaceholderBox: @unchecked Sendable {
    private let lock = NSLock()
    private var value: String?

    func set(identifier: String) {
        lock.lock()
        value = identifier
        lock.unlock()
    }

    var identifier: String? {
        lock.lock()
        defer { lock.unlock() }
        return value
    }
}

/// Carries the outcome of one library change across a PhotoKit callback.
final class FailureBox: @unchecked Sendable {
    private let lock = NSLock()
    private var message: String?

    func set(success: Bool, error: Error?) {
        lock.lock()
        defer { lock.unlock() }
        guard !success else { return }
        message = Self.text(error)
    }

    /// The text that the caller sees. The description of an error can name the
    /// file of an import, so only the domain and the code leave the helper.
    private static func text(_ error: Error?) -> String {
        guard let error = error as NSError? else { return "Photos refused the change" }
        return "Photos refused the change (\(error.domain) \(error.code))"
    }

    func failure() -> String? {
        lock.lock()
        defer { lock.unlock() }
        return message
    }
}
