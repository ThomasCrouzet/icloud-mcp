package mail

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/mail/imapadapter"
)

// threadItem builds one synthetic message with the headers a thread reader
// needs.
func threadItem(uid uint32, messageID string, references, inReplyTo []string) imapadapter.Message {
	return imapadapter.Message{
		UID:          uid,
		Envelope:     imapadapter.Envelope{Subject: "subject " + messageID, MessageID: messageID},
		InternalDate: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC).Add(time.Duration(uid) * time.Minute),
		Headers: imapadapter.CuratedHeaders{
			MessageID:  "<" + messageID + ">",
			References: references,
			InReplyTo:  inReplyTo,
		},
	}
}

// threadService builds a service whose one fake session answers the header
// searches from a table keyed by (header, identifier).
func threadService(t *testing.T, fake *fakeIMAP) *Client {
	t.Helper()
	service, err := newService(Config{Address: "sender@icloud.com", Password: "app-password"},
		func(context.Context) (net.Conn, error) { return fakeConn{}, nil }, nil, false, false,
		func(context.Context, net.Conn, string, string) (imapSession, error) { return fake, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// headerTable answers SearchHeader from a map of key+value to UIDs.
type headerTable map[string][]uint32

func (h headerTable) fn(fake *fakeIMAP) func(imapadapter.HeaderSearchRequest) ([]uint32, error) {
	return func(request imapadapter.HeaderSearchRequest) ([]uint32, error) {
		if hits, ok := h[request.Key+" "+request.Value]; ok {
			return hits, nil
		}
		return nil, nil
	}
}

func TestGetThreadReturnsOrderedConversation(t *testing.T) {
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 11},
		metadata: []imapadapter.Message{
			threadItem(2, "root@example.test", nil, nil),
			threadItem(3, "reply@example.test", []string{"<root@example.test>"}, []string{"<root@example.test>"}),
			threadItem(4, "deep@example.test", []string{"<root@example.test>", "<reply@example.test>"}, []string{"<reply@example.test>"}),
		},
	}
	fake.headerFn = headerTable{
		"References root@example.test":   {3, 4},
		"References reply@example.test":  {4},
		"Message-ID root@example.test":   {2},
		"In-Reply-To root@example.test":  {3},
		"In-Reply-To reply@example.test": {4},
	}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 3})
	if err != nil {
		t.Fatalf("get_thread: %v", err)
	}
	if len(result.Messages) != 3 {
		t.Fatalf("thread messages = %d, want 3: %+v", len(result.Messages), result.Messages)
	}
	order := []uint32{2, 3, 4}
	for index, want := range order {
		if result.Messages[index].UID != want {
			t.Fatalf("message %d UID = %d, want %d", index, result.Messages[index].UID, want)
		}
	}
	if !result.Messages[1].Source {
		t.Fatal("requested message is not marked as the source")
	}
	if result.MessageID != "reply@example.test" {
		t.Fatalf("thread messageId = %q", result.MessageID)
	}
	if len(result.Mailboxes) != 1 || result.Mailboxes[0] != "INBOX" {
		t.Fatalf("thread mailboxes = %v", result.Mailboxes)
	}
	if result.Truncated {
		t.Fatal("a complete thread reported truncation")
	}
}

func TestGetThreadReadsTheSentMailbox(t *testing.T) {
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 12},
		metadata: []imapadapter.Message{
			threadItem(2, "root@example.test", nil, nil),
			threadItem(10, "answer@example.test", []string{"<root@example.test>"}, []string{"<root@example.test>"}),
		},
	}
	fake.headerFn = headerTable{
		"References root@example.test": {10},
	}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{
		Mailbox: "INBOX", UIDValidity: 9, UID: 2, SentMailbox: "Sent",
	})
	if err != nil {
		t.Fatalf("get_thread: %v", err)
	}
	if len(result.Mailboxes) != 2 || result.Mailboxes[1] != "Sent" {
		t.Fatalf("thread mailboxes = %v", result.Mailboxes)
	}
	mailboxes := map[string]bool{}
	for _, message := range result.Messages {
		mailboxes[message.Mailbox] = true
	}
	if !mailboxes["INBOX"] || !mailboxes["Sent"] {
		t.Fatalf("thread did not read both mailboxes: %+v", result.Messages)
	}
}

