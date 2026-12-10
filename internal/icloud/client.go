package icloud

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-ical"
	extcaldav "github.com/emersion/go-webdav/caldav"
)

// maxEventsPerCalendarSearch bounds aggregate materialization before MCP-level
// filtering and the smaller public result cap are applied.
const maxEventsPerCalendarSearch = 2500

// MaxMultiSearchMaterialized is the hard upper bound on filtered events held
// in memory across a multi-calendar search_events call before the public
// MaxResults sort-cap. Exceeding it fails closed with payload_too_large after
// every selected calendar has still been queried (no early-stop bias).
const MaxMultiSearchMaterialized = 10000

// icalTimeLayout is the format of calendar-query time-range bounds
// (RFC 4791) and of iCalendar dates in UTC.
const icalTimeLayout = "20060102T150405Z"

// maxReportBodySize bounds how much of a REPORT response is read (defense
// in depth against an abnormally large response).
const maxReportBodySize = 32 << 20 // 32 MiB

// uidLookupWindow is the half-range used by findEventByUID when the direct
// GET on <uid>.ics fails (imported events whose filename differs from the
// UID). A +/-50-year window keeps the REPORT tractable under the 25s tool
// timeout while covering ordinary and long-archive calendar content. Events
// entirely outside this window are reported as not found on the fallback path.
const uidLookupWindow = 50 * 365 * 24 * time.Hour

// httpDoer is the minimal HTTP client interface for custom discovery. Both
// *http.Client and webdav.HTTPClient implement it. The latter is the return
// type of webdav.HTTPClientWithBasicAuth. Each type provides the same Do
// method.
type httpDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Client implements Service against iCloud through go-webdav/caldav. It uses
// custom shard discovery from discovery.go. In go-webdav v0.7.0 and v0.8.0,
// FindCalendarHomeSet returns only the path and loses the shard host. Custom
// discovery routes later requests to the correct pXX-caldav.icloud.com shard.
type Client struct {
	http    httpDoer
	baseURL string

	discoverMu   sync.Mutex
	discovered   bool
	discovering  bool
	discoverWait chan struct{}
	shardBase    string
	homeSetPath  string
	allowHost    func(string) bool
	locations    *eventLocationCache
}

var _ Service = (*Client)(nil)

// NewClient builds a Client. authHTTP is an already configured HTTP client
// (network allowlist + Basic Auth in production). baseURL is
// security.ICloudBaseURL in production, the URL of an httptest.Server in
// tests. allowHost revalidates the discovered shard host (defense in depth).
func NewClient(authHTTP httpDoer, baseURL string, allowHost func(string) bool) *Client {
	return &Client{
		http:      authHTTP,
		baseURL:   strings.TrimSuffix(baseURL, "/"),
		allowHost: allowHost,
		locations: newEventLocationCache(),
	}
}

// Discover forces the iCloud shard discovery. Used at boot to validate the
// credentials before starting the MCP server. Idempotent after success:
// CRUD methods also trigger it; failures are retried on the next call.
func (c *Client) Discover(ctx context.Context) error {
	return c.discover(ctx)
}

// SearchEvents searches a calendar's events overlapping [start, end].
// When opts is nil or opts.ExpandRecurrence is true, recurrences are expanded
// (RRULE + EXDATE + RECURRENCE-ID). When ExpandRecurrence is false, only
// master VEVENTs from the server time-range are returned.
func (c *Client) SearchEvents(ctx context.Context, calendarPath string, start, end time.Time, opts *SearchOptions) (SearchResult, error) {
	if err := ValidateRange(start, end); err != nil {
		return SearchResult{}, err
	}
	if err := c.discover(ctx); err != nil {
		return SearchResult{}, err
	}
	if err := c.validateAgentCalendarPath(calendarPath); err != nil {
		return SearchResult{}, err
	}
	expand := true
	if opts != nil {
		expand = opts.ExpandRecurrence
	}

	// A server may resolve floating DATE/DATE-TIME values in the collection's
	// calendar-timezone or its own chosen zone (RFC 4791 section 7.3). Widen
	// the remote candidate window by the largest civil offset when the
	// effective query zone is not UTC, then apply the exact local filter.
	remoteStart, remoteEnd := start, end
	if _, offset := start.Zone(); offset != 0 || start.Location() != time.UTC {
		remoteStart = start.Add(-26 * time.Hour)
		remoteEnd = end.Add(26 * time.Hour)
	}
	filterXML := `<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT">` +
		`<C:time-range start="` + remoteStart.UTC().Format(icalTimeLayout) +
		`" end="` + remoteEnd.UTC().Format(icalTimeLayout) + `"/>` +
		`</C:comp-filter></C:comp-filter></C:filter>`
	objs, err := c.reportCalendarQuery(ctx, calendarPath, filterXML)
	if err != nil {
		return SearchResult{}, fmt.Errorf("searching events: %w", err)
	}

	var events []Event
	var truncated bool
	remainingWork := maxRecurrenceSearchWork
	for i := range objs {
		master, overrides, perr := parseCalendarObject(&objs[i])
		if perr != nil {
			if ie := AsICloudError(perr); ie != nil && (ie.Code == CodePayloadTooLarge || ie.Code == CodeProtocolError) {
				return SearchResult{}, ie
			}
			return SearchResult{}, NewError(CodeProtocolError, 0, "Calendar event data is malformed", nil)
		}
		// Propagate REPORT getetag onto every returned row so agents can
		// conditional-update without an extra get_event round-trip.
		master.ETag = objs[i].ETag
		c.locations.put(calendarPath, master.UID, objs[i].Path)
		if !expand {
			// The server selects recurring resources when any occurrence is in
			// range, even though the master's DTSTART can be years outside it.
			// Keep those masters; only locally filter over-selected one-offs.
			if master.Recurrence != "" || eventOverlaps(*master, start, end) {
				if len(events) >= maxEventsPerCalendarSearch {
					return SearchResult{}, NewError(CodePayloadTooLarge, 0, "Calendar search exceeded its event limit", nil)
				}
				events = append(events, *master)
			}
			continue
		}
		occs, t, eerr := expandOccurrencesContext(ctx, *master, overrides, start, end, 0, &remainingWork)
		if eerr != nil {
			if ie := AsICloudError(eerr); ie != nil {
				return SearchResult{}, ie
			}
			return SearchResult{}, NewError(CodeProtocolError, 0, "Calendar recurrence data is malformed", nil)
		}
		if t {
			truncated = true
		}
		for j := range occs {
			occs[j].ETag = objs[i].ETag
		}
		if len(occs) > maxEventsPerCalendarSearch-len(events) {
			return SearchResult{}, NewError(CodePayloadTooLarge, 0, "Calendar search exceeded its event limit", nil)
		}
		events = append(events, occs...)
	}
	return SearchResult{Events: events, TruncatedByExpansion: truncated}, nil
}

