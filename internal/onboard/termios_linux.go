package onboard

import "golang.org/x/sys/unix"

// Terminal ioctl numbers of this platform.
const (
	ioctlReadTermios  = unix.TCGETS
	ioctlWriteTermios = unix.TCSETS
)
