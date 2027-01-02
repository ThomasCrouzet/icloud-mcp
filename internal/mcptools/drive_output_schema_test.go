package mcptools

import (
	"context"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

func TestDriveToolsDeclareAndValidateOutputSchema(t *testing.T) {
	size := int64(5)
	mod := "2026-01-02T03:04:05.000Z"
	fake := &fakeDrive{
		items: []drive.Item{
			{
				Path:          "/Reports/note.txt",
				Name:          "note.txt",
				Kind:          "file",
				Size:          &size,
				Modified:      &mod,
				DownloadState: "current",
			},
		},
		text: drive.FileText{
			Path:          "/Reports/note.txt",
			Content:       "hello",
			Size:          5,
			Bytes:         5,
			Truncated:     false,
			DownloadState: "current",
		},
	}

	fake.search = drive.SearchResult{Items: fake.items, Truncated: true, NextAfter: "L1JlcG9ydHMvbm90ZS50eHQ="}
	fake.versions = drive.VersionList{Versions: []drive.Version{{VersionID: "QUJD", Modified: mod, Local: true, Current: true}}}
	fake.versionText = fake.text
	fake.restored = drive.RestoreResult{Item: fake.items[0], Bytes: 5, LocalRestored: true, UploadState: drive.UploadUnconfirmed}

	plan := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		DriveRead:   true,
		DriveWrite:  true,
		DriveDelete: true,
	})
	deps := Deps{
		DriveService: fake,
		Redactor:     security.NewRedactor(),
	}

	s := server.NewMCPServer("test", "0.0.0", server.WithToolCapabilities(true))
	names := registerDrive(s, deps, plan)
	if len(names) != 13 {
		t.Fatalf("registered %d Drive tools, want 13", len(names))
	}

	tools := s.ListTools()
	for _, name := range names {
		st, ok := tools[name]
		if !ok {
			t.Fatalf("tool %s not registered", name)
		}
		wire := contractWireTool(t, st.Tool)
		output, declared := wire["outputSchema"].(map[string]any)
		if !declared || output["type"] != "object" || len(output["properties"].(map[string]any)) == 0 {
			t.Fatalf("tool %s declares no object outputSchema", name)
		}
	}

	cases := []struct {
		name string
		args map[string]any
	}{
		{"list_drive_items", map[string]any{"path": "/Reports"}},
		{"search_drive_items", map[string]any{"root": "/Reports"}},
		{"get_drive_item", map[string]any{"path": "/Reports/note.txt"}},
		{"read_drive_file", map[string]any{"path": "/Reports/note.txt"}},
		{"download_drive_item", map[string]any{"path": "/Reports/note.txt"}},
		{"create_drive_folder", map[string]any{"path": "/Reports/2026"}},
		{"write_drive_file", map[string]any{"path": "/Reports/note.txt", "content": "hello"}},
		{"move_drive_item", map[string]any{"from": "/Reports/note.txt", "to": "/Reports/moved.txt"}},
		{"evict_drive_item", map[string]any{"path": "/Reports/moved.txt"}},
		{"delete_drive_item", map[string]any{"path": "/Reports/moved.txt", "confirm_name": "moved.txt"}},
		{"list_drive_file_versions", map[string]any{"path": "/Reports/note.txt"}},
		{"read_drive_file_version", map[string]any{"path": "/Reports/note.txt", "version_id": "QUJDREVGRw=="}},
		{"restore_drive_file_version", map[string]any{"path": "/Reports/note.txt", "version_id": "QUJDREVGRw==", "modified": "2026-12-10T20:00:00.123456789Z"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := tools[tc.name]
			req := mcp.CallToolRequest{}
			req.Params.Name = tc.name
			req.Params.Arguments = tc.args
			res, err := st.Handler(context.Background(), req)
			if err != nil {
				t.Fatalf("%s handler error: %v", tc.name, err)
			}
			writeSchemaValidate(t, st.Tool, res)
		})
	}
}
