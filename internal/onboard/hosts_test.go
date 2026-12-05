package onboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateGolden regenerates the golden files when it is set.
const updateGolden = "ONBOARD_UPDATE_GOLDEN"

// goldenEntry is the fixed server entry of the golden blocks.
func goldenEntry(t *testing.T) Generated {
	t.Helper()
	generated, err := Generate(GenerateOptions{
		HostName:         "generic",
		PresetName:       "assistant",
		AppleID:          "owner@example.invalid",
		CredentialSource: CredentialStoreKeychain,
		DefaultTimezone:  "Europe/Paris",
		Command:          "/usr/local/bin/icloud-mcp",
		Goos:             "darwin",
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return generated
}

// TestHostBlocksMatchGoldenFiles keeps every host format exact. The expected
// text follows the public documentation of each host; docs/setup.md lists the
// sources.
func TestHostBlocksMatchGoldenFiles(t *testing.T) {
	base := goldenEntry(t)
	for _, name := range HostNames() {
		t.Run(name, func(t *testing.T) {
			host, ok := HostByName(name)
			if !ok {
				t.Fatalf("unknown host %q", name)
			}
			block, err := host.Render(base.Entry)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			path := filepath.Join("testdata", "hosts", name+".txt")
			if os.Getenv(updateGolden) != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(block), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			expected, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read the golden file: %v", err)
			}
			if got, want := normalizeBlock(block), normalizeBlock(string(expected)); got != want {
				t.Fatalf("block mismatch for %s\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
			}
		})
	}
}

// normalizeBlock strips trailing spaces on each line.
func normalizeBlock(block string) string {
	lines := strings.Split(strings.TrimRight(block, "\n"), "\n")
	for index := range lines {
		lines[index] = strings.TrimRight(lines[index], " \t")
	}
	return strings.Join(lines, "\n")
}

// TestMailConfirmationShapesTheBlock checks the two shapes of a preset that
// asks for the Mail address: without it, and with another address than the
// Apple ID.
func TestMailConfirmationShapesTheBlock(t *testing.T) {
	without, err := Generate(GenerateOptions{
		HostName:         "generic",
		PresetName:       "read-only",
		AppleID:          "owner@example.invalid",
		CredentialSource: CredentialStoreKeychain,
		Command:          "/usr/local/bin/icloud-mcp",
		Goos:             "linux",
	})
	if err != nil {
		t.Fatalf("Generate without a Mail address: %v", err)
	}
	for _, absent := range []string{"ICLOUD_MAIL_ADDRESS", "mail.read", `"ICLOUD_MCP_ENABLE_MAIL": "true"`} {
		if strings.Contains(without.Block, absent) {
			t.Fatalf("the block without a Mail address carries %s: %s", absent, without.Block)
		}
	}

	with, err := Generate(GenerateOptions{
		HostName:         "generic",
		PresetName:       "read-only",
		AppleID:          "owner@example.invalid",
		MailAddress:      "mail@example.invalid",
		CredentialSource: CredentialStoreKeychain,
		Command:          "/usr/local/bin/icloud-mcp",
		Goos:             "linux",
	})
	if err != nil {
		t.Fatalf("Generate with a Mail address: %v", err)
	}
	for _, present := range []string{`"ICLOUD_MAIL_ADDRESS": "mail@example.invalid"`, `"ICLOUD_MCP_ENABLE_MAIL": "true"`, "calendar.read,contacts.read,mail.read"} {
		if !strings.Contains(with.Block, present) {
			t.Fatalf("the confirmed block omits %s: %s", present, with.Block)
		}
	}
}

func TestHostBlocksCarryNoSecret(t *testing.T) {
	generated := goldenEntry(t)
	secret := "app-specific-password"
	for _, name := range HostNames() {
		host, ok := HostByName(name)
		if !ok {
			t.Fatalf("unknown host %q", name)
		}
		block, err := host.Render(generated.Entry)
		if err != nil {
			t.Fatalf("Render(%s): %v", name, err)
		}
		if strings.Contains(block, secret) {
			t.Fatalf("%s: the block carries the secret", name)
		}
		if !strings.Contains(block, "/usr/local/bin/icloud-mcp") {
			t.Fatalf("%s: the block omits the binary path", name)
		}
	}
}

func TestRenderRejectsARelativeCommand(t *testing.T) {
	host, ok := HostByName("generic")
	if !ok {
		t.Fatal("the generic host is missing")
	}
	if _, err := host.Render(Entry{Command: "icloud-mcp"}); err == nil {
		t.Fatal("a relative command path was accepted")
	}
}

func TestDocumentedPathsAreAbsoluteOrRelativeByScope(t *testing.T) {
	home := "/home/owner"
	t.Setenv("COPILOT_HOME", "")
	for _, name := range HostNames() {
		host, ok := HostByName(name)
		if !ok {
			t.Fatalf("unknown host %q", name)
		}
		path := host.DocumentedPath(home, "linux")
		switch name {
		case "generic":
			if path != "" {
				t.Fatalf("%s must not document a file: %q", name, path)
			}
		case "hermes", "codex", "zed", "vscode":
			if !strings.HasPrefix(path, home+"/") {
				t.Fatalf("%s path = %q, want a path below the home directory", name, path)
			}
		default:
			if path == "" {
				t.Fatalf("%s must document a file", name)
			}
		}
	}
	if got := claudeDesktopPath(home, "darwin"); got != home+"/Library/Application Support/Claude/claude_desktop_config.json" {
		t.Fatalf("darwin claude desktop path = %q", got)
	}
	if got := claudeDesktopPath(home, "windows"); !strings.Contains(got, "AppData") {
		t.Fatalf("windows claude desktop path = %q", got)
	}
}

// TestCopilotPathHonorsCopilotHome follows the documented location of the
// VS Code Copilot configuration: COPILOT_HOME, else ~/.copilot.
func TestCopilotPathHonorsCopilotHome(t *testing.T) {
	t.Setenv("COPILOT_HOME", "/opt/copilot")
	if got := copilotConfigPath("/home/owner", "darwin"); got != "/opt/copilot/mcp-config.json" {
		t.Fatalf("path with COPILOT_HOME = %q", got)
	}
	t.Setenv("COPILOT_HOME", "")
	if got := copilotConfigPath("/home/owner", "darwin"); got != "/home/owner/.copilot/mcp-config.json" {
		t.Fatalf("default path = %q", got)
	}
}

// TestVSCodeBlockUsesThePortableCopilotFormat keeps the VS Code block in the
// mcpServers shape that the Copilot harness reads, with an explicit transport.
func TestVSCodeBlockUsesThePortableCopilotFormat(t *testing.T) {
	host, ok := HostByName("vscode")
	if !ok {
		t.Fatal("the vscode host is missing")
	}
	block, err := host.Render(goldenEntry(t).Entry)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{`"mcpServers"`, `"type": "stdio"`} {
		if !strings.Contains(block, want) {
			t.Fatalf("the vscode block omits %s: %s", want, block)
		}
	}
	if strings.Contains(block, `"servers"`) {
		t.Fatalf("the vscode block uses the deprecated Local harness shape: %s", block)
	}
}
