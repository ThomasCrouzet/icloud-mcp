package maps

import "github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"

// Error is the classified failure of a Maps helper call. Message never holds
// the token, a socket path, an address, a coordinate, or a search text.
type Error = helperclient.Error

// Code is a stable public error code.
type Code = helperclient.Code

// Error codes.
const (
	CodeValidation      = helperclient.CodeValidation
	CodeNotFound        = helperclient.CodeNotFound
	CodeUnavailable     = helperclient.CodeUnavailable
	CodeTimeout         = helperclient.CodeTimeout
	CodeRateLimited     = helperclient.CodeRateLimited
	CodeProtocolError   = helperclient.CodeProtocolError
	CodePayloadTooLarge = helperclient.CodePayloadTooLarge
	CodeInternal        = helperclient.CodeInternal
)

// Stable reasons. The helper adds its own validation reasons, for example
// invalid_coordinate and departure_too_far.
const (
	ReasonNotDarwin         = helperclient.ReasonNotDarwin
	ReasonHelperNotFound    = helperclient.ReasonHelperNotFound
	ReasonLaunchFailed      = helperclient.ReasonLaunchFailed
	ReasonHelperUnreachable = helperclient.ReasonHelperUnreachable
	ReasonDeadline          = helperclient.ReasonDeadline
	ReasonBadResponse       = helperclient.ReasonBadResponse
	ReasonAppleRateLimit    = helperclient.ReasonAppleRateLimit
	ReasonNoResult          = helperclient.ReasonNoResult
	ReasonNoDirection       = helperclient.ReasonNoDirection
	ReasonUpstream          = helperclient.ReasonUpstream
)

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error { return helperclient.AsError(err) }

func validation(message string) *Error {
	return &Error{Code: CodeValidation, Message: message}
}

func protocol(message string) *Error {
	return helperclient.ProtocolError(helperclient.ReasonBadResponse, message)
}
