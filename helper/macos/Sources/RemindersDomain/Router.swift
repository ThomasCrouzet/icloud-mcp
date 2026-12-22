import Foundation
import HelperCore

public struct RouterContext: Sendable, Equatable {
    public var helperVersion: String
    public var macOSVersion: String
    public var allowRequestAccess: Bool
    /// IANA zone for a timed value that arrives without a zone name.
    public var defaultTimeZone: String

    public init(
        helperVersion: String,
        macOSVersion: String,
        allowRequestAccess: Bool,
        defaultTimeZone: String = "UTC"
    ) {
        self.helperVersion = helperVersion
        self.macOSVersion = macOSVersion
        self.allowRequestAccess = allowRequestAccess
        self.defaultTimeZone = defaultTimeZone
    }
}

/// Request router. Pure logic over the store protocol, so the tests drive it
/// with a fake store and never touch EventKit.
public struct RequestRouter: RequestHandling {
    private let store: any ReminderStore
    private let context: RouterContext
    private let mutations = MutationQueue()

    public init(store: any ReminderStore, context: RouterContext) {
        self.store = store
        self.context = context
    }

    public func handle(_ request: Request) throws -> JSONValue {
        try handle(request, abandoned: { false })
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        switch request.op {
        case .status:
            try request.args.rejectUnknown(allowed: [])
            return statusResult(store.authorizationStatus())
        case .requestAccess:
            try request.args.rejectUnknown(allowed: [])
            guard context.allowRequestAccess else {
                throw HelperError.authorization(
                    ErrorReason.notAllowed,
                    "the helper was not started with --request-access"
                )
            }
            let status = store.requestAccess(timeout: Limits.requestAccessSeconds)
            return statusResult(status)
        case .listLists, .search, .get, .create, .update, .delete,
             .createList, .updateList, .deleteList:
            break
        default:
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }

        try requireFullAccess()

        switch request.op {
        case .listLists:
            try request.args.rejectUnknown(allowed: [])
            return try listLists()
        case .search:
            let query = try SearchQuery(args: request.args)
            return try search(query)
        case .get:
            try request.args.rejectUnknown(allowed: ["id"])
            return try get(id: Self.requiredID(request.args, "id"))
        case .create:
            return try create(request.args, abandoned: abandoned)
        case .update:
            return try update(request.args, abandoned: abandoned)
        case .delete:
            return try delete(request.args, abandoned: abandoned)
        case .createList:
            return try createList(request.args, abandoned: abandoned)
        case .updateList:
            return try updateList(request.args, abandoned: abandoned)
        case .deleteList:
            return try deleteList(request.args, abandoned: abandoned)
        // An iCloud Drive, Photos, Maps, or Music operation never reaches this domain: the
        // first switch above refuses it as an unknown op. The cases stay so the
        // compiler asks for a decision when an operation is added.
        case .status, .requestAccess,
             .listItems, .readFile, .createFolder, .writeFile, .moveItem,
             .downloadItem, .evictItem, .listVersions, .readVersion, .restoreVersion,
             .listAlbums, .searchAssets, .getAsset, .exportAsset, .updateAsset,
             .createAlbum, .addToAlbum,
             .travelTime, .searchPlaces, .geocode, .reverseGeocode,
             .listPlaylists, .getPlaylist, .searchLibrary, .searchCatalog, .recentlyPlayed,
             .createPlaylist, .addTracks:
            throw HelperError.internalFailure("unreachable operation")
        }
    }

    private func requireFullAccess() throws {
        if let error = store.authorizationStatus().requiredAccessError() {
            throw error
        }
    }

    private func statusResult(_ status: AuthorizationStatus) -> JSONValue {
        var object = JSONObject()
        object["helper_version"] = .string(context.helperVersion)
        object["macos_version"] = .string(context.macOSVersion)
        object["authorization"] = .string(status.rawValue)
        return .object(object)
    }

