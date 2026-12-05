package icloud

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// The live probe recorded MKCALENDAR 201, PROPPATCH 207 with one 200 status per
// property, and DELETE 204 on iCloud. Anything else fails closed.
const (
	// MaxCalendarNameLen bounds a calendar display name (DAV:displayname).
	MaxCalendarNameLen = 255

	// MaxCalendarOrder bounds the Apple calendar order value.
	MaxCalendarOrder = 999999

	// maxCollectionMembers bounds the member scan before a calendar delete.
	maxCollectionMembers = 5000

	// maxCollectionSegmentBytes bounds the generated collection path segment.
	maxCollectionSegmentBytes = 64
)

// NewCalendar describes a calendar collection to create. Only VEVENT is
// requested in the component set, as the probe recorded.
type NewCalendar struct {
	Name  string
	Color string // #RRGGBB or #RRGGBBAA; normalised to #RRGGBBAA
	Order *int
}

// CalendarUpdate carries the collection properties to change. A nil field is
// unchanged. iCloud rejects a display name of only spaces and ignores a color
// name, so both are validated here.
type CalendarUpdate struct {
	Name  *string
	Color *string
	Order *int
}

// DeleteCalendarOptions configures DeleteCalendar. ConfirmName must equal the
// current display name. DeleteEvents permits a delete that removes events.
type DeleteCalendarOptions struct {
	ConfirmName  string
	DeleteEvents bool
	DryRun       bool
}

// DeleteCalendarResult reports a DeleteCalendar outcome. Path is serialized so
// the caller can see which calendar disappeared; the audit record still uses an
// opaque token.
type DeleteCalendarResult struct {
	Name        string `json:"name,omitempty"`
	Path        string `json:"calendar"`
	EventCount  int    `json:"eventCount"`
	Deleted     bool   `json:"deleted,omitempty"`
	DryRun      bool   `json:"dryRun,omitempty"`
	WouldMutate bool   `json:"wouldMutate,omitempty"`
}

// NormalizeCalendarColor accepts only a hex color. The probe wrote a color name
// and iCloud stored the old value unchanged, so a name is refused here instead
// of being silently ignored.
func NormalizeCalendarColor(raw string) (string, error) {
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", NewValidationError("color must be a hex value, #RRGGBB or #RRGGBBAA")
		}
	}
	value := strings.Trim(raw, " ")
	// Exactly 6 or 8 hex digits: #RRGGBB or #RRGGBBAA.
	if len(value) != 7 && len(value) != 9 || value[0] != '#' {
		return "", NewValidationError("color must be a hex value, #RRGGBB or #RRGGBBAA")
	}
	digits := value[1:]
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return "", NewValidationError("color must be a hex value, #RRGGBB or #RRGGBBAA")
		}
	}
	normalized := "#" + strings.ToUpper(digits)
	if len(digits) == 6 {
		normalized += "FF"
	}
	return normalized, nil
}

// ValidateNewCalendar checks a create request before any network access.
func ValidateNewCalendar(nc *NewCalendar) error {
	if nc == nil {
		return NewValidationError("calendar cannot be nil")
	}
	if err := validateCalendarDisplayName(nc.Name); err != nil {
		return err
	}
	if nc.Color != "" {
		if _, err := NormalizeCalendarColor(nc.Color); err != nil {
			return err
		}
	}
	return validateCalendarOrder(nc.Order)
}

func validateCalendarDisplayName(name string) error {
	if strings.TrimSpace(name) == "" {
		return NewValidationError("name cannot be empty")
	}
	if len(name) > MaxCalendarNameLen {
		return NewValidationError(fmt.Sprintf("name is too long (max %d UTF-8 bytes)", MaxCalendarNameLen))
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return NewValidationError("name must not contain a control character")
		}
	}
	return nil
}

func validateCalendarOrder(order *int) error {
	if order == nil {
		return nil
	}
	if *order < 0 || *order > MaxCalendarOrder {
		return NewValidationError(fmt.Sprintf("order must be between 0 and %d", MaxCalendarOrder))
	}
	return nil
}

