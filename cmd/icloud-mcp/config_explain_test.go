package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// explainBaseOptions returns the deterministic inputs of the golden runs. The
// credential source is explicit, so no host store is probed, and the Mail
// address is explicit, so no copy note reaches stderr.
func explainBaseOptions(preset string) onboard.GenerateOptions {
	return onboard.GenerateOptions{
		HostName:          "generic",
		PresetName:        preset,
		AppleID:           "owner@example.invalid",
		MailAddress:       "mail@example.invalid",
		CredentialSource:  "keychain",
		AllowedRecipients: "friend@example.invalid",
		Command:           "/usr/local/bin/icloud-mcp",
	}
}

// explainCustomOptions returns the representative custom preset of the golden
// runs: Calendar writes, Mail send with its recipient policy, and one macOS
// helper domain.
func explainCustomOptions() onboard.GenerateOptions {
	options := explainBaseOptions(onboard.CustomPresetName)
	options.CustomTokens = "calendar.read,calendar.write,mail.read,mail.send,reminders.read"
	return options
}

// runExplain generates one configuration on the injected platform and runs the
// explain preflight on it.
func runExplain(t *testing.T, options onboard.GenerateOptions, goos string) string {
	t.Helper()
	options.Goos = goos
	generated, err := onboard.Generate(options)
	if err != nil {
		t.Fatalf("generate on %s: %v", goos, err)
	}
	var stdout, stderr bytes.Buffer
	if code := runConfigExplain(generated, goos, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d on %s, stderr = %s", code, goos, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q on %s", stderr.String(), goos)
	}
	return stdout.String()
}

// TestConfigExplainGolden pins the exact explain output of every shipped
// preset and one custom preset, on macOS and on Linux with an injected
// platform. Set ICLOUD_MCP_UPDATE_GOLDEN=1 to record the files.
func TestConfigExplainGolden(t *testing.T) {
	cases := []struct {
		name    string
		options onboard.GenerateOptions
	}{
		{name: "read-only", options: explainBaseOptions("read-only")},
		{name: "assistant", options: explainBaseOptions("assistant")},
		{name: "full", options: explainBaseOptions("full")},
		{name: "custom", options: explainCustomOptions()},
	}
	for _, tc := range cases {
		for _, goos := range []string{"darwin", "linux"} {
			t.Run(tc.name+"-"+goos, func(t *testing.T) {
				got := runExplain(t, tc.options, goos)
				path := filepath.Join("testdata", "explain", tc.name+"-"+goos+".txt")
				if os.Getenv("ICLOUD_MCP_UPDATE_GOLDEN") == "1" {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
						t.Fatal(err)
					}
					return
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read golden %s: %v", path, err)
				}
				if got != string(want) {
					t.Errorf("%s on %s differs from the golden file:\n%s\n--- want\n%s", tc.name, goos, got, want)
				}
			})
		}
	}
}

// TestConfigExplainRefusesWrite proves that --explain with --write is a usage
// error that touches no host file.
func TestConfigExplainRefusesWrite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "zed", "--preset", "full", "--email", "owner@example.invalid",
		"--smtp-allowed-recipients", "friend@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--explain", "--write",
	}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit = %d, want 2; stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--explain refuses --write") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q", stdout.String())
	}
	assertEmptyDir(t, home)
}

// TestConfigExplainWritesNoFile runs the preflight for a host with a
// documented file and proves that no file appears anywhere under HOME.
func TestConfigExplainWritesNoFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "zed", "--preset", "assistant", "--email", "owner@example.invalid",
		"--mail-address", "mail@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--explain",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "tools-list-bytes:") {
		t.Fatalf("stdout omits the byte count: %s", stdout.String())
	}
	assertEmptyDir(t, home)
}

