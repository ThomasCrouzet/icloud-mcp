package config

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ICLOUD_EMAIL",
		"ICLOUD_PASSWORD",
		"ICLOUD_MCP_READ_ONLY",
		"ICLOUD_MCP_PERMISSIONS",
		"ICLOUD_MCP_CONFIRM_EFFECTS",
		"ICLOUD_MCP_RESOURCE_SCOPES",
		"ICLOUD_MCP_LOG_LEVEL",
		"ICLOUD_MCP_DEFAULT_TZ",
		"ICLOUD_MCP_ENABLE_CONTACTS",
		"ICLOUD_MCP_ENABLE_MAIL",
		"ICLOUD_MAIL_ADDRESS",
		"ICLOUD_MAIL_FROM",
		"ICLOUD_MAIL_PASSWORD",
		"ICLOUD_MCP_ENABLE_MAIL_WRITE",
		"ICLOUD_MCP_ENABLE_MAIL_SEND",
		"ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS",
		"ICLOUD_MCP_DRAFTS_MAILBOX",
		"ICLOUD_MCP_ENABLE_REMINDERS",
		"ICLOUD_MCP_ENABLE_WATCHER",
		"ICLOUD_MCP_HELPER",
	} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
}

func TestLoad_ValidConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.Email != "user@example.com" {
		t.Errorf("Email = %q", cfg.Email)
	}
	if cfg.Password != "app-specific-password" {
		t.Errorf("wrong Password")
	}
	if cfg.ReadOnly {
		t.Errorf("ReadOnly should default to false")
	}
	if cfg.Timeout.Seconds() != 30 {
		t.Errorf("Timeout = %v, want 30s", cfg.Timeout)
	}
	if cfg.DefaultLocation != time.UTC {
		t.Errorf("DefaultLocation = %v, want UTC when ICLOUD_MCP_DEFAULT_TZ is unset", cfg.DefaultLocation)
	}
}

func TestLoad_DefaultTZExplicit(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_DEFAULT_TZ", "Europe/Paris")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.DefaultLocation == nil || cfg.DefaultLocation.String() != "Europe/Paris" {
		t.Errorf("DefaultLocation = %v, want Europe/Paris", cfg.DefaultLocation)
	}
}

func TestLoad_DefaultTZInvalid(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	invalid := "/private/timezone-path-sentinel"
	t.Setenv("ICLOUD_MCP_DEFAULT_TZ", invalid)

	_, err := Load()
	if err == nil {
		t.Fatal("expected: invalid ICLOUD_MCP_DEFAULT_TZ error")
	}
	if !strings.Contains(err.Error(), "ICLOUD_MCP_DEFAULT_TZ") {
		t.Errorf("expected error mentioning ICLOUD_MCP_DEFAULT_TZ: %v", err)
	}
	if strings.Contains(err.Error(), invalid) || strings.Contains(err.Error(), "timezone-path-sentinel") {
		t.Errorf("invalid timezone or path leaked into config error: %v", err)
	}
}

func TestLoad_InvalidEmail(t *testing.T) {
	// Boot logging happens before the Redactor exists; Validate must never
	// put the account identity into the error string.
	clearEnv(t)
	bad := "not a valid address at all"
	t.Setenv("ICLOUD_EMAIL", bad)
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")

	_, err := Load()
	if err == nil {
		t.Fatal("expected: invalid email error")
	}
	if !strings.Contains(err.Error(), "ICLOUD_EMAIL") {
		t.Errorf("expected error mentioning ICLOUD_EMAIL: %v", err)
	}
	if strings.Contains(err.Error(), bad) {
		t.Fatalf("email value leaked into config error: %v", err)
	}
}

func TestLoad_PasswordTooShort(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "short")

	_, err := Load()
	if err == nil {
		t.Fatal("expected: password too short error")
	}
	if strings.Contains(err.Error(), "short") {
		t.Errorf("the error message must never contain the password value: %v", err)
	}
}

func TestLoad_MissingEmail(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")

	_, err := Load()
	if err == nil {
		t.Fatal("expected: missing email error")
	}
}

func TestLoad_ErrorNeverContainsPassword(t *testing.T) {
	sentinel := "SENTINEL-PW-abc123-XYZ"
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "not-a-valid-email")
	t.Setenv("ICLOUD_PASSWORD", sentinel)

	_, err := Load()
	if err == nil {
		t.Fatal("expected: error")
	}
	if strings.Contains(err.Error(), sentinel) {
		t.Fatalf("the sentinel password appears in the error: %v", err)
	}
	if strings.Contains(err.Error(), "not-a-valid-email") {
		t.Fatalf("the invalid email appears in the error: %v", err)
	}
}

func TestLoad_FileCredentialRejectsDotDot(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file:///tmp/../etc/passwd")

	_, err := Load()
	if err == nil {
		t.Fatal("expected: file:// path with '..' rejected")
	}
	if !strings.Contains(err.Error(), "..") {
		t.Errorf("expected error about '..': %v", err)
	}
}

func TestHasDotDotSegment(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/tmp/../etc/passwd", true},
		{"../secret", true},
		{"/run/secrets/app..pwd", false},
		{"/run/secrets/icloud-password", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := hasDotDotSegment(tt.path); got != tt.want {
			t.Errorf("hasDotDotSegment(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestLoad_FileCredentialEmptyPath(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file://")

	_, err := Load()
	if err == nil {
		t.Fatal("expected: empty file:// path rejected")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Errorf("expected empty-path error: %v", err)
	}
}

func TestLoad_FileCredentialMissingFileOmitsPath(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	missing := "/does/not/exist/app-password-sentinel"
	t.Setenv("ICLOUD_PASSWORD", "file://"+missing)

	_, err := Load()
	if err == nil {
		t.Fatal("expected: file read error")
	}
	if strings.Contains(err.Error(), missing) {
		t.Fatalf("missing file path must not appear in error: %v", err)
	}
	if !strings.Contains(err.Error(), "not_found") {
		t.Errorf("expected not_found reason code: %v", err)
	}
}

func TestLoad_FileCredentialRejectsOversizedFileWithoutPathLeak(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "oversized-credential-path-sentinel")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", maxCredentialFileBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file://"+path)

	_, err := Load()
	if err == nil {
		t.Fatal("expected oversized credential file error")
	}
	if !strings.Contains(err.Error(), "too_large") {
		t.Fatalf("error = %v, want too_large reason", err)
	}
	if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "oversized-credential-path-sentinel") {
		t.Fatalf("credential path leaked in error: %v", err)
	}
}

func TestReadCredentialFileAcceptsExactLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", maxCredentialFileBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := readCredentialFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != maxCredentialFileBytes {
		t.Fatalf("read %d bytes, want %d", len(data), maxCredentialFileBytes)
	}
}

// writeCredential creates one credential file with an exact mode.
func writeCredential(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// symlinkOrSkip creates a symbolic link, or skips a platform or privilege that
// cannot create one.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this platform cannot create a symbolic link: %v", err)
	}
}

// TestReadCredentialFileFollowsASymbolicLinkToAValidFile keeps the layouts of
// Kubernetes and systemd secret mounts working: the reader resolves the path
// once and applies every check to the resolved file.
func TestReadCredentialFileFollowsASymbolicLinkToAValidFile(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "real-credential")
	writeCredential(t, target, "app-specific-password\n", 0o600)
	link := filepath.Join(directory, "credential-link-path-sentinel")
	symlinkOrSkip(t, target, link)

	data, err := readCredentialFile(link)
	if err != nil {
		t.Fatalf("readCredentialFile error: %v", err)
	}
	if string(data) != "app-specific-password\n" {
		t.Fatalf("read %q through the symbolic link", data)
	}

	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file://"+link)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.Password != "app-specific-password" {
		t.Fatal("the file:// value did not resolve through the symbolic link")
	}
}

// TestReadCredentialFileFollowsAProjectedMount reproduces the Kubernetes secret
// layout: one key is a symbolic link to a path inside "..data", which is itself
// a symbolic link to a timestamped directory.
func TestReadCredentialFileFollowsAProjectedMount(t *testing.T) {
	mount := t.TempDir()
	stamp := filepath.Join(mount, "..2026_12_05_19_00_00.123456789")
	if err := os.Mkdir(stamp, 0o755); err != nil {
		t.Fatal(err)
	}
	writeCredential(t, filepath.Join(stamp, "password"), "app-specific-password", 0o600)
	symlinkOrSkip(t, filepath.Base(stamp), filepath.Join(mount, "..data"))
	key := filepath.Join(mount, "password")
	symlinkOrSkip(t, filepath.Join("..data", "password"), key)

	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file://"+key)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.Password != "app-specific-password" {
		t.Fatal("the projected mount value did not resolve")
	}
}

// TestReadCredentialFileResolvesTheTargetBeforeTheChecks keeps a symbolic link
// from hiding an unsafe target: the checks apply to the resolved file.
func TestReadCredentialFileResolvesTheTargetBeforeTheChecks(t *testing.T) {
	directory := t.TempDir()

	openTarget := filepath.Join(directory, "open-target")
	writeCredential(t, openTarget, "app-specific-password", 0o644)
	openLink := filepath.Join(directory, "open-link")
	symlinkOrSkip(t, openTarget, openLink)

	directoryTarget := filepath.Join(directory, "directory-target")
	if err := os.Mkdir(directoryTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	directoryLink := filepath.Join(directory, "directory-link")
	symlinkOrSkip(t, directoryTarget, directoryLink)

	missingLink := filepath.Join(directory, "missing-link")
	symlinkOrSkip(t, filepath.Join(directory, "absent-target"), missingLink)

	cases := []struct {
		name   string
		path   string
		reason string
	}{
		{"insecure target", openLink, "insecure_permissions"},
		{"directory target", directoryLink, "not_regular"},
		{"missing target", missingLink, "not_found"},
	}
	for _, testCase := range cases {
		_, err := readCredentialFile(testCase.path)
		if err == nil {
			t.Fatalf("%s: a symbolic link to an unsafe target was read", testCase.name)
		}
		if reason := fileReadReason(err); reason != testCase.reason {
			t.Fatalf("%s: reason = %q, want %q", testCase.name, reason, testCase.reason)
		}
	}

	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file://"+openLink)
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "insecure_permissions") {
		t.Fatalf("Load error = %v, want insecure_permissions", err)
	}
	if strings.Contains(err.Error(), directory) {
		t.Fatalf("the boot error leaked the path: %v", err)
	}
}

// TestReadResolvedCredentialFileRefusesAFinalSymbolicLink closes the window
// between the resolution and the open. The test passes a path that is itself a
// symbolic link, which is the state a swapped final component leaves behind.
func TestReadResolvedCredentialFileRefusesAFinalSymbolicLink(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "real-credential")
	writeCredential(t, target, "app-specific-password", 0o600)
	swapped := filepath.Join(directory, "swapped-link")
	symlinkOrSkip(t, target, swapped)

	_, err := readResolvedCredentialFile(swapped)
	if err == nil {
		t.Fatal("the open stage followed a final symbolic link")
	}
	if reason := fileReadReason(err); reason != "not_followed" {
		t.Fatalf("reason = %q, want not_followed", reason)
	}
}

// TestReadCredentialFileChecksTheOwner keeps a secret file that belongs to
// another user out of the loader, even when this process can read it.
func TestReadCredentialFileChecksTheOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte("app-specific-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !ownedByCurrentUser(info) {
		t.Skip("this file is owned by another user in this environment")
	}
	if ownedByCurrentUser(nil) {
		t.Fatal("a missing file information was accepted as owned")
	}
}

func TestReadCredentialFileRejectsGroupOrWorldReadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "world-readable-credential-path-sentinel")
	if err := os.WriteFile(path, []byte("app-specific-password"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := readCredentialFile(path)
	if err == nil || !errors.Is(err, errCredentialFileInsecurePerms) {
		t.Fatalf("error = %v, want insecure permissions", err)
	}
	if reason := fileReadReason(err); reason != "insecure_permissions" {
		t.Fatalf("reason = %q, want insecure_permissions", reason)
	}

	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file://"+path)
	_, loadErr := Load()
	if loadErr == nil || !strings.Contains(loadErr.Error(), "insecure_permissions") {
		t.Fatalf("Load error = %v, want insecure_permissions", loadErr)
	}
	if strings.Contains(loadErr.Error(), path) || strings.Contains(loadErr.Error(), "world-readable-credential-path-sentinel") {
		t.Fatalf("credential path leaked in error: %v", loadErr)
	}
}

func TestLoad_FileCredentialRejectsFIFOWithoutBlockingOrPathLeak(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "credential-fifo-path-sentinel")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ICLOUD_PASSWORD", "file://"+path)

	done := make(chan error, 1)
	go func() {
		_, err := loadCredential(os.Getenv, "ICLOUD_PASSWORD")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not_regular") {
			t.Fatalf("error = %v, want not_regular reason", err)
		}
		if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "credential-fifo-path-sentinel") {
			t.Fatalf("credential path leaked in error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("FIFO credential read blocked")
	}
}

