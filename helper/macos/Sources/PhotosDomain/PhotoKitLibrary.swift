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
    /// PhotoKit calls of the album add path. Tests replace this seam.
    private let addBackend: any PhotoAddBackend

    public init(requestTimeout: TimeInterval = 8) {
        self.requestTimeout = requestTimeout
        self.addBackend = PhotoKitAddBackend(requestTimeout: requestTimeout)
    }

    init(requestTimeout: TimeInterval = 8, addBackend: any PhotoAddBackend) {
        self.requestTimeout = requestTimeout
        self.addBackend = addBackend
    }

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
        var collector = AlbumCollector(limit: limit, kind: kind)
        let types: [PHAssetCollectionType] = [.album, .smartAlbum]
        for type in types {
            let fetch = PHAssetCollection.fetchAssetCollections(with: type, subtype: .any, options: nil)
            fetch.enumerateObjects { collection, _, stop in
                guard !collector.isFull else {
                    stop.pointee = true
                    return
                }
                collector.offer(Self.album(collection))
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
        guard let asset = Self.asset(id: id) else { throw PhotoStoreError.assetMissing }
        try Self.beforeChange(abandoned)
        try performChanges {
            let request = PHAssetChangeRequest(for: asset)
            if let favorite { request.isFavorite = favorite }
            if let hidden { request.isHidden = hidden }
        }
        guard let updated = Self.asset(id: id) else { throw PhotoStoreError.assetMissing }
        return Self.record(updated, includeLocation: false)
    }

    public func createAlbum(title: String, abandoned: () -> Bool) throws -> PhotoAlbum {
        // The change request names the album that this call created, so a
        // second album with the same title can never answer for it.
        let box = PlaceholderBox()
        try Self.beforeChange(abandoned)
        try performChanges {
            let request = PHAssetCollectionChangeRequest.creationRequestForAssetCollection(withTitle: title)
            box.set(identifier: request.placeholderForCreatedAssetCollection.localIdentifier)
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
        guard addBackend.assetExists(id) else { throw PhotoStoreError.assetMissing }
        guard let target = addBackend.albumState(albumID) else {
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
        let backend = addBackend
        try Self.beforeChange(abandoned)
        try backend.performChanges {
            added.set(backend.addInChangeBlock(assetID: id, albumID: albumID))
        }
        guard added.value else {
            throw PhotoStoreError.failed("the album does not allow changes")
        }
        guard addBackend.isMember(assetID: id, albumID: albumID) else {
            throw PhotoStoreError.unconfirmed
        }
        // Read the album again so the count reflects the add.
        return addBackend.albumState(albumID)?.album ?? target.album
    }

    // MARK: - PhotoKit helpers

    /// The last step before a change request. A request that the server
    /// abandoned must not change the library: its caller already got a timeout.
    static func beforeChange(_ abandoned: () -> Bool) throws {
        guard !abandoned() else { throw PhotoStoreError.abandoned }
    }

    private func performChanges(_ changes: @escaping () -> Void) throws {
        let box = FailureBox()
        let done = DispatchSemaphore(value: 0)
        PHPhotoLibrary.shared().performChanges(changes) { success, error in
            box.set(success: success, error: error)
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

    private static func record(_ asset: PHAsset, includeLocation: Bool) -> PhotoAsset {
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

/// PhotoKit operations of the album add path. The protocol is internal so
/// tests inject a fake and never touch real photos.
protocol PhotoAddBackend: Sendable {
    func assetExists(_ id: String) -> Bool
    func albumState(_ id: String) -> (album: PhotoAlbum, allowsChanges: Bool)?
    func performChanges(_ changes: @escaping () -> Void) throws
    /// Returns false when PhotoKit makes no change request for the album.
    func addInChangeBlock(assetID: String, albumID: String) -> Bool
    /// Reads back whether the album contains the asset.
    func isMember(assetID: String, albumID: String) -> Bool
}

/// PhotoKit default of the album add backend.
struct PhotoKitAddBackend: PhotoAddBackend {
    let requestTimeout: TimeInterval

    func assetExists(_ id: String) -> Bool {
        guard !id.isEmpty else { return false }
        return PHAsset.fetchAssets(withLocalIdentifiers: [id], options: nil).firstObject != nil
    }

    func albumState(_ id: String) -> (album: PhotoAlbum, allowsChanges: Bool)? {
        guard let collection = Self.collection(id: id) else { return nil }
        return Self.state(of: collection)
    }

    /// The album and the add permission of one collection. The album comes
    /// from the shared mapping, so a shared album keeps its kind and the
    /// refusal of `addAsset` sees it.
    static func state(of collection: some AlbumSource) -> (album: PhotoAlbum, allowsChanges: Bool) {
        (PhotoKitLibrary.album(collection), collection.canPerform(.addContent))
    }

    func performChanges(_ changes: @escaping () -> Void) throws {
        let box = FailureBox()
        let done = DispatchSemaphore(value: 0)
        PHPhotoLibrary.shared().performChanges(changes) { success, error in
            box.set(success: success, error: error)
            done.signal()
        }
        guard done.wait(timeout: .now() + requestTimeout) == .success else {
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

    func isMember(assetID: String, albumID: String) -> Bool {
        guard let collection = Self.collection(id: albumID) else { return false }
        let options = PHFetchOptions()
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

/// Carries the identifier of the album that one change request created.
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
private final class FailureBox: @unchecked Sendable {
    private let lock = NSLock()
    private var message: String?

    func set(success: Bool, error: Error?) {
        lock.lock()
        defer { lock.unlock() }
        guard !success else { return }
        message = error?.localizedDescription ?? "Photos refused the change"
    }

    func failure() -> String? {
        lock.lock()
        defer { lock.unlock() }
        return message
    }
}
