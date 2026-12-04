package reminders

import "errors"

// Code is a stable public error code. The values match the codes of the
// other domains so that the MCP layer can pass them through.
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
	CodeProtocolError   Code = "protocol_error"
	CodeOutcomeUnknown  Code = "outcome_unknown"
	CodeInternal        Code = "internal_error"
)

// Stable reasons that the Go side produces. The helper adds its own reasons,
// for example tcc_denied, stale, or list_read_only.
const (
	ReasonNotDarwin              = "not_darwin"
	ReasonHelperNotFound         = "helper_not_found"
	ReasonHelperIdentityMismatch = "helper_identity_mismatch"
	ReasonInsecureSocketDir      = "insecure_socket_dir"
	ReasonLaunchFailed           = "launch_failed"
	ReasonHelperUnreachable      = "helper_unreachable"
	ReasonHelperClosed           = "helper_closed"
	ReasonResponseTooLarge       = "response_too_large"
	ReasonDeadline               = "deadline"
	ReasonBadToken               = "bad_token"
	ReasonTCCNotDetermined       = "tcc_not_determined"
	ReasonTCCDenied              = "tcc_denied"
	ReasonTCCRestricted          = "tcc_restricted"
	ReasonTCCWriteOnly           = "tcc_write_only"
)

// Error is a classified Reminders failure. Message never contains the token,
// a socket path, or a caller value.
type Error struct {
	Code    Code
	Reason  string
	Message string
	// CurrentLastModified is set on a conflict only.
	CurrentLastModified string
	Retryable           bool

	fromHelper bool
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

func unavailable(reason, message string) *Error {
	return &Error{Code: CodeUnavailable, Reason: reason, Message: message, Retryable: true}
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
