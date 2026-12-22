package mcptools

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// Deps groups the dependencies shared by all tool handlers.
type Deps struct {
	Service         icloud.Service
	ContactsService contacts.Service
	MailService     maildomain.Service
	// RemindersService talks to the local macOS helper. It is required only
	// when a Reminders capability is effective.
	RemindersService RemindersService
	// DriveService and PhotosService talk to the same local helper. Each is
	// required only when its capability is effective.
	DriveService  DriveService
	PhotosService PhotosService
	// MapsService talks to the Maps domain of the same helper. Each call
	// sends its query to Apple: see decision 0011.
	MapsService MapsService
	// MusicService talks to the same helper and is required only when a Music
	// capability is effective.
	MusicService MusicService
	Audit        *security.AuditLogger
	Redactor     *security.Redactor

	// DefaultLocation is the timezone used to interpret start/end values
	// supplied without an explicit RFC3339 offset (ICLOUD_MCP_DEFAULT_TZ).
	// nil is treated as UTC by icloud.ParseDateTime and by
	// datetimeParamDescription.
	DefaultLocation *time.Location

	// Version is the binary version (main.version); empty is treated as "dev"
	// by both capability tools. Set once at registration; not a process-wide
	// mutable global.
	Version string

	// ReadOnly and HealthEnabled are surfaced by the local capability tools
	// (never email, secrets, hosts, shards, or paths).
	ReadOnly       bool
	HealthEnabled  bool
	ResourceScopes config.ResourceScopes

	// ConfirmEffects asks the user for an MCP elicitation decision before a
	// covered effect runs (ICLOUD_MCP_CONFIRM_EFFECTS). The zero value asks no
	// confirmation.
	ConfirmEffects config.ConfirmPolicy

	// ConfirmTimeout bounds the wait for that decision on a host that predates
	// multi round-trip requests. Zero uses DefaultConfirmTimeout.
	ConfirmTimeout time.Duration

	// confirm holds accepted confirmations for keyed calls and the request
	// states that one modern answer may use. It is initialized by
	// RegisterUnified when nil.
	confirm *confirmStore

	// CalendarWriteExplicit and CalendarDeleteExplicit report an operator
	// capability grant from ICLOUD_MCP_PERMISSIONS. They gate the
	// group-scheduled approval path; a legacy switch is not sufficient.
	CalendarWriteExplicit    bool
	CalendarDeleteExplicit   bool
	CalendarScheduleExplicit bool

	// Idempotency scopes update claims and results to one registration. It is
	// initialized by RegisterUnified when nil.
	Idempotency    *IdempotencyStore
	ContactsCursor *contactsCursorCodec
}

// CapabilityPlan is the immutable, effective registration plan. Its private
// fields prevent registration and capability reporting from being changed
// independently after construction.
type CapabilityPlan struct {
	readOnly bool

	calendarRead   bool
	calendarWrite  bool
	calendarDelete bool

	// calendarCollections and calendarCollectionsDelete are explicit
	// permission tokens. No legacy switch and no other Calendar token grants
	// them.
	calendarCollections       bool
	calendarCollectionsDelete bool

	contactsRead   bool
	contactsWrite  bool
	contactsDelete bool

	mailRead    bool
	mailMutate  bool
	mailTrash   bool
	mailSend    bool
	mailReply   bool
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

	// mapsRead holds the four Maps tools. They write nothing, so global
	// read-only never clears it.
	mapsRead bool
}