// CreateCalendar creates a VEVENT calendar collection and returns its path.
func (c *Client) CreateCalendar(ctx context.Context, nc *NewCalendar) (string, error) {
	if err := ValidateNewCalendar(nc); err != nil {
		return "", err
	}
	if err := c.discover(ctx); err != nil {
		return "", err
	}
	segment, err := newCollectionSegment()
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(c.homeSetPath, "/") + "/" + segment + "/"
	if err := c.validateAgentCalendarPath(path); err != nil {
		return "", err
	}
	normalized := *nc
	if nc.Color != "" {
		color, cerr := NormalizeCalendarColor(nc.Color)
		if cerr != nil {
			return "", cerr
		}
		normalized.Color = color
	}
	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return "", NewError(CodeProtocolError, 0, "Calendar collection path is invalid", nil)
	}
	headers := make(http.Header)
	headers.Set("Content-Type", `application/xml; charset="utf-8"`)
	result, err := c.doCalendarRequest(ctx, "MKCALENDAR", target, headers, []byte(mkcalendarBody(&normalized)), c.homeSetPath)
	if err != nil {
		return "", fmt.Errorf("creating calendar: %w", err)
	}
	resp := result.response
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("creating calendar: %w", classifyStatus(resp.StatusCode))
	}
	return path, nil
}

// UpdateCalendar changes displayname, color, or order on an existing calendar
// collection.
func (c *Client) UpdateCalendar(ctx context.Context, path string, cu *CalendarUpdate) error {
	if err := ValidateCalendarUpdate(cu); err != nil {
		return err
	}
	if err := ValidateCalendarPath(path); err != nil {
		return err
	}
	if err := c.discover(ctx); err != nil {
		return err
	}
	if err := c.validateAgentCalendarPath(path); err != nil {
		return err
	}
	if err := c.refuseHomeSetTarget(path); err != nil {
		return err
	}
	normalized := *cu
	if cu.Color != nil {
		color, cerr := NormalizeCalendarColor(*cu.Color)
		if cerr != nil {
			return cerr
		}
		normalized.Color = &color
	}
	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return NewError(CodeProtocolError, 0, "Calendar collection path is invalid", nil)
	}
	headers := make(http.Header)
	headers.Set("Content-Type", `application/xml; charset="utf-8"`)
	result, err := c.doCalendarRequest(ctx, "PROPPATCH", target, headers, []byte(propertyUpdateBody(&normalized)), c.homeSetPath)
	if err != nil {
		return fmt.Errorf("updating calendar: %w", err)
	}
	resp := result.response
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 207 {
		return fmt.Errorf("updating calendar: %w", classifyStatus(resp.StatusCode))
	}
	data, err := readBoundedCalendarBody(resp.Body, maxPropfindBodySize, "Calendar PROPPATCH response is too large")
	if err != nil {
		return err
	}
	if err := validatePropfindMultiStatus(data, resp.StatusCode); err != nil {
		return err
	}
	var ms msMultistatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return NewError(CodeProtocolError, resp.StatusCode, "Calendar PROPPATCH response is malformed", nil)
	}
	// A top-level 207 does not prove that each property was stored. iCloud
	// answers one propstat per property, so a non-200 status fails closed.
	succeeded := false
	for _, response := range ms.Responses {
		for _, propstat := range response.Propstats {
			if !isOKStatus(propstat.Status) {
				return NewError(CodePartialFailure, 0, "iCloud refused a calendar property update", nil)
			}
			succeeded = true
		}
	}
	if !succeeded {
		return NewError(CodeProtocolError, resp.StatusCode, "Calendar PROPPATCH response reported no property status", nil)
	}
	return nil
}

// ValidateCalendarUpdate checks an update request before any network access.
func ValidateCalendarUpdate(cu *CalendarUpdate) error {
	if cu == nil {
		return NewValidationError("update cannot be nil")
	}
	if cu.Name == nil && cu.Color == nil && cu.Order == nil {
		return NewValidationError("nothing to update: supply name, color, or order")
	}
	if cu.Name != nil {
		if err := validateCalendarDisplayName(*cu.Name); err != nil {
			return err
		}
	}
	if cu.Color != nil {
		if _, err := NormalizeCalendarColor(*cu.Color); err != nil {
			return err
		}
	}
	return validateCalendarOrder(cu.Order)
}

