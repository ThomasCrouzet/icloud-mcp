package mail

import (
	"context"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/mail/imapadapter"
)

// protectedMailboxNames is the closed list of system mailbox names that the
// mailbox lifecycle tools never rename or delete.
//
// iCloud advertises no SPECIAL-USE role and rejects both LIST forms that ask for
// one, so the client cannot learn a mailbox purpose from the protocol. A rename
// or a delete of a real system mailbox is destructive and irreversible, so the
// list stays fail-closed by name.
//
// Two sources define the list. Each group below names its source. A name with no
// source in either group stays out. A name outside the list is still subject to
// the scope, the confirmation, and the empty-mailbox check.
var protectedMailboxNames = map[string]bool{
	// iCloud Inbox. RFC 3501 section 5.1 reserves INBOX in every letter case.
	"inbox": true,

	// iCloud Sent. The rest are the names that Apple Mail displays for it.
	"sent": true, "sent messages": true, "sent items": true,
	"messages envoyes": true, "gesendet": true, "enviados": true, "inviati": true,

	// iCloud Drafts, then the Apple Mail display names.
	"drafts": true, "brouillons": true, "entwurfe": true, "borradores": true, "bozze": true,

	// iCloud Deleted Messages, then the Apple Mail display names. The RFC 6154
	// Trash role name is in this group.
	"deleted messages": true, "trash": true, "bin": true,
	"messages supprimes": true, "papierkorb": true, "eliminados": true, "cestino": true,

	// iCloud Junk, then the Apple Mail display names.
	"junk": true, "junk e-mail": true, "spam": true, "bulk mail": true,
	"indesirables": true, "unerwunscht": true, "correo no deseado": true, "posta indesiderata": true,

	// iCloud Archive, then the Apple Mail display names.
	"archive": true, "archives": true, "archiv": true, "archivo": true, "archivio": true,

	// The RFC 6154 Flagged role name, which iCloud also uses.
	"flagged": true,
}

// accentFold maps the accented letters of the localized system mailbox names to
// their plain ASCII letter. The keys are escapes, so this file stays ASCII.
var accentFold = map[rune]rune{
	'\u00e0': 'a', '\u00e2': 'a', '\u00e4': 'a',
	'\u00e7': 'c',
	'\u00e8': 'e', '\u00e9': 'e', '\u00ea': 'e', '\u00eb': 'e',
	'\u00ee': 'i', '\u00ef': 'i',
	'\u00f1': 'n',
	'\u00f4': 'o', '\u00f6': 'o',
	'\u00f9': 'u', '\u00fb': 'u', '\u00fc': 'u',
}

// foldMailboxName folds one mailbox name for the protected-name comparison. It
// lowercases the name and removes accents from the localized system names.
func foldMailboxName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var folded strings.Builder
	folded.Grow(len(name))
	for _, r := range name {
		if plain, ok := accentFold[r]; ok {
			r = plain
		}
		folded.WriteRune(r)
	}
	return folded.String()
}

// isProtectedMailbox reports whether a name belongs to a system mailbox.
// A path below a system mailbox inherits the protection of its first segment.
func isProtectedMailbox(name string) bool {
	folded := foldMailboxName(name)
	if protectedMailboxNames[folded] {
		return true
	}
	if first, _, nested := strings.Cut(folded, "/"); nested {
		return protectedMailboxNames[first]
	}
	return false
}

// mailboxDelimiters returns the distinct non-zero hierarchy delimiters of a
// bounded LIST response. iCloud returns one delimiter, `/`. A server without a
// hierarchy returns none, and a mailbox name then needs no path check.
func mailboxDelimiters(mailboxes []imapadapter.Mailbox) []rune {
	var delimiters []rune
	for _, mailbox := range mailboxes {
		if mailbox.Delimiter == 0 {
			continue
		}
		known := false
		for _, seen := range delimiters {
			if seen == mailbox.Delimiter {
				known = true
				break
			}
		}
		if !known {
			delimiters = append(delimiters, mailbox.Delimiter)
		}
	}
	return delimiters
}

