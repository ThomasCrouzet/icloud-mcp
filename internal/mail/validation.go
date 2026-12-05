package mail

import (
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"
)

// RecipientPolicy is an immutable exact-address SMTP allowlist.
type RecipientPolicy struct {
	allowAll bool
	allowed  map[string]struct{}
}

// ParseRecipientPolicy parses literal "*" or a comma-separated list of
// unique plain addr-specs. Matching is ASCII case-insensitive.
func ParseRecipientPolicy(raw string) (RecipientPolicy, error) {
	raw = strings.TrimSpace(raw)
	if raw == "*" {
		return RecipientPolicy{allowAll: true}, nil
	}
	if raw == "" {
		return RecipientPolicy{}, fmt.Errorf("recipient policy cannot be empty")
	}
	parts := strings.Split(raw, ",")
	items := make([]string, 0, len(parts))
	for _, item := range parts {
		items = append(items, strings.TrimSpace(item))
	}
	return RecipientPolicyFromExact(items)
}

// RecipientPolicyFromExact builds a policy from boot-validated exact addresses
// (or a single "*"). Prefer this over re-parsing the raw environment string.
func RecipientPolicyFromExact(recipients []string) (RecipientPolicy, error) {
	if len(recipients) == 0 {
		return RecipientPolicy{}, fmt.Errorf("recipient policy cannot be empty")
	}
	if len(recipients) == 1 && recipients[0] == "*" {
		return RecipientPolicy{allowAll: true}, nil
	}
	policy := RecipientPolicy{allowed: make(map[string]struct{}, len(recipients))}
	for _, item := range recipients {
		item = strings.TrimSpace(item)
		if item == "" || item == "*" {
			return RecipientPolicy{}, fmt.Errorf("recipient policy contains an invalid item")
		}
		addr, err := validateAddrSpec(item)
		if err != nil {
			return RecipientPolicy{}, fmt.Errorf("recipient policy contains an invalid address")
		}
		key := canonicalAddrSpec(addr)
		if _, duplicate := policy.allowed[key]; duplicate {
			return RecipientPolicy{}, fmt.Errorf("recipient policy contains a duplicate address")
		}
		policy.allowed[key] = struct{}{}
	}
	return policy, nil
}

func (p RecipientPolicy) valid() bool {
	return p.allowAll || len(p.allowed) > 0
}

func (p RecipientPolicy) clone() RecipientPolicy {
	out := RecipientPolicy{allowAll: p.allowAll}
	if len(p.allowed) > 0 {
		out.allowed = make(map[string]struct{}, len(p.allowed))
		for address := range p.allowed {
			out.allowed[address] = struct{}{}
		}
	}
	return out
}

func (p RecipientPolicy) allows(address string) bool {
	if p.allowAll {
		return true
	}
	_, ok := p.allowed[canonicalAddrSpec(address)]
	return ok
}

// canonicalAddrSpec preserves the local-part bytes and folds only the ASCII
// domain, as RFC 5321 section 2.4 requires. The address must already be a
// validated plain addr-spec.
func canonicalAddrSpec(value string) string {
	at := strings.LastIndexByte(value, '@')
	if at < 0 {
		return value
	}
	return value[:at] + "@" + asciiLower(value[at+1:])
}

func asciiLower(value string) string {
	b := []byte(value)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func validateAddrSpec(value string) (string, error) {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\x00\r\n") || !utf8.ValidString(value) {
		return "", fmt.Errorf("invalid addr-spec")
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Name != "" || parsed.Address != value {
		return "", fmt.Errorf("invalid addr-spec")
	}
	if !strings.Contains(value, "@") || len(value) > 320 {
		return "", fmt.Errorf("invalid addr-spec")
	}
	return parsed.Address, nil
}

func validateMailbox(value string) error {
	if value == "" {
		return validationError("mailbox cannot be empty")
	}
	if len(value) > MaxMetadataString || !utf8.ValidString(value) || hasDisallowedControl(value, true) {
		return validationError(fmt.Sprintf("mailbox must be valid UTF-8 of at most %d bytes without control characters other than tab", MaxMetadataString))
	}
	return nil
}

// validateMailboxPath refuses a mailbox name that a hierarchy delimiter cannot
// split. A leading, trailing, or doubled delimiter leaves an empty segment, and
// the server answers such a name with an error or with an unintended mailbox.
func validateMailboxPath(name string, delimiters []rune) error {
	for _, delimiter := range delimiters {
		text := string(delimiter)
		if strings.HasPrefix(name, text) || strings.HasSuffix(name, text) || strings.Contains(name, text+text) {
			return validationError("mailbox name cannot contain an empty path segment")
		}
	}
	return nil
}

// validateRenameTarget refuses a rename that would move a mailbox below itself.
// Such a rename would make the mailbox a child of its own former self.
func validateRenameTarget(name, newName string, delimiters []rune) error {
	for _, delimiter := range delimiters {
		if strings.HasPrefix(newName, name+string(delimiter)) {
			return validationError("new_name cannot be a mailbox below name")
		}
	}
	return nil
}

func validateSearchValue(name, value string) error {
	if len(value) > MaxSearchValue || !utf8.ValidString(value) || hasDisallowedControl(value, false) {
		return validationError(fmt.Sprintf("%s must be valid UTF-8 of at most %d bytes without control characters", name, MaxSearchValue))
	}
	return nil
}

func hasDisallowedControl(value string, allowTab bool) bool {
	for _, r := range value {
		if r == 0x7f || r < 0x20 && (r != '\t' || !allowTab) {
			return true
		}
	}
	return false
}

func validateIdentity(mailbox string, uidValidity, uid uint32) error {
	if err := validateMailbox(mailbox); err != nil {
		return err
	}
	if uidValidity == 0 {
		return validationError("uid_validity must be non-zero")
	}
	if uid == 0 {
		return validationError("uid must be non-zero")
	}
	return nil
}

// supportedFlags is the closed set of flags set_message_flags may change.
var supportedFlags = map[MessageFlag]bool{
	FlagSeen: true, FlagFlagged: true, FlagAnswered: true,
	FlagForwarded: true, FlagJunk: true, FlagNotJunk: true,
}

func validateFlags(input SetFlagsInput) error {
	if err := validateIdentity(input.Mailbox, input.UIDValidity, input.UID); err != nil {
		return err
	}
	if input.Operation != FlagOperationAdd && input.Operation != FlagOperationRemove {
		return validationError("operation must be add or remove")
	}
	if len(input.Flags) == 0 && input.Color == "" {
		return validationError("flags or color is required")
	}
	if len(input.Flags) > len(supportedFlags) {
		return validationError("flags must contain one or more supported flags")
	}
	seen := make(map[MessageFlag]struct{}, len(input.Flags))
	for _, flag := range input.Flags {
		if !supportedFlags[flag] {
			return validationError("flags must contain only seen, flagged, answered, forwarded, junk, or not_junk")
		}
		if _, duplicate := seen[flag]; duplicate {
			return validationError("flags contain a duplicate value")
		}
		seen[flag] = struct{}{}
	}
	if input.Color != "" {
		if _, ok := ColorKeywords(input.Color); !ok {
			return validationError("color must be red, orange, yellow, green, blue, purple, or gray")
		}
	}
	delta := protocolDelta(input)
	if len(delta) == 0 {
		return validationError("flags or color must change at least one keyword")
	}
	if len(delta) > MaxFlagsPerStore {
		return validationError("flags delta is too large")
	}
	return nil
}

func truncateUTF8(value string, max int) string {
	if len(value) <= max {
		return value
	}
	value = value[:max]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
}
