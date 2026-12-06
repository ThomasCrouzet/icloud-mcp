import Foundation
import HelperCore

/// The Reminders domain module. It owns the EventKit grant and every
/// Reminders operation, and it refuses the operations of every other domain.
public struct RemindersDomain: DomainHandling {
    /// Wire name of this domain.
    public static let domainName = "reminders"

    private let router: RequestRouter

    public var name: String { RemindersDomain.domainName }

    public init(store: any ReminderStore, context: RouterContext) {
        router = RequestRouter(store: store, context: context)
    }

    /// The operations that this domain serves.
    public static let operations: Set<RequestOp> = [
        .status, .requestAccess, .listLists, .search, .get,
        .create, .update, .delete,
        .createList, .updateList, .deleteList,
    ]

    public func isMutation(_ op: RequestOp) -> Bool {
        op.isMutation
    }

    /// Only request_access waits for a person at the Mac.
    public func isInteractive(_ op: RequestOp) -> Bool {
        op == .requestAccess
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        guard RemindersDomain.operations.contains(request.op) else {
            throw HelperError.validation(ErrorReason.unknownOp, "unknown op for this domain: \(request.op.rawValue)")
        }
        return try router.handle(request, abandoned: abandoned)
    }
}
