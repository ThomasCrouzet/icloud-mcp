package imapadapter

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// idleScript is a scripted IMAP server for one IDLE watch. It advertises IDLE,
// answers one EXAMINE, and answers every IDLE with a continuation and one
// untagged change, so the test proves both the change signal and the re-issue.
type idleScript struct {
	mu       sync.Mutex
	commands []string
	idles    int
	dones    int
	refusals int
	// noIdle withholds the IDLE capability, which makes the adapter fail
	// closed instead of sending an unadvertised command.
	noIdle bool
	// refuseIdle answers IDLE with a tagged BAD, which leaves the connection
	// usable and makes the adapter fall back to polling.
	refuseIdle bool
	// statusMessages is the MESSAGES value of every STATUS reply.
	statusMessages int
	statusUIDNext  int
	// noStatusUIDNext omits UIDNEXT from every STATUS reply, as a server that
	// does not maintain it does.
	noStatusUIDNext bool
	// idling, when set, holds the first IDLE before its continuation: the
	// server closes idling and waits for release.
	idling  chan struct{}
	release chan struct{}
}

func (s *idleScript) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return
	}
	write := func(text string) bool {
		_, err := conn.Write([]byte(text))
		return err == nil
	}
	capability := "IMAP4rev1 IDLE UIDPLUS"
	if s.noIdle {
		capability = "IMAP4rev1 UIDPLUS"
	}
	if !write("* OK [CAPABILITY " + capability + "] ready\r\n") {
		return
	}
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return
		}
		tag, verb := fields[0], strings.ToUpper(fields[1])
		s.mu.Lock()
		s.commands = append(s.commands, line)
		s.mu.Unlock()
		switch verb {
		case "LOGIN":
			if !write(tag + " OK authenticated\r\n") {
				return
			}
		case "CAPABILITY":
			if !write("* CAPABILITY " + capability + "\r\n" + tag + " OK capability\r\n") {
				return
			}
		case "EXAMINE", "SELECT":
			reply := "* 3 EXISTS\r\n* 0 RECENT\r\n* OK [UIDVALIDITY 42] validity\r\n" +
				"* OK [UIDNEXT 4] next\r\n* FLAGS (\\Seen)\r\n" + tag + " OK [READ-ONLY] selected\r\n"
			if !write(reply) {
				return
			}
		case "STATUS":
			s.mu.Lock()
			s.statusUIDNext++
			messages := s.statusMessages % 10
			uidNext := s.statusUIDNext % 10
			noUIDNext := s.noStatusUIDNext
			s.mu.Unlock()
			items := "MESSAGES " + string(rune('0'+messages))
			if !noUIDNext {
				items += " UIDNEXT " + string(rune('0'+uidNext))
			}
			if !write("* STATUS \"INBOX\" (" + items + ")\r\n" + tag + " OK status\r\n") {
				return
			}
		case "IDLE":
			if s.refuseIdle {
				s.mu.Lock()
				s.refusals++
				s.mu.Unlock()
				if !write(tag + " BAD IDLE is not available\r\n") {
					return
				}
				continue
			}
			if s.idling != nil {
				close(s.idling)
				<-s.release
				return
			}
			if !write("+ idling\r\n") {
				return
			}
			s.mu.Lock()
			s.idles++
			exists := 3 + s.idles
			s.mu.Unlock()
			if !write("* " + string(rune('0'+exists%10)) + " EXISTS\r\n") {
				return
			}
			// IDLE forbids another command until DONE, so the next line is the
			// client's DONE.
			if _, err := reader.ReadString('\n'); err != nil {
				return
			}
			s.mu.Lock()
			s.dones++
			s.mu.Unlock()
			if !write(tag + " OK IDLE completed\r\n") {
				return
			}
		case "LOGOUT":
			_ = write("* BYE closing\r\n" + tag + " OK logout\r\n")
			return
		default:
			if !write(tag + " OK scripted\r\n") {
				return
			}
		}
	}
}

func (s *idleScript) sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.commands, "\n")
}

func (s *idleScript) counts() (idles, dones int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.idles, s.dones
}

// startIdleWatch connects one watch session to a scripted server.
func startIdleWatch(t *testing.T, script *idleScript) (changed chan struct{}, stop func()) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithCancel(context.Background())
	session, err := NewWatchSession(ctx, clientConn, "person@example.test", "app-password")
	if err != nil {
		cancel()
		t.Fatalf("watch session: %v", err)
	}
	changed = make(chan struct{}, 16)
	done := make(chan error, 1)
	go func() {
		done <- session.IdleWatch(ctx, "INBOX", 40*time.Millisecond, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	return changed, func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("IdleWatch = %v, want the cancellation", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the watch did not stop")
		}
		_ = session.Close()
	}
}

func TestMailboxStateKeepsAnUnknownUIDNext(t *testing.T) {
	script := &idleScript{statusMessages: 3, noStatusUIDNext: true}
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session, err := NewWatchSession(ctx, clientConn, "person@example.test", "app-password")
	if err != nil {
		t.Fatalf("watch session: %v", err)
	}
	defer func() { _ = session.Close() }()
	state, err := session.MailboxState("INBOX")
	if err != nil {
		t.Fatalf("MailboxState = %v, want the reply accepted", err)
	}
	if state.Messages != 3 || state.UIDNext != 0 {
		t.Fatalf("MailboxState = %+v, want three messages and an unknown UIDNEXT", state)
	}
}

