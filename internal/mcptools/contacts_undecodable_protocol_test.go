package mcptools

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
)

const (
	// undecodableContractUID is a valid UID on a card that breaks another rule,
	// so an exact-UID call can name that card.
	undecodableContractUID = "hidden-structure"

	undecodableOtherBook = "/books/other/"
)

// undecodableContractSecrets are synthetic values of the cards that do not
// decode. None may appear in a result or an error.
var undecodableContractSecrets = []string{"Hidden", "hidden", "555 0100", "opaque-bad"}

// undecodableContractCards returns two synthetic cards that break different
// rules: a UID above 255 bytes, and an N without its five components.
func undecodableContractCards() (badUID, badStructure string) {
	card := func(uid, name string) string {
		return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:Hidden Synthetic\r\nN:" + name +
			"\r\nEMAIL:hidden@example.invalid\r\nTEL:555 0100\r\nEND:VCARD\r\n"
	}
	return card("hidden-"+strings.Repeat("u", 256), "Synthetic;Hidden;;;"), card(undecodableContractUID, "Hidden Synthetic")
}

func undecodableContractPerson(uid, name string) string {
	return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:" + name + "\r\nN:" + name + ";;;;\r\nEND:VCARD\r\n"
}

func undecodableRuntime(t *testing.T, scopes string, objects map[string]string, extraBooks ...string) *contractRuntime {
	t.Helper()
	profile := contractProfile{"contacts-undecodable", scopes,
		replyScopePlan(t, "contacts.read,contacts.write,contacts.delete", false)}
	return newContractRuntime(t, profile, func(f *contractRuntime) {
		f.freshContacts = true
		f.contacts.objects = objects
		f.contacts.extraCollections = extraBooks
	})
}

func requireNoUndecodableContractContent(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()
	encoded := contractReplayJSON(t, result)
	for _, secret := range undecodableContractSecrets {
		if strings.Contains(encoded, secret) {
			t.Fatalf("result carries card content %q: %s", secret, encoded)
		}
	}
}

// undecodableRead calls one read tool, validates the result against the listed
// schema, and checks that no content of a skipped card is in it.
func undecodableRead(t *testing.T, f *contractRuntime, tool string, args map[string]any, target any) string {
	t.Helper()
	result := f.call(t, tool, args)
	if result.IsError {
		t.Fatalf("%s failed: %s", tool, resultText(t, result))
	}
	contractValidateOutput(t, f.tools[tool], result)
	requireNoUndecodableContractContent(t, result)
	decodeResult(t, result, target)
	return resultText(t, result)
}

// TestProtocolContactsSkipUndecodableCards reads an address book where some
// cards do not decode. Search and the group list return the other cards and
// count the skipped ones.
func TestProtocolContactsSkipUndecodableCards(t *testing.T) {
	badUID, badStructure := undecodableContractCards()
	group := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:group\r\nFN:Synthetic Group\r\nN:Synthetic Group\r\n" +
		"X-ADDRESSBOOKSERVER-KIND:group\r\nX-ADDRESSBOOKSERVER-MEMBER:urn:uuid:contact\r\nEND:VCARD\r\n"
	good := map[string]string{
		contractBookPath + "a.vcf": undecodableContractPerson("contact", "Synthetic Person"),
		contractBookPath + "z.vcf": group,
	}
	bad := map[string]string{
		contractBookPath + "opaque-bad-1.vcf": badUID,
		contractBookPath + "opaque-bad-2.vcf": badStructure,
	}
	mixed := map[string]string{}
	for _, objects := range []map[string]string{good, bad} {
		for path, card := range objects {
			mixed[path] = card
		}
	}
	for _, test := range []struct {
		name            string
		objects         map[string]string
		people, groups  int
		wantUndecodable int
	}{
		{"mixed", mixed, 1, 1, 2},
		{"only undecodable", bad, 0, 0, 2},
		{"none", good, 1, 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := undecodableRuntime(t, "", test.objects)
			var search contacts.SearchResult
			var list contacts.ContactGroupList
			texts := []string{
				undecodableRead(t, f, "search_contacts", map[string]any{"query": "Synthetic"}, &search),
				undecodableRead(t, f, "list_contact_groups", map[string]any{}, &list),
			}
			if len(search.Contacts) != test.people || search.UndecodableCards != test.wantUndecodable || search.Truncated || search.ScanLimitReached {
				t.Errorf("search = %+v, want %d people and %d undecodable", search, test.people, test.wantUndecodable)
			}
			if list.Count != test.groups || list.UndecodableCards != test.wantUndecodable || list.Truncated {
				t.Errorf("groups = %+v, want %d groups and %d undecodable", list, test.groups, test.wantUndecodable)
			}
			for _, text := range texts {
				if strings.Contains(text, "undecodableCards") != (test.wantUndecodable > 0) {
					t.Errorf("undecodableCards must be present only when it is not zero: %s", text)
				}
			}
		})
	}
}

