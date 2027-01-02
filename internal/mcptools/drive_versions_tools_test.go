package mcptools

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
)

const (
	versionTestID       = "QUJDREVGRw=="
	versionTestModified = "2026-12-10T20:00:00.123456789Z"
)

var versionToolNames = []string{"list_drive_file_versions", "read_drive_file_version", "restore_drive_file_version"}

func versionToolArgs(tool string) map[string]any {
	switch tool {
	case "list_drive_file_versions":
		return map[string]any{"path": "/Docs/a.txt"}
	case "read_drive_file_version":
		return map[string]any{"path": "/Docs/a.txt", "version_id": versionTestID}
	default:
		return map[string]any{"path": "/Docs/a.txt", "version_id": versionTestID, "modified": versionTestModified}
	}
}

func TestVersionToolsRegisterUnderTheirTokens(t *testing.T) {
	read := NewCapabilityPlanFromConfig(false, config.CapabilitySet{DriveRead: true}).RegisteredTools()
	for _, name := range versionToolNames[:2] {
		if !slices.Contains(read, name) {
			t.Fatalf("%s missing under drive.read: %v", name, read)
		}
	}
	if slices.Contains(read, "restore_drive_file_version") {
		t.Fatalf("restore registered without drive.write: %v", read)
	}
	both := NewCapabilityPlanFromConfig(false, config.CapabilitySet{DriveRead: true, DriveWrite: true}).RegisteredTools()
	if !slices.Contains(both, "restore_drive_file_version") {
		t.Fatalf("restore missing under drive.write: %v", both)
	}
	// Reads stay available under read-only; restore does not.
	readOnly := NewCapabilityPlanFromConfig(true, allDriveCapabilities()).RegisteredTools()
	for _, name := range versionToolNames[:2] {
		if !slices.Contains(readOnly, name) {
			t.Fatalf("%s missing under read-only: %v", name, readOnly)
		}
	}
	if slices.Contains(readOnly, "restore_drive_file_version") {
		t.Fatalf("restore registered under read-only: %v", readOnly)
	}
}

func TestVersionToolsApplyThePathRules(t *testing.T) {
	for _, tool := range versionToolNames {
		for _, bad := range []string{"/../../etc/passwd", "/Docs/../x", "/a\x00b", "/"} {
			fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
			args := versionToolArgs(tool)
			args["path"] = bad
			call := fixture.call(t, tool, args)
			if payload := call.errorPayload(t); payload.Code != "validation" {
				t.Fatalf("%s %q: payload = %+v", tool, bad, payload)
			}
			if fixture.drive.Count() != 0 {
				t.Fatalf("%s %q reached the helper", tool, bad)
			}
		}
	}
}

func TestVersionToolsPassASymlinkRefusalOn(t *testing.T) {
	for _, tool := range versionToolNames {
		fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
		fixture.drive.fail = &drive.Error{Code: drive.CodeValidation, Reason: "symlink_refused", Message: "the path is a symbolic link"}
		payload := fixture.call(t, tool, versionToolArgs(tool)).errorPayload(t)
		if payload.Code != "validation" || payload.Details["reason"] != "symlink_refused" {
			t.Fatalf("%s: payload = %+v", tool, payload)
		}
	}
}

func TestVersionToolsApplyTheResourceScopes(t *testing.T) {
	cases := map[string]string{
		"list_drive_file_versions":   "drive.read=/Reports",
		"read_drive_file_version":    "drive.read=/Reports",
		"restore_drive_file_version": "drive.write=/Reports",
	}
	for tool, scope := range cases {
		fixture := newDrivePhotosFixture(t, allDriveCapabilities(), scope)
		payload := fixture.call(t, tool, versionToolArgs(tool)).errorPayload(t)
		if payload.Details["reason"] != "out_of_scope" {
			t.Fatalf("%s: payload = %+v", tool, payload)
		}
		if fixture.drive.Count() != 0 {
			t.Fatalf("%s: an out-of-scope path reached the helper", tool)
		}
		args := versionToolArgs(tool)
		args["path"] = "/Reports/a.txt"
		if call := fixture.call(t, tool, args); call.result == nil || call.result.IsError {
			t.Fatalf("%s: a path in scope failed: %+v", tool, call.result)
		}
	}
}

func TestVersionIDIsOpaqueBoundedAndPassedUnchanged(t *testing.T) {
	long := strings.Repeat("A", drive.MaxVersionIDBytes+1)
	for _, tool := range versionToolNames[1:] {
		for _, bad := range []string{"", long, "not base64!", "../x", "a b"} {
			fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
			args := versionToolArgs(tool)
			args["version_id"] = bad
			call := fixture.call(t, tool, args)
			if call.result == nil || !call.result.IsError {
				t.Fatalf("%s accepted version_id %.12q", tool, bad)
			}
			if fixture.drive.Count() != 0 {
				t.Fatalf("%s sent version_id %.12q to the helper", tool, bad)
			}
		}
	}
	exact := strings.Repeat("A", drive.MaxVersionIDBytes)
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	args := versionToolArgs("read_drive_file_version")
	args["version_id"] = exact
	if call := fixture.call(t, "read_drive_file_version", args); call.result == nil || call.result.IsError {
		t.Fatalf("a 1024 character version_id failed: %+v", call.result)
	}
	if fixture.drive.lastVersion != exact {
		t.Fatal("the handler changed the version_id")
	}
}

