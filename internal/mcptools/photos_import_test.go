package mcptools

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

const testStageHandle = "stg_0123456789abcdef0123456789abcdef"

// wireHelper replaces only the socket of the helper. The MCP server, the
// staging, the Photos client, and the wire client are the real ones.
type wireHelper struct {
	mu       sync.Mutex
	requests []map[string]any
	// failure is the error object of the next replies. Nil: success.
	failure map[string]any
	entered chan struct{}
	block   chan struct{}
}

func (h *wireHelper) Launch(context.Context, helperclient.LaunchOptions) (helperclient.Endpoint, error) {
	return helperclient.Endpoint{Socket: "/tmp/fake.sock", Token: strings.Repeat("ef", 32)}, nil
}

func (h *wireHelper) RoundTrip(_ context.Context, _ string, line []byte) ([]byte, error) {
	var request struct {
		Op   string         `json:"op"`
		Args map[string]any `json:"args"`
	}
	if err := json.Unmarshal(line, &request); err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.requests = append(h.requests, map[string]any{"op": request.Op, "args": request.Args})
	failure, entered, block := h.failure, h.entered, h.block
	h.entered = nil
	h.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if block != nil {
		<-block
	}
	reply := map[string]any{"v": photos.ProtocolVersion, "ok": failure == nil}
	if failure != nil {
		reply["error"] = failure
	} else {
		album := map[string]any{"id": request.Args["album_id"], "title": "Trips", "kind": "album", "count": 1}
		result := map[string]any{}
		if request.Args["album_id"] != nil {
			result["album"] = album
		}
		if request.Op == photos.OpImportAsset {
			contentType, _ := request.Args["content_type"].(string)
			mediaType, _, _ := strings.Cut(contentType, "/")
			result["asset"] = map[string]any{
				"id": "NEW/1", "media_type": mediaType, "favorite": false, "hidden": false,
				"width": 4, "height": 3, "created_at": nil, "modified_at": nil,
			}
		}
		reply["result"] = result
	}
	encoded, err := json.Marshal(reply)
	return append(encoded, '\n'), err
}

func (h *wireHelper) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.requests)
}

func newImportFixture(t *testing.T, scopes string, readOnly bool) (*drivePhotosFixture, *wireHelper) {
	t.Helper()
	resourceScopes, err := config.ParseResourceScopes(scopes)
	if err != nil {
		t.Fatalf("scopes: %v", err)
	}
	helper := &wireHelper{}
	audit := &bytes.Buffer{}
	s := server.NewMCPServer("icloud-mcp", "test",
		server.WithToolCapabilities(false), server.WithInputSchemaValidation(), server.WithStrictInputSchemaDefault(),
	)
	RegisterUnified(s, Deps{
		Service:         &icloud.MockService{},
		PhotosService:   photos.NewClient(helperclient.Options{Launcher: helper, Connector: helper}),
		Audit:           security.NewAuditLogger(audit),
		Redactor:        security.NewRedactor("surface-app-password"),
		Version:         "test",
		ResourceScopes:  resourceScopes,
		ContactsService: noCallContactsService{},
		MailService:     noCallMailService{},
	}, NewCapabilityPlanFromConfig(readOnly, allPhotosCapabilities()))
	return &drivePhotosFixture{server: s, audit: audit}, helper
}

func stagePhotoFor(t *testing.T, fixture *drivePhotosFixture, contentType, content string) string {
	t.Helper()
	call := fixture.call(t, "stage_photo", map[string]any{
		"filename": "icloud-mcp-test.bin", "content_type": contentType,
		"data": base64.StdEncoding.EncodeToString([]byte(content)),
	})
	if call.result == nil || call.result.IsError {
		t.Fatalf("stage failed: %+v", call.result)
	}
	var staged photos.StageResult
	if err := json.Unmarshal([]byte(resultText(t, call.result)), &staged); err != nil {
		t.Fatal(err)
	}
	return staged.Handle
}

func mustSucceed(t *testing.T, call helperCall) string {
	t.Helper()
	if call.result == nil || call.result.IsError {
		t.Fatalf("result = %+v, want success", call.result)
	}
	return resultText(t, call.result)
}

