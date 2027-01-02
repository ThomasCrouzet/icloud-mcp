package mcptools

import (
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// confirmTargetCapabilities grants every capability, so the reviewed target
// table covers the complete effect surface.
func confirmTargetCapabilities() config.CapabilitySet {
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

// confirmTargetCase states what one confirmation prompt must show before the
// effect runs: the arguments of a representative call, and the exact fragments
// the prompt has to quote from them.
type confirmTargetCase struct {
	args map[string]any
	want []string
}

// confirmTargetCases is the reviewed target summary of every tool that the
// confirmation layer wraps. A new effectful tool fails
// TestConfirmPromptNamesEveryTarget until its prompt is reviewed here, and a
// prompt that stops naming its target fails on the fragment list.
var confirmTargetCases = map[string]confirmTargetCase{
	"add_photos_to_album": {args: map[string]any{"id": "asset-9", "album_id": "album-9"}, want: []string{`id="asset-9"`, `album_id="album-9"`}},
	"create_calendar":     {args: map[string]any{"name": "Work"}, want: []string{`name="Work"`}},
	"create_contact": {args: map[string]any{"address_book": "book-1", "display_name": "Jane Doe"},
		want: []string{`address_book="book-1"`, `display_name="Jane Doe"`}},
	"create_contact_group": {args: map[string]any{"address_book": "book-1", "name": "Crew"},
		want: []string{`address_book="book-1"`, `name="Crew"`}},
	"create_draft": {args: map[string]any{"to": []any{"recipient@example.invalid"}, "subject": "Draft subject"},
		want: []string{"to=1", `subject="Draft subject"`}},
	"create_drive_folder":  {args: map[string]any{"path": "/Reports"}, want: []string{`path="/Reports"`}},
	"create_event":         {args: map[string]any{"calendar": "/cal/home/", "title": "Review"}, want: []string{`calendar="/cal/home/"`, `title="Review"`}},
	"create_mailbox":       {args: map[string]any{"name": "Archive"}, want: []string{`name="Archive"`}},
	"create_photo_album":   {args: map[string]any{"title": "Summer"}, want: []string{`title="Summer"`}},
	"create_reminder":      {args: map[string]any{"list_id": "L1", "title": "Buy milk"}, want: []string{`list_id="L1"`, `title="Buy milk"`}},
	"create_reminder_list": {args: map[string]any{"title": "Errands"}, want: []string{`title="Errands"`}},
	"delete_calendar": {args: map[string]any{"calendar": "/cal/work/", "confirm_name": "Work"},
		want: []string{`calendar="/cal/work/"`, `confirm_name="Work"`}},
	"delete_contact": {args: map[string]any{"address_book": "book-1", "uid": "contact-1"},
		want: []string{`address_book="book-1"`, `uid="contact-1"`}},
	"delete_contact_group": {args: map[string]any{"address_book": "book-1", "uid": "group-1"},
		want: []string{`address_book="book-1"`, `uid="group-1"`}},
	"delete_drive_item": {args: map[string]any{"path": "/Old/report.pdf", "confirm_name": "report.pdf"},
		want: []string{`path="/Old/report.pdf"`, `confirm_name="report.pdf"`}},
	"delete_event": {args: map[string]any{"calendar": "/cal/home/", "uid": "event-1"},
		want: []string{`calendar="/cal/home/"`, `uid="event-1"`}},
	"delete_mailbox": {args: map[string]any{"name": "Projects", "confirm_name": "Projects"},
		want: []string{`name="Projects"`, `confirm_name="Projects"`}},
	"delete_reminder": {args: map[string]any{"id": "reminder-1"}, want: []string{`id="reminder-1"`}},
	"delete_reminder_list": {args: map[string]any{"id": "L9", "confirm_name": "Errands"},
		want: []string{`id="L9"`, `confirm_name="Errands"`}},
	"download_drive_item": {args: map[string]any{"path": "/Big/movie.mov"}, want: []string{`path="/Big/movie.mov"`}},
	"evict_drive_item":    {args: map[string]any{"path": "/Big/archive.zip"}, want: []string{`path="/Big/archive.zip"`}},
	// A move names both ends: the source and the destination.
	"move_drive_item": {args: map[string]any{"from": "/Inbox/x.txt", "to": "/Archive/x.txt"},
		want: []string{`from="/Inbox/x.txt"`, `to="/Archive/x.txt"`}},
	"import_photo": {args: map[string]any{"handle": "stg_00000000000000000000000000000001", "album_id": "album-9"},
		want: []string{`handle="stg_00000000000000000000000000000001"`, `album_id="album-9"`}},
	"remove_photos_from_album": {args: map[string]any{"id": "asset-9", "album_id": "album-9"}, want: []string{`id="asset-9"`, `album_id="album-9"`}},
	"stage_photo":              {args: map[string]any{"filename": "beach.jpg"}, want: []string{`filename="beach.jpg"`}},
	"move_message": {args: map[string]any{"mailbox": "INBOX", "uid": 7, "destination": "Archive"},
		want: []string{`mailbox="INBOX"`, `destination="Archive"`}},
	"rename_mailbox": {args: map[string]any{"name": "Projects", "new_name": "Work"},
		want: []string{`name="Projects"`, `new_name="Work"`}},
	"reply_message": {args: map[string]any{"mailbox": "INBOX", "uid": 7, "mode": "reply_all"},
		want: []string{`mailbox="INBOX"`, `mode="reply_all"`}},
	"send_message": {args: map[string]any{"to": []any{"recipient@example.invalid"}, "cc": []any{"copy@example.invalid"},
		"bcc": []any{"blind@example.invalid"}, "attachments": []any{"part-1"}, "subject": "Synthetic subject",
		"body": "Body text", "html": "<p>Body text</p>"},
		want: []string{"to=1", "cc=1", "bcc=1", `subject="Synthetic subject"`, "body=9 bytes"}},
	"set_message_flags": {args: map[string]any{"mailbox": "INBOX", "uid": 7, "operation": "add"},
		want: []string{`mailbox="INBOX"`, `operation="add"`}},
	"stage_attachment": {args: map[string]any{"filename": "notes.txt"}, want: []string{`filename="notes.txt"`}},
	"trash_message": {args: map[string]any{"mailbox": "INBOX", "uid_validity": 9, "uid": 7},
		want: []string{`mailbox="INBOX"`, `uid_validity="9"`, `uid="7"`}},
	"update_calendar": {args: map[string]any{"calendar": "/cal/work/", "name": "Renamed"},
		want: []string{`calendar="/cal/work/"`, `name="Renamed"`}},
	"update_contact": {args: map[string]any{"address_book": "book-1", "uid": "contact-1"},
		want: []string{`address_book="book-1"`, `uid="contact-1"`}},
	"update_contact_group": {args: map[string]any{"address_book": "book-1", "uid": "group-1", "name": "Renamed"},
		want: []string{`address_book="book-1"`, `name="Renamed"`}},
	"update_event": {args: map[string]any{"calendar": "/cal/home/", "uid": "event-1"},
		want: []string{`calendar="/cal/home/"`, `uid="event-1"`}},
	"update_photo":    {args: map[string]any{"id": "asset-9"}, want: []string{`id="asset-9"`}},
	"update_reminder": {args: map[string]any{"id": "reminder-1"}, want: []string{`id="reminder-1"`}},
	"update_reminder_list": {args: map[string]any{"id": "L9", "title": "Renamed"},
		want: []string{`id="L9"`, `title="Renamed"`}},
	"restore_drive_file_version": {args: map[string]any{"path": "/Docs/a.txt", "version_id": "QUJDREVGRw==", "modified": "2026-12-10T20:00:00.123456789Z"},
		want: []string{`path="/Docs/a.txt"`, `version_id="QUJDREVGRw=="`}},
	"write_drive_file": {args: map[string]any{"path": "/Notes/todo.txt"}, want: []string{`path="/Notes/todo.txt"`}},
}

// TestConfirmPromptNamesEveryTarget is the table guard over the confirmation
// layer: every tool it wraps has a reviewed prompt, and that prompt quotes the
// caller value that identifies the effect.
func TestConfirmPromptNamesEveryTarget(t *testing.T) {
	f := newContractRuntime(t, contractProfile{name: "confirm-target", plan: NewCapabilityPlanFromConfig(false, confirmTargetCapabilities())})
	covered := 0
	for name, tool := range f.tools {
		if !confirmCovers(config.ConfirmAll, tool) {
			continue
		}
		covered++
		reviewed, ok := confirmTargetCases[name]
		if !ok {
			t.Fatalf("%s is wrapped by the confirmation layer but has no reviewed target summary", name)
		}
		message := buildConfirmMessage(name, reviewed.args)
		for _, want := range reviewed.want {
			if !strings.Contains(message, want) {
				t.Fatalf("%s prompt %q omits %q", name, message, want)
			}
		}
	}
	if covered != len(confirmTargetCases) {
		t.Fatalf("the confirmation layer wraps %d tools, the reviewed target table has %d", covered, len(confirmTargetCases))
	}
	for name := range confirmTargetCases {
		tool, ok := f.tools[name]
		if !ok {
			t.Fatalf("reviewed target tool %q is not registered", name)
		}
		if !confirmCovers(config.ConfirmAll, tool) {
			t.Fatalf("reviewed target tool %q is not wrapped by the confirmation layer", name)
		}
	}
}
