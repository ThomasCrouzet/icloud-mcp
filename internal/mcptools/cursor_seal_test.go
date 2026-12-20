package mcptools

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// TestCursorTokensAreRefusedAcrossTools proves that a search_contacts token is
// refused by search_events and the reverse, before any backend call. The two
// codecs share the seal helper, so the test also gives both codecs the same
// key: the version prefix alone must keep the two token domains apart.
func TestCursorTokensAreRefusedAcrossTools(t *testing.T) {
	for _, sharedKey := range []bool{false, true} {
		name := "separate_keys"
		if sharedKey {
			name = "shared_key"
		}
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
			contactsCodec := newContactsCursorCodec()
			contactsCodec.now = func() time.Time { return now }
			eventsCodec := newSearchCursorCodec()
			eventsCodec.now = func() time.Time { return now }
			if sharedKey {
				eventsCodec.key = contactsCodec.key
			}

			people := &fakeContactsService{searchResult: contacts.SearchResult{Contacts: []contacts.ContactSummary{
				{AddressBook: "book-AAAAAAAAAAAAAAAAAAAAAA", UID: "a", DisplayName: "Alice"},
				{AddressBook: "book-AAAAAAAAAAAAAAAAAAAAAA", UID: "b", DisplayName: "Bob"},
			}}}
			contactsHandler := searchContactsHandler(ContactsDeps{
				Service: people, Redactor: security.NewRedactor("unused"), ContactsCursor: contactsCodec,
			})
			calendar := &icloud.MockService{Calendars: []icloud.Calendar{{Path: "/cal/a/"}}, Events: denseMockEvents("/cal/a/", 5)}
			eventsHandler := searchEventsHandlerWithCodec(testDeps(calendar), eventsCodec)

			contactsFirst, err := contactsHandler(context.Background(), newReq(map[string]any{"cursor": "start", "limit": 1}))
			if err != nil || contactsFirst.IsError {
				t.Fatalf("contacts token setup: err=%v result=%s", err, resultText(t, contactsFirst))
			}
			var contactsPage contacts.SearchResult
			decodeResult(t, contactsFirst, &contactsPage)
			if contactsPage.NextCursor == "" {
				t.Fatal("search_contacts minted no token")
			}

			eventsFirst, err := eventsHandler(context.Background(), newReq(cursorBaseArgs("/cal/a/", 1, 0, "start")))
			if err != nil || eventsFirst.IsError {
				t.Fatalf("events token setup: err=%v result=%s", err, resultText(t, eventsFirst))
			}
			var raw map[string]any
			if err := json.Unmarshal([]byte(resultText(t, eventsFirst)), &raw); err != nil {
				t.Fatal(err)
			}
			eventsToken, _ := raw["nextCursor"].(string)
			if eventsToken == "" {
				t.Fatal("search_events minted no token")
			}

			eventSearches := calendar.SearchCallCount
			refused, err := eventsHandler(context.Background(), newReq(cursorBaseArgs("/cal/a/", 1, 0, contactsPage.NextCursor)))
			if err != nil {
				t.Fatal(err)
			}
			if reason := cursorValidationReason(t, decodeCursorError(t, refused)); reason != searchCursorReasonMalformed {
				t.Fatalf("search_events reason for a contacts token = %q, want %q", reason, searchCursorReasonMalformed)
			}
			if calendar.SearchCallCount != eventSearches {
				t.Fatalf("contacts token reached Calendar search: %d calls", calendar.SearchCallCount-eventSearches)
			}

			contactSearches := people.searchCalls
			refused, err = contactsHandler(context.Background(), newReq(map[string]any{"cursor": eventsToken, "limit": 1}))
			if err != nil {
				t.Fatal(err)
			}
			if !refused.IsError {
				t.Fatalf("search_contacts accepted a search_events token: %s", resultText(t, refused))
			}
			if people.searchCalls != contactSearches {
				t.Fatalf("events token reached Contacts search: %d calls", people.searchCalls-contactSearches)
			}
		})
	}
}

// TestCursorSealCodeHasOneCopy keeps the key, seal, and check code in
// cursor_seal.go. A paged domain that imports the sealing primitives again
// duplicates the token format, so a later change would need two edits.
func TestCursorSealCodeHasOneCopy(t *testing.T) {
	forbidden := map[string]bool{"crypto/hmac": true, "encoding/base64": true, "io": true}
	for _, file := range []string{"contacts_cursor.go", "search_events_cursor.go"} {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if forbidden[path] {
				t.Errorf("%s imports %s: use the cursorSealFormat helper", file, path)
			}
		}
	}
}
