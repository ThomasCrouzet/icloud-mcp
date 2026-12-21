package config

import (
	"fmt"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const resourceScopesEnvVar = "ICLOUD_MCP_RESOURCE_SCOPES"

const (
	ResourceCalendarRead   = "calendar.read"
	ResourceCalendarWrite  = "calendar.write"
	ResourceCalendarDelete = "calendar.delete"
	ResourceContactsRead   = "contacts.read"
	ResourceContactsWrite  = "contacts.write"
	ResourceContactsDelete = "contacts.delete"
	ResourceMailRead       = "mail.read"
	ResourceMailMutate     = "mail.mutate"
	ResourceMailArchive    = "mail.archive"
	// Mailbox lifecycle scopes name the mailboxes that a mailbox tool may
	// create, rename, or delete.
	ResourceMailMailboxesWrite  = "mail.mailboxes.write"
	ResourceMailMailboxesDelete = "mail.mailboxes.delete"

	ResourceRemindersRead   = "reminders.read"
	ResourceRemindersWrite  = "reminders.write"
	ResourceRemindersDelete = "reminders.delete"
	// Reminder list scopes name the lists that a list tool may change.
	ResourceRemindersLists       = "reminders.lists"
	ResourceRemindersListsDelete = "reminders.lists.delete"

	// Drive scopes name folders inside the iCloud Drive root.
	ResourceDriveRead   = "drive.read"
	ResourceDriveWrite  = "drive.write"
	ResourceDriveDelete = "drive.delete"

	// Photos scopes name albums of the photo library.
	ResourcePhotosRead  = "photos.read"
	ResourcePhotosWrite = "photos.write"

	// Music scopes name library playlists. Only music.write takes a scope: a
	// mistaken add cannot be undone, so the scope exists from the first release.
	ResourceMusicWrite = "music.write"
)

var resourceScopeKeys = map[string]bool{
	ResourceCalendarRead: true, ResourceCalendarWrite: true, ResourceCalendarDelete: true,
	ResourceContactsRead: true, ResourceContactsWrite: true, ResourceContactsDelete: true,
	ResourceMailRead: true, ResourceMailMutate: true, ResourceMailArchive: true,
	ResourceMailMailboxesWrite: true, ResourceMailMailboxesDelete: true,
	ResourceRemindersRead: true, ResourceRemindersWrite: true, ResourceRemindersDelete: true,
	ResourceRemindersLists: true, ResourceRemindersListsDelete: true,
	ResourceDriveRead: true, ResourceDriveWrite: true, ResourceDriveDelete: true,
	ResourcePhotosRead: true, ResourcePhotosWrite: true,
	ResourceMusicWrite: true,
}

// ResourceScopes is an immutable boot-time resource allowlist. Its zero value
// imposes no restriction. A configured action with no matching resources is
// still fail-closed at the operation path.
type ResourceScopes struct {
	configured bool
	values     map[string][]string
}

// ParseResourceScopes parses ICLOUD_MCP_RESOURCE_SCOPES.
//
// Grammar: action=value[,value...][;action=value...]
// A single value "*" means no restriction for that action.
func ParseResourceScopes(value string) (ResourceScopes, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return ResourceScopes{}, nil
	}
	scopes := ResourceScopes{configured: true, values: make(map[string][]string)}
	entries := strings.Split(value, ";")
	if len(entries) > 64 {
		return ResourceScopes{}, fmt.Errorf("invalid %s: too many entries", resourceScopesEnvVar)
	}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return ResourceScopes{}, fmt.Errorf("invalid %s: empty entry", resourceScopesEnvVar)
		}
		equals := strings.IndexByte(entry, '=')
		if equals <= 0 || equals == len(entry)-1 {
			return ResourceScopes{}, fmt.Errorf("invalid %s: expected action=value", resourceScopesEnvVar)
		}
		key := strings.TrimSpace(entry[:equals])
		if !resourceScopeKeys[key] {
			return ResourceScopes{}, fmt.Errorf("invalid %s: unknown action", resourceScopesEnvVar)
		}
		if _, duplicate := scopes.values[key]; duplicate {
			return ResourceScopes{}, fmt.Errorf("invalid %s: duplicate action", resourceScopesEnvVar)
		}
		raw := strings.TrimSpace(entry[equals+1:])
		if raw == "*" {
			scopes.values[key] = []string{"*"}
			continue
		}
		if strings.Contains(raw, "*") {
			return ResourceScopes{}, fmt.Errorf("invalid %s: wildcard is valid only as the complete value", resourceScopesEnvVar)
		}
		parts := strings.Split(raw, ",")
		if len(parts) > 64 || strings.HasPrefix(key, "reminders.") && len(parts) > MaxReminderScopeLists {
			return ResourceScopes{}, fmt.Errorf("invalid %s: too many resources", resourceScopesEnvVar)
		}
		seen := make(map[string]bool, len(parts))
		values := make([]string, 0, len(parts))
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" || len(part) > 1024 || strings.ContainsAny(part, "\r\n\x00") {
				return ResourceScopes{}, fmt.Errorf("invalid %s: empty or invalid resource", resourceScopesEnvVar)
			}
			if strings.HasPrefix(key, "drive.") {
				part = normaliseDriveScope(part)
			}
			if strings.HasPrefix(key, "calendar.") && !validScopeCalendarPath(part) {
				return ResourceScopes{}, fmt.Errorf("invalid %s: invalid calendar path", resourceScopesEnvVar)
			}
			if strings.HasPrefix(key, "reminders.") && !ValidReminderIdentifier(part) {
				return ResourceScopes{}, fmt.Errorf("invalid %s: invalid reminder list identifier", resourceScopesEnvVar)
			}
			if strings.HasPrefix(key, "drive.") && !ValidDriveScopePath(part) {
				return ResourceScopes{}, fmt.Errorf("invalid %s: invalid Drive folder path", resourceScopesEnvVar)
			}
			if strings.HasPrefix(key, "photos.") && !ValidReminderIdentifier(part) {
				return ResourceScopes{}, fmt.Errorf("invalid %s: invalid album identifier", resourceScopesEnvVar)
			}
			if strings.HasPrefix(key, "music.") && !ValidMusicIdentifier(part) {
				return ResourceScopes{}, fmt.Errorf("invalid %s: invalid playlist identifier", resourceScopesEnvVar)
			}
			if seen[part] {
				return ResourceScopes{}, fmt.Errorf("invalid %s: duplicate resource", resourceScopesEnvVar)
			}
			seen[part] = true
			values = append(values, part)
		}
		scopes.values[key] = values
	}
	return scopes, nil
}

