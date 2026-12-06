import Foundation
import HelperCore

/// Converts between contract date values and the date components that
/// EventKit stores. It has no EventKit dependency, so the tests cover it.
public enum DateComponentsCodec {
    /// Decodes the due and start components of one reminder.
    /// - Due: components without an hour are an all-day value.
    /// - Start: components without an hour are an all-day value. When the due
    ///   value is all-day, the start value is all-day too. EventKit adds an
    ///   hour to an all-day start on save, so the hour alone cannot tell.
    public static func decode(
        due: DateComponents?,
        start: DateComponents?,
        floatingZone: TimeZone = .current
    ) -> (due: ReminderDate?, start: ReminderDate?) {
        let dueValue = due.flatMap { value($0, allDay: false, floatingZone: floatingZone) }
        var dueIsAllDay = false
        if case .allDay = dueValue { dueIsAllDay = true }
        let startValue = start.flatMap { value($0, allDay: dueIsAllDay, floatingZone: floatingZone) }
        return (dueValue, startValue)
    }

    /// Components without an hour, or `allDay`, give an all-day value.
    /// Timed components without a zone are floating and resolve in
    /// `floatingZone`.
    public static func value(
        _ components: DateComponents,
        allDay: Bool,
        floatingZone: TimeZone = .current
    ) -> ReminderDate? {
        guard let year = components.year, let month = components.month, let day = components.day else {
            return nil
        }
        guard !allDay, let hour = components.hour else {
            return .allDay(year: year, month: month, day: day)
        }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = components.timeZone ?? floatingZone
        let wall = DateComponents(
            year: year, month: month, day: day,
            hour: hour, minute: components.minute ?? 0, second: components.second ?? 0
        )
        guard let date = calendar.date(from: wall) else { return nil }
        return .timed(date, timeZoneName: components.timeZone?.identifier ?? "")
    }

    /// Encodes a value. An all-day value has no hour and no zone.
    public static func components(
        _ value: ReminderDate,
        floatingZone: TimeZone = .current
    ) -> DateComponents {
        var calendar = Calendar(identifier: .gregorian)
        switch value {
        case .allDay(let year, let month, let day):
            var components = DateComponents(year: year, month: month, day: day)
            components.calendar = calendar
            return components
        case .timed(let date, let name):
            let zone = TimeZone(identifier: name)
            calendar.timeZone = zone ?? floatingZone
            var components = calendar.dateComponents([.year, .month, .day, .hour, .minute, .second], from: date)
            components.calendar = calendar
            components.timeZone = zone
            return components
        }
    }
}
