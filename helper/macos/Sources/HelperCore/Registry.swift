import Foundation

/// Handles one decoded request. The socket server depends on this protocol
/// only.
public protocol RequestHandling: Sendable {
    /// Answers one request.
    func handle(_ request: Request) throws -> JSONValue
    /// `abandoned` returns true after the server stopped waiting for this
    /// request. A create, update, or delete that reaches the write queue in
    /// that state does no work.
    func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue
    /// True when the request changes user data. One mutation runs at a time.
    func isMutation(_ request: Request) -> Bool
    /// True when the request waits for a person at the Mac.
    func isInteractive(_ request: Request) -> Bool
    /// The work budget of this request in seconds, or nil for the default of
    /// the server. A domain with a slow upstream call names its own budget.
    func workBudget(_ request: Request) -> TimeInterval?
}

public extension RequestHandling {
    func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        try handle(request)
    }

    func isMutation(_ request: Request) -> Bool {
        request.op.isMutation
    }

    func isInteractive(_ request: Request) -> Bool { false }

    func workBudget(_ request: Request) -> TimeInterval? { nil }
}

/// One domain module of the helper. Each domain lives in its own Swift file
/// and plugs into the registry: it names the domain, says which operations
/// change data, and answers a request.
public protocol DomainHandling: Sendable {
    /// Wire name of the domain, for example "reminders".
    var name: String { get }
    /// True for the operations that change user data. A mutation runs alone
    /// and a second one is refused.
    func isMutation(_ op: RequestOp) -> Bool
    /// True for an operation that waits for a person at the Mac. It gets the
    /// prompt budget instead of the work budget.
    func isInteractive(_ op: RequestOp) -> Bool
    /// The work budget of one operation in seconds, or nil for the default.
    func workBudget(_ op: RequestOp) -> TimeInterval?
    /// Answers one decoded request.
    func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue
}

public extension DomainHandling {
    func isInteractive(_ op: RequestOp) -> Bool { false }

    func workBudget(_ op: RequestOp) -> TimeInterval? { nil }
}

/// The domain modules of this helper build, with the set of domains that the
/// launching client enabled. A request for a domain that this build does not
/// know, or that the client did not enable, is refused here, before a domain
/// module sees it.
public struct DomainRegistry: Sendable {
    private let handlers: [String: any DomainHandling]
    private let enabled: Set<String>

    public init(handlers: [any DomainHandling], enabled: Set<String>) {
        var map: [String: any DomainHandling] = [:]
        for handler in handlers {
            map[handler.name] = handler
        }
        self.handlers = map
        self.enabled = enabled
    }

    /// The domain names that this build knows.
    public var known: Set<String> { Set(handlers.keys) }

    /// The requested domain names that this build does not serve, in order.
    /// The launch refuses them, so a stale client path cannot reach a domain
    /// that no module answers.
    public func unserved(_ requested: Set<String>) -> [String] {
        requested.subtracting(known).sorted()
    }

    /// Returns the module for a request domain.
    public func handler(for domain: String) throws -> any DomainHandling {
        guard let handler = handlers[domain] else {
            throw HelperError.validation(ErrorReason.unknownDomain, "unknown domain: \(domain)")
        }
        guard enabled.contains(domain) else {
            throw HelperError.authorization(
                ErrorReason.domainNotEnabled,
                "the client did not enable the \(domain) domain for this helper"
            )
        }
        return handler
    }
}

/// Sends one decoded request to its domain module. The socket server depends
/// on `RequestHandling` only.
public final class DomainRouter: RequestHandling, @unchecked Sendable {
    private let registry: DomainRegistry

    public init(registry: DomainRegistry) {
        self.registry = registry
    }

    public func handle(_ request: Request) throws -> JSONValue {
        try handle(request, abandoned: { false })
    }

    public func handle(_ request: Request, abandoned: () -> Bool) throws -> JSONValue {
        try registry.handler(for: request.domain).handle(request, abandoned: abandoned)
    }

    public func isMutation(_ request: Request) -> Bool {
        // A domain that this build does not know, or that the client did not
        // enable, has no module to classify its operation. Such a request
        // counts as a change, so the server takes the single-change slot and
        // refuses a concurrent one with busy. The request itself still gets
        // unknown_domain or domain_not_enabled.
        guard let handler = try? registry.handler(for: request.domain) else { return true }
        return handler.isMutation(request.op)
    }

    public func isInteractive(_ request: Request) -> Bool {
        guard let handler = try? registry.handler(for: request.domain) else { return false }
        return handler.isInteractive(request.op)
    }

    public func workBudget(_ request: Request) -> TimeInterval? {
        guard let handler = try? registry.handler(for: request.domain) else { return nil }
        return handler.workBudget(request.op)
    }
}
