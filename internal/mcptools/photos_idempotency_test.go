package mcptools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// idemPhotosFake is a PhotosService fake for the create_photo_album
// idempotency tests. CreateAlbum can block until the test releases it, so a
// test can hold the owner inside the change request while a second call runs.
type idemPhotosFake struct {
	PhotosService
	mu          sync.Mutex
	creates     int
	fail        error
	block       chan struct{}
	entered     chan struct{}
	enteredOnce sync.Once
}

func (f *idemPhotosFake) Status(context.Context) (photos.Status, error) {
	return photos.Status{}, nil
}

func (f *idemPhotosFake) ListAlbums(context.Context, int, string) (photos.AlbumsResult, error) {
	return photos.AlbumsResult{}, nil
}

func (f *idemPhotosFake) Search(context.Context, photos.SearchArgs) (photos.SearchResult, error) {
	return photos.SearchResult{}, nil
}

func (f *idemPhotosFake) Asset(context.Context, string, bool) (photos.Asset, error) {
	return photos.Asset{}, nil
}

func (f *idemPhotosFake) Export(context.Context, string, int) (photos.Export, error) {
	return photos.Export{}, nil
}

func (f *idemPhotosFake) UpdateFlags(context.Context, photos.UpdateArgs) (photos.Asset, error) {
	return photos.Asset{}, nil
}

func (f *idemPhotosFake) CreateAlbum(_ context.Context, title string) (photos.Album, error) {
	f.mu.Lock()
	f.creates++
	block := f.block
	entered := f.entered
	fail := f.fail
	f.mu.Unlock()
	if entered != nil {
		f.enteredOnce.Do(func() { close(entered) })
	}
	if block != nil {
		<-block
	}
	if fail != nil {
		return photos.Album{}, fail
	}
	return photos.Album{ID: "A/1", Title: title, Kind: "album"}, nil
}

func (f *idemPhotosFake) AddToAlbum(context.Context, string, string) (photos.Album, error) {
	return photos.Album{}, nil
}

func (f *idemPhotosFake) createCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates
}

func idemDeps(fake *idemPhotosFake, store *IdempotencyStore) Deps {
	return Deps{
		PhotosService: fake,
		Redactor:      security.NewRedactor("test-secret"),
		Idempotency:   store,
	}
}

func createAlbumRequest(title, key string) mcp.CallToolRequest {
	req := mcp.CallToolRequest{}
	req.Params.Name = "create_photo_album"
	args := map[string]any{"title": title}
	if key != "" {
		args["idempotency_key"] = key
	}
	req.Params.Arguments = args
	return req
}

func idemErrorPayload(t *testing.T, res *mcp.CallToolResult) toolErrorPayload {
	t.Helper()
	if res == nil || !res.IsError {
		t.Fatalf("result = %+v, want an error", res)
	}
	var payload toolErrorPayload
	if err := json.Unmarshal([]byte(resultText(t, res)), &payload); err != nil {
		t.Fatalf("decode error payload: %v", err)
	}
	return payload
}

// TestCreatePhotoAlbumConcurrentSameKeyCreatesOneAlbum proves the acceptance
// criterion of #437: two concurrent calls with the same key and parameters
// create at most one album, and both calls return the original outcome.
func TestCreatePhotoAlbumConcurrentSameKeyCreatesOneAlbum(t *testing.T) {
	fake := &idemPhotosFake{block: make(chan struct{}), entered: make(chan struct{})}
	store := newIdempotencyStore()
	handler := createPhotoAlbumHandler(idemDeps(fake, store))
	req := createAlbumRequest("Trips", "key-1")

	var running atomic.Int32
	results := make([]*mcp.CallToolResult, 2)
	var wg sync.WaitGroup
	call := func(i int) {
		defer wg.Done()
		running.Add(1)
		res, err := handler(context.Background(), req)
		if err != nil {
			t.Errorf("handler error: %v", err)
			return
		}
		results[i] = res
	}
	wg.Add(2)
	go call(0)
	// The owner holds the claim inside the change request.
	<-fake.entered
	go call(1)
	// Let the second handler run before the owner finishes, so the two calls
	// overlap on the same key.
	deadline := time.Now().Add(5 * time.Second)
	for running.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	close(fake.block)
	wg.Wait()

	if got := fake.createCount(); got != 1 {
		t.Fatalf("CreateAlbum calls = %d, want 1", got)
	}
	for i, res := range results {
		if res == nil || res.IsError {
			t.Fatalf("result %d = %+v, want success", i, res)
		}
	}
	first := resultText(t, results[0])
	if second := resultText(t, results[1]); first != second {
		t.Fatalf("replayed result differs: %q vs %q", first, second)
	}
	if !strings.Contains(first, `"A/1"`) {
		t.Fatalf("result = %s, want the created album identifier", first)
	}
}