// NewCapabilityPlanFromConfig builds the plan from an effective capability
// set. The set already includes the global read-only switch.
func NewCapabilityPlanFromConfig(readOnly bool, set config.CapabilitySet) CapabilityPlan {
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
	return CapabilityPlan{
		readOnly:       readOnly,
		calendarRead:   set.CalendarRead,
		calendarWrite:  set.CalendarWrite,
		calendarDelete: set.CalendarDelete,

		calendarCollections:       set.CalendarCollections,
		calendarCollectionsDelete: set.CalendarCollectionsDelete,
		contactsRead:              set.ContactsRead,
		contactsWrite:             set.ContactsWrite,
		contactsDelete:            set.ContactsDelete,
		mailRead:                  set.MailRead,
		mailMutate:                set.MailMutate,
		mailTrash:                 set.MailTrash,
		mailSend:                  set.MailSend,
		mailReply:                 set.MailRead && set.MailSend,
		mailArchive:               set.MailArchive,

		mailAttachmentsRead: set.MailRead && set.MailAttachmentsRead,
		mailAttachmentsSend: set.MailRead && set.MailSend && set.MailAttachmentsSend,
		mailDrafts:          set.MailRead && set.MailDrafts,

		mailMailboxesWrite:  set.MailRead && set.MailMailboxesWrite,
		mailMailboxesDelete: set.MailRead && set.MailMailboxesDelete,

		remindersRead:        set.RemindersRead,
		remindersWrite:       set.RemindersWrite,
		remindersDelete:      set.RemindersDelete,
		remindersLists:       set.RemindersLists,
		remindersListsDelete: set.RemindersListsDelete,

		driveRead: set.DriveRead,
		// A write or delete needs the read token of its domain, so a raw
		// capability set cannot register only the effects.
		driveWrite:  set.DriveWrite && set.DriveRead,
		driveDelete: set.DriveDelete && set.DriveRead,
		photosRead:  set.PhotosRead,
		photosWrite: set.PhotosWrite && set.PhotosRead,
		mapsRead:    set.MapsRead,
		musicRead:   set.MusicRead,
		musicWrite:  set.MusicWrite && set.MusicRead,
	}
}

// ReadOnly reports whether the global mutation kill switch is active.
func (p CapabilityPlan) ReadOnly() bool { return p.readOnly }

// CalendarReadEnabled reports whether Calendar read tools are effective.
func (p CapabilityPlan) CalendarReadEnabled() bool { return p.calendarRead }

// CalendarCreateUpdateEnabled reports whether Calendar create and update tools
// are effective.
func (p CapabilityPlan) CalendarCreateUpdateEnabled() bool { return p.calendarWrite }

// CalendarDeleteEnabled reports whether the Calendar delete tool is effective.
func (p CapabilityPlan) CalendarDeleteEnabled() bool { return p.calendarDelete }

// CalendarWritesEnabled reports whether any Calendar mutation is effective.
func (p CapabilityPlan) CalendarWritesEnabled() bool {
	return p.calendarWrite || p.calendarDelete ||
		p.calendarCollections || p.calendarCollectionsDelete
}

// CalendarCollectionsEnabled reports whether create_calendar and update_calendar
// are effective. It needs the calendar.collections token.
func (p CapabilityPlan) CalendarCollectionsEnabled() bool { return p.calendarCollections }

// CalendarCollectionsDeleteEnabled reports whether delete_calendar is
// effective. It needs the calendar.collections.delete token.
func (p CapabilityPlan) CalendarCollectionsDeleteEnabled() bool {
	return p.calendarCollectionsDelete
}

// ContactsReadEnabled reports whether Contacts read tools are effective.
func (p CapabilityPlan) ContactsReadEnabled() bool { return p.contactsRead }

// ContactsEnabled reports whether the Contacts domain is configured for reads
// or mutations.
func (p CapabilityPlan) ContactsEnabled() bool {
	return p.contactsRead || p.contactsWrite || p.contactsDelete
}

// ContactsCreateUpdateEnabled reports whether Contacts create and update tools
// are effective.
func (p CapabilityPlan) ContactsCreateUpdateEnabled() bool { return p.contactsWrite }

// ContactsDeleteEnabled reports whether the Contacts delete tool is effective.
func (p CapabilityPlan) ContactsDeleteEnabled() bool { return p.contactsDelete }

