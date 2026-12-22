// Package config handles the icloud-mcp server configuration: reading
// environment variables, resolving file:// secrets, and validating at boot.
// No external dependency (no godotenv; the env comes from the MCP host that
// launches this binary as a stdio child process).
package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/mail"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// icloudTimeout is the fixed HTTP timeout for all CalDAV requests.
// Frozen by the spec (no dedicated environment variable).
const icloudTimeout = 30 * time.Second

const (
	maxCredentialFileBytes     = 4 << 10
	minRedactableIdentityBytes = 4
	// minSecretBytes is the shortest app-specific password the server accepts,
	// from ICLOUD_PASSWORD or from a credential source.
	minSecretBytes = 8
)

var (
	errCredentialFileNotRegular    = errors.New("credential file is not a regular file")
	errCredentialFileTooLarge      = errors.New("credential file exceeds byte limit")
	errCredentialFileInsecurePerms = errors.New("credential file is group or world accessible")
	errCredentialFileWrongOwner    = errors.New("credential file belongs to another user")
)

// defaultTZEnvVar names the environment variable used to resolve
// DefaultLocation. See Config.DefaultLocation for why it exists.
const defaultTZEnvVar = "ICLOUD_MCP_DEFAULT_TZ"

// EnvVar names the two Calendar and Contacts credential variables. The
// credential source applies to the password, and its account is the email.
const (
	emailEnvVar    = "ICLOUD_EMAIL"
	passwordEnvVar = "ICLOUD_PASSWORD"
)

const (
	// HelperPathEnvVar names the absolute path of the macOS helper app. The
	// launcher in internal/machelper reads the same variable on macOS.
	HelperPathEnvVar            = "ICLOUD_MCP_HELPER"
	readOnlyEnvVar              = "ICLOUD_MCP_READ_ONLY"
	permissionsEnvVar           = "ICLOUD_MCP_PERMISSIONS"
	confirmEffectsEnvVar        = "ICLOUD_MCP_CONFIRM_EFFECTS"
	enableContactsEnvVar        = "ICLOUD_MCP_ENABLE_CONTACTS"
	enableRemindersEnvVar       = "ICLOUD_MCP_ENABLE_REMINDERS"
	enableDriveEnvVar           = "ICLOUD_MCP_ENABLE_DRIVE"
	enablePhotosEnvVar          = "ICLOUD_MCP_ENABLE_PHOTOS"
	enableMapsEnvVar            = "ICLOUD_MCP_ENABLE_MAPS"
	enableMusicEnvVar           = "ICLOUD_MCP_ENABLE_MUSIC"
	enableMailEnvVar            = "ICLOUD_MCP_ENABLE_MAIL"
	enableMailWriteEnvVar       = "ICLOUD_MCP_ENABLE_MAIL_WRITE"
	enableMailSendEnvVar        = "ICLOUD_MCP_ENABLE_MAIL_SEND"
	enableWatcherEnvVar         = "ICLOUD_MCP_ENABLE_WATCHER"
	mailAddressEnvVar           = "ICLOUD_MAIL_ADDRESS"
	mailFromEnvVar              = "ICLOUD_MAIL_FROM"
	draftsMailboxEnvVar         = "ICLOUD_MCP_DRAFTS_MAILBOX"
	mailPasswordEnvVar          = "ICLOUD_MAIL_PASSWORD"
	smtpAllowedRecipientsEnvVar = "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS"
)

// Permissions is an immutable explicit capability policy. Its zero value
// means "not configured"; legacy domain switches then apply.
type Permissions struct {
	configured bool

	calendarRead     bool
	calendarWrite    bool
	calendarDelete   bool
	calendarSchedule bool
	// Calendar collection lifecycle tokens. Neither is implied by
	// calendar.write or calendar.delete.
	calendarCollections       bool
	calendarCollectionsDelete bool

	contactsRead   bool
	contactsWrite  bool
	contactsDelete bool

	mailRead    bool
	mailMutate  bool
	mailTrash   bool
	mailSend    bool
	mailArchive bool

	mailAttachmentsRead bool
	mailAttachmentsSend bool
	mailDrafts          bool

	mailMailboxesWrite  bool
	mailMailboxesDelete bool

	remindersRead        bool
	remindersWrite       bool
	remindersDelete      bool
	remindersLists       bool
	remindersListsDelete bool

	driveRead   bool
	driveWrite  bool
	driveDelete bool
	photosRead  bool
	photosWrite bool
	musicRead   bool
	musicWrite  bool

	// mapsRead is the one Maps token. The domain holds no write action.
	mapsRead bool
}

// ParsePermissions parses ICLOUD_MCP_PERMISSIONS. The value is a comma
// separated list of domain.action tokens. An empty value disables the explicit
// policy and keeps the legacy switches.
func ParsePermissions(value string) (Permissions, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return Permissions{}, nil
	}
	permissions := Permissions{configured: true}
	seen := make(map[string]struct{})
	for _, token := range strings.Split(value, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			return Permissions{}, fmt.Errorf("invalid %s: empty capability", permissionsEnvVar)
		}
		if _, duplicate := seen[token]; duplicate {
			return Permissions{}, fmt.Errorf("invalid %s: duplicate capability", permissionsEnvVar)
		}
		seen[token] = struct{}{}
		switch token {
		case "calendar.read":
			permissions.calendarRead = true
		case "calendar.write":
			permissions.calendarWrite = true
		case "calendar.delete":
			permissions.calendarDelete = true
		case "calendar.schedule":
			permissions.calendarSchedule = true
		case "calendar.collections":
			permissions.calendarCollections = true
		case "calendar.collections.delete":
			permissions.calendarCollectionsDelete = true
		case "contacts.read":
			permissions.contactsRead = true
		case "contacts.write":
			permissions.contactsWrite = true
		case "contacts.delete":
			permissions.contactsDelete = true
		case "mail.read":
			permissions.mailRead = true
		case "mail.mutate":
			permissions.mailMutate = true
		case "mail.trash":
			permissions.mailTrash = true
		case "mail.send":
			permissions.mailSend = true
		case "mail.archive":
			permissions.mailArchive = true
		case "mail.attachments.read":
			permissions.mailAttachmentsRead = true
		case "mail.attachments.send":
			permissions.mailAttachmentsSend = true
		case "mail.drafts":
			permissions.mailDrafts = true
		case "mail.mailboxes.write":
			permissions.mailMailboxesWrite = true
		case "mail.mailboxes.delete":
			permissions.mailMailboxesDelete = true
		case "reminders.read":
			permissions.remindersRead = true
		case "reminders.write":
			permissions.remindersWrite = true
		case "reminders.delete":
			permissions.remindersDelete = true
		case "reminders.lists":
			permissions.remindersLists = true
		case "reminders.lists.delete":
			permissions.remindersListsDelete = true
		case "drive.read":
			permissions.driveRead = true
		case "drive.write":
			permissions.driveWrite = true
		case "drive.delete":
			permissions.driveDelete = true
		case "photos.read":
			permissions.photosRead = true
		case "photos.write":
			permissions.photosWrite = true
		case "maps.read":
			permissions.mapsRead = true
		case "music.read":
			permissions.musicRead = true
		case "music.write":
			permissions.musicWrite = true
		default:
			return Permissions{}, fmt.Errorf("invalid %s: unknown capability", permissionsEnvVar)
		}
	}
	return permissions, nil
}

