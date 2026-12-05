package icloud

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// recordedEventWithAlarms mirrors the stored text the live probe read back:
// two VALARMs (a START-relative DISPLAY alarm and an absolute DISPLAY alarm), a
// folded X-APPLE-STRUCTURED-LOCATION, TRANSP, URL, and
// X-APPLE-TRAVEL-DURATION. No raw evidence string is copied into the
// repository; the shape is synthetic.
const recordedEventWithAlarms = "BEGIN:VCALENDAR\r\n" +
	"VERSION:2.0\r\n" +
	"PRODID:-//synthetic fixture//caldav//EN\r\n" +
	"CALSCALE:GREGORIAN\r\n" +
	"BEGIN:VEVENT\r\n" +
	"UID:fixture-extended\r\n" +
	"DTSTAMP:20261205T172809Z\r\n" +
	"DTSTART;TZID=Europe/Paris:20270310T090000\r\n" +
	"DTEND;TZID=Europe/Paris:20270310T100000\r\n" +
	"SUMMARY:Fixture extended event\r\n" +
	"LOCATION:Fixture pin\r\n" +
	"URL:https://example.invalid/fixture/extended\r\n" +
	"X-APPLE-STRUCTURED-LOCATION;VALUE=URI;X-ADDRESS=Fixture address;X-APPLE-R\r\n" +
	" ADIUS=141.2;X-TITLE=Fixture pin:geo:48.858370,2.294481\r\n" +
	"CATEGORIES:fixture\r\n" +
	"TRANSP:TRANSPARENT\r\n" +
	"X-APPLE-TRAVEL-ADVISORY-BEHAVIOR:AUTOMATIC\r\n" +
	"X-APPLE-TRAVEL-DURATION;VALUE=DURATION:PT30M\r\n" +
	"BEGIN:VALARM\r\n" +
	"ACTION:DISPLAY\r\n" +
	"DESCRIPTION:Fixture relative alarm\r\n" +
	"TRIGGER:-PT15M\r\n" +
	"END:VALARM\r\n" +
	"BEGIN:VALARM\r\n" +
	"ACTION:DISPLAY\r\n" +
	"DESCRIPTION:Fixture absolute alarm\r\n" +
	"TRIGGER;VALUE=DATE-TIME:20270310T070000Z\r\n" +
	"END:VALARM\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func decodeFixture(t *testing.T, text string) *ical.Calendar {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(text)).Decode()
	if err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return cal
}

// TestParseAlarmsReadsRecordedShape proves the reader understands the two
// trigger forms the probe stored.
func TestParseAlarmsReadsRecordedShape(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	alarms := parseAlarms(cal)
	if len(alarms) != 2 {
		t.Fatalf("alarms = %d, want 2", len(alarms))
	}
	if alarms[0].Action != "DISPLAY" || alarms[0].TriggerType != "duration" ||
		alarms[0].RelatedTo != "START" || alarms[0].MinutesBefore != 15 || alarms[0].Warning != "" {
		t.Fatalf("first alarm = %#v", alarms[0])
	}
	if alarms[0].Description != "Fixture relative alarm" {
		t.Fatalf("first alarm description = %q", alarms[0].Description)
	}
	if alarms[1].TriggerType != "date-time" || alarms[1].AbsoluteAt != "2027-03-10T07:00:00Z" || alarms[1].Warning != "" {
		t.Fatalf("second alarm = %#v", alarms[1])
	}
}

// TestParseAlarmsReadsAfterEndTrigger keeps the positive, END-related form.
func TestParseAlarmsReadsAfterEndTrigger(t *testing.T) {
	text := strings.Replace(recordedEventWithAlarms, "TRIGGER:-PT15M", "TRIGGER;RELATED=END:PT30M", 1)
	alarms := parseAlarms(decodeFixture(t, text))
	if len(alarms) != 2 {
		t.Fatalf("alarms = %d, want 2", len(alarms))
	}
	if alarms[0].MinutesAfter != 30 || alarms[0].MinutesBefore != 0 || alarms[0].RelatedTo != "END" || alarms[0].Warning != "" {
		t.Fatalf("alarm = %#v", alarms[0])
	}
}

