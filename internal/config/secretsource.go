package config

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// credentialSourceEnvVar selects where the server reads the app-specific
// password. "icloud-mcp setup" stores the secret in that place, so the host
// configuration holds no secret at all.
const credentialSourceEnvVar = "ICLOUD_MCP_CREDENTIAL_SOURCE" //nolint:gosec // G101: a variable name, not a credential value.

// KeychainService is the generic-password service name of the macOS Keychain
// item, and the Secret Service service attribute on Linux, that setup writes.
// The account is the Apple ID.
const KeychainService = "io.github.thomascrouzet.icloud-mcp"

// Accepted ICLOUD_MCP_CREDENTIAL_SOURCE values that read a secret store. The
// third form is "file:<absolute path>".
const (
	CredentialSourceKeychain      = "keychain"
	CredentialSourceSecretService = "secret-service"
	credentialSourceFilePrefix    = "file:"
)

const (
	sourceNone = iota
	sourceFile
	sourceKeychain
	sourceSecretService
)

// CredentialSource is the boot-time origin of the app-specific password. Its
// zero value means "not configured": ICLOUD_PASSWORD then applies.
type CredentialSource struct {
	kind int
	path string
}

// ParseCredentialSource parses ICLOUD_MCP_CREDENTIAL_SOURCE. An empty value
// disables the mechanism. Every other value must be one accepted form.
func ParseCredentialSource(value string) (CredentialSource, error) {
	value = strings.TrimSpace(value)
	switch {
	case value == "":
		return CredentialSource{}, nil
	case value == CredentialSourceKeychain:
		return CredentialSource{kind: sourceKeychain}, nil
	case value == CredentialSourceSecretService:
		return CredentialSource{kind: sourceSecretService}, nil
	case strings.HasPrefix(value, credentialSourceFilePrefix):
		path := strings.TrimPrefix(value, credentialSourceFilePrefix)
		if path == "" {
			return CredentialSource{}, fmt.Errorf("invalid %s: file path is empty", credentialSourceEnvVar)
		}
		if !filepath.IsAbs(path) {
			return CredentialSource{}, fmt.Errorf("invalid %s: file path must be absolute", credentialSourceEnvVar)
		}
		if hasDotDotSegment(path) {
			return CredentialSource{}, fmt.Errorf("invalid %s: file path must not contain '..'", credentialSourceEnvVar)
		}
		return CredentialSource{kind: sourceFile, path: path}, nil
	default:
		return CredentialSource{}, fmt.Errorf("invalid %s: expected %s, %s, or file:path",
			credentialSourceEnvVar, CredentialSourceKeychain, CredentialSourceSecretService)
	}
}

// Configured reports whether a source was set.
func (s CredentialSource) Configured() bool { return s.kind != sourceNone }

// Kind returns "keychain", "secret-service", "file", or "" when unset. It
// never returns the path.
func (s CredentialSource) Kind() string {
	switch s.kind {
	case sourceFile:
		return "file"
	case sourceKeychain:
		return CredentialSourceKeychain
	case sourceSecretService:
		return CredentialSourceSecretService
	default:
		return ""
	}
}

// Resolve reads the app-specific password for account, which is the Apple ID.
// An error carries a reason code only: it never contains the secret, the path,
// or the output of a secret store command.
func (s CredentialSource) Resolve(account string) (string, error) {
	switch s.kind {
	case sourceFile:
		data, err := readCredentialFile(s.path)
		if err != nil {
			return "", fmt.Errorf("reading %s failed (%s)", credentialSourceEnvVar, fileReadReason(err))
		}
		secret := strings.TrimSpace(string(data))
		if secret == "" {
			return "", fmt.Errorf("%s: the configured secret file is empty", credentialSourceEnvVar)
		}
		return secret, nil
	case sourceKeychain:
		return readKeychainPassword(account)
	case sourceSecretService:
		return readSecretServicePassword(account)
	default:
		return "", fmt.Errorf("%s is not configured", credentialSourceEnvVar)
	}
}

// validCredentialAccount rejects an account value that could change the
// argument list of a secret store command.
func validCredentialAccount(account string) error {
	if account == "" || hasCredentialControl(account) || !isASCII(account) {
		return fmt.Errorf("%s needs a plain Apple ID in %s", credentialSourceEnvVar, emailEnvVar)
	}
	return nil
}

// commandReason maps a secret store command failure to a stable reason code.
// The command output and arguments stay out of the error.
func commandReason(err error) string {
	var exitCoder interface{ ExitCode() int }
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &exitCoder):
		return "command_failed"
	default:
		return "unavailable"
	}
}

// trimSecret normalizes one secret read from a store command.
func trimSecret(output []byte) string {
	return strings.TrimSpace(string(output))
}
