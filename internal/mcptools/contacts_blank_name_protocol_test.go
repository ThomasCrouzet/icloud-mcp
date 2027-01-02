package mcptools

import (
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
)

// TestProtocolContactsBlankFormattedName reads and changes cards whose FN is
// blank. Every read returns them with a derived name, and a write sends an FN.
func TestProtocolContactsBlankFormattedName(t *testing.T) {
	person := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:person\r\nN:Example;Avery;;;\r\nFN:\r\nEND:VCARD\r\n"
	group := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:group\r\nN:Sample Group\r\nFN:\r\n" +
		"X-ADDRESSBOOKSERVER-KIND:group\r\nX-ADDRESSBOOKSERVER-MEMBER:urn:uuid:person\r\nEND:VCARD\r\n"
	company := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:company\r\nN:;;;;\r\nFN:\r\nORG:Sample Works\r\nEND:VCARD\r\n"
	f := undecodableRuntime(t, "", map[string]string{
		contractBookPath + "company.vcf": company,
		contractBookPath + "person.vcf":  person,
		contractBookPath + "group.vcf":   group,
	})

	var search contacts.SearchResult
	undecodableRead(t, f, "search_contacts", map[string]any{"query": "Avery Example"}, &search)
	if len(search.Contacts) != 1 || search.Contacts[0].DisplayName != "Avery Example" || search.UndecodableCards != 0 {
		t.Errorf("search = %+v", search)
	}
	var contact contacts.Contact
	undecodableRead(t, f, "get_contact", map[string]any{"address_book": f.book, "uid": "person"}, &contact)
	if contact.DisplayName != "Avery Example" || contact.Name == nil || contact.Name.GivenName != "Avery" {
		t.Errorf("contact = %+v", contact)
	}
	var list contacts.ContactGroupList
	undecodableRead(t, f, "list_contact_groups", map[string]any{}, &list)
	if list.Count != 1 || list.Groups[0].Name != "Sample Group" || list.UndecodableCards != 0 {
		t.Errorf("groups = %+v", list)
	}
	var detail contacts.ContactGroup
	undecodableRead(t, f, "get_contact_group", map[string]any{"address_book": f.book, "uid": "group"}, &detail)
	if len(detail.Members) != 1 || detail.Members[0].DisplayName != "Avery Example" || detail.DanglingMembers != 0 {
		t.Errorf("group = %+v", detail)
	}
	var baseline, changes contacts.ContactChanges
	undecodableRead(t, f, "get_contact_changes", map[string]any{"address_book": f.book}, &baseline)
	undecodableRead(t, f, "get_contact_changes", map[string]any{"address_book": f.book, "sync_token": baseline.SyncToken}, &changes)
	named := map[string]string{}
	for _, change := range changes.Changes {
		if change.Undecodable {
			t.Errorf("undecodable change: %+v", change)
		}
		named[change.UID] = change.DisplayName
	}
	if named["person"] != "Avery Example" || named["group"] != "Sample Group" {
		t.Errorf("changes = %+v", changes)
	}

	for _, call := range []struct {
		tool, path, wantFN string
		args               map[string]any
	}{
		{"update_contact", "person.vcf", "FN:Avery Example\r\n", map[string]any{"uid": "person", "notes": "changed"}},
		{"update_contact", "company.vcf", "FN:Sample Works\r\n", map[string]any{"uid": "company", "display_name": ""}},
		{"update_contact_group", "group.vcf", "FN:Sample Group\r\n", map[string]any{"uid": "group", "remove_members": []any{"person"}}},
	} {
		call.args["address_book"] = f.book
		if result := f.call(t, call.tool, call.args); result.IsError {
			t.Fatalf("%s failed: %s", call.tool, resultText(t, result))
		}
		if written := f.contacts.objects[contractBookPath+call.path]; !strings.Contains(written, call.wantFN) || strings.Contains(written, "FN:\r\n") {
			t.Errorf("%s wrote:\n%s", call.tool, written)
		}
	}
}
