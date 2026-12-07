// Package reminders talks to the signed macOS helper app over a local Unix
// socket. The helper owns EventKit and the TCC grant; internal/machelper owns
// the launch and the socket, and internal/helperclient owns the wire envelope,
// the bounds, the retry rule, and the error classification. This package owns
// the Reminders operations, their arguments and results, and their bounds. It
// never opens a network connection.
package reminders

// Operation names.
const (
	OpStatus        = "status"
	OpRequestAccess = "request_access"
	OpListLists     = "list_lists"
	OpSearch        = "search"
	OpGet           = "get"
	OpCreate        = "create"
	OpUpdate        = "update"
	OpDelete        = "delete"
	OpCreateList    = "create_list"
	OpUpdateList    = "update_list"
	OpDeleteList    = "delete_list"
)

// Authorization values reported by status.
const (
	AuthorizationFullAccess    = "full_access"
	AuthorizationNotDetermined = "not_determined"
	AuthorizationDenied        = "denied"
	AuthorizationRestricted    = "restricted"
	AuthorizationWriteOnly     = "write_only"
)
