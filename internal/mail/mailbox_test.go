package mail

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/mail/imapadapter"
)

// mailboxService builds a service with the mailbox lifecycle capabilities and
// one fake session.
func mailboxService(t *testing.T, fake *fakeIMAP) *Client {
	t.Helper()
	return mailboxServiceWithMutations(t, fake, false)
}

func mailboxServiceWithMutations(t *testing.T, fake *fakeIMAP, mutations bool) *Client {
	t.Helper()
	service, err := newService(Config{
		Address: "sender@icloud.com", Password: "app-password",
		EnableMailboxWrite: true, EnableMailboxDelete: true,
	},
		func(context.Context) (net.Conn, error) { return fakeConn{}, nil }, nil, mutations, false,
		func(context.Context, net.Conn, string, string) (imapSession, error) { return fake, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func listedMailboxes(names ...string) []imapadapter.Mailbox {
	out := make([]imapadapter.Mailbox, 0, len(names))
	for _, name := range names {
		out = append(out, imapadapter.Mailbox{Name: name, Delimiter: '/'})
	}
	return out
}

func TestCreateMailboxCreatesAndReportsTheDelimiter(t *testing.T) {
	fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects"), selected: imapadapter.SelectedMailbox{UIDValidity: 9}}
	service := mailboxService(t, fake)
	result, err := service.CreateMailbox(context.Background(), CreateMailboxInput{Name: "Projects"})
	if err != nil {
		t.Fatalf("create_mailbox: %v", err)
	}
	if result.Name != "Projects" || result.Delimiter != "/" {
		t.Fatalf("create result = %+v", result)
	}
	if len(fake.createdMailboxes) != 1 || fake.createdMailboxes[0] != "Projects" {
		t.Fatalf("created mailboxes = %v", fake.createdMailboxes)
	}
}

func TestCreateMailboxRejectsASystemName(t *testing.T) {
	for _, name := range []string{"INBOX", "Sent Messages", "Sent", "Drafts", "Deleted Messages",
		"Junk", "Archive", "Messages envoyes", "Brouillons", "INBOX/Sub", "Junk E-mail"} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX")}
			service := mailboxService(t, fake)
			if _, err := service.CreateMailbox(context.Background(), CreateMailboxInput{Name: name}); errorCode(t, err) != CodeValidation {
				t.Fatalf("system name %q accepted: %v", name, err)
			}
			if len(fake.createdMailboxes) != 0 {
				t.Fatalf("system name %q reached the server", name)
			}
		})
	}
}

func TestCreateMailboxNeedsItsCapability(t *testing.T) {
	fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX")}
	service, err := newService(Config{Address: "sender@icloud.com", Password: "app-password"},
		func(context.Context) (net.Conn, error) { return fakeConn{}, nil }, nil, false, false,
		func(context.Context, net.Conn, string, string) (imapSession, error) { return fake, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateMailbox(context.Background(), CreateMailboxInput{Name: "Projects"}); errorCode(t, err) != CodeAuthorization {
		t.Fatalf("create without its capability: %v", err)
	}
	if _, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Projects", ConfirmName: "Projects"}); errorCode(t, err) != CodeAuthorization {
		t.Fatalf("delete without its capability: %v", err)
	}
	if len(fake.createdMailboxes)+len(fake.deletedMailboxes) != 0 {
		t.Fatal("a disabled mailbox capability reached the server")
	}
}

func TestRenameMailboxChecksBothNames(t *testing.T) {
	fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects", "Work")}
	service := mailboxService(t, fake)
	if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: "Work"}); errorCode(t, err) != CodeConflict {
		t.Fatalf("existing destination: %v", err)
	}
	if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Missing", NewName: "Other"}); errorCode(t, err) != CodeNotFound {
		t.Fatalf("missing source: %v", err)
	}
	if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: "Projects"}); errorCode(t, err) != CodeValidation {
		t.Fatalf("unchanged name: %v", err)
	}
	if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: "INBOX"}); errorCode(t, err) != CodeValidation {
		t.Fatalf("system destination: %v", err)
	}
	if len(fake.renamedMailboxes) != 0 {
		t.Fatalf("a rejected rename reached the server: %v", fake.renamedMailboxes)
	}
	fake = &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects")}
	service = mailboxService(t, fake)
	result, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: "Work"})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if result.Name != "Projects" || result.NewName != "Work" {
		t.Fatalf("rename result = %+v", result)
	}
	if len(fake.renamedMailboxes) != 1 || fake.renamedMailboxes[0] != [2]string{"Projects", "Work"} {
		t.Fatalf("renamed mailboxes = %v", fake.renamedMailboxes)
	}
}

