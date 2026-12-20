package onboard

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeStore records the save call of one setup run.
type fakeStore struct {
	kind    string
	source  string
	fail    bool
	saved   bool
	secret  string
	account string
}

func (f *fakeStore) Kind() string             { return f.kind }
func (f *fakeStore) CredentialSource() string { return f.source }
func (f *fakeStore) Location() string         { return "the fake " + f.kind + " store" }

func (f *fakeStore) Save(account, secret string) error {
	if f.fail {
		return errFakeStoreRefused
	}
	f.saved, f.secret, f.account = true, secret, account
	return nil
}

// errFakeStoreRefused reports a store write that did not happen.
var errFakeStoreRefused = &fakeStoreError{}

// fakeStoreError is a store failure without a secret in the message.
type fakeStoreError struct{}

func (*fakeStoreError) Error() string { return "the store refused the item" }

// fixedClock is the backup timestamp of the setup tests.
func fixedClock() time.Time { return time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC) }

func readyProbe(email, password string) ProbeResult {
	return ProbeResult{Status: "ready"}
}

// setupOptions returns the base options of the setup tests.
func setupOptions(t *testing.T, in *os.File, out *bytes.Buffer) SetupOptions {
	t.Helper()
	return SetupOptions{
		In:       in,
		Out:      out,
		Err:      out,
		Email:    "",
		Password: "",
		Command:  "/usr/local/bin/icloud-mcp",
		Home:     t.TempDir(),
		Goos:     "darwin",
		Probe:    readyProbe,
		Doctor:   func([]Variable, string) int { return 0 },
		Store:    &fakeStore{kind: CredentialStoreKeychain, source: "keychain"},
		Now:      fixedClock,
		// No test reads the zone of the host.
		SystemZone: func() string { return "" },
	}
}

func TestSetupInteractiveStoresThePasswordAndWritesTheHostFile(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\nnone\n2\nn\n")
	options := setupOptions(t, input, &out)
	options.HostName = ""

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	store := options.Store.(*fakeStore)
	if !store.saved || store.secret != "app-specific-password" {
		t.Fatalf("the password was not stored: %+v", store)
	}
	if store.account != "owner@example.invalid" {
		t.Fatalf("the store account = %q", store.account)
	}
	if result.Host != "claude-desktop" {
		t.Fatalf("host = %q", result.Host)
	}
	if result.Written != "" {
		t.Fatalf("setup wrote a file after a refused confirmation: %q", result.Written)
	}
	if !strings.Contains(out.String(), "Credential check: ready") {
		t.Fatal("the report omits the credential check")
	}
	if strings.Contains(out.String(), "app-specific-password") {
		t.Fatal("the secret appeared in the report")
	}
}

func TestSetupStopsBeforeSavingWhenTheCredentialFails(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n")
	options := setupOptions(t, input, &out)
	options.Probe = func(string, string) ProbeResult {
		return ProbeResult{Status: "authentication_failed", Code: "authentication"}
	}

	if _, err := Run(options); err == nil {
		t.Fatal("a failed credential check did not stop setup")
	}
	store := options.Store.(*fakeStore)
	if store.saved {
		t.Fatal("the password was stored after a failed credential check")
	}
	if !strings.Contains(out.String(), "Nothing was saved.") {
		t.Fatalf("the report does not state the outcome: %q", out.String())
	}
}

func TestSetupWritesTheHostFileWithABackup(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\nnone\n2\ny\n")
	options := setupOptions(t, input, &out)
	path := filepath.Join(options.Home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{\n  \"keep\": true\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Written != path {
		t.Fatalf("written = %q", result.Written)
	}
	wantBackup := path + BackupMarker + "20260304T050607Z.bak"
	if result.Backup != wantBackup {
		t.Fatalf("backup = %q, want %q", result.Backup, wantBackup)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "\"keep\": true") {
		t.Fatalf("an unrelated key was dropped: %s", content)
	}
	if !strings.Contains(string(content), "icloud-mcp") {
		t.Fatalf("the server entry is missing: %s", content)
	}
	if strings.Contains(string(content), "app-specific-password") {
		t.Fatal("the host file carries the secret")
	}
}

func TestSetupNonInteractiveReadsThePasswordFromStandardInput(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "app-specific-password\n")
	options := setupOptions(t, input, &out)
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.PresetName = "read-only"
	options.HostName = "hermes"

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	store := options.Store.(*fakeStore)
	if !store.saved || store.secret != "app-specific-password" {
		t.Fatal("the non-interactive password was not stored")
	}
	if !strings.Contains(result.Block, "mcp_servers:") {
		t.Fatalf("the block is not the Hermes form: %q", result.Block)
	}
	if strings.Contains(result.Block, "app-specific-password") {
		t.Fatal("the block carries the secret")
	}
	if result.Written != "" {
		t.Fatalf("non-interactive setup wrote a file without a flag: %q", result.Written)
	}
}