// assertEmptyDir fails when one file exists under dir.
func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			t.Errorf("the preflight wrote %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// trapTransport is an http.RoundTripper that records every attempt.
type trapTransport struct{ calls *int }

func (t trapTransport) RoundTrip(*http.Request) (*http.Response, error) {
	*t.calls = *t.calls + 1
	return nil, errors.New("the explain preflight must not perform network access")
}

// TestConfigExplainPerformsNoNetwork proves that the preflight makes no HTTP
// request through the default transport, with every domain enabled at once.
// A raw dial does not pass here: the stub services panic on any call.
func TestConfigExplainPerformsNoNetwork(t *testing.T) {
	calls := 0
	previous := http.DefaultTransport
	http.DefaultTransport = trapTransport{calls: &calls}
	t.Cleanup(func() { http.DefaultTransport = previous })
	home := t.TempDir()
	t.Setenv("HOME", home)
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "generic", "--preset", "full", "--email", "owner@example.invalid",
		"--mail-address", "mail@example.invalid",
		"--smtp-allowed-recipients", "friend@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--explain",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if calls != 0 {
		t.Fatalf("the preflight made %d HTTP requests", calls)
	}
	assertEmptyDir(t, home)
}

// TestConfigExplainPrintsNoSecret proves that the output carries no account
// identity, no recipient address, no credential path, and no placeholder
// secret.
func TestConfigExplainPrintsNoSecret(t *testing.T) {
	out := runExplain(t, explainCustomOptions(), "darwin")
	for _, forbidden := range []string{
		"@", "owner", "mail@example", "friend@example", "setup-validation-secret",
		"keychain", "/usr/local/bin",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("the output contains %q:\n%s", forbidden, out)
		}
	}
}

// TestConfigExplainInvalidConfiguration proves that an invalid configuration
// exits nonzero with the loader reason and prints no explanation.
func TestConfigExplainInvalidConfiguration(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "missing permission dependency",
			args: []string{"--preset", "custom", "--permissions", "mail.attachments.read"},
			want: "requires mail.read for mail.attachments.read",
		},
		{
			name: "invalid resource scopes",
			args: []string{"--preset", "custom", "--permissions", "calendar.read", "--resource-scopes", "bogus=x"},
			want: "invalid ICLOUD_MCP_RESOURCE_SCOPES",
		},
		{
			name: "unknown capability token",
			args: []string{"--preset", "custom", "--permissions", "calendar.fly"},
			want: "unknown capability",
		},
		{
			name: "unknown preset",
			args: []string{"--preset", "everything"},
			want: "unknown preset",
		},
		{
			name: "mail send without recipients",
			args: []string{"--preset", "custom", "--permissions", "mail.read,mail.send"},
			want: "mail.send needs exact allowed recipients",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			args := append([]string{
				"--host", "generic", "--email", "owner@example.invalid",
				"--command", "/usr/local/bin/icloud-mcp", "--explain",
			}, tc.args...)
			var stdout, stderr bytes.Buffer
			if code := runConfigCommand(args, &stdout, &stderr); code == 0 {
				t.Fatalf("exit = 0, want nonzero; stdout = %s", stdout.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), tc.want)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q", stdout.String())
			}
		})
	}
}

// explainField reads one "key: value" line of the explain output.
func explainField(t *testing.T, out, key string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, key+": ") {
			return strings.TrimPrefix(line, key+": ")
		}
	}
	t.Fatalf("the output has no %q line:\n%s", key, out)
	return ""
}

// explainToolNames reads the indented tool-names section.
func explainToolNames(t *testing.T, out string) []string {
	t.Helper()
	index := strings.Index(out, "tool-names:\n")
	if index < 0 {
		t.Fatalf("the output has no tool-names section:\n%s", out)
	}
	var names []string
	for _, line := range strings.Split(out[index+len("tool-names:\n"):], "\n") {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "  ") {
			break
		}
		names = append(names, strings.TrimPrefix(line, "  "))
	}
	return names
}

