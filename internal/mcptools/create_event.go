package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// maxAlarmMinutesBefore caps the alarm at 4 weeks before the event.
const maxAlarmMinutesBefore = 40320

func hasExplicitDateTimeOffset(value string) bool {
	if len(value) <= len("2006-01-02") {
		return false
	}
	rest := value[len("2006-01-02"):]
	return strings.ContainsAny(rest, "Zz+-")
}

func newCreateEventTool(defaultLoc *time.Location) mcp.Tool {
	return mcp.NewTool("create_event",
		mcp.WithDescription("Creates a timed or all-day event with recurrence, up to 5 alarms, and optional idempotent client UID. Existing UIDs conflict; attendees are unsupported."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(false),
		mcp.WithString("title", mcp.Required(), mcp.MinLength(1), mcp.MaxLength(icloud.MaxTitleLen), mcp.Description("Event title; max 500 UTF-8 bytes")),
		mcp.WithString("start", mcp.Required(), mcp.Description(datetimeParamDescription("Start time", defaultLoc)+" For all_day, a date (YYYY-MM-DD) or any datetime (date component used) is accepted.")),
		mcp.WithString("end", mcp.Required(), mcp.Description(datetimeParamDescription("End time", defaultLoc)+" Must be after start. For all_day, exclusive end date (day after the last day of the event).")),
		mcp.WithString("calendar", mcp.Required(), mcp.MaxLength(1024), mcp.Description("Calendar path from list_calendars; max 1024 UTF-8 bytes")),
		mcp.WithString("location", mcp.MaxLength(icloud.MaxLocationLen), mcp.Description("Location; max 1000 UTF-8 bytes")),
		mcp.WithString("notes", mcp.MaxLength(icloud.MaxNotesLen), mcp.Description("Notes; max 4000 UTF-8 bytes")),
		mcp.WithInteger("alarm_minutes_before", mcp.Min(0), mcp.Max(maxAlarmMinutesBefore), mcp.Description("Single alarm minutes before start")),
		mcp.WithString("alarms_minutes", mcp.Description("Comma-separated alarm offsets; max 5 total")),
		mcp.WithArray("alarms", mcp.MaxItems(icloud.MaxAlarms), mcp.Items(alarmItemsSchema()), mcp.Description(alarmsParamDescription)),
		withStructuredLocation("Apple map pin: title, address, latitude, longitude, and radius in metres. LOCATION follows the title unless location is set."),
		mcp.WithString("travel_duration", mcp.MaxLength(32), mcp.Description("Travel time as an iCalendar duration such as PT30M; up to 24 hours")),
		mcp.WithBoolean("all_day", mcp.DefaultBool(false), mcp.Description("If true, write an all-day event (VALUE=DATE)")),
		mcp.WithString("rrule", mcp.MaxLength(1024), mcp.Description("Raw RRULE without prefix; max 1024 UTF-8 bytes")),
		mcp.WithString("recurrence_frequency", mcp.Enum("daily", "weekly", "monthly", "yearly"), mcp.Description("Structured recurrence frequency")),
		mcp.WithInteger("recurrence_interval", mcp.DefaultNumber(1), mcp.Min(1), mcp.Max(366), mcp.Description("Structured recurrence interval")),
		mcp.WithInteger("recurrence_count", mcp.Min(1), mcp.Max(2000), mcp.Description("Structured recurrence COUNT (mutually exclusive with recurrence_until)")),
		mcp.WithString("recurrence_until", mcp.Description("UNTIL as RFC3339 or YYYY-MM-DD")),
		mcp.WithString("recurrence_by_day", mcp.Description("BYDAY list: MO,TU,WE,TH,FR,SA,SU")),
		mcp.WithString("recurrence_exceptions", mcp.Description("Comma-separated EXDATE datetimes")),
		mcp.WithString("status", mcp.Enum("TENTATIVE", "CONFIRMED", "CANCELLED"), mcp.Description("Event status")),
		mcp.WithString("transparency", mcp.Enum("OPAQUE", "TRANSPARENT"), mcp.Description("Time transparency")),
		mcp.WithString("url", mcp.MaxLength(icloud.MaxURLLen), mcp.Description("http(s) URL; max 2000 UTF-8 bytes")),
		mcp.WithString("timezone", mcp.MaxLength(255), mcp.Description("IANA timezone for timed writes; defaults to ICLOUD_MCP_DEFAULT_TZ for recurrence")),
		mcp.WithString("client_uid", mcp.MaxLength(icloud.MaxUIDLen), mcp.Description("Idempotent client UID; existing UID conflicts")),
		mcp.WithString("idempotency_key", mcp.MaxLength(icloud.MaxUIDLen), mcp.Description("Alias of client_uid")),
	)
}

type createEventResponse struct {
	Success  bool     `json:"success"`
	UID      string   `json:"uid"`
	Calendar string   `json:"calendar"`
	Warnings []string `json:"warnings,omitempty"`
}

func createEventHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		title, err := req.RequireString("title")
		if err != nil {
			logCalendarMutation(deps.Audit, "create_event", "", "", "denied")
			return errResult(deps.Redactor, "title parameter", err), nil
		}
		startStr, err := req.RequireString("start")
		if err != nil {
			logCalendarMutation(deps.Audit, "create_event", "", "", "denied")
			return errResult(deps.Redactor, "start parameter", err), nil
		}
		endStr, err := req.RequireString("end")
		if err != nil {
			logCalendarMutation(deps.Audit, "create_event", "", "", "denied")
			return errResult(deps.Redactor, "end parameter", err), nil
		}
		calendarPath, err := req.RequireString("calendar")
		if err != nil {
			logCalendarMutation(deps.Audit, "create_event", "", "", "denied")
			return errResult(deps.Redactor, "calendar parameter", err), nil
		}
		deny := func(context string, err error) (*mcp.CallToolResult, error) {
			logCalendarMutation(deps.Audit, "create_event", calendarPath, "", "denied")
			return errResult(deps.Redactor, context, err), nil
		}

		location, err := optionalStringArg(req, "location", "")
		if err != nil {
			return deny("validation", err)
		}
		notes, err := optionalStringArg(req, "notes", "")
		if err != nil {
			return deny("validation", err)
		}
		alarm, err := optionalIntArg(req, "alarm_minutes_before", 0)
		if err != nil {
			return deny("validation", err)
		}
		allDay, err := optionalBoolArg(req, "all_day", false)
		if err != nil {
			return deny("validation", err)
		}
		rrule, err := optionalStringArg(req, "rrule", "")
		if err != nil {
			return deny("validation", err)
		}
		status, err := optionalStringArg(req, "status", "")
		if err != nil {
			return deny("validation", err)
		}
		transp, err := optionalStringArg(req, "transparency", "")
		if err != nil {
			return deny("validation", err)
		}
		eventURL, err := optionalStringArg(req, "url", "")
		if err != nil {
			return deny("validation", err)
		}
		timezone, err := optionalStringArg(req, "timezone", "")
		if err != nil {
			return deny("validation", err)
		}
		clientUID, err := optionalStringArg(req, "client_uid", "")
		if err != nil {
			return deny("validation", err)
		}
		idempotencyKey, err := optionalStringArg(req, "idempotency_key", "")
		if err != nil {
			return deny("validation", err)
		}
		if idempotencyKey != "" {
			if clientUID != "" && clientUID != idempotencyKey {
				return deny("validation", errors.New("client_uid and idempotency_key must be identical when both are supplied"))
			}
			clientUID = idempotencyKey
		}

		if err := icloud.ValidateCalendarPath(calendarPath); err != nil {
			return deny("calendar parameter", err)
		}
		if err := authorizeCalendarWrite(deps.ResourceScopes, calendarPath); err != nil {
			return deny("authorization", err)
		}
		if err := icloud.ValidateWriteTextField("title", title, icloud.MaxTitleLen); err != nil {
			return deny("title parameter", err)
		}
		if title == "" {
			return deny("title parameter", fmt.Errorf("title cannot be empty"))
		}
		if err := icloud.ValidateWriteTextField("location", location, icloud.MaxLocationLen); err != nil {
			return deny("location parameter", err)
		}
		if err := icloud.ValidateWriteTextField("notes", notes, icloud.MaxNotesLen); err != nil {
			return deny("notes parameter", err)
		}
		if alarm < 0 || alarm > maxAlarmMinutesBefore {
			return deny("alarm_minutes_before parameter", fmt.Errorf("must be between 0 and %d (4 weeks)", maxAlarmMinutesBefore))
		}
		alarmList, aerr := optionalStringArg(req, "alarms_minutes", "")
		if aerr != nil {
			return deny("validation", aerr)
		}
		alarms, aerr := parseAlarmsMinutesList(alarmList)
		if aerr != nil {
			return deny("alarms_minutes parameter", aerr)
		}
		alarmSpecs, alarmsPresent, aerr2 := parseAlarmsArg(req)
		if aerr2 != nil {
			return deny("alarms parameter", aerr2)
		}
		if alarmsPresent && (alarmList != "" || alarm != 0) {
			return deny("alarms parameter", fmt.Errorf("alarms cannot be combined with alarm_minutes_before or alarms_minutes"))
		}
		structuredLocation, lerr := parseStructuredLocationArg(req)
		if lerr != nil {
			return deny("structured_location parameter", lerr)
		}
		travelDuration, terr := optionalStringArg(req, "travel_duration", "")
		if terr != nil {
			return deny("travel_duration parameter", terr)
		}
		structured, serr := parseStructuredRecurrence(req, deps.DefaultLocation)
		if serr != nil {
			return deny("validation", serr)
		}
		if rrule != "" {
			if err := icloud.ValidateRRULE(rrule); err != nil {
				return deny("rrule parameter", err)
			}
		}

		var start, end time.Time
		if allDay {
			start, err = parseAllDayDate("start", startStr, deps.DefaultLocation)
			if err != nil {
				return deny("validation", err)
			}
			end, err = parseAllDayDate("end", endStr, deps.DefaultLocation)
			if err != nil {
				return deny("validation", err)
			}
			// Exclusive end: a single-day event may send the same calendar
			// date for start and end; extend by one day.
			if end.Equal(start) {
				end = start.Add(24 * time.Hour)
			}
		} else {
			start, err = icloud.ParseDateTime("start", startStr, deps.DefaultLocation)
			if err != nil {
				return deny("validation", err)
			}
			end, err = icloud.ParseDateTime("end", endStr, deps.DefaultLocation)
			if err != nil {
				return deny("validation", err)
			}
		}
		if err := icloud.ValidateRange(start, end); err != nil {
			return deny("validation", err)
		}

		if !alarmsPresent {
			alarmSpecs = alarms
		}
		input := &icloud.EventInput{
			Title: title, Location: location, Notes: notes,
			StartTime: start, EndTime: end, AllDay: allDay,
			Timezone: timezone, Status: status, Transparency: transp,
			URL: eventURL, Recurrence: rrule, AlarmMinutes: alarm,
			Alarms: alarmSpecs, Structured: structured, ClientUID: clientUID,
			StructuredLocation: structuredLocation, TravelDuration: travelDuration,
		}
		// Local validate for status/url/uid/recurrence/alarms before network.
		vr := icloud.ValidateEventInputContext(ctx, input, deps.DefaultLocation)
		if vr.Interrupted != nil {
			return deny("validating event", vr.Interrupted)
		}
		if !vr.OK {
			return deny("validation", fmt.Errorf("%s", joinErrors(vr.Errors)))
		}
		// Prefer normalized RRULE from structured recurrence when present.
		finalRule := rrule
		var exDates []time.Time
		if structured != nil {
			finalRule = vr.Normalized.Recurrence
			// Re-run structured conversion for EXDATE times (Validate only warns).
			if built, ex, berr := icloud.StructuredRecurrenceToRRULEForStart(structured, deps.DefaultLocation, allDay); berr == nil {
				finalRule = built
				exDates = ex
			}
		}

		// Recurring timed events need a wall-clock zone. Apply DEFAULT_TZ only
		// when the caller gave an offset-free wall time; an explicit Z or
		// numeric offset keeps its fixed-instant policy.
		explicitOffset := hasExplicitDateTimeOffset(startStr) || hasExplicitDateTimeOffset(endStr)
		if timezone == "" && finalRule != "" && !allDay && !explicitOffset {
			if deps.DefaultLocation != nil && deps.DefaultLocation != time.UTC {
				timezone = deps.DefaultLocation.String()
			}
		}
		if timezone != "" {
			loc, lerr := time.LoadLocation(timezone)
			if lerr != nil {
				return deny("timezone parameter", fmt.Errorf("timezone must be an IANA timezone name, for example Europe/Paris"))
			}
			// A TZID write stores a bare wall time, so both bounds must survive
			// the first-fold resolution the reader applies. A second-fold
			// instant would re-read at a different instant; reject it before any
			// PUT (create sends If-None-Match: *). An all-day create stores
			// VALUE=DATE bounds and writes no TZID, so the rule does not apply
			// to it. This mirrors the !ne.AllDay condition in Client.CreateEvent.
			if !allDay {
				for _, bound := range []struct {
					field   string
					instant time.Time
				}{
					{field: "start", instant: start},
					{field: "end", instant: end},
				} {
					if verr := icloud.ValidateNamedTZIDRoundTrip("the "+bound.field+" offset", bound.instant, loc); verr != nil {
						return deny("validation", verr)
					}
				}
			}
		}
		ne := &icloud.NewEvent{
			Title:              title,
			Location:           location,
			Notes:              notes,
			StartTime:          start,
			EndTime:            end,
			AlarmMinutesBefore: alarm,
			Alarms:             alarmSpecs,
			StructuredLocation: structuredLocation,
			TravelDuration:     travelDuration,
			AllDay:             allDay,
			Recurrence:         finalRule,
			ExDates:            exDates,
			Status:             status,
			Transparency:       transp,
			URL:                eventURL,
			Timezone:           timezone,
			ClientUID:          clientUID,
			Prevalidated:       true,
		}

		uid, err := deps.Service.CreateEvent(ctx, calendarPath, ne)
		if err != nil {
			auditUID := clientUID
			if typed := icloud.AsICloudError(err); auditUID == "" && typed != nil && typed.Code == icloud.CodeOutcomeUnknown {
				auditUID = typed.Details["uid"]
			}
			logCalendarMutation(deps.Audit, "create_event", calendarPath, auditUID, calendarMutationErrorStatus(err))
			return errResult(deps.Redactor, "creating event", err), nil
		}
		logCalendarMutation(deps.Audit, "create_event", calendarPath, uid, "success")

		response := createEventResponse{Success: true, UID: uid, Calendar: calendarPath}
		if rrule != "" && timezone == "" && (explicitOffset || !icloud.IsNamedLocation(ne.StartTime.Location())) {
			response.Warnings = append(response.Warnings,
				"recurring event with an explicit offset and no IANA timezone is stored as a fixed UTC recurrence")
		}
		return writeCalendarJSON(deps.Redactor, response), nil
	}
}

