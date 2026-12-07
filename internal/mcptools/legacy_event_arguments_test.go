package mcptools

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// legacyEventNames are the create_event argument names that left the published
// schema and that the tool still accepts until the next minor release.
var legacyEventNames = []string{"alarm_minutes_before", "alarms_minutes", "client_uid"}

// legacyEventServer builds the Calendar surface on a server that validates its
// input schema, so a call goes through the path a host call takes.
func legacyEventServer(t *testing.T, svc *icloud.MockService) *server.MCPServer {
	t.Helper()
	s := server.NewMCPServer("icloud-mcp", "test",
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
		server.WithStrictInputSchemaDefault(),
	)
	red := security.NewRedactor("SENTINEL-PW-unused")
	RegisterUnified(s, Deps{
		Service:  svc,
		Audit:    security.NewAuditLogger(&discardWriter{}),
		Redactor: red,
		Version:  "test",
	}, NewCapabilityPlan(false, false, false, false, false))
	// The production server rewrites an input schema refusal into the project
	// payload. Install the same layer, so a refusal cannot repeat a caller key.
	ConfigureSchemaRefusals(s, red)
	return s
}

// legacyEventMessage sends one tools/call request and decodes its result.
func legacyEventMessage(t *testing.T, s *server.MCPServer, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "create_event", "arguments": arguments},
	})
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	response, err := json.Marshal(s.HandleMessage(context.Background(), encoded))
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}
	var envelope struct {
		Result *mcp.CallToolResult `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response, &envelope); err != nil {
		t.Fatalf("decode response: %v: %s", err, response)
	}
	if envelope.Error != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{mcp.NewTextContent(envelope.Error.Message)}}
	}
	if envelope.Result == nil {
		t.Fatalf("response carries no result: %s", response)
	}
	return envelope.Result
}

// TestCreateEventPublishedSurfaceKeepsOnlyTheCurrentNames: the schema and the
// description list the published names only, so an agent sees one form for
// alarms and one name for the resource UID.
func TestCreateEventPublishedSurfaceKeepsOnlyTheCurrentNames(t *testing.T) {
	s := legacyEventServer(t, &icloud.MockService{})
	response, err := json.Marshal(s.HandleMessage(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)))
	if err != nil {
		t.Fatalf("encode response: %v", err)
	}
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				InputSchema struct {
					Properties map[string]any `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &listed); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	for _, tool := range listed.Result.Tools {
		if tool.Name != "create_event" {
			continue
		}
		for _, name := range legacyEventNames {
			if _, present := tool.InputSchema.Properties[name]; present {
				t.Errorf("create_event still publishes the %s argument", name)
			}
			if strings.Contains(tool.Description, name) {
				t.Errorf("create_event description still names %s: %s", name, tool.Description)
			}
		}
		for _, name := range []string{"alarms", "idempotency_key"} {
			if _, present := tool.InputSchema.Properties[name]; !present {
				t.Errorf("create_event does not publish the %s argument", name)
			}
		}
		return
	}
	t.Fatal("create_event is absent from tools/list")
}

// TestCreateEventAcceptsTheLegacyNamesForOneRelease: each old name still reaches
// the same request as its published form, so a caller written against the
// previous release keeps working.
func TestCreateEventAcceptsTheLegacyNamesForOneRelease(t *testing.T) {
	base := map[string]any{
		"title": "Meeting", "calendar": "/cal/home/",
		"start": "2026-07-01T10:00:00", "end": "2026-07-01T11:00:00",
	}
	twoAlarms := []any{map[string]any{"trigger": "-PT15M"}, map[string]any{"trigger": "-PT60M"}}
	for _, tc := range []struct {
		name      string
		legacy    map[string]any
		published map[string]any
	}{
		{"alarm_minutes_before", map[string]any{"alarm_minutes_before": 15}, map[string]any{"alarms": twoAlarms[:1]}},
		{"alarms_minutes", map[string]any{"alarms_minutes": "15,60"}, map[string]any{"alarms": twoAlarms}},
		{"client_uid", map[string]any{"client_uid": "legacy-uid"}, map[string]any{"idempotency_key": "legacy-uid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			legacyService := &icloud.MockService{CreatedUID: "created-uid"}
			legacyResult := legacyEventMessage(t, legacyEventServer(t, legacyService), contractMerge(base, tc.legacy))
			if legacyResult.IsError {
				t.Fatalf("the %s argument was refused: %s", tc.name, resultText(t, legacyResult))
			}
			publishedService := &icloud.MockService{CreatedUID: "created-uid"}
			publishedResult := legacyEventMessage(t, legacyEventServer(t, publishedService), contractMerge(base, tc.published))
			if publishedResult.IsError {
				t.Fatalf("the published form was refused: %s", resultText(t, publishedResult))
			}
			if legacyService.LastCreated == nil || publishedService.LastCreated == nil {
				t.Fatal("the service received no create")
			}
			if !reflect.DeepEqual(legacyService.LastCreated, publishedService.LastCreated) {
				t.Fatalf("the legacy form sent %+v, the published form sent %+v", legacyService.LastCreated, publishedService.LastCreated)
			}
		})
	}
}