func TestLoad_FileCredentialRejectsDevice(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_PASSWORD", "file:///dev/null")
	_, err := loadCredential(os.Getenv, "ICLOUD_PASSWORD")
	if err == nil || !strings.Contains(err.Error(), "not_regular") {
		t.Fatalf("error = %v, want not_regular reason", err)
	}
	if strings.Contains(err.Error(), "/dev/null") {
		t.Fatalf("device path leaked in error: %v", err)
	}
}

func TestLoad_FileCredentials(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()

	emailPath := filepath.Join(dir, "email")
	if err := os.WriteFile(emailPath, []byte("user@example.com\n"), 0o600); err != nil {
		t.Fatalf("writing email file: %v", err)
	}
	pwPath := filepath.Join(dir, "app-password")
	if err := os.WriteFile(pwPath, []byte("  app-specific-password  \n"), 0o600); err != nil {
		t.Fatalf("writing password file: %v", err)
	}

	t.Setenv("ICLOUD_EMAIL", "file://"+emailPath)
	t.Setenv("ICLOUD_PASSWORD", "file://"+pwPath)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.Email != "user@example.com" {
		t.Errorf("Email = %q, want trimmed value from file", cfg.Email)
	}
	if cfg.Password != "app-specific-password" {
		t.Errorf("Password = %q, want trimmed value from file", cfg.Password)
	}
}

func TestLoad_FileCredentialMissingFile(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "file:///does/not/exist/app-password")

	_, err := Load()
	if err == nil {
		t.Fatal("expected: file read error")
	}
	if !strings.Contains(err.Error(), "file://") {
		t.Errorf("expected file:// mention: %v", err)
	}
}

func TestLoad_DefaultLogLevelIsInfo(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want Info (default)", cfg.LogLevel)
	}
}

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		value string
		want  slog.Level
	}{
		{"", slog.LevelInfo},
		{"info", slog.LevelInfo},
		{"INFO", slog.LevelInfo},
		{"debug", slog.LevelDebug},
		{"warn", slog.LevelWarn},
		{"warning", slog.LevelWarn},
		{"error", slog.LevelError},
		{"garbage", slog.LevelInfo}, // unrecognized -> info
		{"  Debug  ", slog.LevelDebug},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			if got := parseLogLevel(tt.value); got != tt.want {
				t.Errorf("parseLogLevel(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestParseBool_Strict(t *testing.T) {
	tests := []struct {
		value   string
		want    bool
		wantErr bool
	}{
		{"1", true, false},
		{"true", true, false},
		{"TRUE", true, false},
		{"True", true, false},
		{"0", false, false},
		{"false", false, false},
		{"FALSE", false, false},
		{"", false, false},
		{"  1  ", true, false},
		{"yes", false, true},
		{"2", false, true},
		{"on", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			got, err := parseBool("ICLOUD_TEST_FLAG", tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseBool() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("parseBool(%q) = %v, want %v", tt.value, got, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), tt.value) {
				t.Errorf("invalid boolean value leaked into error: %v", err)
			}
		})
	}
}

func TestLoad_AllBooleanVariablesAreStrict(t *testing.T) {
	for _, envVar := range []string{
		"ICLOUD_MCP_READ_ONLY",
		"ICLOUD_MCP_ENABLE_CONTACTS",
		"ICLOUD_MCP_ENABLE_MAIL",
		"ICLOUD_MCP_ENABLE_MAIL_WRITE",
		"ICLOUD_MCP_ENABLE_MAIL_SEND",
	} {
		t.Run(envVar, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("ICLOUD_EMAIL", "user@example.com")
			t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
			t.Setenv(envVar, "invalid-boolean-sentinel")

			_, err := Load()
			if err == nil {
				t.Fatal("expected strict boolean error")
			}
			if !strings.Contains(err.Error(), envVar) {
				t.Errorf("error does not identify variable: %v", err)
			}
			if strings.Contains(err.Error(), "invalid-boolean-sentinel") {
				t.Errorf("invalid value leaked into error: %v", err)
			}
		})
	}
}

func TestLoad_DoesNotReadMailFilesWhenMailDisabled(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "file:///missing/mail-address-sentinel")
	t.Setenv("ICLOUD_MAIL_PASSWORD", "file:///missing/mail-password-sentinel")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("disabled Mail files must not be read: %v", err)
	}
	if cfg.MailAddress != "" || cfg.MailPassword != "" {
		t.Errorf("disabled Mail credentials were populated")
	}
}

func TestLoad_MailCredentialsAndPasswordFallback(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
	t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "Mailbox@Example.com")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.MailAddress != "Mailbox@Example.com" {
		t.Errorf("MailAddress = %q, want the configured local-part case", cfg.MailAddress)
	}
	if cfg.MailPassword != cfg.Password {
		t.Errorf("MailPassword did not fall back to ICLOUD_PASSWORD")
	}

	t.Setenv("ICLOUD_MAIL_PASSWORD", "separate-mail-password")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() with dedicated Mail password: %v", err)
	}
	if cfg.MailPassword != "separate-mail-password" {
		t.Errorf("dedicated Mail password was not loaded")
	}
}

func TestLoad_MailFromIsOptionalAndValidated(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
	t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() without ICLOUD_MAIL_FROM: %v", err)
	}
	if cfg.MailFrom != "" {
		t.Errorf("MailFrom = %q, want empty by default", cfg.MailFrom)
	}

	t.Setenv("ICLOUD_MAIL_FROM", "alias@custom.example")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() with ICLOUD_MAIL_FROM: %v", err)
	}
	if cfg.MailFrom != "alias@custom.example" || cfg.MailAddress != "mailbox@example.com" {
		t.Errorf("MailFrom/MailAddress = %q/%q", cfg.MailFrom, cfg.MailAddress)
	}

	// This version is ASCII-only: a Unicode sender is rejected at boot.
	for _, bad := range []string{"not-an-address", "Alias <alias@custom.example>", "alias@custom.example\r\nBcc: x@example.com", "élise@custom.example", "   "} {
		t.Setenv("ICLOUD_MAIL_FROM", bad)
		if _, err := Load(); err == nil {
			t.Errorf("ICLOUD_MAIL_FROM %q was accepted", bad)
		}
	}
}

