package drive

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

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

func (f *fakeHelper) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

type fakeLauncher struct{ launches int }

func (l *fakeLauncher) Launch(_ context.Context, _ helperclient.LaunchOptions) (helperclient.Endpoint, error) {
	l.launches++
	return helperclient.Endpoint{Socket: "/tmp/fake.sock", Token: strings.Repeat("cd", 32)}, nil
}

func newClient(helper *fakeHelper) *Client {
	return NewClient(helperclient.Options{
		Launcher:  &fakeLauncher{},
		Connector: helper,
	})
}

func TestCanonicalPath(t *testing.T) {
	cases := map[string]string{
		"":                    "/",
		"/":                   "/",
		"///":                 "/",
		"a":                   "/a",
		"/a/b":                "/a/b",
		"a//b/":               "/a/b",
		"/Reports/q3.txt":     "/Reports/q3.txt",
		"cafe\u0301.txt":      "/caf\u00e9.txt",
		"/a/b/c/d/e/f/g/h/i/": "/a/b/c/d/e/f/g/h/i",
	}
	for input, want := range cases {
		got, err := CanonicalPath(input)
		if err != nil {
			t.Fatalf("CanonicalPath(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("CanonicalPath(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCanonicalPathRefuses(t *testing.T) {
	cases := map[string]string{
		"..":                     "dot",
		"../etc/passwd":          "dot",
		"/a/../b":                "dot",
		"./a":                    "dot",
		"a\x00b":                 "control",
		"a\nb":                   "control",
		"a\tb":                   "control",
		strings.Repeat("a", 256): "component",
		strings.Repeat("/a", 80): "components",
		strings.Repeat("/"+strings.Repeat("a", 100), 11): "bytes",
	}
	for input, label := range cases {
		if _, err := CanonicalPath(input); err == nil {
			t.Fatalf("%s: CanonicalPath(%q) must fail", label, input)
		} else if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
			t.Fatalf("%s: error = %v, want validation", label, err)
		}
	}
	if _, err := CanonicalPath("/" + strings.Repeat(strings.Repeat("a", 250)+"/", 4)); err != nil {
		t.Fatalf("a path at the byte bound must pass: %v", err)
	}
}

func TestListItemsSendsTheCanonicalPath(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListItems] = ListResult{
		Path:  "/Reports",
		Items: []Item{{Path: "/Reports/q3.txt", Name: "q3.txt", Kind: "file", DownloadState: "current"}},
	}
	result, err := newClient(helper).ListItems(context.Background(), ListArgs{Path: "Reports/", Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].Name != "q3.txt" {
		t.Fatalf("items = %+v", result.Items)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["path"] != "/Reports" {
		t.Fatalf("path = %v, want /Reports", args["path"])
	}
	if args["limit"] != float64(10) {
		t.Fatalf("limit = %v, want 10", args["limit"])
	}
}

func TestListItemsDefaultsTheLimit(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListItems] = ListResult{Path: "/"}
	if _, err := newClient(helper).ListItems(context.Background(), ListArgs{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["limit"] != float64(DefaultListLimit) {
		t.Fatalf("limit = %v, want %d", args["limit"], DefaultListLimit)
	}
}

func TestListItemsRefusesAnItemOutsideTheFolder(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListItems] = ListResult{
		Path:  "/Reports",
		Items: []Item{{Path: "/Elsewhere/x.txt", Name: "x.txt", Kind: "file"}},
	}
	_, err := newClient(helper).ListItems(context.Background(), ListArgs{Path: "/Reports"})
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

func TestListItemsRefusesTooManyRows(t *testing.T) {
	helper := newFakeHelper()
	items := make([]Item, 3)
	for index := range items {
		items[index] = Item{Path: "/f", Kind: "file"}
	}
	helper.replies[OpListItems] = ListResult{Path: "/", Items: items}
	if _, err := newClient(helper).ListItems(context.Background(), ListArgs{Limit: 2}); err == nil {
		t.Fatal("a result above the limit must fail")
	}
}

func TestListItemsLimitBounds(t *testing.T) {
	for _, limit := range []int{-1, MaxListLimit + 1} {
		if _, err := newClient(newFakeHelper()).ListItems(context.Background(), ListArgs{Limit: limit}); err == nil {
			t.Fatalf("limit %d must fail", limit)
		}
	}
}

func TestGetRefusesAnotherItem(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpGet] = ItemResult{Item: Item{Path: "/other.txt", Kind: "file"}}
	_, err := newClient(helper).Get(context.Background(), "/note.txt")
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

func TestReadFileChecksTheByteCount(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpReadFile] = FileText{Path: "/note.txt", Content: "hello", Bytes: 9, DownloadState: "current"}
	_, err := newClient(helper).ReadFile(context.Background(), "/note.txt", 16)
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

func TestReadFileBounds(t *testing.T) {
	for _, limit := range []int{-1, MaxReadBytes + 1} {
		if _, err := newClient(newFakeHelper()).ReadFile(context.Background(), "/note.txt", limit); err == nil {
			t.Fatalf("max_bytes %d must fail", limit)
		}
	}
}

func TestReadFileMapsAnUnavailableFile(t *testing.T) {
	helper := newFakeHelper()
	helper.failures[OpReadFile] = map[string]any{"code": "unavailable", "reason": "not_downloaded", "message": "in iCloud"}
	_, err := newClient(helper).ReadFile(context.Background(), "/note.txt", 0)
	typed := helperclient.AsError(err)
	if typed == nil || typed.Reason != "not_downloaded" {
		t.Fatalf("error = %v, want not_downloaded", err)
	}
}

func TestWriteFileRefusesTheRootAndBadTokens(t *testing.T) {
	client := newClient(newFakeHelper())
	if _, err := client.WriteFile(context.Background(), WriteArgs{Path: "/", Content: "x"}); err == nil {
		t.Fatal("the root must be refused")
	}
	if _, err := client.WriteFile(context.Background(), WriteArgs{Path: "/a.txt", Content: "x", IfModified: "yesterday"}); err == nil {
		t.Fatal("a bad if_modified must be refused")
	}
	if _, err := client.WriteFile(context.Background(), WriteArgs{Path: "/a.txt", Content: strings.Repeat("x", MaxWriteBytes+1)}); err == nil {
		t.Fatal("content above the bound must be refused")
	}
}

func TestWriteFileIsASingleRequest(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpWriteFile] = ItemResult{Item: Item{Path: "/a.txt", Kind: "file", DownloadState: "current"}}
	item, err := newClient(helper).WriteFile(context.Background(), WriteArgs{
		Path: "/a.txt", Content: "hello", IfModified: "2026-12-05T20:54:06.389Z",
	})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if item.Path != "/a.txt" {
		t.Fatalf("item = %+v", item)
	}
	if helper.count() != 1 {
		t.Fatalf("requests = %d, want 1", helper.count())
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["if_modified"] != "2026-12-05T20:54:06.389Z" {
		t.Fatalf("if_modified = %v", args["if_modified"])
	}
}

func TestWriteFileAcceptsBothModifiedForms(t *testing.T) {
	for _, token := range []string{"2026-12-05T20:54:06.389100400Z", "2026-12-05T20:54:06.389Z"} {
		helper := newFakeHelper()
		helper.replies[OpWriteFile] = ItemResult{Item: Item{Path: "/a.txt", Kind: "file", DownloadState: "current"}}
		if _, err := newClient(helper).WriteFile(context.Background(), WriteArgs{
			Path: "/a.txt", Content: "hello", IfModified: token,
		}); err != nil {
			t.Fatalf("write with %q: %v", token, err)
		}
		args, _ := helper.last()["args"].(map[string]any)
		if args["if_modified"] != token {
			t.Fatalf("if_modified = %v, want %q", args["if_modified"], token)
		}
	}
}

func TestMoveRefusesTheSamePathAndTheRoot(t *testing.T) {
	client := newClient(newFakeHelper())
	if _, err := client.Move(context.Background(), MoveArgs{From: "/a", To: "/a"}); err == nil {
		t.Fatal("the same path must be refused")
	}
	if _, err := client.Move(context.Background(), MoveArgs{From: "/a", To: "/"}); err == nil {
		t.Fatal("the root must be refused")
	}
}

func TestDeleteNeedsTheExactName(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	if _, err := client.Delete(context.Background(), DeleteArgs{Path: "/Reports/q3.txt", ConfirmName: "q3"}); err == nil {
		t.Fatal("a different name must be refused")
	}
	if helper.count() != 0 {
		t.Fatal("no request may reach the helper")
	}
	helper.replies[OpDelete] = DeleteResult{Deleted: true, Path: "/Reports/q3.txt"}
	result, err := client.Delete(context.Background(), DeleteArgs{Path: "/Reports/q3.txt", ConfirmName: "q3.txt"})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !result.Deleted {
		t.Fatalf("result = %+v", result)
	}
}

func TestDeleteSendsTheRecursiveFlag(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpDelete] = DeleteResult{Deleted: true, Path: "/Reports"}
	client := newClient(helper)
	if _, err := client.Delete(context.Background(), DeleteArgs{Path: "/Reports", ConfirmName: "Reports"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if recursive, _ := args["recursive"].(bool); recursive {
		t.Fatalf("a plain delete sent recursive: %v", args)
	}
	if _, err := client.Delete(context.Background(), DeleteArgs{Path: "/Reports", ConfirmName: "Reports", Recursive: true}); err != nil {
		t.Fatalf("recursive delete: %v", err)
	}
	args, _ = helper.last()["args"].(map[string]any)
	if recursive, _ := args["recursive"].(bool); !recursive {
		t.Fatalf("a recursive delete did not send the flag: %v", args)
	}
}

func TestDownloadAndEvictAreOneRequestEach(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpDownloadItem] = ItemResult{Item: Item{Path: "/a.txt", Kind: "file", DownloadState: "downloading"}}
	helper.replies[OpEvictItem] = ItemResult{Item: Item{Path: "/a.txt", Kind: "file", DownloadState: "not_downloaded"}}
	client := newClient(helper)
	if _, err := client.Download(context.Background(), "/a.txt"); err != nil {
		t.Fatalf("download: %v", err)
	}
	if _, err := client.Evict(context.Background(), "/a.txt"); err != nil {
		t.Fatalf("evict: %v", err)
	}
	if helper.count() != 2 {
		t.Fatalf("requests = %d, want 2", helper.count())
	}
}

func TestStatusNeverNeedsTheGrant(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpStatus] = Status{HelperVersion: "1.9.0", MacOSVersion: "27.2.1", Authorization: "full_access"}
	status, err := newClient(helper).Status(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Authorization != "full_access" {
		t.Fatalf("status = %+v", status)
	}
}

func TestValidKindAndState(t *testing.T) {
	for _, kind := range []string{"file", "folder", "symlink", "other"} {
		if !ValidKind(kind) {
			t.Fatalf("%q must be valid", kind)
		}
	}
	if ValidKind("socket") {
		t.Fatal("socket must be refused")
	}
	for _, state := range []string{"current", "downloaded", "not_downloaded", "downloading", "not_ubiquitous"} {
		if !ValidDownloadState(state) {
			t.Fatalf("%q must be valid", state)
		}
	}
	if ValidDownloadState("partial") {
		t.Fatal("partial must be refused")
	}
}