// ContactsWritesEnabled reports whether any Contacts mutation is effective.
func (p CapabilityPlan) ContactsWritesEnabled() bool {
	return p.contactsWrite || p.contactsDelete
}

// MailReadEnabled reports whether Mail read tools are effective.
func (p CapabilityPlan) MailReadEnabled() bool { return p.mailRead }

// MailEnabled reports whether the Mail domain is configured for reads or
// mutations.
func (p CapabilityPlan) MailEnabled() bool {
	return p.mailRead || p.mailMutate || p.mailTrash || p.mailSend
}

// MailMutationsEnabled reports whether flag and move mutations are effective.
func (p CapabilityPlan) MailMutationsEnabled() bool { return p.mailMutate }

// MailTrashEnabled reports whether trash mutations are effective.
func (p CapabilityPlan) MailTrashEnabled() bool { return p.mailTrash }

// MailSendEnabled reports whether SMTP submission is effective.
func (p CapabilityPlan) MailSendEnabled() bool { return p.mailSend }

// MailReplyEnabled reports whether reply_message is effective. It requires
// both Mail read and Mail send.
func (p CapabilityPlan) MailReplyEnabled() bool { return p.mailReply }

// MailArchiveEnabled reports whether the Sent-copy archive capability is
// effective. It requires Mail send, so it is false under global read-only and
// in every profile without an explicit mail.archive grant.
func (p CapabilityPlan) MailArchiveEnabled() bool { return p.mailArchive }

// MailAttachmentsReadEnabled reports whether get_attachment is effective.
func (p CapabilityPlan) MailAttachmentsReadEnabled() bool { return p.mailAttachmentsRead }

// MailAttachmentsSendEnabled reports whether send_message and reply_message
// accept attachment references.
func (p CapabilityPlan) MailAttachmentsSendEnabled() bool { return p.mailAttachmentsSend }

// MailDraftsEnabled reports whether stage_attachment and create_draft are
// effective. Both are absent under global read-only.
func (p CapabilityPlan) MailDraftsEnabled() bool { return p.mailDrafts }

// MailMailboxesWriteEnabled reports whether create_mailbox and rename_mailbox
// are effective. Both need an explicit mail.mailboxes.write grant.
func (p CapabilityPlan) MailMailboxesWriteEnabled() bool { return p.mailMailboxesWrite }

// MailMailboxesDeleteEnabled reports whether delete_mailbox is effective. It
// needs an explicit mail.mailboxes.delete grant.
func (p CapabilityPlan) MailMailboxesDeleteEnabled() bool { return p.mailMailboxesDelete }

// RemindersReadEnabled reports whether Reminders read tools are effective.
func (p CapabilityPlan) RemindersReadEnabled() bool { return p.remindersRead }

// RemindersWriteEnabled reports whether create_reminder and update_reminder
// are effective.
func (p CapabilityPlan) RemindersWriteEnabled() bool { return p.remindersWrite }

// RemindersDeleteEnabled reports whether delete_reminder is effective.
func (p CapabilityPlan) RemindersDeleteEnabled() bool { return p.remindersDelete }

// RemindersListsEnabled reports whether create_reminder_list and
// update_reminder_list are effective. Both need the reminders.lists token.
func (p CapabilityPlan) RemindersListsEnabled() bool { return p.remindersLists }

// RemindersListsDeleteEnabled reports whether delete_reminder_list is
// effective. It needs the reminders.lists.delete token.
func (p CapabilityPlan) RemindersListsDeleteEnabled() bool { return p.remindersListsDelete }

// RemindersWritesEnabled reports whether any Reminders mutation is effective.
func (p CapabilityPlan) RemindersWritesEnabled() bool {
	return p.remindersWrite || p.remindersDelete || p.remindersLists || p.remindersListsDelete
}

// RemindersEnabled reports whether any Reminders capability is effective.
// It is false for every configuration without ICLOUD_MCP_ENABLE_REMINDERS.
func (p CapabilityPlan) RemindersEnabled() bool {
	return p.remindersRead || p.RemindersWritesEnabled()
}

