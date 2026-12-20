package reminders

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Alarm and recurrence limits, shared with the helper.
const (
	// MaxAlarms bounds one alarm list. The helper refuses a longer list.
	MaxAlarms = 5
	// MaxRelativeAlarmSeconds is one year, in both directions.
	MaxRelativeAlarmSeconds = 31_536_000
	// MaxAlarmRadiusMeters bounds the radius of a proximity alarm.
	MaxAlarmRadiusMeters = 10_000
	// MaxRecurrenceInterval bounds the interval of a rule.
	MaxRecurrenceInterval = 999
	// MaxRecurrenceEndCount bounds the occurrence count of a rule.
	MaxRecurrenceEndCount = 999
	// MaxSetPosition bounds one set position, for example the last Friday.
	MaxSetPosition = 5
	// MaxLocationBytes bounds the location text of a reminder.
	MaxLocationBytes = 1024
)

// AlarmProximityEnter and AlarmProximityLeave are the two proximity values.
const (
	AlarmProximityEnter = "enter"
	AlarmProximityLeave = "leave"
)

// Recurrence frequencies. EventKit has no hourly or per-minute frequency.
const (
	RecurrenceDaily   = "daily"
	RecurrenceWeekly  = "weekly"
	RecurrenceMonthly = "monthly"
	RecurrenceYearly  = "yearly"
)