// Configured reports whether an explicit permission list was set.
func (p Permissions) Configured() bool { return p.configured }

// ExplicitCalendarWrite reports an operator-granted Calendar write capability.
// An unset permission list keeps the legacy switch and is not explicit.
func (p Permissions) ExplicitCalendarWrite() bool { return p.configured && p.calendarWrite }

// ExplicitCalendarDelete reports an operator-granted Calendar delete capability.
func (p Permissions) ExplicitCalendarDelete() bool { return p.configured && p.calendarDelete }

// ExplicitCalendarSchedule reports the separate operator grant required for a
// mutation of a group-scheduled event. Ordinary Calendar write or delete does
// not imply it.
func (p Permissions) ExplicitCalendarSchedule() bool { return p.configured && p.calendarSchedule }

// ExplicitCalendarCollections reports an operator-granted Calendar collection
// create and update capability. No other token grants it.
func (p Permissions) ExplicitCalendarCollections() bool { return p.configured && p.calendarCollections }

// ExplicitCalendarCollectionsDelete reports an operator-granted Calendar
// collection delete capability. No other token grants it.
func (p Permissions) ExplicitCalendarCollectionsDelete() bool {
	return p.configured && p.calendarCollectionsDelete
}

// Effective applies the global read-only kill switch.
func (p Permissions) Effective(readOnly bool) Permissions {
	if !p.configured {
		return p
	}
	if readOnly {
		p.calendarWrite = false
		p.calendarDelete = false
		p.calendarCollections = false
		p.calendarCollectionsDelete = false
		p.contactsWrite = false
		p.contactsDelete = false
		p.mailMutate = false
		p.mailTrash = false
		p.mailSend = false
		p.mailArchive = false
		p.mailAttachmentsSend = false
		p.mailDrafts = false
		p.mailMailboxesWrite = false
		p.mailMailboxesDelete = false
		p.remindersWrite = false
		p.remindersDelete = false
		p.remindersLists = false
		p.remindersListsDelete = false
		p.driveWrite = false
		p.driveDelete = false
		p.photosWrite = false
		p.musicWrite = false
	}
	return p
}

// DefaultPermissions is the least-privilege policy used when
// ICLOUD_MCP_PERMISSIONS is unset. Domain switches enable reads only. No
// effectful capability is implied by a domain switch, ICLOUD_MCP_READ_ONLY, or
// ICLOUD_MCP_ENABLE_MAIL_WRITE. An operator must name every effect in
// ICLOUD_MCP_PERMISSIONS.
func DefaultPermissions(contactsEnabled, mailEnabled bool) Permissions {
	return Permissions{
		calendarRead: true,
		contactsRead: contactsEnabled,
		mailRead:     mailEnabled,
	}
}

// CapabilitySet is the effective, immutable permission set after the global
// read-only switch. It contains no secrets.
type CapabilitySet struct {
	CalendarRead   bool
	CalendarWrite  bool
	CalendarDelete bool

	// Calendar collection lifecycle capabilities are explicit tokens only. No
	// domain switch and no legacy setting grants them.
	CalendarCollections       bool
	CalendarCollectionsDelete bool

	ContactsRead   bool
	ContactsWrite  bool
	ContactsDelete bool

	MailRead    bool
	MailMutate  bool
	MailTrash   bool
	MailSend    bool
	MailArchive bool

	// Attachment and draft capabilities are explicit tokens only. No domain
	// switch or legacy setting grants them.
	MailAttachmentsRead bool
	MailAttachmentsSend bool
	MailDrafts          bool

	// Mailbox lifecycle capabilities are explicit tokens only. Each one needs
	// mail.read, because a mailbox tool must be able to name and read a mailbox.
	MailMailboxesWrite  bool
	MailMailboxesDelete bool

	// Reminders capabilities need ICLOUD_MCP_ENABLE_REMINDERS=true. Reads
	// follow the switch when no explicit permission list is set. Write and
	// delete are explicit tokens only.
	RemindersRead   bool
	RemindersWrite  bool
	RemindersDelete bool

	// Reminder list lifecycle capabilities are explicit tokens only. Both
	// need reminders.read, because a list tool names and reads a list.
	RemindersLists       bool
	RemindersListsDelete bool

	// Drive and Photos capabilities need ICLOUD_MCP_ENABLE_DRIVE and
	// ICLOUD_MCP_ENABLE_PHOTOS. Drive reads follow the gate when no explicit
	// permission list is set; every other token is explicit only.
	DriveRead   bool
	DriveWrite  bool
	DriveDelete bool

	PhotosRead  bool
	PhotosWrite bool

	// MapsRead needs ICLOUD_MCP_ENABLE_MAPS. The four Maps tools read only,
	// so global read-only never clears it. Each call sends its query to
	// Apple: see decision 0011.
	MapsRead bool

	// Music capabilities need ICLOUD_MCP_ENABLE_MUSIC=true. The gate grants
	// reads. music.write is an explicit token and needs music.read.
	MusicRead  bool
	MusicWrite bool
}

