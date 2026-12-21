package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// defaultSurfaceProfiles are configurations without any Reminders variable.
// Their tools/list and icloud_capabilities bytes must not change when an
// optional domain is added.
var defaultSurfaceProfiles = []struct {
	name string
	env  map[string]string
}{
	{name: "default", env: map[string]string{}},
	{name: "read-only", env: map[string]string{"ICLOUD_MCP_READ_ONLY": "true"}},
	{name: "all-on", env: map[string]string{
		"ICLOUD_MCP_ENABLE_CONTACTS":         "true",
		"ICLOUD_MCP_ENABLE_MAIL":             "true",
		"ICLOUD_MAIL_ADDRESS":                "surface@example.invalid",
		"ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS": "friend@example.invalid",
		"ICLOUD_MCP_PERMISSIONS": "calendar.read,calendar.write,calendar.delete,calendar.schedule," +
			"contacts.read,contacts.write,contacts.delete,mail.read,mail.mutate,mail.trash,mail.send," +
			"mail.archive",
	}},
}

func clearSurfaceEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"ICLOUD_MCP_READ_ONLY", "ICLOUD_MCP_PERMISSIONS", "ICLOUD_MCP_RESOURCE_SCOPES",
		"ICLOUD_MCP_ENABLE_CONTACTS", "ICLOUD_MCP_ENABLE_MUSIC", "ICLOUD_MCP_ENABLE_MAIL", "ICLOUD_MCP_ENABLE_MAIL_WRITE",
		"ICLOUD_MCP_ENABLE_MAIL_SEND", "ICLOUD_MCP_ENABLE_REMINDERS", "ICLOUD_MAIL_ADDRESS",
		"ICLOUD_MAIL_FROM", "ICLOUD_MAIL_PASSWORD", "ICLOUD_MCP_DRAFTS_MAILBOX",
		"ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "ICLOUD_MCP_DEFAULT_TZ",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("ICLOUD_EMAIL", "surface@example.invalid")
	t.Setenv("ICLOUD_PASSWORD", "surface-app-password")
}

func surfaceServer(t *testing.T, env map[string]string) *server.MCPServer {
	t.Helper()
	clearSurfaceEnv(t)
	for key, value := range env {
		t.Setenv(key, value)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	plan := NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities())
	s := server.NewMCPServer("icloud-mcp", "golden",
		server.WithToolCapabilities(false),
		server.WithInstructions(plan.Instructions()),
	)
	RegisterUnified(s, Deps{
		Service:         &icloud.MockService{},
		ContactsService: noCallContactsService{},
		MailService:     noCallMailService{},
		Audit:           security.NewAuditLogger(&discardWriter{}),
		Redactor:        security.NewRedactor("surface-app-password"),
		Version:         "golden",
		ResourceScopes:  cfg.ResourceScopes,
	}, plan)
	return s
}

func surfaceMessage(t *testing.T, s *server.MCPServer, message string) []byte {
	t.Helper()
	response := s.HandleMessage(context.Background(), []byte(message))
	encoded, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	return append(encoded, '\n')
}

// TestDefaultSurfaceGolden pins tools/list, initialize instructions and the
// icloud_capabilities result for every profile without a Reminders variable.
// Set ICLOUD_MCP_UPDATE_GOLDEN=1 only on the base revision to record them.
func TestDefaultSurfaceGolden(t *testing.T) {
	for _, profile := range defaultSurfaceProfiles {
		t.Run(profile.name, func(t *testing.T) {
			s := surfaceServer(t, profile.env)
			outputs := map[string][]byte{
				"initialize": surfaceMessage(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"golden","version":"0"}}}`),
				"tools-list": surfaceMessage(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`),
				"capabilities": surfaceMessage(t, s,
					`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"icloud_capabilities","arguments":{}}}`),
			}
			for kind, got := range outputs {
				path := filepath.Join("testdata", "default_surface", profile.name+"-"+kind+".json")
				if os.Getenv("ICLOUD_MCP_UPDATE_GOLDEN") == "1" {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, got, 0o644); err != nil {
						t.Fatal(err)
					}
					continue
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read golden %s: %v", path, err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s %s differs from the recorded base surface", profile.name, kind)
				}
			}
		})
	}
}
