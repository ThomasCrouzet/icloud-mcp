import AVFoundation
import Foundation
import ImageIO
import Photos
import XCTest
@testable import DomainSupport
@testable import HelperCore
@testable import PhotosDomain

/// Valid arguments of one import. The fake library does not read the content.
func importArgs(_ changes: [(String, JSONValue)] = []) -> JSONObject {
    var args = object([
        ("data", .string("AAAA")), ("filename", .string("a.jpg")), ("content_type", .string("image/jpeg")),
        ("album_id", .string("ALBUM/1")),
    ])
    for (key, value) in changes { args[key] = value }
    return args
}

/// Synthetic media, made by the system encoders at run time.
private enum Media {
    static func image(_ type: PhotoImportType, width: Int = 64, height: Int = 48, bits: Int = 8) throws -> Data {
        let context = try XCTUnwrap(CGContext(
            data: nil, width: width, height: height, bitsPerComponent: bits, bytesPerRow: 0,
            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue
        ))
        for column in stride(from: 0, to: min(width, 512), by: 4) {
            context.setFillColor(red: CGFloat(column % 97) / 97, green: CGFloat(column % 31) / 31, blue: 0.4, alpha: 1)
            context.fill(CGRect(x: column, y: column % 7, width: 4, height: height))
        }
        let data = NSMutableData()
        let target = try XCTUnwrap(CGImageDestinationCreateWithData(data, type.uniformType as CFString, 1, nil))
        CGImageDestinationAddImage(target, try XCTUnwrap(context.makeImage()), nil)
        XCTAssertTrue(CGImageDestinationFinalize(target))
        return data as Data
    }

    /// A movie of 10 frames, or a movie with an audio track only.
    static func movie(_ type: PhotoImportType, audioOnly: Bool = false, indexFirst: Bool = false) throws -> Data {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: url) }
        let writer = try AVAssetWriter(outputURL: url, fileType: type == .mp4 ? .mp4 : .mov)
        writer.shouldOptimizeForNetworkUse = indexFirst
        let input: AVAssetWriterInput
        var adaptor: AVAssetWriterInputPixelBufferAdaptor?
        if audioOnly {
            input = AVAssetWriterInput(mediaType: .audio, outputSettings: [
                AVFormatIDKey: kAudioFormatMPEG4AAC, AVSampleRateKey: 44_100, AVNumberOfChannelsKey: 1,
            ])
        } else {
            input = AVAssetWriterInput(mediaType: .video, outputSettings: [
                AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: 64, AVVideoHeightKey: 48,
            ])
            adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: nil)
        }
        writer.add(input)
        XCTAssertTrue(writer.startWriting())
        writer.startSession(atSourceTime: .zero)
        for frame in 0..<10 {
            while !input.isReadyForMoreMediaData { Thread.sleep(forTimeInterval: 0.002) }
            if let adaptor {
                var buffer: CVPixelBuffer?
                CVPixelBufferCreate(nil, 64, 48, kCVPixelFormatType_32BGRA, nil, &buffer)
                adaptor.append(try XCTUnwrap(buffer), withPresentationTime: CMTime(value: CMTimeValue(frame), timescale: 10))
            } else {
                input.append(try silence(at: frame))
            }
        }
        input.markAsFinished()
        let done = DispatchSemaphore(value: 0)
        writer.finishWriting { done.signal() }
        done.wait()
        XCTAssertEqual(writer.status, .completed, "\(String(describing: writer.error))")
        return try Data(contentsOf: url)
    }

    private static func silence(at index: Int) throws -> CMSampleBuffer {
        let frames = 4_410
        let format = try XCTUnwrap(AVAudioFormat(
            commonFormat: .pcmFormatInt16, sampleRate: 44_100, channels: 1, interleaved: true
        ))
        let buffer = try XCTUnwrap(AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(frames)))
        buffer.frameLength = AVAudioFrameCount(frames)
        var sample: CMSampleBuffer?
        var timing = CMSampleTimingInfo(
            duration: CMTime(value: 1, timescale: 44_100),
            presentationTimeStamp: CMTime(value: CMTimeValue(index * frames), timescale: 44_100),
            decodeTimeStamp: .invalid
        )
        CMSampleBufferCreate(
            allocator: nil, dataBuffer: nil, dataReady: false, makeDataReadyCallback: nil, refcon: nil,
            formatDescription: format.formatDescription, sampleCount: frames, sampleTimingEntryCount: 1,
            sampleTimingArray: &timing, sampleSizeEntryCount: 0, sampleSizeArray: nil, sampleBufferOut: &sample
        )
        let result = try XCTUnwrap(sample)
        CMSampleBufferSetDataBufferFromAudioBufferList(
            result, blockBufferAllocator: nil, blockBufferMemoryAllocator: nil, flags: 0,
            bufferList: buffer.audioBufferList
        )
        return result
    }
}

/// A private store in a new directory of one test.
private func makeStore(_ test: XCTestCase, maxHold: TimeInterval = ImportFileStore.maxHoldSeconds) -> ImportFileStore {
    let path = FileManager.default.temporaryDirectory.appendingPathComponent("photos-\(UUID().uuidString)").path
    test.addTeardownBlock { try? FileManager.default.removeItem(atPath: path) }
    return ImportFileStore(directory: path, maxHold: maxHold)
}

