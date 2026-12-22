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

	_, serverLimit, serverMessage := LaunchOptions{}.Bounds()
	if serverLimit != socketPollLimit || !strings.Contains(serverMessage, "5 s") {
		t.Fatalf("server mode plan = %v %q", serverLimit, serverMessage)
	}
	if err := pollForSocket(context.Background(), "/tmp/x.sock", serverLimit, probe); err != errSocketMissing {
		t.Fatalf("server mode poll = %v, want errSocketMissing", err)
	}

	_, authorizeLimit, authorizeMessage := LaunchOptions{RequestAccess: true}.Bounds()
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

// TestPollForSocketFindsAnExistingSocket orders the probe before any wait
// without a wall clock: the context is already done, so a poll that waits for
// a tick or the limit before the first probe returns the context error.
func TestPollForSocketFindsAnExistingSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	probes := 0
	if err := pollForSocket(ctx, "/tmp/x.sock", time.Minute, func(string) bool { probes++; return true }); err != nil {
		t.Fatalf("pollForSocket waited before it probed a socket that exists: %v", err)
	}
	if probes != 1 {
		t.Fatalf("probes = %d, want 1", probes)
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

// recordingLauncher records the launch options of every launch and returns an
// endpoint or an error.
type recordingLauncher struct {
	options  []LaunchOptions
	endpoint Endpoint
	err      error
	released []Endpoint
}

func (l *recordingLauncher) Launch(_ context.Context, options LaunchOptions) (Endpoint, error) {
	l.options = append(l.options, options)
	return l.endpoint, l.err
}

func (l *recordingLauncher) Release(endpoint Endpoint) { l.released = append(l.released, endpoint) }

// TestLaunchBoundsPerLaunch proves the effective bounds of one launch. A tool
// call keeps 10 s for the LaunchServices open step and 5 s for the socket wait,
// where the doctor and the helper status command give both steps their own
// 30 s budget. An authorize launch polls for the whole command budget.
func TestLaunchBoundsPerLaunch(t *testing.T) {
	const commandBudget = 30 * time.Second
	cases := []struct {
		name        string
		options     LaunchOptions
		wantOpen    time.Duration
		wantPoll    time.Duration
		wantMessage string
	}{
		{
			name:        "tool call",
			options:     LaunchOptions{Domains: []string{DomainReminders}},
			wantOpen:    10 * time.Second,
			wantPoll:    5 * time.Second,
			wantMessage: "macOS helper socket did not appear within 5 s",
		},
		{
			name:        "doctor and helper status",
			options:     LaunchOptions{Domains: []string{DomainReminders}, OpenTimeout: commandBudget},
			wantOpen:    commandBudget,
			wantPoll:    commandBudget,
			wantMessage: "macOS helper socket did not appear within 30 s",
		},
		{
			name:        "authorize",
			options:     LaunchOptions{Domains: []string{DomainReminders}, RequestAccess: true},
			wantOpen:    10 * time.Second,
			wantPoll:    0,
			wantMessage: "confirmation",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open, poll, message := tc.options.Bounds()
			if open != tc.wantOpen {
				t.Fatalf("open bound = %s, want %s", open, tc.wantOpen)
			}
			if poll != tc.wantPoll {
				t.Fatalf("socket poll bound = %s, want %s", poll, tc.wantPoll)
			}
			if !strings.Contains(message, tc.wantMessage) {
				t.Fatalf("socket failure message = %q, want it to name %q", message, tc.wantMessage)
			}
			// A released helper that does not know a domain exits without
			// a socket, and only this text can name that cause.
			if !strings.Contains(message, "older release") || !strings.Contains(message, "same release as the binary") {
				t.Fatalf("socket failure message = %q, want it to name an older helper", message)
			}
		})
	}
}

// TestWithOpenTimeoutCarriesTheCommandBudget proves that the doctor and the
// helper status command reach the launcher with their own budget on every
// launch, and that a client still releases the endpoint files through the
// wrapped launcher.
func TestWithOpenTimeoutCarriesTheCommandBudget(t *testing.T) {
	const commandBudget = 30 * time.Second
	inner := &recordingLauncher{endpoint: Endpoint{Socket: "/tmp/helper.sock", Token: strings.Repeat("ab", 32)}}
	launcher := WithOpenTimeout(inner, commandBudget)
	endpoint, err := launcher.Launch(context.Background(), LaunchOptions{Domains: []string{DomainReminders}})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if _, err := launcher.Launch(context.Background(), LaunchOptions{Domains: []string{DomainReminders}, RequestAccess: true}); err != nil {
		t.Fatalf("Launch with access request: %v", err)
	}
	if len(inner.options) != 2 {
		t.Fatalf("launches = %d, want 2", len(inner.options))
	}
	for index, options := range inner.options {
		if options.OpenTimeout != commandBudget {
			t.Fatalf("launch %d open bound = %s, want %s", index, options.OpenTimeout, commandBudget)
		}
	}
	open, poll, _ := inner.options[0].Bounds()
	if open != commandBudget || poll != commandBudget {
		t.Fatalf("status bounds = %s and %s, want %s for both steps", open, poll, commandBudget)
	}
	if !inner.options[1].RequestAccess {
		t.Fatal("the wrapped launcher lost the access request")
	}
	if open, poll, _ := inner.options[1].Bounds(); open != commandBudget || poll != 0 {
		t.Fatalf("authorize bounds = %s and %s, want %s for open and the command budget", open, poll, commandBudget)
	}
	releaser, ok := launcher.(interface{ Release(Endpoint) })
	if !ok {
		t.Fatal("the bounded launcher does not release an endpoint")
	}
	releaser.Release(endpoint)
	if len(inner.released) != 1 || inner.released[0] != endpoint {
		t.Fatalf("released = %+v, want the endpoint it started", inner.released)
	}
}

// TestToolLaunchBoundsAreTenAndFiveSeconds pins the bounds of a tool call: only
// the doctor and the helper status command raise them.
func TestToolLaunchBoundsAreTenAndFiveSeconds(t *testing.T) {
	if openTimeout != 10*time.Second {
		t.Fatalf("open timeout = %s, want 10 s", openTimeout)
	}
	if socketPollLimit != 5*time.Second {
		t.Fatalf("socket poll limit = %s, want 5 s", socketPollLimit)
	}
	open, poll, _ := LaunchOptions{}.Bounds()
	if open != 10*time.Second || poll != 5*time.Second {
		t.Fatalf("tool call bounds = %s and %s, want 10 s and 5 s", open, poll)
	}
}