// TestSetupAddsMailOnlyAfterTheAddressConfirmation covers the preset that asks
// for the Mail address: the default answer is the Apple ID.
func TestSetupAddsMailOnlyAfterTheAddressConfirmation(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\n\n")
	options := setupOptions(t, input, &out)
	options.HostName = "generic"

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, want := range []string{`"ICLOUD_MAIL_ADDRESS": "owner@example.invalid"`, `"ICLOUD_MCP_ENABLE_MAIL": "true"`, "mail.read"} {
		if !strings.Contains(result.Block, want) {
			t.Fatalf("the block omits %s: %s", want, result.Block)
		}
	}
	if !strings.Contains(out.String(), "iCloud Mail address") {
		t.Fatalf("setup asked no Mail question: %s", out.String())
	}
}

func TestSetupKeepsMailOffWhenTheOperatorAnswersNone(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\nnone\n")
	options := setupOptions(t, input, &out)
	options.HostName = "generic"

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(result.Block, "ICLOUD_MAIL_ADDRESS") {
		t.Fatalf("the block carries a Mail address: %s", result.Block)
	}
	for _, absent := range []string{"mail.read", `"ICLOUD_MCP_ENABLE_MAIL": "true"`} {
		if strings.Contains(result.Block, absent) {
			t.Fatalf("the block carries %s: %s", absent, result.Block)
		}
	}
	if !strings.Contains(out.String(), "no Mail capability") {
		t.Fatalf("setup did not report the missing Mail capability: %s", out.String())
	}
}

func TestSetupNonInteractiveTakesTheMailAddressFromTheFlag(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "app-specific-password\n")
	options := setupOptions(t, input, &out)
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.MailAddress = "mail@example.invalid"
	options.PresetName = "read-only"
	options.HostName = "generic"

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, want := range []string{`"ICLOUD_MAIL_ADDRESS": "mail@example.invalid"`, "mail.read"} {
		if !strings.Contains(result.Block, want) {
			t.Fatalf("the block omits %s: %s", want, result.Block)
		}
	}
}

func TestSetupFallsBackToThePasswordFile(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "app-specific-password\n")
	options := setupOptions(t, input, &out)
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.PresetName = "read-only"
	options.Store = &fakeStore{kind: CredentialStoreKeychain, source: "keychain", fail: true}
	options.StorePath = filepath.Join(t.TempDir(), "password")

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Store.Kind() != CredentialStoreFile {
		t.Fatalf("the fallback store is %q", result.Store.Kind())
	}
	if !strings.Contains(out.String(), "warning:") {
		t.Fatal("the fallback was not reported")
	}
	content, err := os.ReadFile(options.StorePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "app-specific-password\n" {
		t.Fatalf("the password file content = %q", content)
	}
}

func TestSetupRefusesSendWithoutRecipients(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n")
	options := setupOptions(t, input, &out)
	options.NonInteractive = true
	options.PresetName = "full"

	if _, err := Run(options); err == nil {
		t.Fatal("mail.send without recipients was accepted")
	}
}

func TestSetupCustomPresetFromTheTerminal(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n4\ncalendar.read,calendar.write\n9\n")
	options := setupOptions(t, input, &out)

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Preset.Name != CustomPresetName {
		t.Fatalf("preset = %q", result.Preset.Name)
	}
	if got := result.Preset.PermissionsValue("darwin", false); got != "calendar.read,calendar.write" {
		t.Fatalf("permissions = %q", got)
	}
}

func TestSetupRefusesAnInvalidAppleID(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "not-an-address\n")
	options := setupOptions(t, input, &out)

	if _, err := Run(options); err == nil {
		t.Fatal("an invalid Apple ID was accepted")
	}
	if options.Store.(*fakeStore).saved {
		t.Fatal("setup stored a password for an invalid Apple ID")
	}
}