// AlarmLocation is the place of a proximity alarm.
type AlarmLocation struct {
	Title     string  `json:"title"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	RadiusM   *int    `json:"radius_m,omitempty"`
}

// Alarm is one EventKit alarm. Exactly one of Absolute, RelativeSeconds, or
// Proximity is set. A proximity alarm also carries Location.
type Alarm struct {
	Absolute        *string        `json:"absolute,omitempty"`
	RelativeSeconds *int           `json:"relative_seconds,omitempty"`
	Proximity       string         `json:"proximity,omitempty"`
	Location        *AlarmLocation `json:"location,omitempty"`
}

// RecurrenceEnd stops a rule after a number of occurrences or at an instant.
// Exactly one field is set.
type RecurrenceEnd struct {
	Until *string `json:"until,omitempty"`
	Count *int    `json:"count,omitempty"`
}

// Recurrence is one EventKit recurrence rule. EventKit rules are immutable,
// so an update replaces the stored rule.
type Recurrence struct {
	Frequency    string         `json:"frequency"`
	Interval     int            `json:"interval"`
	DaysOfWeek   []string       `json:"days_of_week,omitempty"`
	SetPositions []int          `json:"set_positions,omitempty"`
	DaysOfMonth  []int          `json:"days_of_month,omitempty"`
	MonthsOfYear []int          `json:"months_of_year,omitempty"`
	WeeksOfYear  []int          `json:"weeks_of_year,omitempty"`
	DaysOfYear   []int          `json:"days_of_year,omitempty"`
	End          *RecurrenceEnd `json:"end"`
}

// weekdayCodes are the ISO 8601 weekday codes, in order.
var weekdayCodes = map[string]bool{
	"MO": true, "TU": true, "WE": true, "TH": true, "FR": true, "SA": true, "SU": true,
}

// ParseAlarms decodes an alarm list from a caller argument. Unknown fields,
// a missing form, and a value outside the bounds are refused.
func ParseAlarms(raw json.RawMessage) ([]Alarm, error) {
	var alarms []Alarm
	if err := helperclient.DecodeStrict(raw, &alarms); err != nil {
		return nil, fmt.Errorf("alarms must be an array of alarm objects")
	}
	if err := ValidAlarms(alarms); err != nil {
		return nil, err
	}
	return alarms, nil
}

// ValidAlarms checks every alarm of one request.
func ValidAlarms(alarms []Alarm) error {
	if len(alarms) > MaxAlarms {
		return fmt.Errorf("alarms may contain at most %d items", MaxAlarms)
	}
	for index, alarm := range alarms {
		field := fmt.Sprintf("alarms[%d]", index)
		forms := 0
		if alarm.Absolute != nil {
			forms++
		}
		if alarm.RelativeSeconds != nil {
			forms++
		}
		if alarm.Proximity != "" {
			forms++
		}
		if forms != 1 {
			return fmt.Errorf("%s must set exactly one of absolute, relative_seconds, or proximity", field)
		}
		switch {
		case alarm.Absolute != nil:
			if _, err := ParseDateTime(*alarm.Absolute); err != nil {
				return fmt.Errorf("%s.absolute must be an RFC 3339 date-time with an offset", field)
			}
			if alarm.Location != nil {
				return fmt.Errorf("%s.location belongs to a proximity alarm", field)
			}
		case alarm.RelativeSeconds != nil:
			seconds := *alarm.RelativeSeconds
			if seconds < -MaxRelativeAlarmSeconds || seconds > MaxRelativeAlarmSeconds {
				return fmt.Errorf(
					"%s.relative_seconds must be from -%d to %d",
					field, MaxRelativeAlarmSeconds, MaxRelativeAlarmSeconds,
				)
			}
			if alarm.Location != nil {
				return fmt.Errorf("%s.location belongs to a proximity alarm", field)
			}
		default:
			if alarm.Proximity != AlarmProximityEnter && alarm.Proximity != AlarmProximityLeave {
				return fmt.Errorf("%s.proximity must be enter or leave", field)
			}
			if alarm.Location == nil {
				return fmt.Errorf("%s needs a location for a proximity alarm", field)
			}
			if err := validAlarmLocation(*alarm.Location); err != nil {
				return fmt.Errorf("%s.location %s", field, err)
			}
		}
	}
	return nil
}

func validAlarmLocation(location AlarmLocation) error {
	if strings.TrimSpace(location.Title) == "" {
		return fmt.Errorf("must have a title")
	}
	if len(location.Title) > MaxTitleBytes || !cleanText(location.Title, false) {
		return fmt.Errorf("title must be single-line text of at most 1024 bytes")
	}
	if math.IsNaN(location.Latitude) || math.IsInf(location.Latitude, 0) ||
		location.Latitude < -90 || location.Latitude > 90 {
		return fmt.Errorf("latitude must be a number from -90 to 90")
	}
	if math.IsNaN(location.Longitude) || math.IsInf(location.Longitude, 0) ||
		location.Longitude < -180 || location.Longitude > 180 {
		return fmt.Errorf("longitude must be a number from -180 to 180")
	}
	if location.RadiusM != nil && (*location.RadiusM < 1 || *location.RadiusM > MaxAlarmRadiusMeters) {
		return fmt.Errorf("radius_m must be an integer from 1 to %d", MaxAlarmRadiusMeters)
	}
	return nil
}

// ParseRecurrence decodes one rule from a caller argument. An omitted
// interval selects 1; an interval of 0 is refused.
func ParseRecurrence(raw json.RawMessage) (*Recurrence, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("recurrence must be an object")
	}
	var rule Recurrence
	if err := helperclient.DecodeStrict(raw, &rule); err != nil {
		return nil, fmt.Errorf("recurrence must be an object with known fields")
	}
	// The decoder matches a key without regard to case, so the presence check
	// does too: an interval of 0 under any spelling is refused.
	present := false
	for key := range fields {
		present = present || strings.EqualFold(key, "interval")
	}
	if present {
		if rule.Interval == 0 {
			return nil, fmt.Errorf("recurrence.interval must be from 1 to %d", MaxRecurrenceInterval)
		}
	} else {
		rule.Interval = 1
	}
	if err := ValidRecurrence(&rule); err != nil {
		return nil, err
	}
	return &rule, nil
}

// ValidRecurrence checks one rule.
func ValidRecurrence(rule *Recurrence) error {
	if rule == nil {
		return nil
	}
	switch rule.Frequency {
	case RecurrenceDaily, RecurrenceWeekly, RecurrenceMonthly, RecurrenceYearly:
	default:
		return fmt.Errorf("recurrence.frequency must be daily, weekly, monthly, or yearly")
	}
	if rule.Interval < 1 || rule.Interval > MaxRecurrenceInterval {
		return fmt.Errorf("recurrence.interval must be from 1 to %d", MaxRecurrenceInterval)
	}
	if len(rule.DaysOfWeek) > 7 {
		return fmt.Errorf("recurrence.days_of_week may contain at most 7 items")
	}
	seen := make(map[string]bool, len(rule.DaysOfWeek))
	for _, code := range rule.DaysOfWeek {
		if !weekdayCodes[code] {
			return fmt.Errorf("recurrence.days_of_week must hold MO, TU, WE, TH, FR, SA, or SU")
		}
		if seen[code] {
			return fmt.Errorf("recurrence.days_of_week repeats an entry")
		}
		seen[code] = true
	}
	if len(rule.SetPositions) > 0 {
		if len(rule.DaysOfWeek) == 0 {
			return fmt.Errorf("recurrence.set_positions needs recurrence.days_of_week")
		}
		if len(rule.SetPositions) != len(rule.DaysOfWeek) {
			return fmt.Errorf("recurrence.set_positions needs one entry for each days_of_week entry")
		}
	}
	for _, position := range rule.SetPositions {
		if position == 0 || position < -MaxSetPosition || position > MaxSetPosition {
			return fmt.Errorf(
				"recurrence.set_positions entries must be from -%d to %d, not 0",
				MaxSetPosition, MaxSetPosition,
			)
		}
	}
	for name, values := range map[string]struct {
		low, high, count int
	}{
		"days_of_month":  {1, 31, 31},
		"months_of_year": {1, 12, 12},
		"weeks_of_year":  {1, 53, 53},
		"days_of_year":   {1, 366, 366},
	} {
		list := rule.days(name)
		if len(list) > values.count {
			return fmt.Errorf("recurrence.%s may contain at most %d items", name, values.count)
		}
		seen := make(map[int]bool, len(list))
		for _, value := range list {
			if value < values.low || value > values.high {
				return fmt.Errorf("recurrence.%s entries must be from %d to %d", name, values.low, values.high)
			}
			if seen[value] {
				return fmt.Errorf("recurrence.%s repeats an entry", name)
			}
			seen[value] = true
		}
	}
	if rule.End == nil {
		return nil
	}
	if rule.End.Until == nil && rule.End.Count == nil {
		return fmt.Errorf("recurrence.end needs until or count")
	}
	if rule.End.Until != nil && rule.End.Count != nil {
		return fmt.Errorf("recurrence.end sets both until and count")
	}
	if rule.End.Until != nil {
		if _, err := ParseDateTime(*rule.End.Until); err != nil {
			return fmt.Errorf("recurrence.end.until must be an RFC 3339 date-time with an offset")
		}
	}
	if rule.End.Count != nil && (*rule.End.Count < 1 || *rule.End.Count > MaxRecurrenceEndCount) {
		return fmt.Errorf("recurrence.end.count must be from 1 to %d", MaxRecurrenceEndCount)
	}
	return nil
}

// days returns one numeric field of a rule by its argument name.
func (r *Recurrence) days(name string) []int {
	switch name {
	case "days_of_month":
		return r.DaysOfMonth
	case "months_of_year":
		return r.MonthsOfYear
	case "weeks_of_year":
		return r.WeeksOfYear
	case "days_of_year":
		return r.DaysOfYear
	default:
		return nil
	}
}

// ValidLocation accepts at most 1,024 bytes of single-line text. An empty
// value clears the location.
func ValidLocation(value string) bool {
	return len(value) <= MaxLocationBytes && cleanText(value, false)
}

// ValidCompletionDate accepts an RFC 3339 date-time with an offset.
func ValidCompletionDate(value string) bool {
	_, err := ParseDateTime(value)
	return err == nil
}

// checkDepth verifies the alarm, recurrence, location, and completion values
// of a decoded reminder, so a helper bug cannot reach a caller.
func (r *Reminder) checkDepth() error {
	if r.Location != nil && !utf8.ValidString(*r.Location) {
		return fmt.Errorf("invalid location")
	}
	if err := ValidAlarms(r.Alarms); err != nil {
		return fmt.Errorf("invalid alarms")
	}
	if r.Recurrence != nil {
		if err := ValidRecurrence(r.Recurrence); err != nil {
			return fmt.Errorf("invalid recurrence")
		}
	}
	if r.CompletionDate != nil {
		if _, err := ParseDateTime(*r.CompletionDate); err != nil {
			return fmt.Errorf("invalid completion date")
		}
	}
	return nil
}