// GetEvent returns a single event by UID (master + metadata). Path is never
// exposed on the returned detail's JSON (Event.Path has json:"-").
func (c *Client) GetEvent(ctx context.Context, calendarPath, uid string) (*EventDetail, error) {
	if err := ValidateUID(uid); err != nil {
		return nil, err
	}
	if err := c.discover(ctx); err != nil {
		return nil, err
	}
	if err := c.validateAgentCalendarPath(calendarPath); err != nil {
		return nil, err
	}
	obj, err := c.findEventByUID(ctx, calendarPath, uid)
	if err != nil {
		return nil, err
	}
	master, overrides, perr := parseCalendarObject(obj)
	if perr != nil {
		if AsICloudError(perr) != nil {
			return nil, perr
		}
		return nil, NewError(CodeProtocolError, 0, "Calendar event data is malformed", nil)
	}
	master.ETag = obj.ETag
	detail := &EventDetail{
		Event:         *master,
		IsRecurring:   master.Recurrence != "",
		OverrideCount: len(overrides),
		Alarms:        parseAlarms(obj.Data),
	}
	if len(overrides) > 0 {
		detail.Overrides = make([]OccurrenceRef, 0, len(overrides))
		for _, o := range overrides {
			detail.Overrides = append(detail.Overrides, OccurrenceRef{
				RecurrenceID: o.RecurrenceID,
				StartTime:    o.StartTime,
				EndTime:      o.EndTime,
				Title:        o.Title,
				IsOverride:   true,
			})
		}
	}
	// Never leak internal path to callers that serialize EventDetail by hand.
	detail.Path = ""
	return detail, nil
}

// CreateEvent creates a new event in calendarPath.
func (c *Client) CreateEvent(ctx context.Context, calendarPath string, ne *NewEvent) (string, error) {
	if ne == nil {
		return "", fmt.Errorf("event cannot be nil")
	}
	if len(ne.ExDates) > maxRemoteExDates {
		return "", NewValidationError(fmt.Sprintf("at most %d recurrence exceptions allowed", maxRemoteExDates))
	}
	if err := ValidateWriteTextField("title", ne.Title, MaxTitleLen); err != nil {
		return "", err
	}
	if ne.Title == "" {
		return "", fmt.Errorf("title cannot be empty")
	}
	if err := ValidateWriteTextField("location", ne.Location, MaxLocationLen); err != nil {
		return "", err
	}
	if err := ValidateWriteTextField("notes", ne.Notes, MaxNotesLen); err != nil {
		return "", err
	}
	if err := ValidateRange(ne.StartTime, ne.EndTime); err != nil {
		return "", err
	}
	if ne.Recurrence != "" && !ne.Prevalidated {
		// The rule is classified on the stored start, as expansion walks it.
		loc := resolveWriteLocation(ne)
		startForRule := ne.StartTime
		if !ne.AllDay {
			startForRule = ne.StartTime.In(loc)
		}
		if err := validateRRULEForEventContext(ctx, ne.Recurrence, startForRule, ne.AllDay); err != nil {
			return "", err
		}
		if loc != time.UTC && !recurringTimezoneStable(loc, ne.StartTime) {
			return "", NewValidationError("timezone does not have a stable annual transition rule for recurring writes")
		}
	}
	if ne.ClientUID != "" {
		if err := ValidateUID(ne.ClientUID); err != nil {
			return "", err
		}
	}
	status := strings.ToUpper(strings.TrimSpace(ne.Status))
	if !AllowedStatus[status] {
		return "", NewValidationError("status must be one of TENTATIVE, CONFIRMED, CANCELLED")
	}
	transp := strings.ToUpper(strings.TrimSpace(ne.Transparency))
	if !AllowedTransparency[transp] {
		return "", NewValidationError("transparency must be OPAQUE or TRANSPARENT")
	}
	if ne.URL != "" {
		if err := validateEventURL(ne.URL); err != nil {
			return "", err
		}
	}
	if ne.Timezone != "" {
		if _, err := time.LoadLocation(ne.Timezone); err != nil {
			return "", NewValidationError("timezone must be an IANA timezone name, for example Europe/Paris")
		}
	}
	if loc := resolveWriteLocation(ne); loc != nil && loc != time.UTC && !ne.AllDay {
		// A TZID write stores a bare wall time, so both bounds must survive the
		// first-fold resolution the reader applies. A second-fold instant would
		// re-read at a different instant; reject it before any PUT.
		for _, bound := range []struct {
			field   string
			instant time.Time
		}{
			{field: "start", instant: ne.StartTime},
			{field: "end", instant: ne.EndTime},
		} {
			if err := ValidateNamedTZIDRoundTrip(bound.field, bound.instant, loc); err != nil {
				return "", err
			}
		}
	}
	if err := c.discover(ctx); err != nil {
		return "", err
	}
	if err := c.validateAgentCalendarPath(calendarPath); err != nil {
		return "", err
	}
	uid := ne.ClientUID
	if uid == "" {
		var err error
		uid, err = newUID()
		if err != nil {
			return "", err
		}
	}
	path := strings.TrimSuffix(calendarPath, "/") + "/" + uid + ".ics"
	cal, err := buildEventCalendar(uid, ne)
	if err != nil {
		return "", err
	}
	// Reconcile a supplied client UID across the canonical and imported-href
	// lookups. An identical payload is a completed retry; a different payload
	// is a conflict. Both cases stay before PUT, and an inconclusive lookup
	// fails closed instead of creating a possible duplicate.
	if ne.ClientUID != "" {
		existing, gerr := c.findEventByUID(ctx, calendarPath, ne.ClientUID)
		if gerr == nil && existing != nil {
			existingFingerprint, _ := objectContentFingerprint(existing.Data)
			requestFingerprint, _ := objectContentFingerprint(cal)
			if existingFingerprint == requestFingerprint {
				return uid, nil
			}
			return "", NewError(CodeConflict, http.StatusConflict, "event already exists for client UID with different content", nil)
		}
		if gerr != nil {
			if ie := AsICloudError(gerr); ie == nil || ie.Code != CodeNotFound {
				return "", gerr
			}
		}
	}
	if err := c.putCalendarObjectIfMatch(ctx, calendarPath, path, "", cal, "*"); err != nil {
		err = withOutcomeReconciliation(err, uid,
			"Call get_event with this UID. If it exists, do not create it again; if it is not found, retry with the same client UID.")
		return "", fmt.Errorf("creating event: %w", err)
	}
	return uid, nil
}

