package mcptools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

const maxExplicitSearchCalendars = 10

func newSearchEventsTool(defaultLoc *time.Location) mcp.Tool {
	return mcp.NewTool("search_events",
		mcp.WithOutputSchema[searchEventsResponse](),
		mcp.WithDescription("Searches events over a range. Recurrence expands by default; occurrences carry recurrenceId and calendar for follow-up calls. Results are sorted, capped at 400 and 256 KiB, and may report truncation or partial calendar failures."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithString("start", mcp.Required(), mcp.Description(datetimeParamDescription("Range start", defaultLoc))),
		mcp.WithString("end", mcp.Required(), mcp.Description(datetimeParamDescription("Range end", defaultLoc)+" At most 366 days after start.")),
		mcp.WithString("calendar", mcp.Description("One calendar path; all calendars when omitted")),
		mcp.WithString("calendars", mcp.Description("Up to 10 comma-separated paths; merged with calendar")),
		mcp.WithString("query", mcp.MaxLength(icloud.MaxQueryLen), mcp.Description("Case-insensitive title/location/notes filter; max 200 UTF-8 bytes")),
		mcp.WithString("uid", mcp.MaxLength(icloud.MaxUIDLen), mcp.Description("Exact UID filter; max 255 UTF-8 bytes")),
		mcp.WithString("status", mcp.Enum("TENTATIVE", "CONFIRMED", "CANCELLED"), mcp.Description("Status filter")),
		mcp.WithBoolean("all_day", mcp.Description("Keep all-day (true) or timed (false) events")),
		mcp.WithBoolean("include_cancelled", mcp.DefaultBool(true), mcp.Description("Include CANCELLED events")),
		mcp.WithBoolean("busy_only", mcp.DefaultBool(false), mcp.Description("Exclude TRANSPARENT events")),
		mcp.WithBoolean("compact", mcp.DefaultBool(false), mcp.Description("Omit notes; recommended for wide ranges")),
		mcp.WithBoolean("expand_recurrence", mcp.DefaultBool(true), mcp.Description("Expand recurring occurrences")),
		mcp.WithInteger("limit", mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(icloud.MaxResults), mcp.Description("Page size; max 400")),
		mcp.WithInteger("offset", mcp.DefaultNumber(0), mcp.Min(0), mcp.Description("Pagination offset")),
		mcp.WithString("cursor", mcp.MaxLength(maxSearchCursorTokenLen), mcp.Description("Opaque continuation from a previous search_events result. Use start for the first cursor page. Requires calendar or calendars, offset 0, and the same filters. Expires after 5 minutes.")),
	)
}

type searchEventDTO struct {
	Calendar       string `json:"calendar"`
	UID            string `json:"uid"`
	Title          string `json:"title"`
	Location       string `json:"location,omitempty"`
	Notes          string `json:"notes,omitempty"`
	NotesTruncated bool   `json:"notesTruncated,omitempty"`
	StartTime      string `json:"start"`
	EndTime        string `json:"end"`
	AllDay         bool   `json:"allDay,omitempty"`
	IsFloating     bool   `json:"isFloating,omitempty"`
	DSTAdjusted    bool   `json:"dstAdjusted,omitempty"`
	Recurrence     string `json:"recurrence,omitempty"`
	RecurrenceID   string `json:"recurrenceId,omitempty"`
	IsOverride     bool   `json:"isOverride,omitempty"`
	Timezone       string `json:"timezone,omitempty"`
	Status         string `json:"status,omitempty"`
	Transparency   string `json:"transparency,omitempty"`
	URL            string `json:"url,omitempty"`
	ETag           string `json:"etag,omitempty"`
}

type searchEventsResponse struct {
	Count                int              `json:"count"`
	Total                int              `json:"total"`
	Offset               int              `json:"offset"`
	Limit                int              `json:"limit"`
	Truncated            bool             `json:"truncated"`
	TruncatedByExpansion bool             `json:"truncatedByExpansion,omitempty"`
	MultiCalendarCapped  bool             `json:"multiCalendarCapped,omitempty"`
	PartialFailure       bool             `json:"partialFailure,omitempty"`
	NextCursor           string           `json:"nextCursor,omitempty"`
	Warnings             []string         `json:"warnings,omitempty"`
	Events               []searchEventDTO `json:"events"`
}

func searchEventsHandler(deps Deps) server.ToolHandlerFunc {
	return searchEventsHandlerWithCodec(deps, newSearchCursorCodec())
}

func searchEventsHandlerWithCodec(deps Deps, cursorCodec *searchCursorCodec) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		startStr, err := req.RequireString("start")
		if err != nil {
			return errResult(deps.Redactor, "start parameter", err), nil
		}
		endStr, err := req.RequireString("end")
		if err != nil {
			return errResult(deps.Redactor, "end parameter", err), nil
		}
		start, err := icloud.ParseDateTime("start", startStr, deps.DefaultLocation)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		end, err := icloud.ParseDateTime("end", endStr, deps.DefaultLocation)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		effective := icloud.ResolveLocation(deps.DefaultLocation)
		// Keep the instant but adopt the configured zone so floating and
		// VALUE=DATE filtering uses one effective civil-time policy.
		start = start.In(effective)
		end = end.In(effective)
		if err := icloud.ValidateRange(start, end); err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}

		cursorMode, cursorToken, err := readSearchCursorArg(req)
		if err != nil {
			return errResult(deps.Redactor, "cursor parameter", err), nil
		}
		if cursorMode && !hasExplicitSearchSelection(req) {
			return errResult(deps.Redactor, "validation", searchCursorValidationError(
				searchCursorReasonSelectionRequired, "cursor requires a nonempty calendar or calendars selection")), nil
		}
		if cursorMode && !cursorCodec.available() {
			return errResult(deps.Redactor, "cursor parameter", searchCursorUnavailableError()), nil
		}

		query := req.GetString("query", "")
		if err := icloud.ValidateTextField("query", query, icloud.MaxQueryLen); err != nil {
			return errResult(deps.Redactor, "query parameter", err), nil
		}
		uidFilter := req.GetString("uid", "")
		if uidFilter != "" {
			if err := icloud.ValidateUID(uidFilter); err != nil {
				return errResult(deps.Redactor, "uid parameter", err), nil
			}
		}
		statusFilter := strings.ToUpper(strings.TrimSpace(req.GetString("status", "")))
		if statusFilter != "" && statusFilter != "TENTATIVE" && statusFilter != "CONFIRMED" && statusFilter != "CANCELLED" {
			return errResult(deps.Redactor, "validation", fmt.Errorf("status must be TENTATIVE, CONFIRMED, or CANCELLED")), nil
		}
		includeCancelled, err := optionalBoolArg(req, "include_cancelled", true)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		busyOnly, err := optionalBoolArg(req, "busy_only", false)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		compact, err := optionalBoolArg(req, "compact", false)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		// expand_recurrence defaults true when omitted.
		expandRecurrence, err := optionalBoolArg(req, "expand_recurrence", true)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		searchOpts := &icloud.SearchOptions{ExpandRecurrence: expandRecurrence}
		filterAllDay := false
		allDayWanted := false
		if _, ok := req.GetArguments()["all_day"]; ok {
			allDayWanted, err = optionalBoolArg(req, "all_day", false)
			if err != nil {
				return errResult(deps.Redactor, "validation", err), nil
			}
			filterAllDay = true
		}

		limit, err := optionalIntArg(req, "limit", 100)
		if err != nil || limit < 1 || limit > icloud.MaxResults {
			if err == nil {
				err = fmt.Errorf("limit must be between 1 and %d", icloud.MaxResults)
			}
			return errResult(deps.Redactor, "validation", err), nil
		}
		offset, err := optionalIntArg(req, "offset", 0)
		if err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		if offset < 0 {
			return errResult(deps.Redactor, "validation", fmt.Errorf("offset must be non-negative")), nil
		}
		if cursorMode && offset != 0 {
			return errResult(deps.Redactor, "validation", searchCursorValidationError(
				searchCursorReasonOffsetNotAllowed, "cursor requires offset 0")), nil
		}

		// Check every other argument first: without an explicit selection,
		// the calendar selection lists calendars.
		calendarPaths, err := resolveSearchCalendars(ctx, deps, req)
		if err != nil {
			return errResult(deps.Redactor, "calendars", err), nil
		}
		if cursorMode && len(calendarPaths) == 0 {
			return errResult(deps.Redactor, "validation", searchCursorValidationError(
				searchCursorReasonSelectionRequired, "cursor requires a nonempty calendar or calendars selection")), nil
		}
		singleCalendar := req.GetString("calendar", "") != "" || req.GetString("calendars", "") != ""

		var cursorQuery searchCursorDigest
		var cursorPosition searchCursorDigest
		cursorGeneration := ""
		haveCursorPosition := false
		if cursorMode {
			scopeValues, scopeRestricted := calendarReadScope(deps.ResourceScopes)
			cursorQuery = searchCursorQueryDigest(start, end, calendarPaths, query, uidFilter,
				statusFilter, filterAllDay, allDayWanted, includeCancelled, busyOnly,
				compact, expandRecurrence, scopeValues, scopeRestricted)
			if cursorToken != "" {
				position, generation, reason, verifyErr := cursorCodec.verify(cursorToken, cursorQuery)
				if verifyErr != nil {
					return errResult(deps.Redactor, "cursor", verifyErr), nil
				}
				if reason != "" {
					return errResult(deps.Redactor, "validation", searchCursorValidationError(
						reason, searchCursorMessage(reason))), nil
				}
				cursorPosition = position
				cursorGeneration = generation
				haveCursorPosition = true
			}
		}

		var all []icloud.Event
		var truncatedByExpansion bool
		var multiCalendarCapped bool
		var warnings []string
		var partialFailure bool
		var materializationOverflow bool
		multi := len(calendarPaths) > 1 || !singleCalendar
		var snapshot searchScanSnapshot
		useSnapshot := false
		if cursorMode && haveCursorPosition {
			cached, ok := cursorCodec.loadScan(cursorQuery, cursorGeneration)
			if !ok {
				// The original generation expired or was evicted. Never rebase
				// this token onto a newer snapshot with the same query.
				return errResult(deps.Redactor, "validation", searchCursorValidationError(
					searchCursorReasonStale, searchCursorMessage(searchCursorReasonStale))), nil
			}
			snapshot, useSnapshot = cached, true
		}
		// Validation runs first. A caller that has gone away gets a timeout
		// result and no Calendar request.
		if err := calendarContextError(ctx); err != nil {
			return errResult(deps.Redactor, "searching events", err), nil
		}
		var fatal *mcp.CallToolResult
		if !useSnapshot {
			parallelCalendarReadsWaves(ctx, calendarPaths, func(ctx context.Context, path string) (icloud.SearchResult, error) {
				return deps.Service.SearchEvents(ctx, path, start, end, searchOpts)
			}, func(i int, result icloud.SearchResult, err error) bool {

				if err != nil {
					// Do not mask an authentication or security error as a warning.
					if ie := icloud.AsICloudError(err); ie != nil {
						switch ie.Code {
						case icloud.CodeAuthenticationRefused, icloud.CodeForbidden,
							icloud.CodeAuthentication, icloud.CodeAuthorization,
							icloud.CodePayloadTooLarge, icloud.CodeProtocolError:
							fatal = errResult(deps.Redactor, "searching events", err)
							return false
						}
					}
					if !multi {
						fatal = errResult(deps.Redactor, "searching events", err)
						return false
					}
					partialFailure = true
					// Do not echo full calendar paths in warnings (audit policy).
					// Agents already know selected calendars from args or
					// list_calendars; index correlates multi-calendar failures.
					warnings = append(warnings, deps.Redactor.Redact(fmt.Sprintf(
						"calendar[%d] query failed: %v", i, err)))
					return true
				}
				if result.TruncatedByExpansion {
					truncatedByExpansion = true
				}
				batch := result.Events
				for j := range batch {
					batch[j].Calendar = calendarPaths[i]
				}
				if query != "" {
					batch = filterByQuery(batch, query)
				}
				batch = filterEventsAdvanced(batch, uidFilter, statusFilter, filterAllDay, allDayWanted, includeCancelled, busyOnly)
				// Always query every selected calendar (fairness). Cap in-memory
				// accumulation after filters; overflow fails closed below.
				if !materializationOverflow {
					if len(all)+len(batch) > icloud.MaxMultiSearchMaterialized {
						materializationOverflow = true
					} else {
						all = append(all, batch...)
					}
				}
				if materializationOverflow {
					// Definitive overflow: do not schedule another wave.
					return false
				}
				return true
			})
		}
		if fatal != nil {
			return fatal, nil
		}
		if err := calendarContextError(ctx); err != nil {
			return errResult(deps.Redactor, "searching events", err), nil
		}
		if materializationOverflow {
			return errResult(deps.Redactor, "searching events", icloud.NewError(
				icloud.CodePayloadTooLarge, 0,
				fmt.Sprintf("multi-calendar search exceeded the %d-event materialization budget; narrow the range or calendar selection",
					icloud.MaxMultiSearchMaterialized),
				nil,
			)), nil
		}
		if multi && partialFailure && len(all) == 0 && len(warnings) > 0 {
			return errResult(deps.Redactor, "searching events", icloud.NewError(
				icloud.CodePartialFailure, 0,
				"all calendars failed: "+strings.Join(warnings, "; "), nil,
			)), nil
		}

		if cursorMode {
			var rows []searchCursorRow
			if useSnapshot {
				rows = snapshot.rows
				warnings = append([]string(nil), snapshot.warnings...)
				truncatedByExpansion = snapshot.truncatedByExpansion
				partialFailure = snapshot.partialFailure
			} else {
				rows = make([]searchCursorRow, len(all))
				for i := range all {
					rows[i] = newSearchCursorRow(all[i])
				}
				sortSearchCursorRows(rows)
				rows = collapseSearchCursorRows(rows)
				// The floating/DST warning describes the whole completed
				// scan. Add it before the snapshot is stored so every
				// continuation page replays the same warning. A later page
				// has no raw events to recount.
				if warning := floatingTimeWarning(all); warning != "" {
					warnings = append(warnings, warning)
				}
				if warning := notesTruncatedWarning(all); warning != "" {
					warnings = append(warnings, warning)
				}
				// Cache only a complete multi-calendar scan. A partial failure
				// is retried on the next page instead of freezing an incomplete
				// snapshot.
				if !partialFailure {
					cursorGeneration = cursorCodec.storeScan(cursorQuery, searchScanSnapshot{
						rows:                 rows,
						warnings:             append([]string(nil), warnings...),
						truncatedByExpansion: truncatedByExpansion,
						partialFailure:       partialFailure,
					})
				}
			}
			total := len(rows)
			pageStart := 0
			if haveCursorPosition {
				index, ok := findSearchCursorRow(rows, cursorPosition)
				if !ok {
					return errResult(deps.Redactor, "validation", searchCursorValidationError(
						searchCursorReasonStale, searchCursorMessage(searchCursorReasonStale))), nil
				}
				pageStart = index + 1
			}
			if pageStart > total {
				pageStart = total
			}
			pageEnd := pageStart + limit
			if pageEnd > total {
				pageEnd = total
			}
			page := make([]icloud.Event, pageEnd-pageStart)
			for i := pageStart; i < pageEnd; i++ {
				page[i-pageStart] = rows[i].event
			}
			truncated := pageEnd < total || truncatedByExpansion || partialFailure
			resp := searchEventsResponse{
				Count:                len(page),
				Total:                total,
				Offset:               0,
				Limit:                limit,
				Truncated:            truncated,
				TruncatedByExpansion: truncatedByExpansion,
				PartialFailure:       partialFailure,
				Warnings:             warnings,
				Events:               eventsToDTO(page, compact, deps.DefaultLocation),
			}
			if partialFailure || truncatedByExpansion {
				encoded, fitErr := fitSearchEventsJSON(deps.Redactor, &resp, 0)
				if fitErr != nil {
					return errResult(deps.Redactor, "formatting response", fitErr), nil
				}
				if len(page) > 0 && len(resp.Events) == 0 {
					resp.Warnings = append(resp.Warnings,
						"serialized result exceeded 256 KiB; narrow the range, use compact, or select fewer calendars")
					resp.Truncated = true
					encoded, err = json.Marshal(&resp)
					if err != nil {
						return errResult(deps.Redactor, "formatting response", err), nil
					}
				}
				return writeCalendarEncoded(deps.Redactor, encoded), nil
			}
			if len(page) == 0 {
				return writeSearchEventsJSON(deps.Redactor, &resp, 0), nil
			}
			encoded, fitErr := fitSearchEventsJSON(deps.Redactor, &resp, maxSearchCursorEnvelopeBytes)
			if fitErr != nil {
				return errResult(deps.Redactor, "formatting response", fitErr), nil
			}
			if len(resp.Events) == 0 {
				resp.Warnings = append(resp.Warnings,
					"serialized result exceeded 256 KiB; narrow the range, use compact, or select fewer calendars")
				resp.Truncated = true
				encoded, err = json.Marshal(&resp)
				if err != nil {
					return errResult(deps.Redactor, "formatting response", err), nil
				}
				return writeCalendarEncoded(deps.Redactor, encoded), nil
			}
			lastIndex := pageStart + len(resp.Events) - 1
			if lastIndex+1 < total && cursorGeneration != "" {
				token, mintErr := cursorCodec.mint(cursorQuery, rows[lastIndex].digest, cursorGeneration)
				if mintErr != nil {
					return errResult(deps.Redactor, "cursor", mintErr), nil
				}
				resp.NextCursor = token
				resp.Truncated = true
				encoded, err = json.Marshal(&resp)
				if err != nil {
					return errResult(deps.Redactor, "formatting response", err), nil
				}
			}
			if lastIndex+1 < total && cursorGeneration == "" {
				resp.Warnings = append(resp.Warnings,
					"the result snapshot exceeded the 32 MiB cursor cache budget; narrow the range or use compact mode")
				resp.Truncated = true
				encoded, err = json.Marshal(&resp)
				if err != nil {
					return errResult(deps.Redactor, "formatting response", err), nil
				}
			}
			if len(redact(deps.Redactor, string(encoded))) > maxCalendarResultBytes {
				resp.NextCursor = ""
				resp.Truncated = true
				encoded, fitErr = fitSearchEventsJSON(deps.Redactor, &resp, 0)
				if fitErr != nil {
					return errResult(deps.Redactor, "formatting response", fitErr), nil
				}
			}
			return writeCalendarEncoded(deps.Redactor, encoded), nil
		}

		// Stable sort: start ascending, then UID, calendar, then title. The
		// calendar tie-breaker keeps identical events from different
		// collections in a deterministic order.
		sort.SliceStable(all, func(i, j int) bool {
			if !all[i].StartTime.Equal(all[j].StartTime) {
				return all[i].StartTime.Before(all[j].StartTime)
			}
			if all[i].UID != all[j].UID {
				return all[i].UID < all[j].UID
			}
			if all[i].Calendar != all[j].Calendar {
				return all[i].Calendar < all[j].Calendar
			}
			return all[i].Title < all[j].Title
		})

		total := len(all)
		truncated := total > icloud.MaxResults || multiCalendarCapped
		workable := all
		if total > icloud.MaxResults {
			workable = all[:icloud.MaxResults]
			truncated = true
		}

		pageStart := offset
		if pageStart > len(workable) {
			pageStart = len(workable)
		}
		pageEnd := pageStart + limit
		if pageEnd > len(workable) {
			pageEnd = len(workable)
		}
		page := workable[pageStart:pageEnd]

		if total > icloud.MaxResults {
			multiCalendarCapped = multiCalendarCapped || multi
		}
		if warning := floatingTimeWarning(page); warning != "" {
			warnings = append(warnings, warning)
		}
		if warning := notesTruncatedWarning(page); warning != "" {
			warnings = append(warnings, warning)
		}
		resp := searchEventsResponse{
			Count:                len(page),
			Total:                total,
			Offset:               offset,
			Limit:                limit,
			Truncated:            truncated,
			TruncatedByExpansion: truncatedByExpansion,
			MultiCalendarCapped:  multiCalendarCapped,
			PartialFailure:       partialFailure,
			Warnings:             warnings,
			Events:               eventsToDTO(page, compact, deps.DefaultLocation),
		}
		return writeSearchEventsJSON(deps.Redactor, &resp, 0), nil
	}
}

