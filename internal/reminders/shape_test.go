package reminders_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
)

const shapeStamp = "2026-12-04T20:54:06.389Z"

// reminderReply answers get, create, and update with one reminder that has
// the given field values on top of the sample reminder.
func reminderReply(fields map[string]any) reminderstest.Handler {
	return func(reminderstest.Request) reminderstest.Reply {
		reminder := reminderstest.SampleReminder("R1", "L1")
		for key, value := range fields {
			reminder[key] = value
		}
		return reminderstest.Reply{Result: map[string]any{"reminder": reminder}}
	}
}

func TestClientNotesAndURLAreNullWhenAbsent(t *testing.T) {
	for _, value := range []any{nil, ""} {
		helper := reminderstest.NewHelper(t, reminderReply(map[string]any{"notes": value, "url": value}))
		client, _, _ := reminderstest.NewClient(helper, 0)
		reminder, err := client.Get(context.Background(), "R1")
		if err != nil {
			t.Fatalf("Get with notes %v: %v", value, err)
		}
		if reminder.Notes != nil || reminder.URL != nil {
			t.Fatalf("notes=%v url=%v, want nil for %#v", reminder.Notes, reminder.URL, value)
		}
		encoded, _ := json.Marshal(reminder)
		if !strings.Contains(string(encoded), `"notes":null`) || !strings.Contains(string(encoded), `"url":null`) {
			t.Fatalf("encoded reminder = %s", encoded)
		}
	}
	helper := reminderstest.NewHelper(t, reminderReply(map[string]any{"notes": "two\nbottles", "url": "https://example.invalid/x"}))
	client, _, _ := reminderstest.NewClient(helper, 0)
	reminder, err := client.Get(context.Background(), "R1")
	if err != nil || reminder.Notes == nil || *reminder.Notes != "two\nbottles" || reminder.URL == nil || *reminder.URL != "https://example.invalid/x" {
		t.Fatalf("Get = %+v, %v", reminder, err)
	}
}

func TestClientSearchNormalizesEveryReminder(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		first := reminderstest.SampleReminder("R1", "L1")
		second := reminderstest.SampleReminder("R2", "L1")
		second["notes"], second["url"] = "", ""
		return reminderstest.Reply{Result: map[string]any{"reminders": []any{first, second}, "truncated": false}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	result, err := client.Search(context.Background(), reminders.SearchArgs{})
	if err != nil || len(result.Reminders) != 2 || result.Reminders[1].Notes != nil || result.Reminders[1].URL != nil {
		t.Fatalf("Search = %+v, %v", result, err)
	}
}

func TestClientAllDayDueGivesDateOnlyDueAndStart(t *testing.T) {
	helper := reminderstest.NewHelper(t, reminderReply(map[string]any{"due": "2026-12-11", "start": "2026-12-09"}))
	client, _, _ := reminderstest.NewClient(helper, 0)
	reminder, err := client.Get(context.Background(), "R1")
	if err != nil || *reminder.Due != "2026-12-11" || *reminder.Start != "2026-12-09" {
		t.Fatalf("Get = %+v, %v", reminder, err)
	}
}

func TestClientRejectsDateShapesOutsideTheProtocol(t *testing.T) {
	cases := []struct {
		name   string
		fields map[string]any
	}{
		{"timed start with all-day due", map[string]any{"due": "2026-12-11", "start": "2026-12-08T23:00:00.000Z"}},
		{"zone on all-day due", map[string]any{"due": "2026-12-11", "due_time_zone": "Europe/Paris"}},
		{"due not a date", map[string]any{"due": "tomorrow"}},
		{"start not a date", map[string]any{"due": nil, "start": "2026-13-01"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			helper := reminderstest.NewHelper(t, reminderReply(c.fields))
			client, _, _ := reminderstest.NewClient(helper, 0)
			_, err := client.Get(context.Background(), "R1")
			requireCode(t, err, reminders.CodeProtocolError, "")
			_, err = client.Update(context.Background(), reminders.UpdateArgs{ID: "R1", IfLastModified: shapeStamp, Title: reminders.Value("x")})
			requireCode(t, err, reminders.CodeOutcomeUnknown, "")
		})
	}
}

func TestClientStartOnlyAllDayStartCanComeBackTimed(t *testing.T) {
	for _, fields := range []map[string]any{
		{"due": nil, "start": "2026-12-08T23:00:00.000Z"},
		{"due": "2026-12-10T08:30:00.000Z", "due_time_zone": "Europe/Paris", "start": "2026-12-08T23:00:00.000Z"},
		{"due": "2026-12-10T08:30:00.000Z", "due_time_zone": "", "start": "2026-12-08"},
	} {
		helper := reminderstest.NewHelper(t, reminderReply(fields))
		client, _, _ := reminderstest.NewClient(helper, 0)
		reminder, err := client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"})
		if err != nil || reminder.Start == nil || *reminder.Start != fields["start"] {
			t.Fatalf("Create with %v = %+v, %v", fields, reminder, err)
		}
	}
}

func TestClientUpdateLeavesStartToTheCaller(t *testing.T) {
	helper := reminderstest.NewHelper(t, reminderReply(nil))
	client, _, _ := reminderstest.NewClient(helper, 0)
	if _, err := client.Update(context.Background(), reminders.UpdateArgs{
		ID: "R1", IfLastModified: shapeStamp, Due: reminders.Value("2026-12-11T09:00:00+01:00"),
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := client.Create(context.Background(), reminders.CreateArgs{ListID: "L1", Title: "x"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, request := range helper.Received() {
		if strings.Contains(string(request.Args), `"start"`) {
			t.Fatalf("%s sent a start the caller did not set: %s", request.Op, request.Args)
		}
	}
}

func TestClientMergeConflictKeepsHelperMessage(t *testing.T) {
	const message = "another write changed the reminder during this update; the reminder stays as EventKit stored it"
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{
			"code": "conflict", "reason": "stale", "message": message,
			"current_last_modified": "2026-12-04T22:27:58.102Z",
		}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	_, err := client.Update(context.Background(), reminders.UpdateArgs{ID: "R1", IfLastModified: shapeStamp, Title: reminders.Value("x")})
	typed := requireCode(t, err, reminders.CodeConflict, "stale")
	if typed.Message != message || typed.CurrentLastModified != "2026-12-04T22:27:58.102Z" || typed.Retryable {
		t.Fatalf("conflict = %+v", typed)
	}
}
