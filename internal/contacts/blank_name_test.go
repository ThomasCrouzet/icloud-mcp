package contacts

import (
	"context"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/emersion/go-vcard"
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
		for index, data := range cards {
			matched := len(filters) == 0
			for _, line := range strings.Split(data, "\r\n") {
				name, value, _ := strings.Cut(line, ":")
				for _, filter := range filters {
					matched = matched || name == filter[1] &&
						strings.Contains(strings.ToLower(value), strings.ToLower(html.UnescapeString(filter[2])))
				}
			}
			if matched {
				rows.WriteString(syncAddressDataRow("/home/book/"+string(rune('a'+index))+".vcf", `"e1"`, data))
			}
		}
		return discoveryDoer(`<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">` + rows.String() + `</D:multistatus>`)(req)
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
	book := discoveredBook(t, client)
	for query, want := range map[string]string{
		"Avery Example": "blank", "avery  example": "", "avery exam": "blank", "Example": "blank,same-family",
		"Avery": "blank", "Casey Sample": "named", "Avery Sample": "",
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
