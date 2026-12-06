import Foundation
import HelperCore

/// Reminders authorization, in contract spelling.
public enum AuthorizationStatus: String, Sendable, Equatable {
    case fullAccess = "full_access"
    case notDetermined = "not_determined"
    case denied
    case restricted
    case writeOnly = "write_only"

    /// Maps a status that is not `full_access` to the authorization error the
    /// contract requires for every op except status and request_access.
    public func requiredAccessError() -> HelperError? {
        switch self {
        case .fullAccess:
            return nil
        case .notDetermined:
            return .authorization(ErrorReason.tccNotDetermined, "reminders access was not requested yet")
        case .denied:
            return .authorization(ErrorReason.tccDenied, "reminders access is denied")
        case .restricted:
            return .authorization(ErrorReason.tccRestricted, "reminders access is restricted")
        case .writeOnly:
            return .authorization(ErrorReason.tccWriteOnly, "reminders access is write only")
        }
    }
}

public enum SourceType: String, Sendable, Equatable {
    case local
    case caldav
    case exchange
    case other
}

public struct ListRecord: Sendable, Equatable {
    public var id: String
    public var title: String
    public var sourceTitle: String
    public var sourceType: SourceType
    public var allowsModify: Bool
    public var isDefault: Bool
    /// Stored color as #RRGGBB or #RRGGBBAA. Empty when the store reports no
    /// color, or a color that is not RGB.
    public var color: String

    public init(
        id: String,
        title: String,
        sourceTitle: String,
        sourceType: SourceType,
        allowsModify: Bool,
        isDefault: Bool,
        color: String = ""
    ) {
        self.id = id
        self.title = title
        self.sourceTitle = sourceTitle
        self.sourceType = sourceType
        self.allowsModify = allowsModify
        self.isDefault = isDefault
        self.color = color
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["id"] = .string(id)
        object["title"] = .string(title)
        object["source_title"] = .string(sourceTitle)
        object["source_type"] = .string(sourceType.rawValue)
        object["allows_modify"] = .bool(allowsModify)
        object["is_default"] = .bool(isDefault)
        object["color"] = color.isEmpty ? .null : .string(color)
        return .object(object)
    }
}

public struct ReminderRecord: Sendable, Equatable {
    public var id: String
    public var externalID: String
    public var listID: String
    public var listTitle: String
    public var title: String
    public var notes: String
    public var url: String
    public var priority: Int
    public var completed: Bool
    public var completionDate: Date?
    public var due: ReminderDate?
    public var start: ReminderDate?
    /// The stored alarms. Empty when the reminder has none.
    public var alarms: [AlarmRecord]
    /// The stored recurrence rule, or nil.
    public var recurrence: RecurrenceRecord?
    public var location: String
    public var created: Date?
    public var lastModified: Date?

    public init(
        id: String,
        externalID: String,
        listID: String,
        listTitle: String,
        title: String,
        notes: String,
        url: String,
        priority: Int,
        completed: Bool,
        completionDate: Date? = nil,
        due: ReminderDate? = nil,
        start: ReminderDate? = nil,
        alarms: [AlarmRecord] = [],
        recurrence: RecurrenceRecord? = nil,
        location: String = "",
        created: Date? = nil,
        lastModified: Date? = nil
    ) {
        self.id = id
        self.externalID = externalID
        self.listID = listID
        self.listTitle = listTitle
        self.title = title
        self.notes = notes
        self.url = url
        self.priority = priority
        self.completed = completed
        self.completionDate = completionDate
        self.due = due
        self.start = start
        self.alarms = alarms
        self.recurrence = recurrence
        self.location = location
        self.created = created
        self.lastModified = lastModified
    }

    /// Precondition token. Must use the same formatter as the response, so a
    /// caller can send back exactly what it read.
    public var lastModifiedToken: String? {
        lastModified.map(DateText.formatTimestamp)
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["id"] = .string(id)
        object["external_id"] = .string(externalID)
        object["list_id"] = .string(listID)
        object["list_title"] = .string(listTitle)
        object["title"] = .string(title)
        // Absent or empty notes and url are JSON null. EventKit does not
        // tell an empty value from a missing one.
        if notes.isEmpty {
            object["notes"] = .null
        } else {
            let notesValue = Truncation.notes(notes)
            object["notes"] = .string(notesValue.text)
            if notesValue.truncated {
                object["notes_truncated"] = .bool(true)
            }
        }
        object["url"] = url.isEmpty ? .null : .string(url)
        object["priority"] = .number(Double(priority))
        object["completed"] = .bool(completed)
        object["completion_date"] = completionDate.map { .string(DateText.formatTimestamp($0)) } ?? .null
        object["due"] = due.map { .string($0.outputValue) } ?? .null
        object["due_time_zone"] = .string(due?.timeZoneName ?? "")
        object["start"] = start.map { .string($0.outputValue) } ?? .null
        object["location"] = location.isEmpty ? .null : .string(location)
        object["alarms"] = .array(alarms.map(\.json))
        object["recurrence"] = recurrence?.json ?? .null
        object["created"] = created.map { .string(DateText.formatTimestamp($0)) } ?? .null
        object["last_modified"] = lastModified.map { .string(DateText.formatTimestamp($0)) } ?? .null
        return .object(object)
    }
}
