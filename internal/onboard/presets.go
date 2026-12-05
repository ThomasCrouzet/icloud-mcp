// Package onboard holds the guided setup and the host configuration generator
// of the icloud-mcp command. It reads the terminal, stores the app-specific
// password, and writes host configuration files. The MCP server never imports
// this package.
package onboard

import "strings"

// DefaultPresetName is the preset that setup offers first and that the
// documentation calls the default.
const DefaultPresetName = "read-only"

// CustomPresetName selects an operator-supplied permission list.
const CustomPresetName = "custom"

// Preset is one named permission choice. Setup, the host configuration
// generator, and the documentation read this one table.
type Preset struct {
	// Name is the value of the setup and config preset flag.
	Name string
	// Summary states the granted effects in one short sentence.
	Summary string
	// Permissions are the ICLOUD_MCP_PERMISSIONS tokens for every platform.
	Permissions []string
	// DarwinPermissions are added on macOS, where the Reminders domain runs.
	DarwinPermissions []string
	// Contacts and Mail set the domain gates that the tokens need.
	Contacts bool
	Mail     bool
	// Reminders sets the Reminders domain gate on macOS.
	Reminders bool
	// ReadOnly sets ICLOUD_MCP_READ_ONLY, which removes every effect.
	ReadOnly bool
}

// presetTable is the single definition of the shipped presets.
var presetTable = []Preset{
	{
		Name:        "read-only",
		Summary:     "Calendar, Contacts, and Mail reads, with no effect of any kind.",
		Permissions: []string{"calendar.read", "contacts.read", "mail.read"},
		Contacts:    true,
		Mail:        true,
		ReadOnly:    true,
	},
	{
		Name:              "assistant",
		Summary:           "Reads, Calendar create and update, Mail drafts, and Reminders on macOS.",
		Permissions:       []string{"calendar.read", "calendar.write", "contacts.read", "mail.read", "mail.drafts"},
		DarwinPermissions: []string{"reminders.read", "reminders.write"},
		Contacts:          true,
		Mail:              true,
		Reminders:         true,
	},
	{
		Name:    "full",
		Summary: "Every capability token, including every delete and Mail send.",
		Permissions: []string{
			"calendar.read", "calendar.write", "calendar.delete", "calendar.schedule",
			"contacts.read", "contacts.write", "contacts.delete",
			"mail.read", "mail.mutate", "mail.trash", "mail.send", "mail.archive",
			"mail.attachments.read", "mail.attachments.send", "mail.drafts",
		},
		DarwinPermissions: []string{"reminders.read", "reminders.write", "reminders.delete"},
		Contacts:          true,
		Mail:              true,
		Reminders:         true,
	},
}

// Presets returns a copy of the shipped preset table.
func Presets() []Preset {
	return append([]Preset(nil), presetTable...)
}

// PresetByName returns one preset. An empty name selects the default preset.
func PresetByName(name string) (Preset, bool) {
	if name == "" {
		name = DefaultPresetName
	}
	for _, preset := range presetTable {
		if preset.Name == name {
			return preset, true
		}
	}
	return Preset{}, false
}

// PresetNames lists the shipped preset names in table order.
func PresetNames() []string {
	names := make([]string, 0, len(presetTable))
	for _, preset := range presetTable {
		names = append(names, preset.Name)
	}
	return names
}

// Tokens returns the permission tokens for one target platform.
func (p Preset) Tokens(goos string) []string {
	tokens := append([]string(nil), p.Permissions...)
	if goos == "darwin" {
		tokens = append(tokens, p.DarwinPermissions...)
	}
	return tokens
}

// PermissionsValue returns the ICLOUD_MCP_PERMISSIONS value for one platform.
func (p Preset) PermissionsValue(goos string) string {
	return strings.Join(p.Tokens(goos), ",")
}

// RemindersGate reports whether ICLOUD_MCP_ENABLE_REMINDERS belongs in the
// environment for this platform: the preset grants Reminders and at least one
// Reminders token applies there.
func (p Preset) RemindersGate(goos string) bool {
	if !p.Reminders {
		return false
	}
	for _, token := range p.Tokens(goos) {
		if strings.HasPrefix(token, "reminders.") {
			return true
		}
	}
	return false
}
