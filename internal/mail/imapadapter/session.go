package imapadapter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/charset"
	msgmail "github.com/emersion/go-message/mail"
)

const (
	maxMetadataString   = 4 * 1024
	maxAddresses        = 100
	maxParts            = 200
	maxDepth            = 20
	maxHeaderBytes      = 64 * 1024
	maxWireBodyBytes    = 512 * 1024
	maxMailboxResponses = 201
	maxMetadataMessages = 50
	maxSearchWindowUIDs = 5000
)

// Session is one fresh authenticated IMAP connection.
type Session struct {
	client        *imapclient.Client
	conn          net.Conn
	guard         *guardedConn
	store         storeObservation
	ctx           context.Context
	caps          Capabilities
	done          chan struct{}
	once          sync.Once
	authenticated bool
	bounded       bool
	// changes reports that the server sent unilateral mailbox data. It is nil
	// unless a watch session asked for it, and it holds at most one pending
	// signal so a burst of events coalesces.
	changes chan struct{}
}

// NewSession authenticates with the LOGIN form that last succeeded for the
// address, the local part by default. After an authentication rejection it
// tries the other form once and remembers the form that succeeds. iCloud
// often rejects the local part with an uncoded NO while accepting the full
// email address with the same app-specific password.
func NewSession(ctx context.Context, conn net.Conn, address, password string) (*Session, error) {
	return newSession(ctx, conn, address, password, false)
}

// newSession is the one authentication path. watch installs the unilateral
// data observer that IdleWatch reads; every other caller gets none, so a tool
// call allocates no channel it never reads.
func newSession(ctx context.Context, conn net.Conn, address, password string, watch bool) (*Session, error) {
	deadline, bounded := ctx.Deadline()
	clamped := &deadlineConn{Conn: conn, deadline: deadline}
	if bounded {
		if err := clamped.SetDeadline(deadline); err != nil {
			_ = conn.Close()
			return nil, classify(err, false)
		}
	}
	guarded := newGuardedConn(clamped)
	options := &imapclient.Options{
		WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader},
	}
	var changes chan struct{}
	if watch {
		changes = make(chan struct{}, 1)
		options.UnilateralDataHandler = &imapclient.UnilateralDataHandler{
			Mailbox: func(*imapclient.UnilateralDataMailbox) { noteChange(changes) },
			Expunge: func(uint32) { noteChange(changes) },
			Fetch:   func(*imapclient.FetchMessageData) { noteChange(changes) },
		}
	}
	client := imapclient.New(guarded, options)
	s := &Session{client: client, conn: guarded, guard: guarded, ctx: ctx, done: make(chan struct{}), bounded: bounded, changes: changes}
	go func() {
		select {
		case <-ctx.Done():
			_ = guarded.Close()
		case <-s.done:
		}
	}()
	if err := waitGreeting(client); err != nil {
		_ = s.Close()
		return nil, classify(greetingError(err, guarded), false)
	}
	local := address
	if at := strings.LastIndexByte(address, '@'); at > 0 {
		local = address[:at]
	}
	first, second := loginLocalPart, loginFullAddress
	if rememberedLoginForm(address) == loginFullAddress {
		first, second = second, first
	}
	user := func(form loginForm) string {
		if form == loginFullAddress {
			return address
		}
		return local
	}
	used := first
	err := client.Login(user(first), password).Wait()
	if err != nil && loginRejection(err) && local != address {
		used = second
		err = client.Login(user(second), password).Wait()
	}
	if err == nil && local != address {
		rememberLoginForm(address, used)
	}
	if err != nil {
		_ = s.Close()
		if loginRejection(err) {
			return nil, &loginRejectedError{cause: &Error{Kind: ErrorAuthentication}}
		}
		return nil, classify(err, false)
	}
	s.authenticated = true
	caps := client.Caps()
	if caps == nil {
		_ = s.Close()
		return nil, &Error{Kind: ErrorProtocol}
	}
	s.caps = Capabilities{
		CondStore:  caps.Has(imap.CapCondStore),
		Move:       caps.Has(imap.CapMove),
		UIDPlus:    caps.Has(imap.CapUIDPlus),
		Binary:     caps.Has(imap.CapBinary),
		SpecialUse: caps.Has(imap.CapSpecialUse),
		Quota:      caps.Has(imap.CapQuota),
	}
	return s, nil
}

// noteChange coalesces one unilateral event. The handler runs on the go-imap
// reader goroutine, so it must never block: a second event before the watcher
// reads the first changes nothing that a caller can observe.
func noteChange(changes chan struct{}) {
	select {
	case changes <- struct{}{}:
	default:
	}
}

// waitGreeting waits for the server greeting. Tests replace it to make the
// go-imap reader branch happen on each call.
var waitGreeting = func(c *imapclient.Client) error { return c.WaitGreeting() }

// greetingError returns the greeting status when WaitGreeting lost it.
//
// After a BYE, NO, or BAD greeting, go-imap closes its greeting and reader
// channels, and WaitGreeting selects between them at random. The reader branch
// drops the greeting status. The reader stopped before that branch returns, so
// the recorded line is complete.
func greetingError(err error, guard *guardedConn) error {
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		return err
	}
	if refusal := greetingRefusal(guard.firstLine()); refusal != nil {
		return refusal
	}
	return err
}

// greetingRefusal parses an untagged BYE, NO, or BAD greeting into the same
// status that go-imap reports. Like the go-imap decoder, it changes the status
// word to uppercase and keeps the response code as the server sent it. It
// returns nil for any other line.
func greetingRefusal(line []byte) *imap.Error {
	rest, ok := strings.CutPrefix(string(line), "* ")
	if !ok {
		return nil
	}
	status, text, _ := strings.Cut(rest, " ")
	refusal := &imap.Error{Type: imap.StatusResponseType(strings.ToUpper(status))}
	switch refusal.Type {
	case imap.StatusResponseTypeBye, imap.StatusResponseTypeNo, imap.StatusResponseTypeBad:
	default:
		return nil
	}
	if code, ok := strings.CutPrefix(text, "["); ok {
		if !strings.Contains(code, "]") {
			return nil
		}
		refusal.Code = imap.ResponseCode(code[:strings.IndexAny(code, " ]")])
	}
	return refusal
}

