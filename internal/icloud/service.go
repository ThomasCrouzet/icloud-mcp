// Package icloud implements iCloud calendar access via CalDAV: shard
// discovery, calendar listing, event search/create/update/delete, and
// recurrence expansion.
package icloud

import (
	"context"
	"time"
)

// MutationScope selects whether an update/delete applies to the whole series
// or a single occurrence of a recurring event.
type MutationScope string

const (
	// ScopeSeries modifies/deletes the master VEVENT (default).
	ScopeSeries MutationScope = "series"
	// ScopeOccurrence modifies/deletes a single occurrence identified by
	// RecurrenceID (override VEVENT or EXDATE). An occurrence-scoped delete
	// must NEVER remove the whole series.
	ScopeOccurrence MutationScope = "occurrence"
)

// Calendar represents an iCloud calendar. The exposed properties are the ones
// the live probe recorded as supported on a calendar collection: displayname,
// apple:calendar-color, apple:calendar-order, supported-calendar-component-set,
// DAV:quota-available-bytes, and calendar-timezone. Properties the probe
// returned 404 for (quota-used-bytes, calendar-description, default alarms,
// max-resource-size, max-attachment-size, managed attachments, availability)
// are not exposed.
type Calendar struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Description is always empty on iCloud: calendar-description returned 404
	// on the home set and on a calendar. It stays in the schema for
	// compatibility and is never writable.
	Description string `json:"description,omitempty"`
	Color       string `json:"color,omitempty"` // e.g. "#FF2968FF" (apple:calendar-color)
	// Order is apple:calendar-order. Zero means the server omitted it.
	Order int `json:"order,omitempty"`
	// QuotaAvailableBytes is DAV:quota-available-bytes for the collection.
	// Zero means the server omitted it.
	QuotaAvailableBytes int64 `json:"quotaAvailableBytes,omitempty"`
	// Timezone is the TZID of the collection calendar-timezone.
	Timezone string `json:"timezone,omitempty"`
	// Components lists supported-calendar-component-set members.
	Components []string `json:"components,omitempty"`
}

