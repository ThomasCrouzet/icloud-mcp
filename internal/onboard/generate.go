package onboard

import (
	"fmt"
	"path/filepath"
	"strings"
)

// GenerateOptions are the inputs of one generated host configuration.
type GenerateOptions struct {
	// HostName is one value of HostNames.
	HostName string
	// PresetName is one value of PresetNames, or "custom".
	PresetName string
	// CustomTokens is the permission list of the custom preset.
	CustomTokens string
	// AppleID is the Calendar and Contacts identity.
	AppleID string
	// MailAddress is the confirmed iCloud Mail address. Empty keeps Mail off
	// for a preset that asks for the confirmation.
	MailAddress string
	// CredentialSource is the accepted ICLOUD_MCP_CREDENTIAL_SOURCE value.
	CredentialSource string
	// AllowedRecipients is required when the token list contains mail.send.
	AllowedRecipients string
	// DefaultTimezone is optional, for ICLOUD_MCP_DEFAULT_TZ.
	DefaultTimezone string
	// Command is the absolute path of the server binary.
	Command string
	// Goos selects the platform-specific tokens. Empty means this platform.
	Goos string
}

// Generated is one configuration that already passed the server validation.
type Generated struct {
	Host   Host
	Preset Preset
	Entry  Entry
	Env    []Variable
	// Block is the exact text to print or write.
	Block string
}

// Generate builds one host configuration and validates its environment with
// the server loader, so an unusable configuration is never printed.
func Generate(options GenerateOptions) (Generated, error) {
	host, ok := HostByName(options.HostName)
	if !ok {
		return Generated{}, fmt.Errorf("unknown host %q: choose one of %s", options.HostName, strings.Join(HostNames(), ", "))
	}
	preset, err := resolvePreset(options.PresetName, options.CustomTokens)
	if err != nil {
		return Generated{}, err
	}
	return generateHost(options, host, preset)
}

// generatePreset builds one host configuration for a preset that is already
// resolved. Setup uses it, because the answer none to the Mail question
// changes the preset. PresetName and CustomTokens are not read.
func generatePreset(options GenerateOptions, preset Preset) (Generated, error) {
	host, ok := HostByName(options.HostName)
	if !ok {
		return Generated{}, fmt.Errorf("unknown host %q: choose one of %s", options.HostName, strings.Join(HostNames(), ", "))
	}
	return generateHost(options, host, preset)
}

// generateHost renders and validates one configuration for a resolved host
// and preset.
func generateHost(options GenerateOptions, host Host, preset Preset) (Generated, error) {
	if strings.TrimSpace(options.Command) == "" {
		return Generated{}, fmt.Errorf("the server command path is empty")
	}
	if !filepath.IsAbs(options.Command) {
		return Generated{}, fmt.Errorf("the server command path must be absolute")
	}
	env, err := preset.Environment(EnvironmentOptions{
		AppleID:           options.AppleID,
		MailAddress:       options.MailAddress,
		CredentialSource:  options.CredentialSource,
		AllowedRecipients: options.AllowedRecipients,
		DefaultTimezone:   options.DefaultTimezone,
		Goos:              options.Goos,
	})
	if err != nil {
		return Generated{}, err
	}
	if err := ValidateEnvironment(env); err != nil {
		return Generated{}, fmt.Errorf("the generated configuration fails server validation: %w", err)
	}
	entry := Entry{Name: "icloud", Command: options.Command, Env: env}
	block, err := host.Render(entry)
	if err != nil {
		return Generated{}, err
	}
	return Generated{Host: host, Preset: preset, Entry: entry, Env: env, Block: block}, nil
}

// resolvePreset returns the preset of a request.
func resolvePreset(name, customTokens string) (Preset, error) {
	if name == CustomPresetName {
		return CustomPreset(strings.Split(customTokens, ","))
	}
	preset, ok := PresetByName(name)
	if !ok {
		return Preset{}, fmt.Errorf("unknown preset %q: choose one of %s, %s", name, strings.Join(PresetNames(), ", "), CustomPresetName)
	}
	return preset, nil
}