func TestCreateMailboxRefusesAnEmptyPathSegment(t *testing.T) {
	for _, name := range []string{"/Projects", "Projects/", "Work//2026"} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects")}
			service := mailboxService(t, fake)
			if _, err := service.CreateMailbox(context.Background(), CreateMailboxInput{Name: name}); errorCode(t, err) != CodeValidation {
				t.Fatalf("path %q accepted: %v", name, err)
			}
			if len(fake.createdMailboxes) != 0 {
				t.Fatalf("path %q reached the server", name)
			}
		})
	}
}

func TestCreateMailboxAcceptsANestedName(t *testing.T) {
	fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects")}
	service := mailboxService(t, fake)
	result, err := service.CreateMailbox(context.Background(), CreateMailboxInput{Name: "Projects/2026"})
	if err != nil {
		t.Fatalf("create nested mailbox: %v", err)
	}
	if result.Delimiter != "/" {
		t.Fatalf("delimiter = %q, want the delimiter that LIST returned", result.Delimiter)
	}
	if len(fake.createdMailboxes) != 1 || fake.createdMailboxes[0] != "Projects/2026" {
		t.Fatalf("created mailboxes = %v", fake.createdMailboxes)
	}
}

func TestCreateMailboxWithoutAHierarchyKeepsTheName(t *testing.T) {
	fake := &fakeIMAP{mailboxes: []imapadapter.Mailbox{{Name: "INBOX"}, {Name: "Projects"}}}
	service := mailboxService(t, fake)
	result, err := service.CreateMailbox(context.Background(), CreateMailboxInput{Name: "Work/2026"})
	if err != nil {
		t.Fatalf("create without a hierarchy delimiter: %v", err)
	}
	if result.Delimiter != "" {
		t.Fatalf("delimiter = %q, want none", result.Delimiter)
	}
	if len(fake.createdMailboxes) != 1 || fake.createdMailboxes[0] != "Work/2026" {
		t.Fatalf("created mailboxes = %v", fake.createdMailboxes)
	}
}

func TestRenameMailboxRefusesAnEmptyPathSegment(t *testing.T) {
	for _, target := range []string{"/Work", "Work/", "a//b"} {
		t.Run(target, func(t *testing.T) {
			fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects", "Work")}
			service := mailboxService(t, fake)
			if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: target}); errorCode(t, err) != CodeValidation {
				t.Fatalf("rename target %q accepted: %v", target, err)
			}
			if len(fake.renamedMailboxes) != 0 {
				t.Fatalf("rename target %q reached the server", target)
			}
		})
	}
}

func TestRenameMailboxRefusesADescendantOfItself(t *testing.T) {
	for _, target := range []string{"Projects/2026", "Projects/2026/Archive"} {
		t.Run(target, func(t *testing.T) {
			fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects")}
			service := mailboxService(t, fake)
			if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: target}); errorCode(t, err) != CodeValidation {
				t.Fatalf("descendant target %q accepted: %v", target, err)
			}
			if len(fake.renamedMailboxes) != 0 {
				t.Fatalf("descendant target %q reached the server", target)
			}
		})
	}
}

func TestRenameMailboxAcceptsANameBelowAnotherMailbox(t *testing.T) {
	fake := &fakeIMAP{mailboxes: listedMailboxes("INBOX", "Projects", "Work")}
	service := mailboxService(t, fake)
	if _, err := service.RenameMailbox(context.Background(), RenameMailboxInput{Name: "Projects", NewName: "Work/2026"}); err != nil {
		t.Fatalf("rename below another mailbox: %v", err)
	}
	if len(fake.renamedMailboxes) != 1 || fake.renamedMailboxes[0] != [2]string{"Projects", "Work/2026"} {
		t.Fatalf("renamed mailboxes = %v", fake.renamedMailboxes)
	}
}

