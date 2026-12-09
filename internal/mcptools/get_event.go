package mcptools

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

func newGetEventTool() mcp.Tool {
	return mcp.NewTool("get_event",
		mcp.WithOutputSchema[getEventDTO](),
		mcp.WithDescription("Gets one event by calendar path and exact UID, including recurrence overrides and etag. Results are bounded to 256 KiB; timed values use RFC3339 with an explicit offset."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithString("calendar", mcp.Required(), mcp.MaxLength(1024), mcp.Description("Calendar path from list_calendars; max 1024 UTF-8 bytes")),
		mcp.WithString("uid", mcp.Required(), mcp.MaxLength(icloud.MaxUIDLen), mcp.Description("Exact event UID; max 255 UTF-8 bytes")),
	)
}

func getEventHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calendarPath, err := req.RequireString("calendar")
		if err != nil {
			return errResult(deps.Redactor, "calendar parameter", err), nil
		}
		uid, err := req.RequireString("uid")
		if err != nil {
			return errResult(deps.Redactor, "uid parameter", err), nil
		}
		if err := icloud.ValidateCalendarPath(calendarPath); err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		if err := authorizeCalendarRead(deps.ResourceScopes, calendarPath); err != nil {
			return errResult(deps.Redactor, "authorization", err), nil
		}
		if err := icloud.ValidateUID(uid); err != nil {
			return errResult(deps.Redactor, "uid parameter", err), nil
		}
		detail, err := deps.Service.GetEvent(ctx, calendarPath, uid)
		if err != nil {
			return errResult(deps.Redactor, "getting event", err), nil
		}
		// Ensure path never leaks even if a future change serializes it.
		detail.Path = ""
		return writeGetEventJSON(deps.Redactor, detail, deps.DefaultLocation), nil
	}
}

type getEventDTO struct {
	UID                string             `json:"uid"`
	Title              string             `json:"title"`
	Location           string             `json:"location,omitempty"`
	Notes              string             `json:"notes,omitempty"`
	NotesTruncated     bool               `json:"notesTruncated,omitempty"`
	Start              string             `json:"start"`
	End                string             `json:"end"`
	AllDay             bool               `json:"allDay,omitempty"`
	IsFloating         bool               `json:"isFloating,omitempty"`
	DSTAdjusted        bool               `json:"dstAdjusted,omitempty"`
	IsGroupScheduled   bool               `json:"isGroupScheduled,omitempty"`
	Recurrence         string             `json:"recurrence,omitempty"`
	RecurrenceID       string             `json:"recurrenceId,omitempty"`
	IsOverride         bool               `json:"isOverride,omitempty"`
	Timezone           string             `json:"timezone,omitempty"`
	Status             string             `json:"status,omitempty"`
	Transparency       string             `json:"transparency,omitempty"`
	URL                string             `json:"url,omitempty"`
	ETag               string             `json:"etag,omitempty"`
	Alarms             []icloud.AlarmInfo `json:"alarms,omitempty"`
	IsRecurring        bool               `json:"isRecurring,omitempty"`
	OverrideCount      int                `json:"overrideCount,omitempty"`
	Overrides          []occurrenceDTO    `json:"overrides,omitempty"`
	OverridesTruncated bool               `json:"overridesTruncated,omitempty"`
	Warnings           []string           `json:"warnings,omitempty"`
}

type occurrenceDTO struct {
	RecurrenceID string `json:"recurrenceId"`
	Start        string `json:"start"`
	End          string `json:"end"`
	Title        string `json:"title,omitempty"`
	IsOverride   bool   `json:"isOverride"`
}

