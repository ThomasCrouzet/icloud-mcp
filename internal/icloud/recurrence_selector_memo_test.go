package icloud

import (
	"context"
	"testing"
	"time"

	"github.com/teambition/rrule-go"
)

var selectorMemoRules = []string{
	"FREQ=MONTHLY;BYDAY=SA;BYSETPOS=1",
	"FREQ=MONTHLY;BYDAY=3WE",
	"FREQ=YEARLY;BYMONTH=7;BYDAY=5FR",
	"FREQ=YEARLY;BYMONTH=5;BYMONTHDAY=7",
	"FREQ=MONTHLY;BYMONTHDAY=-1",
}

func selectorMemoOption(t *testing.T, rule string, start time.Time) *rrule.ROption {
	t.Helper()
	opt, err := rrule.StrToROption(rule)
	if err != nil {
		t.Fatalf("%s: %v", rule, err)
	}
	opt.Dtstart = start
	return opt
}

func TestRecurrenceSelectorSafetyWorkIsMemoized(t *testing.T) {
	start := time.Date(2024, time.January, 6, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		rule  string
		limit int64
	}{
		{"FREQ=MONTHLY;BYDAY=WE;BYSETPOS=1", 1000},
		{"FREQ=YEARLY;BYMONTH=7;BYDAY=5FR", 6000},
		{"FREQ=YEARLY;BYMONTH=5;BYMONTHDAY=7", 6000},
		{"FREQ=MONTHLY;BYMONTHDAY=-1", 1000},
	}
	for _, tc := range cases {
		opt := selectorMemoOption(t, tc.rule, start)
		aggregate := int64(250000)
		series := maxRecurrenceExpansionWork
		safety, _, _ := checkRecurrenceSelectorSafety(context.Background(), opt, &series, &aggregate)
		if safety != recurrenceSelectorsSafe {
			t.Fatalf("%s: safety = %v, want safe", tc.rule, safety)
		}
		if charged := 250000 - aggregate; charged >= tc.limit {
			t.Errorf("%s: charged %d work units, want < %d", tc.rule, charged, tc.limit)
		}
	}
}

func TestOneSearchExpandsSeveralNthWeekdaySeries(t *testing.T) {
	rangeStart := time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)
	rangeEnd := time.Date(2027, time.April, 1, 0, 0, 0, 0, time.UTC)
	remaining := maxRecurrenceSearchWork
	for _, rule := range selectorMemoRules {
		start := time.Date(2024, time.January, 6, 10, 0, 0, 0, time.UTC)
		master := Event{
			UID:        "book-club",
			Title:      "Book club",
			StartTime:  start,
			EndTime:    start.Add(time.Hour),
			Recurrence: rule,
		}
		got, _, err := expandOccurrencesContext(context.Background(), master, nil, rangeStart, rangeEnd, 0, &remaining)
		if err != nil {
			t.Fatalf("%s: one search must expand all five series: %v", rule, err)
		}
		r, err := rrule.NewRRule(*selectorMemoOption(t, rule, start))
		if err != nil {
			t.Fatal(err)
		}
		want := r.Between(rangeStart, rangeEnd.Add(-time.Nanosecond), true)
		if len(got) != len(want) {
			t.Fatalf("%s: got %d occurrences, want %d", rule, len(got), len(want))
		}
		for i := range want {
			if !got[i].StartTime.Equal(want[i]) {
				t.Errorf("%s: occurrence %d = %s, want %s", rule, i, got[i].StartTime, want[i])
			}
		}
	}
	if used := maxRecurrenceSearchWork - remaining; used <= 0 || used >= maxRecurrenceSearchWork {
		t.Fatalf("aggregate work = %d, want 0 < used < %d", used, maxRecurrenceSearchWork)
	}
}

