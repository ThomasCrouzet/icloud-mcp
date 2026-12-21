package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/music"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// fakeMusic records the calls of every Music tool. No test uses MusicKit or
// the network.
type fakeMusic struct {
	mu    sync.Mutex
	calls []string
	fail  error
	last  any
	write music.WriteResult
}

func (f *fakeMusic) record(name string, arg any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
	f.last = arg
	return f.fail
}

func (f *fakeMusic) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeMusic) Status(context.Context) (music.Status, error) {
	return music.Status{Authorization: music.AuthorizationAuthorized}, f.record("status", nil)
}

func (f *fakeMusic) ListPlaylists(_ context.Context, args music.ListArgs) (music.PlaylistsResult, error) {
	if err := f.record("list_playlists", args); err != nil {
		return music.PlaylistsResult{}, err
	}
	return music.PlaylistsResult{Playlists: []music.Playlist{{ID: "p.A", Name: "Road trip"}}, Truncated: true, NextCursor: "c25"}, nil
}

func (f *fakeMusic) Playlist(_ context.Context, id string, args music.ListArgs) (music.PlaylistDetail, error) {
	if err := f.record("playlist", args); err != nil {
		return music.PlaylistDetail{}, err
	}
	return music.PlaylistDetail{Playlist: music.Playlist{ID: id, Name: "Road trip"}, Tracks: []music.Entry{{ID: "i.1", Kind: "song", Title: "Blue", Source: "library"}}}, nil
}

func (f *fakeMusic) SearchLibrary(_ context.Context, args music.SearchArgs) (music.EntriesResult, error) {
	if err := f.record("search_library", args); err != nil {
		return music.EntriesResult{}, err
	}
	return music.EntriesResult{Items: []music.Entry{{ID: "i.1", Kind: args.Kind, Title: "Blue", Source: "library"}}}, nil
}

func (f *fakeMusic) SearchCatalog(_ context.Context, args music.SearchArgs) (music.EntriesResult, error) {
	if err := f.record("search_catalog", args); err != nil {
		return music.EntriesResult{}, err
	}
	return music.EntriesResult{Items: []music.Entry{{ID: "100", Kind: args.Kind, Title: "Blue", Source: "catalog"}}}, nil
}

func (f *fakeMusic) RecentlyPlayed(_ context.Context, limit int) (music.EntriesResult, error) {
	if err := f.record("recently_played", limit); err != nil {
		return music.EntriesResult{}, err
	}
	return music.EntriesResult{Items: []music.Entry{}}, nil
}

func (f *fakeMusic) CreatePlaylist(_ context.Context, args music.CreateArgs) (music.WriteResult, error) {
	if err := f.record("create_playlist", args); err != nil {
		return music.WriteResult{}, err
	}
	if f.write.Playlist.ID != "" {
		return f.write, nil
	}
	return music.WriteResult{Playlist: music.Playlist{ID: "p.NEW", Name: args.Name}, Added: len(args.SongIDs), Confirmed: true}, nil
}

func (f *fakeMusic) AddTracks(_ context.Context, args music.AddArgs) (music.WriteResult, error) {
	if err := f.record("add_tracks", args); err != nil {
		return music.WriteResult{}, err
	}
	if f.write.Playlist.ID != "" {
		return f.write, nil
	}
	return music.WriteResult{Playlist: music.Playlist{ID: args.ID, Name: "Road trip"}, Added: len(args.SongIDs), Confirmed: true}, nil
}

type musicFixture struct {
	server *server.MCPServer
	music  *fakeMusic
	audit  *bytes.Buffer
}

func newMusicFixture(t *testing.T, readOnly bool, set config.CapabilitySet, scopes string) *musicFixture {
	t.Helper()
	resourceScopes, err := config.ParseResourceScopes(scopes)
	if err != nil {
		t.Fatalf("scopes: %v", err)
	}
	plan := NewCapabilityPlanFromConfig(readOnly, set)
	audit := &bytes.Buffer{}
	s := server.NewMCPServer("icloud-mcp", "test",
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
		server.WithStrictInputSchemaDefault(),
	)
	service := &fakeMusic{}
	RegisterUnified(s, Deps{
		Service:         &icloud.MockService{},
		MusicService:    service,
		Audit:           security.NewAuditLogger(audit),
		Redactor:        security.NewRedactor("surface-app-password"),
		Version:         "test",
		ResourceScopes:  resourceScopes,
		ContactsService: noCallContactsService{},
		MailService:     noCallMailService{},
	}, plan)
	return &musicFixture{server: s, music: service, audit: audit}
}

