package contacts

import (
	"context"
	"strings"
	"testing"
)

// The MCP scenarios in internal/mcptools cover the skip itself. Their peer
// always sends complete rows, so these cases keep the failures that it cannot
// produce. A card that does not decode must not hide a resource error on the
// same row: an invalid ETag, a failed status, a resource outside the book, or a
// card above its byte limit.
func TestUndecodableCardDoesNotHideResourceErrors(t *testing.T) {
	row := func(href, etag, status, card string) string {
		return `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><D:response><D:href>` + href +
			`</D:href><D:propstat><D:prop><D:getetag>` + etag + `</D:getetag><C:address-data>` + xmlEscape(card) +
			`</C:address-data></D:prop><D:status>` + status + `</D:status></D:propstat></D:response></D:multistatus>`
	}
	const href, etag, ok = "/home/book/bad.vcf", `"e1"`, "HTTP/1.1 200 OK"
	manyProperties := v3Card("hidden", "Hidden Person", strings.Repeat("NOTE:x\r\n", maxCardProperties)+"NOTE:x")
	for _, test := range []struct {
		name, body string
		code       Code
	}{
		{"skipped", row(href, etag, ok, undecodableCard), ""},
		{"above the property limit", row(href, etag, ok, manyProperties), ""},
		{"invalid ETag", row(href, `W/"e1"`, ok, undecodableCard), CodeProtocolError},
		{"failed status", row(href, etag, "HTTP/1.1 500 Internal Server Error", undecodableCard), CodePartialFailure},
		{"outside the book", row("/home/other/bad.vcf", etag, ok, undecodableCard), CodeProtocolError},
		{"above the byte limit", row(href, etag, ok, undecodableCard+strings.Repeat("x", maxCardBytes)), CodePayloadTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := NewClient(discoveryDoer(test.body), "https://contacts.icloud.com/", allowContactsHost)
			book := discoveredBook(t, client)
			search, searchErr := client.SearchContacts(context.Background(), SearchOptions{AddressBook: book.Identifier, Limit: 10})
			groups, groupsErr := client.ListContactGroups(context.Background(), book.Identifier)
			if test.code != "" {
				requireCode(t, searchErr, test.code)
				requireCode(t, groupsErr, test.code)
				return
			}
			if searchErr != nil || groupsErr != nil {
				t.Fatalf("search error = %v, groups error = %v", searchErr, groupsErr)
			}
			if len(search.Contacts) != 0 || search.UndecodableCards != 1 || search.ScannedCards != 1 || search.UsedBytes == 0 {
				t.Errorf("search = %#v", search)
			}
			if groups.Count != 0 || groups.UndecodableCards != 1 {
				t.Errorf("groups = %#v", groups)
			}
			requireNoUndecodableContent(t, []any{search, groups})
		})
	}
}
