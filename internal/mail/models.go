// Package mail implements bounded iCloud Mail access over IMAP and SMTP.
package mail

import (
	"context"
	"time"
)

const (
	MaxMailboxes       = 200
	MaxSearchResults   = 50
	MaxSearchValue     = 512
	MaxUIDsScanned     = 50_000
	DefaultBodyBytes   = 100 * 1024
	MaxBodyBytes       = 200 * 1024
	MaxWireBodyBytes   = 512 * 1024
	MaxHeaderBytes     = 64 * 1024
	MaxMIMEParts       = 200
	MaxMIMEDepth       = 20
	MaxAddresses       = 100
	MaxAttachments     = 100
	MaxMetadataString  = 4 * 1024
	MaxRecipients      = 50
	MaxSubjectBytes    = 998
	MaxSendBodyBytes   = 100 * 1024
	MaxEncodedMessage  = 256 * 1024
	MaxResultBytes     = 256 * 1024
	MaxIMAPSessionRead = 4 * 1024 * 1024

	// Thread limits. A thread read stays inside one tool deadline because the
	// number of mailboxes, expanded message identifiers, and header searches
	// is fixed here, not by the conversation.
	MaxThreadMailboxes     = 2
	MaxThreadMessages      = 50
	MaxThreadIDs           = 6
	MaxThreadSearches      = 12
	MaxThreadSearchWindows = 4
	// ThreadSearchWindow is the UID width of one header search.
	ThreadSearchWindow = 5000

	// MaxFlagsPerStore bounds one flag delta. The seven colors use at most
	// three keywords, and the five other flags add one each.
	MaxFlagsPerStore = 10
)

// Config contains the immutable service settings. NewService copies it.
type Config struct {
	Address         string          `json:"-"`
	From            string          `json:"-"` // optional sender; empty means Address
	Password        string          `json:"-"`
	RecipientPolicy RecipientPolicy `json:"-"`
	EnableSentCopy  bool            `json:"-"`
	ArchiveScope    []string        `json:"-"`
	// Attachment and draft capabilities. Each is off unless granted.
	EnableAttachmentRead bool     `json:"-"`
	EnableAttachmentSend bool     `json:"-"`
	EnableDrafts         bool     `json:"-"`
	DraftsScope          []string `json:"-"`
	// DraftsReadScope is the mail.read scope. A draft must stay readable, so
	// the Drafts mailbox must pass both scopes.
	DraftsReadScope []string `json:"-"`
	// DraftsMailbox names the Drafts mailbox only when the server marks no
	// mailbox with SPECIAL-USE \Drafts. iCloud does not mark it.
	DraftsMailbox string `json:"-"`
	// Mailbox lifecycle capabilities. Each one has its own permission token, so
	// neither follows the flag mutation switch or the archive capability.
	EnableMailboxWrite  bool `json:"-"`
	EnableMailboxDelete bool `json:"-"`
}

// Mailbox is one bounded LIST response item. Delimiter is empty when the
// server returned NIL.
type Mailbox struct {
	Name        string   `json:"name"`
	Delimiter   string   `json:"delimiter,omitempty"`
	Attributes  []string `json:"attributes,omitempty"`
	AccessModes []string `json:"accessModes,omitempty"`
}

type ListMailboxesResult struct {
	Mailboxes []Mailbox `json:"mailboxes"`
	Truncated bool      `json:"truncated,omitempty"`
}

// Address is a modeled envelope address. Group markers are never returned.
type Address struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

// MessageFlag is one exposed message flag. The three system flags keep the
// names that earlier versions published. The keyword flags have the same
// public spelling as the system flags.
type MessageFlag string

const (
	FlagSeen      MessageFlag = "seen"
	FlagFlagged   MessageFlag = "flagged"
	FlagAnswered  MessageFlag = "answered"
	FlagForwarded MessageFlag = "forwarded"
	FlagJunk      MessageFlag = "junk"
	FlagNotJunk   MessageFlag = "not_junk"
)

// MessageColor is one Apple Mail flag color. Apple Mail stores the color as
// three IMAP keywords ($MailFlagBit0, $MailFlagBit1, $MailFlagBit2) on a
// message that also has \Flagged. Draft-eggert-mailflagcolors-00 registers the
// keywords and their bit pattern.
type MessageColor string