func TestSetupRefusesAHostWithoutAFile(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "app-specific-password\n")
	options := setupOptions(t, input, &out)
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.PresetName = "read-only"
	options.HostName = "generic"
	options.Write = true

	if _, err := Run(options); err == nil {
		t.Fatal("a write request for a host without a file was accepted")
	}
}

func TestSetupRefusesAYamlWrite(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "app-specific-password\n")
	options := setupOptions(t, input, &out)
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.PresetName = "read-only"
	options.HostName = "hermes"
	options.Write = true

	_, err := Run(options)
	if err == nil || !strings.Contains(err.Error(), "paste") {
		t.Fatalf("error = %v, want a paste refusal", err)
	}
}

// TestSetupSkipsTheWriteQuestionForAYamlHost covers a host file that the
// writer cannot merge. The input ends after the host choice, so a write
// question fails the run instead of hanging.
func TestSetupSkipsTheWriteQuestionForAYamlHost(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\nnone\n3\n")
	options := setupOptions(t, input, &out)

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Host != "hermes" {
		t.Fatalf("host = %q", result.Host)
	}
	if result.Written != "" {
		t.Fatalf("setup wrote a YAML file: %q", result.Written)
	}
	path := filepath.Join(options.Home, ".hermes", "config.yaml")
	report := out.String()
	if strings.Contains(report, "Write "+path) {
		t.Fatalf("setup asked to write a YAML file: %s", report)
	}
	for _, want := range []string{"does not write that file", path} {
		if !strings.Contains(report, want) {
			t.Fatalf("the report omits %q: %s", want, report)
		}
	}
	if !strings.Contains(result.Block, "mcp_servers:") {
		t.Fatalf("the printed block is not the Hermes form: %q", result.Block)
	}
}

// TestSetupSkipsTheWriteQuestionForATomlHost covers the second format that
// stays a paste.
func TestSetupSkipsTheWriteQuestionForATomlHost(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\nnone\n4\n")
	options := setupOptions(t, input, &out)

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Host != "codex" {
		t.Fatalf("host = %q", result.Host)
	}
	if result.Written != "" {
		t.Fatalf("setup wrote a TOML file: %q", result.Written)
	}
	path := filepath.Join(options.Home, ".codex", "config.toml")
	report := out.String()
	if strings.Contains(report, "Write "+path) {
		t.Fatalf("setup asked to write a TOML file: %s", report)
	}
	for _, want := range []string{"does not write that file", path} {
		if !strings.Contains(report, want) {
			t.Fatalf("the report omits %q: %s", want, report)
		}
	}
	if !strings.Contains(result.Block, "[mcp_servers.icloud]") {
		t.Fatalf("the printed block is not the Codex form: %q", result.Block)
	}
}

