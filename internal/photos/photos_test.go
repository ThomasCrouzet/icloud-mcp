package photos

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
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

type fakeLauncher struct{}

func (fakeLauncher) Launch(_ context.Context, _ helperclient.LaunchOptions) (helperclient.Endpoint, error) {
	return helperclient.Endpoint{Socket: "/tmp/fake.sock", Token: strings.Repeat("ef", 32)}, nil
}

func newClient(helper *fakeHelper) *Client {
	return NewClient(helperclient.Options{Launcher: fakeLauncher{}, Connector: helper})
}

func TestSearchSendsTheFilters(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchAssets] = SearchResult{Assets: []Asset{{
		ID: "A/1", MediaType: "image", Width: 10, Height: 20,
	}}}
	favorite := true
	result, err := newClient(helper).Search(context.Background(), SearchArgs{
		From:            time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:              time.Date(2026, 1, 31, 23, 59, 59, 0, time.UTC),
		AlbumID:         "ALBUM/1",
		MediaType:       "image",
		Favorite:        &favorite,
		Limit:           10,
		Offset:          2,
		IncludeLocation: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(result.Assets) != 1 || result.Assets[0].ID != "A/1" {
		t.Fatalf("assets = %+v", result.Assets)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["from"] != "2026-01-01T00:00:00.000Z" {
		t.Fatalf("from = %v", args["from"])
	}
	if args["to"] != "2026-01-31T23:59:59.000Z" {
		t.Fatalf("to = %v", args["to"])
	}
	if args["album_id"] != "ALBUM/1" {
		t.Fatalf("album_id = %v", args["album_id"])
	}
	if args["favorite"] != true {
		t.Fatalf("favorite = %v", args["favorite"])
	}
	if args["offset"] != float64(2) {
		t.Fatalf("offset = %v", args["offset"])
	}
	if args["include_location"] != true {
		t.Fatalf("include_location = %v", args["include_location"])
	}
}

func TestSearchBoundsAndArguments(t *testing.T) {
	cases := map[string]SearchArgs{
		"limit low":   {Limit: -1},
		"limit high":  {Limit: MaxSearchLimit + 1},
		"offset low":  {Offset: -1},
		"offset high": {Offset: MaxOffset + 1},
		"media type":  {MediaType: "audio"},
		"album id":    {AlbumID: "bad id"},
		"reversed":    {From: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	for label, args := range cases {
		if _, err := newClient(newFakeHelper()).Search(context.Background(), args); err == nil {
			t.Fatalf("%s must fail", label)
		}
	}
}

func TestSearchRefusesAnUnrequestedLocation(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchAssets] = SearchResult{Assets: []Asset{{
		ID: "A/1", MediaType: "image", Location: &Location{Latitude: 45.7, Longitude: 4.8},
	}}}
	_, err := newClient(helper).Search(context.Background(), SearchArgs{})
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

func TestSearchRefusesTooManyAssets(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchAssets] = SearchResult{Assets: []Asset{
		{ID: "A/1", MediaType: "image"}, {ID: "A/2", MediaType: "image"},
	}}
	if _, err := newClient(helper).Search(context.Background(), SearchArgs{Limit: 1}); err == nil {
		t.Fatal("a result above the limit must fail")
	}
}

func TestAssetChecksTheIdentifierAndTheLocation(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpGetAsset] = AssetResult{Asset: Asset{
		ID: "A/1", MediaType: "image", Location: &Location{Latitude: 45.7, Longitude: 4.8},
	}}
	client := newClient(helper)
	if _, err := client.Asset(context.Background(), "bad id", false); err == nil {
		t.Fatal("a bad identifier must fail")
	}
	if _, err := client.Asset(context.Background(), "A/1", false); err == nil {
		t.Fatal("an unrequested location must fail")
	}
	asset, err := client.Asset(context.Background(), "A/1", true)
	if err != nil {
		t.Fatalf("asset: %v", err)
	}
	if asset.Location == nil || asset.Location.Latitude != 45.7 {
		t.Fatalf("asset = %+v", asset)
	}
}

func TestExportDecodesTheImage(t *testing.T) {
	raw := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	helper := newFakeHelper()
	helper.replies[OpExportAsset] = Export{
		Asset:       Asset{ID: "A/1", MediaType: "image"},
		MIMEType:    "image/jpeg",
		Bytes:       len(raw),
		Width:       512,
		Height:      384,
		Downscaled:  true,
		ImageBase64: base64.StdEncoding.EncodeToString(raw),
	}
	export, err := newClient(helper).Export(context.Background(), "A/1", 0)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	decoded, err := export.JPEG()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(decoded) != len(raw) {
		t.Fatalf("image = %d bytes, want %d", len(decoded), len(raw))
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["max_pixels"] != float64(DefaultMaxPixels) {
		t.Fatalf("max_pixels = %v, want %d", args["max_pixels"], DefaultMaxPixels)
	}
}

func TestExportRefusesABadReply(t *testing.T) {
	raw := []byte{0xFF, 0xD8}
	cases := map[string]Export{
		"another asset": {Asset: Asset{ID: "A/2"}, MIMEType: "image/jpeg", Bytes: 2, Width: 1, Height: 1},
		"image type":    {Asset: Asset{ID: "A/1"}, MIMEType: "image/png", Bytes: 2, Width: 1, Height: 1},
		"size":          {Asset: Asset{ID: "A/1"}, MIMEType: "image/jpeg", Bytes: 2, Width: 0, Height: 1},
		"byte count": {
			Asset: Asset{ID: "A/1"}, MIMEType: "image/jpeg", Bytes: 3, Width: 1, Height: 1,
			ImageBase64: base64.StdEncoding.EncodeToString(raw),
		},
		"encoding": {
			Asset: Asset{ID: "A/1"}, MIMEType: "image/jpeg", Bytes: 2, Width: 1, Height: 1,
			ImageBase64: "!!",
		},
		"too large": {
			Asset: Asset{ID: "A/1"}, MIMEType: "image/jpeg", Bytes: MaxImageBytes + 1, Width: 1, Height: 1,
			ImageBase64: base64.StdEncoding.EncodeToString(raw),
		},
	}
	for label, reply := range cases {
		helper := newFakeHelper()
		helper.replies[OpExportAsset] = reply
		export, err := newClient(helper).Export(context.Background(), "A/1", 0)
		if err == nil {
			if _, decodeErr := export.JPEG(); decodeErr == nil {
				t.Fatalf("%s must fail", label)
			}
		}
	}
	for _, pixels := range []int{MinMaxPixels - 1, MaxMaxPixels + 1} {
		if _, err := newClient(newFakeHelper()).Export(context.Background(), "A/1", pixels); err == nil {
			t.Fatalf("max_pixels %d must fail", pixels)
		}
	}
}

func TestExportRefusesALocation(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpExportAsset] = Export{
		Asset:    Asset{ID: "A/1", Location: &Location{Latitude: 45.7, Longitude: 4.8}},
		MIMEType: "image/jpeg", Bytes: 2, Width: 1, Height: 1,
		ImageBase64: base64.StdEncoding.EncodeToString([]byte{0xFF, 0xD8}),
	}
	_, err := newClient(helper).Export(context.Background(), "A/1", 0)
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

// The change is already applied when the reply arrives, so an error would
// report a completed change as failed.
func TestUpdateFlagsDropsALocation(t *testing.T) {
	helper := newFakeHelper()
	favorite := true
	helper.replies[OpUpdateAsset] = AssetResult{Asset: Asset{
		ID: "A/1", Favorite: true, Location: &Location{Latitude: 45.7, Longitude: 4.8},
	}}
	asset, err := newClient(helper).UpdateFlags(context.Background(), UpdateArgs{ID: "A/1", Favorite: &favorite})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if asset.Location != nil || !asset.Favorite {
		t.Fatalf("asset = %+v, want the change without a location", asset)
	}
}

func TestExportBoundsTheEncodedImage(t *testing.T) {
	for _, extra := range []int{0, 1} {
		helper := newFakeHelper()
		helper.replies[OpExportAsset] = Export{
			Asset: Asset{ID: "A/1"}, MIMEType: "image/jpeg", Bytes: MaxImageBytes, Width: 1, Height: 1,
			ImageBase64: base64.StdEncoding.EncodeToString(make([]byte, MaxImageBytes+3*extra)),
		}
		_, err := newClient(helper).Export(context.Background(), "A/1", 0)
		if refused := err != nil; refused != (extra > 0) {
			t.Fatalf("%d groups above the bound: err = %v", extra, err)
		}
	}
}

func TestUpdateFlagsNeedsOneFlag(t *testing.T) {
	if _, err := newClient(newFakeHelper()).UpdateFlags(context.Background(), UpdateArgs{ID: "A/1"}); err == nil {
		t.Fatal("a update without a flag must fail")
	}
	helper := newFakeHelper()
	favorite := true
	helper.replies[OpUpdateAsset] = AssetResult{Asset: Asset{ID: "A/1", MediaType: "image", Favorite: true}}
	asset, err := newClient(helper).UpdateFlags(context.Background(), UpdateArgs{ID: "A/1", Favorite: &favorite})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !asset.Favorite {
		t.Fatalf("asset = %+v", asset)
	}
}

func TestAnUnconfirmedChangeIsOutcomeUnknown(t *testing.T) {
	failure := map[string]any{
		"code":    "timeout",
		"reason":  "change_unconfirmed",
		"message": "the Photos library did not confirm the change in time",
	}
	helper := newFakeHelper()
	for _, op := range []string{OpUpdateAsset, OpCreateAlbum, OpAddToAlbum} {
		helper.failures[op] = failure
	}
	client := newClient(helper)
	favorite := true
	calls := map[string]func() error{
		"update_asset": func() error {
			_, err := client.UpdateFlags(context.Background(), UpdateArgs{ID: "A/1", Favorite: &favorite})
			return err
		},
		"create_album": func() error {
			_, err := client.CreateAlbum(context.Background(), "Trips")
			return err
		},
		"add_to_album": func() error {
			_, err := client.AddToAlbum(context.Background(), "A/1", "B/1")
			return err
		},
	}
	for name, call := range calls {
		typed := AsError(call())
		if typed == nil || typed.Code != CodeOutcomeUnknown {
			t.Fatalf("%s: err = %v, want outcome_unknown", name, typed)
		}
		if typed.Retryable {
			t.Fatalf("%s: an unconfirmed change must not be retryable", name)
		}
	}
}

func TestATimedOutReadStaysATimeout(t *testing.T) {
	helper := newFakeHelper()
	helper.failures[OpExportAsset] = map[string]any{
		"code":    "timeout",
		"reason":  "work_timeout",
		"message": "the request took too long",
	}
	_, err := newClient(helper).Export(context.Background(), "A/1", 512)
	typed := AsError(err)
	if typed == nil || typed.Code != CodeTimeout {
		t.Fatalf("err = %v, want timeout", typed)
	}
	if !typed.Retryable {
		t.Fatal("a timed out read must stay retryable")
	}
}

func TestListAlbumsBoundsTheResult(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListAlbums] = AlbumsResult{Albums: []Album{
		{ID: "A/1", Title: "One"}, {ID: "A/2", Title: "Two"},
	}}
	if _, err := newClient(helper).ListAlbums(context.Background(), 1, ""); err == nil {
		t.Fatal("a result above the limit must fail")
	}
	if _, err := newClient(helper).ListAlbums(context.Background(), 0, ""); err != nil {
		t.Fatalf("an unlimited listing must pass: %v", err)
	}
}

func TestCreateAlbumChecksTheTitle(t *testing.T) {
	client := newClient(newFakeHelper())
	if _, err := client.CreateAlbum(context.Background(), ""); err == nil {
		t.Fatal("an empty title must fail")
	}
	if _, err := client.CreateAlbum(context.Background(), strings.Repeat("a", MaxTitleBytes+1)); err == nil {
		t.Fatal("a long title must fail")
	}
	helper := newFakeHelper()
	helper.replies[OpCreateAlbum] = AlbumResult{Album: Album{ID: "A/1", Title: "Trips", Kind: "album"}}
	album, err := newClient(helper).CreateAlbum(context.Background(), "Trips")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if album.ID != "A/1" {
		t.Fatalf("album = %+v", album)
	}
}

func TestAddToAlbumChecksBothIdentifiers(t *testing.T) {
	client := newClient(newFakeHelper())
	if _, err := client.AddToAlbum(context.Background(), "", "A/1"); err == nil {
		t.Fatal("an empty asset identifier must fail")
	}
	if _, err := client.AddToAlbum(context.Background(), "A/1", "bad album"); err == nil {
		t.Fatal("a bad album identifier must fail")
	}
	helper := newFakeHelper()
	helper.replies[OpAddToAlbum] = AlbumResult{Album: Album{ID: "A/2", Title: "Trips"}}
	if _, err := newClient(helper).AddToAlbum(context.Background(), "A/1", "A/2"); err != nil {
		t.Fatalf("add: %v", err)
	}
}

func TestStatusReportsTheAuthorization(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpStatus] = Status{HelperVersion: "1.9.0", MacOSVersion: "27.2.1", Authorization: AuthorizationLimited}
	status, err := newClient(helper).Status(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Authorization != "limited" {
		t.Fatalf("status = %+v", status)
	}
}

func TestMomentTextIsUTCWithMilliseconds(t *testing.T) {
	zone := time.FixedZone("CEST", 2*60*60)
	moment := time.Date(2026, 7, 1, 14, 0, 0, 0, zone)
	if got := momentText(moment); got != "2026-07-01T12:00:00.000Z" {
		t.Fatalf("momentText = %q", got)
	}
	if got := momentText(time.Time{}); got != "" {
		t.Fatalf("a zero moment must be absent, got %q", got)
	}
}

func TestListAlbumsSendsTheKindFilterOnlyWhenSet(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListAlbums] = AlbumsResult{Albums: []Album{
		{ID: "S/1", Title: "Family", Kind: KindSharedAlbum},
	}}
	client := newClient(helper)
	result, err := client.ListAlbums(context.Background(), 10, KindSharedAlbum)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Albums) != 1 || result.Albums[0].Kind != "shared_album" {
		t.Fatalf("albums = %+v", result.Albums)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["kind"] != "shared_album" || args["limit"] != float64(10) {
		t.Fatalf("args = %v", args)
	}
	if _, err := client.ListAlbums(context.Background(), 10, ""); err != nil {
		t.Fatalf("list without a filter: %v", err)
	}
	args, _ = helper.last()["args"].(map[string]any)
	if _, present := args["kind"]; present {
		t.Fatalf("an empty filter must not reach the helper: %v", args)
	}
}

func TestListAlbumsRefusesAnUnknownKindBeforeTheHelper(t *testing.T) {
	helper := newFakeHelper()
	for _, kind := range []string{"shared", "Shared_Album", "albums", " album"} {
		_, err := newClient(helper).ListAlbums(context.Background(), 10, kind)
		typed := AsError(err)
		if typed == nil || typed.Code != CodeValidation {
			t.Fatalf("kind %q: err = %v, want validation", kind, err)
		}
	}
	if helper.last() != nil {
		t.Fatal("a refused kind must not reach the helper")
	}
}

func TestListAlbumsKindFilterWithAnOlderHelper(t *testing.T) {
	// A helper before the filter rejects the field kind.
	helper := newFakeHelper()
	helper.failures[OpListAlbums] = map[string]any{
		"code": "validation", "reason": "unknown_field", "message": "unknown field: kind",
	}
	client := newClient(helper)
	_, err := client.ListAlbums(context.Background(), 10, KindSharedAlbum)
	typed := AsError(err)
	// The reason is its own: helper_version_mismatch stays the reason of a
	// protocol version problem with code protocol_error.
	if typed == nil || typed.Code != CodeUnavailable || typed.Reason != "helper_filter_unsupported" {
		t.Fatalf("err = %v, want unavailable/helper_filter_unsupported", err)
	}
	// A retry cannot clear it. helperclient.Unavailable sets Retryable, so
	// the client must clear it again.
	if typed.Retryable {
		t.Fatal("the older-helper refusal must not be retryable")
	}
	if strings.Contains(typed.Message, "unknown field") || !strings.Contains(typed.Message, "kind filter") {
		t.Fatalf("message = %q", typed.Message)
	}
	// The same refusal without a filter stays a plain helper error.
	_, err = client.ListAlbums(context.Background(), 10, "")
	typed = AsError(err)
	if typed == nil || typed.Code != CodeValidation || typed.Reason != "unknown_field" {
		t.Fatalf("err = %v, want validation/unknown_field", err)
	}
	// Another validation failure with a filter is not rewritten.
	helper.failures[OpListAlbums] = map[string]any{
		"code": "validation", "reason": "invalid_field", "message": "limit must be between 1 and 500",
	}
	_, err = client.ListAlbums(context.Background(), 10, KindAlbum)
	typed = AsError(err)
	if typed == nil || typed.Code != CodeValidation || typed.Reason != "invalid_field" {
		t.Fatalf("err = %v, want validation/invalid_field", err)
	}
}

// TestListAlbumsKindFilterRewriteNeedsAValidationCode keeps the older-helper
// rewrite to the one refusal that an older helper gives: code validation. The
// same reason under another code is a different failure and stays as it is.
func TestListAlbumsKindFilterRewriteNeedsAValidationCode(t *testing.T) {
	for _, code := range []string{"internal_error", "authorization", "not_found"} {
		helper := newFakeHelper()
		helper.failures[OpListAlbums] = map[string]any{
			"code": code, "reason": "unknown_field", "message": "unknown field: kind",
		}
		_, err := newClient(helper).ListAlbums(context.Background(), 10, KindSharedAlbum)
		typed := AsError(err)
		if typed == nil || string(typed.Code) != code || typed.Reason != "unknown_field" {
			t.Fatalf("code %s: err = %v, want the helper error unchanged", code, err)
		}
	}
}

func TestListAlbumsRefusesARowOfAnotherKind(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListAlbums] = AlbumsResult{Albums: []Album{
		{ID: "S/1", Kind: KindSharedAlbum}, {ID: "A/1", Kind: KindAlbum},
	}}
	_, err := newClient(helper).ListAlbums(context.Background(), 10, KindSharedAlbum)
	typed := AsError(err)
	if typed == nil || typed.Code != CodeProtocolError {
		t.Fatalf("err = %v, want protocol_error", err)
	}
}

