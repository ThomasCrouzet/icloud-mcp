import CoreGraphics
import CoreLocation
import Dispatch
import EventKit
import Foundation
import HelperCore

/// EventKit implementation of `ReminderStore`. Each call uses a new
/// `EKEventStore`, so a write always starts from fresh data and two
/// requests never share mutable framework state.
public final class EventKitStore: ReminderStore, @unchecked Sendable {
    private let fetchTimeout: TimeInterval

    public init(fetchTimeout: TimeInterval = Limits.eventKitBudgetSeconds) {
        self.fetchTimeout = fetchTimeout
    }

    public func authorizationStatus() -> AuthorizationStatus {
        Self.map(EKEventStore.authorizationStatus(for: .reminder))
    }

    public func requestAccess(timeout: TimeInterval) -> AuthorizationStatus {
        let store = EKEventStore()
        let done = DispatchSemaphore(value: 0)
        store.requestFullAccessToReminders { _, _ in
            done.signal()
        }
        _ = done.wait(timeout: .now() + timeout)
        return authorizationStatus()
    }

    public func lists() throws -> [ListRecord] {
        let store = EKEventStore()
        let defaultID = store.defaultCalendarForNewReminders()?.calendarIdentifier
        return store.calendars(for: .reminder).map { calendar in
            Self.record(calendar, defaultID: defaultID)
        }
    }

