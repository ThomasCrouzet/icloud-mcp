package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// fakeDrive records the calls of every Drive tool.
type fakeDrive struct {
	mu         sync.Mutex
	calls      []string
	items      []drive.Item
	text       drive.FileText
	lastDelete drive.DeleteArgs
	fail       error

	// File version tools.
	versions    drive.VersionList
	versionText drive.FileText
	restored    drive.RestoreResult
	lastRestore drive.RestoreArgs
	lastVersion string

	search     drive.SearchResult
	lastSearch drive.SearchArgs
}

func (f *fakeDrive) record(name string) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.mu.Unlock()
}

func (f *fakeDrive) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeDrive) Status(context.Context) (drive.Status, error) {
	f.record("status")
	return drive.Status{HelperVersion: "1", MacOSVersion: "14", Authorization: "full_access"}, f.fail
}

func (f *fakeDrive) ListItems(_ context.Context, args drive.ListArgs) (drive.ListResult, error) {
	f.record("list_items")
	if f.fail != nil {
		return drive.ListResult{}, f.fail
	}
	return drive.ListResult{Path: args.Path, Items: f.items}, nil
}

func (f *fakeDrive) Search(_ context.Context, args drive.SearchArgs) (drive.SearchResult, error) {
	f.record("search")
	f.lastSearch = args
	if f.fail != nil {
		return drive.SearchResult{}, f.fail
	}
	result := f.search
	result.Root = args.Root
	if result.Items == nil {
		result.Items = []drive.Item{}
	}
	return result, nil
}

func (f *fakeDrive) Get(_ context.Context, path string) (drive.Item, error) {
	f.record("get")
	if f.fail != nil {
		return drive.Item{}, f.fail
	}
	return f.items[0], nil
}

func (f *fakeDrive) ReadFile(_ context.Context, path string, maxBytes int) (drive.FileText, error) {
	f.record("read_file")
	if f.fail != nil {
		return drive.FileText{}, f.fail
	}
	text := f.text
	text.Path = path
	return text, nil
}

func (f *fakeDrive) CreateFolder(_ context.Context, path string) (drive.Item, error) {
	f.record("create_folder")
	if f.fail != nil {
		return drive.Item{}, f.fail
	}
	return drive.Item{Path: path, Name: "folder", Kind: "folder", DownloadState: "not_ubiquitous"}, nil
}

func (f *fakeDrive) WriteFile(_ context.Context, args drive.WriteArgs) (drive.Item, error) {
	f.record("write_file")
	if f.fail != nil {
		return drive.Item{}, f.fail
	}
	return drive.Item{Path: args.Path, Name: "note.txt", Kind: "file", DownloadState: "current"}, nil
}

func (f *fakeDrive) Move(_ context.Context, args drive.MoveArgs) (drive.Item, error) {
	f.record("move")
	if f.fail != nil {
		return drive.Item{}, f.fail
	}
	return drive.Item{Path: args.To, Name: "note.txt", Kind: "file", DownloadState: "current"}, nil
}

func (f *fakeDrive) Delete(_ context.Context, args drive.DeleteArgs) (drive.DeleteResult, error) {
	f.record("delete")
	f.mu.Lock()
	f.lastDelete = args
	f.mu.Unlock()
	if f.fail != nil {
		return drive.DeleteResult{}, f.fail
	}
	return drive.DeleteResult{Deleted: true, Path: args.Path}, nil
}

// deleted reports the arguments of the last delete call.
func (f *fakeDrive) deleted() drive.DeleteArgs {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastDelete
}

func (f *fakeDrive) Download(_ context.Context, path string) (drive.Item, error) {
	f.record("download")
	if f.fail != nil {
		return drive.Item{}, f.fail
	}
	return drive.Item{Path: path, Name: "note.txt", Kind: "file", DownloadState: "downloading"}, nil
}

func (f *fakeDrive) Evict(_ context.Context, path string) (drive.Item, error) {
	f.record("evict")
	if f.fail != nil {
		return drive.Item{}, f.fail
	}
	return drive.Item{Path: path, Name: "note.txt", Kind: "file", DownloadState: "not_downloaded"}, nil
}

func (f *fakeDrive) ListVersions(_ context.Context, path string) (drive.VersionList, error) {
	f.record("list_versions")
	if f.fail != nil {
		return drive.VersionList{}, f.fail
	}
	list := f.versions
	list.Path = path
	if list.Versions == nil {
		list.Versions = []drive.Version{}
	}
	return list, nil
}

func (f *fakeDrive) ReadVersion(_ context.Context, path, versionID string) (drive.FileText, error) {
	f.record("read_version")
	f.mu.Lock()
	f.lastVersion = versionID
	f.mu.Unlock()
	if f.fail != nil {
		return drive.FileText{}, f.fail
	}
	text := f.versionText
	text.Path = path
	return text, nil
}

func (f *fakeDrive) RestoreVersion(_ context.Context, args drive.RestoreArgs) (drive.RestoreResult, error) {
	f.record("restore_version")
	f.mu.Lock()
	f.lastRestore = args
	f.mu.Unlock()
	if f.fail != nil {
		return drive.RestoreResult{}, f.fail
	}
	result := f.restored
	result.Item.Path = args.Path
	return result, nil
}

// fakePhotos records the calls of every Photos tool.
type fakePhotos struct {
	mu      sync.Mutex
	calls   []string
	fail    error
	export  photos.Export
	assets  []photos.Asset
	albums  []photos.Album
	lastArg photos.SearchArgs
	// lastKind and lastLimit hold the arguments of the last album listing.
	lastKind  string
	lastLimit int
}

func (f *fakePhotos) record(name string) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.mu.Unlock()
}

func (f *fakePhotos) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakePhotos) Status(context.Context) (photos.Status, error) {
	f.record("status")
	return photos.Status{HelperVersion: "1", MacOSVersion: "14", Authorization: "full_access"}, f.fail
}

