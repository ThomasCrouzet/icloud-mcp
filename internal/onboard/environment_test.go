package onboard

import (
	"strings"
	"testing"
)

// generatedOptions returns the inputs of a passing configuration.
func generatedOptions(goos string) EnvironmentOptions {
	return EnvironmentOptions{
		AppleID:           "owner@example.invalid",
		CredentialSource:  "keychain",
		AllowedRecipients: "person@example.invalid",
		DefaultTimezone:   "Europe/Paris",
		Goos:              goos,
	}
}

func TestEveryPresetEnvironmentBoots(t *testing.T) {
	for _, preset := range Presets() {
		for _, goos := range []string{"linux", "darwin"} {
			for _, mailAddress := range []string{"", "owner@example.invalid"} {
				t.Run(preset.Name+"/"+goos+"/mail:"+mailAddress, func(t *testing.T) {
					options := generatedOptions(goos)
					options.MailAddress = mailAddress
					env, err := preset.Environment(options)
					if err != nil {
						t.Fatalf("Environment: %v", err)
					}
					if err := ValidateEnvironment(env); err != nil {
						t.Fatalf("the generated environment does not boot: %v", err)
					}
					for _, variable := range env {
						if variable.Name == envValidationPassword || variable.Name == "ICLOUD_MAIL_PASSWORD" {
							t.Fatalf("the generated environment carries %s", variable.Name)
						}
						if strings.Contains(variable.Value, validationSecret) {
							t.Fatalf("the generated environment carries the validation secret")
						}
					}
				})
			}
		}
	}
}

// TestReadOnlyPresetKeepsMailOffWithoutTheConfirmation covers the Apple ID
// that has no iCloud Mail: no Mail token, no Mail gate, no Mail address.
func TestReadOnlyPresetKeepsMailOffWithoutTheConfirmation(t *testing.T) {
	preset, ok := PresetByName(DefaultPresetName)
	if !ok {
		t.Fatal("the default preset is missing")
	}
	env, err := preset.Environment(generatedOptions("linux"))
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	if got := values[envMail]; got != "false" {
		t.Fatalf("%s = %q, want false", envMail, got)
	}
	if _, ok := values[envMailAddress]; ok {
		t.Fatalf("the environment sets %s without a confirmed Mail address", envMailAddress)
	}
	if got := values[envPermissions]; got != "calendar.read,contacts.read" {
		t.Fatalf("%s = %q, want the Calendar and Contacts reads", envPermissions, got)
	}
}

func TestEnvironmentNeedsRecipientsForSend(t *testing.T) {
	full, ok := PresetByName("full")
	if !ok {
		t.Fatal("the full preset is missing")
	}
	options := generatedOptions("linux")
	options.AllowedRecipients = ""
	if _, err := full.Environment(options); err == nil {
		t.Fatal("mail.send was accepted without a recipient policy")
	}
}

func TestEnvironmentRejectsMissingInputs(t *testing.T) {
	preset, ok := PresetByName("read-only")
	if !ok {
		t.Fatal("the read-only preset is missing")
	}
	options := generatedOptions("linux")
	options.AppleID = " "
	if _, err := preset.Environment(options); err == nil {
		t.Fatal("an empty Apple ID was accepted")
	}
	options = generatedOptions("linux")
	options.CredentialSource = ""
	if _, err := preset.Environment(options); err == nil {
		t.Fatal("an empty credential source was accepted")
	}
}

