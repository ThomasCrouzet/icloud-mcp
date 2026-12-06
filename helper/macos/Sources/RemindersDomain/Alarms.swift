import Foundation
import HelperCore

/// Where a proximity alarm fires.
public enum AlarmProximity: String, Sendable, Equatable {
    case enter
    case leave
}

/// The place of a proximity alarm, as EventKit stores it.
public struct AlarmLocation: Sendable, Equatable {
    public var title: String
    public var latitude: Double
    public var longitude: Double
    public var radiusMeters: Int?

    public init(title: String, latitude: Double, longitude: Double, radiusMeters: Int? = nil) {
        self.title = title
        self.latitude = latitude
        self.longitude = longitude
        self.radiusMeters = radiusMeters
    }

    public var json: JSONValue {
        var object = JSONObject()
        object["title"] = .string(title)
        object["latitude"] = .number(Self.round(latitude))
        object["longitude"] = .number(Self.round(longitude))
        if let radiusMeters {
            object["radius_m"] = .number(Double(radiusMeters))
        }
        return .object(object)
    }

    /// Six decimals are about 11 cm, so a coordinate round-trips without a
    /// floating point tail in the response.
    static func round(_ value: Double) -> Double {
        (value * 1_000_000).rounded() / 1_000_000
    }

    public static func argument(_ value: JSONValue) throws -> AlarmLocation {
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.invalidField, "location must be an object")
        }
        try object.rejectUnknown(allowed: ["title", "latitude", "longitude", "radius_m"])
        let title = try object.requiredString("title")
        guard !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw HelperError.validation(ErrorReason.invalidField, "location title must not be blank")
        }
        guard Truncation.byteCount(title) <= Limits.maxTitleBytes else {
            throw HelperError.validation(
                ErrorReason.fieldTooLarge,
                "location title is longer than \(Limits.maxTitleBytes) bytes"
            )
        }
        guard case .number(let latitude)? = object["latitude"],
              latitude.isFinite, (-90.0...90.0).contains(latitude)
        else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "location latitude must be a number from -90 to 90"
            )
        }
        guard case .number(let longitude)? = object["longitude"],
              longitude.isFinite, (-180.0...180.0).contains(longitude)
        else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "location longitude must be a number from -180 to 180"
            )
        }
        var radius: Int?
        if let rawRadius = object["radius_m"] {
            guard let meters = rawRadius.intValue, (1...Limits.maxRadiusMeters).contains(meters) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "location radius_m must be an integer from 1 to \(Limits.maxRadiusMeters)"
                )
            }
            radius = meters
        }
        return AlarmLocation(
            title: title,
            latitude: round(latitude),
            longitude: round(longitude),
            radiusMeters: radius
        )
    }
}

/// One EventKit alarm. An absolute alarm fires at an instant; a relative
/// alarm counts seconds from the due value, so a negative value fires before
/// it; a proximity alarm fires when the person enters or leaves a place.
public enum AlarmRecord: Sendable, Equatable {
    case absolute(Date)
    case relative(seconds: Int)
    case proximity(AlarmProximity, location: AlarmLocation)

    public var json: JSONValue {
        var object = JSONObject()
        switch self {
        case .absolute(let date):
            object["absolute"] = .string(DateText.formatTimestamp(date))
        case .relative(let seconds):
            object["relative_seconds"] = .number(Double(seconds))
        case .proximity(let proximity, let location):
            object["proximity"] = .string(proximity.rawValue)
            object["location"] = location.json
        }
        return .object(object)
    }

    public static func argument(_ value: JSONValue) throws -> AlarmRecord {
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.invalidField, "each alarm must be an object")
        }
        try object.rejectUnknown(allowed: ["absolute", "relative_seconds", "proximity", "location"])
        let forms = ["absolute", "relative_seconds", "proximity"].filter { object[$0] != nil }
        guard forms.count == 1 else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "an alarm needs exactly one of absolute, relative_seconds, or proximity"
            )
        }
        if let raw = object["absolute"] {
            guard let text = raw.stringValue, let date = DateText.parseTimestamp(text) else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "absolute must be an RFC 3339 date-time with an offset"
                )
            }
            guard object["location"] == nil else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "location belongs to a proximity alarm"
                )
            }
            return .absolute(date)
        }
        if let raw = object["relative_seconds"] {
            guard let seconds = raw.intValue, abs(seconds) <= Limits.maxRelativeAlarmSeconds else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "relative_seconds must be an integer from -\(Limits.maxRelativeAlarmSeconds) to \(Limits.maxRelativeAlarmSeconds)"
                )
            }
            guard object["location"] == nil else {
                throw HelperError.validation(
                    ErrorReason.invalidField,
                    "location belongs to a proximity alarm"
                )
            }
            return .relative(seconds: seconds)
        }
        guard let raw = object["proximity"], let text = raw.stringValue,
              let proximity = AlarmProximity(rawValue: text)
        else {
            throw HelperError.validation(
                ErrorReason.invalidField,
                "proximity must be enter or leave"
            )
        }
        guard let rawLocation = object["location"] else {
            throw HelperError.validation(
                ErrorReason.missingField,
                "a proximity alarm needs location"
            )
        }
        return .proximity(proximity, location: try AlarmLocation.argument(rawLocation))
    }
}
