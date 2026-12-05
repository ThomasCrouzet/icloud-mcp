//go:build linux || darwin

package config

import (
	"errors"
	"os"
	"syscall"
)

// openSecretFlags opens a credential file without following a final symbolic
// link and without blocking on a FIFO or a device.
const openSecretFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW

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
	return stat.Uid == uint32(os.Geteuid()) || stat.Uid == 0
}

// isSymlinkError reports the open failure of a refused symbolic link.
func isSymlinkError(err error) bool { return errors.Is(err, syscall.ELOOP) }
