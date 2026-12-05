import Foundation
import HelperCore

public struct SearchQuery: Sendable, Equatable {
    public var listIDs: [String]?
    public var completed: Bool?
    public var dueFrom: Date?
    public var dueTo: Date?
    public var text: String?
    public var limit: Int = Limits.defaultSearchLimit

    public static let allowedKeys: Set<String> = [
        "list_ids", "completed", "due_from", "due_to", "text", "limit",
    ]

    public init(args: JSONObject) throws {
        try args.rejectUnknown(allowed: Self.allowedKeys)
        listIDs = try FieldChecks.listIDs(args["list_ids"])
        completed = try args.optionalBool("completed")
        text = try args.optionalString("text").map(FieldChecks.searchText)

        let fromText = try args.optionalString("due_from")
        let toText = try args.optionalString("due_to")
        switch (fromText, toText) {
        case (nil, nil):
            break
        case (let from?, let to?):
            guard let fromDate = DateText.parseTimestamp(from) else {
                throw HelperError.validation(ErrorReason.invalidField, "due_from is not a timestamp")
            }
            guard let toDate = DateText.parseTimestamp(to) else {
                throw HelperError.validation(ErrorReason.invalidField, "due_to is not a timestamp")
            }
            guard fromDate <= toDate else {
                throw HelperError.validation(ErrorReason.invalidField, "due_from is after due_to")
            }
            guard toDate.timeIntervalSince(fromDate) <= Double(Limits.maxDueRangeDays) * 86_400 else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "due range is longer than \(Limits.maxDueRangeDays) days"
                )
            }
            dueFrom = fromDate
            dueTo = toDate
        default:
            throw HelperError.validation(
                ErrorReason.missingField,
                "due_from and due_to are both required or both absent"
            )
        }

        if let limit = try args.optionalInt("limit") {
            guard limit >= 1 else {
                throw HelperError.validation(ErrorReason.invalidField, "limit must be at least 1")
            }
            guard limit <= Limits.maxSearchLimit else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "limit must be at most \(Limits.maxSearchLimit)"
                )
            }
            self.limit = limit
        }
    }
}

public enum Search {
    /// Filters, orders, and caps reminders. Order: due ascending with null
    /// due last, then title, then id. The total order makes the result
    /// deterministic for equal due dates.
    public static func apply(
        query: SearchQuery,
        to reminders: [ReminderRecord]
    ) -> (reminders: [ReminderRecord], truncated: Bool) {
        var filtered = reminders.filter { reminder in
            matchesList(reminder, ids: query.listIDs)
                && matchesCompleted(reminder, completed: query.completed)
                && matchesDueRange(reminder, from: query.dueFrom, to: query.dueTo)
                && matchesText(reminder, text: query.text)
        }
        filtered.sort(by: precedes)
        let truncated = filtered.count > query.limit
        if truncated {
            filtered = Array(filtered.prefix(query.limit))
        }
        return (filtered, truncated)
    }

    public static func precedes(_ lhs: ReminderRecord, _ rhs: ReminderRecord) -> Bool {
        switch (lhs.due, rhs.due) {
        case (nil, nil):
            break
        case (nil, _):
            return false
        case (_, nil):
            return true
        case (let left?, let right?):
            let leftInstant = DateText.instant(for: left)
            let rightInstant = DateText.instant(for: right)
            if leftInstant != rightInstant {
                return leftInstant < rightInstant
            }
        }
        if lhs.title != rhs.title {
            return lhs.title < rhs.title
        }
        return lhs.id < rhs.id
    }

    private static func matchesList(_ reminder: ReminderRecord, ids: [String]?) -> Bool {
        guard let ids else { return true }
        return ids.contains(reminder.listID)
    }

    private static func matchesCompleted(_ reminder: ReminderRecord, completed: Bool?) -> Bool {
        guard let completed else { return true }
        return reminder.completed == completed
    }

    private static func matchesDueRange(_ reminder: ReminderRecord, from: Date?, to: Date?) -> Bool {
        guard let from, let to else { return true }
        guard let due = reminder.due else { return false }
        let instant = DateText.instant(for: due)
        return instant >= from && instant <= to
    }

    private static func matchesText(_ reminder: ReminderRecord, text: String?) -> Bool {
        guard let text, !text.isEmpty else { return true }
        let needle = text.lowercased()
        return reminder.title.lowercased().contains(needle)
            || reminder.notes.lowercased().contains(needle)
    }
}