func TestGetThreadWithoutReferencesUsesTheMessageItself(t *testing.T) {
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 6},
		metadata: []imapadapter.Message{
			threadItem(2, "alone@example.test", nil, nil),
			threadItem(3, "child@example.test", []string{"<alone@example.test>"}, []string{"<alone@example.test>"}),
		},
	}
	fake.headerFn = headerTable{
		"References alone@example.test":  {3},
		"In-Reply-To alone@example.test": {3},
	}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2})
	if err != nil {
		t.Fatalf("get_thread: %v", err)
	}
	if len(result.Messages) != 2 || result.Messages[1].UID != 3 {
		t.Fatalf("thread without references = %+v", result.Messages)
	}
}

func TestGetThreadIgnoresBrokenReferences(t *testing.T) {
	broken := threadItem(2, "broken@example.test", nil, nil)
	broken.Headers.References = []string{"", "<not a msg id>", "<>"}
	broken.Headers.InReplyTo = []string{"no-at-sign"}
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 6},
		metadata: []imapadapter.Message{
			broken,
			threadItem(3, "child@example.test", []string{"<broken@example.test>"}, []string{"<broken@example.test>"}),
		},
	}
	fake.headerFn = headerTable{
		"References broken@example.test": {3},
	}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2})
	if err != nil {
		t.Fatalf("get_thread with broken references: %v", err)
	}
	if len(result.Messages) != 2 {
		t.Fatalf("thread with broken references = %+v", result.Messages)
	}
}

func TestGetThreadStopsOnCyclicReferences(t *testing.T) {
	first := threadItem(2, "a@example.test", []string{"<b@example.test>"}, []string{"<b@example.test>"})
	second := threadItem(3, "b@example.test", []string{"<a@example.test>"}, []string{"<a@example.test>"})
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 6},
		metadata: []imapadapter.Message{first, second},
	}
	fake.headerFn = headerTable{
		"References a@example.test":  {3},
		"References b@example.test":  {2},
		"In-Reply-To a@example.test": {3},
		"In-Reply-To b@example.test": {2},
	}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2})
	if err != nil {
		t.Fatalf("get_thread with a cycle: %v", err)
	}
	if len(result.Messages) != 2 {
		t.Fatalf("cyclic thread = %+v", result.Messages)
	}
	if calls := len(fake.searches); calls > MaxThreadSearches+maxThreadAncestors {
		t.Fatalf("cyclic thread sent %d header searches", calls)
	}
}

func TestGetThreadCapsMessagesAndSearches(t *testing.T) {
	metadata := []imapadapter.Message{
		threadItem(2, "source@example.test", []string{"<root@example.test>"}, []string{"<root@example.test>"}),
	}
	var hits []uint32
	for index := 1; index <= MaxThreadMessages+10; index++ {
		uid := uint32(index + 2)
		metadata = append(metadata, threadItem(uid, "member"+itoa(index)+"@example.test",
			[]string{"<root@example.test>"}, []string{"<root@example.test>"}))
		hits = append(hits, uid)
	}
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: uint32(len(hits) + 5)},
		metadata: metadata,
	}
	fake.headerFn = headerTable{"References root@example.test": hits}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2})
	if err != nil {
		t.Fatalf("get_thread over the limits: %v", err)
	}
	if len(result.Messages) != MaxThreadMessages {
		t.Fatalf("capped thread = %d messages, want %d", len(result.Messages), MaxThreadMessages)
	}
	if !result.Truncated {
		t.Fatal("a capped thread did not report truncation")
	}
	if calls := len(fake.searches); calls > MaxThreadSearches+maxThreadAncestors {
		t.Fatalf("thread sent %d header searches, budget is %d", calls, MaxThreadSearches)
	}
}

