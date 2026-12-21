package onboard

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// Product variable names that the generator writes. The server validates the
// same names, and scripts/check_docs.py compares them with .env.example.
const (
	envEmail              = "ICLOUD_EMAIL"
	envCredentialSource   = "ICLOUD_MCP_CREDENTIAL_SOURCE" //nolint:gosec // G101: a variable name, not a credential value.
	envReadOnly           = "ICLOUD_MCP_READ_ONLY"
	envPermissions        = "ICLOUD_MCP_PERMISSIONS"
	envContacts           = "ICLOUD_MCP_ENABLE_CONTACTS"
	envMail               = "ICLOUD_MCP_ENABLE_MAIL"
	envReminders          = "ICLOUD_MCP_ENABLE_REMINDERS"
	envDrive              = "ICLOUD_MCP_ENABLE_DRIVE"
	envPhotos             = "ICLOUD_MCP_ENABLE_PHOTOS"
	envMaps               = "ICLOUD_MCP_ENABLE_MAPS"
	envMailAddress        = "ICLOUD_MAIL_ADDRESS"
	envDraftsMailbox      = "ICLOUD_MCP_DRAFTS_MAILBOX"
	envSMTPRecipients     = "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS"
	envDefaultTimezone    = "ICLOUD_MCP_DEFAULT_TZ"
	envValidationPassword = "ICLOUD_PASSWORD"
)

// defaultDraftsMailbox is the Drafts mailbox name for iCloud, which sets no
// SPECIAL-USE \Drafts attribute.
const defaultDraftsMailbox = "Drafts"

// validationSecret stands in for the real password when the generator checks
// the shape of a configuration. It is never written anywhere.
const validationSecret = "setup-validation-secret"

// Variable is one environment entry of a generated configuration.
type Variable struct {
	Name  string
	Value string
}

// EnvironmentOptions are the inputs of a generated configuration.
type EnvironmentOptions struct {
	// AppleID is the Calendar and Contacts identity.
	AppleID string
	// MailAddress is the confirmed iCloud Mail address. Empty keeps Mail off
	// for a preset that asks for the confirmation. The full and custom presets
	// fall back to the Apple ID.
	MailAddress string
	// CredentialSource is the accepted ICLOUD_MCP_CREDENTIAL_SOURCE value.
	CredentialSource string
	// AllowedRecipients is required as soon as the token list contains
	// mail.send: the server refuses to boot without a recipient policy.
	AllowedRecipients string
	// DefaultTimezone is optional. It sets ICLOUD_MCP_DEFAULT_TZ.
	DefaultTimezone string
	// Goos selects the platform-specific tokens. Empty means the host
	// platform.
	Goos string
}

// MailAddressCopyNote tells the operator that a preset copied the Apple
// Account email into ICLOUD_MAIL_ADDRESS. It names no address.
const MailAddressCopyNote = "Mail address set to the Apple Account email. Use --mail-address if your iCloud Mail address differs."

// CopiesAppleIDToMail reports whether Environment copies the Apple Account
// email into the Mail address: the preset grants Mail without the address
// confirmation, and the operator named no Mail address.
func (p Preset) CopiesAppleIDToMail(mailAddress string) bool {
	return p.Mail && !p.MailConfirm && strings.TrimSpace(mailAddress) == ""
}

// Environment renders the product variables of one preset. The result is
// sorted by name and contains no secret.
func (p Preset) Environment(options EnvironmentOptions) ([]Variable, error) {
	goos := options.Goos
	if goos == "" {
		goos = hostPlatform()
	}
	mailAddress := ""
	if p.Mail {
		mailAddress = strings.TrimSpace(options.MailAddress)
		if p.CopiesAppleIDToMail(mailAddress) {
			mailAddress = strings.TrimSpace(options.AppleID)
		}
	}
	tokens := p.Tokens(goos, mailAddress != "")
	if len(tokens) == 0 {
		return nil, fmt.Errorf("preset %s grants no capability token", p.Name)
	}
	if strings.TrimSpace(options.AppleID) == "" {
		return nil, fmt.Errorf("an Apple ID is required to generate a configuration")
	}
	if strings.TrimSpace(options.CredentialSource) == "" {
		return nil, fmt.Errorf("a credential source is required to generate a configuration")
	}
	hasSend := containsToken(tokens, "mail.send")
	if hasSend && strings.TrimSpace(options.AllowedRecipients) == "" {
		return nil, fmt.Errorf("mail.send needs exact allowed recipients")
	}

	variables := []Variable{
		{Name: envEmail, Value: options.AppleID},
		{Name: envCredentialSource, Value: options.CredentialSource},
		{Name: envReadOnly, Value: boolValue(p.ReadOnly)},
		{Name: envPermissions, Value: strings.Join(tokens, ",")},
		{Name: envContacts, Value: boolValue(p.Contacts)},
		{Name: envMail, Value: boolValue(mailAddress != "")},
	}
	if p.RemindersGate(goos) {
		variables = append(variables, Variable{Name: envReminders, Value: "true"})
	}
	if p.DriveGate(goos) {
		variables = append(variables, Variable{Name: envDrive, Value: "true"})
	}
	if p.PhotosGate(goos) {
		variables = append(variables, Variable{Name: envPhotos, Value: "true"})
	}
	if p.MapsGate(goos) {
		variables = append(variables, Variable{Name: envMaps, Value: "true"})
	}
	if mailAddress != "" {
		variables = append(variables, Variable{Name: envMailAddress, Value: mailAddress})
	}
	if containsToken(tokens, "mail.drafts") {
		variables = append(variables, Variable{Name: envDraftsMailbox, Value: defaultDraftsMailbox})
	}
	if hasSend {
		variables = append(variables, Variable{Name: envSMTPRecipients, Value: options.AllowedRecipients})
	}
	if options.DefaultTimezone != "" {
		variables = append(variables, Variable{Name: envDefaultTimezone, Value: options.DefaultTimezone})
	}
	sort.Slice(variables, func(i, j int) bool { return variables[i].Name < variables[j].Name })
	return variables, nil
}