func (f *fakePhotos) ListAlbums(_ context.Context, limit int, kind string) (photos.AlbumsResult, error) {
	f.record("list_albums")
	f.mu.Lock()
	f.lastKind, f.lastLimit = kind, limit
	f.mu.Unlock()
	if f.fail != nil {
		return photos.AlbumsResult{}, f.fail
	}
	// Like the helper: the kind filter runs first, then the limit, and a cut
	// row sets truncated.
	rows := make([]photos.Album, 0, len(f.albums))
	for _, album := range f.albums {
		if kind == "" || album.Kind == kind {
			rows = append(rows, album)
		}
	}
	truncated := len(rows) > limit
	if truncated {
		rows = rows[:limit]
	}
	return photos.AlbumsResult{Albums: rows, Truncated: truncated}, nil
}

func (f *fakePhotos) Search(_ context.Context, args photos.SearchArgs) (photos.SearchResult, error) {
	f.record("search")
	f.mu.Lock()
	f.lastArg = args
	f.mu.Unlock()
	if f.fail != nil {
		return photos.SearchResult{}, f.fail
	}
	return photos.SearchResult{Assets: f.assets}, nil
}

func (f *fakePhotos) Asset(_ context.Context, id string, includeLocation bool) (photos.Asset, error) {
	f.record("asset")
	if f.fail != nil {
		return photos.Asset{}, f.fail
	}
	return f.assets[0], nil
}

func (f *fakePhotos) Export(_ context.Context, id string, maxPixels int) (photos.Export, error) {
	f.record("export")
	if f.fail != nil {
		return photos.Export{}, f.fail
	}
	return f.export, nil
}

func (f *fakePhotos) UpdateFlags(_ context.Context, args photos.UpdateArgs) (photos.Asset, error) {
	f.record("update_flags")
	if f.fail != nil {
		return photos.Asset{}, f.fail
	}
	return f.assets[0], nil
}

func (f *fakePhotos) CreateAlbum(_ context.Context, title string) (photos.Album, error) {
	f.record("create_album")
	if f.fail != nil {
		return photos.Album{}, f.fail
	}
	return photos.Album{ID: "A/1", Title: title, Kind: "album"}, nil
}

func (f *fakePhotos) AddToAlbum(_ context.Context, id, albumID string) (photos.Album, error) {
	f.record("add_to_album")
	if f.fail != nil {
		return photos.Album{}, f.fail
	}
	return photos.Album{ID: albumID, Title: "Trips", Kind: "album"}, nil
}

func (f *fakePhotos) RemoveFromAlbum(_ context.Context, _, albumID string) (photos.Album, error) {
	f.record("remove_from_album")
	return photos.Album{ID: albumID, Title: "Trips", Kind: "album"}, f.fail
}

func (f *fakePhotos) Stage(_ context.Context, args photos.StageArgs) (photos.StageResult, error) {
	f.record("stage")
	return photos.StageResult{Handle: testStageHandle, Filename: args.Filename, ContentType: args.ContentType, Size: 3}, f.fail
}

func (f *fakePhotos) Staged(string) (photos.StagedFile, bool) { return photos.StagedFile{}, false }

func (f *fakePhotos) Import(_ context.Context, args photos.ImportArgs) (photos.ImportResult, error) {
	f.record("import")
	result := photos.ImportResult{Asset: photos.Asset{ID: "NEW/1", MediaType: "image", Width: 4, Height: 3}}
	if args.AlbumID != "" {
		result.Album = &photos.Album{ID: args.AlbumID, Title: "Trips", Kind: "album"}
	}
	return result, f.fail
}

type drivePhotosFixture struct {
	server *server.MCPServer
	drive  *fakeDrive
	photos *fakePhotos
	audit  *bytes.Buffer
	plan   CapabilityPlan
}

func newDrivePhotosFixture(t *testing.T, set config.CapabilitySet, scopes string) *drivePhotosFixture {
	t.Helper()
	resourceScopes, err := config.ParseResourceScopes(scopes)
	if err != nil {
		t.Fatalf("scopes: %v", err)
	}
	plan := NewCapabilityPlanFromConfig(false, set)
	audit := &bytes.Buffer{}
	s := server.NewMCPServer("icloud-mcp", "test",
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
		server.WithStrictInputSchemaDefault(),
	)
	fakeDriveService := &fakeDrive{}
	fakePhotosService := &fakePhotos{}
	RegisterUnified(s, Deps{
		Service:         &icloud.MockService{},
		DriveService:    fakeDriveService,
		PhotosService:   fakePhotosService,
		Audit:           security.NewAuditLogger(audit),
		Redactor:        security.NewRedactor("surface-app-password"),
		Version:         "test",
		ResourceScopes:  resourceScopes,
		ContactsService: noCallContactsService{},
		MailService:     noCallMailService{},
	}, plan)
	return &drivePhotosFixture{server: s, drive: fakeDriveService, photos: fakePhotosService, audit: audit, plan: plan}
}

type helperCall struct {
	result *mcp.CallToolResult
}

func (f *drivePhotosFixture) call(t *testing.T, name string, args map[string]any) helperCall {
	t.Helper()
	encodedArgs, _ := json.Marshal(args)
	message := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"` + name + `","arguments":` + string(encodedArgs) + `}}`
	raw, _ := json.Marshal(f.server.HandleMessage(context.Background(), []byte(message)))
	var envelope struct {
		Result *mcp.CallToolResult `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode response: %v: %s", err, raw)
	}
	if envelope.Error != nil {
		return helperCall{result: &mcp.CallToolResult{IsError: true, Content: []mcp.Content{mcp.TextContent{Type: "text", Text: envelope.Error.Message}}}}
	}
	return helperCall{result: envelope.Result}
}