// loginForm is the user name form of one IMAP LOGIN.
type loginForm uint8

const (
	loginLocalPart loginForm = iota
	loginFullAddress
)

// maxRememberedLogins bounds the login memory. A process has one Mail
// address, so the bound only stops growth from an unexpected caller.
const maxRememberedLogins = 16

// loginForms remembers, for the life of the process, the LOGIN form that last
// succeeded for each address. It holds no password. Each Mail call still opens
// its own connection.
var loginForms = struct {
	sync.Mutex
	byAddress map[string]loginForm
}{byAddress: make(map[string]loginForm)}

func rememberedLoginForm(address string) loginForm {
	loginForms.Lock()
	defer loginForms.Unlock()
	return loginForms.byAddress[address]
}

func rememberLoginForm(address string, form loginForm) {
	loginForms.Lock()
	defer loginForms.Unlock()
	if _, known := loginForms.byAddress[address]; !known && len(loginForms.byAddress) >= maxRememberedLogins {
		return
	}
	loginForms.byAddress[address] = form
}

type loginRejectedError struct{ cause error }

func (e *loginRejectedError) Error() string { return "sanitized IMAP login rejection" }
func (e *loginRejectedError) Unwrap() error { return e.cause }

// IsLoginRejected distinguishes observed LOGIN rejection from authentication
// codes returned during greeting, capability discovery, or later operations.
func IsLoginRejected(err error) bool {
	var rejected *loginRejectedError
	return errors.As(err, &rejected) && rejected != nil
}

func loginRejection(err error) bool {
	var imapErr *imap.Error
	return errors.As(err, &imapErr) && imapErr.Type == imap.StatusResponseTypeNo &&
		(imapErr.Code == "" || imapErr.Code == imap.ResponseCodeAuthenticationFailed)
}

func (s *Session) Capabilities() Capabilities { return s.caps }

// SupportsModifiedDetection reports whether the adapter can observe the tagged
// MODIFIED response code of one guarded STORE. The guard records the tagged
// status line of the STORE command it sent, so detection is available whenever
// the session has a guard. It is not a per-server capability.
func (s *Session) SupportsModifiedDetection() bool { return s != nil && s.guard != nil }

// SupportsConditionalStore reports whether a single-UID conditional STORE can
// be proven from the wire: the tagged status of that STORE command plus the
// returned FETCH metadata. A CONDSTORE server is required because
// UNCHANGEDSINCE is meaningless without it.
func (s *Session) SupportsConditionalStore() bool {
	return s != nil && s.guard != nil && s.caps.CondStore
}

func (s *Session) List() ([]Mailbox, error) {
	var options *imap.ListOptions
	if s.caps.SpecialUse {
		options = &imap.ListOptions{ReturnSpecialUse: true}
	}
	command := s.client.List("", "*", options)
	defer func() { _ = command.Close() }()
	out := make([]Mailbox, 0, maxMailboxResponses)
	for {
		item := command.Next()
		if item == nil {
			break
		}
		// maxMailboxResponses is MaxMailboxes+1: the overflow row fails closed
		// so Trash/move discovery cannot miss SPECIAL-USE targets.
		if len(out) >= maxMailboxResponses-1 {
			return nil, &Error{Kind: ErrorTooLarge}
		}
		if err := boundedString(item.Mailbox); err != nil {
			return nil, err
		}
		attrs := make([]string, len(item.Attrs))
		for i, attr := range item.Attrs {
			attrs[i] = string(attr)
			if err := boundedString(attrs[i]); err != nil {
				return nil, err
			}
		}
		out = append(out, Mailbox{Name: item.Mailbox, Delimiter: item.Delim, Attributes: attrs})
	}
	if err := command.Close(); err != nil {
		return nil, classify(err, false)
	}
	return out, nil
}

// ListChildren returns the mailboxes that the server reports directly below one
// mailbox. It sends LIST "" "name<delimiter>%" so the server splits the
// hierarchy, and it keeps the same response bound as List.
func (s *Session) ListChildren(name string, delimiter rune) ([]Mailbox, error) {
	if name == "" || delimiter == 0 {
		return nil, &Error{Kind: ErrorProtocol}
	}
	pattern := name + string(delimiter) + "%"
	if boundedString(pattern) != nil {
		return nil, &Error{Kind: ErrorProtocol}
	}
	command := s.client.List("", pattern, nil)
	defer func() { _ = command.Close() }()
	out := make([]Mailbox, 0, maxMailboxResponses)
	for {
		item := command.Next()
		if item == nil {
			break
		}
		if len(out) >= maxMailboxResponses-1 {
			return nil, &Error{Kind: ErrorTooLarge}
		}
		if err := boundedString(item.Mailbox); err != nil {
			return nil, err
		}
		attrs := make([]string, len(item.Attrs))
		for i, attr := range item.Attrs {
			attrs[i] = string(attr)
			if err := boundedString(attrs[i]); err != nil {
				return nil, err
			}
		}
		out = append(out, Mailbox{Name: item.Mailbox, Delimiter: item.Delim, Attributes: attrs})
	}
	if err := command.Close(); err != nil {
		return nil, classify(err, false)
	}
	return out, nil
}

func (s *Session) Select(mailbox string, readOnly bool) (SelectedMailbox, error) {
	data, err := s.client.Select(mailbox, &imap.SelectOptions{ReadOnly: readOnly, CondStore: s.caps.CondStore}).Wait()
	if err != nil {
		return SelectedMailbox{}, classify(err, false)
	}
	if data.UIDValidity == 0 || data.UIDNext == 0 {
		return SelectedMailbox{}, &Error{Kind: ErrorProtocol}
	}
	return SelectedMailbox{UIDValidity: data.UIDValidity, UIDNext: uint32(data.UIDNext)}, nil
}

