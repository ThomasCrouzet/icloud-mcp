package photos

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

func stageFile(t *testing.T, client *Client, contentType string, data []byte) StageResult {
	t.Helper()
	result, err := client.Stage(context.Background(), StageArgs{
		Filename: "icloud-mcp-test.jpg", ContentType: contentType, Data: base64.StdEncoding.EncodeToString(data),
	})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	return result
}

func wantCode(t *testing.T, label string, err error, code Code) {
	t.Helper()
	if typed := AsError(err); typed == nil || typed.Code != code {
		t.Fatalf("%s: err = %v, want %s", label, err, code)
	}
}

func importedReply(mediaType string, album *Album) ImportResult {
	return ImportResult{Asset: Asset{ID: "NEW/1", MediaType: mediaType, Width: 4, Height: 3}, Album: album}
}

func TestImportSendsTheStagedChunksAsOneFile(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpImportAsset] = importedReply("image", &Album{ID: "ALBUM/1", Kind: KindAlbum})
	client := newClient(helper)
	first := stageFile(t, client, "image/jpeg", []byte("abc"))
	second, err := client.Stage(context.Background(), StageArgs{Handle: first.Handle, Data: base64.StdEncoding.EncodeToString([]byte("defg"))})
	if err != nil {
		t.Fatalf("second chunk: %v", err)
	}
	// echo -n abcdefg | sha256sum
	if second.Size != 7 || second.SHA256 != "7d1a54127b222502f5b79b5fb0803061152a44f92b37e23c6527baf665d4da9a" {
		t.Fatalf("staged = %+v", second)
	}
	if helper.last() != nil {
		t.Fatal("staging reached the helper")
	}
	result, err := client.Import(context.Background(), ImportArgs{Handle: first.Handle, AlbumID: "ALBUM/1"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if result.Asset.ID != "NEW/1" || result.Album == nil || result.Album.ID != "ALBUM/1" {
		t.Fatalf("result = %+v", result)
	}
	args, _ := helper.last()["args"].(map[string]any)
	want := map[string]any{
		"data": base64.StdEncoding.EncodeToString([]byte("abcdefg")), "filename": "icloud-mcp-test.jpg",
		"content_type": "image/jpeg", "album_id": "ALBUM/1",
	}
	if len(args) != len(want) {
		t.Fatalf("args = %v", args)
	}
	for key, value := range want {
		if args[key] != value {
			t.Fatalf("args[%s] = %v, want %v", key, args[key], value)
		}
	}
}

// A file that can have landed is released, so no repeat imports it again. A
// refused file stays staged, so the caller can correct the album and repeat.
func TestImportReleasesTheFileOnlyWhenItCanHaveLanded(t *testing.T) {
	cases := []struct {
		name     string
		failure  map[string]any
		code     Code
		released bool
	}{
		{"success", nil, "", true},
		{"unconfirmed", map[string]any{"code": "timeout", "reason": "change_unconfirmed"}, CodeOutcomeUnknown, true},
		{"library failure", map[string]any{"code": "internal", "reason": ReasonPhotoKitError}, CodeInternal, true},
		{"damaged", map[string]any{"code": "validation", "reason": ReasonInvalidMedia}, CodeValidation, false},
		{"shared album", map[string]any{"code": "validation", "reason": ReasonSharedAlbumReadOnly}, CodeValidation, false},
		{"album gone", map[string]any{"code": "not_found", "reason": ReasonAlbumMissing}, CodeNotFound, false},
		{"older helper", map[string]any{"code": "validation", "reason": "unknown_op"}, CodeValidation, false},
		{"busy", map[string]any{"code": "unavailable", "reason": "busy"}, CodeUnavailable, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			helper := newFakeHelper()
			helper.replies[OpImportAsset] = importedReply("image", nil)
			if tc.failure != nil {
				helper.failures[OpImportAsset] = tc.failure
			}
			client := newClient(helper)
			handle := stageFile(t, client, "image/png", []byte("abc")).Handle
			_, err := client.Import(context.Background(), ImportArgs{Handle: handle})
			if tc.failure == nil && err != nil {
				t.Fatalf("import: %v", err)
			}
			if tc.failure != nil {
				wantCode(t, "import", err, tc.code)
			}
			delete(helper.failures, OpImportAsset)
			_, err = client.Import(context.Background(), ImportArgs{Handle: handle})
			if tc.released {
				wantCode(t, "repeat", err, CodeNotFound)
				if AsError(err).Reason != ReasonStagedFileMissing {
					t.Fatalf("reason = %q", AsError(err).Reason)
				}
			} else if err != nil {
				t.Fatalf("repeat after a refusal: %v", err)
			}
			wantCalls := 2
			if tc.released {
				wantCalls = 1
			}
			if len(helper.requests) != wantCalls {
				t.Fatalf("helper calls = %d, want %d", len(helper.requests), wantCalls)
			}
		})
	}
}

