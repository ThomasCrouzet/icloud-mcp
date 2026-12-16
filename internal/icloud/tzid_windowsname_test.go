package icloud

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	extcaldav "github.com/emersion/go-webdav/caldav"
)

// vtimezoneWEurope is the VTIMEZONE shape that Outlook and Exchange write for
// the Windows zone name W. Europe Standard Time.
const vtimezoneWEurope = "BEGIN:VTIMEZONE\r\n" +
	"TZID:W. Europe Standard Time\r\n" +
	"BEGIN:STANDARD\r\n" +
	"DTSTART:16010101T030000\r\n" +
	"TZOFFSETFROM:+0200\r\n" +
	"TZOFFSETTO:+0100\r\n" +
	"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=-1SU;BYMONTH=10\r\n" +
	"END:STANDARD\r\n" +
	"BEGIN:DAYLIGHT\r\n" +
	"DTSTART:16010101T020000\r\n" +
	"TZOFFSETFROM:+0100\r\n" +
	"TZOFFSETTO:+0200\r\n" +
	"RRULE:FREQ=YEARLY;INTERVAL=1;BYDAY=-1SU;BYMONTH=3\r\n" +
	"END:DAYLIGHT\r\n" +
	"END:VTIMEZONE\r\n"

// icsWindowsTZIDSeries is a daily series that crosses the 2027-03-28 spring
// change in Central Europe. 10:00 local is 09:00Z before and 08:00Z after.
const icsWindowsTZIDSeries = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	vtimezoneWEurope +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-win-series\r\n" +
	"SUMMARY:Synthetic series\r\n" +
	"DTSTART;TZID=W. Europe Standard Time:20270326T100000\r\n" +
	"DTEND;TZID=W. Europe Standard Time:20270326T110000\r\n" +
	"RRULE:FREQ=DAILY;COUNT=4\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// icsWindowsTZIDSingle starts before the 2027-10-31 autumn change and ends
// after it: 10:00 local is 08:00Z on the start day and 09:00Z on the end day.
const icsWindowsTZIDSingle = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	vtimezoneWEurope +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-win-single\r\n" +
	"SUMMARY:Synthetic retreat\r\n" +
	"DTSTART;TZID=W. Europe Standard Time:20271030T100000\r\n" +
	"DTEND;TZID=W. Europe Standard Time:20271101T100000\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// icsCustomTZIDSingleOffset uses a TZID that is neither IANA, Windows, nor a
// fixed-offset name. Its VTIMEZONE states one offset, +0530, in both
// observances. The series has one EXDATE and one moved occurrence.
const icsCustomTZIDSingleOffset = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	"BEGIN:VTIMEZONE\r\n" +
	"TZID:Customized Time Zone\r\n" +
	"BEGIN:STANDARD\r\n" +
	"DTSTART:16010101T000000\r\n" +
	"TZOFFSETFROM:+0530\r\n" +
	"TZOFFSETTO:+0530\r\n" +
	"END:STANDARD\r\n" +
	"BEGIN:DAYLIGHT\r\n" +
	"DTSTART:16010101T000000\r\n" +
	"TZOFFSETFROM:+0530\r\n" +
	"TZOFFSETTO:+0530\r\n" +
	"END:DAYLIGHT\r\n" +
	"END:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-custom-tz\r\n" +
	"SUMMARY:Synthetic standup\r\n" +
	"DTSTART;TZID=Customized Time Zone:20270115T100000\r\n" +
	"DTEND;TZID=Customized Time Zone:20270115T103000\r\n" +
	"RRULE:FREQ=DAILY;COUNT=3\r\n" +
	"EXDATE;TZID=Customized Time Zone:20270117T100000\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-custom-tz\r\n" +
	"SUMMARY:Synthetic standup moved\r\n" +
	"RECURRENCE-ID;TZID=Customized Time Zone:20270116T100000\r\n" +
	"DTSTART;TZID=Customized Time Zone:20270116T120000\r\n" +
	"DTEND;TZID=Customized Time Zone:20270116T123000\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// icsUnknownTZID builds an object whose only TZID is unknown. vtimezone is
// the VTIMEZONE text, or empty for none.
func icsUnknownTZID(vtimezone string) string {
	return "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		vtimezone +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-unknown-tz\r\n" +
		"SUMMARY:Synthetic meeting\r\n" +
		"DTSTART;TZID=Customized Time Zone:20270115T100000\r\n" +
		"DTEND;TZID=Customized Time Zone:20270115T110000\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
}

func searchStarts(t *testing.T, ics, uid string, start, end time.Time) []Event {
	t.Helper()
	m := newMockCalDAV(t)
	m.calendarsBody = defaultCalendarsBody()
	m.objects[uid] = mockObject{path: testHomeCalendar + uid + ".ics", ics: ics, getIcs: ics}
	res, err := m.client().SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	if err != nil {
		t.Fatalf("SearchEvents() error: %v", err)
	}
	events := res.Events
	sort.Slice(events, func(i, j int) bool { return events[i].StartTime.Before(events[j].StartTime) })
	return events
}