// DriveReadEnabled reports whether Drive read tools are effective.
func (p CapabilityPlan) DriveReadEnabled() bool { return p.driveRead }

// DriveWriteEnabled reports whether the Drive write tools are effective.
func (p CapabilityPlan) DriveWriteEnabled() bool { return p.driveWrite }

// DriveDeleteEnabled reports whether delete_drive_item is effective.
func (p CapabilityPlan) DriveDeleteEnabled() bool { return p.driveDelete }

// DriveEnabled reports whether any Drive capability is effective.
func (p CapabilityPlan) DriveEnabled() bool {
	return p.driveRead || p.driveWrite || p.driveDelete
}

// PhotosReadEnabled reports whether Photos read tools are effective.
func (p CapabilityPlan) PhotosReadEnabled() bool { return p.photosRead }

// PhotosWriteEnabled reports whether the Photos write tools are effective.
func (p CapabilityPlan) PhotosWriteEnabled() bool { return p.photosWrite }

// MapsReadEnabled reports whether the four Maps tools are effective.
func (p CapabilityPlan) MapsReadEnabled() bool { return p.mapsRead }

// MapsEnabled reports whether any Maps capability is effective.
func (p CapabilityPlan) MapsEnabled() bool { return p.mapsRead }

// MusicReadEnabled reports whether Music read tools are effective.
func (p CapabilityPlan) MusicReadEnabled() bool { return p.musicRead }

// MusicWriteEnabled reports whether the Music write tools are effective.
func (p CapabilityPlan) MusicWriteEnabled() bool { return p.musicWrite }

// MusicEnabled reports whether any Music capability is effective.
func (p CapabilityPlan) MusicEnabled() bool { return p.musicRead || p.musicWrite }

// PhotosEnabled reports whether any Photos capability is effective.
func (p CapabilityPlan) PhotosEnabled() bool {
	return p.photosRead || p.photosWrite
}

// RegisteredTools returns a sorted copy of the exact registration manifest.
func (p CapabilityPlan) RegisteredTools() []string {
	var names []string
	if p.calendarRead {
		names = append(names, calendarReadToolNames()...)
	}
	if p.calendarWrite {
		names = append(names, "create_event", "update_event")
	}
	if p.calendarDelete {
		names = append(names, "delete_event")
	}
	if p.calendarCollections {
		names = append(names, calendarCollectionToolNames()...)
	}
	if p.calendarCollectionsDelete {
		names = append(names, calendarCollectionDeleteToolNames()...)
	}
	if p.contactsRead {
		names = append(names, contactsReadToolNames()...)
	}
	if p.contactsWrite {
		names = append(names, "create_contact", "update_contact", "create_contact_group", "update_contact_group")
	}
	if p.contactsDelete {
		names = append(names, "delete_contact", "delete_contact_group")
	}
	if p.mailRead {
		names = append(names, mailReadToolNames()...)
	}
	if p.mailMutate {
		names = append(names, "set_message_flags", "move_message")
	}
	if p.mailTrash {
		names = append(names, "trash_message")
	}
	if p.mailSend {
		names = append(names, "send_message")
	}
	if p.mailReply {
		names = append(names, "reply_message")
	}
	if p.mailAttachmentsRead {
		names = append(names, "get_attachment")
	}
	if p.mailDrafts {
		names = append(names, "stage_attachment", "create_draft")
	}
	if p.mailMailboxesWrite {
		names = append(names, "create_mailbox", "rename_mailbox")
	}
	if p.mailMailboxesDelete {
		names = append(names, "delete_mailbox")
	}
	if p.remindersRead {
		names = append(names, remindersReadToolNames()...)
	}
	if p.remindersWrite {
		names = append(names, "create_reminder", "update_reminder")
	}
	if p.remindersDelete {
		names = append(names, "delete_reminder")
	}
	if p.remindersLists {
		names = append(names, reminderListToolNames()...)
	}
	if p.remindersListsDelete {
		names = append(names, reminderListDeleteToolNames()...)
	}
	if p.driveRead {
		names = append(names, driveReadToolNames()...)
	}
	if p.driveWrite {
		names = append(names, driveWriteToolNames()...)
	}
	if p.driveDelete {
		names = append(names, driveDeleteToolNames()...)
	}
	if p.photosRead {
		names = append(names, photosReadToolNames()...)
	}
	if p.photosWrite {
		names = append(names, photosWriteToolNames()...)
	}
	if p.mapsRead {
		names = append(names, mapsReadToolNames()...)
	}
	if p.musicRead {
		names = append(names, musicReadToolNames()...)
	}
	if p.musicWrite {
		names = append(names, musicWriteToolNames()...)
	}
	names = append(names, "icloud_capabilities")
	sort.Strings(names)
	return names
}

