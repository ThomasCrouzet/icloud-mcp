//go:build linux || darwin

package onboard

import (
	"testing"

	"golang.org/x/sys/unix"
)

// TestWithoutEchoClearsEchoOnly keeps the terminal in line mode: a reader
// still receives a complete line after the echo change.
func TestWithoutEchoClearsEchoOnly(t *testing.T) {
	original := unix.Termios{Lflag: unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG}
	changed := withoutEcho(&original)
	if changed.Lflag&unix.ECHO != 0 {
		t.Fatal("local echo is still set")
	}
	if changed.Lflag&unix.ECHONL != 0 {
		t.Fatal("newline echo is still set")
	}
	if changed.Lflag&unix.ICANON == 0 || changed.Lflag&unix.ISIG == 0 {
		t.Fatal("line input or signals were disabled")
	}
	if original.Lflag&unix.ECHO == 0 {
		t.Fatal("the saved state was changed")
	}
}