func (c helperCall) errorPayload(t *testing.T) toolErrorPayload {
	t.Helper()
	if c.result == nil || !c.result.IsError {
		return toolErrorPayload{}
	}
	var payload toolErrorPayload
	_ = json.Unmarshal([]byte(resultText(t, c.result)), &payload)
	return payload
}

func allDriveCapabilities() config.CapabilitySet {
	return config.CapabilitySet{DriveRead: true, DriveWrite: true, DriveDelete: true}
}

func allPhotosCapabilities() config.CapabilitySet {
	return config.CapabilitySet{PhotosRead: true, PhotosWrite: true}
}

func sorted(names ...string) []string {
	out := append([]string{"icloud_capabilities"}, names...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestDriveToolManifestFollowsGates(t *testing.T) {
	cases := []struct {
		name string
		set  config.CapabilitySet
		want []string
	}{
		{"disabled", config.CapabilitySet{}, []string{"icloud_capabilities"}},
		{"read", config.CapabilitySet{DriveRead: true},
			sorted(driveReadToolNames()...)},
		{"read and write", config.CapabilitySet{DriveRead: true, DriveWrite: true},
			sorted(append(append([]string{}, driveReadToolNames()...), driveWriteToolNames()...)...)},
		{"every drive token", allDriveCapabilities(),
			sorted(append(append(append([]string{}, driveReadToolNames()...), driveWriteToolNames()...), driveDeleteToolNames()...)...)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan := NewCapabilityPlanFromConfig(false, c.set)
			got := plan.RegisteredTools()
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("tools = %v, want %v", got, c.want)
			}
		})
	}
}

func TestPhotosToolManifestFollowsGates(t *testing.T) {
	read := NewCapabilityPlanFromConfig(false, config.CapabilitySet{PhotosRead: true})
	if strings.Join(read.RegisteredTools(), ",") != strings.Join(sorted(photosReadToolNames()...), ",") {
		t.Fatalf("read tools = %v", read.RegisteredTools())
	}
	write := NewCapabilityPlanFromConfig(false, config.CapabilitySet{PhotosRead: true, PhotosWrite: true})
	want := sorted(append(append([]string{}, photosReadToolNames()...), photosWriteToolNames()...)...)
	if strings.Join(write.RegisteredTools(), ",") != strings.Join(want, ",") {
		t.Fatalf("write tools = %v, want %v", write.RegisteredTools(), want)
	}
	only := NewCapabilityPlanFromConfig(false, config.CapabilitySet{PhotosWrite: true})
	if only.PhotosReadEnabled() || only.PhotosWriteEnabled() {
		t.Fatal("photos.write needs photos.read")
	}
}

func TestDriveDisabledToolsAreAbsent(t *testing.T) {
	fixture := newDrivePhotosFixture(t, config.CapabilitySet{}, "")
	for _, name := range append(driveReadToolNames(), append(driveWriteToolNames(), driveDeleteToolNames()...)...) {
		if _, ok := fixture.server.ListTools()[name]; ok {
			t.Fatalf("%s is registered without its gate", name)
		}
	}
	if fixture.drive.Count() != 0 {
		t.Fatalf("registration contacted the helper: %d calls", fixture.drive.Count())
	}
}

func TestDriveListFiltersByTheFolderScope(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "drive.read=/Reports")
	fixture.drive.items = []drive.Item{
		{Path: "/Reports/q3.txt", Name: "q3.txt", Kind: "file", DownloadState: "current"},
		{Path: "/Private/x.txt", Name: "x.txt", Kind: "file", DownloadState: "current"},
	}
	call := fixture.call(t, "list_drive_items", map[string]any{"path": "/Reports"})
	if call.result == nil || call.result.IsError {
		t.Fatalf("list failed: %+v", call.result)
	}
	text := resultText(t, call.result)
	if !strings.Contains(text, "q3.txt") || strings.Contains(text, "x.txt") {
		t.Fatalf("list crossed the scope: %s", text)
	}
	denied := fixture.call(t, "list_drive_items", map[string]any{"path": "/Private"})
	if payload := denied.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
	root := fixture.call(t, "list_drive_items", map[string]any{})
	if payload := root.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("an unscoped root listing must fail closed: %+v", payload)
	}
}