// Capabilities resolves the effective permissions.
func (p Permissions) Capabilities(readOnly bool) CapabilitySet {
	effective := p.Effective(readOnly)
	set := CapabilitySet{
		CalendarRead: effective.calendarRead, CalendarWrite: effective.calendarWrite, CalendarDelete: effective.calendarDelete,
		CalendarCollections:       effective.calendarCollections && effective.calendarRead,
		CalendarCollectionsDelete: effective.calendarCollectionsDelete && effective.calendarRead,
		ContactsRead:              effective.contactsRead, ContactsWrite: effective.contactsWrite, ContactsDelete: effective.contactsDelete,
		MailRead: effective.mailRead, MailMutate: effective.mailMutate, MailTrash: effective.mailTrash, MailSend: effective.mailSend, MailArchive: effective.mailArchive,
		MailAttachmentsRead: effective.mailAttachmentsRead && effective.mailRead,
		MailAttachmentsSend: effective.mailAttachmentsSend && effective.mailSend && effective.mailRead,
		MailDrafts:          effective.mailDrafts && effective.mailRead,
		MailMailboxesWrite:  effective.mailMailboxesWrite && effective.mailRead,
		MailMailboxesDelete: effective.mailMailboxesDelete && effective.mailRead,

		RemindersRead:        effective.remindersRead,
		RemindersWrite:       effective.remindersWrite,
		RemindersDelete:      effective.remindersDelete,
		RemindersLists:       effective.remindersLists && effective.remindersRead,
		RemindersListsDelete: effective.remindersListsDelete && effective.remindersRead,

		DriveRead:   effective.driveRead,
		DriveWrite:  effective.driveWrite && effective.driveRead,
		DriveDelete: effective.driveDelete && effective.driveRead,
		PhotosRead:  effective.photosRead,
		PhotosWrite: effective.photosWrite && effective.photosRead,
		MapsRead:    effective.mapsRead,
		MusicRead:   effective.musicRead,
		MusicWrite:  effective.musicWrite && effective.musicRead,
	}
	if readOnly {
		set.CalendarWrite, set.CalendarDelete = false, false
		set.CalendarCollections, set.CalendarCollectionsDelete = false, false
		set.ContactsWrite, set.ContactsDelete = false, false
		set.MailMutate, set.MailTrash, set.MailSend, set.MailArchive = false, false, false, false
		set.MailAttachmentsSend, set.MailDrafts = false, false
		set.MailMailboxesWrite, set.MailMailboxesDelete = false, false
		set.RemindersWrite, set.RemindersDelete = false, false
		set.RemindersLists, set.RemindersListsDelete = false, false
		set.DriveWrite, set.DriveDelete = false, false
		set.PhotosWrite = false
		set.MusicWrite = false
	}
	return set
}

// RequestsCalendar reports whether any Calendar capability is requested.
func (p Permissions) RequestsCalendar() bool {
	return p.calendarRead || p.calendarWrite || p.calendarDelete ||
		p.calendarCollections || p.calendarCollectionsDelete
}

// RequestsContacts reports whether any Contacts capability is requested.
func (p Permissions) RequestsContacts() bool {
	return p.contactsRead || p.contactsWrite || p.contactsDelete
}

// RequestsMail reports whether any Mail capability is requested.
func (p Permissions) RequestsMail() bool {
	return p.mailRead || p.mailMutate || p.mailTrash || p.mailSend || p.mailArchive
}

// RequestsReminders reports whether any Reminders capability is requested.
func (p Permissions) RequestsReminders() bool {
	return p.remindersRead || p.remindersWrite || p.remindersDelete ||
		p.remindersLists || p.remindersListsDelete
}

// RequestsDrive reports whether any Drive capability is requested.
func (p Permissions) RequestsDrive() bool {
	return p.driveRead || p.driveWrite || p.driveDelete
}

// RequestsPhotos reports whether any Photos capability is requested.
func (p Permissions) RequestsPhotos() bool {
	return p.photosRead || p.photosWrite
}

// RequestsMaps reports whether the Maps capability is requested.
func (p Permissions) RequestsMaps() bool { return p.mapsRead }

// RequestsMusic reports whether any Music capability is requested.
func (p Permissions) RequestsMusic() bool {
	return p.musicRead || p.musicWrite
}

// RequestsMailArchive reports whether the explicit Sent-copy capability is requested.
func (p Permissions) RequestsMailArchive() bool { return p.mailArchive }

// RequestsMailAttachments reports whether any attachment or draft capability
// is requested.
func (p Permissions) RequestsMailAttachments() bool {
	return p.mailAttachmentsRead || p.mailAttachmentsSend || p.mailDrafts
}

// RequestsMailMailboxes reports whether any mailbox lifecycle capability is
// requested.
func (p Permissions) RequestsMailMailboxes() bool {
	return p.mailMailboxesWrite || p.mailMailboxesDelete
}

// RequestedMailSend reports whether the configuration requests SMTP send
// before the global read-only switch is applied.
func (p Permissions) RequestedMailSend() bool { return p.mailSend }

func requestedDomains(enableContacts, enableMail bool, permissions Permissions) (calendar, contacts, mail bool) {
	if permissions.Configured() {
		return permissions.RequestsCalendar(), permissions.RequestsContacts(), permissions.RequestsMail()
	}
	return true, enableContacts, enableMail
}

func (c *Config) requestsCalendar() bool {
	calendar, _, _ := requestedDomains(c.EnableContacts, c.EnableMail, c.Permissions)
	return calendar
}

func (c *Config) requestsContacts() bool {
	_, contacts, _ := requestedDomains(c.EnableContacts, c.EnableMail, c.Permissions)
	return contacts
}

func (c *Config) requestsMail() bool {
	_, _, mail := requestedDomains(c.EnableContacts, c.EnableMail, c.Permissions)
	return mail
}

// RequestedCalendarRead reports whether Calendar read tools are requested.
func (p Permissions) RequestedCalendarRead() bool { return p.calendarRead }

// RequestedContactsRead reports whether Contacts read tools are requested.
func (p Permissions) RequestedContactsRead() bool { return p.contactsRead }

// RequestedMailRead reports whether Mail read tools are requested.
func (p Permissions) RequestedMailRead() bool { return p.mailRead }

// RequestedContactsMutation reports whether any Contacts mutation is requested.
func (p Permissions) RequestedContactsMutation() bool {
	return p.contactsWrite || p.contactsDelete
}

// RequestedMailMutation reports whether any Mail mutation is requested.
func (p Permissions) RequestedMailMutation() bool {
	return p.mailMutate || p.mailTrash
}

// RecipientPolicy is an immutable exact-address SMTP recipient policy. Its
// zero value denies every recipient.
type RecipientPolicy struct {
	allowAll bool
	exact    map[string]struct{}
}