func TestDeleteMailboxRequiresAnEmptyConfirmedMailbox(t *testing.T) {
	fake := &fakeIMAP{
		mailboxes:       listedMailboxes("INBOX", "Projects", "Full"),
		statusByMailbox: map[string]imapadapter.MailboxStatus{"Projects": {Messages: 0}, "Full": {Messages: 3}},
		selected:        imapadapter.SelectedMailbox{UIDValidity: 9},
	}
	service := mailboxService(t, fake)
	if _, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Projects", ConfirmName: "Other"}); errorCode(t, err) != CodeValidation {
		t.Fatalf("confirmation mismatch: %v", err)
	}
	if _, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "INBOX", ConfirmName: "INBOX"}); errorCode(t, err) != CodeValidation {
		t.Fatalf("system mailbox: %v", err)
	}
	if _, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Full", ConfirmName: "Full"}); errorCode(t, err) != CodeConflict {
		t.Fatalf("non-empty mailbox: %v", err)
	}
	if _, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Missing", ConfirmName: "Missing"}); errorCode(t, err) != CodeNotFound {
		t.Fatalf("missing mailbox: %v", err)
	}
	if len(fake.deletedMailboxes) != 0 {
		t.Fatalf("a rejected delete reached the server: %v", fake.deletedMailboxes)
	}
	result, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Projects", ConfirmName: "Projects"})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !result.Deleted || result.Name != "Projects" {
		t.Fatalf("delete result = %+v", result)
	}
	if len(fake.deletedMailboxes) != 1 || fake.deletedMailboxes[0] != "Projects" {
		t.Fatalf("deleted mailboxes = %v", fake.deletedMailboxes)
	}
}

func TestDeleteMailboxReportsAnAmbiguousFailure(t *testing.T) {
	fake := &fakeIMAP{
		mailboxes:       listedMailboxes("INBOX", "Projects"),
		statusByMailbox: map[string]imapadapter.MailboxStatus{"Projects": {Messages: 0}},
		deleteErr:       &imapadapter.Error{Kind: imapadapter.ErrorUnavailable, Ambiguous: true},
	}
	service := mailboxService(t, fake)
	_, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Projects", ConfirmName: "Projects"})
	if errorCode(t, err) != CodeOutcomeUnknown {
		t.Fatalf("ambiguous delete = %v", err)
	}
}

func TestDeleteMailboxRefusesAMailboxWithChildren(t *testing.T) {
	fake := &fakeIMAP{
		mailboxes:         listedMailboxes("INBOX", "Projects"),
		statusByMailbox:   map[string]imapadapter.MailboxStatus{"Projects": {Messages: 0}},
		childrenByMailbox: map[string][]imapadapter.Mailbox{"Projects": listedMailboxes("Projects/2026")},
	}
	service := mailboxService(t, fake)
	_, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Projects", ConfirmName: "Projects"})
	if errorCode(t, err) != CodeConflict {
		t.Fatalf("delete with a child mailbox = %v, want conflict", err)
	}
	if len(fake.deletedMailboxes) != 0 {
		t.Fatalf("a delete with a child mailbox reached the server: %v", fake.deletedMailboxes)
	}
}

func TestDeleteMailboxAcceptsAMailboxWithoutChildren(t *testing.T) {
	fake := &fakeIMAP{
		mailboxes:         listedMailboxes("INBOX", "Projects", "Projects/2026"),
		statusByMailbox:   map[string]imapadapter.MailboxStatus{"Projects/2026": {Messages: 0}},
		childrenByMailbox: map[string][]imapadapter.Mailbox{},
	}
	service := mailboxService(t, fake)
	if _, err := service.DeleteMailbox(context.Background(), DeleteMailboxInput{Name: "Projects/2026", ConfirmName: "Projects/2026"}); err != nil {
		t.Fatalf("delete without children: %v", err)
	}
	if len(fake.deletedMailboxes) != 1 || fake.deletedMailboxes[0] != "Projects/2026" {
		t.Fatalf("deleted mailboxes = %v", fake.deletedMailboxes)
	}
}

func TestGetMailQuotaConvertsUnitsToBytes(t *testing.T) {
	fake := &fakeIMAP{
		caps:  imapadapter.Capabilities{Quota: true},
		quota: imapadapter.Quota{StorageUsage: 1321, StorageLimit: 2147483648},
	}
	service := mailboxService(t, fake)
	result, err := service.GetMailQuota(context.Background())
	if err != nil {
		t.Fatalf("get_mail_quota: %v", err)
	}
	if result.UsedBytes != 1321*1024 || result.LimitBytes != 2147483648*1024 {
		t.Fatalf("quota = %+v", result)
	}
}

func TestGetMailQuotaFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		fake *fakeIMAP
	}{
		{"no capability", &fakeIMAP{}},
		{"quota error", &fakeIMAP{caps: imapadapter.Capabilities{Quota: true}, quotaErr: &imapadapter.Error{Kind: imapadapter.ErrorProtocol}}},
		{"used above limit", &fakeIMAP{caps: imapadapter.Capabilities{Quota: true}, quota: imapadapter.Quota{StorageUsage: 10, StorageLimit: 5}}},
		{"overflow", &fakeIMAP{caps: imapadapter.Capabilities{Quota: true}, quota: imapadapter.Quota{StorageUsage: 1 << 60, StorageLimit: 1 << 60}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			service := mailboxService(t, test.fake)
			_, err := service.GetMailQuota(context.Background())
			if errorCode(t, err) != CodeProtocolError {
				t.Fatalf("code = %v, want protocol_error", err)
			}
		})
	}
}

func TestQuotaBytes(t *testing.T) {
	if value, ok := quotaBytes(0); !ok || value != 0 {
		t.Fatalf("zero quota = %d %v", value, ok)
	}
	if _, ok := quotaBytes(-1); ok {
		t.Fatal("negative quota accepted")
	}
	if _, ok := quotaBytes((1 << 63) / 1024); ok {
		t.Fatal("overflowing quota accepted")
	}
}

func TestProtectedMailboxNames(t *testing.T) {
	for _, name := range []string{"INBOX", "inbox", "Sent Messages", "Drafts", "Deleted Messages",
		"Junk", "Archive", "Flagged", "Trash", "Sent", "Bulk Mail", "Messages envoyes",
		"Messages supprimes", "Indesirables", "Brouillons"} {
		if !isProtectedMailbox(name) {
			t.Fatalf("%q is not protected", name)
		}
	}
	// A name with no iCloud default and no RFC 6154 role is a candidate.
	for _, name := range []string{"Projects", "Work", "Archive 2026", "My INBOX", "Inbox old",
		"Notes", "Templates", "Outbox", "Flagges"} {
		if isProtectedMailbox(name) {
			t.Fatalf("%q is protected without a source", name)
		}
	}
}

func TestSetFlagsColorAndKeywords(t *testing.T) {
	for _, test := range []struct {
		name     string
		input    SetFlagsInput
		expected []string
	}{
		{"orange add", SetFlagsInput{Operation: FlagOperationAdd, Color: ColorOrange}, []string{"\\Flagged", "$MailFlagBit0"}},
		{"green add", SetFlagsInput{Operation: FlagOperationAdd, Color: ColorGreen}, []string{"\\Flagged", "$MailFlagBit0", "$MailFlagBit1"}},
		{"gray add", SetFlagsInput{Operation: FlagOperationAdd, Color: ColorGray}, []string{"\\Flagged", "$MailFlagBit1", "$MailFlagBit2"}},
		{"red add", SetFlagsInput{Operation: FlagOperationAdd, Color: ColorRed}, []string{"\\Flagged"}},
		{"color remove", SetFlagsInput{Operation: FlagOperationRemove, Color: ColorBlue, Flags: []MessageFlag{FlagSeen}},
			[]string{"\\Seen", "$MailFlagBit0", "$MailFlagBit1", "$MailFlagBit2"}},
		{"keywords add", SetFlagsInput{Operation: FlagOperationAdd,
			Flags: []MessageFlag{FlagForwarded, FlagJunk, FlagNotJunk}},
			[]string{"$Forwarded", "$Junk", "$NotJunk"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := protocolDelta(test.input)
			if strings.Join(got, " ") != strings.Join(test.expected, " ") {
				t.Fatalf("delta = %v, want %v", got, test.expected)
			}
		})
	}
}

