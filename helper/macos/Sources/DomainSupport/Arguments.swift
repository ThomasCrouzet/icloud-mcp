import Foundation
import HelperCore

/// Argument accessors for a domain module. Each accessor rejects a wrong JSON
/// type with a validation error that names the field, so a caller never sees a
/// silent default.
extension JSONObject {
    /// Rejects every key outside `allowed`. The contract forbids unknown
    /// fields, so a new caller field must be added here on purpose.
    public func rejectUnknown(allowed: Set<String>) throws {
        for key in keys where !allowed.contains(key) {
            throw HelperError.validation(ErrorReason.unknownField, "unknown field: \(key)")
        }
    }

    public func requiredString(_ key: String) throws -> String {
        guard let value = self[key] else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: \(key)")
        }
        guard let text = value.stringValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a string")
        }
        return text
    }

    public func optionalString(_ key: String) throws -> String? {
        guard let value = self[key] else { return nil }
        guard let text = value.stringValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a string")
        }
        return text
    }

    public func optionalInt(_ key: String) throws -> Int? {
        guard let value = self[key] else { return nil }
        guard let number = value.intValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be an integer")
        }
        return number
    }

    public func optionalBool(_ key: String) throws -> Bool? {
        guard let value = self[key] else { return nil }
        guard let flag = value.boolValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a boolean")
        }
        return flag
    }

    /// A required field that is present and `true` or `false`.
    public func requiredBool(_ key: String) throws -> Bool {
        guard let value = self[key] else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: \(key)")
        }
        guard let flag = value.boolValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a boolean")
        }
        return flag
    }

    /// A bounded textual field. `limit` is a UTF-8 byte count.
    public func requiredText(_ key: String, limit: Int) throws -> String {
        let text = try requiredString(key)
        guard Truncation.byteCount(text) <= limit else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "field \(key) is longer than \(limit) bytes"
            )
        }
        return text
    }

    /// An optional bounded textual field.
    public func optionalText(_ key: String, limit: Int) throws -> String? {
        guard let text = try optionalString(key) else { return nil }
        guard Truncation.byteCount(text) <= limit else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "field \(key) is longer than \(limit) bytes"
            )
        }
        return text
    }
}

/// Stable text form of a moment on the wire: UTC, millisecond precision.
public enum TimestampText {
    private static let style = Date.ISO8601FormatStyle(
        includingFractionalSeconds: true,
        timeZone: .gmt
    )

    public static func text(_ date: Date) -> String {
        date.formatted(style)
    }

    public static func parse(_ text: String) -> Date? {
        try? Date(text, strategy: style)
    }

    /// True for the exact wire shape, YYYY-MM-DDTHH:MM:SS.mmmZ, of a valid
    /// moment. It never formats the parsed date again: a Date holds binary
    /// seconds, so 57.255 can come back as 57.254 and refuse a value that
    /// this helper wrote itself.
    public static func isExact(_ value: String) -> Bool {
        let bytes = Array(value.utf8)
        guard bytes.count == 24 else { return false }
        for (index, byte) in bytes.enumerated() {
            switch index {
            case 4, 7: guard byte == UInt8(ascii: "-") else { return false }
            case 10: guard byte == UInt8(ascii: "T") else { return false }
            case 13, 16: guard byte == UInt8(ascii: ":") else { return false }
            case 19: guard byte == UInt8(ascii: ".") else { return false }
            case 23: guard byte == UInt8(ascii: "Z") else { return false }
            default: guard (UInt8(ascii: "0")...UInt8(ascii: "9")).contains(byte) else { return false }
            }
        }
        return parse(value) != nil
    }
}

/// Date-time text from a caller: RFC 3339 with an offset, with or without
/// fractional seconds. A value without an offset is refused, because the Mac
/// time zone of the helper is not the time zone of the caller.
public enum MomentText {
    private static let fractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
    private static let plain = Date.ISO8601FormatStyle(includingFractionalSeconds: false)

    public static func parse(_ text: String) -> Date? {
        guard hasDesignator(text) else { return nil }
        if let date = try? Date(text, strategy: fractional) { return date }
        return try? Date(text, strategy: plain)
    }

    private static func hasDesignator(_ text: String) -> Bool {
        if text.hasSuffix("Z") || text.hasSuffix("z") { return true }
        guard let timeStart = text.firstIndex(of: "T") else { return false }
        let rest = text[text.index(after: timeStart)...]
        guard let sign = rest.lastIndex(where: { $0 == "+" || $0 == "-" }) else { return false }
        return sign > rest.startIndex
    }
}

/// Values that every domain router reports and uses. One helper build passes
/// one value to each domain module.
public struct DomainContext: Sendable, Equatable {
    public var helperVersion: String
    public var macOSVersion: String
    public var allowRequestAccess: Bool

    public init(helperVersion: String, macOSVersion: String, allowRequestAccess: Bool) {
        self.helperVersion = helperVersion
        self.macOSVersion = macOSVersion
        self.allowRequestAccess = allowRequestAccess
    }
}