// delimiterText returns the reported hierarchy delimiter, or an empty string
// when the server has no hierarchy.
func delimiterText(delimiters []rune) string {
	if len(delimiters) == 0 {
		return ""
	}
	return string(delimiters[0])
}

// CreateMailbox creates one mailbox. It never creates a system mailbox name,
// because such a name would collide with a real one.
func (s *Client) CreateMailbox(ctx context.Context, input CreateMailboxInput) (CreateMailboxResult, error) {
	if err := validateMailbox(input.Name); err != nil {
		return CreateMailboxResult{}, err
	}
	if isProtectedMailbox(input.Name) {
		return CreateMailboxResult{}, validationError("a system mailbox name cannot be created")
	}
	if !s.mailboxWriteEnabled {
		return CreateMailboxResult{}, newError(CodeAuthorization, "mailbox creation is disabled")
	}
	value, err := s.runMutation(ctx, "Creating the mailbox may have succeeded. List mailboxes before another create.", func(session imapSession, phase *imapMutationPhase) (any, error) {
		mailboxes, err := boundedMailboxList(session)
		if err != nil {
			return nil, err
		}
		delimiters := mailboxDelimiters(mailboxes)
		if err := validateMailboxPath(input.Name, delimiters); err != nil {
			return nil, err
		}
		phase.dispatched = true
		if err := session.CreateMailbox(input.Name); err != nil {
			return nil, err
		}
		return CreateMailboxResult{Name: input.Name, Delimiter: delimiterText(delimiters)}, nil
	})
	if err != nil {
		return CreateMailboxResult{}, err
	}
	return value.(CreateMailboxResult), nil
}

// RenameMailbox renames one mailbox that is not a system mailbox. The
// destination must not name an existing mailbox and must not be a system name.
func (s *Client) RenameMailbox(ctx context.Context, input RenameMailboxInput) (RenameMailboxResult, error) {
	if err := validateMailbox(input.Name); err != nil {
		return RenameMailboxResult{}, err
	}
	if err := validateMailbox(input.NewName); err != nil {
		return RenameMailboxResult{}, err
	}
	if input.Name == input.NewName {
		return RenameMailboxResult{}, validationError("new_name must differ from name")
	}
	if isProtectedMailbox(input.Name) || isProtectedMailbox(input.NewName) {
		return RenameMailboxResult{}, validationError("a system mailbox name can be neither renamed nor created")
	}
	if !s.mailboxWriteEnabled {
		return RenameMailboxResult{}, newError(CodeAuthorization, "mailbox rename is disabled")
	}
	const reconciliation = "A rename may have succeeded. List mailboxes before another rename."
	value, err := s.runMutation(ctx, reconciliation, func(session imapSession, phase *imapMutationPhase) (any, error) {
		mailboxes, err := boundedMailboxList(session)
		if err != nil {
			return nil, err
		}
		if !selectableMailbox(mailboxes, input.Name) {
			return nil, newError(CodeNotFound, "source mailbox was not returned as selectable by LIST")
		}
		delimiters := mailboxDelimiters(mailboxes)
		if err := validateMailboxPath(input.NewName, delimiters); err != nil {
			return nil, err
		}
		if err := validateRenameTarget(input.Name, input.NewName, delimiters); err != nil {
			return nil, err
		}
		for _, mailbox := range mailboxes {
			if mailbox.Name == input.NewName {
				return nil, newError(CodeConflict, "destination mailbox already exists")
			}
		}
		phase.dispatched = true
		if err := session.RenameMailbox(input.Name, input.NewName); err != nil {
			return nil, err
		}
		return RenameMailboxResult{Name: input.Name, NewName: input.NewName}, nil
	})
	if err != nil {
		return RenameMailboxResult{}, err
	}
	return value.(RenameMailboxResult), nil
}