func validScopeCalendarPath(value string) bool {
	if value == "" || len(value) > 1024 || !strings.HasPrefix(value, "/") || strings.Contains(value, "://") || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

// Configured reports whether any resource scope was set.
func (s ResourceScopes) Configured() bool { return s.configured }

func (s ResourceScopes) forAction(action string, fallbacks ...string) ([]string, bool) {
	if !s.configured {
		return nil, false
	}
	for _, candidate := range append([]string{action}, fallbacks...) {
		if candidate == "" {
			continue
		}
		if values, ok := s.values[candidate]; ok {
			if len(values) == 1 && values[0] == "*" {
				return nil, false
			}
			return append([]string(nil), values...), true
		}
	}
	return nil, false
}

// Calendar returns the configured resources for one Calendar action. Delete
// falls back to write when no delete scope is set.
func (s ResourceScopes) Calendar(action string) ([]string, bool) {
	if action == ResourceCalendarWrite {
		return s.forAction(action, ResourceCalendarRead)
	}
	if action == ResourceCalendarDelete {
		return s.forAction(action, ResourceCalendarWrite, ResourceCalendarRead)
	}
	return s.forAction(action)
}

// Contacts returns the configured resources for one Contacts action. Delete
// falls back to write when no delete scope is set.
func (s ResourceScopes) Contacts(action string) ([]string, bool) {
	if action == ResourceContactsWrite {
		return s.forAction(action, ResourceContactsRead)
	}
	if action == ResourceContactsDelete {
		return s.forAction(action, ResourceContactsWrite, ResourceContactsRead)
	}
	return s.forAction(action)
}

// Reminders returns the configured list identifiers for one Reminders action.
// Delete falls back to write, and write falls back to read. A list scope does
// not fall back to a reminder scope: the list tools own their own names, and a
// reminder write scope cannot authorize a new list.
func (s ResourceScopes) Reminders(action string) ([]string, bool) {
	switch action {
	case ResourceRemindersWrite:
		return s.forAction(action, ResourceRemindersRead)
	case ResourceRemindersDelete:
		return s.forAction(action, ResourceRemindersWrite, ResourceRemindersRead)
	case ResourceRemindersListsDelete:
		return s.forAction(action, ResourceRemindersLists)
	default:
		return s.forAction(action)
	}
}

// Drive returns the configured folders for one Drive action. Delete falls back
// to write, and write falls back to read.
func (s ResourceScopes) Drive(action string) ([]string, bool) {
	switch action {
	case ResourceDriveWrite:
		return s.forAction(action, ResourceDriveRead)
	case ResourceDriveDelete:
		return s.forAction(action, ResourceDriveWrite, ResourceDriveRead)
	default:
		return s.forAction(action)
	}
}

// Photos returns the configured albums for one Photos action. Write falls back
// to read.
func (s ResourceScopes) Photos(action string) ([]string, bool) {
	if action == ResourcePhotosWrite {
		return s.forAction(action, ResourcePhotosRead)
	}
	return s.forAction(action)
}

// Music returns the configured playlists for one Music action.
func (s ResourceScopes) Music(action string) ([]string, bool) {
	return s.forAction(action)
}

// MaxMusicIdentifierBytes bounds an Apple Music library playlist identifier.
const MaxMusicIdentifierBytes = 64

// ValidMusicIdentifier accepts an Apple Music identifier: 1 to 64 bytes of
// ASCII letters, digits, and the characters . _ and -. A slash or query
// character never passes, because an identifier goes into a request path.
func ValidMusicIdentifier(value string) bool {
	if value == "" || len(value) > MaxMusicIdentifierBytes {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == '_' || c == '-':
		default:
			return false
		}
	}
	return true
}

