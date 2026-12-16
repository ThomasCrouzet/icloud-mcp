package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

const permissionsNeedCustom = "--permissions needs --preset custom"

// permissionsValuePattern reads the ICLOUD_MCP_PERMISSIONS value of every host
// format: JSON, YAML, TOML, and the Claude Code add command.
var permissionsValuePattern = regexp.MustCompile(`ICLOUD_MCP_PERMISSIONS"?\s*[:=]\s*"?([a-z.,]+)`)

// TestConfigCommandRefusesPermissionsWithoutCustomPreset keeps a permission
// list from being ignored. Every preset other than custom, and the default
// preset that an absent --preset selects, refuses the flag with a usage error.
func TestConfigCommandRefusesPermissionsWithoutCustomPreset(t *testing.T) {
	for _, preset := range []string{"read-only", "assistant", "full", ""} {
		t.Run("preset="+preset, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			args := []string{"--host", "hermes", "--email", "owner@example.invalid", "--command", "/usr/local/bin/icloud-mcp"}
			if preset != "" {
				args = append(args, "--preset", preset)
			}
			args = append(args, "--permissions", "calendar.read")
			var stdout, stderr bytes.Buffer
			if code := runConfigCommand(args, &stdout, &stderr); code != 2 {
				t.Fatalf("exit = %d, want 2; stdout = %s", code, stdout.String())
			}
			if !strings.Contains(stderr.String(), permissionsNeedCustom) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), permissionsNeedCustom)
			}
			if stdout.Len() != 0 {
				t.Fatalf("the command printed a block: %s", stdout.String())
			}
		})
	}
}

// TestConfigCommandCustomPermissionsKeepsTheList checks that the custom preset
// still prints the exact list and no other domain.
func TestConfigCommandCustomPermissionsKeepsTheList(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out := configOutput(t, "--host", "hermes", "--email", "owner@example.invalid", "--preset", "custom", "--permissions", "calendar.read")
	if got := permissionsValuePattern.FindStringSubmatch(out); got == nil || got[1] != "calendar.read" {
		t.Fatalf("permissions = %v, want calendar.read: %s", got, out)
	}
	if strings.Contains(out, `ICLOUD_MCP_ENABLE_CONTACTS: "true"`) {
		t.Fatalf("the custom block enables Contacts: %s", out)
	}
}

// TestSetupCommandRefusesPermissionsWithoutCustomPreset checks the same rule
// in setup. The refusal comes before any store, probe, or block.
func TestSetupCommandRefusesPermissionsWithoutCustomPreset(t *testing.T) {
	for _, preset := range []string{"read-only", "assistant", "full", ""} {
		t.Run("preset="+preset, func(t *testing.T) {
			store := &commandStore{kind: onboard.CredentialStoreKeychain, source: "keychain"}
			probed := false
			stubSetup(t, store, func(string, string) onboard.ProbeResult {
				probed = true
				return onboard.ProbeResult{Status: "ready"}
			}, 0)
			args := []string{"--non-interactive", "--email", "owner@example.invalid", "--host", "generic", "--command", "/usr/local/bin/icloud-mcp"}
			if preset != "" {
				args = append(args, "--preset", preset)
			}
			args = append(args, "--permissions", "calendar.read")
			var stdout, stderr bytes.Buffer
			if code := runSetupCommand(args, writeInput(t, "app-specific-password\n"), &stdout, &stderr); code != 2 {
				t.Fatalf("exit = %d, want 2; stdout = %s", code, stdout.String())
			}
			if !strings.Contains(stderr.String(), permissionsNeedCustom) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), permissionsNeedCustom)
			}
			if store.saved || probed {
				t.Fatalf("setup stored=%t probed=%t before the refusal", store.saved, probed)
			}
			if strings.Contains(stdout.String(), "ICLOUD_MCP_PERMISSIONS") {
				t.Fatalf("setup printed a block: %s", stdout.String())
			}
		})
	}
}

