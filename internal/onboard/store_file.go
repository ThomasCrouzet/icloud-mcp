package onboard

import (
	"fmt"
	"os"
	"path/filepath"
)

// Save writes the secret to the store path with mode 0600. It never leaves a
// partial file: the write goes to an exclusive temporary file, then a rename
// replaces the old content.
func (f FileStore) Save(_, secret string) error {
	if f.Path == "" {
		return fmt.Errorf("the password file path is empty")
	}
	if containsControl(secret) {
		return fmt.Errorf("the password must not contain CR, LF, or NUL")
	}
	directory := filepath.Dir(f.Path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("creating the password directory failed (%s)", storeReason(err))
	}
	temporary := f.Path + ".tmp"
	// An exclusive create refuses a planted symbolic link or stale file.
	_ = os.Remove(temporary)
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- operator-selected configuration path
	if err != nil {
		return fmt.Errorf("creating the password file failed (%s)", storeReason(err))
	}
	if _, err := file.WriteString(secret + "\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(temporary)
		return fmt.Errorf("writing the password file failed (%s)", storeReason(err))
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("closing the password file failed (%s)", storeReason(err))
	}
	if err := os.Rename(temporary, f.Path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("installing the password file failed (%s)", storeReason(err))
	}
	info, err := os.Stat(f.Path)
	if err != nil {
		return fmt.Errorf("checking the password file failed (%s)", storeReason(err))
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("the password file is group or world accessible")
	}
	return nil
}
