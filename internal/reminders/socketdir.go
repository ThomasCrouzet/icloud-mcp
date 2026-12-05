package reminders

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"strings"
)

const (
	// endpointSuffixBytes is the random part of the socket and token names.
	// 6 bytes keep the socket path below the sun_path limit under the long
	// macOS per-user temporary directory.
	endpointSuffixBytes = 6
	// maxSocketPathBytes is the longest socket path that fits sun_path on
	// macOS (104 bytes) with its terminating NUL.
	maxSocketPathBytes = 103
)

// baseInfo describes the socket directory base as lstat shows it.
type baseInfo struct {
	// dir is true for a real directory, false for a symlink or a file.
	dir bool
	// owner is the uid that owns the base.
	owner int
}

// socketBase returns the per-user temporary directory that lookup reports.
// On macOS, lookup reads confstr(_CS_DARWIN_USER_TEMP_DIR). There is no
// fallback: os.TempDir can return the shared /tmp, so a failed or unusable
// lookup fails the launch. inspect must show a real directory that uid or
// root owns.
func socketBase(lookup func() (string, error), inspect func(string) (baseInfo, error), uid int) (string, error) {
	if lookup == nil {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory base is not available")
	}
	value, err := lookup()
	if err != nil {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory base is not available")
	}
	value = strings.TrimRight(value, "\n")
	if value == "" || !filepath.IsAbs(value) || strings.ContainsAny(value, "\x00\n") {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory base is not an absolute path")
	}
	base := filepath.Clean(value)
	if inspect == nil {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory base cannot be checked")
	}
	info, err := inspect(base)
	if err != nil || !info.dir || (info.owner != uid && info.owner != 0) {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory base is not a directory of the current user or root")
	}
	return base, nil
}

// endpointPaths returns a new socket path and token path in dir. Each launch
// gets new random names, so two server processes of one user never share a
// helper, and a process never needs to remove a file of another process.
func endpointPaths(dir string) (socket, token string, err error) {
	raw := make([]byte, endpointSuffixBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", unavailable(ReasonLaunchFailed, "Reminders helper name generation failed")
	}
	suffix := hex.EncodeToString(raw)
	socket = filepath.Join(dir, "helper-"+suffix+".sock")
	token = filepath.Join(dir, "token-"+suffix)
	if len(socket) > maxSocketPathBytes {
		return "", "", unavailable(ReasonInsecureSocketDir, "Reminders socket path is too long for a Unix socket")
	}
	return socket, token, nil
}
