package mail

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIdleSession records what the watcher asked for and ends when the test
// says so.
type fakeIdleSession struct {
	mu       sync.Mutex
	mailbox  string
	refresh  time.Duration
	changed  func()
	closed   int
	endErr   error
	ended    chan struct{}
	finished chan struct{}
}

func newFakeIdleSession() *fakeIdleSession {
	return &fakeIdleSession{ended: make(chan struct{}, 1), finished: make(chan struct{}, 1)}
}

func (s *fakeIdleSession) IdleWatch(ctx context.Context, mailbox string, refresh time.Duration, changed func()) error {
	s.mu.Lock()
	s.mailbox = mailbox
	s.refresh = refresh
	s.changed = changed
	s.mu.Unlock()
	if s.endErr != nil {
		defer func() { s.finished <- struct{}{} }()
		return s.endErr
	}
	<-ctx.Done()
	s.finished <- struct{}{}
	return ctx.Err()
}

func (s *fakeIdleSession) Close() error {
	s.mu.Lock()
	s.closed++
	s.mu.Unlock()
	return nil
}

func (s *fakeIdleSession) fire() {
	s.mu.Lock()
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
}

func testIdleConfig() Config {
	return Config{Address: "person@example.com", Password: "app-password"}
}

func TestIdleWatcherHoldsOneSessionPerMailbox(t *testing.T) {
	session := newFakeIdleSession()
	var conns int
	watcher, err := newIdleWatcher(testIdleConfig(), func(context.Context) (net.Conn, error) {
		conns++
		client, peer := net.Pipe()
		_ = peer.Close()
		return client, nil
	}, func(context.Context, net.Conn, string, string) (idleSession, error) {
		return session, nil
	})
	if err != nil {
		t.Fatalf("newIdleWatcher: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var reports int
	go func() {
		done <- watcher.Watch(ctx, "INBOX", func() { reports++ })
	}()
	waitFor(t, func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		return session.mailbox == "INBOX"
	})
	if conns != 1 {
		t.Fatalf("connections = %d, want 1", conns)
	}
	session.mu.Lock()
	refresh := session.refresh
	session.mu.Unlock()
	if refresh <= 0 || refresh >= 29*time.Minute {
		t.Fatalf("IDLE refresh = %v, want a value below the 29-minute server timeout", refresh)
	}
	session.fire()
	session.fire()
	if reports != 2 {
		t.Fatalf("reports = %d, want one per untagged change", reports)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Watch = %v, want the cancellation", err)
	}
	session.mu.Lock()
	closed := session.closed
	session.mu.Unlock()
	if closed != 1 {
		t.Fatalf("session Close calls = %d, want 1", closed)
	}
}

func TestIdleWatcherReturnsADroppedSession(t *testing.T) {
	session := newFakeIdleSession()
	session.endErr = errors.New("connection reset")
	watcher, err := newIdleWatcher(testIdleConfig(), func(context.Context) (net.Conn, error) {
		client, peer := net.Pipe()
		_ = peer.Close()
		return client, nil
	}, func(context.Context, net.Conn, string, string) (idleSession, error) {
		return session, nil
	})
	if err != nil {
		t.Fatalf("newIdleWatcher: %v", err)
	}
	if err := watcher.Watch(context.Background(), "INBOX", func() {}); err == nil {
		t.Fatal("Watch returned no error for a dropped session")
	}
}

func TestIdleWatcherRefusesAnInvalidMailboxBeforeDialing(t *testing.T) {
	dialed := 0
	watcher, err := newIdleWatcher(testIdleConfig(), func(context.Context) (net.Conn, error) {
		dialed++
		client, peer := net.Pipe()
		_ = peer.Close()
		return client, nil
	}, func(context.Context, net.Conn, string, string) (idleSession, error) {
		return newFakeIdleSession(), nil
	})
	if err != nil {
		t.Fatalf("newIdleWatcher: %v", err)
	}
	if err := watcher.Watch(context.Background(), "", func() {}); err == nil {
		t.Fatal("Watch accepted an empty mailbox")
	}
	if err := watcher.Watch(context.Background(), "IN\x00BOX", func() {}); err == nil {
		t.Fatal("Watch accepted a mailbox with a control character")
	}
	if dialed != 0 {
		t.Fatalf("dials = %d, want none before a validated mailbox", dialed)
	}
}

func TestNewIdleWatcherRejectsBadConfiguration(t *testing.T) {
	cases := []struct {
		name   string
		config Config
	}{
		{"no address", Config{Password: "app-password"}},
		{"short password", Config{Address: "person@example.com", Password: "short"}},
		{"display name", Config{Address: "Person <person@example.com>", Password: "app-password"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := NewIdleWatcher(testCase.config, func(context.Context) (net.Conn, error) { return nil, nil }); err == nil {
				t.Fatal("NewIdleWatcher accepted an invalid configuration")
			}
		})
	}
	if _, err := NewIdleWatcher(testIdleConfig(), nil); err == nil {
		t.Fatal("NewIdleWatcher accepted a nil dialer")
	}
}

func TestIdleWatcherDialFailureIsClassified(t *testing.T) {
	watcher, err := newIdleWatcher(testIdleConfig(), func(context.Context) (net.Conn, error) {
		return nil, errors.New("no route to host")
	}, func(context.Context, net.Conn, string, string) (idleSession, error) {
		return newFakeIdleSession(), nil
	})
	if err != nil {
		t.Fatalf("newIdleWatcher: %v", err)
	}
	watchErr := watcher.Watch(context.Background(), "INBOX", func() {})
	if watchErr == nil {
		t.Fatal("Watch returned no error for a dial failure")
	}
	if strings.Contains(watchErr.Error(), "no route to host") {
		t.Fatalf("Watch error leaks the transport message: %q", watchErr.Error())
	}
}

// waitFor waits for one condition, or fails the test.
func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if done() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}
