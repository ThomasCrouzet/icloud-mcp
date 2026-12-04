//go:build icloudmcp_dev_adhoc_helper

package reminders

import "testing"

func TestDevBuildChecksTheIdentifierOnly(t *testing.T) {
	if !DevAdhocHelper || HelperRequirement != `identifier "io.github.thomascrouzet.icloud-mcp.reminders"` {
		t.Fatalf("dev build: DevAdhocHelper=%v requirement=%s", DevAdhocHelper, HelperRequirement)
	}
}