// refuseMailboxWithChildren refuses a delete when the server reports a mailbox
// below the name. RFC 3501 section 6.3.4 makes a delete of a parent with
// inferior names an error, and a server can then leave a selectable residue.
func refuseMailboxWithChildren(session imapSession, name string, delimiters []rune) error {
	for _, delimiter := range delimiters {
		children, err := session.ListChildren(name, delimiter)
		if err != nil {
			return err
		}
		if len(children) > 0 {
			return newError(CodeConflict, "mailbox has child mailboxes; rename or delete them first")
		}
	}
	return nil
}

// DeleteMailbox deletes one empty mailbox. The caller repeats the exact name and
// the mailbox must report a zero message count.
func (s *Client) DeleteMailbox(ctx context.Context, input DeleteMailboxInput) (DeleteMailboxResult, error) {
	if err := validateMailbox(input.Name); err != nil {
		return DeleteMailboxResult{}, err
	}
	if input.ConfirmName != input.Name {
		return DeleteMailboxResult{}, validationError("confirm_name must equal the exact mailbox name")
	}
	if isProtectedMailbox(input.Name) {
		return DeleteMailboxResult{}, validationError("a system mailbox cannot be deleted")
	}
	if !s.mailboxDeleteEnabled {
		return DeleteMailboxResult{}, newError(CodeAuthorization, "mailbox deletion is disabled")
	}
	const reconciliation = "A delete may have succeeded. List mailboxes before another delete."
	value, err := s.runMutation(ctx, reconciliation, func(session imapSession, phase *imapMutationPhase) (any, error) {
		mailboxes, err := boundedMailboxList(session)
		if err != nil {
			return nil, err
		}
		if !selectableMailbox(mailboxes, input.Name) {
			return nil, newError(CodeNotFound, "mailbox was not returned as selectable by LIST")
		}
		if err := refuseMailboxWithChildren(session, input.Name, mailboxDelimiters(mailboxes)); err != nil {
			return nil, err
		}
		status, err := session.StatusMessages(input.Name)
		if err != nil {
			return nil, err
		}
		if status.Messages != 0 {
			return nil, newError(CodeConflict, "mailbox is not empty; move or remove its messages first")
		}
		phase.dispatched = true
		if err := session.DeleteMailbox(input.Name); err != nil {
			return nil, err
		}
		return DeleteMailboxResult{Name: input.Name, Deleted: true}, nil
	})
	if err != nil {
		return DeleteMailboxResult{}, err
	}
	return value.(DeleteMailboxResult), nil
}

// GetMailQuota reads the account storage quota. The IMAP value is in 1024-octet
// units and the result is in bytes.
func (s *Client) GetMailQuota(ctx context.Context) (QuotaResult, error) {
	value, err := s.read(ctx, func(session imapSession) (any, error) {
		if !session.Capabilities().Quota {
			return nil, newError(CodeProtocolError, "the mail server does not advertise the QUOTA extension")
		}
		quota, err := session.QuotaRoot("INBOX")
		if err != nil {
			return nil, err
		}
		used, ok := quotaBytes(quota.StorageUsage)
		if !ok {
			return nil, &imapadapter.Error{Kind: imapadapter.ErrorProtocol}
		}
		limit, ok := quotaBytes(quota.StorageLimit)
		if !ok || limit < used {
			return nil, &imapadapter.Error{Kind: imapadapter.ErrorProtocol}
		}
		return QuotaResult{UsedBytes: used, LimitBytes: limit}, nil
	})
	if err != nil {
		return QuotaResult{}, err
	}
	return value.(QuotaResult), nil
}

// quotaBytes converts one 1024-octet quota value to bytes and rejects a negative
// or overflowing value.
func quotaBytes(kib int64) (int64, bool) {
	if kib < 0 || kib > (1<<63-1)/1024 {
		return 0, false
	}
	return kib * 1024, true
}