func writeSearchEventsJSON(red *security.Redactor, resp *searchEventsResponse, reserve int) *mcp.CallToolResult {
	if resp == nil {
		return errResult(red, "formatting response", icloud.NewError(icloud.CodeInternal, 0, "Calendar search result is missing", nil))
	}
	encoded, err := fitSearchEventsJSON(red, resp, reserve)
	if err != nil {
		return errResult(red, "formatting response", err)
	}
	return writeCalendarEncoded(red, encoded)
}

// fitSearchEventsJSON applies the serialized result budget in place. The reserve
// leaves room for the nextCursor field and its token in the final encoding.
func fitSearchEventsJSON(red *security.Redactor, resp *searchEventsResponse, reserve int) ([]byte, error) {
	if reserve < 0 {
		reserve = 0
	}
	budget := maxCalendarResultBytes - reserve
	if budget < 1 {
		budget = 1
	}
	allEvents := resp.Events
	resp.NextCursor = ""
	probe := *resp
	probe.Events = []searchEventDTO{}
	probe.Count = len(allEvents)
	probe.Truncated = true
	base, err := json.Marshal(probe)
	if err != nil {
		return nil, err
	}
	used := len(red.Redact(string(base)))
	if used > budget {
		resp.Events = []searchEventDTO{}
		resp.Count = 0
		resp.Truncated = true
		return base, nil
	}

	selected := make([]searchEventDTO, 0, len(allEvents))
	for i := range allEvents {
		encoded, err := json.Marshal(allEvents[i])
		if err != nil {
			return nil, err
		}
		addition := len(red.Redact(string(encoded)))
		if len(selected) > 0 {
			addition++ // comma between event objects
		}
		if used+addition > budget {
			break
		}
		selected = append(selected, allEvents[i])
		used += addition
	}

	resp.Events = selected
	resp.Count = len(selected)
	if len(selected) < len(allEvents) {
		resp.Truncated = true
	}
	for {
		encoded, err := json.Marshal(resp)
		if err != nil {
			return nil, err
		}
		if len(red.Redact(string(encoded))) <= budget {
			return encoded, nil
		}
		if len(resp.Events) == 0 {
			return encoded, nil
		}
		resp.Events = resp.Events[:len(resp.Events)-1]
		resp.Count = len(resp.Events)
		resp.Truncated = true
	}
}

