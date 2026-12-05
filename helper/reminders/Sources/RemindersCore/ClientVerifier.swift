import Darwin
import Foundation
import Security

/// Checks the process on the other end of an accepted connection. The
/// server calls it after the uid check and before it reads the request, so
/// an unverified process never reaches the token check.
public protocol ClientVerifying: Sendable {
    /// True when the peer of `fd` may send a request.
    func verify(_ fd: Int32) -> Bool
}

/// Code requirements for the icloud-mcp client process.
public enum ClientRequirement {
    /// The release requirement: the signed icloud-mcp binary of the project
    /// team. The identifier is the one that the release job signs with. The
    /// two field checks require the Developer ID intermediate CA and the
    /// Developer ID Application leaf certificate.
    public static let release =
        "identifier \"io.github.thomascrouzet.icloud-mcp\" and anchor apple generic and certificate leaf[subject.OU] = \"7LJSG2GM3X\" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists"

    /// Info.plist key that holds the client cdhash of a development build.
    public static let developmentPinKey = "IcloudMcpDevClientCDHash"

    /// The development requirement: one local binary, named by the 40 lower
    /// case hex characters of its code directory hash. Returns nil for any
    /// other value.
    public static func development(cdhash: String) -> String? {
        let bytes = Array(cdhash.utf8)
        guard bytes.count == 40, bytes.allSatisfy({ ($0 >= 48 && $0 <= 57) || ($0 >= 97 && $0 <= 102) }) else {
            return nil
        }
        return "cdhash H\"\(cdhash)\""
    }
}

/// Verifies the peer with its audit token and a code requirement. The audit
/// token names one process instance, so a reused pid cannot pass for the
/// checked process.
public struct CodeRequirementVerifier: ClientVerifying {
    public let requirement: String

    public init(requirement: String) {
        self.requirement = requirement
    }

    public func verify(_ fd: Int32) -> Bool {
        guard let token = Self.peerAuditToken(fd) else { return false }
        var requirementRef: SecRequirement?
        guard SecRequirementCreateWithString(requirement as CFString, SecCSFlags(), &requirementRef) == errSecSuccess,
              let requirementRef else {
            return false
        }
        let tokenData = withUnsafeBytes(of: token) { Data($0) }
        let attributes = [kSecGuestAttributeAudit: tokenData] as CFDictionary
        var code: SecCode?
        guard SecCodeCopyGuestWithAttributes(nil, attributes, SecCSFlags(), &code) == errSecSuccess,
              let code else {
            return false
        }
        return SecCodeCheckValidity(code, SecCSFlags(), requirementRef) == errSecSuccess
    }

    /// Returns the peer audit token from LOCAL_PEERTOKEN, or nil.
    public static func peerAuditToken(_ fd: Int32) -> audit_token_t? {
        var token = audit_token_t()
        var length = socklen_t(MemoryLayout<audit_token_t>.size)
        let result = getsockopt(fd, SOL_LOCAL, LOCAL_PEERTOKEN, &token, &length)
        guard result == 0, length == socklen_t(MemoryLayout<audit_token_t>.size) else { return nil }
        return token
    }
}