// TestSetupCommandCustomPermissionsKeepsTheList checks that setup still accepts
// --permissions with the custom preset.
func TestSetupCommandCustomPermissionsKeepsTheList(t *testing.T) {
	store := &commandStore{kind: onboard.CredentialStoreKeychain, source: "keychain"}
	stubSetup(t, store, func(string, string) onboard.ProbeResult { return onboard.ProbeResult{Status: "ready"} }, 0)
	var stdout, stderr bytes.Buffer
	code := runSetupCommand([]string{
		"--non-interactive", "--email", "owner@example.invalid", "--preset", "custom", "--permissions", "calendar.read",
		"--host", "generic", "--command", "/usr/local/bin/icloud-mcp",
	}, writeInput(t, "app-specific-password\n"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if got := permissionsValuePattern.FindStringSubmatch(stdout.String()); got == nil || got[1] != "calendar.read" {
		t.Fatalf("permissions = %v, want calendar.read: %s", got, stdout.String())
	}
}

// quickstartHint is the narrowing sentence of every host quickstart.
var quickstartHint = regexp.MustCompile("Use `(--preset custom --permissions [a-z.,]+)` to keep Calendar reads only\\.\\s+That block\\s+registers (\\d+) tools instead of (\\d+)\\.")

// quickstartConfigCommand is the documented config command of one guide,
// with its shell line continuations.
var quickstartConfigCommand = regexp.MustCompile(`(?m)^icloud-mcp config (?:[^\n]*\\\n)*[^\n]*$`)

// TestQuickstartPermissionsHintMatchesTheGenerator runs the config generator
// with the flags of each host quickstart plus the documented narrowing hint.
// The block must carry calendar.read only, and the tool counts in the guide
// must equal what tools/list returns for both blocks.
func TestQuickstartPermissionsHintMatchesTheGenerator(t *testing.T) {
	guides, err := filepath.Glob(filepath.Join("..", "..", "docs", "quickstart", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(guides) != len(onboard.HostNames()) {
		t.Fatalf("found %d quickstarts, want one per host (%d)", len(guides), len(onboard.HostNames()))
	}
	for _, guide := range guides {
		host := strings.TrimSuffix(filepath.Base(guide), ".md")
		t.Run(host, func(t *testing.T) {
			data, err := os.ReadFile(guide)
			if err != nil {
				t.Fatal(err)
			}
			text := string(data)
			if strings.Contains(text, "Add `--permissions") {
				t.Fatal("the guide still adds --permissions to a non-custom preset")
			}
			hint := quickstartHint.FindStringSubmatch(text)
			if hint == nil {
				t.Fatal("the guide has no `--preset custom --permissions` hint")
			}
			narrowCount, _ := strconv.Atoi(hint[2])
			baseCount, _ := strconv.Atoi(hint[3])
			command := quickstartConfigCommand.FindString(text)
			if command == "" {
				t.Fatal("the guide has no icloud-mcp config command")
			}
			documented := strings.Fields(strings.ReplaceAll(strings.TrimPrefix(command, "icloud-mcp config"), "\\\n", " "))
			base := flagMap(t, documented)
			if base["host"] != host {
				t.Fatalf("the guide command targets host %q", base["host"])
			}
			narrow := flagMap(t, append(removeFlag(documented, "--preset"), strings.Fields(hint[1])...))

			t.Setenv("HOME", t.TempDir())
			var stdout, stderr bytes.Buffer
			args := append(removeFlag(documented, "--preset"), strings.Fields(hint[1])...)
			if code := runConfigCommand(args, &stdout, &stderr); code != 0 {
				t.Fatalf("config %v: exit = %d, stderr = %s", args, code, stderr.String())
			}
			if got := permissionsValuePattern.FindStringSubmatch(stdout.String()); got == nil || got[1] != "calendar.read" {
				t.Fatalf("permissions = %v, want calendar.read only: %s", got, stdout.String())
			}

			if got := toolCount(t, base); got != baseCount {
				t.Fatalf("the documented command registers %d tools, the guide says %d", got, baseCount)
			}
			if got := toolCount(t, narrow); got != narrowCount {
				t.Fatalf("the narrowed command registers %d tools, the guide says %d", got, narrowCount)
			}
		})
	}
}

// flagMap reads "--name value" pairs of a documented command line.
func flagMap(t *testing.T, args []string) map[string]string {
	t.Helper()
	flags := make(map[string]string, len(args)/2)
	for index := 0; index < len(args); index += 2 {
		if !strings.HasPrefix(args[index], "--") || index+1 >= len(args) {
			t.Fatalf("unexpected argument list %v", args)
		}
		flags[strings.TrimPrefix(args[index], "--")] = args[index+1]
	}
	return flags
}

// removeFlag drops one "--name value" pair from an argument list.
func removeFlag(args []string, name string) []string {
	kept := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		if args[index] == name {
			index++
			continue
		}
		kept = append(kept, args[index])
	}
	return kept
}

// toolCount generates the environment of one documented flag set and returns
// the number of tools that the production server lists for it.
func toolCount(t *testing.T, flags map[string]string) int {
	t.Helper()
	generated, err := onboard.Generate(onboard.GenerateOptions{
		HostName:         flags["host"],
		PresetName:       flags["preset"],
		CustomTokens:     flags["permissions"],
		AppleID:          flags["email"],
		CredentialSource: "keychain",
		DefaultTimezone:  flags["default-tz"],
		Command:          flags["command"],
	})
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{"ICLOUD_PASSWORD": "synthetic-quickstart-password"}
	for _, variable := range generated.Env {
		if variable.Name != "ICLOUD_MCP_CREDENTIAL_SOURCE" {
			values[variable.Name] = variable.Value
		}
	}
	cfg, err := config.LoadFrom(func(key string) string { return values[key] })
	if err != nil {
		t.Fatal(err)
	}
	_, names, _ := initializeStream(t, cfg)
	return len(names)
}
