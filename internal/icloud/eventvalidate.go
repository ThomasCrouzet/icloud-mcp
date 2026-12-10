package icloud

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// MaxAlarms caps VALARM components on create/update.
const MaxAlarms = 5

// AllowedStatus values for VEVENT STATUS.
var AllowedStatus = map[string]bool{
	"": true, "TENTATIVE": true, "CONFIRMED": true, "CANCELLED": true,
}

// AllowedTransparency values for VEVENT TRANSP.
var AllowedTransparency = map[string]bool{
	"": true, "OPAQUE": true, "TRANSPARENT": true,
}

// StructuredRecurrence is a safer alternative to a raw RRULE string for create.
type StructuredRecurrence struct {
	Frequency  string   `json:"frequency"` // daily|weekly|monthly|yearly
	Interval   int      `json:"interval,omitempty"`
	ByDay      []string `json:"by_day,omitempty"` // MO,TU,...
	Count      int      `json:"count,omitempty"`
	Until      string   `json:"until,omitempty"`      // RFC3339 or date
	Exceptions []string `json:"exceptions,omitempty"` // EXDATE list as datetime strings
}

// AlarmSpec describes a VALARM DISPLAY trigger. Only ACTION:DISPLAY is
// written: an EMAIL or AUDIO alarm can reach a remote resource.
type AlarmSpec struct {
	// Trigger is the RFC 5545 TRIGGER value. A signed duration such as -PT15M
	// fires before RelatedTo and PT30M after it. An absolute UTC DATE-TIME such
	// as 20270310T070000Z fires at that instant.
	Trigger string `json:"trigger,omitempty"`
	// RelatedTo is START (default) or END for a duration trigger.
	RelatedTo string `json:"related_to,omitempty"`
	// Description is the DISPLAY text; "Reminder" when empty.
	Description string `json:"description,omitempty"`
	// Disable keeps the legacy "no alarm" form and writes nothing.
	Disable bool `json:"disable,omitempty"`
}

// EventInput is the shared create/validate shape (network-free validation).
type EventInput struct {
	Title              string
	Location           string
	Notes              string
	StartTime          time.Time
	EndTime            time.Time
	AllDay             bool
	Timezone           string
	Status             string
	Transparency       string
	URL                string
	Recurrence         string // raw RRULE without prefix
	Structured         *StructuredRecurrence
	Alarms             []AlarmSpec
	StructuredLocation *StructuredLocation
	TravelDuration     string
	AlarmMinutes       int // legacy single-alarm field
	ClientUID          string
	IdempotencyKey     string
}

// ValidationResult contains the output from ValidateEventInput.
type ValidationResult struct {
	OK         bool             `json:"ok"`
	Errors     []string         `json:"errors,omitempty"`
	Warnings   []string         `json:"warnings,omitempty"`
	Normalized *NormalizedEvent `json:"normalized,omitempty"`
	// Interrupted is the timeout when the tool deadline stopped a
	// context-dependent check and no other check failed. The arguments can
	// then be valid, so callers must report it instead of Errors.
	Interrupted error `json:"-"`
}

// NormalizedEvent is a redacted, normalized view safe to return to agents.
type NormalizedEvent struct {
	Title        string `json:"title"`
	Start        string `json:"start"`
	End          string `json:"end"`
	AllDay       bool   `json:"allDay,omitempty"`
	Timezone     string `json:"timezone,omitempty"`
	Location     string `json:"location,omitempty"`
	Notes        string `json:"notes,omitempty"`
	Status       string `json:"status,omitempty"`
	Transparency string `json:"transparency,omitempty"`
	URL          string `json:"url,omitempty"`
	Recurrence   string `json:"recurrence,omitempty"`
	AlarmMinutes []int  `json:"alarmMinutes,omitempty"`
	UID          string `json:"uid,omitempty"`
}

// ValidateEventInput validates create/update-shaped input without network I/O.
func ValidateEventInput(in *EventInput, defaultLoc *time.Location) ValidationResult {
	return ValidateEventInputContext(context.Background(), in, defaultLoc)
}