// auditRecords decodes the audit lines and fails on a field that could carry
// a raw value.
func auditRecords(t *testing.T, fixture *drivePhotosFixture, secrets ...string) []map[string]any {
	t.Helper()
	text := strings.TrimSpace(fixture.audit.String())
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("the audit holds %q: %s", secret, text)
		}
	}
	var records []map[string]any
	for line := range strings.Lines(text) {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("audit line %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

// auditToken is the token that the audit log writes for one identifier.
func auditToken(t *testing.T, resource string) string {
	t.Helper()
	var line bytes.Buffer
	security.NewAuditLogger(&line).LogDomainMutation("tool", "photos", "photo", resource, "success")
	var record map[string]any
	if err := json.Unmarshal(line.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	token, _ := record["resourceToken"].(string)
	return token
}

func wantAudit(t *testing.T, record map[string]any, tool, resourceType, status string) {
	t.Helper()
	token, _ := record["resourceToken"].(string)
	if record["tool"] != tool || record["domain"] != "photos" || record["resourceType"] != resourceType || record["status"] != status || token == "" {
		t.Fatalf("audit = %v, want %s/%s/%s with a token", record, tool, resourceType, status)
	}
}

func TestImportPhotoE2E(t *testing.T) {
	fixture, helper := newImportFixture(t, "", false)
	handle := stagePhotoFor(t, fixture, "video/mp4", "synthetic")
	if helper.count() != 0 {
		t.Fatal("staging reached the helper")
	}
	text := mustSucceed(t, fixture.call(t, "import_photo", map[string]any{"handle": handle, "album_id": "ALBUM/1"}))
	if !strings.Contains(text, `"id":"NEW/1"`) || !strings.Contains(text, `"id":"ALBUM/1"`) || !strings.Contains(text, `"media_type":"video"`) {
		t.Fatalf("result = %s", text)
	}
	records := auditRecords(t, fixture, handle, "NEW/1", "ALBUM/1", "icloud-mcp-test.bin")
	if len(records) != 2 {
		t.Fatalf("audit = %v", records)
	}
	wantAudit(t, records[0], "stage_photo", "staged_file", "success")
	wantAudit(t, records[1], "import_photo", "photo", "success")

	if records[1]["resourceToken"] == records[0]["resourceToken"] || records[1]["resourceToken"] != auditToken(t, "NEW/1") {
		t.Fatalf("the import does not name its asset: %v", records)
	}

	// The handle is used up, so the same call cannot import a second copy.
	repeat := fixture.call(t, "import_photo", map[string]any{"handle": handle, "album_id": "ALBUM/1"}).errorPayload(t)
	if repeat.Code != "not_found" || repeat.Details["reason"] != "staged_file_missing" || helper.count() != 1 {
		t.Fatalf("repeat = %+v, helper calls = %d", repeat, helper.count())
	}
	records = auditRecords(t, fixture, handle)
	if len(records) != 3 || records[2]["resourceToken"] != auditToken(t, handle) {
		t.Fatalf("audit = %v, want the handle of the refused repeat", records)
	}
	wantAudit(t, records[2], "import_photo", "photo", "error")
}

// The import prompt names the staged file, in the same bounded and quoted form
// as each other value. The name reaches neither the audit log nor the prompt of
// an unknown handle.
func TestImportPhotoPromptNamesTheStagedFile(t *testing.T) {
	for _, protocol := range []string{"2025-11-25", ""} {
		var audit bytes.Buffer
		helper := &wireHelper{}
		client := photos.NewClient(helperclient.Options{Launcher: helper, Connector: helper})
		handler := &confirmAnswerHandler{action: mcp.ElicitationResponseActionDecline}
		f := newContractRuntime(t, contractProfile{name: "confirm-import", plan: NewCapabilityPlanFromConfig(false, allPhotosCapabilities())}, func(f *contractRuntime) {
			f.deps = func(d *Deps) {
				d.PhotosService, d.ConfirmEffects, d.Audit = client, config.ConfirmAll, security.NewAuditLogger(&audit)
			}
			f.protocolVersion = protocol
			f.clientOptions = append(f.clientOptions, mcpclient.WithElicitationHandler(handler))
		})
		name := `beach "day" ` + strings.Repeat("n", 200) + ".jpg"
		staged, err := client.Stage(t.Context(), photos.StageArgs{Filename: name, ContentType: "image/jpeg", Data: "AAAA"})
		if err != nil {
			t.Fatal(err)
		}
		album := strings.Repeat("A", 80)
		res := f.call(t, "import_photo", map[string]any{"handle": staged.Handle, "album_id": album})
		if code := confirmErrorCode(t, res); code != codeDeclinedByUser || helper.count() != 0 {
			t.Fatalf("code = %q, helper calls = %d", code, helper.count())
		}
		message := handler.lastMessage()
		for _, want := range []string{
			`filename="beach 'day' nnn`, `content_type="image/jpeg"`, `handle="` + staged.Handle + `"`, `album_id="AAA`,
		} {
			if !strings.Contains(message, want) {
				t.Errorf("prompt %q omits %q", message, want)
			}
		}
		if strings.Contains(message, strings.Repeat("n", maxConfirmFieldBytes)) || len(message) > maxConfirmMessageBytes {
			t.Errorf("the prompt is not bounded: %q", message)
		}
		f.call(t, "import_photo", map[string]any{"handle": testStageHandle})
		if message := handler.lastMessage(); handler.asked() != 2 || strings.Contains(message, "filename") || strings.Contains(message, "content_type") {
			t.Errorf("prompt of an unknown handle = %q", message)
		}
		if text := audit.String(); strings.Count(text, `"status":"denied"`) != 2 || strings.Contains(text, "beach") || strings.Contains(text, "jpeg") {
			t.Errorf("audit = %q", text)
		}
	}
}

// An uncertain import is audited as outcome_unknown.
func TestImportPhotoAuditsAnUncertainOutcome(t *testing.T) {
	fixture, helper := newImportFixture(t, "", false)
	handle := stagePhotoFor(t, fixture, "image/jpeg", "synthetic")
	helper.failure = map[string]any{"code": "timeout", "reason": "change_unconfirmed", "message": "late"}
	if payload := fixture.call(t, "import_photo", map[string]any{"handle": handle}).errorPayload(t); payload.Code != "outcome_unknown" {
		t.Fatalf("payload = %+v", payload)
	}
	records := auditRecords(t, fixture, handle)
	if len(records) != 2 {
		t.Fatalf("audit = %v", records)
	}
	wantAudit(t, records[1], "import_photo", "photo", "outcome_unknown")
}

func TestRemovePhotosFromAlbumE2E(t *testing.T) {
	fixture, helper := newImportFixture(t, "", false)
	text := mustSucceed(t, fixture.call(t, "remove_photos_from_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/1"}))
	if !strings.Contains(text, `"id":"ALBUM/1"`) || helper.requests[0]["op"] != "remove_from_album" {
		t.Fatalf("result = %s, requests = %v", text, helper.requests)
	}
	helper.failure = map[string]any{"code": "validation", "reason": "shared_album_read_only", "message": "read only"}
	shared := fixture.call(t, "remove_photos_from_album", map[string]any{"id": "ASSET/1", "album_id": "SHARED/1"}).errorPayload(t)
	if shared.Code != "validation" || shared.Details["reason"] != "shared_album_read_only" || shared.Retryable {
		t.Fatalf("payload = %+v", shared)
	}
	helper.failure = map[string]any{"code": "timeout", "reason": "change_unconfirmed", "message": "late"}
	late := fixture.call(t, "remove_photos_from_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/1"}).errorPayload(t)
	if late.Code != "outcome_unknown" || late.Reconciliation == "" {
		t.Fatalf("payload = %+v", late)
	}
	records := auditRecords(t, fixture, "ASSET/1", "ALBUM/1", "SHARED/1")
	if len(records) != 3 {
		t.Fatalf("audit = %v", records)
	}
	for i, status := range []string{"success", "error", "outcome_unknown"} {
		wantAudit(t, records[i], "remove_photos_from_album", "album", status)
	}
}

// A scope refuses another album, and an import that names no album, before
// the helper gets a request.
func TestPhotosScopeGuardsRemovalAndImport(t *testing.T) {
	fixture, helper := newImportFixture(t, "photos.write=ALBUM/1", false)
	handle := stagePhotoFor(t, fixture, "image/png", "synthetic")
	refused := []struct {
		tool string
		args map[string]any
	}{
		{"remove_photos_from_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/2"}},
		{"import_photo", map[string]any{"handle": handle, "album_id": "ALBUM/2"}},
		{"import_photo", map[string]any{"handle": handle}},
	}
	for _, tc := range refused {
		payload := fixture.call(t, tc.tool, tc.args).errorPayload(t)
		if payload.Code != "authorization" || payload.Details["reason"] != "out_of_scope" {
			t.Fatalf("%s %v: payload = %+v", tc.tool, tc.args, payload)
		}
	}
	if helper.count() != 0 {
		t.Fatalf("a refused call reached the helper: %v", helper.requests)
	}
	records := auditRecords(t, fixture, "ALBUM/2", handle)
	if len(records) != 4 {
		t.Fatalf("audit = %v", records)
	}
	for _, record := range records[1:] {
		if record["status"] != "denied" {
			t.Fatalf("audit = %v, want denied", record)
		}
	}
	mustSucceed(t, fixture.call(t, "remove_photos_from_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/1"}))
	mustSucceed(t, fixture.call(t, "import_photo", map[string]any{"handle": handle, "album_id": "ALBUM/1"}))
}

