//go:build !linux && !darwin

package onboard

import "errors"

// echoState is empty on a platform without terminal echo control.
type echoState struct{}

// errEchoUnsupported reports a platform without terminal echo control.
var errEchoUnsupported = errors.New("terminal echo control is unavailable on this platform")

// isTerminal reports that this platform has no terminal echo control.
func isTerminal(uintptr) bool { return false }

// disableEcho reports that this platform has no terminal echo control.
func disableEcho(uintptr) (echoState, error) { return echoState{}, errEchoUnsupported }

// restoreEcho does nothing on this platform.
func restoreEcho(uintptr, echoState) {}
