import DomainSupport
import Foundation
import HelperCore

/// The Apple Music domain module. It owns the MusicKit grant and every Music
/// operation, and it refuses the operations of every other domain.
public struct MusicDomain: DomainHandling {
    /// Wire name of this domain.
    public static let domainName = "music"

    /// The operations that this domain serves.
    public static let operations: Set<RequestOp> = [
        .status, .requestAccess, .listPlaylists, .getPlaylist, .searchLibrary,
        .searchCatalog, .recentlyPlayed, .createPlaylist, .addTracks,
    ]

    private let router: MusicRouter

    public var name: String { MusicDomain.domainName }

    public init(library: any AppleMusicLibrary, context: DomainContext) {
        router = MusicRouter(library: library, context: context)
    }

    /// A new playlist and an add to a playlist change the library, so each
    /// runs alone.
    public func isMutation(_ op: RequestOp) -> Bool {
        switch op {
        case .createPlaylist, .addTracks:
            return true
        default:
            return false
        }
    }

    /// Only request_access waits for a person at the Mac.
    public func isInteractive(_ op: RequestOp) -> Bool {
        op == .requestAccess
    }

    /// A Music call contacts Apple Music and a write polls for its read back,
    /// so it gets a work budget above the default of 10 s. The status call
    /// and the interactive access request keep their own budgets.
    public func workBudget(_ op: RequestOp) -> TimeInterval? {
        switch op {
        case .status, .requestAccess:
            return nil
        default:
            return MusicLimits.workBudgetSeconds
        }
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        guard MusicDomain.operations.contains(request.op) else {
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
        return try router.handle(request, abandoned: abandoned)
    }
}