// storedEventNotes returns the longest decoded DESCRIPTION that an update
// would replace. For scope=occurrence it prefers the matching override and
// falls back to the master. It inspects every DESCRIPTION property because a
// notes write replaces all of them, while a read uses the first. The result is
// the full stored text, not a shortened read.
func storedEventNotes(cal *ical.Calendar, master *ical.Event, scope MutationScope, recID *time.Time) (string, error) {
	target := master
	if scope == ScopeOccurrence && recID != nil {
		for _, child := range cal.Children {
			if child.Name != ical.CompEvent {
				continue
			}
			prop := child.Props.Get(ical.PropRecurrenceID)
			if prop == nil {
				continue
			}
			if t, err := propInstant(prop); err == nil && t.UTC().Unix() == recID.UTC().Unix() {
				target = &ical.Event{Component: child}
				break
			}
		}
	}
	longest := ""
	for _, prop := range target.Props.Values(ical.PropDescription) {
		text, err := propText(&prop)
		if err != nil {
			// Reads already reject this event with the same public code and
			// message. Keep the guard typed instead of returning a raw decode
			// error that carries no code.
			return "", NewError(CodeProtocolError, 0, "Calendar event notes are invalid", nil)
		}
		if len(text) > len(longest) {
			longest = text
		}
	}
	return longest, nil
}

// refuseNotesReplacement blocks a non-empty notes update that would replace a
// stored DESCRIPTION above the write limit. Omitted notes keep the stored text
// and an empty string clears it, so both stay allowed.
func refuseNotesReplacement(cal *ical.Calendar, master *ical.Event, scope MutationScope, recID *time.Time, notes *string) error {
	if notes == nil || *notes == "" {
		return nil
	}
	stored, err := storedEventNotes(cal, master, scope, recID)
	if err != nil {
		return err
	}
	if len(stored) <= MaxNotesLen {
		return nil
	}
	conflict := NewError(CodeConflict, http.StatusConflict,
		"stored notes exceed the write limit and cannot be replaced", nil)
	conflict.Details = map[string]string{
		"reconciliation": "The stored notes exceed the write limit. Omit notes to keep them, or pass an empty string to clear them.",
	}
	return conflict
}

// UpdateEvent modifies the provided (non-nil) fields of an event located by
// UID. With scope=series (default) the master VEVENT is modified. With
// scope=occurrence a RECURRENCE-ID override is created/updated; the master
// RRULE is never removed. nil = field unchanged; pointer to empty string =
// clear the field (Title/Location/Notes only).
func (c *Client) UpdateEvent(ctx context.Context, calendarPath, uid string, up *EventUpdate) error {
	if err := ValidateUID(uid); err != nil {
		return err
	}
	if up == nil {
		return fmt.Errorf("update cannot be nil")
	}
	if err := ValidateIfMatchETag(up.IfMatchETag); err != nil {
		return err
	}
	if up.Title != nil {
		if err := ValidateWriteTextField("title", *up.Title, MaxTitleLen); err != nil {
			return err
		}
	}
	if up.Location != nil {
		if err := ValidateWriteTextField("location", *up.Location, MaxLocationLen); err != nil {
			return err
		}
	}
	if up.Notes != nil {
		if err := ValidateWriteTextField("notes", *up.Notes, MaxNotesLen); err != nil {
			return err
		}
	}
	// Reject invalid status/transparency/URL before any network I/O.
	if err := ValidateEventUpdateFields(up); err != nil {
		return err
	}
	NormalizeEventUpdateFields(up)
	scope := up.Scope
	if scope == "" {
		scope = ScopeSeries
	}
	if scope != ScopeSeries && scope != ScopeOccurrence {
		return NewValidationError("scope must be series or occurrence")
	}
	if scope == ScopeOccurrence {
		if up.RecurrenceID == nil || up.RecurrenceID.IsZero() {
			return NewValidationError("recurrence_id is required when scope=occurrence")
		}
	}
	if err := c.discover(ctx); err != nil {
		return err
	}
	if err := c.validateAgentCalendarPath(calendarPath); err != nil {
		return err
	}
	found, err := c.findEventByUID(ctx, calendarPath, uid)
	if err != nil {
		return err
	}
	// findEventByUID returns the full object, never filtered calendar-data. It
	// uses a direct GET on <uid>.ics or a time-range fallback scan. The object
	// retains VERSION, PRODID, and VTIMEZONE for modification and re-PUT.
	vevent, err := findMasterVEvent(found.Data)
	if err != nil {
		return err
	}
	if scope == ScopeOccurrence && up.RecurrenceID != nil {
		normalized := normalizeFloatingRecurrenceID(vevent, *up.RecurrenceID)
		up.RecurrenceID = &normalized
	}
	if scope == ScopeSeries && up.StartTime != nil && hasRecurrenceAnchors(found.Data) {
		current, startErr := parseEventDateTimeProp(vevent.Props.Get(ical.PropDateTimeStart))
		if startErr != nil {
			return NewError(CodeProtocolError, 0, "Calendar event start time is invalid", nil)
		}
		if !current.instant.Equal(*up.StartTime) {
			conflict := NewError(CodeConflict, http.StatusConflict,
				"moving a recurring series start is not supported when EXDATE or occurrence overrides exist", nil)
			conflict.Details = map[string]string{
				"reconciliation": "Keep the series start and edit individual occurrences, or remove the overrides first.",
			}
			return conflict
		}
	}
	if err := authorizeSchedulingMutation(found.Data, up.AllowGroupScheduled, up.IfMatchETag, found.ETag); err != nil {
		return err
	}

	if err := validateUpdateDateForms(vevent, up); err != nil {
		return err
	}
	if scope == ScopeOccurrence {
		if vevent.Props.Get(ical.PropRecurrenceRule) == nil {
			return NewValidationError("scope=occurrence requires a recurring master (RRULE)")
		}
		exists, excluded, targetErr := occurrenceTargetStatus(found, *up.RecurrenceID)
		if targetErr != nil {
			return targetErr
		}
		if excluded {
			return NewError(CodeNotFound, http.StatusNotFound, "occurrence is already excluded", nil)
		}
		if !exists {
			return NewError(CodeNotFound, http.StatusNotFound, "recurrence_id does not identify an existing occurrence", nil)
		}
	}
	// A shortened read hides the tail of a long DESCRIPTION. Writing non-empty
	// notes back would replace the stored text with that shortened value.
	// Refuse before any PUT; omitted notes keep the text and empty notes clear it.
	if err := refuseNotesReplacement(found.Data, vevent, scope, up.RecurrenceID, up.Notes); err != nil {
		return err
	}
	if scope == ScopeOccurrence {
		if err := applyOccurrenceUpdate(found.Data, vevent, *up.RecurrenceID, up); err != nil {
			return err
		}
	} else {
		if err := applyFieldUpdate(vevent, up); err != nil {
			return err
		}
		// Validate consistency after merging. When input provides only one bound,
		// this check requires the other bound from the existing event.
		startProp := vevent.Props.Get(ical.PropDateTimeStart)
		endProp := vevent.Props.Get(ical.PropDateTimeEnd)
		if startProp != nil && endProp != nil {
			newStart, sErr := propInstant(startProp)
			newEnd, eErr := propInstant(endProp)
			if sErr == nil && eErr == nil && !newEnd.After(newStart) {
				return fmt.Errorf("invalid update: end must be after start")
			}
		}
	}

	if err := incrementSequence(vevent); err != nil {
		return err
	}
	vevent.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())

	etag := found.ETag
	if up.IfMatchETag != "" {
		etag = up.IfMatchETag
	}
	// Fail closed without an ETag: unconditional PUT is last-writer-wins and
	// silently overwrites concurrent edits. Callers should pass etag from
	// get_event when the server omits it on lookup.
	if etag == "" {
		return NewError(CodeConcurrentModification, http.StatusPreconditionFailed,
			"etag unavailable for conditional update; re-read with get_event and pass etag", nil)
	}
	// Conditional PUT with If-Match. 412 is never auto-retried
	// (GuardedService does not retry UpdateEvent).
	if err := c.putCalendarObjectIfMatch(ctx, calendarPath, found.Path, etag, found.Data); err != nil {
		err = withOutcomeReconciliation(err, uid,
			"Call get_event with this UID and compare the intended fields before deciding whether to retry the update.")
		return fmt.Errorf("updating event: %w", err)
	}
	return nil
}

