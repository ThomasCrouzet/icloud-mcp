import Foundation
import HelperCore

/// Three-state update for an optional field. JSON `null` clears it.
public enum Update<Value: Sendable & Equatable>: Sendable, Equatable {
    case absent
    case set(Value)
    case clear

    public var isAbsent: Bool {
        if case .absent = self { return true }
        return false
    }

    public var isClear: Bool {
        if case .clear = self { return true }
        return false
    }
}

public struct ReminderDraft: Sendable, Equatable {
    public var listID: String
    public var title: String
    public var notes: String?
    public var url: String?
    public var priority: Int
    public var due: ReminderDate?
    public var start: ReminderDate?
    public var completed: Bool

    public init(
        listID: String,
        title: String,
        notes: String? = nil,
        url: String? = nil,
        priority: Int = 0,
        due: ReminderDate? = nil,
        start: ReminderDate? = nil,
        completed: Bool = false
    ) {
        self.listID = listID
        self.title = title
        self.notes = notes
        self.url = url
        self.priority = priority
        self.due = due
        self.start = start
        self.completed = completed
    }
}

public struct ReminderChanges: Sendable, Equatable {
    public var title: String?
    public var notes: Update<String> = .absent
    public var url: Update<String> = .absent
    public var priority: Update<Int> = .absent
    public var due: Update<ReminderDate> = .absent
    public var start: Update<ReminderDate> = .absent
    public var completed: Update<Bool> = .absent

    public init() {}
}

/// EventKit surface behind a protocol. The router and the tests use this
/// interface only.
///
/// Write rules for an implementation:
/// - `update` and `delete` read the item from a NEW store, then check that
///   its list allows changes (`StoreError.readOnlyList`), then call the
///   closure with the fresh record, then write on that same store. The
///   closure holds the precondition check, so the race window stays as
///   small as EventKit allows.
/// - `update` applies `due` before `start`. EventKit can copy the due value
///   into an empty start when due changes, and the router sends the start
///   value it wants after due.
/// - `update` and `create` return the record as stored after the save, so
///   the router can see a value that EventKit merged with another write.
/// - `create` reports an unknown list as `StoreError.listNotFound`.
///
/// The router runs every write of one helper on one serial queue. Two
/// helper processes can still write the same item at the same time; the
/// router then reports the merged result as a conflict.
public protocol ReminderStore: Sendable {
    func authorizationStatus() -> AuthorizationStatus
    func requestAccess(timeout: TimeInterval) -> AuthorizationStatus
    func lists() throws -> [ListRecord]
    func reminders(listIDs: [String]?, completed: Bool?) throws -> [ReminderRecord]
    func reminder(id: String) throws -> ReminderRecord?
    func create(_ draft: ReminderDraft) throws -> ReminderRecord
    func update(
        id: String,
        prepare: (ReminderRecord) throws -> ReminderChanges
    ) throws -> ReminderRecord
    func delete(id: String, check: (ReminderRecord) throws -> Void) throws
}
