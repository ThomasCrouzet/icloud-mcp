package reminders_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
)

func statusReply(reminderstest.Request) reminderstest.Reply {
	return reminderstest.Reply{Result: map[string]any{
		"helper_version": "1.0.0", "macos_version": "15.1", "authorization": "full_access",
	}}
}

// requireCode returns a copy of the typed error. The copy is not an error
// value, so callers may ignore it.
func requireCode(t *testing.T, err error, code reminders.Code, reason string) reminders.Error {
	t.Helper()
	typed := reminders.AsError(err)
	if typed == nil {
		t.Fatalf("error = %v, want typed %s", err, code)
	}
	if typed.Code != code || (reason != "" && typed.Reason != reason) {
		t.Fatalf("error = %s/%s, want %s/%s", typed.Code, typed.Reason, code, reason)
	}
	return *typed
}

func TestClientStatusRoundTrip(t *testing.T) {
	helper := reminderstest.NewHelper(t, statusReply)
	client, launcher, verifier := reminderstest.NewClient(helper, 0)
	status, err := client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.Authorization != reminders.AuthorizationFullAccess || status.HelperVersion != "1.0.0" {
		t.Fatalf("status = %+v", status)
	}
	if _, err := client.Status(context.Background()); err != nil {
		t.Fatalf("second Status: %v", err)
	}
	if launcher.Launches() != 1 || verifier.Checks() != 2 || helper.Requests() != 2 {
		t.Fatalf("launches=%d checks=%d requests=%d", launcher.Launches(), verifier.Checks(), helper.Requests())
	}
	received := helper.Received()[0]
	if received.V != reminders.ProtocolVersion || received.Domain != "reminders" {
		t.Fatalf("request envelope = %+v", received)
	}
	if received.Op != "status" || received.Token != helper.Token || string(received.Args) != "{}" {
		t.Fatalf("request = %+v", received)
	}
}

func TestClientCancelledContextMakesNoHelperRequest(t *testing.T) {
	helper := reminderstest.NewHelper(t, statusReply)
	client, launcher, _ := reminderstest.NewClient(helper, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.Status(ctx)
	requireCode(t, err, reminders.CodeTimeout, "")
	if launcher.Launches() != 0 || helper.Connections() != 0 {
		t.Fatalf("launches=%d connections=%d, want 0", launcher.Launches(), helper.Connections())
	}
}

func TestClientIdentityMismatchNeverSendsToken(t *testing.T) {
	helper := reminderstest.NewHelper(t, statusReply)
	client, _, verifier := reminderstest.NewClient(helper, 0)
	verifier.Reject.Store(true)
	_, err := client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"})
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonHelperIdentityMismatch)
	waitFor(t, func() bool { return helper.Connections() == 1 })
	helper.Close()
	if helper.Connections() != 1 || helper.Requests() != 0 {
		t.Fatalf("connections=%d requests=%d, want 1 and 0", helper.Connections(), helper.Requests())
	}
}

func TestClientBadTokenRelaunchesOnceThenUnavailable(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{"code": "authorization", "reason": "bad_token", "message": "no"}}
	})
	client, launcher, _ := reminderstest.NewClient(helper, 0)
	_, err := client.Status(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonBadToken)
	if launcher.Launches() != 2 || helper.Requests() != 2 {
		t.Fatalf("launches=%d requests=%d, want 2 and 2", launcher.Launches(), helper.Requests())
	}
}

func TestClientUnreachableHelperRelaunches(t *testing.T) {
	helper := reminderstest.NewHelper(t, statusReply)
	launcher := &reminderstest.Launcher{Helper: helper}
	verifier := &reminderstest.Verifier{}
	client := reminders.NewClient(reminders.Options{Launcher: launcher, Verifier: verifier})
	if _, err := client.Status(context.Background()); err != nil {
		t.Fatalf("Status: %v", err)
	}
	helper.Close()
	_, err := client.Status(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonHelperUnreachable)
	if launcher.Launches() != 2 {
		t.Fatalf("launches = %d, want 2", launcher.Launches())
	}
}

