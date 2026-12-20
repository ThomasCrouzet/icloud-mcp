package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

const startupTestInput = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"startup-notices","version":"test"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
`

// startWithEnvironment loads a configuration from env through the production
// loader, starts the server on one tools/list exchange, and returns the
// tools/list output and the stderr log lines.
func startWithEnvironment(t *testing.T, env map[string]string) (string, []string) {
	t.Helper()
	cfg, err := config.LoadFrom(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	var mail maildomain.Service
	if cfg.EnableMail {
		mail, err = maildomain.NewService(maildomain.Config{
			Address: cfg.MailAddress, Password: cfg.MailPassword,
		}, func(context.Context) (net.Conn, error) {
			return nil, errors.New("test dialer must not run")
		}, nil, cfg.EffectiveMailWrite(), cfg.EffectiveMailSend())
		if err != nil {
			t.Fatal(err)
		}
	}
	var calendar *icloud.Client
	if set := cfg.Capabilities(); set.CalendarRead || set.CalendarWrite {
		calendar = icloud.NewClient(&countingFailDoer{}, security.ICloudBaseURL, security.IsICloudHost)
	}
	var output bytes.Buffer
	stderr := captureStderr(t, func() {
		if err := runServer(cfg, security.AuditFormatJSON, "", calendar, nil, mail, strings.NewReader(startupTestInput), &output); err != nil {
			t.Errorf("runServer: %v", err)
		}
	})
	return output.String(), strings.Split(strings.TrimSpace(stderr), "\n")
}

// captureStderr runs fn with os.Stderr replaced by a pipe and returns what fn
// wrote there. The tests of this package do not run in parallel.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = writer
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(reader)
		done <- string(data)
	}()
	func() {
		defer func() { os.Stderr = original }()
		fn()
	}()
	_ = writer.Close()
	text := <-done
	_ = reader.Close()
	return text
}

func linesContaining(lines []string, fragment string) []string {
	var found []string
	for _, line := range lines {
		if strings.Contains(line, fragment) {
			found = append(found, line)
		}
	}
	return found
}

func mailOnlyEnvironment() map[string]string {
	return map[string]string{
		"ICLOUD_MCP_ENABLE_MAIL": "true",
		"ICLOUD_MAIL_ADDRESS":    "mailbox@example.com",
		"ICLOUD_MAIL_PASSWORD":   "mail-app-password",
		"ICLOUD_MCP_PERMISSIONS": "mail.read",
		"ICLOUD_MCP_DEFAULT_TZ":  "Europe/Paris",
	}
}

// TestStartupWarnsOnceForDeprecatedMailGates covers #376: either deprecated
// Mail gate, with any value, logs one warning that names the variables and no
// value, and grants nothing.
func TestStartupWarnsOnceForDeprecatedMailGates(t *testing.T) {
	cases := map[string]map[string]string{
		"send true":  {"ICLOUD_MCP_ENABLE_MAIL_SEND": "true"},
		"write true": {"ICLOUD_MCP_ENABLE_MAIL_WRITE": "true"},
		"both false": {"ICLOUD_MCP_ENABLE_MAIL_WRITE": "false", "ICLOUD_MCP_ENABLE_MAIL_SEND": "false"},
		"both set":   {"ICLOUD_MCP_ENABLE_MAIL_WRITE": "1", "ICLOUD_MCP_ENABLE_MAIL_SEND": "true"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			env := mailOnlyEnvironment()
			for key, value := range extra {
				env[key] = value
			}
			body, lines := startWithEnvironment(t, env)
			warnings := linesContaining(lines, "deprecated")
			if len(warnings) != 1 {
				t.Fatalf("deprecation warnings = %d, want 1:\n%s", len(warnings), strings.Join(lines, "\n"))
			}
			warning := warnings[0]
			for key, value := range extra {
				if !strings.Contains(warning, key) {
					t.Errorf("warning does not name %s: %s", key, warning)
				}
				if strings.Contains(warning, key+"="+value) || strings.Contains(warning, `"`+value+`"`) {
					t.Errorf("warning prints the value of %s: %s", key, warning)
				}
			}
			for _, secret := range []string{"mailbox@example.com", "mail-app-password", "mailbox"} {
				if strings.Contains(warning, secret) {
					t.Errorf("warning contains an account value: %s", warning)
				}
			}
			if strings.Contains(body, "send_message") || strings.Contains(body, "move_message") {
				t.Fatalf("a deprecated gate granted an effect tool:\n%s", body)
			}
		})
	}
}

func TestStartupWithoutDeprecatedMailGatesLogsNoDeprecation(t *testing.T) {
	_, lines := startWithEnvironment(t, mailOnlyEnvironment())
	if warnings := linesContaining(lines, "deprecated"); len(warnings) != 0 {
		t.Fatalf("unexpected deprecation warning:\n%s", strings.Join(warnings, "\n"))
	}
}

// TestStartupMailSendGateWithoutPermissionsStarts covers #376: the inert
// ICLOUD_MCP_ENABLE_MAIL_SEND=true no longer requires a recipient policy, and
// it registers no send tool.
func TestStartupMailSendGateWithoutPermissionsStarts(t *testing.T) {
	env := map[string]string{
		"ICLOUD_EMAIL":                "calendar@example.com",
		"ICLOUD_PASSWORD":             "calendar-app-password",
		"ICLOUD_MCP_ENABLE_MAIL":      "true",
		"ICLOUD_MCP_ENABLE_MAIL_SEND": "true",
		"ICLOUD_MAIL_ADDRESS":         "mailbox@example.com",
		"ICLOUD_MAIL_PASSWORD":        "mail-app-password",
		"ICLOUD_MCP_DEFAULT_TZ":       "Europe/Paris",
	}
	body, _ := startWithEnvironment(t, env)
	if !strings.Contains(body, "list_mailboxes") {
		t.Fatalf("Mail reads are missing:\n%s", body)
	}
	for _, tool := range []string{"send_message", "reply_message", "forward_message"} {
		if strings.Contains(body, `"`+tool+`"`) {
			t.Fatalf("%s registered without a mail.send permission:\n%s", tool, body)
		}
	}
}

// withStartupGOOS runs the server start as if the process ran on goos.
func withStartupGOOS(t *testing.T, goos string) {
	t.Helper()
	original := startupGOOS
	startupGOOS = goos
	t.Cleanup(func() { startupGOOS = original })
}

// TestStartupWarnsOnceForMacOnlyGrantsOffMacOS covers #387: a grant of a
// Mac-only domain on another platform logs one warning that names the domains
// and no identity, path, or secret. The tools stay in tools/list.
func TestStartupWarnsOnceForMacOnlyGrantsOffMacOS(t *testing.T) {
	cases := []struct {
		name        string
		env         map[string]string
		domains     []string
		tool        string
		reminders   bool
		notGranted  []string
		mailAccount bool
	}{
		{
			name:    "reminders",
			env:     map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_PERMISSIONS": "reminders.read"},
			domains: []string{"reminders"}, tool: "list_reminder_lists", reminders: true,
			notGranted: []string{"drive", "photos"},
		},
		{
			name:    "drive",
			env:     map[string]string{"ICLOUD_MCP_ENABLE_DRIVE": "true", "ICLOUD_MCP_PERMISSIONS": "drive.read"},
			domains: []string{"drive"}, notGranted: []string{"reminders", "photos"},
		},
		{
			name: "all three with mail",
			env: map[string]string{
				"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_ENABLE_DRIVE": "true", "ICLOUD_MCP_ENABLE_PHOTOS": "true",
				"ICLOUD_MCP_ENABLE_MAIL": "true", "ICLOUD_MAIL_ADDRESS": "mailbox@example.com", "ICLOUD_MAIL_PASSWORD": "mail-app-password",
				"ICLOUD_MCP_PERMISSIONS": "mail.read,reminders.read,drive.read,photos.read",
				"ICLOUD_MCP_HELPER":      "/Applications/Private Path/IcloudMcpHelper.app",
			},
			domains: []string{"reminders", "drive", "photos"}, reminders: true, mailAccount: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withStartupGOOS(t, "linux")
			tc.env["ICLOUD_MCP_DEFAULT_TZ"] = "Europe/Paris"
			body, lines := startWithEnvironment(t, tc.env)
			warnings := linesContaining(lines, "macOS only")
			if len(warnings) != 1 {
				t.Fatalf("Mac-only warnings = %d, want 1:\n%s", len(warnings), strings.Join(lines, "\n"))
			}
			warning := warnings[0]
			for _, domain := range tc.domains {
				if !strings.Contains(warning, `"`+domain+`"`) {
					t.Errorf("warning does not name %s: %s", domain, warning)
				}
			}
			for _, domain := range tc.notGranted {
				if strings.Contains(warning, `"`+domain+`"`) {
					t.Errorf("warning names the ungranted domain %s: %s", domain, warning)
				}
			}
			for _, private := range []string{"mailbox", "mail-app-password", "Private Path", "/Applications", "@"} {
				if strings.Contains(warning, private) {
					t.Errorf("warning contains an identity, path, or secret: %s", warning)
				}
			}
			if tc.tool != "" && !strings.Contains(body, `"`+tc.tool+`"`) {
				t.Errorf("%s left tools/list; the tools stay off macOS", tc.tool)
			}
			started := linesContaining(lines, `"server started"`)
			if len(started) != 1 || !strings.Contains(started[0], fmt.Sprintf(`"remindersEnabled":%t`, tc.reminders)) {
				t.Errorf("server started line lacks remindersEnabled=%t: %v", tc.reminders, started)
			}
		})
	}
}

// TestStartupWithoutMacOnlyGrantLogsNoPlatformWarning covers #387: no grant of
// a Mac-only domain, or a start on macOS, logs no platform warning.
func TestStartupWithoutMacOnlyGrantLogsNoPlatformWarning(t *testing.T) {
	t.Run("linux without grant", func(t *testing.T) {
		withStartupGOOS(t, "linux")
		_, lines := startWithEnvironment(t, mailOnlyEnvironment())
		if warnings := linesContaining(lines, "macOS only"); len(warnings) != 0 {
			t.Fatalf("unexpected platform warning:\n%s", strings.Join(warnings, "\n"))
		}
		if len(lines) != 1 || !strings.Contains(lines[0], `"server started"`) {
			t.Fatalf("a start without a Mac-only grant logged a new line:\n%s", strings.Join(lines, "\n"))
		}
	})
	t.Run("darwin with grant", func(t *testing.T) {
		withStartupGOOS(t, "darwin")
		_, lines := startWithEnvironment(t, map[string]string{
			"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_PERMISSIONS": "reminders.read", "ICLOUD_MCP_DEFAULT_TZ": "Europe/Paris",
		})
		if warnings := linesContaining(lines, "macOS only"); len(warnings) != 0 {
			t.Fatalf("unexpected platform warning on macOS:\n%s", strings.Join(warnings, "\n"))
		}
	})
}