// TestCreateEventAcceptsALegacyAlarmNameThatAsksForNoAlarm: an old alarm name
// whose value asks for no alarm, sent beside the published alarms array, still
// creates the event with that array. The previous release accepted the pair, so
// a caller that leaves every field of the old form at its empty value keeps
// working.
func TestCreateEventAcceptsALegacyAlarmNameThatAsksForNoAlarm(t *testing.T) {
	base := map[string]any{
		"title": "Meeting", "calendar": "/cal/home/",
		"start": "2026-07-01T10:00:00", "end": "2026-07-01T11:00:00",
	}
	published := map[string]any{"alarms": []any{map[string]any{"trigger": "-PT5M"}}}
	for name, legacy := range map[string]map[string]any{
		"a zero single alarm":    {"alarm_minutes_before": 0},
		"an empty alarm list":    {"alarms_minutes": ""},
		"both empty alarm forms": {"alarm_minutes_before": 0, "alarms_minutes": ""},
	} {
		t.Run(name, func(t *testing.T) {
			wantService := &icloud.MockService{CreatedUID: "created-uid"}
			wantResult := legacyEventMessage(t, legacyEventServer(t, wantService), contractMerge(base, published))
			if wantResult.IsError {
				t.Fatalf("the published form was refused: %s", resultText(t, wantResult))
			}
			gotService := &icloud.MockService{CreatedUID: "created-uid"}
			gotResult := legacyEventMessage(t, legacyEventServer(t, gotService), contractMerge(contractMerge(base, published), legacy))
			if gotResult.IsError {
				t.Fatalf("the old alarm name was refused: %s", resultText(t, gotResult))
			}
			if wantService.LastCreated == nil || gotService.LastCreated == nil {
				t.Fatal("the service received no create")
			}
			if !reflect.DeepEqual(wantService.LastCreated, gotService.LastCreated) {
				t.Fatalf("the old form sent %+v, the published form sent %+v", gotService.LastCreated, wantService.LastCreated)
			}
			if len(gotService.LastCreated.Alarms) != 1 || gotService.LastCreated.Alarms[0].Trigger != "-PT5M" {
				t.Fatalf("the create carried alarms %+v, want the published -PT5M", gotService.LastCreated.Alarms)
			}
		})
	}
}

// TestCreateEventRefusesALegacyNameItCannotRewrite: a combination that cannot
// keep its published meaning is refused before the handler, with the same
// unknown-argument refusal as any other unpublished name.
func TestCreateEventRefusesALegacyNameItCannotRewrite(t *testing.T) {
	base := map[string]any{
		"title": "Meeting", "calendar": "/cal/home/",
		"start": "2026-07-01T10:00:00", "end": "2026-07-01T11:00:00",
	}
	for name, values := range map[string]map[string]any{
		"minutes that are not whole numbers": {"alarms_minutes": "soon"},
		"alarms supplied as well":            {"alarms": []any{map[string]any{"trigger": "-PT5M"}}, "alarm_minutes_before": 10},
		"two different UID names":            {"client_uid": "uid-a", "idempotency_key": "uid-b"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &icloud.MockService{CreatedUID: "created-uid"}
			result := legacyEventMessage(t, legacyEventServer(t, svc), contractMerge(base, values))
			if !result.IsError {
				t.Fatal("the request was accepted")
			}
			text := resultText(t, result)
			if !contractSchemaRefusal(text) || !strings.Contains(text, "unknown argument") {
				t.Fatalf("refusal = %s, want the unknown-argument refusal", text)
			}
			if svc.CreateCallCount != 0 {
				t.Fatalf("the request reached CreateEvent %d times", svc.CreateCallCount)
			}
		})
	}
}
