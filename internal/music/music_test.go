package music

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// fakeHelper answers one canned result per operation and records the requests.
type fakeHelper struct {
	mu       sync.Mutex
	requests []map[string]any
	replies  map[string]any
	failures map[string]map[string]any
}

func newFakeHelper() *fakeHelper {
	return &fakeHelper{replies: map[string]any{}, failures: map[string]map[string]any{}}
}

func (f *fakeHelper) RoundTrip(_ context.Context, _ string, line []byte) ([]byte, error) {
	var request map[string]any
	if err := json.Unmarshal(line, &request); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.requests = append(f.requests, request)
	op, _ := request["op"].(string)
	reply, ok := f.replies[op]
	failure, failed := f.failures[op]
	f.mu.Unlock()
	var payload []byte
	if failed {
		payload, _ = json.Marshal(map[string]any{"v": ProtocolVersion, "ok": false, "error": failure})
	} else {
		if !ok {
			reply = map[string]any{}
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			return nil, err
		}
		payload, _ = json.Marshal(map[string]any{"v": ProtocolVersion, "ok": true, "result": json.RawMessage(encoded)})
	}
	return append(payload, '\n'), nil
}

func (f *fakeHelper) last() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1]
}

func (f *fakeHelper) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

type fakeLauncher struct{}

func (fakeLauncher) Launch(_ context.Context, _ helperclient.LaunchOptions) (helperclient.Endpoint, error) {
	return helperclient.Endpoint{Socket: "/tmp/fake.sock", Token: strings.Repeat("ef", 32)}, nil
}

func newClient(helper *fakeHelper) *Client {
	return NewClient(helperclient.Options{Launcher: fakeLauncher{}, Connector: helper})
}

func args(t *testing.T, helper *fakeHelper) map[string]any {
	t.Helper()
	last := helper.last()
	if last == nil {
		t.Fatal("no request reached the helper")
	}
	out, _ := last["args"].(map[string]any)
	return out
}

func TestTheClientSpeaksTheMusicDomain(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpStatus] = Status{HelperVersion: "1", MacOSVersion: "14", Authorization: AuthorizationAuthorized}
	if _, err := newClient(helper).Status(context.Background()); err != nil {
		t.Fatalf("status: %v", err)
	}
	if got := helper.last()["domain"]; got != "music" {
		t.Fatalf("domain = %v, want music", got)
	}
}

