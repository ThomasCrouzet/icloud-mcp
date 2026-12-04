//go:build darwin

package reminders

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDarwinUserTempDirIsThePrivateUserDir checks that the socket base is
// the per-user directory from confstr(_CS_DARWIN_USER_TEMP_DIR), and that it
// does not follow TMPDIR.
func TestDarwinUserTempDirIsThePrivateUserDir(t *testing.T) {
	t.Setenv("TMPDIR", "/tmp/")
	launcher, ok := platformLauncher().(*darwinLauncher)
	if !ok {
		t.Fatal("platformLauncher is not the darwin launcher")
	}
	dir, err := launcher.socketDir()
	if err != nil {
		t.Fatalf("socketDir: %v", err)
	}
	if !strings.HasPrefix(dir, "/var/folders/") && !strings.HasPrefix(dir, "/private/var/folders/") {
		t.Fatalf("socket dir = %s, want the per-user /var/folders directory", dir)
	}
}

// TestLauncherWithoutUserTempDirFails checks the error path: no fallback to
// TMPDIR or /tmp, and no helper start.
func TestLauncherWithoutUserTempDirFails(t *testing.T) {
	launcher := &darwinLauncher{created: map[string]bool{}, base: func() (string, error) {
		return "", errors.New("confstr failed")
	}}
	t.Setenv(helperEnvVar, "/nonexistent/IcloudMcpReminders.app")
	_, err := launcher.Launch(context.Background(), LaunchOptions{})
	if typed := AsError(err); typed == nil || typed.Reason != ReasonInsecureSocketDir {
		if typed != nil && typed.Reason == "dev_helper_not_pinned" {
			t.Skip("the development build stops before the directory check")
		}
		t.Fatalf("Launch = %v, want unavailable/%s", err, ReasonInsecureSocketDir)
	}
}

// TestLauncherReleasesOnlyFilesItCreated checks that the launcher never
// removes a socket or token file of another process.
func TestLauncherReleasesOnlyFilesItCreated(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "rmt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	foreign := filepath.Join(dir, "helper-aaaaaaaaaaaa.sock")
	listener, err := net.Listen("unix", foreign)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	ownToken := filepath.Join(dir, "token-bbbbbbbbbbbb")
	if err := writeToken(ownToken, strings.Repeat("0", TokenHexLength)); err != nil {
		t.Fatal(err)
	}
	launcher := &darwinLauncher{created: map[string]bool{}}
	launcher.remember(ownToken)
	launcher.Release(Endpoint{Socket: foreign})
	launcher.release(foreign, ownToken)
	if _, err := os.Lstat(foreign); err != nil {
		t.Fatalf("a foreign socket was removed: %v", err)
	}
	if _, err := os.Lstat(ownToken); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("own token file stays: %v", err)
	}
	ownSocket := filepath.Join(dir, "helper-cccccccccccc.sock")
	own, err := net.Listen("unix", ownSocket)
	if err != nil {
		t.Fatal(err)
	}
	own.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = own.Close()
	launcher.remember(ownSocket)
	launcher.Release(Endpoint{Socket: ownSocket})
	if _, err := os.Lstat(ownSocket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("own socket stays: %v", err)
	}
}
