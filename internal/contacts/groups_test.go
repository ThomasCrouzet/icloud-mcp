package contacts

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// groupFixture is a bounded synthetic address book that honours UID filters and
// strong ETag preconditions, so group membership resolution is observable.
type groupFixture struct {
	mu      sync.Mutex
	cards   map[string]string
	etags   map[string]string
	records []requestRecord
	next    int
}

func newGroupFixture(cards map[string]string) *groupFixture {
	etags := make(map[string]string, len(cards))
	for path := range cards {
		etags[path] = `"e1"`
	}
	return &groupFixture{cards: cards, etags: etags}
}

func (f *groupFixture) reportUIDs(body string) []string {
	var uids []string
	decoder := xml.NewDecoder(strings.NewReader(body))
	inUIDFilter := false
	for {
		token, err := decoder.Token()
		if err != nil {
			return uids
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "prop-filter" {
				inUIDFilter = false
				for _, attribute := range value.Attr {
					if attribute.Name.Local == "name" && attribute.Value == "UID" {
						inUIDFilter = true
					}
				}
			}
			if value.Name.Local == "text-match" && inUIDFilter {
				var wanted string
				if err := decoder.DecodeElement(&wanted, &value); err == nil {
					uids = append(uids, wanted)
				}
			}
		}
	}
}

