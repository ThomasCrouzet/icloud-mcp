package reminders_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
)

func alarmPointer(value reminders.Alarm) *[]reminders.Alarm {
	return &[]reminders.Alarm{value}
}

func intPointer(value int) *int { return &value }

func stringPointer(value string) *string { return &value }

func TestParseAlarmsAcceptsEveryForm(t *testing.T) {
	raw := []byte(`[
		{"absolute":"2026-12-24T09:00:00+01:00"},
		{"relative_seconds":-600},
		{"proximity":"enter","location":{"title":"Shop","latitude":45.764043,"longitude":4.835659,"radius_m":150}},
		{"proximity":"leave","location":{"title":"Home","latitude":-33.86,"longitude":151.2}}
	]`)
	alarms, err := reminders.ParseAlarms(raw)
	if err != nil {
		t.Fatalf("ParseAlarms: %v", err)
	}
	if len(alarms) != 4 {
		t.Fatalf("alarms = %d, want 4", len(alarms))
	}
	if alarms[0].Absolute == nil || *alarms[0].Absolute != "2026-12-24T09:00:00+01:00" {
		t.Fatalf("absolute alarm = %+v", alarms[0])
	}
	if alarms[1].RelativeSeconds == nil || *alarms[1].RelativeSeconds != -600 {
		t.Fatalf("relative alarm = %+v", alarms[1])
	}
	if alarms[2].Proximity != reminders.AlarmProximityEnter || alarms[2].Location == nil ||
		alarms[2].Location.RadiusM == nil || *alarms[2].Location.RadiusM != 150 {
		t.Fatalf("proximity alarm = %+v", alarms[2])
	}
	if alarms[3].Location == nil || alarms[3].Location.RadiusM != nil {
		t.Fatalf("proximity alarm without radius = %+v", alarms[3])
	}
}

func TestParseAlarmsRefusesInvalidValues(t *testing.T) {
	cases := map[string]string{
		"not an array":         `{}`,
		"unknown key":          `[{"relative_seconds":-60,"sound":"ping"}]`,
		"two forms":            `[{"absolute":"2026-12-24T09:00:00Z","relative_seconds":-60}]`,
		"no form":              `[{"proximity":""}]`,
		"absolute day":         `[{"absolute":"2026-12-24"}]`,
		"relative range":       `[{"relative_seconds":31536001}]`,
		"relative fraction":    `[{"relative_seconds":-1.5}]`,
		"bad proximity":        `[{"proximity":"sideways"}]`,
		"missing location":     `[{"proximity":"enter"}]`,
		"latitude":             `[{"proximity":"enter","location":{"title":"Shop","latitude":91,"longitude":4.8}}]`,
		"longitude":            `[{"proximity":"enter","location":{"title":"Shop","latitude":45,"longitude":-181}}]`,
		"radius":               `[{"proximity":"enter","location":{"title":"Shop","latitude":45,"longitude":4.8,"radius_m":10001}}]`,
		"blank title":          `[{"proximity":"enter","location":{"title":" ","latitude":45,"longitude":4.8}}]`,
		"location on absolute": `[{"absolute":"2026-12-24T09:00:00Z","location":{"title":"Shop","latitude":45,"longitude":4.8}}]`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := reminders.ParseAlarms([]byte(raw)); err == nil {
				t.Fatal("invalid alarm list was accepted")
			}
		})
	}
}

func TestParseAlarmsBoundsTheList(t *testing.T) {
	raw := make([]string, reminders.MaxAlarms+1)
	for index := range raw {
		raw[index] = `{"relative_seconds":-60}`
	}
	_, err := reminders.ParseAlarms([]byte("[" + strings.Join(raw, ",") + "]"))
	if err == nil || !strings.Contains(err.Error(), "at most 5") {
		t.Fatalf("error = %v, want the alarm bound", err)
	}
}

func TestParseRecurrenceDefaultsTheInterval(t *testing.T) {
	rule, err := reminders.ParseRecurrence([]byte(`{"frequency":"daily"}`))
	if err != nil {
		t.Fatalf("ParseRecurrence: %v", err)
	}
	if rule.Interval != 1 {
		t.Fatalf("interval = %d, want 1", rule.Interval)
	}
	encoded, _ := json.Marshal(rule)
	if string(encoded) != `{"frequency":"daily","interval":1,"end":null}` {
		t.Fatalf("encoded rule = %s", encoded)
	}
}

