//go:build darwin

package onboard

import (
	"context"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

func TestKeychainAddArgsPromptForThePassword(t *testing.T) {
	argv := KeychainAddArgs("owner@example.invalid")
	if len(argv) == 0 || argv[len(argv)-1] != "-w" {
		t.Fatalf("the last argument must be the prompting -w: %v", argv)
	}
	if strings.Join(argv, " ") != "add-generic-password -a owner@example.invalid -s "+config.KeychainService+" -U -w" {
		t.Fatalf("argv = %v", argv)
	}
	if KeychainPromptFeed("secret-value") != "secret-value\nsecret-value\n" {
		t.Fatalf("feed = %q", KeychainPromptFeed("secret-value"))
	}
}

func TestKeychainSaveSendsTheSecretOnStandardInput(t *testing.T) {
	var stdin string
	var argv []string
	store := KeychainStore{run: func(_ context.Context, input, path string, args ...string) error {
		stdin, argv = input, args
		if path != securityTool {
			t.Fatalf("command path = %q", path)
		}
		return nil
	}}
	if err := store.Save("owner@example.invalid", "app-specific-password"); err != nil {
		t.Fatal(err)
	}
	if stdin != "app-specific-password\napp-specific-password\n" {
		t.Fatalf("standard input = %q", stdin)
	}
	if strings.Contains(strings.Join(argv, " "), "app-specific-password") {
		t.Fatalf("the secret appeared in argv: %v", argv)
	}
	if store.CredentialSource() != config.CredentialSourceKeychain {
		t.Fatalf("CredentialSource = %q", store.CredentialSource())
	}
}

func TestKeychainSaveReportsACommandFailure(t *testing.T) {
	store := KeychainStore{run: func(context.Context, string, string, ...string) error {
		return plainExitError{}
	}}
	err := store.Save("owner@example.invalid", "app-specific-password")
	if err == nil || !strings.Contains(err.Error(), "command_failed") {
		t.Fatalf("error = %v, want a command_failed reason", err)
	}
}

func TestSecretServiceStoreIsRefusedOnDarwin(t *testing.T) {
	if _, err := StoreByName(CredentialStoreSecretService, ""); err == nil {
		t.Fatal("the Secret Service store was accepted on macOS")
	}
}

// plainExitError reports a failed command without importing os/exec in a test.
type plainExitError struct{}

func (plainExitError) Error() string { return "exit status 1" }

func (plainExitError) ExitCode() int { return 1 }
