import AVFoundation
import Foundation
import ImageIO

/// Content checks of one import. PhotoKit accepts a damaged photo, so the
/// helper reads the content itself before any change request. It trusts
/// neither the file name nor the declared type.
///
/// ImageIO reports a clean decode for a PNG and a HEIC that lost their end.
/// Only a JPEG gets an error status. Each container has its own length rule
/// for this reason, and the decode runs after it.
enum MediaCheck {
    /// Bound of the decoded bitmap of one image, checked before the decode. A
    /// 48 megapixel photo with 8 bits per component needs 195 million bytes and
    /// passes. A small file that expands to gigabytes does not.
    static let maxDecodedBytes = 200_000_000
    /// Bound of the video check. The sum with the PhotoKit bound stays inside
    /// the work budget of a request.
    static let videoTimeout: TimeInterval = 1.5

    static func image(_ data: Data, type: PhotoImportType) throws {
        let options = [kCGImageSourceShouldCache: false] as CFDictionary
        guard let source = CGImageSourceCreateWithData(data as CFData, options),
              CGImageSourceGetType(source) as String? == type.uniformType else {
            throw PhotoStoreError.invalidMedia("the content is not of the declared content_type")
        }
        guard isComplete(data, type: type) else {
            throw PhotoStoreError.invalidMedia("the file is incomplete")
        }
        let index = CGImageSourceGetPrimaryImageIndex(source)
        guard let properties = CGImageSourceCopyPropertiesAtIndex(source, index, nil) as? [CFString: Any],
              let width = properties[kCGImagePropertyPixelWidth] as? Int,
              let height = properties[kCGImagePropertyPixelHeight] as? Int,
              width > 0, height > 0 else {
            throw PhotoStoreError.invalidMedia("the image has no readable size")
        }
        let depth = properties[kCGImagePropertyDepth] as? Int
        guard let bytes = decodedBytes(width: width, height: height, depth: depth), bytes <= maxDecodedBytes else {
            throw PhotoStoreError.invalidMedia("the decoded image is larger than \(maxDecodedBytes) bytes")
        }
        // Copying the bitmap forces the full decode. After a properties read,
        // ImageIO defers the decode of CGImageSourceCreateImageAtIndex, and the
        // status of a damaged JPEG stays complete without this copy.
        guard let image = CGImageSourceCreateImageAtIndex(source, index, options),
              image.dataProvider?.data != nil,
              CGImageSourceGetStatusAtIndex(source, index) == .statusComplete else {
            throw PhotoStoreError.invalidMedia("the image does not decode completely")
        }
    }

    /// The size of the decoded bitmap. ImageIO decodes a color image to four
    /// components per pixel, also without an alpha channel, so a gray image
    /// counts too high. Without a stated depth, the largest component of
    /// ImageIO counts, 32 bits. Nil: the size does not fit in an integer.
    static func decodedBytes(width: Int, height: Int, depth: Int?) -> Int? {
        let componentBytes: Int
        switch depth ?? 32 {
        case ...8: componentBytes = 1
        case ...16: componentBytes = 2
        default: componentBytes = 4
        }
        let pixels = width.multipliedReportingOverflow(by: height)
        let bytes = pixels.partialValue.multipliedReportingOverflow(by: 4 * componentBytes)
        return pixels.overflow || bytes.overflow ? nil : bytes.partialValue
    }

    /// Reads the structure, the duration, and the tracks. It decodes no frame.
    /// `url` holds the same bytes as `data`.
    static func video(_ data: Data, at url: URL, type: PhotoImportType, timeout: TimeInterval = videoTimeout) throws {
        guard let brand = majorBrand(data), (brand == "qt  ") == (type == .quickTime) else {
            throw PhotoStoreError.invalidMedia("the content is not of the declared content_type")
        }
        guard isComplete(data, type: type) else {
            throw PhotoStoreError.invalidMedia("the file is incomplete")
        }
        let box = VideoFactsBox()
        let done = DispatchSemaphore(value: 0)
        Task.detached {
            // A movie can point to media in another file or on a server.
            // forbidAll stops AVFoundation from following such a reference.
            let asset = AVURLAsset(url: url, options: [
                AVURLAssetReferenceRestrictionsKey: AVAssetReferenceRestrictions.forbidAll.rawValue,
            ])
            if let duration = try? await asset.load(.duration),
               let tracks = try? await asset.load(.tracks) {
                var selfContained = true
                for track in tracks where (try? await track.load(.isSelfContained)) != true {
                    selfContained = false
                }
                box.set(VideoFacts(
                    seconds: duration.seconds,
                    videoTracks: tracks.filter { $0.mediaType == .video }.count,
                    selfContained: selfContained
                ))
            }
            done.signal()
        }
        guard done.wait(timeout: .now() + timeout) == .success else {
            throw PhotoStoreError.invalidMedia("the video could not be read in time")
        }
        let facts = box.value
        guard facts.seconds.isFinite, facts.seconds > 0 else {
            throw PhotoStoreError.invalidMedia("the video has no readable duration")
        }
        guard facts.videoTracks > 0 else {
            throw PhotoStoreError.invalidMedia("the file has no video track")
        }
        guard facts.selfContained else {
            throw PhotoStoreError.invalidMedia("the video refers to media in another file")
        }
    }