func resolveSearchCalendars(ctx context.Context, deps Deps, req mcp.CallToolRequest) ([]string, error) {
	var paths []string
	seen := map[string]bool{}
	// Path validation makes no request, so it keeps priority over the context
	// check in selectCalendarReadPaths and in the handler.
	add := func(p string) error {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil
		}
		if err := icloud.ValidateCalendarPath(p); err != nil {
			return icloud.NewValidationError(err.Error())
		}
		if !seen[p] {
			if len(paths) >= maxExplicitSearchCalendars {
				return icloud.NewValidationError(fmt.Sprintf("calendar selection must contain at most %d unique paths", maxExplicitSearchCalendars))
			}
			seen[p] = true
			paths = append(paths, p)
		}
		return nil
	}
	if err := add(req.GetString("calendar", "")); err != nil {
		return nil, err
	}
	if multi := req.GetString("calendars", ""); multi != "" {
		for _, p := range strings.Split(multi, ",") {
			if err := add(p); err != nil {
				return nil, err
			}
		}
	}
	return selectCalendarReadPaths(ctx, deps, paths)
}

func filterEventsAdvanced(events []icloud.Event, uid, status string, filterAllDay, allDayWanted, includeCancelled, busyOnly bool) []icloud.Event {
	out := make([]icloud.Event, 0, len(events))
	for _, e := range events {
		if uid != "" && e.UID != uid {
			continue
		}
		if status != "" && !strings.EqualFold(e.Status, status) {
			continue
		}
		if filterAllDay && e.AllDay != allDayWanted {
			continue
		}
		if !includeCancelled && strings.EqualFold(e.Status, "CANCELLED") {
			continue
		}
		if busyOnly && strings.EqualFold(e.Transp, "TRANSPARENT") {
			continue
		}
		out = append(out, e)
	}
	return out
}

