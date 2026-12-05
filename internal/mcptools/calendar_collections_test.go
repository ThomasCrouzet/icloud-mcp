package mcptools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

func collectionsPlan(permissions ...string) CapabilityPlan {
	parsed, err := config.ParsePermissions(strings.Join(permissions, ","))
	if err != nil {
		panic(err)
	}
	return NewCapabilityPlanFromConfig(false, parsed.Capabilities(false))
}

func callCollectionTool(t *testing.T, handler server.ToolHandlerFunc, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	request := mcp.CallToolRequest{}
	request.Params.Arguments = args
	result, err := handler(context.Background(), request)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	return result
}

func decodedPayload(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(resultText(t, result)), &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload
}

// TestCollectionTokensAreSeparateCapabilities proves that the collection
// tokens are never implied by calendar.write or calendar.delete, and that each
// token adds exactly its own tools.
func TestCollectionTokensAreSeparateCapabilities(t *testing.T) {
	for _, test := range []struct {
		name        string
		permissions []string
		want        []string
		absent      []string
	}{
		{
			name:        "calendar.write only",
			permissions: []string{"calendar.read", "calendar.write", "calendar.delete"},
			want:        []string{"create_event", "update_event", "delete_event"},
			absent:      []string{"create_calendar", "update_calendar", "delete_calendar"},
		},
		{
			name:        "collections only",
			permissions: []string{"calendar.read", "calendar.collections"},
			want:        []string{"create_calendar", "update_calendar"},
			absent:      []string{"create_event", "update_event", "delete_event", "delete_calendar"},
		},
		{
			name:        "collections delete only",
			permissions: []string{"calendar.read", "calendar.collections.delete"},
			want:        []string{"delete_calendar"},
			absent:      []string{"create_calendar", "update_calendar", "delete_event"},
		},
		{
			name:        "both collection tokens",
			permissions: []string{"calendar.read", "calendar.collections", "calendar.collections.delete"},
			want:        []string{"create_calendar", "update_calendar", "delete_calendar"},
			absent:      []string{"create_event", "update_event", "delete_event"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan := collectionsPlan(test.permissions...)
			tools := strings.Join(plan.RegisteredTools(), ",")
			for _, name := range test.want {
				if !strings.Contains(","+tools+",", ","+name+",") {
					t.Errorf("%s is not registered: %s", name, tools)
				}
			}
			for _, name := range test.absent {
				if strings.Contains(","+tools+",", ","+name+",") {
					t.Errorf("%s must not be registered: %s", name, tools)
				}
			}
		})
	}
}

// TestCollectionToolsAreAbsentUnderReadOnly keeps the kill switch absolute.
func TestCollectionToolsAreAbsentUnderReadOnly(t *testing.T) {
	plan := NewCapabilityPlanFromConfig(true, config.CapabilitySet{
		CalendarRead: true, CalendarCollections: true, CalendarCollectionsDelete: true,
	})
	for _, name := range plan.RegisteredTools() {
		switch name {
		case "create_calendar", "update_calendar", "delete_calendar":
			t.Errorf("%s is registered under read-only", name)
		}
	}
}

func TestCreateCalendarHandlerPassesValidatedInput(t *testing.T) {
	svc := &icloud.MockService{CreatedCalendarPath: "/home/new/"}
	handler := createCalendarHandler(testDeps(svc))
	result := callCollectionTool(t, handler, map[string]any{
		"name": "Work", "color": "#1f6feb", "order": 3,
	})
	if result.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, result))
	}
	if svc.LastNewCalendar == nil || svc.LastNewCalendar.Name != "Work" {
		t.Fatalf("service got %#v", svc.LastNewCalendar)
	}
	if svc.LastNewCalendar.Color != "#1f6feb" {
		t.Fatalf("color = %q, want the caller value before normalisation", svc.LastNewCalendar.Color)
	}
	if svc.LastNewCalendar.Order == nil || *svc.LastNewCalendar.Order != 3 {
		t.Fatalf("order = %#v, want 3", svc.LastNewCalendar.Order)
	}
	payload := decodedPayload(t, result)
	if payload["calendar"] != "/home/new/" || payload["color"] != "#1F6FEBFF" {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestCreateCalendarHandlerOmitsAbsentOrder(t *testing.T) {
	svc := &icloud.MockService{}
	result := callCollectionTool(t, createCalendarHandler(testDeps(svc)), map[string]any{"name": "Work"})
	if result.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, result))
	}
	if svc.LastNewCalendar.Order != nil {
		t.Fatalf("order = %#v, want nil", svc.LastNewCalendar.Order)
	}
}