// hasRecurrenceAnchors reports whether moving the master DTSTART would change
// the identity of existing exceptions: at least one EXDATE or one detached
// RECURRENCE-ID override.
func hasRecurrenceAnchors(cal *ical.Calendar) bool {
	if cal == nil {
		return false
	}
	for _, child := range cal.Children {
		if child == nil || child.Name != ical.CompEvent {
			continue
		}
		if len(child.Props[ical.PropRecurrenceID]) > 0 {
			return true
		}
		if len(child.Props[ical.PropExceptionDates]) > 0 {
			return true
		}
	}
	return false
}

func applyFieldUpdate(vevent *ical.Event, up *EventUpdate) error {
	if up.Title != nil {
		if *up.Title == "" {
			vevent.Props.Del(ical.PropSummary)
		} else {
			vevent.Props.SetText(ical.PropSummary, *up.Title)
		}
	}
	if up.Location != nil {
		if *up.Location == "" {
			vevent.Props.Del(ical.PropLocation)
		} else {
			vevent.Props.SetText(ical.PropLocation, *up.Location)
		}
	}
	if up.Notes != nil {
		if *up.Notes == "" {
			vevent.Props.Del(ical.PropDescription)
		} else {
			vevent.Props.SetText(ical.PropDescription, *up.Notes)
		}
	}
	if up.StartTime != nil {
		if err := setEventDateProp(vevent, ical.PropDateTimeStart, *up.StartTime); err != nil {
			return err
		}
	}
	if up.EndTime != nil {
		if err := setEventDateProp(vevent, ical.PropDateTimeEnd, *up.EndTime); err != nil {
			return err
		}
		// DTEND and DURATION are mutually exclusive. An explicit end replaces
		// any duration-based representation.
		vevent.Props.Del(ical.PropDuration)
	}
	if up.Status != nil {
		s := strings.ToUpper(strings.TrimSpace(*up.Status))
		if s == "" {
			vevent.Props.Del(ical.PropStatus)
		} else {
			vevent.Props.SetText(ical.PropStatus, s)
		}
	}
	if up.Transparency != nil {
		s := strings.ToUpper(strings.TrimSpace(*up.Transparency))
		if s == "" {
			vevent.Props.Del(ical.PropTransparency)
		} else {
			vevent.Props.SetText(ical.PropTransparency, s)
		}
	}
	if up.URL != nil {
		if *up.URL == "" {
			vevent.Props.Del(ical.PropURL)
		} else {
			vevent.Props.SetText(ical.PropURL, *up.URL)
		}
	}
	if up.Alarms != nil {
		// Build before the removal: a refused alarm list must leave the
		// existing alarms in place instead of dropping them.
		alarms, err := buildAlarmComponents(*up.Alarms)
		if err != nil {
			return err
		}
		for _, child := range append([]*ical.Component(nil), vevent.Children...) {
			if child != nil && child.Name == ical.CompAlarm {
				vevent.Children = removeComponent(vevent.Children, child)
			}
		}
		vevent.Children = append(vevent.Children, alarms...)
	}
	if up.ClearStructuredLocation {
		if err := applyStructuredLocation(vevent, nil, true); err != nil {
			return err
		}
	} else if up.StructuredLocation != nil {
		if err := applyStructuredLocation(vevent, up.StructuredLocation, up.Location != nil); err != nil {
			return err
		}
	}
	if up.TravelDuration != nil {
		if err := applyTravelDuration(vevent, *up.TravelDuration); err != nil {
			return err
		}
	}
	return nil
}

// removeComponent returns children without target.
func removeComponent(children []*ical.Component, target *ical.Component) []*ical.Component {
	out := children[:0]
	for _, child := range children {
		if child == target {
			continue
		}
		out = append(out, child)
	}
	return out
}

// occurrenceCopyProps are master properties safe to copy onto a new
// RECURRENCE-ID override. ATTENDEE/ORGANIZER are excluded: copying them can
// trigger invitation churn on scheduling-capable CalDAV servers. RRULE/EXDATE
// stay on the master only.
var occurrenceCopyProps = map[string]bool{
	ical.PropUID:           true,
	ical.PropSummary:       true,
	ical.PropDescription:   true,
	ical.PropLocation:      true,
	ical.PropDateTimeStart: true,
	ical.PropDateTimeEnd:   true,
	ical.PropDuration:      true,
	ical.PropStatus:        true,
	ical.PropTransparency:  true,
	ical.PropURL:           true,
	ical.PropClass:         true,
	ical.PropCategories:    true,
	ical.PropDateTimeStamp: true,
	ical.PropCreated:       true,
	ical.PropLastModified:  true,
	ical.PropSequence:      true,
}