// A reply that does not match the request proves no success.
func TestImportAndRemovalNeedAMatchingConfirmation(t *testing.T) {
	album := &Album{ID: "ALBUM/1", Kind: KindAlbum}
	cases := map[string]struct {
		albumID string
		reply   any
	}{
		"no asset":      {"", ImportResult{}},
		"media type":    {"", importedReply("video", nil)},
		"no album":      {"ALBUM/1", importedReply("image", nil)},
		"other album":   {"ALBUM/2", importedReply("image", album)},
		"extra album":   {"", importedReply("image", album)},
		"unknown field": {"", map[string]any{"asset": map[string]any{}, "extra": 1}},
	}
	for label, tc := range cases {
		helper := newFakeHelper()
		helper.replies[OpImportAsset] = tc.reply
		client := newClient(helper)
		handle := stageFile(t, client, "image/jpeg", []byte("abc")).Handle
		_, err := client.Import(context.Background(), ImportArgs{Handle: handle, AlbumID: tc.albumID})
		wantCode(t, label, err, CodeOutcomeUnknown)
	}
	helper := newFakeHelper()
	helper.replies[OpRemoveFromAlbum] = AlbumResult{Album: *album}
	_, err := newClient(helper).RemoveFromAlbum(context.Background(), "ASSET/1", "ALBUM/2")
	wantCode(t, "removal", err, CodeOutcomeUnknown)
}

func TestRemoveFromAlbumSendsBothIdentifiers(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpRemoveFromAlbum] = AlbumResult{Album: Album{ID: "ALBUM/1", Kind: KindAlbum}}
	client := newClient(helper)
	album, err := client.RemoveFromAlbum(context.Background(), "ASSET/1", "ALBUM/1")
	if err != nil || album.ID != "ALBUM/1" {
		t.Fatalf("album = %+v, err = %v", album, err)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if helper.last()["op"] != "remove_from_album" || args["id"] != "ASSET/1" || args["album_id"] != "ALBUM/1" {
		t.Fatalf("request = %v", helper.last())
	}
	for _, pair := range [][2]string{{"", "ALBUM/1"}, {"ASSET/1", ""}, {"bad id", "ALBUM/1"}, {"ASSET/1", "bad id"}} {
		_, err := client.RemoveFromAlbum(context.Background(), pair[0], pair[1])
		wantCode(t, strings.Join(pair[:], "|"), err, CodeValidation)
	}
	if len(helper.requests) != 1 {
		t.Fatalf("helper calls = %d, want 1", len(helper.requests))
	}
}

