package icloud

import (
	"errors"
	"strings"
	"testing"

	"github.com/emersion/go-ical"
)

// These fixtures characterize what the calendar decode path accepts. They run
// against the go-ical version of go.mod, so they record a dependency behavior
// change when that version moves.

const icsDecodeOrdinary = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:decode-ordinary-1\r\n" +
	"SUMMARY:Ordinary event\r\n" +
	"DTSTART:20270115T100000Z\r\n" +
	"DTEND:20270115T110000Z\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// icsDecodeFolded continues the DESCRIPTION value on physical lines that
// start with one space, as RFC 5545 section 3.1 allows.
const icsDecodeFolded = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:decode-folded-1\r\n" +
	"SUMMARY:Folded event\r\n" +
	"DESCRIPTION:The quick brown fox jumps over the lazy dog and keeps \r\n" +
	" running through the forest while the hunter walks behind the trees \r\n" +
	" and whistles a tune.\r\n" +
	"DTSTART:20270115T100000Z\r\n" +
	"DTEND:20270115T110000Z\r\n" +
	"DTSTAMP:20261201T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

// icsDecodeHistorical is a past event whose VTIMEZONE carries the historical
// daylight and standard transitions of its zone.
const icsDecodeHistorical = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//test//EN\r\n" +
	"BEGIN:VTIMEZONE\r\n" +
	"TZID:Europe/Paris\r\n" +
	"BEGIN:DAYLIGHT\r\n" +
	"DTSTART:19700329T020000\r\n" +
	"RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU\r\n" +
	"TZOFFSETFROM:+0100\r\n" +
	"TZOFFSETTO:+0200\r\n" +
	"TZNAME:CEST\r\n" +
	"END:DAYLIGHT\r\n" +
	"BEGIN:STANDARD\r\n" +
	"DTSTART:19701025T030000\r\n" +
	"RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU\r\n" +
	"TZOFFSETFROM:+0200\r\n" +
	"TZOFFSETTO:+0100\r\n" +
	"TZNAME:CET\r\n" +
	"END:STANDARD\r\n" +
	"END:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:decode-historical-1\r\n" +
	"SUMMARY:Historical event\r\n" +
	"DTSTART;TZID=Europe/Paris:19990715T100000\r\n" +
	"DTEND;TZID=Europe/Paris:19990715T110000\r\n" +
	"DTSTAMP:19990701T000000Z\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func decodeFixtureEvent(t *testing.T, body string) *ical.Component {
	t.Helper()
	cal, err := decodeRemoteCalendar(strings.NewReader(body))
	if err != nil {
		t.Fatalf("decodeRemoteCalendar() error: %v", err)
	}
	for _, child := range cal.Children {
		if child.Name == "VEVENT" {
			return child
		}
	}
	t.Fatalf("no VEVENT in the decoded calendar: %+v", cal.Component)
	return nil
}

func TestDecodeRemoteCalendarObjectFixtures(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) {
		event := decodeFixtureEvent(t, icsDecodeOrdinary)
		if got := event.Props.Get("UID"); got == nil || got.Value != "decode-ordinary-1" {
			t.Fatalf("UID prop = %+v", got)
		}
		if got := event.Props.Get("SUMMARY"); got == nil || got.Value != "Ordinary event" {
			t.Fatalf("SUMMARY prop = %+v", got)
		}
	})
	t.Run("folded", func(t *testing.T) {
		event := decodeFixtureEvent(t, icsDecodeFolded)
		want := "The quick brown fox jumps over the lazy dog and keeps" +
			" running through the forest while the hunter walks behind the trees" +
			" and whistles a tune."
		if got := event.Props.Get("DESCRIPTION"); got == nil || got.Value != want {
			t.Fatalf("DESCRIPTION prop = %+v, want %q", got, want)
		}
	})
	t.Run("historical", func(t *testing.T) {
		event := decodeFixtureEvent(t, icsDecodeHistorical)
		start := event.Props.Get("DTSTART")
		if start == nil || start.Value != "19990715T100000" {
			t.Fatalf("DTSTART prop = %+v", start)
		}
		if got := start.Params["TZID"]; len(got) != 1 || got[0] != "Europe/Paris" {
			t.Fatalf("DTSTART TZID param = %v, want [Europe/Paris]", got)
		}
	})
}

func TestDecodeRemoteCalendarDeepNestingRefusedBeforeDecoder(t *testing.T) {
	// More than 1000 nested components. The project preflight refuses the
	// object at its own component-depth budget long before the go-ical decoder
	// runs, so the refusal is identical on every go-ical version.
	body := "BEGIN:VCALENDAR\r\n" +
		strings.Repeat("BEGIN:X-NESTED\r\n", 1001) +
		strings.Repeat("END:X-NESTED\r\n", 1001) +
		"END:VCALENDAR\r\n"
	_, err := decodeRemoteCalendar(strings.NewReader(body))
	requireICloudCode(t, err, CodePayloadTooLarge)
	var icloudErr *Error
	if !errors.As(err, &icloudErr) || icloudErr.Message != "Calendar event data exceeded its component-depth limit" {
		t.Fatalf("deep nesting refusal = %v", err)
	}
}

func TestICalDecoderComponentDepthLimitCharacterization(t *testing.T) {
	// Direct decode against go-ical, without the project preflight, to pin the
	// decoder's own nesting budget. decodeRemoteCalendar never reaches the
	// decoder with this depth, as the test above shows.
	nested := func(depth int) string {
		return "BEGIN:VCALENDAR\r\n" +
			strings.Repeat("BEGIN:X-NESTED\r\n", depth) +
			strings.Repeat("END:X-NESTED\r\n", depth) +
			"END:VCALENDAR\r\n"
	}
	if _, err := ical.NewDecoder(strings.NewReader(nested(1000))).Decode(); err != nil {
		t.Fatalf("1000 nested components rejected by the decoder: %v", err)
	}
	_, err := ical.NewDecoder(strings.NewReader(nested(1001))).Decode()
	if err == nil || !strings.Contains(err.Error(), "exceeded max component depth") {
		t.Fatalf("1001 nested components: decoder error = %v, want the component depth limit", err)
	}
}
