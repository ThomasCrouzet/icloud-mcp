package icloud

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	extcaldav "github.com/emersion/go-webdav/caldav"
)

// The fixtures in this file are the stored shapes that the live iCloud CalDAV
// probe of 2026-12-04 recorded. iCloud stored each VEVENT byte-identical to the
// request after unfolding. See
// docs/research/0004-icloud-recurrence-probe-20261204.md and
// docs/decisions/0004-rdate-thisandfuture-live-evidence.md.
//
// The probe sent CALSCALE, DTSTAMP, and a minimal Europe/Paris VTIMEZONE for
// the zoned cases. iCloud replaced that VTIMEZONE with a historical definition
// that carries X-LIC-LOCATION and RDATE lines. The VTIMEZONE below is a
// shortened form of the stored definition. It keeps the stored lines that this
// research depends on: TZID, X-LIC-LOCATION, and one RDATE in each
// sub-component. It uses 1970 sub-components instead of the stored ones from
// 1891, and it precedes the VEVENT, while the stored object places it after.
const liveProbeCalendarHead = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
	"PRODID:-//icloud-mcp research//134//EN\r\nCALSCALE:GREGORIAN\r\n"

const liveProbeICloudParisTimezone = "BEGIN:VTIMEZONE\r\nTZID:Europe/Paris\r\n" +
	"X-LIC-LOCATION:Europe/Paris\r\n" +
	"BEGIN:DAYLIGHT\r\nTZOFFSETFROM:+0100\r\nTZOFFSETTO:+0200\r\nTZNAME:CEST\r\n" +
	"DTSTART:19700329T020000\r\nRRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU\r\n" +
	"RDATE:20270328T020000\r\nEND:DAYLIGHT\r\n" +
	"BEGIN:STANDARD\r\nTZOFFSETFROM:+0200\r\nTZOFFSETTO:+0100\r\nTZNAME:CET\r\n" +
	"DTSTART:19701025T030000\r\nRRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU\r\n" +
	"RDATE:20271031T030000\r\nEND:STANDARD\r\n" +
	"END:VTIMEZONE\r\n"

const liveProbeRDateRejection = "unsupported RDATE recurrence data"

const liveProbeRangedRejection = "unsupported ranged recurrence data"

func liveProbeEvent(uid string, lines ...string) string {
	return "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20261204T120000Z\r\n" +
		strings.Join(lines, "\r\n") + "\r\nEND:VEVENT\r\n"
}

type liveProbeFixture struct {
	name string
	uid  string
	body string
	want string
}

