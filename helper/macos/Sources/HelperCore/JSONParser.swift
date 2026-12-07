import Foundation

public enum JSONParseError: Error, Equatable {
    case invalidUTF8
    case malformed
    case unsupportedValue
    case tooDeep
}

/// Strict JSON reader on top of JSONSerialization. Strings must be valid
/// UTF-8, numbers must be finite, and nesting is bounded.
public enum JSONParser {
    public static let maxDepth = 32

    public static func parse(_ data: Data) throws -> JSONValue {
        guard let text = String(data: data, encoding: .utf8) else {
            throw JSONParseError.invalidUTF8
        }
        return try parse(text)
    }

    public static func parse(_ text: String) throws -> JSONValue {
        guard let data = text.data(using: .utf8) else {
            throw JSONParseError.invalidUTF8
        }
        let root: Any
        do {
            root = try JSONSerialization.jsonObject(with: data, options: [])
        } catch {
            throw JSONParseError.malformed
        }
        return try convert(root, depth: 0)
    }

    private static func convert(_ any: Any, depth: Int) throws -> JSONValue {
        if depth > maxDepth { throw JSONParseError.tooDeep }
        switch any {
        case is NSNull:
            return .null
        case let number as NSNumber:
            if CFGetTypeID(number) == CFBooleanGetTypeID() {
                return .bool(any as? Bool ?? number.boolValue)
            }
            let value = number.doubleValue
            guard value.isFinite else { throw JSONParseError.unsupportedValue }
            return .number(value)
        case let string as String:
            return .string(string)
        case let array as [Any]:
            return .array(try array.map { try convert($0, depth: depth + 1) })
        case let object as [String: Any]:
            var result = JSONObject()
            for key in object.keys.sorted() {
                guard let value = object[key] else { continue }
                result[key] = try convert(value, depth: depth + 1)
            }
            return .object(result)
        default:
            throw JSONParseError.unsupportedValue
        }
    }
}

/// Deterministic JSON writer. Object keys keep insertion order.
public enum JSONWriter {
    public static func encode(_ value: JSONValue) -> String {
        var out = ""
        write(value, into: &out)
        return out
    }

    public static func encodeLine(_ value: JSONValue) -> Data {
        Data((encode(value) + "\n").utf8)
    }

    private static func write(_ value: JSONValue, into out: inout String) {
        switch value {
        case .null:
            out += "null"
        case .bool(let flag):
            out += flag ? "true" : "false"
        case .number(let number):
            out += numberText(number)
        case .string(let string):
            out += quoted(string)
        case .array(let items):
            out += "["
            for (index, item) in items.enumerated() {
                if index > 0 { out += "," }
                write(item, into: &out)
            }
            out += "]"
        case .object(let object):
            out += "{"
            for (index, pair) in object.pairs.enumerated() {
                if index > 0 { out += "," }
                out += quote(pair.0)
                out += ":"
                write(pair.1, into: &out)
            }
            out += "}"
        }
    }

    public static func numberText(_ value: Double) -> String {
        guard value.isFinite else { return "0" }
        if value == value.rounded(), abs(value) < 1e15 {
            return String(Int64(value))
        }
        return String(value)
    }

    public static func quote(_ string: String) -> String {
        var out = "\""
        for scalar in string.unicodeScalars {
            switch scalar {
            case "\"": out += "\\\""
            case "\\": out += "\\\\"
            case "\n": out += "\\n"
            case "\r": out += "\\r"
            case "\t": out += "\\t"
            default:
                if scalar.value < 0x20 {
                    out += String(format: "\\u%04x", scalar.value)
                } else {
                    out.unicodeScalars.append(scalar)
                }
            }
        }
        out += "\""
        return out
    }

    /// Byte count of `quote(string)` without building it, so a domain can
    /// bound a reply by its encoded size before it encodes a line that the
    /// response frame would replace.
    public static func quotedByteCount(_ string: String) -> Int {
        var total = 2
        for scalar in string.unicodeScalars {
            switch scalar {
            case "\"", "\\", "\n", "\r", "\t":
                total += 2
            default:
                if scalar.value < 0x20 {
                    total += 6
                } else {
                    total += utf8Width(scalar)
                }
            }
        }
        return total
    }

    private static func utf8Width(_ scalar: Unicode.Scalar) -> Int {
        switch scalar.value {
        case ..<0x80: return 1
        case ..<0x800: return 2
        case ..<0x1_0000: return 3
        default: return 4
        }
    }

    private static func quoted(_ string: String) -> String {
        quote(string)
    }
}
