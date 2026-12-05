//go:build !darwin

package machelper

import (
	"context"
	"net"
)

// unsupportedLauncher reports that the helper needs macOS. It starts nothing.
type unsupportedLauncher struct{}

func (unsupportedLauncher) Launch(context.Context, LaunchOptions) (Endpoint, error) {
	return Endpoint{}, Unavailable(ReasonNotDarwin, "the helper needs macOS 14 or later with the signed app")
}

// unsupportedVerifier refuses every peer.
type unsupportedVerifier struct{}

func (unsupportedVerifier) VerifyPeer(context.Context, *net.UnixConn, string) error {
	return Unavailable(ReasonNotDarwin, "the helper needs macOS 14 or later with the signed app")
}

func platformLauncher() Launcher     { return unsupportedLauncher{} }
func platformVerifier() PeerVerifier { return unsupportedVerifier{} }

// Supported reports whether this build can run the macOS helper.
func Supported() bool { return false }
