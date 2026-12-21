import Foundation
import MusicKit

/// The MusicKit side of the Music domain. This file is the only one that
/// imports MusicKit. MusicDataRequest adds the developer token and the user
/// token inside MusicKit, so this code never reads, stores, or sends a token.
public struct MusicKitTransport: MusicTransport {
    public init() {}

    public func authorizationStatus() -> MusicAccess {
        Self.access(MusicAuthorization.currentStatus)
    }

    public func requestAccess(timeout: TimeInterval) -> MusicAccess {
        let result = Blocking.run(timeout: timeout) { await MusicAuthorization.request() }
        if case .success(let status)? = result { return Self.access(status) }
        return authorizationStatus()
    }

    public func hasSubscription() -> Bool? {
        let result = Blocking.run(timeout: 5) { try await MusicSubscription.current.canPlayCatalogContent }
        if case .success(let value)? = result { return value }
        return nil
    }

    public func storefront() throws -> String {
        let result = Blocking.run(timeout: 5) { try await MusicDataRequest.currentCountryCode }
        switch result {
        case .success(let code)?: return code
        case .failure?: throw MusicTransportError.noResponse
        case nil: throw MusicTransportError.timedOut
        }
    }

    /// The one place that builds the URL of a call. Tests read it without
    /// MusicKit or the network.
    static func urlRequest(for request: MusicHTTPRequest, timeout: TimeInterval) -> URLRequest? {
        var components = URLComponents()
        components.scheme = "https"
        components.host = "api.music.apple.com"
        components.path = request.path
        if !request.query.isEmpty {
            // URLComponents leaves "+" raw, and Apple reads a raw "+" as a space.
            // Encode every byte that is not unreserved, so "+" becomes "%2B".
            components.percentEncodedQueryItems = request.query.sorted { $0.key < $1.key }.map {
                URLQueryItem(name: Self.encode($0.key), value: Self.encode($0.value))
            }
        }
        guard let url = components.url else { return nil }
        var urlRequest = URLRequest(url: url)
        urlRequest.httpMethod = request.method
        urlRequest.timeoutInterval = timeout
        if let body = request.body {
            urlRequest.httpBody = body
            urlRequest.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return urlRequest
    }

    private static let unreserved = CharacterSet(
        charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~"
    )

    private static func encode(_ text: String) -> String {
        text.addingPercentEncoding(withAllowedCharacters: unreserved) ?? ""
    }

    public func send(_ request: MusicHTTPRequest, timeout: TimeInterval) throws -> MusicHTTPResponse {
        guard let urlRequest = Self.urlRequest(for: request, timeout: timeout) else { throw MusicTransportError.noResponse }
        let fixed = urlRequest
        let result = Blocking.run(timeout: timeout) { () async throws -> MusicHTTPResponse in
            do {
                let response = try await MusicDataRequest(urlRequest: fixed).response()
                return MusicHTTPResponse(status: response.urlResponse.statusCode, body: response.data)
            } catch let error as MusicDataRequest.Error {
                return MusicHTTPResponse(status: error.status, body: error.originalResponse.data)
            }
        }
        switch result {
        case .success(let response)?: return response
        case .failure?: throw MusicTransportError.noResponse
        case nil: throw MusicTransportError.timedOut
        }
    }

    private static func access(_ status: MusicAuthorization.Status) -> MusicAccess {
        switch status {
        case .authorized: return .authorized
        case .denied: return .denied
        case .restricted: return .restricted
        case .notDetermined: return .notDetermined
        @unknown default: return .denied
        }
    }
}

/// Runs async work from a synchronous worker thread and stops waiting after a
/// timeout. A late answer is dropped.
enum Blocking {
    private final class Box<Value: Sendable>: @unchecked Sendable {
        private let lock = NSLock()
        private var stored: Result<Value, Error>?
        func set(_ value: Result<Value, Error>) { lock.lock(); stored = value; lock.unlock() }
        func get() -> Result<Value, Error>? { lock.lock(); defer { lock.unlock() }; return stored }
    }

    static func run<Value: Sendable>(
        timeout: TimeInterval,
        _ work: @escaping @Sendable () async throws -> Value
    ) -> Result<Value, Error>? {
        let box = Box<Value>()
        let done = DispatchSemaphore(value: 0)
        let task = Task {
            do { box.set(.success(try await work())) } catch { box.set(.failure(error)) }
            done.signal()
        }
        if done.wait(timeout: .now() + timeout) == .timedOut {
            task.cancel()
            return nil
        }
        return box.get()
    }
}
