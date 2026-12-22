import DomainSupport
import Foundation
import HelperCore

/// The Photos domain module. It owns the Photos grant and every Photos
/// operation, and it refuses the operations of every other domain.
public struct PhotosDomain: DomainHandling {
    /// Wire name of this domain.
    public static let domainName = "photos"

    /// The operations that this domain serves.
    public static let operations: Set<RequestOp> = [
        .status, .requestAccess, .listAlbums, .searchAssets, .getAsset,
        .exportAsset, .updateAsset, .createAlbum, .addToAlbum,
    ]

    private let router: PhotosRouter

    public var name: String { PhotosDomain.domainName }

    public init(library: any PhotoLibrary, context: DomainContext) {
        router = PhotosRouter(library: library, context: context)
    }

    /// A flag change, a new album, and an asset added to an album change the
    /// library, so each runs alone.
    public func isMutation(_ op: RequestOp) -> Bool {
        switch op {
        case .updateAsset, .createAlbum, .addToAlbum:
            return true
        default:
            return false
        }
    }

    /// Only request_access waits for a person at the Mac.
    public func isInteractive(_ op: RequestOp) -> Bool {
        op == .requestAccess
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        guard PhotosDomain.operations.contains(request.op) else {
            throw HelperError.validation(
                ErrorReason.unknownOp,
                "unknown op for this domain: \(request.op.rawValue)"
            )
        }
        return try router.handle(request, abandoned: abandoned)
    }
}