// testExplainCalendarService etc. satisfy the registration checks of the
// independent measurement server. Any call panics, and the measurement never
// invokes a handler.
type testExplainCalendarService struct{ icloud.Service }
type testExplainContactsService struct{ contacts.Service }
type testExplainMailService struct {
	maildomain.Service
	maildomain.AttachmentService
}
type testExplainRemindersService struct{ mcptools.RemindersService }
type testExplainDriveService struct{ mcptools.DriveService }
type testExplainPhotosService struct{ mcptools.PhotosService }

// TestConfigExplainReportsRealPlan proves that the reported tool names, count,
// and byte size come from the real capability plan and the real tools/list
// serialization, not from a second list written by hand.
func TestConfigExplainReportsRealPlan(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			options := explainCustomOptions()
			options.Goos = goos
			generated, err := onboard.Generate(options)
			if err != nil {
				t.Fatal(err)
			}
			out := runExplain(t, options, goos)

			// The independent plan, loaded from the same generated environment.
			cfg, err := onboard.LoadEnvironment(generated.Env)
			if err != nil {
				t.Fatal(err)
			}
			plan := mcptools.NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities())

			// The independent measurement, on a server the test builds through
			// the production construction.
			red := security.NewRedactor("explain-test-secret")
			s := newMCPServer(red, plan)
			mcptools.RegisterUnified(s, mcptools.Deps{
				Service:          testExplainCalendarService{},
				ContactsService:  testExplainContactsService{},
				MailService:      testExplainMailService{},
				RemindersService: testExplainRemindersService{},
				DriveService:     testExplainDriveService{},
				PhotosService:    testExplainPhotosService{},
				Audit:            security.NewAuditLogger(io.Discard),
				Redactor:         red,
				DefaultLocation:  cfg.DefaultLocation,
				ResourceScopes:   cfg.ResourceScopes,
			}, plan)
			response, err := json.Marshal(s.HandleMessage(context.Background(),
				[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)))
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Result struct {
					Tools []json.RawMessage `json:"tools"`
				} `json:"result"`
			}
			if err := json.Unmarshal(response, &decoded); err != nil {
				t.Fatal(err)
			}
			measured := 0
			var measuredNames []string
			for _, encoded := range decoded.Result.Tools {
				measured += len(encoded)
				var named struct {
					Name string `json:"name"`
				}
				if err := json.Unmarshal(encoded, &named); err != nil {
					t.Fatal(err)
				}
				measuredNames = append(measuredNames, named.Name)
			}
			sort.Strings(measuredNames)

			if got := explainField(t, out, "tools"); got != strconv.Itoa(plan.ToolCount()) {
				t.Errorf("tools = %s, want %d", got, plan.ToolCount())
			}
			if got := explainField(t, out, "tools-list-bytes"); got != strconv.Itoa(measured) {
				t.Errorf("tools-list-bytes = %s, want the measured %d", got, measured)
			}
			names := explainToolNames(t, out)
			if !equalStrings(names, plan.RegisteredTools()) {
				t.Errorf("tool-names differ from the plan manifest:\n%v\nwant\n%v", names, plan.RegisteredTools())
			}
			if !equalStrings(names, measuredNames) {
				t.Errorf("tool-names differ from the serialized tools/list:\n%v\nwant\n%v", names, measuredNames)
			}
		})
	}
}

