package mcptools

import (
	"context"
	"sync/atomic"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// contractRemindersBackend counts every Reminders service call of the
// contract runtime. A rejected argument must leave the count unchanged.
type contractRemindersBackend struct{ calls atomic.Int64 }

// snapshot returns 0 for a runtime built without a Reminders backend.
func (b *contractRemindersBackend) snapshot() int64 {
	if b == nil {
		return 0
	}
	return b.calls.Load()
}

func (b *contractRemindersBackend) Status(context.Context) (reminders.Status, error) {
	b.calls.Add(1)
	return reminders.Status{Authorization: reminders.AuthorizationFullAccess}, nil
}

func (b *contractRemindersBackend) ListLists(context.Context) (reminders.ListsResult, error) {
	b.calls.Add(1)
	return reminders.ListsResult{Lists: []reminders.List{}}, nil
}

func (b *contractRemindersBackend) Search(context.Context, reminders.SearchArgs) (reminders.SearchResult, error) {
	b.calls.Add(1)
	return reminders.SearchResult{Reminders: []reminders.Reminder{}}, nil
}

func (b *contractRemindersBackend) Get(_ context.Context, id string) (reminders.Reminder, error) {
	b.calls.Add(1)
	return reminders.Reminder{ID: id, ListID: "L1"}, nil
}

func (b *contractRemindersBackend) Create(_ context.Context, args reminders.CreateArgs) (reminders.Reminder, error) {
	b.calls.Add(1)
	return reminders.Reminder{ID: "R1", ListID: args.ListID}, nil
}

func (b *contractRemindersBackend) Update(_ context.Context, args reminders.UpdateArgs) (reminders.Reminder, error) {
	b.calls.Add(1)
	return reminders.Reminder{ID: args.ID, ListID: "L1"}, nil
}

func (b *contractRemindersBackend) Delete(_ context.Context, args reminders.DeleteArgs) (reminders.DeleteResult, error) {
	b.calls.Add(1)
	return reminders.DeleteResult{Deleted: true, ID: args.ID}, nil
}

func (b *contractRemindersBackend) CreateList(_ context.Context, args reminders.ListArgs) (reminders.ListMutationResult, error) {
	b.calls.Add(1)
	return reminders.ListMutationResult{List: reminders.List{ID: "L1", Title: args.Title}, ColorApplied: true}, nil
}

func (b *contractRemindersBackend) UpdateList(_ context.Context, args reminders.ListUpdateArgs) (reminders.ListMutationResult, error) {
	b.calls.Add(1)
	return reminders.ListMutationResult{List: reminders.List{ID: args.ID, Title: "Renamed"}, ColorApplied: true}, nil
}

func (b *contractRemindersBackend) DeleteList(_ context.Context, args reminders.DeleteListArgs) (reminders.DeleteListResult, error) {
	b.calls.Add(1)
	return reminders.DeleteListResult{Deleted: true, ID: args.ID, Title: args.ConfirmName}, nil
}

// contractReminderArgumentCases are the handler-level rejections of the
// Reminders tools. Each case passes the input schema.
func contractReminderArgumentCases() map[string][]argumentErrorCase {
	const stamp = "2026-12-04T20:54:06.389Z"
	create := func(values map[string]any) map[string]any {
		return contractMerge(map[string]any{"list_id": "L1", "title": "Synthetic"}, values)
	}
	update := func(values map[string]any) map[string]any {
		return contractMerge(map[string]any{"id": "R1", "if_last_modified": stamp}, values)
	}
	return map[string][]argumentErrorCase{
		"list_reminder_lists": nil,
		"get_reminder":        nil,
		"search_reminders": {
			{"text line feed", "text", map[string]any{"text": "a\nb"}},
			{"due range half", "due_to", map[string]any{"due_from": "2026-01-01T00:00:00Z"}},
		},
		"create_reminder": {
			{"title line feed", "title", create(map[string]any{"title": "a\nb"})},
			{"url scheme", "url", create(map[string]any{"url": "ftp://example.invalid/"})},
			{"due form", "due", create(map[string]any{"due": "tomorrow"})},
			{"zone without due", "due_time_zone", create(map[string]any{"due_time_zone": "Europe/Paris"})},
			{"alarm forms", "alarms", create(map[string]any{"alarms": []any{
				map[string]any{"absolute": "2026-12-24T09:00:00Z", "relative_seconds": -60},
			}})},
			{"proximity without location", "proximity", create(map[string]any{"alarms": []any{
				map[string]any{"proximity": "enter"},
			}})},
			{"notify with alarms", "notify_at_due", create(map[string]any{
				"due": "2026-12-24T09:00:00Z", "notify_at_due": true,
				"alarms": []any{map[string]any{"relative_seconds": -60}},
			})},
			{"rule without weekdays", "set_positions", create(map[string]any{
				"recurrence": map[string]any{"frequency": "monthly", "set_positions": []any{-1}},
			})},
			{"rule end both", "end", create(map[string]any{"recurrence": map[string]any{
				"frequency": "daily",
				"end":       map[string]any{"count": 2, "until": "2027-01-31T09:00:00Z"},
			}})},
			{"completion contradicts", "completion_date", create(map[string]any{
				"completed": false, "completion_date": "2026-12-04T20:54:06Z",
			})},
		},
		"update_reminder": {
			{"no change", "field", update(nil)},
			{"start form", "start", update(map[string]any{"start": "2026-13-01"})},
			{"impossible precondition", "if_last_modified", update(map[string]any{"if_last_modified": "2026-02-30T00:00:00.000Z", "title": "x"})},
			{"rule without weekdays", "set_positions", update(map[string]any{
				"recurrence": map[string]any{"frequency": "monthly", "set_positions": []any{-1}},
			})},
			{"alarm forms", "alarms", update(map[string]any{"alarms": []any{
				map[string]any{"absolute": "2026-12-24T09:00:00Z", "relative_seconds": -60},
			}})},
			{"notify with alarms", "notify_at_due", update(map[string]any{
				"notify_at_due": true,
				"alarms":        []any{map[string]any{"relative_seconds": -60}},
			})},
		},
		"delete_reminder": {
			{"impossible precondition", "if_last_modified", map[string]any{"id": "R1", "if_last_modified": "2026-02-30T00:00:00.000Z"}},
		},
		"create_reminder_list": {
			{"blank title", "title", map[string]any{"title": " "}},
			{"title line feed", "title", map[string]any{"title": "a\nb"}},
		},
		"update_reminder_list": {
			{"no change", "field", map[string]any{"id": "L1"}},
			{"blank title", "title", map[string]any{"id": "L1", "title": " "}},
			{"title line feed", "title", map[string]any{"id": "L1", "title": "a\nb"}},
		},
		"delete_reminder_list": {
			{"blank confirmation", "confirm_name", map[string]any{"id": "L1", "confirm_name": " "}},
			{"confirmation line feed", "confirm_name", map[string]any{"id": "L1", "confirm_name": "a\n b"}},
		},
	}
}