// ParseRecipientPolicy parses a non-empty recipient allowlist. A literal "*"
// permits every syntactically valid address; otherwise only exact plain
// addr-spec values are accepted.
func ParseRecipientPolicy(value string) (RecipientPolicy, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return RecipientPolicy{}, fmt.Errorf("%s must not be empty", smtpAllowedRecipientsEnvVar)
	}
	if value == "*" {
		return RecipientPolicy{allowAll: true}, nil
	}

	parts := strings.Split(value, ",")
	exact := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		if strings.Contains(part, "*") {
			return RecipientPolicy{}, fmt.Errorf("invalid %s: wildcard is valid only as the complete value", smtpAllowedRecipientsEnvVar)
		}
		if _, err := normalizePlainAddress(part); err != nil {
			return RecipientPolicy{}, fmt.Errorf("invalid %s: expected exact email addresses or literal *", smtpAllowedRecipientsEnvVar)
		}
		address := canonicalAddrSpec(strings.TrimSpace(part))
		if _, duplicate := exact[address]; duplicate {
			return RecipientPolicy{}, fmt.Errorf("invalid %s: duplicate email address", smtpAllowedRecipientsEnvVar)
		}
		exact[address] = struct{}{}
	}
	return RecipientPolicy{exact: exact}, nil
}

// Allows reports whether address is permitted by this exact-address policy.
// Invalid addresses are always denied.
func (p RecipientPolicy) Allows(address string) bool {
	if _, err := normalizePlainAddress(address); err != nil {
		return false
	}
	if p.allowAll {
		return true
	}
	_, ok := p.exact[canonicalAddrSpec(strings.TrimSpace(address))]
	return ok
}

// canonicalAddrSpec preserves the local-part bytes and folds only the ASCII
// domain, as RFC 5321 section 2.4 requires. The address must already be a
// validated plain addr-spec.
func canonicalAddrSpec(value string) string {
	at := strings.LastIndexByte(value, '@')
	if at < 0 {
		return value
	}
	return value[:at] + "@" + asciiLower(value[at+1:])
}

// AllowAll reports whether the complete configured policy was literal "*".
func (p RecipientPolicy) AllowAll() bool {
	return p.allowAll
}

// Configured reports whether the policy contains a wildcard or exact address.
func (p RecipientPolicy) Configured() bool {
	return p.allowAll || len(p.exact) != 0
}

// Recipients returns a sorted copy of the normalized policy representation.
// A wildcard policy is represented as []string{"*"}.
func (p RecipientPolicy) Recipients() []string {
	if p.allowAll {
		return []string{"*"}
	}
	recipients := make([]string, 0, len(p.exact))
	for address := range p.exact {
		recipients = append(recipients, address)
	}
	sort.Strings(recipients)
	return recipients
}

// ConfirmPolicy selects which effects need a user decision through MCP
// elicitation before the server runs them. It adds no capability: a covered
// tool stays granted, and the confirmation only gates its effect.
type ConfirmPolicy string

const (
	// ConfirmOff asks no confirmation. It is the default, so an existing
	// deployment keeps its current behaviour.
	ConfirmOff ConfirmPolicy = "off"
	// ConfirmDestructive asks before a tool that declares destructiveHint, and
	// before send_message and reply_message.
	ConfirmDestructive ConfirmPolicy = "destructive"
	// ConfirmAll asks before every registered mutation and send.
	ConfirmAll ConfirmPolicy = "all"
)

// ParseConfirmEffects parses ICLOUD_MCP_CONFIRM_EFFECTS. The accepted values
// are off, destructive, and all. The parser removes surrounding whitespace and
// ignores letter case. An empty value is off. Any other value fails at boot, so
// a typo cannot silently disable a confirmation the operator expects. The
// error omits the rejected value: boot logging runs before the Redactor.
func ParseConfirmEffects(value string) (ConfirmPolicy, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", string(ConfirmOff):
		return ConfirmOff, nil
	case string(ConfirmDestructive):
		return ConfirmDestructive, nil
	case string(ConfirmAll):
		return ConfirmAll, nil
	default:
		return "", fmt.Errorf("invalid %s: expected off, destructive, or all", confirmEffectsEnvVar)
	}
}

// Config holds the configuration validated at startup.
type Config struct {
	Email                 string          // ICLOUD_EMAIL (file:// supported)
	Password              string          // ICLOUD_PASSWORD (file:// supported), NEVER log it
	ReadOnly              bool            // ICLOUD_MCP_READ_ONLY
	ConfirmEffects        ConfirmPolicy   // ICLOUD_MCP_CONFIRM_EFFECTS opt-in user confirmation, default off
	Permissions           Permissions     // ICLOUD_MCP_PERMISSIONS explicit capability policy
	ResourceScopes        ResourceScopes  // ICLOUD_MCP_RESOURCE_SCOPES resource allowlists
	EnableContacts        bool            // ICLOUD_MCP_ENABLE_CONTACTS
	EnableMail            bool            // ICLOUD_MCP_ENABLE_MAIL
	EnableMailWrite       bool            // ICLOUD_MCP_ENABLE_MAIL_WRITE, configured value, deprecated and ignored
	EnableMailSend        bool            // ICLOUD_MCP_ENABLE_MAIL_SEND, configured value, deprecated and ignored
	MailAddress           string          // ICLOUD_MAIL_ADDRESS (file:// supported)
	MailFrom              string          // ICLOUD_MAIL_FROM: optional sender (From and MAIL FROM), e.g. a custom-domain alias; ASCII only; empty means MailAddress
	MailPassword          string          // ICLOUD_MAIL_PASSWORD (file:// supported), NEVER log it
	DraftsMailbox         string          // ICLOUD_MCP_DRAFTS_MAILBOX: Drafts mailbox name used only when no SPECIAL-USE \Drafts mailbox exists
	HelperPath            string          // ICLOUD_MCP_HELPER: absolute path of the macOS helper app; empty means discovery
	SMTPAllowedRecipients []string        // normalized exact addresses, or a single literal "*"
	SMTPRecipientPolicy   RecipientPolicy // immutable exact-match policy for SMTP authorization
	Timeout               time.Duration   // 30s constant
	LogLevel              slog.Level      // ICLOUD_MCP_LOG_LEVEL (debug/info/warn/error), default info

	// DefaultLocation is the timezone used to interpret a start/end value
	// supplied WITHOUT an explicit RFC3339 offset (e.g. "2026-07-01T14:00:00",
	// no "Z", no "+02:00"). Set via ICLOUD_MCP_DEFAULT_TZ (IANA name, e.g.
	// "Europe/Paris").
	//
	// An unset value defaults to UTC and keeps the previous
	// strict behavior. The parser still respects an explicit RFC3339 offset.
	// This setting changes only the offset-less fallback. See
	// internal/icloud.ParseDateTime for the parsing rules and the related
	// incident.
	//
	// In that incident, an agent returned a local hour as "...Z"
	// instead of converting it. The error shifted events by the local UTC
	// offset, which is two hours during CEST.
	DefaultLocation *time.Location

	// EnableReminders is ICLOUD_MCP_ENABLE_REMINDERS. Reminders use the local
	// macOS session through a signed helper, never the Apple ID credentials.
	EnableReminders bool

	// EnableDrive is ICLOUD_MCP_ENABLE_DRIVE. iCloud Drive uses the local
	// macOS session through the same helper.
	EnableDrive bool

	// EnablePhotos is ICLOUD_MCP_ENABLE_PHOTOS. Photos uses the local macOS
	// session through the same helper.
	EnablePhotos bool

	// EnableMaps is ICLOUD_MCP_ENABLE_MAPS, default false. Maps uses Apple's
	// Maps service through the same helper: every call sends its addresses,
	// coordinates, or search text to Apple. See decision 0011.
	EnableMaps bool

	// EnableMusic is ICLOUD_MCP_ENABLE_MUSIC. Apple Music uses MusicKit and
	// the Apple Music API through the same helper. Each call contacts Apple
	// Music servers. Default false.
	EnableMusic bool

	// DeprecatedVariables names each deprecated variable that the
	// environment sets, in a fixed order. It never holds a value, so the
	// startup warning can name the variables without an account value.
	DeprecatedVariables []string

	// EnableWatcher is ICLOUD_MCP_ENABLE_WATCHER. It adds the MCP resource
	// subscriptions that report a change without a content read, and it starts
	// no connection until a client subscribes. See docs/change-notifications.md.
	EnableWatcher bool
}

