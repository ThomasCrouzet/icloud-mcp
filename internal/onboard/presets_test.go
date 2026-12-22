package onboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// profileDirectory holds the shipped host profiles.
const profileDirectory = "../../examples/profiles"

// installPathPage states the command path that each shipped profile assumes.
const installPathPage = profileDirectory + "/README.md"

// releaseBinaryCommand is the Homebrew cask link. Only a binary from the
// release pipeline can start the signed helper app, so a profile that enables
// a helper domain must point here.
const releaseBinaryCommand = "/opt/homebrew/bin/icloud-mcp"

// profileCommand reads the command path of one shipped profile.
func profileCommand(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(profileDirectory, name+".json"))
	if err != nil {
		t.Fatalf("read the shipped profile: %v", err)
	}
	var profile struct {
		Servers map[string]struct {
			Command string `json:"command"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		t.Fatalf("parse the shipped profile: %v", err)
	}
	entry, ok := profile.Servers["icloud"]
	if !ok {
		t.Fatal("the profile has no icloud entry")
	}
	return entry.Command
}

// TestShippedHelperProfilesUseTheReleaseBinary keeps the copy-paste path of the
// macOS domains usable: a profile that enables Reminders, Drive or Photos must
// name the binary that the helper accepts.
func TestShippedHelperProfilesUseTheReleaseBinary(t *testing.T) {
	for _, preset := range Presets() {
		if !preset.Reminders && !preset.Drive && !preset.Photos && !preset.Maps {
			continue
		}
		t.Run(preset.Name, func(t *testing.T) {
			if command := profileCommand(t, preset.Name); command != releaseBinaryCommand {
				t.Fatalf("profile %s command = %q, want %q, because only the signed release binary starts the helper", preset.Name, command, releaseBinaryCommand)
			}
		})
	}
}

// TestEveryShippedProfileStatesItsInstallPath keeps every profile file and the
// page that names its install path in step.
func TestEveryShippedProfileStatesItsInstallPath(t *testing.T) {
	page, err := os.ReadFile(installPathPage)
	if err != nil {
		t.Fatalf("read the install path page: %v", err)
	}
	stated := make(map[string]string)
	for _, line := range strings.Split(string(page), "\n") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		name, _, found := strings.Cut(strings.TrimPrefix(strings.TrimSpace(cells[0]), "["), "]")
		if !found || !strings.HasSuffix(name, ".json") {
			continue
		}
		stated[name] = strings.Trim(strings.TrimSpace(cells[1]), "`")
	}
	entries, err := os.ReadDir(profileDirectory)
	if err != nil {
		t.Fatalf("list the shipped profiles: %v", err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		command, ok := stated[entry.Name()]
		if !ok {
			t.Fatalf("%s states no install path for %s", installPathPage, entry.Name())
		}
		if want := profileCommand(t, strings.TrimSuffix(entry.Name(), ".json")); command != want {
			t.Fatalf("%s states the install path %q for %s, but the profile uses %q", installPathPage, command, entry.Name(), want)
		}
	}
}

// tokenCase matches one accepted capability token in the permission parser.
var tokenCase = regexp.MustCompile(`case "([a-z][a-z.]+)":`)

// parserTokens reads the accepted capability tokens from the server source, so
// a new token cannot reach the server without a preset decision.
func parserTokens(t *testing.T) map[string]struct{} {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("..", "config", "config.go"))
	if err != nil {
		t.Fatalf("read the configuration source: %v", err)
	}
	text := string(source)
	start := strings.Index(text, "func ParsePermissions(")
	end := strings.Index(text, "func (p Permissions) Configured()")
	if start < 0 || end < 0 || end <= start {
		t.Fatal("cannot locate ParsePermissions in the configuration source")
	}
	tokens := make(map[string]struct{})
	for _, match := range tokenCase.FindAllStringSubmatch(text[start:end], -1) {
		tokens[match[1]] = struct{}{}
	}
	if len(tokens) == 0 {
		t.Fatal("no capability token found in the permission parser")
	}
	return tokens
}

func TestEveryPresetTokenIsAcceptedByTheServer(t *testing.T) {
	for _, preset := range Presets() {
		for _, mail := range []bool{false, true} {
			t.Run(preset.Name, func(t *testing.T) {
				tokens := preset.Tokens("darwin", mail)
				if len(tokens) == 0 {
					t.Fatal("preset grants no token")
				}
				parsed, err := config.ParsePermissions(strings.Join(tokens, ","))
				if err != nil {
					t.Fatalf("the server refuses a preset token: %v", err)
				}
				if !parsed.Configured() {
					t.Fatal("the parsed permission list is not configured")
				}
				accepted := parserTokens(t)
				for _, token := range tokens {
					if _, ok := accepted[token]; !ok {
						t.Fatalf("token %q is not an accepted capability token", token)
					}
				}
			})
		}
	}
}

func TestFullPresetHoldsEveryAcceptedToken(t *testing.T) {
	full, ok := PresetByName("full")
	if !ok {
		t.Fatal("the full preset is missing")
	}
	preset := make(map[string]struct{})
	for _, token := range full.Tokens("darwin", true) {
		preset[token] = struct{}{}
	}
	for token := range parserTokens(t) {
		// maps.read stays out of every shipped preset on purpose: each Maps
		// call sends text to Apple. See TestMapsNeverJoinsAShippedPreset.
		if token == "maps.read" {
			continue
		}
		// Open question of issue 344: no preset holds the Music tokens until
		// the owner decides which one does. Remove this line with that decision.
		if token == "music.read" || token == "music.write" {
			continue
		}
		if _, ok := preset[token]; !ok {
			t.Fatalf("the full preset omits the accepted token %q", token)
		}
	}
}