func (s *Session) Search(request SearchRequest) ([]uint32, error) {
	if request.UIDMin == 0 || request.UIDMax < request.UIDMin {
		return nil, &Error{Kind: ErrorProtocol}
	}
	windowSize := uint64(request.UIDMax) - uint64(request.UIDMin) + 1
	if windowSize > maxSearchWindowUIDs {
		return nil, &Error{Kind: ErrorTooLarge}
	}
	var uidSet imap.UIDSet
	uidSet.AddRange(imap.UID(request.UIDMin), imap.UID(request.UIDMax))
	criteria := &imap.SearchCriteria{
		UID:    []imap.UIDSet{uidSet},
		Since:  request.Since,
		Before: request.Before,
	}
	if request.Query != "" {
		criteria.Text = []string{request.Query}
	}
	for _, field := range []struct{ key, value string }{
		{"FROM", request.From}, {"TO", request.To}, {"SUBJECT", request.Subject},
	} {
		if field.value != "" {
			criteria.Header = append(criteria.Header, imap.SearchCriteriaHeaderField{Key: field.key, Value: field.value})
		}
	}
	if request.UnseenOnly {
		criteria.NotFlag = append(criteria.NotFlag, imap.FlagSeen)
	}
	if request.FlaggedOnly {
		criteria.Flag = append(criteria.Flag, imap.FlagFlagged)
	}
	data, err := s.client.UIDSearch(criteria, nil).Wait()
	if err != nil {
		return nil, classify(err, false)
	}
	if data == nil {
		return nil, &Error{Kind: ErrorProtocol}
	}
	out, err := expandUIDSet(data.All, request.UIDMin, request.UIDMax, maxSearchWindowUIDs)
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] })
	return out, nil
}

// headerSearchKeys is the closed set of header fields the thread reader may
// query. A caller cannot inject another field, and an unknown key fails closed
// before any command reaches the wire.
var headerSearchKeys = map[string]bool{
	"Message-ID":  true,
	"In-Reply-To": true,
	"References":  true,
}

// SearchHeader runs one bounded UID SEARCH HEADER over one UID window and
// returns the matching UIDs in ascending order.
func (s *Session) SearchHeader(request HeaderSearchRequest) ([]uint32, error) {
	if !headerSearchKeys[request.Key] {
		return nil, &Error{Kind: ErrorProtocol}
	}
	if request.Value == "" || boundedString(request.Value) != nil {
		return nil, &Error{Kind: ErrorProtocol}
	}
	if request.UIDMin == 0 || request.UIDMax < request.UIDMin {
		return nil, &Error{Kind: ErrorProtocol}
	}
	windowSize := uint64(request.UIDMax) - uint64(request.UIDMin) + 1
	if windowSize > maxSearchWindowUIDs {
		return nil, &Error{Kind: ErrorTooLarge}
	}
	var uidSet imap.UIDSet
	uidSet.AddRange(imap.UID(request.UIDMin), imap.UID(request.UIDMax))
	criteria := &imap.SearchCriteria{
		UID:    []imap.UIDSet{uidSet},
		Header: []imap.SearchCriteriaHeaderField{{Key: request.Key, Value: request.Value}},
	}
	data, err := s.client.UIDSearch(criteria, nil).Wait()
	if err != nil {
		return nil, classify(err, false)
	}
	if data == nil {
		return nil, &Error{Kind: ErrorProtocol}
	}
	out, err := expandUIDSet(data.All, request.UIDMin, request.UIDMax, maxSearchWindowUIDs)
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// QuotaRoot reads the STORAGE quota of one mailbox with GETQUOTAROOT.
//
// The server returns one quota root. The reader accepts exactly one QUOTA
// response that carries one STORAGE resource, and fails closed on a missing
// resource, a second root, or a negative value.
func (s *Session) QuotaRoot(mailbox string) (Quota, error) {
	if !s.caps.Quota || mailbox == "" || boundedString(mailbox) != nil {
		return Quota{}, &Error{Kind: ErrorProtocol}
	}
	command := s.client.GetQuotaRoot(mailbox)
	data, err := command.Wait()
	if err != nil {
		return Quota{}, classify(err, false)
	}
	if len(data) != 1 {
		return Quota{}, &Error{Kind: ErrorProtocol}
	}
	resource, ok := data[0].Resources[imap.QuotaResourceStorage]
	if !ok || resource.Usage < 0 || resource.Limit < 0 {
		return Quota{}, &Error{Kind: ErrorProtocol}
	}
	return Quota{StorageUsage: resource.Usage, StorageLimit: resource.Limit}, nil
}

// CreateMailbox creates one mailbox. An existing name fails closed.
func (s *Session) CreateMailbox(name string) error {
	if name == "" || boundedString(name) != nil {
		return &Error{Kind: ErrorProtocol}
	}
	return classify(s.client.Create(name, nil).Wait(), true)
}

// RenameMailbox renames one mailbox. The server keeps the messages.
func (s *Session) RenameMailbox(name, newName string) error {
	if name == "" || newName == "" || boundedString(name) != nil || boundedString(newName) != nil {
		return &Error{Kind: ErrorProtocol}
	}
	return classify(s.client.Rename(name, newName, nil).Wait(), true)
}

// DeleteMailbox deletes one mailbox. The caller proves that it is empty first.
func (s *Session) DeleteMailbox(name string) error {
	if name == "" || boundedString(name) != nil {
		return &Error{Kind: ErrorProtocol}
	}
	return classify(s.client.Delete(name).Wait(), true)
}

// StatusMessages reads the message count of one mailbox without selecting it.
func (s *Session) StatusMessages(name string) (MailboxStatus, error) {
	if name == "" || boundedString(name) != nil {
		return MailboxStatus{}, &Error{Kind: ErrorProtocol}
	}
	data, err := s.client.Status(name, &imap.StatusOptions{NumMessages: true}).Wait()
	if err != nil {
		return MailboxStatus{}, classify(err, false)
	}
	if data == nil || data.NumMessages == nil {
		return MailboxStatus{}, &Error{Kind: ErrorProtocol}
	}
	return MailboxStatus{Messages: *data.NumMessages}, nil
}

func expandUIDSet(numSet imap.NumSet, requestedMin, requestedMax uint32, maxCount uint64) ([]uint32, error) {
	set, ok := numSet.(imap.UIDSet)
	if !ok || imap.IsSearchRes(set) || requestedMin == 0 || requestedMax < requestedMin || maxCount == 0 {
		return nil, &Error{Kind: ErrorProtocol}
	}
	if uint64(len(set)) > maxCount {
		return nil, &Error{Kind: ErrorTooLarge}
	}

	minUID, maxUID := uint64(requestedMin), uint64(requestedMax)
	var cardinality, previousStop uint64
	for index, uidRange := range set {
		start, stop := uint64(uidRange.Start), uint64(uidRange.Stop)
		if start == 0 || stop == 0 || start > stop {
			return nil, &Error{Kind: ErrorProtocol}
		}
		if start < minUID || stop > maxUID || index > 0 && start <= previousStop {
			return nil, &Error{Kind: ErrorProtocol}
		}
		rangeSize := stop - start + 1
		if rangeSize > maxCount-cardinality {
			return nil, &Error{Kind: ErrorTooLarge}
		}
		cardinality += rangeSize
		previousStop = stop
	}

	// uid ranges hold uint32 values, so the widened loop value converts back exactly.
	out := make([]uint32, 0, int(cardinality))
	for _, uidRange := range set {
		for uid := uint64(uidRange.Start); uid <= uint64(uidRange.Stop); uid++ {
			out = append(out, uint32(uid)) //nolint:gosec // G115: the range bounds are uint32 values.
		}
	}
	return out, nil
}

// FetchMetadata gets one bounded metadata page for the requested projection.
// Only ProjectionFullMessage asks the server for BODYSTRUCTURE, so a wide or
// deep MIME tree cannot fail a summary or reply read.
func (s *Session) FetchMetadata(uids []uint32, projection Projection) ([]Message, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	if !projection.valid() {
		return nil, &Error{Kind: ErrorProtocol}
	}
	if len(uids) > maxMetadataMessages {
		return nil, &Error{Kind: ErrorTooLarge}
	}
	set := make(imap.UIDSet, 0, len(uids))
	expected := make(map[uint32]struct{}, len(uids))
	for _, uid := range uids {
		if uid == 0 {
			return nil, &Error{Kind: ErrorProtocol}
		}
		if _, duplicate := expected[uid]; duplicate {
			return nil, &Error{Kind: ErrorProtocol}
		}
		expected[uid] = struct{}{}
		set.AddNum(imap.UID(uid))
	}
	options := &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		Envelope:     true,
		InternalDate: true,
		RFC822Size:   true,
		ModSeq:       s.caps.CondStore,
	}
	if projection.wantsBodyStructure() {
		options.BodyStructure = &imap.FetchItemBodyStructure{Extended: true}
	}
	if projection.wantsHeaders() {
		options.BodySection = []*imap.FetchItemBodySection{{
			Specifier:    imap.PartSpecifierHeader,
			HeaderFields: []string{"Message-ID", "In-Reply-To", "References", "Reply-To"},
			Partial:      &imap.SectionPartial{Size: maxHeaderBytes + 1},
			Peek:         true,
		}}
	}
	command := s.client.Fetch(set, options)
	defer func() { _ = command.Close() }()
	out := make([]Message, 0, len(uids))
	seen := make(map[uint32]struct{}, len(uids))
	for {
		messageData := command.Next()
		if messageData == nil {
			break
		}
		if len(seen) >= len(expected) {
			return nil, &Error{Kind: ErrorProtocol}
		}
		buffer, err := messageData.Collect()
		if err != nil {
			return nil, classify(err, false)
		}
		uid := uint32(buffer.UID)
		if uid == 0 {
			return nil, &Error{Kind: ErrorProtocol}
		}
		if _, requested := expected[uid]; !requested {
			return nil, &Error{Kind: ErrorProtocol}
		}
		if _, duplicate := seen[uid]; duplicate {
			return nil, &Error{Kind: ErrorProtocol}
		}
		seen[uid] = struct{}{}
		converted, err := convertMessage(buffer, projection)
		if err != nil {
			return nil, err
		}
		out = append(out, converted)
	}
	if err := command.Close(); err != nil {
		return nil, classify(err, false)
	}
	return out, nil
}

