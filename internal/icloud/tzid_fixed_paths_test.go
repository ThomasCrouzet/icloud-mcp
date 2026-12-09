package icloud

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// icsFixedOffsetRecurring is a daily series in a fixed-offset TZID with one
// detached override, matching the shape Apple Calendar writes for events
// found in Mail. The override moves the 2027-01-17 slot from 10:00 to 12:00.
const icsFixedOffsetRecurring = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	"BEGIN:VTIMEZONE\r\n" +
	"TZID:GMT+0200\r\n" +
	"BEGIN:STANDARD\r\n" +
	"DTSTART:18000101T020000\r\n" +
	"RDATE:18000101T020000\r\n" +
	"TZOFFSETFROM:+0200\r\n" +
	"TZOFFSETTO:+0200\r\n" +
	"TZNAME:GMT+2\r\n" +
	"END:STANDARD\r\n" +
	"END:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-fixed-rec\r\n" +
	"SUMMARY:Fixed recurring\r\n" +
	"DTSTART;TZID=GMT+0200:20270115T100000\r\n" +
	"DTEND;TZID=GMT+0200:20270115T110000\r\n" +
	"RRULE:FREQ=DAILY;COUNT=5\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-fixed-rec\r\n" +
	"RECURRENCE-ID;TZID=GMT+0200:20270117T100000\r\n" +
	"DTSTART;TZID=GMT+0200:20270117T120000\r\n" +
	"DTEND;TZID=GMT+0200:20270117T130000\r\n" +
	"SUMMARY:Moved slot\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func fixedOffsetRecurringMock(t *testing.T) (*mockCalDAV, string) {
	t.Helper()
	m := newMockCalDAV(t)
	path := testHomeCalendar + "uid-fixed-rec.ics"
	m.objects["uid-fixed-rec"] = mockObject{path: path, ics: icsFixedOffsetRecurring, getIcs: icsFixedOffsetRecurring}
	return m, path
}

// A start-only occurrence update on a fixed-offset series must keep the
// master duration: DTEND moves with DTSTART instead of disappearing.
func TestFixedOffsetTZID_OccurrenceStartOnlyKeepsDuration(t *testing.T) {
	m, _ := fixedOffsetRecurringMock(t)
	c := m.client()

	newStart := time.Date(2027, 1, 16, 10, 0, 0, 0, time.UTC) // 12:00 GMT+0200
	recID := time.Date(2027, 1, 16, 8, 0, 0, 0, time.UTC)     // 10:00 GMT+0200
	err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-fixed-rec", &EventUpdate{
		StartTime:    &newStart,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	})
	if err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("puts = %d, want 1", len(m.puts))
	}
	body := m.puts[0].body
	if !strings.Contains(body, "DTSTART;TZID=GMT+0200:20270116T120000") {
		t.Fatalf("override start not moved:\n%s", body)
	}
	if !strings.Contains(body, "DTEND;TZID=GMT+0200:20270116T130000") {
		t.Fatalf("override end did not keep the original duration:\n%s", body)
	}
}

// An explicit end before the start on a fixed-offset series must fail the
// post-merge check instead of silently writing an inverted interval.
func TestFixedOffsetTZID_SeriesEndBeforeStartRejected(t *testing.T) {
	m := newMockCalDAV(t)
	m.objects["uid-fixed-1"] = mockObject{path: testHomeCalendar + "uid-fixed-1.ics", ics: icsFixedOffsetTZID, getIcs: icsFixedOffsetTZID}
	c := m.client()

	start := time.Date(2027, 1, 17, 10, 0, 0, 0, time.UTC) // 12:00 GMT+0200
	end := time.Date(2027, 1, 17, 9, 0, 0, 0, time.UTC)    // 03:00 GMT-0600, before start
	err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-fixed-1", &EventUpdate{
		StartTime: &start,
		EndTime:   &end,
	})
	if err == nil || !strings.Contains(err.Error(), "end must be after start") {
		t.Fatalf("UpdateEvent error = %v, want end-before-start rejection", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("puts = %d, want 0 after rejected update", len(m.puts))
	}
}