// floatingTimeWarning reports a non-sensitive hint when any returned event
// uses RFC 5545 floating time or a daylight-saving gap resolution. The
// per-event fields remain the authoritative markers.
func floatingTimeWarning(events []icloud.Event) string {
	floating, adjusted := 0, 0
	for i := range events {
		if events[i].IsFloating {
			floating++
		}
		if events[i].DSTAdjusted {
			adjusted++
		}
	}
	var parts []string
	if floating > 0 {
		parts = append(parts, fmt.Sprintf("%d event(s) use floating local times with no UTC offset; isFloating is true", floating))
	}
	if adjusted > 0 {
		parts = append(parts, fmt.Sprintf("%d occurrence(s) fell in a daylight-saving gap and use the pre-gap offset (RFC 5545); dstAdjusted is true", adjusted))
	}
	return strings.Join(parts, "; ")
}

// notesTruncatedWarning reports a non-sensitive hint when any returned event
// carries stored notes above the read limit. It states the stored state, not
// the returned fields, because compact output omits the notes.
func notesTruncatedWarning(events []icloud.Event) string {
	count := 0
	for i := range events {
		if events[i].NotesTruncated {
			count++
		}
	}
	if count == 0 {
		return ""
	}
	return fmt.Sprintf("stored notes of %d event(s) exceed 4,000 bytes; full output shortens them", count)
}

