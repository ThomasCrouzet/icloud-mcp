package mail

import (
	"context"
	"sort"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/mail/imapadapter"
)

// threadKeys are the two header fields that can name a parent. A search on one
// of them finds a reply whose chain names the identifier.
var threadKeys = []string{"References", "In-Reply-To"}

// GetThread returns the conversation of one message with bounded metadata.
//
// iCloud advertises no THREAD capability and rejects the THREAD command, so the
// thread is built locally with the RFC 5256 references algorithm: the container
// is the first References identifier of the message, and every message whose
// References or In-Reply-To chain names that container or a member belongs to
// the thread. Every server-side match is checked again against the parsed
// headers, so a substring or fold difference cannot add a stranger.
func (s *Client) GetThread(ctx context.Context, input GetThreadInput) (ThreadResult, error) {
	if err := validateIdentity(input.Mailbox, input.UIDValidity, input.UID); err != nil {
		return ThreadResult{}, err
	}
	if input.SentMailbox != "" {
		if err := validateMailbox(input.SentMailbox); err != nil {
			return ThreadResult{}, err
		}
		if input.SentMailbox == input.Mailbox {
			input.SentMailbox = ""
		}
	}
	value, err := s.read(ctx, func(session imapSession) (any, error) {
		return readThread(session, input)
	})
	if err != nil {
		return ThreadResult{}, err
	}
	return value.(ThreadResult), nil
}

// threadMember is one collected message and the mailbox it came from.
type threadMember struct {
	mailbox     string
	uidValidity uint32
	item        imapadapter.Message
	source      bool
}

// threadScanner holds the fixed budget of one thread read. One scanner serves
// every mailbox of the call, so the whole read stays inside a known number of
// protocol commands.
type threadScanner struct {
	session  imapSession
	members  []threadMember
	seenUIDs map[string]bool
	seenIDs  map[string]bool
	queue    []string
	searches int
	expanded int

	truncated     bool
	searchLimited bool
}

func readThread(session imapSession, input GetThreadInput) (ThreadResult, error) {
	result := ThreadResult{
		Mailbox: input.Mailbox, UIDValidity: input.UIDValidity, UID: input.UID,
		Mailboxes: []string{input.Mailbox}, Messages: []ThreadMessage{},
	}
	source, err := fetchThreadItem(session, input.Mailbox, input.UIDValidity, input.UID)
	if err != nil {
		return ThreadResult{}, err
	}
	own := canonicalMessageID(messageIDOf(source))
	result.MessageID = own

	mailboxes := []string{input.Mailbox}
	if input.SentMailbox != "" && input.SentMailbox != input.Mailbox && len(mailboxes) < MaxThreadMailboxes {
		mailboxes = append(mailboxes, input.SentMailbox)
		result.Mailboxes = mailboxes
	}

	scanner := &threadScanner{
		session:  session,
		seenUIDs: make(map[string]bool),
		seenIDs:  make(map[string]bool),
	}
	root := threadRoot(source)
	ancestors := threadAncestors(source)

	for _, mailbox := range mailboxes {
		selected, err := session.Select(mailbox, true)
		if err != nil {
			return ThreadResult{}, err
		}
		if mailbox == input.Mailbox && selected.UIDValidity != input.UIDValidity {
			return ThreadResult{}, newError(CodeConcurrentModification, "mailbox UIDVALIDITY changed; search for the message again")
		}
		if mailbox == input.Mailbox {
			scanner.add(mailbox, selected.UIDValidity, source, true)
		}
		if err := scanner.collect(mailbox, selected.UIDValidity, selected.UIDNext, root, own, ancestors); err != nil {
			return ThreadResult{}, err
		}
	}

	result.Truncated = scanner.truncated
	result.SearchLimited = scanner.searchLimited
	messages := make([]ThreadMessage, 0, len(scanner.members))
	for _, member := range scanner.members {
		messages = append(messages, ThreadMessage{
			MessageSummary: summaryFromProtocol(member.mailbox, member.uidValidity, member.item),
			Source:         member.source,
		})
	}
	sort.SliceStable(messages, func(i, j int) bool {
		if !messages[i].InternalDate.Equal(messages[j].InternalDate) {
			return messages[i].InternalDate.Before(messages[j].InternalDate)
		}
		if messages[i].Mailbox != messages[j].Mailbox {
			return messages[i].Mailbox < messages[j].Mailbox
		}
		return messages[i].UID < messages[j].UID
	})
	if len(messages) > MaxThreadMessages {
		messages = messages[:MaxThreadMessages]
		result.Truncated = true
	}
	result.Messages = messages
	for serializedSize(result) > MaxResultBytes && len(result.Messages) > 0 {
		result.Messages = result.Messages[:len(result.Messages)-1]
		result.Truncated = true
	}
	if len(result.Messages) == 0 {
		return ThreadResult{}, newError(CodePayloadTooLarge, "thread metadata exceeds the result limit")
	}
	return result, nil
}

