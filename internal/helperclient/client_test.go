package helperclient

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// fakeTripper answers a canned line and records the requests it saw.
type fakeTripper struct {
	mu       sync.Mutex
	requests []map[string]any
	lines    [][]byte
	reply    func(request map[string]any) ([]byte, error)
}

func (f *fakeTripper) RoundTrip(_ context.Context, _ string, line []byte) ([]byte, error) {
	var request map[string]any
	if err := json.Unmarshal(line, &request); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.requests = append(f.requests, request)
	f.lines = append(f.lines, append([]byte(nil), line...))
	f.mu.Unlock()
	return f.reply(request)
}

func (f *fakeTripper) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeTripper) last() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1]
}

// fakeLauncher returns one endpoint and counts the launches.
type fakeLauncher struct {
	mu       sync.Mutex
	launches int
	options  []LaunchOptions
	fail     error
}

func (l *fakeLauncher) Launch(_ context.Context, options LaunchOptions) (Endpoint, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.launches++
	l.options = append(l.options, options)
	if l.fail != nil {
		return Endpoint{}, l.fail
	}
	return Endpoint{Socket: "/tmp/fake.sock", Token: strings.Repeat("ab", 32)}, nil
}

func successLine(t *testing.T, result any) []byte {
	t.Helper()
	payload, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	line, err := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": true, "result": json.RawMessage(payload)})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return append(line, '\n')
}

func failureLine(code, reason string) []byte {
	line, _ := json.Marshal(map[string]any{
		"v": ProtocolVersion, "ok": false,
		"error": map[string]any{"code": code, "reason": reason, "message": "refused"},
	})
	return append(line, '\n')
}

func newTestClient(t *testing.T, tripper RoundTripper) (*Client, *fakeLauncher) {
	t.Helper()
	launcher := &fakeLauncher{}
	client := NewClient(Options{Domain: "drive", Launcher: launcher, Connector: tripper, ExchangeTimeout: 2 * time.Second})
	return client, launcher
}

type sample struct {
	Path string `json:"path"`
}

func TestCallSendsTheDomainAndDecodesTheResult(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return successLine(t, sample{Path: "/a.txt"}), nil
	}}
	client, launcher := newTestClient(t, tripper)
	var out sample
	if err := client.Call(context.Background(), "get", map[string]string{"path": "/a.txt"}, false, &out); err != nil {
		t.Fatalf("call: %v", err)
	}
	if out.Path != "/a.txt" {
		t.Fatalf("path = %q, want /a.txt", out.Path)
	}
	request := tripper.last()
	if request["domain"] != "drive" {
		t.Fatalf("domain = %v, want drive", request["domain"])
	}
	if request["v"] != float64(ProtocolVersion) {
		t.Fatalf("version = %v, want %d", request["v"], ProtocolVersion)
	}
	if launcher.launches != 1 {
		t.Fatalf("launches = %d, want 1", launcher.launches)
	}
	if len(launcher.options[0].Domains) != 1 || launcher.options[0].Domains[0] != "drive" {
		t.Fatalf("launch domains = %v, want [drive]", launcher.options[0].Domains)
	}
}

// releasingLauncher hands out a new socket per launch and records the
// endpoints that the client released.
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

