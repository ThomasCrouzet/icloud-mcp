package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

const reminderStamp = "2026-12-04T20:54:06.389Z"

// countingReminders counts the calls that reach the Reminders service.
type countingReminders struct {
	inner RemindersService
	calls atomic.Int64
}

func (c *countingReminders) Status(ctx context.Context) (reminders.Status, error) {
	c.calls.Add(1)
	return c.inner.Status(ctx)
}

func (c *countingReminders) ListLists(ctx context.Context) (reminders.ListsResult, error) {
	c.calls.Add(1)
	return c.inner.ListLists(ctx)
}

func (c *countingReminders) Search(ctx context.Context, args reminders.SearchArgs) (reminders.SearchResult, error) {
	c.calls.Add(1)
	return c.inner.Search(ctx, args)
}

func (c *countingReminders) Get(ctx context.Context, id string) (reminders.Reminder, error) {
	c.calls.Add(1)
	return c.inner.Get(ctx, id)
}

func (c *countingReminders) Create(ctx context.Context, args reminders.CreateArgs) (reminders.Reminder, error) {
	c.calls.Add(1)
	return c.inner.Create(ctx, args)
}

func (c *countingReminders) Update(ctx context.Context, args reminders.UpdateArgs) (reminders.Reminder, error) {
	c.calls.Add(1)
	return c.inner.Update(ctx, args)
}

func (c *countingReminders) Delete(ctx context.Context, args reminders.DeleteArgs) (reminders.DeleteResult, error) {
	c.calls.Add(1)
	return c.inner.Delete(ctx, args)
}

func (c *countingReminders) CreateList(ctx context.Context, args reminders.ListArgs) (reminders.ListMutationResult, error) {
	c.calls.Add(1)
	return c.inner.CreateList(ctx, args)
}

func (c *countingReminders) UpdateList(ctx context.Context, args reminders.ListUpdateArgs) (reminders.ListMutationResult, error) {
	c.calls.Add(1)
	return c.inner.UpdateList(ctx, args)
}

func (c *countingReminders) DeleteList(ctx context.Context, args reminders.DeleteListArgs) (reminders.DeleteListResult, error) {
	c.calls.Add(1)
	return c.inner.DeleteList(ctx, args)
}

// defaultHelperReply answers every operation with a valid result.
func defaultHelperReply(listOf func(string) string) reminderstest.Handler {
	return func(request reminderstest.Request) reminderstest.Reply {
		var args struct {
			ID     string `json:"id"`
			ListID string `json:"list_id"`
		}
		_ = json.Unmarshal(request.Args, &args)
		switch request.Op {
		case "status":
			return reminderstest.Reply{Result: map[string]any{"helper_version": "1", "macos_version": "15", "authorization": "full_access"}}
		case "list_lists":
			return reminderstest.Reply{Result: map[string]any{"lists": []any{
				map[string]any{"id": "L1", "title": "Errands", "source_title": "iCloud", "source_type": "caldav", "allows_modify": true, "is_default": true},
				map[string]any{"id": "L2", "title": "Work", "source_title": "iCloud", "source_type": "caldav", "allows_modify": true, "is_default": false},
			}, "truncated": false}}
		case "search":
			return reminderstest.Reply{Result: map[string]any{"reminders": []any{
				reminderstest.SampleReminder("R1", "L1"), reminderstest.SampleReminder("R2", "L2"),
			}, "truncated": false}}
		case "get", "update":
			return reminderstest.Reply{Result: map[string]any{"reminder": reminderstest.SampleReminder(args.ID, listOf(args.ID))}}
		case "create":
			return reminderstest.Reply{Result: map[string]any{"reminder": reminderstest.SampleReminder("RNEW", args.ListID)}}
		case "delete":
			return reminderstest.Reply{Result: map[string]any{"deleted": true, "id": args.ID}}
		case "create_list", "update_list":
			return reminderstest.Reply{Result: map[string]any{
				"list": map[string]any{
					"id": "L9", "title": "Groceries", "source_title": "iCloud", "source_type": "caldav",
					"allows_modify": true, "is_default": false, "color": "#1F6FEB",
				},
				"color_applied": true,
			}}
		case "delete_list":
			return reminderstest.Reply{Result: map[string]any{
				"deleted": true, "id": args.ID, "title": "Errands", "deleted_reminders": 2,
			}}
		}
		return reminderstest.Reply{Error: map[string]any{"code": "validation", "message": "unknown op"}}
	}
}

// listOfID puts R2 in L2 and every other reminder in L1.
func listOfID(id string) string {
	if id == "R2" {
		return "L2"
	}
	return "L1"
}

type remindersFixture struct {
	server  *server.MCPServer
	helper  *reminderstest.Helper
	service *countingReminders
	deps    Deps
	plan    CapabilityPlan
}

func newRemindersFixture(t *testing.T, env map[string]string) *remindersFixture {
	t.Helper()
	clearSurfaceEnv(t)
	for key, value := range env {
		t.Setenv(key, value)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	helper := reminderstest.NewHelper(t, defaultHelperReply(listOfID))
	client, _, _ := reminderstest.NewClient(helper, 2*time.Second)
	service := &countingReminders{inner: client}
	plan := NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities())
	s := server.NewMCPServer("icloud-mcp", "test",
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
		server.WithStrictInputSchemaDefault(),
	)
	deps := Deps{
		Service:          &icloud.MockService{},
		RemindersService: service,
		Audit:            security.NewAuditLogger(&discardWriter{}),
		Redactor:         security.NewRedactor("surface-app-password"),
		Version:          "test",
		ResourceScopes:   cfg.ResourceScopes,
	}
	RegisterUnified(s, deps, plan)
	return &remindersFixture{server: s, helper: helper, service: service, deps: deps, plan: plan}
}