// TestProtocolContactsUndecodableCountCoversEveryBook sums the count over
// several books, with and without a contacts.read scope.
func TestProtocolContactsUndecodableCountCoversEveryBook(t *testing.T) {
	badUID, badStructure := undecodableContractCards()
	for name, scopes := range map[string]string{"unrestricted": "", "scoped": "contacts.read=Synthetic,Other"} {
		t.Run(name, func(t *testing.T) {
			f := undecodableRuntime(t, scopes, map[string]string{
				contractBookPath + "a.vcf":                undecodableContractPerson("one", "Synthetic One"),
				contractBookPath + "opaque-bad.vcf":       badUID,
				undecodableOtherBook + "a.vcf":            undecodableContractPerson("two", "Synthetic Two"),
				undecodableOtherBook + "opaque-bad-1.vcf": badUID,
				undecodableOtherBook + "opaque-bad-2.vcf": badStructure,
			}, undecodableOtherBook)
			var search contacts.SearchResult
			undecodableRead(t, f, "search_contacts", map[string]any{"query": "Synthetic"}, &search)
			if len(search.Contacts) != 2 || search.UndecodableCards != 3 {
				t.Errorf("search = %+v, want one person per book and 3 undecodable", search)
			}
			var list contacts.ContactGroupList
			undecodableRead(t, f, "list_contact_groups", map[string]any{}, &list)
			if list.Count != 0 || list.UndecodableCards != 3 {
				t.Errorf("groups = %+v, want none and 3 undecodable", list)
			}
		})
	}
}

// TestProtocolContactsUndecodableCountStaysOnEveryPage walks one cursor
// snapshot. Each page reports the count of the whole walk and sends no REPORT.
func TestProtocolContactsUndecodableCountStaysOnEveryPage(t *testing.T) {
	badUID, _ := undecodableContractCards()
	f := undecodableRuntime(t, "", map[string]string{
		contractBookPath + "a.vcf":          undecodableContractPerson("one", "Synthetic A"),
		contractBookPath + "b.vcf":          undecodableContractPerson("two", "Synthetic B"),
		contractBookPath + "c.vcf":          undecodableContractPerson("three", "Synthetic C"),
		contractBookPath + "opaque-bad.vcf": badUID,
	})
	cursor := "start"
	var seen []string
	for page := 1; cursor != ""; page++ {
		if page > 3 {
			t.Fatalf("the walk did not end: %v", seen)
		}
		var search contacts.SearchResult
		undecodableRead(t, f, "search_contacts", map[string]any{"limit": 1, "cursor": cursor}, &search)
		if len(search.Contacts) != 1 || search.UndecodableCards != 1 {
			t.Fatalf("page %d = %+v, want one person and 1 undecodable", page, search)
		}
		seen = append(seen, search.Contacts[0].UID)
		cursor = search.NextCursor
	}
	if strings.Join(seen, ",") != "one,two,three" {
		t.Errorf("walk = %v", seen)
	}
	reports := 0
	for _, request := range f.contacts.requests {
		if request.Method == "REPORT" {
			reports++
		}
	}
	if reports != 1 {
		t.Errorf("REPORT requests = %d, want 1 for the whole walk", reports)
	}
}