// equalStrings reports whether two sorted string slices are equal.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestConfigExplainEffectsAndDependencies pins the effects line and the
// dependency explanation of representative custom presets.
func TestConfigExplainEffectsAndDependencies(t *testing.T) {
	cases := []struct {
		name         string
		tokens       string
		effects      string
		dependencies string
		mailSend     string
	}{
		{
			name:         "read-only preset",
			tokens:       "",
			effects:      "create=no update=no delete=no send=no",
			dependencies: "reply_message not registered (mail.read without mail.send)",
			mailSend:     "not granted",
		},
		{
			name:         "mail mutate without send",
			tokens:       "mail.read,mail.mutate",
			effects:      "create=no update=yes delete=no send=no",
			dependencies: "reply_message not registered (mail.read without mail.send)",
			mailSend:     "not granted",
		},
		{
			name:         "mail send with read",
			tokens:       "mail.read,mail.send",
			effects:      "create=no update=no delete=no send=yes",
			dependencies: "reply_message implied by mail.read + mail.send",
			mailSend:     "recipient policy set to exact addresses (1 configured, values not shown)",
		},
		{
			name:         "mail send without read",
			tokens:       "mail.send",
			effects:      "create=no update=no delete=no send=yes",
			dependencies: "reply_message not registered (mail.send without mail.read)",
			mailSend:     "recipient policy set to exact addresses (1 configured, values not shown)",
		},
		{
			name:         "calendar write",
			tokens:       "calendar.read,calendar.write,calendar.delete",
			effects:      "create=yes update=yes delete=yes send=no",
			dependencies: "none",
			mailSend:     "not granted",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			options := explainBaseOptions(onboard.CustomPresetName)
			if tc.tokens == "" {
				options = explainBaseOptions("read-only")
			} else {
				options.CustomTokens = tc.tokens
			}
			out := runExplain(t, options, "darwin")
			if got := explainField(t, out, "effects"); got != tc.effects {
				t.Errorf("effects = %q, want %q", got, tc.effects)
			}
			if got := explainField(t, out, "dependencies"); got != tc.dependencies {
				t.Errorf("dependencies = %q, want %q", got, tc.dependencies)
			}
			if got := explainField(t, out, "mail-send"); got != tc.mailSend {
				t.Errorf("mail-send = %q, want %q", got, tc.mailSend)
			}
		})
	}
}

// TestConfigExplainEffectsOfEachToken grants one effect token at a time, with
// the read token it needs, so that no other domain can hide a missing group.
func TestConfigExplainEffectsOfEachToken(t *testing.T) {
	cases := []struct{ tokens, effects string }{
		{"calendar.read,calendar.write", "create=yes update=yes delete=no send=no"},
		{"calendar.read,calendar.collections", "create=yes update=yes delete=no send=no"},
		{"contacts.read,contacts.write", "create=yes update=yes delete=no send=no"},
		{"contacts.read,contacts.write,contacts.delete", "create=yes update=yes delete=yes send=no"},
		{"mail.read,mail.drafts", "create=yes update=no delete=no send=no"},
		{"mail.read,mail.trash", "create=no update=no delete=yes send=no"},
		{"mail.read,mail.mailboxes.write", "create=yes update=yes delete=no send=no"},
		{"reminders.read,reminders.write", "create=yes update=yes delete=no send=no"},
		{"reminders.read,reminders.lists", "create=yes update=yes delete=no send=no"},
		{"drive.read,drive.write", "create=yes update=yes delete=no send=no"},
		{"photos.read,photos.write", "create=yes update=yes delete=no send=no"},
		{"calendar.read,calendar.collections,calendar.collections.delete", "create=yes update=yes delete=yes send=no"},
		{"mail.read,mail.mailboxes.write,mail.mailboxes.delete", "create=yes update=yes delete=yes send=no"},
		{"reminders.read,reminders.write,reminders.delete", "create=yes update=yes delete=yes send=no"},
		{"reminders.read,reminders.lists,reminders.lists.delete", "create=yes update=yes delete=yes send=no"},
		{"drive.read,drive.write,drive.delete", "create=yes update=yes delete=yes send=no"},
	}
	for _, tc := range cases {
		t.Run(tc.tokens, func(t *testing.T) {
			options := explainBaseOptions(onboard.CustomPresetName)
			options.CustomTokens = tc.tokens
			if got := explainField(t, runExplain(t, options, "darwin"), "effects"); got != tc.effects {
				t.Errorf("effects = %q, want %q", got, tc.effects)
			}
		})
	}
}

