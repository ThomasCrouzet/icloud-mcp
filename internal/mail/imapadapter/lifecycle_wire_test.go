package imapadapter

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

// cannedIMAP answers a fixed greeting and one canned reply per command verb.
// It records every command line so a test can assert the exact wire form.
type cannedIMAP struct {
	mu       sync.Mutex
	commands []string
	replies  map[string]string
	// decline maps a command verb to a tagged refusal text.
	decline map[string]string
}

// serve runs one scripted session on conn until the peer closes.
func (s *cannedIMAP) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	write := func(text string) bool {
		_, err := conn.Write([]byte(text))
		return err == nil
	}
	if !write("* OK [CAPABILITY IMAP4rev1 UIDPLUS QUOTA] scripted ready\r\n") {
		return
	}
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return
		}
		tag, verb := fields[0], strings.ToUpper(fields[1])
		key := verb
		if verb == "UID" && len(fields) > 2 {
			key = "UID " + strings.ToUpper(fields[2])
		}
		s.mu.Lock()
		s.commands = append(s.commands, line)
		reply, scripted := s.replies[key]
		refusal, declined := s.decline[key]
		s.mu.Unlock()
		switch {
		case verb == "LOGIN":
			if !write(tag + " OK [CAPABILITY IMAP4rev1 UIDPLUS QUOTA] authenticated\r\n") {
				return
			}
		case declined:
			if !write(tag + " " + refusal + "\r\n") {
				return
			}
		case scripted:
			if !write(reply + tag + " OK scripted\r\n") {
				return
			}
		case verb == "LOGOUT":
			_ = write("* BYE closing\r\n" + tag + " OK logout\r\n")
			return
		default:
			if !write(tag + " OK scripted\r\n") {
				return
			}
		}
	}
}

// cannedSession starts one session against a scripted server.
func cannedSession(t *testing.T, script *cannedIMAP) (*Session, func()) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	go script.serve(serverConn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	session, err := NewSession(ctx, clientConn, "sender@example.test", "app-password")
	if err != nil {
		cancel()
		t.Fatalf("scripted session: %v", err)
	}
	return session, func() {
		_ = session.Close()
		cancel()
	}
}

func (s *cannedIMAP) sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.commands, "\n")
}

func TestQuotaRootReadsTheStorageResource(t *testing.T) {
	script := &cannedIMAP{replies: map[string]string{
		"GETQUOTAROOT": "* QUOTAROOT \"INBOX\" \"fixture-root\"\r\n* QUOTA \"fixture-root\" (STORAGE 1321 2147483648)\r\n",
	}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	quota, err := session.QuotaRoot("INBOX")
	if err != nil {
		t.Fatalf("quota root: %v", err)
	}
	if quota.StorageUsage != 1321 || quota.StorageLimit != 2147483648 {
		t.Fatalf("quota = %+v", quota)
	}
	if !strings.Contains(script.sent(), "GETQUOTAROOT") {
		t.Fatalf("no GETQUOTAROOT command: %s", script.sent())
	}
}

func TestQuotaRootFailsClosedWithoutAStorageResource(t *testing.T) {
	for name, reply := range map[string]string{
		"no quota":      "* QUOTAROOT \"INBOX\"\r\n",
		"other storage": "* QUOTA \"fixture-root\" (MESSAGE 1 2)\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			script := &cannedIMAP{replies: map[string]string{"GETQUOTAROOT": reply}}
			session, closeSession := cannedSession(t, script)
			defer closeSession()
			if _, err := session.QuotaRoot("INBOX"); !isAdapterKind(err, ErrorProtocol) {
				t.Fatalf("error = %v, want protocol", err)
			}
		})
	}
}

func TestQuotaRootRequiresTheCapability(t *testing.T) {
	script := &cannedIMAP{replies: map[string]string{
		"GETQUOTAROOT": "* QUOTA \"fixture-root\" (STORAGE 1 2)\r\n",
	}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	session.caps.Quota = false
	if _, err := session.QuotaRoot("INBOX"); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("error = %v, want protocol", err)
	}
	if strings.Contains(script.sent(), "GETQUOTAROOT") {
		t.Fatal("a missing capability still sent GETQUOTAROOT")
	}
	if _, err := session.QuotaRoot(""); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("empty mailbox error = %v", err)
	}
}