// RegisteredPrompts returns a sorted copy of the exact prompt manifest. A prompt
// appears only when every tool it can name is effective, so a host never shows a
// command that would call an absent tool.
func (p CapabilityPlan) RegisteredPrompts() []string {
	var names []string
	if p.CalendarReadEnabled() || p.RemindersReadEnabled() || p.MailReadEnabled() {
		names = append(names, promptDailyBrief)
	}
	if p.CalendarReadEnabled() {
		names = append(names, promptPlanWeek, promptScheduleMeeting)
	}
	if p.MailReadEnabled() {
		names = append(names, promptTriageInbox)
	}
	if p.RemindersWriteEnabled() {
		names = append(names, promptCaptureTask)
	}
	sort.Strings(names)
	return names
}

// ToolCount returns the number of tools in the finalized manifest.
func (p CapabilityPlan) ToolCount() int { return len(p.RegisteredTools()) }

func calendarReadToolNames() []string {
	return []string{
		"list_calendars", "search_events", "get_event", "get_calendar_changes",
		"find_free_slots", "validate_event", "calendar_capabilities",
	}
}

func calendarWriteToolNames() []string {
	return []string{"create_event", "update_event", "delete_event"}
}

// calendarCollectionToolNames lists the calendar.collections tools.
func calendarCollectionToolNames() []string {
	return []string{"create_calendar", "update_calendar"}
}

// calendarCollectionDeleteToolNames lists the calendar.collections.delete tool.
func calendarCollectionDeleteToolNames() []string {
	return []string{"delete_calendar"}
}

func contactsReadToolNames() []string {
	return []string{
		"list_address_books", "search_contacts", "get_contact",
		"list_contact_groups", "get_contact_group", "get_contact_changes",
	}
}

func remindersReadToolNames() []string {
	return []string{"list_reminder_lists", "search_reminders", "get_reminder"}
}

// reminderListToolNames lists the reminders.lists tools.
func reminderListToolNames() []string {
	return []string{"create_reminder_list", "update_reminder_list"}
}

// reminderListDeleteToolNames lists the reminders.lists.delete tool.
func reminderListDeleteToolNames() []string {
	return []string{"delete_reminder_list"}
}

func mailReadToolNames() []string {
	return []string{"list_mailboxes", "search_messages", "get_message", "get_thread", "get_mail_quota"}
}

// defaultLocationName returns the display name for tool descriptions and error
// messages. It returns loc.String() when loc is set and "UTC" otherwise. This
// matches the nil handling in icloud.ParseDateTime and keeps the schema
// consistent with parsing behavior.
func defaultLocationName(loc *time.Location) string {
	if loc == nil {
		return "UTC"
	}
	return loc.String()
}

