package contacts

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

// undecodableSecrets are synthetic values of the card that does not decode.
// None may appear in a result or an error.
var undecodableSecrets = []string{"Hidden Person", "hidden@example.invalid", "Hidden Hydrated", "555 0100"}

// undecodableCard has no UID, so the decoder refuses it.
const undecodableCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Hidden Person\r\nN:Person;Hidden;;;\r\n" +
	"EMAIL:hidden@example.invalid\r\nTEL:555 0100\r\nEND:VCARD\r\n"

func syncAddressDataRow(href, etag, card string) string {
	return `<D:response><D:href>` + href + `</D:href><D:propstat><D:prop><D:getetag>` + etag +
		`</D:getetag><C:address-data>` + xmlEscape(card) +
		`</C:address-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
}

func syncETagOnlyRow(href, etag string) string {
	return `<D:response><D:href>` + href + `</D:href><D:propstat><D:prop><D:getetag>` + etag +
		`</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
}

func requireNoUndecodableContent(t *testing.T, value any) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range undecodableSecrets {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("result carries card content %q: %s", secret, encoded)
		}
	}
}

func readChanges(t *testing.T, client *Client, book AddressBook, serverToken string) ContactChanges {
	t.Helper()
	sealed, err := synctoken.Seal(book.Identifier, serverToken)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: sealed,
	})
	if err != nil {
		t.Fatalf("GetContactChanges(%s) error = %v", serverToken, err)
	}
	requireNoUndecodableContent(t, changes)
	return changes
}

func requireUndecodableChange(t *testing.T, change ContactChange, resource, etag string) {
	t.Helper()
	if !change.Undecodable || change.UID != "" || change.DisplayName != "" || change.Deleted ||
		change.Resource != resource || change.ETag != etag {
		t.Fatalf("undecodable change = %#v", change)
	}
}

// TestGetContactChangesContinuesPastUndecodableCard reads one card that does
// not decode between two valid cards. The read reports it as changed with the
// undecodable flag, keeps the valid cards, and advances the token.
func TestGetContactChangesContinuesPastUndecodableCard(t *testing.T) {
	client, fixture, book := syncFixtureBook(t)
	fixture.tokens["srv-bad-1"] = syncReportXML("srv-bad-2",
		syncAddressDataRow("/home/book/a.vcf", `"ea"`, v3Card("contact-a", "Contact A")),
		syncAddressDataRow("/home/book/b.vcf", `"eb"`, undecodableCard),
		syncAddressDataRow("/home/book/c.vcf", `"ec"`, v3Card("contact-c", "Contact C")))
	fixture.tokens["srv-bad-2"] = syncReportXML("srv-bad-3")

	changes := readChanges(t, client, book, "srv-bad-1")
	if len(changes.Changes) != 3 || changes.Truncated || changes.Unresolved != 0 {
		t.Fatalf("changes = %#v", changes)
	}
	first, middle, last := changes.Changes[0], changes.Changes[1], changes.Changes[2]
	if first.UID != "contact-a" || first.DisplayName != "Contact A" || first.Undecodable {
		t.Fatalf("first change = %#v", first)
	}
	requireUndecodableChange(t, middle, "b.vcf", `"eb"`)
	if last.UID != "contact-c" || last.DisplayName != "Contact C" || last.Undecodable {
		t.Fatalf("last change = %#v", last)
	}
	next, err := synctoken.Open(book.Identifier, changes.SyncToken)
	if err != nil || next != "srv-bad-2" {
		t.Fatalf("token opens to %q, err=%v; want the advanced server token", next, err)
	}

	// A repeated read from the same token does not fail on the same card.
	again := readChanges(t, client, book, "srv-bad-1")
	if len(again.Changes) != 3 || !again.Changes[1].Undecodable {
		t.Fatalf("repeated read = %#v", again)
	}
	// The advanced token reads on without the card.
	after := readChanges(t, client, book, next)
	if len(after.Changes) != 0 {
		t.Fatalf("read after the advanced token = %#v", after)
	}
	if opened, err := synctoken.Open(book.Identifier, after.SyncToken); err != nil || opened != "srv-bad-3" {
		t.Fatalf("second token opens to %q, err=%v", opened, err)
	}
}