    private func listLists() throws -> JSONValue {
        let all: [ListRecord]
        do {
            all = try store.lists()
        } catch {
            throw Self.mapStoreError(error)
        }
        let lists = all.sorted { lhs, rhs in
            if lhs.title != rhs.title { return lhs.title < rhs.title }
            return lhs.id < rhs.id
        }
        let truncated = lists.count > Limits.maxListsReturned
        let visible = truncated ? Array(lists.prefix(Limits.maxListsReturned)) : lists
        var object = JSONObject()
        object["lists"] = .array(visible.map(\.json))
        object["truncated"] = .bool(truncated)
        return .object(object)
    }

    private func search(_ query: SearchQuery) throws -> JSONValue {
        let records: [ReminderRecord]
        do {
            records = try store.reminders(listIDs: query.listIDs, completed: query.completed)
        } catch {
            throw Self.mapStoreError(error)
        }
        let outcome = Search.apply(query: query, to: records)
        var object = JSONObject()
        object["reminders"] = .array(outcome.reminders.map(\.json))
        object["truncated"] = .bool(outcome.truncated)
        return .object(object)
    }

    private func get(id: String) throws -> JSONValue {
        let record: ReminderRecord?
        do {
            record = try store.reminder(id: id)
        } catch {
            throw Self.mapStoreError(error)
        }
        guard let record else {
            throw HelperError.notFound("reminder not found")
        }
        return Self.reminderResult(record)
    }

    private func create(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        try args.rejectUnknown(allowed: [
            "list_id", "title", "notes", "url", "priority",
            "due", "due_time_zone", "start", "completed",
            "location", "completion_date", "alarms", "notify_at_due", "recurrence",
        ])
        let listID = try Self.requiredID(args, "list_id")
        let title = try FieldChecks.title(args.requiredString("title"))
        let notes = try args.optionalString("notes").map(FieldChecks.notes)
        let url = try args.optionalString("url").map(FieldChecks.url)
        let priority = try FieldChecks.priority(args.optionalInt("priority") ?? 0)
        let zone = try args.updateString("due_time_zone")
        let due = try resolveDue(args.updateDate("due"), zone: zone, current: nil)
        let start = try resolveStart(args.updateDate("start"))
        let completedInput = try args.optionalBool("completed")
        let completed = completedInput ?? false
        let location = try args.updateString("location").mapValue(FieldChecks.location)
        let completionDate = try args.updateTimestamp("completion_date")
        let alarmInput = try args.updateAlarms("alarms")
        let notifyAtDue = try args.optionalBool("notify_at_due")
        let recurrence = try args.updateRecurrence("recurrence")
        if completedInput == false, case .set = completionDate {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "completion_date contradicts completed false"
            )
        }
        // A timed due notifies by default, as a reminder created in
        // Reminders.app does.
        let alarms = try Self.resolveAlarms(
            alarmInput,
            notifyAtDue: notifyAtDue,
            effectiveDue: due.value,
            current: [],
            defaultNotify: true
        )

