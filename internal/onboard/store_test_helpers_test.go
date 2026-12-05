package onboard

import "os"

// writeExecutable creates an executable file that does nothing.
func writeExecutable(path string) error {
	return os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700)
}