func TestPhotosWriteToolsAreAbsentUnderReadOnly(t *testing.T) {
	writable, _ := newImportFixture(t, "", false)
	readOnly, _ := newImportFixture(t, "", true)
	for _, name := range []string{"remove_photos_from_album", "stage_photo", "import_photo"} {
		if _, ok := writable.server.ListTools()[name]; !ok {
			t.Errorf("%s is not registered with photos.write", name)
		}
		if _, ok := readOnly.server.ListTools()[name]; ok {
			t.Errorf("%s is registered under read-only", name)
		}
	}
}

func TestImportPhotoKeyReturnsTheOriginalOutcome(t *testing.T) {
	fixture, helper := newImportFixture(t, "", false)
	handle := stagePhotoFor(t, fixture, "image/heic", "synthetic")
	args := map[string]any{"handle": handle, "album_id": "ALBUM/1", "idempotency_key": "key-1"}
	first := mustSucceed(t, fixture.call(t, "import_photo", args))
	if second := mustSucceed(t, fixture.call(t, "import_photo", args)); second != first {
		t.Fatalf("replay = %s, want %s", second, first)
	}
	for _, other := range []map[string]any{
		{"handle": handle, "album_id": "ALBUM/2", "idempotency_key": "key-1"},
		{"handle": handle, "idempotency_key": "key-1"},
		{"handle": testStageHandle, "album_id": "ALBUM/1", "idempotency_key": "key-1"},
	} {
		if payload := fixture.call(t, "import_photo", other).errorPayload(t); payload.Code != "conflict" {
			t.Fatalf("%v: payload = %+v, want conflict", other, payload)
		}
	}
	if helper.count() != 1 {
		t.Fatalf("helper calls = %d, want 1", helper.count())
	}
}

