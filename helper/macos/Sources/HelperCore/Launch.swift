import Darwin
import Foundation

/// Start-up failures. Each maps to a process exit status.
public enum StartupError: Error, Sendable, Equatable {
    case usage(String)
    case tokenFile(String)
    case insecureDirectory(String)
    case socketPath(String)
    /// Another helper serves the socket path.
    case socketLive
    case system(String)

    public var exitStatus: Int32 {
        switch self {
        case .socketLive: return 3
        case .usage, .tokenFile, .insecureDirectory, .socketPath: return 2
        case .system: return 1
        }
    }

    public var message: String {
        switch self {
        case .usage(let text): return "usage: \(text)"
        case .tokenFile(let text): return "token file: \(text)"
        case .insecureDirectory(let text): return "socket directory: \(text)"
        case .socketPath(let text): return "socket path: \(text)"
        case .socketLive: return "socket path: another helper serves this path"
        case .system(let text): return "system: \(text)"
        }
    }
}

/// Command line of the helper:
/// `--socket <path> --token-file <path> --domains <name[,name]> [--request-access]`.
public struct LaunchOptions: Sendable, Equatable {
    public var socketPath: String
    public var tokenFilePath: String
    /// Domains that the client enabled for this launch. The helper refuses a
    /// request for any other domain.
    public var domains: [String]
    public var requestAccess: Bool

    public static func parse(_ arguments: [String]) throws -> LaunchOptions {
        var socketPath: String?
        var tokenFilePath: String?
        var domains: [String]?
        var requestAccess = false
        var index = 0
        while index < arguments.count {
            let argument = arguments[index]
            switch argument {
            case "--socket", "--token-file", "--domains":
                guard index + 1 < arguments.count else {
                    throw StartupError.usage("\(argument) needs a value")
                }
                let value = arguments[index + 1]
                switch argument {
                case "--socket", "--token-file":
                    guard value.hasPrefix("/") else {
                        throw StartupError.usage("\(argument) needs an absolute path")
                    }
                    if argument == "--socket" {
                        guard socketPath == nil else { throw StartupError.usage("--socket is repeated") }
                        socketPath = value
                    } else {
                        guard tokenFilePath == nil else { throw StartupError.usage("--token-file is repeated") }
                        tokenFilePath = value
                    }
                default:
                    guard domains == nil else { throw StartupError.usage("--domains is repeated") }
                    domains = try parseDomains(value)
                }
                index += 2
            case "--request-access":
                requestAccess = true
                index += 1
            default:
                // Old LaunchServices versions add a process serial number.
                if argument.hasPrefix("-psn_") {
                    index += 1
                    continue
                }
                throw StartupError.usage("unknown argument")
            }
        }
        guard let socketPath else { throw StartupError.usage("--socket is required") }
        guard let tokenFilePath else { throw StartupError.usage("--token-file is required") }
        guard let domains else { throw StartupError.usage("--domains is required") }
        return LaunchOptions(
            socketPath: socketPath,
            tokenFilePath: tokenFilePath,
            domains: domains,
            requestAccess: requestAccess
        )
    }

    /// Splits and checks a comma-separated domain list.
    static func parseDomains(_ value: String) throws -> [String] {
        var names: [String] = []
        for name in value.split(separator: ",", omittingEmptySubsequences: false) {
            let text = String(name)
            guard Envelope.isDomainText(text) else {
                throw StartupError.usage("--domains needs lower-case domain names")
            }
            guard !names.contains(text) else {
                throw StartupError.usage("--domains repeats \(text)")
            }
            names.append(text)
        }
        guard !names.isEmpty else { throw StartupError.usage("--domains needs at least one domain") }
        return names
    }
}

/// Reads the launch token once, then deletes the file.
public enum TokenFile {
    public static func readOnce(path: String, uid: uid_t = getuid()) throws -> String {
        let fd = open(path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC | O_NONBLOCK)
        guard fd >= 0 else {
            throw StartupError.tokenFile("cannot open the file (errno \(errno))")
        }
        // The token is single use: delete the file whatever its content.
        unlink(path)
        defer { close(fd) }

        var info = stat()
        guard fstat(fd, &info) == 0 else {
            throw StartupError.tokenFile("cannot stat the file")
        }
        guard (info.st_mode & S_IFMT) == S_IFREG else {
            throw StartupError.tokenFile("not a regular file")
        }
        guard info.st_uid == uid else {
            throw StartupError.tokenFile("wrong owner")
        }
        guard (info.st_mode & 0o077) == 0 else {
            throw StartupError.tokenFile("group or other can access the file")
        }
        guard info.st_size <= off_t(Limits.maxTokenFileBytes) else {
            throw StartupError.tokenFile("file is too large")
        }

        var bytes = [UInt8](repeating: 0, count: Limits.maxTokenFileBytes + 1)
        var total = 0
        while total < bytes.count {
            let count = bytes.withUnsafeMutableBytes { raw in
                read(fd, raw.baseAddress! + total, raw.count - total)
            }
            if count < 0, errno == EINTR { continue }
            guard count >= 0 else { throw StartupError.tokenFile("cannot read the file") }
            if count == 0 { break }
            total += count
        }
        guard total <= Limits.maxTokenFileBytes else {
            throw StartupError.tokenFile("file is too large")
        }
        while total > 0, bytes[total - 1] == 10 || bytes[total - 1] == 13 {
            total -= 1
        }
        let text = String(decoding: bytes[0..<total], as: UTF8.self)
        guard Envelope.isTokenText(text) else {
            throw StartupError.tokenFile("content is not 64 hex characters")
        }
        return text
    }
}

public enum TokenCompare {
    /// Compares two tokens in time that depends on the length only.
    public static func equal(_ lhs: String, _ rhs: String) -> Bool {
        let left = Array(lhs.utf8)
        let right = Array(rhs.utf8)
        var difference: UInt8 = left.count == right.count ? 0 : 1
        let length = max(left.count, right.count)
        for index in 0..<length {
            let a = index < left.count ? left[index] : 0
            let b = index < right.count ? right[index] : 0
            difference |= a ^ b
        }
        return difference == 0
    }
}
