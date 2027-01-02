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
        .removeFromAlbum, .importAsset,
    ]

    private let router: PhotosRouter

    public var name: String { PhotosDomain.domainName }

    public init(library: any PhotoLibrary, context: DomainContext) {
        router = PhotosRouter(library: library, context: context)
    }

    /// A flag change, a new album, an album add or removal, and an import
    /// change the library, so each runs alone.
    public func isMutation(_ op: RequestOp) -> Bool {
        switch op {
        case .updateAsset, .createAlbum, .addToAlbum, .removeFromAlbum, .importAsset:
            return true
        default:
            return false
        }
    }

    /// A pending import keeps the helper alive, because PhotoKit still reads
    /// its private file. `ImportFileStore.maxHoldSeconds` bounds the time.
    public var holdsHelper: Bool { router.holdsHelper }

    /// Removes the private video files that a helper left at its end. The
    /// helper calls it once at start, before it serves a request. The file of
    /// a helper that still runs stays.
    public static func removeStaleImportFiles() {
        ImportFileStore.system()?.removeStale()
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