func (f *groupFixture) Do(req *http.Request) (*http.Response, error) {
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
	etag := func(path string) string { return f.etags[path] }
	switch {
	case req.Method == "PROPFIND" && req.URL.Path == "/":
		return httpResponse(req, http.StatusMultiStatus, principalXML("/principal/"), nil), nil
	case req.Method == "PROPFIND" && req.URL.Path == "/principal/":
		return httpResponse(req, http.StatusMultiStatus, homesXML("/home/"), nil), nil
	case req.Method == "PROPFIND" && req.URL.Path == "/home/":
		return httpResponse(req, http.StatusMultiStatus, booksXML("/home/book/"), nil), nil
	case req.Method == "REPORT":
		wanted := f.reportUIDs(string(body))
		var rows strings.Builder
		rows.WriteString(`<?xml version="1.0"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">`)
		for path, card := range f.cards {
			if len(wanted) > 0 {
				matches := false
				for _, uid := range wanted {
					if cardHasUID(card, uid) {
						matches = true
						break
					}
				}
				if !matches {
					continue
				}
			}
			rows.WriteString(`<D:response><D:href>` + xmlEscape(path) + `</D:href><D:propstat><D:prop><D:getetag>` +
				xmlEscape(etag(path)) + `</D:getetag><C:address-data>` + xmlEscape(card) +
				`</C:address-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
		}
		rows.WriteString(`</D:multistatus>`)
		return httpResponse(req, http.StatusMultiStatus, rows.String(), nil), nil
	case req.Method == http.MethodGet:
		card, ok := f.cards[req.URL.Path]
		if !ok {
			return httpResponse(req, http.StatusNotFound, "", nil), nil
		}
		return httpResponse(req, http.StatusOK, card, map[string]string{"Content-Type": "text/vcard", "ETag": etag(req.URL.Path)}), nil
	case req.Method == http.MethodPut:
		existing, exists := f.cards[req.URL.Path]
		_ = existing
		if exists {
			if req.Header.Get("If-Match") != etag(req.URL.Path) {
				return httpResponse(req, http.StatusPreconditionFailed, "", nil), nil
			}
		} else if req.Header.Get("If-None-Match") != "*" {
			return httpResponse(req, http.StatusPreconditionFailed, "", nil), nil
		}
		f.next++
		f.cards[req.URL.Path] = string(body)
		f.etags[req.URL.Path] = `"e` + string(rune('0'+f.next%10)) + `"`
		status := http.StatusCreated
		if exists {
			status = http.StatusNoContent
		}
		return httpResponse(req, status, "", nil), nil
	case req.Method == http.MethodDelete:
		if _, exists := f.cards[req.URL.Path]; !exists {
			return httpResponse(req, http.StatusNotFound, "", nil), nil
		}
		if req.Header.Get("If-Match") != etag(req.URL.Path) {
			return httpResponse(req, http.StatusPreconditionFailed, "", nil), nil
		}
		delete(f.cards, req.URL.Path)
		delete(f.etags, req.URL.Path)
		return httpResponse(req, http.StatusNoContent, "", nil), nil
	default:
		return httpResponse(req, http.StatusNotFound, "", nil), nil
	}
}

func cardHasUID(card, uid string) bool {
	return controlledCardUID(card) == uid
}

func controlledCardUID(card string) string {
	for _, line := range strings.Split(card, "\r\n") {
		if strings.HasPrefix(line, "UID:") {
			return strings.TrimPrefix(line, "UID:")
		}
	}
	return ""
}

func (f *groupFixture) card(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cards[path]
}

func (f *groupFixture) recordsFor(method string) []requestRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []requestRecord
	for _, record := range f.records {
		if record.method == method {
			found = append(found, record)
		}
	}
	return found
}

func groupCard(uid, name string, members ...string) string {
	var lines []string
	lines = append(lines,
		"BEGIN:VCARD", "VERSION:3.0", "PRODID:-//synthetic//EN", "UID:"+uid,
		"FN:"+name, "N:"+name+";;;;", appleGroupField+":group")
	for _, member := range members {
		lines = append(lines, appleMemberField+":"+groupMemberValue(member))
	}
	lines = append(lines, "END:VCARD")
	return strings.Join(lines, "\r\n") + "\r\n"
}

// appleGroupCard is a group as Apple's Contacts writes it: N is the bare group name.
func appleGroupCard(uid, name string, members ...string) string {
	lines := []string{"BEGIN:VCARD", "VERSION:3.0", appleGroupField + ":group",
		"PRODID:-//Apple Inc.//Mac OS X 15.0//EN", "N:" + name, "FN:" + name, "UID:" + uid}
	for _, member := range members {
		lines = append(lines, appleMemberField+":"+groupMemberValue(member))
	}
	lines = append(lines, "END:VCARD")
	return strings.Join(lines, "\r\n") + "\r\n"
}

func groupFixtureBook(t *testing.T, fixture *groupFixture) (*Client, AddressBook) {
	t.Helper()
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	return client, book
}

func TestListContactGroupsCountsStoredMembers(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/two.vcf":   v3Card("contact-two", "Contact Two"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one", "contact-gone"),
	})
	client, book := groupFixtureBook(t, fixture)
	list, err := client.ListContactGroups(context.Background(), book.Identifier)
	if err != nil {
		t.Fatalf("ListContactGroups() error = %v", err)
	}
	if list.Count != 1 || len(list.Groups) != 1 {
		t.Fatalf("groups = %#v, want one", list.Groups)
	}
	group := list.Groups[0]
	if group.UID != "group-one" || group.Name != "Synthetic Group" || group.MemberCount != 2 {
		t.Fatalf("group summary = %#v", group)
	}
	if group.ETag != `"e1"` {
		t.Fatalf("group etag = %q", group.ETag)
	}
}

func TestAppleGroupCardWithBareNameReads(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Synthetic Person"),
		"/home/book/group.vcf": appleGroupCard("group-apple", "Synthetic Family", "contact-one"),
	})
	client, book := groupFixtureBook(t, fixture)
	list, err := client.ListContactGroups(context.Background(), book.Identifier)
	if err != nil {
		t.Fatalf("ListContactGroups() error = %v", err)
	}
	if list.Count != 1 || list.Groups[0].UID != "group-apple" || list.Groups[0].Name != "Synthetic Family" || list.Groups[0].MemberCount != 1 {
		t.Fatalf("groups = %#v, want the Apple group", list.Groups)
	}
	result, err := client.SearchContacts(context.Background(), SearchOptions{AddressBook: book.Identifier, Query: "Synthetic", Limit: 10})
	if err != nil {
		t.Fatalf("SearchContacts() error = %v", err)
	}
	if len(result.Contacts) != 1 || result.Contacts[0].UID != "contact-one" {
		t.Fatalf("search = %#v, want the person alone", result.Contacts)
	}
}

func TestAppleGroupCardWithPrefixedKindAndBareNameReads(t *testing.T) {
	group := appleGroupCard("group-prefixed", "Synthetic Family", "contact-one")
	group = strings.Replace(group, "X-ADDRESSBOOKSERVER-KIND:group\r\n", "item1.X-ADDRESSBOOKSERVER-KIND:group\r\n", 1)
	if !strings.Contains(group, "item1.X-ADDRESSBOOKSERVER-KIND:group") {
		t.Fatalf("fixture has no prefixed kind:\n%s", group)
	}
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Synthetic Person"),
		"/home/book/group.vcf": group,
	})
	client, book := groupFixtureBook(t, fixture)
	list, err := client.ListContactGroups(context.Background(), book.Identifier)
	if err != nil {
		t.Fatalf("ListContactGroups() error = %v", err)
	}
	if list.Count != 1 || list.Groups[0].Name != "Synthetic Family" {
		t.Fatalf("groups = %#v, want the prefixed Apple group", list.Groups)
	}
	if _, err := client.GetContactGroup(context.Background(), book.Identifier, "group-prefixed"); err != nil {
		t.Fatalf("GetContactGroup() error = %v", err)
	}
	if _, err := client.GetContact(context.Background(), book.Identifier, "group-prefixed"); err != nil {
		t.Fatalf("GetContact() error = %v", err)
	}
}

func TestAppleGroupCardWithoutBareNameIsRefused(t *testing.T) {
	group := appleGroupCard("group-empty", "Synthetic Family")
	for _, bare := range []string{"N:", "N: "} {
		card := strings.Replace(group, "N:Synthetic Family\r\n", bare+"\r\n", 1)
		fixture := newGroupFixture(map[string]string{"/home/book/group.vcf": card})
		client, book := groupFixtureBook(t, fixture)
		// The list skips and counts the card. An exact read still refuses it.
		list, err := client.ListContactGroups(context.Background(), book.Identifier)
		if err != nil || list.Count != 0 || list.UndecodableCards != 1 {
			t.Fatalf("groups = %#v, error = %v, want no group and 1 undecodable card", list, err)
		}
		_, err = client.GetContactGroup(context.Background(), book.Identifier, "group-empty")
		requireCode(t, err, CodeProtocolError)
	}
}

func TestSearchContactsExcludesGroupCardsByDefault(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Synthetic Person"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Person Group", "contact-one"),
	})
	client, book := groupFixtureBook(t, fixture)
	result, err := client.SearchContacts(context.Background(), SearchOptions{AddressBook: book.Identifier, Query: "Synthetic", Limit: 10})
	if err != nil {
		t.Fatalf("SearchContacts() error = %v", err)
	}
	if len(result.Contacts) != 1 || result.Contacts[0].UID != "contact-one" {
		t.Fatalf("search returned group cards: %#v", result.Contacts)
	}
	withGroups, err := client.SearchContacts(context.Background(), SearchOptions{AddressBook: book.Identifier, Query: "Synthetic", IncludeGroups: true, Limit: 10})
	if err != nil {
		t.Fatalf("SearchContacts(include_groups) error = %v", err)
	}
	found := false
	for _, contact := range withGroups.Contacts {
		if contact.UID == "group-one" && contact.IsGroup {
			found = true
		}
	}
	if !found {
		t.Fatalf("include_groups did not report the group: %#v", withGroups.Contacts)
	}
}

func TestGetContactGroupResolvesMembersAndCountsDangling(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one", "contact-gone"),
	})
	client, book := groupFixtureBook(t, fixture)
	group, err := client.GetContactGroup(context.Background(), book.Identifier, "group-one")
	if err != nil {
		t.Fatalf("GetContactGroup() error = %v", err)
	}
	if group.MemberCount != 2 || len(group.Members) != 1 || group.DanglingMembers != 1 {
		t.Fatalf("group = %#v", group)
	}
	if group.Members[0].UID != "contact-one" || group.Members[0].DisplayName != "Contact One" {
		t.Fatalf("resolved member = %#v", group.Members[0])
	}
	if _, err := client.GetContactGroup(context.Background(), book.Identifier, "contact-one"); err == nil {
		t.Fatal("a non-group contact was read as a group")
	} else {
		requireCode(t, err, CodeValidation)
	}
}

func TestCreateContactGroupRefusesBadMemberUIDs(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf": v3Card("contact-one", "Contact One"),
	})
	client, book := groupFixtureBook(t, fixture)
	for _, members := range [][]string{{"contact-one", ""}, {"contact-missing"}} {
		_, err := client.CreateContactGroup(context.Background(), &CreateContactGroupInput{
			AddressBook: book.Identifier, Name: "Synthetic Group", MemberUIDs: members,
		})
		requireCode(t, err, CodeValidation)
	}
	if puts := fixture.recordsFor(http.MethodPut); len(puts) != 0 {
		t.Fatalf("refused member added %d PUT requests", len(puts))
	}
}

func TestCreateContactGroupWritesKindAndMembers(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf": v3Card("contact-one", "Contact One"),
	})
	client, book := groupFixtureBook(t, fixture)
	result, err := client.CreateContactGroup(context.Background(), &CreateContactGroupInput{
		AddressBook: book.Identifier, Name: "Synthetic Group", MemberUIDs: []string{"contact-one"},
	})
	if err != nil {
		t.Fatalf("CreateContactGroup() error = %v", err)
	}
	if result.UID == "" || result.ETag == "" {
		t.Fatalf("create result = %#v", result)
	}
	body := fixture.recordsFor(http.MethodPut)[0].body
	for _, required := range []string{
		"X-ADDRESSBOOKSERVER-KIND:group",
		"X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:contact-one",
		"FN:Synthetic Group",
	} {
		if !strings.Contains(body, required) {
			t.Fatalf("created group missing %q:\n%s", required, body)
		}
	}
}

func TestUpdateContactGroupAddsAndRemovesMembers(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/two.vcf":   v3Card("contact-two", "Contact Two"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one") + "",
	})
	client, book := groupFixtureBook(t, fixture)
	name := "Renamed Group"
	result, err := client.UpdateContactGroup(context.Background(), &UpdateContactGroupInput{
		AddressBook: book.Identifier, UID: "group-one", Name: &name,
		AddMembers: []string{"contact-two"}, RemoveMembers: []string{"contact-one"},
	})
	if err != nil {
		t.Fatalf("UpdateContactGroup() error = %v", err)
	}
	if result.MemberCount != 1 || result.ETag == "" {
		t.Fatalf("update result = %#v", result)
	}
	body := fixture.recordsFor(http.MethodPut)[0].body
	if !strings.Contains(body, "FN:Renamed Group") {
		t.Fatalf("rename missing:\n%s", body)
	}
	if strings.Contains(body, groupMemberValue("contact-one")) {
		t.Fatalf("removed member kept:\n%s", body)
	}
	if !strings.Contains(body, groupMemberValue("contact-two")) {
		t.Fatalf("added member missing:\n%s", body)
	}
}

func TestUpdateContactGroupKeepsDanglingMember(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one", "contact-deleted"),
	})
	client, book := groupFixtureBook(t, fixture)
	name := "Renamed Group"
	if _, err := client.UpdateContactGroup(context.Background(), &UpdateContactGroupInput{
		AddressBook: book.Identifier, UID: "group-one", Name: &name,
	}); err != nil {
		t.Fatalf("UpdateContactGroup() error = %v", err)
	}
	body := fixture.recordsFor(http.MethodPut)[0].body
	if !strings.Contains(body, groupMemberValue("contact-deleted")) {
		t.Fatalf("dangling member lost:\n%s", body)
	}
}

func TestUpdateContactGroupRefusesUnknownMemberAndNonGroup(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one"),
	})
	client, book := groupFixtureBook(t, fixture)
	_, err := client.UpdateContactGroup(context.Background(), &UpdateContactGroupInput{
		AddressBook: book.Identifier, UID: "group-one", AddMembers: []string{"contact-missing"},
	})
	requireCode(t, err, CodeValidation)
	_, err = client.UpdateContactGroup(context.Background(), &UpdateContactGroupInput{
		AddressBook: book.Identifier, UID: "contact-one", RemoveMembers: []string{"contact-one"},
	})
	requireCode(t, err, CodeValidation)
	if puts := fixture.recordsFor(http.MethodPut); len(puts) != 0 {
		t.Fatalf("refused group updates issued %d PUT requests", len(puts))
	}
}

func TestUpdateContactGroupWithoutFieldsSendsNoWrite(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one"),
	})
	client, book := groupFixtureBook(t, fixture)
	result, err := client.UpdateContactGroup(context.Background(), &UpdateContactGroupInput{
		AddressBook: book.Identifier, UID: "group-one",
	})
	if err != nil {
		t.Fatalf("UpdateContactGroup() error = %v", err)
	}
	if result.ETag == "" || result.MemberCount != 1 || result.Warning == "" {
		t.Fatalf("no-op result = %#v", result)
	}
	if puts := fixture.recordsFor(http.MethodPut); len(puts) != 0 {
		t.Fatalf("no-op group update issued %d PUT requests", len(puts))
	}
}

func TestDeleteContactGroupNeverDeletesMembers(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/one.vcf":   v3Card("contact-one", "Contact One"),
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group", "contact-one"),
	})
	client, book := groupFixtureBook(t, fixture)
	if _, err := client.DeleteContactGroup(context.Background(), &DeleteContactGroupInput{
		AddressBook: book.Identifier, UID: "group-one",
	}); err != nil {
		t.Fatalf("DeleteContactGroup() error = %v", err)
	}
	deletes := fixture.recordsFor(http.MethodDelete)
	if len(deletes) != 1 || deletes[0].path != "/home/book/group.vcf" {
		t.Fatalf("delete requests = %#v, want only the group resource", deletes)
	}
	if fixture.card("/home/book/one.vcf") == "" {
		t.Fatal("the member contact was deleted with its group")
	}
	if _, err := client.DeleteContactGroup(context.Background(), &DeleteContactGroupInput{
		AddressBook: book.Identifier, UID: "contact-one",
	}); err == nil {
		t.Fatal("a non-group contact was deleted as a group")
	} else {
		requireCode(t, err, CodeValidation)
	}
}

func TestDeleteContactGroupDryRunSendsNoDelete(t *testing.T) {
	fixture := newGroupFixture(map[string]string{
		"/home/book/group.vcf": groupCard("group-one", "Synthetic Group"),
	})
	client, book := groupFixtureBook(t, fixture)
	result, err := client.DeleteContactGroup(context.Background(), &DeleteContactGroupInput{
		AddressBook: book.Identifier, UID: "group-one", DryRun: true,
	})
	if err != nil {
		t.Fatalf("DeleteContactGroup(dry run) error = %v", err)
	}
	if !result.DryRun || !result.WouldDelete {
		t.Fatalf("dry-run result = %#v", result)
	}
	if deletes := fixture.recordsFor(http.MethodDelete); len(deletes) != 0 {
		t.Fatalf("dry run issued %d DELETE requests", len(deletes))
	}
}

func TestGroupMemberValidation(t *testing.T) {
	uids := make([]string, maxGroupMembers+1)
	for index := range uids {
		uids[index] = "uid-" + string(rune('a'+index%26)) + string(rune('0'+index/26))
	}
	for name, err := range map[string]error{
		"too many members": validateMemberUIDs("member_uids", uids),
		"empty member":     validateMemberUIDs("member_uids", []string{""}),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := validateMemberUIDs("member_uids", []string{"contact-one", "contact-two"}); err != nil {
		t.Fatalf("valid members rejected: %v", err)
	}
	if err := validateGroupName(""); err == nil {
		t.Fatal("an empty group name was accepted")
	}
	if got := uniqueUIDs([]string{"a", "b", "a"}); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("uniqueUIDs() = %v", got)
	}
}