// A newer helper can report a kind that this build does not know. Without a
// filter the row passes through. With a filter, a row of another kind stays a
// protocol error, the unknown kind included.
func TestListAlbumsPassesAnUnknownKindWithoutAFilter(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListAlbums] = AlbumsResult{Albums: []Album{
		{ID: "A/1", Kind: KindAlbum}, {ID: "X/1", Kind: "moment_album"},
	}}
	result, err := newClient(helper).ListAlbums(context.Background(), 10, "")
	if err != nil {
		t.Fatalf("err = %v, want the rows unchanged", err)
	}
	if len(result.Albums) != 2 || result.Albums[1].Kind != "moment_album" {
		t.Fatalf("albums = %+v", result.Albums)
	}
}

func TestListAlbumsRefusesAnUnknownKindUnderAFilter(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListAlbums] = AlbumsResult{Albums: []Album{{ID: "X/1", Kind: "moment_album"}}}
	_, err := newClient(helper).ListAlbums(context.Background(), 10, KindSharedAlbum)
	typed := AsError(err)
	if typed == nil || typed.Code != CodeProtocolError {
		t.Fatalf("err = %v, want protocol_error", err)
	}
}

func TestAddToASharedAlbumKeepsTheHelperRefusal(t *testing.T) {
	helper := newFakeHelper()
	helper.failures[OpAddToAlbum] = map[string]any{
		"code": "validation", "reason": ReasonSharedAlbumReadOnly,
		"message": "a shared album is read only",
	}
	_, err := newClient(helper).AddToAlbum(context.Background(), "A/1", "S/1")
	typed := AsError(err)
	if typed == nil || typed.Code != CodeValidation || typed.Reason != "shared_album_read_only" {
		t.Fatalf("err = %v, want validation/shared_album_read_only", err)
	}
	if typed.Retryable {
		t.Fatal("a shared album refusal cannot succeed on a retry")
	}
}
