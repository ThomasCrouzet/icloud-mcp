import Foundation

/// Ordered JSON object. Insertion order is kept, so an encoded response is
/// byte-stable for a given set of fields.
public struct JSONObject: Sendable, Equatable {
    private var order: [String] = []
    private var storage: [String: JSONValue] = [:]

    public init() {}

    public init(_ pairs: [(String, JSONValue)]) {
        for (key, value) in pairs {
            self[key] = value
        }
    }

    public subscript(key: String) -> JSONValue? {
        get { storage[key] }
        set {
            if let newValue {
                if storage[key] == nil { order.append(key) }
                storage[key] = newValue
            } else if storage.removeValue(forKey: key) != nil {
                order.removeAll { $0 == key }
            }
        }
    }

    public var keys: [String] { order }
    public var isEmpty: Bool { order.isEmpty }

    public func contains(_ key: String) -> Bool {
        storage[key] != nil
    }

    public var pairs: [(String, JSONValue)] {
        order.compactMap { key in storage[key].map { (key, $0) } }
    }

    public static func == (lhs: JSONObject, rhs: JSONObject) -> Bool {
        lhs.storage == rhs.storage
    }
}

/// A JSON value. Input is parsed without Codable so that unknown-field
/// rejection and limits stay explicit.
public enum JSONValue: Sendable, Equatable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([JSONValue])
    case object(JSONObject)

    public var stringValue: String? {
        if case .string(let value) = self { return value }
        return nil
    }

    public var boolValue: Bool? {
        if case .bool(let value) = self { return value }
        return nil
    }

    /// Integer view of a number. Rejects fractions and out-of-range values.
    public var intValue: Int? {
        guard case .number(let value) = self, value.isFinite else { return nil }
        guard abs(value) < 1e15, value == value.rounded() else { return nil }
        return Int(value)
    }

    public var objectValue: JSONObject? {
        if case .object(let value) = self { return value }
        return nil
    }

    public var arrayValue: [JSONValue]? {
        if case .array(let value) = self { return value }
        return nil
    }

    public var isNull: Bool {
        if case .null = self { return true }
        return false
    }
}
