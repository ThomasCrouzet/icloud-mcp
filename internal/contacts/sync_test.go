package contacts

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

// syncFixture is a bounded address book that answers a sync-token PROPFIND and
// the sync-collection reports the tests drive. It also serves card GETs so the
// bounded hydration path is observable.
type syncFixture struct {
	mu      sync.Mutex
	records []requestRecord
	cards   map[string]string
	tokens  map[string]string
	failGET bool
}

func newSyncFixture() *syncFixture {
	return &syncFixture{
		cards: map[string]string{
			"/home/book/one.vcf": v3Card("contact-one", "Contact One"),
		},
		tokens: map[string]string{
			"srv-token-1": syncReportXML("srv-token-2",
				`<D:response><D:href>/home/book/one.vcf</D:href><D:propstat><D:prop><D:getetag>"e1"</D:getetag><C:address-data>`+
					xmlEscape(v3Card("contact-one", "Contact One"))+`</C:address-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`,
				`<D:response><D:href>/home/book/gone.vcf</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>`),
			"srv-token-2": syncReportXML("srv-token-3",
				`<D:response><D:href>/home/book/one.vcf</D:href><D:propstat><D:prop><D:getetag>"e2"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`),
			"srv-token-3": syncReportXML("srv-token-4",
				`<D:response><D:href>/home/book/gone.vcf</D:href><D:propstat><D:prop><D:getetag>"e3"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`),
		},
	}
}

func syncReportXML(next string, responses ...string) string {
	body := `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">`
	for _, response := range responses {
		body += response
	}
	return body + `<D:sync-token>` + xmlEscape(next) + `</D:sync-token></D:multistatus>`
}

func (f *syncFixture) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, requestRecord{
		method: req.Method, path: req.URL.Path, requestURI: req.URL.RequestURI(),
		header: req.Header.Clone(), body: string(body),
	})
	switch {
	case req.Method == "PROPFIND" && req.URL.Path == "/":
		return httpResponse(req, http.StatusMultiStatus, principalXML("/principal/"), nil), nil
	case req.Method == "PROPFIND" && req.URL.Path == "/principal/":
		return httpResponse(req, http.StatusMultiStatus, homesXML("/home/"), nil), nil
	case req.Method == "PROPFIND" && req.URL.Path == "/home/":
		return httpResponse(req, http.StatusMultiStatus, booksXML("/home/book/"), nil), nil
	case req.Method == "PROPFIND" && req.URL.Path == "/home/book/":
		return httpResponse(req, http.StatusMultiStatus,
			`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/home/book/</D:href><D:propstat><D:prop><D:sync-token>srv-token-1</D:sync-token></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`, nil), nil
	case req.Method == "REPORT":
		if requested := requestedSyncToken(string(body)); requested == "srv-rejected" {
			return httpResponse(req, http.StatusForbidden, `<?xml version="1.0"?><D:error xmlns:D="DAV:"><D:valid-sync-token/></D:error>`, nil), nil
		} else if report, ok := f.tokens[requested]; ok {
			return httpResponse(req, http.StatusMultiStatus, report, nil), nil
		}
		return httpResponse(req, http.StatusForbidden, `<?xml version="1.0"?><D:error xmlns:D="DAV:"><D:valid-sync-token/></D:error>`, nil), nil
	case req.Method == http.MethodGet && f.failGET:
		return httpResponse(req, http.StatusForbidden, "", nil), nil
	case req.Method == http.MethodGet:
		card, ok := f.cards[req.URL.Path]
		if !ok {
			return httpResponse(req, http.StatusNotFound, "", nil), nil
		}
		return httpResponse(req, http.StatusOK, card, map[string]string{"Content-Type": "text/vcard", "ETag": `"e9"`}), nil
	}
	return httpResponse(req, http.StatusMethodNotAllowed, "", nil), nil
}

func requestedSyncToken(body string) string {
	const open, close = `<D:sync-token>`, `</D:sync-token>`
	start := indexOf(body, open)
	if start < 0 {
		return ""
	}
	start += len(open)
	end := indexOf(body[start:], close)
	if end < 0 {
		return ""
	}
	return body[start : start+end]
}

func indexOf(haystack, needle string) int { return strings.Index(haystack, needle) }

func syncFixtureBook(t *testing.T) (*Client, *syncFixture, AddressBook) {
	t.Helper()
	fixture := newSyncFixture()
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	return client, fixture, discoveredBook(t, client)
}

// syncChangeNamed returns the change of one resource name, because a page is
// ordered by resource name and not by the order of the report.
func syncChangeNamed(t *testing.T, changes []ContactChange, resource string) ContactChange {
	t.Helper()
	for _, change := range changes {
		if change.Resource == resource {
			return change
		}
	}
	t.Fatalf("change for %q is absent: %#v", resource, changes)
	return ContactChange{}
}

