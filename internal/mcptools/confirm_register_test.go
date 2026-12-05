package mcptools

import (
	"io"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// TestConfirmWrapperInstallsOnce proves the gate is installed once per server. A
// second pass would stack a second prompt on every covered handler, so the
// server refuses it, and one registration still asks the user exactly once.
func TestConfirmWrapperInstallsOnce(t *testing.T) {
	handler := &confirmAnswerHandler{action: mcp.ElicitationResponseActionDecline}
	red := security.NewRedactor("synthetic-contract-secret")
	backend := newContractDAV(false)
	service := icloud.NewClient(backend, "https://caldav.icloud.com", func(host string) bool { return host == "caldav.icloud.com" })
	plan := NewCapabilityPlan(false, false, false, false, false)
	deps := Deps{
		Service:         service,
		Redactor:        red,
		Audit:           security.NewAuditLogger(io.Discard),
		DefaultLocation: time.UTC,
		ConfirmEffects:  config.ConfirmDestructive,
	}
	s := server.NewMCPServer("confirm-register", "test", server.WithToolCapabilities(false), server.WithRecovery())
	RegisterUnified(s, deps, plan)

	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("a second confirmation wrapper pass was accepted")
			}
		}()
		wrapConfirmedEffects(s, deps)
	}()

	c, err := client.NewInProcessClientWithOptions(s, client.WithElicitationHandler(handler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "confirm-register", Version: "test"}
	if _, err := c.Initialize(t.Context(), init); err != nil {
		t.Fatal(err)
	}
	req := mcp.CallToolRequest{}
	req.Params.Name = "update_event"
	req.Params.Arguments = map[string]any{"calendar": contractCalendar, "uid": "event", "title": "Changed"}
	res, err := c.CallTool(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if code := confirmErrorCode(t, res); code != codeDeclinedByUser {
		t.Fatalf("code = %q, want %q", code, codeDeclinedByUser)
	}
	if handler.asked() != 1 {
		t.Fatalf("user was asked %d times, want 1", handler.asked())
	}
	if backend.mutations != 0 {
		t.Fatalf("Calendar mutations = %d, want 0", backend.mutations)
	}
}