func convertMessage(buffer *imapclient.FetchMessageBuffer, projection Projection) (Message, error) {
	if buffer.UID == 0 || buffer.Envelope == nil || !projection.valid() {
		return Message{}, &Error{Kind: ErrorProtocol}
	}
	if projection.wantsBodyStructure() && buffer.BodyStructure == nil {
		return Message{}, &Error{Kind: ErrorProtocol}
	}
	envelope, err := convertEnvelope(buffer.Envelope)
	if err != nil {
		return Message{}, err
	}
	msg := Message{
		UID: uint32(buffer.UID), Envelope: envelope, InternalDate: buffer.InternalDate,
		Size: buffer.RFC822Size, ModSeq: buffer.ModSeq,
	}
	for _, flag := range buffer.Flags {
		msg.Flags = append(msg.Flags, string(flag))
	}
	if projection.wantsBodyStructure() {
		parts, err := flattenBodyStructure(buffer.BodyStructure)
		if err != nil {
			return Message{}, err
		}
		msg.Parts = parts
	}
	if projection.wantsHeaders() {
		if len(buffer.BodySection) != 1 || len(buffer.BodySection[0].Bytes) > maxHeaderBytes {
			return Message{}, &Error{Kind: ErrorTooLarge}
		}
		var headers CuratedHeaders
		var err error
		if projection == ProjectionReplyHeaders {
			// A reply builds its own headers from these values, so a malformed
			// one stops the reply before SMTP. Every other read keeps the
			// message and its parts readable and keeps only the values it can
			// parse.
			if headers, err = parseCuratedHeaders(buffer.BodySection[0].Bytes); err != nil {
				return Message{}, err
			}
		} else {
			headers = parseThreadHeaders(buffer.BodySection[0].Bytes)
		}
		msg.Headers = headers
	}
	return msg, nil
}

