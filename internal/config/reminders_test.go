package config

import (
	"strings"
	"testing"
)

const remindersSecretSentinel = "reminders-secret-sentinel-9q"

// TestRemindersOnlyNeedsNoAppleIDCredentials proves that a configuration
// with only Reminders capabilities loads without ICLOUD_EMAIL and
// ICLOUD_PASSWORD.
func TestRemindersOnlyNeedsNoAppleIDCredentials(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_REMINDERS", "true")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "reminders.read,reminders.write,reminders.delete")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("reminders-only Load: %v", err)
	}
	set := cfg.Capabilities()
	want := CapabilitySet{RemindersRead: true, RemindersWrite: true, RemindersDelete: true}
	if set != want {
		t.Fatalf("capabilities = %+v, want %+v", set, want)
	}
	if cfg.Email != "" || cfg.Password != "" || !cfg.RemindersEnabled() {
		t.Fatalf("reminders-only config holds credentials or lacks Reminders: %+v", set)
	}
}

func TestRemindersLegacySwitchAddsReadsOnly(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_REMINDERS", "1")
	if _, err := Load(); err == nil {
		t.Fatal("legacy mode keeps Calendar and must still need Apple ID credentials")
	}
	t.Setenv("ICLOUD_EMAIL", "user@example.invalid")
	t.Setenv("ICLOUD_PASSWORD", "abcd-efgh-ijkl-mnop")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	set := cfg.Capabilities()
	if !set.CalendarRead || !set.RemindersRead || set.RemindersWrite || set.RemindersDelete {
		t.Fatalf("legacy capabilities = %+v", set)
	}
}

func TestRemindersReadOnlyRemovesMutations(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_REMINDERS", "true")
	t.Setenv("ICLOUD_MCP_READ_ONLY", "true")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "reminders.read,reminders.write,reminders.delete")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if set := cfg.Capabilities(); set != (CapabilitySet{RemindersRead: true}) {
		t.Fatalf("read-only capabilities = %+v", set)
	}
}

// TestRemindersDefaultConfigUnchanged proves that no Reminders capability
// appears without the new variable.
func TestRemindersDefaultConfigUnchanged(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.invalid")
	t.Setenv("ICLOUD_PASSWORD", "abcd-efgh-ijkl-mnop")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.EnableReminders || cfg.RemindersEnabled() || cfg.Capabilities() != (CapabilitySet{CalendarRead: true}) {
		t.Fatalf("default capabilities = %+v", cfg.Capabilities())
	}
}

