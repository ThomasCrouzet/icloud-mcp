// Package onboard holds the guided setup and the host configuration generator
// of the icloud-mcp command. It reads the terminal, stores the app-specific
// password, and writes host configuration files. The MCP server never imports
// this package.
package onboard

import (
	"errors"
	"strings"
)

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
	// MailPermissions join Permissions only when the operator confirmed an
	// iCloud Mail address. Many Apple IDs have no iCloud Mail.
	MailPermissions []string
	// DarwinPermissions are added on macOS, where the Reminders, Drive, and
	// Photos domains run.
	DarwinPermissions []string
	// Contacts and Mail set the domain gates that the tokens need.
	Contacts bool
	Mail     bool
	// MailConfirm makes the Mail tokens depend on a confirmed Mail address.
	MailConfirm bool
	// Reminders sets the Reminders domain gate on macOS.
	Reminders bool
	// Drive and Photos set their domain gates on macOS.
	Drive  bool
	Photos bool
	// Maps sets the Maps gate. No shipped preset sets it: each Maps call
	// sends text to Apple, so only the custom token list turns it on.
	Maps bool
	// ReadOnly sets ICLOUD_MCP_READ_ONLY, which removes every effect.
	ReadOnly bool
}

// presetTable is the single definition of the shipped presets.
var presetTable = []Preset{
	{
		Name:            "read-only",
		Summary:         "Calendar and Contacts reads, and Mail reads only when the Mail address is confirmed. No effect of any kind.",
		Permissions:     []string{"calendar.read", "contacts.read"},
		MailPermissions: []string{"mail.read"},
		Contacts:        true,
		Mail:            true,
		MailConfirm:     true,
		ReadOnly:        true,
	},
	{
		Name:              "assistant",
		Summary:           "Reads, Calendar create and update, Mail drafts when the Mail address is confirmed, and Reminders on macOS.",
		Permissions:       []string{"calendar.read", "calendar.write", "contacts.read"},
		MailPermissions:   []string{"mail.read", "mail.drafts"},
		DarwinPermissions: []string{"reminders.read", "reminders.write", "drive.read", "photos.read"},
		Contacts:          true,
		Mail:              true,
		MailConfirm:       true,
		Reminders:         true,
		Drive:             true,
		Photos:            true,
	},
	{
		Name:    "full",
		Summary: "Every capability token except maps.read, music.read, and music.write, including every delete and Mail send.",
		Permissions: []string{
			"calendar.read", "calendar.write", "calendar.delete", "calendar.schedule",
			"calendar.collections", "calendar.collections.delete",
			"contacts.read", "contacts.write", "contacts.delete",
			"mail.read", "mail.mutate", "mail.trash", "mail.send", "mail.archive",
			"mail.attachments.read", "mail.attachments.send", "mail.drafts",
			"mail.mailboxes.write", "mail.mailboxes.delete",
		},
		DarwinPermissions: []string{
			"reminders.read", "reminders.write", "reminders.delete",
			"reminders.lists", "reminders.lists.delete",
			"drive.read", "drive.write", "drive.delete",
			"photos.read", "photos.write",
		},
		Contacts:  true,
		Mail:      true,
		Reminders: true,
		Drive:     true,
		Photos:    true,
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

// Tokens returns the permission tokens for one target platform. The Mail
// tokens join only when mail reports a confirmed iCloud Mail address.
func (p Preset) Tokens(goos string, mail bool) []string {
	tokens := p.platformTokens(goos)
	if mail {
		tokens = append(tokens, p.MailPermissions...)
	}
	return tokens
}

// platformTokens returns every token that does not depend on the Mail address.
func (p Preset) platformTokens(goos string) []string {
	tokens := append([]string(nil), p.Permissions...)
	if goos == "darwin" {
		tokens = append(tokens, p.DarwinPermissions...)
	}
	return tokens
}

// PermissionsValue returns the ICLOUD_MCP_PERMISSIONS value for one platform.
func (p Preset) PermissionsValue(goos string, mail bool) string {
	return strings.Join(p.Tokens(goos, mail), ",")
}

// RemindersGate reports whether ICLOUD_MCP_ENABLE_REMINDERS belongs in the
// environment for this platform: the preset grants Reminders and at least one
// Reminders token applies there.
func (p Preset) RemindersGate(goos string) bool {
	return p.gate("reminders.", p.Reminders, goos)
}

// DriveGate reports whether ICLOUD_MCP_ENABLE_DRIVE belongs in the environment
// for this platform.
func (p Preset) DriveGate(goos string) bool {
	return p.gate("drive.", p.Drive, goos)
}

// PhotosGate reports whether ICLOUD_MCP_ENABLE_PHOTOS belongs in the
// environment for this platform.
func (p Preset) PhotosGate(goos string) bool {
	return p.gate("photos.", p.Photos, goos)
}

// MapsGate reports whether ICLOUD_MCP_ENABLE_MAPS belongs in the environment.
func (p Preset) MapsGate(goos string) bool {
	return p.gate("maps.", p.Maps, goos)
}

// gate reports whether a domain gate belongs in the environment: the preset
// granted the domain and at least one of its tokens applies on this platform.
func (p Preset) gate(prefix string, granted bool, goos string) bool {
	if !granted {
		return false
	}
	for _, token := range p.platformTokens(goos) {
		if strings.HasPrefix(token, prefix) {
			return true
		}
	}
	return false
}

// errOnlyMailTokens refuses the answer none for a custom list that grants
// Mail tokens only, because no capability would remain.
var errOnlyMailTokens = errors.New("the custom token list has only Mail tokens, so the answer none leaves no capability; name another token or a Mail address")

// WithoutMail returns the preset without its Mail tokens and its Mail gate.
// Setup uses it when the operator answers none to the Mail address question.
// A custom preset is built again from its other tokens, so the domain gates
// and the read-only switch follow them. A custom list of Mail tokens only is
// refused.
func (p Preset) WithoutMail() (Preset, error) {
	if !p.Mail {
		return p, nil
	}
	withoutMail := p
	withoutMail.Permissions = nonMailTokens(p.Permissions)
	withoutMail.DarwinPermissions = nonMailTokens(p.DarwinPermissions)
	withoutMail.MailPermissions = nil
	withoutMail.Mail = false
	withoutMail.MailConfirm = false
	if p.Name != CustomPresetName {
		return withoutMail, nil
	}
	if len(withoutMail.Permissions) == 0 {
		return Preset{}, errOnlyMailTokens
	}
	return CustomPreset(withoutMail.Permissions)
}

// nonMailTokens returns the tokens outside the Mail domain.
func nonMailTokens(tokens []string) []string {
	var kept []string
	for _, token := range tokens {
		if !strings.HasPrefix(token, "mail.") {
			kept = append(kept, token)
		}
	}
	return kept
}