// A Windows zone name resolves through the CLDR table, so a series keeps its
// wall clock across the spring DST change.
func TestWindowsTZID_SeriesAcrossSpringDST(t *testing.T) {
	events := searchStarts(t, icsWindowsTZIDSeries, "uid-win-series",
		time.Date(2027, 3, 25, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC))
	want := []time.Time{
		time.Date(2027, 3, 26, 9, 0, 0, 0, time.UTC),
		time.Date(2027, 3, 27, 9, 0, 0, 0, time.UTC),
		time.Date(2027, 3, 28, 8, 0, 0, 0, time.UTC),
		time.Date(2027, 3, 29, 8, 0, 0, 0, time.UTC),
	}
	if len(events) != len(want) {
		t.Fatalf("events = %d, want %d: %+v", len(events), len(want), events)
	}
	for i, ev := range events {
		if !ev.StartTime.Equal(want[i]) {
			t.Errorf("occurrence %d StartTime = %v, want %v", i, ev.StartTime.UTC(), want[i])
		}
		if end := want[i].Add(time.Hour); !ev.EndTime.Equal(end) {
			t.Errorf("occurrence %d EndTime = %v, want %v", i, ev.EndTime.UTC(), end)
		}
		if ev.Timezone != "W. Europe Standard Time" {
			t.Errorf("occurrence %d Timezone = %q, want the TZID as written", i, ev.Timezone)
		}
	}
}

// One event that starts before and ends after the autumn DST change gets the
// summer offset on DTSTART and the winter offset on DTEND, on search and get.
func TestWindowsTZID_SingleAcrossAutumnDST(t *testing.T) {
	wantStart := time.Date(2027, 10, 30, 8, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2027, 11, 1, 9, 0, 0, 0, time.UTC)
	events := searchStarts(t, icsWindowsTZIDSingle, "uid-win-single",
		time.Date(2027, 10, 29, 0, 0, 0, 0, time.UTC), time.Date(2027, 11, 2, 0, 0, 0, 0, time.UTC))
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(events), events)
	}
	if !events[0].StartTime.Equal(wantStart) || !events[0].EndTime.Equal(wantEnd) {
		t.Fatalf("search = %v..%v, want %v..%v", events[0].StartTime.UTC(), events[0].EndTime.UTC(), wantStart, wantEnd)
	}

	m := newMockCalDAV(t)
	m.objects["uid-win-single"] = mockObject{path: testHomeCalendar + "uid-win-single.ics", ics: icsWindowsTZIDSingle, getIcs: icsWindowsTZIDSingle}
	detail, err := m.client().GetEvent(context.Background(), testHomeCalendar, "uid-win-single")
	if err != nil {
		t.Fatalf("GetEvent() error: %v", err)
	}
	if !detail.StartTime.Equal(wantStart) || !detail.EndTime.Equal(wantEnd) {
		t.Fatalf("get = %v..%v, want %v..%v", detail.StartTime.UTC(), detail.EndTime.UTC(), wantStart, wantEnd)
	}
}

// An unknown TZID with a single-offset VTIMEZONE takes the offset from that
// component, for DTSTART, DTEND, EXDATE, and RECURRENCE-ID.
func TestUnknownTZID_SingleOffsetVTimezone(t *testing.T) {
	events := searchStarts(t, icsCustomTZIDSingleOffset, "uid-custom-tz",
		time.Date(2027, 1, 14, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 19, 0, 0, 0, 0, time.UTC))
	want := []time.Time{
		time.Date(2027, 1, 15, 4, 30, 0, 0, time.UTC), // 10:00 +0530
		time.Date(2027, 1, 16, 6, 30, 0, 0, time.UTC), // moved to 12:00 +0530
	}
	if len(events) != len(want) {
		t.Fatalf("events = %d, want %d (EXDATE must remove 2027-01-17): %+v", len(events), len(want), events)
	}
	for i, ev := range events {
		if !ev.StartTime.Equal(want[i]) {
			t.Errorf("occurrence %d StartTime = %v, want %v", i, ev.StartTime.UTC(), want[i])
		}
		if end := want[i].Add(30 * time.Minute); !ev.EndTime.Equal(end) {
			t.Errorf("occurrence %d EndTime = %v, want %v", i, ev.EndTime.UTC(), end)
		}
	}
	if events[1].Title != "Synthetic standup moved" {
		t.Errorf("occurrence 1 Title = %q, want the override", events[1].Title)
	}
}

