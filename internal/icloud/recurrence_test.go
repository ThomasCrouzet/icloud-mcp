package icloud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func mustParse(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return tm
}

func TestEventOverlapsZeroDurationPoint(t *testing.T) {
	point := Event{StartTime: mustParse(t, "2026-07-01T09:00:00Z"), EndTime: mustParse(t, "2026-07-01T09:00:00Z")}
	if !eventOverlaps(point, mustParse(t, "2026-07-01T09:00:00Z"), mustParse(t, "2026-07-01T10:00:00Z")) {
		t.Fatal("point event at the inclusive range start was excluded")
	}
	if eventOverlaps(point, mustParse(t, "2026-07-01T10:00:00Z"), mustParse(t, "2026-07-01T11:00:00Z")) {
		t.Fatal("point event at the exclusive range end was included")
	}
	if eventOverlaps(point, mustParse(t, "2026-07-01T08:59:59Z"), mustParse(t, "2026-07-01T09:00:00Z")) {
		t.Fatal("point event outside a half-open range was included")
	}
	positive := Event{StartTime: point.StartTime, EndTime: mustParse(t, "2026-07-01T10:00:00Z")}
	if !eventOverlaps(positive, mustParse(t, "2026-07-01T09:30:00Z"), mustParse(t, "2026-07-01T09:45:00Z")) {
		t.Fatal("positive-duration event lost its interval overlap")
	}
	if eventOverlaps(positive, mustParse(t, "2026-07-01T10:00:00Z"), mustParse(t, "2026-07-01T11:00:00Z")) {
		t.Fatal("positive-duration event touched the half-open end")
	}

	master := Event{
		UID: "point-series", StartTime: point.StartTime, EndTime: point.EndTime,
		Timezone: "UTC", Recurrence: "FREQ=DAILY;COUNT=3",
	}
	occurrences, _, err := ExpandOccurrences(master, nil, mustParse(t, "2026-07-01T09:00:00Z"), mustParse(t, "2026-07-01T10:00:00Z"), 0)
	if err != nil {
		t.Fatalf("ExpandOccurrences() error = %v", err)
	}
	if len(occurrences) != 1 || !occurrences[0].StartTime.Equal(point.StartTime) {
		t.Fatalf("zero-duration recurring occurrence = %#v", occurrences)
	}
}

func TestExpandOccurrences_NonRecurring(t *testing.T) {
	master := Event{
		UID:       "uid-1",
		Title:     "Simple",
		StartTime: mustParse(t, "2026-07-06T09:00:00Z"),
		EndTime:   mustParse(t, "2026-07-06T10:00:00Z"),
	}

	t.Run("within range", func(t *testing.T) {
		out, _, err := ExpandOccurrences(master, nil, mustParse(t, "2026-07-01T00:00:00Z"), mustParse(t, "2026-07-08T00:00:00Z"), 0)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 1 {
			t.Fatalf("len = %d, want 1", len(out))
		}
	})

	t.Run("out of range", func(t *testing.T) {
		out, _, err := ExpandOccurrences(master, nil, mustParse(t, "2026-08-01T00:00:00Z"), mustParse(t, "2026-08-08T00:00:00Z"), 0)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 0 {
			t.Fatalf("len = %d, want 0", len(out))
		}
	})
}