// DeleteCalendar deletes one calendar collection. It refuses a calendar that
// still holds events unless DeleteEvents is set, it refuses any calendar whose
// current display name differs from ConfirmName, and it refuses to delete the
// last calendar that supports events.
//
// The member count comes from a preflight, not a transaction. The collection
// CTag is read with a Depth-0 PROPFIND before that preflight and again
// immediately before the DELETE. An unchanged CTag proves that no collection
// member changed between the two reads, so the count the caller accepted is
// still current. A changed CTag returns conflict and no DELETE.
//
// The order matters: the first CTag read must come before the count. A read
// after the count would already contain a change the count missed. iCloud
// returns no ETag for a calendar collection, and the recorded DELETE carried no
// If-Match, so a conditional DELETE is not available. One window remains: a
// change that lands after the second CTag read. It is a single request round
// trip, and no client can close it without server support for a conditional
// collection DELETE.
func (c *Client) DeleteCalendar(ctx context.Context, path string, opts *DeleteCalendarOptions) (DeleteCalendarResult, error) {
	if opts == nil {
		return DeleteCalendarResult{}, NewValidationError("delete options cannot be nil")
	}
	if strings.TrimSpace(opts.ConfirmName) == "" {
		return DeleteCalendarResult{}, NewValidationError("confirm_name is required: pass the exact calendar display name")
	}
	if len(opts.ConfirmName) > MaxCalendarNameLen {
		return DeleteCalendarResult{}, NewValidationError(fmt.Sprintf("confirm_name is too long (max %d UTF-8 bytes)", MaxCalendarNameLen))
	}
	if err := ValidateCalendarPath(path); err != nil {
		return DeleteCalendarResult{}, err
	}
	if err := c.discover(ctx); err != nil {
		return DeleteCalendarResult{}, err
	}
	if err := c.validateAgentCalendarPath(path); err != nil {
		return DeleteCalendarResult{}, err
	}
	if err := c.refuseHomeSetTarget(path); err != nil {
		return DeleteCalendarResult{}, err
	}

	ctag, err := c.calendarCTag(ctx, path)
	if err != nil {
		return DeleteCalendarResult{}, err
	}
	preflight, err := c.calendarCollectionPreflight(ctx, path)
	if err != nil {
		return DeleteCalendarResult{}, err
	}
	if preflight.name != opts.ConfirmName {
		return DeleteCalendarResult{}, NewValidationError("confirm_name does not match the current calendar display name")
	}
	result := DeleteCalendarResult{Name: preflight.name, Path: path, EventCount: preflight.members}
	if preflight.members > 0 && !opts.DeleteEvents {
		conflict := NewError(CodeConflict, http.StatusConflict,
			"calendar still contains events; not deleting it", nil)
		conflict.Details = map[string]string{
			"eventCount":     strconv.Itoa(preflight.members),
			"reconciliation": "Pass delete_events=true to delete the calendar and its events, or delete the events first.",
		}
		return DeleteCalendarResult{}, conflict
	}
	if preflight.vevent {
		remaining, err := c.countOtherVEventCalendars(ctx, path)
		if err != nil {
			return DeleteCalendarResult{}, err
		}
		if remaining == 0 {
			last := NewError(CodeConflict, http.StatusConflict,
				"this is the last calendar that supports events; not deleting it", nil)
			last.Details = map[string]string{
				"reason":         "last_calendar",
				"reconciliation": "Create another calendar that holds events first, then repeat the delete.",
			}
			return DeleteCalendarResult{}, last
		}
	}
	if err := c.confirmCalendarUnchanged(ctx, path, ctag); err != nil {
		return DeleteCalendarResult{}, err
	}
	if opts.DryRun {
		result.DryRun = true
		result.WouldMutate = true
		return result, nil
	}

	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return DeleteCalendarResult{}, NewError(CodeProtocolError, 0, "Calendar collection path is invalid", nil)
	}
	headers := make(http.Header)
	// RFC 4918 requires Depth: infinity for a collection delete. The probe
	// recorded 204 on a collection delete.
	headers.Set("Depth", "infinity")
	response, err := c.doCalendarRequest(ctx, http.MethodDelete, target, headers, nil, c.homeSetPath)
	if err != nil {
		return DeleteCalendarResult{}, fmt.Errorf("deleting calendar: %w", err)
	}
	resp := response.response
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return DeleteCalendarResult{}, fmt.Errorf("deleting calendar: %w", classifyStatus(resp.StatusCode))
	}
	result.Deleted = true
	return result, nil
}