// TestClientReleasesOnlyItsOwnEndpoints checks that a relaunch and Close hand
// the replaced endpoint, and only that one, back to the launcher.
func TestClientReleasesOnlyItsOwnEndpoints(t *testing.T) {
	launcher := &releasingLauncher{}
	client := NewClient(Options{Domain: "reminders", Launcher: launcher, Connector: &fakeTripper{}})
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

func TestCallWithoutLauncherIsNotDarwin(t *testing.T) {
	client := NewClient(Options{Domain: "drive", Connector: &fakeTripper{}})
	err := client.Call(context.Background(), "status", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonNotDarwin {
		t.Fatalf("error = %v, want not_darwin", err)
	}
}

func TestCallRejectsAProtocolMismatch(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return []byte(`{"v":99,"ok":true,"result":{"path":"/a"}}`), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "get", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonHelperVersionMismatch {
		t.Fatalf("error = %v, want helper_version_mismatch", err)
	}
}

// TestProtocolMismatchNamesTheVersionThisClientSpeaks keeps the mismatch
// message true. An old helper must name the pair that disagrees, so a caller
// that sees it installs the right app.
func TestProtocolMismatchNamesTheVersionThisClientSpeaks(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return []byte(`{"v":2,"ok":true,"result":{}}`), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "get", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonHelperVersionMismatch {
		t.Fatalf("error = %v, want helper_version_mismatch", err)
	}
	if !strings.Contains(typed.Message, "version 3") {
		t.Fatalf("message = %q, want the version this client speaks", typed.Message)
	}
	if strings.Contains(typed.Message, "version 2") {
		t.Fatalf("message = %q, but this client speaks version 3", typed.Message)
	}
}

func TestCallRejectsAnUnknownResultField(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return []byte(`{"v":3,"ok":true,"result":{"path":"/a","extra":1}}`), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "get", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

func TestHelperErrorKeepsTheCodeAndBoundsTheMessage(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return failureLine("not_found", "missing"), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "get", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeNotFound || typed.Reason != "missing" {
		t.Fatalf("error = %v, want not_found/missing", err)
	}
	if !typed.FromHelper {
		t.Fatal("the error must be marked as a helper error")
	}
}

// TestAReasonOfAnotherHelperBuildPassesThrough covers version skew inside
// protocol version 3. A helper can add a reason that this server does not
// know, for example photokit_error from a newer helper. The client keeps a
// well-formed reason as it is, so the host still reads it.
func TestAReasonOfAnotherHelperBuildPassesThrough(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return failureLine("internal", "reason_from_a_newer_helper"), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "get", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeInternal || typed.Reason != "reason_from_a_newer_helper" {
		t.Fatalf("error = %v, want internal_error/reason_from_a_newer_helper", err)
	}
}

func TestHelperConflictCarriesTheCurrentToken(t *testing.T) {
	line, _ := json.Marshal(map[string]any{
		"v": ProtocolVersion, "ok": false,
		"error": map[string]any{
			"code": "conflict", "reason": "stale", "message": "changed",
			"current_last_modified": "2026-12-05T20:54:06.389Z",
		},
	})
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return append(line, '\n'), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "write_file", nil, true, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeConflict {
		t.Fatalf("error = %v, want conflict", err)
	}
	if typed.CurrentLastModified != "2026-12-05T20:54:06.389Z" {
		t.Fatalf("current token = %q", typed.CurrentLastModified)
	}
}

func TestRefusedConnectionRelaunchesOnceForARead(t *testing.T) {
	tripper := &fakeTripper{}
	tripper.reply = func(map[string]any) ([]byte, error) {
		if tripper.count() == 1 {
			return nil, Unavailable(ReasonHelperUnreachable, "not reachable")
		}
		return successLine(t, sample{Path: "/a"}), nil
	}
	client, launcher := newTestClient(t, tripper)
	var out sample
	if err := client.Call(context.Background(), "get", nil, false, &out); err != nil {
		t.Fatalf("call: %v", err)
	}
	if launcher.launches != 2 {
		t.Fatalf("launches = %d, want 2", launcher.launches)
	}
	if tripper.count() != 2 {
		t.Fatalf("requests = %d, want 2", tripper.count())
	}
}

func TestMutationIsNeverReplayed(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return nil, &machelper.AfterDispatchError{Err: errors.New("connection reset")}
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "write_file", nil, true, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeOutcomeUnknown {
		t.Fatalf("error = %v, want outcome_unknown", err)
	}
	if tripper.count() != 1 {
		t.Fatalf("requests = %d, want 1", tripper.count())
	}
}

// A helper that stops at its stuck-worker ceiling removes its socket. The
// timed-out write returns outcome_unknown and is sent once. The next call
// finds no helper, starts a new one, and sends its own request once.
func TestTimedOutWriteThenStoppedHelperRelaunches(t *testing.T) {
	tripper := &fakeTripper{}
	tripper.reply = func(map[string]any) ([]byte, error) {
		switch tripper.count() {
		case 1:
			return failureLine("timeout", "work_timeout"), nil
		case 2:
			return nil, Unavailable(ReasonHelperUnreachable, "not reachable")
		default:
			return successLine(t, sample{Path: "/b.txt"}), nil
		}
	}
	client, launcher := newTestClient(t, tripper)
	err := client.Call(context.Background(), "write_file", map[string]string{"path": "/a.txt"}, true, &sample{})
	if typed := AsError(err); typed == nil || typed.Code != CodeOutcomeUnknown {
		t.Fatalf("error = %v, want outcome_unknown", err)
	}
	if tripper.count() != 1 {
		t.Fatalf("requests = %d, want 1", tripper.count())
	}
	var out sample
	if err := client.Call(context.Background(), "write_file", map[string]string{"path": "/b.txt"}, true, &out); err != nil {
		t.Fatalf("call after the helper stopped: %v", err)
	}
	if launcher.launches != 2 {
		t.Fatalf("launches = %d, want 2", launcher.launches)
	}
	if tripper.count() != 3 {
		t.Fatalf("requests = %d, want 3", tripper.count())
	}
	for index, want := range []string{"/a.txt", "/b.txt", "/b.txt"} {
		args, _ := tripper.requests[index]["args"].(map[string]any)
		if args["path"] != want {
			t.Fatalf("request %d path = %v, want %s", index, args["path"], want)
		}
	}
}

func TestReadAfterDispatchIsRetryable(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return nil, &machelper.AfterDispatchError{Err: &net.DNSError{Err: "timeout", IsTimeout: true}}
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "get", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeTimeout {
		t.Fatalf("error = %v, want timeout", err)
	}
}

func TestDoneContextStartsNoHelper(t *testing.T) {
	tripper := &fakeTripper{}
	client, launcher := newTestClient(t, tripper)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := client.Call(ctx, "get", nil, false, &sample{})
	if typed := AsError(err); typed == nil || typed.Reason != ReasonDeadline {
		t.Fatalf("error = %v, want deadline", err)
	}
	if launcher.launches != 0 || tripper.count() != 0 {
		t.Fatalf("launches = %d, requests = %d, want 0", launcher.launches, tripper.count())
	}
}

func TestLaunchFailureIsClassified(t *testing.T) {
	launcher := &fakeLauncher{fail: Unavailable(ReasonHelperNotFound, "no app")}
	client := NewClient(Options{Domain: "drive", Launcher: launcher, Connector: &fakeTripper{}})
	err := client.Call(context.Background(), "status", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonHelperNotFound {
		t.Fatalf("error = %v, want helper_not_found", err)
	}
}

func TestOversizedResponseForAReadIsPayloadTooLarge(t *testing.T) {
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return nil, machelper.ErrResponseTooLarge
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "read_file", nil, false, &sample{})
	typed := AsError(err)
	if typed == nil || typed.Code != CodePayloadTooLarge {
		t.Fatalf("error = %v, want payload_too_large", err)
	}
}

func TestValidNanoTimestamp(t *testing.T) {
	for _, value := range []string{"2026-12-05T20:54:06.389100400Z", "2026-12-05T20:54:06.000000000Z"} {
		if !ValidNanoTimestamp(value) {
			t.Fatalf("%q must be valid", value)
		}
	}
	for _, value := range []string{"", "2026-12-05T20:54:06.389Z", "2026-12-05T20:54:06.38910040Z", "2026-12-05T20:54:06.3891004000Z", "2026-02-30T20:54:06.389100400Z", "2026-12-05T20:54:06.389100400+00:00"} {
		if ValidNanoTimestamp(value) {
			t.Fatalf("%q must be refused", value)
		}
	}
}

func TestHelperConflictCarriesANanosecondToken(t *testing.T) {
	line, _ := json.Marshal(map[string]any{
		"v": ProtocolVersion, "ok": false,
		"error": map[string]any{
			"code": "conflict", "reason": "stale", "message": "changed",
			"current_last_modified": "2026-12-05T20:54:06.389100400Z",
		},
	})
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
		return append(line, '\n'), nil
	}}
	client, _ := newTestClient(t, tripper)
	err := client.Call(context.Background(), "write_file", nil, true, &sample{})
	typed := AsError(err)
	if typed == nil || typed.CurrentLastModified != "2026-12-05T20:54:06.389100400Z" {
		t.Fatalf("error = %v, want the nanosecond token", err)
	}
}

func TestValidTimestamp(t *testing.T) {
	for _, value := range []string{"2026-12-05T20:54:06.389Z"} {
		if !ValidTimestamp(value) {
			t.Fatalf("%q must be valid", value)
		}
	}
	for _, value := range []string{"", "2026-12-05T20:54:06Z", "2026-12-05T20:54:06.38Z", "2026-12-05 20:54:06.389Z"} {
		if ValidTimestamp(value) {
			t.Fatalf("%q must be refused", value)
		}
	}
}

func TestBoundedTextDropsControls(t *testing.T) {
	if got := BoundedText("a\x00b\nc", 16); got != "a b c" {
		t.Fatalf("bounded = %q", got)
	}
	if got := BoundedText(strings.Repeat("x", 100), 10); len(got) != 10 {
		t.Fatalf("length = %d, want 10", len(got))
	}
}

// TestDefaultClientsKeepTheToolLaunchBounds proves that the tool path keeps the
// default helper launch bounds: only the doctor and the helper status command
// raise the LaunchServices open step and the socket wait.
func TestDefaultClientsKeepTheToolLaunchBounds(t *testing.T) {
	for name, client := range map[string]*Client{
		"default":   NewDefaultClient("reminders"),
		"authorize": NewAuthorizeClient("reminders"),
	} {
		if client.launch.OpenTimeout != 0 {
			t.Fatalf("the %s client launch bound = %s, want the default bounds", name, client.launch.OpenTimeout)
		}
	}
}

// TestAnOlderHelperTellsTheUserToUpdateIt covers a helper that knows neither
// the domain nor, for a domain with new operations, the operation. The
// envelope refuses an unknown operation before the domain, so both reasons
// carry the same next action.
func TestAnOlderHelperTellsTheUserToUpdateIt(t *testing.T) {
	for _, reason := range []string{"unknown_domain", "unknown_op"} {
		for _, mutation := range []bool{false, true} {
			tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) {
				return failureLine("validation", reason), nil
			}}
			client, _ := newTestClient(t, tripper)
			err := client.Call(context.Background(), "status", nil, mutation, nil)
			typed := AsError(err)
			if typed == nil || typed.Code != CodeValidation || typed.Reason != reason || typed.Retryable {
				t.Fatalf("%s: error = %#v", reason, err)
			}
			for _, want := range []string{"does not serve", "IcloudMcpHelper.app", "same release"} {
				if !strings.Contains(typed.Message, want) {
					t.Errorf("%s: message %q omits %q", reason, typed.Message, want)
				}
			}
		}
	}
}
