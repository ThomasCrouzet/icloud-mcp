package mcptools

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"testing"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// newTestServer builds a *server.MCPServer with the tools registered (via
// mcptools.Register) against a MockService, exactly the production wiring
// minus the real iCloud client.
func newTestServer(readOnly bool) *server.MCPServer {
	s := server.NewMCPServer("icloud-mcp-test", "test", server.WithToolCapabilities(false))
	deps := Deps{
		Service:  &icloud.MockService{},
		Audit:    security.NewAuditLogger(&discardWriter{}),
		Redactor: security.NewRedactor("unused-secret"),
	}
	Register(s, deps, readOnly)
	return s
}

// listToolNames connects to the server through an in-process MCP client (as
// a real stdio client would), initializes the session, then lists the
// exposed tools. This exercises the required READ_ONLY behavior: the write
// tools must be removed from tools/list, not merely rejected at execution
// time.
func listToolNames(t *testing.T, s *server.MCPServer) []string {
	t.Helper()
	c, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "0.0.0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	res, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make([]string, len(res.Tools))
	for i, tool := range res.Tools {
		names[i] = tool.Name
	}
	return names
}

func TestRegister_ReadOnlyExposesOnlyReadTools(t *testing.T) {
	s := newTestServer(true)
	names := listToolNames(t, s)

	want := map[string]bool{
		"list_calendars": true, "search_events": true, "get_event": true,
		"get_calendar_changes": true,
		"find_free_slots":      true, "validate_event": true, "calendar_capabilities": true,
		"icloud_capabilities": true,
	}
	if len(names) != len(want) {
		t.Fatalf("READ_ONLY: %d tools registered, want %d: %v", len(names), len(want), names)
	}
	for _, n := range names {
		if !want[n] {
			t.Errorf("unexpected tool in READ_ONLY mode: %q", n)
		}
		// Mutations must stay absent.
		if n == "create_event" || n == "update_event" || n == "delete_event" {
			t.Errorf("mutation tool present in READ_ONLY: %q", n)
		}
	}
}

func TestRegister_FullModeExposesAllTools(t *testing.T) {
	s := newTestServer(false)
	names := listToolNames(t, s)

	want := map[string]bool{
		"list_calendars": true, "search_events": true, "get_event": true,
		"get_calendar_changes": true,
		"find_free_slots":      true, "validate_event": true, "calendar_capabilities": true,
		"create_event": true, "update_event": true, "delete_event": true,
		"icloud_capabilities": true,
	}
	if len(names) != len(want) {
		t.Fatalf("full mode: %d tools registered, want %d: %v", len(names), len(want), names)
	}
	for _, n := range names {
		if !want[n] {
			t.Errorf("unexpected tool: %q", n)
		}
		delete(want, n)
	}
	if len(want) != 0 {
		t.Errorf("missing tools: %v", want)
	}
}

func TestCapabilityPlanAllCombinationsAndRegistrationFormula(t *testing.T) {
	for bits := 0; bits < 32; bits++ {
		readOnly := bits&1 != 0
		contactsEnabled := bits&2 != 0
		mailEnabled := bits&4 != 0
		mailMutations := bits&8 != 0
		mailSend := bits&16 != 0
		name := fmt.Sprintf("ro=%t/contacts=%t/mail=%t/mutations=%t/send=%t",
			readOnly, contactsEnabled, mailEnabled, mailMutations, mailSend)
		t.Run(name, func(t *testing.T) {
			plan := NewCapabilityPlan(readOnly, contactsEnabled, mailEnabled, mailMutations, mailSend)
			globalWrites := !readOnly
			effectiveMutation := globalWrites && mailEnabled && mailMutations
			effectiveSend := globalWrites && mailEnabled && mailSend
			wantCount := 8
			if globalWrites {
				wantCount += 3
			}
			if contactsEnabled {
				wantCount += 6
				if globalWrites {
					wantCount += 6
				}
			}
			if mailEnabled {
				// list_mailboxes, search_messages, get_message, get_thread, and
				// get_mail_quota.
				wantCount += 5
			}
			if effectiveMutation {
				wantCount += 3
			}
			if effectiveSend {
				wantCount += 2
			}

			if plan.ToolCount() != wantCount {
				t.Fatalf("plan count = %d, want formula result %d", plan.ToolCount(), wantCount)
			}
			if plan.ContactsWritesEnabled() != (contactsEnabled && globalWrites) ||
				plan.MailMutationsEnabled() != effectiveMutation || plan.MailSendEnabled() != effectiveSend {
				t.Fatalf("effective capability gates are inconsistent: %#v", plan)
			}

			s := server.NewMCPServer("icloud-mcp-test", "test", server.WithToolCapabilities(false))
			registered := RegisterUnified(s, Deps{
				Service:         &icloud.MockService{},
				ContactsService: &fakeContactsService{},
				MailService:     &mailToolsFakeService{},
				Audit:           security.NewAuditLogger(&discardWriter{}),
				Redactor:        security.NewRedactor("unused-secret"),
			}, plan)
			listed := listToolNames(t, s)
			sort.Strings(listed)
			if !slices.Equal(registered, plan.RegisteredTools()) || !slices.Equal(listed, registered) {
				t.Fatalf("plan/registration/tools-list mismatch: plan=%v registered=%v listed=%v",
					plan.RegisteredTools(), registered, listed)
			}
			if readOnly {
				assertPlanHasNoEffect(t, plan)
			}
		})
	}

	// Read-only is the second line of defense after the config layer, so it
	// must clear every effect of a raw capability set that grants all tokens.
	t.Run("read-only clears every effect of an all-on set", func(t *testing.T) {
		assertPlanHasNoEffect(t, NewCapabilityPlanFromConfig(true, allCapabilityTokens()))
	})
}