func TestLoad_MailFromFile(t *testing.T) {
	setup := func(t *testing.T) string {
		clearEnv(t)
		t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
		t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
		t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
		t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
		return filepath.Join(t.TempDir(), "mail-from")
	}

	t.Run("valid file", func(t *testing.T) {
		path := setup(t)
		if err := os.WriteFile(path, []byte("alias@custom.example\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ICLOUD_MAIL_FROM", "file://"+path)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load(): %v", err)
		}
		if cfg.MailFrom != "alias@custom.example" || cfg.MailAddress != "mailbox@example.com" {
			t.Errorf("MailFrom/MailAddress = %q/%q", cfg.MailFrom, cfg.MailAddress)
		}
	})

	// An empty env value keeps the login fallback; an explicit file that
	// resolves to nothing must fail instead of silently changing the sender.
	t.Run("empty env value falls back", func(t *testing.T) {
		setup(t)
		t.Setenv("ICLOUD_MAIL_FROM", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load(): %v", err)
		}
		if cfg.MailFrom != "" {
			t.Errorf("MailFrom = %q, want empty", cfg.MailFrom)
		}
	})

	for name, content := range map[string]string{"empty file": "", "whitespace-only file": " \n\t\n"} {
		t.Run(name+" is rejected", func(t *testing.T) {
			path := setup(t)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ICLOUD_MAIL_FROM", "file://"+path)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), "ICLOUD_MAIL_FROM") {
				t.Fatalf("Load() error = %v, want ICLOUD_MAIL_FROM rejection", err)
			}
		})
	}

	t.Run("insecure permissions are rejected", func(t *testing.T) {
		path := setup(t)
		if err := os.WriteFile(path, []byte("alias@custom.example\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ICLOUD_MAIL_FROM", "file://"+path)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "insecure_permissions") {
			t.Fatalf("Load() error = %v, want insecure_permissions", err)
		}
	})

	t.Run("oversized file is rejected", func(t *testing.T) {
		path := setup(t)
		if err := os.WriteFile(path, []byte(strings.Repeat("a", maxCredentialFileBytes+1)), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ICLOUD_MAIL_FROM", "file://"+path)
		_, err := Load()
		if err == nil || strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "too_large") {
			t.Fatalf("Load() error = %v, want too_large without path", err)
		}
	})
}

func TestLoad_MailCredentialsFromFiles(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	addressPath := filepath.Join(dir, "mail-address")
	passwordPath := filepath.Join(dir, "mail-password")
	if err := os.WriteFile(addressPath, []byte("mailbox@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(passwordPath, []byte("separate-mail-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
	t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "1")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "file://"+addressPath)
	t.Setenv("ICLOUD_MAIL_PASSWORD", "file://"+passwordPath)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.MailAddress != "mailbox@example.com" || cfg.MailPassword != "separate-mail-password" {
		t.Errorf("Mail file credentials not loaded correctly")
	}
}

func TestConfigValidateRejectsCredentialControlsWithoutLeak(t *testing.T) {
	tests := []struct {
		name     string
		sentinel string
		mutate   func(*Config)
	}{
		{
			name:     "calendar identity CR",
			sentinel: "calendar-identity-sentinel",
			mutate:   func(c *Config) { c.Email = "calendar-identity-sentinel@example.com\r" },
		},
		{
			name:     "calendar password LF",
			sentinel: "calendar-password-sentinel",
			mutate:   func(c *Config) { c.Password = "calendar-password-sentinel\nvalue" },
		},
		{
			name:     "calendar password NUL",
			sentinel: "calendar-nul-sentinel",
			mutate:   func(c *Config) { c.Password = "calendar-nul-sentinel\x00value" },
		},
		{
			name:     "mail identity LF",
			sentinel: "mail-identity-sentinel",
			mutate: func(c *Config) {
				c.EnableMail = true
				c.MailAddress = "mail-identity-sentinel@example.com\n"
				c.MailPassword = "mail-app-password"
			},
		},
		{
			name:     "mail password CR",
			sentinel: "mail-password-sentinel",
			mutate: func(c *Config) {
				c.EnableMail = true
				c.MailAddress = "mailbox@example.com"
				c.MailPassword = "mail-password-sentinel\rvalue"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Email: "calendar@example.com", Password: "calendar-app-password"}
			tt.mutate(&cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected credential control validation error")
			}
			if strings.Contains(err.Error(), tt.sentinel) {
				t.Fatalf("credential leaked in validation error: %v", err)
			}
		})
	}
}

func TestConfigValidateRejectsTooShortRedactionIdentities(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{
			name: "calendar identity",
			cfg:  Config{Email: "a@b", Password: "calendar-app-password"},
		},
		{
			name: "mail identity",
			cfg: Config{
				Email: "calendar@example.com", Password: "calendar-app-password",
				EnableMail: true, MailAddress: "a@b", MailPassword: "mail-app-password",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.cfg.Validate(); err == nil {
				t.Fatal("expected identity below redaction length floor to be rejected")
			}
		})
	}
}

func TestConfigValidatePreservesMailPasswordMinimum(t *testing.T) {
	cfg := Config{
		Email: "calendar@example.com", Password: "calendar-app-password",
		EnableMail: true, MailAddress: "mailbox@example.com", MailPassword: "1234567",
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "at least 8") {
		t.Fatalf("error = %v, want existing eight-character minimum", err)
	}
}

func TestConfigValidateRequiresPlainCalendarAddress(t *testing.T) {
	cfg := Config{Email: "Calendar Owner <calendar@example.com>", Password: "calendar-app-password"}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("display-name Calendar identity was accepted")
	}
	if strings.Contains(err.Error(), "Calendar Owner") || strings.Contains(err.Error(), "calendar@example.com") {
		t.Fatalf("Calendar identity leaked in validation error: %v", err)
	}
}

