package drive

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// afterDispatchConnector fails the way the socket does once the request bytes
// have left: it wraps the cause in machelper.AfterDispatchError.
type afterDispatchConnector struct {
	run   func(ctx context.Context) error
	calls int
}

func (c *afterDispatchConnector) RoundTrip(ctx context.Context, _ string, _ []byte) ([]byte, error) {
	c.calls++
	return nil, &machelper.AfterDispatchError{Err: c.run(ctx)}
}

func restoreArgsForTest() RestoreArgs {
	return RestoreArgs{Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z"}
}

func requireOutcomeUnknown(t *testing.T, name string, err error, calls int) {
	t.Helper()
	typed := helperclient.AsError(err)
	if typed == nil || typed.Code != helperclient.CodeOutcomeUnknown {
		t.Fatalf("%s: err = %v, want outcome_unknown, never a plain error that invites a retry", name, err)
	}
	if typed.Retryable {
		t.Fatalf("%s: an unknown outcome is marked retryable", name)
	}
	if calls != 1 {
		t.Fatalf("%s: %d requests, want 1: a write is never repeated", name, calls)
	}
}

// A cancel after the request left is an unknown outcome: the helper can have
// replaced the file.
func TestRestoreCancelledAfterTheDispatchIsAnUnknownOutcome(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	connector := &afterDispatchConnector{run: func(ctx context.Context) error {
		cancel()
		return ctx.Err()
	}}
	client := NewClient(helperclient.Options{Launcher: &fakeLauncher{}, Connector: connector})
	_, err := client.RestoreVersion(ctx, restoreArgsForTest())
	requireOutcomeUnknown(t, "cancel", err, connector.calls)
}

// The exchange deadline ends the wait after the dispatch: also unknown.
func TestRestoreThatHitsTheExchangeDeadlineIsAnUnknownOutcome(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	connector := &afterDispatchConnector{run: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	client := NewClient(helperclient.Options{Launcher: &fakeLauncher{}, Connector: connector})
	_, err := client.RestoreVersion(ctx, restoreArgsForTest())
	requireOutcomeUnknown(t, "deadline", err, connector.calls)
}

// A closed connection or a read failure after the dispatch is unknown too.
func TestRestoreThatLosesTheConnectionAfterTheDispatchIsAnUnknownOutcome(t *testing.T) {
	connector := &afterDispatchConnector{run: func(context.Context) error { return errors.New("connection reset") }}
	client := NewClient(helperclient.Options{Launcher: &fakeLauncher{}, Connector: connector})
	_, err := client.RestoreVersion(context.Background(), restoreArgsForTest())
	requireOutcomeUnknown(t, "reset", err, connector.calls)
}

// Every helper timeout reason after the replace is unknown, including the
// reason of a post-replace failure that the helper cannot finish.
func TestRestoreHelperTimeoutReasonsAreUnknownOutcomes(t *testing.T) {
	for _, reason := range []string{"change_unconfirmed", "work_timeout", "anything_else"} {
		helper := newFakeHelper()
		helper.failures[OpRestoreVersion] = map[string]any{"code": "timeout", "reason": reason, "message": "m"}
		_, err := newClient(helper).RestoreVersion(context.Background(), restoreArgsForTest())
		requireOutcomeUnknown(t, reason, err, helper.count())
	}
}

// F7. The helper refuses a conflict version with its own validation reason.
// The client passes it through unchanged and sends one request.
func TestRestoreOfAConflictVersionKeepsItsOwnReason(t *testing.T) {
	if ReasonVersionIsConflict != "version_is_conflict" || ReasonVersionIsCurrent != "version_is_current" {
		t.Fatalf("reasons = %q, %q", ReasonVersionIsConflict, ReasonVersionIsCurrent)
	}
	for _, reason := range []string{ReasonVersionIsConflict, ReasonVersionIsCurrent, ReasonVersionTypeDiffers} {
		helper := newFakeHelper()
		helper.failures[OpRestoreVersion] = map[string]any{"code": "validation", "reason": reason, "message": "refused"}
		_, err := newClient(helper).RestoreVersion(context.Background(), restoreArgsForTest())
		typed := helperclient.AsError(err)
		if typed == nil || typed.Code != helperclient.CodeValidation || typed.Reason != reason {
			t.Fatalf("%s: err = %+v, want validation/%s", reason, typed, reason)
		}
	}
}