// allCapabilityTokens returns a capability set that grants every token.
func allCapabilityTokens() config.CapabilitySet {
	return config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
		CalendarCollections: true, CalendarCollectionsDelete: true,
		ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true,
		RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
		RemindersLists: true, RemindersListsDelete: true,
		DriveRead: true, DriveWrite: true, DriveDelete: true,
		PhotosRead: true, PhotosWrite: true,
	}
}

// assertPlanHasNoEffect fails when a plan enables any effect: a write, a
// delete, a send, or the Sent-copy archive.
func assertPlanHasNoEffect(t *testing.T, plan CapabilityPlan) {
	t.Helper()
	effects := map[string]bool{
		"calendar.write":           plan.CalendarCreateUpdateEnabled(),
		"calendar.delete":          plan.CalendarDeleteEnabled(),
		"calendar.collections":     plan.CalendarCollectionsEnabled(),
		"calendar.collections.del": plan.CalendarCollectionsDeleteEnabled(),
		"contacts.write":           plan.ContactsCreateUpdateEnabled(),
		"contacts.delete":          plan.ContactsDeleteEnabled(),
		"mail.mutate":              plan.MailMutationsEnabled(),
		"mail.trash":               plan.MailTrashEnabled(),
		"mail.send":                plan.MailSendEnabled(),
		"mail.reply":               plan.MailReplyEnabled(),
		"mail.archive":             plan.MailArchiveEnabled(),
		"mail.attachments.send":    plan.MailAttachmentsSendEnabled(),
		"mail.drafts":              plan.MailDraftsEnabled(),
		"mail.mailboxes.write":     plan.MailMailboxesWriteEnabled(),
		"mail.mailboxes.delete":    plan.MailMailboxesDeleteEnabled(),
		"reminders.write":          plan.RemindersWriteEnabled(),
		"reminders.delete":         plan.RemindersDeleteEnabled(),
		"reminders.lists":          plan.RemindersListsEnabled(),
		"reminders.lists.delete":   plan.RemindersListsDeleteEnabled(),
		"drive.write":              plan.DriveWriteEnabled(),
		"drive.delete":             plan.DriveDeleteEnabled(),
		"photos.write":             plan.PhotosWriteEnabled(),
	}
	if !plan.ReadOnly() {
		t.Error("read-only plan does not report ReadOnly")
	}
	for name, enabled := range effects {
		if enabled {
			t.Errorf("read-only plan enables effect %s", name)
		}
	}
}

func TestRegister_DeleteEventHasDestructiveAnnotation(t *testing.T) {
	s := newTestServer(false)
	c, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "0.0.0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	res, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "delete_event" {
			continue
		}
		if tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
			t.Errorf("delete_event should have DestructiveHint=true")
		}
		return
	}
	t.Fatal("delete_event tool not found")
}

func TestRegister_UpdateEventIsNotIdempotentHint(t *testing.T) {
	// update_event increments SEQUENCE and rewrites DTSTAMP after each success.
	// A conditional PUT means that an automatic retry can receive a 412
	// concurrent_modification error. Keep IdempotentHint false so hosts do not
	// automatically retry this tool.
	s := newTestServer(false)
	c, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	initReq := mcp.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "0.0.0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	res, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "update_event" {
			continue
		}
		if tool.Annotations.IdempotentHint != nil && *tool.Annotations.IdempotentHint {
			t.Errorf("update_event should not have IdempotentHint=true")
		}
		return
	}
	t.Fatal("update_event tool not found")
}