// Event represents a calendar event (or an expanded occurrence of a
// recurring event). Path is never serialized to MCP clients.
type Event struct {
	UID      string `json:"uid"`
	Path     string `json:"-"`                  // server path, internal, never exposed to the MCP client
	Calendar string `json:"calendar,omitempty"` // validated calendar path for search provenance
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	Notes    string `json:"notes,omitempty"` // ical DESCRIPTION
	// NotesTruncated is true when the remote DESCRIPTION was longer than
	// MaxNotesLen and Notes holds only its first part.
	NotesTruncated bool      `json:"notesTruncated,omitempty"`
	StartTime      time.Time `json:"start"`
	EndTime        time.Time `json:"end"`
	AllDay         bool      `json:"allDay,omitempty"`
	Recurrence     string    `json:"recurrence,omitempty"` // raw RRULE, informational
	Timezone       string    `json:"timezone,omitempty"`
	// IsFloating is true when DTSTART and DTEND are floating local times:
	// they carry no UTC offset and no TZID (RFC 5545 section 3.3.5). StartTime
	// and EndTime hold the wall-clock components in UTC so they can be
	// serialized without fabricating an offset.
	IsFloating bool `json:"isFloating,omitempty"`
	// DSTAdjusted is true when the value fell in a daylight-saving gap and was
	// resolved with the pre-gap offset, as RFC 5545 section 3.3.5 describes.
	// A fold is always resolved to the first occurrence without this flag.
	DSTAdjusted bool `json:"dstAdjusted,omitempty"`
	// IsGroupScheduled is true when the calendar object carries ORGANIZER or
	// ATTENDEE. It never exposes an address. A mutation of such an object can
	// make a scheduling-capable server notify attendees.
	IsGroupScheduled bool   `json:"isGroupScheduled,omitempty"`
	Status           string `json:"status,omitempty"`
	Transp           string `json:"transparency,omitempty"`
	URL              string `json:"url,omitempty"`
	ETag             string `json:"etag,omitempty"` // concurrency token when known
	// StructuredLocation is X-APPLE-STRUCTURED-LOCATION, the Apple map pin.
	StructuredLocation *StructuredLocation `json:"structuredLocation,omitempty"`
	// TravelDuration is X-APPLE-TRAVEL-DURATION as an iCalendar duration.
	TravelDuration string `json:"travelDuration,omitempty"`

	// RecurrenceID is the master occurrence this row replaces (RECURRENCE-ID).
	// For an expanded (unmoved) occurrence it equals the original slot start.
	// Zero for a non-recurring master. Agents must pass this as recurrence_id
	// when scope=occurrence (do not use a moved override's new start).
	RecurrenceID time.Time `json:"recurrenceId,omitempty"`
	// IsOverride is true when this row is a RECURRENCE-ID exception (moved or
	// patched occurrence), not a plain expansion of the master RRULE.
	IsOverride bool `json:"isOverride,omitempty"`

	// exDates lists the excluded dates (EXDATE) of a recurring master.
	// Internal field, never serialized.
	exDates []time.Time
	// wallStart is the original naive wall-clock DTSTART of a zoned event.
	// Recurrence expansion uses it so a DST gap cannot silently normalize the
	// series clock. Zero for DATE, UTC, and floating events.
	wallStart time.Time
	// location is the zone that the read path resolved for Timezone. It can
	// come from the object's own VTIMEZONE, so expansion must not reload it
	// by name. Nil when the event has no TZID.
	location *time.Location
	// A VEVENT DURATION with days or weeks is nominal calendar time under RFC
	// 5545, not a fixed multiple of 24 elapsed hours across DST transitions.
	hasNominalDuration       bool
	nominalDurationDays      int
	nominalDurationRemainder time.Duration
}