// TestProtocolContactsUndecodableCardsUseTheScanBudget fills the card budget
// with cards that do not decode. They count, so the next card is not scanned.
func TestProtocolContactsUndecodableCardsUseTheScanBudget(t *testing.T) {
	badUID, _ := undecodableContractCards()
	for _, test := range []struct {
		bad, people int
		limited     bool
	}{
		{contacts.MaxCardsScanned - 1, 1, false},
		{contacts.MaxCardsScanned, 0, true},
	} {
		t.Run(fmt.Sprintf("%d undecodable", test.bad), func(t *testing.T) {
			objects := map[string]string{contractBookPath + "z.vcf": undecodableContractPerson("last", "Synthetic Last")}
			for index := range test.bad {
				objects[fmt.Sprintf("%sopaque-bad-%04d.vcf", contractBookPath, index)] = badUID
			}
			f := undecodableRuntime(t, "", objects)
			var search contacts.SearchResult
			undecodableRead(t, f, "search_contacts", map[string]any{"query": "Synthetic"}, &search)
			if len(search.Contacts) != test.people || search.ScanLimitReached != test.limited || search.UndecodableCards != test.bad {
				t.Errorf("search: people=%d limited=%t undecodable=%d, want %d %t %d", len(search.Contacts),
					search.ScanLimitReached, search.UndecodableCards, test.people, test.limited, test.bad)
			}
			var list contacts.ContactGroupList
			undecodableRead(t, f, "list_contact_groups", map[string]any{}, &list)
			if list.Truncated != test.limited || list.UndecodableCards != test.bad {
				t.Errorf("groups: truncated=%t undecodable=%d, want %t %d", list.Truncated, list.UndecodableCards, test.limited, test.bad)
			}
		})
	}
}

// TestProtocolContactsExactUIDStaysStrict names a card that does not decode by
// its UID. Every exact read and every write fails closed and sends no mutation.
func TestProtocolContactsExactUIDStaysStrict(t *testing.T) {
	_, badStructure := undecodableContractCards()
	group := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:group\r\nFN:Synthetic Group\r\nN:Synthetic Group;;;;\r\n" +
		"X-ADDRESSBOOKSERVER-KIND:group\r\nX-ADDRESSBOOKSERVER-MEMBER:urn:uuid:" + undecodableContractUID + "\r\nEND:VCARD\r\n"
	f := undecodableRuntime(t, "", map[string]string{
		contractBookPath + "a.vcf":          undecodableContractPerson("contact", "Synthetic Person"),
		contractBookPath + "g.vcf":          group,
		contractBookPath + "opaque-bad.vcf": badStructure,
	})
	for _, test := range []struct {
		tool string
		args map[string]any
	}{
		{"get_contact", map[string]any{"uid": undecodableContractUID}},
		{"update_contact", map[string]any{"uid": undecodableContractUID, "notes": "changed"}},
		{"delete_contact", map[string]any{"uid": undecodableContractUID}},
		{"create_contact", map[string]any{"display_name": "Synthetic New", "client_uid": undecodableContractUID}},
		// The card exists, so it is neither a dangling member nor an unknown UID.
		{"get_contact_group", map[string]any{"uid": "group"}},
		{"create_contact_group", map[string]any{"name": "Synthetic New", "member_uids": []any{undecodableContractUID}}},
		{"update_contact_group", map[string]any{"uid": "group", "add_members": []any{undecodableContractUID}}},
	} {
		t.Run(test.tool, func(t *testing.T) {
			test.args["address_book"] = f.book
			result := f.call(t, test.tool, test.args)
			if payload := contactsErrorPayloadFromResult(t, result); payload.Code != "protocol_error" {
				t.Errorf("code = %q, want protocol_error", payload.Code)
			}
			requireNoUndecodableContractContent(t, result)
			if f.contacts.mutations != 0 {
				t.Fatalf("mutations = %d, want 0", f.contacts.mutations)
			}
		})
	}
	// The bad card does not stop an exact read of another card.
	var contact contacts.Contact
	undecodableRead(t, f, "get_contact", map[string]any{"address_book": f.book, "uid": "contact"}, &contact)
	if contact.UID != "contact" {
		t.Errorf("contact = %+v", contact)
	}
}
