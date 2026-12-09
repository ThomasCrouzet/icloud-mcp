package icloud

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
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

// The largest real UTC offset is +14:00. A name of GMT+1401 through GMT+1459
// states a larger offset and must not resolve.
func TestParseFixedOffsetTZID_Bounds(t *testing.T) {
	for _, tc := range []struct {
		tzid     string
		wantOK   bool
		wantSecs int
	}{
		{"GMT+1400", true, 14 * 3600},
		{"UTC+14:00", true, 14 * 3600},
		{"GMT-1400", true, -14 * 3600},
		{"GMT+1401", false, 0},
		{"GMT+1430", false, 0},
		{"GMT+1459", false, 0},
		{"GMT-1401", false, 0},
		{"GMT+1500", false, 0},
	} {
		secs, ok := parseFixedOffsetTZID(tc.tzid)
		if ok != tc.wantOK || secs != tc.wantSecs {
			t.Errorf("parseFixedOffsetTZID(%q) = (%d, %v), want (%d, %v)", tc.tzid, secs, ok, tc.wantSecs, tc.wantOK)
		}
	}
	if _, err := loadEventLocation("GMT+1401"); err == nil {
		t.Error("loadEventLocation(GMT+1401): want error")
	}
}

// Apple can quote a TZID parameter when its value contains a colon, as in
// TZID="UTC-03:00". The decoder must unquote it, expansion must resolve it,
// and a write must quote it again.
func TestFixedOffsetTZID_QuotedColonForm(t *testing.T) {
	body := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VTIMEZONE\r\n" +
		"TZID:UTC-03:00\r\n" +
		"BEGIN:STANDARD\r\n" +
		"DTSTART:18000101T020000\r\n" +
		"RDATE:18000101T020000\r\n" +
		"TZOFFSETFROM:-0300\r\n" +
		"TZOFFSETTO:-0300\r\n" +
		"TZNAME:UTC-3\r\n" +
		"END:STANDARD\r\n" +
		"END:VTIMEZONE\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-quoted\r\n" +
		"SUMMARY:Quoted TZID\r\n" +
		"DTSTART;TZID=\"UTC-03:00\":20270115T100000\r\n" +
		"DTEND;TZID=\"UTC-03:00\":20270115T110000\r\n" +
		"RRULE:FREQ=DAILY;COUNT=2\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	cal, err := ical.NewDecoder(strings.NewReader(body)).Decode()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	var startProp *ical.Prop
	for _, child := range cal.Children {
		if child.Name == ical.CompEvent {
			startProp = child.Props.Get(ical.PropDateTimeStart)
			break
		}
	}
	if startProp == nil {
		t.Fatal("decoded event has no DTSTART")
	}
	if got := startProp.Params.Get(ical.ParamTimezoneID); got != "UTC-03:00" {
		t.Fatalf("decoded TZID = %q, want %q", got, "UTC-03:00")
	}
	start, err := propInstant(startProp)
	if err != nil {
		t.Fatalf("propInstant: %v", err)
	}
	if want := time.Date(2027, 1, 15, 13, 0, 0, 0, time.UTC); !start.Equal(want) {
		t.Fatalf("start = %v, want %v", start, want)
	}

	m := newMockCalDAV(t)
	m.objects["uid-quoted"] = mockObject{path: testHomeCalendar + "uid-quoted.ics", ics: body, getIcs: body}
	c := m.client()
	res, err := c.SearchEvents(context.Background(), testHomeCalendar,
		time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 17, 0, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatalf("SearchEvents: %v", err)
	}
	if len(res.Events) != 2 {
		t.Fatalf("events = %d, want 2: %+v", len(res.Events), res.Events)
	}
	for i, want := range []time.Time{
		time.Date(2027, 1, 15, 13, 0, 0, 0, time.UTC),
		time.Date(2027, 1, 16, 13, 0, 0, 0, time.UTC),
	} {
		if !res.Events[i].StartTime.Equal(want) {
			t.Errorf("event %d start = %v, want %v", i, res.Events[i].StartTime, want)
		}
	}

	title := "Renamed quoted"
	if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-quoted", &EventUpdate{Title: &title}); err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("puts = %d, want 1", len(m.puts))
	}
	if !strings.Contains(m.puts[0].body, `TZID="UTC-03:00"`) {
		t.Fatalf("PUT body lost the quoted TZID form:\n%s", m.puts[0].body)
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
