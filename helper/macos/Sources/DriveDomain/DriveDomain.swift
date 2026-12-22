import DomainSupport
import Foundation
import HelperCore

/// The iCloud Drive domain module. It owns the Drive consent and every Drive
/// operation, and it refuses the operations of every other domain.
public struct DriveDomain: DomainHandling {
    /// Wire name of this domain.
    public static let domainName = "drive"

    /// The operations that this domain serves.
    public static let operations: Set<RequestOp> = [
        .status, .requestAccess, .listItems, .get, .readFile,
        .createFolder, .writeFile, .moveItem, .delete,
        .downloadItem, .evictItem, .listVersions, .readVersion, .restoreVersion,
    ]

    private let router: DriveRouter
    private let restoreBudget: TimeInterval

    public var name: String { DriveDomain.domainName }

    public init(
        store: any DriveStore,
        context: DomainContext,
        restoreBudget: TimeInterval = Limits.restoreWorkBudgetSeconds
    ) {
        self.restoreBudget = restoreBudget
        router = DriveRouter(store: store, context: context)
    }

    /// A create, write, move, delete, or evict changes user data or the local
    /// copy of it, so it runs alone.
    public func isMutation(_ op: RequestOp) -> Bool {
        switch op {
        case .createFolder, .writeFile, .moveItem, .delete, .evictItem, .restoreVersion:
            return true
        default:
            return false
        }
    }

    /// The access request reads the root, and macOS holds that read until the
    /// person at the Mac answers the iCloud Drive prompt.
    public func isInteractive(_ op: RequestOp) -> Bool { op == .requestAccess }

    /// A restore waits for the upload, so it gets its own longer work budget.
    public func workBudget(_ op: RequestOp) -> TimeInterval? {
        op == .restoreVersion ? restoreBudget : nil
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        guard DriveDomain.operations.contains(request.op) else {
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
        return try router.handle(request, abandoned: abandoned)
    }
}
