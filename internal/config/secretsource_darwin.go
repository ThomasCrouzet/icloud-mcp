//go:build darwin

package config

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

// credentialCommandTimeout bounds one secret store command.
const credentialCommandTimeout = 10 * time.Second

// securityTool is the fixed macOS Keychain command line tool.
const securityTool = "/usr/bin/security"

// keychainExec runs one security command. Tests replace it and inspect argv.
var keychainExec = runSecretCommand

func runSecretCommand(ctx context.Context, path string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, path, args...) // #nosec G204 -- fixed tool path and generated arguments
	return command.Output()
}

// KeychainLookupArgs returns the security arguments that print the password of
// the item for account. The password arrives on stdout; the arguments never
// carry it.
func KeychainLookupArgs(account string) []string {
	return []string{"find-generic-password", "-a", account, "-s", KeychainService, "-w"}
}

// readKeychainPassword reads the generic password that setup wrote. A Keychain
// read can show a desktop prompt, so the server reports a failure code and
// never blocks past the command timeout.
func readKeychainPassword(account string) (string, error) {
	if err := validCredentialAccount(account); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), credentialCommandTimeout)
	defer cancel()
	output, err := keychainExec(ctx, securityTool, KeychainLookupArgs(account)...)
	if err != nil {
		return "", fmt.Errorf("reading %s from the macOS Keychain failed (%s)", credentialSourceEnvVar, commandReason(err))
	}
	secret := trimSecret(output)
	if secret == "" {
		return "", fmt.Errorf("%s: the macOS Keychain item is empty", credentialSourceEnvVar)
	}
	return secret, nil
}

// readSecretServicePassword reports that the Linux Secret Service is not
// available here.
func readSecretServicePassword(string) (string, error) {
	return "", fmt.Errorf("%s: %s is available on Linux only", credentialSourceEnvVar, CredentialSourceSecretService)
}