// TestConfigExplainPlatformWarnings pins the platform warnings of the shipped
// presets and of a custom preset that names a macOS helper domain.
func TestConfigExplainPlatformWarnings(t *testing.T) {
	t.Run("assistant on linux warns about the dropped macOS tokens", func(t *testing.T) {
		out := runExplain(t, explainBaseOptions("assistant"), "linux")
		for _, domain := range []string{"reminders", "drive", "photos"} {
			want := domain + ": macOS-only tokens are not granted on linux"
			if !strings.Contains(out, want) {
				t.Errorf("the output omits %q:\n%s", want, out)
			}
		}
	})
	t.Run("assistant on darwin warns about nothing", func(t *testing.T) {
		out := runExplain(t, explainBaseOptions("assistant"), "darwin")
		if got := explainField(t, out, "platform-warnings"); got != "none" {
			t.Errorf("platform-warnings = %q, want none", got)
		}
	})
	t.Run("custom helper token on linux warns about the helper", func(t *testing.T) {
		options := explainBaseOptions(onboard.CustomPresetName)
		options.CustomTokens = "calendar.read,reminders.read"
		out := runExplain(t, options, "linux")
		want := "reminders: granted on linux, but the signed macOS helper cannot run on this platform"
		if !strings.Contains(out, want) {
			t.Errorf("the output omits %q:\n%s", want, out)
		}
		if strings.Contains(out, "macOS-only tokens are not granted") {
			t.Errorf("a custom token is not a dropped macOS token:\n%s", out)
		}
	})
	t.Run("custom helper token on darwin warns about nothing", func(t *testing.T) {
		options := explainBaseOptions(onboard.CustomPresetName)
		options.CustomTokens = "calendar.read,reminders.read"
		out := runExplain(t, options, "darwin")
		if got := explainField(t, out, "platform-warnings"); got != "none" {
			t.Errorf("platform-warnings = %q, want none", got)
		}
	})
}

// TestConfigExplainResourceScopes pins the scopes line of a configuration that
// names scopes, without printing the scope values.
func TestConfigExplainResourceScopes(t *testing.T) {
	options := explainBaseOptions(onboard.CustomPresetName)
	options.CustomTokens = "calendar.read,calendar.write"
	generated, err := onboard.Generate(options)
	if err != nil {
		t.Fatal(err)
	}
	generated, err = onboard.WithVariable(generated, onboard.Variable{
		Name: "ICLOUD_MCP_RESOURCE_SCOPES", Value: "calendar.read=/work,/personal;calendar.write=*",
	})
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runConfigExplain(generated, "darwin", &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	want := "resource-scopes: calendar.read=2, calendar.write=all"
	if !strings.Contains(out, want) {
		t.Errorf("the output omits %q:\n%s", want, out)
	}
	for _, forbidden := range []string{"/work", "/personal"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("the output prints the scope value %q:\n%s", forbidden, out)
		}
	}
}

// TestConfigExplainEndToEnd runs the config command with --explain on the host
// platform and checks the wiring of the flag.
func TestConfigExplainEndToEnd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := runConfigCommand([]string{
		"--host", "generic", "--preset", "assistant", "--email", "owner@example.invalid",
		"--mail-address", "mail@example.invalid",
		"--command", "/usr/local/bin/icloud-mcp", "--explain",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{
		"preset: assistant",
		"platform: " + runtime.GOOS,
		"tools-list-bytes:",
		"tool-names:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output omits %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "mcpServers") {
		t.Errorf("--explain printed the host block:\n%s", out)
	}
}

// TestConfigExplainHelpListsTheFlag pins the CLI help of the config command.
func TestConfigExplainHelpListsTheFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runConfigCommand([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"--explain", "--resource-scopes"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("the usage omits %q:\n%s", want, stderr.String())
		}
	}
}
