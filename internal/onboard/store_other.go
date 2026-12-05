//go:build !darwin && !linux

package onboard

import "fmt"

// platformStore reports that this platform provides no secret store.
func platformStore(name, _ string) (SecretStore, error) {
	return nil, fmt.Errorf("%s is not available on this platform", name)
}

// preferredStore reports that this platform provides no secret store, so the
// password file applies.
func preferredStore() (SecretStore, bool) { return nil, false }