private func files(_ store: ImportFileStore) -> [String] {
    (try? FileManager.default.contentsOfDirectory(atPath: store.directory)) ?? []
}

private func mode(_ path: String) throws -> Int {
    try XCTUnwrap(FileManager.default.attributesOfItem(atPath: path)[.posixPermissions] as? Int)
}

final class MediaCheckTests: XCTestCase {
    private let images: [PhotoImportType] = [.jpeg, .heic, .png]

    private func assertInvalid(_ label: String, _ body: () throws -> Void, line: UInt = #line) {
        XCTAssertThrowsError(try body(), label, line: line) { error in
            guard case .invalidMedia = error as? PhotoStoreError else {
                return XCTFail("\(label): \(error)", line: line)
            }
        }
    }

    private func check(_ data: Data, _ type: PhotoImportType) throws {
        let file = try makeStore(self).create(data, fileExtension: type.fileExtension)
        defer { file.remove() }
        // A test host under load can need more than the production bound.
        try MediaCheck.video(data, at: file.url, type: type, timeout: 20)
    }

    func testACompleteImageOfEachTypePasses() throws {
        for type in images {
            XCTAssertNoThrow(try MediaCheck.image(Media.image(type), type: type), type.rawValue)
        }
    }

    /// ImageIO decodes a cut PNG and a cut HEIC without an error, and a JPEG
    /// that lost its last bytes too. Every cut must be refused.
    func testATruncatedImageOfEachTypeIsRefused() throws {
        for type in images {
            let data = try Media.image(type)
            for count in [data.count / 3, data.count * 2 / 3, data.count - 12, data.count - 2, data.count - 1] {
                assertInvalid("\(type.rawValue) cut to \(count) of \(data.count)") {
                    try MediaCheck.image(data.prefix(count), type: type)
                }
            }
        }
    }

    /// The end marker is present, but a part of the scan is missing. Only the status
    /// after the full decode shows it.
    func testAJPEGWithADamagedScanIsRefused() throws {
        let data = try Media.image(.jpeg, width: 640, height: 480)
        let damaged = data.prefix(data.count * 2 / 3) + Data([0xFF, 0xD9])
        XCTAssertTrue(MediaCheck.isComplete(damaged, type: .jpeg))
        assertInvalid("damaged scan") { try MediaCheck.image(damaged, type: .jpeg) }
    }

    func testAJPEGWithDataAfterItsEndPasses() throws {
        XCTAssertNoThrow(try MediaCheck.image(Media.image(.jpeg) + Data(repeating: 65, count: 64), type: .jpeg))
    }

    func testTheDeclaredImageTypeMustMatchTheContent() throws {
        let data = try Media.image(.png)
        assertInvalid("png as jpeg") { try MediaCheck.image(data, type: .jpeg) }
        assertInvalid("text") { try MediaCheck.image(Data("not an image".utf8), type: .jpeg) }
        assertInvalid("empty") { try MediaCheck.image(Data(), type: .png) }
    }

    /// A few colors make a small PNG and a large bitmap. With 16 bits per
    /// component, half of the pixels reach the bound.
    func testAnImageAboveTheDecodedBoundIsRefusedBeforeTheDecode() throws {
        for (width, height, bits) in [(8_000, 7_000, 8), (5_100, 5_000, 16)] {
            let data = try Media.image(.png, width: width, height: height, bits: bits)
            XCTAssertLessThan(data.count, PhotoLimits.maxImportBytes)
            XCTAssertThrowsError(try MediaCheck.image(data, type: .png), "\(bits) bits") { error in
                XCTAssertEqual(
                    error as? PhotoStoreError, .invalidMedia("the decoded image is larger than 200000000 bytes")
                )
            }
        }
    }

    func testA48MegapixelPhotoPasses() throws {
        let data = try Media.image(.png, width: 8_064, height: 6_048)
        XCTAssertLessThan(data.count, PhotoLimits.maxImportBytes)
        XCTAssertNoThrow(try MediaCheck.image(data, type: .png))
        XCTAssertEqual(MediaCheck.decodedBytes(width: 8_064, height: 6_048, depth: 8), 195_084_288)
    }

    func testTheDecodedSizeFollowsTheDepth() {
        for (depth, bytes) in [(1, 4), (8, 4), (10, 8), (16, 8), (32, 16)] {
            XCTAssertEqual(MediaCheck.decodedBytes(width: 10, height: 10, depth: depth), 100 * bytes, "\(depth)")
        }
        XCTAssertEqual(MediaCheck.decodedBytes(width: 10, height: 10, depth: nil), 1_600, "the deepest component")
        XCTAssertNil(MediaCheck.decodedBytes(width: .max, height: 2, depth: 8))
        XCTAssertNil(MediaCheck.decodedBytes(width: .max / 2, height: 1, depth: 8))
    }

