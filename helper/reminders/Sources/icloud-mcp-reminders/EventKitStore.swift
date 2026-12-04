import Dispatch
import EventKit
import Foundation
import RemindersCore

/// EventKit implementation of `ReminderStore`. Each call uses a new
/// `EKEventStore`, so a write always starts from fresh data and two
/// requests never share mutable framework state.
final class EventKitStore: ReminderStore, @unchecked Sendable {
    private let fetchTimeout: TimeInterval

    init(fetchTimeout: TimeInterval = Limits.eventKitBudgetSeconds) {
        self.fetchTimeout = fetchTimeout
    }

    func authorizationStatus() -> AuthorizationStatus {
        Self.map(EKEventStore.authorizationStatus(for: .reminder))
    }

    func requestAccess(timeout: TimeInterval) -> AuthorizationStatus {
        let store = EKEventStore()
        let done = DispatchSemaphore(value: 0)
        store.requestFullAccessToReminders { _, _ in
            done.signal()
        }
        _ = done.wait(timeout: .now() + timeout)
        return authorizationStatus()
    }

    func lists() throws -> [ListRecord] {
        let store = EKEventStore()
        let defaultID = store.defaultCalendarForNewReminders()?.calendarIdentifier
        return store.calendars(for: .reminder).map { calendar in
            ListRecord(
                id: calendar.calendarIdentifier,
                title: calendar.title,
                sourceTitle: calendar.source?.title ?? "",
                sourceType: Self.map(calendar.source?.sourceType),
                allowsModify: calendar.allowsContentModifications,
                isDefault: calendar.calendarIdentifier == defaultID
            )
        }
    }

    func reminders(listIDs: [String]?, completed: Bool?) throws -> [ReminderRecord] {
        let store = EKEventStore()
        var calendars: [EKCalendar]?
        if let listIDs {
            let wanted = Set(listIDs)
            let found = store.calendars(for: .reminder).filter { wanted.contains($0.calendarIdentifier) }
            // An empty calendar array would mean "every list" to EventKit.
            if found.isEmpty { return [] }
            calendars = found
        }
        let predicate: NSPredicate
        switch completed {
        case .some(true):
            predicate = store.predicateForCompletedReminders(
                withCompletionDateStarting: nil, ending: nil, calendars: calendars
            )
        case .some(false):
            predicate = store.predicateForIncompleteReminders(
                withDueDateStarting: nil, ending: nil, calendars: calendars
            )
        case .none:
            predicate = store.predicateForReminders(in: calendars)
        }

        let box = FetchBox()
        let done = DispatchSemaphore(value: 0)
        store.fetchReminders(matching: predicate) { reminders in
            box.set((reminders ?? []).map(Self.record))
            done.signal()
        }
        if done.wait(timeout: .now() + fetchTimeout) == .timedOut {
            throw HelperError.timeout(ErrorReason.workTimeout, "the reminders fetch did not finish in time")
        }
        return box.get()
    }

    func reminder(id: String) throws -> ReminderRecord? {
        let store = EKEventStore()
        guard let item = store.calendarItem(withIdentifier: id) as? EKReminder else { return nil }
        return Self.record(item)
    }

