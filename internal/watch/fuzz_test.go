package watch

import (
	"strings"
	"testing"
)

// FuzzWatchParseURI feeds caller URIs to the parser. A success must hold a
// known kind and a bounded identifier without control characters, and its
// canonical URI must parse back to the same resource.
func FuzzWatchParseURI(f *testing.F) {
	for _, seed := range []string{
		"icloud://calendar/1234/calendars/home/",
		"icloud://calendar//1234/calendars/home/",
		"icloud://calendar/%2F1234%2Fcalendars%2Fhome%2F",
		"icloud://mail/INBOX",
		"icloud://mail/Archive/2026",
		"icloud://mail/Sent%20Items",
		"icloud://contacts/Default",
		"icloud://reminders/x",
		"icloud://mail/",
		"icloud:///INBOX",
		"icloud://mail/INBOX?x=1",
		"icloud://mail/INBOX#frag",
		"icloud://mail@host/INBOX",
		"icloud://mail/IN%00BOX",
		"icloud://mail/" + strings.Repeat("a", maxIdentifierBytes+1),
		"icloud://mail/100%25",
		"icloud://mail/a%3A%2F%2Fb",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, uri string) {
		resource, err := ParseURI(uri)
		if err != nil {
			if resource != (Resource{}) {
				t.Fatalf("ParseURI(%q) returned %+v with error %v", uri, resource, err)
			}
			return
		}
		switch resource.Kind {
		case KindCalendar, KindMail, KindContacts:
		default:
			t.Fatalf("ParseURI(%q) kind = %q", uri, resource.Kind)
		}
		if resource.ID == "" || len(resource.ID) > maxIdentifierBytes {
			t.Fatalf("ParseURI(%q) identifier has %d bytes", uri, len(resource.ID))
		}
		for _, r := range resource.ID {
			if r < 0x20 || r == 0x7f {
				t.Fatalf("ParseURI(%q) identifier holds control character %U", uri, r)
			}
		}
		canonical := resource.URI()
		again, err := ParseURI(canonical)
		if err != nil {
			t.Fatalf("canonical URI %q of %q does not parse: %v", canonical, uri, err)
		}
		if again != resource {
			t.Fatalf("canonical URI %q of %q parses to %+v, want %+v", canonical, uri, again, resource)
		}
	})
}
