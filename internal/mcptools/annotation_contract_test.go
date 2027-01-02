package mcptools

import (
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/mark3labs/mcp-go/mcp"
)

// TestMutationAnnotationsAreConservative prevents risk hints from drifting
// when a mutation tool gains fields that clear or replace data. A tool is
// marked destructive when a repeated or partial call can remove or replace
// user data. It is marked idempotent only with a documented repeat-call
// postcondition.
func TestMutationAnnotationsAreConservative(t *testing.T) {
	defaultLoc := time.UTC
	tools := []mcp.Tool{
		newCreateEventTool(defaultLoc),
		newUpdateEventTool(defaultLoc),
		newDeleteEventTool(defaultLoc),
		newCreateContactTool(),
		newUpdateContactTool(),
		newDeleteContactTool(),
		newSetMessageFlagsTool(),
		newMoveMessageTool(),
		newTrashMessageTool(),
		newSendMessageTool(false),
		newReplyMessageTool(false),
		newSendMessageTool(true),
		newReplyMessageTool(true),
		newStageAttachmentTool(),
		newCreateDraftTool(),
		newCreateReminderTool(),
		newUpdateReminderTool(),
		newDeleteReminderTool(),
		newCreateCalendarTool(),
		newUpdateCalendarTool(),
		newDeleteCalendarTool(),
		newCreateDriveFolderTool(),
		newDownloadDriveItemTool(),
		newWriteDriveFileTool(),
		newMoveDriveItemTool(),
		newEvictDriveItemTool(),
		newRestoreDriveFileVersionTool(),
		newDeleteDriveItemTool(),
		newUpdatePhotoTool(),
		newCreatePhotoAlbumTool(),
		newAddPhotosToAlbumTool(),
		newRemovePhotosFromAlbumTool(),
		newStagePhotoTool(),
		newImportPhotoTool(),
	}
	want := map[string]struct {
		destructive bool
		idempotent  bool
	}{
		"create_event":        {false, false},
		"update_event":        {true, false},
		"delete_event":        {true, true},
		"create_contact":      {false, false},
		"update_contact":      {true, false},
		"delete_contact":      {true, true},
		"set_message_flags":   {false, false},
		"move_message":        {true, false},
		"trash_message":       {true, false},
		"send_message":        {true, false},
		"reply_message":       {true, false},
		"stage_attachment":    {false, false},
		"create_draft":        {false, false},
		"create_reminder":     {false, false},
		"update_reminder":     {true, false},
		"delete_reminder":     {true, true},
		"create_calendar":     {false, false},
		"update_calendar":     {true, false},
		"delete_calendar":     {true, true},
		"create_drive_folder": {false, false},
		// A download writes the local copy, so it is not a read. A repeat
		// leaves the same item local.
		"download_drive_item": {false, true},
		"write_drive_file":    {true, false},
		"move_drive_item":     {true, false},
		"evict_drive_item":    {false, true},
		// A restore replaces the current text and leaves no version of it. A
		// repeat with the old modified value is refused as stale.
		"restore_drive_file_version": {true, false},
		"delete_drive_item":          {true, true},
		"update_photo":               {false, true},
		"create_photo_album":         {false, false},
		"add_photos_to_album":        {false, true},
		// A removal drops the place of the item in the album. A repeat finds
		// the item absent and changes nothing.
		"remove_photos_from_album": {true, true},
		"stage_photo":              {false, false},
		"import_photo":             {false, false},
	}
	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if len(names) != len(want) {
		t.Fatalf("mutation tool count = %d, want %d", len(names), len(want))
	}
	for _, tool := range tools {
		expected, ok := want[tool.Name]
		if !ok {
			t.Fatalf("unreviewed mutation tool %q", tool.Name)
		}
		if tool.Annotations.ReadOnlyHint == nil || *tool.Annotations.ReadOnlyHint {
			t.Errorf("%s must declare readOnlyHint=false", tool.Name)
		}
		if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint != expected.destructive {
			t.Errorf("%s destructiveHint = %v, want %v", tool.Name, tool.Annotations.DestructiveHint, expected.destructive)
		}
		if tool.Annotations.IdempotentHint == nil || *tool.Annotations.IdempotentHint != expected.idempotent {
			t.Errorf("%s idempotentHint = %v, want %v", tool.Name, tool.Annotations.IdempotentHint, expected.idempotent)
		}
	}
}

// TestAttachmentReadAnnotations keeps get_attachment a read: it uses PEEK and
// keeps no copy, so a repeated call has the same effect.
func TestAttachmentReadAnnotations(t *testing.T) {
	tool := newGetAttachmentTool()
	if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
		t.Errorf("%s must declare readOnlyHint=true", tool.Name)
	}
	if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
		t.Errorf("%s must declare destructiveHint=false", tool.Name)
	}
	if tool.Annotations.IdempotentHint == nil || !*tool.Annotations.IdempotentHint {
		t.Errorf("%s must declare idempotentHint=true", tool.Name)
	}
}

// TestEveryUpdateToolIsDestructive lists the complete surface, every domain
// and permission on, and requires destructiveHint=true on each update_*
// tool. An update can clear or replace fields, so a host must ask first.
func TestEveryUpdateToolIsDestructive(t *testing.T) {
	plan := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
		CalendarCollections: true, CalendarCollectionsDelete: true,
		ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
		RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
	})
	runtime := newContractRuntime(t, contractProfile{name: "every-capability", plan: plan})
	updates := 0
	for name, tool := range runtime.tools {
		if !strings.HasPrefix(name, "update_") {
			continue
		}
		updates++
		if tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
			t.Errorf("%s must declare destructiveHint=true", name)
		}
	}
	if updates < 3 {
		t.Fatalf("found %d update tools, want update_event, update_contact, and update_reminder", updates)
	}
}

// TestDeleteToolsDeclareIdempotent applies the MCP meaning of idempotentHint:
// calling the tool again with the same arguments has no additional effect on
// the account. A delete that already ran leaves the target missing, so a repeat
// refuses and changes nothing. Every delete tool must say so, whatever the
// domain or the helper it uses.
func TestDeleteToolsDeclareIdempotent(t *testing.T) {
	tools := []mcp.Tool{
		newDeleteEventTool(time.UTC),
		newDeleteContactTool(),
		newDeleteContactGroupTool(),
		newDeleteCalendarTool(),
		newDeleteReminderTool(),
		newDeleteReminderListTool(),
		newDeleteDriveItemTool(),
		newDeleteMailboxTool(),
	}
	want := []string{
		"delete_calendar",
		"delete_contact",
		"delete_contact_group",
		"delete_drive_item",
		"delete_event",
		"delete_mailbox",
		"delete_reminder",
		"delete_reminder_list",
	}
	got := make([]string, 0, len(tools))
	for _, tool := range tools {
		got = append(got, tool.Name)
		if tool.Annotations.IdempotentHint == nil || !*tool.Annotations.IdempotentHint {
			t.Errorf("%s must declare idempotentHint=true", tool.Name)
		}
		if tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
			t.Errorf("%s must declare destructiveHint=true", tool.Name)
		}
		if tool.Annotations.ReadOnlyHint == nil || *tool.Annotations.ReadOnlyHint {
			t.Errorf("%s must declare readOnlyHint=false", tool.Name)
		}
	}
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Fatalf("delete tools = %v, want %v", got, want)
	}
}
