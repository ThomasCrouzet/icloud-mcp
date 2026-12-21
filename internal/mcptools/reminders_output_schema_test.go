package mcptools

import (
	"context"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

type schemaFakeReminders struct{}

func (schemaFakeReminders) Status(context.Context) (reminders.Status, error) {
	return reminders.Status{HelperVersion: "1", MacOSVersion: "14", Authorization: "full_access"}, nil
}

func (schemaFakeReminders) ListLists(context.Context) (reminders.ListsResult, error) {
	return reminders.ListsResult{
		Lists: []reminders.List{{ID: "list-1", Title: "Inbox", AllowsModify: true}},
	}, nil
}

func (schemaFakeReminders) Search(context.Context, reminders.SearchArgs) (reminders.SearchResult, error) {
	return reminders.SearchResult{
		Reminders: []reminders.Reminder{{
			ID: "rem-1", ListID: "list-1", Title: "Buy milk", LastModified: ptr(reminderStamp),
		}},
	}, nil
}

func (schemaFakeReminders) Get(context.Context, string) (reminders.Reminder, error) {
	return reminders.Reminder{
		ID: "rem-1", ListID: "list-1", Title: "Buy milk", LastModified: ptr(reminderStamp),
	}, nil
}

func (schemaFakeReminders) Create(_ context.Context, args reminders.CreateArgs) (reminders.Reminder, error) {
	return reminders.Reminder{
		ID: "rem-2", ListID: args.ListID, Title: args.Title, LastModified: ptr(reminderStamp),
	}, nil
}

func (schemaFakeReminders) Update(_ context.Context, args reminders.UpdateArgs) (reminders.Reminder, error) {
	return reminders.Reminder{
		ID: args.ID, ListID: "list-1", Title: "Updated", LastModified: ptr(reminderStamp),
	}, nil
}

func (schemaFakeReminders) Delete(_ context.Context, args reminders.DeleteArgs) (reminders.DeleteResult, error) {
	return reminders.DeleteResult{Deleted: true, ID: args.ID}, nil
}

func (schemaFakeReminders) CreateList(_ context.Context, args reminders.ListArgs) (reminders.ListMutationResult, error) {
	return reminders.ListMutationResult{
		List: reminders.List{ID: "list-2", Title: args.Title, AllowsModify: true},
	}, nil
}

func (schemaFakeReminders) UpdateList(_ context.Context, args reminders.ListUpdateArgs) (reminders.ListMutationResult, error) {
	return reminders.ListMutationResult{
		List: reminders.List{ID: args.ID, Title: "Renamed", AllowsModify: true},
	}, nil
}

func (schemaFakeReminders) DeleteList(_ context.Context, args reminders.DeleteListArgs) (reminders.DeleteListResult, error) {
	return reminders.DeleteListResult{Deleted: true, ID: args.ID, Title: args.ConfirmName, DeletedReminders: 0}, nil
}

func TestRemindersToolsDeclareOutputSchemaAndValidateResults(t *testing.T) {
	plan := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		RemindersRead:        true,
		RemindersWrite:       true,
		RemindersDelete:      true,
		RemindersLists:       true,
		RemindersListsDelete: true,
	})
	deps := Deps{RemindersService: schemaFakeReminders{}}
	srv := server.NewMCPServer("test", "0.0.0")
	names := registerReminders(srv, deps, plan)
	if len(names) != 9 {
		t.Fatalf("registered %d reminders tools, want 9", len(names))
	}

	toolsByName := make(map[string]mcp.Tool, len(names))
	for name, st := range srv.ListTools() {
		toolsByName[name] = st.Tool
	}
	for _, name := range names {
		tool, ok := toolsByName[name]
		if !ok {
			t.Fatalf("tool %s not registered", name)
		}
		wire := contractWireTool(t, tool)
		output, declared := wire["outputSchema"].(map[string]any)
		if !declared || output["type"] != "object" || len(output["properties"].(map[string]any)) == 0 {
			t.Fatalf("%s declares no object outputSchema with properties: %v", name, wire["outputSchema"])
		}
	}

	ctx := context.Background()
	cases := []struct {
		name    string
		handler server.ToolHandlerFunc
		args    map[string]any
	}{
		{"list_reminder_lists", listReminderListsHandler(deps), map[string]any{}},
		{"search_reminders", searchRemindersHandler(deps), map[string]any{"limit": 10}},
		{"get_reminder", getReminderHandler(deps), map[string]any{"id": "rem-1"}},
		{"create_reminder", createReminderHandler(deps), map[string]any{"list_id": "list-1", "title": "Call mom"}},
		{"update_reminder", updateReminderHandler(deps), map[string]any{"id": "rem-1", "if_last_modified": reminderStamp, "title": "Updated"}},
		{"delete_reminder", deleteReminderHandler(deps), map[string]any{"id": "rem-1", "if_last_modified": reminderStamp}},
		{"create_reminder_list", createReminderListHandler(deps), map[string]any{"title": "Errands"}},
		{"update_reminder_list", updateReminderListHandler(deps), map[string]any{"id": "list-1", "title": "Renamed"}},
		{"delete_reminder_list", deleteReminderListHandler(deps), map[string]any{"id": "list-1", "confirm_name": "Inbox"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := mcp.CallToolRequest{}
			req.Params.Name = tc.name
			req.Params.Arguments = tc.args
			res, err := tc.handler(ctx, req)
			if err != nil {
				t.Fatalf("%s returned error: %v", tc.name, err)
			}
			writeSchemaValidate(t, toolsByName[tc.name], res)
		})
	}
}

func ptr(s string) *string { return &s }
