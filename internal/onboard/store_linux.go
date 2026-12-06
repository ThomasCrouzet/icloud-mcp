//go:build linux

package onboard

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// secretToolName is the libsecret command line tool. Distributions place it in
// different prefixes, so it is resolved on PATH.
const secretToolName = "secret-tool"

// secretServiceLabel is the human-readable label of the stored item.
const secretServiceLabel = "icloud-mcp app-specific password" //nolint:gosec // G101: a label, not a credential value.

// SecretServiceStore keeps the app-specific password in the Secret Service
// through secret-tool.
type SecretServiceStore struct {
	// run executes one secret-tool command with the given standard input.
	run func(ctx context.Context, stdin, path string, args ...string) error
}

// NewSecretServiceStore returns the Secret Service store.
func NewSecretServiceStore() SecretServiceStore {
	return SecretServiceStore{run: runSecretTool}
}

// runSecretTool executes secret-tool without a shell. The password arrives on
// standard input, never in the argument list.
func runSecretTool(ctx context.Context, stdin, path string, args ...string) error {
	command := exec.CommandContext(ctx, path, args...) // #nosec G204 -- fixed tool name and generated arguments
	command.Stdin = strings.NewReader(stdin)
	return command.Run()
}

// Kind reports the store name.
func (s SecretServiceStore) Kind() string { return CredentialStoreSecretService }

// CredentialSource returns the accepted Secret Service source value.
func (s SecretServiceStore) CredentialSource() string { return config.CredentialSourceSecretService }

// Location describes the Secret Service item.
func (s SecretServiceStore) Location() string {
	return "the Secret Service item, service " + config.KeychainService
}

// SecretToolStoreArgs returns the secret-tool arguments that write the item.
// secret-tool reads the secret on standard input.
func SecretToolStoreArgs(account string) []string {
	return []string{"store", "--label", secretServiceLabel, "service", config.KeychainService, "account", account}
}

// SecretToolPromptFeed returns the standard input of the store command.
func SecretToolPromptFeed(secret string) string { return secret + "\n" }

// secretToolPath returns the resolved tool path.
func secretToolPath() (string, error) {
	path, err := exec.LookPath(secretToolName)
	if err != nil {
		return "", fmt.Errorf("%s is not installed", secretToolName)
	}
	return path, nil
}

// Save writes the item.
func (s SecretServiceStore) Save(account, secret string) error {
	if err := validateSecretStoreAccount(account); err != nil {
		return err
	}
	if containsControl(secret) {
		return fmt.Errorf("the password must not contain CR, LF, or NUL")
	}
	path, err := secretToolPath()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeCommandTimeout)
	defer cancel()
	run := s.run
	if run == nil {
		run = runSecretTool
	}
	if err := run(ctx, SecretToolPromptFeed(secret), path, SecretToolStoreArgs(account)...); err != nil {
		return fmt.Errorf("writing the Secret Service item failed (%s)", execReason(err))
	}
	return nil
}

// platformStore returns one named store that this platform provides.
func platformStore(name, path string) (SecretStore, error) {
	switch name {
	case CredentialStoreSecretService:
		return NewSecretServiceStore(), nil
	default:
		return nil, fmt.Errorf("%s is not available on Linux", name)
	}
}

// preferredStore returns the platform store when its tool exists.
func preferredStore() (SecretStore, bool) {
	if _, err := secretToolPath(); err != nil {
		return nil, false
	}
	return NewSecretServiceStore(), true
}