// applyOccurrenceUpdate creates or replaces a RECURRENCE-ID override VEVENT
// for recID, applying field patches from up. The master RRULE is preserved.
// When start is set without end, DTEND is derived as start + duration so
// agents can move an occurrence start without sending end.
func applyOccurrenceUpdate(cal *ical.Calendar, master *ical.Event, recID time.Time, up *EventUpdate) error {
	var override *ical.Component
	for _, ch := range cal.Children {
		if ch.Name != ical.CompEvent {
			continue
		}
		if p := ch.Props.Get(ical.PropRecurrenceID); p != nil {
			if t, err := propInstant(p); err == nil && t.UTC().Unix() == recID.UTC().Unix() {
				override = ch
				break
			}
		}
	}
	created := false
	if override == nil {
		created = true
		override = ical.NewEvent().Component
		for name, props := range master.Props {
			if !occurrenceCopyProps[name] {
				continue
			}
			for _, p := range props {
				cp := p
				override.Props.Add(&cp)
			}
		}
		recProp, err := setRecurrenceInstantProp(ical.PropRecurrenceID, master, recID)
		if err != nil {
			return err
		}
		override.Props.Set(recProp)
		cal.Children = append(cal.Children, override)
	}
	ov := &ical.Event{Component: override}

	// Capture the duration semantics and the date forms before the field
	// update mutates the VEVENT. The master duration is copied onto a new
	// override, so this also covers creation.
	spec := eventDurationFromEvent(ov)
	startForm := ov.Props.Get(ical.PropDateTimeStart)
	endForm := ov.Props.Get(ical.PropDateTimeEnd)

	start := up.StartTime
	if created && start == nil {
		value := recID
		start = &value
	}
	if created && up.StartTime == nil {
		if err := setEventDatePropWithForm(ov, ical.PropDateTimeStart, *start, startForm); err != nil {
			return err
		}
	}

	if err := applyFieldUpdate(ov, up); err != nil {
		return err
	}
	if start != nil {
		if up.EndTime == nil {
			// A start-only change preserves the occurrence duration. A new
			// override always derives its end from the inherited duration.
			if err := applyOccurrenceDuration(ov, spec, *start, startForm, endForm); err != nil {
				return err
			}
		}
	}
	if sp := ov.Props.Get(ical.PropDateTimeStart); sp != nil {
		if ep := ov.Props.Get(ical.PropDateTimeEnd); ep != nil {
			newStart, sErr := propInstant(sp)
			newEnd, eErr := propInstant(ep)
			if sErr == nil && eErr == nil && !newEnd.After(newStart) {
				return fmt.Errorf("invalid update: end must be after start")
			}
		}
	}
	return nil
}

// putCalendarObjectIfMatch encodes cal and PUTs it to path. When etag is
// non-empty, If-Match is set (update concurrency). When ifNoneMatch is
// non-empty (create uses "*"), If-None-Match is set so an existing resource
// yields 412 mapped to conflict rather than a silent overwrite. A 412 with
// only If-Match maps to concurrent_modification.
func (c *Client) putCalendarObjectIfMatch(ctx context.Context, calendarPath, path, etag string, cal *ical.Calendar, ifNoneMatch ...string) error {
	if err := c.discover(ctx); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		// No PUT was sent. Input validation rejects the line breaks that
		// arguments can supply, so stored event data causes this failure.
		// The go-ical error can name a remote property or parameter, so it
		// does not go to the caller.
		return NewError(CodeProtocolError, 0, "Calendar event data cannot be encoded for a write", nil)
	}
	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return fmt.Errorf("invalid event URL: %w", err)
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "text/calendar; charset=utf-8")
	if etag != "" {
		parsed, err := parseStrongETag(etag)
		if err != nil {
			return NewError(CodeProtocolError, 0, "Calendar mutation has an invalid ETag", nil)
		}
		headers.Set("If-Match", parsed)
	}
	noneMatch := ""
	if len(ifNoneMatch) > 0 {
		noneMatch = ifNoneMatch[0]
	}
	if noneMatch != "" {
		headers.Set("If-None-Match", noneMatch)
	}

	result, err := c.doCalendarRequest(ctx, http.MethodPut, target, headers, buf.Bytes(), calendarPath)
	if err != nil {
		// With the retry/classify doer, err is already a typed *Error
		// (e.g. concurrent_modification). With a plain test doer err is a
		// transport error. Either way, propagate as-is.
		return err
	}
	resp := result.response
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusPreconditionFailed:
		if noneMatch != "" && etag == "" {
			return NewError(CodeConflict, resp.StatusCode, "event already exists; not overwriting", nil)
		}
		return classifyStatus(resp.StatusCode)
	case resp.StatusCode/100 == 2:
		return nil
	default:
		return classifyStatus(resp.StatusCode)
	}
}

// validateAgentCalendarPath requires a syntactically valid path under the
// discovered calendar-home-set (defense in depth against in-account path
// probing outside the principal's home collection).
func (c *Client) validateAgentCalendarPath(path string) error {
	if err := ValidateCalendarPath(path); err != nil {
		return err
	}
	if c.homeSetPath == "" {
		return fmt.Errorf("calendar home-set not discovered")
	}
	if !pathUnderHomeSet(path, c.homeSetPath) {
		return NewValidationError("calendar path is outside the discovered calendar home-set")
	}
	return nil
}

// pathUnderHomeSet reports whether path is the home-set itself or a resource
// under it (trailing-slash insensitive on the home-set prefix).
func pathUnderHomeSet(path, homeSet string) bool {
	home := strings.TrimSuffix(homeSet, "/")
	if home == "" {
		return false
	}
	p := strings.TrimSuffix(path, "/")
	if p == home {
		return true
	}
	return strings.HasPrefix(path, home+"/")
}