// TestSetupStillAsksToWriteAJsonHost keeps the question for a format that the
// writer can merge.
func TestSetupStillAsksToWriteAJsonHost(t *testing.T) {
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\nnone\n2\nn\n")
	options := setupOptions(t, input, &out)

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Host != "claude-desktop" {
		t.Fatalf("host = %q", result.Host)
	}
	if result.Written != "" {
		t.Fatalf("a refused answer wrote a file: %q", result.Written)
	}
	path := filepath.Join(options.Home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	if !strings.Contains(out.String(), "Write "+path+" now") {
		t.Fatalf("setup did not ask to write a JSON host file: %s", out.String())
	}
}

// TestSetupNotesTheMailAddressCopyOnStderr covers #389 for setup: the full
// preset copies the Apple Account email into the Mail address, and one note
// on the error stream says so without the address.
func TestSetupNotesTheMailAddressCopyOnStderr(t *testing.T) {
	var out, errOut bytes.Buffer
	input := inputPipe(t, "app-specific-password\n")
	options := setupOptions(t, input, &out)
	options.Err = &errOut
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.PresetName = "full"
	options.AllowedRecipients = "recipient@example.invalid"
	options.HostName = "generic"

	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	const note = "Mail address set to the Apple Account email. Use --mail-address if your iCloud Mail address differs.\n"
	if errOut.String() != note {
		t.Fatalf("stderr = %q, want the one note", errOut.String())
	}
	if strings.Contains(out.String(), "Mail address set to") {
		t.Fatal("the note went to standard output")
	}
	if !strings.Contains(result.Block, `"ICLOUD_MAIL_ADDRESS": "owner@example.invalid"`) {
		t.Fatalf("the block changed: %s", result.Block)
	}
}

// mailQuestion is the Mail address question of every preset that grants Mail.
const mailQuestion = "iCloud Mail address, or none for no Mail"

// fullPresetSetup runs the interactive setup with the full preset, picked from
// the menu, and the given answers after the preset choice. Out and Err are
// separate buffers.
func fullPresetSetup(t *testing.T, answers string) (Result, string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n3\n"+answers)
	options := setupOptions(t, input, &out)
	options.Err = &errOut
	options.HostName = "generic"
	result, err := Run(options)
	return result, out.String(), errOut.String(), err
}

// TestSetupFullPresetAsksTheMailAddress covers the #389 follow-up: the
// interactive full preset asks the Mail address question with the Apple
// Account email as the default. Enter gives the block of the address copy, and
// no copy note, because the operator answered.
func TestSetupFullPresetAsksTheMailAddress(t *testing.T) {
	result, out, errOut, err := fullPresetSetup(t, "\nrecipient@example.invalid\n")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if !strings.Contains(out, mailQuestion+" [owner@example.invalid]") {
		t.Fatalf("setup asked no Mail question with the Apple ID default: %s", out)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q, want no copy note after an answer", errOut)
	}
	want, err := Generate(GenerateOptions{
		HostName: "generic", PresetName: "full", AppleID: "owner@example.invalid",
		MailAddress: "owner@example.invalid", CredentialSource: "keychain",
		AllowedRecipients: "recipient@example.invalid", Command: "/usr/local/bin/icloud-mcp", Goos: "darwin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Block != want.Block {
		t.Fatalf("Enter changed the block:\n%s\n---\n%s", result.Block, want.Block)
	}
}

// TestSetupFullPresetAnswerNoneDropsMail covers the answer none of the full
// preset: no Mail token, no Mail gate, no Mail address, no recipient question,
// and the same report line as the read-only preset.
func TestSetupFullPresetAnswerNoneDropsMail(t *testing.T) {
	result, out, errOut, err := fullPresetSetup(t, "none\n")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	for _, absent := range []string{"mail.", "ICLOUD_MAIL_ADDRESS", "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "ICLOUD_MCP_DRAFTS_MAILBOX"} {
		if strings.Contains(result.Block, absent) {
			t.Fatalf("the block carries %s: %s", absent, result.Block)
		}
	}
	for _, want := range []string{`"ICLOUD_MCP_ENABLE_MAIL": "false"`, `"ICLOUD_MCP_READ_ONLY": "false"`, "calendar.delete", "photos.write"} {
		if !strings.Contains(result.Block, want) {
			t.Fatalf("the block omits %s: %s", want, result.Block)
		}
	}
	if strings.Contains(out, "Allowed recipients") {
		t.Fatalf("setup asked for recipients without Mail: %s", out)
	}
	if !strings.Contains(out, "No iCloud Mail address: the configuration has no Mail capability.\n") {
		t.Fatalf("setup did not report the missing Mail capability: %s", out)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q, want nothing", errOut)
	}
}

// TestSetupCustomPresetAsksTheMailAddressOnlyForMailTokens covers the custom
// preset: a Mail token brings the question, and the answer none removes the
// Mail tokens and recomputes the read-only switch. A list without a Mail token
// asks nothing. A list of Mail tokens only refuses the answer none before the
// password is stored.
func TestSetupCustomPresetAsksTheMailAddressOnlyForMailTokens(t *testing.T) {
	run := func(answers string) (Result, *fakeStore, string, error) {
		t.Helper()
		var out bytes.Buffer
		options := setupOptions(t, inputPipe(t, "owner@example.invalid\napp-specific-password\n4\n"+answers), &out)
		options.HostName = "generic"
		result, err := Run(options)
		return result, options.Store.(*fakeStore), out.String(), err
	}

	result, _, out, err := run("calendar.read,mail.read\n\n")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if !strings.Contains(out, mailQuestion) {
		t.Fatalf("custom with a Mail token asked no Mail question: %s", out)
	}
	if !strings.Contains(result.Block, `"ICLOUD_MAIL_ADDRESS": "owner@example.invalid"`) {
		t.Fatalf("Enter did not keep the Apple ID as the Mail address: %s", result.Block)
	}

	result, _, out, err = run("calendar.write,mail.read,mail.send\nnone\n")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if got := result.Preset.PermissionsValue("darwin", true); got != "calendar.write" {
		t.Fatalf("permissions after none = %q, want calendar.write", got)
	}
	for _, absent := range []string{"mail.", "ICLOUD_MAIL_ADDRESS"} {
		if strings.Contains(result.Block, absent) {
			t.Fatalf("the block carries %s: %s", absent, result.Block)
		}
	}
	if strings.Contains(out, "Allowed recipients") {
		t.Fatalf("setup asked for recipients without Mail: %s", out)
	}

	result, _, out, err = run("calendar.read,mail.read\nnone\n")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if !result.Preset.ReadOnly || !strings.Contains(result.Block, `"ICLOUD_MCP_READ_ONLY": "true"`) {
		t.Fatalf("the read-only switch did not follow the remaining tokens: %s", result.Block)
	}

	_, _, out, err = run("calendar.read,calendar.write\n")
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if strings.Contains(out, mailQuestion) {
		t.Fatalf("custom without a Mail token asked the Mail question: %s", out)
	}

	_, store, out, err := run("mail.read,mail.drafts\nnone\n")
	if err == nil {
		t.Fatalf("a custom list of Mail tokens only was accepted after none: %s", out)
	}
	if !strings.Contains(err.Error(), "only Mail tokens") {
		t.Fatalf("error = %v, want the only Mail tokens sentence", err)
	}
	if store.saved {
		t.Fatal("setup stored the password before the refusal")
	}
	if strings.Contains(out, "ICLOUD_MCP_PERMISSIONS") {
		t.Fatalf("setup printed a block: %s", out)
	}
}

// TestSetupNonInteractiveFullKeepsTheBlockAndTheNote pins the exact standard
// output and standard error of the non-interactive full preset without
// --mail-address. They are the output of 9282f53: the follow-up of #389
// changes only the interactive setup.
func TestSetupNonInteractiveFullKeepsTheBlockAndTheNote(t *testing.T) {
	var out, errOut bytes.Buffer
	options := setupOptions(t, inputPipe(t, "app-specific-password\n"), &out)
	options.Err = &errOut
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.PresetName = "full"
	options.AllowedRecipients = "recipient@example.invalid"
	options.HostName = "generic"
	options.Goos = "linux"
	if _, err := Run(options); err != nil {
		t.Fatalf("Run: %v", err)
	}
	const wantOut = "icloud-mcp setup\n\n" +
		"Create an app-specific password at support.apple.com/102654 first.\n" +
		"Use it here, never the main Apple ID password.\n\n\n" +
		"Credential check: ready\n" +
		"Password stored in the fake keychain store.\n\n\n" +
		"Host configuration for Any stdio host:\n\n" +
		pinnedFullBlock +
		"\nPortable mcpServers object for a host without a documented file location.\n" +
		"Restart Any stdio host after you paste the block.\n"
	if out.String() != wantOut {
		t.Fatalf("stdout changed:\n%s\n--- want\n%s", out.String(), wantOut)
	}
	if errOut.String() != MailAddressCopyNote+"\n" {
		t.Fatalf("stderr = %q, want the copy note only", errOut.String())
	}
}

// pinnedFullBlock is the generic block of the full preset on Linux with the
// Apple Account email copied into the Mail address, as printed at 9282f53.
const pinnedFullBlock = `{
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
        "ICLOUD_MCP_ENABLE_MAIL": "true",
        "ICLOUD_MCP_PERMISSIONS": "calendar.read,calendar.write,calendar.delete,calendar.schedule,calendar.collections,calendar.collections.delete,contacts.read,contacts.write,contacts.delete,mail.read,mail.mutate,mail.trash,mail.send,mail.archive,mail.attachments.read,mail.attachments.send,mail.drafts,mail.mailboxes.write,mail.mailboxes.delete",
        "ICLOUD_MCP_READ_ONLY": "false",
        "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS": "recipient@example.invalid"
      }
    }
  }
}
`