    public func reminders(listIDs: [String]?, completed: Bool?) throws -> [ReminderRecord] {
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

    public func reminder(id: String) throws -> ReminderRecord? {
        let store = EKEventStore()
        guard let item = store.calendarItem(withIdentifier: id) as? EKReminder else { return nil }
        return Self.record(item)
    }

    public func create(_ draft: ReminderDraft) throws -> ReminderRecord {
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
        item.location = draft.location
        item.alarms = draft.alarms.map(Self.alarm)
        item.recurrenceRules = draft.recurrence.map { [Self.rule($0)] }
        item.isCompleted = draft.completed
        if let completionDate = draft.completionDate {
            item.completionDate = completionDate
        }
        do {
            try store.save(item, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the save")
        }
        return Self.record(item)
    }

    public func update(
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
        switch changes.location {
        case .absent: break
        case .clear: item.location = nil
        case .set(let location): item.location = location
        }
        switch changes.alarms {
        case .absent: break
        case .clear: item.alarms = nil
        case .set(let alarms): item.alarms = alarms.map(Self.alarm)
        }
        switch changes.recurrence {
        case .absent: break
        case .clear: item.recurrenceRules = nil
        case .set(let recurrence): item.recurrenceRules = [Self.rule(recurrence)]
        }
        switch changes.completed {
        case .absent: break
        case .clear: break
        case .set(let completed):
            item.isCompleted = completed
            if !completed { item.completionDate = nil }
        }
        // The completion date goes last: EventKit can replace it when the
        // completion state changes.
        switch changes.completionDate {
        case .absent: break
        case .clear:
            item.completionDate = nil
            item.isCompleted = false
        case .set(let completionDate):
            item.completionDate = completionDate
            item.isCompleted = true
        }
        do {
            try store.save(item, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the save")
        }
        return Self.record(item)
    }

    public func delete(id: String, check: (ReminderRecord) throws -> Void) throws {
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
        let dates = DateComponentsCodec.decode(due: item.dueDateComponents, start: item.startDateComponents)
        return ReminderRecord(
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
            due: dates.due,
            start: dates.start,
            alarms: (item.alarms ?? []).compactMap(alarmRecord),
            recurrence: item.recurrenceRules?.first.map(recurrenceRecord),
            location: item.location ?? "",
            created: item.creationDate,
            lastModified: item.lastModifiedDate
        )
    }

    static func record(_ calendar: EKCalendar, defaultID: String?) -> ListRecord {
        ListRecord(
            id: calendar.calendarIdentifier,
            title: calendar.title,
            sourceTitle: calendar.source?.title ?? "",
            sourceType: map(calendar.source?.sourceType),
            allowsModify: calendar.allowsContentModifications && !calendar.isImmutable,
            isDefault: calendar.calendarIdentifier == defaultID,
            color: colorText(calendar.cgColor)
        )
    }

    static func components(_ value: ReminderDate) -> DateComponents {
        DateComponentsCodec.components(value)
    }

    // MARK: - Alarms, recurrence, and colors

    static func alarm(_ record: AlarmRecord) -> EKAlarm {
        switch record {
        case .absolute(let date):
            return EKAlarm(absoluteDate: date)
        case .relative(let seconds):
            return EKAlarm(relativeOffset: TimeInterval(seconds))
        case .proximity(let proximity, let location):
            let alarm = EKAlarm(relativeOffset: 0)
            alarm.proximity = proximity == .enter ? .enter : .leave
            let structured = EKStructuredLocation(title: location.title)
            structured.geoLocation = CLLocation(
                latitude: location.latitude,
                longitude: location.longitude
            )
            if let radius = location.radiusMeters {
                structured.radius = Double(radius)
            }
            alarm.structuredLocation = structured
            return alarm
        }
    }

    /// Maps a stored alarm back to the contract. An alarm that carries an
    /// instant is absolute; one that carries a place is a proximity alarm;
    /// every other alarm is relative to the due value.
    static func alarmRecord(_ alarm: EKAlarm) -> AlarmRecord? {
        if let date = alarm.absoluteDate {
            return .absolute(date)
        }
        if alarm.proximity != .none, let structured = alarm.structuredLocation {
            let coordinate = structured.geoLocation?.coordinate
            let location = AlarmLocation(
                title: structured.title ?? "",
                latitude: coordinate?.latitude ?? 0,
                longitude: coordinate?.longitude ?? 0,
                radiusMeters: structured.radius > 0 ? Int(structured.radius.rounded()) : nil
            )
            return .proximity(alarm.proximity == .leave ? .leave : .enter, location: location)
        }
        return .relative(seconds: Int(alarm.relativeOffset.rounded()))
    }

    static func rule(_ record: RecurrenceRecord) -> EKRecurrenceRule {
        var weekdays: [EKRecurrenceDayOfWeek] = []
        for (index, code) in record.daysOfWeek.enumerated() {
            guard let number = WeekdayCode.number(code), let day = EKWeekday(rawValue: number) else {
                continue
            }
            let position = record.setPositions.isEmpty ? 0 : record.setPositions[index]
            weekdays.append(EKRecurrenceDayOfWeek(day, weekNumber: position))
        }
        return EKRecurrenceRule(
            recurrenceWith: frequency(record.frequency),
            interval: record.interval,
            daysOfTheWeek: weekdays.isEmpty ? nil : weekdays,
            daysOfTheMonth: numbers(record.daysOfMonth),
            monthsOfTheYear: numbers(record.monthsOfYear),
            weeksOfTheYear: numbers(record.weeksOfYear),
            daysOfTheYear: numbers(record.daysOfYear),
            setPositions: nil,
            end: record.end.map(ruleEnd)
        )
    }

    static func numbers(_ values: [Int]) -> [NSNumber]? {
        values.isEmpty ? nil : values.map { NSNumber(value: $0) }
    }

    static func frequency(_ value: RecurrenceFrequency) -> EKRecurrenceFrequency {
        switch value {
        case .daily: return .daily
        case .weekly: return .weekly
        case .monthly: return .monthly
        case .yearly: return .yearly
        }
    }

    static func frequency(_ value: EKRecurrenceFrequency) -> RecurrenceFrequency {
        switch value {
        case .daily: return .daily
        case .weekly: return .weekly
        case .monthly: return .monthly
        case .yearly: return .yearly
        @unknown default: return .daily
        }
    }

    static func ruleEnd(_ end: RecurrenceEnd) -> EKRecurrenceEnd {
        switch end {
        case .count(let value):
            return EKRecurrenceEnd(occurrenceCount: value)
        case .until(let date):
            return EKRecurrenceEnd(end: date)
        }
    }

    static func ruleEnd(_ end: EKRecurrenceEnd) -> RecurrenceEnd? {
        if end.occurrenceCount > 0 {
            return .count(end.occurrenceCount)
        }
        guard let date = end.endDate else { return nil }
        return .until(date)
    }

    static func recurrenceRecord(_ rule: EKRecurrenceRule) -> RecurrenceRecord {
        var daysOfWeek: [String] = []
        var positions: [Int] = []
        for day in rule.daysOfTheWeek ?? [] {
            guard let code = WeekdayCode.code(day.dayOfTheWeek.rawValue) else { continue }
            daysOfWeek.append(code)
            positions.append(day.weekNumber)
        }
        let keepPositions = positions.contains { $0 != 0 }
        return RecurrenceRecord(
            frequency: frequency(rule.frequency),
            interval: max(rule.interval, 1),
            daysOfWeek: daysOfWeek,
            setPositions: keepPositions ? positions : [],
            daysOfMonth: (rule.daysOfTheMonth ?? []).map { $0.intValue },
            monthsOfYear: (rule.monthsOfTheYear ?? []).map { $0.intValue },
            weeksOfYear: (rule.weeksOfTheYear ?? []).map { $0.intValue },
            daysOfYear: (rule.daysOfTheYear ?? []).map { $0.intValue },
            end: rule.recurrenceEnd.flatMap(ruleEnd)
        )
    }

    /// Upper case #RRGGBB or #RRGGBBAA. Empty when the store reports no
    /// color, or a color that is not RGB.
    static func colorText(_ color: CGColor?) -> String {
        guard let color else { return "" }
        var converted = color
        if let target = CGColorSpace(name: CGColorSpace.sRGB),
           let space = color.colorSpace, space != target,
           let mapped = color.converted(to: target, intent: .defaultIntent, options: nil) {
            converted = mapped
        }
        guard let components = converted.components, components.count >= 3 else { return "" }
        func byte(_ value: CGFloat) -> Int {
            min(max(Int((value * 255).rounded()), 0), 255)
        }
        var text = String(
            format: "#%02X%02X%02X",
            byte(components[0]),
            byte(components[1]),
            byte(components[2])
        )
        if components.count >= 4 {
            text += String(format: "%02X", byte(components[3]))
        }
        return text
    }

    static func cgColor(_ text: String) -> CGColor? {
        guard !text.isEmpty else { return nil }
        let digits = Array(text.dropFirst())
        guard let space = CGColorSpace(name: CGColorSpace.sRGB) else { return nil }
        var components: [CGFloat] = []
        var index = 0
        while index + 1 < digits.count {
            guard let byte = UInt8(String(digits[index...index + 1]), radix: 16) else { return nil }
            components.append(CGFloat(byte) / 255)
            index += 2
        }
        guard components.count == 3 || components.count == 4 else { return nil }
        if components.count == 3 {
            components.append(1)
        }
        return CGColor(colorSpace: space, components: components)
    }

    // MARK: - Lists

    public func createList(_ draft: ListDraft) throws -> ListRecord {
        let store = EKEventStore()
        guard let source = Self.remindersSource(store) else {
            throw StoreError.unavailable("the Reminders store has no source for a new list")
        }
        let siblings = store.calendars(for: .reminder)
            .filter { $0.source?.sourceIdentifier == source.sourceIdentifier }
        guard !siblings.contains(where: { $0.title == draft.title }) else {
            throw StoreError.listExists
        }
        let calendar = EKCalendar(for: .reminder, eventStore: store)
        calendar.title = draft.title
        calendar.source = source
        if let color = Self.cgColor(draft.color) {
            calendar.cgColor = color
        }
        do {
            try store.saveCalendar(calendar, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the calendar save")
        }
        return Self.record(
            calendar,
            defaultID: store.defaultCalendarForNewReminders()?.calendarIdentifier
        )
    }

    public func updateList(
        id: String,
        prepare: (ListRecord) throws -> ListChanges
    ) throws -> ListRecord {
        let store = EKEventStore()
        guard let calendar = store.calendar(withIdentifier: id),
              calendar.allowedEntityTypes.contains(.reminder)
        else {
            throw StoreError.listNotFound
        }
        guard calendar.allowsContentModifications, !calendar.isImmutable else {
            throw StoreError.readOnlyList(calendar.title)
        }
        let defaultID = store.defaultCalendarForNewReminders()?.calendarIdentifier
        let changes = try prepare(Self.record(calendar, defaultID: defaultID))
        if let title = changes.title, title != calendar.title {
            let siblings = store.calendars(for: .reminder).filter {
                $0.calendarIdentifier != id &&
                    $0.source?.sourceIdentifier == calendar.source?.sourceIdentifier
            }
            guard !siblings.contains(where: { $0.title == title }) else {
                throw StoreError.listExists
            }
            calendar.title = title
        }
        if let color = changes.color, let converted = Self.cgColor(color) {
            calendar.cgColor = converted
        }
        do {
            try store.saveCalendar(calendar, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the calendar save")
        }
        // Read the list again from a new store: iCloud can keep the old
        // color and the old title.
        let fresh = EKEventStore()
        guard let stored = fresh.calendar(withIdentifier: id) else {
            throw StoreError.listNotFound
        }
        return Self.record(
            stored,
            defaultID: fresh.defaultCalendarForNewReminders()?.calendarIdentifier
        )
    }

    public func deleteList(id: String, check: (ListRecord, Int) throws -> Void) throws -> Int {
        let store = EKEventStore()
        guard let calendar = store.calendar(withIdentifier: id),
              calendar.allowedEntityTypes.contains(.reminder)
        else {
            throw StoreError.listNotFound
        }
        guard calendar.allowsContentModifications, !calendar.isImmutable else {
            throw StoreError.readOnlyList(calendar.title)
        }
        let count = try reminders(listIDs: [id], completed: nil).count
        try check(
            Self.record(calendar, defaultID: store.defaultCalendarForNewReminders()?.calendarIdentifier),
            count
        )
        do {
            try store.removeCalendar(calendar, commit: true)
        } catch {
            throw StoreError.failed("EventKit refused the delete")
        }
        return count
    }

    static func remindersSource(_ store: EKEventStore) -> EKSource? {
        if let source = store.defaultCalendarForNewReminders()?.source {
            return source
        }
        let calendars = store.calendars(for: .reminder)
        if let source = calendars.first?.source {
            return source
        }
        return store.sources.first { $0.sourceType == .calDAV }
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
