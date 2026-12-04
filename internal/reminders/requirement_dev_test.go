//go:build icloudmcp_dev_adhoc_helper

package reminders

import (
	"strings"
	"testing"
)

const testCDHash = "0123456789abcdef0123456789abcdef01234567"

func TestDevBuildPinsTheHelperCDHash(t *testing.T) {
	if !DevAdhocHelper {
		t.Fatal("dev build does not report DevAdhocHelper")
	}
	requirement, err := devRequirement(testCDHash)
	if err != nil {
		t.Fatalf("devRequirement: %v", err)
	}
	want := `identifier "io.github.thomascrouzet.icloud-mcp.reminders" and cdhash H"` + testCDHash + `"`
	if requirement != want {
		t.Fatalf("requirement = %s, want %s", requirement, want)
	}
}

// TestDevBuildWithoutPinStartsNoHelper checks that a development build
// without a valid cdhash refuses the requirement, so the launcher and the
// peer check stop with a clear reason.
func TestDevBuildWithoutPinStartsNoHelper(t *testing.T) {
	for _, bad := range []string{
		"",
		testCDHash[:39],
		strings.ToUpper(testCDHash),
		testCDHash[:38] + `"x`,
		testCDHash + "00",
	} {
		_, err := devRequirement(bad)
		typed := AsError(err)
		if typed == nil || typed.Code != CodeUnavailable || typed.Reason != ReasonDevHelperNotPinned {
			t.Fatalf("devRequirement(%q) = %v, want unavailable/%s", bad, err, ReasonDevHelperNotPinned)
		}
	}
	saved := devHelperCDHash
	t.Cleanup(func() { devHelperCDHash = saved })
	devHelperCDHash = ""
	if _, err := helperRequirement(); AsError(err) == nil || AsError(err).Reason != ReasonDevHelperNotPinned {
		t.Fatalf("helperRequirement without pin = %v", err)
	}
	devHelperCDHash = testCDHash
	if requirement, err := helperRequirement(); err != nil || !strings.Contains(requirement, testCDHash) {
		t.Fatalf("helperRequirement with pin = %q, %v", requirement, err)
	}
}