// An import that passes its bound keeps its uncertain outcome for 24 hours,
// and no repeat reaches the helper: neither with the key, nor without it.
func TestImportPhotoUncertainOutcomeIsRetained(t *testing.T) {
	for _, failure := range []map[string]any{
		{"code": "timeout", "reason": "change_unconfirmed", "message": "late"},
		{"code": "timeout", "reason": "work_timeout", "message": "late"},
	} {
		helper := &wireHelper{failure: failure}
		store := newIdempotencyStore()
		now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
		store.now = func() time.Time { return now }
		client := photos.NewClient(helperclient.Options{Launcher: helper, Connector: helper})
		staged, err := client.Stage(t.Context(), photos.StageArgs{Filename: "a.jpg", ContentType: "image/jpeg", Data: "AAAA"})
		if err != nil {
			t.Fatal(err)
		}
		handler := importPhotoHandler(Deps{PhotosService: client, Redactor: security.NewRedactor("x"), Idempotency: store})
		call := func(key string) toolErrorPayload {
			req := mcp.CallToolRequest{}
			req.Params.Name = "import_photo"
			req.Params.Arguments = map[string]any{"handle": staged.Handle}
			if key != "" {
				req.Params.Arguments = map[string]any{"handle": staged.Handle, "idempotency_key": key}
			}
			result, err := handler(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			return idemErrorPayload(t, result)
		}
		if first := call("key-1"); first.Code != "outcome_unknown" || first.Reconciliation == "" {
			t.Fatalf("first = %+v", first)
		}
		helper.failure = nil
		for _, age := range []time.Duration{0, 16 * time.Minute, 24*time.Hour - time.Second} {
			now = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC).Add(age)
			if replay := call("key-1"); replay.Code != "outcome_unknown" {
				t.Fatalf("replay after %v = %+v", age, replay)
			}
		}
		if without := call(""); without.Code != "not_found" {
			t.Fatalf("repeat without a key = %+v", without)
		}
		if helper.count() != 1 {
			t.Fatalf("helper calls = %d, want 1", helper.count())
		}
	}
}