// The same end-before-start check on an occurrence override must also read
// fixed-offset TZIDs.
func TestFixedOffsetTZID_OccurrenceEndBeforeStartRejected(t *testing.T) {
	m, _ := fixedOffsetRecurringMock(t)
	c := m.client()

	start := time.Date(2027, 1, 16, 10, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 16, 9, 0, 0, 0, time.UTC)
	recID := time.Date(2027, 1, 16, 8, 0, 0, 0, time.UTC)
	err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-fixed-rec", &EventUpdate{
		StartTime:    &start,
		EndTime:      &end,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	})
	if err == nil || !strings.Contains(err.Error(), "end must be after start") {
		t.Fatalf("UpdateEvent error = %v, want end-before-start rejection", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("puts = %d, want 0 after rejected update", len(m.puts))
	}
}

// A recurring master plus an override whose RECURRENCE-ID carries the same
// fixed-offset TZID must read and expand, including the moved slot.
func TestFixedOffsetTZID_RecurringOverrideReadsInSearch(t *testing.T) {
	m, _ := fixedOffsetRecurringMock(t)
	c := m.client()

	start := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 20, 0, 0, 0, 0, time.UTC)
	res, err := c.SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	if err != nil {
		t.Fatalf("SearchEvents: %v", err)
	}
	if len(res.Events) != 5 {
		t.Fatalf("events = %d, want 5: %+v", len(res.Events), res.Events)
	}
	got := make(map[int64]bool, len(res.Events))
	for _, ev := range res.Events {
		got[ev.StartTime.UTC().Unix()] = ev.IsOverride
	}
	for _, tc := range []struct {
		start    time.Time
		override bool
	}{
		{time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC), false},
		{time.Date(2027, 1, 16, 8, 0, 0, 0, time.UTC), false},
		{time.Date(2027, 1, 17, 10, 0, 0, 0, time.UTC), true},
		{time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC), false},
		{time.Date(2027, 1, 19, 8, 0, 0, 0, time.UTC), false},
	} {
		isOverride, ok := got[tc.start.Unix()]
		if !ok {
			t.Errorf("missing occurrence at %v", tc.start)
			continue
		}
		if isOverride != tc.override {
			t.Errorf("occurrence %v override = %v, want %v", tc.start, isOverride, tc.override)
		}
	}
}

// A title update on the moved occurrence must update the existing override,
// not append a duplicate RECURRENCE-ID VEVENT.
func TestFixedOffsetTZID_UpdateOccurrenceTargetsExistingOverride(t *testing.T) {
	m, _ := fixedOffsetRecurringMock(t)
	c := m.client()

	title := "Renamed slot"
	recID := time.Date(2027, 1, 17, 8, 0, 0, 0, time.UTC)
	err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-fixed-rec", &EventUpdate{
		Title:        &title,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	})
	if err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("puts = %d, want 1", len(m.puts))
	}
	body := m.puts[0].body
	if n := strings.Count(body, "RECURRENCE-ID;TZID=GMT+0200:20270117T100000"); n != 1 {
		t.Fatalf("RECURRENCE-ID count = %d, want 1 (duplicate override created):\n%s", n, body)
	}
	if !strings.Contains(body, "SUMMARY:Renamed slot") {
		t.Fatalf("override title not updated:\n%s", body)
	}
	if !strings.Contains(body, "DTSTART;TZID=GMT+0200:20270117T120000") {
		t.Fatalf("override start changed unexpectedly:\n%s", body)
	}
}

// Deleting one occurrence must drop the matching fixed-offset override and
// still add the EXDATE.
func TestFixedOffsetTZID_DeleteOccurrenceDropsMatchingOverride(t *testing.T) {
	m, _ := fixedOffsetRecurringMock(t)
	c := m.client()

	recID := time.Date(2027, 1, 17, 8, 0, 0, 0, time.UTC)
	if _, err := c.DeleteEvent(context.Background(), testHomeCalendar, "uid-fixed-rec", &DeleteOptions{
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	}); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("puts = %d, want 1", len(m.puts))
	}
	body := m.puts[0].body
	if strings.Contains(body, "RECURRENCE-ID;TZID=GMT+0200:20270117T100000") {
		t.Fatalf("matching override was not dropped:\n%s", body)
	}
	if !strings.Contains(body, "EXDATE;TZID=GMT+0200:20270117T100000") {
		t.Fatalf("EXDATE missing:\n%s", body)
	}
}