func convertEnvelope(in *imap.Envelope) (Envelope, error) {
	if err := boundedString(in.Subject); err != nil {
		return Envelope{}, err
	}
	from, err := convertAddresses(in.From)
	if err != nil {
		return Envelope{}, err
	}
	replyTo, err := convertAddresses(in.ReplyTo)
	if err != nil {
		return Envelope{}, err
	}
	to, err := convertAddresses(in.To)
	if err != nil {
		return Envelope{}, err
	}
	cc, err := convertAddresses(in.Cc)
	if err != nil {
		return Envelope{}, err
	}
	if len(from)+len(replyTo)+len(to)+len(cc)+len(in.Bcc)+len(in.Sender) > maxAddresses {
		return Envelope{}, &Error{Kind: ErrorTooLarge}
	}
	if err := boundedString(in.MessageID); err != nil {
		return Envelope{}, err
	}
	for _, id := range in.InReplyTo {
		if err := boundedString(id); err != nil {
			return Envelope{}, err
		}
	}
	return Envelope{Date: in.Date, Subject: in.Subject, From: from, ReplyTo: replyTo, To: to, Cc: cc, MessageID: in.MessageID, InReplyTo: in.InReplyTo}, nil
}

func convertAddresses(in []imap.Address) ([]Address, error) {
	if len(in) > maxAddresses {
		return nil, &Error{Kind: ErrorTooLarge}
	}
	out := make([]Address, 0, len(in))
	for _, addr := range in {
		value := addr.Addr()
		if value == "" {
			continue
		}
		if err := boundedString(addr.Name); err != nil {
			return nil, err
		}
		if err := boundedString(value); err != nil {
			return nil, err
		}
		out = append(out, Address{Name: addr.Name, Address: value})
	}
	return out, nil
}

// flatItem carries the alternative identity of one visited structure node.
// scopes lists every alternative level that contains the node, outermost
// first. pending marks an innermost level that still needs its branch.
type flatItem struct {
	scopes  []AlternativeScope
	pending bool
}

// sync refreshes the outermost compatibility fields from the scope chain.
func (i flatItem) sync() flatItem {
	if len(i.scopes) > 0 {
		i.scopes = append([]AlternativeScope(nil), i.scopes...)
	}
	return i
}

func (i flatItem) group() string {
	if len(i.scopes) == 0 {
		return ""
	}
	return i.scopes[0].Group
}

func (i flatItem) branch() string {
	if len(i.scopes) == 0 {
		return ""
	}
	return i.scopes[0].Branch
}

// withBranch assigns the branch of the innermost alternative level.
func (i flatItem) withBranch(branch string) flatItem {
	out := i.sync()
	if len(out.scopes) > 0 {
		out.scopes[len(out.scopes)-1].Branch = branch
	}
	out.pending = false
	return out
}

// withScope opens one nested alternative level below the current identity.
func (i flatItem) withScope(group string) flatItem {
	out := i.sync()
	out.scopes = append(out.scopes, AlternativeScope{Group: group})
	out.pending = true
	return out
}

func (i flatItem) parts() []AlternativeScope {
	if len(i.scopes) == 0 {
		return nil
	}
	return i.scopes
}

// flattenBodyStructure walks one BODYSTRUCTURE value and returns its parts in
// document order.
//
// A multipart/alternative holds competing representations of one content, so
// its parts share a group. Its direct children are the competing branches. A
// child multipart/mixed holds independent segments, and every leaf below it
// belongs to the branch of its top-level alternative child. Two plain leaves in
// one branch are independent segments. Two leaves in different branches are
// competing representations, and the reader keeps only one branch.
//
// A multipart/alternative below a branch opens one more nested scope, so its
// own leaves compete even when an outer alternative already set a branch.
func flattenBodyStructure(root imap.BodyStructure) ([]BodyPart, error) {
	parts := make([]BodyPart, 0, 8)
	var walk func(imap.BodyStructure, []int, bool, flatItem) error
	walk = func(part imap.BodyStructure, path []int, excluded bool, identity flatItem) error {
		if len(parts) >= maxParts || len(path) > maxDepth {
			return &Error{Kind: ErrorTooLarge}
		}
		disposition := ""
		if d := part.Disposition(); d != nil {
			disposition = strings.ToLower(d.Value)
			if err := boundedString(disposition); err != nil {
				return err
			}
		}
		if disposition == "attachment" {
			excluded = true
		}
		switch typed := part.(type) {
		case *imap.BodyStructureSinglePart:
			filename := typed.Filename()
			for _, value := range []string{typed.Type, typed.Subtype, typed.ID, filename, typed.Description, typed.Encoding} {
				if err := boundedString(value); err != nil {
					return err
				}
			}
			for key, value := range typed.Params {
				if err := boundedString(key); err != nil {
					return err
				}
				if err := boundedString(value); err != nil {
					return err
				}
			}
			mediaType := typed.MediaType()
			attachment := excluded || filename != "" || mediaType == "message/rfc822" || mediaType == "message/global"
			pathCopy := append([]int(nil), path...)
			parts = append(parts, BodyPart{
				Path: pathCopy, ContentType: mediaType, Disposition: disposition,
				Filename: filename, ContentID: typed.ID, Size: typed.Size,
				InlinePlain: mediaType == "text/plain" && !attachment,
				Attachment:  attachment, AlternativeGroup: identity.group(),
				AlternativeBranch: identity.branch(), AlternativeScopes: identity.parts(),
			})
		case *imap.BodyStructureMultiPart:
			parts = append(parts, BodyPart{
				Path: append([]int(nil), path...), ContentType: typed.MediaType(),
				Disposition: disposition, Attachment: excluded,
			})
			if excluded {
				return nil
			}
			child := identity
			if strings.EqualFold(typed.Subtype, "alternative") {
				// Every alternative opens its own level. A nested level keeps
				// the outer levels and adds its own, so its leaves compete with
				// each other and not with the outer mixed siblings.
				child = identity.withScope(alternativeGroupKey(path))
			}
			for i, nested := range typed.Children {
				// Each direct child of an alternative is one competing branch.
				// Below it the branch identity stays fixed, so independent
				// segments of a mixed child keep their own text.
				grandchild := child
				if child.pending {
					grandchild = child.withBranch(alternativeGroupKey(append(path, i+1)))
				}
				if err := walk(nested, append(path, i+1), false, grandchild); err != nil {
					return err
				}
			}
		default:
			return &Error{Kind: ErrorProtocol}
		}
		return nil
	}
	startPath := []int{1}
	if _, multipart := root.(*imap.BodyStructureMultiPart); multipart {
		startPath = nil
	}
	if err := walk(root, startPath, false, flatItem{}); err != nil {
		return nil, err
	}
	return parts, nil
}

