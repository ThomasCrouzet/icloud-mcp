package reminders

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// TestSocketBaseNeverFallsBackToTmp checks the error path of the per-user
// temporary directory lookup: a failed or unusable value fails the launch
// with insecure_socket_dir, and no result names /tmp.
func TestSocketBaseNeverFallsBackToTmp(t *testing.T) {
	for name, lookup := range map[string]func() (string, error){
		"nil lookup": nil,
		"error":      func() (string, error) { return "", errors.New("confstr failed") },
		"empty":      func() (string, error) { return "\n", nil },
		"relative":   func() (string, error) { return "var/folders/x/T/", nil },
		"nul":        func() (string, error) { return "/var/folders/x\x00/T/", nil },
	} {
		base, err := socketBase(lookup)
		typed := AsError(err)
		if typed == nil || typed.Code != CodeUnavailable || typed.Reason != ReasonInsecureSocketDir || base != "" {
			t.Fatalf("%s: base=%q err=%v, want unavailable/%s", name, base, err, ReasonInsecureSocketDir)
		}
	}
	base, err := socketBase(func() (string, error) {
		return "/var/folders/yv/m1s96k4j271gp10f_4xp5pdh0000gn/T/\n", nil
	})
	if err != nil || base != "/var/folders/yv/m1s96k4j271gp10f_4xp5pdh0000gn/T" {
		t.Fatalf("base=%q err=%v", base, err)
	}
}

// TestEndpointPathsAreRandomPerLaunch checks that each launch gets its own
// socket and token names in the directory, and that the socket path of a
// typical macOS user temp dir fits sun_path.
func TestEndpointPathsAreRandomPerLaunch(t *testing.T) {
	dir := "/var/folders/yv/m1s96k4j271gp10f_4xp5pdh0000gn/T/icloud-mcp-reminders-501"
	pattern := regexp.MustCompile(`^helper-([0-9a-f]{12})\.sock$`)
	seen := map[string]bool{}
	for range 64 {
		socket, token, err := endpointPaths(dir)
		if err != nil {
			t.Fatal(err)
		}
		match := pattern.FindStringSubmatch(filepath.Base(socket))
		if filepath.Dir(socket) != dir || filepath.Dir(token) != dir || match == nil || filepath.Base(token) != "token-"+match[1] {
			t.Fatalf("socket=%s token=%s", socket, token)
		}
		if len(socket) > maxSocketPathBytes {
			t.Fatalf("socket path has %d bytes", len(socket))
		}
		if seen[socket] {
			t.Fatalf("socket name %s repeats", socket)
		}
		seen[socket] = true
	}
	_, _, err := endpointPaths("/" + strings.Repeat("d", 90))
	if typed := AsError(err); typed == nil || typed.Reason != ReasonInsecureSocketDir {
		t.Fatalf("long dir: err=%v", err)
	}
}

type releasingLauncher struct {
	mu       sync.Mutex
	next     int
	released []string
}

func (l *releasingLauncher) Launch(context.Context, LaunchOptions) (Endpoint, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	return Endpoint{Socket: "/s/helper-" + string(rune('a'+l.next)) + ".sock", Token: strings.Repeat("0", TokenHexLength)}, nil
}

func (l *releasingLauncher) Release(endpoint Endpoint) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.released = append(l.released, endpoint.Socket)
}

// TestClientReleasesOnlyItsOwnEndpoints checks that a relaunch and Close
// hand the replaced endpoint, and only that one, back to the launcher.
func TestClientReleasesOnlyItsOwnEndpoints(t *testing.T) {
	launcher := &releasingLauncher{}
	client := NewClient(Options{Launcher: launcher, Verifier: acceptAll{}})
	first, generation, err := client.currentEndpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := client.relaunch(context.Background(), generation)
	if err != nil || second.Socket == first.Socket {
		t.Fatalf("relaunch: %v %v", second, err)
	}
	client.Close()
	client.Close()
	if strings.Join(launcher.released, ",") != first.Socket+","+second.Socket {
		t.Fatalf("released = %v, want %s then %s", launcher.released, first.Socket, second.Socket)
	}
}

type acceptAll struct{}

func (acceptAll) VerifyPeer(context.Context, *net.UnixConn, string) error { return nil }