// parseAllDayDate accepts YYYY-MM-DD or a full datetime (date component only)
// and returns midnight UTC on that calendar date for VALUE=DATE writing.
func parseAllDayDate(name, value string, defaultLoc *time.Location) (time.Time, error) {
	if t, err := time.ParseInLocation("2006-01-02", value, time.UTC); err == nil {
		return t, nil
	}
	t, err := icloud.ParseDateTime(name, value, defaultLoc)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid all-day %s: use YYYY-MM-DD or a datetime", name)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC), nil
}

func joinErrors(errs []string) string {
	if len(errs) == 0 {
		return "validation failed"
	}
	out := errs[0]
	for i := 1; i < len(errs); i++ {
		out += "; " + errs[i]
	}
	return out
}

// parseAlarmsMinutesList parses "15,60,1440" into AlarmSpec values.
func parseAlarmsMinutesList(s string) ([]icloud.AlarmSpec, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var out []icloud.AlarmSpec
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("alarms_minutes must be a comma-separated list of whole minutes from 0 to %d", maxAlarmMinutesBefore)
		}
		if n < 0 || n > maxAlarmMinutesBefore {
			return nil, fmt.Errorf("alarms_minutes entries must be between 0 and %d", maxAlarmMinutesBefore)
		}
		if n == 0 {
			continue
		}
		out = append(out, icloud.AlarmSpec{Trigger: fmt.Sprintf("-PT%dM", n)})
		if len(out) > icloud.MaxAlarms {
			return nil, fmt.Errorf("at most %d alarms allowed", icloud.MaxAlarms)
		}
	}
	return out, nil
}

