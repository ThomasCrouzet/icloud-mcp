import Foundation
import HelperCore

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

    /// Optional field with a `null` -> `.clear` mapping.
    public func updateString(_ key: String) throws -> Update<String> {
        guard let value = self[key] else { return .absent }
        if value.isNull { return .clear }
        guard let text = value.stringValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a string or null")
        }
        return .set(text)
    }

    public func updateDate(_ key: String) throws -> Update<ReminderDate> {
        guard let value = self[key] else { return .absent }
        if value.isNull { return .clear }
        guard let text = value.stringValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a string or null")
        }
        guard let parsed = DateText.parseValue(text) else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) is not a valid date")
        }
        return .set(parsed)
    }
}

/// Strict field checks shared by create and update.
public enum FieldChecks {
    public static func title(_ title: String) throws -> String {
        guard Truncation.byteCount(title) <= Limits.maxTitleBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "title is longer than \(Limits.maxTitleBytes) bytes"
            )
        }
        return title
    }

    public static func notes(_ notes: String) throws -> String {
        guard Truncation.byteCount(notes) <= Limits.maxNotesBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "notes are longer than \(Limits.maxNotesBytes) bytes"
            )
        }
        return notes
    }

    public static func url(_ url: String) throws -> String {
        guard Truncation.byteCount(url) <= Limits.maxURLBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "url is longer than \(Limits.maxURLBytes) bytes"
            )
        }
        guard let parsed = URL(string: url), let scheme = parsed.scheme?.lowercased() else {
            throw HelperError.validation(ErrorReason.invalidField, "url must be an absolute URL")
        }
        guard ["http", "https", "mailto"].contains(scheme) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "url scheme must be http, https or mailto"
            )
        }
        return url
    }

    public static func priority(_ priority: Int) throws -> Int {
        guard (0...Limits.maxPriority).contains(priority) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "priority must be between 0 and \(Limits.maxPriority)"
            )
        }
        return priority
    }

    public static func searchText(_ text: String) throws -> String {
        guard Truncation.byteCount(text) <= Limits.maxSearchTextBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "search text is longer than \(Limits.maxSearchTextBytes) bytes"
            )
        }
        return text
    }

    public static func timeZoneName(_ name: String?) throws -> String? {
        guard let name, !name.isEmpty else { return nil }
        guard DateText.validTimeZoneName(name) else {
            throw HelperError.validation(ErrorReason.invalidField, "due_time_zone is not a known zone name")
        }
        return name
    }

    public static func listIDs(_ value: JSONValue?) throws -> [String]? {
        guard let value else { return nil }
        guard let items = value.arrayValue else {
            throw HelperError.validation(ErrorReason.invalidField, "list_ids must be an array")
        }
        guard items.count <= Limits.maxListIDs else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "list_ids holds more than \(Limits.maxListIDs) entries"
            )
        }
        return try items.map { item in
            guard let text = item.stringValue, !text.isEmpty else {
                throw HelperError.validation(ErrorReason.invalidField, "list_ids entries must be strings")
            }
            return text
        }
    }
}
