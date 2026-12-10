package icloud

import (
	"context"
	"strings"
	"testing"
	"time"
)

// recurrenceClassErrors lists the messages the selector safety check returns
// for a rule it refuses. A validation result that carries one of them
// classified the rule, so the class is comparable across runs.
var recurrenceClassErrors = []string{
	"RRULE uses an unsupported unsafe selector combination",
	"RRULE has selectors that INTERVAL can never reach from DTSTART",
	"RRULE requires excessive internal selector work",
}

// recurrenceClassError returns the selector safety error in vr, or "" when
// the rule passed that check.
func recurrenceClassError(vr ValidationResult) string {
	for _, err := range vr.Errors {
		for _, want := range recurrenceClassErrors {
			if strings.Contains(err, want) {
				return err
			}
		}
	}
	return ""
}

// writeZoneFor returns the zone that a timed create stores for these fields.
// It uses the write path resolution, so a test states its premise with the
// same function the write uses.
func writeZoneFor(start time.Time, timezone, rule string) *time.Location {
	return resolveWriteLocation(&NewEvent{Timezone: timezone, StartTime: start, Recurrence: rule})
}

// A create whose timezone differs from DEFAULT_TZ stores DTSTART in that
// timezone, so expansion walks its calendar dates. Validation must classify
// the rule on the same dates.
func TestValidateEventRecurrenceUsesWriteZone(t *testing.T) {
	tokyo := mustLoadLocation(t, "Asia/Tokyo")
	// 2026-02-01 00:30 in Tokyo is 2026-01-31 07:30 in Los Angeles. With
	// INTERVAL=2 the rule samples January, March, and so on from a January
	// start and never reaches February, so it is unreachable there. From the
	// February start it is valid.
	start := time.Date(2026, time.February, 1, 0, 30, 0, 0, tokyo)
	rule := "FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29"

	if err := validateRRULEForStartContext(context.Background(), rule, start); err != nil {
		t.Fatalf("premise: the rule is valid on the parse-zone date: %v", err)
	}
	if loc := writeZoneFor(start, "America/Los_Angeles", rule); loc == nil || loc.String() != "America/Los_Angeles" {
		t.Fatalf("premise: write zone = %v, want America/Los_Angeles", loc)
	}

	in := &EventInput{
		Title: "Leap", StartTime: start, EndTime: start.Add(time.Hour),
		Timezone: "America/Los_Angeles", Recurrence: rule,
	}
	vr := ValidateEventInput(in, tokyo)
	if vr.OK {
		t.Fatalf("rule %q was accepted; the stored start is 2026-01-31 in America/Los_Angeles, where INTERVAL=2 never reaches February", rule)
	}
	if got := recurrenceClassError(vr); !strings.Contains(got, "INTERVAL can never reach") {
		t.Fatalf("error = %q, want the unreachable-selector class of the write zone", strings.Join(vr.Errors, "; "))
	}

	// An all-day event keeps the parse-zone dates, so the same rule stays
	// valid there.
	allDay := *in
	allDay.AllDay = true
	if vr := ValidateEventInput(&allDay, tokyo); !vr.OK {
		t.Fatalf("all-day event changed class: %v", vr.Errors)
	}
}

// A start with an explicit +hh:mm offset and no timezone is stored as UTC.
// Validation ran in the fixed offset; it must run in UTC.
func TestValidateEventRecurrenceUsesWriteZoneForExplicitOffset(t *testing.T) {
	tokyo := mustLoadLocation(t, "Asia/Tokyo")
	start, err := ParseDateTime("start", "2026-02-01T00:30:00+09:00", tokyo)
	if err != nil {
		t.Fatalf("parse start: %v", err)
	}
	rule := "FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29"

	if err := validateRRULEForStartContext(context.Background(), rule, start); err != nil {
		t.Fatalf("premise: the rule is valid on the fixed-offset date: %v", err)
	}
	if loc := writeZoneFor(start, "", rule); loc != time.UTC {
		t.Fatalf("premise: write zone = %v, want UTC for an unnamed fixed offset", loc)
	}

	in := &EventInput{Title: "Leap", StartTime: start, EndTime: start.Add(time.Hour), Recurrence: rule}
	vr := ValidateEventInput(in, tokyo)
	if vr.OK {
		t.Fatalf("rule %q was accepted; the stored start is 2026-01-31T15:30Z, where INTERVAL=2 never reaches February", rule)
	}
	if got := recurrenceClassError(vr); !strings.Contains(got, "INTERVAL can never reach") {
		t.Fatalf("error = %q, want the unreachable-selector class of the UTC date", strings.Join(vr.Errors, "; "))
	}
}