const (
	ColorRed    MessageColor = "red"
	ColorOrange MessageColor = "orange"
	ColorYellow MessageColor = "yellow"
	ColorGreen  MessageColor = "green"
	ColorBlue   MessageColor = "blue"
	ColorPurple MessageColor = "purple"
	ColorGray   MessageColor = "gray"
)

// ColorKeywords returns the keyword bit pattern of one color, innermost first.
// Red is the flagged state with no bit keyword, as the draft defines it.
func ColorKeywords(color MessageColor) ([]string, bool) {
	switch color {
	case ColorRed:
		return nil, true
	case ColorOrange:
		return []string{"$MailFlagBit0"}, true
	case ColorYellow:
		return []string{"$MailFlagBit1"}, true
	case ColorGreen:
		return []string{"$MailFlagBit0", "$MailFlagBit1"}, true
	case ColorBlue:
		return []string{"$MailFlagBit2"}, true
	case ColorPurple:
		return []string{"$MailFlagBit0", "$MailFlagBit2"}, true
	case ColorGray:
		return []string{"$MailFlagBit1", "$MailFlagBit2"}, true
	default:
		return nil, false
	}
}

// colorKeywords is the full set of color bit keywords. A color change always
// clears all three before it sets the new pattern.
var colorKeywords = []string{"$MailFlagBit0", "$MailFlagBit1", "$MailFlagBit2"}

type MessageSummary struct {
	Mailbox     string        `json:"mailbox"`
	UIDValidity uint32        `json:"uidValidity"`
	UID         uint32        `json:"uid"`
	Flags       []MessageFlag `json:"flags,omitempty"`
	// Color is present only when the message carries the Flagged flag and one
	// valid bit pattern, so it never invents a color.
	Color        *MessageColor `json:"color,omitempty"`
	From         []Address     `json:"from,omitempty"`
	To           []Address     `json:"to,omitempty"`
	Cc           []Address     `json:"cc,omitempty"`
	Subject      string        `json:"subject,omitempty"`
	InternalDate time.Time     `json:"internalDate"`
	HeaderDate   *time.Time    `json:"headerDate,omitempty"`
	Size         int64         `json:"size,omitempty"`
	MessageID    string        `json:"messageId,omitempty"`
	ModSeq       uint64        `json:"modSeq,omitempty"`
}

type SearchInput struct {
	Mailbox     string    `json:"mailbox"`
	Query       string    `json:"query,omitempty"`
	From        string    `json:"from,omitempty"`
	To          string    `json:"to,omitempty"`
	Subject     string    `json:"subject,omitempty"`
	Since       time.Time `json:"since,omitempty"`
	Before      time.Time `json:"before,omitempty"`
	UnseenOnly  bool      `json:"unseen_only,omitempty"`
	FlaggedOnly bool      `json:"flagged_only,omitempty"`
	BeforeUID   uint32    `json:"before_uid,omitempty"`
	UIDValidity uint32    `json:"uid_validity,omitempty"`
	Limit       int       `json:"limit,omitempty"`
}

type SearchResult struct {
	Messages         []MessageSummary `json:"messages"`
	UIDValidity      uint32           `json:"uidValidity"`
	NextBeforeUID    uint32           `json:"nextBeforeUid,omitempty"`
	ScanLimitReached bool             `json:"scanLimitReached,omitempty"`
	Truncated        bool             `json:"truncated,omitempty"`
}

type GetMessageInput struct {
	Mailbox           string `json:"mailbox"`
	UIDValidity       uint32 `json:"uid_validity"`
	UID               uint32 `json:"uid"`
	MaxBodyBytes      int    `json:"max_body_bytes,omitempty"`
	AllowHTMLFallback bool   `json:"allow_html_fallback,omitempty"`
}

type Attachment struct {
	PartID      string `json:"partId"`
	Filename    string `json:"filename,omitempty"`
	ContentType string `json:"contentType"`
	Size        uint32 `json:"size,omitempty"`
	ContentID   string `json:"contentId,omitempty"`
}