// An absolute alarm trigger that carries a fixed-offset TZID must resolve to
// an instant.
func TestFixedOffsetTZID_AlarmTriggerAbsolute(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-alarm\r\n" +
		"SUMMARY:Alarm\r\n" +
		"DTSTART;TZID=GMT+0200:20270115T100000\r\n" +
		"DTEND;TZID=GMT+0200:20270115T110000\r\n" +
		"BEGIN:VALARM\r\n" +
		"ACTION:DISPLAY\r\n" +
		"TRIGGER;VALUE=DATE-TIME;TZID=GMT+0200:20270115T090000\r\n" +
		"DESCRIPTION:Reminder\r\n" +
		"END:VALARM\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	cal, err := ical.NewDecoder(strings.NewReader(body)).Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	alarms := parseAlarms(cal)
	if len(alarms) != 1 {
		t.Fatalf("alarms = %d, want 1", len(alarms))
	}
	if alarms[0].TriggerType != "date-time" {
		t.Fatalf("trigger type = %q, want date-time", alarms[0].TriggerType)
	}
	if alarms[0].AbsoluteAt != "2027-01-15T07:00:00Z" {
		t.Fatalf("absolute = %q, want 2027-01-15T07:00:00Z", alarms[0].AbsoluteAt)
	}
}

// The fixed-offset name is trusted, but a VTIMEZONE with the same TZID must
// not contradict it. The error code is part of the contract: callers handle a
// protocol_error, not a generic validation failure.
func TestValidateFixedOffsetTimezones_RejectsMismatch(t *testing.T) {
	body := strings.Replace(icsFixedOffsetTZID, "TZOFFSETTO:+0200", "TZOFFSETTO:+0300", 1)
	cal, err := ical.NewDecoder(strings.NewReader(body)).Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	err = validateFixedOffsetTimezones(cal)
	if err == nil {
		t.Fatal("mismatched VTIMEZONE offset accepted, want error")
	}
	ie := AsICloudError(err)
	if ie == nil {
		t.Fatalf("error = %v, want an iCloud error", err)
	}
	if ie.Code != CodeProtocolError {
		t.Fatalf("error code = %q, want %q", ie.Code, CodeProtocolError)
	}
}

func TestValidateFixedOffsetTimezones_AcceptsMatch(t *testing.T) {
	cal, err := ical.NewDecoder(strings.NewReader(icsFixedOffsetTZID)).Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := validateFixedOffsetTimezones(cal); err != nil {
		t.Fatalf("matching VTIMEZONE rejected: %v", err)
	}
}

// icsUnreferencedMismatch carries an IANA-only event and a VTIMEZONE whose
// fixed-offset name contradicts TZOFFSETTO. No date in the object uses the
// GMT+0200 TZID, so the zone is dormant data.
const icsUnreferencedMismatch = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	"BEGIN:VTIMEZONE\r\n" +
	"TZID:GMT+0200\r\n" +
	"BEGIN:STANDARD\r\n" +
	"DTSTART:18000101T020000\r\n" +
	"TZOFFSETFROM:+0300\r\n" +
	"TZOFFSETTO:+0300\r\n" +
	"END:STANDARD\r\n" +
	"END:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-iana-only\r\n" +
	"SUMMARY:IANA only\r\n" +
	"DTSTART;TZID=Europe/Paris:20270115T100000\r\n" +
	"DTEND;TZID=Europe/Paris:20270115T110000\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// An unused fixed-offset VTIMEZONE must not fail the object. The whole