func TestLoad_MailDependencies(t *testing.T) {
	tests := []struct {
		name     string
		mail     string
		write    string
		send     string
		allowed  string
		readOnly string
		wantErr  bool
	}{
		// #376: the deprecated Mail gates grant nothing, so they add no boot
		// requirement. The permission list keeps its own requirements.
		{name: "deprecated write without mail", write: "true"},
		{name: "deprecated send without mail", send: "true", allowed: "recipient@example.com"},
		{name: "deprecated send without allowlist", mail: "true", send: "true"},
		{name: "deprecated send read-only without allowlist", mail: "true", send: "true", readOnly: "true"},
		{name: "mail write", mail: "true", write: "true"},
		{name: "mail send", mail: "true", send: "true", allowed: "recipient@example.com"},
		{name: "invalid deprecated value", mail: "true", send: "maybe", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
			t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
			t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
			t.Setenv("ICLOUD_MCP_ENABLE_MAIL", tt.mail)
			t.Setenv("ICLOUD_MCP_ENABLE_MAIL_WRITE", tt.write)
			t.Setenv("ICLOUD_MCP_ENABLE_MAIL_SEND", tt.send)
			t.Setenv("ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", tt.allowed)
			t.Setenv("ICLOUD_MCP_READ_ONLY", tt.readOnly)

			_, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestLoad_GeneratedFeatureGateCombinations(t *testing.T) {
	boolValue := func(value bool) string {
		if value {
			return "true"
		}
		return "false"
	}
	for mask := range 1 << 6 {
		readOnly := mask&(1<<0) != 0
		contacts := mask&(1<<1) != 0
		mailEnabled := mask&(1<<2) != 0
		mailWrite := mask&(1<<3) != 0
		mailSend := mask&(1<<4) != 0
		policyPresent := mask&(1<<5) != 0
		t.Run("combination_"+strconv.Itoa(mask), func(t *testing.T) {
			clearEnv(t)
			t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
			t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
			t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
			t.Setenv("ICLOUD_MCP_READ_ONLY", boolValue(readOnly))
			t.Setenv("ICLOUD_MCP_ENABLE_CONTACTS", boolValue(contacts))
			t.Setenv("ICLOUD_MCP_ENABLE_MAIL", boolValue(mailEnabled))
			t.Setenv("ICLOUD_MCP_ENABLE_MAIL_WRITE", boolValue(mailWrite))
			t.Setenv("ICLOUD_MCP_ENABLE_MAIL_SEND", boolValue(mailSend))
			if policyPresent {
				t.Setenv("ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "recipient@example.com")
			}

			cfg, err := Load()
			// #376: the deprecated Mail gates add no requirement, so every
			// combination of valid booleans loads.
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.ReadOnly != readOnly || cfg.EnableContacts != contacts || cfg.EnableMail != mailEnabled || cfg.EnableMailWrite != mailWrite || cfg.EnableMailSend != mailSend {
				t.Errorf("configured feature flags do not match the environment")
			}
			if cfg.SMTPRecipientPolicy.Configured() != policyPresent {
				t.Errorf("recipient policy configured = %v, want %v", cfg.SMTPRecipientPolicy.Configured(), policyPresent)
			}
			// Domain switches and the global kill switch never grant an effect.
			if got := cfg.EffectiveContactsWrite(); got {
				t.Errorf("EffectiveContactsWrite() = %v, want false without explicit permissions", got)
			}
			if got := cfg.EffectiveMailWrite(); got {
				t.Errorf("EffectiveMailWrite() = %v, want false without explicit permissions", got)
			}
			if got := cfg.EffectiveMailSend(); got {
				t.Errorf("EffectiveMailSend() = %v, want false without explicit permissions", got)
			}
		})
	}
}

func TestLoad_InvalidMailAddressDoesNotLeak(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
	t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "Mailbox Owner <mailbox@example.com>")

	_, err := Load()
	if err == nil {
		t.Fatal("expected invalid Mail address error")
	}
	if strings.Contains(err.Error(), "Mailbox Owner") || strings.Contains(err.Error(), "mailbox@example.com") {
		t.Fatalf("Mail identity leaked into config error: %v", err)
	}
}

func TestLoad_InvalidRecipientAllowlistDoesNotLeak(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
	t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
	t.Setenv("ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "allowed@example.com,recipient-value-sentinel")

	_, err := Load()
	if err == nil {
		t.Fatal("expected invalid recipient allowlist error")
	}
	for _, value := range []string{"allowed@example.com", "recipient-value-sentinel"} {
		if strings.Contains(err.Error(), value) {
			t.Fatalf("recipient allowlist value leaked into config error: %v", err)
		}
	}
}

func TestParseRecipientPolicy(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "one", value: "one@example.com"},
		{name: "many with spaces", value: "One@Example.com, two@example.com"},
		{name: "wildcard", value: " * "},
		{name: "empty", value: "", wantErr: true},
		{name: "empty item", value: "one@example.com,,two@example.com", wantErr: true},
		{name: "trailing empty", value: "one@example.com,", wantErr: true},
		{name: "display name", value: "One <one@example.com>", wantErr: true},
		{name: "partial wildcard", value: "*@example.com", wantErr: true},
		{name: "wildcard mixed", value: "*,one@example.com", wantErr: true},
		{name: "duplicate exact", value: "one@example.com,one@example.com", wantErr: true},
		{name: "duplicate domain case folded", value: "One@Example.com,One@EXAMPLE.COM", wantErr: true},
		{name: "distinct local-part case", value: "One@Example.com,one@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy, err := ParseRecipientPolicy(tt.value)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseRecipientPolicy() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.value != "" && strings.Contains(err.Error(), tt.value) {
				t.Errorf("allowlist value leaked into error: %v", err)
			}
			if err == nil && !policy.Configured() {
				t.Error("valid policy is not configured")
			}
		})
	}
}

func TestRecipientPolicy_ExactCaseFoldedMatching(t *testing.T) {
	policy, err := ParseRecipientPolicy("Allowed@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !policy.Allows("Allowed@Example.com") || !policy.Allows(" Allowed@EXAMPLE.COM ") {
		t.Error("exact address should match after surrounding trim and ASCII domain folding")
	}
	for _, rejected := range []string{"other@example.com", "allowed@example.com", "allowed@example.com.evil", "Name <allowed@example.com>"} {
		if policy.Allows(rejected) {
			t.Errorf("unexpected match for %q", rejected)
		}
	}

	wildcard, err := ParseRecipientPolicy("*")
	if err != nil {
		t.Fatal(err)
	}
	if !wildcard.AllowAll() || !wildcard.Allows("any@example.com") || wildcard.Allows("not-an-address") {
		t.Error("wildcard policy should allow every valid full address only")
	}
}

// TestConfig_DefaultProfileIsReadOnly proves that domain switches and the
// global kill switch never imply an effectful capability.
func TestConfig_DefaultProfileIsReadOnly(t *testing.T) {
	policy, err := ParseRecipientPolicy("recipient@example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, readOnly := range []bool{false, true} {
		cfg := &Config{
			ReadOnly:              readOnly,
			EnableContacts:        true,
			EnableMail:            true,
			EnableMailWrite:       true,
			EnableMailSend:        true,
			SMTPRecipientPolicy:   policy,
			SMTPAllowedRecipients: policy.Recipients(),
		}
		set := cfg.Capabilities()
		if !set.CalendarRead || !set.ContactsRead || !set.MailRead {
			t.Errorf("readOnly=%v: reads missing: %+v", readOnly, set)
		}
		if set.CalendarWrite || set.CalendarDelete || set.ContactsWrite || set.ContactsDelete ||
			set.MailMutate || set.MailTrash || set.MailSend || set.MailArchive {
			t.Errorf("readOnly=%v: default profile granted an effect: %+v", readOnly, set)
		}
		if !cfg.EnableContacts || !cfg.EnableMailWrite || !cfg.EnableMailSend {
			t.Error("configured switches were rewritten")
		}
	}
}