// An unknown TZID without a usable VTIMEZONE keeps the error from before the
// fallback: the read fails closed instead of guessing an offset.
func TestUnknownTZID_WithoutUsableVTimezoneFails(t *testing.T) {
	for _, tc := range []struct {
		name      string
		vtimezone string
	}{
		{"no VTIMEZONE", ""},
		{"VTIMEZONE with a DST rule", strings.ReplaceAll(vtimezoneWEurope, "W. Europe Standard Time", "Customized Time Zone")},
		{"VTIMEZONE for another TZID", strings.ReplaceAll(vtimezoneWEurope, "W. Europe Standard Time", "Other Zone")},
		{"VTIMEZONE without observance", "BEGIN:VTIMEZONE\r\nTZID:Customized Time Zone\r\nEND:VTIMEZONE\r\n"},
		{"VTIMEZONE with differing TZOFFSETFROM", "BEGIN:VTIMEZONE\r\n" +
			"TZID:Customized Time Zone\r\n" +
			"BEGIN:STANDARD\r\n" +
			"DTSTART:19700101T000000\r\n" +
			"TZOFFSETFROM:+0100\r\n" +
			"TZOFFSETTO:+0200\r\n" +
			"END:STANDARD\r\n" +
			"END:VTIMEZONE\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMockCalDAV(t)
			m.calendarsBody = defaultCalendarsBody()
			ics := icsUnknownTZID(tc.vtimezone)
			m.objects["uid-unknown-tz"] = mockObject{path: testHomeCalendar + "uid-unknown-tz.ics", ics: ics}
			_, err := m.client().SearchEvents(context.Background(), testHomeCalendar,
				time.Date(2027, 1, 14, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC), nil)
			requireICloudCode(t, err, CodeProtocolError)
			if typed := AsICloudError(err); typed.Message != "Calendar event start time is invalid" {
				t.Fatalf("message = %q, want the start time error", typed.Message)
			}
		})
	}
}

// Every IANA target of the CLDR table must load, or a Windows name would
// resolve to an error at read time.
func TestWindowsZoneTable(t *testing.T) {
	if len(windowsZoneToIANA) < 130 {
		t.Fatalf("table has %d entries, want the full CLDR 001 set", len(windowsZoneToIANA))
	}
	for windows, iana := range windowsZoneToIANA {
		if _, err := time.LoadLocation(iana); err != nil {
			t.Errorf("%q maps to %q, which does not load: %v", windows, iana, err)
		}
	}
	for _, tc := range []struct{ windows, iana string }{
		{"W. Europe Standard Time", "Europe/Berlin"},
		{"Romance Standard Time", "Europe/Paris"},
		{"Eastern Standard Time", "America/New_York"},
		{"Pacific Standard Time", "America/Los_Angeles"},
		{"India Standard Time", "Asia/Calcutta"},
		{"UTC-02", "Etc/GMT+2"},
	} {
		loc, err := objectZones(nil).load(tc.windows)
		if err != nil {
			t.Errorf("load(%q) error: %v", tc.windows, err)
			continue
		}
		if loc.String() != tc.iana {
			t.Errorf("load(%q) = %q, want %q", tc.windows, loc.String(), tc.iana)
		}
	}
	if _, err := objectZones(nil).load("Customized Time Zone"); err == nil {
		t.Error("load(Customized Time Zone): want error without an object VTIMEZONE")
	}
	// Writes keep the strict resolver: a Windows name is not an IANA zone.
	if _, err := loadEventLocation("W. Europe Standard Time"); err == nil {
		t.Error("loadEventLocation accepted a Windows zone name")
	}
}

// Write validation is unchanged: a new event still needs an IANA zone.
func TestWindowsTZID_NewEventStillNeedsIANA(t *testing.T) {
	start := time.Date(2027, 3, 26, 9, 0, 0, 0, time.UTC)
	res := ValidateEventInput(&EventInput{Title: "x", StartTime: start, EndTime: start.Add(time.Hour), Timezone: "W. Europe Standard Time"}, time.UTC)
	if res.OK {
		t.Fatal("ValidateEventInput accepted a Windows zone name for a new event")
	}
}

// FuzzParseCalendarObject decodes and parses one remote object, then expands
// it. Seeds cover Windows, custom single-offset, and unknown TZIDs.
func FuzzParseCalendarObject(f *testing.F) {
	f.Add(icsWindowsTZIDSeries)
	f.Add(icsWindowsTZIDSingle)
	f.Add(icsCustomTZIDSingleOffset)
	f.Add(icsUnknownTZID(""))
	f.Add(icsUnknownTZID(strings.ReplaceAll(vtimezoneWEurope, "W. Europe Standard Time", "Customized Time Zone")))
	f.Fuzz(func(t *testing.T, ics string) {
		cal, err := decodeRemoteCalendar(bytes.NewReader([]byte(ics)))
		if err != nil {
			return
		}
		master, overrides, err := parseCalendarObject(&extcaldav.CalendarObject{Path: testHomeCalendar + "fuzz.ics", Data: cal})
		if err != nil {
			return
		}
		start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		evs, _, err := ExpandOccurrences(*master, overrides, start, start.AddDate(1, 0, 0), 100)
		if err == nil && len(evs) > 100 {
			t.Fatalf("expanded %d > cap", len(evs))
		}
	})
}
