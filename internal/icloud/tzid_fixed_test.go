package icloud

import (
	"context"
	"strings"
	"testing"
	"time"
)

// icsFixedOffsetTZID mimics Apple Mail "found in apps" events: TZIDs such as
// GMT+0200 with a matching single fixed-offset VTIMEZONE in the same object.
const icsFixedOffsetTZID = "BEGIN:VCALENDAR\r\n" +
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
	"BEGIN:VTIMEZONE\r\n" +
	"TZID:GMT-0600\r\n" +
	"BEGIN:STANDARD\r\n" +
	"DTSTART:18000101T020000\r\n" +
	"RDATE:18000101T020000\r\n" +
	"TZOFFSETFROM:-0600\r\n" +
	"TZOFFSETTO:-0600\r\n" +
	"TZNAME:GMT-6\r\n" +
	"END:STANDARD\r\n" +
	"END:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:uid-fixed-1\r\n" +
	"SUMMARY:Sample flight\r\n" +
	"DTSTART;TZID=GMT+0200:20270115T100000\r\n" +
	"DTEND;TZID=GMT-0600:20270115T140000\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func TestFixedOffsetTZID_SearchEvents(t *testing.T) {
	m := newMockCalDAV(t)
	m.calendarsBody = defaultCalendarsBody()
	m.objects["uid-fixed-1"] = mockObject{path: testHomeCalendar + "uid-fixed-1.ics", ics: icsFixedOffsetTZID}
	c := m.client()

	start := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC)
	res, err := c.SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	if err != nil {
		t.Fatalf("SearchEvents() error: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("events = %d, want 1: %+v", len(res.Events), res.Events)
	}
	ev := res.Events[0]
	if want := time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC); !ev.StartTime.Equal(want) {
		t.Errorf("StartTime = %v, want %v", ev.StartTime, want)
	}
	if want := time.Date(2027, 1, 15, 20, 0, 0, 0, time.UTC); !ev.EndTime.Equal(want) {
		t.Errorf("EndTime = %v, want %v", ev.EndTime, want)
	}
}

func TestFixedOffsetTZID_UpdateTitleKeepsTimes(t *testing.T) {
	m := newMockCalDAV(t)
	objPath := testHomeCalendar + "uid-fixed-1.ics"
	m.objects["uid-fixed-1"] = mockObject{path: objPath, ics: icsFixedOffsetTZID, getIcs: icsFixedOffsetTZID}
	c := m.client()

	title := "Sample flight (renamed)"
	if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-fixed-1", &EventUpdate{Title: &title}); err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("puts = %d, want 1", len(m.puts))
	}
	body := m.puts[0].body
	for _, want := range []string{
		"DTSTART;TZID=GMT+0200:20270115T100000",
		"DTEND;TZID=GMT-0600:20270115T140000",
		"TZID:GMT+0200",
		"TZID:GMT-0600",
		"TZOFFSETTO:+0200",
		"TZOFFSETTO:-0600",
		"SUMMARY:" + title,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("PUT body missing %q:\n%s", want, body)
		}
	}
}

func TestLoadEventLocation(t *testing.T) {
	for _, tc := range []struct {
		tzid   string
		offset int
	}{
		{"GMT+0530", 19800},
		{"UTC-03:00", -10800},
		{"GMT+0200", 7200},
		{"GMT-0600", -21600},
	} {
		loc, err := loadEventLocation(tc.tzid)
		if err != nil {
			t.Errorf("loadEventLocation(%q) error: %v", tc.tzid, err)
			continue
		}
		_, off := time.Date(2027, 1, 15, 12, 0, 0, 0, loc).Zone()
		if off != tc.offset {
			t.Errorf("loadEventLocation(%q) offset = %d, want %d", tc.tzid, off, tc.offset)
		}
	}
	if _, err := loadEventLocation("GMT+2500"); err == nil {
		t.Error("GMT+2500: want error")
	}
	if _, err := loadEventLocation("Foo/Bar"); err == nil {
		t.Error("Foo/Bar: want error")
	}
	loc, err := loadEventLocation("Europe/Paris")
	if err != nil || loc.String() != "Europe/Paris" {
		t.Errorf("Europe/Paris = %v, %v", loc, err)
	}
}