// TestCreatePhotoAlbumSameKeyDifferentTitleIsRefused proves that a reused key
// with other parameters is refused before any change request, and that the
// same key with the same parameters replays the original outcome.
func TestCreatePhotoAlbumSameKeyDifferentTitleIsRefused(t *testing.T) {
	fake := &idemPhotosFake{}
	store := newIdempotencyStore()
	handler := createPhotoAlbumHandler(idemDeps(fake, store))

	first, err := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
	if err != nil || first == nil || first.IsError {
		t.Fatalf("first call = %+v, err = %v", first, err)
	}
	if fake.createCount() != 1 {
		t.Fatalf("CreateAlbum calls = %d, want 1", fake.createCount())
	}

	refused, err := handler(context.Background(), createAlbumRequest("Other", "key-1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if payload := idemErrorPayload(t, refused); payload.Code != "conflict" {
		t.Fatalf("payload = %+v, want code conflict", payload)
	}
	if fake.createCount() != 1 {
		t.Fatal("a refused key reuse reached the helper")
	}

	replayed, err := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
	if err != nil || replayed == nil || replayed.IsError {
		t.Fatalf("replay = %+v, err = %v", replayed, err)
	}
	if resultText(t, replayed) != resultText(t, first) {
		t.Fatalf("replay differs: %q vs %q", resultText(t, replayed), resultText(t, first))
	}
	if fake.createCount() != 1 {
		t.Fatal("a same-key replay reached the helper")
	}
}

// TestCreatePhotoAlbumPendingKeyWithDifferentTitleConflicts proves that the
// parameter conflict is refused while the owner of the key is still inside
// the change request, not only after it completes.
func TestCreatePhotoAlbumPendingKeyWithDifferentTitleConflicts(t *testing.T) {
	fake := &idemPhotosFake{block: make(chan struct{}), entered: make(chan struct{})}
	store := newIdempotencyStore()
	handler := createPhotoAlbumHandler(idemDeps(fake, store))

	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, _ := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
		done <- res
	}()
	<-fake.entered

	refused, err := handler(context.Background(), createAlbumRequest("Other", "key-1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if payload := idemErrorPayload(t, refused); payload.Code != "conflict" {
		t.Fatalf("payload = %+v, want code conflict", payload)
	}
	if fake.createCount() != 1 {
		t.Fatal("a refused key reuse reached the helper while the owner was pending")
	}

	close(fake.block)
	if res := <-done; res == nil || res.IsError {
		t.Fatalf("owner result = %+v, want success", res)
	}
	if fake.createCount() != 1 {
		t.Fatalf("CreateAlbum calls = %d, want 1", fake.createCount())
	}
}

// TestCreatePhotoAlbumUncertainOutcomeNeverReplaysAsSuccess proves that a lost
// or uncertain reply returns outcome_unknown, stays distinguishable from a
// confirmed success for its 24 hour bound, and never replays as a success.
// The fake fails the way the helper client classifies an unconfirmed
// mutation exchange: code outcome_unknown with reason unconfirmed.
func TestCreatePhotoAlbumUncertainOutcomeNeverReplaysAsSuccess(t *testing.T) {
	fake := &idemPhotosFake{fail: &photos.Error{
		Code: photos.CodeOutcomeUnknown, Reason: "unconfirmed",
		Message: "the library did not confirm the change in time",
	}}
	store := newIdempotencyStore()
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return base }
	handler := createPhotoAlbumHandler(idemDeps(fake, store))

	first, err := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	payload := idemErrorPayload(t, first)
	if payload.Code != "outcome_unknown" {
		t.Fatalf("payload = %+v, want code outcome_unknown", payload)
	}
	if payload.Reconciliation == "" {
		t.Fatal("an uncertain outcome must tell the caller to read the resource again")
	}
	if fake.createCount() != 1 {
		t.Fatalf("CreateAlbum calls = %d, want 1", fake.createCount())
	}

	// A retry with the same key returns the retained uncertain outcome.
	second, err := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if payload := idemErrorPayload(t, second); payload.Code != "outcome_unknown" {
		t.Fatalf("replay payload = %+v, want code outcome_unknown", payload)
	}
	if fake.createCount() != 1 {
		t.Fatal("a same-key retry of an uncertain outcome reached the helper")
	}

	// The uncertain outcome outlives the 15 minute bound of a known outcome.
	store.now = func() time.Time { return base.Add(16 * time.Minute) }
	third, err := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if payload := idemErrorPayload(t, third); payload.Code != "outcome_unknown" {
		t.Fatalf("16 minute replay = %+v, want code outcome_unknown", payload)
	}
	if fake.createCount() != 1 {
		t.Fatal("a retained uncertain outcome was released before its 24 hour bound")
	}

	// After the 24 hour bound the entry expires and the key can start a new
	// write, as the documented restart and expiry limit states.
	store.now = func() time.Time { return base.Add(25 * time.Hour) }
	fourth, err := handler(context.Background(), createAlbumRequest("Trips", "key-1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if payload := idemErrorPayload(t, fourth); payload.Code != "outcome_unknown" {
		t.Fatalf("post-expiry payload = %+v, want code outcome_unknown", payload)
	}
	if fake.createCount() != 2 {
		t.Fatalf("CreateAlbum calls = %d, want 2 after the entry expired", fake.createCount())
	}
}

// TestCreatePhotoAlbumWithoutAKeyCreatesEachTime pins that the key is
// optional: without it, a repeat still creates a second album, so the
// deduplication comes from the guard and not from the title.
func TestCreatePhotoAlbumWithoutAKeyCreatesEachTime(t *testing.T) {
	fake := &idemPhotosFake{}
	store := newIdempotencyStore()
	handler := createPhotoAlbumHandler(idemDeps(fake, store))
	for i := 0; i < 2; i++ {
		res, err := handler(context.Background(), createAlbumRequest("Trips", ""))
		if err != nil || res == nil || res.IsError {
			t.Fatalf("call %d = %+v, err = %v", i, res, err)
		}
	}
	if fake.createCount() != 2 {
		t.Fatalf("CreateAlbum calls = %d, want 2 without a key", fake.createCount())
	}
}

// TestCreatePhotoAlbumSchemaListsTheIdempotencyKey pins the tool schema and
// description of #437: the key is an optional string bounded like
// every other keyed tool, and the description names the replay and conflict rules.
func TestCreatePhotoAlbumSchemaListsTheIdempotencyKey(t *testing.T) {
	tool := newCreatePhotoAlbumTool()
	if !strings.Contains(tool.Description, "idempotency_key") {
		t.Fatalf("description omits idempotency_key: %q", tool.Description)
	}
	wire := contractWireTool(t, tool)
	root, _ := wire["inputSchema"].(map[string]any)
	properties, _ := root["properties"].(map[string]any)
	key, ok := properties["idempotency_key"].(map[string]any)
	if !ok {
		t.Fatal("inputSchema has no idempotency_key property")
	}
	if key["type"] != "string" {
		t.Fatalf("idempotency_key type = %v, want string", key["type"])
	}
	maxLength, ok := key["maxLength"].(json.Number)
	if !ok || maxLength.String() != "255" {
		t.Fatalf("idempotency_key maxLength = %v, want 255", key["maxLength"])
	}
	required, _ := root["required"].([]any)
	for _, name := range required {
		if name == "idempotency_key" {
			t.Fatal("idempotency_key must stay optional")
		}
	}
	description, _ := key["description"].(string)
	for _, want := range []string{"same key", "different title", "restart"} {
		if !strings.Contains(description, want) {
			t.Fatalf("idempotency_key description %q does not name %q", description, want)
		}
	}
}

// TestCreatePhotoAlbumKeyBound proves that every key the schema accepts can
// be claimed, and that a longer key is refused before any change request. The
// store counts the tool name in its own bound, so a caller bound equal to the
// store bound would leave a range of keys that no retry can ever claim.
func TestCreatePhotoAlbumKeyBound(t *testing.T) {
	fake := &idemPhotosFake{}
	handler := createPhotoAlbumHandler(idemDeps(fake, newIdempotencyStore()))
	longest := strings.Repeat("k", icloud.MaxUIDLen)
	for range 2 {
		res, err := handler(context.Background(), createAlbumRequest("Trips", longest))
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError {
			t.Fatalf("the longest key is refused: %s", resultText(t, res))
		}
	}
	if got := fake.createCount(); got != 1 {
		t.Fatalf("CreateAlbum calls = %d, want 1", got)
	}
	res, err := handler(context.Background(), createAlbumRequest("Trips", longest+"k"))
	if err != nil {
		t.Fatal(err)
	}
	payload := idemErrorPayload(t, res)
	if payload.Code != "validation" || !strings.Contains(payload.Message, "at most 255 bytes") {
		t.Fatalf("payload = %+v, want a validation error that names the bound", payload)
	}
	if got := fake.createCount(); got != 1 {
		t.Fatalf("CreateAlbum calls after the refusal = %d, want 1", got)
	}
}
