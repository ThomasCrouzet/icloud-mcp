//go:build linux || darwin

package config

import (
	"errors"
	"os"
	"syscall"
)

// openSecretFlags opens a resolved credential file without following a final
// symbolic link, without leaking the descriptor to a child process, and without
// blocking on a FIFO or a device.
const openSecretFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW | syscall.O_CLOEXEC

// ownedByCurrentUser reports whether the open descriptor belongs to the
// effective user or to root. A mode 0600 file already needs that access, so a
// foreign owner is a configuration error and not a permission.
func ownedByCurrentUser(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	// The effective user ID is a 32-bit uid_t, so the value is never negative.
	return stat.Uid == uint32(os.Geteuid()) || stat.Uid == 0 //nolint:gosec // G115: uid_t is 32 bits wide.
}

// isSymlinkError reports the open failure of a symbolic link that appeared
// after the resolution. A symbolic link at read time is never followed.
func isSymlinkError(err error) bool { return errors.Is(err, syscall.ELOOP) }
