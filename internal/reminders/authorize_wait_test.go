package reminders_test

import (
	"context"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
)

// TestAuthorizeWaitsForASlowAnswer proves that a person who answers the macOS
// dialog after forty seconds still gets the grant. The helper waits up to 90 s
// for the answer, and the client waits 100 s for the helper reply.
func TestAuthorizeWaitsForASlowAnswer(t *testing.T) {
	if testing.Short() {
		t.Skip("waits forty seconds")
	}
	helper := reminderstest.NewHelper(t, func(request reminderstest.Request) reminderstest.Reply {
		if request.Op == "request_access" {
			time.Sleep(40 * time.Second)
		}
		return reminderstest.Reply{Result: map[string]any{
			"helper_version": "1.0.0",
			"macos_version":  "27.2.1",
			"authorization":  reminders.AuthorizationFullAccess,
		}}
	})
	launcher := &reminderstest.Launcher{Helper: helper}
	client := reminders.NewClient(reminders.Options{
		Launcher:        launcher,
		Verifier:        &reminderstest.Verifier{},
		RequestAccess:   true,
		ExchangeTimeout: reminders.RequestAccessTimeout,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	started := time.Now()
	status, err := client.RequestAccess(ctx)
	if err != nil {
		t.Fatalf("RequestAccess: %v", err)
	}
	if status.Authorization != reminders.AuthorizationFullAccess {
		t.Fatalf("authorization = %q", status.Authorization)
	}
	if elapsed := time.Since(started); elapsed < 40*time.Second {
		t.Fatalf("RequestAccess returned after %v, before the answer", elapsed)
	}
	if !launcher.RequestAccess.Load() {
		t.Fatal("the launch did not ask the helper for access")
	}
}

// TestAuthorizeBudgetCoversTheHelperPrompt keeps the two waits consistent: the
// helper waits 90 s for the prompt, and the client waits longer than that.
func TestAuthorizeBudgetCoversTheHelperPrompt(t *testing.T) {
	if reminders.RequestAccessTimeout <= 90*time.Second {
		t.Fatalf("RequestAccessTimeout = %v, want more than the 90 s helper prompt wait", reminders.RequestAccessTimeout)
	}
}
