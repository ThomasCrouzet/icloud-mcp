package drive

import (
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Error is the classified failure of an iCloud Drive helper call. Message
// never contains the token, a socket path, or a caller value.
type Error = helperclient.Error

// Code is a stable public error code. The values match the codes of the other
// domains, so that the MCP layer can pass them through.
type Code = helperclient.Code

// Error codes.
const (
	CodeValidation      = helperclient.CodeValidation
	CodeNotFound        = helperclient.CodeNotFound
	CodeConflict        = helperclient.CodeConflict
	CodeAuthorization   = helperclient.CodeAuthorization
	CodeUnavailable     = helperclient.CodeUnavailable
	CodePayloadTooLarge = helperclient.CodePayloadTooLarge
	CodeTimeout         = helperclient.CodeTimeout
	CodeProtocolError   = helperclient.CodeProtocolError
	CodeOutcomeUnknown  = helperclient.CodeOutcomeUnknown
	CodeInternal        = helperclient.CodeInternal
)

// Stable reasons. The machine reasons come from the shared client. The helper
// adds its own, for example not_downloaded or symlink_refused.
const (
	ReasonNotDarwin             = helperclient.ReasonNotDarwin
	ReasonHelperNotFound        = helperclient.ReasonHelperNotFound
	ReasonInsecureSocketDir     = helperclient.ReasonInsecureSocketDir
	ReasonLaunchFailed          = helperclient.ReasonLaunchFailed
	ReasonHelperUnreachable     = helperclient.ReasonHelperUnreachable
	ReasonHelperClosed          = helperclient.ReasonHelperClosed
	ReasonHelperVersionMismatch = helperclient.ReasonHelperVersionMismatch
	ReasonResponseTooLarge      = helperclient.ReasonResponseTooLarge
	ReasonDeadline              = helperclient.ReasonDeadline
	ReasonBadResponse           = helperclient.ReasonBadResponse
	ReasonTCCDenied             = "tcc_denied"
	ReasonTCCNotDetermined      = "tcc_not_determined"
	ReasonRootUnavailable       = "root_unavailable"
	ReasonNotDownloaded         = "not_downloaded"
	ReasonAlreadyExists         = "already_exists"
	ReasonStale                 = "stale"
	// ReasonFileError marks a failed file system call, with code internal_error.
	ReasonFileError = "file_error"
)

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error { return helperclient.AsError(err) }

// ValidTimestamp accepts the precondition format of a modified value: RFC 3339
// UTC with exactly nanosecond precision. It also accepts the millisecond form
// of an earlier release; the helper returns stale for that form.
func ValidTimestamp(value string) bool {
	return helperclient.ValidNanoTimestamp(value) || helperclient.ValidTimestamp(value)
}

// AuthorizationReason maps a helper authorization value to the reason that
// describes why iCloud Drive is not usable. Full access returns "".
func AuthorizationReason(authorization string) string {
	switch authorization {
	case "full_access":
		return ""
	case "denied":
		return ReasonTCCDenied
	default:
		return ReasonRootUnavailable
	}
}
