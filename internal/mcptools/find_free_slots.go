package mcptools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// maxExplicitFreeSlotCalendars bounds caller-controlled fan-out. Calendar
// discovery remains uncapped so omitting calendar selections still means all.
const maxExplicitFreeSlotCalendars = 10

func newFindFreeSlotsTool(defaultLoc *time.Location) mcp.Tool {
	return mcp.NewTool("find_free_slots",
		mcp.WithOutputSchema[freeSlotsResponse](),
		mcp.WithDescription("Finds free slots locally across calendars, with recurrence, working hours, buffers, and DST. Busy event details are never returned."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithString("start", mcp.Required(), mcp.Description(datetimeParamDescription("Search range start", defaultLoc))),
		mcp.WithString("end", mcp.Required(), mcp.Description(datetimeParamDescription("Search range end", defaultLoc)+" At most 366 days after start.")),
		mcp.WithInteger("duration_minutes", mcp.Required(), mcp.Min(1), mcp.Max(24*60), mcp.Description("Required free slot length in minutes")),
		mcp.WithString("calendar", mcp.Description("One calendar path")),
		mcp.WithString("calendars", mcp.Description("Up to 10 comma-separated paths; all calendars when omitted")),
		mcp.WithString("timezone", mcp.Description("IANA timezone; defaults to ICLOUD_MCP_DEFAULT_TZ")),
		mcp.WithString("working_hours_start", mcp.Description("Local workday start, HH:MM")),
		mcp.WithString("working_hours_end", mcp.Description("Local workday end, HH:MM; may cross midnight")),
		mcp.WithString("days_of_week", mcp.Description("Comma-separated 0=Sun..6=Sat or mon,tue,...; empty means all")),
		mcp.WithInteger("buffer_before_minutes", mcp.Min(0), mcp.Max(24*60), mcp.Description("Busy padding before events")),
		mcp.WithInteger("buffer_after_minutes", mcp.Min(0), mcp.Max(24*60), mcp.Description("Busy padding after events")),
		mcp.WithBoolean("include_all_day_busy", mcp.Description("Count all-day events as busy; default true")),
		mcp.WithInteger("limit", mcp.DefaultNumber(50), mcp.Min(1), mcp.Max(200), mcp.Description("Maximum returned slots")),
	)
}

type freeSlotsResponse struct {
	Count     int              `json:"count"`
	Slots     []freeSlotOutput `json:"slots"`
	Truncated bool             `json:"truncated,omitempty"`
}

type freeSlotOutput struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

func findFreeSlotsHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		startStr, err := req.RequireString("start")
		if err != nil {
			return errResult(deps.Redactor, "start parameter", err), nil
		}
		endStr, err := req.RequireString("end")
		if err != nil {
			return errResult(deps.Redactor, "end parameter", err), nil
		}
		loc := deps.DefaultLocation
		if tz := req.GetString("timezone", ""); tz != "" {
			l, lerr := time.LoadLocation(tz)
			if lerr != nil {
				return errResult(deps.Redactor, "validation", fmt.Errorf("timezone must be an IANA timezone name, for example Europe/Paris")), nil
			}
			loc = l
		}
		start, err := icloud.ParseDateTime("start", startStr, loc)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		end, err := icloud.ParseDateTime("end", endStr, loc)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		// Keep the instant but adopt the effective zone. Floating and
		// VALUE=DATE comparisons inside SearchEvents use this location.
		start = start.In(icloud.ResolveLocation(loc))
		end = end.In(icloud.ResolveLocation(loc))
		if err := icloud.ValidateRange(start, end); err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		durMin, err := optionalIntArg(req, "duration_minutes", 0)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		if durMin <= 0 {
			return errResult(deps.Redactor, "validation", fmt.Errorf("duration_minutes must be positive")), nil
		}
		if durMin > 24*60 {
			return errResult(deps.Redactor, "validation", fmt.Errorf("duration_minutes must be at most 1440 (24h)")), nil
		}
		bufBefore, err := optionalIntArg(req, "buffer_before_minutes", 0)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		bufAfter, err := optionalIntArg(req, "buffer_after_minutes", 0)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		if bufBefore < 0 || bufBefore > 24*60 {
			return errResult(deps.Redactor, "validation", fmt.Errorf("buffer_before_minutes must be between 0 and 1440")), nil
		}
		if bufAfter < 0 || bufAfter > 24*60 {
			return errResult(deps.Redactor, "validation", fmt.Errorf("buffer_after_minutes must be between 0 and 1440")), nil
		}
		bufferBefore := time.Duration(bufBefore) * time.Minute
		bufferAfter := time.Duration(bufAfter) * time.Minute
		queryStart := start.Add(-bufferAfter)
		queryEnd := end.Add(bufferBefore)
		if queryStart.Year() < 0 || queryStart.Year() > 9999 || queryEnd.Year() < 0 || queryEnd.Year() > 9999 {
			return errResult(deps.Redactor, "validation", fmt.Errorf("buffered search range is outside supported date bounds")), nil
		}
		if err := icloud.ValidateRange(queryStart, queryEnd); err != nil {
			return errResult(deps.Redactor, "validation", fmt.Errorf("buffered search range: %w", err)), nil
		}
		limit, err := optionalIntArg(req, "limit", 50)
		if err != nil || limit < 1 || limit > 200 {
			if err == nil {
				err = fmt.Errorf("limit must be between 1 and 200")
			}
			return errResult(deps.Redactor, "validation", err), nil
		}
		includeAllDayBusy, err := optionalBoolArg(req, "include_all_day_busy", true)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		opts := icloud.FreeSlotOptions{
			RangeStart:        start,
			RangeEnd:          end,
			Duration:          time.Duration(durMin) * time.Minute,
			Location:          loc,
			BufferBefore:      bufferBefore,
			BufferAfter:       bufferAfter,
			IncludeAllDayBusy: includeAllDayBusy,
			Limit:             limit + 1,
			ProbeExtra:        true,
		}
		if whs := req.GetString("working_hours_start", ""); whs != "" {
			m, e := icloud.ParseWorkingHours("working_hours_start", whs)
			if e != nil {
				return errResult(deps.Redactor, "validation", e), nil
			}
			opts.WorkingHourStart = m
		}
		if whe := req.GetString("working_hours_end", ""); whe != "" {
			m, e := icloud.ParseWorkingHours("working_hours_end", whe)
			if e != nil {
				return errResult(deps.Redactor, "validation", e), nil
			}
			opts.WorkingHourEnd = m
		}
		if dow := req.GetString("days_of_week", ""); dow != "" {
			days, e := parseDaysOfWeek(dow)
			if e != nil {
				return errResult(deps.Redactor, "validation", e), nil
			}
			opts.DaysOfWeek = days
		}
		if err := icloud.ValidateFreeSlotOptions(opts); err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		// Check every other argument first: without an explicit selection,
		// the calendar selection lists calendars.
		paths, err := resolveCalendarPaths(ctx, deps, req)
		if err != nil {
			return errResult(deps.Redactor, "calendars", err), nil
		}
		if err := calendarContextError(ctx); err != nil {
			return errResult(deps.Redactor, "searching events", err), nil
		}

		busy, err := collectAvailabilityIntervals(ctx, paths, func(ctx context.Context, path string) (icloud.SearchResult, error) {
			return deps.Service.SearchEvents(ctx, path, queryStart, queryEnd, nil)
		}, availabilityOptions{
			IncludeAllDay: opts.IncludeAllDayBusy,
			BufferBefore:  opts.BufferBefore,
			BufferAfter:   opts.BufferAfter,
			Location:      opts.Location,
		})
		if err != nil {
			return errResult(deps.Redactor, "searching events", err), nil
		}
		// collectAvailabilityIntervals checks the context too. This check
		// covers a cancellation after its last check.
		if err := calendarContextError(ctx); err != nil {
			return errResult(deps.Redactor, "searching events", err), nil
		}
		slots, err := icloud.FindFreeSlots(busy, opts)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		truncated := len(slots) > limit
		if truncated {
			slots = slots[:limit]
		}
		out := freeSlotsResponse{Count: len(slots), Slots: make([]freeSlotOutput, 0, len(slots)), Truncated: truncated}
		for _, s := range slots {
			out.Slots = append(out.Slots, freeSlotOutput{
				Start: icloud.FormatEventTime(s.Start, false, opts.Location),
				End:   icloud.FormatEventTime(s.End, false, opts.Location),
			})
		}
		return writeCalendarJSON(deps.Redactor, out), nil
	}
}

