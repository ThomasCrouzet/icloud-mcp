package icloud

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// propfindCalendarsBody requests resourcetype/displayname/Apple color and
// order/supported components/quota/timezone on the calendar-home-set
// (Depth: 1). go-webdav v0.7.0 (caldav.Calendar) did not expose the color. The
// custom PROPFIND also keeps the shard, href, and completeness checks of
// list_calendars.
//
// Every requested property except calendar-description was recorded as
// supported by the live probe. calendar-description returned 404 on both the
// home set and a calendar; it stays in the request only so an account that
// serves it still populates Calendar.Description.
const propfindCalendarsBody = `<?xml version="1.0" encoding="UTF-8"?>
<A:propfind xmlns:A="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:IC="http://apple.com/ns/ical/">
  <A:prop>
    <A:resourcetype/>
    <A:displayname/>
    <A:quota-available-bytes/>
    <C:calendar-description/>
    <C:calendar-timezone/>
    <C:supported-calendar-component-set/>
    <IC:calendar-color/>
    <IC:calendar-order/>
  </A:prop>
</A:propfind>`

// ListCalendars lists the account's calendars, filtering out technical
// collections (schedule-inbox/outbox, notifications) and VTODO-only
// collections (leftover Reminders).
func (c *Client) ListCalendars(ctx context.Context) ([]Calendar, error) {
	if err := c.discover(ctx); err != nil {
		return nil, err
	}

	target, err := resolvePathOnBase(c.shardBase, c.homeSetPath)
	if err != nil {
		return nil, NewError(CodeProtocolError, 0, "discovered Calendar home-set URL is invalid", nil)
	}
	response, err := c.propfind(ctx, target, "1", propfindCalendarsBody, c.homeSetPath)
	if err != nil {
		return nil, fmt.Errorf("listing calendars: %w", err)
	}

	var out []Calendar
	for _, r := range response.multistatus.Responses {
		if discoveryResponseIncomplete(r) {
			return nil, NewError(CodePartialFailure, 0, "Calendar discovery returned an incomplete collection result", nil)
		}
		prop := mergedOKProp(r)
		if prop == nil {
			return nil, NewError(CodePartialFailure, 0, "Calendar discovery returned an incomplete collection result", nil)
		}
		if prop.ResourceType == nil || prop.ResourceType.Calendar == nil {
			continue // not a calendar collection
		}
		if prop.ResourceType.ScheduleInbox != nil || prop.ResourceType.ScheduleOutbox != nil {
			continue
		}
		resolved, err := c.resolveDAVHref(response.url, r.Href, c.homeSetPath)
		if err != nil {
			return nil, err
		}
		// Resource type, not the arbitrary URL name, determines the class.
		// A normal VEVENT calendar under /inbox/ or /notification/ is valid;
		// scheduling Inbox/Outbox are excluded by their resourcetype above.
		path := resolved.EscapedPath()
		if prop.SupportedComps != nil && !supportsVEvent(prop.SupportedComps) {
			continue // VTODO-only (Reminders) or another component set without VEVENT
		}
		out = append(out, Calendar{
			Path:                path,
			Name:                prop.DisplayName,
			Description:         prop.CalendarDescription,
			Color:               prop.CalendarColor,
			Order:               parseCalendarOrder(prop.CalendarOrder),
			QuotaAvailableBytes: parseQuota(prop.QuotaAvailableBytes),
			Timezone:            timezoneID(prop.CalendarTimezone),
			Components:          componentNames(prop.SupportedComps),
		})
	}
	return out, nil
}

// discoveryResponseIncomplete reports a failed response or a failed critical
// resourcetype property. A 404 for an optional description/color is allowed
// when the resource type itself succeeded.
func discoveryResponseIncomplete(r msResponse) bool {
	if status := strings.TrimSpace(r.Status); status != "" && !isOKStatus(status) {
		return true
	}
	success := false
	for _, propstat := range r.Propstats {
		if isOKStatus(propstat.Status) {
			success = true
			continue
		}
		if propstat.Prop.ResourceType != nil {
			return true
		}
	}
	return !success
}

func supportsVEvent(s *msSupportedSet) bool {
	if len(s.Comps) == 0 {
		// Property present but empty: do not filter overzealously.
		return true
	}
	for _, comp := range s.Comps {
		if comp.Name == "VEVENT" {
			return true
		}
	}
	return false
}

// parseCalendarOrder reads apple:calendar-order. An absent or unparsable value
// becomes zero, which the schema omits; a negative value is never reported.
func parseCalendarOrder(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 0 || value > MaxCalendarOrder {
		return 0
	}
	return value
}

// parseQuota reads DAV:quota-available-bytes. An absent, unparsable, or
// negative value becomes zero, which the schema omits.
func parseQuota(raw string) int64 {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value < 0 {
		return 0
	}
	return value
}

// maxTimezoneIDBytes bounds the TZID reported for a collection.
const maxTimezoneIDBytes = 255

// timezoneID extracts the first TZID from a calendar-timezone VCALENDAR value.
// The whole property is a VTIMEZONE object with historical rules; returning it
// verbatim would bloat every list_calendars result, so only the identifier is
// reported.
func timezoneID(raw string) string {
	if raw == "" {
		return ""
	}
	unfolded := strings.ReplaceAll(raw, "\r\n ", "")
	unfolded = strings.ReplaceAll(unfolded, "\n ", "")
	for _, line := range strings.Split(unfolded, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if !strings.HasPrefix(line, "TZID:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, "TZID:"))
		if value == "" || len(value) > maxTimezoneIDBytes {
			return ""
		}
		return value
	}
	return ""
}

// maxComponentNames bounds the reported component set.
const maxComponentNames = 8

// componentNames reports supported-calendar-component-set members. Values are
// bounded and never echoed beyond their own name.
func componentNames(set *msSupportedSet) []string {
	if set == nil || len(set.Comps) == 0 {
		return nil
	}
	out := make([]string, 0, len(set.Comps))
	for _, comp := range set.Comps {
		name := strings.TrimSpace(comp.Name)
		if name == "" || len(name) > 32 {
			continue
		}
		out = append(out, name)
		if len(out) >= maxComponentNames {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