// Load reads the configuration from the environment, resolves any file://
// prefixes and validates the result.
func Load() (*Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom is Load with an explicit environment lookup. The setup and host
// configuration commands use it to validate a generated configuration before
// they print or write it, without changing the process environment.
func LoadFrom(lookup func(string) string) (*Config, error) {
	readOnly, err := parseBool(readOnlyEnvVar, lookup(readOnlyEnvVar))
	if err != nil {
		return nil, err
	}
	enableContacts, err := parseBool(enableContactsEnvVar, lookup(enableContactsEnvVar))
	if err != nil {
		return nil, err
	}
	enableMail, err := parseBool(enableMailEnvVar, lookup(enableMailEnvVar))
	if err != nil {
		return nil, err
	}
	enableMailWrite, err := parseBool(enableMailWriteEnvVar, lookup(enableMailWriteEnvVar))
	if err != nil {
		return nil, err
	}
	enableMailSend, err := parseBool(enableMailSendEnvVar, lookup(enableMailSendEnvVar))
	if err != nil {
		return nil, err
	}
	enableReminders, err := parseBool(enableRemindersEnvVar, lookup(enableRemindersEnvVar))
	if err != nil {
		return nil, err
	}
	enableDrive, err := parseBool(enableDriveEnvVar, lookup(enableDriveEnvVar))
	if err != nil {
		return nil, err
	}
	enablePhotos, err := parseBool(enablePhotosEnvVar, lookup(enablePhotosEnvVar))
	if err != nil {
		return nil, err
	}
	enableMaps, err := parseBool(enableMapsEnvVar, lookup(enableMapsEnvVar))
	if err != nil {
		return nil, err
	}
	enableMusic, err := parseBool(enableMusicEnvVar, lookup(enableMusicEnvVar))
	if err != nil {
		return nil, err
	}
	enableWatcher, err := parseBool(enableWatcherEnvVar, lookup(enableWatcherEnvVar))
	if err != nil {
		return nil, err
	}
	helperPath, err := parseHelperPath(lookup(HelperPathEnvVar))
	if err != nil {
		return nil, err
	}
	permissions, err := ParsePermissions(lookup(permissionsEnvVar))
	if err != nil {
		return nil, err
	}
	confirmEffects, err := ParseConfirmEffects(lookup(confirmEffectsEnvVar))
	if err != nil {
		return nil, err
	}
	resourceScopes, err := ParseResourceScopes(lookup(resourceScopesEnvVar))
	if err != nil {
		return nil, err
	}
	credentialSource, err := ParseCredentialSource(lookup(credentialSourceEnvVar))
	if err != nil {
		return nil, err
	}

	calendarRequested, contactsRequested, mailRequested := requestedDomains(enableContacts, enableMail, permissions)
	if credentialSource.Configured() {
		// One secret, one origin: an explicit password and a credential source
		// must never compete. Both refusals come before any secret is read, so
		// a broken password value cannot hide a refused combination.
		if strings.TrimSpace(lookup(passwordEnvVar)) != "" {
			return nil, fmt.Errorf("%s cannot be combined with %s", credentialSourceEnvVar, passwordEnvVar)
		}
		if !calendarRequested && !contactsRequested {
			return nil, fmt.Errorf("%s needs Calendar or Contacts, so that the Apple ID is the store account", credentialSourceEnvVar)
		}
	}
	var email, password string
	if calendarRequested || contactsRequested {
		email, err = loadCredential(lookup, emailEnvVar)
		if err != nil {
			return nil, err
		}
	}
	if calendarRequested || contactsRequested || mailRequested && strings.TrimSpace(lookup(mailPasswordEnvVar)) == "" {
		password, err = loadCredential(lookup, passwordEnvVar)
		if err != nil {
			return nil, err
		}
	}
	if credentialSource.Configured() {
		password, err = credentialSource.Resolve(email)
		if err != nil {
			return nil, err
		}
		// A stored secret has no environment variable to blame in the length
		// error, so the source names itself.
		if len(password) < minSecretBytes {
			return nil, fmt.Errorf("%s: the stored secret is shorter than %d characters: store an app-specific password generated on appleid.apple.com", credentialSourceEnvVar, minSecretBytes)
		}
	}

	loc, err := loadDefaultLocation(lookup(defaultTZEnvVar))
	if err != nil {
		return nil, err
	}

	var mailAddress, mailPassword, mailFrom string
	if mailRequested {
		mailAddress, err = loadCredential(lookup, mailAddressEnvVar)
		if err != nil {
			return nil, err
		}
		if lookup(mailFromEnvVar) != "" {
			mailFrom, err = loadCredential(lookup, mailFromEnvVar)
			if err != nil {
				return nil, err
			}
			if mailFrom == "" {
				// An explicit sender that resolves to nothing (empty file://
				// target) must not silently fall back to the login address.
				return nil, fmt.Errorf("invalid %s: configured sender is empty", mailFromEnvVar)
			}
		}
		if lookup(mailPasswordEnvVar) == "" {
			mailPassword = password
		} else {
			mailPassword, err = loadCredential(lookup, mailPasswordEnvVar)
			if err != nil {
				return nil, err
			}
		}
	}

	var recipientPolicy RecipientPolicy
	if strings.TrimSpace(lookup(smtpAllowedRecipientsEnvVar)) != "" {
		recipientPolicy, err = ParseRecipientPolicy(lookup(smtpAllowedRecipientsEnvVar))
		if err != nil {
			return nil, err
		}
	}

	var deprecated []string
	for _, name := range []string{enableMailWriteEnvVar, enableMailSendEnvVar} {
		if strings.TrimSpace(lookup(name)) != "" {
			deprecated = append(deprecated, name)
		}
	}

	cfg := &Config{
		Email:                 email,
		Password:              password,
		ReadOnly:              readOnly,
		ConfirmEffects:        confirmEffects,
		Permissions:           permissions,
		ResourceScopes:        resourceScopes,
		EnableContacts:        enableContacts,
		EnableMail:            enableMail,
		EnableMailWrite:       enableMailWrite,
		EnableMailSend:        enableMailSend,
		MailAddress:           mailAddress,
		MailFrom:              mailFrom,
		MailPassword:          mailPassword,
		DraftsMailbox:         lookup(draftsMailboxEnvVar),
		HelperPath:            helperPath,
		SMTPAllowedRecipients: recipientPolicy.Recipients(),
		SMTPRecipientPolicy:   recipientPolicy,
		Timeout:               icloudTimeout,
		LogLevel:              parseLogLevel(lookup("ICLOUD_MCP_LOG_LEVEL")),
		DefaultLocation:       loc,
		EnableReminders:       enableReminders,
		EnableDrive:           enableDrive,
		EnablePhotos:          enablePhotos,
		EnableMaps:            enableMaps,
		EnableMusic:           enableMusic,
		EnableWatcher:         enableWatcher,
		DeprecatedVariables:   deprecated,
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// loadDefaultLocation resolves ICLOUD_MCP_DEFAULT_TZ to a *time.Location. It
// defaults to UTC when the setting is empty. It validates the IANA name before
// network access. Without this check, a typo could silently produce an
// incorrect event time instead of a clear boot error.
// parseHelperPath validates ICLOUD_MCP_HELPER. An unset value is valid: the
// launcher then searches its documented folders. A set value must be an
// absolute path to an app bundle, because the launcher starts it through
// LaunchServices.
func parseHelperPath(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", fmt.Errorf("invalid %s: must not contain CR, LF, or NUL", HelperPathEnvVar)
	}
	if !filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("invalid %s: must be an absolute path", HelperPathEnvVar)
	}
	if !strings.HasSuffix(trimmed, ".app") {
		return "", fmt.Errorf("invalid %s: must name an .app bundle", HelperPathEnvVar)
	}
	return filepath.Clean(trimmed), nil
}

func loadDefaultLocation(tz string) (*time.Location, error) {
	if tz == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("invalid %s: must be a valid IANA timezone name", defaultTZEnvVar)
	}
	return loc, nil
}

