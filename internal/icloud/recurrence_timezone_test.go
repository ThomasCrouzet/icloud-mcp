package icloud

import (
	"strings"
	"testing"
	"time"
)

// Pacific/Apia skipped 2011-12-30. A yearly selector walk over 2011 must not
// stall on that date and report a valid rule as excessive.
func TestRecurrenceSelectorCheckCountsSkippedDateOnce(t *testing.T) {
	apia := mustLoadLocation(t, "Pacific/Apia")
	start := time.Date(2011, time.December, 29, 0, 0, 0, 0, apia)
	if err := validateRRULEForStart("FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=31;COUNT=2", start); err != nil {
		t.Fatalf("valid yearly rule refused: %v", err)
	}
}

// America/Havana starts DST at 00:00 on 2026-03-08. The selector walk must not
// count 2026-03-07 twice, which made an unreachable BYSETPOS rule look safe.
func TestCreateValidationRejectsSelectorDoubleCountAtMidnightDST(t *testing.T) {
	havana := mustLoadLocation(t, "America/Havana")
	cases := []struct {
		name  string
		rule  string
		start time.Time
	}{
		{
			name:  "second day seven",
			rule:  "FREQ=MONTHLY;BYMONTHDAY=7;BYSETPOS=2",
			start: time.Date(2026, time.March, 7, 0, 0, 0, 0, havana),
		},
		{
			name:  "sixth saturday",
			rule:  "FREQ=MONTHLY;BYDAY=SA;BYSETPOS=6",
			start: time.Date(2025, time.March, 7, 0, 0, 0, 0, havana),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := &EventInput{
				Title: "Selector", StartTime: tc.start, EndTime: tc.start.Add(time.Hour),
				Timezone: "America/Havana", Recurrence: tc.rule,
			}
			vr := ValidateEventInput(in, time.UTC)
			if vr.OK {
				t.Fatalf("rule %q was accepted", tc.rule)
			}
			if got := strings.Join(vr.Errors, "; "); !strings.Contains(got, "INTERVAL can never reach") {
				t.Fatalf("error = %q, want unreachable selectors", got)
			}
		})
	}
}
