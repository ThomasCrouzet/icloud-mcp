//go:build linux

package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSecretTool installs an executable secret-tool on PATH so that the
// resolver reaches the command seam.
func fakeSecretTool(t *testing.T) {
	t.Helper()
	directory := t.TempDir()
	path := filepath.Join(directory, secretToolName)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
}

func TestSecretServiceSourceReadsTheLookupOutput(t *testing.T) {
	fakeSecretTool(t)
	original := secretToolExec
	t.Cleanup(func() { secretToolExec = original })
	var argv []string
	secretToolExec = func(_ context.Context, path string, args ...string) ([]byte, error) {
		if !strings.HasSuffix(path, secretToolName) {
			t.Fatalf("command path = %q", path)
		}
		argv = args
		return []byte("app-specific-password\n"), nil
	}

	source := CredentialSource{kind: sourceSecretService}
	secret, err := source.Resolve("owner@example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if secret != "app-specific-password" {
		t.Fatalf("secret = %q", secret)
	}
	want := []string{"lookup", "service", KeychainService, "account", "owner@example.invalid"}
	if strings.Join(argv, " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %v, want %v", argv, want)
	}
}

func TestSecretServiceSourceFailureCarriesNoOutput(t *testing.T) {
	fakeSecretTool(t)
	original := secretToolExec
	t.Cleanup(func() { secretToolExec = original })
	secretToolExec = func(context.Context, string, ...string) ([]byte, error) {
		return nil, os.ErrPermission
	}

	source := CredentialSource{kind: sourceSecretService}
	_, err := source.Resolve("owner@example.invalid")
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("error = %v, want an unavailable reason", err)
	}
}

func TestKeychainSourceIsRefusedOnLinux(t *testing.T) {
	source := CredentialSource{kind: sourceKeychain}
	_, err := source.Resolve("owner@example.invalid")
	if err == nil || !strings.Contains(err.Error(), "macOS only") {
		t.Fatalf("error = %v, want a platform refusal", err)
	}
}