    /// The bitmap that ImageIO makes is never larger than the counted size.
    func testTheDecodedSizeCoversTheBitmapOfEachType() throws {
        for type in images {
            for bits in [8, 16] {
                let data = try Media.image(type, width: 640, height: 480, bits: bits)
                let source = try XCTUnwrap(CGImageSourceCreateWithData(data as CFData, nil))
                let properties = try XCTUnwrap(CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any])
                let depth = properties[kCGImagePropertyDepth] as? Int
                let image = try XCTUnwrap(CGImageSourceCreateImageAtIndex(source, 0, nil))
                let bitmap = try XCTUnwrap(image.dataProvider?.data)
                let counted = try XCTUnwrap(MediaCheck.decodedBytes(width: 640, height: 480, depth: depth))
                XCTAssertLessThanOrEqual(
                    CFDataGetLength(bitmap), counted, "\(type.rawValue), \(bits) bits, depth \(String(describing: depth))"
                )
            }
        }
    }

    func testACompleteVideoOfEachTypePasses() throws {
        try check(Media.movie(.mp4), .mp4)
        try check(Media.movie(.quickTime), .quickTime)
    }

    func testATruncatedVideoIsRefused() throws {
        for type in [PhotoImportType.mp4, .quickTime] {
            let data = try Media.movie(type)
            for count in [data.count / 2, data.count - 1] {
                assertInvalid("\(type.rawValue) cut to \(count)") { try self.check(data.prefix(count), type) }
            }
        }
    }

    /// The index comes first here, so the duration and the track read well
    /// although frames are missing. The box sizes show the cut.
    func testATruncatedVideoWithALeadingIndexIsRefused() throws {
        let data = try Media.movie(.mp4, indexFirst: true)
        XCTAssertNoThrow(try check(data, .mp4))
        XCTAssertThrowsError(try check(data.dropLast(data.count / 20), .mp4)) { error in
            XCTAssertEqual(error as? PhotoStoreError, .invalidMedia("the file is incomplete"))
        }
    }

    func testTheBoxesOfAVideoMustFillTheFile() {
        let ftyp = Data([0, 0, 0, 16]) + Data("ftypisom".utf8) + Data([0, 0, 0, 0])
        let moov = Data([0, 0, 0, 8]) + Data("moov".utf8)
        let mdat = Data([0, 0, 0, 16]) + Data("mdat12345678".utf8)
        XCTAssertTrue(MediaCheck.isComplete(ftyp + moov + mdat, type: .mp4))
        XCTAssertFalse(MediaCheck.isComplete(ftyp + moov + mdat.dropLast(), type: .mp4))
        XCTAssertFalse(MediaCheck.isComplete(Data(), type: .mp4))
        let wide = Data([0, 0, 0, 1]) + Data("mdat".utf8) + Data([0, 0, 0, 0, 0, 0, 0, 18, 1, 2])
        XCTAssertTrue(MediaCheck.isComplete(ftyp + wide, type: .mp4))
        XCTAssertFalse(MediaCheck.isComplete(ftyp + wide.dropLast(), type: .mp4))
    }

    /// A last box of size 0 reaches to the end of the file at any length. The
    /// duration and the track of the movie still read well after the cut.
    func testALastBoxOfSizeZeroIsRefused() throws {
        for type in [PhotoImportType.mp4, .quickTime] {
            var data = try Media.movie(type, indexFirst: true)
            let name = try XCTUnwrap(data.range(of: Data("mdat".utf8), options: .backwards))
            // A 64-bit size follows the name when the 32-bit size is 1.
            data.replaceSubrange((name.lowerBound - 4)..<name.lowerBound, with: [0, 0, 0, 0])
            for content in [data, data.dropLast((data.count - name.upperBound) / 2)] {
                XCTAssertThrowsError(try check(content, type), type.rawValue) { error in
                    XCTAssertEqual(error as? PhotoStoreError, .invalidMedia("the file is incomplete"))
                }
            }
        }
        var photo = try Media.image(.heic)
        let name = try XCTUnwrap(photo.range(of: Data("mdat".utf8), options: .backwards))
        photo.replaceSubrange((name.lowerBound - 4)..<name.lowerBound, with: [0, 0, 0, 0])
        XCTAssertThrowsError(try MediaCheck.image(photo.dropLast(photo.count / 4), type: .heic)) { error in
            XCTAssertEqual(error as? PhotoStoreError, .invalidMedia("the file is incomplete"))
        }
        let ftyp = Data([0, 0, 0, 16]) + Data("ftypisom".utf8) + Data([0, 0, 0, 0])
        let open = Data([0, 0, 0, 0]) + Data("mdat12345678".utf8)
        for type in [PhotoImportType.mp4, .quickTime, .heic] {
            XCTAssertFalse(MediaCheck.isComplete(ftyp + open, type: type), type.rawValue)
        }
    }

    func testTheDeclaredVideoTypeMustMatchTheContent() throws {
        let mp4 = try Media.movie(.mp4)
        assertInvalid("mp4 as quicktime") { try self.check(mp4, .quickTime) }
        assertInvalid("jpeg as mp4") { try self.check(Media.image(.jpeg), .mp4) }
        assertInvalid("playlist") { try self.check(Data("#EXTM3U\nhttps://example.invalid/a.ts\n".utf8), .mp4) }
    }

    /// A reference movie holds an index only. Its samples are in another file.
    func testAMovieThatRefersToAnotherFileIsRefused() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: folder) }
        let source = folder.appendingPathComponent("source.mov")
        try Media.movie(.quickTime).write(to: source)
        let reference = folder.appendingPathComponent("reference.mov")
        try AVMutableMovie(url: source, options: nil, error: ()).writeHeader(to: reference, fileType: .mov, options: [])
        let data = try Data(contentsOf: reference)
        XCTAssertTrue(MediaCheck.isComplete(data, type: .quickTime))
        XCTAssertThrowsError(try check(data, .quickTime)) { error in
            XCTAssertEqual(error as? PhotoStoreError, .invalidMedia("the video refers to media in another file"))
        }
    }

    func testAFileWithoutAVideoTrackIsRefused() throws {
        let data = try Media.movie(.mp4, audioOnly: true)
        XCTAssertTrue(MediaCheck.isComplete(data, type: .mp4))
        assertInvalid("audio only") { try self.check(data, .mp4) }
    }
}

