package mcptools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// Keep the advertised five-alarm contract independent of runtime-derived limits.
func TestSchemaContract_BoundsMatchRuntimeConstants(t *testing.T) {
	if icloud.MaxAlarms != 5 {
		t.Fatalf("MaxAlarms changed to %d; update create tool", icloud.MaxAlarms)
	}
}

func TestCalendarToolSchemasStayWithinPromptBudget(t *testing.T) {
	tools := []mcp.Tool{
		newICloudCapabilitiesTool(CapabilityPlan{}),
		newListCalendarsTool(),
		newSearchEventsTool(time.UTC),
		newGetEventTool(),
		newGetCalendarChangesTool(),
		newFindFreeSlotsTool(time.UTC),
		newValidateEventTool(time.UTC),
		newCalendarCapabilitiesTool(),
		newCreateEventTool(time.UTC),
		newUpdateEventTool(time.UTC),
		newDeleteEventTool(time.UTC),
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	// Output schemas add structured-result contracts to the existing input
	// schemas. The measured increase is documented in CHANGELOG.md; keep the
	// budget bounded rather than removing the structured contract.
	//
	// The budget moved from 24_000 to 26_000 when get_calendar_changes joined
	// the default surface: one more read tool, 1594 bytes with its own output
	// schema, for a measured total that stays below the new bound.
	//
	// The budget moved from 26_000 to 26_100 when the icloud_capabilities output
	// schema gained the music, musicRead, and musicWrite fields: 64 bytes.
	const maxSchemaBytes = 26_100
	if len(encoded) > maxSchemaBytes {
		t.Fatalf("calendar tool schemas use %d bytes, budget is %d", len(encoded), maxSchemaBytes)
	}
}

func TestMCP_E2E_ReadOnlyAndReadWrite(t *testing.T) {
	for _, ro := range []bool{true, false} {
		t.Run(map[bool]string{true: "readonly", false: "readwrite"}[ro], func(t *testing.T) {
			svc := &icloud.MockService{
				Calendars: []icloud.Calendar{{Path: "/cal/home/", Name: "Home"}},
				Events: []icloud.Event{{
					UID: "e1", Title: "Meet",
					StartTime: time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC),
					EndTime:   time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC),
				}},
			}
			red := security.NewRedactor("super-secret-password-xyz")
			s := server.NewMCPServer("icloud-mcp", "test",
				server.WithToolCapabilities(false),
				server.WithToolHandlerMiddleware(RecoverRedactMiddleware(red)),
			)
			Register(s, Deps{Service: svc, Audit: security.NewAuditLogger(ioDiscard{}), Redactor: red, DefaultLocation: time.UTC}, ro)

			c, err := client.NewInProcessClient(s)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			ctx := context.Background()
			if err := c.Start(ctx); err != nil {
				t.Fatal(err)
			}
			initReq := mcp.InitializeRequest{}
			initReq.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
			initReq.Params.ClientInfo = mcp.Implementation{Name: "e2e", Version: "0"}
			if _, err := c.Initialize(ctx, initReq); err != nil {
				t.Fatal(err)
			}
			tools, err := c.ListTools(ctx, mcp.ListToolsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			has := map[string]bool{}
			for _, tool := range tools.Tools {
				has[tool.Name] = true
			}
			for _, name := range []string{"list_calendars", "search_events", "get_event", "validate_event", "calendar_capabilities", "icloud_capabilities", "find_free_slots"} {
				if !has[name] {
					t.Errorf("missing read tool %s", name)
				}
			}
			if ro {
				for _, name := range []string{"create_event", "update_event", "delete_event"} {
					if has[name] {
						t.Errorf("RO must hide %s", name)
					}
				}
			} else {
				for _, name := range []string{"create_event", "update_event", "delete_event"} {
					if !has[name] {
						t.Errorf("RW must expose %s", name)
					}
				}
			}
			// Call calendar_capabilities (local, no network).
			call := mcp.CallToolRequest{}
			call.Params.Name = "calendar_capabilities"
			call.Params.Arguments = map[string]any{}
			res, err := c.CallTool(ctx, call)
			if err != nil || res.IsError {
				t.Fatalf("capabilities: err=%v res=%+v", err, res)
			}
		})
	}
}

// ioDiscard is a minimal io.Writer for audit in tests without importing io if
// already available - use bytes.Buffer pattern via empty writer.
type ioDiscard struct{}

func (ioDiscard) Write(p []byte) (int, error) { return len(p), nil }
