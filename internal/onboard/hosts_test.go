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
		case "hermes", "codex", "zed":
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
