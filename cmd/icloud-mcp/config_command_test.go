package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

func TestConfigCommandPrintsEveryHost(t *testing.T) {
	for _, name := range onboard.HostNames() {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runConfigCommand([]string{
				"--host", name, "--preset", "assistant", "--email", "owner@example.invalid",
				"--command", "/usr/local/bin/icloud-mcp",
			}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
			}
			if !strings.Contains(stdout.String(), "/usr/local/bin/icloud-mcp") {
				t.Fatalf("the block omits the binary path: %s", stdout.String())
			}
			if !strings.Contains(stdout.String(), "ICLOUD_MCP_PERMISSIONS") {
				t.Fatalf("the block omits the permission list: %s", stdout.String())
			}
			if name == "claude-code" && !strings.Contains(stdout.String(), "claude mcp add") {
				t.Fatal("the Claude Code block omits the add command")
			}
			if strings.Contains(stdout.String(), "app-specific-password") {
				t.Fatal("the block carries a secret")
			}
		})
	}
}

func TestConfigCommandNeedsAHostAndAnAppleID(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runConfigCommand([]string{"--email", "owner@example.invalid"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit without a host = %d, want 2", code)
	}
	t.Setenv("ICLOUD_EMAIL", "")
	if code := runConfigCommand([]string{"--host", "generic"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit without an Apple ID = %d, want 2", code)
	}
	t.Setenv("ICLOUD_EMAIL", "owner@example.invalid")
	if code := runConfigCommand([]string{"--host", "generic", "--command", "/usr/local/bin/icloud-mcp"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit with ICLOUD_EMAIL = %d, stderr = %s", code, stderr.String())
	}
}

func TestConfigCommandWriteMergesAndBacksUp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "zed", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{\n  \"theme\": \"One Dark\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "zed", "--preset", "read-only", "--email", "owner@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--write",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "One Dark") {
		t.Fatalf("the merge dropped an unrelated key: %s", content)
	}
	if !strings.Contains(string(content), "context_servers") {
		t.Fatalf("the merge wrote no server entry: %s", content)
	}
	backups, err := filepath.Glob(path + onboard.BackupMarker + "*.bak")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want one", backups)
	}
}

func TestConfigCommandRefusesAnUnparsableHostFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "zed", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "zed", "--email", "owner@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--write",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "{not json" {
		t.Fatal("a refused merge changed the host file")
	}
}

func TestConfigCommandRefusesAYamlWrite(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "codex", "--email", "owner@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--write",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "paste") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestConfigCommandRejectsAnUnknownPreset(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "generic", "--preset", "everything", "--email", "owner@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "unknown preset") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}