// Two calls with the same key at the same time make one import.
func TestImportPhotoConcurrentSameKeyImportsOnce(t *testing.T) {
	fixture, helper := newImportFixture(t, "", false)
	handle := stagePhotoFor(t, fixture, "image/jpeg", "synthetic")
	helper.entered, helper.block = make(chan struct{}), make(chan struct{})
	entered := helper.entered
	args := map[string]any{"handle": handle, "idempotency_key": "key-1"}
	results := make(chan string, 2)
	run := func() { results <- resultText(t, fixture.call(t, "import_photo", args).result) }
	go run()
	<-entered
	// Without the key, the reserved file refuses a second import.
	if payload := fixture.call(t, "import_photo", map[string]any{"handle": handle}).errorPayload(t); payload.Code != "conflict" {
		t.Fatalf("payload = %+v, want conflict", payload)
	}
	go run()
	close(helper.block)
	if first, second := <-results, <-results; first != second || !strings.Contains(first, "NEW/1") {
		t.Fatalf("results differ: %q and %q", first, second)
	}
	if helper.count() != 1 {
		t.Fatalf("helper calls = %d, want 1", helper.count())
	}
}

// The handlers check the arguments again, so a host without schema checks
// gets the same refusal, and each refusal is audited.
func TestPhotosImportHandlersRefuseBadArguments(t *testing.T) {
	long := strings.Repeat("k", icloud.MaxUIDLen+1)
	cases := []struct {
		tool string
		args map[string]any
	}{
		{"stage_photo", map[string]any{"handle": "stg_1", "data": "AAAA"}},
		{"stage_photo", map[string]any{"data": 3}},
		{"stage_photo", map[string]any{"path": "/etc/hosts"}},
		{"stage_photo", map[string]any{"filename": "../a.jpg", "content_type": "image/jpeg", "data": "AAAA"}},
		{"import_photo", map[string]any{}},
		{"import_photo", map[string]any{"handle": "/tmp/a.jpg"}},
		{"import_photo", map[string]any{"handle": testStageHandle, "album_id": ""}},
		{"import_photo", map[string]any{"handle": testStageHandle, "album_id": 4}},
		{"import_photo", map[string]any{"handle": testStageHandle, "idempotency_key": long}},
		{"import_photo", map[string]any{"handle": testStageHandle, "extra": true}},
		{"remove_photos_from_album", map[string]any{"id": "ASSET/1"}},
		{"remove_photos_from_album", map[string]any{"album_id": "ALBUM/1"}},
		{"remove_photos_from_album", map[string]any{"id": "ASSET/1", "album_id": "ALBUM/1", "extra": true}},
	}
	for _, tc := range cases {
		helper := &wireHelper{}
		audit := &bytes.Buffer{}
		deps := Deps{
			PhotosService: photos.NewClient(helperclient.Options{Launcher: helper, Connector: helper}),
			Redactor:      security.NewRedactor("x"), Audit: security.NewAuditLogger(audit),
		}
		handler := map[string]server.ToolHandlerFunc{
			"stage_photo": stagePhotoHandler(deps), "import_photo": importPhotoHandler(deps),
			"remove_photos_from_album": removePhotosFromAlbumHandler(deps),
		}[tc.tool]
		req := mcp.CallToolRequest{}
		req.Params.Name = tc.tool
		req.Params.Arguments = tc.args
		result, err := handler(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if payload := idemErrorPayload(t, result); payload.Code != "validation" || payload.Retryable {
			t.Errorf("%s %v: payload = %+v, want validation", tc.tool, tc.args, payload)
		}
		if helper.count() != 0 || strings.Count(audit.String(), "\n") != 1 || strings.Contains(audit.String(), `"success"`) {
			t.Errorf("%s %v: helper calls = %d, audit = %q", tc.tool, tc.args, helper.count(), audit.String())
		}
	}
}