// liveProbeFixtures returns the nine stored shapes of the probe. Row R1 and row
// T1 keep the iCloud VTIMEZONE because the probe stored it with those objects.
func liveProbeFixtures() []liveProbeFixture {
	return []liveProbeFixture{
		{
			name: "R1 weekday series with a TZID RDATE after the RRULE span",
			uid:  "R1",
			body: liveProbeCalendarHead + liveProbeICloudParisTimezone +
				liveProbeEvent("R1",
					"DTSTART;TZID=Europe/Paris:20270315T100000",
					"DTEND;TZID=Europe/Paris:20270315T110000",
					"SUMMARY:icloud-mcp-test R1",
					"RRULE:FREQ=WEEKLY;COUNT=4",
					"RDATE;TZID=Europe/Paris:20270330T150000,20270401T090000",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "R2 all-day series with a DATE RDATE",
			uid:  "R2",
			body: liveProbeCalendarHead +
				liveProbeEvent("R2",
					"DTSTART;VALUE=DATE:20270310",
					"DTEND;VALUE=DATE:20270311",
					"SUMMARY:icloud-mcp-test R2",
					"RRULE:FREQ=WEEKLY;COUNT=3",
					"RDATE;VALUE=DATE:20270312,20270318",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "R3 PERIOD RDATE with an explicit end and a duration",
			uid:  "R3",
			body: liveProbeCalendarHead +
				liveProbeEvent("R3",
					"DTSTART:20270310T090000Z",
					"DTEND:20270310T100000Z",
					"SUMMARY:icloud-mcp-test R3",
					"RDATE;VALUE=PERIOD:20270312T090000Z/20270312T120000Z,20270314T090000Z/PT30M",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "R4 duplicate RDATE with an EXDATE",
			uid:  "R4",
			body: liveProbeCalendarHead +
				liveProbeEvent("R4",
					"DTSTART:20270310T090000Z",
					"DTEND:20270310T100000Z",
					"SUMMARY:icloud-mcp-test R4",
					"RRULE:FREQ=DAILY;COUNT=5",
					"RDATE:20270311T090000Z,20270320T090000Z,20270321T090000Z",
					"EXDATE:20270320T090000Z",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "R5 RDATE-only series with two properties",
			uid:  "R5",
			body: liveProbeCalendarHead +
				liveProbeEvent("R5",
					"DTSTART:20270310T090000Z",
					"DTEND:20270310T100000Z",
					"SUMMARY:icloud-mcp-test R5",
					"RDATE:20270312T090000Z",
					"RDATE:20270315T090000Z",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "R6 RDATE instance moved by an override",
			uid:  "R6",
			body: liveProbeCalendarHead +
				liveProbeEvent("R6",
					"DTSTART:20270310T090000Z",
					"DTEND:20270310T100000Z",
					"SUMMARY:icloud-mcp-test R6",
					"RDATE:20270312T090000Z",
				) +
				liveProbeEvent("R6",
					"RECURRENCE-ID:20270312T090000Z",
					"DTSTART:20270312T140000Z",
					"DTEND:20270312T150000Z",
					"SUMMARY:icloud-mcp-test R6 moved",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "T1 ranged override that shifts later instances across DST",
			uid:  "T1",
			body: liveProbeCalendarHead + liveProbeICloudParisTimezone +
				liveProbeEvent("T1",
					"DTSTART;TZID=Europe/Paris:20270320T100000",
					"DTEND;TZID=Europe/Paris:20270320T110000",
					"SUMMARY:icloud-mcp-test T1",
					"RRULE:FREQ=DAILY;COUNT=12",
				) +
				liveProbeEvent("T1",
					"RECURRENCE-ID;TZID=Europe/Paris;RANGE=THISANDFUTURE:20270325T100000",
					"DTSTART;TZID=Europe/Paris:20270325T140000",
					"DTEND;TZID=Europe/Paris:20270325T150000",
					"SUMMARY:icloud-mcp-test T1 future",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRangedRejection,
		},
		{
			name: "T2 all-day ranged override",
			uid:  "T2",
			body: liveProbeCalendarHead +
				liveProbeEvent("T2",
					"DTSTART;VALUE=DATE:20270320",
					"DTEND;VALUE=DATE:20270321",
					"SUMMARY:icloud-mcp-test T2",
					"RRULE:FREQ=DAILY;COUNT=6",
				) +
				liveProbeEvent("T2",
					"RECURRENCE-ID;VALUE=DATE;RANGE=THISANDFUTURE:20270323",
					"DTSTART;VALUE=DATE:20270323",
					"DTEND;VALUE=DATE:20270324",
					"SUMMARY:icloud-mcp-test T2 future",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRangedRejection,
		},
		{
			name: "T3 ranged override with a later single override",
			uid:  "T3",
			body: liveProbeCalendarHead +
				liveProbeEvent("T3",
					"DTSTART:20270320T090000Z",
					"DTEND:20270320T100000Z",
					"SUMMARY:icloud-mcp-test T3",
					"RRULE:FREQ=DAILY;COUNT=10",
				) +
				liveProbeEvent("T3",
					"RECURRENCE-ID;RANGE=THISANDFUTURE:20270323T090000Z",
					"DTSTART:20270323T110000Z",
					"DTEND:20270323T120000Z",
					"SUMMARY:icloud-mcp-test T3 future",
				) +
				liveProbeEvent("T3",
					"RECURRENCE-ID:20270326T090000Z",
					"DTSTART:20270326T150000Z",
					"DTEND:20270326T160000Z",
					"SUMMARY:icloud-mcp-test T3 single",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRangedRejection,
		},
	}
}

func liveProbeParse(t *testing.T, body string) (*Event, []Event, error) {
	t.Helper()
	cal, err := decodeRemoteCalendar(strings.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	return parseCalendarObject(&extcaldav.CalendarObject{Data: cal})
}

// liveProbeMock serves one stored shape under its probe UID and tracks the
// ETag, so a test can prove that no PUT or DELETE left the client.
func liveProbeMock(t *testing.T, uid, body string) (*mockCalDAV, string) {
	t.Helper()
	path := testHomeCalendar + uid + ".ics"
	m := newMockCalDAV(t)
	m.objects[uid] = mockObject{path: path, ics: body}
	m.etags[path] = `"probe-v1"`
	return m, path
}

// liveProbeRequireRejection asserts the documented error code and the exact
// rejection class, so an incidental failure cannot hide a missing check.
func liveProbeRequireRejection(t *testing.T, err error, want string) {
	t.Helper()
	requireICloudCode(t, err, CodeProtocolError)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

// liveProbeUnchanged asserts that no write reached the server and that the
// stored object and its ETag are byte-identical to the probe shape.
func liveProbeUnchanged(t *testing.T, m *mockCalDAV, uid, path, body string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("puts = %d, want 0", len(m.puts))
	}
	if len(m.deletes) != 0 {
		t.Fatalf("deletes = %d, want 0", len(m.deletes))
	}
	object, ok := m.objects[uid]
	if !ok {
		t.Fatalf("object %s was removed", uid)
	}
	if object.ics != body {
		t.Errorf("stored object changed: %q", object.ics)
	}
	if got := m.etags[path]; got != `"probe-v1"` {
		t.Errorf("ETag = %q, want the probe ETag", got)
	}
}

// TestLiveProbe20261204UnsupportedShapesFailClosed rejects every stored shape
// of the probe before any event field is exposed. The whole object is refused,
// so no partial occurrence list can result.
func TestLiveProbe20261204UnsupportedShapesFailClosed(t *testing.T) {
	for _, fixture := range liveProbeFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			master, overrides, err := liveProbeParse(t, fixture.body)
			liveProbeRequireRejection(t, err, fixture.want)
			if master != nil || len(overrides) != 0 {
				t.Fatalf("master = %+v, overrides = %d, want no partial result", master, len(overrides))
			}
		})
	}
}

// TestLiveProbe20261204ReadPathsFailClosed covers search and get. iCloud
// returns these objects, so a read must refuse them instead of reporting a
// shorter or shifted list of instances.
func TestLiveProbe20261204ReadPathsFailClosed(t *testing.T) {
	start := time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, time.May, 1, 0, 0, 0, 0, time.UTC)
	for _, fixture := range liveProbeFixtures() {
		t.Run(fixture.name+"/search", func(t *testing.T) {
			m, _ := liveProbeMock(t, fixture.uid, fixture.body)
			result, err := m.client().SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
			liveProbeRequireRejection(t, err, fixture.want)
			if len(result.Events) != 0 {
				t.Fatalf("events = %d, want a failed search with no rows", len(result.Events))
			}
			if result.TruncatedByExpansion {
				t.Error("failed search reported truncation")
			}
		})
		t.Run(fixture.name+"/get", func(t *testing.T) {
			m, _ := liveProbeMock(t, fixture.uid, fixture.body)
			detail, err := m.client().GetEvent(context.Background(), testHomeCalendar, fixture.uid)
			liveProbeRequireRejection(t, err, fixture.want)
			if detail != nil {
				t.Fatalf("detail = %+v, want no partial event", detail)
			}
		})
	}
}

// TestLiveProbe20261204WritePathsFailClosed covers update and delete, for the
// series and for one occurrence. Each call must stop before the PUT or DELETE
// and must not rewrite or drop the stored object.
func TestLiveProbe20261204WritePathsFailClosed(t *testing.T) {
	recID := time.Date(2027, time.March, 10, 9, 0, 0, 0, time.UTC)
	for _, fixture := range liveProbeFixtures() {
		title := "renamed"
		t.Run(fixture.name+"/update-series", func(t *testing.T) {
			m, path := liveProbeMock(t, fixture.uid, fixture.body)
			err := m.client().UpdateEvent(context.Background(), testHomeCalendar, fixture.uid, &EventUpdate{
				Title:       &title,
				IfMatchETag: `"probe-v1"`,
			})
			liveProbeRequireRejection(t, err, fixture.want)
			liveProbeUnchanged(t, m, fixture.uid, path, fixture.body)
		})
		t.Run(fixture.name+"/update-occurrence", func(t *testing.T) {
			m, path := liveProbeMock(t, fixture.uid, fixture.body)
			err := m.client().UpdateEvent(context.Background(), testHomeCalendar, fixture.uid, &EventUpdate{
				Title:        &title,
				Scope:        ScopeOccurrence,
				RecurrenceID: &recID,
				IfMatchETag:  `"probe-v1"`,
			})
			liveProbeRequireRejection(t, err, fixture.want)
			liveProbeUnchanged(t, m, fixture.uid, path, fixture.body)
		})
		t.Run(fixture.name+"/delete-series", func(t *testing.T) {
			m, path := liveProbeMock(t, fixture.uid, fixture.body)
			_, err := m.client().DeleteEvent(context.Background(), testHomeCalendar, fixture.uid, &DeleteOptions{
				IfMatchETag: `"probe-v1"`,
			})
			liveProbeRequireRejection(t, err, fixture.want)
			liveProbeUnchanged(t, m, fixture.uid, path, fixture.body)
		})
		t.Run(fixture.name+"/delete-occurrence", func(t *testing.T) {
			m, path := liveProbeMock(t, fixture.uid, fixture.body)
			_, err := m.client().DeleteEvent(context.Background(), testHomeCalendar, fixture.uid, &DeleteOptions{
				Scope:        ScopeOccurrence,
				RecurrenceID: &recID,
				IfMatchETag:  `"probe-v1"`,
			})
			liveProbeRequireRejection(t, err, fixture.want)
			liveProbeUnchanged(t, m, fixture.uid, path, fixture.body)
		})
	}
}

// TestLiveProbe20261204OccurrenceCapNeverHidesRejection pins the interaction
// with the 2,000 occurrence cap. The control series alone exceeds the cap and
// reports truncation. Adding one RDATE, or one ranged override, rejects the
// object instead of returning a capped subset of its instances.
func TestLiveProbe20261204OccurrenceCapNeverHidesRejection(t *testing.T) {
	master := liveProbeEvent("cap",
		"DTSTART:20270310T090000Z",
		"DTEND:20270310T100000Z",
		"SUMMARY:icloud-mcp-test cap",
		"RRULE:FREQ=DAILY;COUNT=2500",
	)
	rangeStart := time.Date(2027, time.March, 10, 0, 0, 0, 0, time.UTC)
	rangeEnd := time.Date(2035, time.January, 1, 0, 0, 0, 0, time.UTC)

	control := liveProbeCalendarHead + master + "END:VCALENDAR\r\n"
	controlMaster, controlOverrides, err := liveProbeParse(t, control)
	if err != nil {
		t.Fatalf("control parse: %v", err)
	}
	events, truncated, err := ExpandOccurrences(*controlMaster, controlOverrides, rangeStart, rangeEnd, 0)
	if err != nil {
		t.Fatalf("control expansion: %v", err)
	}
	if !truncated {
		t.Fatal("control series did not reach the occurrence cap")
	}
	if len(events) == 0 || len(events) > maxOccurrencesPerSeries+1 {
		t.Fatalf("control events = %d, want at least one row and at most one row beyond the cap", len(events))
	}

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "RDATE above the cap",
			body: liveProbeCalendarHead + strings.Replace(control, "RRULE:FREQ=DAILY;COUNT=2500\r\n",
				"RRULE:FREQ=DAILY;COUNT=2500\r\nRDATE:20270311T090000Z\r\n", 1) + "END:VCALENDAR\r\n",
			want: liveProbeRDateRejection,
		},
		{
			name: "ranged override above the cap",
			body: liveProbeCalendarHead + master +
				liveProbeEvent("cap",
					"RECURRENCE-ID;RANGE=THISANDFUTURE:20270311T090000Z",
					"DTSTART:20270311T110000Z",
					"DTEND:20270311T120000Z",
					"SUMMARY:icloud-mcp-test cap future",
				) + "END:VCALENDAR\r\n",
			want: liveProbeRangedRejection,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			master, overrides, err := liveProbeParse(t, test.body)
			liveProbeRequireRejection(t, err, test.want)
			if master != nil || len(overrides) != 0 {
				t.Fatalf("master = %+v, overrides = %d, want no capped subset", master, len(overrides))
			}
		})
	}
}

// TestLiveProbe20261204StoredTimezoneRDATEIsAccepted proves that the RDATE
// lines iCloud adds to every stored VTIMEZONE are not mistaken for an
// unsupported VEVENT recurrence set. RFC 5545 section 3.6.5 allows RDATE inside
// a STANDARD or DAYLIGHT sub-component, and iCloud writes it for a historical
// definition.
func TestLiveProbe20261204StoredTimezoneRDATEIsAccepted(t *testing.T) {
	body := liveProbeCalendarHead + liveProbeICloudParisTimezone +
		liveProbeEvent("tz",
			"DTSTART;TZID=Europe/Paris:20270329T100000",
			"DTEND;TZID=Europe/Paris:20270329T110000",
			"SUMMARY:icloud-mcp-test VTIMEZONE",
			"RRULE:FREQ=WEEKLY;COUNT=3",
		) + "END:VCALENDAR\r\n"

	cal, err := decodeRemoteCalendar(strings.NewReader(body))
	if err != nil {
		t.Fatalf("decodeRemoteCalendar: %v", err)
	}
	if err := validateRemoteCalendar(cal); err != nil {
		t.Fatalf("stored VTIMEZONE RDATE caused a rejection: %v", err)
	}

	master, overrides, err := liveProbeParse(t, body)
	if err != nil {
		t.Fatalf("parseCalendarObject: %v", err)
	}
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	events, truncated, err := ExpandOccurrences(*master, overrides,
		time.Date(2027, time.March, 20, 0, 0, 0, 0, time.UTC),
		time.Date(2027, time.May, 1, 0, 0, 0, 0, time.UTC), 0)
	if err != nil {
		t.Fatalf("ExpandOccurrences: %v", err)
	}
	if truncated {
		t.Fatal("unexpected recurrence truncation")
	}
	if len(events) != 3 {
		t.Fatalf("events = %d, want 3", len(events))
	}
	for i, event := range events {
		if got := event.StartTime.In(paris).Hour(); got != 10 {
			t.Errorf("event %d Paris wall hour = %d, want 10", i, got)
		}
		if _, offset := event.StartTime.In(paris).Zone(); offset != 2*60*60 {
			t.Errorf("event %d offset = %d, want +02:00 after the spring change", i, offset)
		}
	}
}

// TestLiveProbe20261204StoredTimezoneSurvivesSeriesUpdate proves that a full
// object re-PUT keeps the stored historical VTIMEZONE. A series update must not
// drop X-LIC-LOCATION or the RDATE lines that iCloud wrote.
func TestLiveProbe20261204StoredTimezoneSurvivesSeriesUpdate(t *testing.T) {
	uid := "tz-update"
	body := liveProbeCalendarHead + liveProbeICloudParisTimezone +
		liveProbeEvent(uid,
			"DTSTART;TZID=Europe/Paris:20270329T100000",
			"DTEND;TZID=Europe/Paris:20270329T110000",
			"SUMMARY:icloud-mcp-test VTIMEZONE update",
			"RRULE:FREQ=WEEKLY;COUNT=3",
		) + "END:VCALENDAR\r\n"
	m, _ := liveProbeMock(t, uid, body)

	title := "Timezone kept"
	if err := m.client().UpdateEvent(context.Background(), testHomeCalendar, uid, &EventUpdate{
		Title:       &title,
		IfMatchETag: `"probe-v1"`,
	}); err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}

	m.mu.Lock()
	if len(m.puts) != 1 {
		m.mu.Unlock()
		t.Fatalf("puts = %d, want 1", len(m.puts))
	}
	put := m.puts[0]
	m.mu.Unlock()

	cal, err := ical.NewDecoder(strings.NewReader(put.body)).Decode()
	if err != nil {
		t.Fatalf("decode PUT body: %v", err)
	}
	var timezones int
	for _, child := range cal.Children {
		if child.Name != ical.CompTimezone {
			continue
		}
		timezones++
		if got := child.Props.Get(ical.PropTimezoneID); got == nil || got.Value != "Europe/Paris" {
			t.Errorf("VTIMEZONE TZID = %+v, want Europe/Paris", got)
		}
		if got := child.Props.Get("X-LIC-LOCATION"); got == nil || got.Value != "Europe/Paris" {
			t.Errorf("VTIMEZONE X-LIC-LOCATION = %+v, want Europe/Paris", got)
		}
		for _, sub := range child.Children {
			if len(sub.Props[ical.PropRecurrenceDates]) == 0 {
				t.Errorf("%s sub-component lost its RDATE", sub.Name)
			}
		}
	}
	if timezones != 1 {
		t.Fatalf("VTIMEZONE components = %d, want 1", timezones)
	}
}
