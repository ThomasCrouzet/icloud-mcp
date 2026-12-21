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
func TestLiveSmoke(t *testing.T) {
	lookup, err := livesmoke.ConfigLookup(os.Getenv)
	if err != nil {
		t.Fatal(err)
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
	report := livesmoke.Run(ctx, livesmoke.Services{
		Calendar: newCalendarClient(cfg),
		Contacts: contactsService,
		Mail:     mailService,
	}, livesmoke.NewRunID())
	t.Log("\n" + report.String())
	if report.Failed() != 0 {
		t.Fatalf("live smoke failed: %d failed steps or leftovers; the lines above name each one", report.Failed())
	}
}