func TestPollingFallbackSurvivesAStatusReplyWithoutUIDNext(t *testing.T) {
	previous := pollInterval
	pollInterval = 20 * time.Millisecond
	t.Cleanup(func() { pollInterval = previous })

	script := &idleScript{refuseIdle: true, statusMessages: 3, noStatusUIDNext: true}
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session, err := NewWatchSession(ctx, clientConn, "person@example.test", "app-password")
	if err != nil {
		t.Fatalf("watch session: %v", err)
	}
	defer func() { _ = session.Close() }()

	changed := make(chan struct{}, 4)
	done := make(chan error, 1)
	go func() {
		done <- session.IdleWatch(ctx, "INBOX", time.Minute, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	// The baseline STATUS arrives first. A reply without UIDNEXT must not end
	// the watch there.
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(script.sent(), "STATUS") {
		if time.Now().After(deadline) {
			t.Fatalf("no STATUS before the fallback: %s", script.sent())
		}
		select {
		case err := <-done:
			t.Fatalf("the watch ended on a STATUS reply without UIDNEXT: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	// The message count still moves, so the fallback still reports the change.
	script.mu.Lock()
	script.statusMessages = 5
	script.mu.Unlock()
	select {
	case <-changed:
	case err := <-done:
		t.Fatalf("the watch ended without a change: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatalf("no change report without UIDNEXT; commands:\n%s", script.sent())
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("IdleWatch = %v, want the cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not stop")
	}
}

func TestIdleWatchReportsUnilateralChanges(t *testing.T) {
	script := &idleScript{}
	changed, stop := startIdleWatch(t, script)
	defer stop()

	waits := 0
	for waits < 2 {
		select {
		case <-changed:
			waits++
		case <-time.After(5 * time.Second):
			t.Fatalf("changes = %d, want one per IDLE window", waits)
		}
	}
	commands := script.sent()
	if !strings.Contains(commands, "EXAMINE") && !strings.Contains(commands, "SELECT") {
		t.Fatalf("no mailbox selection: %s", commands)
	}
	if !strings.Contains(commands, "IDLE") {
		t.Fatalf("no IDLE command: %s", commands)
	}
	// A refresh closes IDLE with DONE and re-issues it, so the session never
	// sits idle past the refresh budget.
	idles, dones := script.counts()
	if idles < 2 || dones < 1 {
		t.Fatalf("IDLE windows = %d, DONE = %d, want a re-issue", idles, dones)
	}
}

func TestIdleWatchStopsOnCancellation(t *testing.T) {
	script := &idleScript{}
	changed, stop := startIdleWatch(t, script)
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no change report")
	}
	stop()
	if idles, _ := script.counts(); idles < 1 {
		t.Fatalf("IDLE windows = %d", idles)
	}
}

func TestIdleWatchRefusesAnUnadvertisedIdle(t *testing.T) {
	script := &idleScript{noIdle: true}
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session, err := NewWatchSession(ctx, clientConn, "person@example.test", "app-password")
	if err != nil {
		t.Fatalf("watch session: %v", err)
	}
	defer func() { _ = session.Close() }()
	watchErr := session.IdleWatch(ctx, "INBOX", time.Minute, func() {})
	if !errors.Is(watchErr, errUnadvertisedIdle) {
		t.Fatalf("IdleWatch = %v, want the unadvertised-IDLE refusal", watchErr)
	}
	for _, command := range strings.Split(script.sent(), "\n") {
		if fields := strings.Fields(command); len(fields) >= 2 && strings.EqualFold(fields[1], "IDLE") {
			t.Fatalf("the client sent an unadvertised IDLE: %q", command)
		}
	}
}

func TestIdleWatchRequiresAWatchSession(t *testing.T) {
	session := &Session{}
	if err := session.IdleWatch(context.Background(), "INBOX", time.Minute, func() {}); !errors.Is(err, errUnadvertisedIdle) {
		t.Fatalf("IdleWatch on a plain session = %v", err)
	}
}

func TestIdleWatchFallsBackToPollingAfterTwoRefusals(t *testing.T) {
	previous := pollInterval
	pollInterval = 20 * time.Millisecond
	t.Cleanup(func() { pollInterval = previous })

	script := &idleScript{refuseIdle: true, statusMessages: 3}
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session, err := NewWatchSession(ctx, clientConn, "person@example.test", "app-password")
	if err != nil {
		t.Fatalf("watch session: %v", err)
	}
	defer func() { _ = session.Close() }()

	changed := make(chan struct{}, 4)
	done := make(chan error, 1)
	go func() {
		done <- session.IdleWatch(ctx, "INBOX", time.Minute, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()
	// Two refusals send the watch to the polling path, where a STATUS that
	// moves UIDNEXT reports one change.
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatalf("no change report from the polling fallback; commands:\n%s", script.sent())
	}
	script.mu.Lock()
	refusals := script.refusals
	script.mu.Unlock()
	if refusals < 2 {
		t.Fatalf("IDLE refusals = %d, want 2 before the fallback", refusals)
	}
	if !strings.Contains(script.sent(), "STATUS") {
		t.Fatalf("no STATUS command in the fallback: %s", script.sent())
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("IdleWatch = %v, want the cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not stop")
	}
}

// A cancellation closes the connection, so a command in flight fails. The
// watch must report the cancellation, not that IMAP failure.
func TestIdleWatchReportsCancellationOverAConnectionFailure(t *testing.T) {
	script := &idleScript{idling: make(chan struct{}), release: make(chan struct{})}
	defer close(script.release)
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session, err := NewWatchSession(ctx, clientConn, "person@example.test", "app-password")
	if err != nil {
		t.Fatalf("watch session: %v", err)
	}
	defer func() { _ = session.Close() }()
	done := make(chan error, 1)
	go func() {
		done <- session.IdleWatch(ctx, "INBOX", time.Minute, func() {})
	}()
	select {
	case <-script.idling:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not send IDLE")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("IdleWatch = %v, want the cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not stop")
	}
}
