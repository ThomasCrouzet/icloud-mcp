package mcptools

import (
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// TestHelperOutputSchemasAcceptSparseAndFullResults validates the two ends of
// each result shape: every optional field null or absent, and every field set.
func TestHelperOutputSchemasAcceptSparseAndFullResults(t *testing.T) {
	number := func(n int) *int { return &n }
	size, seconds, offset := int64(1)<<40, 12.5, 50
	stamp := reminderStamp
	fullReminder := reminders.Reminder{
		ID: "r", ExternalID: "x", ListID: "l", ListTitle: "Inbox", Title: "t",
		Notes: ptr("n"), NotesTruncated: true, URL: ptr("https://example.com"),
		Priority: 1, Completed: true, CompletionDate: &stamp, Due: &stamp,
		DueTimeZone: "Europe/Paris", Start: &stamp, Location: ptr("Home"),
		Alarms: []reminders.Alarm{
			{Absolute: &stamp},
			{RelativeSeconds: number(-600)},
			{Proximity: reminders.AlarmProximityEnter, Location: &reminders.AlarmLocation{
				Title: "Home", Latitude: 45.5, Longitude: -4, RadiusM: number(100),
			}},
		},
		Recurrence: &reminders.Recurrence{
			Frequency: reminders.RecurrenceYearly, Interval: 1,
			DaysOfWeek: []string{"MO", "-1FR"}, SetPositions: []int{-1}, DaysOfMonth: []int{1},
			MonthsOfYear: []int{12}, WeeksOfYear: []int{52}, DaysOfYear: []int{366},
			End: &reminders.RecurrenceEnd{Count: number(3)},
		},
		Created: &stamp, LastModified: &stamp,
	}
	endless := reminders.Reminder{ID: "r", Alarms: []reminders.Alarm{}, Recurrence: &reminders.Recurrence{Frequency: reminders.RecurrenceDaily, Interval: 1}}
	fullAsset := photos.Asset{
		ID: "a", MediaType: "video", Favorite: true, Hidden: true, Width: 1, Height: 1,
		CreatedAt: &stamp, ModifiedAt: &stamp, DurationSeconds: &seconds,
		Location: &photos.Location{Latitude: 45, Longitude: 4.5},
	}

	for _, tc := range []struct {
		name    string
		output  mcp.ToolOption
		payload any
	}{
		{"reminder_lists_empty", mcp.WithOutputSchema[remindersListsResponse](), remindersListsResponse{Lists: []reminders.List{}}},
		{"reminder_lists_color", mcp.WithOutputSchema[remindersListsResponse](), remindersListsResponse{Count: 2, Lists: []reminders.List{{ID: "l"}, {ID: "m", Color: ptr("#FF0000")}}}},
		{"reminders_empty", mcp.WithOutputSchema[remindersSearchResponse](), remindersSearchResponse{Reminders: []reminders.Reminder{}}},
		{"reminders_mixed", mcp.WithOutputSchema[remindersSearchResponse](), remindersSearchResponse{Count: 3, Reminders: []reminders.Reminder{{Alarms: []reminders.Alarm{}}, endless, fullReminder}}},
		{"drive_empty", mcp.WithOutputSchema[driveListResponse](), driveListResponse{Path: "/", Items: []drive.Item{}}},
		{"drive_mixed", mcp.WithOutputSchema[driveListResponse](), driveListResponse{Path: "/", Count: 2, Items: []drive.Item{{Kind: "folder"}, {Kind: "file", Size: &size, Modified: &stamp}}, Truncated: true, NextAfter: "b"}},
		{"albums_empty", mcp.WithOutputSchema[photosAlbumsResponse](), photosAlbumsResponse{Albums: []photos.Album{}}},
		{"albums_no_count", mcp.WithOutputSchema[photosAlbumsResponse](), photosAlbumsResponse{Count: 1, Albums: []photos.Album{{ID: "a", Kind: photos.KindAlbum}}}},
		{"photos_empty", mcp.WithOutputSchema[photosSearchResponse](), photosSearchResponse{Assets: []photos.Asset{}}},
		{"photos_mixed", mcp.WithOutputSchema[photosSearchResponse](), photosSearchResponse{Count: 2, Assets: []photos.Asset{{ID: "a"}, fullAsset}, Truncated: true, NextOffset: &offset}},
		{"photo_export", mcp.WithOutputSchema[photoExportMetadata](), photoExportMetadata{Asset: fullAsset, MIMEType: "image/jpeg"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeSchemaValidate(t, mcp.NewTool(tc.name, tc.output), writeJSON(nil, tc.payload))
		})
	}
}