// TestParseAlarmsMarksUnsupportedShapes keeps an unknown trigger visible but
// flagged instead of silently dropped.
func TestParseAlarmsMarksUnsupportedShapes(t *testing.T) {
	text := strings.Replace(recordedEventWithAlarms, "TRIGGER:-PT15M", "TRIGGER:PT1M;", 1)
	alarms := parseAlarms(decodeFixture(t, text))
	if len(alarms) == 0 || alarms[0].Warning != "unsupported_alarm_trigger" {
		t.Fatalf("alarm = %#v", alarms)
	}
}

// TestBuildEventCalendarWritesMeasuredAlarmForms covers the three written
// shapes: before the start, after the end, and an absolute instant.
func TestBuildEventCalendarWritesMeasuredAlarmForms(t *testing.T) {
	start := time.Date(2027, 3, 10, 9, 0, 0, 0, time.UTC)
	absolute := time.Date(2027, 3, 10, 7, 0, 0, 0, time.UTC)
	ne := &NewEvent{
		Title: "Fixture", StartTime: start, EndTime: start.Add(time.Hour),
		Alarms: []AlarmSpec{
			{Trigger: "-PT15M"},
			{Trigger: "PT30M", RelatedTo: "END", Description: "Travel"},
			{Trigger: absolute.Format("20060102T150405Z")},
		},
	}
	cal, buildErr := buildEventCalendar("uid-alarms", ne)
	if buildErr != nil {
		t.Fatalf("buildEventCalendar: %v", buildErr)
	}
	var encoded bytes.Buffer
	if err := ical.NewEncoder(&encoded).Encode(cal); err != nil {
		t.Fatalf("encode: %v", err)
	}
	text := encoded.String()
	for _, want := range []string{
		"BEGIN:VALARM",
		"ACTION:DISPLAY",
		"TRIGGER:-PT15M",
		"RELATED=END",
		"TRIGGER;VALUE=DATE-TIME:20270310T070000Z",
		"DESCRIPTION:Travel",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("encoded calendar omits %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "ACTION:EMAIL") || strings.Contains(text, "ACTION:AUDIO") {
		t.Fatalf("action is not DISPLAY:\n%s", text)
	}
	alarms := parseAlarms(cal)
	if len(alarms) != 3 {
		t.Fatalf("round trip alarms = %d, want 3", len(alarms))
	}
	if alarms[0].MinutesBefore != 15 || alarms[1].MinutesAfter != 30 || alarms[1].RelatedTo != "END" {
		t.Fatalf("round trip alarms = %#v", alarms)
	}
	if alarms[2].AbsoluteAt != "2027-03-10T07:00:00Z" {
		t.Fatalf("absolute alarm = %#v", alarms[2])
	}
}

// TestValidateAlarmSpecsRefusals covers every bound of the alarm surface.
func TestValidateAlarmSpecsRefusals(t *testing.T) {
	tooMany := make([]AlarmSpec, MaxAlarms+1)
	for i := range tooMany {
		tooMany[i] = AlarmSpec{Trigger: fmt.Sprintf("-PT%dM", 5+i)}
	}
	for _, test := range []struct {
		name  string
		specs []AlarmSpec
	}{
		{"too many", tooMany},
		{"missing trigger", []AlarmSpec{{}}},
		{"zero duration", []AlarmSpec{{Trigger: "PT0M"}}},
		{"sub-minute duration", []AlarmSpec{{Trigger: "-PT30S"}}},
		{"duration over the cap", []AlarmSpec{{Trigger: fmt.Sprintf("-PT%dM", maxAlarmMinutes+1)}}},
		{"bad related", []AlarmSpec{{Trigger: "-PT5M", RelatedTo: "SIDEWAYS"}}},
		{"bad absolute", []AlarmSpec{{Trigger: "tomorrow"}}},
		{"non-UTC absolute", []AlarmSpec{{Trigger: "2027-03-10T07:00:00Z"}}},
		{"control character trigger", []AlarmSpec{{Trigger: "-PT5M\n"}}},
		{"control character description", []AlarmSpec{{Trigger: "-PT5M", Description: "a\x00b"}}},
		{"long description", []AlarmSpec{{Trigger: "-PT5M", Description: strings.Repeat("d", maxAlarmDescriptionBytes+1)}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateAlarmSpecs(test.specs); err == nil {
				t.Fatal("alarm spec was accepted")
			}
		})
	}
	if err := ValidateAlarmSpecs([]AlarmSpec{{Trigger: "-PT15M"}, {Trigger: "PT5M", RelatedTo: "start"}, {Trigger: "20270310T070000Z"}, {Disable: true}}); err != nil {
		t.Fatalf("valid specs refused: %v", err)
	}
}

// TestParseStructuredLocationReadsRecordedShape uses the folded stored line, so
// unfolding is part of the contract.
func TestParseStructuredLocationReadsRecordedShape(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	event, _, _, err := parseVEvent(mustMasterVEvent(t, cal), "")
	if err != nil {
		t.Fatalf("parseVEvent: %v", err)
	}
	location := event.StructuredLocation
	if location == nil {
		t.Fatal("structured location was not parsed")
	}
	if location.Title != "Fixture pin" || location.Address != "Fixture address" {
		t.Fatalf("location = %#v", location)
	}
	if location.Latitude < 48.8583 || location.Latitude > 48.8584 {
		t.Fatalf("latitude = %v", location.Latitude)
	}
	if location.Longitude < 2.2944 || location.Longitude > 2.2946 {
		t.Fatalf("longitude = %v", location.Longitude)
	}
	if location.Radius != 141.2 {
		t.Fatalf("radius = %v", location.Radius)
	}
	if event.TravelDuration != "PT30M" {
		t.Fatalf("travel duration = %q", event.TravelDuration)
	}
	if event.Transp != "TRANSPARENT" {
		t.Fatalf("transparency = %q", event.Transp)
	}
}

func mustMasterVEvent(t *testing.T, cal *ical.Calendar) *ical.Event {
	t.Helper()
	master, err := findMasterVEvent(cal)
	if err != nil {
		t.Fatalf("master VEVENT: %v", err)
	}
	return master
}

// TestBuildStructuredLocationRoundTrip keeps the written property readable.
func TestBuildStructuredLocationRoundTrip(t *testing.T) {
	spec := &StructuredLocation{Title: "Pin", Address: "1 Road", Latitude: 48.85837, Longitude: 2.294481, Radius: 120}
	prop, err := buildStructuredLocationProp(spec)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if prop.Params.Get(ical.ParamValue) != "URI" {
		t.Fatalf("VALUE = %q, want URI", prop.Params.Get(ical.ParamValue))
	}
	if !strings.HasPrefix(prop.Value, "geo:48.858370,") {
		t.Fatalf("value = %q", prop.Value)
	}
	parsed, err := parseStructuredLocationProp(prop)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Title != spec.Title || parsed.Address != spec.Address || parsed.Radius != spec.Radius {
		t.Fatalf("parsed = %#v", parsed)
	}
	if parsed.Latitude != 48.85837 || parsed.Longitude != 2.294481 {
		t.Fatalf("coordinates = %v,%v", parsed.Latitude, parsed.Longitude)
	}
}

func TestValidateStructuredLocationRefusals(t *testing.T) {
	for _, test := range []struct {
		name string
		spec *StructuredLocation
	}{
		{"latitude over 90", &StructuredLocation{Latitude: 91}},
		{"latitude under -90", &StructuredLocation{Latitude: -91}},
		{"longitude over 180", &StructuredLocation{Longitude: 181}},
		{"longitude under -180", &StructuredLocation{Longitude: -181}},
		{"negative radius", &StructuredLocation{Latitude: 1, Longitude: 1, Radius: -1}},
		{"radius over the cap", &StructuredLocation{Latitude: 1, Longitude: 1, Radius: maxLocationRadius + 1}},
		{"long title", &StructuredLocation{Title: strings.Repeat("t", MaxLocationLen+1)}},
		{"control character address", &StructuredLocation{Address: "a\x00b"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateStructuredLocation(test.spec); err == nil {
				t.Fatal("structured location was accepted")
			}
		})
	}
	if err := ValidateStructuredLocation(&StructuredLocation{Latitude: 0, Longitude: 0}); err != nil {
		t.Fatalf("the origin is a valid coordinate: %v", err)
	}
}

// TestParseStructuredLocationRefusesGarbage keeps a malformed property from
// inventing coordinates.
func TestParseStructuredLocationRefusesGarbage(t *testing.T) {
	for _, value := range []string{
		"", "geo:", "geo:abc,def", "geo:91.0,2.0", "geo:48.0,181.0", "geo:48.0", "http://example.invalid/pin",
	} {
		prop := ical.NewProp(propStructuredLocation)
		prop.Params.Set("VALUE", "URI")
		prop.Value = value
		if parsed, err := parseStructuredLocationProp(prop); err == nil {
			t.Fatalf("parse(%q) = %#v, want an error", value, parsed)
		}
	}
}

func TestNormalizeTravelDuration(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{"PT30M", "PT30M"},
		{"pt30m", "PT30M"},
		{"PT1H", "PT1H"},
		{"PT1H30M", "PT1H30M"},
		// A day is written as elapsed hours, so the value never reads as a
		// nominal calendar day.
		{"P1D", "PT24H"},
	} {
		got, err := normalizeTravelDuration(test.in)
		if err != nil {
			t.Fatalf("normalizeTravelDuration(%q): %v", test.in, err)
		}
		if got != test.want {
			t.Fatalf("normalizeTravelDuration(%q) = %q, want %q", test.in, got, test.want)
		}
	}
	for _, bad := range []string{"", "30m", "PT", "PT0M", "-PT10M", "P8D", "PT1S", "tomorrow"} {
		if got, err := normalizeTravelDuration(bad); err == nil {
			t.Fatalf("normalizeTravelDuration(%q) = %q, want an error", bad, got)
		}
	}
}

