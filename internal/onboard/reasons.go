package onboard

import (
	"context"
	"errors"
	"os"
)

// storeReason maps a filesystem failure to a stable reason code. The message
// never carries the path.
func storeReason(err error) string {
	switch {
	case err == nil:
		return ""
	case os.IsPermission(err):
		return "permission_denied"
	case os.IsNotExist(err):
		return "not_found"
	default:
		return "unwritable"
	}
}

// execReason maps a secret store command failure to a stable reason code.
func execReason(err error) string {
	var exitCoder interface{ ExitCode() int }
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &exitCoder):
		return "command_failed"
	default:
		return "unavailable"
	}
}