func TestListPlaylistsBoundsAndCursor(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListPlaylists] = PlaylistsResult{Playlists: []Playlist{{ID: "p.A", Name: "A"}}, Truncated: true, NextCursor: "c25"}
	client := newClient(helper)
	result, err := client.ListPlaylists(context.Background(), ListArgs{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got := args(t, helper)["limit"]; got != float64(DefaultPlaylistLimit) {
		t.Fatalf("default limit = %v", got)
	}
	if result.NextCursor != "c25" || !result.Truncated {
		t.Fatalf("result = %+v", result)
	}
	if _, err := client.ListPlaylists(context.Background(), ListArgs{Limit: MaxPlaylistLimit, Cursor: "c25"}); err != nil {
		t.Fatalf("list with cursor: %v", err)
	}
	if got := args(t, helper)["cursor"]; got != "c25" {
		t.Fatalf("cursor = %v", got)
	}
	before := helper.count()
	for _, bad := range []ListArgs{{Limit: -1}, {Limit: MaxPlaylistLimit + 1}, {Cursor: "25"}, {Cursor: "c-1"}, {Cursor: "c01"}, {Cursor: "c100001"}} {
		typed := AsError(errOf(client.ListPlaylists(context.Background(), bad)))
		if typed == nil || typed.Code != CodeValidation {
			t.Fatalf("%+v: err = %v, want validation", bad, typed)
		}
	}
	if helper.count() != before {
		t.Fatal("an invalid call reached the helper")
	}
}

func errOf[T any](_ T, err error) error { return err }

func TestListPlaylistsRefusesTooManyRows(t *testing.T) {
	helper := newFakeHelper()
	rows := make([]Playlist, 3)
	for i := range rows {
		rows[i] = Playlist{ID: "p.A", Name: "A"}
	}
	helper.replies[OpListPlaylists] = PlaylistsResult{Playlists: rows}
	_, err := newClient(helper).ListPlaylists(context.Background(), ListArgs{Limit: 2})
	if typed := AsError(err); typed == nil || typed.Code != CodeProtocolError {
		t.Fatalf("err = %v, want protocol_error", typed)
	}
}

func TestGetPlaylistChecksTheIdentifierAndTheAnswer(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for _, bad := range []string{"", "p.A/tracks", "../x", "p.A?x", strings.Repeat("a", MaxIdentifierBytes+1)} {
		typed := AsError(errOf(client.Playlist(context.Background(), bad, ListArgs{})))
		if typed == nil || typed.Code != CodeValidation {
			t.Fatalf("%q: err = %v, want validation", bad, typed)
		}
	}
	if helper.count() != 0 {
		t.Fatal("an invalid identifier reached the helper")
	}
	helper.replies[OpGetPlaylist] = PlaylistDetail{Playlist: Playlist{ID: "p.OTHER"}}
	if _, err := client.Playlist(context.Background(), "p.A", ListArgs{}); AsError(err) == nil || AsError(err).Code != CodeProtocolError {
		t.Fatalf("another playlist must be a protocol error, got %v", err)
	}
	helper.replies[OpGetPlaylist] = PlaylistDetail{Playlist: Playlist{ID: "p.A", Name: "A"}, Tracks: []Entry{{ID: "i.1", Kind: "song", Title: "T", Source: "library"}}}
	detail, err := client.Playlist(context.Background(), "p.A", ListArgs{})
	if err != nil || len(detail.Tracks) != 1 {
		t.Fatalf("detail = %+v, err = %v", detail, err)
	}
	if got := args(t, helper)["limit"]; got != float64(DefaultTrackLimit) {
		t.Fatalf("limit = %v", got)
	}
}

func TestSearchBounds(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchCatalog] = EntriesResult{Items: []Entry{{ID: "1", Kind: "song", Title: "T", Source: "catalog"}}}
	helper.replies[OpSearchLibrary] = EntriesResult{}
	client := newClient(helper)
	if _, err := client.SearchCatalog(context.Background(), SearchArgs{Text: "blue"}); err != nil {
		t.Fatalf("search: %v", err)
	}
	wire := args(t, helper)
	if wire["limit"] != float64(DefaultSearchLimit) || wire["kind"] != "song" || wire["text"] != "blue" {
		t.Fatalf("args = %v", wire)
	}
	result, err := client.SearchLibrary(context.Background(), SearchArgs{Text: "blue", Kind: "album", Limit: MaxSearchLimit})
	if err != nil || result.Items == nil {
		t.Fatalf("library search = %+v, %v", result, err)
	}
	before := helper.count()
	for _, bad := range []SearchArgs{
		{}, {Text: "  "}, {Text: strings.Repeat("a", MaxSearchTextBytes+1)}, {Text: "x", Kind: "playlist"},
		{Text: "x", Limit: MaxSearchLimit + 1}, {Text: "x", Limit: -2}, {Text: "a\x00b"},
	} {
		typed := AsError(errOf(client.SearchCatalog(context.Background(), bad)))
		if typed == nil || typed.Code != CodeValidation {
			t.Fatalf("%+v: err = %v, want validation", bad, typed)
		}
	}
	if helper.count() != before {
		t.Fatal("an invalid search reached the helper")
	}
}

func TestSearchRefusesTooManyRows(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchCatalog] = EntriesResult{Items: []Entry{{ID: "1"}, {ID: "2"}}}
	_, err := newClient(helper).SearchCatalog(context.Background(), SearchArgs{Text: "x", Limit: 1})
	if typed := AsError(err); typed == nil || typed.Code != CodeProtocolError {
		t.Fatalf("err = %v, want protocol_error", typed)
	}
}

func TestRecentlyPlayedBounds(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	if _, err := client.RecentlyPlayed(context.Background(), 0); err != nil {
		t.Fatalf("recent: %v", err)
	}
	if got := args(t, helper)["limit"]; got != float64(DefaultRecentLimit) {
		t.Fatalf("limit = %v", got)
	}
	if _, err := client.RecentlyPlayed(context.Background(), MaxRecentLimit+1); AsError(err) == nil || AsError(err).Code != CodeValidation {
		t.Fatalf("err = %v, want validation", err)
	}
}