// The differential run compares the old classification (parse-zone dates) with
// the new one (write-zone dates) over rules, starts, and zone pairs. A change
// must imply that the parse zone and the write zone walk different dates.
// All-day rows must not change at all.
func TestValidateRecurrenceWriteZoneDifferential(t *testing.T) {
	ctx := context.Background()
	type namedZone struct {
		name string
		loc  *time.Location
	}
	parseZones := []namedZone{
		{name: "UTC", loc: time.UTC},
		{name: "Asia/Tokyo", loc: mustLoadLocation(t, "Asia/Tokyo")},
		{name: "America/Los_Angeles", loc: mustLoadLocation(t, "America/Los_Angeles")},
		{name: "Pacific/Kiritimati", loc: mustLoadLocation(t, "Pacific/Kiritimati")},
		{name: "+09:00", loc: time.FixedZone("", 9*3600)},
		{name: "-05:00", loc: time.FixedZone("", -5*3600)},
	}
	writeZones := []string{"", "UTC", "Asia/Tokyo", "America/Los_Angeles", "Europe/Paris"}
	dates := []struct {
		year  int
		month time.Month
		day   int
		hour  int
		min   int
	}{
		{year: 2026, month: time.February, day: 1, hour: 0, min: 30},
		{year: 2026, month: time.January, day: 31, hour: 23, min: 30},
	}
	rules := []string{
		// Sampling month parity decides reachability.
		"FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29",
		"FREQ=MONTHLY;INTERVAL=3;BYMONTH=2;BYMONTHDAY=29",
		// Sampling day phase decides reachability.
		"FREQ=DAILY;INTERVAL=7;BYDAY=MO",
		// Reachable in every zone, and a plain weekly rule.
		"FREQ=YEARLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29",
		"FREQ=WEEKLY;BYDAY=MO,WE;COUNT=8",
		// Unreachable in every zone.
		"FREQ=WEEKLY;BYDAY=SA;BYSETPOS=6",
	}

	type row struct {
		parseZone string
		writeZone string
		rule      string
		start     string
		oldErr    string
		newErr    string
	}
	var rows []row
	var changed, changedSameZone int
	for _, pz := range parseZones {
		for _, d := range dates {
			start := time.Date(d.year, d.month, d.day, d.hour, d.min, 0, 0, pz.loc)
			for _, writeTZ := range writeZones {
				writeLoc := writeZoneFor(start, writeTZ, "FREQ=DAILY")
				for _, rule := range rules {
					oldErr := validateRRULEForStartContext(ctx, rule, start)
					in := &EventInput{Title: "T", StartTime: start, EndTime: start.Add(time.Hour), Timezone: writeTZ, Recurrence: rule}
					newErr := recurrenceClassError(ValidateEventInput(in, pz.loc))
					r := row{
						parseZone: pz.name, writeZone: writeLoc.String(), rule: rule,
						start: start.Format("2006-01-02T15:04 MST"), oldErr: errText(oldErr), newErr: newErr,
					}
					rows = append(rows, r)
					if (r.oldErr == "") == (r.newErr == "") {
						continue
					}
					changed++
					if pz.loc.String() == writeLoc.String() {
						changedSameZone++
						t.Errorf("class changed in one zone: parse zone %s, write zone %s, rule %q, start %s: old=%q new=%q",
							pz.name, writeLoc, rule, r.start, r.oldErr, r.newErr)
					}
				}
			}
		}
	}
	for _, r := range rows {
		if r.oldErr != r.newErr {
			t.Logf("changed: parse zone %s, write zone %s, start %s, rule %q: old=%q new=%q",
				r.parseZone, r.writeZone, r.start, r.rule, r.oldErr, r.newErr)
		}
	}
	if changedSameZone != 0 {
		t.Fatalf("%d change(s) kept the same zone", changedSameZone)
	}
	if changed == 0 {
		t.Fatalf("no class changed over %d case(s): the differential proves nothing", len(rows))
	}
	t.Logf("differential: %d case(s), %d changed, %d changed with an equal zone", len(rows), changed, changedSameZone)

	// All-day events keep the parse-zone dates, so no row may change.
	for _, pz := range parseZones {
		start := time.Date(2026, time.February, 1, 0, 30, 0, 0, pz.loc)
		for _, writeTZ := range writeZones {
			for _, rule := range rules {
				oldErr := validateRRULEForStartContext(ctx, rule, start)
				in := &EventInput{Title: "T", StartTime: start, EndTime: start.Add(24 * time.Hour), AllDay: true, Timezone: writeTZ, Recurrence: rule}
				newErr := recurrenceClassError(ValidateEventInput(in, pz.loc))
				if (oldErr == nil) != (newErr == "") {
					t.Errorf("all-day class changed: parse zone %s, timezone %q, rule %q: old=%q new=%q",
						pz.name, writeTZ, rule, errText(oldErr), newErr)
				}
			}
		}
	}
}

// CreateEvent validates a rule for a direct library caller too. It must
// classify the rule on the stored start, as the MCP tools now do. Validation
// runs before discovery, so a refusal needs no network.
func TestCreateEventClassifiesRuleOnWriteZone(t *testing.T) {
	tokyo := mustLoadLocation(t, "Asia/Tokyo")
	start := time.Date(2026, time.February, 1, 0, 30, 0, 0, tokyo)
	ne := &NewEvent{
		Title: "Leap", StartTime: start, EndTime: start.Add(time.Hour),
		Timezone:   "America/Los_Angeles",
		Recurrence: "FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29",
	}
	c := &Client{}
	_, err := c.CreateEvent(context.Background(), "/cal/home/", ne)
	if err == nil || !strings.Contains(err.Error(), "INTERVAL can never reach") {
		t.Fatalf("CreateEvent error = %v, want the unreachable-selector class of the write zone", err)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