func TestExpandOccurrences_DailyWithCount(t *testing.T) {
	master := Event{
		UID:        "uid-daily",
		Title:      "Daily",
		StartTime:  mustParse(t, "2026-07-01T09:00:00Z"),
		EndTime:    mustParse(t, "2026-07-01T10:00:00Z"),
		Recurrence: "FREQ=DAILY;COUNT=5",
	}

	out, _, err := ExpandOccurrences(master, nil, mustParse(t, "2026-07-01T00:00:00Z"), mustParse(t, "2026-07-31T00:00:00Z"), 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 5 {
		t.Fatalf("len = %d, want 5", len(out))
	}
	for i, ev := range out {
		wantDay := 1 + i
		if ev.StartTime.Day() != wantDay {
			t.Errorf("occurrence %d: day = %d, want %d", i, ev.StartTime.Day(), wantDay)
		}
		if ev.StartTime.Hour() != 9 {
			t.Errorf("occurrence %d: hour = %d, want 9", i, ev.StartTime.Hour())
		}
	}
}

func TestExpandOccurrences_WeeklyWithExdate(t *testing.T) {
	exDate := mustParse(t, "2026-07-13T18:00:00Z")
	master := Event{
		UID:        "uid-weekly",
		Title:      "Weekly",
		StartTime:  mustParse(t, "2026-07-06T18:00:00Z"),
		EndTime:    mustParse(t, "2026-07-06T19:00:00Z"),
		Recurrence: "FREQ=WEEKLY;COUNT=5",
		exDates:    []time.Time{exDate},
	}

	out, _, err := ExpandOccurrences(master, nil, mustParse(t, "2026-07-01T00:00:00Z"), mustParse(t, "2026-08-15T00:00:00Z"), 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 5 occurrences minus the July 13 EXDATE = 4.
	if len(out) != 4 {
		t.Fatalf("len = %d, want 4: %+v", len(out), out)
	}
	for _, ev := range out {
		if ev.StartTime.Equal(exDate) {
			t.Errorf("excluded occurrence (EXDATE) is present: %v", ev.StartTime)
		}
	}
}

func TestExpandOccurrences_OverrideReplacesOccurrence(t *testing.T) {
	recID := mustParse(t, "2026-07-13T14:00:00Z")
	master := Event{
		UID:        "uid-override",
		Title:      "Follow-up",
		StartTime:  mustParse(t, "2026-07-06T14:00:00Z"),
		EndTime:    mustParse(t, "2026-07-06T15:00:00Z"),
		Recurrence: "FREQ=WEEKLY;COUNT=4",
	}
	override := Event{
		UID:          "uid-override",
		Title:        "Follow-up (moved)",
		StartTime:    mustParse(t, "2026-07-13T16:00:00Z"),
		EndTime:      mustParse(t, "2026-07-13T17:00:00Z"),
		RecurrenceID: recID,
	}

	out, _, err := ExpandOccurrences(master, []Event{override}, mustParse(t, "2026-07-01T00:00:00Z"), mustParse(t, "2026-08-15T00:00:00Z"), 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 4 {
		t.Fatalf("len = %d, want 4: %+v", len(out), out)
	}

	var found bool
	for _, ev := range out {
		if ev.StartTime.Equal(mustParse(t, "2026-07-13T16:00:00Z")) {
			found = true
			if ev.Title != "Follow-up (moved)" {
				t.Errorf("Title = %q, want override title", ev.Title)
			}
		}
		if ev.StartTime.Equal(mustParse(t, "2026-07-13T14:00:00Z")) {
			t.Errorf("the original occurrence (replaced by the override) should not appear")
		}
	}
	if !found {
		t.Errorf("override not found in results: %+v", out)
	}
}

// TestExpandOccurrences_PreservesTimezoneAcrossDST verifies a weekly event at
// 10:00 in America/New_York. It must stay at 10:00 across the US DST change on
// 2026-11-01. Its offset changes from -04:00 to -05:00, or from 14:00Z to
// 15:00Z. Converting Dtstart to UTC before expansion would keep a fixed offset.
// The wall-clock time would then shift by one hour after DST. This would
// violate RFC 5545, which requires local wall-clock recurrence.
func TestExpandOccurrences_PreservesTimezoneAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	start := time.Date(2026, 10, 5, 10, 0, 0, 0, loc) // Monday 10:00 NY wall clock

	// Simulate EXDATE;TZID=America/New_York:20261019T100000 after ical.go
	// resolves it. At this point, the value is an absolute UTC instant.
	// parseExDateProp performs the TZID-to-UTC conversion upstream.
	excludedWallClock := time.Date(2026, 10, 19, 10, 0, 0, 0, loc)

	master := Event{
		UID:        "uid-dst",
		Title:      "Weekly NY",
		StartTime:  start,
		EndTime:    start.Add(time.Hour),
		Recurrence: "FREQ=WEEKLY;COUNT=6",
		exDates:    []time.Time{excludedWallClock.UTC()},
	}

	rangeStart := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	rangeEnd := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	out, _, err := ExpandOccurrences(master, nil, rangeStart, rangeEnd, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// 6 weekly occurrences minus the October 19 EXDATE = 5.
	if len(out) != 5 {
		t.Fatalf("len = %d, want 5: %+v", len(out), out)
	}

	dstCutoff := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, occ := range out {
		if occ.StartTime.Equal(excludedWallClock.UTC()) {
			t.Errorf("excluded occurrence (EXDATE, Oct 19 10:00) is present: %v", occ.StartTime)
		}
		wallHour := occ.StartTime.In(loc).Hour()
		if wallHour != 10 {
			t.Errorf("occurrence %v: America/New_York wall clock hour = %d, want 10 (preserved across DST)", occ.StartTime, wallHour)
		}
		wantUTCHour := 14 // EDT (-04:00) before the DST change
		if !occ.StartTime.Before(dstCutoff) {
			wantUTCHour = 15 // EST (-05:00) after the DST change
		}
		if got := occ.StartTime.UTC().Hour(); got != wantUTCHour {
			t.Errorf("occurrence %v: UTC hour = %d, want %d (correct DST offset)", occ.StartTime, got, wantUTCHour)
		}
	}
}

func TestExpandOccurrences_PreservesNominalDurationAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name        string
		start       time.Time
		wantElapsed time.Duration
	}{
		{name: "spring forward", start: time.Date(2026, time.March, 28, 10, 0, 0, 0, loc), wantElapsed: 23 * time.Hour},
		{name: "fall back", start: time.Date(2026, time.October, 24, 10, 0, 0, 0, loc), wantElapsed: 25 * time.Hour},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			master := Event{
				UID: "nominal-duration", StartTime: test.start, EndTime: test.start.AddDate(0, 0, 1),
				Recurrence: "FREQ=DAILY;COUNT=2", hasNominalDuration: true, nominalDurationDays: 1,
			}
			out, _, err := ExpandOccurrences(master, nil, test.start, test.start.AddDate(0, 0, 3), 10)
			if err != nil || len(out) != 2 {
				t.Fatalf("out=%d err=%v", len(out), err)
			}
			if got := out[0].EndTime.Sub(out[0].StartTime); got != test.wantElapsed {
				t.Fatalf("elapsed duration = %v, want %v", got, test.wantElapsed)
			}
			if end := out[0].EndTime.In(loc); end.Hour() != 10 || end.Day() != test.start.Day()+1 {
				t.Fatalf("nominal end = %v, want next civil day at 10:00", end)
			}
		})
	}
}