final class ImportFileStoreTests: XCTestCase {
    func testTheFileAndItsDirectoryArePrivate() throws {
        let store = makeStore(self)
        let file = try store.create(Data("abc".utf8), fileExtension: "mp4")
        XCTAssertEqual(try mode(store.directory), 0o700)
        XCTAssertEqual(try mode(file.path), 0o600)
        XCTAssertEqual(try Data(contentsOf: file.url), Data("abc".utf8))
        XCTAssertEqual(file.url.pathExtension, "mp4")
        file.remove()
        file.remove()
        XCTAssertEqual(files(store), [])
    }

    func testADirectoryThatOthersCanReadIsRefused() throws {
        let store = makeStore(self)
        try FileManager.default.createDirectory(
            atPath: store.directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o755]
        )
        XCTAssertThrowsError(try store.create(Data("abc".utf8), fileExtension: "mp4"))
        XCTAssertEqual(files(store), [])
    }

    func testASymbolicLinkInPlaceOfTheDirectoryIsRefused() throws {
        let target = makeStore(self), store = makeStore(self)
        try target.create(Data("abc".utf8), fileExtension: "mp4").remove()
        try FileManager.default.createSymbolicLink(atPath: store.directory, withDestinationPath: target.directory)
        XCTAssertThrowsError(try store.create(Data("abc".utf8), fileExtension: "mp4"))
        XCTAssertEqual(files(target), [])
    }

    /// A crash leaves a file without a lock. The next start removes it, and it
    /// keeps the file of a helper that still runs.
    func testTheNextStartRemovesOnlyTheFilesOfACrashedHelper() throws {
        let store = makeStore(self)
        let used = try store.create(Data("used".utf8), fileExtension: "mov")
        defer { used.remove() }
        let stale = (store.directory as NSString).appendingPathComponent("import-stale.mp4")
        try Data("stale".utf8).write(to: URL(fileURLWithPath: stale))
        let other = (store.directory as NSString).appendingPathComponent("other.txt")
        try Data("other".utf8).write(to: URL(fileURLWithPath: other))
        let outside = makeStore(self)
        let kept = try outside.create(Data("kept".utf8), fileExtension: "mp4")
        kept.remove()
        let target = (outside.directory as NSString).appendingPathComponent("target")
        try Data("target".utf8).write(to: URL(fileURLWithPath: target))
        try FileManager.default.createSymbolicLink(
            atPath: (store.directory as NSString).appendingPathComponent("import-link.mp4"), withDestinationPath: target
        )

        ImportFileStore(directory: store.directory).removeStale()

        XCTAssertFalse(FileManager.default.fileExists(atPath: stale))
        XCTAssertTrue(FileManager.default.fileExists(atPath: used.path))
        XCTAssertTrue(FileManager.default.fileExists(atPath: other))
        XCTAssertTrue(FileManager.default.fileExists(atPath: target))
    }

    func testTheSystemStoreIsInThePerUserDirectory() throws {
        let store = try XCTUnwrap(ImportFileStore.system())
        XCTAssertTrue(store.directory.hasPrefix("/var/folders/"), store.directory)
        XCTAssertTrue(store.directory.hasSuffix("/icloud-mcp-photos-\(getuid())"), store.directory)
    }
}

final class PhotosRemoveAndImportTests: XCTestCase {
    private typealias State = (album: PhotoAlbum, allowsChanges: Bool)

    private func state(_ kind: PhotoAlbum.Kind, allows: Bool = true) -> State {
        (PhotoAlbum(id: "ALBUM/1", title: "Trips", kind: kind, count: 3), allows)
    }

    private func library(_ backend: FakePhotoChangeBackend, _ store: ImportFileStore? = nil) -> PhotoKitLibrary {
        PhotoKitLibrary(requestTimeout: 1, changeBackend: backend, importFiles: store)
    }

    private func remove(_ backend: FakePhotoChangeBackend, abandoned: () -> Bool = { false }) throws -> PhotoAlbum {
        try library(backend).removeAsset(id: "ASSET/1", fromAlbum: "ALBUM/1", abandoned: abandoned)
    }

    private func jpeg(album: String? = "ALBUM/1") throws -> PhotoImport {
        PhotoImport(data: try Media.image(.jpeg), filename: "a.jpg", type: .jpeg, albumID: album)
    }

    private func movie(album: String? = "ALBUM/1") throws -> PhotoImport {
        PhotoImport(data: try Media.movie(.mp4), filename: "a.mp4", type: .mp4, albumID: album)
    }

    private func assertError(
        _ expected: PhotoStoreError, _ label: String = "", line: UInt = #line, _ body: () throws -> Void
    ) {
        XCTAssertThrowsError(try body(), label, line: line) { error in
            XCTAssertEqual(error as? PhotoStoreError, expected, label, line: line)
        }
    }