func TestCreatePlaylistValidatesBeforeTheCall(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	many := make([]string, MaxSongIDs+1)
	for i := range many {
		many[i] = "1" + strings.Repeat("0", i%5) + string(rune('a'+i%26))
	}
	for name, bad := range map[string]CreateArgs{
		"empty name":    {},
		"blank name":    {Name: "   "},
		"long name":     {Name: strings.Repeat("n", MaxNameBytes+1)},
		"long text":     {Name: "Mix", Description: strings.Repeat("d", MaxDescriptionBytes+1)},
		"control name":  {Name: "a\nb"},
		"bad song":      {Name: "Mix", SongIDs: []string{"1/2"}},
		"repeated song": {Name: "Mix", SongIDs: []string{"1", "1"}},
		"too many":      {Name: "Mix", SongIDs: many},
	} {
		typed := AsError(errOf(client.CreatePlaylist(context.Background(), bad)))
		if typed == nil || typed.Code != CodeValidation {
			t.Fatalf("%s: err = %v, want validation", name, typed)
		}
	}
	if helper.count() != 0 {
		t.Fatal("an invalid create reached the helper")
	}
}

func TestCreatePlaylistSendsOneMutation(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpCreatePlaylist] = WriteResult{Playlist: Playlist{ID: "p.NEW", Name: "Road trip"}, Added: 2, Confirmed: true}
	result, err := newClient(helper).CreatePlaylist(context.Background(), CreateArgs{Name: " Road trip ", SongIDs: []string{"100", "200"}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !result.Confirmed || result.Added != 2 || helper.count() != 1 {
		t.Fatalf("result = %+v, requests = %d", result, helper.count())
	}
	wire := args(t, helper)
	if wire["name"] != "Road trip" {
		t.Fatalf("name = %v, want trimmed", wire["name"])
	}
}

func TestAddTracksChecksTheArguments(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for name, bad := range map[string]AddArgs{
		"no id":    {SongIDs: []string{"1"}},
		"bad id":   {ID: "p.A/x", SongIDs: []string{"1"}},
		"no songs": {ID: "p.A"},
		"bad song": {ID: "p.A", SongIDs: []string{"x y"}},
		"repeat":   {ID: "p.A", SongIDs: []string{"1", "1"}},
	} {
		typed := AsError(errOf(client.AddTracks(context.Background(), bad)))
		if typed == nil || typed.Code != CodeValidation {
			t.Fatalf("%s: err = %v, want validation", name, typed)
		}
	}
	if helper.count() != 0 {
		t.Fatal("an invalid add reached the helper")
	}
}

func TestAWriteIsSentOnceAndNeverRepeated(t *testing.T) {
	for name, failure := range map[string]map[string]any{
		"change_unconfirmed": {"code": "timeout", "reason": "change_unconfirmed", "message": "no confirmation"},
		"work_timeout":       {"code": "timeout", "reason": "work_timeout", "message": "too long"},
	} {
		helper := newFakeHelper()
		helper.failures[OpAddTracks] = failure
		helper.failures[OpCreatePlaylist] = failure
		client := newClient(helper)
		_, err := client.AddTracks(context.Background(), AddArgs{ID: "p.A", SongIDs: []string{"1"}})
		typed := AsError(err)
		if typed == nil || typed.Code != CodeOutcomeUnknown || typed.Retryable {
			t.Fatalf("%s add: err = %v, want a non retryable outcome_unknown", name, typed)
		}
		_, err = client.CreatePlaylist(context.Background(), CreateArgs{Name: "Mix"})
		typed = AsError(err)
		if typed == nil || typed.Code != CodeOutcomeUnknown || typed.Retryable {
			t.Fatalf("%s create: err = %v, want a non retryable outcome_unknown", name, typed)
		}
		if helper.count() != 2 {
			t.Fatalf("%s: %d requests for 2 calls: the client repeated a write", name, helper.count())
		}
	}
}

func TestADeadlineOnAWriteIsOutcomeUnknown(t *testing.T) {
	helper := &hangingHelper{}
	client := NewClient(helperclient.Options{Launcher: fakeLauncher{}, Connector: helper})
	ctx, cancel := context.WithTimeout(context.Background(), 50_000_000)
	defer cancel()
	_, err := client.AddTracks(ctx, AddArgs{ID: "p.A", SongIDs: []string{"1"}})
	typed := AsError(err)
	if typed == nil || typed.Code != CodeOutcomeUnknown {
		t.Fatalf("err = %v, want outcome_unknown", typed)
	}
	if helper.calls != 1 {
		t.Fatalf("%d round trips, want 1", helper.calls)
	}
}

type hangingHelper struct{ calls int }

func (h *hangingHelper) RoundTrip(ctx context.Context, _ string, _ []byte) ([]byte, error) {
	h.calls++
	<-ctx.Done()
	return nil, &machelper.AfterDispatchError{Err: context.DeadlineExceeded}
}

func TestAnUnconfirmedWriteResultIsPassedThrough(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpAddTracks] = WriteResult{Playlist: Playlist{ID: "p.A", Name: "A"}, Added: 1, Confirmed: false}
	result, err := newClient(helper).AddTracks(context.Background(), AddArgs{ID: "p.A", SongIDs: []string{"1"}})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if result.Confirmed {
		t.Fatal("a write that the helper did not confirm must not be reported as confirmed")
	}
}