func TestDriveReadReportsTextAndTruncation(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.text = drive.FileText{Content: "hello", Size: 100, Bytes: 5, Truncated: true, DownloadState: "current"}
	call := fixture.call(t, "read_drive_file", map[string]any{"path": "/note.txt", "max_bytes": 5})
	if call.result == nil || call.result.IsError {
		t.Fatalf("read failed: %+v", call.result)
	}
	text := resultText(t, call.result)
	for _, want := range []string{`"content":"hello"`, `"truncated":true`, `"download_state":"current"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("read response omits %s: %s", want, text)
		}
	}
}

func TestDriveRefusesAPathEscapeBeforeTheHelper(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	call := fixture.call(t, "read_drive_file", map[string]any{"path": "/../../etc/passwd"})
	if payload := call.errorPayload(t); payload.Code != "validation" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.drive.Count() != 0 {
		t.Fatal("a refused path reached the helper")
	}
}

func TestDriveWriteNeedsTheModifiedValueAndAudits(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	// The input schema refuses a value that is not a modified token.
	refused := fixture.call(t, "write_drive_file", map[string]any{
		"path": "/note.txt", "content": "x", "if_modified": "yesterday",
	})
	if refused.result == nil || !refused.result.IsError {
		t.Fatalf("a bad precondition must fail: %+v", refused.result)
	}
	if fixture.drive.Count() != 0 {
		t.Fatal("a bad precondition reached the helper")
	}
	// A path outside the scope is refused and audited by the handler.
	scoped := newDrivePhotosFixture(t, allDriveCapabilities(), "drive.write=/Reports")
	denied := scoped.call(t, "write_drive_file", map[string]any{
		"path": "/Private/note.txt", "content": "x",
	})
	if payload := denied.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
	if scoped.drive.Count() != 0 {
		t.Fatal("an out-of-scope write reached the helper")
	}
	if !strings.Contains(scoped.audit.String(), `"status":"denied"`) {
		t.Fatalf("audit = %s", scoped.audit.String())
	}
	written := fixture.call(t, "write_drive_file", map[string]any{
		"path": "/note.txt", "content": "x", "if_modified": "2026-12-05T20:54:06.389Z",
	})
	if written.result == nil || written.result.IsError {
		t.Fatalf("write failed: %+v", written.result)
	}
	audit := fixture.audit.String()
	if !strings.Contains(audit, `"domain":"drive"`) || !strings.Contains(audit, `"resourceType":"item"`) {
		t.Fatalf("audit = %s", audit)
	}
	if strings.Contains(audit, "/note.txt") {
		t.Fatalf("audit leaks the raw path: %s", audit)
	}
}

// TestDriveWriteAcceptsTheNanosecondModifiedValue: the helper returns
// modified with nanoseconds (#374). The schema and the handler must pass that
// value, and the millisecond value of an earlier release, to the helper.
func TestDriveWriteAcceptsTheNanosecondModifiedValue(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	for i, token := range []string{"2026-12-05T20:54:06.389100400Z", "2026-12-05T20:54:06.389Z"} {
		written := fixture.call(t, "write_drive_file", map[string]any{
			"path": "/note.txt", "content": "x", "if_modified": token,
		})
		if written.result == nil || written.result.IsError {
			t.Fatalf("write with %q failed: %+v", token, written.result)
		}
		if fixture.drive.Count() != i+1 {
			t.Fatalf("write with %q did not reach the helper", token)
		}
	}
	for _, token := range []string{"2026-12-05T20:54:06.38910040Z", "2026-12-05T20:54:06.3891004001Z"} {
		refused := fixture.call(t, "write_drive_file", map[string]any{
			"path": "/note.txt", "content": "x", "if_modified": token,
		})
		if refused.result == nil || !refused.result.IsError {
			t.Fatalf("%q must be refused: %+v", token, refused.result)
		}
	}
	if fixture.drive.Count() != 2 {
		t.Fatal("a bad precondition reached the helper")
	}
}

// TestDriveWriteRefusesMultibyteContentAboveTheByteLimit: the input schema
// maxLength counts characters while the enforced limit counts bytes, so a
// three-byte character passes the character bound well before the byte limit.
// The refusal must be the typed payload_too_large error: a schema refusal or a
// frame error would hide the limit and the next action.
func TestDriveWriteRefusesMultibyteContentAboveTheByteLimit(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	// Three-byte characters: 87,382 of them are 262,146 bytes.
	content := strings.Repeat("\u2192", drive.MaxWriteBytes/3+1)
	characters := utf8.RuneCountInString(content)
	if len(content) <= drive.MaxWriteBytes || characters > drive.MaxWriteBytes {
		t.Fatalf("fixture content = %d bytes in %d characters, want above %d bytes and within the character bound", len(content), characters, drive.MaxWriteBytes)
	}
	written := fixture.call(t, "write_drive_file", map[string]any{"path": "/big.txt", "content": content})
	if written.result == nil || !written.result.IsError {
		t.Fatalf("content above the byte limit was accepted: %+v", written.result)
	}
	payload := written.errorPayload(t)
	if payload.Code != string(drive.CodePayloadTooLarge) {
		t.Fatalf("code = %q, want %q: %s", payload.Code, drive.CodePayloadTooLarge, payload.Message)
	}
	if payload.Details["reason"] != "field_too_large" {
		t.Fatalf("reason = %q, want field_too_large", payload.Details["reason"])
	}
	if fixture.drive.Count() != 0 {
		t.Fatal("content above the byte limit reached the helper")
	}
}

func TestDriveDeleteNeedsTheExactName(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	refused := fixture.call(t, "delete_drive_item", map[string]any{
		"path": "/Reports/q3.txt", "confirm_name": "q3",
	})
	if payload := refused.errorPayload(t); payload.Code != "validation" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.drive.Count() != 0 {
		t.Fatal("a mismatched confirmation reached the helper")
	}
	deleted := fixture.call(t, "delete_drive_item", map[string]any{
		"path": "/Reports/q3.txt", "confirm_name": "q3.txt",
	})
	if deleted.result == nil || deleted.result.IsError {
		t.Fatalf("delete failed: %+v", deleted.result)
	}
	if !strings.Contains(resultText(t, deleted.result), `"deleted":true`) {
		t.Fatalf("delete response = %s", resultText(t, deleted.result))
	}
}

func TestDriveMoveAuditsBothEnds(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	call := fixture.call(t, "move_drive_item", map[string]any{
		"from": "/Reports/q3.txt", "to": "/Archive/q3.txt",
	})
	if call.result == nil || call.result.IsError {
		t.Fatalf("move failed: %+v", call.result)
	}
	lines := strings.Split(strings.TrimSpace(fixture.audit.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("audit = %q", fixture.audit.String())
	}
	tokens := map[string]bool{}
	for _, line := range lines {
		var record struct {
			Tool          string `json:"tool"`
			Domain        string `json:"domain"`
			ResourceToken string `json:"resourceToken"`
			Status        string `json:"status"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		if record.Tool != "move_drive_item" || record.Domain != "drive" || record.Status != "success" {
			t.Fatalf("audit record = %+v", record)
		}
		if record.ResourceToken == "" {
			t.Fatalf("audit record has no token: %+v", record)
		}
		tokens[record.ResourceToken] = true
	}
	if len(tokens) != 2 {
		t.Fatalf("the move audited one resource only: %q", fixture.audit.String())
	}
}

