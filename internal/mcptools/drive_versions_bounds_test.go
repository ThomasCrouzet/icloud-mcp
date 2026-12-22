package mcptools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
)

// These tests use the literal bounds on purpose: a test that reads the
// constant passes when the constant changes.

func TestVersionIDSchemaAndHandlerKeepThe1024Bound(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	seen := 0
	for _, registered := range fixture.server.ListTools() {
		switch registered.Tool.Name {
		case "read_drive_file_version", "restore_drive_file_version":
		default:
			continue
		}
		raw, err := json.Marshal(registered.Tool)
		if err != nil {
			t.Fatal(err)
		}
		var listed struct {
			InputSchema struct {
				Properties map[string]struct {
					MaxLength int `json:"maxLength"`
				} `json:"properties"`
			} `json:"inputSchema"`
		}
		if err := json.Unmarshal(raw, &listed); err != nil {
			t.Fatal(err)
		}
		if got := listed.InputSchema.Properties["version_id"].MaxLength; got != 1024 {
			t.Fatalf("%s version_id maxLength = %d, want 1024", registered.Tool.Name, got)
		}
		seen++
	}
	if seen != 2 {
		t.Fatalf("checked %d tools, want 2", seen)
	}
	for _, tool := range []string{"read_drive_file_version", "restore_drive_file_version"} {
		args := versionToolArgs(tool)
		args["version_id"] = strings.Repeat("A", 1025)
		fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
		call := fixture.call(t, tool, args)
		if call.result == nil || !call.result.IsError || fixture.drive.Count() != 0 {
			t.Fatalf("%s accepted a 1025 character version_id", tool)
		}
	}
}

func TestListVersionsReturnsAtMostFiftyRowsAndFlagsTheRest(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	rows := make([]drive.Version, 51)
	for i := range rows {
		rows[i] = drive.Version{VersionID: "QUJD", Modified: versionTestModified}
	}
	fixture.drive.versions = drive.VersionList{Versions: rows}
	call := fixture.call(t, "list_drive_file_versions", map[string]any{"path": "/Docs/a.txt"})
	var out struct {
		Versions  []drive.Version `json:"versions"`
		Truncated bool            `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(resultText(t, call.result)), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Versions) != 50 || !out.Truncated {
		t.Fatalf("rows = %d, truncated = %v; want 50 and true", len(out.Versions), out.Truncated)
	}
}

// F7. A restore of a conflict version reaches the caller as a validation error
// with its own reason, and the handler sends one request only.
func TestRestoreOfAConflictVersionIsAValidationErrorWithItsOwnReason(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.fail = &drive.Error{Code: drive.CodeValidation, Reason: drive.ReasonVersionIsConflict, Message: "conflict version"}
	payload := fixture.call(t, "restore_drive_file_version", versionToolArgs("restore_drive_file_version")).errorPayload(t)
	if payload.Code != string(drive.CodeValidation) || payload.Details["reason"] != "version_is_conflict" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.drive.Count() != 1 {
		t.Fatalf("the handler sent %d requests, want 1", fixture.drive.Count())
	}
}

func TestRestoreDescriptionNamesTheConflictRefusalAndTheHelperBlock(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	for _, registered := range fixture.server.ListTools() {
		if registered.Tool.Name != "restore_drive_file_version" {
			continue
		}
		for _, phrase := range []string{"conflict version", "version_is_conflict", "version_type_differs", "135"} {
			if !strings.Contains(registered.Tool.Description, phrase) {
				t.Fatalf("restore description omits %q: %s", phrase, registered.Tool.Description)
			}
		}
		return
	}
	t.Fatal("restore_drive_file_version is not registered")
}

// GN2. The restore description names every way that the outcome is unknown,
// so a caller does not read a cancel or a failure after the replace as a
// plain failure.
func TestRestoreDescriptionNamesEveryUnknownOutcome(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	for _, registered := range fixture.server.ListTools() {
		if registered.Tool.Name != "restore_drive_file_version" {
			continue
		}
		for _, phrase := range []string{
			"On a timeout, a cancel, or a failure after the replace the result is outcome_unknown",
			"read the file before any retry",
		} {
			if !strings.Contains(registered.Tool.Description, phrase) {
				t.Fatalf("restore description omits %q: %s", phrase, registered.Tool.Description)
			}
		}
		return
	}
	t.Fatal("restore_drive_file_version is not registered")
}
