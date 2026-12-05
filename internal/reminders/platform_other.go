//go:build !darwin

package reminders

import (
	"context"
	"net"
)

// unsupportedLauncher reports that Reminders need macOS. It starts nothing.
type unsupportedLauncher struct{}

func (unsupportedLauncher) Launch(context.Context, LaunchOptions) (Endpoint, error) {
	return Endpoint{}, unavailable(ReasonNotDarwin, "Reminders need macOS with the signed helper")
}

// unsupportedVerifier refuses every peer.
type unsupportedVerifier struct{}

func (unsupportedVerifier) VerifyPeer(context.Context, *net.UnixConn, string) error {
	return unavailable(ReasonNotDarwin, "Reminders need macOS with the signed helper")
}

func platformLauncher() Launcher     { return unsupportedLauncher{} }
func platformVerifier() PeerVerifier { return unsupportedVerifier{} }

// Supported reports whether this build can run the Reminders helper.
func Supported() bool { return false }
