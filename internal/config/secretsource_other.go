//go:build !darwin && !linux

package config

import "fmt"

// readKeychainPassword reports that the macOS Keychain is not available on
// this platform.
func readKeychainPassword(string) (string, error) {
	return "", fmt.Errorf("%s: %s is available on macOS only", credentialSourceEnvVar, CredentialSourceKeychain)
}

// readSecretServicePassword reports that the Secret Service is not available on
// this platform.
func readSecretServicePassword(string) (string, error) {
	return "", fmt.Errorf("%s: %s is available on Linux only", credentialSourceEnvVar, CredentialSourceSecretService)
}