// TestBuildEventCalendarWritesStructuredLocationAndTravel keeps LOCATION in
// sync with the structured title and pairs the travel properties.
func TestBuildEventCalendarWritesStructuredLocationAndTravel(t *testing.T) {
	start := time.Date(2027, 3, 10, 9, 0, 0, 0, time.UTC)
	ne := &NewEvent{
		Title: "Fixture", StartTime: start, EndTime: start.Add(time.Hour),
		StructuredLocation: &StructuredLocation{Title: "Office", Address: "1 Road", Latitude: 48.85837, Longitude: 2.294481, Radius: 100},
		TravelDuration:     "PT30M",
	}
	cal, buildErr := buildEventCalendar("uid-location", ne)
	if buildErr != nil {
		t.Fatalf("buildEventCalendar: %v", buildErr)
	}
	var encoded bytes.Buffer
	if err := ical.NewEncoder(&encoded).Encode(cal); err != nil {
		t.Fatalf("encode: %v", err)
	}
	text := encoded.String()
	for _, want := range []string{
		"X-APPLE-STRUCTURED-LOCATION",
		"X-TITLE=Office",
		"X-ADDRESS=1 Road",
		"X-APPLE-RADIUS=100",
		"X-APPLE-TRAVEL-DURATION;VALUE=DURATION:PT30M",
		"X-APPLE-TRAVEL-ADVISORY-BEHAVIOR:AUTOMATIC",
		"LOCATION:Office",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("encoded calendar omits %q:\n%s", want, text)
		}
	}
}

