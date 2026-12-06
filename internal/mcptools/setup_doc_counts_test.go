package mcptools

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

// presetToolCount loads the environment that setup generates for one preset
// through the server configuration loader and counts the registered tools.
func presetToolCount(t *testing.T, preset onboard.Preset, goos string, mail bool) int {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "app-password")
	if err := os.WriteFile(secret, []byte("abcd-efgh-ijkl-mnop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	options := onboard.EnvironmentOptions{
		AppleID:           "person@example.com",
		CredentialSource:  "file:" + secret,
		AllowedRecipients: "friend@example.com",
		Goos:              goos,
	}
	if mail {
		options.MailAddress = "person@icloud.com"
	}
	variables, err := preset.Environment(options)
	if err != nil {
		t.Fatalf("preset %s on %s: %v", preset.Name, goos, err)
	}
	values := map[string]string{}
	for _, variable := range variables {
		values[variable.Name] = variable.Value
	}
	cfg, err := config.LoadFrom(func(name string) string { return values[name] })
	if err != nil {
		t.Fatalf("preset %s on %s: load: %v", preset.Name, goos, err)
	}
	return NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities()).ToolCount()
}

// TestSetupPageStatesThePresetToolCounts keeps the preset table of
// docs/setup.md equal to the tools each preset really registers.
func TestSetupPageStatesThePresetToolCounts(t *testing.T) {
	page, err := os.ReadFile("../../docs/setup.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, preset := range onboard.Presets() {
		row := regexp.MustCompile("(?m)^\\| `" + regexp.QuoteMeta(preset.Name) + "`.*\\|([^|]*)\\|\\s*$").FindSubmatch(page)
		if row == nil {
			t.Fatalf("docs/setup.md has no table row for preset %s", preset.Name)
		}
		got := strings.TrimSpace(string(row[1]))
		darwin, other := presetToolCount(t, preset, "darwin", false), presetToolCount(t, preset, "linux", false)
		want := fmt.Sprintf("%d / %d", darwin, other)
		if preset.MailConfirm {
			want += fmt.Sprintf(", or %d / %d with Mail", presetToolCount(t, preset, "darwin", true), presetToolCount(t, preset, "linux", true))
		}
		if got != want {
			t.Errorf("docs/setup.md preset %s states %q tools, want %q", preset.Name, got, want)
		}
	}
}
