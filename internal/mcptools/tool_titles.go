package mcptools

import "github.com/mark3labs/mcp-go/mcp"

// toolTitles holds the short display title of each tool. A host shows the
// title instead of the raw name, for example when it asks the user to approve
// a call. TestEveryToolHasTitle fails when a registered tool has
// no title.
var toolTitles = map[string]string{
	"icloud_capabilities":   "iCloud capabilities",
	"calendar_capabilities": "Calendar capabilities",
	"list_calendars":        "List calendars",
	"search_events":         "Search events",
	"get_event":             "Get event",
	"get_calendar_changes":  "Get calendar changes",
	"find_free_slots":       "Find free slots",
	"validate_event":        "Validate event",
	"create_event":          "Create event",
	"update_event":          "Update event",
	"delete_event":          "Delete event",
	"create_calendar":       "Create calendar",
	"update_calendar":       "Update calendar",
	"delete_calendar":       "Delete calendar",

	"list_address_books":   "List address books",
	"search_contacts":      "Search contacts",
	"get_contact":          "Get contact",
	"get_contact_changes":  "Get contact changes",
	"list_contact_groups":  "List contact groups",
	"get_contact_group":    "Get contact group",
	"create_contact":       "Create contact",
	"update_contact":       "Update contact",
	"delete_contact":       "Delete contact",
	"create_contact_group": "Create contact group",
	"update_contact_group": "Update contact group",
	"delete_contact_group": "Delete contact group",

	"list_mailboxes":    "List mailboxes",
	"search_messages":   "Search messages",
	"get_message":       "Get message",
	"get_thread":        "Get thread",
	"get_attachment":    "Get attachment",
	"get_mail_quota":    "Get mail quota",
	"set_message_flags": "Set message flags",
	"move_message":      "Move message",
	"trash_message":     "Trash message",
	"send_message":      "Send message",
	"reply_message":     "Reply to message",
	"stage_attachment":  "Stage attachment",
	"create_draft":      "Create draft",
	"create_mailbox":    "Create mailbox",
	"rename_mailbox":    "Rename mailbox",
	"delete_mailbox":    "Delete mailbox",

	"list_reminder_lists":  "List reminder lists",
	"search_reminders":     "Search reminders",
	"get_reminder":         "Get reminder",
	"create_reminder":      "Create reminder",
	"update_reminder":      "Update reminder",
	"delete_reminder":      "Delete reminder",
	"create_reminder_list": "Create reminder list",
	"update_reminder_list": "Update reminder list",
	"delete_reminder_list": "Delete reminder list",

	"list_drive_items":           "List Drive items",
	"get_drive_item":             "Get Drive item",
	"read_drive_file":            "Read Drive file",
	"download_drive_item":        "Download Drive item",
	"create_drive_folder":        "Create Drive folder",
	"write_drive_file":           "Write Drive file",
	"move_drive_item":            "Move Drive item",
	"evict_drive_item":           "Evict Drive item",
	"list_drive_file_versions":   "List Drive file versions",
	"read_drive_file_version":    "Read Drive file version",
	"restore_drive_file_version": "Restore Drive file version",
	"delete_drive_item":          "Delete Drive item",

	"list_photo_albums":   "List photo albums",
	"search_photos":       "Search photos",
	"get_photo_metadata":  "Get photo metadata",
	"export_photo_jpeg":   "Export photo as JPEG",
	"update_photo":        "Update photo",
	"create_photo_album":  "Create photo album",
	"add_photos_to_album": "Add photos to album",

	"get_travel_time": "Get travel time",
	"search_places":   "Search places",
	"geocode_address": "Geocode address",
	"reverse_geocode": "Reverse geocode",

	"list_music_playlists":         "List music playlists",
	"get_music_playlist":           "Get music playlist",
	"search_music_library":         "Search music library",
	"search_music_catalog":         "Search music catalog",
	"list_recently_played":         "List recently played",
	"create_music_playlist":        "Create music playlist",
	"add_tracks_to_music_playlist": "Add tracks to music playlist",
}

// newTool builds a tool with its title from toolTitles. Every tool definition
// uses it instead of mcp.NewTool, so no tool is registered without a title.
func newTool(name string, opts ...mcp.ToolOption) mcp.Tool {
	if title := toolTitles[name]; title != "" {
		opts = append([]mcp.ToolOption{mcp.WithToolTitle(title)}, opts...)
	}
	return mcp.NewTool(name, opts...)
}
