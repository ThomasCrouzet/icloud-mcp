package machelper

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperCandidatesOrder checks the discovery order: the current variable,
// the deprecated variable, then each folder with the current app name before
// the deprecated app name.
func TestHelperCandidatesOrder(t *testing.T) {
	directories := []string{"/opt/bin", "/Applications", "/Users/me/Applications"}
	candidates, err := helperCandidates("/custom/IcloudMcpHelper.app", "/old/IcloudMcpReminders.app", directories)
	if err != nil {
		t.Fatalf("helperCandidates: %v", err)
	}
	want := []string{
		"/custom/IcloudMcpHelper.app",
		"/old/IcloudMcpReminders.app",
		"/opt/bin/IcloudMcpHelper.app",
		"/Applications/IcloudMcpHelper.app",
		"/Users/me/Applications/IcloudMcpHelper.app",
		"/opt/bin/IcloudMcpReminders.app",
		"/Applications/IcloudMcpReminders.app",
		"/Users/me/Applications/IcloudMcpReminders.app",
	}
	if len(candidates) != len(want) {
		t.Fatalf("candidates = %v", candidates)
	}
	for index, path := range want {
		if candidates[index].path != path {
			t.Fatalf("candidate %d = %q, want %q", index, candidates[index].path, path)
		}
		deprecated := strings.Contains(path, DeprecatedHelperBundleName)
		if candidates[index].deprecated != deprecated {
			t.Fatalf("candidate %q deprecated = %v", path, candidates[index].deprecated)
		}
	}
}

func TestHelperCandidatesWithoutVariables(t *testing.T) {
	candidates, err := helperCandidates("", "", []string{"/Applications"})
	if err != nil {
		t.Fatalf("helperCandidates: %v", err)
	}
	if len(candidates) != 2 || candidates[0].path != "/Applications/"+HelperBundleName || candidates[1].path != "/Applications/"+DeprecatedHelperBundleName {
		t.Fatalf("candidates = %v", candidates)
	}
}

func TestHelperCandidatesRefuseRelativePaths(t *testing.T) {
	if _, err := helperCandidates("IcloudMcpHelper.app", "", nil); AsError(err) == nil ||
		AsError(err).Reason != ReasonHelperNotFound ||
		!strings.Contains(AsError(err).Message, HelperEnvVar) {
		t.Fatalf("relative current path: %v", err)
	}
	if _, err := helperCandidates("", "IcloudMcpReminders.app", nil); AsError(err) == nil ||
		!strings.Contains(AsError(err).Message, DeprecatedHelperEnvVar) {
		t.Fatalf("relative deprecated path: %v", err)
	}
}

func TestHelperCandidatesCleanThePath(t *testing.T) {
	candidates, err := helperCandidates("/Applications//Nested/../IcloudMcpHelper.app", "", nil)
	if err != nil {
		t.Fatalf("helperCandidates: %v", err)
	}
	if candidates[0].path != "/Applications/IcloudMcpHelper.app" {
		t.Fatalf("path = %q", candidates[0].path)
	}
}

func TestValidateDomains(t *testing.T) {
	if err := validateDomains([]string{DomainReminders, "photos"}); err != nil {
		t.Fatalf("validateDomains: %v", err)
	}
	for _, domains := range [][]string{
		nil,
		{},
		{""},
		{"Reminders"},
		{"reminders", "reminders"},
		{"photos.read"},
		{strings.Repeat("a", 65)},
	} {
		if err := validateDomains(domains); err == nil {
			t.Fatalf("validateDomains(%q) accepted the list", domains)
		}
	}
}