type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Message struct {
	MessageSummary
	ReplyTo               []Address    `json:"replyTo,omitempty"`
	InReplyTo             []string     `json:"inReplyTo,omitempty"`
	References            []string     `json:"references,omitempty"`
	Body                  string       `json:"body,omitempty"`
	BodySource            string       `json:"bodySource,omitempty"`
	BodyOmitted           bool         `json:"bodyOmitted,omitempty"`
	BodyUnavailableReason string       `json:"bodyUnavailableReason,omitempty"`
	Attachments           []Attachment `json:"attachments,omitempty"`
	Warnings              []Warning    `json:"warnings,omitempty"`
}

type FlagOperation string

const (
	FlagOperationAdd    FlagOperation = "add"
	FlagOperationRemove FlagOperation = "remove"
)

type SetFlagsInput struct {
	Mailbox     string        `json:"mailbox"`
	UIDValidity uint32        `json:"uid_validity"`
	UID         uint32        `json:"uid"`
	Operation   FlagOperation `json:"operation"`
	Flags       []MessageFlag `json:"flags"`
	// Color is an optional Apple Mail flag color. An add sets the color
	// keywords and the Flagged flag; a remove clears all three color keywords.
	Color          MessageColor `json:"color,omitempty"`
	ExpectedModSeq uint64       `json:"expected_modseq,omitempty"`
}

type SetFlagsResult struct {
	Mailbox           string        `json:"mailbox"`
	UIDValidity       uint32        `json:"uidValidity"`
	UID               uint32        `json:"uid"`
	Flags             []MessageFlag `json:"flags,omitempty"`
	Color             *MessageColor `json:"color,omitempty"`
	ModSeq            uint64        `json:"modSeq,omitempty"`
	ConditionalUpdate bool          `json:"conditionalUpdate"`
	ResultIncomplete  bool          `json:"resultIncomplete,omitempty"`
}

// GetThreadInput identifies one message in a conversation. SentMailbox is the
// one Sent mailbox the caller authorized, or empty to search the source mailbox
// only.
type GetThreadInput struct {
	Mailbox     string `json:"mailbox"`
	UIDValidity uint32 `json:"uid_validity"`
	UID         uint32 `json:"uid"`
	SentMailbox string `json:"-"`
}

// ThreadMessage is bounded metadata of one conversation member. Source marks
// the message named by the request.
type ThreadMessage struct {
	MessageSummary
	Source bool `json:"source,omitempty"`
}

type ThreadResult struct {
	Mailbox     string          `json:"mailbox"`
	UIDValidity uint32          `json:"uidValidity"`
	UID         uint32          `json:"uid"`
	MessageID   string          `json:"messageId,omitempty"`
	Mailboxes   []string        `json:"mailboxes"`
	Messages    []ThreadMessage `json:"messages"`
	// Truncated reports that a message or lookahead limit cut the thread.
	Truncated bool `json:"truncated,omitempty"`
	// SearchLimited reports that the UID window scan stopped before UID 1.
	SearchLimited bool `json:"searchLimited,omitempty"`
}

// CreateMailboxInput names one new mailbox.
type CreateMailboxInput struct {
	Name string `json:"name"`
}

type CreateMailboxResult struct {
	Name      string `json:"name"`
	Delimiter string `json:"delimiter,omitempty"`
}

// RenameMailboxInput names one existing mailbox and its new name.
type RenameMailboxInput struct {
	Name    string `json:"name"`
	NewName string `json:"new_name"`
}

type RenameMailboxResult struct {
	Name    string `json:"name"`
	NewName string `json:"newName"`
}

// DeleteMailboxInput names one empty mailbox. ConfirmName must repeat the exact
// name.
type DeleteMailboxInput struct {
	Name        string `json:"name"`
	ConfirmName string `json:"confirm_name"`
}

type DeleteMailboxResult struct {
	Name    string `json:"name"`
	Deleted bool   `json:"deleted"`
}

// QuotaResult reports the account storage quota in bytes. The IMAP quota is in
// 1024-octet units and never leaves this layer unconverted.
type QuotaResult struct {
	UsedBytes  int64 `json:"usedBytes"`
	LimitBytes int64 `json:"limitBytes"`
}

type MoveInput struct {
	Mailbox     string `json:"mailbox"`
	UIDValidity uint32 `json:"uid_validity"`
	UID         uint32 `json:"uid"`
	Destination string `json:"destination"`
}