func eventDetailToDTO(detail *icloud.EventDetail, loc *time.Location) getEventDTO {
	dto := getEventDTO{
		UID:              detail.UID,
		Title:            detail.Title,
		Location:         detail.Location,
		Notes:            detail.Notes,
		NotesTruncated:   detail.NotesTruncated,
		Start:            icloud.FormatEventTimeForm(detail.StartTime, detail.AllDay, detail.IsFloating, loc),
		End:              icloud.FormatEventTimeForm(detail.EndTime, detail.AllDay, detail.IsFloating, loc),
		AllDay:           detail.AllDay,
		IsFloating:       detail.IsFloating,
		DSTAdjusted:      detail.DSTAdjusted,
		IsGroupScheduled: detail.IsGroupScheduled,
		Recurrence:       detail.Recurrence,
		IsOverride:       detail.IsOverride,
		Timezone:         detail.Timezone,
		Status:           detail.Status,
		Transparency:     detail.Transp,
		URL:              detail.URL,
		ETag:             detail.ETag,
		Alarms:           detail.Alarms,
		IsRecurring:      detail.IsRecurring,
		OverrideCount:    detail.OverrideCount,
		Warnings:         append([]string(nil), detail.Warnings...),
	}
	if !detail.RecurrenceID.IsZero() {
		dto.RecurrenceID = icloud.FormatEventTimeForm(detail.RecurrenceID, detail.AllDay, detail.IsFloating, loc)
	}
	if detail.IsFloating {
		dto.Warnings = append(dto.Warnings, "start and end are floating local times with no UTC offset; isFloating is true")
	}
	if detail.DSTAdjusted {
		dto.Warnings = append(dto.Warnings, "this value fell in a daylight-saving gap and uses the pre-gap offset (RFC 5545); dstAdjusted is true")
	}
	if detail.NotesTruncated {
		dto.Warnings = append(dto.Warnings, "notes are shortened to at most 4,000 bytes because the stored DESCRIPTION is longer; notesTruncated is true")
	}
	if detail.IsGroupScheduled {
		dto.Warnings = append(dto.Warnings, icloud.SchedulingNotificationRisk)
	}
	return dto
}

func writeGetEventJSON(red *security.Redactor, detail *icloud.EventDetail, loc *time.Location) *mcp.CallToolResult {
	if detail == nil {
		return errResult(red, "formatting response", icloud.NewError(icloud.CodeInternal, 0, "Calendar event detail is missing", nil))
	}
	copyDetail := eventDetailToDTO(detail, loc)
	allOverrides := detail.Overrides
	copyDetail.Overrides = make([]occurrenceDTO, 0, len(allOverrides))

	// Reserve the flags/key overhead before selecting complete override
	// objects. Each override is marshaled once for sizing; the whole detail is
	// marshaled only after the bounded selection has been built.
	probe := copyDetail
	probe.OverridesTruncated = len(allOverrides) > 0
	if probe.OverridesTruncated {
		probe.Warnings = append(append([]string(nil), detail.Warnings...), "override summaries were omitted to fit the 256 KiB result limit")
	}
	base, err := json.Marshal(probe)
	if err != nil {
		return errResult(red, "formatting response", err)
	}
	used := len(red.Redact(string(base))) + 64
	if used > maxCalendarResultBytes {
		return writeCalendarEncoded(red, base)
	}
	for i := range allOverrides {
		ov := occurrenceDTO{
			RecurrenceID: icloud.FormatEventTimeForm(allOverrides[i].RecurrenceID, detail.AllDay, detail.IsFloating, loc),
			Start:        icloud.FormatEventTimeForm(allOverrides[i].StartTime, detail.AllDay, detail.IsFloating, loc),
			End:          icloud.FormatEventTimeForm(allOverrides[i].EndTime, detail.AllDay, detail.IsFloating, loc),
			Title:        allOverrides[i].Title,
			IsOverride:   allOverrides[i].IsOverride,
		}
		encoded, err := json.Marshal(ov)
		if err != nil {
			return errResult(red, "formatting response", err)
		}
		addition := len(red.Redact(string(encoded)))
		if len(copyDetail.Overrides) > 0 {
			addition++
		}
		if used+addition > maxCalendarResultBytes {
			break
		}
		copyDetail.Overrides = append(copyDetail.Overrides, ov)
		used += addition
	}

	if len(copyDetail.Overrides) < len(allOverrides) {
		copyDetail.OverridesTruncated = true
		copyDetail.Warnings = append(copyDetail.Warnings, "override summaries were omitted to fit the 256 KiB result limit")
	}
	for {
		encoded, err := json.Marshal(copyDetail)
		if err != nil {
			return errResult(red, "formatting response", err)
		}
		if len(red.Redact(string(encoded))) <= maxCalendarResultBytes {
			return writeCalendarEncoded(red, encoded)
		}
		if len(copyDetail.Overrides) == 0 {
			return writeCalendarEncoded(red, encoded)
		}
		copyDetail.Overrides = copyDetail.Overrides[:len(copyDetail.Overrides)-1]
		copyDetail.OverridesTruncated = true
		if len(copyDetail.Warnings) == len(detail.Warnings) {
			copyDetail.Warnings = append(copyDetail.Warnings, "override summaries were omitted to fit the 256 KiB result limit")
		}
	}
}