func eventsToDTO(events []icloud.Event, compact bool, loc *time.Location) []searchEventDTO {
	out := make([]searchEventDTO, 0, len(events))
	for _, e := range events {
		dto := searchEventDTO{
			Calendar:     e.Calendar,
			UID:          e.UID,
			Title:        e.Title,
			Location:     e.Location,
			StartTime:    icloud.FormatEventTimeForm(e.StartTime, e.AllDay, e.IsFloating, loc),
			EndTime:      icloud.FormatEventTimeForm(e.EndTime, e.AllDay, e.IsFloating, loc),
			AllDay:       e.AllDay,
			IsFloating:   e.IsFloating,
			DSTAdjusted:  e.DSTAdjusted,
			Recurrence:   e.Recurrence,
			Timezone:     e.Timezone,
			Status:       e.Status,
			Transparency: e.Transp,
			URL:          e.URL,
			ETag:         e.ETag,
			IsOverride:   e.IsOverride,
		}
		if !e.RecurrenceID.IsZero() {
			dto.RecurrenceID = icloud.FormatEventTimeForm(e.RecurrenceID, e.AllDay, e.IsFloating, loc)
		}
		if !compact {
			dto.Notes = e.Notes
			dto.NotesTruncated = e.NotesTruncated
		}
		out = append(out, dto)
	}
	return out
}

// filterByQuery keeps the events whose title, location or notes contain
// query (case insensitive).
func filterByQuery(events []icloud.Event, query string) []icloud.Event {
	q := strings.ToLower(query)
	out := make([]icloud.Event, 0, len(events))
	for _, e := range events {
		if strings.Contains(strings.ToLower(e.Title), q) ||
			strings.Contains(strings.ToLower(e.Location), q) ||
			strings.Contains(strings.ToLower(e.Notes), q) {
			out = append(out, e)
		}
	}
	return out
}
