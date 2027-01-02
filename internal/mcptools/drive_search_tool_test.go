package mcptools

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
)

func TestSearchDriveItemsNeedsOnlyTheReadToken(t *testing.T) {
	const name = "search_drive_items"
	for _, readOnly := range []bool{false, true} {
		if tools := NewCapabilityPlanFromConfig(readOnly, config.CapabilitySet{DriveRead: true}).RegisteredTools(); !slices.Contains(tools, name) {
			t.Fatalf("read only %v: %s missing under drive.read: %v", readOnly, name, tools)
		}
	}
	if tools := NewCapabilityPlanFromConfig(false, config.CapabilitySet{PhotosRead: true}).RegisteredTools(); slices.Contains(tools, name) {
		t.Fatalf("%s registered without drive.read", name)
	}
}

func TestSearchDriveItemsPassesTheQueryAndReturnsThePage(t *testing.T) {
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
	fixture.drive.search = drive.SearchResult{
		Root: "/Docs", Items: []drive.Item{{Path: "/Docs/a.txt", Name: "a.txt", Kind: "file", DownloadState: "not_downloaded"}},
		Truncated: true, NextAfter: "L0RvY3MvYg==", Skipped: 2,
	}
	call := fixture.call(t, "search_drive_items", map[string]any{
		"root": "Docs/", "name_contains": "A", "kind": "file", "limit": 7, "after": "L0RvY3MvYQ==",
		"modified_from": "2027-01-02T04:00:00+01:00", "modified_to": "2027-01-03T00:00:00.5Z",
	})
	want := drive.SearchArgs{
		Root: "/Docs", NameContains: "A", Kind: "file", Limit: 7, After: "L0RvY3MvYQ==",
		ModifiedFrom: time.Date(2027, 1, 2, 3, 0, 0, 0, time.UTC), ModifiedTo: time.Date(2027, 1, 3, 0, 0, 0, 500_000_000, time.UTC),
	}
	got := fixture.drive.lastSearch
	got.ModifiedFrom, got.ModifiedTo = got.ModifiedFrom.UTC(), got.ModifiedTo.UTC()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("search = %+v, want %+v", got, want)
	}
	var page map[string]any
	if err := json.Unmarshal([]byte(resultText(t, call.result)), &page); err != nil {
		t.Fatal(err)
	}
	if page["root"] != "/Docs" || page["count"] != float64(1) || page["truncated"] != true || page["next_after"] != "L0RvY3MvYg==" || page["skipped"] != float64(2) {
		t.Fatalf("page = %v", page)
	}
}

func TestSearchDriveItemsRefusesABadArgumentBeforeTheHelper(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"no root":        {},
		"parent segment": {"root": "/a/../b"},
		"unknown":        {"root": "/", "path": "/"},
		"empty name":     {"root": "/", "name_contains": ""},
		"empty cursor":   {"root": "/", "after": ""},
		"limit":          {"root": "/", "limit": 201},
		"date only":      {"root": "/", "modified_from": "2027-01-02"},
		"no offset":      {"root": "/", "modified_to": "2027-01-02T00:00:00"},
	} {
		fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "")
		// The input schema refuses some of these before the handler does.
		if call := fixture.call(t, "search_drive_items", args); call.result != nil && !call.result.IsError {
			t.Errorf("%s was accepted", name)
		}
		if fixture.drive.Count() != 0 {
			t.Errorf("%s reached the helper", name)
		}
	}
}

// A search may start in a scope or above one. The helper always gets the
// scopes, because it applies them before the limit.
func TestSearchDriveItemsAppliesTheResourceScopes(t *testing.T) {
	const scope = "drive.read=/Reports/2027,/Shared"
	for root, allowed := range map[string]bool{
		"/Reports/2027": true, "/Reports/2027/q1": true, "/Shared": true, "/Reports": true, "/": true,
		"/Reports/2026": false, "/Reports/2027b": false, "/Rep": false, "/Private": false,
	} {
		fixture := newDrivePhotosFixture(t, allDriveCapabilities(), scope)
		call := fixture.call(t, "search_drive_items", map[string]any{"root": root})
		if !allowed {
			if payload := call.errorPayload(t); payload.Code != "authorization" || payload.Details["reason"] != "out_of_scope" {
				t.Errorf("%s: payload = %+v", root, payload)
			}
			if fixture.drive.Count() != 0 {
				t.Errorf("%s: a root out of scope reached the helper", root)
			}
			continue
		}
		if call.result == nil || call.result.IsError {
			t.Errorf("%s: %+v", root, call.result)
		}
		if got := fixture.drive.lastSearch.Scopes; !slices.Equal(got, []string{"/Reports/2027", "/Shared"}) {
			t.Errorf("%s: scopes = %v", root, got)
		}
	}
	fixture := newDrivePhotosFixture(t, allDriveCapabilities(), "drive.read=*")
	fixture.call(t, "search_drive_items", map[string]any{"root": "/"})
	if fixture.drive.lastSearch.Scopes != nil {
		t.Errorf("an open scope sent %v", fixture.drive.lastSearch.Scopes)
	}
}

func TestSearchDriveItemsSaysWhatAPageProves(t *testing.T) {
	description := newSearchDriveItemsTool().Description
	for _, phrase := range []string{
		"never file contents", "downloads nothing", "path order", "until truncated is false", "can be empty",
		"missed or stale", "never followed", "skipped", "untrusted",
	} {
		if !strings.Contains(description, phrase) {
			t.Errorf("the description omits %q", phrase)
		}
	}
}