func TestCreateCalendarHandlerRefusals(t *testing.T) {
	for _, test := range []struct {
		name   string
		args   map[string]any
		scopes string
		field  string
	}{
		{name: "missing name", args: map[string]any{}, field: "name"},
		{name: "blank name", args: map[string]any{"name": "   "}, field: "name"},
		{name: "color name", args: map[string]any{"name": "Work", "color": "red"}, field: "color"},
		{name: "short hex color", args: map[string]any{"name": "Work", "color": "#12345"}, field: "color"},
		{name: "negative order", args: map[string]any{"name": "Work", "order": -1}, field: "order"},
		{
			name:   "write scope configured",
			args:   map[string]any{"name": "Work"},
			scopes: "calendar.write=/home/only/",
			field:  "authorization",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc := &icloud.MockService{}
			deps := testDeps(svc)
			if test.scopes != "" {
				scopes, err := config.ParseResourceScopes(test.scopes)
				if err != nil {
					t.Fatal(err)
				}
				deps.ResourceScopes = scopes
			}
			result := callCollectionTool(t, createCalendarHandler(deps), test.args)
			if !result.IsError {
				t.Fatal("argument was accepted")
			}
			payload := decodedPayload(t, result)
			if payload["code"] != string(icloud.CodeValidation) && payload["code"] != string(icloud.CodeAuthorization) {
				t.Fatalf("code = %v, want validation or authorization: %s", payload["code"], resultText(t, result))
			}
			message, _ := payload["message"].(string)
			if !strings.Contains(strings.ToLower(message), test.field) {
				t.Fatalf("message does not name %s: %q", test.field, message)
			}
			if svc.LastNewCalendar != nil {
				t.Fatal("a refused argument reached the service")
			}
		})
	}
}

func TestUpdateCalendarHandlerReportsChangedFields(t *testing.T) {
	svc := &icloud.MockService{}
	result := callCollectionTool(t, updateCalendarHandler(testDeps(svc)), map[string]any{
		"calendar": "/cal/work/", "name": "Renamed", "color": "#0088FF",
	})
	if result.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, result))
	}
	if svc.LastCalendarUpdatePath != "/cal/work/" || svc.LastCalendarUpdate == nil {
		t.Fatalf("service got %q %#v", svc.LastCalendarUpdatePath, svc.LastCalendarUpdate)
	}
	if svc.LastCalendarUpdate.Order != nil {
		t.Fatalf("order = %#v, want nil", svc.LastCalendarUpdate.Order)
	}
	payload := decodedPayload(t, result)
	changed, _ := payload["changed"].([]any)
	if len(changed) != 2 || changed[0] != "name" || changed[1] != "color" {
		t.Fatalf("changed = %#v", payload["changed"])
	}
}

func TestUpdateCalendarHandlerRefusals(t *testing.T) {
	for _, test := range []struct {
		name   string
		args   map[string]any
		scopes string
		field  string
	}{
		{name: "missing calendar", args: map[string]any{"name": "Renamed"}, field: "calendar"},
		{name: "nothing to update", args: map[string]any{"calendar": "/cal/work/"}, field: "nothing"},
		{name: "blank name", args: map[string]any{"calendar": "/cal/work/", "name": "  "}, field: "name"},
		{name: "bad color", args: map[string]any{"calendar": "/cal/work/", "color": "blue"}, field: "color"},
		{name: "path traversal", args: map[string]any{"calendar": "/cal/../x/", "name": "Renamed"}, field: "calendar"},
		{
			name:   "write scope excludes calendar",
			args:   map[string]any{"calendar": "/cal/work/", "name": "Renamed"},
			scopes: "calendar.write=/cal/other/",
			field:  "authorization",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc := &icloud.MockService{}
			deps := testDeps(svc)
			if test.scopes != "" {
				scopes, err := config.ParseResourceScopes(test.scopes)
				if err != nil {
					t.Fatal(err)
				}
				deps.ResourceScopes = scopes
			}
			result := callCollectionTool(t, updateCalendarHandler(deps), test.args)
			if !result.IsError {
				t.Fatal("argument was accepted")
			}
			message := strings.ToLower(resultText(t, result))
			if !strings.Contains(message, test.field) {
				t.Fatalf("message does not name %s: %s", test.field, resultText(t, result))
			}
			if svc.LastCalendarUpdate != nil {
				t.Fatal("a refused argument reached the service")
			}
		})
	}
}