// Validate checks credential formats and minimum lengths. Its errors never
// contain the password, email, or an excerpt of either value. Boot failures
// use the logger before production installs the Redactor. Thus, each config
// error must exclude credentials and the account identity.
func (c *Config) Validate() error {
	if c.requestsCalendar() || c.requestsContacts() {
		if len(c.Email) < minRedactableIdentityBytes || hasCredentialControl(c.Email) {
			return fmt.Errorf("invalid ICLOUD_EMAIL: must be a valid email address")
		}
		normalizedEmail, err := normalizePlainAddress(c.Email)
		if err != nil || len(normalizedEmail) < minRedactableIdentityBytes {
			return fmt.Errorf("invalid ICLOUD_EMAIL: must be a valid email address")
		}
		c.Email = normalizedEmail
		if hasCredentialControl(c.Password) {
			return fmt.Errorf("invalid ICLOUD_PASSWORD: must not contain CR, LF, or NUL")
		}
		if len(c.Password) < minSecretBytes {
			return fmt.Errorf("ICLOUD_PASSWORD must be at least 8 characters: use an app-specific password generated on appleid.apple.com")
		}
	}
	// ICLOUD_MCP_ENABLE_MAIL_WRITE and ICLOUD_MCP_ENABLE_MAIL_SEND are
	// deprecated and grant nothing, so their value adds no boot requirement.
	if c.Permissions.Configured() {
		if c.Permissions.ExplicitCalendarSchedule() && !c.Permissions.ExplicitCalendarWrite() && !c.Permissions.ExplicitCalendarDelete() {
			return fmt.Errorf("%s: calendar.schedule requires calendar.write or calendar.delete", permissionsEnvVar)
		}
		if c.Permissions.RequestedContactsRead() || c.Permissions.RequestedContactsMutation() {
			if !c.EnableContacts {
				return fmt.Errorf("%s requires %s=true for Contacts capabilities", permissionsEnvVar, enableContactsEnvVar)
			}
		}
		if c.Permissions.RequestedMailRead() || c.Permissions.RequestedMailMutation() || c.Permissions.RequestedMailSend() || c.Permissions.RequestsMailArchive() || c.Permissions.RequestsMailAttachments() || c.Permissions.RequestsMailMailboxes() {
			if !c.EnableMail {
				return fmt.Errorf("%s requires %s=true for Mail capabilities", permissionsEnvVar, enableMailEnvVar)
			}
		}
		if c.Permissions.RequestsReminders() && !c.EnableReminders {
			return fmt.Errorf("%s requires %s=true for Reminders capabilities", permissionsEnvVar, enableRemindersEnvVar)
		}
		if c.Permissions.RequestsDrive() && !c.EnableDrive {
			return fmt.Errorf("%s requires %s=true for Drive capabilities", permissionsEnvVar, enableDriveEnvVar)
		}
		if c.Permissions.RequestsPhotos() && !c.EnablePhotos {
			return fmt.Errorf("%s requires %s=true for Photos capabilities", permissionsEnvVar, enablePhotosEnvVar)
		}
		if c.Permissions.RequestsMusic() && !c.EnableMusic {
			return fmt.Errorf("%s requires %s=true for Music capabilities", permissionsEnvVar, enableMusicEnvVar)
		}
		if c.Permissions.musicWrite && !c.Permissions.musicRead {
			return fmt.Errorf("%s requires music.read for music.write", permissionsEnvVar)
		}
		if c.Permissions.RequestsMaps() && !c.EnableMaps {
			return fmt.Errorf("%s requires %s=true for Maps capabilities", permissionsEnvVar, enableMapsEnvVar)
		}
		if c.Permissions.photosWrite && !c.Permissions.photosRead {
			return fmt.Errorf("%s requires photos.read for photos.write", permissionsEnvVar)
		}
		if (c.Permissions.driveWrite || c.Permissions.driveDelete) && !c.Permissions.driveRead {
			return fmt.Errorf("%s requires drive.read for drive.write and drive.delete", permissionsEnvVar)
		}
		if c.Permissions.RequestsMailArchive() && !c.Permissions.RequestedMailSend() {
			return fmt.Errorf("%s requires mail.send for mail.archive", permissionsEnvVar)
		}
		if c.Permissions.mailAttachmentsRead && !c.Permissions.mailRead {
			return fmt.Errorf("%s requires mail.read for mail.attachments.read", permissionsEnvVar)
		}
		if c.Permissions.mailAttachmentsSend && (!c.Permissions.mailSend || !c.Permissions.mailRead) {
			return fmt.Errorf("%s requires mail.read and mail.send for mail.attachments.send", permissionsEnvVar)
		}
		if c.Permissions.mailDrafts && !c.Permissions.mailRead {
			return fmt.Errorf("%s requires mail.read for mail.drafts", permissionsEnvVar)
		}
		if (c.Permissions.mailMailboxesWrite || c.Permissions.mailMailboxesDelete) && !c.Permissions.mailRead {
			return fmt.Errorf("%s requires mail.read for mail.mailboxes.write and mail.mailboxes.delete", permissionsEnvVar)
		}
		if (c.Permissions.calendarCollections || c.Permissions.calendarCollectionsDelete) && !c.Permissions.calendarRead {
			return fmt.Errorf("%s requires calendar.read for calendar.collections and calendar.collections.delete", permissionsEnvVar)
		}
		if (c.Permissions.remindersLists || c.Permissions.remindersListsDelete) && !c.Permissions.remindersRead {
			return fmt.Errorf("%s requires reminders.read for reminders.lists and reminders.lists.delete", permissionsEnvVar)
		}
	}
	if c.DraftsMailbox != "" {
		if !c.Permissions.mailDrafts {
			return fmt.Errorf("%s requires the mail.drafts permission", draftsMailboxEnvVar)
		}
		if err := validateDraftsMailboxName(c.DraftsMailbox); err != nil {
			return err
		}
	}
	if c.requestsMail() {
		if hasCredentialControl(c.MailAddress) {
			return fmt.Errorf("invalid %s: must be a full email address", mailAddressEnvVar)
		}
		normalized, err := normalizePlainAddress(c.MailAddress)
		if err != nil || len(normalized) < minRedactableIdentityBytes {
			return fmt.Errorf("invalid %s: must be a full email address", mailAddressEnvVar)
		}
		c.MailAddress = normalized
		if c.MailFrom != "" {
			if hasCredentialControl(c.MailFrom) {
				return fmt.Errorf("invalid %s: must be a full email address", mailFromEnvVar)
			}
			from, err := normalizePlainAddress(c.MailFrom)
			if err != nil || len(from) < minRedactableIdentityBytes {
				return fmt.Errorf("invalid %s: must be a full email address", mailFromEnvVar)
			}
			c.MailFrom = from
		}
		if c.MailPassword == "" {
			c.MailPassword = c.Password
		}
		if hasCredentialControl(c.MailPassword) {
			return fmt.Errorf("invalid %s: must not contain CR, LF, or NUL", mailPasswordEnvVar)
		}
		if len(c.MailPassword) < 8 {
			return fmt.Errorf("%s must be at least 8 characters", mailPasswordEnvVar)
		}
	}

	policy, err := recipientPolicyFromAddresses(c.SMTPAllowedRecipients)
	if err != nil {
		return err
	}
	c.SMTPRecipientPolicy = policy
	c.SMTPAllowedRecipients = policy.Recipients()
	if c.Permissions.Configured() && c.Permissions.RequestedMailSend() && !policy.Configured() {
		return fmt.Errorf("%s is required when mail send is requested", smtpAllowedRecipientsEnvVar)
	}
	if c.EnableWatcher {
		// A subscription reports a change of a collection that the caller can
		// already read. Without a read capability it would watch nothing, so a
		// wrong combination fails at boot instead of silently reporting no
		// change.
		set := c.Capabilities()
		if !set.CalendarRead && !set.MailRead {
			return fmt.Errorf("%s requires Calendar or Mail reads", enableWatcherEnvVar)
		}
	}
	return nil
}

