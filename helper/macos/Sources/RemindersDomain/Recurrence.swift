import Foundation
import HelperCore

/// EventKit repeat frequencies. There is no hourly or per-minute frequency in
/// the public API.
public enum RecurrenceFrequency: String, Sendable, Equatable {
    case daily
    case weekly
    case monthly
    case yearly
}

/// When a recurrence stops: after a number of occurrences or at a date.
public enum RecurrenceEnd: Sendable, Equatable {
    case count(Int)
    case until(Date)

    public var json: JSONValue {
        var object = JSONObject()
        switch self {
        case .count(let value):
            object["count"] = .number(Double(value))
        case .until(let date):
            object["until"] = .string(DateText.formatTimestamp(date))
        }
        return .object(object)
    }
}

/// The weekday codes of the contract. They follow ISO 8601, so they do not
/// depend on the first day of the week of the user locale.
public enum WeekdayCode {
    public static let order = ["MO", "TU", "WE", "TH", "FR", "SA", "SU"]

    /// EventKit weekday numbers: 1 is Sunday and 7 is Saturday.
    public static func number(_ code: String) -> Int? {
        switch code {
        case "MO": return 2
        case "TU": return 3
        case "WE": return 4
        case "TH": return 5
        case "FR": return 6
        case "SA": return 7
        case "SU": return 1
        default: return nil
        }
    }

    public static func code(_ number: Int) -> String? {
        switch number {
        case 1: return "SU"
        case 2: return "MO"
        case 3: return "TU"
        case 4: return "WE"
        case 5: return "TH"
        case 6: return "FR"
        case 7: return "SA"
        default: return nil
        }
    }
}

/// One EventKit recurrence rule. The rule is immutable in EventKit, so an
/// update builds a new value.
public struct RecurrenceRecord: Sendable, Equatable {
    public var frequency: RecurrenceFrequency
    public var interval: Int
    /// Weekday codes such as "MO". Empty when the rule does not select days.
    public var daysOfWeek: [String]
    /// One entry for each weekday, for a rule such as the last Friday of the
    /// month. Empty when the weekdays are plain.
    public var setPositions: [Int]
    public var daysOfMonth: [Int]
    public var monthsOfYear: [Int]
    public var weeksOfYear: [Int]
    public var daysOfYear: [Int]
    public var end: RecurrenceEnd?

    public init(
        frequency: RecurrenceFrequency,
        interval: Int = 1,
        daysOfWeek: [String] = [],
        setPositions: [Int] = [],
        daysOfMonth: [Int] = [],
        monthsOfYear: [Int] = [],
        weeksOfYear: [Int] = [],
        daysOfYear: [Int] = [],
        end: RecurrenceEnd? = nil
    ) {
        self.frequency = frequency
        self.interval = interval
        self.daysOfWeek = daysOfWeek
        self.setPositions = setPositions
        self.daysOfMonth = daysOfMonth
        self.monthsOfYear = monthsOfYear
        self.weeksOfYear = weeksOfYear
        self.daysOfYear = daysOfYear
        self.end = end
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["frequency"] = .string(frequency.rawValue)
        object["interval"] = .number(Double(interval))
        if !daysOfWeek.isEmpty {
            object["days_of_week"] = .array(daysOfWeek.map { .string($0) })
        }
        if !setPositions.isEmpty {
            object["set_positions"] = .array(setPositions.map { .number(Double($0)) })
        }
        if !daysOfMonth.isEmpty {
            object["days_of_month"] = .array(daysOfMonth.map { .number(Double($0)) })
        }
        if !monthsOfYear.isEmpty {
            object["months_of_year"] = .array(monthsOfYear.map { .number(Double($0)) })
        }
        if !weeksOfYear.isEmpty {
            object["weeks_of_year"] = .array(weeksOfYear.map { .number(Double($0)) })
        }
        if !daysOfYear.isEmpty {
            object["days_of_year"] = .array(daysOfYear.map { .number(Double($0)) })
        }
        object["end"] = end?.json ?? .null
        return .object(object)
    }

