package onboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// SecretStore saves the app-specific password so that the server reads it
// without a secret in an environment variable.
type SecretStore interface {
	// Kind returns "keychain", "secret-service", or "file".
	Kind() string
	// CredentialSource returns the ICLOUD_MCP_CREDENTIAL_SOURCE value that
	// makes the server read this secret.
	CredentialSource() string
	// Save stores secret for account, which is the Apple ID.
	Save(account, secret string) error
	// Location describes the stored item without the secret.
	Location() string
}

// FileStore keeps the secret in a mode 0600 file under the user configuration
// directory.
type FileStore struct {
	Path string
}

const (
	fileStoreDirectory  = "icloud-mcp"
	fileStoreSecretName = "password"
)

// Store names accepted by the setup command.
const (
	CredentialStoreAuto          = "auto"
	CredentialStoreFile          = "file"
	CredentialStoreKeychain      = "keychain"
	CredentialStoreSecretService = "secret-service"
)

// storeCommandTimeout bounds one secret store command.
const storeCommandTimeout = 15 * time.Second

// DefaultSecretPath returns <user config dir>/icloud-mcp/password.
func DefaultSecretPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", errors.New("cannot find the user configuration directory")
	}
	return filepath.Join(base, fileStoreDirectory, fileStoreSecretName), nil
}

// NewFileStore returns the fallback store at path. An empty path selects the
// user configuration directory.
func NewFileStore(path string) (FileStore, error) {
	if path == "" {
		defaultPath, err := DefaultSecretPath()
		if err != nil {
			return FileStore{}, err
		}
		path = defaultPath
	}
	if !filepath.IsAbs(path) {
		return FileStore{}, errors.New("the password file path must be absolute")
	}
	return FileStore{Path: path}, nil
}

// Kind reports the store name.
func (f FileStore) Kind() string { return CredentialStoreFile }

// CredentialSource returns the file credential source for this path.
func (f FileStore) CredentialSource() string { return credentialSourceFile + f.Path }

// Location describes the password file.
func (f FileStore) Location() string { return "the mode 0600 file " + f.Path }

// credentialSourceFile is the accepted file prefix.
const credentialSourceFile = "file:"

// StoreByName returns one store. An empty name selects the platform default.
func StoreByName(name, path string) (SecretStore, error) {
	switch name {
	case "", CredentialStoreAuto:
		return AutoStore(path)
	case CredentialStoreFile:
		return NewFileStore(path)
	default:
		return platformStore(name, path)
	}
}

// AutoStore returns the preferred store of this platform. It falls back to the
// password file when a secret store is missing.
func AutoStore(path string) (SecretStore, error) {
	if store, ok := preferredStore(); ok {
		return store, nil
	}
	return NewFileStore(path)
}

// DefaultCredentialSource returns the credential source of the automatic store
// on this platform, so a generated block matches what setup would store.
func DefaultCredentialSource(passwordPath string) (string, error) {
	store, err := AutoStore(passwordPath)
	if err != nil {
		return "", err
	}
	return store.CredentialSource(), nil
}

// validateSecretStoreAccount rejects an account that could change the argument
// list of a secret store command.
func validateSecretStoreAccount(account string) error {
	if account == "" || !plainASCII(account) || containsControl(account) {
		return fmt.Errorf("the Apple ID must be a plain ASCII address")
	}
	return nil
}

// plainASCII reports whether value contains no byte above 0x7f.
func plainASCII(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] >= 0x80 {
			return false
		}
	}
	return true
}

// containsControl reports whether value contains CR, LF, or NUL.
func containsControl(value string) bool {
	for _, r := range value {
		if r == '\r' || r == '\n' || r == 0 {
			return true
		}
	}
	return false
}