func TestVersionNotFoundAndNotForItemStayDistinct(t *testing.T) {
	for _, reason := range []string{drive.ReasonVersionNotFound, drive.ReasonVersionNotForItem} {
		code := drive.CodeNotFound
		if reason == drive.ReasonVersionNotForItem {
			code = drive.CodeValidation
		}
		for _, tool := range versionToolNames[1:] {
			fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
			fixture.drive.fail = &drive.Error{Code: code, Reason: reason, Message: "no such version"}
			payload := fixture.call(t, tool, versionToolArgs(tool)).errorPayload(t)
			if payload.Code != string(code) || payload.Details["reason"] != reason {
				t.Fatalf("%s %s: payload = %+v", tool, reason, payload)
			}
		}
	}
}

func TestListVersionsReturnsRowsAndTruncated(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.versions = drive.VersionList{
		Versions: []drive.Version{
			{VersionID: "QUJD", Modified: versionTestModified, Local: true, Current: true},
			{VersionID: "REVG", Modified: "2026-12-09T10:00:00.000000001Z", Local: false},
		},
		Truncated: true,
	}
	call := fixture.call(t, "list_drive_file_versions", map[string]any{"path": "/Docs/a.txt"})
	if call.result == nil || call.result.IsError {
		t.Fatalf("list failed: %+v", call.result)
	}
	var out struct {
		Path      string          `json:"path"`
		Versions  []drive.Version `json:"versions"`
		Truncated bool            `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(resultText(t, call.result)), &out); err != nil {
		t.Fatal(err)
	}
	if out.Path != "/Docs/a.txt" || len(out.Versions) != 2 || !out.Truncated || !out.Versions[0].Current {
		t.Fatalf("out = %+v", out)
	}
}

func TestAnEmptyVersionListIsNotAFault(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	call := fixture.call(t, "list_drive_file_versions", map[string]any{"path": "/Docs/a.txt"})
	if call.result == nil || call.result.IsError {
		t.Fatalf("an empty list failed: %+v", call.result)
	}
	text := resultText(t, call.result)
	if !strings.Contains(text, `"versions":[]`) || !strings.Contains(text, `"truncated":false`) {
		t.Fatalf("text = %s", text)
	}
}

func TestListVersionsCutsMoreThanFiftyRows(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	rows := make([]drive.Version, drive.MaxVersionRows+1)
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
	if len(out.Versions) != drive.MaxVersionRows || !out.Truncated {
		t.Fatalf("rows = %d, truncated = %v", len(out.Versions), out.Truncated)
	}
}

func TestReadVersionReturnsBoundedTextAndTakesNoMaxBytes(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.versionText = drive.FileText{Content: "old text", Size: 8, Bytes: 8, DownloadState: "current"}
	call := fixture.call(t, "read_drive_file_version", versionToolArgs("read_drive_file_version"))
	if call.result == nil || call.result.IsError {
		t.Fatalf("read failed: %+v", call.result)
	}
	for _, want := range []string{`"content":"old text"`, `"truncated":false`, `"path":"/Docs/a.txt"`} {
		if !strings.Contains(resultText(t, call.result), want) {
			t.Fatalf("response omits %s: %s", want, resultText(t, call.result))
		}
	}
	args := versionToolArgs("read_drive_file_version")
	args["max_bytes"] = 10
	if refused := fixture.call(t, "read_drive_file_version", args); refused.result == nil || !refused.result.IsError {
		t.Fatal("read_drive_file_version accepted max_bytes")
	}
}

func TestRestoreNeedsTheModifiedValue(t *testing.T) {
	for name, modified := range map[string]any{"missing": nil, "empty": "", "bad": "yesterday", "no fraction": "2026-12-10T20:00:00Z"} {
		fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
		args := versionToolArgs("restore_drive_file_version")
		if modified == nil {
			delete(args, "modified")
		} else {
			args["modified"] = modified
		}
		call := fixture.call(t, "restore_drive_file_version", args)
		if call.result == nil || !call.result.IsError {
			t.Fatalf("%s: a restore without a valid modified value ran", name)
		}
		if fixture.drive.Count() != 0 {
			t.Fatalf("%s: reached the helper", name)
		}
	}
}

func TestRestorePassesTheArgumentsAndAudits(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.restored = drive.RestoreResult{
		Item:  drive.Item{Name: "a.txt", Kind: "file", DownloadState: "current"},
		Bytes: 17, LocalRestored: true, UploadState: drive.UploadUnconfirmed,
	}
	call := fixture.call(t, "restore_drive_file_version", versionToolArgs("restore_drive_file_version"))
	if call.result == nil || call.result.IsError {
		t.Fatalf("restore failed: %+v", call.result)
	}
	want := drive.RestoreArgs{Path: "/Docs/a.txt", VersionID: versionTestID, Modified: versionTestModified}
	if fixture.drive.lastRestore != want {
		t.Fatalf("restore args = %+v", fixture.drive.lastRestore)
	}
	for _, want := range []string{`"item":{`, `"bytes":17`, `"local_restored":true`, `"upload_state":"unconfirmed"`} {
		if !strings.Contains(resultText(t, call.result), want) {
			t.Fatalf("result omits %s: %s", want, resultText(t, call.result))
		}
	}
	audit := fixture.audit.String()
	if !strings.Contains(audit, `"tool":"restore_drive_file_version"`) || !strings.Contains(audit, `"status":"success"`) {
		t.Fatalf("audit = %s", audit)
	}
	if strings.Contains(audit, "/Docs/a.txt") || strings.Contains(audit, versionTestID) {
		t.Fatalf("audit leaks the path or the version: %s", audit)
	}
}

func TestRestoreAuditsDeniedStaleAndUnknownOutcomes(t *testing.T) {
	scoped := newDrivePhotosFixture(t, allDriveCapabilities(), "drive.write=/Reports")
	scoped.call(t, "restore_drive_file_version", versionToolArgs("restore_drive_file_version"))
	if !strings.Contains(scoped.audit.String(), `"status":"denied"`) {
		t.Fatalf("audit = %s", scoped.audit.String())
	}

	stale := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	stale.drive.fail = &drive.Error{Code: drive.CodeConflict, Reason: drive.ReasonStale, Message: "the file changed", CurrentLastModified: "2026-12-10T20:05:00.000000001Z"}
	payload := stale.call(t, "restore_drive_file_version", versionToolArgs("restore_drive_file_version")).errorPayload(t)
	if payload.Code != "conflict" || payload.Details["current_last_modified"] != "2026-12-10T20:05:00.000000001Z" || payload.Reconciliation == "" {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(stale.audit.String(), `"status":"error"`) {
		t.Fatalf("audit = %s", stale.audit.String())
	}

	unknown := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	unknown.drive.fail = &drive.Error{Code: drive.CodeOutcomeUnknown, Reason: "unconfirmed", Message: "the upload did not finish"}
	payload = unknown.call(t, "restore_drive_file_version", versionToolArgs("restore_drive_file_version")).errorPayload(t)
	if payload.Code != "outcome_unknown" || !strings.Contains(payload.Reconciliation, "get_drive_item") {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(unknown.audit.String(), `"status":"outcome_unknown"`) {
		t.Fatalf("audit = %s", unknown.audit.String())
	}
	if unknown.drive.Count() != 1 {
		t.Fatalf("the handler repeated the write: %d calls", unknown.drive.Count())
	}
}

func TestVersionToolDescriptionsAndAnnotations(t *testing.T) {
	tools := map[string]struct {
		readOnly, destructive, idempotent bool
	}{
		"list_drive_file_versions":   {true, false, true},
		"read_drive_file_version":    {true, false, true},
		"restore_drive_file_version": {false, true, false},
	}
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	for _, registered := range fixture.server.ListTools() {
		want, ok := tools[registered.Tool.Name]
		if !ok {
			continue
		}
		delete(tools, registered.Tool.Name)
		a := registered.Tool.Annotations
		if a.ReadOnlyHint == nil || *a.ReadOnlyHint != want.readOnly ||
			a.DestructiveHint == nil || *a.DestructiveHint != want.destructive ||
			a.IdempotentHint == nil || *a.IdempotentHint != want.idempotent {
			t.Fatalf("%s annotations = %+v", registered.Tool.Name, a)
		}
		if registered.Tool.OutputSchema.Type == "" {
			t.Fatalf("%s has no output schema", registered.Tool.Name)
		}
		description := registered.Tool.Description
		// The live check of 2027-01-02 found replaced text in iCloud, so no
		// description may say that a write creates no version.
		if strings.Contains(description, "creates no version") || strings.Contains(description, "cannot be recovered") {
			t.Fatalf("%s makes a claim that the live check contradicts: %s", registered.Tool.Name, description)
		}
		if registered.Tool.Name == "list_drive_file_versions" {
			for _, phrase := range []string{"stored on this Mac", "iCloud can hold earlier versions that this list does not show", "empty list is not a fault"} {
				if !strings.Contains(description, phrase) {
					t.Fatalf("list description omits %q: %s", phrase, description)
				}
			}
		}
		if registered.Tool.Name == "restore_drive_file_version" {
			for _, phrase := range []string{"Destructive", "120", "outcome_unknown", "modified", "local_restored true", "upload_state is always unconfirmed", "cannot undo"} {
				if !strings.Contains(description, phrase) {
					t.Fatalf("restore description omits %q: %s", phrase, description)
				}
			}
		}
	}
	if len(tools) != 0 {
		t.Fatalf("tools not registered: %v", tools)
	}
}
