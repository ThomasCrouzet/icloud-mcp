package contacts

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-vcard"
	"golang.org/x/time/rate"
)

func blankNameCard(uid, name string, extra ...string) string {
	lines := append([]string{"BEGIN:VCARD", "VERSION:3.0", "UID:" + uid, "N:" + name, "FN:"}, extra...)
	return strings.Join(append(lines, "END:VCARD"), "\r\n") + "\r\n"
}

// A card with a blank FN takes its display name from N, then ORG, then the
// first email, then the first phone. An FN with text always wins.
func TestBlankFormattedNameDisplayFallback(t *testing.T) {
	for _, test := range []struct{ name, card, want string }{
		{"structured name", blankNameCard("u", "Example;Avery;Q;Dr;Jr", "ORG:Sample Works"), "Dr Avery Q Example Jr"},
		{"escaped separators", blankNameCard("u", `Exam\;ple\, Two;Avery;;;`), "Avery Exam;ple, Two"},
		{"organization", blankNameCard("u", ";;;;", `ORG:Sample\; Works;Unit`, "EMAIL:a@example.invalid"), "Sample; Works"},
		{"email", blankNameCard("u", ";;;;", "ORG:;Unit", "EMAIL:", "EMAIL:a@example.invalid", "TEL:555 0101"), "a@example.invalid"},
		{"phone", blankNameCard("u", ";;;;", "TEL:555 0101"), "555 0101"},
		{"nothing", blankNameCard("u", ";;;;", "NOTE:x"), ""},
		{"spaces only", strings.Replace(blankNameCard("u", "Example;Avery;;;"), "FN:", "FN:  ", 1), "Avery Example"},
		{"bare group name", blankNameCard("u", "Sample Group", "X-ADDRESSBOOKSERVER-KIND:group"), "Sample Group"},
		{"version 4.0", "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:u\r\nFN:\r\nN:Example;Avery;;;\r\nEND:VCARD\r\n", "Avery Example"},
		{"FN with text", v3Card("u", "Sample Name", "ORG:Other"), "Sample Name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			card, _, raw, err := decodeRawCard([]byte(test.card))
			if err != nil {
				t.Fatal(err)
			}
			if got := cardSummary(newCardView(card, raw), "book", "").DisplayName; got != test.want {
				t.Errorf("display name = %q, want %q", got, test.want)
			}
		})
	}
}

var textFilter = regexp.MustCompile(`<C:prop-filter name="([A-Z]+)"><C:text-match[^>]*>([^<]*)</C:text-match>`)

// filteringDoer applies each any-of text predicate to the property value, so a
// predicate that the client does not send excludes the card.
func filteringDoer(cards ...string) doerFunc {
	return filteringBooksDoer(map[string][]string{"/home/book/": cards})
}