func TestGetThreadReportsAScanLimit(t *testing.T) {
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: uint32(MaxThreadSearchWindows*ThreadSearchWindow + 100)},
		metadata: []imapadapter.Message{threadItem(2, "root@example.test", nil, nil)},
	}
	fake.headerFn = headerTable{}.fn(fake)
	service := threadService(t, fake)
	result, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2})
	if err != nil {
		t.Fatalf("get_thread: %v", err)
	}
	if !result.SearchLimited {
		t.Fatal("a partial UID scan did not report searchLimited")
	}
}

func TestGetThreadRejectsAChangedUIDValidity(t *testing.T) {
	fake := &fakeIMAP{selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 3},
		metadata: []imapadapter.Message{threadItem(2, "root@example.test", nil, nil)}}
	service := threadService(t, fake)
	_, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 7, UID: 2})
	if code := errorCode(t, err); code != CodeConcurrentModification {
		t.Fatalf("code = %s, want concurrent_modification", code)
	}
	if !strings.Contains(err.Error(), "UIDVALIDITY") {
		t.Fatalf("error does not name the identity: %v", err)
	}
}

func TestGetThreadRejectsAnUnknownMessage(t *testing.T) {
	fake := &fakeIMAP{selected: imapadapter.SelectedMailbox{UIDValidity: 9, UIDNext: 3},
		metadata: []imapadapter.Message{threadItem(4, "other@example.test", nil, nil)}}
	service := threadService(t, fake)
	if _, err := service.GetThread(context.Background(), GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2}); errorCode(t, err) != CodeNotFound {
		t.Fatalf("missing message code = %v", err)
	}
}

func TestGetThreadValidatesInput(t *testing.T) {
	service := threadService(t, &fakeIMAP{})
	for _, test := range []struct {
		name  string
		input GetThreadInput
	}{
		{"empty mailbox", GetThreadInput{UIDValidity: 9, UID: 2}},
		{"zero uid validity", GetThreadInput{Mailbox: "INBOX", UID: 2}},
		{"zero uid", GetThreadInput{Mailbox: "INBOX", UIDValidity: 9}},
		{"control in sent mailbox", GetThreadInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2, SentMailbox: "S\x01ent"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.GetThread(context.Background(), test.input); errorCode(t, err) != CodeValidation {
				t.Fatalf("code = %v, want validation", err)
			}
		})
	}
}

func TestThreadRootAndAncestors(t *testing.T) {
	item := imapadapter.Message{Headers: imapadapter.CuratedHeaders{
		MessageID:  "<self@example.test>",
		References: []string{"<root@example.test>", "<parent@example.test>"},
		InReplyTo:  []string{"<parent@example.test>"},
	}}
	if got := threadRoot(item); got != "root@example.test" {
		t.Fatalf("thread root = %q", got)
	}
	ancestors := threadAncestors(item)
	if len(ancestors) != maxThreadAncestors || ancestors[0] != "parent@example.test" {
		t.Fatalf("thread ancestors = %v", ancestors)
	}
	bare := imapadapter.Message{Envelope: imapadapter.Envelope{InReplyTo: []string{"parent@example.test"}},
		Headers: imapadapter.CuratedHeaders{MessageID: "<self@example.test>"}}
	if got := threadRoot(bare); got != "parent@example.test" {
		t.Fatalf("envelope parent root = %q", got)
	}
	alone := imapadapter.Message{Headers: imapadapter.CuratedHeaders{MessageID: "<self@example.test>"}}
	if got := threadRoot(alone); got != "self@example.test" {
		t.Fatalf("own root = %q", got)
	}
}
