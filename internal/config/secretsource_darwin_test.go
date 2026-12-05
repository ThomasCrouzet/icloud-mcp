//go:build darwin

package config

import (
	"context"
	"strings"
	"testing"
)

// plainExitError reports a failed command without importing os/exec in a test.
type plainExitError struct{}

func (plainExitError) Error() string { return "exit status 1" }

func (plainExitError) ExitCode() int { return 1 }

func TestKeychainLookupArgsNeverCarryTheSecret(t *testing.T) {
	argv := KeychainLookupArgs("owner@example.invalid")
	want := []string{"find-generic-password", "-a", "owner@example.invalid", "-s", KeychainService, "-w"}
	if strings.Join(argv, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
}

func TestKeychainSourceReadsTheLookupOutput(t *testing.T) {
	original := keychainExec
	t.Cleanup(func() { keychainExec = original })
	var argv []string
	keychainExec = func(_ context.Context, path string, args ...string) ([]byte, error) {
		if path != securityTool {
			t.Fatalf("command path = %q", path)
		}
		argv = args
		return []byte("app-specific-password\n"), nil
	}

	source := CredentialSource{kind: sourceKeychain}
	secret, err := source.Resolve("owner@example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if secret != "app-specific-password" {
		t.Fatalf("secret = %q", secret)
	}
	if strings.Contains(strings.Join(argv, " "), secret) {
		t.Fatal("the secret appeared in argv")
	}
}

func TestKeychainSourceFailureCarriesNoOutput(t *testing.T) {
	original := keychainExec
	t.Cleanup(func() { keychainExec = original })
	keychainExec = func(context.Context, string, ...string) ([]byte, error) {
		return nil, plainExitError{}
	}

	source := CredentialSource{kind: sourceKeychain}
	_, err := source.Resolve("owner@example.invalid")
	if err == nil || !strings.Contains(err.Error(), "command_failed") {
		t.Fatalf("error = %v, want a command_failed reason", err)
	}
}

func TestSecretServiceSourceIsRefusedOnDarwin(t *testing.T) {
	source := CredentialSource{kind: sourceSecretService}
	_, err := source.Resolve("owner@example.invalid")
	if err == nil || !strings.Contains(err.Error(), "Linux only") {
		t.Fatalf("error = %v, want a platform refusal", err)
	}
}
