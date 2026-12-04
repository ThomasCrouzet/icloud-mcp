//go:build darwin && icloudmcp_dev_adhoc_helper

package reminders

import (
	"context"
	"testing"
)

// TestDevLauncherWithoutPinStartsNoHelper checks that a development build
// without a helper cdhash refuses to start the helper.
func TestDevLauncherWithoutPinStartsNoHelper(t *testing.T) {
	saved := devHelperCDHash
	t.Cleanup(func() { devHelperCDHash = saved })
	devHelperCDHash = ""
	called := false
	launcher := &darwinLauncher{created: map[string]bool{}, base: func() (string, error) {
		called = true
		return "/var/folders/x/T", nil
	}}
	_, err := launcher.Launch(context.Background(), LaunchOptions{})
	if typed := AsError(err); typed == nil || typed.Reason != ReasonDevHelperNotPinned {
		t.Fatalf("Launch = %v, want unavailable/%s", err, ReasonDevHelperNotPinned)
	}
	if called || len(launcher.created) != 0 {
		t.Fatal("the launcher went past the pin check")
	}
}
