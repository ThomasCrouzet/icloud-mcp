//go:build darwin

package reminders

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	helperBundleName = "IcloudMcpReminders.app"
	helperEnvVar     = "ICLOUD_MCP_REMINDERS_HELPER"
	openPath         = "/usr/bin/open"
	getconfPath      = "/usr/bin/getconf"
	socketPollLimit  = 5 * time.Second
	socketPollStep   = 50 * time.Millisecond
	openTimeout      = 10 * time.Second
	getconfTimeout   = 5 * time.Second
	maxGetconfBytes  = 1024
	// getconfPathEnv is the only variable that /usr/bin/getconf gets.
	getconfPathEnv = "PATH=/usr/bin:/bin"
	// socketDirPrefix starts the name of the per-user socket directory.
	socketDirPrefix = "icloud-mcp-reminders-"
)

// darwinLauncher starts the helper through LaunchServices, so TCC charges
// the request to the helper bundle and not to the parent process. It
// remembers the socket and token paths it created, and it removes only
// those.
type darwinLauncher struct {
	mu      sync.Mutex
	created map[string]bool
	base    func() (string, error)
}

func platformLauncher() Launcher {
	return &darwinLauncher{created: map[string]bool{}, base: darwinUserTempDir}
}

// Supported reports whether this build can run the Reminders helper.
func Supported() bool { return true }

func (l *darwinLauncher) Launch(ctx context.Context, options LaunchOptions) (Endpoint, error) {
	// A development build without a helper pin starts nothing.
	if _, err := helperRequirement(); err != nil {
		return Endpoint{}, err
	}
	dir, err := l.socketDir()
	if err != nil {
		return Endpoint{}, err
	}
	app, err := locateHelper()
	if err != nil {
		return Endpoint{}, err
	}
	socket, tokenPath, err := endpointPaths(dir)
	if err != nil {
		return Endpoint{}, err
	}
	// The names are new. A file at either path belongs to someone else:
	// fail and leave it in place.
	if _, err := os.Lstat(socket); !errors.Is(err, fs.ErrNotExist) {
		return Endpoint{}, unavailable(ReasonInsecureSocketDir, "Reminders socket path is already in use")
	}
	token, err := newToken()
	if err != nil {
		return Endpoint{}, unavailable(ReasonLaunchFailed, "Reminders helper token generation failed")
	}
	if err := writeToken(tokenPath, token); err != nil {
		return Endpoint{}, unavailable(ReasonInsecureSocketDir, "Reminders token file could not be written safely")
	}
	l.remember(socket, tokenPath)
	args := []string{"-g", "-n", "-a", app, "--args", "--socket", socket, "--token-file", tokenPath}
	if options.RequestAccess {
		args = append(args, "--request-access")
	}
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	command := exec.CommandContext(openCtx, openPath, args...) // #nosec G204 -- fixed binary, arguments are local paths
	if err := command.Run(); err != nil {
		l.release(socket, tokenPath)
		if ctxErr := contextError(ctx); ctxErr != nil {
			return Endpoint{}, ctxErr
		}
		return Endpoint{}, unavailable(ReasonLaunchFailed, "LaunchServices did not start the Reminders helper")
	}
	if err := waitForSocket(ctx, socket); err != nil {
		l.release(socket, tokenPath)
		return Endpoint{}, err
	}
	return Endpoint{Socket: socket, Token: token}, nil
}

// Release removes the socket and token files of an endpoint that this
// launcher created. A live helper keeps its listener and exits when idle.
func (l *darwinLauncher) Release(endpoint Endpoint) {
	if endpoint.Socket == "" {
		return
	}
	dir := filepath.Dir(endpoint.Socket)
	suffix := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(endpoint.Socket), "helper-"), ".sock")
	l.release(endpoint.Socket, filepath.Join(dir, "token-"+suffix))
}

func (l *darwinLauncher) remember(paths ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, path := range paths {
		l.created[path] = true
	}
}