// ValidDriveScopePath accepts a Drive folder scope: an absolute path inside
// the iCloud Drive root, with no parent segment and no scheme.
func ValidDriveScopePath(value string) bool {
	return validScopeCalendarPath(value)
}

// normaliseDriveScope returns the canonical form of one Drive folder scope.
// The value is Unicode NFC, so a decomposed name matches the NFC path of a
// tool call, and it carries no trailing slash, because the scope check
// compares whole components.
func normaliseDriveScope(value string) string {
	value = norm.NFC.String(value)
	for len(value) > 1 && strings.HasSuffix(value, "/") {
		value = value[:len(value)-1]
	}
	return value
}

// MaxReminderScopeLists is the protocol maximum of list_ids in one search.
const MaxReminderScopeLists = 50

// MaxReminderIdentifierBytes bounds a Reminders list or item identifier.
const MaxReminderIdentifierBytes = 256

// ValidReminderIdentifier accepts an EventKit list or item identifier: 1 to
// 256 bytes of ASCII letters, digits, and the characters . _ : @ + = / and -.
// The set excludes the scope separators, spaces, and controls.
func ValidReminderIdentifier(value string) bool {
	if value == "" || len(value) > MaxReminderIdentifierBytes {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("._:@+=/-", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// Mail returns the configured resources for one Mail action.
func (s ResourceScopes) Mail(action string) ([]string, bool) {
	switch action {
	case ResourceMailMutate:
		return s.forAction(action, ResourceMailRead)
	case ResourceMailArchive:
		return s.forAction(action, ResourceMailMutate, ResourceMailRead)
	case ResourceMailMailboxesWrite:
		return s.forAction(action, ResourceMailMutate, ResourceMailRead)
	case ResourceMailMailboxesDelete:
		return s.forAction(action, ResourceMailMailboxesWrite, ResourceMailMutate, ResourceMailRead)
	default:
		return s.forAction(action)
	}
}