func TestDriveDeleteCarriesTheRecursiveFlag(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	plain := fixture.call(t, "delete_drive_item", map[string]any{
		"path": "/Reports", "confirm_name": "Reports",
	})
	if plain.result == nil || plain.result.IsError {
		t.Fatalf("delete failed: %+v", plain.result)
	}
	if fixture.drive.deleted().Recursive {
		t.Fatal("a delete without recursive reached the helper as recursive")
	}
	deep := fixture.call(t, "delete_drive_item", map[string]any{
		"path": "/Reports", "confirm_name": "Reports", "recursive": true,
	})
	if deep.result == nil || deep.result.IsError {
		t.Fatalf("recursive delete failed: %+v", deep.result)
	}
	if !fixture.drive.deleted().Recursive {
		t.Fatal("recursive true did not reach the helper")
	}
	before := fixture.drive.Count()
	refused := fixture.call(t, "delete_drive_item", map[string]any{
		"path": "/Reports", "confirm_name": "Reports", "recursive": "yes",
	})
	if refused.result == nil || !refused.result.IsError {
		t.Fatalf("a string recursive flag was accepted: %+v", refused.result)
	}
	if fixture.drive.Count() != before {
		t.Fatal("a refused recursive flag reached the helper")
	}
}

func TestDriveWriteIsAbsentWithoutItsToken(t *testing.T) {
	fixture := newDrivePhotosFixture(t, config.CapabilitySet{DriveRead: true}, "")
	if _, ok := fixture.server.ListTools()["write_drive_file"]; ok {
		t.Fatal("write_drive_file is registered without drive.write")
	}
	if _, ok := fixture.server.ListTools()["delete_drive_item"]; ok {
		t.Fatal("delete_drive_item is registered without drive.delete")
	}
}

func TestPhotosSearchNeedsAnAlbumUnderAScope(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=ALBUM/1")
	refused := fixture.call(t, "search_photos", map[string]any{})
	if payload := refused.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.photos.Count() != 0 {
		t.Fatal("an unscoped search reached the helper")
	}
	allowed := fixture.call(t, "search_photos", map[string]any{"album_id": "ALBUM/1"})
	if payload := allowed.errorPayload(t); payload.Code != "" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.photos.lastArg.AlbumID != "ALBUM/1" {
		t.Fatalf("album = %q", fixture.photos.lastArg.AlbumID)
	}
	other := fixture.call(t, "search_photos", map[string]any{"album_id": "ALBUM/2"})
	if payload := other.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestPhotosAssetToolsFailClosedUnderAScope(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=ALBUM/1")
	for _, name := range []string{"get_photo_metadata", "export_photo_jpeg"} {
		call := fixture.call(t, name, map[string]any{"id": "ASSET/1"})
		if payload := call.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
			t.Fatalf("%s payload = %+v", name, payload)
		}
	}
	if fixture.photos.Count() != 0 {
		t.Fatal("a scoped asset tool reached the helper")
	}
}

func TestPhotosSearchPassesTheDateRange(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.assets = []photos.Asset{{ID: "ASSET/1", MediaType: "image", Width: 4, Height: 3}}
	call := fixture.call(t, "search_photos", map[string]any{
		"from": "2026-01-01T00:00:00Z", "to": "2026-01-31T00:00:00Z", "limit": 5,
	})
	if call.result == nil || call.result.IsError {
		t.Fatalf("search failed: %+v", call.result)
	}
	if fixture.photos.lastArg.From.IsZero() || fixture.photos.lastArg.To.IsZero() {
		t.Fatalf("range = %+v", fixture.photos.lastArg)
	}
	if fixture.photos.lastArg.Limit != 5 {
		t.Fatalf("limit = %d", fixture.photos.lastArg.Limit)
	}
	bad := fixture.call(t, "search_photos", map[string]any{"from": "2026-01-01T00:00:00"})
	if payload := bad.errorPayload(t); payload.Code != "validation" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestPhotosExportReturnsImageContent(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.export = photos.Export{
		Asset:       photos.Asset{ID: "ASSET/1", MediaType: "image", Width: 10, Height: 8},
		MIMEType:    "image/jpeg",
		Bytes:       4,
		Width:       512,
		Height:      384,
		Downscaled:  true,
		ImageBase64: "//3g",
	}
	call := fixture.call(t, "export_photo_jpeg", map[string]any{"id": "ASSET/1"})
	if call.result == nil || call.result.IsError {
		t.Fatalf("export failed: %+v", call.result)
	}
	var images int
	for _, content := range call.result.Content {
		if image, ok := content.(mcp.ImageContent); ok {
			images++
			if image.MIMEType != "image/jpeg" || image.Data == "" {
				t.Fatalf("image content = %+v", image)
			}
		}
	}
	if images != 1 {
		t.Fatalf("image content count = %d, want 1", images)
	}
	if !strings.Contains(resultText(t, call.result), `"bytes":4`) {
		t.Fatalf("metadata = %s", resultText(t, call.result))
	}
}

func TestPhotosWritesNeedFullAccessAndAudit(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.assets = []photos.Asset{{ID: "ASSET/1", MediaType: "image"}}
	noFlag := fixture.call(t, "update_photo", map[string]any{"id": "ASSET/1"})
	if payload := noFlag.errorPayload(t); payload.Code != "validation" {
		t.Fatalf("payload = %+v", payload)
	}
	changed := fixture.call(t, "update_photo", map[string]any{"id": "ASSET/1", "favorite": true})
	if changed.result == nil || changed.result.IsError {
		t.Fatalf("update failed: %+v", changed.result)
	}
	audit := fixture.audit.String()
	if !strings.Contains(audit, `"domain":"photos"`) || !strings.Contains(audit, `"resourceType":"album"`) {
		t.Fatalf("audit = %s", audit)
	}
	album := fixture.call(t, "create_photo_album", map[string]any{"title": "Trips"})
	if album.result == nil || album.result.IsError {
		t.Fatalf("album failed: %+v", album.result)
	}
}

func TestPhotosAlbumScopeGuardsAddToAlbum(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.write=ALBUM/1")
	refused := fixture.call(t, "add_photos_to_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/2"})
	if payload := refused.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
	allowed := fixture.call(t, "add_photos_to_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/1"})
	if payload := allowed.errorPayload(t); payload.Code != "" {
		t.Fatalf("payload = %+v", payload)
	}
	// A new album is outside every album scope, so the scope refuses it.
	created := fixture.call(t, "create_photo_album", map[string]any{"title": "Trips"})
	if payload := created.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestPhotosListReportsTheSharedAlbumKind(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	count := int64(2)
	fixture.photos.albums = []photos.Album{
		{ID: "ALBUM/1", Title: "Trips", Kind: photos.KindAlbum, Count: &count},
		{ID: "SHARED/1", Title: "Family", Kind: photos.KindSharedAlbum, Count: &count},
	}
	listed := fixture.call(t, "list_photo_albums", map[string]any{})
	if listed.result == nil || listed.result.IsError {
		t.Fatalf("list failed: %+v", listed.result)
	}
	text := resultText(t, listed.result)
	if !strings.Contains(text, `"kind":"shared_album"`) {
		t.Fatalf("result = %s", text)
	}
	for _, forbidden := range []string{"owner", "subscriber", "role", "participant"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("the listing must not name %q: %s", forbidden, text)
		}
	}
	if fixture.photos.lastKind != "" {
		t.Fatalf("kind = %q, want none", fixture.photos.lastKind)
	}
}