func TestUpdateCalendarHandlerPassesScopeAllowedCalendar(t *testing.T) {
	svc := &icloud.MockService{}
	deps := testDeps(svc)
	scopes, err := config.ParseResourceScopes("calendar.write=/cal/work/")
	if err != nil {
		t.Fatal(err)
	}
	deps.ResourceScopes = scopes
	result := callCollectionTool(t, updateCalendarHandler(deps), map[string]any{
		"calendar": "/cal/work/", "order": 4,
	})
	if result.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, result))
	}
	if svc.LastCalendarUpdate == nil || svc.LastCalendarUpdate.Order == nil || *svc.LastCalendarUpdate.Order != 4 {
		t.Fatalf("order was not forwarded: %#v", svc.LastCalendarUpdate)
	}
}

func TestDeleteCalendarHandlerRequiresConfirmName(t *testing.T) {
	svc := &icloud.MockService{DeletedTitle: "Work"}
	result := callCollectionTool(t, deleteCalendarHandler(testDeps(svc)), map[string]any{
		"calendar": "/cal/work/",
	})
	if !result.IsError {
		t.Fatal("a delete without confirm_name was accepted")
	}
	if svc.LastCalendarDeletePath != "" {
		t.Fatal("the delete reached the service without a confirmation")
	}
	payload := decodedPayload(t, result)
	if payload["code"] != string(icloud.CodeValidation) {
		t.Fatalf("code = %v, want validation", payload["code"])
	}
}

// TestDeleteCalendarHandlerSurfacesNameMismatch proves the service refusal for
// a wrong confirm_name reaches the caller as a validation error and produces
// no success payload. The comparison itself belongs to the client, which reads
// the current display name.
func TestDeleteCalendarHandlerSurfacesNameMismatch(t *testing.T) {
	svc := &icloud.MockService{
		CalendarMutationErr: icloud.NewValidationError("confirm_name does not match the current calendar display name"),
	}
	result := callCollectionTool(t, deleteCalendarHandler(testDeps(svc)), map[string]any{
		"calendar": "/cal/work/", "confirm_name": "Personal",
	})
	if !result.IsError {
		t.Fatal("a mismatched confirmation was accepted")
	}
	if svc.LastCalendarDeleteOpts == nil || svc.LastCalendarDeleteOpts.ConfirmName != "Personal" {
		t.Fatalf("options = %#v", svc.LastCalendarDeleteOpts)
	}
	payload := decodedPayload(t, result)
	if payload["code"] != string(icloud.CodeValidation) {
		t.Fatalf("code = %v, want validation", payload["code"])
	}
	if !strings.Contains(strings.ToLower(resultText(t, result)), "confirm_name") {
		t.Fatalf("message does not name confirm_name: %s", resultText(t, result))
	}
}

// TestDeleteCalendarHandlerSurfacesTheLastCalendarRefusal proves the stable
// public shape of the last-calendar refusal: the conflict code, the reason
// detail, and no deletion.
func TestDeleteCalendarHandlerSurfacesTheLastCalendarRefusal(t *testing.T) {
	refusal := icloud.NewError(icloud.CodeConflict, http.StatusConflict,
		"this is the last calendar that supports events; not deleting it", nil)
	refusal.Details = map[string]string{
		"reason":         "last_calendar",
		"reconciliation": "Create another calendar that holds events first, then repeat the delete.",
	}
	svc := &icloud.MockService{CalendarMutationErr: refusal}
	result := callCollectionTool(t, deleteCalendarHandler(testDeps(svc)), map[string]any{
		"calendar": "/cal/work/", "confirm_name": "Work",
	})
	if !result.IsError {
		t.Fatal("the last event calendar was deleted")
	}
	payload := decodedPayload(t, result)
	if payload["code"] != string(icloud.CodeConflict) {
		t.Fatalf("code = %v, want conflict", payload["code"])
	}
	details, _ := payload["details"].(map[string]any)
	if details["reason"] != "last_calendar" || details["reconciliation"] == "" {
		t.Fatalf("details = %v", details)
	}
	if svc.LastCalendarDeletePath != "/cal/work/" {
		t.Fatalf("the tool did not address the requested calendar: %q", svc.LastCalendarDeletePath)
	}
}