// TestAuthorizePollWaitsForALateSocket proves the fix of the first authorize
// failure: a socket that appears six seconds after the launch passes in
// authorize mode, because that mode waits for the macOS confirmation, and it
// fails in server mode, because a tool call never waits for a dialog.
func TestAuthorizePollWaitsForALateSocket(t *testing.T) {
	if testing.Short() {
		t.Skip("waits eleven seconds")
	}
	started := time.Now()
	appear := started.Add(6 * time.Second)
	probe := func(string) bool { return time.Now().After(appear) }

	serverLimit, serverMessage := socketPollPlan(false)
	if serverLimit != socketPollLimit || !strings.Contains(serverMessage, "5 s") {
		t.Fatalf("server mode plan = %v %q", serverLimit, serverMessage)
	}
	if err := pollForSocket(context.Background(), "/tmp/x.sock", serverLimit, probe); err != errSocketMissing {
		t.Fatalf("server mode poll = %v, want errSocketMissing", err)
	}

	authorizeLimit, authorizeMessage := socketPollPlan(true)
	if authorizeLimit != 0 || !strings.Contains(authorizeMessage, "confirmation") {
		t.Fatalf("authorize mode plan = %v %q", authorizeLimit, authorizeMessage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := pollForSocket(ctx, "/tmp/x.sock", authorizeLimit, probe); err != nil {
		t.Fatalf("authorize mode poll: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 5*time.Second {
		t.Fatalf("the authorize poll returned after %v, before the socket appeared", elapsed)
	}
}

// TestPollForSocketLimit checks that the short limit gives up while the socket
// is still missing, and that a zero limit waits for the context alone.
func TestPollForSocketLimit(t *testing.T) {
	short := time.Now().Add(time.Minute)
	if err := pollForSocket(context.Background(), "/tmp/x.sock", 200*time.Millisecond, func(string) bool {
		return time.Now().After(short)
	}); err != errSocketMissing {
		t.Fatalf("pollForSocket = %v, want errSocketMissing", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if err := pollForSocket(ctx, "/tmp/x.sock", 0, func(string) bool { return false }); AsError(err) == nil ||
		AsError(err).Reason != ReasonDeadline {
		t.Fatalf("pollForSocket with a done context = %v", err)
	}
}

func TestPollForSocketFindsAnExistingSocket(t *testing.T) {
	started := time.Now()
	if err := pollForSocket(context.Background(), "/tmp/x.sock", time.Minute, func(string) bool { return true }); err != nil {
		t.Fatalf("pollForSocket: %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("pollForSocket waited %v for a socket that exists", elapsed)
	}
}

// shortSocketPath returns a socket path that fits sun_path. The per-user
// temporary directory of macOS is often longer than that, so a long path falls
// back to a fresh directory under /tmp.
func shortSocketPath(t *testing.T, name string) string {
	t.Helper()
	if path := filepath.Join(t.TempDir(), name); len(path) <= maxSocketPathBytes {
		return path
	}
	dir, err := os.MkdirTemp("/tmp", "icmh")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, name)
}

// startFakeHelper runs a Unix socket server that answers one line per
// connection with answer and then closes.
func startFakeHelper(t *testing.T, answer []byte) string {
	t.Helper()
	socket := shortSocketPath(t, "helper.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			buffer := make([]byte, 4096)
			_, _ = conn.Read(buffer)
			if answer != nil {
				_, _ = conn.Write(answer)
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return socket
}

// acceptingVerifier accepts every peer.
type acceptingVerifier struct{}

func (acceptingVerifier) VerifyPeer(context.Context, *net.UnixConn, string) error { return nil }

// rejectingVerifier refuses every peer and counts the checks.
type rejectingVerifier struct{ checks int }

func (v *rejectingVerifier) VerifyPeer(context.Context, *net.UnixConn, string) error {
	v.checks++
	return AsError(Unavailable(ReasonHelperIdentityMismatch, "refused"))
}

func TestConnectorRoundTrip(t *testing.T) {
	socket := startFakeHelper(t, []byte(`{"v":2,"ok":true,"result":{}}`+"\n"))
	connector := Connector{Verifier: acceptingVerifier{}}
	line, err := connector.RoundTrip(context.Background(), socket, []byte(`{"v":2}`+"\n"))
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	if string(line) != `{"v":2,"ok":true,"result":{}}` {
		t.Fatalf("line = %q", line)
	}
}

func TestConnectorRefusesAnUnverifiedPeerBeforeTheToken(t *testing.T) {
	socket := startFakeHelper(t, []byte("should never be read\n"))
	verifier := &rejectingVerifier{}
	connector := Connector{Verifier: verifier}
	_, err := connector.RoundTrip(context.Background(), socket, []byte(`{"v":2,"token":"secret"}`+"\n"))
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonHelperIdentityMismatch {
		t.Fatalf("RoundTrip = %v, want reason %s", err, ReasonHelperIdentityMismatch)
	}
	if verifier.checks != 1 {
		t.Fatalf("peer checks = %d", verifier.checks)
	}
}

func TestConnectorUnreachableHelperIsRetryable(t *testing.T) {
	connector := Connector{Verifier: acceptingVerifier{}, ConnectTimeout: 200 * time.Millisecond}
	_, err := connector.RoundTrip(context.Background(), filepath.Join(t.TempDir(), "missing.sock"), []byte("{}\n"))
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonHelperUnreachable || !typed.Retryable {
		t.Fatalf("RoundTrip = %v, want unavailable/%s", err, ReasonHelperUnreachable)
	}
}

func TestConnectorBoundsTheResponse(t *testing.T) {
	big := make([]byte, MaxResponseBytes+64)
	for index := range big {
		big[index] = 'a'
	}
	socket := startFakeHelper(t, big)
	connector := Connector{Verifier: acceptingVerifier{}}
	_, err := connector.RoundTrip(context.Background(), socket, []byte("{}\n"))
	if err != ErrResponseTooLarge {
		t.Fatalf("RoundTrip = %v, want ErrResponseTooLarge", err)
	}
}

func TestConnectorReportsAFailureAfterDispatch(t *testing.T) {
	// The helper closes without a reply.
	socket := startFakeHelper(t, nil)
	connector := Connector{Verifier: acceptingVerifier{}}
	_, err := connector.RoundTrip(context.Background(), socket, []byte("{}\n"))
	var after *AfterDispatchError
	if !errors.As(err, &after) {
		t.Fatalf("RoundTrip = %v, want an AfterDispatchError", err)
	}
}

func TestConnectorHonorsTheContextDeadline(t *testing.T) {
	// A helper that accepts and never answers.
	socket := shortSocketPath(t, "silent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		time.Sleep(5 * time.Second)
		_ = conn.Close()
	}()
	connector := Connector{Verifier: acceptingVerifier{}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err = connector.RoundTrip(ctx, socket, []byte("{}\n"))
	var after *AfterDispatchError
	if !errors.As(err, &after) {
		t.Fatalf("RoundTrip = %v, want an AfterDispatchError", err)
	}
}

// As reports whether err is, or wraps, a value of type T.
func As[T any](err error, target *T) bool {
	for err != nil {
		if typed, ok := err.(T); ok {
			*target = typed
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}
