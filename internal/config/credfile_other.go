//go:build !linux && !darwin

package config

import (
	"os"
	"syscall"
)

// openSecretFlags opens a resolved credential file without blocking on a
// device. This platform has no flag that refuses a symbolic link.
const openSecretFlags = syscall.O_NONBLOCK

// ownedByCurrentUser accepts the file: this platform has no POSIX owner id,
// and the mode check of the reader still applies.
func ownedByCurrentUser(os.FileInfo) bool { return true }

// isSymlinkError reports that this platform names no such open failure.
func isSymlinkError(error) bool { return false }
