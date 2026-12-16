package mcptools

import (
	"context"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/mark3labs/mcp-go/mcp"
)

// TestGetContactChangesUndecodableRow checks the tool surface of a card that
// does not decode: the row matches the listed output schema, the description
// names the flag, and the empty UID of the row cannot reach a read or a write.
func TestGetContactChangesUndecodableRow(t *testing.T) {
	tool := newGetContactChangesTool()
	if !strings.Contains(tool.Description, "undecodable") {
		t.Fatalf("description does not name the undecodable flag: %s", tool.Description)
	}
	fake := &fakeContactsService{changesResult: contacts.ContactChanges{
		AddressBook: contactsTestBook,
		SyncToken:   "sealed-token",
		Changes: []contacts.ContactChange{
			{UID: "uid-a", ETag: `"ea"`, DisplayName: "Contact A", Resource: "a.vcf"},
			{ETag: `"eb"`, Undecodable: true, Resource: "b.vcf"},
			{UID: "uid-c", ETag: `"ec"`, DisplayName: "Contact C", Resource: "c.vcf"},
		},
	}}
	deps := contactsTestDeps(fake, nil)
	result, err := getContactChangesHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook,
		"sync_token":   "sealed-token",
	}))
	if err != nil || result.IsError {
		t.Fatalf("get_contact_changes err=%v result=%#v", err, result)
	}
	contractValidateOutput(t, tool, result)
	if text := resultText(t, result); !strings.Contains(text, `"undecodable": true`) && !strings.Contains(text, `"undecodable":true`) {
		t.Fatalf("result does not carry the flag: %s", text)
	}

	// The row has no UID. A caller that sends it to get_contact,
	// update_contact, or delete_contact gets a validation error, and no call
	// reaches the service, so no other card is read or changed.
	calls := map[string]func() (*mcp.CallToolResult, error){
		"get_contact": func() (*mcp.CallToolResult, error) {
			return getContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
				"address_book": contactsTestBook, "uid": "",
			}))
		},
		"update_contact": func() (*mcp.CallToolResult, error) {
			return updateContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
				"address_book": contactsTestBook, "uid": "", "etag": `"eb"`, "notes": "x",
			}))
		},
		"delete_contact": func() (*mcp.CallToolResult, error) {
			return deleteContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
				"address_book": contactsTestBook, "uid": "", "etag": `"eb"`,
			}))
		},
	}
	for name, call := range calls {
		res, err := call()
		if err != nil {
			t.Fatalf("%s returned a protocol error: %v", name, err)
		}
		if payload := contactsErrorPayloadFromResult(t, res); payload.Code != "validation" {
			t.Fatalf("%s code = %q, want validation", name, payload.Code)
		}
	}
	snapshot := fake.snapshot()
	if snapshot.getCalls != 0 || snapshot.updateCalls != 0 || snapshot.deleteCalls != 0 {
		t.Fatalf("an empty UID reached the service: get=%d update=%d delete=%d",
			snapshot.getCalls, snapshot.updateCalls, snapshot.deleteCalls)
	}
}