// release removes each path that this launcher created and forgets it. A
// path that the launcher did not create stays in place.
func (l *darwinLauncher) release(paths ...string) {
	uid := os.Getuid()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, path := range paths {
		if !l.created[path] {
			continue
		}
		delete(l.created, path)
		info, err := os.Lstat(path)
		if err != nil {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != uid || info.Mode()&fs.ModeSymlink != 0 || info.IsDir() {
			continue
		}
		_ = removeIfPresent(path)
	}
}

// darwinUserTempDir returns confstr(_CS_DARWIN_USER_TEMP_DIR), the private
// per-user temporary directory, through /usr/bin/getconf. golang.org/x/sys
// has no confstr binding, and the build has no cgo. There is no fallback to
// TMPDIR or /tmp.
func darwinUserTempDir() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), getconfTimeout)
	defer cancel()
	var output boundedBuffer
	command := getconfCommand(ctx)
	command.Stdout = &output
	if err := command.Run(); err != nil || output.overflow {
		return "", errors.New("getconf DARWIN_USER_TEMP_DIR failed")
	}
	return output.String(), nil
}

// getconfCommand runs getconf with a fixed minimal environment. It never
// inherits the environment of the server, so no variable of the MCP host
// reaches it.
func getconfCommand(ctx context.Context) *exec.Cmd {
	command := exec.CommandContext(ctx, getconfPath, "DARWIN_USER_TEMP_DIR") // #nosec G204 -- fixed binary and argument
	command.Env = []string{getconfPathEnv}
	return command
}

// lstatBase reports whether path is a real directory and its owner.
func lstatBase(path string) (baseInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return baseInfo{}, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return baseInfo{}, errors.New("no owner information")
	}
	return baseInfo{dir: info.Mode().IsDir(), owner: int(stat.Uid)}, nil
}

// boundedBuffer keeps at most maxGetconfBytes.
type boundedBuffer struct {
	strings.Builder
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxGetconfBytes {
		b.overflow = true
		return len(p), nil
	}
	return b.Builder.Write(p)
}

// socketDir creates or checks <user temp dir>/icloud-mcp-reminders-<uid>.
// On reuse it must be a real directory, owned by the current user, with mode
// 0700.
func (l *darwinLauncher) socketDir() (string, error) {
	uid := os.Getuid()
	base, err := socketBase(l.base, lstatBase, uid)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, fmt.Sprintf("%s%d", socketDirPrefix, uid))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory could not be created")
	}
	info, err := os.Lstat(dir)
	if err != nil || !secureDir(info, uid) {
		return "", unavailable(ReasonInsecureSocketDir, "Reminders socket directory is not private to the current user")
	}
	return dir, nil
}

func secureDir(info fs.FileInfo, uid int) bool {
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == uid
}

// locateHelper returns the helper bundle path in the protocol order.
func locateHelper() (string, error) {
	var candidates []string
	if value := os.Getenv(helperEnvVar); value != "" {
		if !filepath.IsAbs(value) {
			return "", unavailable(ReasonHelperNotFound, "ICLOUD_MCP_REMINDERS_HELPER must be an absolute path")
		}
		candidates = append(candidates, filepath.Clean(value))
	}
	if executable, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(executable), helperBundleName))
	}
	candidates = append(candidates, filepath.Join("/Applications", helperBundleName))
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		candidates = append(candidates, filepath.Join(home, "Applications", helperBundleName))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate, nil
		}
	}
	return "", unavailable(ReasonHelperNotFound, "Reminders helper bundle was not found")
}

func newToken() (string, error) {
	raw := make([]byte, TokenHexLength/2)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// writeToken creates a new token file with mode 0600. O_EXCL and O_NOFOLLOW
// refuse an existing file or symlink; the launcher never removes it.
func writeToken(path, token string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) // #nosec G304 -- path is inside the checked private directory
	if err != nil {
		return err
	}
	_, writeErr := file.Write([]byte(token))
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = removeIfPresent(path)
		return errors.New("token write failed")
	}
	return nil
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// waitForSocket polls for the helper socket for at most 5 s.
func waitForSocket(ctx context.Context, socket string) error {
	limit := time.NewTimer(socketPollLimit)
	defer limit.Stop()
	ticker := time.NewTicker(socketPollStep)
	defer ticker.Stop()
	for {
		if info, err := os.Lstat(socket); err == nil && info.Mode()&fs.ModeSocket != 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return contextError(ctx)
		case <-limit.C:
			return unavailable(ReasonLaunchFailed, "Reminders helper socket did not appear within 5 s")
		case <-ticker.C:
		}
	}
}
