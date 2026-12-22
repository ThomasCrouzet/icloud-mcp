//go:build livesmoke

package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/livesmoke"
)

// TestLiveSmoke runs the opt-in smoke suite against a real iCloud account. It
// compiles only with the livesmoke build tag, it needs the opt-in variable, and
// it refuses to run when CI or GITHUB_ACTIONS is set. See docs/live-smoke.md.
//
// The credential comes from ICLOUD_MCP_CREDENTIAL_SOURCE, as for the server.
// The test never reads, prints, or logs it. Every failure line carries a step
// name and an error code, never an error message.
//
// SIGINT, SIGTERM, and SIGHUP start the cleanup, and a second signal does not
// stop it. The run name is logged before the first create. Run with -v, so that
// go test prints that line at once: after a SIGKILL, the resources whose name
// starts with icloud-mcp-test- are the leftovers to delete by hand.
//
// A go test timeout is a panic, and it runs no cleanup: keep the default
// -timeout (10m) or a longer one. A signal sent only to the go test process does
// not reach this binary: send it to the process group.
func TestLiveSmoke(t *testing.T) {
	lookup, err := livesmoke.ConfigLookup(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if !testing.Verbose() {
		t.Fatal("run with -v: the run name must show before the first create, so that a killed run can be cleaned by hand")
	}
	cfg, err := config.LoadFrom(lookup)
	if err != nil {
		// Configuration errors carry a reason code and no value.
		t.Fatalf("live smoke configuration refused: %v", err)
	}
	contactsService, mailService, err := newOptionalServices(cfg)
	if err != nil {
		t.Fatal("live smoke services could not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	report := livesmoke.RunLocal(ctx, livesmoke.Services{
		Calendar: newCalendarClient(cfg),
		Contacts: contactsService,
		Mail:     mailService,
	}, livesmoke.NewRunID(), t.Logf)
	t.Log("\n" + report.String())
	if report.Failed() != 0 {
		t.Fatalf("live smoke failed: %d failed steps or leftovers; the lines above name each one", report.Failed())
	}
}
