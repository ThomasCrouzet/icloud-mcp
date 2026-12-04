package reminders

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"strings"
)

const (
	// socketDirPrefix starts the name of the per-user socket directory.
	socketDirPrefix = "icloud-mcp-reminders-"
	// endpointSuffixBytes is the random part of the socket and token names.
	// 6 bytes keep the socket path below the sun_path limit under the long
	// macOS per-user temporary directory.
	endpointSuffixBytes = 6
	// maxSocketPathBytes is the longest socket path that fits sun_path on
	// macOS (104 bytes) with its terminating NUL.
	maxSocketPathBytes = 103
)

// socketBase returns the per-user temporary directory that lookup reports.
// On macOS, lookup reads confstr(_CS_DARWIN_USER_TEMP_DIR). There is no
// fallback: os.TempDir can return the shared /tmp, so a failed or unusable
// lookup fails the launch.
func socketBase(lookup func() (string, error)) (string, error) {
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
	return filepath.Clean(value), nil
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