func TestClientLaunchErrorPassesReason(t *testing.T) {
	launcher := &reminderstest.Launcher{Err: &reminders.Error{Code: reminders.CodeUnavailable, Reason: reminders.ReasonHelperNotFound, Message: "missing"}}
	client := reminders.NewClient(reminders.Options{Launcher: launcher, Verifier: &reminderstest.Verifier{}})
	_, err := client.ListLists(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonHelperNotFound)

	launcher.Err = errors.New("plain failure /private/socket/path")
	_, err = client.ListLists(context.Background())
	typed := requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonLaunchFailed)
	if strings.Contains(typed.Message, "/private") {
		t.Fatalf("message leaks a path: %q", typed.Message)
	}
}

func TestClientConflictPassthrough(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{
			"code": "conflict", "reason": "stale", "message": "changed",
			"current_last_modified": "2026-12-04T21:00:00.000Z",
		}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	_, err := client.Update(context.Background(), reminders.UpdateArgs{
		ID: "R1", IfLastModified: "2026-12-04T20:54:06.389Z", Title: reminders.Value("new"),
	})
	typed := requireCode(t, err, reminders.CodeConflict, "stale")
	if typed.CurrentLastModified != "2026-12-04T21:00:00.000Z" {
		t.Fatalf("current_last_modified = %q", typed.CurrentLastModified)
	}
	args := helper.Received()[0].Args
	if string(args) != `{"id":"R1","if_last_modified":"2026-12-04T20:54:06.389Z","title":"new"}` {
		t.Fatalf("update args = %s", args)
	}
}

func TestClientOversizedResponse(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Behavior: reminderstest.Oversized}
	})
	// The client timeout is 30 s, so a reader that waits for it fails the
	// 10 s bound with a wide margin under a loaded race run.
	client, _, _ := reminderstest.NewClient(helper, 30*time.Second)
	start := time.Now()
	_, err := client.Search(context.Background(), reminders.SearchArgs{})
	requireCode(t, err, reminders.CodePayloadTooLarge, reminders.ReasonResponseTooLarge)
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("oversized response took %s", elapsed)
	}
	_, err = client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"})
	requireCode(t, err, reminders.CodeOutcomeUnknown, "")
}

func TestClientHelperThatNeverAnswersTimesOut(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Behavior: reminderstest.Hang}
	})
	client, _, _ := reminderstest.NewClient(helper, 300*time.Millisecond)
	start := time.Now()
	_, err := client.Get(context.Background(), "R1")
	requireCode(t, err, reminders.CodeTimeout, "")
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("hang took %s, want the 300 ms bound", elapsed)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	slow, _, _ := reminderstest.NewClient(helper, time.Minute)
	start = time.Now()
	_, err = slow.Get(ctx, "R1")
	requireCode(t, err, reminders.CodeTimeout, "")
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("context bound ignored: %s", elapsed)
	}

	_, err = client.Delete(context.Background(), reminders.DeleteArgs{ID: "R1", IfLastModified: "2026-12-04T20:54:06.389Z"})
	requireCode(t, err, reminders.CodeOutcomeUnknown, "")
}

func TestClientHelperClosesEarly(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Behavior: reminderstest.CloseEarly}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	_, err := client.ListLists(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonHelperClosed)
	_, err = client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"})
	requireCode(t, err, reminders.CodeOutcomeUnknown, "")
}