// EffectivePermissions returns the capability set after the global read-only
// switch. An unset ICLOUD_MCP_PERMISSIONS grants reads only.
func (c *Config) EffectivePermissions() Permissions {
	if c.Permissions.Configured() {
		return c.Permissions.Effective(c.ReadOnly)
	}
	permissions := DefaultPermissions(c.EnableContacts, c.EnableMail)
	permissions.remindersRead = c.EnableReminders
	permissions.driveRead = c.EnableDrive
	permissions.photosRead = c.EnablePhotos
	permissions.mapsRead = c.EnableMaps
	permissions.musicRead = c.EnableMusic
	return permissions
}

// RemindersEnabled reports whether any Reminders capability is effective.
func (c *Config) RemindersEnabled() bool {
	set := c.Capabilities()
	return set.RemindersRead || set.RemindersWrite || set.RemindersDelete
}

// DriveEnabled reports whether any Drive capability is effective.
func (c *Config) DriveEnabled() bool {
	set := c.Capabilities()
	return set.DriveRead || set.DriveWrite || set.DriveDelete
}

// PhotosEnabled reports whether any Photos capability is effective.
func (c *Config) PhotosEnabled() bool {
	set := c.Capabilities()
	return set.PhotosRead || set.PhotosWrite
}

// MapsEnabled reports whether the Maps read capability is effective.
func (c *Config) MapsEnabled() bool {
	return c.Capabilities().MapsRead
}

// MusicEnabled reports whether any Music capability is effective.
func (c *Config) MusicEnabled() bool {
	set := c.Capabilities()
	return set.MusicRead || set.MusicWrite
}

