package mcptools

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// fullProfileCeilingBytes bounds the serialized tools/list of the full preset,
// the largest surface a host can load. Every tool definition of this profile
// costs context on every turn, so the list must not grow silently. The ceiling
// is the measured size plus 5 percent: raise it in the same change that adds a
// tool, and only after the new description was made as short as it can be.
// docs/setup.md states the size of every preset.
const fullProfileCeilingBytes = 152632

// measuredToolListBytes returns the serialized tools array of one server.
func measuredToolListBytes(t *testing.T, s *server.MCPServer) (int, map[string]int) {
	t.Helper()
	response, err := json.Marshal(s.HandleMessage(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)))
	if err != nil {
		t.Fatalf("encode tools/list: %v", err)
	}
	var decoded struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &decoded); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	perTool := make(map[string]int, len(decoded.Result.Tools))
	total := 0
	for _, encoded := range decoded.Result.Tools {
		var named struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(encoded, &named); err != nil {
			t.Fatalf("decode tool: %v", err)
		}
		perTool[named.Name] = len(encoded)
		total += len(encoded)
	}
	return total, perTool
}

// presetToolListServer builds the server of one setup preset on macOS, where
// every optional domain is available, so the measured profile is the widest.
func presetToolListServer(t *testing.T, name string) *server.MCPServer {
	t.Helper()
	preset, ok := onboard.PresetByName(name)
	if !ok {
		t.Fatalf("preset %q", name)
	}
	// A confirmed Mail address adds the Mail tokens of the preset, so the
	// measurement covers the widest surface the preset can offer.
	variables, err := preset.Environment(onboard.EnvironmentOptions{
		AppleID: "surface@example.invalid", CredentialSource: "file",
		MailAddress: "surface@example.invalid", AllowedRecipients: "friend@example.invalid", Goos: "darwin",
	})
	if err != nil {
		t.Fatalf("preset %q environment: %v", name, err)
	}
	clearSurfaceEnv(t)
	for _, name := range []string{"ICLOUD_MCP_ENABLE_REMINDERS", "ICLOUD_MCP_ENABLE_DRIVE", "ICLOUD_MCP_ENABLE_PHOTOS", "ICLOUD_MCP_PERMISSIONS"} {
		t.Setenv(name, "")
	}
	for _, variable := range variables {
		if variable.Name == "ICLOUD_PASSWORD" || variable.Name == "ICLOUD_MCP_CREDENTIAL_SOURCE" {
			continue
		}
		t.Setenv(variable.Name, variable.Value)
	}
	t.Setenv("ICLOUD_PASSWORD", "surface-app-password")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("preset %q config: %v", name, err)
	}
	plan := NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities())
	s := server.NewMCPServer("icloud-mcp", "size",
		server.WithToolCapabilities(false),
		server.WithInstructions(plan.Instructions()),
	)
	remindersHelper := reminderstest.NewHelper(t, defaultHelperReply(listOfID))
	remindersService, _, _ := reminderstest.NewClient(remindersHelper, 2*time.Second)
	RegisterUnified(s, Deps{
		Service:          &icloud.MockService{},
		ContactsService:  noCallContactsService{},
		MailService:      &attachmentFakeService{},
		RemindersService: remindersService,
		DriveService:     &fakeDrive{},
		PhotosService:    &fakePhotos{},
		MusicService:     &fakeMusic{},
		Audit:            security.NewAuditLogger(&discardWriter{}),
		Redactor:         security.NewRedactor("surface-app-password"),
		Version:          "size",
		ResourceScopes:   cfg.ResourceScopes,
	}, plan)
	return s
}

// TestToolListSizesStayWithinTheCeiling measures the serialized tool list of
// every setup preset and pins the full profile. A description that grows
// without a new tool fails here, because the full list costs context on every
// turn of every host that loads it.
func TestToolListSizesStayWithinTheCeiling(t *testing.T) {
	for _, profile := range defaultSurfaceProfiles {
		total, perTool := measuredToolListBytes(t, surfaceServer(t, profile.env))
		t.Logf("default surface %s: %d tools, %d bytes (docs/setup.md states this size)", profile.name, len(perTool), total)
	}
	for _, name := range []string{"read-only", "assistant", "full"} {
		s := presetToolListServer(t, name)
		total, perTool := measuredToolListBytes(t, s)
		t.Logf("preset %s: %d tools, %d bytes (docs/setup.md states this size)", name, len(perTool), total)
		if name != "full" {
			continue
		}
		if total > fullProfileCeilingBytes {
			names := make([]string, 0, len(perTool))
			for tool := range perTool {
				names = append(names, tool)
			}
			sort.Slice(names, func(i, j int) bool { return perTool[names[i]] > perTool[names[j]] })
			for index, tool := range names {
				if index == 10 {
					break
				}
				t.Logf("largest tool %s: %d bytes", tool, perTool[tool])
			}
			t.Fatalf("full profile tools/list is %d bytes, above the %d byte ceiling", total, fullProfileCeilingBytes)
		}
	}
}