// EventDetail is a full read of a single event object (get_event), including
// alarms and concurrency metadata. Path is never exposed.
type EventDetail struct {
	Event
	Alarms []AlarmInfo `json:"alarms,omitempty"`
	// IsRecurring is true when the master has an RRULE.
	IsRecurring bool `json:"isRecurring,omitempty"`
	// OverrideCount is the number of RECURRENCE-ID overrides on the object.
	OverrideCount int `json:"overrideCount,omitempty"`
	// Overrides lists RECURRENCE-ID exceptions (recurrenceId + times) so
	// agents can target scope=occurrence without guessing.
	Overrides []OccurrenceRef `json:"overrides,omitempty"`
	// OverridesTruncated is true when the MCP result byte budget omitted one
	// or more override summaries. OverrideCount remains the full remote count.
	OverridesTruncated bool     `json:"overridesTruncated,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

// OccurrenceRef is a compact RECURRENCE-ID override summary for get_event.
type OccurrenceRef struct {
	RecurrenceID time.Time `json:"recurrenceId"`
	StartTime    time.Time `json:"start"`
	EndTime      time.Time `json:"end"`
	Title        string    `json:"title,omitempty"`
	IsOverride   bool      `json:"isOverride"`
}

// AlarmInfo is a parsed VALARM for read paths. Exactly one of MinutesBefore,
// MinutesAfter, or AbsoluteAt describes a trigger this server can act on;
// Warning marks one it preserves but does not interpret.
type AlarmInfo struct {
	Action string `json:"action,omitempty"`
	// Description is the DISPLAY text.
	Description string `json:"description,omitempty"`
	Trigger     string `json:"trigger,omitempty"`
	// TriggerType is "duration" or "date-time". Empty only for an unsupported
	// trigger form that is preserved in Trigger with a warning.
	TriggerType string `json:"triggerType,omitempty"`
	// RelatedTo is START or END for a duration trigger.
	RelatedTo string `json:"relatedTo,omitempty"`
	// MinutesBefore is set only for a negative duration trigger.
	MinutesBefore int `json:"minutesBefore,omitempty"`
	// MinutesAfter is set only for a positive duration trigger.
	MinutesAfter int `json:"minutesAfter,omitempty"`
	// AbsoluteAt is the RFC3339 UTC instant of an absolute DATE-TIME trigger.
	AbsoluteAt string `json:"absoluteAt,omitempty"`
	// Warning marks an unsupported or malformed trigger without dropping it.
	Warning string `json:"warning,omitempty"`
}

// NewEvent groups the data needed to create an event (create_event).
type NewEvent struct {
	Title, Location, Notes string
	StartTime, EndTime     time.Time
	AlarmMinutesBefore     int // 0 = no alarm; >0 produces VALARM DISPLAY TRIGGER:-PT<n>M

	// AllDay writes DTSTART/DTEND as VALUE=DATE (end exclusive). When true,
	// StartTime/EndTime are interpreted as calendar dates (only the date
	// components matter).
	AllDay bool

	// Recurrence is an optional RRULE value (without the "RRULE:" prefix),
	// e.g. "FREQ=WEEKLY;COUNT=10". Empty = non-recurring. Validated before PUT.
	// The rule applies to the master VEVENT; overrides (RECURRENCE-ID) are
	// out of scope for writes unless ScopeOccurrence is used on update.
	Recurrence string

	// Optional extended fields (V2).
	Timezone     string
	Status       string // TENTATIVE|CONFIRMED|CANCELLED
	Transparency string // OPAQUE|TRANSPARENT
	URL          string
	Alarms       []AlarmSpec
	// StructuredLocation writes the Apple map pin and keeps LOCATION in sync.
	StructuredLocation *StructuredLocation
	// TravelDuration writes X-APPLE-TRAVEL-DURATION with its advisory
	// behaviour.
	TravelDuration string
	ExDates        []time.Time
	// ClientUID, when set and valid, is used as the event UID (idempotent
	// create). If the object already exists, CreateEvent returns conflict
	// rather than overwriting.
	ClientUID string
	// Prevalidated lets the MCP handler skip a second identical RRULE and
	// timezone-stability scan. Direct library callers leave it false.
	Prevalidated bool
}

// SearchOptions configures SearchEvents. A nil *SearchOptions means defaults
// (expand recurrences).
type SearchOptions struct {
	// ExpandRecurrence, when true (default), expands RRULE into occurrences
	// within the range. When false, only master VEVENTs overlapping the
	// server time-range are returned (with Recurrence still populated).
	ExpandRecurrence bool
}

// DefaultSearchOptions returns expand-on defaults.
func DefaultSearchOptions() SearchOptions {
	return SearchOptions{ExpandRecurrence: true}
}

// SearchResult contains the output from Service.SearchEvents.
type SearchResult struct {
	Events []Event
	// TruncatedByExpansion is true when at least one recurring series hit
	// maxOccurrencesPerSeries; some occurrences may be missing from Events.
	TruncatedByExpansion bool
}

// EventUpdate groups the editable fields of an existing event
// (update_event). A nil pointer = field unchanged; a pointer to an empty
// string = clear the field (Title/Location/Notes only).
type EventUpdate struct {
	Title, Location, Notes *string
	StartTime, EndTime     *time.Time
	Status                 *string
	Transparency           *string
	URL                    *string
	// Alarms replaces the alarm list when non-nil; an empty slice clears it.
	Alarms *[]AlarmSpec
	// StructuredLocation replaces the map pin when non-nil.
	StructuredLocation *StructuredLocation
	// ClearStructuredLocation removes the map pin. It cannot be combined with
	// StructuredLocation.
	ClearStructuredLocation bool
	// TravelDuration replaces X-APPLE-TRAVEL-DURATION. A pointer to an empty
	// string clears it.
	TravelDuration *string

	// Scope defaults to series. ScopeOccurrence requires RecurrenceID and
	// never deletes or rewrites the whole series master RRULE away.
	Scope        MutationScope
	RecurrenceID *time.Time
	// IfMatchETag, when set, is sent as If-Match (overrides the ETag read
	// from GET when non-empty).
	IfMatchETag string
	// AllowGroupScheduled is the operator-approved path for an object with
	// ORGANIZER or ATTENDEE. It has no effect unless IfMatchETag names the
	// current strong ETag; the service rechecks scheduling metadata on its
	// final GET before dispatch.
	AllowGroupScheduled bool

	// StartDateOnly and EndDateOnly mark YYYY-MM-DD input. The service accepts
	// them only when the existing property already uses the DATE form.
	StartDateOnly bool
	EndDateOnly   bool
}

// DeleteOptions configures DeleteEvent.
type DeleteOptions struct {
	Scope        MutationScope
	RecurrenceID *time.Time
	IfMatchETag  string
	// DryRun performs lookup and validation but emits no PUT/DELETE.
	DryRun bool
	// AllowGroupScheduled is the operator-approved path for an object with
	// ORGANIZER or ATTENDEE. A dry run reports the risk without this flag.
	AllowGroupScheduled bool
}

// DeleteResult contains the output from DeleteEvent.
type DeleteResult struct {
	Title            string `json:"deletedTitle,omitempty"`
	DryRun           bool   `json:"dryRun,omitempty"`
	UID              string `json:"uid"`
	Scope            string `json:"scope,omitempty"`
	WouldMutate      bool   `json:"wouldMutate,omitempty"`
	AlreadyExcluded  bool   `json:"alreadyExcluded,omitempty"`
	IsGroupScheduled bool   `json:"isGroupScheduled,omitempty"`
	// NotificationRisk is a fixed non-sensitive warning. Empty when the object
	// has no scheduling metadata.
	NotificationRisk string `json:"notificationRisk,omitempty"`
}

// Service is the interface consumed by the MCP tools (mockable for tests).
type Service interface {
	ListCalendars(ctx context.Context) ([]Calendar, error)
	// SearchEvents lists events overlapping [start, end]. opts may be nil
	// (expand recurrences). When opts.ExpandRecurrence is false, only master
	// objects are returned without occurrence expansion.
	SearchEvents(ctx context.Context, calendarPath string, start, end time.Time, opts *SearchOptions) (SearchResult, error)
	GetEvent(ctx context.Context, calendarPath, uid string) (*EventDetail, error)
	CreateEvent(ctx context.Context, calendarPath string, ev *NewEvent) (uid string, err error)
	UpdateEvent(ctx context.Context, calendarPath, uid string, up *EventUpdate) error
	// DeleteEvent deletes (or dry-runs) an event by UID. opts may be nil
	// (series delete, no If-Match, not dry-run).
	DeleteEvent(ctx context.Context, calendarPath, uid string, opts *DeleteOptions) (DeleteResult, error)
	// GetCalendarChanges returns the events that changed in one calendar since
	// the sealed value in opts. No option returns a baseline token and no
	// items; opts.Continuation reads the next page of a truncated change set.
	GetCalendarChanges(ctx context.Context, calendarPath string, opts *CalendarSyncOptions) (CalendarSyncResult, error)
	// CreateCalendar creates a VEVENT calendar collection and returns its path.
	CreateCalendar(ctx context.Context, nc *NewCalendar) (path string, err error)
	// UpdateCalendar changes displayname, color, or order of one collection.
	UpdateCalendar(ctx context.Context, path string, cu *CalendarUpdate) error
	// DeleteCalendar deletes one calendar collection after a display-name and
	// event-count preflight.
	DeleteCalendar(ctx context.Context, path string, opts *DeleteCalendarOptions) (DeleteCalendarResult, error)
}
