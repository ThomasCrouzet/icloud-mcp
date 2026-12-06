import Foundation
import HelperCore

/// A reminder date value. All-day values are floating calendar days; timed
/// values carry an instant and an optional IANA zone name.
public enum ReminderDate: Sendable, Equatable {
    case allDay(year: Int, month: Int, day: Int)
    case timed(Date, timeZoneName: String)

    public var timeZoneName: String {
        if case .timed(_, let name) = self { return name }
        return ""
    }

    public var outputValue: String {
        switch self {
        case .allDay(let year, let month, let day):
            return DateText.dayText(year: year, month: month, day: day)
        case .timed(let date, _):
            return DateText.formatTimestamp(date)
        }
    }

    public func withTimeZone(_ name: String) -> ReminderDate {
        guard case .timed(let date, _) = self else { return self }
        return .timed(date, timeZoneName: name)
    }
}

/// Date parsing and formatting for the contract.
/// Timestamps: RFC 3339 UTC with exactly three fractional digits.
/// Date values: a floating day (`YYYY-MM-DD`) or an offset date-time.
public enum DateText {
    public static let utc = TimeZone(identifier: "UTC")!

    public static func dayText(year: Int, month: Int, day: Int) -> String {
        String(format: "%04d-%02d-%02d", year, month, day)
    }

    /// Formats an instant as RFC 3339 UTC with millisecond precision.
    /// The value is truncated, never rounded, so a stored millisecond never
    /// moves to the next second.
    public static func formatTimestamp(_ date: Date) -> String {
        let milliseconds = Int64((date.timeIntervalSince1970 * 1000).rounded(.down))
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = utc
        let whole = Date(timeIntervalSince1970: Double(milliseconds) / 1000)
        let parts = calendar.dateComponents(
            [.year, .month, .day, .hour, .minute, .second],
            from: whole
        )
        let milli = Int(((milliseconds % 1000) + 1000) % 1000)
        return String(
            format: "%04d-%02d-%02dT%02d:%02d:%02d.%03dZ",
            parts.year ?? 1970,
            parts.month ?? 1,
            parts.day ?? 1,
            parts.hour ?? 0,
            parts.minute ?? 0,
            parts.second ?? 0,
            milli
        )
    }

    /// Parses a floating day. Returns nil for anything else.
    public static func parseDay(_ text: String) -> (year: Int, month: Int, day: Int)? {
        let bytes = Array(text.utf8)
        guard bytes.count == 10, bytes[4] == 45, bytes[7] == 45 else { return nil }
        guard let year = digits(bytes, 0, 4),
              let month = digits(bytes, 5, 2),
              let day = digits(bytes, 8, 2)
        else { return nil }
        guard validDay(year: year, month: month, day: day) else { return nil }
        return (year, month, day)
    }

    /// Parses a date value: a day or an offset date-time.
    public static func parseValue(_ text: String) -> ReminderDate? {
        if let day = parseDay(text) {
            return .allDay(year: day.year, month: day.month, day: day.day)
        }
        guard let parsed = parseDateTime(text) else { return nil }
        return .timed(parsed.date, timeZoneName: "")
    }

    /// Parses an RFC 3339 instant. The offset is required.
    public static func parseTimestamp(_ text: String) -> Date? {
        parseDateTime(text)?.date
    }

    public struct ParsedDateTime: Sendable, Equatable {
        public var date: Date
        public var offsetMinutes: Int
    }