// TestApplyFieldUpdateReplacesExtendedFields covers the replacement semantics
// of the new fields on a fetched object, including the LOCATION sync and the
// preservation of a property the caller never touched.
func TestApplyFieldUpdateReplacesExtendedFields(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	vevent := mustMasterVEvent(t, cal)

	alarms := []AlarmSpec{{Trigger: "PT45M", RelatedTo: "END", Description: "Leave"}}
	travel := "PT45M"
	pin := &StructuredLocation{Title: "New pin", Latitude: 45.0, Longitude: 4.0}
	specs := alarms
	if err := applyFieldUpdate(vevent, &EventUpdate{
		Alarms:             &specs,
		StructuredLocation: pin,
		TravelDuration:     &travel,
	}); err != nil {
		t.Fatalf("applyFieldUpdate: %v", err)
	}

	alarmsNow := parseAlarms(cal)
	if len(alarmsNow) != 1 || alarmsNow[0].MinutesAfter != 45 || alarmsNow[0].RelatedTo != "END" {
		t.Fatalf("alarms = %#v", alarmsNow)
	}
	event, _, _, err := parseVEvent(vevent, "")
	if err != nil {
		t.Fatalf("parseVEvent: %v", err)
	}
	if event.StructuredLocation == nil || event.StructuredLocation.Title != "New pin" {
		t.Fatalf("pin = %#v", event.StructuredLocation)
	}
	if event.Location != "New pin" {
		t.Fatalf("LOCATION = %q, want the pin title", event.Location)
	}
	if event.TravelDuration != "PT45M" {
		t.Fatalf("travel = %q", event.TravelDuration)
	}
	// The caller never mentioned CATEGORIES, so it stays.
	if len(vevent.Props[ical.PropCategories]) != 1 {
		t.Fatalf("CATEGORIES was dropped: %#v", vevent.Props[ical.PropCategories])
	}
}