func TestClientRejectsMalformedResponses(t *testing.T) {
	cases := map[string][]byte{
		"not json":       []byte("nope\n"),
		"old helper":     []byte(`{"v":2,"ok":true,"result":{}}` + "\n"),
		"newer helper":   []byte(`{"v":4,"ok":true,"result":{}}` + "\n"),
		"unknown field":  []byte(`{"v":3,"ok":true,"result":{"lists":[],"truncated":false},"extra":1}` + "\n"),
		"result unknown": []byte(`{"v":3,"ok":true,"result":{"lists":[],"truncated":false,"x":1}}` + "\n"),
		"missing ok":     []byte(`{"v":3,"result":{}}` + "\n"),
		"no error":       []byte(`{"v":3,"ok":false}` + "\n"),
		"bad utf8":       []byte("{\"v\":3,\"ok\":true,\"result\":{\"lists\":[{\"id\":\"\xff\"}]}}\n"),
		"trailing":       []byte(`{"v":3,"ok":true,"result":{"lists":[],"truncated":false}} {}` + "\n"),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
				return reminderstest.Reply{Raw: raw}
			})
			client, _, _ := reminderstest.NewClient(helper, 0)
			_, err := client.ListLists(context.Background())
			requireCode(t, err, reminders.CodeProtocolError, "")
		})
	}
}