// Capabilities returns the effective capability set.
func (c *Config) Capabilities() CapabilitySet {
	return c.EffectivePermissions().Capabilities(c.ReadOnly)
}

// EffectiveContactsWrite reports whether Contacts create/update tools may be
// registered after applying the global read-only switch.
func (c *Config) EffectiveContactsWrite() bool {
	return c.Capabilities().ContactsWrite
}

// EffectiveContactsDelete reports whether Contacts delete tools may be
// registered after applying the global read-only switch.
func (c *Config) EffectiveContactsDelete() bool {
	return c.Capabilities().ContactsDelete
}

// EffectiveMailWrite reports whether Mail mutation tools may be registered.
func (c *Config) EffectiveMailWrite() bool {
	return c.Capabilities().MailMutate || c.Capabilities().MailTrash
}

// EffectiveMailSend reports whether SMTP submission may be registered.
func (c *Config) EffectiveMailSend() bool {
	return c.Capabilities().MailSend && c.SMTPRecipientPolicy.Configured()
}

func recipientPolicyFromAddresses(addresses []string) (RecipientPolicy, error) {
	if len(addresses) == 0 {
		return RecipientPolicy{}, nil
	}
	return ParseRecipientPolicy(strings.Join(addresses, ","))
}

func normalizePlainAddress(value string) (string, error) {
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("invalid address")
	}
	value = strings.TrimSpace(value)
	if value == "" || !isASCII(value) {
		return "", fmt.Errorf("invalid address")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value {
		return "", fmt.Errorf("invalid address")
	}
	return value, nil
}

func isASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= 0x80 {
			return false
		}
	}
	return true
}

func asciiLower(value string) string {
	buf := []byte(value)
	for i, b := range buf {
		if b >= 'A' && b <= 'Z' {
			buf[i] = b + ('a' - 'A')
		}
	}
	return string(buf)
}

func hasCredentialControl(value string) bool {
	return strings.ContainsAny(value, "\r\n\x00")
}

// loadCredential reads an environment variable. A "file://" prefix selects a
// referenced file, as used by Docker secrets. This is the only permitted disk
// read. The function trusts the operator who sets the environment to select
// the path. A process that can set ICLOUD_* can read the same files.
//
// The function rejects a ".." path segment as a configuration safeguard. This
// check is not a security boundary because there is no chroot or symlink
// resolution.
func loadCredential(lookup func(string) string, envVar string) (string, error) {
	val := lookup(envVar)
	if strings.HasPrefix(val, "file://") {
		path := strings.TrimPrefix(val, "file://")
		if path == "" {
			return "", fmt.Errorf("reading %s: file:// path is empty", envVar)
		}
		if hasDotDotSegment(path) {
			return "", fmt.Errorf("reading %s: file:// path must not contain '..'", envVar)
		}
		data, err := readCredentialFile(path)
		if err != nil {
			// Do not wrap the OS error: it embeds the path, and boot logging
			// happens before the Redactor is ready. Reason codes only.
			return "", fmt.Errorf("reading %s from file:// failed (%s)", envVar, fileReadReason(err))
		}
		return strings.TrimSpace(string(data)), nil
	}
	return val, nil
}

// readCredentialFile accepts only a small regular file that the effective user
// or root owns, with mode 0600 or stricter. It resolves the path once, so a
// symbolic link to a valid secret file works, as used by Kubernetes and
// systemd secret mounts. The open then refuses a final symbolic link, which
// closes the window between the resolution and the read.
func readCredentialFile(path string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	return readResolvedCredentialFile(resolved)
}

// readResolvedCredentialFile accepts a path whose final component is not a
// symbolic link. The open never blocks on a FIFO, and every check runs on the
// open descriptor, so no path swap can change the file between a check and the
// read.
func readResolvedCredentialFile(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openSecretFlags, 0) // #nosec G304 -- operator-controlled boot-only secret path
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errCredentialFileNotRegular
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, errCredentialFileInsecurePerms
	}
	if !ownedByCurrentUser(info) {
		return nil, errCredentialFileWrongOwner
	}
	if info.Size() > maxCredentialFileBytes {
		return nil, errCredentialFileTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(file, maxCredentialFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxCredentialFileBytes {
		return nil, errCredentialFileTooLarge
	}
	return data, nil
}

// hasDotDotSegment reports whether path has a ".." component (slash-separated).
// Substring matches like "app..pwd" are allowed; only a full segment is rejected.
func hasDotDotSegment(path string) bool {
	for _, seg := range strings.Split(path, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// fileReadReason maps an OS read error to a stable, path-free reason code.
func fileReadReason(err error) string {
	switch {
	case errors.Is(err, errCredentialFileNotRegular):
		return "not_regular"
	case errors.Is(err, errCredentialFileTooLarge):
		return "too_large"
	case errors.Is(err, errCredentialFileInsecurePerms):
		return "insecure_permissions"
	case errors.Is(err, errCredentialFileWrongOwner):
		return "wrong_owner"
	case isSymlinkError(err):
		return "not_followed"
	case os.IsNotExist(err):
		return "not_found"
	case os.IsPermission(err):
		return "permission_denied"
	default:
		return "unreadable"
	}
}

// parseBool accepts only the strict boolean forms from the environment
// contract. The invalid value is deliberately omitted from the error.
func parseBool(envVar, value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, fmt.Errorf("invalid %s: expected 0, false, 1, or true", envVar)
	}
}

// parseLogLevel maps ICLOUD_MCP_LOG_LEVEL (debug/info/warn/error, plus the
// case variants and numeric aliases) to a slog.Level. Unset or unrecognized =
// info (the production default: enough to see the start banner and audit
// mutations, no chatter).
func parseLogLevel(v string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "debug", "-4":
		return slog.LevelDebug
	case "warn", "warning", "2":
		return slog.LevelWarn
	case "error", "4":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// validateDraftsMailboxName accepts one plain mailbox name. It rejects INBOX,
// controls, and oversized values. The Mail service also rejects a SPECIAL-USE
// Sent, Trash, or Junk mailbox at runtime.
func validateDraftsMailboxName(value string) error {
	if strings.TrimSpace(value) != value || len(value) > 4096 || !utf8.ValidString(value) {
		return fmt.Errorf("invalid %s: must be one plain mailbox name", draftsMailboxEnvVar)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid %s: must be one plain mailbox name", draftsMailboxEnvVar)
		}
	}
	if strings.EqualFold(value, "INBOX") {
		return fmt.Errorf("invalid %s: INBOX cannot hold drafts", draftsMailboxEnvVar)
	}
	return nil
}
