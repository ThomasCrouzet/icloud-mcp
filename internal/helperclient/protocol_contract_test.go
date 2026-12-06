package helperclient_test

import (
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// TestEveryClientSpeaksTheHelperProtocolVersion keeps the Go clients and the
// Swift helper on one protocol version. One helper app serves every domain,
// so a client that lags behind fails with helper_version_mismatch on a real
// Mac while its own unit tests still pass.
func TestEveryClientSpeaksTheHelperProtocolVersion(t *testing.T) {
	source, err := os.ReadFile("../../helper/macos/Sources/HelperCore/Envelope.swift")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`public static let version = (\d+)`).FindSubmatch(source)
	if match == nil {
		t.Fatal("Envelope.swift declares no helper protocol version")
	}
	helper, err := strconv.Atoi(string(match[1]))
	if err != nil {
		t.Fatal(err)
	}
	if helperclient.ProtocolVersion != helper {
		t.Errorf("helperclient speaks version %d, the helper serves %d", helperclient.ProtocolVersion, helper)
	}
	if reminders.ProtocolVersion != helper {
		t.Errorf("the Reminders client speaks version %d, the helper serves %d", reminders.ProtocolVersion, helper)
	}
}