// ValidateEventInputContext is the cancellation-aware validation path used by
// MCP handlers before they perform network I/O.
func ValidateEventInputContext(ctx context.Context, in *EventInput, defaultLoc *time.Location) ValidationResult {
	if ctx == nil {
		ctx = context.Background()
	}
	var errs, warns []string
	var interrupted error
	if in == nil {
		return ValidationResult{OK: false, Errors: []string{"event cannot be nil"}}
	}
	if err := ValidateWriteTextField("title", in.Title, MaxTitleLen); err != nil {
		errs = append(errs, err.Error())
	}
	if strings.TrimSpace(in.Title) == "" {
		errs = append(errs, "title cannot be empty")
	}
	if err := ValidateWriteTextField("location", in.Location, MaxLocationLen); err != nil {
		errs = append(errs, err.Error())
	}
	if err := ValidateWriteTextField("notes", in.Notes, MaxNotesLen); err != nil {
		errs = append(errs, err.Error())
	}
	if in.StartTime.IsZero() || in.EndTime.IsZero() {
		errs = append(errs, "start and end are required")
	} else if err := ValidateRange(in.StartTime, in.EndTime); err != nil {
		errs = append(errs, err.Error())
	}
	status := strings.ToUpper(strings.TrimSpace(in.Status))
	if !AllowedStatus[status] {
		errs = append(errs, "status must be one of TENTATIVE, CONFIRMED, CANCELLED")
	}
	transp := strings.ToUpper(strings.TrimSpace(in.Transparency))
	if !AllowedTransparency[transp] {
		errs = append(errs, "transparency must be OPAQUE or TRANSPARENT")
	}
	if in.URL != "" {
		if err := validateEventURL(in.URL); err != nil {
			errs = append(errs, err.Error())
		}
	}
	// The timezone name is checked here; the write zone itself is resolved
	// once the rule is known, because a single event drops a named start zone
	// that a recurring write keeps.
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			errs = append(errs, "timezone must be an IANA timezone name, for example Europe/Paris")
		}
	}
	// Check the raw value: the trim below would hide a trailing line break
	// that create_event rejects.
	rruleLineBreak := strings.ContainsAny(in.Recurrence, "\r\n")
	if rruleLineBreak {
		errs = append(errs, "RRULE contains a forbidden character (CR or LF)")
	}
	rrule := strings.TrimSpace(in.Recurrence)
	structuredRule := false
	if in.Structured != nil {
		built, exdates, err := structuredToRRULE(in.Structured, defaultLoc, in.AllDay)
		if err != nil {
			errs = append(errs, err.Error())
		} else {
			if rrule != "" && rrule != built {
				errs = append(errs, "cannot supply both rrule and structured recurrence with different values")
			}
			rrule = built
			structuredRule = true
			if len(exdates) > 0 {
				warns = append(warns, fmt.Sprintf("%d exception date(s) will be written as EXDATE", len(exdates)))
			}
		}
	}
	if rrule != "" {
		// The write stores DTSTART in the zone from resolveWriteLocation: the
		// timezone argument, a named recurring start, or UTC for a start with
		// an offset and no timezone. Classify the rule on that start, so
		// validation and expansion walk the same calendar dates. An all-day
		// event stores DATE values and keeps its parse-zone date.
		writeLoc := resolveWriteLocation(&NewEvent{
			Timezone: in.Timezone, StartTime: in.StartTime, Recurrence: rrule, AllDay: in.AllDay,
		})
		startForRule := in.StartTime
		if !in.AllDay {
			startForRule = in.StartTime.In(writeLoc)
		}
		// A raw rrule with a line break already has its error. A structured
		// recurrence that replaced it is still checked.
		if !rruleLineBreak || structuredRule {
			if err := validateRRULEForEventContext(ctx, rrule, startForRule, in.AllDay); err != nil {
				if typed := AsICloudError(err); typed != nil && typed.Code == CodeTimeout {
					interrupted = err
				} else {
					errs = append(errs, err.Error())
				}
			}
		}
		if !in.AllDay && writeLoc != time.UTC && !recurringTimezoneStable(writeLoc, in.StartTime) {
			errs = append(errs, "timezone does not have a stable annual transition rule for recurring writes")
		}
	}
	if in.ClientUID != "" {
		if err := ValidateUID(in.ClientUID); err != nil {
			errs = append(errs, "client_uid: "+err.Error())
		}
	}
	if in.IdempotencyKey != "" {
		if err := ValidateUID(in.IdempotencyKey); err != nil {
			errs = append(errs, "idempotency_key: "+err.Error())
		}
	}
	alarms := collectAlarms(in)
	if len(alarms) > MaxAlarms {
		errs = append(errs, fmt.Sprintf("at most %d alarms allowed", MaxAlarms))
	}
	for _, a := range alarms {
		if a < 0 || a > maxAlarmMinutes {
			errs = append(errs, fmt.Sprintf("alarm minutes_before must be between 0 and %d", maxAlarmMinutes))
		}
	}

	if err := ValidateAlarmSpecs(in.Alarms); err != nil {
		errs = append(errs, err.Error())
	}
	if in.StructuredLocation != nil {
		if err := ValidateStructuredLocation(in.StructuredLocation); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if in.TravelDuration != "" {
		if _, err := normalizeTravelDuration(in.TravelDuration); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if w := AmbiguousDSTWarning(in.StartTime, defaultLoc); w != "" {
		warns = append(warns, w)
	}

	if interrupted != nil && len(errs) == 0 {
		return ValidationResult{OK: false, Errors: []string{interrupted.Error()}, Interrupted: interrupted}
	}
	res := ValidationResult{OK: len(errs) == 0, Errors: errs, Warnings: warns}
	if res.OK {
		tz := in.Timezone
		if tz == "" && defaultLoc != nil {
			tz = defaultLoc.String()
		}
		uid := in.ClientUID
		if uid == "" {
			uid = in.IdempotencyKey
		}
		res.Normalized = &NormalizedEvent{
			Title:        in.Title,
			Start:        FormatEventTime(in.StartTime, in.AllDay, defaultLoc),
			End:          FormatEventTime(in.EndTime, in.AllDay, defaultLoc),
			AllDay:       in.AllDay,
			Timezone:     tz,
			Location:     in.Location,
			Notes:        in.Notes,
			Status:       status,
			Transparency: transp,
			URL:          in.URL,
			Recurrence:   rrule,
			AlarmMinutes: alarms,
			UID:          uid,
		}
	}
	return res
}

const maxAlarmMinutes = 40320 // 4 weeks

// collectAlarms builds the minutes-before preview of the normalized result. It
// reports the legacy minute fields and every before-the-start relative trigger.
// An after-the-start or absolute trigger has no minutes-before value and is
// visible through get_event instead.
func collectAlarms(in *EventInput) []int {
	var out []int
	if in.AlarmMinutes > 0 {
		out = append(out, in.AlarmMinutes)
	}
	for _, a := range in.Alarms {
		if a.Disable {
			continue
		}
		form, value, err := parseTriggerSpec(a.Trigger)
		if err != nil || form != triggerRelative {
			continue
		}
		duration, derr := parseICalDuration(value)
		if derr != nil || duration >= 0 {
			continue
		}
		out = append(out, int(-duration/time.Minute))
	}
	return out
}

func validateEventURL(raw string) error {
	if len(raw) > MaxURLLen {
		return fmt.Errorf("url too long (max %d UTF-8 bytes)", MaxURLLen)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url must be an absolute http or https URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("url scheme must be http or https")
	}
	if u.Host == "" {
		return fmt.Errorf("url must include a host")
	}
	return nil
}

// ValidateEventURL is the exported URL policy used by create/update paths.
// Empty string is not validated here (callers treat empty as clear/omit).
func ValidateEventURL(raw string) error {
	return validateEventURL(raw)
}

// ValidateEventUpdateFields validates optional status, transparency, and URL
// on an EventUpdate. Nil pointers mean unchanged and are skipped. Empty
// string means clear (allowed). Invalid values return an error; callers must
// not issue any CalDAV mutation after a non-nil error.
func ValidateEventUpdateFields(up *EventUpdate) error {
	if up == nil {
		return fmt.Errorf("update cannot be nil")
	}
	if up.Status != nil {
		s := strings.ToUpper(strings.TrimSpace(*up.Status))
		if !AllowedStatus[s] {
			return fmt.Errorf("status must be one of TENTATIVE, CONFIRMED, CANCELLED")
		}
	}
	if up.Transparency != nil {
		s := strings.ToUpper(strings.TrimSpace(*up.Transparency))
		if !AllowedTransparency[s] {
			return fmt.Errorf("transparency must be OPAQUE or TRANSPARENT")
		}
	}
	if up.URL != nil && *up.URL != "" {
		if err := validateEventURL(*up.URL); err != nil {
			return err
		}
	}
	if up.Alarms != nil {
		if err := ValidateAlarmSpecs(*up.Alarms); err != nil {
			return err
		}
	}
	if up.StructuredLocation != nil && up.ClearStructuredLocation {
		return fmt.Errorf("structured_location cannot be set and cleared at once")
	}
	if up.StructuredLocation != nil {
		if err := ValidateStructuredLocation(up.StructuredLocation); err != nil {
			return err
		}
	}
	if up.TravelDuration != nil && *up.TravelDuration != "" {
		if _, err := normalizeTravelDuration(*up.TravelDuration); err != nil {
			return err
		}
	}
	return nil
}

// NormalizeEventUpdateFields uppercases status/transparency in place when set
// (empty remains empty for clear). Call after ValidateEventUpdateFields.
func NormalizeEventUpdateFields(up *EventUpdate) {
	if up == nil {
		return
	}
	if up.Status != nil {
		s := strings.ToUpper(strings.TrimSpace(*up.Status))
		up.Status = &s
	}
	if up.Transparency != nil {
		s := strings.ToUpper(strings.TrimSpace(*up.Transparency))
		up.Transparency = &s
	}
}

// StructuredRecurrenceToRRULE is the exported wrapper used by MCP handlers
// after validation to obtain RRULE + EXDATE times.
func StructuredRecurrenceToRRULE(s *StructuredRecurrence, defaultLoc *time.Location) (string, []time.Time, error) {
	return structuredToRRULE(s, defaultLoc, false)
}

// StructuredRecurrenceToRRULEForStart uses the DTSTART form to choose the
// UNTIL value type required by RFC 5545 section 3.3.10.
func StructuredRecurrenceToRRULEForStart(s *StructuredRecurrence, defaultLoc *time.Location, allDay bool) (string, []time.Time, error) {
	return structuredToRRULE(s, defaultLoc, allDay)
}

func structuredToRRULE(s *StructuredRecurrence, defaultLoc *time.Location, allDay bool) (string, []time.Time, error) {
	if s == nil {
		return "", nil, nil
	}
	freq := strings.ToUpper(strings.TrimSpace(s.Frequency))
	switch freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		return "", nil, fmt.Errorf("recurrence frequency must be daily, weekly, monthly, or yearly")
	}
	interval := s.Interval
	if interval < 0 {
		return "", nil, fmt.Errorf("recurrence interval cannot be negative")
	}
	if interval == 0 {
		interval = 1
	}
	if interval > 366 {
		return "", nil, fmt.Errorf("recurrence interval too large (max 366)")
	}
	if s.Count > 0 && s.Until != "" {
		return "", nil, fmt.Errorf("recurrence cannot set both count and until")
	}
	if s.Count < 0 || s.Count > 2000 {
		if s.Count != 0 {
			return "", nil, fmt.Errorf("recurrence count must be between 1 and 2000")
		}
	}
	parts := []string{fmt.Sprintf("FREQ=%s", freq)}
	if interval > 1 {
		parts = append(parts, fmt.Sprintf("INTERVAL=%d", interval))
	}
	if len(s.ByDay) > 0 {
		for _, d := range s.ByDay {
			up := strings.ToUpper(strings.TrimSpace(d))
			switch up {
			case "MO", "TU", "WE", "TH", "FR", "SA", "SU":
			default:
				return "", nil, fmt.Errorf("by_day must be one of MO, TU, WE, TH, FR, SA, SU")
			}
		}
		parts = append(parts, "BYDAY="+strings.ToUpper(strings.Join(s.ByDay, ",")))
	}
	if s.Count > 0 {
		parts = append(parts, fmt.Sprintf("COUNT=%d", s.Count))
	}
	if s.Until != "" {
		t, err := ParseDateTime("until", s.Until, defaultLoc)
		if err != nil {
			// try date only
			if td, e2 := time.ParseInLocation("2006-01-02", s.Until, time.UTC); e2 == nil {
				t = td
			} else {
				return "", nil, fmt.Errorf("invalid recurrence until: %w", err)
			}
		}
		if allDay {
			parts = append(parts, "UNTIL="+t.UTC().Format("20060102"))
		} else {
			parts = append(parts, "UNTIL="+t.UTC().Format("20060102T150405Z"))
		}
	}
	var ex []time.Time
	for _, e := range s.Exceptions {
		t, err := ParseDateTime("exception", e, defaultLoc)
		if err != nil {
			return "", nil, fmt.Errorf("invalid recurrence exception: %w", err)
		}
		ex = append(ex, t)
	}
	rule := strings.Join(parts, ";")
	if err := ValidateRRULE(rule); err != nil {
		return "", nil, err
	}
	return rule, ex, nil
}
