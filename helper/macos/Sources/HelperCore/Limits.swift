import Foundation

public enum Limits {
    /// One request line. A JSON escape grows one content byte to six bytes
    /// (\u0001), so the frame holds the largest write of the Drive domain
    /// after escaping: 256 KiB of control characters need 1.5 MiB. The Go
    /// client declares the same value.
    public static let maxRequestBytes = 2 * 1024 * 1024
    public static let maxResponseBytes = 1024 * 1024
    public static let maxTitleBytes = 1024
    public static let maxNotesBytes = 32 * 1024
    public static let maxURLBytes = 2048
    public static let maxSearchTextBytes = 256
    public static let maxListsReturned = 500
    public static let defaultSearchLimit = 50
    public static let maxSearchLimit = 200
    public static let maxListIDs = 50
    public static let maxPriority = 9
    public static let maxDueRangeDays = 366
    public static let maxLocationBytes = 1024
    public static let maxAlarms = 5
    /// One year in seconds. A relative alarm offset stays inside this bound.
    public static let maxRelativeAlarmSeconds = 31_536_000
    public static let maxRadiusMeters = 10_000
    public static let maxRecurrenceInterval = 999
    public static let maxRecurrenceEndCount = 999
    public static let maxSetPosition = 5
    public static let maxColorBytes = 9
    public static let maxListTitleBytes = 1024
    public static let readTimeoutSeconds: TimeInterval = 5
    public static let eventKitBudgetSeconds: TimeInterval = 10
    public static let idleExitSeconds: TimeInterval = 60
    /// How long the helper waits for the person at the Mac to answer the
    /// privacy dialogs. The first launch of a downloaded app also waits for
    /// the confirmation to open it, so the wait covers both dialogs.
    public static let requestAccessSeconds: TimeInterval = 90
    /// Work cap for request_access: the prompt wait plus a margin.
    public static let requestAccessBudgetSeconds: TimeInterval = 95
    public static let writeTimeoutSeconds: TimeInterval = 5
    public static let maxIdentifierBytes = 1024
    public static let maxConcurrentConnections = 16
    /// A late worker that still runs after this multiple of its budget
    /// stops the helper: 100 s for a normal request.
    public static let lateWorkerCeiling: Double = 10
    public static let maxTokenFileBytes = 4096
    /// How long a restore of a file version waits for the upload to finish.
    public static let restoreUploadWaitSeconds: TimeInterval = 120
    /// Work cap of a restore: the upload wait plus room for the file
    /// coordination and the reply. The Go client keeps its exchange timeout
    /// above this value, and the tool deadline above that.
    public static let restoreWorkBudgetSeconds: TimeInterval = 135
}

/// Byte-bounded truncation that never splits a UTF-8 scalar.
public enum Truncation {
    public static func notes(_ notes: String) -> (text: String, truncated: Bool) {
        let bytes = Array(notes.utf8)
        guard bytes.count > Limits.maxNotesBytes else { return (notes, false) }
        var cut = Limits.maxNotesBytes
        while cut > 0, (bytes[cut] & 0xC0) == 0x80 {
            cut -= 1
        }
        return (String(decoding: bytes[0..<cut], as: UTF8.self), true)
    }

    public static func byteCount(_ text: String) -> Int {
        text.utf8.count
    }
}