// TestApplyFieldUpdateClearsExtendedFields proves nil keeps, empty clears.
func TestApplyFieldUpdateClearsExtendedFields(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	vevent := mustMasterVEvent(t, cal)
	empty := ""
	var none []AlarmSpec
	if err := applyFieldUpdate(vevent, &EventUpdate{
		ClearStructuredLocation: true,
		TravelDuration:          &empty,
		Alarms:                  &none,
	}); err != nil {
		t.Fatalf("applyFieldUpdate: %v", err)
	}
	if len(parseAlarms(cal)) != 0 {
		t.Fatalf("alarms were not cleared: %#v", parseAlarms(cal))
	}
	event, _, _, err := parseVEvent(vevent, "")
	if err != nil {
		t.Fatalf("parseVEvent: %v", err)
	}
	if event.StructuredLocation != nil {
		t.Fatalf("pin was not cleared: %#v", event.StructuredLocation)
	}
	if event.TravelDuration != "" {
		t.Fatalf("travel was not cleared: %q", event.TravelDuration)
	}
	if vevent.Props.Get(propTravelAdvisory) != nil {
		t.Fatal("the advisory behaviour outlived the travel duration")
	}
	// A cleared pin leaves the plain LOCATION as the caller had it.
	if event.Location != "Fixture pin" {
		t.Fatalf("LOCATION = %q", event.Location)
	}
}

// TestApplyFieldUpdateKeepsCallerLocation proves an explicit location wins over
// the pin title.
func TestApplyFieldUpdateKeepsCallerLocation(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	vevent := mustMasterVEvent(t, cal)
	location := "Caller room"
	if err := applyFieldUpdate(vevent, &EventUpdate{
		Location:           &location,
		StructuredLocation: &StructuredLocation{Title: "Pin title", Latitude: 1, Longitude: 2},
	}); err != nil {
		t.Fatalf("applyFieldUpdate: %v", err)
	}
	event, _, _, err := parseVEvent(vevent, "")
	if err != nil {
		t.Fatalf("parseVEvent: %v", err)
	}
	if event.Location != "Caller room" {
		t.Fatalf("LOCATION = %q, want the caller value", event.Location)
	}
}

// TestValidateEventUpdateFieldsRefusesExtended proves invalid new fields are
// rejected before any network call.
func TestValidateEventUpdateFieldsRefusesExtended(t *testing.T) {
	tooMany := make([]AlarmSpec, MaxAlarms+1)
	for i := range tooMany {
		tooMany[i] = AlarmSpec{Trigger: fmt.Sprintf("-PT%dM", i+1)}
	}
	for _, test := range []struct {
		name string
		up   *EventUpdate
	}{
		{"bad pin", &EventUpdate{StructuredLocation: &StructuredLocation{Latitude: 95}}},
		{"pin and clear", &EventUpdate{
			StructuredLocation:      &StructuredLocation{Latitude: 1, Longitude: 1},
			ClearStructuredLocation: true,
		}},
		{"too many alarms", &EventUpdate{Alarms: &tooMany}},
		{"bad travel", &EventUpdate{TravelDuration: strPtr("soon")}},
		{"negative travel", &EventUpdate{TravelDuration: strPtr("-PT10M")}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateEventUpdateFields(test.up); err == nil {
				t.Fatal("update was accepted")
			}
		})
	}
	if err := ValidateEventUpdateFields(&EventUpdate{
		Alarms:             &[]AlarmSpec{{Trigger: "-PT10M"}},
		StructuredLocation: &StructuredLocation{Latitude: 1, Longitude: 1},
		TravelDuration:     strPtr("PT10M"),
	}); err != nil {
		t.Fatalf("valid update refused: %v", err)
	}
}