func TestPhotosListPassesTheKindFilter(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	for _, kind := range []string{"album", "smart_album", "shared_album"} {
		listed := fixture.call(t, "list_photo_albums", map[string]any{"kind": kind, "limit": 5})
		if listed.result == nil || listed.result.IsError {
			t.Fatalf("%s: list failed: %+v", kind, listed.result)
		}
		if fixture.photos.lastKind != kind || fixture.photos.lastLimit != 5 {
			t.Fatalf("%s: service got kind %q limit %d", kind, fixture.photos.lastKind, fixture.photos.lastLimit)
		}
	}
}

func TestPhotosListRefusesABadKindBeforeTheHelper(t *testing.T) {
	// The input schema refuses a value outside the enum at the protocol layer.
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	for _, kind := range []any{"shared", "", "ALBUM", 3, true} {
		call := fixture.call(t, "list_photo_albums", map[string]any{"kind": kind})
		if call.result == nil || !call.result.IsError {
			t.Fatalf("kind %v: result = %+v, want an error", kind, call.result)
		}
	}
	// The handler checks the value again, so a caller without schema
	// validation gets the same refusal.
	fake := &fakePhotos{}
	handler := listPhotoAlbumsHandler(Deps{PhotosService: fake, Redactor: security.NewRedactor("x")})
	for _, kind := range []any{"shared", "", "ALBUM", 3} {
		req := mcp.CallToolRequest{}
		req.Params.Name = "list_photo_albums"
		req.Params.Arguments = map[string]any{"kind": kind}
		res, err := handler(context.Background(), req)
		if err != nil || res == nil || !res.IsError {
			t.Fatalf("kind %v: res = %+v, err = %v", kind, res, err)
		}
		var payload toolErrorPayload
		_ = json.Unmarshal([]byte(resultText(t, res)), &payload)
		if payload.Code != "validation" {
			t.Fatalf("kind %v: payload = %+v", kind, payload)
		}
	}
	if fixture.photos.Count() != 0 || fake.Count() != 0 {
		t.Fatalf("the service ran for a bad kind: %d, %d", fixture.photos.Count(), fake.Count())
	}
}

func TestPhotosListKeepsTheKindUnderAnAlbumScope(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=SHARED/1")
	fixture.photos.albums = []photos.Album{
		{ID: "ALBUM/1", Title: "Trips", Kind: photos.KindAlbum},
		{ID: "SHARED/1", Title: "Family", Kind: photos.KindSharedAlbum},
	}
	listed := fixture.call(t, "list_photo_albums", map[string]any{"kind": "shared_album"})
	text := resultText(t, listed.result)
	if !strings.Contains(text, "SHARED/1") || strings.Contains(text, "ALBUM/1") {
		t.Fatalf("result = %s", text)
	}
}

// photosAlbumRows returns n album rows with the identifiers ALBUM/1 to ALBUM/n.
func photosAlbumRows(n int) []photos.Album {
	rows := make([]photos.Album, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, photos.Album{ID: fmt.Sprintf("ALBUM/%d", i), Title: fmt.Sprintf("Album %d", i), Kind: photos.KindAlbum})
	}
	return rows
}

type photosAlbumList struct {
	Count     int            `json:"count"`
	Albums    []photos.Album `json:"albums"`
	Truncated bool           `json:"truncated"`
}