// collectionPreflight is the read-only state a calendar delete checks before it
// dispatches.
type collectionPreflight struct {
	name    string
	members int
	// vevent reports whether the collection supports events. An unknown
	// component set counts as supporting events, so the last-calendar rule
	// stays conservative.
	vevent bool
}

// calendarCollectionPreflight reads the display name, the component set, the
// CTag, and the member count with one Depth-1 PROPFIND, which never fetches an
// event body.
func (c *Client) calendarCollectionPreflight(ctx context.Context, path string) (collectionPreflight, error) {
	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return collectionPreflight{}, NewError(CodeProtocolError, 0, "Calendar collection path is invalid", nil)
	}
	result, err := c.propfind(ctx, target, "1", propfindCollectionPreflightBody, c.homeSetPath)
	if err != nil {
		return collectionPreflight{}, err
	}
	wanted := strings.TrimSuffix(path, "/")
	preflight := collectionPreflight{}
	found := false
	for _, response := range result.multistatus.Responses {
		if discoveryResponseIncomplete(response) {
			return collectionPreflight{}, NewError(CodePartialFailure, 0, "Calendar collection read returned an incomplete result", nil)
		}
		prop := mergedOKProp(response)
		if prop == nil {
			return collectionPreflight{}, NewError(CodePartialFailure, 0, "Calendar collection read returned an incomplete result", nil)
		}
		resolved, rerr := c.resolveDAVHref(result.url, response.Href, c.homeSetPath)
		if rerr != nil {
			return collectionPreflight{}, rerr
		}
		href := strings.TrimSuffix(resolved.EscapedPath(), "/")
		if href == wanted {
			found = true
			preflight.name = prop.DisplayName
			preflight.vevent = prop.SupportedComps == nil || supportsVEvent(prop.SupportedComps)
			if prop.ResourceType == nil || prop.ResourceType.Calendar == nil {
				return collectionPreflight{}, NewValidationError("path does not name a calendar collection")
			}
			continue
		}
		if !strings.HasPrefix(href, wanted+"/") {
			return collectionPreflight{}, NewError(CodeProtocolError, 0, "Calendar collection listing returned an unexpected resource", nil)
		}
		preflight.members++
		if preflight.members > maxCollectionMembers {
			return collectionPreflight{}, NewError(CodePayloadTooLarge, 0, "Calendar collection exceeded its member limit", nil)
		}
	}
	if !found {
		return collectionPreflight{}, NewError(CodeProtocolError, 0, "Calendar collection listing omitted the collection itself", nil)
	}
	return preflight, nil
}

// countOtherVEventCalendars reports how many collections that support events
// would remain if path disappeared. The account has no server-designated
// default calendar, so a local count is the only protection against deleting
// the last calendar an event client can use.
func (c *Client) countOtherVEventCalendars(ctx context.Context, path string) (int, error) {
	calendars, err := c.ListCalendars(ctx)
	if err != nil {
		return 0, err
	}
	target := strings.TrimSuffix(path, "/")
	remaining := 0
	for _, calendar := range calendars {
		if strings.TrimSuffix(calendar.Path, "/") == target {
			continue
		}
		remaining++
	}
	return remaining, nil
}

// calendarCTag reads the collection CTag with one Depth-0 PROPFIND.
func (c *Client) calendarCTag(ctx context.Context, path string) (string, error) {
	target, err := resolvePathOnBase(c.shardBase, path)
	if err != nil {
		return "", NewError(CodeProtocolError, 0, "Calendar collection path is invalid", nil)
	}
	result, err := c.propfind(ctx, target, "0", propfindCollectionCTagBody, c.homeSetPath)
	if err != nil {
		return "", err
	}
	wanted := strings.TrimSuffix(path, "/")
	for _, response := range result.multistatus.Responses {
		if discoveryResponseIncomplete(response) {
			return "", NewError(CodePartialFailure, 0, "Calendar collection read returned an incomplete result", nil)
		}
		prop := mergedOKProp(response)
		if prop == nil {
			return "", NewError(CodePartialFailure, 0, "Calendar collection read returned an incomplete result", nil)
		}
		resolved, rerr := c.resolveDAVHref(result.url, response.Href, c.homeSetPath)
		if rerr != nil {
			return "", rerr
		}
		if strings.TrimSuffix(resolved.EscapedPath(), "/") != wanted {
			continue
		}
		return strings.TrimSpace(prop.CTag), nil
	}
	return "", nil
}