func TestExpandOccurrences_AcceptsCaseInsensitiveRule(t *testing.T) {
	start := mustParse(t, "2026-01-01T09:00:00Z")
	master := Event{UID: "lowercase", StartTime: start, EndTime: start.Add(time.Hour), Recurrence: "freq=daily;count=2"}
	out, _, err := ExpandOccurrences(master, nil, start, start.AddDate(0, 0, 3), 10)
	if err != nil || len(out) != 2 {
		t.Fatalf("out=%d err=%v", len(out), err)
	}
}

// TestExpandOccurrences_IncludesOccurrenceOverlappingRangeStart verifies an
// overnight recurring occurrence from 22:00 to 02:00. Its instance starts the
// day before rangeStart and ends after rangeStart. The result must include it
// to match eventOverlaps behavior on the non-recurring path.
func TestExpandOccurrences_IncludesOccurrenceOverlappingRangeStart(t *testing.T) {
	master := Event{
		UID:        "uid-overnight",
		Title:      "Night shift",
		StartTime:  mustParse(t, "2026-07-06T22:00:00Z"), // Monday 22:00
		EndTime:    mustParse(t, "2026-07-07T02:00:00Z"), // Tuesday 02:00 (4h duration)
		Recurrence: "FREQ=WEEKLY;COUNT=4",
	}

	// The range starts after the July 6 occurrence begins but before it ends.
	// The occurrence crosses midnight and overlaps rangeStart, so include it.
	rangeStart := mustParse(t, "2026-07-07T01:00:00Z")
	rangeEnd := mustParse(t, "2026-08-10T00:00:00Z")

	out, _, err := ExpandOccurrences(master, nil, rangeStart, rangeEnd, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var found bool
	for _, ev := range out {
		if ev.StartTime.Equal(mustParse(t, "2026-07-06T22:00:00Z")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("occurrence overlapping the range start (Jul 6 22:00 to Jul 7 02:00) missing: %+v", out)
	}
}

func TestExpandOccurrences_InfiniteRRuleBoundedByRange(t *testing.T) {
	master := Event{
		UID:        "uid-infinite",
		Title:      "Endless",
		StartTime:  mustParse(t, "2026-01-01T09:00:00Z"),
		EndTime:    mustParse(t, "2026-01-01T09:30:00Z"),
		Recurrence: "FREQ=DAILY", // neither UNTIL nor COUNT
	}

	start := mustParse(t, "2026-07-01T00:00:00Z")
	end := mustParse(t, "2026-07-11T00:00:00Z") // 10 days
	out, _, err := ExpandOccurrences(master, nil, start, end, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 10 {
		t.Fatalf("len = %d, want 10 (bounded by the requested range)", len(out))
	}
}

func TestExpandOccurrences_MaxOccurrencesTruncates(t *testing.T) {
	master := Event{
		UID:        "uid-truncate",
		Title:      "Long daily",
		StartTime:  mustParse(t, "2026-01-01T09:00:00Z"),
		EndTime:    mustParse(t, "2026-01-01T09:30:00Z"),
		Recurrence: "FREQ=DAILY",
	}

	start := mustParse(t, "2026-01-01T00:00:00Z")
	end := mustParse(t, "2027-01-01T00:00:00Z") // 365 days
	out, truncated, err := ExpandOccurrences(master, nil, start, end, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 5 {
		t.Fatalf("len = %d, want 5 (truncated by maxOccurrences)", len(out))
	}
	if !truncated {
		t.Fatal("truncated = false, want true when maxOccurrences caps the series")
	}
}

func TestExpandOccurrences_CapExactAndCapPlusOne(t *testing.T) {
	start := mustParse(t, "2026-01-01T09:00:00Z")
	for _, tc := range []struct {
		name      string
		count     string
		truncated bool
	}{
		{name: "exact", count: "5", truncated: false},
		{name: "cap plus one", count: "6", truncated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master := Event{
				UID: "uid-cap", StartTime: start, EndTime: start.Add(time.Hour),
				Recurrence: "FREQ=DAILY;COUNT=" + tc.count,
			}
			out, truncated, err := ExpandOccurrences(master, nil, start, start.Add(30*24*time.Hour), 5)
			if err != nil {
				t.Fatal(err)
			}
			if len(out) != 5 || truncated != tc.truncated {
				t.Fatalf("len=%d truncated=%t, want len=5 truncated=%t", len(out), truncated, tc.truncated)
			}
		})
	}
}

func TestExpandOccurrences_PathologicalHighFrequencyFailsFast(t *testing.T) {
	tests := []struct {
		name       string
		start      time.Time
		rangeStart time.Time
		rangeEnd   time.Time
		rule       string
	}{
		{
			name: "secondly over 366 days", start: mustParse(t, "2026-01-01T00:00:00Z"),
			rangeStart: mustParse(t, "2026-01-01T00:00:00Z"), rangeEnd: mustParse(t, "2027-01-02T00:00:00Z"),
			rule: "FREQ=SECONDLY",
		},
		{
			name: "decades old minutely start", start: mustParse(t, "1970-01-01T00:00:00Z"),
			rangeStart: mustParse(t, "2026-01-01T00:00:00Z"), rangeEnd: mustParse(t, "2026-01-02T00:00:00Z"),
			rule: "FREQ=MINUTELY",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			master := Event{UID: "uid-fast", StartTime: tc.start, EndTime: tc.start.Add(time.Minute), Recurrence: tc.rule}
			// Count the work units instead of the wall time: the preflight
			// rejects the rule before the iterator debits a single advance.
			remaining := maxRecurrenceSearchWork
			_, _, err := expandOccurrencesContext(context.Background(), master, nil, tc.rangeStart, tc.rangeEnd, 5, &remaining)
			if typed := AsICloudError(err); typed == nil || typed.Code != CodePayloadTooLarge {
				t.Fatalf("error = %v, want payload_too_large", err)
			}
			if used := maxRecurrenceSearchWork - remaining; used != 0 {
				t.Fatalf("pathological recurrence used %d work units before the rejection, want 0", used)
			}
		})
	}
}

func TestExpandOccurrences_OldStartWithSmallCountIsBounded(t *testing.T) {
	start := mustParse(t, "1970-01-01T00:00:00Z")
	master := Event{
		UID: "uid-count", StartTime: start, EndTime: start.Add(time.Minute),
		Recurrence: "FREQ=SECONDLY;INTERVAL=1;COUNT=5",
	}
	rangeStart := mustParse(t, "2026-01-01T00:00:00Z")
	out, truncated, err := ExpandOccurrences(master, nil, rangeStart, rangeStart.Add(time.Hour), 5)
	if err != nil || len(out) != 0 || truncated {
		t.Fatalf("out=%v truncated=%t err=%v", out, truncated, err)
	}
	master.Recurrence = "FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR;COUNT=5"
	out, truncated, err = ExpandOccurrences(master, nil, rangeStart, rangeStart.Add(time.Hour), 5)
	if err != nil || len(out) != 0 || truncated {
		t.Fatalf("selector COUNT out=%v truncated=%t err=%v", out, truncated, err)
	}
}

func TestExpandOccurrences_ClampsCallerCap(t *testing.T) {
	start := mustParse(t, "2026-01-01T00:00:00Z")
	master := Event{
		UID: "uid-cap", StartTime: start, EndTime: start.Add(time.Minute),
		Recurrence: "FREQ=DAILY;COUNT=3000",
	}
	for _, limit := range []int{maxOccurrencesPerSeries + 1, int(^uint(0) >> 1)} {
		out, truncated, err := ExpandOccurrences(master, nil, start, start.AddDate(10, 0, 0), limit)
		if err != nil || len(out) != maxOccurrencesPerSeries || !truncated {
			t.Fatalf("limit=%d out=%d truncated=%t err=%v", limit, len(out), truncated, err)
		}
	}
}

func TestExpandOccurrencesContext_Cancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := mustParse(t, "2026-01-01T00:00:00Z")
	master := Event{UID: "uid-cancel", StartTime: start, EndTime: start.Add(time.Hour), Recurrence: "FREQ=DAILY"}
	_, _, err := ExpandOccurrencesContext(ctx, master, nil, start, start.Add(30*24*time.Hour), 10)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context cancellation", err)
	}
}