func TestAWriteResultForAnotherPlaylistIsRefused(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpAddTracks] = WriteResult{Playlist: Playlist{ID: "p.OTHER"}, Added: 1, Confirmed: true}
	_, err := newClient(helper).AddTracks(context.Background(), AddArgs{ID: "p.A", SongIDs: []string{"1"}})
	// The helper already ran the write: the outcome is known to be on another list.
	if typed := AsError(err); typed == nil || typed.Code != CodeOutcomeUnknown {
		t.Fatalf("err = %v, want outcome_unknown", typed)
	}
}

func TestDistinctReasonsForDeniedAndMissingSubscription(t *testing.T) {
	denied := AuthorizationReason(AuthorizationDenied)
	if denied != ReasonTCCDenied {
		t.Fatalf("denied = %q", denied)
	}
	if ReasonSubscriptionRequired == ReasonTCCDenied || ReasonSubscriptionRequired == "" {
		t.Fatal("the subscription reason must differ from the denial reason")
	}
	if AuthorizationReason(AuthorizationAuthorized) != "" {
		t.Fatal("authorized has no reason")
	}
	if AuthorizationReason(AuthorizationNotDetermined) != ReasonTCCNotDetermined ||
		AuthorizationReason(AuthorizationRestricted) != ReasonTCCRestricted {
		t.Fatal("not_determined and restricted keep their own reasons")
	}
	helper := newFakeHelper()
	helper.failures[OpListPlaylists] = map[string]any{"code": "authorization", "reason": "subscription_required", "message": "no subscription"}
	typed := AsError(errOf(newClient(helper).ListPlaylists(context.Background(), ListArgs{})))
	if typed == nil || typed.Code != CodeAuthorization || typed.Reason != ReasonSubscriptionRequired {
		t.Fatalf("err = %v", typed)
	}
}

func TestNoTokenFieldCrossesTheSocketInArguments(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpAddTracks] = WriteResult{Playlist: Playlist{ID: "p.A"}, Added: 1}
	helper.replies[OpCreatePlaylist] = WriteResult{Playlist: Playlist{ID: "p.N"}}
	client := newClient(helper)
	_, _ = client.AddTracks(context.Background(), AddArgs{ID: "p.A", SongIDs: []string{"1"}})
	_, _ = client.CreatePlaylist(context.Background(), CreateArgs{Name: "Mix"})
	_, _ = client.SearchCatalog(context.Background(), SearchArgs{Text: "x"})
	helper.mu.Lock()
	defer helper.mu.Unlock()
	for _, request := range helper.requests {
		for key := range request["args"].(map[string]any) {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "token") || strings.Contains(lower, "authorization") {
				t.Fatalf("argument %q looks like a token", key)
			}
		}
		for key := range request {
			switch key {
			case "v", "domain", "token", "op", "args":
			default:
				t.Fatalf("unexpected envelope key %q", key)
			}
		}
	}
}

func TestTheUserTokenIsNeverInAnyResultType(t *testing.T) {
	for _, value := range []any{Playlist{}, Entry{}, PlaylistsResult{}, PlaylistDetail{}, EntriesResult{}, WriteResult{}} {
		encoded, _ := json.Marshal(value)
		if strings.Contains(strings.ToLower(string(encoded)), "token") {
			t.Fatalf("%T has a token field: %s", value, encoded)
		}
	}
}

func TestStatusReportsTheAuthorization(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpStatus] = Status{HelperVersion: "1.9.0", MacOSVersion: "27.2.1", Authorization: AuthorizationNotDetermined}
	status, err := newClient(helper).Status(context.Background())
	if err != nil || status.Authorization != "not_determined" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}
