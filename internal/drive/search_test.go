package drive

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

func searchRow(path string) map[string]any {
	return map[string]any{"path": path, "name": nameOf(path), "kind": "file", "size": 1, "modified": "2026-12-10T20:00:00.123456789Z", "download_state": "current"}
}

func searchReply(next string, paths ...string) map[string]any {
	rows := make([]any, 0, len(paths))
	for _, path := range paths {
		rows = append(rows, searchRow(path))
	}
	reply := map[string]any{"root": "/Docs", "items": rows, "truncated": next != "", "skipped": 0}
	if next != "" {
		reply["next_after"] = next
	}
	return reply
}

func TestSearchSendsTheCanonicalQuery(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchItems] = searchReply("L0RvY3MvYg==", "/Docs/a.txt")
	paris := time.FixedZone("", 3600)
	result, err := newClient(helper).Search(context.Background(), SearchArgs{
		Root: "Docs//", NameContains: "A", Kind: "file",
		ModifiedFrom: time.Date(2027, 1, 2, 4, 0, 0, 5, paris), ModifiedTo: time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC),
		Limit: 7, After: "L0RvY3MvYQ==", Scopes: []string{"/Docs"},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	want := map[string]any{
		"root": "/Docs", "name_contains": "A", "kind": "file",
		"modified_from": "2027-01-02T03:00:00.000000005Z", "modified_to": "2027-01-03T00:00:00.000000000Z",
		"limit": float64(7), "after": "L0RvY3MvYQ==", "scopes": []any{"/Docs"},
	}
	if got := helper.last(); got["op"] != OpSearchItems || !reflect.DeepEqual(got["args"], want) {
		t.Fatalf("request = %v, want args %v", got, want)
	}
	if result.Root != "/Docs" || len(result.Items) != 1 || !result.Truncated || result.NextAfter != "L0RvY3MvYg==" {
		t.Fatalf("result = %+v", result)
	}

	// Only the given filters are sent, and an empty page is a list.
	helper.replies[OpSearchItems] = map[string]any{"root": "/", "truncated": false, "skipped": 3}
	result, err = newClient(helper).Search(context.Background(), SearchArgs{Root: "/"})
	if err != nil || result.Items == nil || result.Skipped != 3 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if got := helper.last()["args"]; !reflect.DeepEqual(got, map[string]any{"root": "/", "limit": float64(100)}) {
		t.Fatalf("args = %v", got)
	}
}

func TestSearchRefusesABadQueryBeforeTheHelper(t *testing.T) {
	day := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	for name, args := range map[string]SearchArgs{
		"parent segment": {Root: "/a/../b"},
		"limit":          {Root: "/", Limit: 201},
		"negative limit": {Root: "/", Limit: -1},
		"long name":      {Root: "/", NameContains: strings.Repeat("a", 256)},
		"name form":      {Root: "/", NameContains: "\xff"},
		"kind":           {Root: "/", Kind: "symlink"},
		"long cursor":    {Root: "/", After: strings.Repeat("A", 2049)},
		"range":          {Root: "/", ModifiedFrom: day.Add(time.Second), ModifiedTo: day},
		"year":           {Root: "/", ModifiedTo: time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("", -7200))},
		"scopes":         {Root: "/", Scopes: make([]string, 65)},
	} {
		helper := newFakeHelper()
		_, err := newClient(helper).Search(context.Background(), args)
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
			t.Errorf("%s: err = %v, want validation", name, err)
		}
		if helper.count() != 0 {
			t.Errorf("%s reached the helper", name)
		}
	}
}

// The server never passes on a row that the query does not cover, whatever the
// helper does.
func TestSearchRefusesAReplyThatTheQueryDoesNotCover(t *testing.T) {
	folder := searchRow("/Docs/In/d")
	folder["kind"] = "folder"
	odd := searchRow("/Docs/In/d")
	odd["kind"] = "device"
	withRow := func(row map[string]any) map[string]any {
		reply := searchReply("")
		reply["items"] = []any{row}
		return reply
	}
	noCursor := searchReply("")
	noCursor["truncated"] = true
	notCut := searchReply("QUJD")
	notCut["truncated"] = false
	negative := searchReply("")
	negative["skipped"] = -1
	args := SearchArgs{Root: "/Docs", Kind: "file", Limit: 2, After: "L0RvY3MvYQ==", Scopes: []string{"/Docs/In"}}
	for name, reply := range map[string]map[string]any{
		"outside the root":   searchReply("", "/Docs2/In/a"),
		"the root":           searchReply("", "/Docs"),
		"outside the scope":  searchReply("", "/Docs/Out/a"),
		"name like a scope":  searchReply("", "/Docs/Inner/a"),
		"too many rows":      searchReply("", "/Docs/In/a", "/Docs/In/b", "/Docs/In/c"),
		"another kind":       withRow(folder),
		"unknown kind":       withRow(odd),
		"no cursor":          noCursor,
		"cursor and not cut": notCut,
		"same cursor":        searchReply("L0RvY3MvYQ=="),
		"long cursor":        searchReply(strings.Repeat("A", 2049)),
		"negative skipped":   negative,
	} {
		helper := newFakeHelper()
		helper.replies[OpSearchItems] = reply
		_, err := newClient(helper).Search(context.Background(), args)
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
			t.Errorf("%s: err = %v, want protocol_error", name, err)
		}
	}
	helper := newFakeHelper()
	helper.replies[OpSearchItems] = searchReply("", "/Docs/In", "/Docs/In/a")
	if _, err := newClient(helper).Search(context.Background(), args); err != nil {
		t.Fatalf("rows in scope: %v", err)
	}
}

func TestSearchKeepsTheHelperErrors(t *testing.T) {
	for code, want := range map[string]helperclient.Code{"payload_too_large": helperclient.CodePayloadTooLarge, "timeout": helperclient.CodeTimeout} {
		helper := newFakeHelper()
		helper.failures[OpSearchItems] = map[string]any{"code": code, "reason": "too_many_results", "message": "m"}
		_, err := newClient(helper).Search(context.Background(), SearchArgs{Root: "/"})
		if typed := helperclient.AsError(err); typed == nil || typed.Code != want || typed.Reason != "too_many_results" {
			t.Errorf("%s: err = %v", code, err)
		}
	}
}
