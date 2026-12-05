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

    /// Optional instant with a `null` -> `.clear` mapping. The value must
    /// carry an offset, so a timestamp never depends on the Mac time zone.
    public func updateTimestamp(_ key: String) throws -> Update<Date> {
        guard let value = self[key] else { return .absent }
        if value.isNull { return .clear }
        guard let text = value.stringValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be a string or null")
        }
        guard let parsed = DateText.parseTimestamp(text) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "field \(key) is not an RFC 3339 date-time with an offset"
            )
        }
        return .set(parsed)
    }

    /// Optional alarm list with a `null` -> `.clear` mapping. The list
    /// replaces every stored alarm.
    public func updateAlarms(_ key: String) throws -> Update<[AlarmRecord]> {
        guard let value = self[key] else { return .absent }
        if value.isNull { return .clear }
        guard let items = value.arrayValue else {
            throw HelperError.validation(ErrorReason.invalidField, "field \(key) must be an array or null")
        }
        guard items.count <= Limits.maxAlarms else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "field \(key) holds more than \(Limits.maxAlarms) alarms"
            )
        }
        return .set(try items.map(AlarmRecord.argument))
    }

    /// Optional recurrence rule with a `null` -> `.clear` mapping.
    public func updateRecurrence(_ key: String) throws -> Update<RecurrenceRecord> {
        guard let value = self[key] else { return .absent }
        if value.isNull { return .clear }
        return .set(try RecurrenceRecord.argument(value))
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

    public static func location(_ location: String) throws -> String {
        guard Truncation.byteCount(location) <= Limits.maxLocationBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "location is longer than \(Limits.maxLocationBytes) bytes"
            )
        }
        return location
    }

    /// A calendar color of the form #RRGGBB or #RRGGBBAA. The value comes
    /// back in upper case.
    public static func color(_ value: String) throws -> String {
        let bytes = Array(value.utf8)
        guard bytes.count == 7 || bytes.count == 9, bytes[0] == 35 else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "color must be #RRGGBB or #RRGGBBAA"
            )
        }
        for byte in bytes.dropFirst() {
            let isDigit = byte >= 48 && byte <= 57
            let isUpper = byte >= 65 && byte <= 70
            let isLower = byte >= 97 && byte <= 102
            guard isDigit || isUpper || isLower else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "color must be #RRGGBB or #RRGGBBAA"
                )
            }
        }
        return value.uppercased()
    }

    /// A list title: 1 to 1,024 bytes that are not blank.
    public static func listTitle(_ title: String) throws -> String {
        guard !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "title must not be blank")
        }
        guard Truncation.byteCount(title) <= Limits.maxListTitleBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "title is longer than \(Limits.maxListTitleBytes) bytes"
            )
        }
        return title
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