func TestClientBoundsResultCounts(t *testing.T) {
	lists := make([]map[string]any, reminders.MaxLists+1)
	for i := range lists {
		lists[i] = map[string]any{"id": "L", "title": "t", "source_title": "s", "source_type": "local", "allows_modify": true, "is_default": false}
	}
	helper := reminderstest.NewHelper(t, func(request reminderstest.Request) reminderstest.Reply {
		if request.Op == "search" {
			return reminderstest.Reply{Result: map[string]any{"reminders": []any{
				reminderstest.SampleReminder("R1", "L1"), reminderstest.SampleReminder("R2", "L1"),
			}, "truncated": false}}
		}
		return reminderstest.Reply{Result: map[string]any{"lists": lists, "truncated": true}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	_, err := client.ListLists(context.Background())
	requireCode(t, err, reminders.CodeProtocolError, "")
	_, err = client.Search(context.Background(), reminders.SearchArgs{Limit: 1})
	requireCode(t, err, reminders.CodeProtocolError, "")
	result, err := client.Search(context.Background(), reminders.SearchArgs{Limit: 2})
	if err != nil || len(result.Reminders) != 2 || result.Reminders[0].LastModified == nil {
		t.Fatalf("search = %+v, %v", result, err)
	}
}

func TestClientHelperErrorsAreBoundedAndClassified(t *testing.T) {
	long := strings.Repeat("é", 2000) + "\x00"
	helper := reminderstest.NewHelper(t, func(request reminderstest.Request) reminderstest.Reply {
		if request.Op == "get" {
			return reminderstest.Reply{Error: map[string]any{"code": "mystery", "reason": "Not Valid!", "message": long}}
		}
		return reminderstest.Reply{Error: map[string]any{"code": "authorization", "reason": "tcc_denied", "message": "denied"}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	_, err := client.Get(context.Background(), "R1")
	typed := requireCode(t, err, reminders.CodeInternal, "")
	if len(typed.Message) > 512 || strings.ContainsRune(typed.Message, 0) {
		t.Fatalf("message not bounded: %d bytes", len(typed.Message))
	}
	_, err = client.ListLists(context.Background())
	requireCode(t, err, reminders.CodeAuthorization, reminders.ReasonTCCDenied)
}

// TestClientRefusesOversizedRequest checks the shared request frame: a line
// above it fails before any byte reaches the helper.
func TestClientRefusesOversizedRequest(t *testing.T) {
	helper := reminderstest.NewHelper(t, statusReply)
	client, _, _ := reminderstest.NewClient(helper, 0)
	notes := strings.Repeat("\n", helperclient.MaxRequestBytes)
	_, err := client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x", Notes: &notes})
	requireCode(t, err, reminders.CodePayloadTooLarge, "request_too_large")
	if helper.Requests() != 0 {
		t.Fatalf("oversized request reached the helper")
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached within 2 s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestUpdateArgsEncodingClearsWithNull(t *testing.T) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(reminders.UpdateArgs{
		ID: "R1", IfLastModified: "2026-12-04T20:54:06.389Z",
		Notes: reminders.Clear[string](), Priority: reminders.Value(3), Completed: reminders.Value(true),
		Due: reminders.Value("2026-12-05"), URL: reminders.Value("https://example.invalid/a?b=<c>"),
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded := bytes.TrimSpace(buffer.Bytes())
	want := `{"id":"R1","if_last_modified":"2026-12-04T20:54:06.389Z","notes":null,"url":"https://example.invalid/a?b=<c>","priority":3,"due":"2026-12-05","completed":true}`
	if string(encoded) != want {
		t.Fatalf("encoded = %s\nwant      %s", encoded, want)
	}
	if (reminders.UpdateArgs{ID: "R1"}).HasChanges() {
		t.Fatal("empty update reports changes")
	}
}

func TestClientWithoutPlatformIsUnavailable(t *testing.T) {
	client := reminders.NewClient(reminders.Options{})
	_, err := client.Status(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonNotDarwin)
}

// TestClientWithoutVerifierIsUnavailable keeps the refusal of a miswired
// client. The production transport checks the helper identity before it sends
// the token, so a client with a launcher and no verifier has no usable
// transport: it must refuse the call with not_darwin, and never start a helper
// nor reach the socket.
func TestClientWithoutVerifierIsUnavailable(t *testing.T) {
	helper := reminderstest.NewHelper(t, statusReply)
	launcher := &reminderstest.Launcher{Helper: helper}
	client := reminders.NewClient(reminders.Options{Launcher: launcher})
	_, err := client.Status(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonNotDarwin)
	if launcher.Launches() != 0 || helper.Requests() != 0 {
		t.Fatalf("launches=%d requests=%d, want 0 and 0", launcher.Launches(), helper.Requests())
	}
}

func TestClientHelperTimeoutOnWriteIsOutcomeUnknown(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{"code": "timeout", "reason": "work_timeout", "message": "late"}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	stamp := "2026-12-04T20:54:06.389Z"
	writes := map[string]func() error{
		"create": func() error {
			_, err := client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"})
			return err
		},
		"update": func() error {
			_, err := client.Update(context.Background(), reminders.UpdateArgs{ID: "R1", IfLastModified: stamp, Title: reminders.Value("y")})
			return err
		},
		"delete": func() error {
			_, err := client.Delete(context.Background(), reminders.DeleteArgs{ID: "R1", IfLastModified: stamp})
			return err
		},
	}
	for op, write := range writes {
		typed := requireCode(t, write(), reminders.CodeOutcomeUnknown, "")
		if typed.Retryable {
			t.Fatalf("%s: outcome_unknown is retryable", op)
		}
	}
	_, err := client.Get(context.Background(), "R1")
	typed := requireCode(t, err, reminders.CodeTimeout, "work_timeout")
	if !typed.Retryable {
		t.Fatal("read timeout is not retryable")
	}
	if got := helper.Requests(); got != 4 {
		t.Fatalf("requests = %d, want 4 (no write replay)", got)
	}
}

// TestClientHelperBusyOnWriteIsRetryable checks that unavailable/busy, the
// reply while a timed-out write still runs, reaches the caller unchanged:
// the helper did not run the request, so a later retry is safe. The client
// itself never resends it.
func TestClientHelperBusyOnWriteIsRetryable(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{"code": "unavailable", "reason": "busy", "message": "an earlier change still runs"}}
	})
	client, launcher, _ := reminderstest.NewClient(helper, 0)
	_, err := client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"})
	typed := requireCode(t, err, reminders.CodeUnavailable, "busy")
	if !typed.Retryable || helper.Requests() != 1 || launcher.Launches() != 1 {
		t.Fatalf("retryable=%v requests=%d launches=%d", typed.Retryable, helper.Requests(), launcher.Launches())
	}
}
