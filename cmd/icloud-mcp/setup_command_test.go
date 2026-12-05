package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

// stubSetup replaces the setup dependencies for one test.
func stubSetup(t *testing.T, store *commandStore, probe onboard.CredentialProbe, doctor int) {
	t.Helper()
	originalProbe, originalDoctor, originalStore := setupProbe, setupDoctor, setupStore
	t.Cleanup(func() { setupProbe, setupDoctor, setupStore = originalProbe, originalDoctor, originalStore })
	setupProbe = probe
	setupDoctor = func([]onboard.Variable, string, io.Writer) int { return doctor }
	setupStore = func(string, string) (onboard.SecretStore, error) { return store, nil }
}

func TestSetupCommandNonInteractive(t *testing.T) {
	store := &commandStore{kind: onboard.CredentialStoreKeychain, source: "keychain"}
	stubSetup(t, store, func(string, string) onboard.ProbeResult { return onboard.ProbeResult{Status: "ready"} }, 0)
	var stdout, stderr bytes.Buffer
	code := runSetupCommand([]string{
		"--non-interactive", "--email", "owner@example.invalid", "--preset", "read-only",
		"--host", "claude-code", "--command", "/usr/local/bin/icloud-mcp",
	}, writeInput(t, "app-specific-password\n"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if !store.saved || store.secret != "app-specific-password" {
		t.Fatal("the command stored no password")
	}
	if !strings.Contains(stdout.String(), "mcpServers") {
		t.Fatalf("the command printed no host block: %s", stdout.String())
	}
	for _, output := range []string{stdout.String(), stderr.String()} {
		if strings.Contains(output, "app-specific-password") {
			t.Fatal("the command printed the secret")
		}
	}
}

func TestSetupCommandStopsOnAFailedProbe(t *testing.T) {
	store := &commandStore{kind: onboard.CredentialStoreKeychain, source: "keychain"}
	stubSetup(t, store, func(string, string) onboard.ProbeResult {
		return onboard.ProbeResult{Status: "authentication_failed", Code: "authentication"}
	}, 0)
	var stdout, stderr bytes.Buffer
	code := runSetupCommand([]string{
		"--non-interactive", "--email", "owner@example.invalid",
	}, writeInput(t, "app-specific-password\n"), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if store.saved {
		t.Fatal("the command stored a password after a failed probe")
	}
	if !strings.Contains(stderr.String(), "credential check failed") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestSetupCommandReportsADoctorFailure(t *testing.T) {
	store := &commandStore{kind: onboard.CredentialStoreFile, source: "file:/tmp/password"}
	stubSetup(t, store, func(string, string) onboard.ProbeResult { return onboard.ProbeResult{Status: "ready"} }, 1)
	var stdout, stderr bytes.Buffer
	code := runSetupCommand([]string{
		"--non-interactive", "--email", "owner@example.invalid", "--host", "generic",
		"--command", "/usr/local/bin/icloud-mcp",
	}, writeInput(t, "app-specific-password\n"), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit = %d, want the doctor status", code)
	}
}

func TestSetupCommandRejectsABadFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runSetupCommand([]string{"--unknown"}, writeInput(t, ""), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "usage: icloud-mcp setup") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestDoctorFromEnvReportsAConfigurationError(t *testing.T) {
	var stdout bytes.Buffer
	code := runDoctorFromEnv([]onboard.Variable{{Name: "ICLOUD_MCP_READ_ONLY", Value: "yes"}}, "app-specific-password", &stdout)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "doctor:") {
		t.Fatalf("stdout = %s", stdout.String())
	}
}