func TestImportDropsAnUnrequestedLocation(t *testing.T) {
	helper := newFakeHelper()
	reply := importedReply("image", nil)
	reply.Asset.Location = &Location{Latitude: 1, Longitude: 2}
	helper.replies[OpImportAsset] = reply
	client := newClient(helper)
	result, err := client.Import(context.Background(), ImportArgs{Handle: stageFile(t, client, "image/heic", []byte("abc")).Handle})
	if err != nil || result.Asset.Location != nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

type fileNameEntry struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// fileNameTable reads the file names that the Swift tests of the helper read
// too, so the two checks cannot drift apart.
func fileNameTable(t *testing.T) (table struct{ Refused, Accepted []fileNameEntry }) {
	t.Helper()
	raw, err := os.ReadFile("../../helper/macos/Tests/Fixtures/photo_filenames.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &table); err != nil || len(table.Refused) == 0 || len(table.Accepted) == 0 {
		t.Fatalf("table = %+v, err = %v", table, err)
	}
	return table
}

func TestStageAcceptsAPlainFileName(t *testing.T) {
	for _, entry := range fileNameTable(t).Accepted {
		result, err := newClient(newFakeHelper()).Stage(context.Background(), StageArgs{
			Filename: entry.Name, ContentType: "image/jpeg", Data: "AAAA",
		})
		if err != nil || result.Filename != entry.Name {
			t.Errorf("%s: %+q = %+q, err = %v", entry.Why, entry.Name, result.Filename, err)
		}
	}
}

func TestStageRefusesABadFile(t *testing.T) {
	good := StageArgs{Filename: "a.jpg", ContentType: "image/jpeg", Data: "AAAA"}
	client := newClient(newFakeHelper())
	// JSON cannot hold the first name, and the limit is a byte count.
	names := []string{"a\xff.jpg", strings.Repeat("a", MaxFilenameBytes+1)}
	for _, entry := range fileNameTable(t).Refused {
		names = append(names, entry.Name)
	}
	for _, name := range names {
		args := good
		args.Filename = name
		_, err := client.Stage(context.Background(), args)
		wantCode(t, fmt.Sprintf("%+q", name), err, CodeValidation)
		if len(name) > 2 && strings.Contains(err.Error(), name) {
			t.Fatalf("the refusal repeats the name: %v", err)
		}
	}
	for _, contentType := range []string{"", "image/gif", "IMAGE/JPEG", "video/mpeg", "image/jpeg; a=b"} {
		args := good
		args.ContentType = contentType
		_, err := client.Stage(context.Background(), args)
		wantCode(t, contentType, err, CodeValidation)
	}
	for _, data := range []string{"", "AAA", "A A=", "AAB=", "\n\n\n\n", strings.Repeat("A", MaxStageChunkBase64+4)} {
		args := good
		args.Data = data
		_, err := client.Stage(context.Background(), args)
		wantCode(t, "data", err, CodeValidation)
	}
	if len(client.staging.files) != 0 {
		t.Fatalf("a refused file is staged: %d", len(client.staging.files))
	}
}

func TestStageBoundsTheFileSize(t *testing.T) {
	client := newClient(newFakeHelper())
	const chunk = MaxStageChunkBase64 / 4 * 3
	first := stageFile(t, client, "video/mp4", make([]byte, chunk))
	add := func(size int) (StageResult, error) {
		return client.Stage(context.Background(), StageArgs{Handle: first.Handle, Data: base64.StdEncoding.EncodeToString(make([]byte, size))})
	}
	if _, err := add(chunk); err != nil {
		t.Fatalf("second chunk: %v", err)
	}
	_, err := add(1<<20 - 2*chunk + 1)
	wantCode(t, "one byte above", err, CodePayloadTooLarge)
	full, err := add(1<<20 - 2*chunk)
	if err != nil || full.Size != 1<<20 {
		t.Fatalf("size = %d, err = %v, want exactly 1 MiB", full.Size, err)
	}
}

// The largest file, the longest name, and the longest album identifier still
// make one request line that the helper accepts.
func TestTheLargestImportFitsInTheHelperRequest(t *testing.T) {
	line, err := json.Marshal(importArgs{
		Data:     base64.StdEncoding.EncodeToString(make([]byte, MaxImportBytes)),
		Filename: strings.Repeat(`"`, MaxFilenameBytes), ContentType: "video/quicktime",
		AlbumID: strings.Repeat("a", MaxIdentifierBytes),
	})
	if err != nil {
		t.Fatal(err)
	}
	if envelope := 1 << 10; len(line)+envelope > helperclient.MaxRequestBytes {
		t.Fatalf("request = %d bytes, above %d", len(line), helperclient.MaxRequestBytes)
	}
}

func TestStageBoundsTheFileCountAndExpires(t *testing.T) {
	var store stagingStore
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	args := StageArgs{Filename: "a.jpg", ContentType: "image/jpeg", Data: "AAAA"}
	var first StageResult
	for i := range MaxStagedFiles {
		result, err := store.add(args, now)
		if err != nil {
			t.Fatalf("file %d: %v", i, err)
		}
		if i == 0 {
			first = result
		}
	}
	_, err := store.add(args, now)
	wantCode(t, "fifth file", err, CodeRateLimited)
	// A later chunk restarts the life of its file.
	later := now.Add(StagedFileTTL - time.Second)
	if _, err := store.add(StageArgs{Handle: first.Handle, Data: "AAAA"}, later); err != nil {
		t.Fatalf("later chunk: %v", err)
	}
	if _, err := store.add(args, now.Add(StagedFileTTL)); err != nil {
		t.Fatalf("after the expiry: %v", err)
	}
	if len(store.files) != 2 {
		t.Fatalf("files = %d, want the extended and the new one", len(store.files))
	}
	_, err = store.reserve(first.Handle, later.Add(StagedFileTTL))
	wantCode(t, "expired", err, CodeNotFound)
}

// A reserved file takes no chunk and no second import, and it does not expire.
func TestAReservedFileBelongsToOneImport(t *testing.T) {
	var store stagingStore
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	staged, err := store.add(StageArgs{Filename: "a.jpg", ContentType: "image/jpeg", Data: "AAAA"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.reserve(staged.Handle, now); err != nil {
		t.Fatal(err)
	}
	after := now.Add(2 * StagedFileTTL)
	_, err = store.reserve(staged.Handle, after)
	wantCode(t, "second import", err, CodeConflict)
	_, err = store.add(StageArgs{Handle: staged.Handle, Data: "AAAA"}, after)
	wantCode(t, "chunk", err, CodeConflict)
	store.finish(staged.Handle, false)
	if _, err := store.reserve(staged.Handle, now); err != nil {
		t.Fatalf("after a refusal: %v", err)
	}
}

func TestALaterChunkKeepsTheNameAndTheType(t *testing.T) {
	client := newClient(newFakeHelper())
	handle := stageFile(t, client, "image/jpeg", []byte("abc")).Handle
	for _, args := range []StageArgs{
		{Handle: handle, Data: "AAAA", Filename: "other.jpg"},
		{Handle: handle, Data: "AAAA", ContentType: "image/png"},
	} {
		_, err := client.Stage(context.Background(), args)
		wantCode(t, "changed", err, CodeValidation)
	}
	_, err := client.Stage(context.Background(), StageArgs{Handle: "stg_" + strings.Repeat("0", 32), Data: "AAAA"})
	wantCode(t, "unknown handle", err, CodeNotFound)
}