func TestColorFromFlags(t *testing.T) {
	cases := map[string]MessageColor{
		"\\Flagged":                                           ColorRed,
		"\\Flagged $MailFlagBit0":                             ColorOrange,
		"\\Flagged $MailFlagBit1":                             ColorYellow,
		"\\Flagged $MailFlagBit0 $MailFlagBit1":               ColorGreen,
		"\\Flagged $MailFlagBit2":                             ColorBlue,
		"\\Flagged $MailFlagBit0 $MailFlagBit2":               ColorPurple,
		"\\Flagged $MailFlagBit1 $MailFlagBit2":               ColorGray,
		"\\flagged $mailflagbit1 $mailflagbit2 $MailFlagBit0": "",
	}
	for raw, want := range cases {
		got := colorFromFlags(strings.Fields(raw))
		if want == "" {
			if got != nil {
				t.Fatalf("unknown pattern %q reported color %q", raw, *got)
			}
			continue
		}
		if got == nil || *got != want {
			t.Fatalf("pattern %q = %v, want %s", raw, got, want)
		}
	}
	if got := colorFromFlags([]string{"$MailFlagBit2"}); got != nil {
		t.Fatalf("bits without Flagged reported color %q", *got)
	}
}

func TestPublicFlagsMapKeywords(t *testing.T) {
	flags := publicFlags([]string{"\\Seen", "$Forwarded", "NotJunk", "$NotJunk", "$Junk", "$MailFlagBit2", "\\Flagged"})
	want := []MessageFlag{FlagFlagged, FlagForwarded, FlagJunk, FlagNotJunk, FlagSeen}
	if strings.Join(flagsToStrings(flags), " ") != strings.Join(flagsToStrings(want), " ") {
		t.Fatalf("flags = %v, want %v", flags, want)
	}
}

func flagsToStrings(flags []MessageFlag) []string {
	out := make([]string, len(flags))
	for i, flag := range flags {
		out[i] = string(flag)
	}
	return out
}

func TestSetMessageFlagsValidation(t *testing.T) {
	base := SetFlagsInput{Mailbox: "INBOX", UIDValidity: 9, UID: 2, Operation: FlagOperationAdd}
	for _, test := range []struct {
		name  string
		input SetFlagsInput
	}{
		{"nothing to change", base},
		{"unknown color", func() SetFlagsInput { in := base; in.Color = "teal"; return in }()},
		{"unknown flag", func() SetFlagsInput { in := base; in.Flags = []MessageFlag{"deleted"}; return in }()},
		{"duplicate flag", func() SetFlagsInput { in := base; in.Flags = []MessageFlag{FlagSeen, FlagSeen}; return in }()},
		{"too many flags", func() SetFlagsInput {
			in := base
			in.Flags = []MessageFlag{FlagSeen, FlagFlagged, FlagAnswered, FlagForwarded, FlagJunk, FlagNotJunk, FlagSeen}
			return in
		}()},
		{"unknown operation", func() SetFlagsInput {
			in := base
			in.Operation = "replace"
			in.Flags = []MessageFlag{FlagSeen}
			return in
		}()},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateFlags(test.input); errorCode(t, err) != CodeValidation {
				t.Fatalf("code = %v, want validation", err)
			}
		})
	}
	valid := base
	valid.Flags = []MessageFlag{FlagForwarded}
	valid.Color = ColorPurple
	if err := validateFlags(valid); err != nil {
		t.Fatalf("valid flag request rejected: %v", err)
	}
	colorOnly := base
	colorOnly.Color = ColorRed
	if err := validateFlags(colorOnly); err != nil {
		t.Fatalf("color-only request rejected: %v", err)
	}
}

func TestSetMessageFlagsSendsTheColorKeywords(t *testing.T) {
	fake := &fakeIMAP{
		selected: imapadapter.SelectedMailbox{UIDValidity: 9},
		flags:    imapadapter.Message{UID: 2, Flags: []string{"\\Flagged", "$MailFlagBit0"}},
	}
	service := mailboxServiceWithMutations(t, fake, true)
	result, err := service.SetMessageFlags(context.Background(), SetFlagsInput{
		Mailbox: "INBOX", UIDValidity: 9, UID: 2, Operation: FlagOperationAdd, Color: ColorOrange,
	})
	if err != nil {
		t.Fatalf("set_message_flags: %v", err)
	}
	if result.Color == nil || *result.Color != ColorOrange {
		t.Fatalf("result color = %v", result.Color)
	}
	operations := strings.Join(fake.log, ",")
	if !strings.Contains(operations, "store-delta") {
		t.Fatalf("no STORE sent: %s", operations)
	}
}