    /// Every album that a removal and an import refuse, with its reason.
    private func refusedAlbums() -> [(String, State?, PhotoStoreError)] {
        [
            ("missing", nil, .albumMissing),
            ("shared", state(.sharedAlbum), .sharedAlbumReadOnly),
            ("shared, not allowed", state(.sharedAlbum, allows: false), .sharedAlbumReadOnly),
            ("smart", state(.smartAlbum), .albumNotEditable),
            ("not allowed", state(.album, allows: false), .albumNotEditable),
        ]
    }

    // MARK: Removal

    func testARemovalIsConfirmedByAReadBack() throws {
        let backend = FakePhotoChangeBackend()
        backend.afterChange = { backend.member = false }
        XCTAssertEqual(try remove(backend).id, "ALBUM/1")
        XCTAssertEqual(backend.count("removeInChangeBlock"), 1)
        XCTAssertEqual(backend.count("performChanges"), 1)
        XCTAssertEqual(backend.count("isMember"), 2)
        XCTAssertEqual(backend.operations, [.removeContent, .removeContent, .removeContent])
    }

    func testARemovalOfAnAbsentAssetMakesNoChangeRequest() throws {
        let backend = FakePhotoChangeBackend()
        backend.member = false
        XCTAssertEqual(try remove(backend).id, "ALBUM/1")
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testARemovalRefusesEachOtherAlbumBeforeTheChangeRequest() {
        for (label, album, expected) in refusedAlbums() {
            let backend = FakePhotoChangeBackend()
            backend.albumState = album
            assertError(expected, label) { _ = try self.remove(backend) }
            XCTAssertEqual(backend.count("performChanges"), 0, label)
        }
    }

    func testARemovalChecksTheAlbumAgainInTheChangeBlock() {
        for (label, album, expected) in refusedAlbums() {
            let backend = FakePhotoChangeBackend()
            backend.albumStateInBlock = { album }
            assertError(expected, label) { _ = try self.remove(backend) }
            XCTAssertEqual(backend.count("performChanges"), 1, label)
            XCTAssertEqual(backend.count("removeInChangeBlock"), 0, label)
        }
    }

    func testARemovalWithoutAChangeRequestIsRefused() {
        let backend = FakePhotoChangeBackend()
        backend.removeRequestCreated = false
        assertError(.albumNotEditable) { _ = try self.remove(backend) }
    }

    func testARemovalOfAMissingAssetIsNotFound() {
        let backend = FakePhotoChangeBackend()
        backend.assetExists = false
        assertError(.assetMissing) { _ = try self.remove(backend) }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    func testARemovalWithoutProofIsUnconfirmed() {
        let still = FakePhotoChangeBackend()
        assertError(.unconfirmed, "still a member") { _ = try self.remove(still) }

        let albumGone = FakePhotoChangeBackend()
        albumGone.afterChange = { albumGone.member = false; albumGone.albumState = nil }
        assertError(.unconfirmed, "album gone") { _ = try self.remove(albumGone) }

        let assetGone = FakePhotoChangeBackend()
        assetGone.afterChange = { assetGone.member = false; assetGone.assetExists = false }
        assertError(.unconfirmed, "asset gone") { _ = try self.remove(assetGone) }

        let late = FakePhotoChangeBackend()
        late.performChangesError = .unconfirmed
        assertError(.unconfirmed, "late") { _ = try self.remove(late) }
    }

    func testAnAbandonedRemovalMakesNoChangeRequest() {
        let backend = FakePhotoChangeBackend()
        assertError(.abandoned) { _ = try self.remove(backend, abandoned: { true }) }
        XCTAssertEqual(backend.count("performChanges"), 0)
    }

    // MARK: Import

    func testAnImageImportIsConfirmedByAReadBack() throws {
        let backend = FakePhotoChangeBackend()
        let item = try jpeg()
        let result = try library(backend).importMedia(item, abandoned: { false })
        XCTAssertEqual(result.asset.id, "NEW/1")
        XCTAssertEqual(result.album?.id, "ALBUM/1")
        XCTAssertEqual(backend.imports.count, 1)
        XCTAssertEqual(backend.imports.first?.item, item)
        XCTAssertNil(backend.imports.first?.file)
        XCTAssertEqual(backend.operations, [.addContent, .addContent, .addContent])
    }

    func testAnImportWithoutAnAlbumReadsNoAlbum() throws {
        let backend = FakePhotoChangeBackend()
        backend.albumState = nil
        let result = try library(backend).importMedia(jpeg(album: nil), abandoned: { false })
        XCTAssertNil(result.album)
        XCTAssertEqual(backend.count("albumState"), 0)
        XCTAssertEqual(backend.count("isMember"), 0)
    }

    func testAnImportRefusesEachOtherAlbumBeforeTheChangeRequest() throws {
        let item = try jpeg()
        for (label, album, expected) in refusedAlbums() {
            let backend = FakePhotoChangeBackend()
            backend.albumState = album
            assertError(expected, label) { _ = try self.library(backend).importMedia(item, abandoned: { false }) }
            XCTAssertEqual(backend.count("performChanges"), 0, label)
        }
    }

    func testAnImportChecksTheAlbumAgainInTheChangeBlockAndImportsNothing() throws {
        let item = try jpeg()
        for (label, album, expected) in refusedAlbums() {
            let backend = FakePhotoChangeBackend()
            backend.albumStateInBlock = { album }
            assertError(expected, label) { _ = try self.library(backend).importMedia(item, abandoned: { false }) }
            XCTAssertEqual(backend.count("performChanges"), 1, label)
            XCTAssertEqual(backend.imports.count, 0, label)
        }
    }

    func testAnImportWithoutProofIsUnconfirmed() throws {
        let item = try jpeg()
        let setups: [(String, (FakePhotoChangeBackend) -> Void)] = [
            ("no asset", { $0.record = nil }),
            ("another media type", { $0.record?.mediaType = .video }),
            ("not in the album", { $0.member = false }),
            ("album gone", { backend in backend.afterChange = { backend.albumState = nil } }),
            ("late", { $0.performChangesError = .unconfirmed }),
            ("no placeholder", { $0.importRequest = .requested(placeholder: nil) }),
        ]
        for (label, prepare) in setups {
            let backend = FakePhotoChangeBackend()
            prepare(backend)
            assertError(.unconfirmed, label) { _ = try self.library(backend).importMedia(item, abandoned: { false }) }
            XCTAssertEqual(backend.count("performChanges"), 1, label)
        }
    }

    /// Without a change request, nothing can land, so the refusal is certain.
    func testAnImportWithoutAChangeRequestIsRefused() throws {
        let backend = FakePhotoChangeBackend()
        backend.importRequest = .refused
        let item = try jpeg()
        assertError(.albumNotEditable) { _ = try self.library(backend).importMedia(item, abandoned: { false }) }
    }

    func testDamagedContentNeverReachesTheChangeRequest() throws {
        let store = makeStore(self)
        for original in [try jpeg(), try movie()] {
            var item = original
            item.data = item.data.dropLast(item.data.count / 3)
            let backend = FakePhotoChangeBackend()
            XCTAssertThrowsError(try library(backend, store).importMedia(item, abandoned: { false })) { error in
                guard case .invalidMedia = error as? PhotoStoreError else { return XCTFail("\(error)") }
            }
            XCTAssertEqual(backend.count("performChanges"), 0)
        }
        XCTAssertEqual(files(store), [])
    }

    func testAVideoGoesThroughAPrivateFileThatIsGoneAfterTheImport() throws {
        let store = makeStore(self)
        let backend = FakePhotoChangeBackend()
        backend.record?.mediaType = .video
        _ = try library(backend, store).importMedia(movie(), abandoned: { false })
        let request = try XCTUnwrap(backend.imports.first)
        XCTAssertTrue(request.fileExisted)
        XCTAssertEqual(request.file?.deletingLastPathComponent().lastPathComponent,
                       (store.directory as NSString).lastPathComponent)
        XCTAssertEqual(files(store), [])
    }

    func testThePrivateFileIsGoneAfterEachFailure() throws {
        let item = try movie()
        let setups: [(String, (FakePhotoChangeBackend) -> Void)] = [
            ("refused by PhotoKit", { $0.performChangesError = .failed("refused") }),
            ("refused in the block", { $0.albumStateInBlock = { nil } }),
            ("no request", { $0.importRequest = .refused }),
            ("no placeholder", { $0.importRequest = .requested(placeholder: nil) }),
            ("unconfirmed", { $0.record = nil }),
        ]
        for (label, prepare) in setups {
            let store = makeStore(self)
            let backend = FakePhotoChangeBackend()
            prepare(backend)
            XCTAssertThrowsError(try library(backend, store).importMedia(item, abandoned: { false }), label)
            XCTAssertEqual(backend.count("performChanges"), 1, label)
            XCTAssertEqual(files(store), [], label)
        }
        let store = makeStore(self)
        let backend = FakePhotoChangeBackend()
        assertError(.abandoned) { _ = try self.library(backend, store).importMedia(item, abandoned: { true }) }
        XCTAssertEqual(backend.count("performChanges"), 0)
        XCTAssertEqual(files(store), [])
    }

    /// PhotoKit can still read the file after the wait ended. The file goes
    /// when PhotoKit reports the end of the change.
    func testALateChangeKeepsItsFileUntilItsEnd() throws {
        let store = makeStore(self)
        let backend = FakePhotoChangeBackend()
        backend.performChangesError = .unconfirmed
        backend.holdsTheEnd = true
        let item = try movie()
        assertError(.unconfirmed) { _ = try self.library(backend, store).importMedia(item, abandoned: { false }) }
        XCTAssertEqual(files(store).count, 1)
        try XCTUnwrap(backend.heldEnd)()
        XCTAssertEqual(files(store), [])
    }

    /// An import that PhotoKit still runs, with the library that made it.
    private func pendingImport(_ store: ImportFileStore) throws -> (PhotoKitLibrary, FakePhotoChangeBackend) {
        let backend = FakePhotoChangeBackend()
        backend.performChangesError = .unconfirmed
        backend.holdsTheEnd = true
        let library = library(backend, store)
        let item = try movie()
        assertError(.unconfirmed) { _ = try library.importMedia(item, abandoned: { false }) }
        XCTAssertEqual(files(store).count, 1)
        return (library, backend)
    }

    private func startServer(_ library: PhotoKitLibrary) throws -> RunningServer {
        let directory = try makeSocketDirectory()
        addTeardownBlock { try? FileManager.default.removeItem(atPath: directory) }
        let domain = PhotosDomain(
            library: library,
            context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
        )
        return try RunningServer(
            directory: directory, registry: DomainRegistry(handlers: [domain], enabled: [PhotosDomain.domainName])
        ) { $0.idleInterval = 0.2 }
    }

    /// The process of the helper stays while PhotoKit can read the file, and
    /// the start of another helper keeps the file. After the end of the change,
    /// the file is gone and the helper exits.
    func testAPendingImportKeepsTheHelperAndItsFile() throws {
        let store = makeStore(self)
        let (library, backend) = try pendingImport(store)
        let running = try startServer(library)
        defer { running.shutdown() }
        XCTAssertNil(running.wait(1), "the helper exited during the change")
        ImportFileStore(directory: store.directory).removeStale()
        XCTAssertEqual(files(store).count, 1)
        try XCTUnwrap(backend.heldEnd)()
        XCTAssertEqual(running.wait(5), .idle)
        XCTAssertEqual(files(store), [])
    }

    /// The bound ends the wait for a change that never ends.
    func testAPendingImportKeepsTheHelperForABoundedTime() throws {
        XCTAssertEqual(ImportFileStore.maxHoldSeconds, 1_800)
        let (library, _) = try pendingImport(makeStore(self, maxHold: 1))
        XCTAssertTrue(library.holdsHelper)
        let running = try startServer(library)
        defer { running.shutdown() }
        XCTAssertEqual(running.wait(5), .idle)
        XCTAssertFalse(library.holdsHelper)
    }

    func testAFinishedImportDoesNotKeepTheHelper() throws {
        let store = makeStore(self)
        let backend = FakePhotoChangeBackend()
        backend.record?.mediaType = .video
        let library = library(backend, store)
        _ = try library.importMedia(movie(), abandoned: { false })
        XCTAssertFalse(library.holdsHelper)
        var damaged = try movie()
        damaged.data = damaged.data.dropLast(1)
        XCTAssertThrowsError(try library.importMedia(damaged, abandoned: { false }))
        XCTAssertFalse(library.holdsHelper)
    }

    func testAVideoWithoutAPrivateDirectoryIsRefused() throws {
        let backend = FakePhotoChangeBackend()
        XCTAssertThrowsError(try library(backend).importMedia(movie(), abandoned: { false }))
        XCTAssertEqual(backend.count("performChanges"), 0)
    }
}

final class PhotosImportRouterTests: XCTestCase {
    private func run(_ library: FakePhotoLibrary, _ op: RequestOp, _ args: JSONObject) throws -> JSONValue {
        let domain = PhotosDomain(
            library: library,
            context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
        )
        return try domain.handle(
            Request(token: testToken, domain: PhotosDomain.domainName, op: op, args: args), abandoned: { false }
        )
    }

    private func refusal(_ args: JSONObject, line: UInt = #line) -> HelperError? {
        let library = FakePhotoLibrary()
        var refused: HelperError?
        XCTAssertThrowsError(try run(library, .importAsset, args), line: line) { refused = $0 as? HelperError }
        XCTAssertEqual(library.count("importMedia"), 0, line: line)
        return refused
    }

    func testARemovalReachesTheLibraryWithBothIdentifiers() throws {
        let library = FakePhotoLibrary()
        let result = try run(library, .removeFromAlbum, object([
            ("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1")),
        ]))
        XCTAssertEqual(library.calls, ["removeAsset ASSET/1 ALBUM/1"])
        XCTAssertEqual(result.objectValue?["album"]?.objectValue?["count"]?.intValue, 2)
    }

    func testAnImportReachesTheLibraryWithItsContent() throws {
        let library = FakePhotoLibrary()
        let result = try run(library, .importAsset, importArgs([("data", .string("AAEC"))]))
        XCTAssertEqual(library.imported, PhotoImport(
            data: Data([0, 1, 2]), filename: "a.jpg", type: .jpeg, albumID: "ALBUM/1"
        ))
        XCTAssertEqual(result.objectValue?["asset"]?.objectValue?["id"]?.stringValue, "NEW/1")
        XCTAssertEqual(result.objectValue?["album"]?.objectValue?["id"]?.stringValue, "ALBUM/1")
    }

    /// The table that the Go tests read too, so the two checks cannot drift
    /// apart.
    private struct FileNames: Decodable {
        struct Entry: Decodable {
            var name: String
            var why: String
        }

        var refused: [Entry]
        var accepted: [Entry]

        static func load() throws -> FileNames {
            let tests = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            let table = tests.appendingPathComponent("Fixtures/photo_filenames.json")
            return try JSONDecoder().decode(FileNames.self, from: Data(contentsOf: table))
        }
    }

    func testAnImportAcceptsAPlainFileName() throws {
        let names = try FileNames.load().accepted
        XCTAssertFalse(names.isEmpty)
        for entry in names {
            let library = FakePhotoLibrary()
            XCTAssertNoThrow(try run(library, .importAsset, importArgs([("filename", .string(entry.name))])), entry.why)
            XCTAssertEqual(library.imported?.filename, entry.name, entry.why)
        }
    }

    func testAnImportRefusesABadFileName() throws {
        let names = try FileNames.load().refused
        XCTAssertFalse(names.isEmpty)
        for entry in names {
            let error = refusal(importArgs([("filename", .string(entry.name))]))
            XCTAssertEqual(error?.reason, ErrorReason.invalidField, entry.why)
        }
        let long = refusal(importArgs([("filename", .string(String(repeating: "a", count: 256)))]))
        XCTAssertEqual(long?.reason, ErrorReason.fieldTooLarge)
    }

    func testAnImportRefusesABadTypeAndBadData() {
        XCTAssertEqual(refusal(importArgs([("content_type", .string("image/gif"))]))?.reason, ErrorReason.invalidField)
        for data in ["", "AAA", "A A=", "not base64!"] {
            XCTAssertEqual(refusal(importArgs([("data", .string(data))]))?.reason, ErrorReason.invalidField, data)
        }
        XCTAssertEqual(refusal(importArgs([("path", .string("/tmp/a.jpg"))]))?.reason, ErrorReason.unknownField)
    }

    func testAnImportIsBoundedAtOneMebibyte() throws {
        let library = FakePhotoLibrary()
        let largest = Data(repeating: 7, count: PhotoLimits.maxImportBytes)
        _ = try run(library, .importAsset, importArgs([("data", .string(largest.base64EncodedString()))]))
        XCTAssertEqual(library.imported?.data.count, 1_048_576)
        for extra in [1, 64] {
            let above = Data(repeating: 7, count: PhotoLimits.maxImportBytes + extra).base64EncodedString()
            XCTAssertEqual(refusal(importArgs([("data", .string(above))]))?.code, .payloadTooLarge)
        }
    }

    /// The largest import fits in one request line of the helper, with the
    /// longest identifier and file name.
    func testTheLargestImportFitsInTheRequestFrame() {
        let args = importArgs([
            ("data", .string(Data(repeating: 7, count: PhotoLimits.maxImportBytes).base64EncodedString())),
            ("filename", .string(String(repeating: "\"", count: PhotoLimits.maxFilenameBytes))),
            ("album_id", .string(String(repeating: "a", count: PhotoLimits.maxIdentifierBytes))),
        ])
        XCTAssertLessThan(JSONWriter.encodeLine(.object(args)).count + 1024, Limits.maxRequestBytes)
    }

    func testBothWritesNeedFullAccess() {
        for (op, args) in [
            (RequestOp.removeFromAlbum, object([("id", .string("ASSET/1")), ("album_id", .string("ALBUM/1"))])),
            (.importAsset, importArgs()),
        ] {
            let library = FakePhotoLibrary()
            library.authorization = .limited
            XCTAssertThrowsError(try run(library, op, args)) { error in
                XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.photosReadOnly)
            }
            XCTAssertEqual(library.calls, [])
        }
    }