func listPhotoAlbumsFor(t *testing.T, fixture *drivePhotosFixture, args map[string]any) photosAlbumList {
	t.Helper()
	call := fixture.call(t, "list_photo_albums", args)
	if call.result == nil || call.result.IsError {
		t.Fatalf("list failed: %+v", call.result)
	}
	var list photosAlbumList
	if err := json.Unmarshal([]byte(resultText(t, call.result)), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return list
}

func albumIDs(list photosAlbumList) []string {
	ids := make([]string, 0, len(list.Albums))
	for _, album := range list.Albums {
		ids = append(ids, album.ID)
	}
	return ids
}

// The reproduction of #426: the scope names B, the helper lists A then B, and
// the call asks for one album.
func TestPhotosListAppliesTheScopeBeforeTheLimit(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=B")
	fixture.photos.albums = []photos.Album{
		{ID: "A", Title: "A", Kind: photos.KindAlbum},
		{ID: "B", Title: "B", Kind: photos.KindAlbum},
	}
	list := listPhotoAlbumsFor(t, fixture, map[string]any{"limit": 1})
	if got := albumIDs(list); !slices.Equal(got, []string{"B"}) || list.Count != 1 {
		t.Fatalf("albums = %v, count = %d, want [B]", got, list.Count)
	}
	if list.Truncated {
		t.Fatal("truncated is true, but the only allowed album is in the reply")
	}
	if fixture.photos.lastLimit != photos.MaxAlbums {
		t.Fatalf("helper limit = %d, want the helper maximum %d", fixture.photos.lastLimit, photos.MaxAlbums)
	}
}

func TestPhotosListScopeTruncationIsHonest(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=ALBUM/2,ALBUM/3,ALBUM/4")
	fixture.photos.albums = photosAlbumRows(5)
	cases := []struct {
		limit     int
		want      []string
		truncated bool
	}{
		{limit: 1, want: []string{"ALBUM/2"}, truncated: true},
		{limit: 2, want: []string{"ALBUM/2", "ALBUM/3"}, truncated: true},
		{limit: 3, want: []string{"ALBUM/2", "ALBUM/3", "ALBUM/4"}, truncated: false},
		{limit: 10, want: []string{"ALBUM/2", "ALBUM/3", "ALBUM/4"}, truncated: false},
	}
	for _, tc := range cases {
		list := listPhotoAlbumsFor(t, fixture, map[string]any{"limit": tc.limit})
		if got := albumIDs(list); !slices.Equal(got, tc.want) || list.Count != len(tc.want) || list.Truncated != tc.truncated {
			t.Errorf("limit %d: albums = %v, count = %d, truncated = %v, want %v, %v",
				tc.limit, got, list.Count, list.Truncated, tc.want, tc.truncated)
		}
	}
}

// With a scope, the helper maximum can still cut the library before an
// allowed album. The reply says so.
func TestPhotosListScopeReportsTheHelperMaximum(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=ALBUM/1")
	fixture.photos.albums = photosAlbumRows(photos.MaxAlbums + 1)
	list := listPhotoAlbumsFor(t, fixture, map[string]any{"limit": 5})
	if got := albumIDs(list); !slices.Equal(got, []string{"ALBUM/1"}) {
		t.Fatalf("albums = %v", got)
	}
	if !list.Truncated {
		t.Fatal("truncated is false, but the helper stopped at its maximum")
	}
}

func TestPhotosListNeverShowsAnAlbumOutsideTheScope(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=B,GONE")
	fixture.photos.albums = []photos.Album{
		{ID: "A", Kind: photos.KindAlbum}, {ID: "B", Kind: photos.KindAlbum}, {ID: "C", Kind: photos.KindAlbum},
	}
	list := listPhotoAlbumsFor(t, fixture, map[string]any{})
	if got := albumIDs(list); !slices.Equal(got, []string{"B"}) {
		t.Fatalf("albums = %v, want [B]", got)
	}
}

func TestPhotosListWithoutAScopeKeepsTheRequest(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.albums = photosAlbumRows(3)
	list := listPhotoAlbumsFor(t, fixture, map[string]any{"limit": 2, "kind": "album"})
	if fixture.photos.lastLimit != 2 || fixture.photos.lastKind != "album" {
		t.Fatalf("helper request = limit %d, kind %q, want 2 and album", fixture.photos.lastLimit, fixture.photos.lastKind)
	}
	if got := albumIDs(list); !slices.Equal(got, []string{"ALBUM/1", "ALBUM/2"}) || !list.Truncated {
		t.Fatalf("albums = %v, truncated = %v", got, list.Truncated)
	}
}

func TestPhotosListScopeKeepsTheKindFilterAtTheHelper(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "photos.read=SHARED/2")
	fixture.photos.albums = []photos.Album{
		{ID: "SHARED/1", Kind: photos.KindSharedAlbum}, {ID: "SHARED/2", Kind: photos.KindSharedAlbum},
	}
	list := listPhotoAlbumsFor(t, fixture, map[string]any{"limit": 1, "kind": "shared_album"})
	if got := albumIDs(list); !slices.Equal(got, []string{"SHARED/2"}) || list.Truncated {
		t.Fatalf("albums = %v, truncated = %v", got, list.Truncated)
	}
	if fixture.photos.lastKind != "shared_album" || fixture.photos.lastLimit != photos.MaxAlbums {
		t.Fatalf("helper request = limit %d, kind %q", fixture.photos.lastLimit, fixture.photos.lastKind)
	}
}

func TestPhotosAddToASharedAlbumIsAValidationError(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.fail = &photos.Error{
		Code: photos.CodeValidation, Reason: photos.ReasonSharedAlbumReadOnly,
		Message: "a shared album is read only",
	}
	call := fixture.call(t, "add_photos_to_album", map[string]any{"id": "ASSET/1", "album_id": "SHARED/1"})
	payload := call.errorPayload(t)
	if payload.Code != "validation" || payload.Details["reason"] != "shared_album_read_only" || payload.Retryable {
		t.Fatalf("payload = %+v", payload)
	}
	if !strings.Contains(fixture.audit.String(), `"status":"error"`) {
		t.Fatalf("audit = %s", fixture.audit.String())
	}
}

// photosKindEnum returns the enum of the property kind in one wire schema.
func photosKindEnum(t *testing.T, tool map[string]any, schema string) []string {
	t.Helper()
	root, _ := tool[schema].(map[string]any)
	properties, _ := root["properties"].(map[string]any)
	if schema == "outputSchema" {
		// The output schema lists the album row under albums.items.
		albums, _ := properties["albums"].(map[string]any)
		items, _ := albums["items"].(map[string]any)
		if reference, ok := items["$ref"].(string); ok {
			definitions, _ := root["$defs"].(map[string]any)
			items, _ = definitions[strings.TrimPrefix(reference, "#/$defs/")].(map[string]any)
		}
		properties, _ = items["properties"].(map[string]any)
	}
	kind, _ := properties["kind"].(map[string]any)
	var kinds []string
	values, _ := kind["enum"].([]any)
	for _, value := range values {
		text, _ := value.(string)
		kinds = append(kinds, text)
	}
	return kinds
}