func TestPresetEnvironmentSetsTheDomainGates(t *testing.T) {
	assistant, ok := PresetByName("assistant")
	if !ok {
		t.Fatal("the assistant preset is missing")
	}
	options := generatedOptions("darwin")
	// Another address than the Apple ID is allowed.
	options.MailAddress = "mail@example.invalid"
	env, err := assistant.Environment(options)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	checks := map[string]string{
		envEmail:           "owner@example.invalid",
		envReadOnly:        "false",
		envContacts:        "true",
		envMail:            "true",
		envReminders:       "true",
		envMailAddress:     "mail@example.invalid",
		envDraftsMailbox:   defaultDraftsMailbox,
		envDefaultTimezone: "Europe/Paris",
	}
	for name, want := range checks {
		if got := values[name]; got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	if _, ok := values[envSMTPRecipients]; ok {
		t.Fatal("a preset without mail.send must not set a recipient policy")
	}
}

func TestEnvironmentIsSortedAndSecretFree(t *testing.T) {
	full, ok := PresetByName("full")
	if !ok {
		t.Fatal("the full preset is missing")
	}
	env, err := full.Environment(generatedOptions("linux"))
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index < len(env); index++ {
		if env[index-1].Name > env[index].Name {
			t.Fatalf("the environment is not sorted: %s before %s", env[index-1].Name, env[index].Name)
		}
	}
	if err := ValidateSecret(env, "short"); err == nil {
		t.Fatal("a short app-specific password was accepted")
	}
	if err := ValidateSecret(env, "app-specific-password"); err != nil {
		t.Fatalf("a valid app-specific password was refused: %v", err)
	}
}

func TestCustomPresetFollowsTheTokens(t *testing.T) {
	preset, err := CustomPreset([]string{"calendar.read", "mail.read"})
	if err != nil {
		t.Fatal(err)
	}
	if !preset.ReadOnly {
		t.Fatal("a read-only token list must keep global read-only")
	}
	if preset.Contacts {
		t.Fatal("a token list without contacts must not enable the domain")
	}
	if !preset.Mail {
		t.Fatal("a mail token must enable the Mail domain")
	}

	preset, err = CustomPreset([]string{"calendar.read", "calendar.write", "calendar.write"})
	if err != nil {
		t.Fatal(err)
	}
	if preset.ReadOnly {
		t.Fatal("calendar.write must clear global read-only")
	}
	if got := strings.Join(preset.Permissions, ","); got != "calendar.read,calendar.write" {
		t.Fatalf("duplicate tokens were kept: %q", got)
	}

	if preset, err = CustomPreset([]string{"mail.drafts"}); err != nil {
		t.Fatal(err)
	}
	if preset.ReadOnly {
		t.Fatal("mail.drafts must clear global read-only")
	}

	if _, err := CustomPreset([]string{"calendar.everything"}); err == nil {
		t.Fatal("an unknown token was accepted")
	}
	if _, err := CustomPreset(nil); err == nil {
		t.Fatal("an empty token list was accepted")
	}
}

// TestMapsNeverJoinsAShippedPreset keeps the network effect of Maps out of
// every shipped preset: each Maps call sends text to Apple, so an operator
// names maps.read on purpose, in the custom list.
func TestMapsNeverJoinsAShippedPreset(t *testing.T) {
	for _, preset := range Presets() {
		for _, mail := range []bool{false, true} {
			for _, token := range preset.Tokens("darwin", mail) {
				if token == "maps.read" {
					t.Fatalf("preset %s grants maps.read", preset.Name)
				}
			}
		}
		if preset.MapsGate("darwin") {
			t.Fatalf("preset %s sets the Maps gate", preset.Name)
		}
	}
}

func TestCustomPresetWithMapsSetsTheMapsGate(t *testing.T) {
	preset, err := CustomPreset([]string{"calendar.read", "maps.read"})
	if err != nil {
		t.Fatal(err)
	}
	if !preset.Maps || !preset.MapsGate("darwin") {
		t.Fatal("the custom preset does not set the Maps gate")
	}
	if !preset.ReadOnly {
		t.Fatal("maps.read changes nothing in the account, so global read-only stays on")
	}
	env, err := preset.Environment(generatedOptions("darwin"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, variable := range env {
		if variable.Name == envMaps && variable.Value == "true" {
			found = true
		}
	}
	if !found {
		t.Fatal("the environment lacks ICLOUD_MCP_ENABLE_MAPS")
	}
	// The default preset leaves the gate out.
	assistant, _ := PresetByName("assistant")
	env, _ = assistant.Environment(generatedOptions("darwin"))
	for _, variable := range env {
		if variable.Name == envMaps {
			t.Fatal("the assistant preset sets the Maps gate")
		}
	}
}
