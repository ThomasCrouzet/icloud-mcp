//go:build linux

package onboard

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

func TestSecretToolStoreArgsCarryNoSecret(t *testing.T) {
	argv := SecretToolStoreArgs("owner@example.invalid")
	want := []string{"store", "--label", secretServiceLabel, "service", config.KeychainService, "account", "owner@example.invalid"}
	if strings.Join(argv, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
	if SecretToolPromptFeed("secret-value") != "secret-value\n" {
		t.Fatalf("feed = %q", SecretToolPromptFeed("secret-value"))
	}
}

func TestSecretServiceSaveSendsTheSecretOnStandardInput(t *testing.T) {
	directory := t.TempDir()
	tool := filepath.Join(directory, secretToolName)
	if err := writeExecutable(tool); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)

	var stdin string
	var argv []string
	store := SecretServiceStore{run: func(_ context.Context, input, path string, args ...string) error {
		stdin, argv = input, args
		if path != tool {
			t.Fatalf("command path = %q", path)
		}
		return nil
	}}
	if err := store.Save("owner@example.invalid", "app-specific-password"); err != nil {
		t.Fatal(err)
	}
	if stdin != "app-specific-password\n" {
		t.Fatalf("standard input = %q", stdin)
	}
	if strings.Contains(strings.Join(argv, " "), "app-specific-password") {
		t.Fatalf("the secret appeared in argv: %v", argv)
	}
	if store.CredentialSource() != config.CredentialSourceSecretService {
		t.Fatalf("CredentialSource = %q", store.CredentialSource())
	}
}

func TestSecretServiceSaveReportsAMissingTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	store := NewSecretServiceStore()
	err := store.Save("owner@example.invalid", "app-specific-password")
	if err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("error = %v, want a missing tool reason", err)
	}
}

func TestSecretServiceSaveRejectsAControlCharacterSecret(t *testing.T) {
	store := SecretServiceStore{run: func(context.Context, string, string, ...string) error { return nil }}
	if err := store.Save("owner@example.invalid", "two\nlines"); err == nil {
		t.Fatal("a secret with a newline was accepted")
	}
}

func TestKeychainStoreIsRefusedOnLinux(t *testing.T) {
	if _, err := StoreByName(CredentialStoreKeychain, ""); err == nil {
		t.Fatal("the keychain store was accepted on Linux")
	}
}