func resolveCalendarPaths(ctx context.Context, deps Deps, req mcp.CallToolRequest) ([]string, error) {
	var paths []string
	seen := make(map[string]struct{})
	// Path validation makes no request, so it keeps priority over the context
	// check in selectCalendarReadPaths and in the handler.
	add := func(path string) error {
		path = strings.TrimSpace(path)
		if path == "" {
			return nil
		}
		if err := icloud.ValidateCalendarPath(path); err != nil {
			return icloud.NewValidationError(err.Error())
		}
		if _, ok := seen[path]; ok {
			return nil
		}
		if len(paths) >= maxExplicitFreeSlotCalendars {
			return icloud.NewValidationError(fmt.Sprintf("calendar selection must contain at most %d unique paths", maxExplicitFreeSlotCalendars))
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
		return nil
	}

	args := req.GetArguments()
	_, hasCalendars := args["calendars"]
	_, hasCalendar := args["calendar"]
	if multi := req.GetString("calendars", ""); hasCalendars {
		for _, p := range strings.Split(multi, ",") {
			if err := add(p); err != nil {
				return nil, err
			}
		}
	}
	if hasCalendar {
		if err := add(req.GetString("calendar", "")); err != nil {
			return nil, err
		}
	}
	if hasCalendars || hasCalendar {
		if len(paths) == 0 {
			return nil, icloud.NewValidationError("calendar selection must contain at least one non-empty path")
		}
	}
	paths, err := selectCalendarReadPaths(ctx, deps, paths)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no calendars are available for free-slot search")
	}
	return paths, nil
}

func parseDaysOfWeek(s string) ([]time.Weekday, error) {
	var out []time.Weekday
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if part == "" {
			continue
		}
		switch part {
		case "0", "sun", "sunday":
			out = append(out, time.Sunday)
		case "1", "mon", "monday":
			out = append(out, time.Monday)
		case "2", "tue", "tuesday":
			out = append(out, time.Tuesday)
		case "3", "wed", "wednesday":
			out = append(out, time.Wednesday)
		case "4", "thu", "thursday":
			out = append(out, time.Thursday)
		case "5", "fri", "friday":
			out = append(out, time.Friday)
		case "6", "sat", "saturday":
			out = append(out, time.Saturday)
		default:
			return nil, fmt.Errorf("days_of_week must be a comma-separated list of days: sun to sat, sunday to saturday, or 0 to 6 with 0 for Sunday")
		}
	}
	return out, nil
}
