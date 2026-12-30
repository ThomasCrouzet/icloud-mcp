package onboard

import (
	"strings"
	"testing"
)

// explainTestEnvironment builds one generated environment for the loader
// tests, with the same shape as the config command produces.
func explainTestEnvironment(t *testing.T, presetName, tokens string) []Variable {
	t.Helper()
	options := GenerateOptions{
		HostName:          "generic",
		PresetName:        presetName,
		CustomTokens:      tokens,
		AppleID:           "owner@example.invalid",
		MailAddress:       "mail@example.invalid",
		CredentialSource:  "keychain",
		AllowedRecipients: "friend@example.invalid",
		Command:           "/usr/local/bin/icloud-mcp",
		Goos:              "darwin",
	}
	generated, err := Generate(options)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	return generated.Env
}

// TestLoadEnvironmentMirrorsValidateEnvironment proves that the loader the
// explain preflight reads accepts and refuses exactly what the generator
// validation accepts and refuses.
func TestLoadEnvironmentMirrorsValidateEnvironment(t *testing.T) {
	valid := explainTestEnvironment(t, "full", "")
	if err := ValidateEnvironment(valid); err != nil {
		t.Fatalf("ValidateEnvironment refuses a valid environment: %v", err)
	}
	cfg, err := LoadEnvironment(valid)
	if err != nil {
		t.Fatalf("LoadEnvironment refuses a valid environment: %v", err)
	}
	if cfg == nil || !cfg.Permissions.Configured() {
		t.Fatalf("LoadEnvironment returned no usable configuration: %+v", cfg)
	}

	// A missing permission dependency: the generator validation refuses it,
	// and the loader must refuse it with the same reason.
	broken := explainTestEnvironment(t, CustomPresetName, "calendar.read")
	broken = append(broken, Variable{Name: envPermissions, Value: "mail.attachments.read"})
	validationErr := ValidateEnvironment(broken)
	if validationErr == nil {
		t.Fatal("ValidateEnvironment accepts a missing dependency")
	}
	if _, err := LoadEnvironment(broken); err == nil {
		t.Fatal("LoadEnvironment accepts a missing dependency")
	} else if err.Error() != validationErr.Error() {
		t.Fatalf("LoadEnvironment error = %q, ValidateEnvironment error = %q", err, validationErr)
	}

	// The credential source is never resolved: a file source that points at a
	// missing path still loads, because the source is deleted before the load.
	sourced := explainTestEnvironment(t, "read-only", "")
	for index, variable := range sourced {
		if variable.Name == envCredentialSource {
			sourced[index].Value = "file:/nonexistent/explain-secret"
		}
	}
	if _, err := LoadEnvironment(sourced); err != nil {
		t.Fatalf("LoadEnvironment resolved the credential source: %v", err)
	}
}

// TestWithVariableAddsAndValidates proves that the extra variable reaches the
// rendered block, that an invalid value fails, and that a failure changes
// nothing.
func TestWithVariableAddsAndValidates(t *testing.T) {
	generated, err := Generate(GenerateOptions{
		HostName:         "generic",
		PresetName:       "read-only",
		AppleID:          "owner@example.invalid",
		CredentialSource: "keychain",
		Command:          "/usr/local/bin/icloud-mcp",
		Goos:             "darwin",
	})
	if err != nil {
		t.Fatal(err)
	}
	extended, err := WithVariable(generated, Variable{
		Name: "ICLOUD_MCP_RESOURCE_SCOPES", Value: "calendar.read=/work",
	})
	if err != nil {
		t.Fatalf("WithVariable: %v", err)
	}
	if !strings.Contains(extended.Block, "ICLOUD_MCP_RESOURCE_SCOPES") {
		t.Fatalf("the re-rendered block omits the variable:\n%s", extended.Block)
	}
	if strings.Contains(generated.Block, "ICLOUD_MCP_RESOURCE_SCOPES") {
		t.Fatal("the original block changed")
	}
	if _, err := LoadEnvironment(extended.Env); err != nil {
		t.Fatalf("the extended environment does not load: %v", err)
	}

	if _, err := WithVariable(generated, Variable{
		Name: "ICLOUD_MCP_RESOURCE_SCOPES", Value: "bogus=x",
	}); err == nil {
		t.Fatal("WithVariable accepts an invalid scope")
	} else if !strings.Contains(err.Error(), "invalid ICLOUD_MCP_RESOURCE_SCOPES") {
		t.Fatalf("WithVariable error = %q", err)
	}
}