// collect expands one mailbox. Ancestor identifiers are resolved first, so a
// reply whose parent is in another mailbox is still placed in the thread, then
// the members found so far drive the remaining expansion.
func (s *threadScanner) collect(mailbox string, uidValidity, uidNext uint32, root, own string, ancestors []string) error {
	s.queue = nil
	// Each mailbox gets the full per-mailbox budget.
	s.searches = 0
	s.expanded = 0
	s.seenIDs = make(map[string]bool)
	// A parent lookup adds the ancestor and queues its own identifier. The
	// ancestor identifier is not marked as expanded here, so the root still
	// expands its replies.
	for _, id := range ancestors {
		if err := s.lookupAncestor(mailbox, uidValidity, uidNext, id); err != nil {
			return err
		}
	}
	for _, id := range []string{root, own} {
		if id == "" || s.seenIDs[id] {
			continue
		}
		s.seenIDs[id] = true
		s.queue = append(s.queue, id)
	}
	for len(s.queue) > 0 {
		if s.expanded >= MaxThreadIDs {
			s.truncated = true
			break
		}
		id := s.queue[0]
		s.queue = s.queue[1:]
		s.expanded++
		for _, key := range threadKeys {
			uids, err := s.search(uidNext, key, id)
			if err != nil {
				return err
			}
			if err := s.addMatches(mailbox, uidValidity, uids, key, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// lookupAncestor includes one known ancestor when the mailbox holds it. The
// lookup costs one search and never fails the call.
func (s *threadScanner) lookupAncestor(mailbox string, uidValidity, uidNext uint32, id string) error {
	uids, err := s.search(uidNext, "Message-ID", id)
	if err != nil || len(uids) == 0 {
		return err
	}
	items, err := s.fetch(uids)
	if err != nil {
		return err
	}
	for _, item := range items {
		s.add(mailbox, uidValidity, item, false)
	}
	return nil
}

// search reads matching UIDs in descending windows of ThreadSearchWindow. The
// window count and the search budget bound the command count. A mailbox larger
// than the scanned window sets searchLimited.
func (s *threadScanner) search(uidNext uint32, key, value string) ([]uint32, error) {
	if uidNext <= 1 || value == "" {
		return nil, nil
	}
	high := uidNext - 1
	width := uint32(ThreadSearchWindow)
	var out []uint32
	windows := 0
	for high > 0 && windows < MaxThreadSearchWindows {
		if s.searches >= MaxThreadSearches {
			s.truncated = true
			return out, nil
		}
		low := uint32(1)
		if high >= width {
			low = high - width + 1
		}
		uids, err := s.session.SearchHeader(imapadapter.HeaderSearchRequest{UIDMin: low, UIDMax: high, Key: key, Value: value})
		if err != nil {
			return nil, err
		}
		s.searches++
		windows++
		out = append(out, uids...)
		if low == 1 {
			break
		}
		high = low - 1
	}
	if high > 0 {
		s.searchLimited = true
	}
	return out, nil
}

// addMatches rechecks every server match against the parsed header chain, then
// adds the surviving messages and queues their own identifiers.
func (s *threadScanner) addMatches(mailbox string, uidValidity uint32, uids []uint32, key, id string) error {
	wanted := make([]uint32, 0, len(uids))
	for _, uid := range uids {
		if uid == 0 {
			return &imapadapter.Error{Kind: imapadapter.ErrorProtocol}
		}
		wanted = append(wanted, uid)
	}
	for start := 0; start < len(wanted); start += maxThreadFetchBatch {
		end := start + maxThreadFetchBatch
		if end > len(wanted) {
			end = len(wanted)
		}
		items, err := s.fetch(wanted[start:end])
		if err != nil {
			return err
		}
		for _, item := range items {
			if !chainNames(item, key, id) {
				continue
			}
			s.add(mailbox, uidValidity, item, false)
		}
	}
	return nil
}

// maxThreadFetchBatch keeps one FETCH inside the adapter metadata limit.
const maxThreadFetchBatch = 25

// fetch reads bounded metadata for one batch. A response that carries no UID is
// a protocol failure, not a vanished message.
func (s *threadScanner) fetch(uids []uint32) ([]imapadapter.Message, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	items, err := s.session.FetchMetadata(uids, imapadapter.ProjectionThreadHeaders)
	if err != nil {
		return nil, err
	}
	out := make([]imapadapter.Message, 0, len(items))
	for _, item := range items {
		if item.UID == 0 {
			return nil, &imapadapter.Error{Kind: imapadapter.ErrorProtocol}
		}
		out = append(out, item)
	}
	return out, nil
}

// add records one message once and queues its own identifier for expansion.
func (s *threadScanner) add(mailbox string, uidValidity uint32, item imapadapter.Message, source bool) {
	key := mailbox + "\x00" + itoa(int(item.UID))
	if s.seenUIDs[key] {
		return
	}
	s.seenUIDs[key] = true
	if len(s.members) >= MaxThreadMessages {
		s.truncated = true
		return
	}
	s.members = append(s.members, threadMember{mailbox: mailbox, uidValidity: uidValidity, item: item, source: source})
	id := canonicalMessageID(messageIDOf(item))
	if id == "" || s.seenIDs[id] {
		return
	}
	s.seenIDs[id] = true
	s.queue = append(s.queue, id)
}

// fetchThreadItem examines one mailbox read-only, checks UIDVALIDITY, and reads
// the threading headers of exactly one message.
func fetchThreadItem(session imapSession, mailbox string, uidValidity, uid uint32) (imapadapter.Message, error) {
	selected, err := session.Select(mailbox, true)
	if err != nil {
		return imapadapter.Message{}, err
	}
	if selected.UIDValidity != uidValidity {
		return imapadapter.Message{}, newError(CodeConcurrentModification, "mailbox UIDVALIDITY changed; search for the message again")
	}
	items, err := session.FetchMetadata([]uint32{uid}, imapadapter.ProjectionThreadHeaders)
	if err != nil {
		return imapadapter.Message{}, err
	}
	if len(items) != 1 || items[0].UID != uid {
		return imapadapter.Message{}, &imapadapter.Error{Kind: imapadapter.ErrorNotFound}
	}
	return items[0], nil
}

// messageIDOf returns the stored identifier of one message, preferring the
// parsed header over the envelope.
func messageIDOf(item imapadapter.Message) string {
	if item.Headers.MessageID != "" {
		return item.Headers.MessageID
	}
	return item.Envelope.MessageID
}

// canonicalMessageID normalizes one identifier for comparison. Mail clients
// disagree about the angle brackets, and a comparison must not depend on them.
func canonicalMessageID(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "<")
	value = strings.TrimSuffix(value, ">")
	return strings.ToLower(value)
}

// threadRoot returns the container of a message: the first References
// identifier, else the only In-Reply-To parent, else the message itself.
func threadRoot(item imapadapter.Message) string {
	for _, id := range item.Headers.References {
		if canonical := canonicalMessageID(id); canonical != "" {
			return canonical
		}
	}
	for _, id := range item.Headers.InReplyTo {
		if canonical := canonicalMessageID(id); canonical != "" {
			return canonical
		}
	}
	for _, id := range item.Envelope.InReplyTo {
		if canonical := canonicalMessageID(id); canonical != "" {
			return canonical
		}
	}
	return canonicalMessageID(messageIDOf(item))
}

// threadAncestors returns the nearest known parents of one message, newest
// first. A long chain keeps the two identifiers that are most likely present in
// the mailbox.
func threadAncestors(item imapadapter.Message) []string {
	var out []string
	seen := make(map[string]bool, 2)
	consider := func(value string) {
		canonical := canonicalMessageID(value)
		if canonical == "" || seen[canonical] || len(out) >= maxThreadAncestors {
			return
		}
		seen[canonical] = true
		out = append(out, canonical)
	}
	references := item.Headers.References
	if len(references) == 0 {
		references = item.Envelope.InReplyTo
	}
	for i := len(references) - 1; i >= 0; i-- {
		consider(references[i])
	}
	for _, id := range item.Headers.InReplyTo {
		consider(id)
	}
	return out
}

// maxThreadAncestors bounds the direct parent lookups of one call.
const maxThreadAncestors = 2

// chainNames reports whether one message names the identifier in the field that
// the search used. The check re-applies the server predicate locally.
func chainNames(item imapadapter.Message, key, id string) bool {
	wanted := canonicalMessageID(id)
	if wanted == "" {
		return false
	}
	var values []string
	switch key {
	case "References":
		values = item.Headers.References
	case "In-Reply-To":
		values = append(append([]string(nil), item.Headers.InReplyTo...), item.Envelope.InReplyTo...)
	case "Message-ID":
		values = []string{messageIDOf(item)}
	default:
		return false
	}
	for _, value := range values {
		if canonicalMessageID(value) == wanted {
			return true
		}
	}
	return false
}
