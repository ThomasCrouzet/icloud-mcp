package mcptools

import (
	"context"
	"errors"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// Explicit selections reject the entire request if any path is forbidden.
// Discovery filters before event queries and preserves the permitted input order.
// Scope checks on an explicit selection make no request, so they run before the
// context check and keep priority over it.
func selectCalendarReadPaths(ctx context.Context, deps Deps, paths []string) ([]string, error) {
	scope, restricted := calendarReadScope(deps.ResourceScopes)
	if len(paths) > 0 {
		for _, path := range paths {
			if restricted && !scopeContains(scope, path) {
				return nil, icloud.NewError(icloud.CodeAuthorization, 0, "calendar selection is outside the configured resource scope", nil)
			}
		}
		return paths, nil
	}

	if err := calendarContextError(ctx); err != nil {
		return nil, err
	}
	calendars, err := deps.Service.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	for _, calendar := range calendars {
		if err := calendarContextError(ctx); err != nil {
			return nil, err
		}
		if calendar.Path == "" || (restricted && !scopeContains(scope, calendar.Path)) {
			continue
		}
		paths = append(paths, calendar.Path)
	}
	if restricted && len(paths) == 0 {
		return nil, icloud.NewError(icloud.CodeAuthorization, 0, "no calendars are within the configured resource scope", nil)
	}
	return paths, nil
}

// calendarContextError reports a done request context as the public timeout
// code, which is the code a tool deadline uses.
func calendarContextError(ctx context.Context) error {
	err := ctx.Err()
	if err == nil {
		return nil
	}
	message := "Calendar request was canceled"
	if errors.Is(err, context.DeadlineExceeded) {
		message = "Calendar request timed out"
	}
	return icloud.NewError(icloud.CodeTimeout, 0, message, err)
}