// TestFullPresetSummaryNamesEveryTokenItLeavesOut keeps the one-line summary
// of the full preset true. The summary appears in the setup menu, so a claim
// of "every capability token" that the preset does not meet misleads the
// operator who picks it. Each accepted token that the preset omits must be
// named in the summary, and the summary must not claim every token without an
// exception.
func TestFullPresetSummaryNamesEveryTokenItLeavesOut(t *testing.T) {
	full, ok := PresetByName("full")
	if !ok {
		t.Fatal("the full preset is missing")
	}
	granted := make(map[string]struct{})
	for _, token := range full.Tokens("darwin", true) {
		granted[token] = struct{}{}
	}
	var omitted []string
	for token := range parserTokens(t) {
		if _, ok := granted[token]; !ok {
			omitted = append(omitted, token)
		}
	}
	if len(omitted) == 0 {
		t.Skip("the full preset grants every accepted token")
	}
	for _, token := range omitted {
		if !strings.Contains(full.Summary, token) {
			t.Errorf("the full preset omits %q but its summary %q does not name it", token, full.Summary)
		}
	}
	if strings.HasPrefix(full.Summary, "Every capability token,") {
		t.Errorf("the full preset summary claims every capability token: %q", full.Summary)
	}
	const want = "Every capability token except maps.read, music.read, and music.write, including every delete and Mail send."
	if full.Summary != want {
		t.Errorf("the full preset summary = %q, want %q", full.Summary, want)
	}
}

func TestReadOnlyPresetGrantsNoEffect(t *testing.T) {
	preset, ok := PresetByName(DefaultPresetName)
	if !ok {
		t.Fatal("the default preset is missing")
	}
	if !preset.ReadOnly {
		t.Fatal("the default preset must set ICLOUD_MCP_READ_ONLY")
	}
	for _, token := range preset.Tokens("darwin", true) {
		if _, read := readOnlyTokens[token]; !read {
			t.Fatalf("the default preset grants the effect %q", token)
		}
	}
}

func TestPresetsAreOrderedReadOnlyFirst(t *testing.T) {
	names := PresetNames()
	if len(names) < 3 || names[0] != DefaultPresetName {
		t.Fatalf("preset order = %v", names)
	}
	if _, ok := PresetByName(""); !ok {
		t.Fatal("an empty preset name must select the default")
	}
	if _, ok := PresetByName("everything"); ok {
		t.Fatal("an unknown preset name was accepted")
	}
}

func TestDarwinOnlyTokensStayOffOtherPlatforms(t *testing.T) {
	assistant, ok := PresetByName("assistant")
	if !ok {
		t.Fatal("the assistant preset is missing")
	}
	for _, token := range assistant.Tokens("linux", true) {
		if strings.HasPrefix(token, "reminders.") {
			t.Fatalf("the linux assistant preset grants %q", token)
		}
	}
	if assistant.RemindersGate("linux") {
		t.Fatal("the linux assistant preset enables the Reminders domain")
	}
	if !assistant.RemindersGate("darwin") {
		t.Fatal("the darwin assistant preset does not enable the Reminders domain")
	}
	for _, token := range assistant.Tokens("darwin", true) {
		if strings.HasPrefix(token, "reminders.") {
			return
		}
	}
	t.Fatal("the darwin assistant preset grants no Reminders token")
}

func TestShippedProfilesMatchThePresets(t *testing.T) {
	for _, preset := range Presets() {
		t.Run(preset.Name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(profileDirectory, preset.Name+".json"))
			if err != nil {
				t.Fatalf("read the shipped profile: %v", err)
			}
			var profile struct {
				Servers map[string]struct {
					Command string            `json:"command"`
					Env     map[string]string `json:"env"`
				} `json:"mcpServers"`
			}
			if err := json.Unmarshal(data, &profile); err != nil {
				t.Fatalf("parse the shipped profile: %v", err)
			}
			entry, ok := profile.Servers["icloud"]
			if !ok {
				t.Fatal("the profile has no icloud entry")
			}
			if !filepath.IsAbs(entry.Command) {
				t.Fatalf("the profile command is not absolute: %q", entry.Command)
			}
			// A shipped profile keeps Mail off until the operator confirms
			// an iCloud Mail address.
			want := strings.Join(preset.Tokens("darwin", false), ",")
			if got := entry.Env[envPermissions]; got != want {
				t.Fatalf("profile permissions = %q, want %q", got, want)
			}
			for _, name := range []string{envEmail, envReadOnly, envContacts, envMail} {
				if _, ok := entry.Env[name]; !ok {
					t.Fatalf("the profile omits %s", name)
				}
			}
			if preset.MailConfirm {
				if got := entry.Env[envMail]; got != "false" {
					t.Fatalf("profile %s = %q, want false without a confirmed Mail address", envMail, got)
				}
				if _, ok := entry.Env[envMailAddress]; ok {
					t.Fatalf("the profile sets %s without a confirmed Mail address", envMailAddress)
				}
			}
		})
	}
}
