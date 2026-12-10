package mcptools

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// The timezone argument decides the stored DTSTART, so it must decide the
// recurrence safety class too. The default zone is Asia/Tokyo and the write
// zone is America/Los_Angeles: 2026-02-01 00:30 becomes 2026-01-31 there, and
// INTERVAL=2 never reaches February from a January start.
func TestValidateEventHandler_RecurrenceUsesWriteZone(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatalf("LoadLocation(Asia/Tokyo): %v", err)
	}
	deps := testDeps(&icloud.MockService{})
	deps.DefaultLocation = tokyo

	res, err := validateEventHandler(deps)(context.Background(), newReq(map[string]any{
		"title":    "Leap",
		"start":    "2026-02-01T00:30:00",
		"end":      "2026-02-01T01:30:00",
		"timezone": "America/Los_Angeles",
		"rrule":    "FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29",
	}))
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	var vr icloud.ValidationResult
	decodeResult(t, res, &vr)
	if vr.OK {
		t.Fatalf("validate_event accepted the rule: %s", resultText(t, res))
	}
	if got := strings.Join(vr.Errors, "; "); !strings.Contains(got, "INTERVAL can never reach") {
		t.Fatalf("errors = %q, want the unreachable-selector class", got)
	}

	// A start with a fixed offset and no timezone is stored as UTC, so the
	// same rule is unreachable for the same reason.
	vr = icloud.ValidationResult{}
	res, err = validateEventHandler(deps)(context.Background(), newReq(map[string]any{
		"title": "Leap",
		"start": "2026-02-01T00:30:00+09:00",
		"end":   "2026-02-01T01:30:00+09:00",
		"rrule": "FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29",
	}))
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	decodeResult(t, res, &vr)
	if vr.OK {
		t.Fatalf("validate_event accepted the rule for a UTC write: %s", resultText(t, res))
	}
	if got := strings.Join(vr.Errors, "; "); !strings.Contains(got, "INTERVAL can never reach") {
		t.Fatalf("errors = %q, want the unreachable-selector class", got)
	}
}

// create_event refuses the same arguments before any network request, so the
// service is never called.
func TestCreateEventHandler_RecurrenceUsesWriteZone(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatalf("LoadLocation(Asia/Tokyo): %v", err)
	}
	svc := &icloud.MockService{CreatedUID: "unused"}
	deps := testDeps(svc)
	deps.DefaultLocation = tokyo

	res, err := createEventHandler(deps)(context.Background(), newReq(map[string]any{
		"title":    "Leap",
		"start":    "2026-02-01T00:30:00",
		"end":      "2026-02-01T01:30:00",
		"calendar": "/cal/home/",
		"timezone": "America/Los_Angeles",
		"rrule":    "FREQ=MONTHLY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=29",
	}))
	if err != nil {
		t.Fatalf("unexpected protocol error: %v", err)
	}
	if !res.IsError {
		t.Fatalf("create_event accepted the rule: %s", resultText(t, res))
	}
	if got := resultText(t, res); !strings.Contains(got, "INTERVAL can never reach") {
		t.Fatalf("error = %q, want the unreachable-selector class", got)
	}
	if svc.LastCreated != nil {
		t.Fatal("CreateEvent was called after a validation refusal")
	}
}
