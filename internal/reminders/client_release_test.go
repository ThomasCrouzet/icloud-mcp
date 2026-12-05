package reminders

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
)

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
