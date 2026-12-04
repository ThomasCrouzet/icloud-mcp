package mcptools

import (
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
)

func TestRemindersResultShowsAbsentNotesAndURLAsNull(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	fixture.helper.SetHandler(func(reminderstest.Request) reminderstest.Reply {
		reminder := reminderstest.SampleReminder("R1", "L1")
		reminder["notes"], reminder["url"] = "", nil
		reminder["due"], reminder["start"] = "2026-12-11", "2026-12-09"
		return reminderstest.Reply{Result: map[string]any{"reminder": reminder}}
	})
	result := fixture.call(t, "get_reminder", map[string]any{"id": "R1"})
	for _, want := range []string{`"notes": null`, `"url": null`, `"due": "2026-12-11"`, `"start": "2026-12-09"`} {
		if result.isError || !strings.Contains(result.text, want) {
			t.Fatalf("get_reminder = %+v, want %s", result, want)
		}
	}
}

func TestRemindersDueOnlyUpdateSendsNoStart(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	result := fixture.call(t, "update_reminder", map[string]any{
		"id": "R1", "if_last_modified": reminderStamp, "due": "2026-12-11",
	})
	if result.isError {
		t.Fatalf("update failed: %+v", result)
	}
	args := string(fixture.helper.Received()[0].Args)
	if args != `{"id":"R1","if_last_modified":"`+reminderStamp+`","due":"2026-12-11"}` {
		t.Fatalf("update args = %s", args)
	}
}

func TestRemindersMergeConflictTellsTheCallerToReread(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	fixture.helper.SetHandler(func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{
			"code": "conflict", "reason": "stale",
			"message":               "another write changed the reminder during this update; the reminder stays as EventKit stored it",
			"current_last_modified": "2026-12-04T22:27:58.102Z",
		}}
	})
	result := fixture.call(t, "update_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp, "title": "x"})
	payload := result.payload
	if payload.Code != "conflict" || payload.Retryable || payload.Details["reason"] != "stale" ||
		payload.Details["current_last_modified"] != "2026-12-04T22:27:58.102Z" ||
		!strings.Contains(payload.Message, "stays as EventKit stored it") ||
		!strings.Contains(payload.Reconciliation, "get_reminder") {
		t.Fatalf("merge conflict payload = %+v", payload)
	}
}
