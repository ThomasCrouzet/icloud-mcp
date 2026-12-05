//go:build linux

package config

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

// credentialCommandTimeout bounds one secret store command.
const credentialCommandTimeout = 10 * time.Second

// secretToolName is the libsecret command line tool. It is resolved on PATH
// because distributions place it in different prefixes.
const secretToolName = "secret-tool"

// secretToolExec runs one secret-tool command. Tests replace it and inspect
// argv.
var secretToolExec = runSecretCommand

func runSecretCommand(ctx context.Context, path string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, path, args...) // #nosec G204 -- fixed tool name and generated arguments
	return command.Output()
}

// SecretToolLookupArgs returns the secret-tool arguments that print the
// password for account. The password arrives on stdout; the arguments never
// carry it.
func SecretToolLookupArgs(account string) []string {
	return []string{"lookup", "service", KeychainService, "account", account}
}

// readSecretServicePassword reads the Secret Service item that setup wrote.
func readSecretServicePassword(account string) (string, error) {
	if err := validCredentialAccount(account); err != nil {
		return "", err
	}
	path, err := exec.LookPath(secretToolName)
	if err != nil {
		return "", fmt.Errorf("%s: %s is not installed", credentialSourceEnvVar, secretToolName)
	}
	ctx, cancel := context.WithTimeout(context.Background(), credentialCommandTimeout)
	defer cancel()
	output, err := secretToolExec(ctx, path, SecretToolLookupArgs(account)...)
	if err != nil {
		return "", fmt.Errorf("reading %s from the Secret Service failed (%s)", credentialSourceEnvVar, commandReason(err))
	}
	secret := trimSecret(output)
	if secret == "" {
		return "", fmt.Errorf("%s: the Secret Service item is empty", credentialSourceEnvVar)
	}
	return secret, nil
}

// readKeychainPassword reports that the macOS Keychain is not available here.
func readKeychainPassword(string) (string, error) {
	return "", fmt.Errorf("%s: %s is available on macOS only", credentialSourceEnvVar, CredentialSourceKeychain)
}