    // MARK: - Containers

    static func isComplete(_ data: Data, type: PhotoImportType) -> Bool {
        let bytes = [UInt8](data)
        switch type {
        case .jpeg: return jpegHasItsEnd(bytes)
        case .png: return pngHasItsEnd(bytes)
        case .heic, .mp4, .quickTime: return boxesFillTheFile(bytes)
        }
    }

    /// Walks the segments to the first scan of the main image, so the end
    /// marker of an embedded thumbnail does not count. In scan data, FF D9 is
    /// always the end marker. Data after it is allowed: cameras add some.
    private static func jpegHasItsEnd(_ bytes: [UInt8]) -> Bool {
        guard bytes.count > 4, bytes[0] == 0xFF, bytes[1] == 0xD8 else { return false }
        var offset = 2
        while offset + 4 <= bytes.count {
            guard bytes[offset] == 0xFF else { return false }
            let marker = bytes[offset + 1]
            if marker == 0xFF {
                offset += 1
                continue
            }
            let length = Int(bytes[offset + 2]) << 8 | Int(bytes[offset + 3])
            offset += 2 + length
            if marker == 0xDA { break }
        }
        while offset + 1 < bytes.count {
            if bytes[offset] == 0xFF, bytes[offset + 1] == 0xD9 { return true }
            offset += 1
        }
        return false
    }

    /// Walks the chunks to IEND.
    private static func pngHasItsEnd(_ bytes: [UInt8]) -> Bool {
        var offset = 8
        while offset + 12 <= bytes.count {
            let length = bigEndian(bytes, offset, count: 4)
            let end = offset + 12 + length
            guard end <= bytes.count else { return false }
            if name(bytes, offset + 4) == "IEND" { return true }
            offset = end
        }
        return false
    }

    /// MP4, QuickTime, and HEIC files are a row of boxes with their sizes. In
    /// a complete file the last box ends at the last byte. A box of size 0
    /// reaches to the end of the file at any length, so it cannot show a cut,
    /// and it is refused.
    private static func boxesFillTheFile(_ bytes: [UInt8]) -> Bool {
        var offset = 0
        while offset + 8 <= bytes.count {
            var size = bigEndian(bytes, offset, count: 4)
            var header = 8
            if size == 1 {
                // A 64-bit size follows the name. The top bytes of a size
                // inside the import bound are zero.
                guard offset + 16 <= bytes.count, bytes[(offset + 8)..<(offset + 12)].allSatisfy({ $0 == 0 }) else {
                    return false
                }
                size = bigEndian(bytes, offset + 12, count: 4)
                header = 16
            }
            guard size >= header, size <= bytes.count - offset else { return false }
            offset += size
        }
        return offset > 0 && offset == bytes.count
    }

    /// The major brand of the leading `ftyp` box. A file without this box is
    /// not accepted, so a playlist never reaches AVFoundation.
    static func majorBrand(_ data: Data) -> String? {
        let bytes = [UInt8](data.prefix(12))
        guard bytes.count == 12, name(bytes, 4) == "ftyp" else { return nil }
        return name(bytes, 8)
    }

    private static func bigEndian(_ bytes: [UInt8], _ offset: Int, count: Int) -> Int {
        bytes[offset..<(offset + count)].reduce(0) { $0 << 8 | Int($1) }
    }

    private static func name(_ bytes: [UInt8], _ offset: Int) -> String {
        String(decoding: bytes[offset..<(offset + 4)], as: UTF8.self)
    }
}

private struct VideoFacts {
    var seconds = 0.0
    var videoTracks = 0
    var selfContained = false
}

/// Carries the facts of one video out of its task.
private final class VideoFactsBox: @unchecked Sendable {
    private let lock = NSLock()
    private var facts = VideoFacts()

    func set(_ value: VideoFacts) {
        lock.lock()
        facts = value
        lock.unlock()
    }

    var value: VideoFacts {
        lock.lock()
        defer { lock.unlock() }
        return facts
    }
}