type remindersCallResult struct {
	isError bool
	text    string
	payload toolErrorPayload
	rpcErr  string
}

func (f *remindersFixture) call(t *testing.T, name string, args map[string]any) remindersCallResult {
	t.Helper()
	encodedArgs, _ := json.Marshal(args)
	message := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + name + `","arguments":` + string(encodedArgs) + `}}`
	raw, _ := json.Marshal(f.server.HandleMessage(context.Background(), []byte(message)))
	var envelope struct {
		Result *mcp.CallToolResult `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode response: %v: %s", err, raw)
	}
	if envelope.Error != nil {
		return remindersCallResult{isError: true, rpcErr: envelope.Error.Message}
	}
	result := remindersCallResult{isError: envelope.Result.IsError, text: resultText(t, envelope.Result)}
	if result.isError {
		_ = json.Unmarshal([]byte(result.text), &result.payload)
	}
	return result
}

func (f *remindersFixture) ops() []string {
	var ops []string
	for _, request := range f.helper.Received() {
		ops = append(ops, request.Op)
	}
	return ops
}

func remindersEnv(permissions, scopes string) map[string]string {
	env := map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_PERMISSIONS": permissions}
	if scopes != "" {
		env["ICLOUD_MCP_RESOURCE_SCOPES"] = scopes
	}
	return env
}

const allReminderPermissions = "reminders.read,reminders.write,reminders.delete"

func TestRemindersToolManifestFollowsGates(t *testing.T) {
	reads := []string{"get_reminder", "icloud_capabilities", "list_reminder_lists", "search_reminders"}
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"legacy switch adds reads to Calendar", map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": "true"},
			append(slices.Clone(reads), calendarReadToolNames()...)},
		{"reminders only read", remindersEnv("reminders.read", ""), reads},
		{"write without delete", remindersEnv("reminders.read,reminders.write", ""), append(slices.Clone(reads), "create_reminder", "update_reminder")},
		{"all", remindersEnv(allReminderPermissions, ""), append(slices.Clone(reads), "create_reminder", "update_reminder", "delete_reminder")},
		{"read-only removes mutations", func() map[string]string {
			env := remindersEnv(allReminderPermissions, "")
			env["ICLOUD_MCP_READ_ONLY"] = "true"
			return env
		}(), reads},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture := newRemindersFixture(t, c.env)
			want := slices.Clone(c.want)
			slices.Sort(want)
			if got := fixture.plan.RegisteredTools(); !slices.Equal(got, want) {
				t.Fatalf("tools = %v, want %v", got, want)
			}
			if !strings.Contains(fixture.plan.Instructions(), "Reminders") {
				t.Fatal("instructions omit the Reminders domain")
			}
			if fixture.helper.Connections() != 0 {
				t.Fatal("registration contacted the helper")
			}
		})
	}
}

// TestRemindersDeniedMutationsNeverReachHelper proves that a write or delete
// without its permission is absent and never reaches the helper.
func TestRemindersDeniedMutationsNeverReachHelper(t *testing.T) {
	readOnly := remindersEnv(allReminderPermissions, "")
	readOnly["ICLOUD_MCP_READ_ONLY"] = "true"
	for name, env := range map[string]map[string]string{
		"read only token":  remindersEnv("reminders.read", ""),
		"write not delete": remindersEnv("reminders.read,reminders.write", ""),
		"global read-only": readOnly,
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRemindersFixture(t, env)
			calls := map[string]map[string]any{
				"delete_reminder": {"id": "R1", "if_last_modified": reminderStamp},
			}
			if !fixture.plan.RemindersWriteEnabled() {
				calls["create_reminder"] = map[string]any{"list_id": "L1", "title": "x"}
				calls["update_reminder"] = map[string]any{"id": "R1", "if_last_modified": reminderStamp, "title": "y"}
			}
			for tool, args := range calls {
				result := fixture.call(t, tool, args)
				if !result.isError {
					t.Fatalf("%s succeeded without permission: %s", tool, result.text)
				}
			}
			if fixture.helper.Requests() != 0 || fixture.service.calls.Load() != 0 {
				t.Fatalf("denied mutations reached the helper: requests=%d calls=%d", fixture.helper.Requests(), fixture.service.calls.Load())
			}
		})
	}
}

// TestRemindersOutOfScopeNeverReachesHelper proves that a list outside the
// configured scope never reaches the helper for the action itself.
func TestRemindersOutOfScopeNeverReachesHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, "reminders.read=L1;reminders.write=L1;reminders.delete=L1"))
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"create_reminder", map[string]any{"list_id": "L2", "title": "x"}},
		{"search_reminders", map[string]any{"list_ids": []any{"L1", "L2"}}},
	} {
		result := fixture.call(t, c.tool, c.args)
		if result.payload.Code != "authorization" || result.payload.Details["reason"] != "out_of_scope" {
			t.Fatalf("%s: result = %+v", c.tool, result)
		}
	}
	if fixture.helper.Requests() != 0 {
		t.Fatalf("out-of-scope list reached the helper: %d requests", fixture.helper.Requests())
	}

	// R2 is in L2: the check reads it, and the mutation never follows.
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"update_reminder", map[string]any{"id": "R2", "if_last_modified": reminderStamp, "title": "y"}},
		{"delete_reminder", map[string]any{"id": "R2", "if_last_modified": reminderStamp}},
		{"get_reminder", map[string]any{"id": "R2"}},
	} {
		result := fixture.call(t, c.tool, c.args)
		if result.payload.Code != "authorization" || result.payload.Details["reason"] != "out_of_scope" {
			t.Fatalf("%s: result = %+v", c.tool, result)
		}
	}
	if ops := fixture.ops(); !slices.Equal(ops, []string{"get", "get", "get"}) {
		t.Fatalf("helper ops = %v, want three reads and no mutation", ops)
	}

	// An allowed list goes through, and the search is narrowed to the scope.
	if result := fixture.call(t, "search_reminders", map[string]any{}); result.isError {
		t.Fatalf("scoped search failed: %+v", result)
	} else if strings.Contains(result.text, `"R2"`) {
		t.Fatalf("scoped search returned an out-of-scope reminder: %s", result.text)
	}
	last := fixture.helper.Received()[len(fixture.helper.Received())-1]
	if !strings.Contains(string(last.Args), `"list_ids":["L1"]`) {
		t.Fatalf("scoped search args = %s", last.Args)
	}
	lists := fixture.call(t, "list_reminder_lists", map[string]any{})
	if lists.isError || strings.Contains(lists.text, `"L2"`) || !strings.Contains(lists.text, `"L1"`) {
		t.Fatalf("scoped list_reminder_lists = %s", lists.text)
	}
	if result := fixture.call(t, "create_reminder", map[string]any{"list_id": "L1", "title": "ok"}); result.isError {
		t.Fatalf("in-scope create failed: %+v", result)
	}
}

// TestRemindersCancelledContextMakesNoHelperCall proves the context check
// right before the helper call in every handler.
func TestRemindersCancelledContextMakesNoHelperCall(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	handlers := map[string]struct {
		handler server.ToolHandlerFunc
		args    map[string]any
	}{
		"list_reminder_lists": {listReminderListsHandler(fixture.deps), map[string]any{}},
		"search_reminders":    {searchRemindersHandler(fixture.deps), map[string]any{}},
		"get_reminder":        {getReminderHandler(fixture.deps), map[string]any{"id": "R1"}},
		"create_reminder":     {createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x"}},
		"update_reminder":     {updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "title": "y"}},
		"delete_reminder":     {deleteReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, entry := range handlers {
		request := mcp.CallToolRequest{}
		request.Params.Name = name
		request.Params.Arguments = entry.args
		result, err := entry.handler(ctx, request)
		if err != nil || !result.IsError {
			t.Fatalf("%s: err=%v result=%#v", name, err, result)
		}
		var payload toolErrorPayload
		_ = json.Unmarshal([]byte(resultText(t, result)), &payload)
		if payload.Code != "timeout" {
			t.Fatalf("%s: code = %q, want timeout", name, payload.Code)
		}
	}
	if fixture.service.calls.Load() != 0 || fixture.helper.Connections() != 0 {
		t.Fatalf("cancelled calls reached the service: calls=%d connections=%d", fixture.service.calls.Load(), fixture.helper.Connections())
	}
}

func TestRemindersConflictPassthrough(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	fixture.helper.SetHandler(func(reminderstest.Request) reminderstest.Reply {
		return reminderstest.Reply{Error: map[string]any{
			"code": "conflict", "reason": "stale", "message": "reminder changed",
			"current_last_modified": "2026-12-04T21:00:00.000Z",
		}}
	})
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"update_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp, "completed": true}},
		{"delete_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp}},
	} {
		result := fixture.call(t, c.tool, c.args)
		if result.payload.Code != "conflict" || result.payload.Retryable ||
			result.payload.Details["current_last_modified"] != "2026-12-04T21:00:00.000Z" ||
			result.payload.Details["reason"] != "stale" {
			t.Fatalf("%s conflict payload = %+v", c.tool, result.payload)
		}
	}
	sent := fixture.helper.Received()
	if len(sent) != 2 || !strings.Contains(string(sent[0].Args), `"if_last_modified":"`+reminderStamp+`"`) {
		t.Fatalf("precondition not sent: %+v", sent)
	}
}

func TestRemindersUpdateEncodesClearsAndValues(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	result := fixture.call(t, "update_reminder", map[string]any{
		"id": "R1", "if_last_modified": reminderStamp, "notes": nil, "due": "2026-12-05T09:00:00+01:00",
		"due_time_zone": "Europe/Paris", "priority": 1, "completed": true,
	})
	if result.isError {
		t.Fatalf("update failed: %+v", result)
	}
	args := string(fixture.helper.Received()[0].Args)
	want := `{"id":"R1","if_last_modified":"` + reminderStamp + `","notes":null,"priority":1,"due":"2026-12-05T09:00:00+01:00","due_time_zone":"Europe/Paris","completed":true}`
	if args != want {
		t.Fatalf("update args = %s\nwant          %s", args, want)
	}
}

func TestRemindersValidationBeforeHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	canary := "canary-value-7f3a"
	cases := []struct {
		tool, field string
		handler     server.ToolHandlerFunc
		args        map[string]any
	}{
		{"list_reminder_lists", "unknown", listReminderListsHandler(fixture.deps), map[string]any{canary: 1}},
		{"search_reminders", "list_ids", searchRemindersHandler(fixture.deps), map[string]any{"list_ids": []any{"bad id " + canary}}},
		{"search_reminders", "list_ids", searchRemindersHandler(fixture.deps), map[string]any{"list_ids": canary}},
		{"search_reminders", "due_to", searchRemindersHandler(fixture.deps), map[string]any{"due_from": "2026-01-01T00:00:00Z"}},
		{"search_reminders", "due_to", searchRemindersHandler(fixture.deps), map[string]any{"due_from": "2026-01-01T00:00:00Z", "due_to": "2027-06-01T00:00:00Z"}},
		{"search_reminders", "text", searchRemindersHandler(fixture.deps), map[string]any{"text": canary + "\n"}},
		{"search_reminders", "limit", searchRemindersHandler(fixture.deps), map[string]any{"limit": 201}},
		{"search_reminders", "completed", searchRemindersHandler(fixture.deps), map[string]any{"completed": canary}},
		{"get_reminder", "id", getReminderHandler(fixture.deps), map[string]any{"id": canary + " x"}},
		{"get_reminder", "id", getReminderHandler(fixture.deps), map[string]any{}},
		{"create_reminder", "list_id", createReminderHandler(fixture.deps), map[string]any{"title": "x"}},
		{"create_reminder", "title", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1"}},
		{"create_reminder", "title", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": " "}},
		{"create_reminder", "notes", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "notes": canary + "\x00"}},
		{"create_reminder", "url", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "url": "javascript:" + canary}},
		{"create_reminder", "priority", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "priority": 10}},
		{"create_reminder", "due", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "due": canary}},
		{"create_reminder", "start", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "start": "2026-12-05T09:00:00"}},
		{"create_reminder", "due_time_zone", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "due_time_zone": "Nowhere/" + canary}},
		{"create_reminder", "due_time_zone", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "due": "2026-12-05", "due_time_zone": "Europe/Paris"}},
		{"create_reminder", "completed", createReminderHandler(fixture.deps), map[string]any{"list_id": "L1", "title": "x", "completed": "yes"}},
		{"update_reminder", "if_last_modified", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "title": "x"}},
		{"update_reminder", "if_last_modified", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": "2026-12-04T20:54:06Z", "title": "x"}},
		{"update_reminder", "title", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "title": nil}},
		{"update_reminder", "update_reminder", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp}},
		{"update_reminder", "url", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "url": "ftp://" + canary}},
		{"update_reminder", "due_time_zone", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "due": nil, "due_time_zone": "Europe/Paris"}},
		{"update_reminder", "priority", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "priority": "high"}},
		{"update_reminder", "completed", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "completed": 1}},
		{"update_reminder", "notes", updateReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, "notes": 5}},
		{"delete_reminder", "if_last_modified", deleteReminderHandler(fixture.deps), map[string]any{"id": "R1"}},
		{"delete_reminder", "id", deleteReminderHandler(fixture.deps), map[string]any{"if_last_modified": reminderStamp}},
		{"delete_reminder", "unknown", deleteReminderHandler(fixture.deps), map[string]any{"id": "R1", "if_last_modified": reminderStamp, canary: true}},
	}
	for index, c := range cases {
		request := mcp.CallToolRequest{}
		request.Params.Name = c.tool
		request.Params.Arguments = c.args
		result, err := c.handler(context.Background(), request)
		if err != nil || !result.IsError {
			t.Fatalf("case %d %s/%s accepted: err=%v", index, c.tool, c.field, err)
		}
		text := resultText(t, result)
		var payload toolErrorPayload
		_ = json.Unmarshal([]byte(text), &payload)
		if payload.Code != "validation" || payload.Retryable {
			t.Errorf("case %d %s/%s payload = %+v", index, c.tool, c.field, payload)
		}
		if !strings.Contains(payload.Message, c.field) {
			t.Errorf("case %d %s message %q does not name %q", index, c.tool, payload.Message, c.field)
		}
		if strings.Contains(text, canary) {
			t.Errorf("case %d %s echoes the caller value: %s", index, c.tool, text)
		}
	}
	if fixture.service.calls.Load() != 0 || fixture.helper.Connections() != 0 {
		t.Fatalf("invalid arguments reached the helper: calls=%d", fixture.service.calls.Load())
	}
}

func TestRemindersSuccessResults(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	checks := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"list_reminder_lists", map[string]any{}, `"count": 2`},
		{"search_reminders", map[string]any{"list_ids": []any{"L1", "L1"}, "completed": false, "text": "milk", "due_from": "2026-01-01T00:00:00Z", "due_to": "2026-12-31T00:00:00Z", "limit": 5}, `"R1"`},
		{"get_reminder", map[string]any{"id": "R1"}, `"last_modified": "` + reminderStamp + `"`},
		{"create_reminder", map[string]any{"list_id": "L1", "title": "Buy milk", "notes": "two\nbottles", "url": "https://example.invalid/milk", "priority": 5, "due": "2026-12-05T09:00:00+01:00", "due_time_zone": "Europe/Paris", "start": "2026-12-04", "completed": false}, `"RNEW"`},
		{"update_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp, "title": "Buy oat milk"}, `"R1"`},
		{"delete_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp}, `"deleted": true`},
	}
	for _, check := range checks {
		result := fixture.call(t, check.tool, check.args)
		if result.isError || !strings.Contains(result.text, check.want) {
			t.Fatalf("%s = %+v, want %s", check.tool, result, check.want)
		}
	}
	search := fixture.helper.Received()[1]
	if string(search.Args) != `{"list_ids":["L1"],"completed":false,"due_from":"2026-01-01T00:00:00Z","due_to":"2026-12-31T00:00:00Z","text":"milk","limit":5}` {
		t.Fatalf("search args = %s", search.Args)
	}
	if strings.Contains(fixture.call(t, "search_reminders", map[string]any{"list_ids": []any{"L1"}}).text, `"R2"`) {
		t.Fatal("search kept a reminder outside the requested lists")
	}
}

func TestRemindersHelperErrorsUsePublicPayload(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	fixture.helper.SetHandler(func(request reminderstest.Request) reminderstest.Reply {
		if request.Op == "create" {
			return reminderstest.Reply{Behavior: reminderstest.CloseEarly}
		}
		return reminderstest.Reply{Error: map[string]any{"code": "authorization", "reason": "tcc_denied", "message": "denied for surface-app-password"}}
	})
	result := fixture.call(t, "list_reminder_lists", map[string]any{})
	if result.payload.Code != "authorization" || result.payload.Details["reason"] != "tcc_denied" {
		t.Fatalf("payload = %+v", result.payload)
	}
	if strings.Contains(result.text, "surface-app-password") {
		t.Fatalf("helper message was not redacted: %s", result.text)
	}
	created := fixture.call(t, "create_reminder", map[string]any{"list_id": "L1", "title": "x"})
	if created.payload.Code != "outcome_unknown" || created.payload.Reconciliation == "" {
		t.Fatalf("closed create payload = %+v", created.payload)
	}
	if got := remindersErrorResult(nil, "ctx", context.Canceled); !strings.Contains(resultText(t, got), `"internal_error"`) {
		t.Fatalf("untyped error = %s", resultText(t, got))
	}
}

func TestRemindersCapabilitiesReportHelperStatus(t *testing.T) {
	cases := []struct {
		name      string
		handler   reminderstest.Handler
		service   func(*reminderstest.Helper) RemindersService
		available bool
		reason    string
	}{
		{name: "full access", handler: defaultHelperReply(listOfID), available: true},
		{name: "tcc denied", handler: func(reminderstest.Request) reminderstest.Reply {
			return reminderstest.Reply{Result: map[string]any{"helper_version": "1", "macos_version": "15", "authorization": "denied"}}
		}, reason: "tcc_denied"},
		{name: "not determined", handler: func(reminderstest.Request) reminderstest.Reply {
			return reminderstest.Reply{Result: map[string]any{"helper_version": "1", "macos_version": "15", "authorization": "not_determined"}}
		}, reason: "tcc_not_determined"},
		{name: "not darwin", service: func(*reminderstest.Helper) RemindersService {
			return reminders.NewClient(reminders.Options{})
		}, reason: "not_darwin"},
		{name: "helper missing", service: func(*reminderstest.Helper) RemindersService {
			return reminders.NewClient(reminders.Options{Verifier: &reminderstest.Verifier{}, Launcher: &reminderstest.Launcher{
				Err: &reminders.Error{Code: reminders.CodeUnavailable, Reason: reminders.ReasonHelperNotFound, Message: "missing"},
			}})
		}, reason: "helper_not_found"},
		{name: "identity mismatch", service: func(helper *reminderstest.Helper) RemindersService {
			verifier := &reminderstest.Verifier{}
			verifier.Reject.Store(true)
			return reminders.NewClient(reminders.Options{Verifier: verifier, Launcher: &reminderstest.Launcher{Helper: helper}})
		}, reason: "helper_identity_mismatch"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture := newRemindersFixture(t, remindersEnv("reminders.read", ""))
			if c.handler != nil {
				fixture.helper.SetHandler(c.handler)
			}
			deps := fixture.deps
			if c.service != nil {
				deps.RemindersService = c.service(fixture.helper)
			}
			result, err := icloudCapabilitiesHandler(deps, fixture.plan)(context.Background(), mcp.CallToolRequest{})
			if err != nil || result.IsError {
				t.Fatalf("capabilities failed: %v %#v", err, result)
			}
			var response icloudCapabilitiesRemindersResponse
			if err := json.Unmarshal([]byte(resultText(t, result)), &response); err != nil {
				t.Fatal(err)
			}
			if !response.Domains.Reminders || !response.CapabilityGroups.RemindersRead || response.CapabilityGroups.RemindersWrite {
				t.Fatalf("domains/groups = %+v %+v", response.Domains, response.CapabilityGroups)
			}
			if response.Reminders.Available != c.available || response.Reminders.Reason != c.reason {
				t.Fatalf("reminders = %+v, want available=%v reason=%q", response.Reminders, c.available, c.reason)
			}
			if response.Domains.Calendar || response.ToolCount != 4 {
				t.Fatalf("reminders-only profile = %+v", response)
			}
		})
	}
	if got := remindersStatus(context.Background(), nil); got.Reason != "helper_not_found" {
		t.Fatalf("nil service status = %+v", got)
	}
}

func TestRemindersCapabilitiesSchemaDiffersOnlyWhenEnabled(t *testing.T) {
	base, _ := json.Marshal(newICloudCapabilitiesTool(CapabilityPlan{}))
	enabled, _ := json.Marshal(newICloudCapabilitiesTool(CapabilityPlan{remindersRead: true}))
	if strings.Contains(string(base), "reminders") || !strings.Contains(string(enabled), "remindersRead") {
		t.Fatalf("capabilities schemas: base=%s enabled=%s", base, enabled)
	}
}

func TestRegisterUnifiedRequiresRemindersService(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("RegisterUnified accepted a Reminders plan without a service")
		}
	}()
	s := server.NewMCPServer("t", "t")
	RegisterUnified(s, Deps{Redactor: security.NewRedactor("x")}, CapabilityPlan{remindersRead: true})
}

// TestRemindersHelperTimeoutOnWriteIsOutcomeUnknown pins that a helper
// timeout reply to a create, update, or delete reaches the tool as
// outcome_unknown and not retryable: the helper cannot cancel EventKit, so
// the write can still complete. Reads keep a retryable timeout.
func TestRemindersHelperTimeoutOnWriteIsOutcomeUnknown(t *testing.T) {
	for _, reason := range []string{"work_timeout", "read_timeout"} {
		fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
		fixture.helper.SetHandler(func(reminderstest.Request) reminderstest.Reply {
			return reminderstest.Reply{Error: map[string]any{"code": "timeout", "reason": reason, "message": "late"}}
		})
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"create_reminder", map[string]any{"list_id": "L1", "title": "x"}},
			{"update_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp, "completed": true}},
			{"delete_reminder", map[string]any{"id": "R1", "if_last_modified": reminderStamp}},
		} {
			result := fixture.call(t, c.tool, c.args)
			if result.payload.Code != "outcome_unknown" || result.payload.Retryable || result.payload.Reconciliation == "" {
				t.Fatalf("%s after helper %s: payload = %+v", c.tool, reason, result.payload)
			}
		}
		read := fixture.call(t, "get_reminder", map[string]any{"id": "R1"})
		if read.payload.Code != "timeout" || !read.payload.Retryable || read.payload.Details["reason"] != reason {
			t.Fatalf("get_reminder after helper %s: payload = %+v", reason, read.payload)
		}
		if got := len(fixture.helper.Received()); got != 4 {
			t.Fatalf("helper %s: requests = %d, want 4 (no replay)", reason, got)
		}
	}
}

// TestRemindersDepthFieldsReachTheHelper proves that the alarm, recurrence,
// location, and completion arguments of #289 reach the helper unchanged.
func TestRemindersDepthFieldsReachTheHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	result := fixture.call(t, "create_reminder", map[string]any{
		"list_id": "L1",
		"title":   "Pay rent",
		"due":     "2026-12-24T09:00:00Z",
		"alarms": []any{
			map[string]any{"relative_seconds": -600},
			map[string]any{
				"proximity": "enter",
				"location": map[string]any{
					"title": "Shop", "latitude": 45.764043, "longitude": 4.835659, "radius_m": 150,
				},
			},
		},
		"recurrence": map[string]any{
			"frequency": "monthly", "days_of_week": []any{"FR"}, "set_positions": []any{-1},
			"end": map[string]any{"count": 6},
		},
		"location":        "Office",
		"completion_date": "2026-12-04T20:54:06Z",
	})
	if result.isError {
		t.Fatalf("create failed: %+v", result)
	}
	sent := string(fixture.helper.Received()[0].Args)
	want := `{"list_id":"L1","title":"Pay rent","due":"2026-12-24T09:00:00Z",` +
		`"location":"Office","completion_date":"2026-12-04T20:54:06Z",` +
		`"alarms":[{"relative_seconds":-600},{"proximity":"enter","location":{"title":"Shop","latitude":45.764043,"longitude":4.835659,"radius_m":150}}],` +
		`"recurrence":{"frequency":"monthly","interval":1,"days_of_week":["FR"],"set_positions":[-1],"end":{"count":6}}}`
	if sent != want {
		t.Fatalf("create args = %s\nwant         %s", sent, want)
	}
}

func TestRemindersUpdateDepthFieldsReachTheHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	result := fixture.call(t, "update_reminder", map[string]any{
		"id": "R1", "if_last_modified": reminderStamp,
		"alarms": nil, "recurrence": nil, "notify_at_due": true, "location": "Home",
	})
	if result.isError {
		t.Fatalf("update failed: %+v", result)
	}
	sent := string(fixture.helper.Received()[0].Args)
	want := `{"id":"R1","if_last_modified":"` + reminderStamp + `","location":"Home",` +
		`"alarms":null,"notify_at_due":true,"recurrence":null}`
	if sent != want {
		t.Fatalf("update args = %s\nwant         %s", sent, want)
	}
}

func TestRemindersDepthValidationBeforeHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(allReminderPermissions, ""))
	cases := []struct {
		name string
		args map[string]any
	}{
		{"alarm forms", map[string]any{"list_id": "L1", "title": "x", "alarms": []any{
			map[string]any{"absolute": "2026-12-24T09:00:00Z", "relative_seconds": -60},
		}}},
		{"alarm count", map[string]any{"list_id": "L1", "title": "x", "alarms": []any{
			map[string]any{"relative_seconds": -60}, map[string]any{"relative_seconds": -120},
			map[string]any{"relative_seconds": -180}, map[string]any{"relative_seconds": -240},
			map[string]any{"relative_seconds": -300}, map[string]any{"relative_seconds": -360},
		}}},
		{"notify with alarms", map[string]any{"list_id": "L1", "title": "x",
			"due": "2026-12-24T09:00:00Z", "notify_at_due": true,
			"alarms": []any{map[string]any{"relative_seconds": -60}}}},
		{"recurrence frequency", map[string]any{"list_id": "L1", "title": "x",
			"recurrence": map[string]any{"frequency": "hourly"}}},
		{"completion form", map[string]any{"list_id": "L1", "title": "x", "completion_date": "2026-12-04"}},
		{"completion contradicts completed", map[string]any{"list_id": "L1", "title": "x",
			"completed": false, "completion_date": "2026-12-04T20:54:06Z"}},
		{"location line feed", map[string]any{"list_id": "L1", "title": "x", "location": "a\nb"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			result := fixture.call(t, "create_reminder", c.args)
			refused := result.isError && (result.payload.Code == "validation" ||
				strings.Contains(result.text, "input schema validation failed"))
			if !refused {
				t.Fatalf("%s = %+v, want a validation error", c.name, result)
			}
		})
	}
	if fixture.helper.Requests() != 0 {
		t.Fatalf("invalid depth arguments reached the helper: %d requests", fixture.helper.Requests())
	}
}

func TestRemindersDepthSchemasAreBounded(t *testing.T) {
	create, err := json.Marshal(newCreateReminderTool())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	update, err := json.Marshal(newUpdateReminderTool())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, text := range []string{string(create), string(update)} {
		for _, want := range []string{
			`"alarms"`, `"relative_seconds"`, `"proximity"`, `"radius_m"`,
			`"recurrence"`, `"days_of_week"`, `"set_positions"`, `"days_of_month"`,
			`"months_of_year"`, `"weeks_of_year"`, `"days_of_year"`,
			`"completion_date"`, `"notify_at_due"`, `"location"`,
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("schema omits %s", want)
			}
		}
	}
	var schema struct {
		InputSchema struct {
			Properties map[string]struct {
				MaxItems int `json:"maxItems"`
				Items    struct {
					AdditionalProperties *bool `json:"additionalProperties"`
				} `json:"items"`
			} `json:"properties"`
		} `json:"inputSchema"`
	}
	if err := json.Unmarshal(create, &schema); err != nil {
		t.Fatalf("decode: %v", err)
	}
	properties := schema.InputSchema.Properties
	if properties["alarms"].MaxItems != 5 {
		t.Fatalf("alarms maxItems = %d, want 5", properties["alarms"].MaxItems)
	}
	if properties["alarms"].Items.AdditionalProperties == nil ||
		*properties["alarms"].Items.AdditionalProperties {
		t.Fatal("an alarm item accepts undeclared fields")
	}
}

const reminderListPermissions = "reminders.read,reminders.lists,reminders.lists.delete"

// TestRemindersListToolsFollowTheGates proves the two list tokens and their
// dependency on reminders.read.
func TestRemindersListToolsFollowTheGates(t *testing.T) {
	reads := []string{"get_reminder", "icloud_capabilities", "list_reminder_lists", "search_reminders"}
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"lists only", remindersEnv("reminders.read,reminders.lists", ""),
			append(slices.Clone(reads), "create_reminder_list", "update_reminder_list")},
		{"lists and delete", remindersEnv(reminderListPermissions, ""),
			append(slices.Clone(reads), "create_reminder_list", "update_reminder_list", "delete_reminder_list")},
		{"delete without lists", remindersEnv("reminders.read,reminders.lists.delete", ""),
			append(slices.Clone(reads), "delete_reminder_list")},
		{"write does not grant lists", remindersEnv("reminders.read,reminders.write,reminders.delete", ""),
			append(slices.Clone(reads), "create_reminder", "update_reminder", "delete_reminder")},
		{"read-only removes lists", func() map[string]string {
			env := remindersEnv(reminderListPermissions, "")
			env["ICLOUD_MCP_READ_ONLY"] = "true"
			return env
		}(), reads},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture := newRemindersFixture(t, c.env)
			want := slices.Clone(c.want)
			slices.Sort(want)
			if got := fixture.plan.RegisteredTools(); !slices.Equal(got, want) {
				t.Fatalf("tools = %v, want %v", got, want)
			}
			if !fixture.plan.RemindersEnabled() {
				t.Fatal("the plan does not report Reminders")
			}
		})
	}
}

// TestRemindersListToolsReachTheHelper proves the arguments and the results of
// the three list tools.
func TestRemindersListToolsReachTheHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(reminderListPermissions, ""))
	created := fixture.call(t, "create_reminder_list", map[string]any{"title": "Groceries", "color": "#1f6feb"})
	if created.isError {
		t.Fatalf("create failed: %+v", created)
	}
	for _, want := range []string{`"success": true`, `"id": "L9"`, `"color": "#1F6FEB"`, `"color_applied": true`} {
		if !strings.Contains(created.text, want) {
			t.Fatalf("create result %s omits %s", created.text, want)
		}
	}
	updated := fixture.call(t, "update_reminder_list", map[string]any{"id": "L9", "title": "Courses"})
	if updated.isError || !strings.Contains(updated.text, `"success": true`) {
		t.Fatalf("update failed: %+v", updated)
	}
	deleted := fixture.call(t, "delete_reminder_list", map[string]any{
		"id": "L9", "confirm_name": "Errands", "delete_reminders": true,
	})
	if deleted.isError {
		t.Fatalf("delete failed: %+v", deleted)
	}
	for _, want := range []string{`"success": true`, `"deleted": true`, `"deleted_reminders": 2`, `"title": "Errands"`} {
		if !strings.Contains(deleted.text, want) {
			t.Fatalf("delete result %s omits %s", deleted.text, want)
		}
	}
	requests := fixture.helper.Received()
	if len(requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(requests))
	}
	if string(requests[0].Args) != `{"title":"Groceries","color":"#1f6feb"}` {
		t.Fatalf("create args = %s", requests[0].Args)
	}
	if string(requests[1].Args) != `{"id":"L9","title":"Courses"}` {
		t.Fatalf("update args = %s", requests[1].Args)
	}
	if string(requests[2].Args) != `{"id":"L9","confirm_name":"Errands","delete_reminders":true}` {
		t.Fatalf("delete args = %s", requests[2].Args)
	}
}

// TestRemindersListToolsRefuseOutOfScope proves that a scoped profile never
// reaches the helper.
func TestRemindersListToolsRefuseOutOfScope(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(reminderListPermissions, "reminders.lists=L1;reminders.lists.delete=L1"))
	for _, c := range []struct {
		name string
		tool string
		args map[string]any
	}{
		{"create under a list scope", "create_reminder_list", map[string]any{"title": "Groceries"}},
		{"update another list", "update_reminder_list", map[string]any{"id": "L2", "title": "Courses"}},
		{"delete another list", "delete_reminder_list", map[string]any{"id": "L2", "confirm_name": "Shared"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := fixture.call(t, c.tool, c.args)
			if result.payload.Code != "authorization" || result.payload.Details["reason"] != "out_of_scope" {
				t.Fatalf("%s = %+v", c.tool, result)
			}
		})
	}
	if fixture.helper.Requests() != 0 {
		t.Fatalf("a scoped list call reached the helper: %d requests", fixture.helper.Requests())
	}
	// The scoped list itself goes through.
	if result := fixture.call(t, "update_reminder_list", map[string]any{"id": "L1", "title": "Home"}); result.isError {
		t.Fatalf("in-scope update failed: %+v", result)
	}
}

// TestRemindersListToolsValidateBeforeHelper proves the local argument checks.
func TestRemindersListToolsValidateBeforeHelper(t *testing.T) {
	fixture := newRemindersFixture(t, remindersEnv(reminderListPermissions, ""))
	cases := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"blank title", "create_reminder_list", map[string]any{"title": " "}},
		{"title line feed", "create_reminder_list", map[string]any{"title": "a\nb"}},
		{"bad color", "create_reminder_list", map[string]any{"title": "Groceries", "color": "#12345G"}},
		{"no change", "update_reminder_list", map[string]any{"id": "L9"}},
		{"blank confirmation", "delete_reminder_list", map[string]any{"id": "L9", "confirm_name": " "}},
		{"flag type", "delete_reminder_list", map[string]any{"id": "L9", "confirm_name": "Errands", "delete_reminders": "yes"}},
		{"unknown field", "create_reminder_list", map[string]any{"title": "Groceries", "source": "iCloud"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			result := fixture.call(t, c.tool, c.args)
			refused := result.isError && (result.payload.Code == "validation" ||
				strings.Contains(result.text, "input schema validation failed"))
			if !refused {
				t.Fatalf("%s = %+v, want a validation error", c.name, result)
			}
		})
	}
	if fixture.helper.Requests() != 0 {
		t.Fatalf("invalid list arguments reached the helper: %d requests", fixture.helper.Requests())
	}
}

// TestRemindersListAuditUsesTheListResourceType proves the mutation audit of a
// list carries the reminder_list resource type and no raw identifier.
func TestRemindersListAuditUsesTheListResourceType(t *testing.T) {
	var buffer bytes.Buffer
	fixture := newRemindersFixture(t, remindersEnv(reminderListPermissions, ""))
	fixture.deps.Audit = security.NewAuditLogger(&buffer)
	handler := createReminderListHandler(fixture.deps)
	result, err := handler(context.Background(), listRequest("create_reminder_list", map[string]any{"title": "Groceries"}))
	if err != nil || result.IsError {
		t.Fatalf("create failed: %v", err)
	}
	record := buffer.String()
	if !strings.Contains(record, `"domain":"reminders"`) || !strings.Contains(record, `"resourceType":"reminder_list"`) {
		t.Fatalf("audit record = %s", record)
	}
	if strings.Contains(record, "L9") || strings.Contains(record, "Groceries") {
		t.Fatalf("audit record holds a raw value: %s", record)
	}
}

func listRequest(name string, args map[string]any) mcp.CallToolRequest {
	request := mcp.CallToolRequest{}
	request.Params.Name = name
	request.Params.Arguments = args
	return request
}
