package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

type compactSampleItem struct {
	Name  string   `json:"name"`
	Tags  []string `json:"tags"`
	Count int      `json:"count"`
}

type compactSamplePayload struct {
	Status string              `json:"status"`
	Text   string              `json:"text"`
	Items  []compactSampleItem `json:"items"`
	Empty  []string            `json:"empty"`
	Nested struct {
		OK   bool    `json:"ok"`
		Rate float64 `json:"rate"`
	} `json:"nested"`
}

func newCompactSamplePayload() compactSamplePayload {
	payload := compactSamplePayload{
		Status: "ok",
		Text:   "line one\n  line two <b>&\u00e9",
		Items: []compactSampleItem{
			{Name: "first", Tags: []string{"a", "b"}, Count: 1},
			{Name: "second", Tags: []string{}, Count: 2},
		},
		Empty: []string{},
	}
	payload.Nested.OK = true
	payload.Nested.Rate = 0.5
	return payload
}

// assertCompactResult proves that the text of a tool result is the compact
// form of the earlier indented form: the text decodes into the result type
// that the tool returns, json.MarshalIndent of that value is the earlier text,
// and json.Compact of the earlier text must give the same bytes. So the field
// order and the content are equal. The structured content must equal the
// decoded value of the earlier indented text.
func assertCompactResult(t *testing.T, name string, result *mcp.CallToolResult, shape any) {
	t.Helper()
	if result == nil || result.IsError {
		t.Fatalf("%s: result is an error: %+v", name, result)
	}
	text := resultText(t, result)
	// Compact JSON escapes every newline inside a string, so a raw newline
	// can only come from indentation.
	if strings.Contains(text, "\n") {
		t.Errorf("%s: text contains indentation: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), shape); err != nil {
		t.Fatalf("%s: decode text: %v", name, err)
	}
	indented, err := json.MarshalIndent(shape, "", "  ")
	if err != nil {
		t.Fatalf("%s: indent: %v", name, err)
	}
	var compacted bytes.Buffer
	if err := json.Compact(&compacted, indented); err != nil {
		t.Fatalf("%s: compact: %v", name, err)
	}
	if text != compacted.String() {
		t.Errorf("%s: text is not the compact form of the indented result\n got: %s\nwant: %s", name, text, compacted.String())
	}
	if result.StructuredContent != nil {
		var before any
		if err := json.Unmarshal(indented, &before); err != nil {
			t.Fatalf("%s: decode indented: %v", name, err)
		}
		if !reflect.DeepEqual(result.StructuredContent, before) {
			t.Errorf("%s: structured content changed\n got: %#v\nwant: %#v", name, result.StructuredContent, before)
		}
	}
}

// TestToolResultTextIsCompactJSON covers every result shape that serialized
// tool text with indentation: the shared writer, the Calendar writer, the
// Contacts writer, the Contacts search page, the Contacts photo result, and the
// Photos export metadata. search_events is a control: it was already compact.
func TestToolResultTextIsCompactJSON(t *testing.T) {
	red := security.NewRedactor("unused-secret")

	t.Run("writeJSON", func(t *testing.T) {
		assertCompactResult(t, "writeJSON", writeJSON(red, newCompactSamplePayload()), &compactSamplePayload{})
	})
	t.Run("writeCalendarJSON", func(t *testing.T) {
		assertCompactResult(t, "writeCalendarJSON", writeCalendarJSON(red, newCompactSamplePayload()), &compactSamplePayload{})
	})
	t.Run("contactsWriteJSON", func(t *testing.T) {
		deps := contactsTestDeps(&fakeContactsService{}, nil)
		assertCompactResult(t, "contactsWriteJSON", contactsWriteJSON(deps, newCompactSamplePayload()), &compactSamplePayload{})
	})
	t.Run("search_contacts", func(t *testing.T) {
		fake := &fakeContactsService{searchResult: contacts.SearchResult{Contacts: []contacts.ContactSummary{
			{AddressBook: contactsTestBook, UID: "a", DisplayName: "Alice", Emails: []contacts.TypedValue{{Type: "work", Value: "alice@example.test"}}},
			{AddressBook: contactsTestBook, UID: "b", DisplayName: "Bob"},
		}}}
		deps := contactsTestDeps(fake, nil)
		result, err := searchContactsHandler(deps)(context.Background(), contactsRequest(map[string]any{"cursor": "start", "limit": 1}))
		if err != nil {
			t.Fatal(err)
		}
		assertCompactResult(t, "search_contacts", result, &contacts.SearchResult{})
	})
	t.Run("get_contact_photo", func(t *testing.T) {
		data := make([]byte, 32)
		copy(data, "\x89PNG\r\n\x1a\n")
		fake := &fakeContactsService{
			contact: &contacts.Contact{ContactSummary: contacts.ContactSummary{AddressBook: contactsTestBook, UID: "contact", DisplayName: "Ada"}},
			photo:   &contacts.PhotoImage{MIMEType: "image/png", Data: data},
		}
		deps := contactsTestDeps(fake, nil)
		result, err := getContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
			"address_book": contactsTestBook, "uid": "contact", "include_photo": true,
		}))
		if err != nil {
			t.Fatal(err)
		}
		assertCompactResult(t, "get_contact_photo", result, &contacts.Contact{})
	})
	t.Run("export_photo_jpeg", func(t *testing.T) {
		fixture := newDrivePhotosFixture(t, allPhotosCapabilities(), "")
		fixture.photos.export = photos.Export{
			Asset:    photos.Asset{ID: "ASSET/1", MediaType: "image", Width: 10, Height: 8},
			MIMEType: "image/jpeg", Bytes: 4, Width: 512, Height: 384, Downscaled: true, ImageBase64: "//3g",
		}
		call := fixture.call(t, "export_photo_jpeg", map[string]any{"id": "ASSET/1"})
		assertCompactResult(t, "export_photo_jpeg", call.result, &photoExportMetadata{})
	})
	t.Run("search_events_control", func(t *testing.T) {
		svc := &icloud.MockService{Calendars: []icloud.Calendar{{Path: "/cal/a/"}}, Events: denseMockEvents("/cal/a/", 2)}
		result, err := searchEventsHandler(testDeps(svc))(context.Background(), newReq(cursorBaseArgs("/cal/a/", 10, 0, "")))
		if err != nil {
			t.Fatal(err)
		}
		assertCompactResult(t, "search_events", result, &searchEventsResponse{})
	})
}
