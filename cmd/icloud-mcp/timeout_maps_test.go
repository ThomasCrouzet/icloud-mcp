package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/maps"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// stuckMaps blocks until the tool deadline cancels its context. It records the
// deadline that it saw, so a test reads the bound that the middleware set.
type stuckMaps struct {
	seen chan time.Time
}

func (s *stuckMaps) wait(ctx context.Context) error {
	if deadline, ok := ctx.Deadline(); ok {
		s.seen <- deadline
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *stuckMaps) TravelTime(ctx context.Context, _ maps.TravelArgs) (maps.Travel, error) {
	return maps.Travel{}, s.wait(ctx)
}

func (s *stuckMaps) SearchPlaces(ctx context.Context, _ maps.SearchArgs) (maps.SearchResult, error) {
	return maps.SearchResult{}, s.wait(ctx)
}

func (s *stuckMaps) Geocode(ctx context.Context, _ string) (maps.Place, error) {
	return maps.Place{}, s.wait(ctx)
}

func (s *stuckMaps) ReverseGeocode(ctx context.Context, _ maps.Location) (maps.Place, error) {
	return maps.Place{}, s.wait(ctx)
}

// TestTheMapsDeadlineChainEndsAtTheToolTimeout traces the wait of a Maps call
// through every deadline in the process, from the inside out:
//
//	MapKit call 30 s < request cap 32 s < helper work budget 35 s
//	  < socket exchange 40 s
//
// and the tool timeout of 25 s cuts a call first, because the middleware owns
// the context of every handler. The retry delay of 30 s is longer than the tool
// timeout, so no tool call holds it: the server never sleeps and the caller
// waits.
func TestTheMapsDeadlineChainEndsAtTheToolTimeout(t *testing.T) {
	if maps.CallTimeout >= maps.RequestCap || maps.RequestCap >= maps.HelperWorkBudget || maps.HelperWorkBudget >= maps.ExchangeTimeout {
		t.Fatal("the helper deadlines are not nested")
	}
	if toolTimeout >= maps.CallTimeout {
		t.Fatalf("tool timeout %s must cut a call before the MapKit timeout %s", toolTimeout, maps.CallTimeout)
	}
	if maps.RetryAfter <= toolTimeout+toolTimeoutGrace {
		t.Fatalf("retry delay %s fits inside the tool deadline %s, so a call could wait for it", maps.RetryAfter, toolTimeout+toolTimeoutGrace)
	}
	if maps.ExchangeTimeout >= 60*time.Second {
		t.Fatalf("exchange timeout %s is not below the 60 s window of the budget", maps.ExchangeTimeout)
	}
}

func TestAStuckMapsCallEndsAtTheToolDeadlineWithATimeout(t *testing.T) {
	const marker = "SECRETMARKER"
	service := &stuckMaps{seen: make(chan time.Time, 4)}
	red := security.NewRedactor("synthetic-timeout-secret")
	plan := mcptools.NewCapabilityPlanFromConfig(true, config.CapabilitySet{MapsRead: true})
	deadline := 150 * time.Millisecond
	s := newMCPServerWithLimit(red, plan, deadline, 50*time.Millisecond, make(chan struct{}, 4))
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service: &icloud.MockService{}, MapsService: service,
		Audit: security.NewAuditLogger(io.Discard), Redactor: red,
	}, plan)
	c := timeoutProtocolClient(t, s)

	start := time.Now()
	request := mcp.CallToolRequest{}
	request.Params.Name = "geocode_address"
	request.Params.Arguments = map[string]any{"address": marker}
	result, err := c.CallTool(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if elapsed > 5*time.Second {
		t.Fatalf("the call took %s, the tool deadline is %s", elapsed, deadline)
	}
	payload := timeoutPayload(t, result)
	if !result.IsError || payload["code"] != "timeout" || payload["retryable"] == true {
		t.Fatalf("payload = %v", payload)
	}
	if _, has := payload["reconciliation"]; has {
		t.Fatalf("a read only Maps call needs no reconciliation hint: %v", payload)
	}
	if text, _ := mcp.AsTextContent(result.Content[0]); strings.Contains(text.Text, marker) {
		t.Fatal("the timeout result quotes the address")
	}
	select {
	case seen := <-service.seen:
		if seen.Sub(start) > deadline+time.Second {
			t.Fatalf("the handler context held a deadline %s away, want about %s", seen.Sub(start), deadline)
		}
	default:
		t.Fatal("the handler never ran")
	}
}
