package contacts

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

// pagingSyncFixture serves one change set of many resources, so a read needs
// several pages. It answers the same set for the same baseline token, as
// iCloud does: a sync-collection report from one token reports what changed
// since that token, whatever page of it the caller already read.
type pagingSyncFixture struct {
	mu      sync.Mutex
	records []requestRecord
	count   int
	report  string
}

func newPagingSyncFixture(count int) *pagingSyncFixture {
	var responses strings.Builder
	for i := 1; i <= count; i++ {
		href := fmt.Sprintf("/home/book/p%04d.vcf", i)
		uid := fmt.Sprintf("contact-%04d", i)
		responses.WriteString(`<D:response><D:href>` + href + `</D:href><D:propstat><D:prop><D:getetag>"e` +
			fmt.Sprintf("%04d", i) + `"</D:getetag><C:address-data>` +
			xmlEscape(v3Card(uid, "Contact "+uid)) + `</C:address-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
	}
	return &pagingSyncFixture{count: count, report: syncReportXML("srv-token-2", responses.String())}
}

func (f *pagingSyncFixture) Do(req *http.Request) (*http.Response, error) {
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
		if requestedSyncToken(string(body)) != "srv-token-1" {
			return httpResponse(req, http.StatusForbidden, `<?xml version="1.0"?><D:error xmlns:D="DAV:"><D:valid-sync-token/></D:error>`, nil), nil
		}
		return httpResponse(req, http.StatusMultiStatus, f.report, nil), nil
	}
	return httpResponse(req, http.StatusMethodNotAllowed, "", nil), nil
}

func pagingFixtureBook(t *testing.T, count int) (*Client, *pagingSyncFixture, AddressBook) {
	t.Helper()
	fixture := newPagingSyncFixture(count)
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	return client, fixture, discoveredBook(t, client)
}

// TestGetContactChangesPagesLargeChangeSet reads a change set larger than one
// page and proves that every change arrives exactly once.
func TestGetContactChangesPagesLargeChangeSet(t *testing.T) {
	const total = 2500
	client, fixture, book := pagingFixtureBook(t, total)
	baseline, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{AddressBook: book.Identifier})
	if err != nil {
		t.Fatalf("baseline error = %v", err)
	}
	seen := map[string]int{}
	pages := 0
	input := &GetContactChangesInput{AddressBook: book.Identifier, SyncToken: baseline.SyncToken}
	for {
		changes, err := client.GetContactChanges(context.Background(), input)
		if err != nil {
			t.Fatalf("page %d error = %v", pages+1, err)
		}
		pages++
		if len(changes.Changes) > MaxSyncChanges {
			t.Fatalf("page %d holds %d changes, above the page bound %d", pages, len(changes.Changes), MaxSyncChanges)
		}
		for _, change := range changes.Changes {
			if change.UID == "" {
				t.Fatalf("page %d delivered a change without a UID: %#v", pages, change)
			}
			seen[change.UID]++
		}
		if len(changes.Changes) == 0 {
			t.Fatalf("page %d returned no change", pages)
		}
		if changes.Continuation == "" {
			if changes.SyncToken == "" {
				t.Fatalf("final page returned neither a token nor a continuation")
			}
			next, err := synctoken.Open(book.Identifier, changes.SyncToken)
			if err != nil || next != "srv-token-2" {
				t.Fatalf("final token opens to %q, err=%v", next, err)
			}
			break
		}
		if changes.SyncToken != "" {
			t.Fatalf("truncated page %d also returned a sync token", pages)
		}
		if !changes.Truncated {
			t.Fatalf("page %d carries a continuation but is not marked truncated", pages)
		}
		input = &GetContactChangesInput{AddressBook: book.Identifier, Continuation: changes.Continuation}
	}
	if len(seen) != total {
		t.Fatalf("delivered %d distinct contacts, want %d", len(seen), total)
	}
	for uid, count := range seen {
		if count != 1 {
			t.Fatalf("contact %q was delivered %d times", uid, count)
		}
	}
	if want := (total + MaxSyncChanges - 1) / MaxSyncChanges; pages != want {
		t.Fatalf("read took %d pages, want %d", pages, want)
	}
	// Every page re-reports from the first token, as the design requires.
	var reports int
	for _, record := range fixture.records {
		if record.method == "REPORT" {
			reports++
			if token := requestedSyncToken(record.body); token != "srv-token-1" {
				t.Fatalf("report %d used sync token %q, want srv-token-1", reports, token)
			}
		}
	}
	if reports != pages {
		t.Fatalf("read issued %d reports for %d pages", reports, pages)
	}
}

// TestGetContactChangesRefusesTamperedContinuation proves that a changed
// continuation, or one this process did not seal, is refused before any report.
func TestGetContactChangesRefusesTamperedContinuation(t *testing.T) {
	client, fixture, book := pagingFixtureBook(t, 300)
	first, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: mustSeal(t, book.Identifier, "srv-token-1"),
	})
	if err != nil || first.Continuation == "" {
		t.Fatalf("first page = %#v, err = %v", first, err)
	}
	reports := countReports(fixture.records)
	tampered := []string{
		first.Continuation + "A",
		"v2." + first.Continuation,
		first.Continuation[:len(first.Continuation)-1],
		flipLastByte(first.Continuation),
		"not-a-cursor",
		strings.Repeat("A", MaxSyncContinuationLen+1),
	}
	for _, value := range tampered {
		_, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
			AddressBook: book.Identifier, Continuation: value,
		})
		requireCode(t, err, CodeSyncTokenInvalid)
	}
	if got := countReports(fixture.records); got != reports {
		t.Fatalf("refused continuations issued %d reports", got-reports)
	}
}

// TestGetContactChangesRefusesForeignContinuation proves that a continuation
// sealed for another address book is refused.
func TestGetContactChangesRefusesForeignContinuation(t *testing.T) {
	client, _, book := pagingFixtureBook(t, 300)
	foreign, err := synctoken.SealCursor("book-BBBBBBBBBBBBBBBBBBBBBB", synctoken.Cursor{
		From: "srv-token-1", To: "srv-token-2", After: "/home/book/p0001.vcf",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, Continuation: foreign,
	})
	requireCode(t, err, CodeSyncTokenInvalid)
	// The same value is a valid continuation for the book it was sealed for.
	if _, err := synctoken.OpenCursor("book-BBBBBBBBBBBBBBBBBBBBBB", foreign); err != nil {
		t.Fatalf("foreign continuation does not open for its own book: %v", err)
	}
}

// TestGetContactChangesContinuationIsNeverAToken proves that the two sealed
// kinds cannot be swapped.
func TestGetContactChangesContinuationIsNeverAToken(t *testing.T) {
	client, _, book := pagingFixtureBook(t, 300)
	first, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: mustSeal(t, book.Identifier, "srv-token-1"),
	})
	if err != nil || first.Continuation == "" {
		t.Fatalf("first page = %#v, err = %v", first, err)
	}
	if _, err := synctoken.Open(book.Identifier, first.Continuation); err == nil {
		t.Fatal("a continuation opened as a sync token")
	}
	_, err = client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, SyncToken: first.Continuation,
	})
	requireCode(t, err, CodeSyncTokenInvalid)
	baseline, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{AddressBook: book.Identifier})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := synctoken.OpenCursor(book.Identifier, baseline.SyncToken); err == nil {
		t.Fatal("a sync token opened as a continuation")
	}
	_, err = client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook: book.Identifier, Continuation: baseline.SyncToken,
	})
	requireCode(t, err, CodeSyncTokenInvalid)
}

// TestGetContactChangesRefusesBothTokenAndContinuation proves that a caller
// cannot combine the two kinds of sealed value.
func TestGetContactChangesRefusesBothTokenAndContinuation(t *testing.T) {
	client, _, book := pagingFixtureBook(t, 300)
	_, err := client.GetContactChanges(context.Background(), &GetContactChangesInput{
		AddressBook:  book.Identifier,
		SyncToken:    mustSeal(t, book.Identifier, "srv-token-1"),
		Continuation: mustSealCursor(t, book.Identifier),
	})
	requireCode(t, err, CodeValidation)
}

func mustSeal(t *testing.T, identity, serverToken string) string {
	t.Helper()
	sealed, err := synctoken.Seal(identity, serverToken)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func mustSealCursor(t *testing.T, identity string) string {
	t.Helper()
	cursor, err := synctoken.SealCursor(identity, synctoken.Cursor{
		From: "srv-token-1", To: "srv-token-2", After: "/home/book/p0001.vcf",
	})
	if err != nil {
		t.Fatal(err)
	}
	return cursor
}

func countReports(records []requestRecord) int {
	count := 0
	for _, record := range records {
		if record.method == "REPORT" {
			count++
		}
	}
	return count
}

// flipLastByte changes the last payload character, so the message
// authentication code no longer matches.
func flipLastByte(value string) string {
	last := value[len(value)-1]
	replacement := byte('A')
	if last == 'A' {
		replacement = 'B'
	}
	return value[:len(value)-1] + string(replacement)
}