    public static func parseDateTime(_ text: String) -> ParsedDateTime? {
        let bytes = Array(text.utf8)
        guard bytes.count >= 20 else { return nil }
        guard bytes[4] == 45, bytes[7] == 45, bytes[10] == 84 else { return nil }
        guard let year = digits(bytes, 0, 4),
              let month = digits(bytes, 5, 2),
              let day = digits(bytes, 8, 2),
              let hour = digits(bytes, 11, 2),
              let minute = digits(bytes, 14, 2),
              let second = digits(bytes, 17, 2)
        else { return nil }
        guard bytes[13] == 58, bytes[16] == 58 else { return nil }
        guard validDay(year: year, month: month, day: day) else { return nil }
        guard hour < 24, minute < 60, second < 60 else { return nil }

        var index = 19
        var fraction = 0.0
        if index < bytes.count, bytes[index] == 46 {
            index += 1
            var scale = 0.1
            var count = 0
            while index < bytes.count, bytes[index] >= 48, bytes[index] <= 57, count < 9 {
                fraction += Double(bytes[index] - 48) * scale
                scale /= 10
                index += 1
                count += 1
            }
            guard count > 0 else { return nil }
        }

        var offsetMinutes = 0
        if index < bytes.count, bytes[index] == 90 || bytes[index] == 122 {
            index += 1
        } else if index < bytes.count, bytes[index] == 43 || bytes[index] == 45 {
            let sign = bytes[index] == 45 ? -1 : 1
            index += 1
            guard let offsetHour = digits(bytes, index, 2) else { return nil }
            index += 2
            guard index < bytes.count, bytes[index] == 58 else { return nil }
            index += 1
            guard let offsetMinute = digits(bytes, index, 2) else { return nil }
            index += 2
            guard offsetHour < 24, offsetMinute < 60 else { return nil }
            offsetMinutes = sign * (offsetHour * 60 + offsetMinute)
        } else {
            return nil
        }
        guard index == bytes.count else { return nil }

        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = utc
        var components = DateComponents()
        components.year = year
        components.month = month
        components.day = day
        components.hour = hour
        components.minute = minute
        components.second = second
        guard let base = calendar.date(from: components) else { return nil }
        let check = calendar.dateComponents(
            [.year, .month, .day, .hour, .minute, .second],
            from: base
        )
        guard componentsValueMatches(components, check) else { return nil }

        let epoch = base.timeIntervalSince1970 - Double(offsetMinutes * 60) + fraction
        return ParsedDateTime(date: Date(timeIntervalSince1970: epoch), offsetMinutes: offsetMinutes)
    }

    /// Start of the value as an instant. All-day values use UTC midnight.
    public static func instant(for value: ReminderDate) -> Date {
        switch value {
        case .allDay(let year, let month, let day):
            var calendar = Calendar(identifier: .gregorian)
            calendar.timeZone = utc
            return calendar.date(from: DateComponents(year: year, month: month, day: day))
                ?? Date(timeIntervalSince1970: 0)
        case .timed(let date, _):
            return date
        }
    }

    public static func validTimeZoneName(_ name: String) -> Bool {
        !name.isEmpty && TimeZone(identifier: name) != nil
    }

    private static func componentsValueMatches(
        _ expected: DateComponents,
        _ actual: DateComponents
    ) -> Bool {
        expected.year == actual.year
            && expected.month == actual.month
            && expected.day == actual.day
            && expected.hour == actual.hour
            && expected.minute == actual.minute
            && expected.second == actual.second
    }

    private static func validDay(year: Int, month: Int, day: Int) -> Bool {
        guard (1...9999).contains(year), (1...12).contains(month), (1...31).contains(day) else {
            return false
        }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = utc
        guard let date = calendar.date(from: DateComponents(year: year, month: month, day: day)) else {
            return false
        }
        let check = calendar.dateComponents([.year, .month, .day], from: date)
        return check.year == year && check.month == month && check.day == day
    }

    private static func digits(_ bytes: [UInt8], _ start: Int, _ count: Int) -> Int? {
        guard start >= 0, start + count <= bytes.count else { return nil }
        var value = 0
        for index in start..<(start + count) {
            let byte = bytes[index]
            guard byte >= 48, byte <= 57 else { return nil }
            value = value * 10 + Int(byte - 48)
        }
        return value
    }
}