func (f *musicFixture) call(t *testing.T, name string, args map[string]any) helperCall {
	t.Helper()
	encoded, _ := json.Marshal(args)
	message := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"` + name + `","arguments":` + string(encoded) + `}}`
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

func allMusicCapabilities() config.CapabilitySet {
	return config.CapabilitySet{MusicRead: true, MusicWrite: true}
}

func TestMusicToolManifestFollowsGates(t *testing.T) {
	if got := len(musicReadToolNames()) + len(musicWriteToolNames()); got != 7 {
		t.Fatalf("%d Music tools, want 7", got)
	}
	read := NewCapabilityPlanFromConfig(false, config.CapabilitySet{MusicRead: true})
	if strings.Join(read.RegisteredTools(), ",") != strings.Join(sorted(musicReadToolNames()...), ",") {
		t.Fatalf("read tools = %v", read.RegisteredTools())
	}
	write := NewCapabilityPlanFromConfig(false, allMusicCapabilities())
	want := sorted(append(append([]string{}, musicReadToolNames()...), musicWriteToolNames()...)...)
	if strings.Join(write.RegisteredTools(), ",") != strings.Join(want, ",") {
		t.Fatalf("write tools = %v", write.RegisteredTools())
	}
	only := NewCapabilityPlanFromConfig(false, config.CapabilitySet{MusicWrite: true})
	if only.MusicReadEnabled() || only.MusicWriteEnabled() {
		t.Fatal("music.write needs music.read")
	}
	off := NewCapabilityPlanFromConfig(false, config.CapabilitySet{})
	if off.MusicEnabled() {
		t.Fatal("Music is off without a token")
	}
}

func TestMusicWritesAreRefusedUnderGlobalReadOnly(t *testing.T) {
	fixture := newMusicFixture(t, true, allMusicCapabilities(), "")
	for _, name := range musicWriteToolNames() {
		call := fixture.call(t, name, map[string]any{"name": "x", "id": "p.A", "song_ids": []string{"1"}})
		if call.result == nil || !call.result.IsError {
			t.Fatalf("%s must not run under global read-only", name)
		}
	}
	if fixture.music.Count() != 0 {
		t.Fatal("a write reached the service under global read-only")
	}
	read := fixture.call(t, "list_music_playlists", map[string]any{})
	if read.result == nil || read.result.IsError {
		t.Fatalf("reads stay available under read-only: %+v", read.result)
	}
}

func TestMusicDescriptionsStateThatTheServerCannotUndoAWrite(t *testing.T) {
	for _, tool := range []mcp.Tool{newCreateMusicPlaylistTool(), newAddTracksToMusicPlaylistTool()} {
		text := strings.ToLower(tool.Description)
		if !strings.Contains(text, "cannot undo") || !strings.Contains(text, "music app") {
			t.Fatalf("%s: description must say that the server cannot undo the write and that the user removes it in the Music app: %q", tool.Name, tool.Description)
		}
		if tool.Annotations.ReadOnlyHint == nil || *tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s must not be read only", tool.Name)
		}
		if tool.Annotations.IdempotentHint != nil && *tool.Annotations.IdempotentHint {
			t.Fatalf("%s must not be idempotent: a repeat adds again", tool.Name)
		}
	}
	for _, tool := range []mcp.Tool{newListMusicPlaylistsTool(), newGetMusicPlaylistTool(), newSearchMusicLibraryTool(), newSearchMusicCatalogTool(), newListRecentlyPlayedTool()} {
		if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
			t.Fatalf("%s must be read only", tool.Name)
		}
		if !strings.Contains(tool.Description, "untrusted") {
			t.Fatalf("%s must call titles untrusted data", tool.Name)
		}
	}
}

func TestMusicReadsReachTheServiceWithBounds(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	for name, args := range map[string]map[string]any{
		"list_music_playlists": {"limit": 10, "cursor": "c25"},
		"get_music_playlist":   {"id": "p.A", "limit": 5},
		"search_music_library": {"text": "blue", "kind": "album"},
		"search_music_catalog": {"text": "blue"},
		"list_recently_played": {"limit": 3},
	} {
		call := fixture.call(t, name, args)
		if call.result == nil || call.result.IsError {
			t.Fatalf("%s failed: %+v", name, call.result)
		}
	}
	if fixture.music.Count() != 5 {
		t.Fatalf("%d service calls, want 5", fixture.music.Count())
	}
	list := fixture.call(t, "list_music_playlists", map[string]any{})
	text := resultText(t, list.result)
	if !strings.Contains(text, `"next_cursor":"c25"`) || !strings.Contains(text, `"truncated":true`) {
		t.Fatalf("list result = %s", text)
	}
}

func TestMusicRejectsBadBoundsBeforeTheService(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	cases := map[string]map[string]any{
		"list_music_playlists":         {"limit": music.MaxPlaylistLimit + 1},
		"get_music_playlist":           {"id": "p.A/x"},
		"search_music_library":         {"text": strings.Repeat("a", music.MaxSearchTextBytes+1)},
		"search_music_catalog":         {"text": "x", "kind": "playlist"},
		"list_recently_played":         {"limit": music.MaxRecentLimit + 1},
		"create_music_playlist":        {"name": strings.Repeat("n", music.MaxNameBytes+1)},
		"add_tracks_to_music_playlist": {"id": "p.A", "song_ids": []string{"1", "1"}},
	}
	for name, args := range cases {
		call := fixture.call(t, name, args)
		if call.result == nil || !call.result.IsError {
			t.Fatalf("%s must fail validation", name)
		}
	}
	cursor := fixture.call(t, "list_music_playlists", map[string]any{"cursor": "25"})
	if cursor.result == nil || !cursor.result.IsError {
		t.Fatal("a cursor that no tool issued must fail")
	}
	if fixture.music.Count() != 0 {
		t.Fatalf("%d calls reached the service", fixture.music.Count())
	}
}

func TestMusicToolsTakeNoTokenArgument(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	for _, key := range []string{"token", "developer_token", "user_token", "music_user_token", "authorization"} {
		call := fixture.call(t, "search_music_catalog", map[string]any{"text": "x", key: "abc"})
		if call.result == nil || !call.result.IsError {
			t.Fatalf("%s must be an unknown argument", key)
		}
	}
	if fixture.music.Count() != 0 {
		t.Fatal("a token argument reached the service")
	}
}

func TestAMusicWriteIsNeverRepeated(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"create_music_playlist":        {"name": "Road trip"},
		"add_tracks_to_music_playlist": {"id": "p.A", "song_ids": []string{"100"}},
	} {
		fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
		fixture.music.fail = &music.Error{Code: music.CodeOutcomeUnknown, Reason: "unconfirmed", Message: "no confirmation"}
		call := fixture.call(t, name, args)
		payload := call.errorPayload(t)
		if payload.Code != "outcome_unknown" || payload.Retryable || payload.Reconciliation == "" {
			t.Fatalf("%s: payload = %+v", name, payload)
		}
		if !strings.Contains(payload.Reconciliation, "Read the playlist") {
			t.Fatalf("%s: reconciliation = %q", name, payload.Reconciliation)
		}
		if fixture.music.Count() != 1 {
			t.Fatalf("%s: %d service calls for one tool call", name, fixture.music.Count())
		}
		if !strings.Contains(fixture.audit.String(), "outcome_unknown") {
			t.Fatalf("%s: audit = %s", name, fixture.audit.String())
		}
	}
}

func TestATimeoutOnAMusicWriteIsOutcomeUnknownAndNotRetryable(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	fixture.music.fail = &music.Error{Code: music.CodeOutcomeUnknown, Message: "deadline", Retryable: true}
	payload := fixture.call(t, "add_tracks_to_music_playlist", map[string]any{"id": "p.A", "song_ids": []string{"100"}}).errorPayload(t)
	if payload.Code != "outcome_unknown" || payload.Retryable {
		t.Fatalf("payload = %+v: a write must never advertise a retry", payload)
	}
}

func TestAnUnconfirmedMusicWriteIsNotReportedAsConfirmed(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	fixture.music.write = music.WriteResult{Playlist: music.Playlist{ID: "p.A"}, Added: 1, Confirmed: false}
	call := fixture.call(t, "add_tracks_to_music_playlist", map[string]any{"id": "p.A", "song_ids": []string{"100"}})
	if call.result == nil || call.result.IsError {
		t.Fatalf("add failed: %+v", call.result)
	}
	text := resultText(t, call.result)
	if !strings.Contains(text, `"confirmed":false`) || !strings.Contains(text, "get_music_playlist") {
		t.Fatalf("an unconfirmed write must say so and point at the read-back: %s", text)
	}
	if !strings.Contains(fixture.audit.String(), "outcome_unknown") {
		t.Fatalf("audit must record an unconfirmed write as outcome_unknown: %s", fixture.audit.String())
	}
}

func TestMusicUnknownCatalogIdentifierIsReported(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	fixture.music.fail = &music.Error{Code: music.CodeValidation, Reason: music.ReasonUnknownCatalogID, Message: "1 song identifier(s) are not in the Apple Music catalog; nothing was added"}
	payload := fixture.call(t, "add_tracks_to_music_playlist", map[string]any{"id": "p.A", "song_ids": []string{"999"}}).errorPayload(t)
	if payload.Code != "validation" || payload.Details["reason"] != "unknown_catalog_id" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestMusicAuthorizationAndSubscriptionHaveDistinctReasons(t *testing.T) {
	reasons := map[string]string{}
	for name, reason := range map[string]string{
		"denied":       music.ReasonTCCDenied,
		"subscription": music.ReasonSubscriptionRequired,
		"not_editable": music.ReasonPlaylistNotEditable,
	} {
		fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
		fixture.music.fail = &music.Error{Code: music.CodeAuthorization, Reason: reason, Message: "refused"}
		payload := fixture.call(t, "list_music_playlists", map[string]any{}).errorPayload(t)
		if payload.Code != "authorization" || payload.Details["reason"] != reason {
			t.Fatalf("%s: payload = %+v", name, payload)
		}
		reasons[payload.Details["reason"]] = name
	}
	if len(reasons) != 3 {
		t.Fatalf("reasons collide: %v", reasons)
	}
}

func TestMusicPlaylistScopeGuardsWrites(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "music.write=p.OK")
	refused := fixture.call(t, "add_tracks_to_music_playlist", map[string]any{"id": "p.OTHER", "song_ids": []string{"100"}})
	if payload := refused.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.music.Count() != 0 {
		t.Fatal("an out of scope add reached the service")
	}
	allowed := fixture.call(t, "add_tracks_to_music_playlist", map[string]any{"id": "p.OK", "song_ids": []string{"100"}})
	if payload := allowed.errorPayload(t); payload.Code != "" {
		t.Fatalf("payload = %+v", payload)
	}
	// A new playlist cannot be inside a playlist scope: the tool fails closed.
	created := fixture.call(t, "create_music_playlist", map[string]any{"name": "Mix"})
	if payload := created.errorPayload(t); payload.Details["reason"] != "out_of_scope" {
		t.Fatalf("payload = %+v", payload)
	}
	if fixture.music.Count() != 1 {
		t.Fatalf("%d service calls, want only the allowed add", fixture.music.Count())
	}
	open := newMusicFixture(t, false, allMusicCapabilities(), "music.write=*")
	if payload := open.call(t, "create_music_playlist", map[string]any{"name": "Mix"}).errorPayload(t); payload.Code != "" {
		t.Fatalf("a star scope must not restrict: %+v", payload)
	}
}

func TestMusicTextNeverReachesTheAuditLog(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	fixture.call(t, "create_music_playlist", map[string]any{"name": "SecretPlaylistName", "description": "SecretDescription", "song_ids": []string{"100"}})
	fixture.call(t, "add_tracks_to_music_playlist", map[string]any{"id": "p.A", "song_ids": []string{"100"}})
	fixture.call(t, "search_music_catalog", map[string]any{"text": "SecretSearchText"})
	fixture.music.fail = &music.Error{Code: music.CodeInternal, Message: "failed"}
	fixture.call(t, "create_music_playlist", map[string]any{"name": "SecretPlaylistName"})
	audit := fixture.audit.String()
	for _, secret := range []string{"SecretPlaylistName", "SecretDescription", "SecretSearchText"} {
		if strings.Contains(audit, secret) {
			t.Fatalf("audit holds %q: %s", secret, audit)
		}
	}
	if !strings.Contains(audit, `"domain":"music"`) || !strings.Contains(audit, `"resourceType":"playlist"`) {
		t.Fatalf("audit = %s", audit)
	}
}

func TestMusicErrorMessagesDoNotEchoCallerText(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	payload := fixture.call(t, "search_music_catalog", map[string]any{"text": "SecretSearchText", "kind": "playlist"}).errorPayload(t)
	if strings.Contains(payload.Message, "SecretSearchText") {
		t.Fatalf("message echoes the search text: %q", payload.Message)
	}
}

func TestMusicWriteReportsTheCatalogIdentifiersItSent(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	call := fixture.call(t, "create_music_playlist", map[string]any{"name": "Mix", "song_ids": []string{"100", "200"}})
	text := resultText(t, call.result)
	if !strings.Contains(text, `"confirmed":true`) || !strings.Contains(text, `"added":2`) {
		t.Fatalf("result = %s", text)
	}
}

func TestCapabilitiesReportsMusic(t *testing.T) {
	fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
	call := fixture.call(t, "icloud_capabilities", map[string]any{})
	text := resultText(t, call.result)
	for _, want := range []string{`"music":true`, `"musicRead":true`, `"musicWrite":true`} {
		if !strings.Contains(text, want) {
			t.Fatalf("capabilities omit %s: %s", want, text)
		}
	}
	off := newMusicFixture(t, false, config.CapabilitySet{CalendarRead: true}, "")
	if strings.Contains(resultText(t, off.call(t, "icloud_capabilities", map[string]any{}).result), "music") {
		t.Fatal("a disabled domain must not appear")
	}
}

func hint(value *bool) string {
	if value == nil {
		return "unset"
	}
	return strings.ToLower(strconv.FormatBool(*value))
}

// TestMusicAnnotationHintsArePinned pins all four hints of every Music tool.
// Destructive is false on purpose: both writes only append, and no tool
// removes or renames anything. Open world is true: every call reaches Apple.
func TestMusicAnnotationHintsArePinned(t *testing.T) {
	type want struct{ readOnly, destructive, idempotent, openWorld string }
	reads := want{"true", "false", "true", "true"}
	writes := want{"false", "false", "false", "true"}
	table := []struct {
		tool mcp.Tool
		want want
	}{
		{newListMusicPlaylistsTool(), reads},
		{newGetMusicPlaylistTool(), reads},
		{newSearchMusicLibraryTool(), reads},
		{newSearchMusicCatalogTool(), reads},
		{newListRecentlyPlayedTool(), reads},
		{newCreateMusicPlaylistTool(), writes},
		{newAddTracksToMusicPlaylistTool(), writes},
	}
	if len(table) != len(musicReadToolNames())+len(musicWriteToolNames()) {
		t.Fatalf("the table holds %d tools, the manifest %d", len(table), len(musicReadToolNames())+len(musicWriteToolNames()))
	}
	for _, row := range table {
		a := row.tool.Annotations
		got := want{hint(a.ReadOnlyHint), hint(a.DestructiveHint), hint(a.IdempotentHint), hint(a.OpenWorldHint)}
		if got != row.want {
			t.Errorf("%s hints (readOnly, destructive, idempotent, openWorld) = %+v, want %+v", row.tool.Name, got, row.want)
		}
	}
}

// TestAConfirmedMusicWriteIsAuditedOnceAsSuccessWithTheTokenOfThePlaylistID
// checks the success entry: one line per write, status success, and the token
// of the playlist identifier, not of the name.
func TestAConfirmedMusicWriteIsAuditedOnceAsSuccessWithTheTokenOfThePlaylistID(t *testing.T) {
	expected := func(id string) string {
		var line bytes.Buffer
		security.NewAuditLogger(&line).LogDomainMutation("x", "music", "playlist", id, "success")
		var entry map[string]any
		if err := json.Unmarshal(line.Bytes(), &entry); err != nil {
			t.Fatalf("audit line: %v", err)
		}
		return entry["resourceToken"].(string)
	}
	for _, row := range []struct {
		tool, id string
		args     map[string]any
	}{
		{"create_music_playlist", "p.NEW", map[string]any{"name": "SecretPlaylistName", "song_ids": []string{"100"}}},
		{"add_tracks_to_music_playlist", "p.A", map[string]any{"id": "p.A", "song_ids": []string{"100"}}},
	} {
		fixture := newMusicFixture(t, false, allMusicCapabilities(), "")
		if call := fixture.call(t, row.tool, row.args); call.result == nil || call.result.IsError {
			t.Fatalf("%s failed: %+v", row.tool, call.result)
		}
		lines := strings.Split(strings.TrimSpace(fixture.audit.String()), "\n")
		if len(lines) != 1 {
			t.Fatalf("%s: %d audit lines, want one: %q", row.tool, len(lines), fixture.audit.String())
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
			t.Fatalf("%s: audit line %q: %v", row.tool, lines[0], err)
		}
		if entry["tool"] != row.tool || entry["domain"] != "music" || entry["resourceType"] != "playlist" || entry["status"] != "success" {
			t.Fatalf("%s: audit entry = %v", row.tool, entry)
		}
		if token, _ := entry["resourceToken"].(string); token == "" || token != expected(row.id) {
			t.Fatalf("%s: resourceToken = %v, want the token of %q", row.tool, entry["resourceToken"], row.id)
		}
	}
}
