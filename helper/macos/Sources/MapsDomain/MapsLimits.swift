import Foundation

/// Bounds of the Maps domain. Decision 0011 holds the reasons. The Go client
/// and the Go tests read these values, so a change here needs the same change
/// there: the contract test fails when one side moves alone.
public enum MapsLimits {
    /// MapKit calls that one helper process starts in any window.
    public static let callsPerWindow = 12
    /// Length of that window in seconds.
    public static let windowSeconds = 60
    /// One MapKit call. The router cancels the call after this time.
    public static let callTimeoutSeconds = 30
    /// Total MapKit waiting of one request. An address pair needs three calls,
    /// so the request cap, not the call timeout, bounds the sum.
    public static let requestCapSeconds = 32
    /// Work budget of one Maps request in the socket server: the request cap
    /// plus a margin, so the router always answers before the server gives up.
    public static let workBudgetSeconds = 35
    /// The cool-down after MapKit answers with a throttle, and the least delay
    /// that the helper then reports. A refusal by the window alone reports
    /// 1 to 60 seconds. No delay exceeds the window.
    public static let retryAfterSeconds = 30
    /// A departure lies at most this many days ahead.
    public static let maxDepartureDays = 7
    /// A departure may lie this many seconds in the past, for clock skew.
    public static let departureSkewSeconds = 300
    public static let maxQueryBytes = 256
    public static let maxAddressBytes = 512
    public static let defaultRadiusMeters = 1500
    public static let maxRadiusMeters = 50_000
    public static let defaultLimit = 10
    public static let maxLimit = 25
    public static let maxCoordinateDecimals = 6
}