// DeleteEvent deletes an event located by UID (or a single occurrence when
// opts.Scope == ScopeOccurrence). Dry-run performs lookup only: no PUT/DELETE.
func (c *Client) DeleteEvent(ctx context.Context, calendarPath, uid string, opts *DeleteOptions) (DeleteResult, error) {
	if err := ValidateUID(uid); err != nil {
		return DeleteResult{}, err
	}
	if opts != nil {
		if err := ValidateIfMatchETag(opts.IfMatchETag); err != nil {
			return DeleteResult{}, err
		}
	}
	scope := ScopeSeries
	if opts != nil && opts.Scope != "" {
		scope = opts.Scope
	}
	if scope != ScopeSeries && scope != ScopeOccurrence {
		return DeleteResult{}, NewValidationError("scope must be series or occurrence")
	}
	if scope == ScopeOccurrence {
		if opts == nil || opts.RecurrenceID == nil || opts.RecurrenceID.IsZero() {
			return DeleteResult{}, NewValidationError("recurrence_id is required when scope=occurrence")
		}
	}
	if err := c.discover(ctx); err != nil {
		return DeleteResult{}, err
	}
	if err := c.validateAgentCalendarPath(calendarPath); err != nil {
		return DeleteResult{}, err
	}
	obj, err := c.findEventByUID(ctx, calendarPath, uid)
	if err != nil {
		return DeleteResult{}, err
	}

	master, masterErr := findMasterVEvent(obj.Data)
	if masterErr != nil {
		return DeleteResult{}, masterErr
	}
	if scope == ScopeOccurrence && master.Props.Get(ical.PropRecurrenceRule) == nil {
		return DeleteResult{}, NewValidationError("scope=occurrence requires a recurring master (RRULE)")
	}

	title, err := eventText(master.Props, ical.PropSummary)
	if err != nil {
		return DeleteResult{}, NewError(CodeProtocolError, 0, "Calendar event title is invalid", nil)
	}
	groupScheduled, err := schedulingIndicators(obj.Data)
	if err != nil {
		return DeleteResult{}, err
	}
	allowScheduled := opts != nil && opts.AllowGroupScheduled
	suppliedETag := ""
	if opts != nil {
		suppliedETag = opts.IfMatchETag
	}
	if opts == nil || !opts.DryRun {
		if err := authorizeSchedulingMutation(obj.Data, allowScheduled, suppliedETag, obj.ETag); err != nil {
			return DeleteResult{}, err
		}
	}

	recID := time.Time{}
	if scope == ScopeOccurrence {
		recID = normalizeFloatingRecurrenceID(master, *opts.RecurrenceID)
	}
	alreadyExcluded := false
	if scope == ScopeOccurrence {
		exists, excluded, targetErr := occurrenceTargetStatus(obj, recID)
		if targetErr != nil {
			return DeleteResult{}, targetErr
		}
		if excluded {
			alreadyExcluded = true
		} else if !exists {
			return DeleteResult{}, NewError(CodeNotFound, http.StatusNotFound, "recurrence_id does not identify an existing occurrence", nil)
		}
	}
	result := DeleteResult{
		Title:            title,
		UID:              uid,
		Scope:            string(scope),
		WouldMutate:      !alreadyExcluded,
		AlreadyExcluded:  alreadyExcluded,
		IsGroupScheduled: groupScheduled,
	}
	if groupScheduled {
		result.NotificationRisk = SchedulingNotificationRisk
	}

	if alreadyExcluded && (opts == nil || !opts.DryRun) {
		return result, nil
	}
	// A dry run is a concurrency preflight, including the already-excluded
	// no-op outcome: a supplied strong caller ETag must match the object that
	// this call fetched. A mismatch is a stale read, not a confirmed no-op, so
	// it returns concurrent_modification before any success path. No PUT or
	// DELETE is reachable from here.
	if opts != nil && opts.DryRun && opts.IfMatchETag != "" {
		if obj.ETag == "" || opts.IfMatchETag != obj.ETag {
			return DeleteResult{}, NewError(CodeConcurrentModification, http.StatusPreconditionFailed,
				"the event changed since it was read; re-read with get_event and review the current ETag", nil)
		}
	}
	if alreadyExcluded {
		result.DryRun = true
		return result, nil
	}
	if opts != nil && opts.DryRun {
		etag := obj.ETag
		if opts.IfMatchETag != "" {
			etag = opts.IfMatchETag
		}
		if etag == "" {
			return DeleteResult{}, NewError(CodeConcurrentModification, http.StatusPreconditionFailed,
				"etag unavailable for conditional delete; re-read with get_event and pass etag", nil)
		}
		if _, err := parseStrongETag(etag); err != nil {
			return DeleteResult{}, NewValidationError("etag must be a strong entity-tag")
		}
		result.DryRun = true
		return result, nil
	}

	if scope == ScopeOccurrence {
		if err := c.deleteOccurrence(ctx, calendarPath, obj, recID, opts.IfMatchETag); err != nil {
			err = withOutcomeReconciliation(err, uid,
				"Call get_event with this UID and inspect the occurrence. If it is absent, do not repeat the delete; otherwise compare the current ETag before retrying.")
			return DeleteResult{}, fmt.Errorf("deleting occurrence: %w", err)
		}
		return result, nil
	}

	etag := obj.ETag
	if opts != nil && opts.IfMatchETag != "" {
		etag = opts.IfMatchETag
	}
	if err := c.deleteCalendarObjectIfMatch(ctx, calendarPath, obj.Path, etag); err != nil {
		err = withOutcomeReconciliation(err, uid,
			"Call get_event with this UID. A not_found result confirms deletion; if it still exists, compare its ETag before deciding whether to retry.")
		return DeleteResult{}, fmt.Errorf("deleting event: %w", err)
	}
	c.locations.evict(calendarPath, uid)
	return result, nil
}

// validateUpdateDateForms requires an explicit, matching value form for the
// date-bearing fields. A DATE-only input must not convert a timed event, and a
// DATE-TIME input must not rewrite a VALUE=DATE event: setDatePropLike keeps
// the existing DATE form and discards the clock, so the caller would believe a
// time was stored. Both directions fail before any conditional PUT. Implicit
// all-day to timed conversion is not supported.
func validateUpdateDateForms(vevent *ical.Event, up *EventUpdate) error {
	start := vevent.Props.Get(ical.PropDateTimeStart)
	allDay := start != nil && isDateOnlyProp(start)
	if up.StartDateOnly && !allDay {
		return NewValidationError("start is DATE-only but the existing event is timed")
	}
	if up.StartTime != nil && !up.StartDateOnly && allDay {
		return newDateFormMismatchError("start", "start_date",
			"the existing event is all-day (VALUE=DATE), so a DATE-TIME start would lose its clock")
	}
	end := vevent.Props.Get(ical.PropDateTimeEnd)
	endAllDay := allDay
	if end != nil {
		endAllDay = isDateOnlyProp(end)
	}
	if up.EndDateOnly && !endAllDay {
		return NewValidationError("end is DATE-only but the existing event is timed")
	}
	if up.EndTime != nil && !up.EndDateOnly && endAllDay {
		return newDateFormMismatchError("end", "end_date",
			"the existing event is all-day (VALUE=DATE), so a DATE-TIME end would lose its clock")
	}
	return nil
}

// newDateFormMismatchError builds the typed validation error for a value-form
// mismatch. The guidance names the accepted input forms, so a caller can
// correct the request without an implicit conversion.
func newDateFormMismatchError(field, dateParam, reason string) *Error {
	err := NewValidationError(field + " is a DATE-TIME value but " + reason + "; the requested time cannot be stored")
	err.Details = map[string]string{
		"reconciliation": "Send " + field + " as YYYY-MM-DD (" + dateParam + " for the proposed separate conversion feature), or update a timed event to set a clock time. Use get_event to confirm the stored value form.",
	}
	return err
}

// normalizeFloatingRecurrenceID keeps a floating series identity in the same
// wall-clock coordinate as the stored values. ParseDateTime turns the
// offset-free input into an instant in DEFAULT_TZ; the floating parser stores
// the same components in UTC, so rebase the components, not the instant.
func normalizeFloatingRecurrenceID(master *ical.Event, recID time.Time) time.Time {
	start := master.Props.Get(ical.PropDateTimeStart)
	if start == nil || isDateOnlyProp(start) || start.Params.Get(ical.PropTimezoneID) != "" {
		return recID
	}
	if strings.HasSuffix(strings.ToUpper(strings.TrimSpace(start.Value)), "Z") {
		return recID
	}
	local := recID.In(recID.Location())
	return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), time.UTC)
}

