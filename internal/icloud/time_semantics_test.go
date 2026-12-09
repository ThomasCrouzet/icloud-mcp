package icloud

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func mustLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestAllDayOverlapUsesCivilDays(t *testing.T) {
	paris := mustLocation(t, "Europe/Paris")
	tokyo := mustLocation(t, "Asia/Tokyo")
	event := Event{
		UID: "all-day", AllDay: true,
		StartTime: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	parisStart := time.Date(2025, 12, 31, 23, 0, 0, 0, time.UTC).In(paris)
	parisEnd := time.Date(2025, 12, 31, 23, 30, 0, 0, time.UTC).In(paris)
	if !eventOverlaps(event, parisStart, parisEnd) {
		t.Fatal("Paris local midnight all-day event was excluded")
	}
	if eventOverlaps(event, parisStart.Add(-24*time.Hour), parisStart) {
		t.Fatal("all-day event overlapped the previous local day")
	}
	tokyoStart := time.Date(2025, 12, 31, 15, 0, 0, 0, time.UTC).In(tokyo)
	tokyoEnd := time.Date(2025, 12, 31, 15, 30, 0, 0, time.UTC).In(tokyo)
	if !eventOverlaps(event, tokyoStart, tokyoEnd) {
		t.Fatal("Tokyo local midnight all-day event was excluded")
	}

	busy := BusyFromEvents([]Event{event}, true, 0, 0, paris)
	if len(busy) != 1 {
		t.Fatalf("busy intervals = %#v", busy)
	}
	wantStart := time.Date(2026, 1, 1, 0, 0, 0, 0, paris)
	if !busy[0].Start.Equal(wantStart) || !busy[0].End.Equal(wantStart.Add(24*time.Hour)) {
		t.Fatalf("busy interval = %#v, want civil day in Paris", busy[0])
	}
}

func TestAllDayRecurringCivilDayBoundary(t *testing.T) {
	paris := mustLocation(t, "Europe/Paris")
	master := Event{
		UID: "all-day-series", AllDay: true,
		StartTime:  time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC),
		EndTime:    time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC),
		Recurrence: "FREQ=DAILY;COUNT=3",
	}
	start := time.Date(2026, 3, 28, 23, 30, 0, 0, time.UTC).In(paris)
	end := time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC).In(paris)
	occurrences, _, err := ExpandOccurrences(master, nil, start, end, 0)
	if err != nil {
		t.Fatalf("ExpandOccurrences() error = %v", err)
	}
	if len(occurrences) != 1 {
		t.Fatalf("all-day occurrences = %d, want 1", len(occurrences))
	}
}

func TestFloatingEventUsesEffectiveZone(t *testing.T) {
	paris := mustLocation(t, "Europe/Paris")
	event := Event{
		UID: "floating", IsFloating: true,
		StartTime: time.Date(2026, 7, 1, 12, 30, 0, 0, time.UTC),
		EndTime:   time.Date(2026, 7, 1, 12, 45, 0, 0, time.UTC),
	}
	rangeStart := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC).In(paris)
	rangeEnd := time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC).In(paris)
	if !eventOverlaps(event, rangeStart, rangeEnd) {
		t.Fatal("floating 12:30 Paris event was excluded from 10:00Z-11:00Z")
	}
	busy := BusyFromEvents([]Event{event}, true, 0, 0, paris)
	if len(busy) != 1 || !busy[0].Start.Equal(time.Date(2026, 7, 1, 10, 30, 0, 0, time.UTC)) {
		t.Fatalf("floating busy = %#v", busy)
	}
}

func TestFloatingWallClockGapUsesResolvePolicy(t *testing.T) {
	paris := mustLocation(t, "Europe/Paris")
	gap := time.Date(2026, 3, 29, 2, 30, 0, 0, time.UTC)
	resolved := WallClockInLocation(gap, paris)
	expected, adjusted := ResolveWallClock(gap, paris)
	if !adjusted {
		t.Fatal("expected a spring-gap adjustment")
	}
	if !resolved.Equal(expected) {
		t.Fatalf("WallClockInLocation() = %v, want %v", resolved, expected)
	}
}

// A repeated wall time at the autumn DST change resolves to the first instant
// in every date path. A DTSTART and an override RECURRENCE-ID at the same
// Paris wall time must therefore identify the same slot: the search returns the
// override once, not a duplicate master occurrence.
func TestDSTFoldOverrideMatchesFirstInstant(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-fold\r\n" +
		"SUMMARY:Fold series\r\n" +
		"DTSTART;TZID=Europe/Paris:20271031T023000\r\n" +
		"DTEND;TZID=Europe/Paris:20271031T033000\r\n" +
		"RRULE:FREQ=DAILY;COUNT=1\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-fold\r\n" +
		"RECURRENCE-ID;TZID=Europe/Paris:20271031T023000\r\n" +
		"DTSTART;TZID=Europe/Paris:20271031T040000\r\n" +
		"DTEND;TZID=Europe/Paris:20271031T050000\r\n" +
		"SUMMARY:Moved fold slot\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	m := newMockCalDAV(t)
	m.objects["uid-fold"] = mockObject{path: testHomeCalendar + "uid-fold.ics", ics: body, getIcs: body}
	c := m.client()

	res, err := c.SearchEvents(context.Background(), testHomeCalendar,
		time.Date(2027, 10, 30, 0, 0, 0, 0, time.UTC), time.Date(2027, 11, 2, 0, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatalf("SearchEvents: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("events = %d, want 1 (override replaces the first-fold slot): %+v", len(res.Events), res.Events)
	}
	if !res.Events[0].IsOverride || res.Events[0].Title != "Moved fold slot" {
		t.Fatalf("event = %+v, want the moving override", res.Events[0])
	}
	if want := time.Date(2027, 10, 31, 3, 0, 0, 0, time.UTC); !res.Events[0].StartTime.Equal(want) {
		t.Fatalf("override start = %v, want %v", res.Events[0].StartTime, want)
	}
}

// The duration and an absolute alarm at the autumn DST change also use the
// first instant of the repeated Paris wall time.
func TestDSTFoldDurationAndAlarmUseFirstInstant(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\nUID:uid-fold-alarm\r\n" +
		"DTSTART;TZID=Europe/Paris:20271031T023000\r\n" +
		"DTEND;TZID=Europe/Paris:20271031T033000\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:Fold\r\n" +
		"TRIGGER;VALUE=DATE-TIME;TZID=Europe/Paris:20271031T023000\r\n" +
		"END:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	cal, err := ical.NewDecoder(strings.NewReader(body)).Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	ev := cal.Events()[0]
	if got := eventDurationFromEvent(&ev).elapsed; got != 2*time.Hour {
		t.Fatalf("duration = %v, want 2h from the first 02:30 to 03:30", got)
	}
	alarms := parseAlarms(cal)
	if len(alarms) != 1 || alarms[0].AbsoluteAt != "2027-10-31T00:30:00Z" {
		t.Fatalf("alarms = %+v, want one absolute alarm at 2027-10-31T00:30:00Z", alarms)
	}
}
