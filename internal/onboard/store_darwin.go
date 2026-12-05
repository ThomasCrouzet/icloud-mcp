//go:build darwin

package onboard

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

const (
	// securityTool is the fixed macOS Keychain command line tool.
	securityTool = "/usr/bin/security"
)

// KeychainStore keeps the app-specific password as a macOS Keychain generic
// password. The account is the Apple ID.
type KeychainStore struct {
	// run executes one security command with the given standard input.
	run func(ctx context.Context, stdin, path string, args ...string) error
}

// NewKeychainStore returns the macOS Keychain store.
func NewKeychainStore() KeychainStore { return KeychainStore{run: runSecurity} }

// runSecurity executes security without a shell. The password arrives on
// standard input, never in the argument list.
func runSecurity(ctx context.Context, stdin, path string, args ...string) error {
	command := exec.CommandContext(ctx, path, args...) // #nosec G204 -- fixed tool path and generated arguments
	command.Stdin = strings.NewReader(stdin)
	return command.Run()
}

// Kind reports the store name.
func (k KeychainStore) Kind() string { return CredentialStoreKeychain }

// CredentialSource returns the accepted keychain source value.
func (k KeychainStore) CredentialSource() string { return config.CredentialSourceKeychain }

// Location describes the Keychain item.
func (k KeychainStore) Location() string {
	return "the macOS Keychain, service " + config.KeychainService
}

// KeychainAddArgs returns the security arguments that create or update the
// item. "-w" is the last argument with no value, so security reads the
// password on standard input instead of the command line. The man page
// documents that form: put -w at the end of the command to be prompted.
func KeychainAddArgs(account string) []string {
	return []string{"add-generic-password", "-a", account, "-s", config.KeychainService, "-U", "-w"}
}

// KeychainPromptFeed returns the standard input of the prompted form. security
// asks for the password twice.
func KeychainPromptFeed(secret string) string {
	return secret + "\n" + secret + "\n"
}

// Save writes the item. A Keychain write can show a desktop prompt, so the
// command is bounded.
func (k KeychainStore) Save(account, secret string) error {
	if err := validateSecretStoreAccount(account); err != nil {
		return err
	}
	if containsControl(secret) {
		return fmt.Errorf("the password must not contain CR, LF, or NUL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeCommandTimeout)
	defer cancel()
	run := k.run
	if run == nil {
		run = runSecurity
	}
	if err := run(ctx, KeychainPromptFeed(secret), securityTool, KeychainAddArgs(account)...); err != nil {
		return fmt.Errorf("writing the macOS Keychain item failed (%s)", execReason(err))
	}
	return nil
}

// platformStore returns one named store that this platform provides.
func platformStore(name, path string) (SecretStore, error) {
	switch name {
	case CredentialStoreKeychain:
		return NewKeychainStore(), nil
	default:
		return nil, fmt.Errorf("%s is not available on macOS", name)
	}
}

// preferredStore returns the Keychain store. macOS always ships the tool; a
// missing tool fails at Save, and setup then falls back to the password file.
func preferredStore() (SecretStore, bool) { return NewKeychainStore(), true }