// occurrenceTargetStatus reports whether recID names an existing occurrence of
// the series or is already excluded. A detached override counts as existing
// under its original RECURRENCE-ID.
func occurrenceTargetStatus(obj *extcaldav.CalendarObject, recID time.Time) (exists, excluded bool, err error) {
	master, overrides, err := parseCalendarObject(obj)
	if err != nil {
		return false, false, err
	}
	for _, ex := range master.exDates {
		if ex.UTC().Unix() == recID.UTC().Unix() {
			return false, true, nil
		}
	}
	for _, override := range overrides {
		if override.RecurrenceID.UTC().Unix() == recID.UTC().Unix() {
			return true, false, nil
		}
	}
	occurrences, _, err := ExpandOccurrences(*master, overrides, recID, recID.Add(time.Second), 0)
	if err != nil {
		return false, false, err
	}
	for _, occurrence := range occurrences {
		if occurrence.StartTime.UTC().Unix() == recID.UTC().Unix() {
			return true, false, nil
		}
	}
	return false, false, nil
}

// authorizeSchedulingMutation enforces the operator approval boundary for an
// object with ORGANIZER or ATTENDEE. Approval is bound to the exact object and
// reviewed strong ETag: a changed source object invalidates it. The final GET
// in the caller already supplied both values, so the check runs before any
// PUT or DELETE and after the last read.
func authorizeSchedulingMutation(cal *ical.Calendar, allowed bool, suppliedETag, currentETag string) error {
	group, err := schedulingIndicators(cal)
	if err != nil {
		return err
	}
	if !group {
		return nil
	}
	if !allowed {
		return NewError(CodeAuthorization, http.StatusForbidden,
			"group-scheduled event mutation requires explicit operator approval and a reviewed strong ETag", nil)
	}
	if suppliedETag == "" || currentETag == "" || suppliedETag != currentETag {
		return NewError(CodeConcurrentModification, http.StatusPreconditionFailed,
			"group-scheduled event mutation requires the current strong ETag; re-read with get_event and review the scheduling risk", nil)
	}
	return nil
}

// deleteOccurrence cancels a single occurrence by adding EXDATE to the master
// (and removing a matching RECURRENCE-ID override if present). It never
// deletes the series resource. EXDATE form matches master DTSTART.
func (c *Client) deleteOccurrence(ctx context.Context, calendarPath string, obj *extcaldav.CalendarObject, recID time.Time, ifMatch string) error {
	vevent, err := findMasterVEvent(obj.Data)
	if err != nil {
		return err
	}
	// Dedupe: skip adding EXDATE when the instant is already excluded.
	already := false
	for _, p := range vevent.Props[ical.PropExceptionDates] {
		prop := p
		dates, derr := parseExDateProp(&prop)
		if derr != nil {
			continue
		}
		for _, d := range dates {
			if d.UTC().Unix() == recID.UTC().Unix() {
				already = true
				break
			}
		}
		if already {
			break
		}
	}
	// Drop any override VEVENT whose RECURRENCE-ID matches.
	var kept []*ical.Component
	removedOverride := false
	for _, ch := range obj.Data.Children {
		if ch.Name != ical.CompEvent {
			kept = append(kept, ch)
			continue
		}
		if p := ch.Props.Get(ical.PropRecurrenceID); p != nil {
			if t, derr := propInstant(p); derr == nil && t.UTC().Unix() == recID.UTC().Unix() {
				removedOverride = true
				continue // drop override
			}
		}
		kept = append(kept, ch)
	}
	if already && !removedOverride {
		return nil
	}
	if !already {
		exProp, err := setRecurrenceInstantProp(ical.PropExceptionDates, vevent, recID)
		if err != nil {
			return err
		}
		vevent.Props.Add(exProp)
	}
	obj.Data.Children = kept
	if err := incrementSequence(vevent); err != nil {
		return err
	}
	vevent.Props.SetDateTime(ical.PropDateTimeStamp, time.Now().UTC())
	etag := obj.ETag
	if ifMatch != "" {
		etag = ifMatch
	}
	if etag == "" {
		return NewError(CodeConcurrentModification, http.StatusPreconditionFailed,
			"etag unavailable for conditional update; re-read with get_event and pass etag", nil)
	}
	return c.putCalendarObjectIfMatch(ctx, calendarPath, obj.Path, etag, obj.Data)
}

// deleteCalendarObjectIfMatch DELETEs path with If-Match. Empty etag fails
// closed (same policy as update/occurrence): unconditional DELETE would be
// last-writer-wins against a concurrent edit. Callers pass etag from get_event
// when the lookup response omitted one.
func (c *Client) deleteCalendarObjectIfMatch(ctx context.Context, calendarPath, path, etag string) error {
	if err := c.discover(ctx); err != nil {
		return err
	}
	if etag == "" {
		return NewError(CodeConcurrentModification, http.StatusPreconditionFailed,
			"etag unavailable for conditional delete; re-read with get_event and pass etag", nil)
	}
	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return fmt.Errorf("invalid event URL: %w", err)
	}
	parsed, err := parseStrongETag(etag)
	if err != nil {
		return NewError(CodeProtocolError, 0, "Calendar mutation has an invalid ETag", nil)
	}
	headers := make(http.Header)
	headers.Set("If-Match", parsed)
	result, err := c.doCalendarRequest(ctx, http.MethodDelete, target, headers, nil, calendarPath)
	if err != nil {
		return err
	}
	resp := result.response
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusPreconditionFailed:
		return classifyStatus(resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		// Idempotent: already gone.
		return nil
	case resp.StatusCode/100 == 2:
		return nil
	default:
		return classifyStatus(resp.StatusCode)
	}
}

