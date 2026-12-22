package main

import (
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
	"github.com/ThomasCrouzet/icloud-mcp/internal/music"
)

// TestTheMusicWorkBudgetStaysBelowTheExchangeTimeout pins the Music deadline
// chain: helper work budget 12 s < default socket exchange 15 s < tool timeout.
// The helper answers work_timeout before the client ends the exchange.
func TestTheMusicWorkBudgetStaysBelowTheExchangeTimeout(t *testing.T) {
	if music.HelperWorkBudget != 12*time.Second {
		t.Fatalf("music helper work budget = %s, want the 12 s of MusicLimits.swift", music.HelperWorkBudget)
	}
	if music.HelperWorkBudget <= 10*time.Second {
		t.Fatalf("music helper work budget %s must exceed the 10 s helper default", music.HelperWorkBudget)
	}
	if music.HelperWorkBudget >= machelper.DefaultExchangeTimeout {
		t.Fatalf("music helper work budget %s must stay below the exchange timeout %s", music.HelperWorkBudget, machelper.DefaultExchangeTimeout)
	}
	if toolTimeout <= machelper.DefaultExchangeTimeout {
		t.Fatalf("tool timeout %s must exceed the exchange timeout %s", toolTimeout, machelper.DefaultExchangeTimeout)
	}
}