// TestRemindersInvalidCombinationsAreRejectedWithoutSecrets checks the
// boot errors and proves that they hold no credential or caller value.
func TestRemindersInvalidCombinationsAreRejectedWithoutSecrets(t *testing.T) {
	cases := []struct {
		name, want string
		env        map[string]string
	}{
		{"token without switch", "ICLOUD_MCP_ENABLE_REMINDERS=true", map[string]string{"ICLOUD_MCP_PERMISSIONS": "calendar.read,reminders.write"}},
		{"bad boolean", "ICLOUD_MCP_ENABLE_REMINDERS", map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": remindersSecretSentinel}},
		{"unknown token", "unknown capability", map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_PERMISSIONS": "reminders.read,reminders." + remindersSecretSentinel}},
		{"bad scope id", "invalid reminder list identifier", map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_PERMISSIONS": "reminders.read", "ICLOUD_MCP_RESOURCE_SCOPES": "reminders.read=" + remindersSecretSentinel + " x"}},
		{"too many scope lists", "too many resources", map[string]string{"ICLOUD_MCP_ENABLE_REMINDERS": "true", "ICLOUD_MCP_PERMISSIONS": "reminders.read", "ICLOUD_MCP_RESOURCE_SCOPES": "reminders.read=" + strings.TrimSuffix(strings.Repeat("L,", 51), ",")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("ICLOUD_EMAIL", "user@example.invalid")
			t.Setenv("ICLOUD_PASSWORD", remindersSecretSentinel+"-password")
			for key, value := range c.env {
				t.Setenv(key, value)
			}
			_, err := Load()
			if err == nil {
				t.Fatal("invalid configuration loaded")
			}
			text := err.Error()
			if !strings.Contains(text, c.want) {
				t.Fatalf("error %q does not contain %q", text, c.want)
			}
			if strings.Contains(text, remindersSecretSentinel) || strings.Contains(text, "user@example.invalid") {
				t.Fatalf("error leaks a secret or caller value: %q", text)
			}
		})
	}
}

func TestRemindersResourceScopes(t *testing.T) {
	scopes, err := ParseResourceScopes("reminders.read=L1,L2;reminders.write=L1")
	if err != nil {
		t.Fatalf("ParseResourceScopes: %v", err)
	}
	if read, ok := scopes.Reminders(ResourceRemindersRead); !ok || strings.Join(read, ",") != "L1,L2" {
		t.Fatalf("read scope = %v %v", read, ok)
	}
	if write, ok := scopes.Reminders(ResourceRemindersWrite); !ok || strings.Join(write, ",") != "L1" {
		t.Fatalf("write scope = %v %v", write, ok)
	}
	if del, ok := scopes.Reminders(ResourceRemindersDelete); !ok || strings.Join(del, ",") != "L1" {
		t.Fatalf("delete scope falls back to write: %v %v", del, ok)
	}
	scopes, _ = ParseResourceScopes("reminders.read=L1")
	if write, ok := scopes.Reminders(ResourceRemindersWrite); !ok || write[0] != "L1" {
		t.Fatalf("write scope falls back to read: %v %v", write, ok)
	}
	scopes, _ = ParseResourceScopes("reminders.read=*")
	if _, ok := scopes.Reminders(ResourceRemindersRead); ok {
		t.Fatal("wildcard scope restricts")
	}
	for _, valid := range []string{"5B1C2D3E-0000-4000-8000-ABCDEF012345", "x:y/z@a+b=c.d_e-f"} {
		if !ValidReminderIdentifier(valid) {
			t.Errorf("valid id %q refused", valid)
		}
	}
	for _, invalid := range []string{"", "a b", "a,b", "a;b", "*", strings.Repeat("a", MaxReminderIdentifierBytes+1), "é"} {
		if ValidReminderIdentifier(invalid) {
			t.Errorf("invalid id %q accepted", invalid)
		}
	}
}

// TestRemindersListsTokens proves the list lifecycle tokens and their
// dependencies: both need reminders.read, and no reminder token implies them.
func TestRemindersListsTokens(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_REMINDERS", "true")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "reminders.read,reminders.lists,reminders.lists.delete")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := CapabilitySet{RemindersRead: true, RemindersLists: true, RemindersListsDelete: true}
	if set := cfg.Capabilities(); set != want {
		t.Fatalf("capabilities = %+v, want %+v", set, want)
	}

	// Without reminders.read the list tokens grant nothing.
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "reminders.lists,reminders.lists.delete")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if set := cfg.Capabilities(); set != (CapabilitySet{}) {
		t.Fatalf("list tokens without read = %+v, want empty", set)
	}

	// A reminder write or delete token does not grant a list tool.
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "reminders.read,reminders.write,reminders.delete")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if set := cfg.Capabilities(); set.RemindersLists || set.RemindersListsDelete {
		t.Fatalf("reminder tokens granted a list capability: %+v", set)
	}

	// Global read-only removes both.
	t.Setenv("ICLOUD_MCP_READ_ONLY", "true")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "reminders.read,reminders.lists,reminders.lists.delete")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if set := cfg.Capabilities(); set != (CapabilitySet{RemindersRead: true}) {
		t.Fatalf("read-only list capabilities = %+v", set)
	}
}

// TestRemindersListsScopes proves the two list scope actions and the delete
// fallback.
func TestRemindersListsScopes(t *testing.T) {
	scopes, err := ParseResourceScopes("reminders.lists=L1;reminders.lists.delete=L2")
	if err != nil {
		t.Fatalf("ParseResourceScopes: %v", err)
	}
	if lists, ok := scopes.Reminders(ResourceRemindersLists); !ok || lists[0] != "L1" {
		t.Fatalf("list scope = %v %v", lists, ok)
	}
	if del, ok := scopes.Reminders(ResourceRemindersListsDelete); !ok || del[0] != "L2" {
		t.Fatalf("list delete scope = %v %v", del, ok)
	}
	scopes, err = ParseResourceScopes("reminders.lists=L1")
	if err != nil {
		t.Fatalf("ParseResourceScopes: %v", err)
	}
	if del, ok := scopes.Reminders(ResourceRemindersListsDelete); !ok || del[0] != "L1" {
		t.Fatalf("list delete scope falls back to lists: %v %v", del, ok)
	}
	scopes, err = ParseResourceScopes("reminders.read=L1")
	if err != nil {
		t.Fatalf("ParseResourceScopes: %v", err)
	}
	if _, ok := scopes.Reminders(ResourceRemindersLists); ok {
		t.Fatal("a reminder read scope restricts the list scope")
	}
}
