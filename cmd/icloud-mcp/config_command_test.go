package main

import (
	"bytes"
	"encoding/json"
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

// TestConfigCommandMailAddressFlag keeps Mail out of the read-only preset
// unless the operator names the iCloud Mail address.
func TestConfigCommandMailAddressFlag(t *testing.T) {
	without := configOutput(t, "--host", "generic", "--preset", "read-only", "--email", "owner@example.invalid")
	if strings.Contains(without, "ICLOUD_MAIL_ADDRESS") || strings.Contains(without, "mail.read") {
		t.Fatalf("the block carries Mail without the confirmation: %s", without)
	}
	with := configOutput(t, "--host", "generic", "--preset", "read-only", "--email", "owner@example.invalid", "--mail-address", "mail@example.invalid")
	for _, want := range []string{`"ICLOUD_MAIL_ADDRESS": "mail@example.invalid"`, "mail.read", `"ICLOUD_MCP_ENABLE_MAIL": "true"`} {
		if !strings.Contains(with, want) {
			t.Fatalf("the block omits %s: %s", want, with)
		}
	}
}

// configOutput runs the config command and returns its standard output.
func configOutput(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runConfigCommand(append(args, "--command", "/usr/local/bin/icloud-mcp"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	return stdout.String()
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

// TestConfigCommandWritesTheCopilotUserFile follows the documented VS Code
// destination: the Copilot configuration under COPILOT_HOME.
func TestConfigCommandWritesTheCopilotUserFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COPILOT_HOME", filepath.Join(home, "copilot"))
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "vscode", "--preset", "read-only", "--email", "owner@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--write",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	path := filepath.Join(home, "copilot", "mcp-config.json")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		McpServers map[string]struct {
			Type    string            `json:"type"`
			Command string            `json:"command"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(content, &document); err != nil {
		t.Fatalf("the written file does not parse: %v", err)
	}
	entry, ok := document.McpServers["icloud"]
	if !ok {
		t.Fatal("the written file has no icloud entry")
	}
	if entry.Type != "stdio" {
		t.Fatalf("type = %q, want stdio", entry.Type)
	}
	if entry.Command != "/usr/local/bin/icloud-mcp" {
		t.Fatalf("command = %q", entry.Command)
	}
	if entry.Env["ICLOUD_EMAIL"] != "owner@example.invalid" {
		t.Fatal("the environment of the entry is missing")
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

// TestConfigCommandNotesTheMailAddressCopy covers #389: the full preset without
// --mail-address copies the Apple Account email into the Mail address. One
// note on stderr says so without the address, and the block does not change.
func TestConfigCommandNotesTheMailAddressCopy(t *testing.T) {
	run := func(extra ...string) (string, string) {
		t.Helper()
		args := append([]string{
			"--host", "generic", "--preset", "full", "--email", "owner@example.invalid",
			"--smtp-allowed-recipients", "recipient@example.invalid",
			"--credential-source", "keychain", "--command", "/usr/local/bin/icloud-mcp",
		}, extra...)
		var stdout, stderr bytes.Buffer
		if code := runConfigCommand(args, &stdout, &stderr); code != 0 {
			t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
		}
		return stdout.String(), stderr.String()
	}
	copied, note := run()
	explicit, quiet := run("--mail-address", "owner@example.invalid")
	const want = "Mail address set to the Apple Account email. Use --mail-address if your iCloud Mail address differs.\n"
	if note != want {
		t.Fatalf("stderr = %q, want the one note %q", note, want)
	}
	if strings.Contains(note, "owner") || strings.Contains(note, "@example") {
		t.Fatalf("the note prints the address: %q", note)
	}
	if quiet != "" {
		t.Fatalf("an explicit --mail-address printed a note: %q", quiet)
	}
	if copied != explicit {
		t.Fatalf("the note changed the printed block:\n%s\n---\n%s", copied, explicit)
	}
	var stdout, stderr bytes.Buffer
	if code := runConfigCommand([]string{
		"--host", "generic", "--preset", "read-only", "--email", "owner@example.invalid",
		"--credential-source", "keychain", "--command", "/usr/local/bin/icloud-mcp",
	}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("the read-only preset without Mail printed a note: code=%d %q", code, stderr.String())
	}
}

// TestConfigCommandFullOutputStaysPinned pins the exact output of config
// --preset full without --mail-address at 9282f53. The interactive Mail
// question of setup does not reach config: it still copies the Apple Account
// email and prints the one note on stderr. The config command reads the
// platform of the build, so the test accepts the two pinned forms and checks
// both forms against the generator with an injected platform.
func TestConfigCommandFullOutputStaysPinned(t *testing.T) {
	const head = `{
  "mcpServers": {
    "icloud": {
      "command": "/usr/local/bin/icloud-mcp",
      "args": [],
      "env": {
        "ICLOUD_EMAIL": "owner@example.invalid",
        "ICLOUD_MAIL_ADDRESS": "owner@example.invalid",
        "ICLOUD_MCP_CREDENTIAL_SOURCE": "keychain",
        "ICLOUD_MCP_DRAFTS_MAILBOX": "Drafts",
        "ICLOUD_MCP_ENABLE_CONTACTS": "true",
`
	const tokens = "calendar.read,calendar.write,calendar.delete,calendar.schedule,calendar.collections,calendar.collections.delete,contacts.read,contacts.write,contacts.delete,mail.read,mail.mutate,mail.trash,mail.send,mail.archive,mail.attachments.read,mail.attachments.send,mail.drafts,mail.mailboxes.write,mail.mailboxes.delete"
	const tail = `        "ICLOUD_MCP_READ_ONLY": "false",
        "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS": "recipient@example.invalid"
      }
    }
  }
}
`
	other := head +
		`        "ICLOUD_MCP_ENABLE_MAIL": "true",` + "\n" +
		`        "ICLOUD_MCP_PERMISSIONS": "` + tokens + `",` + "\n" + tail
	darwin := head +
		`        "ICLOUD_MCP_ENABLE_DRIVE": "true",` + "\n" +
		`        "ICLOUD_MCP_ENABLE_MAIL": "true",` + "\n" +
		`        "ICLOUD_MCP_ENABLE_PHOTOS": "true",` + "\n" +
		`        "ICLOUD_MCP_ENABLE_REMINDERS": "true",` + "\n" +
		`        "ICLOUD_MCP_PERMISSIONS": "` + tokens +
		`,reminders.read,reminders.write,reminders.delete,reminders.lists,reminders.lists.delete,drive.read,drive.write,drive.delete,photos.read,photos.write",` + "\n" + tail
	for goos, want := range map[string]string{"linux": other, "darwin": darwin} {
		generated, err := onboard.Generate(onboard.GenerateOptions{
			HostName: "generic", PresetName: "full", AppleID: "owner@example.invalid",
			CredentialSource: "keychain", AllowedRecipients: "recipient@example.invalid",
			Command: "/usr/local/bin/icloud-mcp", Goos: goos,
		})
		if err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		if generated.Block != want {
			t.Fatalf("%s: the block changed:\n%s\n--- want\n%s", goos, generated.Block, want)
		}
	}

	var stdout, stderr bytes.Buffer
	if code := runConfigCommand([]string{
		"--host", "generic", "--preset", "full", "--email", "owner@example.invalid",
		"--smtp-allowed-recipients", "recipient@example.invalid",
		"--credential-source", "keychain", "--command", "/usr/local/bin/icloud-mcp",
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	const after = "\nPortable mcpServers object for a host without a documented file location.\n" +
		"\nNo documented file location for Any stdio host. Paste the block.\n"
	if got := stdout.String(); got != other+after && got != darwin+after {
		t.Fatalf("stdout changed:\n%s", got)
	}
	if stderr.String() != onboard.MailAddressCopyNote+"\n" {
		t.Fatalf("stderr = %q, want the copy note only", stderr.String())
	}
}