// TestConfig_ExplicitProfileStillWorks keeps an approved write and send
// profile effective.
func TestConfig_ExplicitProfileStillWorks(t *testing.T) {
	permissions, err := ParsePermissions("calendar.read,calendar.write,calendar.delete,contacts.read,contacts.write,contacts.delete,mail.read,mail.mutate,mail.trash,mail.send")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := ParseRecipientPolicy("recipient@example.com")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{
		Permissions:           permissions,
		EnableContacts:        true,
		EnableMail:            true,
		SMTPRecipientPolicy:   policy,
		SMTPAllowedRecipients: policy.Recipients(),
	}
	set := cfg.Capabilities()
	if !set.CalendarWrite || !set.CalendarDelete || !set.ContactsWrite || !set.ContactsDelete ||
		!set.MailMutate || !set.MailTrash || !set.MailSend {
		t.Fatalf("explicit profile lost an effect: %+v", set)
	}
	cfg.ReadOnly = true
	set = cfg.Capabilities()
	if set.CalendarWrite || set.CalendarDelete || set.ContactsWrite || set.ContactsDelete ||
		set.MailMutate || set.MailTrash || set.MailSend {
		t.Fatalf("global read-only did not suppress the explicit profile: %+v", set)
	}
}

// TestLoad_FirstRunHasNoEffectTools covers the v1 acceptance rule directly.
func TestLoad_FirstRunHasNoEffectTools(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
	t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	set := cfg.Capabilities()
	if !set.CalendarRead {
		t.Fatal("Calendar read is missing")
	}
	if set.CalendarWrite || set.CalendarDelete {
		t.Fatalf("first run exposed a Calendar effect: %+v", set)
	}
}

func TestParsePermissions(t *testing.T) {
	valid := "calendar.read,calendar.write,calendar.delete,contacts.read,contacts.write,contacts.delete,mail.read,mail.mutate,mail.trash,mail.send"
	permissions, err := ParsePermissions(valid)
	if err != nil {
		t.Fatalf("ParsePermissions(valid): %v", err)
	}
	set := permissions.Capabilities(false)
	if !set.CalendarRead || !set.CalendarWrite || !set.CalendarDelete ||
		!set.ContactsRead || !set.ContactsWrite || !set.ContactsDelete ||
		!set.MailRead || !set.MailMutate || !set.MailTrash || !set.MailSend {
		t.Fatalf("valid permission set lost a capability: %+v", set)
	}
	for _, value := range []string{"calendar", "calendar.write,calendar.write", "calendar.write,", ",mail.read", "mail.delete", "calendar.write,unknown"} {
		if _, err := ParsePermissions(value); err == nil {
			t.Errorf("ParsePermissions(%q) unexpectedly succeeded", value)
		}
	}
	if _, err := ParsePermissions(""); err != nil {
		t.Fatalf("empty permissions must keep the legacy policy: %v", err)
	}
}

func TestLoad_ExplicitPermissionsProfiles(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
	t.Setenv("ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "allowed@example.com")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "calendar.read,mail.read,mail.send")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(calendar read + mail send): %v", err)
	}
	set := cfg.Capabilities()
	if !set.CalendarRead || set.CalendarWrite || set.CalendarDelete {
		t.Errorf("Calendar capabilities = %+v, want read only", set)
	}
	if !set.MailRead || !set.MailSend || set.MailMutate || set.MailTrash {
		t.Errorf("Mail capabilities = %+v, want read and send only", set)
	}
	if !cfg.EffectiveMailSend() {
		t.Error("mail send is not effective")
	}

	t.Setenv("ICLOUD_MCP_PERMISSIONS", "calendar.read,calendar.write,calendar.delete,contacts.read")
	_, err = Load()
	if err == nil || !strings.Contains(err.Error(), "ICLOUD_MCP_ENABLE_CONTACTS") {
		t.Fatalf("Contacts capability without the domain gate error = %v", err)
	}

	t.Setenv("ICLOUD_MCP_PERMISSIONS", "mail.read")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "false")
	_, err = Load()
	if err == nil || !strings.Contains(err.Error(), "ICLOUD_MCP_ENABLE_MAIL") {
		t.Fatalf("Mail capability without the domain gate error = %v", err)
	}
}

func TestLoad_ExplicitPermissionsAndReadOnly(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
	t.Setenv("ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "allowed@example.com")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "calendar.read,calendar.write,calendar.delete,mail.send")
	t.Setenv("ICLOUD_MCP_READ_ONLY", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(): %v", err)
	}
	set := cfg.Capabilities()
	if !set.CalendarRead || set.CalendarWrite || set.CalendarDelete || set.MailSend {
		t.Fatalf("global read-only did not disable mutations and send: %+v", set)
	}
}

func TestLoad_MailOnlyDoesNotRequireCalendarCredentials(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
	t.Setenv("ICLOUD_MAIL_PASSWORD", "separate-mail-password")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "mail.read")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(Mail only): %v", err)
	}
	if cfg.Email != "" || cfg.Password != "" {
		t.Errorf("Mail-only config populated unused Calendar credentials")
	}
	if cfg.MailAddress != "mailbox@example.com" || cfg.MailPassword != "separate-mail-password" {
		t.Errorf("Mail credentials = %q / set=%t", cfg.MailAddress, cfg.MailPassword != "")
	}
	if cfg.Capabilities().CalendarRead || !cfg.Capabilities().MailRead {
		t.Errorf("Mail-only capabilities = %+v", cfg.Capabilities())
	}
}

func TestLoad_CalendarCapabilityStillNeedsCalendarCredentials(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
	t.Setenv("ICLOUD_MAIL_PASSWORD", "separate-mail-password")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "calendar.read,mail.read")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "ICLOUD_EMAIL") {
		t.Fatalf("Calendar capability without credentials error = %v", err)
	}
}

