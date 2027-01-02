package mcptools

import (
	"context"
	"slices"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
)

type scopedContactsService struct {
	contacts.Service

	books []contacts.AddressBook
	calls []contacts.SearchOptions
}

func (s *scopedContactsService) ListAddressBooks(context.Context) ([]contacts.AddressBook, error) {
	return s.books, nil
}

func (s *scopedContactsService) SearchContacts(_ context.Context, opts contacts.SearchOptions) (contacts.SearchResult, error) {
	s.calls = append(s.calls, opts)
	result := contacts.SearchResult{ScanLimitReached: true, UndecodableCards: 2}
	for _, book := range s.books {
		result.Contacts = append(result.Contacts, contacts.ContactSummary{AddressBook: book.Identifier, UID: "uid", DisplayName: "Name"})
	}
	return result, nil
}

// One call names every allowed book, so the books share one scan budget and no
// book outside the scope is read. A row of another book is still removed.
func TestSearchScopedContactsNamesTheAllowedBooks(t *testing.T) {
	service := &scopedContactsService{books: []contacts.AddressBook{
		{Identifier: "book-AAAAAAAAAAAAAAAAAAAAAA"},
		{Identifier: "book-BBBBBBBBBBBBBBBBBBBBBB"},
		{Identifier: "book-CCCCCCCCCCCCCCCCCCCCCC"},
	}}
	want := []string{service.books[0].Identifier, service.books[2].Identifier}
	scopes := mustScopes(t, "contacts.read="+want[1]+","+want[0])
	result, err := searchScopedContacts(context.Background(), scopes, service, contacts.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatalf("searchScopedContacts() error = %v", err)
	}
	if len(service.calls) != 1 || !slices.Equal(service.calls[0].AddressBooks, want) || service.calls[0].AddressBook != "" {
		t.Fatalf("calls = %+v, want one call for %v", service.calls, want)
	}
	if len(result.Contacts) != 2 || result.Contacts[0].AddressBook != want[0] || result.Contacts[1].AddressBook != want[1] {
		t.Fatalf("contacts = %+v, want one row of each allowed book", result.Contacts)
	}
	if !result.ScanLimitReached || result.UndecodableCards != 2 {
		t.Fatalf("result = %+v, want the flag and the count of the call", result)
	}
}