func TestMailboxLifecycleCommands(t *testing.T) {
	script := &cannedIMAP{replies: map[string]string{
		"STATUS": "* STATUS \"Projects\" (MESSAGES 3)\r\n",
	}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	if err := session.CreateMailbox("Work"); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := session.RenameMailbox("Work", "Projects"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	status, err := session.StatusMessages("Projects")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Messages != 3 {
		t.Fatalf("status = %+v", status)
	}
	if err := session.DeleteMailbox("Projects"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	sent := script.sent()
	for _, want := range []string{"CREATE \"Work\"", "RENAME \"Work\" \"Projects\"", "STATUS \"Projects\"", "DELETE \"Projects\""} {
		if !strings.Contains(sent, want) {
			t.Fatalf("command %q missing from:\n%s", want, sent)
		}
	}
	if strings.Contains(sent, "EXPUNGE") {
		t.Fatalf("mailbox lifecycle sent an expunge:\n%s", sent)
	}
}

func TestMailboxLifecycleClassifiesRefusals(t *testing.T) {
	for name, test := range map[string]struct {
		verb string
		text string
		want ErrorKind
	}{
		"exists":    {"CREATE", "NO [ALREADYEXISTS] exists", ErrorConflict},
		"in use":    {"RENAME", "NO [INUSE] busy", ErrorConflict},
		"missing":   {"DELETE", "NO [NONEXISTENT] missing", ErrorNotFound},
		"forbidden": {"CREATE", "NO [NOPERM] denied", ErrorAuthorization},
	} {
		t.Run(name, func(t *testing.T) {
			script := &cannedIMAP{decline: map[string]string{test.verb: test.text}}
			session, closeSession := cannedSession(t, script)
			defer closeSession()
			var err error
			switch test.verb {
			case "CREATE":
				err = session.CreateMailbox("Work")
			case "RENAME":
				err = session.RenameMailbox("Work", "Projects")
			case "DELETE":
				err = session.DeleteMailbox("Work")
			}
			if !isAdapterKind(err, test.want) {
				t.Fatalf("error = %v, want kind %d", err, test.want)
			}
		})
	}
}

func TestMailboxLifecycleRejectsEmptyNames(t *testing.T) {
	script := &cannedIMAP{}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	if err := session.CreateMailbox(""); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("empty create = %v", err)
	}
	if err := session.RenameMailbox("Work", ""); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("empty rename target = %v", err)
	}
	if err := session.DeleteMailbox(""); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("empty delete = %v", err)
	}
	if _, err := session.StatusMessages(""); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("empty status = %v", err)
	}
	if sent := script.sent(); strings.Contains(sent, "CREATE") || strings.Contains(sent, "DELETE") || strings.Contains(sent, "STATUS") {
		t.Fatalf("an empty name reached the wire:\n%s", sent)
	}
}

func TestListChildrenUsesTheHierarchyPattern(t *testing.T) {
	script := &cannedIMAP{replies: map[string]string{
		"LIST": "* LIST (\\HasNoChildren) \"/\" \"Projects/2026\"\r\n",
	}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	children, err := session.ListChildren("Projects", '/')
	if err != nil {
		t.Fatalf("list children: %v", err)
	}
	if len(children) != 1 || children[0].Name != "Projects/2026" {
		t.Fatalf("children = %+v", children)
	}
	if sent := script.sent(); !strings.Contains(sent, "LIST \"\" \"Projects/%\"") {
		t.Fatalf("hierarchy pattern missing from:\n%s", sent)
	}
}

func TestListChildrenRejectsAMissingNameOrDelimiter(t *testing.T) {
	script := &cannedIMAP{}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	if _, err := session.ListChildren("", '/'); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("empty name = %v", err)
	}
	if _, err := session.ListChildren("Projects", 0); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("missing delimiter = %v", err)
	}
	if sent := script.sent(); strings.Contains(sent, "LIST") {
		t.Fatalf("an invalid child lookup reached the wire:\n%s", sent)
	}
}

func TestSearchHeaderSendsOneBoundedWindow(t *testing.T) {
	script := &cannedIMAP{replies: map[string]string{
		"UID SEARCH": "* SEARCH 4 2 3\r\n",
	}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	uids, err := session.SearchHeader(HeaderSearchRequest{UIDMin: 1, UIDMax: 400, Key: "References", Value: "<root@example.test>"})
	if err != nil {
		t.Fatalf("search header: %v", err)
	}
	if len(uids) != 3 || uids[0] != 2 || uids[1] != 3 || uids[2] != 4 {
		t.Fatalf("uids = %v, want ascending 2 3 4", uids)
	}
	sent := script.sent()
	upper := strings.ToUpper(sent)
	if !strings.Contains(upper, "UID SEARCH") || !strings.Contains(upper, "HEADER") || !strings.Contains(sent, "References") {
		t.Fatalf("unexpected search command:\n%s", sent)
	}
}

func TestSearchHeaderRejectsUnsafeRequests(t *testing.T) {
	script := &cannedIMAP{}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	for name, request := range map[string]HeaderSearchRequest{
		"unknown key":     {UIDMin: 1, UIDMax: 10, Key: "Subject", Value: "x"},
		"empty value":     {UIDMin: 1, UIDMax: 10, Key: "References", Value: ""},
		"zero minimum":    {UIDMin: 0, UIDMax: 10, Key: "References", Value: "<a@b>"},
		"inverted window": {UIDMin: 10, UIDMax: 1, Key: "References", Value: "<a@b>"},
		"wide window":     {UIDMin: 1, UIDMax: maxSearchWindowUIDs + 1, Key: "References", Value: "<a@b>"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := session.SearchHeader(request); !isAdapterKind(err, ErrorProtocol) && !isAdapterKind(err, ErrorTooLarge) {
				t.Fatalf("error = %v, want protocol or size", err)
			}
		})
	}
	if sent := script.sent(); strings.Contains(sent, "SEARCH") {
		t.Fatalf("an invalid request reached the wire:\n%s", sent)
	}
}