func TestLoad_MailFallbackPasswordFromCalendarSecret(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_PASSWORD", "shared-app-password")
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "mail.read")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load(Mail fallback): %v", err)
	}
	if cfg.MailPassword != "shared-app-password" {
		t.Error("Mail password did not fall back to ICLOUD_PASSWORD")
	}
	if cfg.Email != "" {
		t.Error("Mail-only config loaded ICLOUD_EMAIL")
	}
}

func TestParseResourceScopes(t *testing.T) {
	scopes, err := ParseResourceScopes("calendar.read=/cal/a/,/cal/b/;calendar.write=/cal/a/;contacts.read=Book A;mail.read=INBOX,Archive;mail.archive=Sent")
	if err != nil {
		t.Fatalf("ParseResourceScopes: %v", err)
	}
	if values, restricted := scopes.Calendar(ResourceCalendarRead); !restricted || len(values) != 2 {
		t.Fatalf("calendar read = %v, %v", values, restricted)
	}
	if values, restricted := scopes.Calendar(ResourceCalendarDelete); !restricted || len(values) != 1 || values[0] != "/cal/a/" {
		t.Fatalf("delete fallback = %v, %v", values, restricted)
	}
	if values, restricted := scopes.Contacts(ResourceContactsDelete); !restricted || values[0] != "Book A" {
		t.Fatalf("contacts delete fallback = %v, %v", values, restricted)
	}
	if values, restricted := scopes.Mail(ResourceMailArchive); !restricted || values[0] != "Sent" {
		t.Fatalf("mail archive = %v, %v", values, restricted)
	}
	if values, restricted := scopes.Mail(ResourceMailMutate); !restricted || len(values) != 2 {
		t.Fatalf("mail mutation fallback = %v, %v", values, restricted)
	}

	all, err := ParseResourceScopes("mail.read=*")
	if err != nil {
		t.Fatal(err)
	}
	if _, restricted := all.Mail(ResourceMailRead); restricted {
		t.Fatal("literal * did not disable restriction")
	}

	for _, value := range []string{
		"unknown=value",
		"calendar.read=/cal/a/;calendar.read=/cal/b/",
		"calendar.read=",
		"calendar.read=/cal/a/,/cal/a/",
		"calendar.read=/cal/a/,*",
		"calendar.read=relative/path",
		"mail.read=INBOX,,Archive",
		"mail.read=INBOX\nARCHIVE",
	} {
		if _, err := ParseResourceScopes(value); err == nil {
			t.Errorf("ParseResourceScopes(%q) unexpectedly succeeded", value)
		}
	}
}

func TestLoad_ResourceScopes(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_RESOURCE_SCOPES", "calendar.read=/cal/home/;calendar.write=/cal/home/")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	values, restricted := cfg.ResourceScopes.Calendar(ResourceCalendarRead)
	if !restricted || len(values) != 1 || values[0] != "/cal/home/" {
		t.Fatalf("loaded calendar scope = %v, %v", values, restricted)
	}
}

func TestCalendarSchedulePermissionIsSeparate(t *testing.T) {
	permissions, err := ParsePermissions("calendar.read,calendar.write,calendar.schedule")
	if err != nil {
		t.Fatalf("ParsePermissions() error = %v", err)
	}
	if !permissions.ExplicitCalendarWrite() || !permissions.ExplicitCalendarSchedule() {
		t.Fatal("calendar.schedule was not parsed as a separate grant")
	}
	writeOnly, err := ParsePermissions("calendar.read,calendar.write")
	if err != nil {
		t.Fatal(err)
	}
	if writeOnly.ExplicitCalendarSchedule() {
		t.Fatal("calendar.write implied calendar.schedule")
	}

	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "calendar.read,calendar.schedule")
	if _, err := Load(); err == nil {
		t.Fatal("calendar.schedule without a write or delete grant was accepted")
	}
}

func TestLoad_AttachmentAndDraftPermissions(t *testing.T) {
	base := func(t *testing.T, permissions string) {
		t.Helper()
		clearEnv(t)
		t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
		t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
		t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
		t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
		t.Setenv("ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS", "to@example.com")
		t.Setenv("ICLOUD_MCP_PERMISSIONS", permissions)
	}

	base(t, "mail.read,mail.send")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if caps := cfg.Capabilities(); caps.MailAttachmentsRead || caps.MailAttachmentsSend || caps.MailDrafts {
		t.Fatalf("attachment capabilities without tokens: %+v", caps)
	}

	base(t, "mail.read,mail.send,mail.attachments.read,mail.attachments.send,mail.drafts")
	t.Setenv("ICLOUD_MCP_DRAFTS_MAILBOX", "Drafts")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if caps := cfg.Capabilities(); !caps.MailAttachmentsRead || !caps.MailAttachmentsSend || !caps.MailDrafts || cfg.DraftsMailbox != "Drafts" {
		t.Fatalf("granted capabilities = %+v, drafts mailbox %q", caps, cfg.DraftsMailbox)
	}

	// Global read-only keeps attachment reads and removes every effect.
	t.Setenv("ICLOUD_MCP_READ_ONLY", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if caps := cfg.Capabilities(); !caps.MailAttachmentsRead || caps.MailAttachmentsSend || caps.MailDrafts {
		t.Fatalf("read-only capabilities = %+v", caps)
	}

	for _, tc := range []struct{ permissions, drafts string }{
		{"mail.attachments.read", ""},
		{"mail.read,mail.attachments.send", ""},
		{"mail.send,mail.attachments.send", ""},
		{"mail.drafts", ""},
		{"mail.read", "Drafts"},
		{"mail.read,mail.drafts", "INBOX"},
		{"mail.read,mail.drafts", " Drafts"},
		{"mail.read,mail.drafts", "Dra\x01fts"},
	} {
		base(t, tc.permissions)
		t.Setenv("ICLOUD_MCP_DRAFTS_MAILBOX", tc.drafts)
		if _, err := Load(); err == nil {
			t.Errorf("Load() accepted permissions %q with drafts mailbox %q", tc.permissions, tc.drafts)
		}
	}
}

// TestLoad_LifecycleTokensNeedTheirReadToken proves that a mailbox, calendar
// collection, or Reminders list token without its domain read token fails at
// boot, as a draft token does, instead of silently granting nothing.
func TestLoad_LifecycleTokensNeedTheirReadToken(t *testing.T) {
	base := func(t *testing.T) {
		t.Helper()
		clearEnv(t)
		t.Setenv("ICLOUD_EMAIL", "calendar@example.com")
		t.Setenv("ICLOUD_PASSWORD", "calendar-app-password")
		t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
		t.Setenv("ICLOUD_MAIL_ADDRESS", "mailbox@example.com")
		t.Setenv("ICLOUD_MCP_ENABLE_REMINDERS", "true")
	}
	for _, tc := range []struct{ permissions, read string }{
		{"mail.mailboxes.write", "mail.read"},
		{"mail.mailboxes.delete", "mail.read"},
		{"calendar.collections", "calendar.read"},
		{"calendar.collections.delete", "calendar.read"},
		{"reminders.lists", "reminders.read"},
		{"reminders.lists.delete", "reminders.read"},
	} {
		base(t)
		t.Setenv("ICLOUD_MCP_PERMISSIONS", tc.permissions)
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), tc.permissions) || !strings.Contains(err.Error(), tc.read) {
			t.Errorf("Load() with %q error = %v, want a boot error naming %q", tc.permissions, err, tc.read)
		}
	}

	// Every lifecycle token with its read token loads and keeps its capability.
	for _, permissions := range []string{
		"mail.read,mail.mailboxes.write,mail.mailboxes.delete",
		"calendar.read,calendar.collections,calendar.collections.delete",
		"reminders.read,reminders.lists,reminders.lists.delete",
	} {
		base(t)
		t.Setenv("ICLOUD_MCP_PERMISSIONS", permissions)
		if _, err := Load(); err != nil {
			t.Errorf("Load() with %q rejected a valid combination: %v", permissions, err)
		}
	}
}