// RegisterUnified composes all enabled domain registrations from one finalized
// plan. Disabled-domain handlers are never installed.
func RegisterUnified(s *server.MCPServer, deps Deps, plan CapabilityPlan) []string {
	if s == nil {
		panic("mcptools: cannot register tools on a nil MCP server")
	}
	if isNilDependency(deps.Service) && (plan.CalendarReadEnabled() || plan.CalendarWritesEnabled()) {
		panic("mcptools: Calendar tools are enabled but Calendar service is nil")
	}
	if deps.Redactor == nil {
		panic("mcptools: enabled tools require a non-nil redactor")
	}
	if deps.ContactsCursor == nil {
		deps.ContactsCursor = newContactsCursorCodec()
	}
	if deps.Idempotency == nil {
		deps.Idempotency = newIdempotencyStore()
		// Preserve the process clock hook used by deterministic tests.
		if defaultIdempotency != nil {
			deps.Idempotency.now = defaultIdempotency.now
		}
	}
	if plan.ContactsEnabled() && isNilDependency(deps.ContactsService) {
		panic("mcptools: Contacts tools are enabled but Contacts service is nil")
	}
	if plan.MailEnabled() && isNilDependency(deps.MailService) {
		panic("mcptools: Mail tools are enabled but Mail service is nil")
	}
	if plan.RemindersEnabled() && isNilDependency(deps.RemindersService) {
		panic("mcptools: Reminders tools are enabled but Reminders service is nil")
	}
	if plan.DriveEnabled() && isNilDependency(deps.DriveService) {
		panic("mcptools: Drive tools are enabled but Drive service is nil")
	}
	if plan.PhotosEnabled() && isNilDependency(deps.PhotosService) {
		panic("mcptools: Photos tools are enabled but Photos service is nil")
	}
	if plan.MapsEnabled() && isNilDependency(deps.MapsService) {
		panic("mcptools: Maps tools are enabled but Maps service is nil")
	}
	if plan.MusicEnabled() && isNilDependency(deps.MusicService) {
		panic("mcptools: Music tools are enabled but Music service is nil")
	}
	mutationsEnabled := plan.CalendarWritesEnabled() || plan.ContactsWritesEnabled() ||
		plan.MailMutationsEnabled() || plan.MailTrashEnabled() || plan.MailSendEnabled() || plan.MailDraftsEnabled() ||
		plan.RemindersWritesEnabled() ||
		plan.DriveWriteEnabled() || plan.DriveDeleteEnabled() || plan.PhotosWriteEnabled() || plan.MusicWriteEnabled()
	if mutationsEnabled && deps.Audit == nil {
		panic("mcptools: enabled mutation tools require a non-nil audit logger")
	}
	deps.ReadOnly = plan.ReadOnly()
	var registered []string
	if plan.CalendarReadEnabled() || plan.CalendarWritesEnabled() {
		registered = registerCalendar(s, deps, plan.CalendarReadEnabled(), plan.CalendarCreateUpdateEnabled(), plan.CalendarDeleteEnabled(), plan.CalendarCollectionsEnabled(), plan.CalendarCollectionsDeleteEnabled())
	}
	if plan.ContactsEnabled() {
		registered = append(registered, RegisterContacts(s, ContactsDeps{
			Service: deps.ContactsService, Audit: deps.Audit, Redactor: deps.Redactor, ResourceScopes: deps.ResourceScopes,
			Idempotency: deps.Idempotency, ContactsCursor: deps.ContactsCursor,
		}, plan.ContactsReadEnabled(), plan.ContactsCreateUpdateEnabled(), plan.ContactsDeleteEnabled())...)
	}
	if plan.MailEnabled() {
		registered = append(registered, RegisterMail(s, MailDeps{
			Service: deps.MailService, Audit: deps.Audit, Redactor: deps.Redactor, ResourceScopes: deps.ResourceScopes,
			Plan: plan,
		}, plan.MailReadEnabled(), plan.MailMutationsEnabled(), plan.MailTrashEnabled(), plan.MailSendEnabled(), plan.MailReplyEnabled())...)
	}
	if plan.RemindersEnabled() {
		registered = append(registered, registerReminders(s, deps, plan)...)
	}
	if plan.DriveEnabled() {
		registered = append(registered, registerDrive(s, deps, plan)...)
	}
	if plan.PhotosEnabled() {
		registered = append(registered, registerPhotos(s, deps, plan)...)
	}
	if plan.MapsEnabled() {
		registered = append(registered, registerMaps(s, deps, plan)...)
	}
	if plan.MusicEnabled() {
		registered = append(registered, registerMusic(s, deps, plan)...)
	}
	s.AddTool(newICloudCapabilitiesTool(plan), icloudCapabilitiesHandler(deps, plan))
	registered = append(registered, "icloud_capabilities")
	// Prompts are text recipes: they follow the same plan as the tools, so a
	// recipe never names a tool that this process did not register.
	prompts := registerPrompts(s, plan)
	sort.Strings(prompts)
	if expected := plan.RegisteredPrompts(); !slices.Equal(prompts, expected) {
		panic(fmt.Sprintf("mcptools: prompt manifest mismatch: got %v, want %v", prompts, expected))
	}
	// One wrapper covers the whole registered surface. It derives coverage from
	// the tool annotations, so a tool added later cannot skip the confirmation.
	// A second pass on the same server panics, so the wrapper cannot stack.
	if deps.confirm == nil {
		deps.confirm = newConfirmStore()
	}
	wrapConfirmedEffects(s, deps)
	sort.Strings(registered)

	expected := plan.RegisteredTools()
	if !slices.Equal(registered, expected) {
		panic(fmt.Sprintf("mcptools: registration manifest mismatch: got %v, want %v", registered, expected))
	}
	actual := make([]string, 0, len(s.ListTools()))
	for name := range s.ListTools() {
		actual = append(actual, name)
	}
	sort.Strings(actual)
	if !slices.Equal(actual, expected) {
		panic(fmt.Sprintf("mcptools: server tool inventory mismatch: got %v, want %v", actual, expected))
	}
	return actual
}