func alternativeGroupKey(path []int) string {
	if len(path) == 0 {
		return "root"
	}
	parts := make([]string, len(path))
	for index, value := range path {
		parts[index] = strconv.Itoa(value)
	}
	return strings.Join(parts, ".")
}

func parseCuratedHeaders(data []byte) (CuratedHeaders, error) {
	entity, err := message.ReadWithOptions(bytes.NewReader(data), &message.ReadOptions{MaxHeaderBytes: maxHeaderBytes})
	if err != nil {
		return CuratedHeaders{}, &Error{Kind: ErrorProtocol}
	}
	header := msgmail.Header{Header: entity.Header}
	messageID, err := header.MessageID()
	if err != nil {
		return CuratedHeaders{}, &Error{Kind: ErrorProtocol}
	}
	inReplyTo, err := header.MsgIDList("In-Reply-To")
	if err != nil {
		return CuratedHeaders{}, &Error{Kind: ErrorProtocol}
	}
	references, err := header.MsgIDList("References")
	if err != nil {
		return CuratedHeaders{}, &Error{Kind: ErrorProtocol}
	}
	// go-message returns parsed IDs without brackets. Keep the canonical
	// threading representation expected by reply validation, within existing bounds.
	if messageID != "" {
		messageID = "<" + messageID + ">"
	}
	for i := range inReplyTo {
		inReplyTo[i] = "<" + inReplyTo[i] + ">"
	}
	for i := range references {
		references[i] = "<" + references[i] + ">"
	}
	replyRaw, err := header.AddressList("Reply-To")
	if err != nil || len(replyRaw) > maxAddresses {
		return CuratedHeaders{}, &Error{Kind: ErrorProtocol}
	}
	reply := make([]Address, 0, len(replyRaw))
	for _, addr := range replyRaw {
		if err := boundedString(addr.Name); err != nil {
			return CuratedHeaders{}, err
		}
		if err := boundedString(addr.Address); err != nil {
			return CuratedHeaders{}, err
		}
		reply = append(reply, Address{Name: addr.Name, Address: addr.Address})
	}
	for _, value := range append(append([]string{messageID}, inReplyTo...), references...) {
		if err := boundedString(value); err != nil {
			return CuratedHeaders{}, err
		}
	}
	return CuratedHeaders{MessageID: messageID, InReplyTo: inReplyTo, References: references, ReplyTo: reply}, nil
}

// maxThreadIDs bounds one threading header list. A real chain is far shorter,
// and a hostile value cannot grow the reply or the thread queue.
const maxThreadIDs = 32

// parseThreadHeaders reads the three threading headers without rejecting the
// whole message. A malformed header block, an unparsable identifier, and an
// identifier with an unsafe byte each leave that value out. The message stays a
// member of the thread with the identifiers that survive.
func parseThreadHeaders(data []byte) CuratedHeaders {
	var headers CuratedHeaders
	entity, err := message.ReadWithOptions(bytes.NewReader(data), &message.ReadOptions{MaxHeaderBytes: maxHeaderBytes})
	if err != nil {
		return headers
	}
	text := func(field string) string {
		return entity.Header.Get(field)
	}
	headers.MessageID = firstMessageID(text("Message-ID"))
	headers.InReplyTo = threadIDs(text("In-Reply-To"))
	headers.References = threadIDs(text("References"))
	headers.ReplyTo = threadAddresses(entity.Header.Get("Reply-To"))
	return headers
}

// firstMessageID returns the first usable identifier of one header value.
func firstMessageID(value string) string {
	ids := threadIDs(value)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// threadIDs splits one identifier list on whitespace and commas and keeps only
// bounded identifier-shaped values.
func threadIDs(value string) []string {
	if value == "" {
		return nil
	}
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == ';'
	})
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		field = strings.TrimPrefix(field, "<")
		field = strings.TrimSuffix(field, ">")
		if !validThreadID(field) {
			continue
		}
		out = append(out, "<"+field+">")
		if len(out) >= maxThreadIDs {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// validThreadID accepts the printable ASCII subset of a msg-id. Control bytes,
// spaces, angle brackets, and an oversized value are rejected.
func validThreadID(value string) bool {
	if value == "" || len(value) > maxMetadataString {
		return false
	}
	at := false
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b <= 0x20 || b >= 0x7f || b == '<' || b == '>' {
			return false
		}
		if b == '@' {
			at = true
		}
	}
	return at
}

// threadAddresses reads an address list without failing the read. A malformed
// value yields no addresses.
func threadAddresses(value string) []Address {
	if value == "" {
		return nil
	}
	parsed, err := msgmail.ParseAddressList(value)
	if err != nil || len(parsed) > maxAddresses {
		return nil
	}
	out := make([]Address, 0, len(parsed))
	for _, addr := range parsed {
		if boundedString(addr.Name) != nil || boundedString(addr.Address) != nil {
			return nil
		}
		out = append(out, Address{Name: addr.Name, Address: addr.Address})
	}
	return out
}

func (s *Session) FetchBodyPart(uid uint32, path []int) (BodyData, error) {
	mimeSection := &imap.FetchItemBodySection{Part: path, Specifier: imap.PartSpecifierMIME, Partial: &imap.SectionPartial{Size: maxHeaderBytes + 1}, Peek: true}
	bodySection := &imap.FetchItemBodySection{Part: path, Partial: &imap.SectionPartial{Size: maxWireBodyBytes + 1}, Peek: true}
	buffers, err := s.client.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{
		UID: true, BodySection: []*imap.FetchItemBodySection{mimeSection, bodySection},
	}).Collect()
	if err != nil {
		return BodyData{}, classify(err, false)
	}
	if len(buffers) != 1 || buffers[0].UID != imap.UID(uid) {
		return BodyData{}, &Error{Kind: ErrorNotFound}
	}
	mimeBytes := buffers[0].FindBodySection(mimeSection)
	bodyBytes := buffers[0].FindBodySection(bodySection)
	if len(mimeBytes) > maxHeaderBytes || len(bodyBytes) > maxWireBodyBytes {
		return BodyData{TooLarge: true}, nil
	}
	if mimeBytes == nil || bodyBytes == nil {
		return BodyData{}, &Error{Kind: ErrorProtocol}
	}
	return BodyData{MIMEHeader: mimeBytes, Body: bodyBytes}, nil
}