func TestParseHelperPath(t *testing.T) {
	for _, value := range []string{"", "   "} {
		path, err := parseHelperPath(value)
		if err != nil || path != "" {
			t.Fatalf("parseHelperPath(%q) = %q, %v, want empty", value, path, err)
		}
	}
	if path, err := parseHelperPath(" /Applications/IcloudMcpHelper.app "); err != nil || path != "/Applications/IcloudMcpHelper.app" {
		t.Fatalf("parseHelperPath of an absolute app path = %q, %v", path, err)
	}
	for _, value := range []string{
		"IcloudMcpHelper.app",
		"/Applications/IcloudMcpHelper",
		"/Applications/IcloudMcpHelper.app\n/apps/Other.app",
		"/Applications/IcloudMcpHelper.app\x00",
	} {
		if _, err := parseHelperPath(value); err == nil {
			t.Fatalf("parseHelperPath(%q) accepted the value", value)
		} else if !strings.Contains(err.Error(), HelperPathEnvVar) {
			t.Fatalf("parseHelperPath(%q) error does not name the variable: %v", value, err)
		}
	}
}

func TestLoadRejectsABadHelperPath(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv(HelperPathEnvVar, "relative/IcloudMcpHelper.app")
	if _, err := Load(); err == nil {
		t.Fatal("Load accepted a relative helper path")
	}
}

func TestLoad_EnableWatcher(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.EnableWatcher {
		t.Fatal("EnableWatcher defaults to true")
	}

	t.Setenv("ICLOUD_MCP_ENABLE_WATCHER", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() with the watcher enabled: %v", err)
	}
	if !cfg.EnableWatcher {
		t.Fatal("EnableWatcher is false after ICLOUD_MCP_ENABLE_WATCHER=true")
	}
}

func TestLoad_EnableWatcherRejectsAnInvalidBoolean(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_ENABLE_WATCHER", "yes-please")

	if _, err := Load(); err == nil {
		t.Fatal("Load accepted an invalid ICLOUD_MCP_ENABLE_WATCHER")
	}
}

func TestLoad_EnableWatcherNeedsAReadCapability(t *testing.T) {
	clearEnv(t)
	// A Mail-only configuration with no Mail read token grants no read, so a
	// subscription would watch nothing.
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "person@example.com")
	t.Setenv("ICLOUD_MAIL_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "mail.mutate")
	t.Setenv("ICLOUD_MCP_ENABLE_WATCHER", "true")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ICLOUD_MCP_ENABLE_WATCHER requires Calendar or Mail reads") {
		t.Fatalf("Load() error = %v, want the read requirement", err)
	}
}

func TestLoad_EnableWatcherWithMailReads(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_MCP_ENABLE_MAIL", "true")
	t.Setenv("ICLOUD_MAIL_ADDRESS", "person@example.com")
	t.Setenv("ICLOUD_MAIL_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_PERMISSIONS", "mail.read")
	t.Setenv("ICLOUD_MCP_ENABLE_WATCHER", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if !cfg.EnableWatcher {
		t.Fatal("EnableWatcher is false with Mail reads")
	}
}

// TestLoad_DeprecatedMailGatesAreNamedNotGranted covers #376: Load records the
// name of each deprecated Mail gate that the environment sets, never its
// value, and the mail.send permission keeps its recipient policy requirement.
func TestLoad_DeprecatedMailGatesAreNamedNotGranted(t *testing.T) {
	env := func(extra map[string]string) func(string) string {
		values := map[string]string{
			"ICLOUD_MCP_ENABLE_MAIL": "true",
			"ICLOUD_MAIL_ADDRESS":    "mailbox@example.com",
			"ICLOUD_MAIL_PASSWORD":   "mail-app-password",
			"ICLOUD_MCP_PERMISSIONS": "mail.read",
		}
		for key, value := range extra {
			values[key] = value
		}
		return func(key string) string { return values[key] }
	}
	cfg, err := LoadFrom(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.DeprecatedVariables) != 0 {
		t.Fatalf("DeprecatedVariables = %v, want none", cfg.DeprecatedVariables)
	}
	cfg, err = LoadFrom(env(map[string]string{
		"ICLOUD_MCP_ENABLE_MAIL_SEND":  "true",
		"ICLOUD_MCP_ENABLE_MAIL_WRITE": "false",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ICLOUD_MCP_ENABLE_MAIL_WRITE", "ICLOUD_MCP_ENABLE_MAIL_SEND"}
	if strings.Join(cfg.DeprecatedVariables, ",") != strings.Join(want, ",") {
		t.Fatalf("DeprecatedVariables = %v, want %v", cfg.DeprecatedVariables, want)
	}
	if cfg.EffectiveMailSend() || cfg.EffectiveMailWrite() {
		t.Fatal("a deprecated Mail gate granted an effect")
	}
	_, err = LoadFrom(env(map[string]string{"ICLOUD_MCP_PERMISSIONS": "mail.read,mail.send"}))
	if err == nil || !strings.Contains(err.Error(), "ICLOUD_MCP_SMTP_ALLOWED_RECIPIENTS") {
		t.Fatalf("mail.send without a recipient policy: err = %v, want a policy error", err)
	}
}
