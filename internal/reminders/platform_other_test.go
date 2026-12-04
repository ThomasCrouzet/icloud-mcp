//go:build !darwin

package reminders_test

import (
	"context"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// TestNonDarwinBuildReportsNotDarwin proves that a non-darwin build starts no
// helper and reports unavailable with reason not_darwin.
func TestNonDarwinBuildReportsNotDarwin(t *testing.T) {
	if reminders.Supported() {
		t.Fatal("non-darwin build reports Reminders support")
	}
	client := reminders.NewDefaultClient()
	_, err := client.Status(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonNotDarwin)
	_, err = reminders.NewAuthorizeClient().RequestAccess(context.Background())
	requireCode(t, err, reminders.CodeUnavailable, reminders.ReasonNotDarwin)
}
