package icloud

import (
	"context"
	"testing"
	"time"
)

// The extended-field builders return their errors to their callers. A refusal
// must reach the caller instead of a silently smaller object: validation runs
// before the write, so an error here means the request is inconsistent, and a
// partial object is never acceptable.

func TestBuildEventCalendarReturnsAlarmError(t *testing.T) {
	start := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	calendar, err := buildEventCalendar("uid-alarm-error", &NewEvent{
		Title:     "Fixture",
		StartTime: start,
		EndTime:   start.Add(time.Hour),
		Alarms:    []AlarmSpec{{Trigger: "PT0M"}},
	})
	if err == nil {
		t.Fatal("buildEventCalendar accepted a zero-length alarm trigger")
	}
	if calendar != nil {
		t.Fatal("buildEventCalendar returned a calendar with an error")
	}
}

func TestBuildEventCalendarReturnsStructuredLocationError(t *testing.T) {
	start := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	calendar, err := buildEventCalendar("uid-pin-error", &NewEvent{
		Title:              "Fixture",
		StartTime:          start,
		EndTime:            start.Add(time.Hour),
		StructuredLocation: &StructuredLocation{Latitude: 200, Longitude: 2},
	})
	if err == nil {
		t.Fatal("buildEventCalendar accepted an out-of-range latitude")
	}
	if AsICloudError(err).Code != CodeValidation {
		t.Fatalf("code = %v, want validation", AsICloudError(err).Code)
	}
	if calendar != nil {
		t.Fatal("buildEventCalendar returned a calendar with an error")
	}
}

func TestBuildEventCalendarReturnsTravelDurationError(t *testing.T) {
	start := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	calendar, err := buildEventCalendar("uid-travel-error", &NewEvent{
		Title:          "Fixture",
		StartTime:      start,
		EndTime:        start.Add(time.Hour),
		TravelDuration: "PT25H",
	})
	if err == nil {
		t.Fatal("buildEventCalendar accepted a travel duration over 24 hours")
	}
	if calendar != nil {
		t.Fatal("buildEventCalendar returned a calendar with an error")
	}
}

// TestCreateEventRefusesABuilderErrorBeforePut proves the fail-closed path: an
// event the builder refuses never becomes a PUT.
func TestCreateEventRefusesABuilderErrorBeforePut(t *testing.T) {
	doer := &requestCountingDoer{}
	client := initializedSecurityClient(doer)
	start := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	_, err := client.CreateEvent(context.Background(), "/home/cal-1/", &NewEvent{
		Title:     "Fixture",
		StartTime: start,
		EndTime:   start.Add(time.Hour),
		Alarms:    []AlarmSpec{{Trigger: "nonsense"}},
	})
	if err == nil {
		t.Fatal("CreateEvent accepted an event the builder refuses")
	}
	if doer.requests != 0 {
		t.Fatalf("a refused event reached the network: %d requests", doer.requests)
	}
}

// TestApplyFieldUpdateReturnsAlarmError proves the update path refuses too, so
// a caller never receives fewer alarms than it asked for.
func TestApplyFieldUpdateReturnsAlarmError(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	vevent := mustMasterVEvent(t, cal)
	before := len(parseAlarms(cal))
	alarms := []AlarmSpec{{Trigger: "PT0M"}}
	if err := applyFieldUpdate(vevent, &EventUpdate{Alarms: &alarms}); err == nil {
		t.Fatal("applyFieldUpdate accepted a zero-length alarm trigger")
	}
	if after := len(parseAlarms(cal)); after != before {
		t.Fatalf("alarms changed from %d to %d after a refused update", before, after)
	}
}

// TestApplyFieldUpdateReturnsStructuredLocationError covers the second extended
// builder on the update path.
func TestApplyFieldUpdateReturnsStructuredLocationError(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	vevent := mustMasterVEvent(t, cal)
	if err := applyFieldUpdate(vevent, &EventUpdate{
		StructuredLocation: &StructuredLocation{Latitude: 91, Longitude: 0},
	}); err == nil {
		t.Fatal("applyFieldUpdate accepted an out-of-range latitude")
	}
}

// TestApplyFieldUpdateReturnsTravelDurationError covers the third extended
// builder on the update path.
func TestApplyFieldUpdateReturnsTravelDurationError(t *testing.T) {
	cal := decodeFixture(t, recordedEventWithAlarms)
	vevent := mustMasterVEvent(t, cal)
	bad := "PT48H"
	if err := applyFieldUpdate(vevent, &EventUpdate{TravelDuration: &bad}); err == nil {
		t.Fatal("applyFieldUpdate accepted a travel duration over 24 hours")
	}
}
