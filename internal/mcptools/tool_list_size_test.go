package mcptools

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// Each preset ceiling bounds the serialized tools/list of one setup preset on
// the widest supported configuration: macOS, where every optional domain is
// available, with a confirmed Mail address. Every tool definition of a preset
// costs context on every turn, so each list must not grow silently. A new
// ceiling is the measured size plus 5 percent, rounded up; raise it in the
// same change that adds a tool, and only after the new description was made
// as short as it can be. fullProfileCeilingBytes keeps the value set on an
// earlier revision, which the reduced full size now sits below. docs/setup.md
// states the size and the ceiling of every preset.
const (
	readOnlyPresetCeilingBytes  = 43138
	assistantPresetCeilingBytes = 94999
	fullProfileCeilingBytes     = 158014
)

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
		Audit:            security.NewAuditLogger(&discardWriter{}),
		Redactor:         security.NewRedactor("surface-app-password"),
		Version:          "size",
		ResourceScopes:   cfg.ResourceScopes,
	}, plan)
	return s
}

// presetBaseline is the recorded size of one preset on the base revision.
type presetBaseline struct {
	Total int            `json:"total"`
	Tools map[string]int `json:"tools"`
}

// loadToolListBaseline reads the per-tool sizes recorded on the base revision
// of issue #439, before the description reduction.
func loadToolListBaseline(t *testing.T) map[string]presetBaseline {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "tools_list_baseline.json"))
	if err != nil {
		t.Fatalf("read tools/list baseline: %v", err)
	}
	var file struct {
		Presets map[string]presetBaseline `json:"presets"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode tools/list baseline: %v", err)
	}
	return file.Presets
}

// toolSize names one tool with its serialized size.
type toolSize struct {
	name  string
	bytes int
}

// largestTools returns the n largest tools by serialized size.
func largestTools(perTool map[string]int, n int) []toolSize {
	sizes := make([]toolSize, 0, len(perTool))
	for name, bytes := range perTool {
		sizes = append(sizes, toolSize{name, bytes})
	}
	return firstBySize(sizes, n)
}

// firstBySize returns the n largest entries by absolute size, then by name, so
// two runs print the same report.
func firstBySize(sizes []toolSize, n int) []toolSize {
	slices.SortFunc(sizes, func(a, b toolSize) int {
		return cmp.Or(cmp.Compare(max(b.bytes, -b.bytes), max(a.bytes, -a.bytes)), cmp.Compare(a.name, b.name))
	})
	return sizes[:min(n, len(sizes))]
}

// formatToolSizes renders a tool size list for a report line.
func formatToolSizes(sizes []toolSize) string {
	parts := make([]string, 0, len(sizes))
	for _, size := range sizes {
		parts = append(parts, fmt.Sprintf("%s %d", size.name, size.bytes))
	}
	return strings.Join(parts, ", ")
}

// largestToolDeltas returns the n largest per-tool size changes against the
// recorded baseline, by absolute delta. A tool absent from one side counts as
// its whole size, so an added or removed tool always appears.
func largestToolDeltas(perTool map[string]int, baseline map[string]int, n int) []toolSize {
	deltas := map[string]int{}
	for name, bytes := range perTool {
		deltas[name] = bytes - baseline[name]
	}
	for name, bytes := range baseline {
		if _, ok := perTool[name]; !ok {
			deltas[name] = -bytes
		}
	}
	sizes := make([]toolSize, 0, len(deltas))
	for name, delta := range deltas {
		if delta != 0 {
			sizes = append(sizes, toolSize{name, delta})
		}
	}
	return firstBySize(sizes, n)
}

// reportPresetSize writes the per-preset size report to standard output and
// to the test log. CI runs the compiled test binary directly, so the standard
// output lines reach the CI log on a green run; the test log line appears
// with -test.v and on any failure.
func reportPresetSize(t *testing.T, name string, total int, perTool map[string]int, ceiling int, baseline presetBaseline) {
	t.Helper()
	delta := total - baseline.Total
	fmt.Printf("tools/list preset %s: %d tools, %d bytes (baseline %d, delta %+d), ceiling %d, headroom %d; largest: %s\n",
		name, len(perTool), total, baseline.Total, delta, ceiling, ceiling-total,
		formatToolSizes(largestTools(perTool, 5)))
	t.Logf("preset %s: %d tools, %d bytes (baseline %d, delta %+d), ceiling %d (docs/setup.md states this size)",
		name, len(perTool), total, baseline.Total, delta, ceiling)
	if deltas := largestToolDeltas(perTool, baseline.Tools, 5); len(deltas) > 0 {
		fmt.Printf("tools/list preset %s largest per-tool deltas vs baseline: %s\n",
			name, formatToolSizes(deltas))
		t.Logf("preset %s largest per-tool deltas vs baseline: %s", name, formatToolSizes(deltas))
	}
}

// TestToolListSizesStayWithinTheCeiling measures the serialized tool list of
// every setup preset and holds each preset under its own ceiling. A description
// that grows without a new tool fails here, because the list costs context on
// every turn of every host that loads it. The run reports the per-preset
// totals, the delta against the recorded baseline, and the largest per-tool
// deltas, so CI shows where the list moved.
func TestToolListSizesStayWithinTheCeiling(t *testing.T) {
	baseline := loadToolListBaseline(t)
	for _, profile := range defaultSurfaceProfiles {
		total, perTool := measuredToolListBytes(t, surfaceServer(t, profile.env))
		t.Logf("default surface %s: %d tools, %d bytes (docs/setup.md states this size)", profile.name, len(perTool), total)
	}
	ceilings := []struct {
		name    string
		ceiling int
	}{
		{"read-only", readOnlyPresetCeilingBytes},
		{"assistant", assistantPresetCeilingBytes},
		{"full", fullProfileCeilingBytes},
	}
	for _, preset := range ceilings {
		s := presetToolListServer(t, preset.name)
		total, perTool := measuredToolListBytes(t, s)
		recorded, ok := baseline[preset.name]
		if !ok {
			t.Fatalf("tools/list baseline has no preset %q", preset.name)
		}
		reportPresetSize(t, preset.name, total, perTool, preset.ceiling, recorded)
		if total > preset.ceiling {
			t.Errorf("preset %s tools/list is %d bytes, above the %d byte ceiling by %d; largest tools: %s",
				preset.name, total, preset.ceiling, total-preset.ceiling,
				formatToolSizes(largestTools(perTool, 10)))
		}
	}
}