type TrashInput struct {
	Mailbox     string `json:"mailbox"`
	UIDValidity uint32 `json:"uid_validity"`
	UID         uint32 `json:"uid"`
}

type MoveResult struct {
	Mailbox                string `json:"mailbox"`
	UIDValidity            uint32 `json:"uidValidity"`
	UID                    uint32 `json:"uid"`
	Destination            string `json:"destination"`
	DestinationUIDValidity uint32 `json:"destinationUidValidity,omitempty"`
	DestinationUID         uint32 `json:"destinationUid,omitempty"`
	Method                 string `json:"method"`
}

type SendInput struct {
	To             []string `json:"to"`
	Cc             []string `json:"cc,omitempty"`
	Bcc            []string `json:"bcc,omitempty"`
	Subject        string   `json:"subject,omitempty"`
	Body           string   `json:"body"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	ArchiveSent    bool     `json:"archive_sent,omitempty"`
	// InReplyTo and References are internal reply headers. send_message never
	// accepts caller-supplied header values.
	InReplyTo  string   `json:"-"`
	References []string `json:"-"`
	// Attachments name existing IMAP parts. They require the separate
	// attachment-send capability.
	Attachments []AttachmentRef `json:"-"`
}

type SendStatus string

const (
	SendAccepted       SendStatus = "accepted"
	SendRejected       SendStatus = "rejected"
	SendOutcomeUnknown SendStatus = "outcome_unknown"
)

type RecipientStatus struct {
	Index    int    `json:"index"`
	Accepted bool   `json:"accepted"`
	Category string `json:"category,omitempty"`
}

type SendResult struct {
	Status          SendStatus        `json:"status"`
	MessageID       string            `json:"messageId"`
	Recipients      []RecipientStatus `json:"recipients,omitempty"`
	ArchivalStatus  string            `json:"archivalStatus,omitempty"`
	SentDestination string            `json:"sentDestination,omitempty"`
	ArchivalError   string            `json:"archivalError,omitempty"`
	// SentCopyUnavailable is true because SMTP submission does not APPEND a
	// copy to Sent and no server-side Sent-copy behavior is assumed.
	SentCopyUnavailable bool   `json:"sentCopyUnavailable,omitempty"`
	Reconciliation      string `json:"reconciliation,omitempty"`
}

// Service is the Mail API consumed by MCP handlers.
type Service interface {
	ListMailboxes(ctx context.Context) (ListMailboxesResult, error)
	SearchMessages(ctx context.Context, input SearchInput) (SearchResult, error)
	GetMessage(ctx context.Context, input GetMessageInput) (Message, error)
	SetMessageFlags(ctx context.Context, input SetFlagsInput) (SetFlagsResult, error)
	GetThread(ctx context.Context, input GetThreadInput) (ThreadResult, error)
	CreateMailbox(ctx context.Context, input CreateMailboxInput) (CreateMailboxResult, error)
	RenameMailbox(ctx context.Context, input RenameMailboxInput) (RenameMailboxResult, error)
	DeleteMailbox(ctx context.Context, input DeleteMailboxInput) (DeleteMailboxResult, error)
	GetMailQuota(ctx context.Context) (QuotaResult, error)
	MoveMessage(ctx context.Context, input MoveInput) (MoveResult, error)
	TrashMessage(ctx context.Context, input TrashInput) (MoveResult, error)
	SendMessage(ctx context.Context, input SendInput) (SendResult, error)
	ReplyMessage(ctx context.Context, input ReplyInput) (SendResult, error)
}

// ReplyInput identifies a validated source message and a bounded reply body.
type ReplyInput struct {
	Mailbox        string `json:"mailbox"`
	UIDValidity    uint32 `json:"uid_validity"`
	UID            uint32 `json:"uid"`
	Mode           string `json:"mode,omitempty"`
	Subject        string `json:"subject,omitempty"`
	Body           string `json:"body"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// ArchiveSent appends the accepted reply to Sent, as for SendInput.
	ArchiveSent bool `json:"archive_sent,omitempty"`
	// Attachments name existing IMAP parts, as for SendInput.
	Attachments []AttachmentRef `json:"-"`
}
