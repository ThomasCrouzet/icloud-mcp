package reminders_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// FuzzReminderAlarmsJSON feeds caller JSON to the alarm parser. A success must
// hold at most MaxAlarms valid alarms, each with one form, and its encoding
// must parse back to the same list.
func FuzzReminderAlarmsJSON(f *testing.F) {
	for _, seed := range []string{
		`[{"absolute":"2026-12-24T09:00:00+01:00"},{"relative_seconds":-600},` +
			`{"proximity":"enter","location":{"title":"Shop","latitude":45.764043,"longitude":4.835659,"radius_m":150}},` +
			`{"proximity":"leave","location":{"title":"Home","latitude":-33.86,"longitude":151.2}}]`,
		`[]`,
		`null`,
		`{}`,
		`[{"relative_seconds":-60,"sound":"ping"}]`,
		`[{"absolute":"2026-12-24T09:00:00Z","relative_seconds":-60}]`,
		`[{"proximity":""}]`,
		`[{"absolute":"2026-12-24"}]`,
		`[{"relative_seconds":31536001}]`,
		`[{"relative_seconds":-1.5}]`,
		`[{"proximity":"sideways"}]`,
		`[{"proximity":"enter"}]`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		alarms, err := reminders.ParseAlarms(raw)
		if err != nil {
			if alarms != nil {
				t.Fatalf("ParseAlarms returned %d alarms with error %v", len(alarms), err)
			}
			return
		}
		if len(alarms) > reminders.MaxAlarms {
			t.Fatalf("ParseAlarms returned %d alarms above the cap %d", len(alarms), reminders.MaxAlarms)
		}
		if err := reminders.ValidAlarms(alarms); err != nil {
			t.Fatalf("ParseAlarms accepted an invalid list: %v", err)
		}
		encoded, err := json.Marshal(alarms)
		if err != nil {
			t.Fatalf("encode alarms: %v", err)
		}
		again, err := reminders.ParseAlarms(encoded)
		if err != nil {
			t.Fatalf("encoded alarms %s do not parse: %v", encoded, err)
		}
		if len(alarms) != 0 && !reflect.DeepEqual(again, alarms) {
			t.Fatalf("encoded alarms %s parse to %+v, want %+v", encoded, again, alarms)
		}
	})
}

// FuzzReminderRecurrenceJSON feeds caller JSON to the recurrence parser. A
// success must hold a valid rule with an interval from 1 to the cap, and its
// encoding must parse back to the same rule. The decoder matches a key without
// regard to case, so an interval of 0 under any spelling must be refused.
func FuzzReminderRecurrenceJSON(f *testing.F) {
	for _, seed := range []string{
		`{"frequency":"daily"}`,
		`{"frequency":"monthly","interval":2,"days_of_week":["FR"],"set_positions":[-1],` +
			`"days_of_month":[1,15],"months_of_year":[3],"weeks_of_year":[10],"days_of_year":[100],"end":{"count":6}}`,
		`{"frequency":"weekly","end":{"until":"2027-01-31T09:00:00Z"}}`,
		`{"frequency":"daily","by_weekday":["MO"]}`,
		`{"frequency":"hourly"}`,
		`{"frequency":"daily","interval":0}`,
		`{"frequency":"daily","interval":1000}`,
		`{"frequency":"weekly","days_of_week":["MO","MO"]}`,
		`{"frequency":"monthly","days_of_week":["MO"],"set_positions":[0]}`,
		`{"frequency":"monthly","days_of_month":[32]}`,
		`null`,
		`[]`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		rule, err := reminders.ParseRecurrence(raw)
		if err != nil {
			if rule != nil {
				t.Fatalf("ParseRecurrence returned %+v with error %v", rule, err)
			}
			return
		}
		if rule == nil {
			t.Fatal("ParseRecurrence returned no rule and no error")
		}
		if rule.Interval < 1 || rule.Interval > reminders.MaxRecurrenceInterval {
			t.Fatalf("ParseRecurrence interval = %d", rule.Interval)
		}
		if err := reminders.ValidRecurrence(rule); err != nil {
			t.Fatalf("ParseRecurrence accepted an invalid rule: %v", err)
		}
		if zeroIntervalMember(raw) {
			t.Fatalf("ParseRecurrence accepted an interval of 0 in %s", raw)
		}
		encoded, err := json.Marshal(rule)
		if err != nil {
			t.Fatalf("encode rule: %v", err)
		}
		again, err := reminders.ParseRecurrence(encoded)
		if err != nil {
			t.Fatalf("encoded rule %s does not parse: %v", encoded, err)
		}
		// An empty list and an omitted list are one rule, so compare encodings.
		reencoded, err := json.Marshal(again)
		if err != nil {
			t.Fatalf("encode parsed rule: %v", err)
		}
		if string(reencoded) != string(encoded) {
			t.Fatalf("encoded rule %s parses to %s", encoded, reencoded)
		}
	})
}

// zeroIntervalMember reports an input whose decoded interval is 0 although it
// holds an interval member under some spelling.
func zeroIntervalMember(raw []byte) bool {
	var decoded struct {
		Interval int `json:"interval"`
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(raw, &decoded) != nil || json.Unmarshal(raw, &members) != nil || decoded.Interval != 0 {
		return false
	}
	for key := range members {
		if strings.EqualFold(key, "interval") {
			return true
		}
	}
	return false
}