func TestExpandOccurrences_InvalidRRule(t *testing.T) {
	master := Event{
		UID:        "uid-invalid",
		StartTime:  mustParse(t, "2026-01-01T09:00:00Z"),
		EndTime:    mustParse(t, "2026-01-01T09:30:00Z"),
		Recurrence: "THIS-IS-NOT-A-VALID-RRULE",
	}

	_, _, err := ExpandOccurrences(master, nil, mustParse(t, "2026-01-01T00:00:00Z"), mustParse(t, "2026-02-01T00:00:00Z"), 0)
	if err == nil {
		t.Fatal("expected an invalid RRULE error")
	}
}

func TestParseICalDateTimeValue_Forms(t *testing.T) {
	// Date-only (8 chars): midnight UTC.
	got, err := parseICalDateTimeValue("20260710", "")
	if err != nil {
		t.Fatalf("date-only: %v", err)
	}
	want := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("date-only = %v, want %v", got, want)
	}
	// UTC date-time (trailing Z): parsed as UTC.
	got, err = parseICalDateTimeValue("20260706T090000Z", "")
	if err != nil {
		t.Fatalf("utc form: %v", err)
	}
	want = time.Date(2026, 7, 6, 9, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("utc form = %v, want %v", got, want)
	}
	// Local date-time with a TZID: parsed in that location, then .UTC().
	paris, perr := time.LoadLocation("Europe/Paris")
	if perr != nil {
		t.Fatalf("LoadLocation Europe/Paris: %v", perr)
	}
	got, err = parseICalDateTimeValue("20260706T180000", "Europe/Paris")
	if err != nil {
		t.Fatalf("tzid form: %v", err)
	}
	want = time.Date(2026, 7, 6, 18, 0, 0, 0, paris).UTC()
	if !got.Equal(want) {
		t.Errorf("tzid form = %v, want %v (Paris)", got, want)
	}
	// Local date-time without TZID: parsed as UTC.
	got, err = parseICalDateTimeValue("20260706T180000", "")
	if err != nil {
		t.Fatalf("no-tzid form: %v", err)
	}
	if !got.Equal(time.Date(2026, 7, 6, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("no-tzid form = %v, want 18:00Z", got)
	}
}

func TestParseExDateProp_MultipleCommaSeparated(t *testing.T) {
	prop := newIcalProp("20260713T180000Z,20260720T180000Z")
	dates, err := parseExDateProp(prop)
	if err != nil {
		t.Fatalf("parseExDateProp: %v", err)
	}
	if len(dates) != 2 {
		t.Fatalf("len = %d, want 2", len(dates))
	}
	if !dates[0].Equal(time.Date(2026, 7, 13, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("dates[0] = %v", dates[0])
	}
}

func newIcalProp(value string) *ical.Prop {
	p := ical.NewProp(ical.PropExceptionDates)
	p.Value = value
	return p
}
