package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// credentialEnv returns a lookup over one environment map.
func credentialEnv(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

// readOnlyIdentity is a minimal Calendar configuration.
func readOnlyIdentity(source string) map[string]string {
	return map[string]string{
		emailEnvVar:            "owner@example.invalid",
		readOnlyEnvVar:         "true",
		permissionsEnvVar:      "calendar.read",
		credentialSourceEnvVar: source,
	}
}

func TestParseCredentialSource(t *testing.T) {
	valid := map[string]string{
		"":                           "",
		"keychain":                   CredentialSourceKeychain,
		" secret-service ":           CredentialSourceSecretService,
		"file:/run/secrets/password": "file",
	}
	for value, kind := range valid {
		source, err := ParseCredentialSource(value)
		if err != nil {
			t.Fatalf("ParseCredentialSource(%q) error: %v", value, err)
		}
		if source.Kind() != kind {
			t.Fatalf("ParseCredentialSource(%q).Kind() = %q, want %q", value, source.Kind(), kind)
		}
		if source.Configured() != (kind != "") {
			t.Fatalf("ParseCredentialSource(%q).Configured() = %t", value, source.Configured())
		}
	}

	invalid := []string{
		"keyring",
		"file:",
		"file:../secrets/password",
		"keychain:/service",
		"FILE:/run/secrets/password",
	}
	for _, value := range invalid {
		if _, err := ParseCredentialSource(value); err == nil {
			t.Fatalf("ParseCredentialSource(%q) accepted an invalid value", value)
		}
	}
}

// TestLoadFromShortStoredSecretNamesTheCredentialSource proves that a short
// secret from a store is reported against ICLOUD_MCP_CREDENTIAL_SOURCE, not
// against ICLOUD_PASSWORD, which a store keeps unset.
func TestLoadFromShortStoredSecretNamesTheCredentialSource(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "password")
	writeCredential(t, path, "short\n", 0o600)

	_, err := LoadFrom(credentialEnv(readOnlyIdentity("file:" + path)))
	if err == nil {
		t.Fatal("a short stored secret was accepted")
	}
	if !strings.Contains(err.Error(), credentialSourceEnvVar) {
		t.Fatalf("error = %v, want it to name %s", err, credentialSourceEnvVar)
	}
	if strings.Contains(err.Error(), passwordEnvVar) {
		t.Fatalf("error = %v names %s, which is unset", err, passwordEnvVar)
	}
	if strings.Contains(err.Error(), directory) {
		t.Fatalf("error leaked the credential path: %v", err)
	}
}

// TestParseCredentialSourceRefusesARelativePath proves that a file: source
// names an absolute path, because the MCP host chooses the working directory.
func TestParseCredentialSourceRefusesARelativePath(t *testing.T) {
	for _, value := range []string{"file:secret.txt", "file:secrets/password", "file:./password", "file:~/password"} {
		source, err := ParseCredentialSource(value)
		if err == nil {
			t.Errorf("ParseCredentialSource(%q) accepted a relative path as %q", value, source.Kind())
			continue
		}
		if !strings.Contains(err.Error(), "absolute") {
			t.Errorf("ParseCredentialSource(%q) error = %v, want an absolute path refusal", value, err)
		}
	}
	if _, err := ParseCredentialSource("file:/run/secrets/password"); err != nil {
		t.Fatalf("an absolute path was refused: %v", err)
	}
}

func TestCredentialSourceErrorNeverCarriesThePath(t *testing.T) {
	_, err := ParseCredentialSource("file:/run/secrets/credential-path-sentinel/../password")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "sentinel") {
		t.Fatalf("parse error leaked the path: %v", err)
	}
}

func TestLoadFromCredentialSourceFile(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "password")
	if err := os.WriteFile(path, []byte("app-specific-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	values := readOnlyIdentity("file:" + path)

	cfg, err := LoadFrom(credentialEnv(values))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Password != "app-specific-password" {
		t.Fatal("wrong password resolved from the credential source file")
	}
	if cfg.Email != "owner@example.invalid" {
		t.Fatalf("Email = %q", cfg.Email)
	}
}

// TestLoadFromCredentialSourceFileFollowsASymbolicLink keeps a projected secret
// mount usable through the file: form of ICLOUD_MCP_CREDENTIAL_SOURCE, and
// keeps a symbolic link from hiding an unsafe target.
func TestLoadFromCredentialSourceFileFollowsASymbolicLink(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "password")
	writeCredential(t, target, "app-specific-password\n", 0o600)
	link := filepath.Join(directory, "password-link")
	symlinkOrSkip(t, target, link)

	cfg, err := LoadFrom(credentialEnv(readOnlyIdentity("file:" + link)))
	if err != nil {
		t.Fatalf("LoadFrom error: %v", err)
	}
	if cfg.Password != "app-specific-password" {
		t.Fatal("the file: source did not resolve through the symbolic link")
	}

	openTarget := filepath.Join(directory, "open-target")
	writeCredential(t, openTarget, "app-specific-password", 0o644)
	openLink := filepath.Join(directory, "open-link")
	symlinkOrSkip(t, openTarget, openLink)

	_, err = LoadFrom(credentialEnv(readOnlyIdentity("file:" + openLink)))
	if err == nil || !strings.Contains(err.Error(), "insecure_permissions") {
		t.Fatalf("error = %v, want an insecure_permissions reason", err)
	}
	if strings.Contains(err.Error(), directory) {
		t.Fatalf("error leaked the credential path: %v", err)
	}
}