// FetchAttachmentPart reads the MIME header and the encoded body of one part
// with BODY.PEEK, so the Seen flag does not change. maxWire bounds the encoded
// body. It must stay below the session inbound limit, which still applies.
func (s *Session) FetchAttachmentPart(uid uint32, path []int, maxWire int) (BodyData, error) {
	if len(path) == 0 || maxWire <= 0 || maxWire >= maxSessionBytes {
		return BodyData{}, &Error{Kind: ErrorProtocol}
	}
	mimeSection := &imap.FetchItemBodySection{Part: path, Specifier: imap.PartSpecifierMIME, Partial: &imap.SectionPartial{Size: maxHeaderBytes + 1}, Peek: true}
	bodySection := &imap.FetchItemBodySection{Part: path, Partial: &imap.SectionPartial{Size: int64(maxWire) + 1}, Peek: true}
	buffers, err := s.client.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{
		UID: true, BodySection: []*imap.FetchItemBodySection{mimeSection, bodySection},
	}).Collect()
	if err != nil {
		return BodyData{}, classify(err, false)
	}
	if len(buffers) != 1 || buffers[0].UID != imap.UID(uid) {
		return BodyData{}, &Error{Kind: ErrorNotFound}
	}
	mimeBytes := buffers[0].FindBodySection(mimeSection)
	bodyBytes := buffers[0].FindBodySection(bodySection)
	if len(mimeBytes) > maxHeaderBytes || len(bodyBytes) > maxWire {
		return BodyData{TooLarge: true}, nil
	}
	if mimeBytes == nil || bodyBytes == nil {
		return BodyData{}, &Error{Kind: ErrorProtocol}
	}
	return BodyData{MIMEHeader: mimeBytes, Body: bodyBytes}, nil
}

// AppendDraft appends one message to a Drafts mailbox with the Draft and Seen
// flags. As with AppendSent, an unverifiable outcome is ambiguous.
func (s *Session) AppendDraft(mailbox string, message []byte) (AppendData, error) {
	command := s.client.Append(mailbox, int64(len(message)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagDraft, imap.FlagSeen}})
	if _, err := command.Write(message); err != nil {
		_ = command.Close()
		return AppendData{}, classify(err, true)
	}
	if err := command.Close(); err != nil {
		return AppendData{}, classify(err, true)
	}
	data, err := command.Wait()
	if err != nil {
		return AppendData{}, classify(err, true)
	}
	if data == nil || data.UID == 0 || data.UIDValidity == 0 {
		return AppendData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	return AppendData{UIDValidity: data.UIDValidity, UID: uint32(data.UID)}, nil
}

func (s *Session) StoreDelta(uid uint32, add bool, flags []string) error {
	op := imap.StoreFlagsDel
	if add {
		op = imap.StoreFlagsAdd
	}
	imapFlags := make([]imap.Flag, len(flags))
	for i, flag := range flags {
		imapFlags[i] = imap.Flag(flag)
	}
	err := s.client.Store(imap.UIDSetNum(imap.UID(uid)), &imap.StoreFlags{Op: op, Silent: true, Flags: imapFlags}, nil).Close()
	return classify(err, true)
}

// ConditionalStoreDelta sends one UID STORE with UNCHANGEDSINCE and proves the
// outcome from the wire. The guard records the tagged status of exactly this
// command, so a tagged OK without MODIFIED plus the FETCH of this UID is the
// only accepted success. An unobservable status fails closed as ambiguous.
func (s *Session) ConditionalStoreDelta(uid uint32, add bool, flags []string, expectedModSeq uint64) (Message, error) {
	if !s.SupportsConditionalStore() || expectedModSeq == 0 {
		return Message{}, &Error{Kind: ErrorProtocol}
	}
	op := imap.StoreFlagsDel
	if add {
		op = imap.StoreFlagsAdd
	}
	imapFlags := make([]imap.Flag, len(flags))
	for i, flag := range flags {
		imapFlags[i] = imap.Flag(flag)
	}
	if expectedModSeq > maxCondStoreModSeq {
		return Message{}, &Error{Kind: ErrorProtocol}
	}
	// Scope the observation to this command. The guard is shared by every
	// command of the session, so entry and exit bracket the only call.
	s.beginStoreObservation()
	buffers, err := s.client.Store(imap.UIDSetNum(imap.UID(uid)), &imap.StoreFlags{
		Op: op, Flags: imapFlags,
	}, &imap.StoreOptions{UnchangedSince: expectedModSeq}).Collect()
	proof := s.endStoreObservation()
	if err != nil {
		return Message{}, classify(err, true)
	}
	return validateConditionalStore(uid, add, flags, proof, buffers)
}

// maxCondStoreModSeq is the largest mod-sequence RFC 7162 defines (63 bits).
const maxCondStoreModSeq = 1<<63 - 1

// beginStoreObservation arms the guard observer before the STORE command
// reaches the wire.
func (s *Session) beginStoreObservation() {
	s.store.begin()
	if s.guard != nil {
		s.guard.watch(&s.store)
	}
}

// endStoreObservation stops the observation and returns its evidence.
func (s *Session) endStoreObservation() storeProof {
	if s.guard != nil {
		s.guard.watch(nil)
	}
	proof := s.store.proof()
	s.store.disarm()
	return proof
}

func (s *Session) FetchFlags(uid uint32) (Message, error) {
	buffers, err := s.client.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{UID: true, Flags: true, ModSeq: s.caps.CondStore}).Collect()
	if err != nil {
		return Message{}, classify(err, false)
	}
	if len(buffers) != 1 || buffers[0].UID != imap.UID(uid) {
		return Message{}, &Error{Kind: ErrorNotFound}
	}
	msg := Message{UID: uid, ModSeq: buffers[0].ModSeq}
	for _, flag := range buffers[0].Flags {
		msg.Flags = append(msg.Flags, string(flag))
	}
	return msg, nil
}

