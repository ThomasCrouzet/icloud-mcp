package drive

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// OpSearchItems is the metadata search of the helper. Decision 0020 holds its
// design.
const OpSearchItems = "search_items"

const (
	// MaxSearchNameBytes bounds the name text of one search.
	MaxSearchNameBytes = 255
	// MaxSearchCursorBytes bounds the cursor of one search.
	MaxSearchCursorBytes = 2048
	// MaxSearchScopes bounds the folders that restrict one search. The scope
	// configuration accepts no longer list.
	MaxSearchScopes = 64
)

// nanoTimestampLayout is the wire form of a modification date.
const nanoTimestampLayout = "2006-01-02T15:04:05.000000000Z"

// SearchArgs selects items below one folder by their metadata.
type SearchArgs struct {
	// Root is the folder to search. The folder itself is never a row.
	Root string
	// NameContains is a part of the item name, in any case. Empty means no
	// filter.
	NameContains string
	// Kind is file, folder, or empty.
	Kind string
	// ModifiedFrom and ModifiedTo are both inside the range. A zero time means
	// no bound.
	ModifiedFrom, ModifiedTo time.Time
	// Limit bounds the rows. Zero selects DefaultListLimit.
	Limit int
	// After is the NextAfter of the page before.
	After string
	// Scopes are canonical folders that restrict the search. Nil means no
	// restriction. The helper applies them before the limit.
	Scopes []string
}

type searchWire struct {
	Root         string   `json:"root"`
	NameContains string   `json:"name_contains,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	ModifiedFrom string   `json:"modified_from,omitempty"`
	ModifiedTo   string   `json:"modified_to,omitempty"`
	Limit        int      `json:"limit"`
	After        string   `json:"after,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
}

// SearchResult is one page of a search.
type SearchResult struct {
	Root  string `json:"root"`
	Items []Item `json:"items"`
	// Truncated is true exactly when NextAfter is present.
	Truncated bool   `json:"truncated"`
	NextAfter string `json:"next_after,omitempty"`
	// Skipped counts the items of this page that the helper could not read.
	Skipped int `json:"skipped"`
}

// Search returns one page of the items below a folder, in path order.
func (c *Client) Search(ctx context.Context, args SearchArgs) (SearchResult, error) {
	wire, err := searchRequest(args)
	if err != nil {
		return SearchResult{}, err
	}
	var result SearchResult
	if err := c.helper.Call(ctx, OpSearchItems, wire, false, &result); err != nil {
		return SearchResult{}, err
	}
	if len(result.Items) > wire.Limit {
		return SearchResult{}, protocol("the Drive helper returned more items than the limit")
	}
	if result.Truncated != (result.NextAfter != "") || len(result.NextAfter) > MaxSearchCursorBytes || result.Skipped < 0 {
		return SearchResult{}, protocol("the Drive helper returned an inconsistent search page")
	}
	if result.Truncated && result.NextAfter == wire.After {
		return SearchResult{}, protocol("the Drive helper returned the same search page again")
	}
	if result.Items == nil {
		result.Items = []Item{}
	}
	for _, item := range result.Items {
		if item.Path == wire.Root || !itemInside(item.Path, wire.Root) || !insideAny(item.Path, wire.Scopes) {
			return SearchResult{}, protocol("the Drive helper returned an item outside the searched folders")
		}
		if !ValidKind(item.Kind) || wire.Kind != "" && item.Kind != wire.Kind {
			return SearchResult{}, protocol("the Drive helper returned an unexpected item kind")
		}
	}
	result.Root = wire.Root
	return result, nil
}

func searchRequest(args SearchArgs) (searchWire, error) {
	root, err := CanonicalPath(args.Root)
	if err != nil {
		return searchWire{}, err
	}
	wire := searchWire{Root: root, NameContains: args.NameContains, Kind: args.Kind, Limit: args.Limit, After: args.After, Scopes: args.Scopes}
	if wire.Limit == 0 {
		wire.Limit = DefaultListLimit
	}
	switch {
	case wire.Limit < 1 || wire.Limit > MaxListLimit:
		return searchWire{}, validation("limit must be between 1 and 200")
	case len(wire.NameContains) > MaxSearchNameBytes || !utf8.ValidString(wire.NameContains):
		return searchWire{}, validation("name_contains must be valid UTF-8 of at most 255 bytes")
	case wire.Kind != "" && wire.Kind != "file" && wire.Kind != "folder":
		return searchWire{}, validation("kind must be file or folder")
	case len(wire.After) > MaxSearchCursorBytes:
		return searchWire{}, validation("after must be a next_after value of a search")
	case len(wire.Scopes) > MaxSearchScopes:
		return searchWire{}, validation("a search takes at most 64 scope folders")
	case !args.ModifiedFrom.IsZero() && !args.ModifiedTo.IsZero() && args.ModifiedTo.Before(args.ModifiedFrom):
		return searchWire{}, validation("modified_from must not be after modified_to")
	}
	if wire.ModifiedFrom, err = searchMoment("modified_from", args.ModifiedFrom); err != nil {
		return searchWire{}, err
	}
	if wire.ModifiedTo, err = searchMoment("modified_to", args.ModifiedTo); err != nil {
		return searchWire{}, err
	}
	return wire, nil
}

// searchMoment returns the wire form of one end of the range. The change to
// UTC can leave the years that the form holds.
func searchMoment(name string, moment time.Time) (string, error) {
	if moment.IsZero() {
		return "", nil
	}
	text := moment.UTC().Format(nanoTimestampLayout)
	if !helperclient.ValidNanoTimestamp(text) {
		return "", validation(name + " is outside the supported years")
	}
	return text, nil
}

// insideAny reports whether path is one of the folders or inside one. No
// folder at all means no restriction.
func insideAny(path string, folders []string) bool {
	return len(folders) == 0 || slices.ContainsFunc(folders, func(folder string) bool { return itemInside(path, folder) })
}