func isNilDependency(dependency any) bool {
	if dependency == nil {
		return true
	}
	value := reflect.ValueOf(dependency)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func registerCalendar(s *server.MCPServer, deps Deps, allowRead, allowWrite, allowDelete, allowCollections, allowCollectionsDelete bool) []string {
	var names []string
	if allowRead {
		s.AddTool(newListCalendarsTool(), listCalendarsHandler(deps))
		s.AddTool(newSearchEventsTool(deps.DefaultLocation), searchEventsHandler(deps))
		s.AddTool(newGetEventTool(), getEventHandler(deps))
		s.AddTool(newGetCalendarChangesTool(), getCalendarChangesHandler(deps))
		s.AddTool(newFindFreeSlotsTool(deps.DefaultLocation), findFreeSlotsHandler(deps))
		s.AddTool(newValidateEventTool(deps.DefaultLocation), validateEventHandler(deps))
		s.AddTool(newCalendarCapabilitiesTool(), calendarCapabilitiesHandler(deps))
		names = append(names, calendarReadToolNames()...)
	}
	if allowWrite {
		s.AddTool(newCreateEventTool(deps.DefaultLocation), createEventHandler(deps))
		s.AddTool(newUpdateEventTool(deps.DefaultLocation), updateEventHandler(deps))
		names = append(names, "create_event", "update_event")
	}
	if allowDelete {
		s.AddTool(newDeleteEventTool(deps.DefaultLocation), deleteEventHandler(deps))
		names = append(names, "delete_event")
	}
	if allowCollections {
		s.AddTool(newCreateCalendarTool(), createCalendarHandler(deps))
		s.AddTool(newUpdateCalendarTool(), updateCalendarHandler(deps))
		names = append(names, calendarCollectionToolNames()...)
	}
	if allowCollectionsDelete {
		s.AddTool(newDeleteCalendarTool(), deleteCalendarHandler(deps))
		names = append(names, calendarCollectionDeleteToolNames()...)
	}
	return names
}