        let draft = ReminderDraft(
            listID: listID,
            title: title,
            notes: notes,
            url: url,
            priority: priority,
            due: due.value,
            start: start.value,
            completed: completed,
            completionDate: completionDate.value,
            location: location.value.flatMap { $0.isEmpty ? nil : $0 },
            alarms: alarms.value ?? [],
            recurrence: recurrence.value
        )
        let record: ReminderRecord
        do {
            record = try mutations.run(abandoned: abandoned) {
                let saved = try store.create(draft)
                return try keepStart(saved, wanted: draft.start)
            }
        } catch {
            throw Self.mapStoreError(error)
        }
        return Self.reminderResult(record)
    }

    private func update(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        try args.rejectUnknown(allowed: [
            "id", "if_last_modified", "title", "notes", "url", "priority",
            "due", "due_time_zone", "start", "completed",
            "location", "completion_date", "alarms", "notify_at_due", "recurrence",
        ])
        let id = try Self.requiredID(args, "id")
        let expected = try Self.requiredID(args, "if_last_modified")

        // Validate every field before the store is read.
        var base = ReminderChanges()
        if let value = args["title"] {
            guard let title = value.stringValue else {
                throw HelperError.validation(ErrorReason.invalidField, "title must be a string")
            }
            base.title = try FieldChecks.title(title)
        }
        base.notes = try args.updateString("notes").mapValue(FieldChecks.notes)
        base.url = try args.updateString("url").mapValue(FieldChecks.url)
        if let value = args["priority"] {
            if value.isNull {
                base.priority = .clear
            } else {
                guard let priority = value.intValue else {
                    throw HelperError.validation(ErrorReason.invalidField, "priority must be an integer")
                }
                base.priority = .set(try FieldChecks.priority(priority))
            }
        }
        let dueInput = try args.updateDate("due")
        let zone = try args.updateString("due_time_zone")
        base.start = try resolveStart(args.updateDate("start"))
        if let value = args["completed"] {
            guard let completed = value.boolValue else {
                throw HelperError.validation(ErrorReason.invalidField, "completed must be a boolean")
            }
            base.completed = .set(completed)
            if completed == false, case .set = try args.updateTimestamp("completion_date") {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "completion_date contradicts completed false"
                )
            }
        }
        base.location = try args.updateString("location").mapValue(FieldChecks.location)
        base.completionDate = try args.updateTimestamp("completion_date")
        let alarmInput = try args.updateAlarms("alarms")
        let notifyAtDue = try args.optionalBool("notify_at_due")
        base.recurrence = try args.updateRecurrence("recurrence")

        let record: ReminderRecord
        do {
            record = try mutations.run(abandoned: abandoned) {
                var wantedStart: ReminderDate?
                let saved = try store.update(id: id) { current in
                    try Self.checkPrecondition(expected: expected, current: current)
                    var changes = base
                    changes.due = try resolveDue(dueInput, zone: zone, current: current)
                    let effectiveDue: ReminderDate?
                    if changes.due.isClear {
                        effectiveDue = nil
                    } else {
                        effectiveDue = changes.due.value ?? current.due
                    }
                    changes.alarms = try Self.resolveAlarms(
                        alarmInput,
                        notifyAtDue: notifyAtDue,
                        effectiveDue: effectiveDue,
                        current: current.alarms,
                        defaultNotify: false
                    )
                    changes.start = Self.ownedStart(changes, current: current)
                    wantedStart = changes.start.value ?? (changes.start.isClear ? nil : current.start)
                    return changes
                }
                try Self.checkSaved(saved, requested: base)
                return try keepStart(saved, wanted: wantedStart)
            }
        } catch {
            throw Self.mapStoreError(error)
        }
        return Self.reminderResult(record)
    }

    /// `start` belongs to the caller. When an update changes `due` and does
    /// not set `start`, send the current start value again, so EventKit
    /// does not copy the new due value into an empty start.
    static func ownedStart(_ changes: ReminderChanges, current: ReminderRecord) -> Update<ReminderDate> {
        guard changes.start.isAbsent, !changes.due.isAbsent else { return changes.start }
        return current.start.map { .set($0) } ?? .clear
    }

    /// EventKit can fill an empty start from due on save. When the caller
    /// wants no start and the saved item has one, clear it with a second
    /// save in the same serialized step.
    private func keepStart(_ saved: ReminderRecord, wanted: ReminderDate?) throws -> ReminderRecord {
        guard wanted == nil, saved.start != nil else { return saved }
        return try store.update(id: saved.id) { _ in
            var changes = ReminderChanges()
            changes.start = .clear
            return changes
        }
    }

    /// Compares the saved text fields with the requested values. EventKit
    /// merges a concurrent write from another process into the text, so a
    /// difference means that another write took part in this save.
    static func checkSaved(_ saved: ReminderRecord, requested: ReminderChanges) throws {
        var matches = true
        if let title = requested.title, saved.title != title { matches = false }
        if !textMatches(saved.notes, requested.notes, url: false) { matches = false }
        if !textMatches(saved.url, requested.url, url: true) { matches = false }
        guard matches else {
            throw HelperError.conflict(
                ErrorReason.stale,
                "another write changed the reminder during this update; the reminder stays as EventKit stored it",
                current: saved.lastModifiedToken
            )
        }
    }

    private static func textMatches(_ saved: String, _ requested: Update<String>, url: Bool) -> Bool {
        switch requested {
        case .absent:
            return true
        case .clear:
            return saved.isEmpty
        case .set(let value):
            if saved == value { return true }
            if url, let parsed = URL(string: value), saved == parsed.absoluteString { return true }
            return false
        }
    }

    private func delete(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        try args.rejectUnknown(allowed: ["id", "if_last_modified"])
        let id = try Self.requiredID(args, "id")
        let expected = try Self.requiredID(args, "if_last_modified")
        do {
            try mutations.run(abandoned: abandoned) {
                try store.delete(id: id) { current in
                    try Self.checkPrecondition(expected: expected, current: current)
                }
            }
        } catch {
            throw Self.mapStoreError(error)
        }
        var object = JSONObject()
        object["deleted"] = .bool(true)
        object["id"] = .string(id)
        return .object(object)
    }

    /// Combines the alarm list with the notify_at_due flag.
    /// - `alarms` replaces the stored list. JSON `null` clears it.
    /// - `notify_at_due` adds one absolute alarm at the due instant and keeps
    ///   the other alarms. A second call with the same due adds nothing.
    /// - On create a timed due notifies by default; on update the default
    ///   adds nothing.
    static func resolveAlarms(
        _ alarms: Update<[AlarmRecord]>,
        notifyAtDue: Bool?,
        effectiveDue: ReminderDate?,
        current: [AlarmRecord],
        defaultNotify: Bool
    ) throws -> Update<[AlarmRecord]> {
        if notifyAtDue == true, !alarms.isAbsent {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "notify_at_due cannot be combined with alarms"
            )
        }
        guard notifyAtDue ?? defaultNotify else { return alarms }
        guard case .timed(let instant, _)? = effectiveDue else {
            guard notifyAtDue == true else { return alarms }
            throw HelperError.validation(
                ErrorReason.invalidField,
                "notify_at_due needs a timed due value"
            )
        }
        var result = alarms.value ?? (alarms.isClear ? [] : current)
        let alreadyNotifies = result.contains { alarm in
            guard case .absolute(let date) = alarm else { return false }
            return abs(date.timeIntervalSince(instant)) < 0.5
        }
        if !alreadyNotifies {
            result.append(.absolute(instant))
        }
        guard result.count <= Limits.maxAlarms else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "the reminder would hold more than \(Limits.maxAlarms) alarms"
            )
        }
        return .set(result)
    }

    /// Compares a stored color with a requested one. An opaque #RRGGBB and
    /// its #RRGGBBFF form are the same color.
    static func colorMatches(_ stored: String, _ wanted: String) -> Bool {
        guard !stored.isEmpty else { return false }
        let left = stored.uppercased()
        let right = wanted.uppercased()
        if left == right { return true }
        if left.count == 9, right.count == 7, left.hasSuffix("FF") {
            return String(left.dropLast(2)) == right
        }
        if left.count == 7, right.count == 9, right.hasSuffix("FF") {
            return String(right.dropLast(2)) == left
        }
        return false
    }

    private func createList(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        try args.rejectUnknown(allowed: ["title", "color"])
        let title = try FieldChecks.listTitle(args.requiredString("title"))
        let color = try args.optionalString("color").map { try FieldChecks.color($0) } ?? ""
        let record: ListRecord
        do {
            record = try mutations.run(abandoned: abandoned) {
                try store.createList(ListDraft(title: title, color: color))
            }
        } catch {
            throw Self.mapStoreError(error)
        }
        return Self.listResult(record, colorApplied: true)
    }

    private func updateList(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        try args.rejectUnknown(allowed: ["id", "title", "color"])
        let id = try Self.requiredID(args, "id")
        var wanted = ListChanges()
        if let value = args["title"] {
            guard let text = value.stringValue else {
                throw HelperError.validation(ErrorReason.invalidField, "title must be a string")
            }
            wanted.title = try FieldChecks.listTitle(text)
        }
        if let value = args["color"] {
            guard let text = value.stringValue else {
                throw HelperError.validation(ErrorReason.invalidField, "color must be a string")
            }
            wanted.color = try FieldChecks.color(text)
        }
        guard wanted.title != nil || wanted.color != nil else {
            throw HelperError.validation(
                ErrorReason.missingField,
                "update_list needs title or color"
            )
        }
        let record: ListRecord
        do {
            record = try mutations.run(abandoned: abandoned) {
                try store.updateList(id: id) { _ in wanted }
            }
        } catch {
            throw Self.mapStoreError(error)
        }
        let applied = wanted.color.map { Self.colorMatches(record.color, $0) } ?? true
        return Self.listResult(record, colorApplied: applied)
    }

    private func deleteList(_ args: JSONObject, abandoned: () -> Bool) throws -> JSONValue {
        try args.rejectUnknown(allowed: ["id", "confirm_name", "delete_reminders"])
        let id = try Self.requiredID(args, "id")
        let confirmName = try args.requiredString("confirm_name")
        guard !confirmName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "confirm_name must be the exact current list title"
            )
        }
        let deleteReminders = try args.optionalBool("delete_reminders") ?? false
        let count: Int
        do {
            count = try mutations.run(abandoned: abandoned) {
                try store.deleteList(id: id) { record, reminders in
                    guard record.title == confirmName else {
                        throw HelperError.validation(
                            ErrorReason.invalidField,
                            "confirm_name does not match the list title"
                        )
                    }
                    guard !record.isDefault else {
                        throw HelperError.validation(
                            ErrorReason.defaultList,
                            "the default list cannot be deleted"
                        )
                    }
                    guard reminders == 0 || deleteReminders else {
                        throw HelperError.validation(
                            ErrorReason.listNotEmpty,
                            "the list holds \(reminders) reminders; pass delete_reminders=true to delete them"
                        )
                    }
                }
            }
        } catch {
            throw Self.mapStoreError(error)
        }
        var object = JSONObject()
        object["deleted"] = .bool(true)
        object["id"] = .string(id)
        object["title"] = .string(confirmName)
        object["deleted_reminders"] = .number(Double(count))
        return .object(object)
    }

    static func listResult(_ record: ListRecord, colorApplied: Bool) -> JSONValue {
        var object = JSONObject()
        object["list"] = record.json
        object["color_applied"] = .bool(colorApplied)
        return .object(object)
    }

    /// Combines a due value and a zone name.
    /// - A timed value takes the zone name, else the default zone. JSON
    ///   `null` for the zone makes it floating.
    /// - An all-day value has no zone.
    /// - A zone without a due value changes the zone of the current timed
    ///   due value and keeps its instant.
    func resolveDue(
        _ due: Update<ReminderDate>,
        zone: Update<String>,
        current: ReminderRecord?
    ) throws -> Update<ReminderDate> {
        let zoneName: Update<String>
        switch zone {
        case .absent:
            zoneName = .absent
        case .clear:
            zoneName = .clear
        case .set(let text):
            if let name = try FieldChecks.timeZoneName(text) {
                zoneName = .set(name)
            } else {
                zoneName = .clear
            }
        }

        switch due {
        case .clear:
            guard zoneName.isAbsent || zoneName.isClear else {
                throw HelperError.validation(ErrorReason.invalidField, "due_time_zone needs a timed due value")
            }
            return .clear
        case .set(let value):
            return .set(try Self.applyZone(zoneName, to: value, defaultZone: context.defaultTimeZone))
        case .absent:
            if zoneName.isAbsent { return .absent }
            guard let existing = current?.due, case .timed = existing else {
                throw HelperError.validation(ErrorReason.invalidField, "due_time_zone needs a timed due value")
            }
            return .set(try Self.applyZone(zoneName, to: existing, defaultZone: context.defaultTimeZone))
        }
    }

    func resolveStart(_ start: Update<ReminderDate>) throws -> Update<ReminderDate> {
        guard case .set(let value) = start else { return start }
        return .set(try Self.applyZone(.absent, to: value, defaultZone: context.defaultTimeZone))
    }

    static func applyZone(
        _ zone: Update<String>,
        to value: ReminderDate,
        defaultZone: String
    ) throws -> ReminderDate {
        switch value {
        case .allDay:
            if case .set = zone {
                throw HelperError.validation(ErrorReason.invalidField, "an all-day value has no time zone")
            }
            return value
        case .timed:
            switch zone {
            case .set(let name): return value.withTimeZone(name)
            case .clear: return value.withTimeZone("")
            case .absent: return value.withTimeZone(defaultZone)
            }
        }
    }

    static func requiredID(_ args: JSONObject, _ key: String) throws -> String {
        let text = try args.requiredString(key)
        guard !text.isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "\(key) must not be empty")
        }
        guard Truncation.byteCount(text) <= Limits.maxIdentifierBytes else {
            throw HelperError.validation(ErrorReason.fieldTooLarge, "\(key) is too long")
        }
        return text
    }

    static func reminderResult(_ record: ReminderRecord) -> JSONValue {
        var object = JSONObject()
        object["reminder"] = record.json
        return .object(object)
    }

    /// Exact string comparison of the precondition token. A nil stored
    /// last_modified cannot match, so it also reports a conflict.
    public static func checkPrecondition(expected: String, current: ReminderRecord) throws {
        guard let token = current.lastModifiedToken else {
            throw HelperError.conflict(
                ErrorReason.stale,
                "the reminder has no last_modified value",
                current: nil
            )
        }
        guard token == expected else {
            throw HelperError.conflict(
                ErrorReason.stale,
                "the reminder changed since it was read",
                current: token
            )
        }
    }

    public static func mapStoreError(_ error: Error) -> HelperError {
        if let helperError = error as? HelperError {
            return helperError
        }
        guard let storeError = error as? StoreError else {
            return .internalFailure("the reminders store failed")
        }
        switch storeError {
        case .notFound:
            return .notFound("reminder not found")
        case .listNotFound:
            return .notFound("list not found", reason: ErrorReason.listMissing)
        case .listExists:
            return .validation(ErrorReason.listExists, "a list with this title already exists")
        case .readOnlyList:
            return .authorization(ErrorReason.listReadOnly, "the list does not allow changes")
        case .failed(let message):
            return .internalFailure(message)
        case .unavailable(let message):
            return .unavailable(ErrorReason.eventKitError, message)
        }
    }
}

extension Update {
    func mapValue<Result: Sendable & Equatable>(
        _ transform: (Value) throws -> Result
    ) rethrows -> Update<Result> {
        switch self {
        case .absent: return .absent
        case .clear: return .clear
        case .set(let value): return .set(try transform(value))
        }
    }

    var value: Value? {
        if case .set(let value) = self { return value }
        return nil
    }
}

/// One serial queue for every write of one helper. A fetch, the
/// precondition check and the save of one request never interleave with
/// another write of the same helper.
final class MutationQueue: Sendable {
    private let queue = DispatchQueue(label: "io.github.thomascrouzet.icloud-mcp.reminders.mutations")

    /// Runs `work` on the queue. When `abandoned` returns true at the
    /// moment the queue reaches the request, the work does not run: the
    /// client already got a timeout reply.
    func run<Result>(abandoned: () -> Bool, _ work: () throws -> Result) throws -> Result {
        try queue.sync {
            guard !abandoned() else {
                throw HelperError.timeout(
                    ErrorReason.workTimeout,
                    "the change was not made because the request timed out before it started"
                )
            }
            return try work()
        }
    }
}
