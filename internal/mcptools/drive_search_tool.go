package mcptools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
)

// The metadata search of iCloud Drive. docs/decisions/0020-drive-search.md
// holds the design, the bounds, and the measurements.

func newSearchDriveItemsTool() mcp.Tool {
	moment := func(description string) map[string]any {
		return map[string]any{"type": "string", "format": "date-time", "maxLength": 64, "description": description}
	}
	return driveTool("search_drive_items",
		"Searches the names and metadata of the items below one iCloud Drive folder through the local signed helper, never file contents, and downloads nothing. Rows have the fields of list_drive_items, in path order, a folder before its content. A page can be empty and still have truncated true: repeat the call with next_after as after until truncated is false. An item that is added, moved, or renamed between two pages can be missed or stale. A package counts as a file, and a symbolic link is never followed. skipped counts the items of this page that could not be read."+driveUntrusted,
		true, false, true, driveSchema([]string{"root"}, map[string]any{
			"root":          drivePathProperty("Folder to search, for example /Reports; / is the whole iCloud Drive"),
			"name_contains": map[string]any{"type": "string", "minLength": 1, "maxLength": drive.MaxSearchNameBytes, "description": "Part of the item name, in any case; at most 255 bytes"},
			"kind":          map[string]any{"type": "string", "enum": []string{"file", "folder"}},
			"modified_from": moment("Earliest modification date, included, RFC 3339 with an offset"),
			"modified_to":   moment("Latest modification date, included, RFC 3339 with an offset"),
			"limit":         map[string]any{"type": "integer", "minimum": 1, "maximum": drive.MaxListLimit, "default": drive.DefaultListLimit, "description": "Maximum rows; default 100, maximum 200"},
			"after":         map[string]any{"type": "string", "minLength": 1, "maxLength": drive.MaxSearchCursorBytes, "description": "Opaque next_after of the page before, with the same other arguments"},
		}), mcp.WithOutputSchema[driveSearchResponse]())
}

type driveSearchResponse struct {
	Root      string       `json:"root"`
	Count     int          `json:"count"`
	Items     []drive.Item `json:"items"`
	Truncated bool         `json:"truncated"`
	NextAfter string       `json:"next_after,omitempty"`
	Skipped   int          `json:"skipped"`
}

// driveSearchScopes returns the folders that restrict a search below root.
// The root has to be inside a scope, or above one: a search of a folder above
// returns only what the scopes hold.
func driveSearchScopes(scopes config.ResourceScopes, root string) (folders []string, allowed bool) {
	folders, restricted := scopes.Drive(config.ResourceDriveRead)
	if !restricted {
		return nil, true
	}
	if driveScopePathAllowed(scopes, config.ResourceDriveRead, root) {
		return folders, true
	}
	for _, folder := range folders {
		if root == "/" || strings.HasPrefix(folder, root+"/") {
			return folders, true
		}
	}
	return nil, false
}

func searchDriveItemsHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		const label = "searching iCloud Drive"
		search, err := driveSearchArgs(req)
		if err != nil {
			return driveValidation(deps.Redactor, err.Error()), nil
		}
		scopes, allowed := driveSearchScopes(deps.ResourceScopes, search.Root)
		if !allowed {
			return driveOutOfScope(deps.Redactor, label), nil
		}
		search.Scopes = scopes
		if err := driveContextError(ctx); err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		result, err := deps.DriveService.Search(ctx, search)
		if err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		return writeJSON(deps.Redactor, driveSearchResponse{
			Root: result.Root, Count: len(result.Items), Items: result.Items,
			Truncated: result.Truncated, NextAfter: result.NextAfter, Skipped: result.Skipped,
		}), nil
	}
}

func driveSearchArgs(req mcp.CallToolRequest) (drive.SearchArgs, error) {
	var search drive.SearchArgs
	args, err := parseRemindersArgs(req, "root", "name_contains", "kind", "modified_from", "modified_to", "limit", "after")
	if err != nil {
		return search, err
	}
	root, present, err := args.string("root")
	if err != nil {
		return search, err
	}
	if !present {
		return search, fmt.Errorf("required parameter %q not found", "root")
	}
	if search.Root, err = drive.CanonicalPath(root); err != nil {
		return search, err
	}
	for key, target := range map[string]*string{"name_contains": &search.NameContains, "kind": &search.Kind, "after": &search.After} {
		value, present, err := args.string(key)
		if err != nil {
			return search, err
		}
		if present && value == "" {
			return search, fmt.Errorf("%s must not be empty", key)
		}
		*target = value
	}
	for key, target := range map[string]*time.Time{"modified_from": &search.ModifiedFrom, "modified_to": &search.ModifiedTo} {
		value, present, err := args.string(key)
		if err != nil {
			return search, err
		}
		if !present {
			continue
		}
		moment, err := time.Parse(time.RFC3339, value)
		if err != nil || moment.IsZero() {
			return search, fmt.Errorf("%s must be an RFC 3339 date-time with an offset", key)
		}
		*target = moment
	}
	search.Limit, err = contactsOptionalInt(contactsRawArgs(args), "limit", drive.DefaultListLimit, 1, drive.MaxListLimit)
	return search, err
}