// TestGetContactChangesHydratedUndecodableCard covers the GET fallback: a card
// without address-data whose body does not decode is flagged, not fatal.
func TestGetContactChangesHydratedUndecodableCard(t *testing.T) {
	client, fixture, book := syncFixtureBook(t)
	fixture.cards["/home/book/a.vcf"] = v3Card("contact-a", "Contact A")
	fixture.cards["/home/book/b.vcf"] = strings.Replace(undecodableCard, "Hidden Person", "Hidden Hydrated", 1)
	fixture.cards["/home/book/c.vcf"] = v3Card("contact-c", "Contact C")
	fixture.tokens["srv-hyd-1"] = syncReportXML("srv-hyd-2",
		syncETagOnlyRow("/home/book/a.vcf", `"ha"`),
		syncETagOnlyRow("/home/book/b.vcf", `"hb"`),
		syncETagOnlyRow("/home/book/c.vcf", `"hc"`))

	changes := readChanges(t, client, book, "srv-hyd-1")
	if len(changes.Changes) != 3 || changes.Unresolved != 0 {
		t.Fatalf("changes = %#v", changes)
	}
	if changes.Changes[0].UID != "contact-a" || changes.Changes[2].UID != "contact-c" {
		t.Fatalf("valid changes = %#v", changes.Changes)
	}
	requireUndecodableChange(t, changes.Changes[1], "b.vcf", `"hb"`)
	if next, err := synctoken.Open(book.Identifier, changes.SyncToken); err != nil || next != "srv-hyd-2" {
		t.Fatalf("token opens to %q, err=%v", next, err)
	}
}

// TestGetContactChangesHydrationErrorStillFails keeps the fail-closed rule for
// a transport or status failure: only a card that does not decode is flagged.
func TestGetContactChangesHydrationErrorStillFails(t *testing.T) {
	client, fixture, book := syncFixtureBook(t)
	fixture.tokens["srv-hyd-err"] = syncReportXML("srv-hyd-next",
		syncETagOnlyRow("/home/book/missing-method.vcf", `"hm"`))
	fixture.cards = map[string]string{}
	// A GET of an absent card answers 404 and marks it deleted, so the
	// fixture refuses the method instead to force a status failure.
	fixture.failGET = true
	sealed, err := synctoken.Seal(book.Identifier, "srv-hyd-err")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: sealed,
	})
	if err == nil {
		t.Fatal("GetContactChanges() succeeded after a failed GET")
	}
}

// TestGetContactChangesBoundsUndecodableRows keeps undecodable rows inside the
// page bound of other rows.
func TestGetContactChangesBoundsUndecodableRows(t *testing.T) {
	client, fixture, book := syncFixtureBook(t)
	rows := make([]string, 0, MaxSyncChanges+5)
	for i := range MaxSyncChanges + 5 {
		href := fmt.Sprintf("/home/book/bad-%03d.vcf", i)
		rows = append(rows, syncAddressDataRow(href, `"e"`, undecodableCard))
	}
	fixture.tokens["srv-many-1"] = syncReportXML("srv-many-2", rows...)
	changes := readChanges(t, client, book, "srv-many-1")
	if len(changes.Changes) != MaxSyncChanges || !changes.Truncated || changes.Continuation == "" || changes.SyncToken != "" {
		t.Fatalf("page = %d changes, truncated=%v", len(changes.Changes), changes.Truncated)
	}
	for _, change := range changes.Changes {
		if !change.Undecodable {
			t.Fatalf("change = %#v", change)
		}
	}
	rest, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, Continuation: changes.Continuation,
	})
	if err != nil {
		t.Fatal(err)
	}
	requireNoUndecodableContent(t, rest)
	if len(rest.Changes) != 5 || rest.Truncated {
		t.Fatalf("second page = %d changes, truncated=%v", len(rest.Changes), rest.Truncated)
	}
	if opened, err := synctoken.Open(book.Identifier, rest.SyncToken); err != nil || opened != "srv-many-2" {
		t.Fatalf("token opens to %q, err=%v", opened, err)
	}
}