// TestPhotosListSchemasListEveryAlbumKind pins the enum of kind in the input
// schema of list_photo_albums. The handler checks the filter again, so a
// removed input enum would leave every behavior test green. The output schema
// has no enum.
func TestPhotosListSchemasListEveryAlbumKind(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	registered, ok := fixture.server.ListTools()["list_photo_albums"]
	if !ok {
		t.Fatal("list_photo_albums is not registered")
	}
	wire := contractWireTool(t, registered.Tool)
	got := photosKindEnum(t, wire, "inputSchema")
	if strings.Join(got, ",") != strings.Join(photos.AlbumKinds, ",") {
		t.Errorf("inputSchema kind enum = %v, want %v", got, photos.AlbumKinds)
	}
	// The output kind is a plain string: see TestPhotosListOutputSchemaAcceptsAnUnknownKind.
	if got := photosKindEnum(t, wire, "outputSchema"); len(got) != 0 {
		t.Errorf("outputSchema kind enum = %v, want none", got)
	}
}

// TestPhotosListOutputSchemaAcceptsAnUnknownKind keeps the output kind a plain
// string. A newer helper can report a kind that this build does not know, and
// a client that validates structuredContent must not refuse the whole list.
func TestPhotosListOutputSchemaAcceptsAnUnknownKind(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.albums = []photos.Album{
		{ID: "A/1", Title: "Trips", Kind: "album"},
		{ID: "X/1", Title: "Moments", Kind: "moment_album"},
	}
	call := fixture.call(t, "list_photo_albums", map[string]any{})
	if call.result == nil || call.result.IsError {
		t.Fatalf("call failed: %+v", call.result)
	}
	registered := fixture.server.ListTools()["list_photo_albums"]
	writeSchemaValidate(t, registered.Tool, call.result)

	wire := contractWireTool(t, registered.Tool)
	output, _ := wire["outputSchema"].(map[string]any)
	if kinds := photosKindEnum(t, wire, "outputSchema"); len(kinds) != 0 {
		t.Fatalf("the output kind has an enum %v, want a plain string", kinds)
	}
	description := photosKindDescription(output)
	for _, kind := range photos.AlbumKinds {
		if !strings.Contains(description, kind) {
			t.Errorf("the output kind description %q does not name %q", description, kind)
		}
	}
}

func photosKindDescription(output map[string]any) string {
	properties, _ := output["properties"].(map[string]any)
	albums, _ := properties["albums"].(map[string]any)
	items, _ := albums["items"].(map[string]any)
	if ref, ok := items["$ref"].(string); ok {
		definitions, _ := output["$defs"].(map[string]any)
		items, _ = definitions[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
	}
	itemProperties, _ := items["properties"].(map[string]any)
	kind, _ := itemProperties["kind"].(map[string]any)
	description, _ := kind["description"].(string)
	return description
}

// TestPhotosOlderHelperRefusalIsNotRetryable keeps the retry flag of the
// older-helper refusal in the tool payload. An agent that retries an error
// that only a helper update clears wastes calls.
func TestPhotosOlderHelperRefusalIsNotRetryable(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.fail = &photos.Error{
		Code: photos.CodeUnavailable, Reason: "helper_filter_unsupported",
		Message: "the installed macOS helper does not support the kind filter", Retryable: false,
	}
	call := fixture.call(t, "list_photo_albums", map[string]any{"kind": "shared_album"})
	payload := call.errorPayload(t)
	if payload.Code != "unavailable" || payload.Details["reason"] != "helper_filter_unsupported" || payload.Retryable {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestPhotosHelperErrorsReachTheCaller(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
	fixture.photos.fail = &photos.Error{
		Code: photos.CodeUnavailable, Reason: photos.ReasonAssetNotLocal,
		Message: "the photo is in iCloud only", Retryable: true,
	}
	call := fixture.call(t, "get_photo_metadata", map[string]any{"id": "ASSET/1"})
	payload := call.errorPayload(t)
	if payload.Code != "unavailable" || payload.Details["reason"] != "asset_not_local" || !payload.Retryable {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestDriveHelperErrorsKeepTheConflictToken(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.fail = &drive.Error{
		Code: drive.CodeConflict, Reason: drive.ReasonStale,
		Message: "the item changed", CurrentLastModified: "2026-12-05T20:54:06.389Z",
	}
	call := fixture.call(t, "write_drive_file", map[string]any{
		"path": "/note.txt", "content": "x", "if_modified": "2026-12-05T19:00:00.000Z",
	})
	payload := call.errorPayload(t)
	if payload.Code != "conflict" || payload.Details["current_last_modified"] != "2026-12-05T20:54:06.389Z" {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.Reconciliation == "" {
		t.Fatal("a conflict must carry a reconciliation hint")
	}
}

func TestCapabilitiesReportsDriveAndPhotos(t *testing.T) {
	set := allDriveCapabilities()
	set.PhotosRead = true
	fixture := newDrivePhotosFixture(t, set, "")
	call := fixture.call(t, "icloud_capabilities", map[string]any{})
	if call.result == nil || call.result.IsError {
		t.Fatalf("capabilities failed: %+v", call.result)
	}
	text := resultText(t, call.result)
	for _, want := range []string{`"drive":true`, `"photos":true`, `"driveWrite":true`, `"photosRead":true`} {
		if !strings.Contains(text, want) {
			t.Fatalf("capabilities omit %s: %s", want, text)
		}
	}
}