func TestSearchHeaderProtocolFailure(t *testing.T) {
	script := &cannedIMAP{decline: map[string]string{"UID SEARCH": "BAD refused"}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	if _, err := session.SearchHeader(HeaderSearchRequest{UIDMin: 1, UIDMax: 10, Key: "Message-ID", Value: "<a@b>"}); !isAdapterKind(err, ErrorProtocol) {
		t.Fatalf("error = %v, want protocol", err)
	}
}

func TestParseThreadHeadersIsTolerant(t *testing.T) {
	headers := []byte("Message-ID: <self@example.test>\r\n" +
		"In-Reply-To: <parent@example.test>\r\n" +
		"References: <root@example.test> <parent@example.test>\r\n" +
		"Reply-To: Reply Person <reply@example.test>\r\n\r\n")
	parsed := parseThreadHeaders(headers)
	if parsed.MessageID != "<self@example.test>" {
		t.Fatalf("message id = %q", parsed.MessageID)
	}
	if len(parsed.References) != 2 || parsed.References[0] != "<root@example.test>" {
		t.Fatalf("references = %v", parsed.References)
	}
	if len(parsed.InReplyTo) != 1 || parsed.InReplyTo[0] != "<parent@example.test>" {
		t.Fatalf("in-reply-to = %v", parsed.InReplyTo)
	}
	if len(parsed.ReplyTo) != 1 || parsed.ReplyTo[0].Address != "reply@example.test" {
		t.Fatalf("reply-to = %+v", parsed.ReplyTo)
	}
}

func TestParseThreadHeadersIgnoresBrokenValues(t *testing.T) {
	headers := []byte("Message-ID: not-an-id\r\n" +
		"References: <ok@example.test> <> <no@at> <\x01bad@example.test> plain\r\n\r\n")
	parsed := parseThreadHeaders(headers)
	if parsed.MessageID != "" {
		t.Fatalf("broken message id accepted: %q", parsed.MessageID)
	}
	// A bare identifier with an at sign is still a legal msg-id shape, so only
	// the empty value, the value without an at sign, and the control byte are
	// dropped.
	if len(parsed.References) != 2 || parsed.References[0] != "<ok@example.test>" || parsed.References[1] != "<no@at>" {
		t.Fatalf("references = %v", parsed.References)
	}
	if parsed := parseThreadHeaders([]byte("Not a header block")); parsed.MessageID != "" || len(parsed.References) != 0 {
		t.Fatalf("unparsable header block produced %+v", parsed)
	}
}

func TestThreadIDsBoundTheList(t *testing.T) {
	var builder strings.Builder
	for index := 0; index < maxThreadIDs+10; index++ {
		fmt.Fprintf(&builder, "<id%d@example.test> ", index)
	}
	ids := threadIDs(builder.String())
	if len(ids) != maxThreadIDs {
		t.Fatalf("thread ids = %d, want %d", len(ids), maxThreadIDs)
	}
	if ids := threadIDs(strings.Repeat("<a@b> ", 2)); len(ids) != 2 {
		t.Fatalf("repeated ids = %v", ids)
	}
	if ids := threadIDs(""); ids != nil {
		t.Fatalf("empty value = %v", ids)
	}
}

func TestSearchHeaderRefusalIsClassified(t *testing.T) {
	script := &cannedIMAP{decline: map[string]string{"UID SEARCH": "NO [LIMIT] slow down"}}
	session, closeSession := cannedSession(t, script)
	defer closeSession()
	_, err := session.SearchHeader(HeaderSearchRequest{UIDMin: 1, UIDMax: 5, Key: "References", Value: "<a@b>"})
	if !isAdapterKind(err, ErrorRateLimited) {
		t.Fatalf("error = %v, want rate limited", err)
	}
	var typed *Error
	if !errors.As(err, &typed) || typed.Ambiguous {
		t.Fatalf("read search marked ambiguous: %+v", typed)
	}
	if got := session.Capabilities(); !got.Quota {
		t.Fatalf("capabilities = %+v", got)
	}
	_ = imap.CapQuota
}
