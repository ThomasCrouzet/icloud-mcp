package mcptools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// createEventWireServer builds the Calendar surface on a server that validates
// its input schema, so a call takes the path a host call takes.
func createEventWireServer(t *testing.T, svc *icloud.MockService) *server.MCPServer {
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

// createEventWireMessage sends one create_event request and decodes its result.
func createEventWireMessage(t *testing.T, s *server.MCPServer, arguments map[string]any) *mcp.CallToolResult {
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

// createEventBaseArguments are the required arguments of one valid create.
func createEventBaseArguments() map[string]any {
	return map[string]any{
		"title": "Meeting", "calendar": "/cal/home/",
		"start": "2026-07-01T10:00:00", "end": "2026-07-01T11:00:00",
	}
}

// TestCreateEventRefusesEveryLegacyName proves that the one-release bridge is
// gone: each argument name that left the published schema is refused by input
// schema validation before the handler, with the same unknown-argument refusal
// as any other unpublished name, and it creates nothing. Each value is a valid
// value of the old form, so the name alone decides the refusal.
func TestCreateEventRefusesEveryLegacyName(t *testing.T) {
	for name, value := range map[string]any{
		"alarm_minutes_before": 15,
		"alarms_minutes":       "15,60",
		"client_uid":           "legacy-uid",
	} {
		t.Run(name, func(t *testing.T) {
			svc := &icloud.MockService{CreatedUID: "created-uid"}
			arguments := contractMerge(createEventBaseArguments(), map[string]any{name: value})
			result := createEventWireMessage(t, createEventWireServer(t, svc), arguments)
			if !result.IsError {
				t.Fatalf("the %s argument was accepted", name)
			}
			text := resultText(t, result)
			if !contractSchemaRefusal(text) || !strings.Contains(text, "unknown argument") {
				t.Fatalf("refusal = %s, want the unknown-argument refusal", text)
			}
			if strings.Contains(text, name) {
				t.Fatalf("refusal repeats the refused name %s: %s", name, text)
			}
			if svc.CreateCallCount != 0 {
				t.Fatalf("the request reached CreateEvent %d times", svc.CreateCallCount)
			}
		})
	}
}

// TestCreateEventKeepsThePublishedAlarmAndUIDNames proves the published form
// still creates the event, so the refusal above is about the old names only.
func TestCreateEventKeepsThePublishedAlarmAndUIDNames(t *testing.T) {
	svc := &icloud.MockService{CreatedUID: "created-uid"}
	arguments := contractMerge(createEventBaseArguments(), map[string]any{
		"alarms":          []any{map[string]any{"trigger": "-PT15M"}},
		"idempotency_key": "created-uid",
	})
	result := createEventWireMessage(t, createEventWireServer(t, svc), arguments)
	if result.IsError {
		t.Fatalf("the published form was refused: %s", resultText(t, result))
	}
	if svc.CreateCallCount != 1 {
		t.Fatalf("CreateEvent ran %d times, want 1", svc.CreateCallCount)
	}
	if svc.LastCreated == nil || len(svc.LastCreated.Alarms) != 1 {
		t.Fatalf("the create carried no alarm: %+v", svc.LastCreated)
	}
}