func TestParseRecurrenceAcceptsEveryField(t *testing.T) {
	raw := []byte(`{
		"frequency":"monthly","interval":2,
		"days_of_week":["FR"],"set_positions":[-1],
		"days_of_month":[1,15],"months_of_year":[3],"weeks_of_year":[10],"days_of_year":[100],
		"end":{"count":6}
	}`)
	rule, err := reminders.ParseRecurrence(raw)
	if err != nil {
		t.Fatalf("ParseRecurrence: %v", err)
	}
	if rule.SetPositions[0] != -1 || rule.DaysOfWeek[0] != "FR" || rule.End.Count == nil || *rule.End.Count != 6 {
		t.Fatalf("rule = %+v", rule)
	}
	until, err := reminders.ParseRecurrence([]byte(`{"frequency":"weekly","end":{"until":"2027-01-31T09:00:00Z"}}`))
	if err != nil || until.End.Until == nil || *until.End.Until != "2027-01-31T09:00:00Z" {
		t.Fatalf("until rule = %+v, %v", until, err)
	}
}

func TestParseRecurrenceRefusesInvalidValues(t *testing.T) {
	cases := map[string]string{
		"not an object":            `[]`,
		"unknown key":              `{"frequency":"daily","by_weekday":["MO"]}`,
		"frequency":                `{"frequency":"hourly"}`,
		"missing frequency":        `{"interval":2}`,
		"interval zero":            `{"frequency":"daily","interval":0}`,
		"interval too large":       `{"frequency":"daily","interval":1000}`,
		"weekday code":             `{"frequency":"weekly","days_of_week":["XX"]}`,
		"weekday repeat":           `{"frequency":"weekly","days_of_week":["MO","MO"]}`,
		"positions alone":          `{"frequency":"monthly","set_positions":[-1]}`,
		"positions length":         `{"frequency":"monthly","days_of_week":["MO","TU"],"set_positions":[-1]}`,
		"position zero":            `{"frequency":"monthly","days_of_week":["MO"],"set_positions":[0]}`,
		"day of month":             `{"frequency":"monthly","days_of_month":[32]}`,
		"month of year":            `{"frequency":"yearly","months_of_year":[13]}`,
		"week of year":             `{"frequency":"yearly","weeks_of_year":[54]}`,
		"day of year":              `{"frequency":"yearly","days_of_year":[367]}`,
		"end both":                 `{"frequency":"daily","end":{"count":2,"until":"2027-01-31T09:00:00Z"}}`,
		"end empty":                `{"frequency":"daily","end":{}}`,
		"end count zero":           `{"frequency":"daily","end":{"count":0}}`,
		"end until without offset": `{"frequency":"daily","end":{"until":"2027-01-31"}}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := reminders.ParseRecurrence([]byte(raw)); err == nil {
				t.Fatal("invalid rule was accepted")
			}
		})
	}
}

func TestCreateArgsEncodeAlarmsAndRecurrence(t *testing.T) {
	args := reminders.CreateArgs{
		ListID:         "L1",
		Title:          "Pay rent",
		Due:            stringPointer("2026-12-24T09:00:00Z"),
		Alarms:         alarmPointer(reminders.Alarm{RelativeSeconds: intPointer(-600)}),
		NotifyAtDue:    new(bool),
		Recurrence:     &reminders.Recurrence{Frequency: reminders.RecurrenceMonthly, Interval: 1, DaysOfMonth: []int{1}},
		Location:       stringPointer("Office"),
		CompletionDate: stringPointer("2026-12-04T20:54:06Z"),
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"list_id":"L1","title":"Pay rent","due":"2026-12-24T09:00:00Z","location":"Office",` +
		`"completion_date":"2026-12-04T20:54:06Z","alarms":[{"relative_seconds":-600}],"notify_at_due":false,` +
		`"recurrence":{"frequency":"monthly","interval":1,"days_of_month":[1],"end":null}}`
	if string(encoded) != want {
		t.Fatalf("create args = %s\nwant        %s", encoded, want)
	}
}

func TestUpdateArgsEncodeDepthFields(t *testing.T) {
	args := reminders.UpdateArgs{
		ID:             "R1",
		IfLastModified: "2026-12-04T20:54:06.389Z",
		Alarms:         reminders.Clear[[]reminders.Alarm](),
		Recurrence:     reminders.Clear[reminders.Recurrence](),
		NotifyAtDue:    reminders.Value(true),
		Location:       reminders.Value("Office"),
		CompletionDate: reminders.Clear[string](),
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":"R1","if_last_modified":"2026-12-04T20:54:06.389Z","location":"Office",` +
		`"completion_date":null,"alarms":null,"notify_at_due":true,"recurrence":null}`
	if string(encoded) != want {
		t.Fatalf("update args = %s\nwant        %s", encoded, want)
	}
}

func TestClientDecodesAlarmsAndRecurrence(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
		reminder := reminderstest.SampleReminder("R1", "L1")
		reminder["location"] = "Office"
		reminder["alarms"] = []any{
			map[string]any{"absolute": "2026-12-24T08:00:00.000Z"},
			map[string]any{"relative_seconds": -600},
		}
		reminder["recurrence"] = map[string]any{
			"frequency": "monthly", "interval": 1,
			"days_of_week": []any{"FR"}, "set_positions": []any{-1},
			"end": map[string]any{"count": 6},
		}
		return reminderstest.Reply{Result: map[string]any{"reminder": reminder}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	reminder, err := client.Get(context.Background(), "R1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(reminder.Alarms) != 2 || reminder.Recurrence == nil || reminder.Location == nil {
		t.Fatalf("reminder = %+v", reminder)
	}
	if reminder.Recurrence.SetPositions[0] != -1 || reminder.Recurrence.End.Count == nil {
		t.Fatalf("recurrence = %+v", reminder.Recurrence)
	}
}

func TestClientRefusesABadAlarmOrRule(t *testing.T) {
	cases := map[string]map[string]any{
		"two forms":      {"alarms": []any{map[string]any{"absolute": "2026-12-24T08:00:00.000Z", "relative_seconds": -60}}},
		"bad rule":       {"recurrence": map[string]any{"frequency": "hourly", "interval": 1}},
		"bad completion": {"completion_date": "2026-12-04"},
	}
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			helper := reminderstest.NewHelper(t, func(reminderstest.Request) reminderstest.Reply {
				reminder := reminderstest.SampleReminder("R1", "L1")
				for key, value := range fields {
					reminder[key] = value
				}
				return reminderstest.Reply{Result: map[string]any{"reminder": reminder}}
			})
			client, _, _ := reminderstest.NewClient(helper, 0)
			if _, err := client.Get(context.Background(), "R1"); err == nil {
				t.Fatal("a malformed helper result was accepted")
			} else if typed := reminders.AsError(err); typed == nil || typed.Code != reminders.CodeProtocolError {
				t.Fatalf("error = %v, want protocol_error", err)
			}
		})
	}
}