func TestGetContactChangesBaselineSealsServerToken(t *testing.T) {
	client, fixture, book := syncFixtureBook(t)
	changes, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{AddressBook: book.Identifier})
	if err != nil {
		t.Fatalf("GetContactChanges() error = %v", err)
	}
	if changes.AddressBook != book.Identifier || len(changes.Changes) != 0 || changes.Truncated {
		t.Fatalf("baseline result = %#v", changes)
	}
	if changes.SyncToken == "" || changes.SyncToken == "srv-token-1" {
		t.Fatalf("baseline token = %q, want a sealed token", changes.SyncToken)
	}
	serverToken, err := synctoken.Open(book.Identifier, changes.SyncToken)
	if err != nil || serverToken != "srv-token-1" {
		t.Fatalf("sealed token opens to %q, err=%v", serverToken, err)
	}
	var propfindBodies int
	for _, record := range fixture.records {
		if record.method == "PROPFIND" && record.path == "/home/book/" {
			propfindBodies++
			if !strings.Contains(record.body, "<D:sync-token/>") {
				t.Fatalf("baseline PROPFIND body = %s", record.body)
			}
			if record.header.Get("Depth") != "0" {
				t.Fatalf("baseline PROPFIND depth = %q", record.header.Get("Depth"))
			}
		}
	}
	if propfindBodies != 1 {
		t.Fatalf("baseline issued %d book PROPFIND requests", propfindBodies)
	}
}

func TestGetContactChangesReportsUpdateAndDelete(t *testing.T) {
	client, _, book := syncFixtureBook(t)
	sealed, err := synctoken.Seal(book.Identifier, "srv-token-1")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: sealed,
	})
	if err != nil {
		t.Fatalf("GetContactChanges() error = %v", err)
	}
	if len(changes.Changes) != 2 {
		t.Fatalf("change count = %d, want 2: %#v", len(changes.Changes), changes)
	}
	// A page is ordered by resource name, so locate the entries by name.
	updated, deleted := syncChangeNamed(t, changes.Changes, "one.vcf"), syncChangeNamed(t, changes.Changes, "gone.vcf")
	if updated.UID != "contact-one" || updated.ETag != `"e1"` || updated.DisplayName != "Contact One" ||
		updated.Deleted || updated.Resource != "one.vcf" {
		t.Fatalf("updated change = %#v", updated)
	}
	if !deleted.Deleted || deleted.UID != "" || deleted.Resource != "gone.vcf" {
		t.Fatalf("deleted change = %#v", deleted)
	}
	next, err := synctoken.Open(book.Identifier, changes.SyncToken)
	if err != nil || next != "srv-token-2" {
		t.Fatalf("next token opens to %q, err=%v", next, err)
	}
}

func TestGetContactChangesHydratesResourceWithoutAddressData(t *testing.T) {
	client, _, book := syncFixtureBook(t)
	sealed, err := synctoken.Seal(book.Identifier, "srv-token-2")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: sealed,
	})
	if err != nil {
		t.Fatalf("GetContactChanges() error = %v", err)
	}
	if len(changes.Changes) != 1 {
		t.Fatalf("change count = %d, want 1", len(changes.Changes))
	}
	change := changes.Changes[0]
	if change.UID != "contact-one" || change.DisplayName != "Contact One" || change.ETag != `"e2"` {
		t.Fatalf("hydrated change = %#v", change)
	}
}

func TestGetContactChangesHydrationGoneMarksDeleted(t *testing.T) {
	client, _, book := syncFixtureBook(t)
	sealed, err := synctoken.Seal(book.Identifier, "srv-token-3")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: sealed,
	})
	if err != nil {
		t.Fatalf("GetContactChanges() error = %v", err)
	}
	if len(changes.Changes) != 1 || !changes.Changes[0].Deleted || changes.Changes[0].UID != "" {
		t.Fatalf("gone change = %#v", changes.Changes)
	}
}

func TestGetContactChangesRefusesInvalidTokens(t *testing.T) {
	client, _, book := syncFixtureBook(t)
	for _, token := range []string{"not-a-token", "AAAA", "\x00"} {
		_, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
			AddressBook: book.Identifier, SyncToken: token,
		})
		requireCode(t, err, CodeSyncTokenInvalid)
	}
	foreign, err := synctoken.Seal("book-AAAAAAAAAAAAAAAAAAAAAA", "srv-token-1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: foreign,
	})
	requireCode(t, err, CodeSyncTokenInvalid)
}

func TestGetContactChangesReportsServerTokenRejection(t *testing.T) {
	client, _, book := syncFixtureBook(t)
	sealed, err := synctoken.Seal(book.Identifier, "srv-rejected")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: sealed,
	})
	requireCode(t, err, CodeSyncTokenInvalid)
}

func TestGetContactChangesRefusesUnknownAddressBook(t *testing.T) {
	client, _, _ := syncFixtureBook(t)
	_, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{AddressBook: "not-a-book"})
	requireCode(t, err, CodeValidation)
}
