import Foundation

public enum RequestOp: String, Sendable, CaseIterable {
    case status
    case requestAccess = "request_access"
    case listLists = "list_lists"
    case search
    case get
    case create
    case update
    case delete

    /// True for the operations that change reminders.
    public var isMutation: Bool {
        switch self {
        case .create, .update, .delete: return true
        case .status, .requestAccess, .listLists, .search, .get: return false
        }
    }
}

public struct Request: Sendable, Equatable {
    public var token: String
    public var op: RequestOp
    public var args: JSONObject

    public init(token: String, op: RequestOp, args: JSONObject = JSONObject()) {
        self.token = token
        self.op = op
        self.args = args
    }
}

/// Envelope codec. Unknown fields are rejected at the envelope and at the
/// argument level. Version 1 only.
public enum Envelope {
    public static let version = 1
    public static let tokenLength = 64

    public static let allowedKeys: Set<String> = ["v", "token", "op", "args"]

    public static func decodeRequest(_ body: Data) throws -> Request {
        let value: JSONValue
        do {
            value = try JSONParser.parse(body)
        } catch {
            throw HelperError.validation(ErrorReason.badRequest, "request is not valid JSON")
        }
        guard let object = value.objectValue else {
            throw HelperError.validation(ErrorReason.badRequest, "request must be a JSON object")
        }
        return try decodeRequest(object: object)
    }

    public static func decodeRequest(object: JSONObject) throws -> Request {
        for key in object.keys where !allowedKeys.contains(key) {
            throw HelperError.validation(ErrorReason.unknownField, "unknown envelope field: \(key)")
        }
        guard let version = object["v"]?.intValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: v")
        }
        guard version == self.version else {
            throw HelperError.validation(ErrorReason.invalidField, "unsupported version: \(version)")
        }
        guard let tokenValue = object["token"]?.stringValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: token")
        }
        guard isTokenText(tokenValue) else {
            throw HelperError.validation(ErrorReason.invalidField, "token must be 64 hex characters")
        }
        guard let opValue = object["op"]?.stringValue else {
            throw HelperError.validation(ErrorReason.missingField, "missing field: op")
        }
        guard let operation = RequestOp(rawValue: opValue) else {
            throw HelperError.validation(ErrorReason.unknownOp, "unknown op: \(opValue)")
        }
        var args = JSONObject()
        if let argsValue = object["args"] {
            guard let argsObject = argsValue.objectValue else {
                throw HelperError.validation(ErrorReason.invalidField, "args must be an object")
            }
            args = argsObject
        }
        return Request(token: tokenValue, op: operation, args: args)
    }

    public static func success(_ result: JSONValue) -> JSONValue {
        var object = JSONObject()
        object["v"] = .number(Double(version))
        object["ok"] = .bool(true)
        object["result"] = result
        return .object(object)
    }

    public static func failure(_ error: HelperError) -> JSONValue {
        var object = JSONObject()
        object["v"] = .number(Double(version))
        object["ok"] = .bool(false)
        object["error"] = error.json
        return .object(object)
    }

    public static func isTokenText(_ text: String) -> Bool {
        let bytes = Array(text.utf8)
        guard bytes.count == tokenLength else { return false }
        return bytes.allSatisfy { byte in
            (byte >= 48 && byte <= 57) || (byte >= 65 && byte <= 70) || (byte >= 97 && byte <= 102)
        }
    }
}
