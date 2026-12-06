package reminders

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Protocol limits shared with the helper.
const (
	MaxTitleBytes      = 1024
	MaxNotesBytes      = 32 << 10
	MaxURLBytes        = 2048
	MaxSearchTextBytes = 256
	MaxSearchListIDs   = 50
	MaxLists           = 500
	DefaultSearchLimit = 50
	MaxSearchLimit     = 200
	MaxDueRange        = 366 * 24 * time.Hour
	MaxTimeZoneBytes   = 64
)

// Status is the helper status result.
type Status = helperclient.Status

// List is one Reminders list. Color is null when the store reports no RGB
// color.
type List struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	SourceTitle  string  `json:"source_title"`
	SourceType   string  `json:"source_type"`
	AllowsModify bool    `json:"allows_modify"`
	IsDefault    bool    `json:"is_default"`
	Color        *string `json:"color"`
}

// checkColor verifies the stored color of one list.
func (l *List) checkColor() error {
	if l.Color == nil {
		return nil
	}
	if *l.Color == "" {
		l.Color = nil
		return nil
	}
	return ParseListColor(*l.Color)
}

// ListsResult is the list_lists result.
type ListsResult struct {
	Lists     []List `json:"lists"`
	Truncated bool   `json:"truncated"`
}

// Reminder is one reminder. Pointer fields are JSON null when absent. The
// helper reports absent or empty notes and url as null; Notes and URL are
// never a pointer to an empty string after a decode.
type Reminder struct {
	ID             string      `json:"id"`
	ExternalID     string      `json:"external_id"`
	ListID         string      `json:"list_id"`
	ListTitle      string      `json:"list_title"`
	Title          string      `json:"title"`
	Notes          *string     `json:"notes"`
	NotesTruncated bool        `json:"notes_truncated,omitempty"`
	URL            *string     `json:"url"`
	Priority       int         `json:"priority"`
	Completed      bool        `json:"completed"`
	CompletionDate *string     `json:"completion_date"`
	Due            *string     `json:"due"`
	DueTimeZone    string      `json:"due_time_zone"`
	Start          *string     `json:"start"`
	Location       *string     `json:"location"`
	Alarms         []Alarm     `json:"alarms"`
	Recurrence     *Recurrence `json:"recurrence"`
	Created        *string     `json:"created"`
	LastModified   *string     `json:"last_modified"`
}

// normalize sets an empty notes or url value to null, as the helper
// protocol defines.
func (r *Reminder) normalize() {
	if r.Notes != nil && *r.Notes == "" {
		r.Notes = nil
	}
	if r.URL != nil && *r.URL == "" {
		r.URL = nil
	}
	if r.Location != nil && *r.Location == "" {
		r.Location = nil
	}
	if r.Alarms == nil {
		r.Alarms = []Alarm{}
	}
}

// checkDates verifies the date shapes of a decoded reminder. due and start
// are null, YYYY-MM-DD, or an RFC 3339 date-time. An all-day due comes with
// an all-day start or no start. A start without a due, or with a timed due,
// can be either form: EventKit can store an all-day start as a timed value.
func (r *Reminder) checkDates() error {
	dueAllDay := false
	if r.Due != nil {
		allDay, err := ParseDateValue(*r.Due)
		if err != nil {
			return fmt.Errorf("invalid due")
		}
		dueAllDay = allDay
	}
	if r.Start != nil {
		allDay, err := ParseDateValue(*r.Start)
		if err != nil {
			return fmt.Errorf("invalid start")
		}
		if dueAllDay && !allDay {
			return fmt.Errorf("timed start with an all-day due")
		}
	}
	if dueAllDay && r.DueTimeZone != "" {
		return fmt.Errorf("time zone on an all-day due")
	}
	return nil
}

// SearchArgs are the search arguments. Zero values are omitted.
type SearchArgs struct {
	ListIDs   []string `json:"list_ids,omitempty"`
	Completed *bool    `json:"completed,omitempty"`
	DueFrom   string   `json:"due_from,omitempty"`
	DueTo     string   `json:"due_to,omitempty"`
	Text      string   `json:"text,omitempty"`
	Limit     int      `json:"limit,omitempty"`
}

// SearchResult is the search result.
type SearchResult struct {
	Reminders []Reminder `json:"reminders"`
	Truncated bool       `json:"truncated"`
}

