package onboard

import "golang.org/x/sys/unix"

// Terminal ioctl numbers of this platform.
const (
	ioctlReadTermios  = unix.TIOCGETA
	ioctlWriteTermios = unix.TIOCSETA
)
