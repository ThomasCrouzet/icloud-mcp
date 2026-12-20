package mcptools

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// Calendar collection lifecycle tools (#291). They are separate from the event
// tools because they carry their own permission tokens: calendar.collections
// for create and update, calendar.collections.delete for delete. Neither token
// is implied by calendar.write or calendar.delete.

func newCreateCalendarTool() mcp.Tool {
	return newTool("create_calendar",
		mcp.WithOutputSchema[createCalendarResponse](),
		mcp.WithDescription("Creates a calendar that holds events, with a display name and an optional hex color and order. Requires the calendar.collections permission. Call list_calendars to read the new path."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(false),
		mcp.WithString("name", mcp.Required(), mcp.MinLength(1), mcp.MaxLength(icloud.MaxCalendarNameLen), mcp.Description("Calendar name; max 255 UTF-8 bytes")),
		mcp.WithString("color", mcp.MaxLength(9), mcp.Pattern(`^#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`), mcp.Description("Hex color #RRGGBB or #RRGGBBAA, stored as #RRGGBBAA. A color name is refused: iCloud ignores it.")),
		mcp.WithInteger("order", mcp.Min(0), mcp.Max(icloud.MaxCalendarOrder), mcp.Description("Sort order among calendars; a lower value comes first")),
	)
}

func newUpdateCalendarTool() mcp.Tool {
	return newTool("update_calendar",
		mcp.WithOutputSchema[updateCalendarResponse](),
		mcp.WithDescription("Changes the name, color, or order of a calendar. Requires the calendar.collections permission. Supply at least one field. A color name is refused: iCloud stores the old value and reports success."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(false),
		mcp.WithString("calendar", mcp.Required(), mcp.MaxLength(1024), mcp.Description("Calendar path from list_calendars; max 1024 UTF-8 bytes")),
		mcp.WithString("name", mcp.MaxLength(icloud.MaxCalendarNameLen), mcp.Description("New calendar name; max 255 UTF-8 bytes")),
		mcp.WithString("color", mcp.MaxLength(9), mcp.Pattern(`^#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`), mcp.Description("Hex color #RRGGBB or #RRGGBBAA, stored as #RRGGBBAA")),
		mcp.WithInteger("order", mcp.Min(0), mcp.Max(icloud.MaxCalendarOrder), mcp.Description("New sort order")),
	)
}

func newDeleteCalendarTool() mcp.Tool {
	return newTool("delete_calendar",
		mcp.WithOutputSchema[deleteCalendarResponse](),
		mcp.WithDescription("Deletes a calendar and, only with delete_events=true, every event in it. Requires the calendar.collections.delete permission and the exact current name in confirm_name. Obtain human confirmation before deletion."),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithString("calendar", mcp.Required(), mcp.MaxLength(1024), mcp.Description("Calendar path from list_calendars; max 1024 UTF-8 bytes")),
		mcp.WithString("confirm_name", mcp.Required(), mcp.MaxLength(icloud.MaxCalendarNameLen), mcp.Description("Exact current calendar name, as list_calendars reports it. A mismatch refuses the delete.")),
		mcp.WithBoolean("delete_events", mcp.DefaultBool(false), mcp.Description("Allow deleting a calendar that still contains events")),
		mcp.WithBoolean("dry_run", mcp.DefaultBool(false), mcp.Description("Validate the name and count events without DELETE")),
	)
}

type createCalendarResponse struct {
	Success  bool   `json:"success"`
	Calendar string `json:"calendar"`
	Name     string `json:"name"`
	Color    string `json:"color,omitempty"`
	Order    *int   `json:"order,omitempty"`
}

type updateCalendarResponse struct {
	Success  bool     `json:"success"`
	Calendar string   `json:"calendar"`
	Changed  []string `json:"changed"`
}

type deleteCalendarResponse struct {
	Success     bool   `json:"success"`
	Calendar    string `json:"calendar"`
	Name        string `json:"name,omitempty"`
	EventCount  int    `json:"eventCount"`
	Deleted     bool   `json:"deleted,omitempty"`
	DryRun      bool   `json:"dryRun,omitempty"`
	WouldMutate bool   `json:"wouldMutate,omitempty"`
}

func createCalendarHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		deny := func(context string, err error) (*mcp.CallToolResult, error) {
			logCalendarCollectionMutation(deps.Audit, "create_calendar", "", "denied")
			return errResult(deps.Redactor, context, err), nil
		}
		name, err := req.RequireString("name")
		if err != nil {
			return deny("name parameter", err)
		}
		color, err := optionalStringArg(req, "color", "")
		if err != nil {
			return deny("validation", err)
		}
		orderValue, err := optionalIntArg(req, "order", 0)
		if err != nil {
			return deny("validation", err)
		}
		var order *int
		if _, present := req.GetArguments()["order"]; present {
			value := orderValue
			order = &value
		}
		// A calendar.write resource scope names existing calendars, so it
		// cannot authorize a new one. Refuse instead of creating a calendar
		// outside the operator's allowlist.
		if calendarScopeRestricted(deps.ResourceScopes, true) {
			return deny("authorization", icloud.NewError(icloud.CodeAuthorization, 0,
				"a calendar.write resource scope is configured: it lists existing calendars, so create_calendar is not available", nil))
		}
		nc := &icloud.NewCalendar{Name: name, Color: color, Order: order}
		if err := icloud.ValidateNewCalendar(nc); err != nil {
			return deny("validation", err)
		}
		normalizedColor := ""
		if color != "" {
			normalizedColor, err = icloud.NormalizeCalendarColor(color)
			if err != nil {
				return deny("color parameter", err)
			}
		}
		path, err := deps.Service.CreateCalendar(ctx, nc)
		if err != nil {
			logCalendarCollectionMutation(deps.Audit, "create_calendar", "", calendarMutationErrorStatus(err))
			return errResult(deps.Redactor, "creating calendar", err), nil
		}
		logCalendarCollectionMutation(deps.Audit, "create_calendar", path, "success")
		return writeCalendarJSON(deps.Redactor, createCalendarResponse{
			Success: true, Calendar: path, Name: name, Color: normalizedColor, Order: order,
		}), nil
	}
}

func updateCalendarHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calendarPath, err := req.RequireString("calendar")
		if err != nil {
			logCalendarCollectionMutation(deps.Audit, "update_calendar", "", "denied")
			return errResult(deps.Redactor, "calendar parameter", err), nil
		}
		deny := func(context string, err error) (*mcp.CallToolResult, error) {
			logCalendarCollectionMutation(deps.Audit, "update_calendar", calendarPath, "denied")
			return errResult(deps.Redactor, context, err), nil
		}
		if err := icloud.ValidateCalendarPath(calendarPath); err != nil {
			return deny("calendar parameter", err)
		}
		if err := authorizeCalendarWrite(deps.ResourceScopes, calendarPath); err != nil {
			return deny("authorization", err)
		}
		name, nameSet, err := optionalPresentString(req, "name")
		if err != nil {
			return deny("validation", err)
		}
		color, colorSet, err := optionalPresentString(req, "color")
		if err != nil {
			return deny("validation", err)
		}
		orderValue, orderSet, err := optionalPresentInt(req, "order")
		if err != nil {
			return deny("validation", err)
		}
		update := &icloud.CalendarUpdate{}
		changed := make([]string, 0, 3)
		if nameSet {
			update.Name = &name
			changed = append(changed, "name")
		}
		if colorSet {
			update.Color = &color
			changed = append(changed, "color")
		}
		if orderSet {
			update.Order = &orderValue
			changed = append(changed, "order")
		}
		if err := icloud.ValidateCalendarUpdate(update); err != nil {
			return deny("validation", err)
		}
		if err := deps.Service.UpdateCalendar(ctx, calendarPath, update); err != nil {
			logCalendarCollectionMutation(deps.Audit, "update_calendar", calendarPath, calendarMutationErrorStatus(err))
			return errResult(deps.Redactor, "updating calendar", err), nil
		}
		logCalendarCollectionMutation(deps.Audit, "update_calendar", calendarPath, "success")
		return writeCalendarJSON(deps.Redactor, updateCalendarResponse{
			Success: true, Calendar: calendarPath, Changed: changed,
		}), nil
	}
}

func deleteCalendarHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calendarPath, err := req.RequireString("calendar")
		if err != nil {
			logCalendarCollectionMutation(deps.Audit, "delete_calendar", "", "denied")
			return errResult(deps.Redactor, "calendar parameter", err), nil
		}
		deny := func(context string, err error) (*mcp.CallToolResult, error) {
			logCalendarCollectionMutation(deps.Audit, "delete_calendar", calendarPath, "denied")
			return errResult(deps.Redactor, context, err), nil
		}
		if err := icloud.ValidateCalendarPath(calendarPath); err != nil {
			return deny("calendar parameter", err)
		}
		if err := authorizeCalendarDelete(deps.ResourceScopes, calendarPath); err != nil {
			return deny("authorization", err)
		}
		confirmName, err := req.RequireString("confirm_name")
		if err != nil {
			return deny("confirm_name parameter", err)
		}
		if strings.TrimSpace(confirmName) == "" {
			return deny("confirm_name parameter", fmt.Errorf("confirm_name cannot be empty: pass the exact calendar name"))
		}
		deleteEvents, err := optionalBoolArg(req, "delete_events", false)
		if err != nil {
			return deny("validation", err)
		}
		dryRun, err := optionalBoolArg(req, "dry_run", false)
		if err != nil {
			return deny("validation", err)
		}
		result, err := deps.Service.DeleteCalendar(ctx, calendarPath, &icloud.DeleteCalendarOptions{
			ConfirmName:  confirmName,
			DeleteEvents: deleteEvents,
			DryRun:       dryRun,
		})
		if err != nil {
			logCalendarCollectionMutation(deps.Audit, "delete_calendar", calendarPath, calendarMutationErrorStatus(err))
			return errResult(deps.Redactor, "deleting calendar", err), nil
		}
		status := "success"
		if result.DryRun {
			status = "dry_run"
		}
		logCalendarCollectionMutation(deps.Audit, "delete_calendar", calendarPath, status)
		return writeCalendarJSON(deps.Redactor, deleteCalendarResponse{
			Success:     true,
			Calendar:    calendarPath,
			Name:        result.Name,
			EventCount:  result.EventCount,
			Deleted:     result.Deleted,
			DryRun:      result.DryRun,
			WouldMutate: result.WouldMutate,
		}), nil
	}
}

// optionalPresentString returns a string argument and whether it was supplied,
// so a caller can tell "clear" from "unchanged".
func optionalPresentString(req mcp.CallToolRequest, name string) (string, bool, error) {
	value, present := req.GetArguments()[name]
	if !present {
		return "", false, nil
	}
	text, ok := value.(string)
	if !ok {
		return "", false, fmt.Errorf("%s must be a string", name)
	}
	return text, true, nil
}

// optionalPresentInt returns an integer argument and whether it was supplied.
func optionalPresentInt(req mcp.CallToolRequest, name string) (int, bool, error) {
	if _, present := req.GetArguments()[name]; !present {
		return 0, false, nil
	}
	value, err := optionalIntArg(req, name, 0)
	if err != nil {
		return 0, false, err
	}
	return value, true, nil
}

// logCalendarCollectionMutation records a Calendar collection mutation. The
// resource token hashes the collection path; no path or name reaches the audit
// record. A nil logger is a no-op.
func logCalendarCollectionMutation(audit *security.AuditLogger, tool, path, status string) {
	audit.LogDomainMutation(tool, "calendar", "calendar", path, status)
}