// Check normalizes every returned reminder and verifies its dates and its
// bounds, so a helper bug cannot reach a caller.
func (r *SearchResult) Check() error {
	for index := range r.Reminders {
		r.Reminders[index].normalize()
		if err := r.Reminders[index].checkDates(); err != nil {
			return err
		}
		if err := r.Reminders[index].checkDepth(); err != nil {
			return err
		}
	}
	return nil
}

// CreateArgs are the create arguments. Optional pointer fields are omitted
// when nil.
type CreateArgs struct {
	ListID         string      `json:"list_id"`
	Title          string      `json:"title"`
	Notes          *string     `json:"notes,omitempty"`
	URL            *string     `json:"url,omitempty"`
	Priority       *int        `json:"priority,omitempty"`
	Due            *string     `json:"due,omitempty"`
	DueTimeZone    *string     `json:"due_time_zone,omitempty"`
	Start          *string     `json:"start,omitempty"`
	Completed      *bool       `json:"completed,omitempty"`
	Location       *string     `json:"location,omitempty"`
	CompletionDate *string     `json:"completion_date,omitempty"`
	Alarms         *[]Alarm    `json:"alarms,omitempty"`
	NotifyAtDue    *bool       `json:"notify_at_due,omitempty"`
	Recurrence     *Recurrence `json:"recurrence,omitempty"`
}

