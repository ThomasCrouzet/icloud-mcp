package photos

import (
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Error is the classified failure of a Photos helper call. Message never
// contains the token, a socket path, or a caller value.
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
	// CodeRateLimited marks a full staging store. The helper never sends it.
	CodeRateLimited = Code("rate_limited")
)

// Stable reasons. The machine reasons come from the shared client. The helper
// adds its own, for example asset_not_local or photos_read_only.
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
	ReasonPhotosReadOnly        = "photos_read_only"
	ReasonAssetNotLocal         = "asset_not_local"
	ReasonAssetMissing          = "asset_missing"
	ReasonAlbumMissing          = "album_missing"
	// ReasonSharedAlbumReadOnly marks a write to a shared album, with code
	// validation. The helper refuses it before any change request.
	ReasonSharedAlbumReadOnly = "shared_album_read_only"
	// ReasonAlbumNotEditable marks a removal or an import that names a smart
	// album, or an album that PhotoKit does not let the helper change.
	ReasonAlbumNotEditable = "album_not_editable"
	// ReasonInvalidMedia marks an import whose content is damaged, incomplete,
	// or of another type than the declared one.
	ReasonInvalidMedia = "invalid_media"
	// ReasonStagedFileMissing marks a staging handle that names no file. It is
	// a client reason: the helper never sends it.
	ReasonStagedFileMissing = "staged_file_missing"
	// ReasonFilterUnsupported marks a list_albums kind filter that the
	// installed helper does not know, with code unavailable. It is a client
	// reason: the helper never sends it. Only a helper update clears it.
	ReasonFilterUnsupported = "helper_filter_unsupported"
	// reasonUnknownField is the helper reason for an argument it does not know.
	reasonUnknownField = "unknown_field"
	// ReasonPhotoKitError marks a failed PhotoKit call, with code internal_error.
	ReasonPhotoKitError = "photokit_error"
)

// AsError returns the typed error in err, or nil.
func AsError(err error) *Error { return helperclient.AsError(err) }

// ValidTimestamp accepts the precondition format of a moment: RFC 3339 UTC
// with exactly millisecond precision.
func ValidTimestamp(value string) bool { return helperclient.ValidTimestamp(value) }

// AuthorizationReason maps a helper authorization value to the reason that
// describes why Photos are not usable. Full access and a limited selection
// both allow reads and return "".
func AuthorizationReason(authorization string) string {
	switch authorization {
	case AuthorizationFullAccess, AuthorizationLimited:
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