// findEventByUID locates an event by UID. The .ics file name is NOT
// guaranteed to equal the UID for imported events (e.g. from another
// client): never guess a path, always search by UID.
//
// The function always returns a full object suitable for re-PUT. It uses a
// direct GET on <uid>.ics when possible. Otherwise, REPORT discovers the href
// and GET fetches the complete VCALENDAR with VERSION, PRODID, and VTIMEZONE.
// REPORT calendar-data alone can omit components that go-ical needs to encode.
func (c *Client) findEventByUID(ctx context.Context, calendarPath, uid string) (*extcaldav.CalendarObject, error) {
	// iCloud REJECTS calendar-query <prop-filter> (412 Precondition Failed,
	// observed 2026-07-12), so filtering by UID server-side is impossible. But
	// iCloud names its resources <UID>.ics (verified): first try a direct GET
	// on that path, which returns the FULL object (suitable for update/delete).
	if cached, ok := c.locations.get(calendarPath, uid); ok {
		obj, cachedErr := c.getCalendarObject(ctx, calendarPath, cached)
		if cachedErr == nil {
			if err := validateCalendarObjectIdentity(obj.Data, uid); err != nil {
				c.locations.evict(calendarPath, uid)
				return nil, err
			}
			return obj, nil
		}
		if ie := AsICloudError(cachedErr); ie == nil || ie.Code != CodeNotFound {
			return nil, cachedErr
		}
		c.locations.evict(calendarPath, uid)
	}

	directPath := strings.TrimSuffix(calendarPath, "/") + "/" + uid + ".ics"
	obj, directErr := c.getCalendarObject(ctx, calendarPath, directPath)
	if directErr == nil {
		if err := validateCalendarObjectIdentity(obj.Data, uid); err != nil {
			return nil, err
		}
		c.locations.put(calendarPath, uid, directPath)
		return obj, nil
	} else if ie := AsICloudError(directErr); ie == nil || ie.Code != CodeNotFound {
		return nil, directErr
	}

	// Fallback: imported event whose file name != UID. The only server-side
	// filter iCloud accepts is time-range: scan a bounded window around now
	// (uidLookupWindow) and filter by UID client-side. Full epoch scans
	// (1970-2100) were unbounded on large calendars and risked the 25s tool
	// timeout / 32 MiB REPORT cap.
	now := time.Now().UTC()
	wideStart := now.Add(-uidLookupWindow)
	wideEnd := now.Add(uidLookupWindow)
	filterXML := `<C:filter><C:comp-filter name="VCALENDAR"><C:comp-filter name="VEVENT">` +
		`<C:time-range start="` + wideStart.Format(icalTimeLayout) +
		`" end="` + wideEnd.Format(icalTimeLayout) + `"/>` +
		`</C:comp-filter></C:comp-filter></C:filter>`
	objs, err := c.reportCalendarQuery(ctx, calendarPath, filterXML)
	if err != nil {
		return nil, fmt.Errorf("finding event: %w", err)
	}
	for i := range objs {
		if !calendarHasUID(objs[i].Data, uid) {
			continue
		}
		href := objs[i].Path
		if href == "" {
			return nil, NewError(CodeProtocolError, 0, "REPORT match has empty path", nil)
		}
		// Mandatory re-GET: do not re-PUT filtered REPORT calendar-data.
		obj, gerr := c.getCalendarObject(ctx, calendarPath, href)
		if gerr != nil {
			return nil, fmt.Errorf("re-fetching event after REPORT: %w", gerr)
		}
		if err := validateCalendarObjectIdentity(obj.Data, uid); err != nil {
			return nil, err
		}
		c.locations.put(calendarPath, uid, href)
		return obj, nil
	}
	return nil, NewError(CodeNotFound, 404,
		"event not found (direct <uid>.ics miss; imported-UID REPORT fallback covers +/-50 years around now)",
		nil)
}

// calendarHasUID reports whether a VCALENDAR contains a VEVENT whose UID is uid.
func calendarHasUID(cal *ical.Calendar, uid string) bool {
	if cal == nil {
		return false
	}
	for _, ch := range cal.Children {
		if ch.Name != ical.CompEvent {
			continue
		}
		if p := ch.Props.Get(ical.PropUID); p != nil && p.Value == uid {
			return true
		}
	}
	return false
}

// reportCalendarQuery sends a Depth:1 REPORT calendar-query. It requests full
// calendar-data with bare <C:calendar-data/>, getetag, and the specified
// filter. It then decodes each object with go-ical. getetag populates
// CalendarObject.ETag so UpdateEvent can send If-Match even when the object
// was located via this REPORT path (imported events, filename != UID).
//
// This custom request does not use go-webdav QueryCalendar. On 2026-07-12,
// iCloud did not return component properties for a partial calendar-data
// request. A nested <comp name="VEVENT"><allprop/></comp> produced empty
// VEVENTs. AllProps+AllComps on VCALENDAR produced no sub-components. Only a
// bare <calendar-data/> worked, but QueryCalendar always emits a <comp>.
func (c *Client) reportCalendarQuery(ctx context.Context, calendarPath, filterXML string) ([]extcaldav.CalendarObject, error) {
	body := `<?xml version="1.0" encoding="utf-8"?>` +
		`<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:prop><D:getetag/><C:calendar-data/></D:prop>` +
		filterXML +
		`</C:calendar-query>`

	target, err := resolvePathOnBase(c.shardBase, calendarPath)
	if err != nil {
		return nil, fmt.Errorf("invalid calendar URL: %w", err)
	}
	headers := make(http.Header)
	headers.Set("Content-Type", `application/xml; charset="utf-8"`)
	headers.Set("Depth", "1")
	result, err := c.doCalendarRequest(ctx, "REPORT", target, headers, []byte(body), calendarPath)
	if err != nil {
		return nil, fmt.Errorf("REPORT request failed: %w", err)
	}
	resp := result.response
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != 207 {
		return nil, classifyStatus(resp.StatusCode)
	}

	// maxReportBodySize+1 makes overflow detectable (same pattern as PROPFIND).
	data, err := readBoundedCalendarBody(resp.Body, maxReportBodySize, "Calendar REPORT response exceeded its byte limit")
	if err != nil {
		return nil, err
	}
	responses, err := decodeReportMultiStatus(data, resp.StatusCode)
	if err != nil {
		return nil, err
	}

	var objs []extcaldav.CalendarObject
	for _, r := range responses {
		if strings.TrimSpace(r.Href) == "" {
			return nil, NewError(CodeProtocolError, resp.StatusCode, "Calendar REPORT response has an invalid resource href", nil)
		}
		// A top-level 207 does not prove that each matched resource
		// succeeded. Silently skipping a failed resource would make a search
		// or an availability result look complete when it is not.
		if status := strings.TrimSpace(r.Status); status != "" && !isOKStatus(status) {
			return nil, NewError(CodePartialFailure, 0, "Calendar REPORT returned an incomplete resource result", nil)
		}
		prop := mergedOKProp(r)
		if prop == nil || prop.CalendarData == "" {
			return nil, NewError(CodePartialFailure, 0, "Calendar REPORT returned an incomplete resource result", nil)
		}
		cal, derr := decodeRemoteCalendar(strings.NewReader(prop.CalendarData))
		if derr != nil {
			return nil, derr
		}
		if err := validateRemoteCalendar(cal); err != nil {
			return nil, err
		}
		if err := validateCalendarObjectIdentity(cal, ""); err != nil {
			return nil, err
		}
		etag, etagErr := strongETagFromResponse(r)
		if etagErr != nil {
			return nil, NewError(CodeProtocolError, resp.StatusCode, "Calendar REPORT response has an invalid ETag", nil)
		}
		if len(etag) > maxETagBytes {
			return nil, NewError(CodePayloadTooLarge, resp.StatusCode, "Calendar ETag exceeded its byte limit", nil)
		}
		resolved, hrefErr := c.resolveDAVHref(result.url, r.Href, calendarPath)
		if hrefErr != nil {
			return nil, hrefErr
		}
		objPath := resolved.EscapedPath()
		objs = append(objs, extcaldav.CalendarObject{Path: objPath, Data: cal, ETag: etag})
	}
	return objs, nil
}