func TestReminderJSONKeepsAnEmptyAlarmList(t *testing.T) {
	encoded, err := json.Marshal(reminders.Reminder{ID: "R1", Alarms: []reminders.Alarm{}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"alarms":[]`) || !strings.Contains(string(encoded), `"recurrence":null`) {
		t.Fatalf("reminder JSON = %s", encoded)
	}
}

func TestParseListColorAndMatch(t *testing.T) {
	for _, valid := range []string{"#1F6FEB", "#1f6feb", "#1F6FEBFF", ""} {
		if err := reminders.ParseListColor(valid); err != nil {
			t.Errorf("color %q refused: %v", valid, err)
		}
	}
	for _, invalid := range []string{"blue", "1F6FEB", "#12345", "#1234567", "#12345G", "#1F6FEBF"} {
		if err := reminders.ParseListColor(invalid); err == nil {
			t.Errorf("color %q accepted", invalid)
		}
	}
	if got := reminders.NormalizeListColor("#1f6feb"); got != "#1F6FEB" {
		t.Fatalf("normalized color = %q", got)
	}
	if !reminders.ColorsMatch("#1F6FEB", "#1f6feb") {
		t.Fatal("the same color in another case did not match")
	}
	if !reminders.ColorsMatch("#1F6FEBFF", "#1F6FEB") || !reminders.ColorsMatch("#1F6FEB", "#1F6FEBFF") {
		t.Fatal("an opaque color and its #RRGGBBFF form did not match")
	}
	if reminders.ColorsMatch("#1F6FEB", "#2C6BB0") || reminders.ColorsMatch("", "#1F6FEB") {
		t.Fatal("different colors matched")
	}
}

func TestValidListTitle(t *testing.T) {
	for _, valid := range []string{"Groceries", "A", strings.Repeat("a", 1024)} {
		if !reminders.ValidListTitle(valid) {
			t.Errorf("title %q refused", valid)
		}
	}
	for _, invalid := range []string{"", "   ", "a\nb", "a\x00b", strings.Repeat("a", 1025)} {
		if reminders.ValidListTitle(invalid) {
			t.Errorf("title %q accepted", invalid)
		}
	}
}

func TestListUpdateArgsEncode(t *testing.T) {
	args := reminders.ListUpdateArgs{
		ID:    "L1",
		Title: reminders.Value("Maison"),
		Color: reminders.Value("#2C6BB0"),
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(encoded) != `{"id":"L1","title":"Maison","color":"#2C6BB0"}` {
		t.Fatalf("list update args = %s", encoded)
	}
	onlyTitle := reminders.ListUpdateArgs{ID: "L1", Title: reminders.Value("Maison")}
	encoded, _ = json.Marshal(onlyTitle)
	if string(encoded) != `{"id":"L1","title":"Maison"}` {
		t.Fatalf("title-only args = %s", encoded)
	}
}

func TestClientListOperations(t *testing.T) {
	var received []reminderstest.Request
	helper := reminderstest.NewHelper(t, func(request reminderstest.Request) reminderstest.Reply {
		received = append(received, request)
		switch request.Op {
		case "create_list", "update_list":
			return reminderstest.Reply{Result: map[string]any{
				"list": map[string]any{
					"id": "L9", "title": "Groceries", "source_title": "iCloud",
					"source_type": "caldav", "allows_modify": true, "is_default": false,
					"color": "#1F6FEB",
				},
				"color_applied": true,
			}}
		default:
			return reminderstest.Reply{Result: map[string]any{
				"deleted": true, "id": "L9", "title": "Groceries", "deleted_reminders": 3,
			}}
		}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)

	created, err := client.CreateList(context.Background(), reminders.ListArgs{
		Title: "Groceries", Color: stringPointer("#1f6feb"),
	})
	if err != nil {
		t.Fatalf("CreateList: %v", err)
	}
	if created.List.ID != "L9" || !created.ColorApplied || created.List.Color == nil || *created.List.Color != "#1F6FEB" {
		t.Fatalf("created = %+v", created)
	}

	updated, err := client.UpdateList(context.Background(), reminders.ListUpdateArgs{
		ID: "L9", Title: reminders.Value("Courses"),
	})
	if err != nil || updated.List.ID != "L9" {
		t.Fatalf("UpdateList = %+v, %v", updated, err)
	}

	deleted, err := client.DeleteList(context.Background(), reminders.DeleteListArgs{
		ID: "L9", ConfirmName: "Groceries", DeleteReminders: true,
	})
	if err != nil || !deleted.Deleted || deleted.DeletedReminders != 3 {
		t.Fatalf("DeleteList = %+v, %v", deleted, err)
	}

	if len(received) != 3 {
		t.Fatalf("requests = %d, want 3", len(received))
	}
	if string(received[0].Args) != `{"title":"Groceries","color":"#1f6feb"}` {
		t.Fatalf("create args = %s", received[0].Args)
	}
	if string(received[1].Args) != `{"id":"L9","title":"Courses"}` {
		t.Fatalf("update args = %s", received[1].Args)
	}
	if string(received[2].Args) != `{"id":"L9","confirm_name":"Groceries","delete_reminders":true}` {
		t.Fatalf("delete args = %s", received[2].Args)
	}
}

func TestClientRefusesAnInvalidListResult(t *testing.T) {
	helper := reminderstest.NewHelper(t, func(request reminderstest.Request) reminderstest.Reply {
		if request.Op == "create_list" {
			return reminderstest.Reply{Result: map[string]any{"list": map[string]any{}, "color_applied": true}}
		}
		return reminderstest.Reply{Result: map[string]any{"deleted": false, "id": "L9"}}
	})
	client, _, _ := reminderstest.NewClient(helper, 0)
	if _, err := client.CreateList(context.Background(), reminders.ListArgs{Title: "Groceries"}); err == nil {
		t.Fatal("a create list result without a list was accepted")
	} else if typed := reminders.AsError(err); typed == nil || typed.Code != reminders.CodeOutcomeUnknown {
		t.Fatalf("create list error = %v, want outcome_unknown", err)
	}
	if _, err := client.DeleteList(context.Background(), reminders.DeleteListArgs{ID: "L9", ConfirmName: "Groceries"}); err == nil {
		t.Fatal("a delete list result that is not a deletion was accepted")
	}
}