func (s *Session) NativeMove(uid uint32, destination string) (CopyData, error) {
	if !s.caps.Move {
		return CopyData{}, &Error{Kind: ErrorProtocol}
	}
	data, err := s.client.Move(imap.UIDSetNum(imap.UID(uid)), destination).Wait()
	if err != nil {
		return CopyData{}, classify(err, true)
	}
	if data == nil {
		return CopyData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	return validatedCopyData(imap.UID(uid), data.UIDValidity, data.SourceUIDs, data.DestUIDs, false)
}

func (s *Session) Copy(uid uint32, destination string) (CopyData, error) {
	data, err := s.client.Copy(imap.UIDSetNum(imap.UID(uid)), destination).Wait()
	if err != nil {
		return CopyData{}, classify(err, true)
	}
	if data == nil {
		return CopyData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	return validatedCopyData(imap.UID(uid), data.UIDValidity, data.SourceUIDs, data.DestUIDs, true)
}

func validatedCopyData(requested imap.UID, uidValidity uint32, sourceSet, destinationSet imap.NumSet, required bool) (CopyData, error) {
	if sourceSet == nil && destinationSet == nil && uidValidity == 0 && !required {
		return CopyData{}, nil
	}
	if uidValidity == 0 {
		return CopyData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	source, err := scalarUID(sourceSet)
	if err != nil || source != requested {
		return CopyData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	destination, err := scalarUID(destinationSet)
	if err != nil {
		return CopyData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	return CopyData{UIDValidity: uidValidity, DestinationUID: uint32(destination)}, nil
}

func scalarUID(numSet imap.NumSet) (imap.UID, error) {
	set, ok := numSet.(imap.UIDSet)
	if !ok || len(set) != 1 {
		return 0, &Error{Kind: ErrorProtocol}
	}
	uidRange := set[0]
	if uidRange.Start == 0 || uidRange.Stop == 0 || uidRange.Start != uidRange.Stop {
		return 0, &Error{Kind: ErrorProtocol}
	}
	return uidRange.Start, nil
}

func (s *Session) AddDeleted(uid uint32) error {
	err := s.client.Store(imap.UIDSetNum(imap.UID(uid)), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close()
	return classify(err, true)
}

func (s *Session) UIDExpunge(uid uint32) error {
	if !s.caps.UIDPlus {
		return &Error{Kind: ErrorProtocol}
	}
	err := s.client.UIDExpunge(imap.UIDSetNum(imap.UID(uid))).Close()
	return classify(err, true)
}

func (s *Session) Close() error {
	s.once.Do(func() {
		// The context watcher remains active while LOGOUT is in flight. If the
		// context is already canceled, close directly instead of starting a
		// command which can no longer complete within the caller's deadline.
		if s.authenticated && s.bounded && s.ctx.Err() == nil && s.client.State() != imap.ConnStateLogout {
			_ = s.client.Logout().Wait()
		}
		_ = s.client.Close()
		close(s.done)
	})
	return nil
}

// deadlineConn prevents protocol code from clearing or extending the caller's
// absolute deadline. A zero requested deadline means "clear", so it must also
// remain clamped when the context has a deadline.
type deadlineConn struct {
	net.Conn
	deadline time.Time
}

func (c *deadlineConn) clamp(value time.Time) time.Time {
	if c.deadline.IsZero() {
		return value
	}
	if value.IsZero() || c.deadline.Before(value) {
		return c.deadline
	}
	return value
}

func (c *deadlineConn) SetDeadline(value time.Time) error {
	return c.Conn.SetDeadline(c.clamp(value))
}

func (c *deadlineConn) SetReadDeadline(value time.Time) error {
	return c.Conn.SetReadDeadline(c.clamp(value))
}

func (c *deadlineConn) SetWriteDeadline(value time.Time) error {
	return c.Conn.SetWriteDeadline(c.clamp(value))
}

func boundedString(value string) error {
	if len(value) > maxMetadataString {
		return &Error{Kind: ErrorTooLarge}
	}
	return nil
}

func classify(err error, ambiguous bool) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errInboundLimit) {
		return &Error{Kind: ErrorTooLarge, Ambiguous: ambiguous}
	}
	var imapErr *imap.Error
	if errors.As(err, &imapErr) {
		kind := ErrorProtocol
		switch imapErr.Code {
		case imap.ResponseCodeAuthenticationFailed:
			kind = ErrorAuthentication
		case imap.ResponseCodeAuthorizationFailed, imap.ResponseCodeNoPerm, imap.ResponseCodePrivacyRequired:
			kind = ErrorAuthorization
		case imap.ResponseCodeNonExistent:
			kind = ErrorNotFound
		case imap.ResponseCodeAlreadyExists, imap.ResponseCodeInUse:
			kind = ErrorConflict
		case imap.ResponseCodeLimit:
			kind = ErrorRateLimited
		case imap.ResponseCodeUnavailable:
			kind = ErrorUnavailable
		case imap.ResponseCodeTooBig, imap.ResponseCodeOverQuota:
			kind = ErrorTooLarge
		}
		return &Error{Kind: kind}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Kind: ErrorTimeout, Ambiguous: ambiguous}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return &Error{Kind: ErrorUnavailable, Ambiguous: ambiguous}
	}
	return &Error{Kind: ErrorProtocol, Ambiguous: ambiguous}
}

// AppendSent appends one already-built message to the selected Sent mailbox.
// The caller must resolve exactly one SPECIAL-USE Sent target first.
func (s *Session) AppendSent(mailbox string, message []byte) (AppendData, error) {
	command := s.client.Append(mailbox, int64(len(message)), nil)
	if _, err := command.Write(message); err != nil {
		_ = command.Close()
		return AppendData{}, classify(err, true)
	}
	if err := command.Close(); err != nil {
		return AppendData{}, classify(err, true)
	}
	data, err := command.Wait()
	if err != nil {
		return AppendData{}, classify(err, true)
	}
	if data == nil {
		return AppendData{}, &Error{Kind: ErrorProtocol, Ambiguous: true}
	}
	return AppendData{UIDValidity: data.UIDValidity, UID: uint32(data.UID)}, nil
}