// Anniversary-style rules (BYMONTH + BYMONTHDAY) are common in shared family
// calendars. Several of them in one search must fit the aggregate budget.
func TestOneSearchExpandsSeveralMonthDaySeries(t *testing.T) {
	rules := []string{
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29",
		"FREQ=YEARLY;BYMONTH=3;BYMONTHDAY=12",
		"FREQ=YEARLY;BYMONTH=5;BYMONTHDAY=7",
		"FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=26",
		"FREQ=MONTHLY;BYMONTHDAY=-1",
		"FREQ=MONTHLY;BYMONTHDAY=31",
	}
	rangeStart := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)
	rangeEnd := time.Date(2029, time.January, 1, 0, 0, 0, 0, time.UTC)
	remaining := maxRecurrenceSearchWork
	for _, rule := range rules {
		start := time.Date(2024, time.February, 29, 10, 0, 0, 0, time.UTC)
		master := Event{
			UID:        "anniversary",
			Title:      "Anniversary",
			StartTime:  start,
			EndTime:    start.Add(time.Hour),
			Recurrence: rule,
		}
		got, _, err := expandOccurrencesContext(context.Background(), master, nil, rangeStart, rangeEnd, 0, &remaining)
		if err != nil {
			t.Fatalf("%s: one search must expand all month-day series: %v", rule, err)
		}
		r, err := rrule.NewRRule(*selectorMemoOption(t, rule, start))
		if err != nil {
			t.Fatal(err)
		}
		want := r.Between(rangeStart, rangeEnd.Add(-time.Nanosecond), true)
		if len(got) != len(want) {
			t.Fatalf("%s: got %d occurrences, want %d", rule, len(got), len(want))
		}
		for i := range want {
			if !got[i].StartTime.Equal(want[i]) {
				t.Errorf("%s: occurrence %d = %s, want %s", rule, i, got[i].StartTime, want[i])
			}
		}
	}
}

func TestSelectorMemoKeepsUnmemoizedRules(t *testing.T) {
	// BYWEEKNO and monthly BYYEARDAY stay outside the memo. Their result must
	// match the day walk: the ISO week layout of a year depends on whether the
	// previous year was leap, so two periods with the same first weekday and
	// length can hold different week numbers.
	cases := []struct {
		name     string
		rule     string
		start    time.Time
		safety   recurrenceSelectorSafety
		maxEmpty int
	}{
		{
			// Base maxEmpty is 6; memoizing the week number returned 10.
			name:     "yearly week 53 in january",
			rule:     "FREQ=YEARLY;BYWEEKNO=53;BYMONTH=1",
			start:    time.Date(2010, time.June, 1, 10, 0, 0, 0, time.UTC),
			safety:   recurrenceSelectorsSafe,
			maxEmpty: 6,
		},
		{
			// Base is safe; memoizing the week number returned unreachable.
			name:     "yearly interval 2 week 52",
			rule:     "FREQ=YEARLY;INTERVAL=2;BYWEEKNO=52;WKST=SU;BYMONTH=1;BYDAY=FR",
			start:    time.Date(2009, time.March, 1, 9, 0, 0, 0, time.UTC),
			safety:   recurrenceSelectorsSafe,
			maxEmpty: 19,
		},
		{
			// Base maxEmpty is 11; memoizing BYYEARDAY returned 16.
			name:     "monthly year day",
			rule:     "FREQ=MONTHLY;BYYEARDAY=100",
			start:    time.Date(2023, time.January, 6, 10, 0, 0, 0, time.UTC),
			safety:   recurrenceSelectorsSafe,
			maxEmpty: 11,
		},
	}
	for _, tc := range cases {
		aggregate := int64(maxRecurrenceSearchWork)
		series := maxRecurrenceExpansionWork
		got, maxEmpty, _ := checkRecurrenceSelectorSafety(context.Background(), selectorMemoOption(t, tc.rule, tc.start), &series, &aggregate)
		if got != tc.safety || maxEmpty != tc.maxEmpty {
			t.Errorf("%s: got %v maxEmpty %d, want %v maxEmpty %d", tc.name, got, maxEmpty, tc.safety, tc.maxEmpty)
		}
	}
}

func TestSelectorMemoKeepsUnreachableAndByMonthRules(t *testing.T) {
	start := time.Date(2024, time.January, 6, 10, 0, 0, 0, time.UTC)
	for rule, want := range map[string]recurrenceSelectorSafety{
		"FREQ=YEARLY;BYMONTH=2;BYDAY=5FR":              recurrenceSelectorsSafe,
		"FREQ=MONTHLY;INTERVAL=12;BYMONTH=3;BYDAY=SA":  recurrenceSelectorsUnreachable,
		"FREQ=MONTHLY;BYMONTH=7,8;BYDAY=SA;BYSETPOS=1": recurrenceSelectorsSafe,
		"FREQ=YEARLY;BYMONTH=7;BYDAY=5FR":              recurrenceSelectorsSafe,
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29":          recurrenceSelectorsSafe,
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30":          recurrenceSelectorsUnreachable,
		"FREQ=MONTHLY;BYMONTHDAY=31":                   recurrenceSelectorsSafe,
	} {
		aggregate := maxRecurrenceSearchWork
		series := maxRecurrenceExpansionWork
		got, _, _ := checkRecurrenceSelectorSafety(context.Background(), selectorMemoOption(t, rule, start), &series, &aggregate)
		if got != want {
			t.Errorf("%s: safety = %v, want %v", rule, got, want)
		}
	}
}
