package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

// fullWithoutMailToolCount loads the environment that setup generates for the
// full preset after the answer none, and counts the registered tools.
func fullWithoutMailToolCount(t *testing.T, goos string) int {
	t.Helper()
	full, ok := onboard.PresetByName("full")
	if !ok {
		t.Fatal("no full preset")
	}
	preset, err := full.WithoutMail()
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "app-password")
	if err := os.WriteFile(secret, []byte("abcd-efgh-ijkl-mnop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	variables, err := preset.Environment(onboard.EnvironmentOptions{
		AppleID:          "person@example.com",
		CredentialSource: "file:" + secret,
		Goos:             goos,
	})
	if err != nil {
		t.Fatalf("%s: %v", goos, err)
	}
	values := map[string]string{}
	for _, variable := range variables {
		values[variable.Name] = variable.Value
	}
	cfg, err := config.LoadFrom(func(name string) string { return values[name] })
	if err != nil {
		t.Fatalf("%s: load: %v", goos, err)
	}
	return mcptools.NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities()).ToolCount()
}

// TestSetupPageStatesTheFullCountWithoutMail keeps the tool count of the full
// preset after the answer none in docs/setup.md equal to the tools that
// configuration registers.
func TestSetupPageStatesTheFullCountWithoutMail(t *testing.T) {
	page, err := os.ReadFile("../../docs/setup.md")
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("After the answer `none`, `full` registers %d tools on macOS and %d on other platforms.",
		fullWithoutMailToolCount(t, "darwin"), fullWithoutMailToolCount(t, "linux"))
	if !strings.Contains(strings.Join(strings.Fields(string(page)), " "), want) {
		t.Fatalf("docs/setup.md does not state %q", want)
	}
}
