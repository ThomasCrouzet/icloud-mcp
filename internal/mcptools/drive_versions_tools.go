package mcptools

import (
	"context"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
)

// The file version tools. A normal write to an iCloud Drive file creates no
// earlier version: a version exists only when an app saves one. An empty list
// is therefore not a fault. docs/decisions/0013-drive-file-versions.md holds
// the design and docs/research/0009-drive-file-versions-probe-20261210.md the
// measurements.

const driveNoVersionNote = " A normal write creates no version, so an empty list is not a fault."

// driveVersionIDProperty is the opaque identifier of one version. The pattern
// only checks the alphabet. No tool parses the value.
func driveVersionIDProperty() map[string]any {
	return map[string]any{
		"type": "string", "minLength": 1, "maxLength": drive.MaxVersionIDBytes,
		"pattern":     `^[A-Za-z0-9+/]+={0,2}$`,
		"description": "Opaque version_id from list_drive_file_versions; pass it back unchanged",
	}
}

func newListDriveFileVersionsTool() mcp.Tool {
	return driveTool("list_drive_file_versions",
		"Lists the earlier versions of one iCloud Drive file that exist on this Mac, the current file first as current true, then the others by date, newest first. At most 50 rows, then truncated is true."+driveNoVersionNote+" A version exists only when an app saves one.",
		true, false, true, driveSchema([]string{"path"}, map[string]any{
			"path": drivePathProperty(drivePathHelp),
		}), mcp.WithOutputSchema[drive.VersionList]())
}

func newReadDriveFileVersionTool() mcp.Tool {
	return driveTool("read_drive_file_version",
		"Returns the UTF-8 text of one earlier version of an iCloud Drive file, at most 262144 bytes, and reports truncated. A version that is in iCloud only downloads first. A normal write creates no version, so list_drive_file_versions may return none."+driveUntrusted,
		true, false, true, driveSchema([]string{"path", "version_id"}, map[string]any{
			"path":       drivePathProperty(drivePathHelp),
			"version_id": driveVersionIDProperty(),
		}), mcp.WithOutputSchema[driveFileResponse]())
}

func newRestoreDriveFileVersionTool() mcp.Tool {
	return driveTool("restore_drive_file_version",
		"Destructive: replaces the current text of one iCloud Drive file with an earlier version, only when modified equals its current modified value from get_drive_item. The replaced text becomes no version and cannot be recovered. Refuses a conflict version (reason version_is_conflict) and a version with another file name extension (reason version_type_differs) before any write. Waits up to 120 seconds for iCloud to report the file as uploaded, with no wait when macOS says it is not an iCloud item. That report can predate the restore, so a success proves the text on this Mac, not its upload. Holds the helper for up to 135 seconds, so other Drive writes wait meanwhile. On a timeout, a cancel, or a failure after the replace the result is outcome_unknown: read the file before any retry. A normal write creates no version, so a file may have nothing to restore.",
		false, true, false, driveSchema([]string{"path", "version_id", "modified"}, map[string]any{
			"path":       drivePathProperty(drivePathHelp),
			"version_id": driveVersionIDProperty(),
			"modified":   map[string]any{"type": "string", "maxLength": 30, "pattern": `^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.([0-9]{3}|[0-9]{9})Z$`, "description": "Current modified value of the file, from get_drive_item"},
		}), mcp.WithOutputSchema[drive.RestoreResult]())
}

// driveVersionArgs parses the path and the version_id that two tools share.
func driveVersionArgs(deps Deps, action string, args remindersArgs, needID bool) (canonical, versionID string, failure *mcp.CallToolResult) {
	path, present, err := args.string("path")
	if err != nil || !present {
		return "", "", driveValidation(deps.Redactor, drivePathMessage(err, present))
	}
	canonical, failure = driveInspectPath(deps, action, path)
	if failure != nil {
		return canonical, "", failure
	}
	if canonical == "/" {
		return canonical, "", driveValidation(deps.Redactor, "path must name a file, not the root")
	}
	if !needID {
		return canonical, "", nil
	}
	versionID, present, err = args.string("version_id")
	if err != nil {
		return canonical, "", driveValidation(deps.Redactor, err.Error())
	}
	if !present {
		return canonical, "", driveValidation(deps.Redactor, fmt.Sprintf("required parameter %q not found", "version_id"))
	}
	if err := drive.ValidVersionID(versionID); err != nil {
		return canonical, "", driveValidation(deps.Redactor, err.Error())
	}
	return canonical, versionID, nil
}

func listDriveFileVersionsHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		const label = "listing iCloud Drive file versions"
		args, err := parseRemindersArgs(req, "path")
		if err != nil {
			return driveValidation(deps.Redactor, err.Error()), nil
		}
		canonical, _, failure := driveVersionArgs(deps, config.ResourceDriveRead, args, false)
		if failure != nil {
			return failure, nil
		}
		if err := driveContextError(ctx); err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		list, err := deps.DriveService.ListVersions(ctx, canonical)
		if err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		if len(list.Versions) > drive.MaxVersionRows {
			list.Versions = list.Versions[:drive.MaxVersionRows]
			list.Truncated = true
		}
		if list.Versions == nil {
			list.Versions = []drive.Version{}
		}
		return writeJSON(deps.Redactor, list), nil
	}
}

func readDriveFileVersionHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		const label = "reading an iCloud Drive file version"
		args, err := parseRemindersArgs(req, "path", "version_id")
		if err != nil {
			return driveValidation(deps.Redactor, err.Error()), nil
		}
		canonical, versionID, failure := driveVersionArgs(deps, config.ResourceDriveRead, args, true)
		if failure != nil {
			return failure, nil
		}
		if err := driveContextError(ctx); err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		text, err := deps.DriveService.ReadVersion(ctx, canonical, versionID)
		if err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		return writeJSON(deps.Redactor, driveFileResponse{
			Path: text.Path, Content: text.Content, Size: text.Size, Bytes: text.Bytes,
			Truncated: text.Truncated, DownloadState: text.DownloadState,
		}), nil
	}
}

func restoreDriveFileVersionHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		const tool = "restore_drive_file_version"
		const label = "restoring an iCloud Drive file version"
		args, err := parseRemindersArgs(req, "path", "version_id", "modified")
		if err != nil {
			driveAudit(deps, tool, "", "denied")
			return driveValidation(deps.Redactor, err.Error()), nil
		}
		canonical, versionID, failure := driveVersionArgs(deps, config.ResourceDriveWrite, args, true)
		if failure != nil {
			driveAudit(deps, tool, canonical, "denied")
			return failure, nil
		}
		modified, present, err := args.string("modified")
		if err != nil || !present || !drive.ValidTimestamp(modified) {
			driveAudit(deps, tool, canonical, "denied")
			return driveValidation(deps.Redactor, "modified must be the current modified value from get_drive_item"), nil
		}
		if err := driveContextError(ctx); err != nil {
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		result, err := deps.DriveService.RestoreVersion(ctx, drive.RestoreArgs{Path: canonical, VersionID: versionID, Modified: modified})
		if err != nil {
			driveAudit(deps, tool, canonical, driveAuditStatus(err))
			return driveErrorResult(deps.Redactor, label, err), nil
		}
		driveAudit(deps, tool, canonical, "success")
		return writeJSON(deps.Redactor, result), nil
	}
}