func filteringBooksDoer(books map[string][]string) doerFunc {
	return func(req *http.Request) (*http.Response, error) {
		if req.Method != "REPORT" {
			return discoveryDoer("")(req)
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		filters := textFilter.FindAllStringSubmatch(string(body), -1)
		var rows strings.Builder
		for index, data := range books[req.URL.Path] {
			matched := len(filters) == 0
			for _, line := range strings.Split(data, "\r\n") {
				name, value, _ := strings.Cut(line, ":")
				for _, filter := range filters {
					matched = matched || name == filter[1] &&
						strings.Contains(strings.ToLower(value), strings.ToLower(html.UnescapeString(filter[2])))
				}
			}
			if matched {
				rows.WriteString(syncAddressDataRow(fmt.Sprintf("%sc%04d.vcf", req.URL.Path, index), `"e1"`, data))
			}
		}
		return httpResponse(req, http.StatusMultiStatus, `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">`+rows.String()+`</D:multistatus>`, nil), nil
	}
}

// N holds "Family;Given", so a full name in spoken order matches neither the
// blank FN nor N as one text. The search must still find the card.
func TestSearchFindsBlankFormattedNameByFullName(t *testing.T) {
	client := NewClient(filteringDoer(
		blankNameCard("blank", "Example;Avery;;;"),
		blankNameCard("same-family", "Example;Blake;;;"),
		v3Card("named", "Casey Sample"),
	), "https://contacts.icloud.com/", allowContactsHost)
	client.readLimit = rate.NewLimiter(rate.Inf, 1)
	book := discoveredBook(t, client)
	for query, want := range map[string]string{
		"Avery Example": "blank", "avery  example": "", "avery exam": "blank", "Example": "blank,same-family",
		"Avery": "blank", "Casey Sample": "named", "Avery Sample": "", "Avery ": "blank", " Example": "blank,same-family",
	} {
		result, err := client.SearchContacts(context.Background(), SearchOptions{AddressBook: book.Identifier, Query: query, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var uids []string
		for _, contact := range result.Contacts {
			uids = append(uids, contact.UID)
		}
		if got := strings.Join(uids, ","); got != want || result.UndecodableCards != 0 {
			t.Errorf("query %q = %q (undecodable %d), want %q", query, got, result.UndecodableCards, want)
		}
	}
}

// An update never sends a blank FN. It writes the name from the patched N or
// ORG, keeps the other properties, and refuses a card that has neither.
func TestUpdateFillsBlankFormattedName(t *testing.T) {
	text := func(value string) *string { return &value }
	for _, test := range []struct {
		name, card string
		patch      ContactPatch
		wantFN     string
	}{
		{"other field", blankNameCard("u", "Example;Avery;;;"), ContactPatch{Notes: text("changed")}, "Avery Example"},
		{"new structured name", blankNameCard("u", "Example;Avery;;;"), ContactPatch{Name: &StructuredName{GivenName: "Blake"}}, "Blake"},
		{"organization", blankNameCard("u", ";;;;", `ORG:Sample\, Works`), ContactPatch{Notes: text("changed")}, "Sample, Works"},
		{"new organization", blankNameCard("u", ";;;;", "ORG:Old"), ContactPatch{Organization: text("New Works")}, "New Works"},
		{"caller display name", blankNameCard("u", ";;;;"), ContactPatch{DisplayName: text("Chosen")}, "Chosen"},
		{"cleared display name", blankNameCard("u", ";;;;", "ORG:Sample Works"), ContactPatch{DisplayName: text("")}, "Sample Works"},
		{"spaces as display name", blankNameCard("u", `Exam\;ple;Avery;;;`), ContactPatch{DisplayName: text(" ")}, "Avery Exam;ple"},
		{"cleared FN with text", v3Card("u", "Sample Name", "ORG:Other"), ContactPatch{DisplayName: text(""), Name: &StructuredName{GivenName: "Blake"}}, "Blake"},
		{"organization removed", blankNameCard("u", ";;;;", "ORG:Old"), ContactPatch{Organization: text("")}, ""},
		{"no name", blankNameCard("u", ";;;;", "TEL:555 0101"), ContactPatch{Notes: text("changed")}, ""},
		{"name removed", blankNameCard("u", "Example;Avery;;;"), ContactPatch{Name: &StructuredName{}}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := strings.Replace(test.card, "END:VCARD", "X-CUSTOM;X-P=1:kept\r\nEND:VCARD", 1)
			card, _, raw, err := decodeRawCard([]byte(data))
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := encodePatchedCard(raw, card, test.patch, 0)
			if test.wantFN == "" {
				requireCode(t, err, CodeValidation)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			updated, _, _, err := decodeRawCard(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if got := updated.Value(vcard.FieldFormattedName); got != test.wantFN {
				t.Errorf("FN = %q, want %q", got, test.wantFN)
			}
			if !strings.Contains(string(encoded), "X-CUSTOM;X-P=1:kept\r\n") {
				t.Errorf("unmodeled property lost:\n%s", encoded)
			}
		})
	}
}

// A group update never sends a blank name.
func TestRenderGroupCardRefusesBlankName(t *testing.T) {
	_, err := renderGroupCard("group", " ", nil, nil)
	requireCode(t, err, CodeValidation)
}

// A group update stores a name from N or ORG. An email only names a group in a
// read, so the update is refused until the caller gives a name.
func TestGroupUpdateDoesNotStoreAnEmailAsItsName(t *testing.T) {
	card := blankNameCard("group-empty", ";;;;", "EMAIL:a@example.invalid", "X-ADDRESSBOOKSERVER-KIND:group",
		"X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:gone")
	fixture := newGroupFixture(map[string]string{"/home/book/group.vcf": card})
	client, book := groupFixtureBook(t, fixture)
	update := UpdateContactGroupInput{AddressBook: book.Identifier, UID: "group-empty", RemoveMembers: []string{"gone"}}
	_, err := client.UpdateContactGroup(context.Background(), &update)
	requireCode(t, err, CodeValidation)
	name := "Chosen Group"
	update.Name = &name
	if _, err := client.UpdateContactGroup(context.Background(), &update); err != nil {
		t.Fatal(err)
	}
}

// Many cards can hold the longest word of a full name. They must not displace a
// card that matches the complete query, in this book or in a later one, and must
// not turn the search into an error. The flag reports that a card with a blank
// FN can be missing.
func TestNameWordDoesNotDisplaceTheCompleteQuery(t *testing.T) {
	named := func(uid, given string, extra ...string) string {
		return strings.Replace(blankNameCard(uid, "Smith;"+given+";;;", extra...), "FN:", "FN:"+given+" Smith", 1)
	}
	family := make([]string, 0, maxCardsScanned+1)
	for index := range maxCardsScanned + 1 {
		family = append(family, named(fmt.Sprintf("u%d", index), "Ann"))
	}
	wanted, blank := named("wanted", "Jo"), blankNameCard("blank", "Smith;Jo;;;")
	tooLarge := named("large", "Ann", "NOTE:"+strings.Repeat("x", maxCardBytes))
	for _, test := range []struct {
		name         string
		first, later []string
		bytes        int64
		want         string
		limited      bool
	}{
		{"within the budget", family[:5], []string{wanted, blank}, maxReportBytes, "blank,wanted", false},
		{"card budget", append(family[:maxCardsScanned:maxCardsScanned], wanted), nil, maxReportBytes, "wanted", true},
		{"card budget before a later book", family[:maxCardsScanned], []string{wanted}, maxReportBytes, "wanted", true},
		{"byte budget before a later book", family[:50], []string{wanted}, 4096, "wanted", true},
		{"one card above its limit", []string{tooLarge}, []string{wanted}, maxReportBytes, "wanted", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := NewClient(filteringBooksDoer(map[string][]string{"/home/book/": test.first, "/home/later/": test.later}),
				"https://contacts.icloud.com/", allowContactsHost)
			discoveredBook(t, client)
			later := client.state.books[0]
			later.url = later.url.ResolveReference(&url.URL{Path: "/home/later/"})
			result, err := client.searchBooks(context.Background(), []bookRecord{client.state.books[0], later},
				SearchOptions{Query: "Jo Smith", Limit: 10}, maxCardsScanned, test.bytes)
			if err != nil {
				t.Fatal(err)
			}
			var uids []string
			for _, contact := range result.Contacts {
				uids = append(uids, contact.UID)
			}
			if got := strings.Join(uids, ","); got != test.want || result.ScanLimitReached != test.limited {
				t.Errorf("contacts = %q, limited = %t, want %q, %t", got, result.ScanLimitReached, test.want, test.limited)
			}
		})
	}
}

// The name word query can return a card that the complete query returned. The
// card, and a card that does not decode, count once.
func TestNameWordCountsEachCardOnce(t *testing.T) {
	bad := strings.Replace(blankNameCard("bad", "Example;Avery"), "FN:", "FN:Avery Example", 1)
	client := NewClient(filteringDoer(bad, strings.Replace(blankNameCard("good", "Example;Avery;;;"), "FN:", "FN:Avery Example", 1)),
		"https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	result, err := client.SearchContacts(context.Background(), SearchOptions{AddressBook: book.Identifier, Query: "Avery Example", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Contacts) != 1 || result.UndecodableCards != 1 || result.ScannedCards != 2 {
		t.Errorf("result = %+v, want 1 contact, 1 undecodable card and 2 scanned cards", result)
	}
}

// A failure of the name word query keeps the result of the complete query and
// sets the flag. The query is not sent after the complete query reached a limit.
// Only the end of the call itself fails the search.
func TestNameWordResponseFailures(t *testing.T) {
	wanted := strings.Replace(blankNameCard("wanted", "Example;Avery;;;"), "FN:", "FN:Avery Example", 1)
	incomplete := `<D:multistatus xmlns:D="DAV:"><D:response><D:href>/home/book/</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response></D:multistatus>`
	tooMany := `<D:error xmlns:D="DAV:"><D:number-of-matches-within-limits/></D:error>`
	for _, test := range []struct {
		name        string
		status      int
		body        string
		cards       int
		hang        bool
		callerEnds  bool
		wantReports int
	}{
		{name: "incomplete row", status: http.StatusMultiStatus, body: incomplete, cards: maxCardsScanned, wantReports: 2},
		{name: "too many matches", status: http.StatusForbidden, body: tooMany, cards: maxCardsScanned, wantReports: 2},
		{name: "refused", status: http.StatusUnauthorized, cards: maxCardsScanned, wantReports: 2},
		{name: "malformed", status: http.StatusMultiStatus, body: "<", cards: maxCardsScanned, wantReports: 2},
		{name: "no answer", cards: maxCardsScanned, hang: true, wantReports: 2},
		{name: "caller ends", cards: maxCardsScanned, hang: true, callerEnds: true, wantReports: 2},
		{name: "not sent", status: http.StatusUnauthorized, cards: 1, wantReports: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			base := filteringDoer(wanted, strings.Replace(wanted, "UID:wanted", "UID:wanted-2", 1))
			reports := 0
			client := NewClient(doerFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == "REPORT" {
					if reports++; reports > 1 {
						if test.callerEnds {
							cancel()
						}
						if test.hang {
							<-req.Context().Done()
							return nil, req.Context().Err()
						}
						return httpResponse(req, test.status, test.body, nil), nil
					}
				}
				return base(req)
			}), "https://contacts.icloud.com/", allowContactsHost)
			discoveredBook(t, client)
			result, err := client.searchBooks(ctx, client.state.books,
				SearchOptions{Query: "Avery Example", Limit: 10}, test.cards, maxReportBytes)
			if reports != test.wantReports {
				t.Errorf("REPORT requests = %d, want %d", reports, test.wantReports)
			}
			if test.callerEnds {
				requireCode(t, err, CodeTimeout)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ctx.Err() != nil {
				t.Error("the name word query used the complete time of the call")
			}
			if len(result.Contacts) != min(test.cards, 2) || !result.ScanLimitReached {
				t.Errorf("result = %+v, want the cards of the complete query with the flag", result)
			}
		})
	}
}

// Nil selects every book. An empty list selects none, so an empty scope never
// reads a book.
func TestSearchWithAnEmptyBookListReadsNothing(t *testing.T) {
	client := NewClient(filteringDoer(v3Card("named", "Casey Sample")), "https://contacts.icloud.com/", allowContactsHost)
	for count, books := range [][]string{{}, nil} {
		result, err := client.SearchContacts(context.Background(), SearchOptions{AddressBooks: books, Query: "Casey", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Contacts) != count {
			t.Errorf("AddressBooks %#v returned %d contacts, want %d", books, len(result.Contacts), count)
		}
	}
}

// A change row without address-data takes its name from the fetched card, by
// multiget or by GET, with the same fallback for a blank FN.
func TestHydratedChangeDerivesBlankFormattedName(t *testing.T) {
	for _, mode := range []multigetMode{multigetServes, multigetRefuses} {
		t.Run(string(mode), func(t *testing.T) {
			fixture := newMultigetFixture(2, mode)
			for path := range fixture.cards {
				fixture.cards[path] = blankNameCard("uid", "Example;Avery;;;")
			}
			changes := fixture.mustRead(t)
			if len(changes.Changes) != 2 {
				t.Fatalf("changes = %#v", changes)
			}
			for _, change := range changes.Changes {
				if change.DisplayName != "Avery Example" {
					t.Errorf("display name = %q", change.DisplayName)
				}
			}
		})
	}
}