    func create(_ draft: ReminderDraft) throws -> ReminderRecord {
        let store = EKEventStore()
        guard let calendar = store.calendar(withIdentifier: draft.listID),
              calendar.allowedEntityTypes.contains(.reminder)
        else {
            throw StoreError.listNotFound
        }
        guard calendar.allowsContentModifications else {
            throw StoreError.readOnlyList(calendar.title)
        }
        let item = EKReminder(eventStore: store)
        item.calendar = calendar
        item.title = draft.title
        item.notes = draft.notes
        item.url = draft.url.flatMap(URL.init(string:))
        item.priority = draft.priority
        item.dueDateComponents = draft.due.map(Self.components)
        item.startDateComponents = draft.start.map(Self.components)
        item.isCompleted = draft.completed
        do {
            try store.save(item, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the save")
        }
        return Self.record(item)
    }

    func update(
        id: String,
        prepare: (ReminderRecord) throws -> ReminderChanges
    ) throws -> ReminderRecord {
        let store = EKEventStore()
        let item = try Self.writable(id: id, in: store)
        let changes = try prepare(Self.record(item))
        if let title = changes.title { item.title = title }
        switch changes.notes {
        case .absent: break
        case .clear: item.notes = nil
        case .set(let notes): item.notes = notes
        }
        switch changes.url {
        case .absent: break
        case .clear: item.url = nil
        case .set(let url): item.url = URL(string: url)
        }
        switch changes.priority {
        case .absent: break
        case .clear: item.priority = 0
        case .set(let priority): item.priority = priority
        }
        switch changes.due {
        case .absent: break
        case .clear: item.dueDateComponents = nil
        case .set(let due): item.dueDateComponents = Self.components(due)
        }
        switch changes.start {
        case .absent: break
        case .clear: item.startDateComponents = nil
        case .set(let start): item.startDateComponents = Self.components(start)
        }
        switch changes.completed {
        case .absent, .clear: break
        case .set(let completed): item.isCompleted = completed
        }
        do {
            try store.save(item, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the save")
        }
        return Self.record(item)
    }

    func delete(id: String, check: (ReminderRecord) throws -> Void) throws {
        let store = EKEventStore()
        let item = try Self.writable(id: id, in: store)
        try check(Self.record(item))
        do {
            try store.remove(item, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the delete")
        }
    }

    // MARK: - Mapping

    private static func writable(id: String, in store: EKEventStore) throws -> EKReminder {
        guard let item = store.calendarItem(withIdentifier: id) as? EKReminder else {
            throw StoreError.notFound
        }
        guard let calendar = item.calendar else {
            throw StoreError.notFound
        }
        guard calendar.allowsContentModifications else {
            throw StoreError.readOnlyList(calendar.title)
        }
        return item
    }

    static func map(_ status: EKAuthorizationStatus) -> AuthorizationStatus {
        switch status {
        case .fullAccess: return .fullAccess
        case .writeOnly: return .writeOnly
        case .denied: return .denied
        case .restricted: return .restricted
        case .notDetermined: return .notDetermined
        @unknown default: return .notDetermined
        }
    }

    static func map(_ type: EKSourceType?) -> SourceType {
        switch type {
        case .some(.local): return .local
        case .some(.calDAV): return .caldav
        case .some(.exchange): return .exchange
        default: return .other
        }
    }

    static func record(_ item: EKReminder) -> ReminderRecord {
        ReminderRecord(
            id: item.calendarItemIdentifier,
            externalID: item.calendarItemExternalIdentifier ?? "",
            listID: item.calendar?.calendarIdentifier ?? "",
            listTitle: item.calendar?.title ?? "",
            title: item.title ?? "",
            notes: item.notes ?? "",
            url: item.url?.absoluteString ?? "",
            priority: item.priority,
            completed: item.isCompleted,
            completionDate: item.completionDate,
            due: item.dueDateComponents.flatMap(value),
            start: item.startDateComponents.flatMap(value),
            hasRecurrence: item.hasRecurrenceRules,
            hasAlarms: item.hasAlarms,
            created: item.creationDate,
            lastModified: item.lastModifiedDate
        )
    }

    /// Components without an hour are an all-day value. Timed components
    /// without a zone are floating and resolve in the current zone.
    static func value(_ components: DateComponents) -> ReminderDate? {
        guard let year = components.year, let month = components.month, let day = components.day else {
            return nil
        }
        guard let hour = components.hour else {
            return .allDay(year: year, month: month, day: day)
        }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = components.timeZone ?? TimeZone.current
        let wall = DateComponents(
            year: year, month: month, day: day,
            hour: hour, minute: components.minute ?? 0, second: components.second ?? 0
        )
        guard let date = calendar.date(from: wall) else { return nil }
        return .timed(date, timeZoneName: components.timeZone?.identifier ?? "")
    }

    static func components(_ value: ReminderDate) -> DateComponents {
        var calendar = Calendar(identifier: .gregorian)
        switch value {
        case .allDay(let year, let month, let day):
            var components = DateComponents(year: year, month: month, day: day)
            components.calendar = calendar
            return components
        case .timed(let date, let name):
            let zone = TimeZone(identifier: name)
            calendar.timeZone = zone ?? TimeZone.current
            var components = calendar.dateComponents([.year, .month, .day, .hour, .minute, .second], from: date)
            components.calendar = calendar
            components.timeZone = zone
            return components
        }
    }
}

private final class FetchBox: @unchecked Sendable {
    private let lock = NSLock()
    private var records: [ReminderRecord] = []

    func set(_ newValue: [ReminderRecord]) {
        lock.lock()
        records = newValue
        lock.unlock()
    }

    func get() -> [ReminderRecord] {
        lock.lock()
        defer { lock.unlock() }
        return records
    }
}
