package mcptools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// get_calendar_changes (#277) is the incremental read path: the caller keeps
// the sync token from one call and passes it back to receive only what changed
// since. The server token is sealed with a process key, so a restart makes the
// token invalid and the caller takes a new baseline. iCloud ignores DAV:limit,
// so the client caps a change set itself and withholds the token when it does.

func newGetCalendarChangesTool() mcp.Tool {
	return mcp.NewTool("get_calendar_changes",
		mcp.WithOutputSchema[calendarChangesResponse](),
		mcp.WithDescription("Lists the events that changed in one calendar since sync_token, with deleted UIDs. Omit sync_token to take a baseline token: the first read returns no items. A response over 200 items is truncated and carries no token; take a new baseline."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithString("calendar", mcp.Required(), mcp.MaxLength(1024), mcp.Description("Calendar path from list_calendars; max 1024 UTF-8 bytes")),
		mcp.WithString("sync_token", mcp.MaxLength(icloud.MaxSyncTokenLen), mcp.Description("syncToken from an earlier call, either baseline or changes. Omit it for a baseline. A token expires when the server restarts: call again without it.")),
	)
}

type calendarChangeDTO struct {
	UID        string `json:"uid"`
	ETag       string `json:"etag,omitempty"`
	Title      string `json:"title,omitempty"`
	StartTime  string `json:"start,omitempty"`
	EndTime    string `json:"end,omitempty"`
	AllDay     bool   `json:"allDay,omitempty"`
	IsFloating bool   `json:"isFloating,omitempty"`
	Status     string `json:"status,omitempty"`
}

type calendarChangesResponse struct {
	Calendar              string              `json:"calendar"`
	Baseline              bool                `json:"baseline,omitempty"`
	SyncToken             string              `json:"syncToken,omitempty"`
	Count                 int                 `json:"count"`
	Changes               []calendarChangeDTO `json:"changes"`
	DeletedUIDs           []string            `json:"deletedUids,omitempty"`
	UnidentifiedDeletions int                 `json:"unidentifiedDeletions,omitempty"`
	Truncated             bool                `json:"truncated,omitempty"`
	Resync                string              `json:"resync,omitempty"`
	Warnings              []string            `json:"warnings,omitempty"`
}

func getCalendarChangesHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calendarPath, err := req.RequireString("calendar")
		if err != nil {
			return errResult(deps.Redactor, "calendar parameter", err), nil
		}
		syncToken, err := optionalStringArg(req, "sync_token", "")
		if err != nil {
			return errResult(deps.Redactor, "sync_token parameter", err), nil
		}
		if err := icloud.ValidateCalendarPath(calendarPath); err != nil {
			return errResult(deps.Redactor, "validation", err), nil
		}
		if err := authorizeCalendarRead(deps.ResourceScopes, calendarPath); err != nil {
			return errResult(deps.Redactor, "authorization", err), nil
		}
		result, err := deps.Service.GetCalendarChanges(ctx, calendarPath, syncToken)
		if err != nil {
			return errResult(deps.Redactor, "reading calendar changes", err), nil
		}
		resp := calendarChangesResponse{
			Calendar:              result.Calendar,
			Baseline:              result.Baseline,
			SyncToken:             result.SyncToken,
			Count:                 len(result.Changes),
			Changes:               calendarChangesToDTO(result.Changes, deps.DefaultLocation),
			DeletedUIDs:           result.Deleted,
			UnidentifiedDeletions: result.UnidentifiedDeletions,
			Truncated:             result.Truncated,
			Resync:                result.Resync,
			Warnings:              result.Warnings,
		}
		return writeCalendarChangesJSON(deps.Redactor, &resp), nil
	}
}

func calendarChangesToDTO(changes []icloud.CalendarChange, loc *time.Location) []calendarChangeDTO {
	out := make([]calendarChangeDTO, 0, len(changes))
	for _, change := range changes {
		out = append(out, calendarChangeDTO{
			UID:        change.UID,
			ETag:       change.ETag,
			Title:      change.Title,
			StartTime:  icloud.FormatEventTimeForm(change.StartTime, change.AllDay, change.IsFloating, loc),
			EndTime:    icloud.FormatEventTimeForm(change.EndTime, change.AllDay, change.IsFloating, loc),
			AllDay:     change.AllDay,
			IsFloating: change.IsFloating,
			Status:     change.Status,
		})
	}
	return out
}

// writeCalendarChangesJSON applies the 256 KiB result budget. A trimmed change
// list drops the token: the caller would otherwise skip the omitted changes.
func writeCalendarChangesJSON(red *security.Redactor, resp *calendarChangesResponse) *mcp.CallToolResult {
	if resp == nil {
		return errResult(red, "formatting response", icloud.NewError(icloud.CodeInternal, 0, "Calendar change result is missing", nil))
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		return errResult(red, "formatting response", icloud.NewError(icloud.CodeInternal, 0, "Calendar change result cannot be serialized", nil))
	}
	if len(red.Redact(string(encoded))) > maxCalendarResultBytes && len(resp.Changes) > 0 {
		resp.Changes = nil
		resp.Count = 0
		resp.Truncated = true
		resp.SyncToken = ""
		resp.Warnings = append(resp.Warnings, fmt.Sprintf(
			"the change list exceeded the %d-byte result limit; take a new baseline and read the calendar in pages with search_events",
			maxCalendarResultBytes))
		encoded, err = json.Marshal(resp)
		if err != nil {
			return errResult(red, "formatting response", icloud.NewError(icloud.CodeInternal, 0, "Calendar change result cannot be serialized", nil))
		}
	}
	if len(red.Redact(string(encoded))) > maxCalendarResultBytes {
		return errResult(red, "formatting response", icloud.NewError(icloud.CodePayloadTooLarge, 0, "Calendar change result exceeded its byte limit", nil))
	}
	return writeCalendarEncoded(red, encoded)
}
