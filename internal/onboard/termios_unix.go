//go:build linux || darwin

package onboard

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// echoState is the terminal state saved before echo is turned off.
type echoState = *unix.Termios

// withoutEcho returns a copy of term with local echo disabled. Line input and
// signals stay enabled, so the reader still receives a complete line.
func withoutEcho(term *unix.Termios) *unix.Termios {
	clone := *term
	clone.Lflag &^= unix.ECHO | unix.ECHONL
	clone.Lflag |= unix.ICANON | unix.ISIG
	return &clone
}

// isTerminal reports whether fd is a terminal.
func isTerminal(fd uintptr) bool {
	_, err := unix.IoctlGetTermios(int(fd), ioctlReadTermios)
	return err == nil
}

// disableEcho turns local echo off and returns the previous state.
func disableEcho(fd uintptr) (echoState, error) {
	state, err := unix.IoctlGetTermios(int(fd), ioctlReadTermios)
	if err != nil {
		return nil, fmt.Errorf("terminal echo control is unavailable: %w", err)
	}
	if err := unix.IoctlSetTermios(int(fd), ioctlWriteTermios, withoutEcho(state)); err != nil {
		return nil, fmt.Errorf("terminal echo control is unavailable: %w", err)
	}
	return state, nil
}

// restoreEcho restores a previous terminal state. A failure leaves the
// terminal with its own echo setting, so it is not fatal.
func restoreEcho(fd uintptr, state echoState) {
	if state == nil {
		return
	}
	_ = unix.IoctlSetTermios(int(fd), ioctlWriteTermios, state)
}