    /// The server runs one mutation at a time by these two flags.
    func testBothOperationsAreMutations() {
        let domain = PhotosDomain(
            library: FakePhotoLibrary(),
            context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: false)
        )
        for op in [RequestOp.removeFromAlbum, .importAsset] {
            XCTAssertTrue(op.isMutation)
            XCTAssertTrue(domain.isMutation(op))
        }
    }

    /// A Cocoa file error names the file in its description and its user info.
    /// The caller gets the domain and the code only.
    func testAPhotosErrorNamesNoFile() throws {
        let path = "/private/var/folders/xx/icloud-mcp-photos-501/import-1.mp4"
        let error = NSError(domain: NSCocoaErrorDomain, code: 260, userInfo: [
            NSLocalizedDescriptionKey: "The file \u{201C}beach.mp4\u{201D} at \(path) is missing.",
            NSLocalizedFailureReasonErrorKey: "beach.mp4",
            NSFilePathErrorKey: path,
            NSURLErrorKey: URL(fileURLWithPath: path),
            NSUnderlyingErrorKey: NSError(domain: "PHPhotosErrorDomain", code: 3302, userInfo: [NSFilePathErrorKey: path]),
        ])
        XCTAssertTrue(error.localizedDescription.contains("beach.mp4"))
        let box = FailureBox()
        box.set(success: false, error: error)
        let library = FakePhotoLibrary()
        library.failure = .failed(try XCTUnwrap(box.failure()))
        XCTAssertThrowsError(try run(library, .importAsset, importArgs())) { error in
            let sent = error as? HelperError
            XCTAssertEqual(sent?.reason, ErrorReason.photoKitError)
            XCTAssertEqual(sent?.message, "Photos refused the change (NSCocoaErrorDomain 260)")
        }

        let silent = FailureBox()
        silent.set(success: false, error: nil)
        XCTAssertEqual(silent.failure(), "Photos refused the change")
        let success = FailureBox()
        success.set(success: true, error: nil)
        XCTAssertNil(success.failure())
    }

    func testTheNewRefusalsHaveTheirWireReasons() {
        XCTAssertEqual(PhotosRouter.helperError(.albumNotEditable).code, .validation)
        XCTAssertEqual(PhotosRouter.helperError(.albumNotEditable).reason, "album_not_editable")
        XCTAssertEqual(PhotosRouter.helperError(.invalidMedia("x")).code, .validation)
        XCTAssertEqual(PhotosRouter.helperError(.invalidMedia("x")).reason, "invalid_media")
    }
}
