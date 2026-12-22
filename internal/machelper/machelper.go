// Package machelper starts and talks to the signed icloud-mcp helper app on
// macOS. One helper app serves every macOS-only domain. This package owns the
// machine that every domain shares: the discovery of the app bundle, the
// LaunchServices start, the private Unix socket, the session token, the peer
// code-signature check, and the error classification of the wire protocol. The
// domain packages own their requests and their results. The package never
// opens a network connection.
package machelper

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// Domain names of the helper. A launch enables the domains that the client
// uses, and the helper refuses a request for any other domain.
const (
	DomainReminders = "reminders"
)

const (
	// HelperBundleName is the helper app that the discovery looks for first.
	HelperBundleName = "IcloudMcpHelper.app"
	// DeprecatedHelperBundleName is the previous helper app. The discovery
	// still finds it for one release.
	DeprecatedHelperBundleName = "IcloudMcpReminders.app"
	// HelperEnvVar names an absolute path to the helper app.
	HelperEnvVar = config.HelperPathEnvVar
	// DeprecatedHelperEnvVar is the previous name of HelperEnvVar.
	DeprecatedHelperEnvVar = "ICLOUD_MCP_REMINDERS_HELPER"
	// openTimeout is how long a tool call waits for /usr/bin/open. The doctor
	// and the helper status command give the open step their own budget.
	openTimeout = 10 * time.Second
	// socketPollLimit is how long a tool call waits for the helper socket.
	// An authorize launch waits for the whole command budget instead.
	socketPollLimit = 5 * time.Second
	// socketPollStep is the interval of the helper socket poll.
	socketPollStep = 50 * time.Millisecond
)

// TokenHexLength is the length of the hex encoded 32-byte session token.
const TokenHexLength = 64

// Timeouts of the machine, in addition to the protocol timeouts.
const (
	// DefaultConnectTimeout bounds the connect to a helper socket.
	DefaultConnectTimeout = 2 * time.Second
	// DefaultExchangeTimeout bounds one request and its response.
	DefaultExchangeTimeout = 15 * time.Second
)

// Code is a stable public error code. The values match the codes of the
// domains, so that the MCP layer can pass them through.
type Code string

// Error codes.
const (
	CodeValidation      Code = "validation"
	CodeNotFound        Code = "not_found"
	CodeConflict        Code = "conflict"
	CodeAuthorization   Code = "authorization"
	CodeUnavailable     Code = "unavailable"
	CodePayloadTooLarge Code = "payload_too_large"
	CodeTimeout         Code = "timeout"
	CodeRateLimited     Code = "rate_limited"
	CodeProtocolError   Code = "protocol_error"
	CodeOutcomeUnknown  Code = "outcome_unknown"
	CodeInternal        Code = "internal_error"
)

// Stable reasons that this package produces. A domain adds its own reasons,
// for example tcc_denied or stale.
const (
	ReasonNotDarwin              = "not_darwin"
	ReasonHelperNotFound         = "helper_not_found"
	ReasonHelperIdentityMismatch = "helper_identity_mismatch"
	ReasonInsecureSocketDir      = "insecure_socket_dir"
	ReasonLaunchFailed           = "launch_failed"
	ReasonHelperUnreachable      = "helper_unreachable"
	ReasonHelperClosed           = "helper_closed"
	ReasonHelperVersionMismatch  = "helper_version_mismatch"
	ReasonResponseTooLarge       = "response_too_large"
	ReasonDeadline               = "deadline"
	ReasonBadResponse            = "bad_response"
)

// Error is a classified failure of a helper call. Message never contains the
// token, a socket path, or a caller value.
type Error struct {
	Code    Code
	Reason  string
	Message string
	// CurrentLastModified is set by a domain on a conflict only.
	CurrentLastModified string
	Retryable           bool

	// FromHelper is true when the helper produced the error.
	FromHelper bool

	// RetryAfterSeconds is the wait before a retry, from 1 to 60. Only a
	// rate_limited error carries it. Zero means no delay was given.
	RetryAfterSeconds int

	// Details holds the short machine values of an upstream failure: the
	// error domain and the error code. It never holds a caller value.
	Details map[string]string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Reason != "" {
		return string(e.Code) + " (" + e.Reason + "): " + e.Message
	}
	return string(e.Code) + ": " + e.Message
}

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error {
	var typed *Error
	if errors.As(err, &typed) {
		return typed
	}
	return nil
}

// Unavailable builds an unavailable error that a caller may retry.
func Unavailable(reason, message string) *Error {
	return &Error{Code: CodeUnavailable, Reason: reason, Message: message, Retryable: true}
}

// ProtocolError builds a protocol error for a reply that does not match the
// wire contract.
func ProtocolError(reason, message string) *Error {
	return &Error{Code: CodeProtocolError, Reason: reason, Message: message}
}

// ContextError returns the deadline error of a context, or nil. No helper call
// starts when the context is done.
func ContextError(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return &Error{Code: CodeTimeout, Reason: ReasonDeadline, Message: "tool deadline reached before the helper call"}
}

// Endpoint is a running helper: its socket path and the session token that the
// client wrote for it. The token stays in memory only.
type Endpoint struct {
	Socket string
	Token  string
}

// LaunchOptions selects how the helper starts.
type LaunchOptions struct {
	// Domains lists the helper domains that this launch enables. A request for
	// another domain is refused by the helper.
	Domains []string
	// RequestAccess adds --request-access. Only the authorize command sets it.
	RequestAccess bool
	// OpenTimeout replaces the default launch bounds. It bounds the
	// LaunchServices open step, where macOS assesses a quarantined copy before
	// the helper process starts, and it bounds the socket wait of a launch that
	// does not request access. A zero value selects the bounds of a tool call:
	// 10 s for open and 5 s for the socket wait. Only the doctor and the helper
	// status command set it, through WithOpenTimeout.
	OpenTimeout time.Duration
}

// Launcher starts a new helper and returns its endpoint once the socket
// exists. Errors are *Error values with code unavailable.
type Launcher interface {
	Launch(ctx context.Context, options LaunchOptions) (Endpoint, error)
}

// PeerVerifier checks the process on the other end of a connected socket
// before the client writes any byte. An error means that the peer is not the
// signed helper of the current user.
type PeerVerifier interface {
	VerifyPeer(ctx context.Context, conn *net.UnixConn, socket string) error
}

// NewLauncher returns the production launcher of this platform. On a platform
// other than macOS it starts nothing.
func NewLauncher() Launcher { return platformLauncher() }

// NewVerifier returns the production peer verifier of this platform. On a
// platform other than macOS it refuses every peer.
func NewVerifier() PeerVerifier { return platformVerifier() }
