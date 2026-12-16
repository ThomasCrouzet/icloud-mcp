package reminders

import "github.com/ThomasCrouzet/icloud-mcp/internal/machelper"

// Error is the classified failure of a Reminders helper call. Message never
// contains the token, a socket path, or a caller value. The type lives in
// internal/machelper because every macOS helper domain reports it.
type Error = machelper.Error

// Code is a stable public error code. The values match the codes of the other
// domains so that the MCP layer can pass them through.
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
	CodeProtocolError   = machelper.CodeProtocolError
	CodeOutcomeUnknown  = machelper.CodeOutcomeUnknown
	CodeInternal        = machelper.CodeInternal
)

// Stable reasons. The machine reasons come from internal/machelper. The
// helper adds its own reasons, for example tcc_denied, stale, or
// list_read_only.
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
)

// Reasons that the helper produces for the Reminders domain.
const (
	ReasonBadToken         = "bad_token"
	ReasonTCCNotDetermined = "tcc_not_determined"
	ReasonTCCDenied        = "tcc_denied"
	ReasonTCCRestricted    = "tcc_restricted"
	ReasonTCCWriteOnly     = "tcc_write_only"
	// ReasonEventKitError marks a failed EventKit call, with code internal_error.
	ReasonEventKitError = "eventkit_error"
)

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error { return machelper.AsError(err) }

func protocolError(reason, message string) *Error {
	return machelper.ProtocolError(reason, message)
}

// AuthorizationReason maps a helper authorization status to the reason that
// describes why Reminders are not usable. Full access returns "".
func AuthorizationReason(authorization string) string {
	switch authorization {
	case AuthorizationFullAccess:
		return ""
	case AuthorizationNotDetermined:
		return ReasonTCCNotDetermined
	case AuthorizationDenied:
		return ReasonTCCDenied
	case AuthorizationRestricted:
		return ReasonTCCRestricted
	case AuthorizationWriteOnly:
		return ReasonTCCWriteOnly
	default:
		return "tcc_unknown"
	}
}
