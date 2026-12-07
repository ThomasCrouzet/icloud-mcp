//go:build darwin

package machelper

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
	openPath        = "/usr/bin/open"
	getconfPath     = "/usr/bin/getconf"
	getconfTimeout  = 5 * time.Second
	maxGetconfBytes = 1024
	// getconfPathEnv is the only variable that /usr/bin/getconf gets.
	getconfPathEnv = "PATH=/usr/bin:/bin"
	// socketDirPrefix starts the name of the per-user socket directory.
	socketDirPrefix = "icloud-mcp-helper-"
)

// DarwinUserTempDir returns confstr(_CS_DARWIN_USER_TEMP_DIR), the private
// per-user temporary directory, through /usr/bin/getconf. golang.org/x/sys has
// no confstr binding, and the build has no cgo. There is no fallback to TMPDIR
// or /tmp.
func DarwinUserTempDir() (string, error) {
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

// darwinLauncher starts the helper through LaunchServices, so TCC charges the
// request to the helper bundle and not to the parent process. It remembers the
// socket and token paths it created, and it removes only those.
type darwinLauncher struct {
	mu      sync.Mutex
	created map[string]bool
	base    func() (string, error)
}

func platformLauncher() Launcher {
	return &darwinLauncher{created: map[string]bool{}, base: DarwinUserTempDir}
}

// Supported reports whether this build can run the helper.
func Supported() bool { return true }

func (l *darwinLauncher) Launch(ctx context.Context, options LaunchOptions) (Endpoint, error) {
	// A development build without a helper pin starts nothing.
	if _, err := helperRequirement(); err != nil {
		return Endpoint{}, err
	}
	if err := validateDomains(options.Domains); err != nil {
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
		return Endpoint{}, Unavailable(ReasonInsecureSocketDir, "helper socket path is already in use")
	}
	token, err := newToken()
	if err != nil {
		return Endpoint{}, Unavailable(ReasonLaunchFailed, "helper token generation failed")
	}
	if err := writeToken(tokenPath, token); err != nil {
		return Endpoint{}, Unavailable(ReasonInsecureSocketDir, "helper token file could not be written safely")
	}
	l.remember(socket, tokenPath)
	args := []string{
		"-g", "-n", "-a", app, "--args",
		"--socket", socket,
		"--token-file", tokenPath,
		"--domains", strings.Join(options.Domains, ","),
	}
	if options.RequestAccess {
		args = append(args, "--request-access")
	}
	openBound, _, _ := options.Bounds()
	openCtx, cancel := context.WithTimeout(ctx, openBound)
	defer cancel()
	command := exec.CommandContext(openCtx, openPath, args...) // #nosec G204 -- fixed binary, arguments are local paths
	if err := command.Run(); err != nil {
		l.release(socket, tokenPath)
		if ctxErr := ContextError(ctx); ctxErr != nil {
			return Endpoint{}, ctxErr
		}
		return Endpoint{}, Unavailable(ReasonLaunchFailed, "LaunchServices did not start the macOS helper")
	}
	if err := waitForSocket(ctx, socket, options); err != nil {
		l.release(socket, tokenPath)
		return Endpoint{}, err
	}
	return Endpoint{Socket: socket, Token: token}, nil
}

// Release removes the socket and token files of an endpoint that this launcher
// created. A live helper keeps its listener and exits when idle.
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

// release removes each path that this launcher created and forgets it. A path
// that the launcher did not create stays in place.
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

// socketDir creates or checks <user temp dir>/icloud-mcp-helper-<uid>. On reuse
// it must be a real directory, owned by the current user, with mode 0700.
func (l *darwinLauncher) socketDir() (string, error) {
	uid := os.Getuid()
	base, err := socketBase(l.base, lstatBase, uid)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, fmt.Sprintf("%s%d", socketDirPrefix, uid))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", Unavailable(ReasonInsecureSocketDir, "helper socket directory could not be created")
	}
	info, err := os.Lstat(dir)
	if err != nil || !secureDir(info, uid) {
		return "", Unavailable(ReasonInsecureSocketDir, "helper socket directory is not private to the current user")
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

// locateHelper returns the helper bundle path. The order is the path in
// ICLOUD_MCP_HELPER, the path in the deprecated ICLOUD_MCP_REMINDERS_HELPER,
// the folder of the running binary, /Applications, and ~/Applications. Each
// folder is tried with the current app name before the deprecated app name.
// Both deprecated forms log a warning once.
func locateHelper() (string, error) {
	deprecatedEnv := strings.TrimSpace(os.Getenv(DeprecatedHelperEnvVar))
	if deprecatedEnv != "" {
		warnDeprecatedEnv()
	}
	candidates, err := helperCandidates(
		strings.TrimSpace(os.Getenv(HelperEnvVar)),
		deprecatedEnv,
		helperDirectories(),
	)
	if err != nil {
		return "", err
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate.path); err == nil && info.IsDir() {
			if candidate.deprecated {
				warnDeprecatedBundle()
			}
			return candidate.path, nil
		}
	}
	return "", Unavailable(ReasonHelperNotFound, "macOS helper bundle was not found")
}

// helperDirectories returns the folders that the discovery searches, in order.
func helperDirectories() []string {
	var dirs []string
	if executable, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(executable))
	}
	dirs = append(dirs, "/Applications")
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

// Both deprecation warnings print once for the lifetime of the process.
var deprecatedEnvOnce sync.Once
var deprecatedBundleOnce sync.Once

func warnDeprecatedEnv() {
	deprecatedEnvOnce.Do(func() {
		fmt.Fprintln(os.Stderr, "icloud-mcp: warning: "+DeprecatedHelperEnvVar+" is deprecated; set "+HelperEnvVar+" instead")
	})
}

func warnDeprecatedBundle() {
	deprecatedBundleOnce.Do(func() {
		fmt.Fprintln(os.Stderr, "icloud-mcp: warning: "+DeprecatedHelperBundleName+" is deprecated; install "+HelperBundleName+" in /Applications")
	})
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

// waitForSocket polls for the helper socket. The bounds of the launch select
// the limit: an authorize launch polls for the whole command budget, because
// the first launch waits for the macOS confirmation to open the app and for the
// privacy dialogs, and a tool call polls for five seconds only.
func waitForSocket(ctx context.Context, socket string, options LaunchOptions) error {
	_, limit, message := options.Bounds()
	if err := pollForSocket(ctx, socket, limit, probeSocket); err != nil {
		if errors.Is(err, errSocketMissing) {
			return Unavailable(ReasonLaunchFailed, message)
		}
		return err
	}
	return nil
}

// probeSocket reports true when a Unix socket file exists at path.
func probeSocket(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSocket != 0
}