// SearchEvents result and the single-event get both stay readable, because no
// date references the contradictory zone.
func TestFixedOffsetTZID_UnusedMismatchIsIgnored(t *testing.T) {
	m := newMockCalDAV(t)
	m.objects["uid-iana-only"] = mockObject{path: testHomeCalendar + "uid-iana-only.ics", ics: icsUnreferencedMismatch, getIcs: icsUnreferencedMismatch}
	c := m.client()

	start := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC)
	res, err := c.SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	if err != nil {
		t.Fatalf("SearchEvents: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(res.Events), res.Events)
	}
	if want := time.Date(2027, 1, 15, 9, 0, 0, 0, time.UTC); !res.Events[0].StartTime.Equal(want) {
		t.Errorf("StartTime = %v, want %v", res.Events[0].StartTime, want)
	}

	detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-iana-only")
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if detail.UID != "uid-iana-only" {
		t.Errorf("UID = %q, want uid-iana-only", detail.UID)
	}
}

// A VTIMEZONE that a date in the object uses must still match. The failure is
// fail-closed for the whole search: one bad object aborts SearchEvents with
// protocol_error instead of silently returning the other objects.
func TestFixedOffsetTZID_UsedMismatchFailsWholeSearch(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VTIMEZONE\r\n" +
		"TZID:GMT+0200\r\n" +
		"BEGIN:STANDARD\r\n" +
		"DTSTART:18000101T020000\r\n" +
		"TZOFFSETFROM:+0300\r\n" +
		"TZOFFSETTO:+0300\r\n" +
		"END:STANDARD\r\n" +
		"END:VTIMEZONE\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-used-mismatch\r\n" +
		"SUMMARY:Used mismatch\r\n" +
		"DTSTART;TZID=GMT+0200:20270115T100000\r\n" +
		"DTEND;TZID=GMT+0200:20270115T110000\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	m := newMockCalDAV(t)
	m.objects["uid-used-mismatch"] = mockObject{path: testHomeCalendar + "uid-used-mismatch.ics", ics: body, getIcs: body}
	c := m.client()

	start := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC)
	_, err := c.SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	ie := AsICloudError(err)
	if ie == nil {
		t.Fatalf("SearchEvents error = %v, want an iCloud error", err)
	}
	if ie.Code != CodeProtocolError {
		t.Fatalf("SearchEvents error code = %q, want %q", ie.Code, CodeProtocolError)
	}

	_, gerr := c.GetEvent(context.Background(), testHomeCalendar, "uid-used-mismatch")
	gie := AsICloudError(gerr)
	if gie == nil {
		t.Fatalf("GetEvent error = %v, want an iCloud error", gerr)
	}
	if gie.Code != CodeProtocolError {
		t.Fatalf("GetEvent error code = %q, want %q", gie.Code, CodeProtocolError)
	}
}

// A fixed-offset VTIMEZONE that only a nested VALARM TRIGGER uses is also
// checked against its TZOFFSETTO.
func TestFixedOffsetTZID_TriggerOnlyMismatchIsRefused(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VTIMEZONE\r\n" +
		"TZID:GMT+0200\r\n" +
		"BEGIN:STANDARD\r\n" +
		"DTSTART:18000101T020000\r\n" +
		"TZOFFSETFROM:+0300\r\n" +
		"TZOFFSETTO:+0300\r\n" +
		"END:STANDARD\r\n" +
		"END:VTIMEZONE\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-trigger-mismatch\r\n" +
		"SUMMARY:Trigger mismatch\r\n" +
		"DTSTART:20270115T080000Z\r\n" +
		"DTEND:20270115T090000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"BEGIN:VALARM\r\n" +
		"ACTION:DISPLAY\r\n" +
		"DESCRIPTION:Reminder\r\n" +
		"TRIGGER;VALUE=DATE-TIME;TZID=GMT+0200:20270115T090000\r\n" +
		"END:VALARM\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	m := newMockCalDAV(t)
	m.objects["uid-trigger-mismatch"] = mockObject{path: testHomeCalendar + "uid-trigger-mismatch.ics", ics: body, getIcs: body}
	c := m.client()

	_, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-trigger-mismatch")
	ie := AsICloudError(err)
	if ie == nil || ie.Code != CodeProtocolError {
		t.Fatalf("GetEvent error = %v, want %q", err, CodeProtocolError)
	}
}