// ValidateEnvironment loads one generated environment with the server
// configuration loader, so a configuration that cannot boot is never printed
// or written. The secret is a placeholder because only the shape is checked.
func ValidateEnvironment(variables []Variable) error {
	values := make(map[string]string, len(variables)+1)
	for _, variable := range variables {
		values[variable.Name] = variable.Value
	}
	delete(values, envCredentialSource)
	values[envValidationPassword] = validationSecret
	return validateValues(values)
}

// ValidateSecret checks the real app-specific password against the same
// loader, so a short or malformed secret fails before it reaches a store.
func ValidateSecret(variables []Variable, secret string) error {
	values := make(map[string]string, len(variables)+1)
	for _, variable := range variables {
		values[variable.Name] = variable.Value
	}
	delete(values, envCredentialSource)
	values[envValidationPassword] = secret
	return validateValues(values)
}

// validateValues runs the server configuration loader over one map. The error
// text never contains a secret, because the loader sanitizes it.
func validateValues(values map[string]string) error {
	if _, err := config.LoadFrom(func(key string) string { return values[key] }); err != nil {
		return err
	}
	return nil
}

// PermissionsValue returns the sorted, de-duplicated permission value of one
// custom token list.
func PermissionsValue(tokens []string) (string, error) {
	seen := make(map[string]struct{}, len(tokens))
	unique := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			return "", fmt.Errorf("empty capability token")
		}
		if _, duplicate := seen[token]; duplicate {
			continue
		}
		seen[token] = struct{}{}
		unique = append(unique, token)
	}
	if len(unique) == 0 {
		return "", fmt.Errorf("no capability token")
	}
	if _, err := config.ParsePermissions(strings.Join(unique, ",")); err != nil {
		return "", err
	}
	return strings.Join(unique, ","), nil
}

// CustomPreset builds a preset from an operator token list. The domain gates
// follow the tokens, and global read-only stays off only when the list grants
// an effect.
func CustomPreset(tokens []string) (Preset, error) {
	value, err := PermissionsValue(tokens)
	if err != nil {
		return Preset{}, err
	}
	preset := Preset{Name: CustomPresetName, Summary: "The exact capability tokens you name.", ReadOnly: true}
	for _, token := range strings.Split(value, ",") {
		preset.Permissions = append(preset.Permissions, token)
		switch {
		case strings.HasPrefix(token, "contacts."):
			preset.Contacts = true
		case strings.HasPrefix(token, "mail."):
			preset.Mail = true
		case strings.HasPrefix(token, "reminders."):
			preset.Reminders = true
		case strings.HasPrefix(token, "drive."):
			preset.Drive = true
		case strings.HasPrefix(token, "photos."):
			preset.Photos = true
		case strings.HasPrefix(token, "maps."):
			preset.Maps = true
		}
		if _, read := readOnlyTokens[token]; !read {
			preset.ReadOnly = false
		}
	}
	return preset, nil
}

// readOnlyTokens names the tokens that grant no effect.
var readOnlyTokens = map[string]struct{}{
	"calendar.read":         {},
	"contacts.read":         {},
	"mail.read":             {},
	"mail.attachments.read": {},
	"reminders.read":        {},
	"drive.read":            {},
	"photos.read":           {},
	// maps.read changes nothing in the account. It sends text to Apple, which
	// the Maps description and docs/maps.md state.
	"maps.read": {},
}

func containsToken(tokens []string, wanted string) bool {
	for _, token := range tokens {
		if token == wanted {
			return true
		}
	}
	return false
}

// hostPlatform returns the target platform of this binary.
func hostPlatform() string { return runtime.GOOS }

func boolValue(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
