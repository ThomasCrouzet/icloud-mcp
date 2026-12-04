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
	"syscall"
	"time"
)

const (
	helperBundleName = "IcloudMcpReminders.app"
	helperEnvVar     = "ICLOUD_MCP_REMINDERS_HELPER"
	openPath         = "/usr/bin/open"
	socketPollLimit  = 5 * time.Second
	socketPollStep   = 50 * time.Millisecond
	openTimeout      = 10 * time.Second
)

// darwinLauncher starts the helper through LaunchServices, so TCC charges
// the request to the helper bundle and not to the parent process.
type darwinLauncher struct{}

func platformLauncher() Launcher { return darwinLauncher{} }

// Supported reports whether this build can run the Reminders helper.
func Supported() bool { return true }

func (darwinLauncher) Launch(ctx context.Context, options LaunchOptions) (Endpoint, error) {
	dir, err := socketDir()
	if err != nil {
		return Endpoint{}, err
	}
	app, err := locateHelper()
	if err != nil {
		return Endpoint{}, err
	}
	socket := filepath.Join(dir, "helper.sock")
	tokenPath := filepath.Join(dir, "token")
	token, err := newToken()
	if err != nil {
		return Endpoint{}, unavailable(ReasonLaunchFailed, "Reminders helper token generation failed")
	}
	if err := removeIfPresent(socket); err != nil {
		return Endpoint{}, unavailable(ReasonInsecureSocketDir, "Reminders socket directory is not usable")
	}
	if err := writeToken(tokenPath, token); err != nil {
		return Endpoint{}, unavailable(ReasonInsecureSocketDir, "Reminders token file could not be written safely")
	}
	args := []string{"-g", "-n", "-a", app, "--args", "--socket", socket, "--token-file", tokenPath}
	if options.RequestAccess {
		args = append(args, "--request-access")
	}
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	command := exec.CommandContext(openCtx, openPath, args...) // #nosec G204 -- fixed binary, arguments are local paths
	if err := command.Run(); err != nil {
		_ = removeIfPresent(tokenPath)
		if ctxErr := contextError(ctx); ctxErr != nil {
			return Endpoint{}, ctxErr
		}
		return Endpoint{}, unavailable(ReasonLaunchFailed, "LaunchServices did not start the Reminders helper")
	}
	if err := waitForSocket(ctx, socket); err != nil {
		_ = removeIfPresent(tokenPath)
		return Endpoint{}, err
	}
	return Endpoint{Socket: socket, Token: token}, nil
}

// socketDir creates or checks <TMPDIR>/icloud-mcp-reminders-<uid>. On reuse
// it must be a real directory, owned by the current user, with mode 0700.
func socketDir() (string, error) {
	uid := os.Getuid()
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("icloud-mcp-reminders-%d", uid))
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

// writeToken removes an old token file and creates a new one with mode 0600.
// O_EXCL and O_NOFOLLOW refuse a file or a symlink that appears in between.
func writeToken(path, token string) error {
	if err := removeIfPresent(path); err != nil {
		return err
	}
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
