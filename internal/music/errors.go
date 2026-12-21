package music

import (
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Error is the classified failure of a Music helper call. Message never
// contains a token, a socket path, a title, or a search text.
type Error = helperclient.Error

// Code is a stable public error code.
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
// adds its own.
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
	ReasonTCCRestricted         = "tcc_restricted"
	// ReasonSubscriptionRequired marks an Apple Account without an Apple
	// Music subscription. It differs from a denied grant.
	ReasonSubscriptionRequired = "subscription_required"
	ReasonPlaylistMissing      = "playlist_missing"
	ReasonPlaylistNotEditable  = "playlist_not_editable"
	ReasonUnknownCatalogID     = "unknown_catalog_id"
	ReasonMusicRateLimited     = "music_rate_limited"
	ReasonMusicUnreachable     = "music_unreachable"
	// ReasonMusicError marks a failed Apple Music call, with code internal_error.
	ReasonMusicError = "music_error"
)

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error { return helperclient.AsError(err) }

// AuthorizationReason maps a helper authorization value to the reason that
// describes why Apple Music is not usable. Authorized returns "".
func AuthorizationReason(authorization string) string {
	switch authorization {
	case AuthorizationAuthorized:
		return ""
	case AuthorizationNotDetermined:
		return ReasonTCCNotDetermined
	case AuthorizationDenied:
		return ReasonTCCDenied
	case AuthorizationRestricted:
		return ReasonTCCRestricted
	default:
		return "tcc_unknown"
	}
}