// confirmCalendarUnchanged re-reads the collection CTag immediately before the
// DELETE. A changed value means the event count the caller accepted is stale,
// so the delete stops with the conflict code and no request reach the
// collection.
func (c *Client) confirmCalendarUnchanged(ctx context.Context, path, ctag string) error {
	current, err := c.calendarCTag(ctx, path)
	if err != nil {
		return err
	}
	if ctag == "" || current == "" {
		refused := NewError(CodeProtocolError, 0,
			"iCloud returned no collection CTag, so this server cannot confirm that the calendar did not change", nil)
		refused.Details = map[string]string{
			"reconciliation": "Delete the events first, then call delete_calendar again on the empty calendar.",
		}
		return refused
	}
	if current != ctag {
		conflict := NewError(CodeConflict, http.StatusConflict,
			"calendar changed since the preflight; not deleting it", nil)
		conflict.Details = map[string]string{
			"reason":         "calendar_changed",
			"reconciliation": "Call delete_calendar again to repeat the preflight against the current calendar.",
		}
		return conflict
	}
	return nil
}

// refuseHomeSetTarget stops a mutation that would delete or rewrite the whole
// calendar home.
func (c *Client) refuseHomeSetTarget(path string) error {
	if strings.TrimSuffix(path, "/") == strings.TrimSuffix(c.homeSetPath, "/") {
		return NewValidationError("the calendar home collection is not a calendar")
	}
	return nil
}

func newCollectionSegment() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", NewError(CodeInternal, 0, "collection name generation failed", nil)
	}
	segment := hex.EncodeToString(buf)
	if len(segment) > maxCollectionSegmentBytes {
		return "", NewError(CodeInternal, 0, "collection name generation failed", nil)
	}
	return segment, nil
}

const propfindCollectionPreflightBody = `<?xml version="1.0" encoding="UTF-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:prop>
    <D:resourcetype/>
    <D:displayname/>
    <D:getetag/>
    <C:supported-calendar-component-set/>
  </D:prop>
</D:propfind>`

const propfindCollectionCTagBody = `<?xml version="1.0" encoding="UTF-8"?>
<D:propfind xmlns:D="DAV:" xmlns:CS="http://calendarserver.org/ns/">
  <D:prop>
    <CS:getctag/>
  </D:prop>
</D:propfind>`

func mkcalendarBody(nc *NewCalendar) string {
	var out strings.Builder
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	out.WriteString("\n")
	out.WriteString(`<C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:IC="http://apple.com/ns/ical/">`)
	out.WriteString("\n  <D:set><D:prop>\n")
	out.WriteString("    <D:displayname>")
	writeXMLEscaped(&out, nc.Name)
	out.WriteString("</D:displayname>\n")
	out.WriteString(`    <C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`)
	out.WriteString("\n")
	if nc.Color != "" {
		out.WriteString(`    <IC:calendar-color>` + nc.Color + "</IC:calendar-color>\n")
	}
	if nc.Order != nil {
		out.WriteString("    <IC:calendar-order>" + strconv.Itoa(*nc.Order) + "</IC:calendar-order>\n")
	}
	out.WriteString("  </D:prop></D:set>\n</C:mkcalendar>")
	return out.String()
}

func propertyUpdateBody(cu *CalendarUpdate) string {
	var out strings.Builder
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	out.WriteString("\n")
	out.WriteString(`<D:propertyupdate xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:IC="http://apple.com/ns/ical/">`)
	out.WriteString("\n  <D:set><D:prop>\n")
	if cu.Name != nil {
		out.WriteString("    <D:displayname>")
		writeXMLEscaped(&out, *cu.Name)
		out.WriteString("</D:displayname>\n")
	}
	if cu.Color != nil {
		out.WriteString("    <IC:calendar-color>" + *cu.Color + "</IC:calendar-color>\n")
	}
	if cu.Order != nil {
		out.WriteString("    <IC:calendar-order>" + strconv.Itoa(*cu.Order) + "</IC:calendar-order>\n")
	}
	out.WriteString("  </D:prop></D:set>\n</D:propertyupdate>")
	return out.String()
}

func writeXMLEscaped(out *strings.Builder, value string) {
	var buf bytes.Buffer
	if err := xml.EscapeText(&buf, []byte(value)); err != nil {
		return
	}
	out.WriteString(buf.String())
}
