import DomainSupport
import Foundation
import HelperCore

/// One canonical path inside the iCloud Drive root. The guard is pure logic:
/// it never touches the file system, so the tests cover every rejection.
///
/// Rules:
/// - `""` and `"/"` name the root.
/// - A path is absolute inside the root (`/Reports/q3.txt`) or relative
///   (`Reports/q3.txt`). Both forms produce the same canonical value.
/// - Empty segments collapse, so `//a//b` is `a/b`.
/// - `.` and `..`, a NUL, a CR, a LF, and a control character are refused.
/// - Each component is Unicode NFC, so a decomposed and a precomposed name
///   are one path.
/// - A component is at most 255 UTF-8 bytes, at most 64 components, and the
///   whole path is at most 1024 bytes.
public struct DrivePath: Sendable, Equatable {
    /// Canonical relative form: `""` for the root, else `a/b`.
    public let relative: String
    /// Canonical absolute form inside the root: `"/"` or `/a/b`.
    public let absolute: String

    public var isRoot: Bool { relative.isEmpty }

    /// Last component, or `""` for the root.
    public var name: String {
        guard let last = relative.split(separator: "/").last else { return "" }
        return String(last)
    }

    /// Components of a non-root path.
    public var components: [String] {
        relative.split(separator: "/").map(String.init)
    }

    public static let root = DrivePath(relative: "", absolute: "/")

    private init(relative: String, absolute: String) {
        self.relative = relative
        self.absolute = absolute
    }

    public static let maxBytes = 1024
    public static let maxComponentBytes = 255
    public static let maxComponents = 64

    public static func parse(_ text: String) throws -> DrivePath {
        guard Truncation.byteCount(text) <= maxBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "path is longer than \(maxBytes) bytes"
            )
        }
        var components: [String] = []
        for raw in text.split(separator: "/", omittingEmptySubsequences: true) {
            let segment = String(raw)
            guard segment != ".", segment != ".." else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "path must not contain . or .. segments"
                )
            }
            guard !segment.unicodeScalars.contains(where: { scalar in
                scalar.value < 0x20 || scalar.value == 0x7F
            }) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "path must not contain a control character"
                )
            }
            let canonical = segment.precomposedStringWithCanonicalMapping
            guard Truncation.byteCount(canonical) <= maxComponentBytes else {
                throw HelperError.validation(
                    ErrorReason.fieldTooLarge,
                    "a path component is longer than \(maxComponentBytes) bytes"
                )
            }
            components.append(canonical)
        }
        guard components.count <= maxComponents else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "path has more than \(maxComponents) components"
            )
        }
        if components.isEmpty {
            return .root
        }
        let relative = components.joined(separator: "/")
        return DrivePath(relative: relative, absolute: "/" + relative)
    }

    /// True when this path equals `other` or sits inside it.
    public func isInside(_ other: DrivePath) -> Bool {
        if other.isRoot { return true }
        if relative == other.relative { return true }
        return relative.hasPrefix(other.relative + "/")
    }
}
