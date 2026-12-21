package helperclient

import (
	"context"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// Error is the classified failure of a macOS helper call. Message never
// contains the token, a socket path, or a caller value. The type lives in
// internal/machelper because every macOS helper domain reports it.
type Error = machelper.Error

// Code is a stable public error code. The values match the codes of the other
// domains, so that the MCP layer can pass them through.
type Code = machelper.Code

// Error codes.
const (
	CodeValidation      = machelper.CodeValidation
	CodeNotFound        = machelper.CodeNotFound
	CodeConflict        = machelper.CodeConflict
	CodeAuthorization   = machelper.CodeAuthorization
	CodeUnavailable     = machelper.CodeUnavailable
	CodePayloadTooLarge = machelper.CodePayloadTooLarge
	CodeTimeout         = machelper.CodeTimeout
	CodeRateLimited     = machelper.CodeRateLimited
	CodeProtocolError   = machelper.CodeProtocolError
	CodeOutcomeUnknown  = machelper.CodeOutcomeUnknown
	CodeInternal        = machelper.CodeInternal
)

// Stable reasons. The machine reasons come from internal/machelper. A domain
// adds its own, for example already_exists or not_downloaded.
const (
	ReasonNotDarwin              = machelper.ReasonNotDarwin
	ReasonHelperNotFound         = machelper.ReasonHelperNotFound
	ReasonHelperIdentityMismatch = machelper.ReasonHelperIdentityMismatch
	ReasonInsecureSocketDir      = machelper.ReasonInsecureSocketDir
	ReasonLaunchFailed           = machelper.ReasonLaunchFailed
	ReasonHelperUnreachable      = machelper.ReasonHelperUnreachable
	ReasonHelperClosed           = machelper.ReasonHelperClosed
	ReasonHelperVersionMismatch  = machelper.ReasonHelperVersionMismatch
	ReasonResponseTooLarge       = machelper.ReasonResponseTooLarge
	ReasonDeadline               = machelper.ReasonDeadline
	ReasonBadResponse            = machelper.ReasonBadResponse
	ReasonBadToken               = "bad_token"

	// Maps reasons. The helper declares the same values in Errors.swift.
	ReasonAppleRateLimit = "apple_rate_limit"
	ReasonNoResult       = "no_result"
	ReasonNoDirection    = "no_direction"
	ReasonUpstream       = "upstream"
)

// MaxRetryAfterSeconds bounds the retry delay of a rate limit. It equals the
// length of the Maps call window, so a longer delay is a protocol error.
const MaxRetryAfterSeconds = 60

// RateLimitRetrySeconds is the delay that the Maps helper reports after a
// throttle: the cool-down of decision 0011.
const RateLimitRetrySeconds = 30

// Endpoint is a running helper: its socket path and the session token. The
// token stays in memory only.
type Endpoint = machelper.Endpoint

// LaunchOptions selects how the helper starts.
type LaunchOptions = machelper.LaunchOptions

// Launcher starts a new helper and returns its endpoint once the socket
// exists. Errors are *Error values with code unavailable.
type Launcher = machelper.Launcher

// PeerVerifier checks the process on the other end of a connected socket
// before the client writes any byte.
type PeerVerifier = machelper.PeerVerifier

// Status is the helper status of one domain.
type Status struct {
	HelperVersion string `json:"helper_version"`
	MacOSVersion  string `json:"macos_version"`
	Authorization string `json:"authorization"`
}

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error { return machelper.AsError(err) }

// ContextError returns the deadline error of a context, or nil. No helper call
// starts when the context is done.
func ContextError(ctx context.Context) error { return machelper.ContextError(ctx) }

// ValidTimestamp accepts the precondition format: RFC 3339 UTC with exactly
// millisecond precision, for example 2026-12-04T20:54:06.389Z.
func ValidTimestamp(value string) bool {
	if len(value) != len("2006-01-02T15:04:05.000Z") {
		return false
	}
	parsed, err := time.Parse("2006-01-02T15:04:05.000Z", value)
	return err == nil && parsed.Format("2006-01-02T15:04:05.000Z") == value
}

// ValidNanoTimestamp accepts the Drive modified format: RFC 3339 UTC with
// exactly nanosecond precision, for example 2026-12-04T20:54:06.389100400Z.
func ValidNanoTimestamp(value string) bool {
	const layout = "2006-01-02T15:04:05.000000000Z"
	if len(value) != len(layout) {
		return false
	}
	parsed, err := time.Parse(layout, value)
	return err == nil && parsed.Format(layout) == value
}

func unavailable(reason, message string) *Error {
	return machelper.Unavailable(reason, message)
}

// Unavailable builds an unavailable error that a caller may retry.
func Unavailable(reason, message string) *Error {
	return machelper.Unavailable(reason, message)
}

func protocolError(reason, message string) *Error {
	return machelper.ProtocolError(reason, message)
}

// ProtocolError builds a protocol error for a reply that does not match the
// wire contract.
func ProtocolError(reason, message string) *Error {
	return machelper.ProtocolError(reason, message)
}

// Validation builds a validation error for a refused argument.
func Validation(message string) *Error {
	return &Error{Code: CodeValidation, Message: message}
}

func outcomeUnknown(message string) *Error {
	return &Error{Code: CodeOutcomeUnknown, Reason: "unconfirmed", Message: message}
}

// Supported reports whether this build can run the macOS helper.
func Supported() bool { return machelper.Supported() }