// Field is an optional update field. Set false leaves the value unchanged.
// Set true with Null true clears it.
type Field[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// Value returns a field that sets value.
func Value[T any](value T) Field[T] { return Field[T]{Set: true, Value: value} }

// Clear returns a field that clears the value.
func Clear[T any]() Field[T] { return Field[T]{Set: true, Null: true} }

// UpdateArgs are the update arguments.
type UpdateArgs struct {
	ID             string
	IfLastModified string
	Title          Field[string]
	Notes          Field[string]
	URL            Field[string]
	Priority       Field[int]
	Due            Field[string]
	DueTimeZone    Field[string]
	Start          Field[string]
	Completed      Field[bool]
	Location       Field[string]
	CompletionDate Field[string]
	Alarms         Field[[]Alarm]
	NotifyAtDue    Field[bool]
	Recurrence     Field[Recurrence]
}

// HasChanges reports whether at least one field is set.
func (a UpdateArgs) HasChanges() bool {
	return a.Title.Set || a.Notes.Set || a.URL.Set || a.Priority.Set || a.Due.Set ||
		a.DueTimeZone.Set || a.Start.Set || a.Completed.Set || a.Location.Set ||
		a.CompletionDate.Set || a.Alarms.Set || a.NotifyAtDue.Set || a.Recurrence.Set
}

// MarshalJSON writes the set fields only. A cleared field is JSON null.
func (a UpdateArgs) MarshalJSON() ([]byte, error) {
	return encodeFields([]jsonEntry{
		{key: "id", set: true, value: a.ID},
		{key: "if_last_modified", set: true, value: a.IfLastModified},
		{key: "title", set: a.Title.Set, null: a.Title.Null, value: a.Title.Value},
		{key: "notes", set: a.Notes.Set, null: a.Notes.Null, value: a.Notes.Value},
		{key: "url", set: a.URL.Set, null: a.URL.Null, value: a.URL.Value},
		{key: "priority", set: a.Priority.Set, null: a.Priority.Null, value: a.Priority.Value},
		{key: "due", set: a.Due.Set, null: a.Due.Null, value: a.Due.Value},
		{key: "due_time_zone", set: a.DueTimeZone.Set, null: a.DueTimeZone.Null, value: a.DueTimeZone.Value},
		{key: "start", set: a.Start.Set, null: a.Start.Null, value: a.Start.Value},
		{key: "completed", set: a.Completed.Set, null: a.Completed.Null, value: a.Completed.Value},
		{key: "location", set: a.Location.Set, null: a.Location.Null, value: a.Location.Value},
		{key: "completion_date", set: a.CompletionDate.Set, null: a.CompletionDate.Null, value: a.CompletionDate.Value},
		{key: "alarms", set: a.Alarms.Set, null: a.Alarms.Null, value: a.Alarms.Value},
		{key: "notify_at_due", set: a.NotifyAtDue.Set, null: a.NotifyAtDue.Null, value: a.NotifyAtDue.Value},
		{key: "recurrence", set: a.Recurrence.Set, null: a.Recurrence.Null, value: a.Recurrence.Value},
	})
}

// DeleteArgs are the delete arguments.
type DeleteArgs struct {
	ID             string `json:"id"`
	IfLastModified string `json:"if_last_modified"`
}

// DeleteResult is the delete result.
type DeleteResult struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

type getArgs struct {
	ID string `json:"id"`
}

type reminderResult struct {
	Reminder Reminder `json:"reminder"`
}

// Check normalizes the returned reminder and verifies its dates and its
// bounds, so a helper bug cannot reach a caller.
func (r *reminderResult) Check() error {
	r.Reminder.normalize()
	if err := r.Reminder.checkDates(); err != nil {
		return err
	}
	return r.Reminder.checkDepth()
}

// ValidTitle accepts 1 to 1,024 bytes of UTF-8 text on one line that is not
// blank.
func ValidTitle(value string) bool {
	return len(value) <= MaxTitleBytes && strings.TrimSpace(value) != "" && cleanText(value, false)
}

// ValidNotes accepts at most 32 KiB of UTF-8 text. Tab and LF are allowed.
func ValidNotes(value string) bool {
	return len(value) <= MaxNotesBytes && cleanText(value, true)
}

// ValidSearchText accepts at most 256 bytes of UTF-8 text on one line.
func ValidSearchText(value string) bool {
	return len(value) <= MaxSearchTextBytes && cleanText(value, false)
}

func cleanText(value string, multiline bool) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r == '\n' || r == '\t' {
			if !multiline {
				return false
			}
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// ValidURL accepts an absolute http, https, or mailto URL of at most 2,048
// bytes without spaces or controls.
func ValidURL(value string) bool {
	if value == "" || len(value) > MaxURLBytes || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return parsed.Host != ""
	case "mailto":
		return parsed.Opaque != ""
	default:
		return false
	}
}

// ValidPriority accepts the EventKit priority range 0 to 9.
func ValidPriority(value int) bool { return value >= 0 && value <= 9 }

// ParseDateValue accepts YYYY-MM-DD (all-day) or an RFC 3339 date-time with
// an offset (timed). It reports whether the value is all-day.
func ParseDateValue(value string) (allDay bool, err error) {
	if len(value) == len("2006-01-02") {
		if _, parseErr := time.Parse("2006-01-02", value); parseErr != nil {
			return false, fmt.Errorf("invalid date")
		}
		return true, nil
	}
	if _, parseErr := ParseDateTime(value); parseErr != nil {
		return false, parseErr
	}
	return false, nil
}

// ParseDateTime parses an RFC 3339 date-time with an explicit offset.
func ParseDateTime(value string) (time.Time, error) {
	if len(value) < len("2006-01-02T15:04:05Z") || len(value) > 40 {
		return time.Time{}, fmt.Errorf("invalid date-time")
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date-time")
	}
	return parsed, nil
}

// ValidTimeZone accepts an IANA time zone name of at most 64 bytes. It
// refuses "Local", which depends on the host.
func ValidTimeZone(value string) bool {
	if value == "" || len(value) > MaxTimeZoneBytes || value == "Local" || !cleanText(value, false) {
		return false
	}
	_, err := time.LoadLocation(value)
	return err == nil
}

// ValidTimestamp accepts the precondition format: RFC 3339 UTC with exactly
// millisecond precision, for example 2026-12-04T20:54:06.389Z.
func ValidTimestamp(value string) bool {
	return validTimestamp(value)
}

func validTimestamp(value string) bool {
	if len(value) != len("2006-01-02T15:04:05.000Z") {
		return false
	}
	parsed, err := time.Parse("2006-01-02T15:04:05.000Z", value)
	return err == nil && parsed.Format("2006-01-02T15:04:05.000Z") == value
}

// ValidateSearchRange checks that due_from and due_to are both set or both
// empty, ordered, and at most 366 days apart.
func ValidateSearchRange(from, to string) (field string, err error) {
	if from == "" && to == "" {
		return "", nil
	}
	if from == "" {
		return "due_from", fmt.Errorf("due_from and due_to must be set together")
	}
	if to == "" {
		return "due_to", fmt.Errorf("due_from and due_to must be set together")
	}
	start, err := ParseDateTime(from)
	if err != nil {
		return "due_from", fmt.Errorf("due_from must be an RFC 3339 date-time with an offset")
	}
	end, err := ParseDateTime(to)
	if err != nil {
		return "due_to", fmt.Errorf("due_to must be an RFC 3339 date-time with an offset")
	}
	if end.Before(start) {
		return "due_to", fmt.Errorf("due_to must not be before due_from")
	}
	if end.Sub(start) > MaxDueRange {
		return "due_to", fmt.Errorf("due_from to due_to must span at most 366 days")
	}
	return "", nil
}