func TestLoadFromCredentialSourceFileRejectsInsecureAndEmptyFile(t *testing.T) {
	directory := t.TempDir()

	open := filepath.Join(directory, "open")
	if err := os.WriteFile(open, []byte("app-specific-password"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadFrom(credentialEnv(readOnlyIdentity("file:" + open)))
	if err == nil || !strings.Contains(err.Error(), "insecure_permissions") {
		t.Fatalf("error = %v, want an insecure_permissions reason", err)
	}
	if strings.Contains(err.Error(), directory) {
		t.Fatalf("error leaked the credential path: %v", err)
	}

	empty := filepath.Join(directory, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFrom(credentialEnv(readOnlyIdentity("file:" + empty)))
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("error = %v, want an empty file reason", err)
	}
}

func TestLoadFromCredentialSourceCannotCombineWithPassword(t *testing.T) {
	values := readOnlyIdentity("keychain")
	values[passwordEnvVar] = "app-specific-password"

	_, err := LoadFrom(credentialEnv(values))
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("error = %v, want a combination refusal", err)
	}
}

// TestLoadFromCombinationRefusalComesBeforeAnySecretRead keeps a broken
// file:// password (or a missing password file) from reporting first: the
// refused combination is the only reason the operator needs to act on.
func TestLoadFromCombinationRefusalComesBeforeAnySecretRead(t *testing.T) {
	directory := t.TempDir()
	values := readOnlyIdentity("keychain")
	values[passwordEnvVar] = "file://" + filepath.Join(directory, "absent-password")

	_, err := LoadFrom(credentialEnv(values))
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("error = %v, want a combination refusal", err)
	}
	if strings.Contains(err.Error(), "not_found") || strings.Contains(err.Error(), directory) {
		t.Fatalf("a secret was read before the refusal: %v", err)
	}

	values = readOnlyIdentity("file:" + filepath.Join(directory, "absent-credential"))
	values[passwordEnvVar] = "app-specific-password"
	_, err = LoadFrom(credentialEnv(values))
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("error = %v, want a combination refusal", err)
	}
	if strings.Contains(err.Error(), "not_found") {
		t.Fatalf("a secret was read before the refusal: %v", err)
	}
}

func TestLoadFromCredentialSourceNeedsCalendarOrContacts(t *testing.T) {
	values := map[string]string{
		credentialSourceEnvVar: CredentialSourceSecretService,
		enableMailEnvVar:       "true",
		permissionsEnvVar:      "mail.read",
		mailAddressEnvVar:      "mail@example.invalid",
		mailPasswordEnvVar:     "app-specific-password",
	}
	_, err := LoadFrom(credentialEnv(values))
	if err == nil || !strings.Contains(err.Error(), "needs Calendar or Contacts") {
		t.Fatalf("error = %v, want an identity requirement", err)
	}
}

func TestLoadFromCredentialSourceStoreErrorHasNoSecret(t *testing.T) {
	// The store is unavailable on this platform, or the account is malformed.
	// Either way the error names no secret.
	values := readOnlyIdentity(CredentialSourceSecretService)
	values[emailEnvVar] = "owner@example.invalid"
	_, err := LoadFrom(credentialEnv(values))
	if err == nil {
		t.Skip("this platform provides the Secret Service")
	}
	if err.Error() == "" {
		t.Fatal("empty error")
	}
	if strings.Contains(err.Error(), "owner@example.invalid") {
		t.Fatalf("error leaked the account: %v", err)
	}
}

func TestCredentialSourceResolveRejectsControlCharactersInAccount(t *testing.T) {
	err := validCredentialAccount("owner@example.invalid\n-s other")
	if err == nil || !strings.Contains(err.Error(), "plain Apple ID") {
		t.Fatalf("error = %v, want an account refusal", err)
	}
	if err := validCredentialAccount("owner@example.invalid"); err != nil {
		t.Fatalf("a plain Apple ID must be accepted: %v", err)
	}
}