func TestDeleteCalendarHandlerPassesFlags(t *testing.T) {
	svc := &icloud.MockService{DeletedTitle: "Work", CalendarDeleteEventCount: 12}
	result := callCollectionTool(t, deleteCalendarHandler(testDeps(svc)), map[string]any{
		"calendar": "/cal/work/", "confirm_name": "Work", "delete_events": true,
	})
	if result.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, result))
	}
	if svc.LastCalendarDeleteOpts == nil || !svc.LastCalendarDeleteOpts.DeleteEvents || svc.LastCalendarDeleteOpts.DryRun {
		t.Fatalf("options = %#v", svc.LastCalendarDeleteOpts)
	}
	payload := decodedPayload(t, result)
	if payload["eventCount"] != float64(12) || payload["deleted"] != true {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestDeleteCalendarHandlerHonoursScopeAndDryRun(t *testing.T) {
	svc := &icloud.MockService{DeletedTitle: "Work"}
	deps := testDeps(svc)
	scopes, err := config.ParseResourceScopes("calendar.delete=/cal/work/")
	if err != nil {
		t.Fatal(err)
	}
	deps.ResourceScopes = scopes
	result := callCollectionTool(t, deleteCalendarHandler(deps), map[string]any{
		"calendar": "/cal/work/", "confirm_name": "Work", "dry_run": true,
	})
	if result.IsError {
		t.Fatalf("unexpected error: %s", resultText(t, result))
	}
	if svc.LastCalendarDeleteOpts == nil || !svc.LastCalendarDeleteOpts.DryRun {
		t.Fatalf("options = %#v", svc.LastCalendarDeleteOpts)
	}
	payload := decodedPayload(t, result)
	if payload["dryRun"] != true || payload["deleted"] != nil {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestDeleteCalendarHandlerRefusesOutOfScopeCalendar(t *testing.T) {
	svc := &icloud.MockService{}
	deps := testDeps(svc)
	scopes, err := config.ParseResourceScopes("calendar.delete=/cal/other/")
	if err != nil {
		t.Fatal(err)
	}
	deps.ResourceScopes = scopes
	result := callCollectionTool(t, deleteCalendarHandler(deps), map[string]any{
		"calendar": "/cal/work/", "confirm_name": "Work",
	})
	if !result.IsError {
		t.Fatal("an out-of-scope delete was accepted")
	}
	if svc.LastCalendarDeletePath != "" {
		t.Fatal("the delete reached the service")
	}
}

// TestCollectionMutationAuditRecord proves each collection mutation writes one
// audit record with an opaque token and no path.
func TestCollectionMutationAuditRecord(t *testing.T) {
	var buffer strings.Builder
	svc := &icloud.MockService{DeletedTitle: "Work"}
	deps := testDeps(svc)
	deps.Audit = security.NewAuditLogger(&stringWriter{writer: &buffer})
	callCollectionTool(t, createCalendarHandler(deps), map[string]any{"name": "Work"})
	callCollectionTool(t, updateCalendarHandler(deps), map[string]any{"calendar": "/cal/work/", "name": "Renamed"})
	callCollectionTool(t, deleteCalendarHandler(deps), map[string]any{"calendar": "/cal/work/", "confirm_name": "Work"})
	output := buffer.String()
	for _, tool := range []string{"create_calendar", "update_calendar", "delete_calendar"} {
		if !strings.Contains(output, `"tool":"`+tool+`"`) {
			t.Fatalf("audit record omits %s: %s", tool, output)
		}
	}
	if !strings.Contains(output, `"domain":"calendar"`) || !strings.Contains(output, `"resourceType":"calendar"`) {
		t.Fatalf("audit record omits the domain or resource type: %s", output)
	}
	if strings.Contains(output, "/cal/work/") {
		t.Fatalf("audit record leaked the calendar path: %s", output)
	}
	if strings.Count(output, `"status":"success"`) != 3 {
		t.Fatalf("audit statuses: %s", output)
	}
}

type stringWriter struct{ writer *strings.Builder }

func (w *stringWriter) Write(p []byte) (int, error) { return w.writer.Write(p) }

var _ io.Writer = (*stringWriter)(nil)