// parseStructuredRecurrence reads optional structured recurrence MCP fields.
// Returns nil when frequency is empty.
func parseStructuredRecurrence(req mcp.CallToolRequest, defaultLoc *time.Location) (*icloud.StructuredRecurrence, error) {
	freqValue, err := optionalStringArg(req, "recurrence_frequency", "")
	if err != nil {
		return nil, err
	}
	freq := strings.TrimSpace(freqValue)
	interval, err := optionalIntArg(req, "recurrence_interval", 1)
	if err != nil {
		return nil, err
	}
	count, err := optionalIntArg(req, "recurrence_count", 0)
	if err != nil {
		return nil, err
	}
	until, err := optionalStringArg(req, "recurrence_until", "")
	if err != nil {
		return nil, err
	}
	byDay, err := optionalStringArg(req, "recurrence_by_day", "")
	if err != nil {
		return nil, err
	}
	exceptions, err := optionalStringArg(req, "recurrence_exceptions", "")
	if err != nil {
		return nil, err
	}
	if freq == "" {
		// Reject orphan structured fields without frequency.
		if until != "" || byDay != "" || exceptions != "" || count > 0 || interval > 1 {
			return nil, fmt.Errorf("recurrence_frequency is required when using structured recurrence fields")
		}
		return nil, nil
	}
	sr := &icloud.StructuredRecurrence{
		Frequency: freq,
		Interval:  interval,
		Count:     count,
		Until:     until,
	}
	if by := byDay; by != "" {
		for _, d := range strings.Split(by, ",") {
			d = strings.TrimSpace(d)
			if d != "" {
				sr.ByDay = append(sr.ByDay, d)
			}
		}
	}
	if ex := exceptions; ex != "" {
		for _, part := range strings.Split(ex, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				sr.Exceptions = append(sr.Exceptions, part)
			}
		}
	}
	_ = defaultLoc
	return sr, nil
}