    public static func argument(_ value: JSONValue) throws -> RecurrenceRecord {
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.invalidField, "recurrence must be an object")
        }
        try object.rejectUnknown(allowed: [
            "frequency", "interval", "days_of_week", "set_positions", "days_of_month",
            "months_of_year", "weeks_of_year", "days_of_year", "end",
        ])
        guard let rawFrequency = object["frequency"],
              let text = rawFrequency.stringValue,
              let frequency = RecurrenceFrequency(rawValue: text)
        else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "recurrence frequency must be daily, weekly, monthly, or yearly"
            )
        }
        let interval = try object.optionalInt("interval") ?? 1
        guard (1...Limits.maxRecurrenceInterval).contains(interval) else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "recurrence interval must be from 1 to \(Limits.maxRecurrenceInterval)"
            )
        }
        let daysOfWeek = try weekdays(object["days_of_week"])
        let setPositions = try positions(object["set_positions"])
        if !setPositions.isEmpty {
            guard !daysOfWeek.isEmpty else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "set_positions needs days_of_week"
                )
            }
            guard setPositions.count == daysOfWeek.count else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "set_positions needs one entry for each days_of_week entry"
                )
            }
        }
        return RecurrenceRecord(
            frequency: frequency,
            interval: interval,
            daysOfWeek: daysOfWeek,
            setPositions: setPositions,
            daysOfMonth: try numbers(object["days_of_month"], key: "days_of_month", low: 1, high: 31),
            monthsOfYear: try numbers(object["months_of_year"], key: "months_of_year", low: 1, high: 12),
            weeksOfYear: try numbers(object["weeks_of_year"], key: "weeks_of_year", low: 1, high: 53),
            daysOfYear: try numbers(object["days_of_year"], key: "days_of_year", low: 1, high: 366),
            end: try recurrenceEnd(object["end"])
        )
    }

    static func weekdays(_ value: JSONValue?) throws -> [String] {
        guard let value else { return [] }
        guard let items = value.arrayValue else {
            throw HelperError.validation(ErrorReason.invalidField, "days_of_week must be an array")
        }
        guard items.count <= WeekdayCode.order.count else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "days_of_week holds more than \(WeekdayCode.order.count) entries"
            )
        }
        var codes: [String] = []
        for item in items {
            guard let code = item.stringValue, WeekdayCode.number(code) != nil else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "days_of_week entries must be MO, TU, WE, TH, FR, SA, or SU"
                )
            }
            guard !codes.contains(code) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "days_of_week repeats an entry"
                )
            }
            codes.append(code)
        }
        return codes
    }

    static func positions(_ value: JSONValue?) throws -> [Int] {
        guard let value else { return [] }
        guard let items = value.arrayValue else {
            throw HelperError.validation(ErrorReason.invalidField, "set_positions must be an array")
        }
        guard items.count <= WeekdayCode.order.count else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "set_positions holds more than \(WeekdayCode.order.count) entries"
            )
        }
        var positions: [Int] = []
        for item in items {
            guard let position = item.intValue, position != 0, abs(position) <= Limits.maxSetPosition else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "set_positions entries must be from -\(Limits.maxSetPosition) to \(Limits.maxSetPosition), not 0"
                )
            }
            guard !positions.contains(position) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "set_positions repeats an entry"
                )
            }
            positions.append(position)
        }
        return positions
    }

    static func numbers(
        _ value: JSONValue?,
        key: String,
        low: Int,
        high: Int
    ) throws -> [Int] {
        guard let value else { return [] }
        guard let items = value.arrayValue else {
            throw HelperError.validation(ErrorReason.invalidField, "\(key) must be an array")
        }
        guard items.count <= high - low + 1 else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "\(key) holds more entries than the range it names"
            )
        }
        var values: [Int] = []
        for item in items {
            guard let number = item.intValue, (low...high).contains(number) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "\(key) entries must be from \(low) to \(high)"
                )
            }
            guard !values.contains(number) else {
                throw HelperError.validation(ErrorReason.invalidField, "\(key) repeats an entry")
            }
            values.append(number)
        }
        return values
    }

    static func recurrenceEnd(_ value: JSONValue?) throws -> RecurrenceEnd? {
        guard let value, !value.isNull else { return nil }
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.invalidField, "recurrence end must be an object or null")
        }
        try object.rejectUnknown(allowed: ["until", "count"])
        let hasUntil = object["until"] != nil
        let hasCount = object["count"] != nil
        guard hasUntil != hasCount else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "recurrence end needs exactly one of until or count"
            )
        }
        if hasUntil {
            guard let text = object["until"]?.stringValue, let date = DateText.parseTimestamp(text) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "recurrence end until must be an RFC 3339 date-time with an offset"
                )
            }
            return .until(date)
        }
        guard let count = object["count"]?.intValue,
              (1...Limits.maxRecurrenceEndCount).contains(count)
        else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "recurrence end count must be from 1 to \(Limits.maxRecurrenceEndCount)"
            )
        }
        return .count(count)
    }
}
