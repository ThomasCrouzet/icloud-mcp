package maps

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// TestBoundsEqualTheHelperLimits compares every bound with MapsLimits.swift.
// One side that moves alone fails here, not in a live call.
func TestBoundsEqualTheHelperLimits(t *testing.T) {
	source, err := os.ReadFile("../../helper/macos/Sources/MapsDomain/MapsLimits.swift")
	if err != nil {
		t.Fatal(err)
	}
	swift := func(name string) int {
		match := regexp.MustCompile(`static let ` + name + ` = ([0-9_]+)`).FindSubmatch(source)
		if match == nil {
			t.Fatalf("MapsLimits.swift declares no %s", name)
		}
		value, err := strconv.Atoi(string(regexp.MustCompile(`_`).ReplaceAll(match[1], nil)))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	seconds := func(value time.Duration) int { return int(value / time.Second) }
	pairs := map[string][2]int{
		"callsPerWindow":        {CallsPerWindow, swift("callsPerWindow")},
		"windowSeconds":         {seconds(Window), swift("windowSeconds")},
		"callTimeoutSeconds":    {seconds(CallTimeout), swift("callTimeoutSeconds")},
		"requestCapSeconds":     {seconds(RequestCap), swift("requestCapSeconds")},
		"workBudgetSeconds":     {seconds(HelperWorkBudget), swift("workBudgetSeconds")},
		"retryAfterSeconds":     {seconds(RetryAfter), swift("retryAfterSeconds")},
		"maxDepartureDays":      {int(MaxDepartureAhead / (24 * time.Hour)), swift("maxDepartureDays")},
		"departureSkewSeconds":  {seconds(DepartureSkew), swift("departureSkewSeconds")},
		"maxQueryBytes":         {MaxQueryBytes, swift("maxQueryBytes")},
		"maxAddressBytes":       {MaxAddressBytes, swift("maxAddressBytes")},
		"defaultRadiusMeters":   {DefaultRadiusMeters, swift("defaultRadiusMeters")},
		"maxRadiusMeters":       {MaxRadiusMeters, swift("maxRadiusMeters")},
		"defaultLimit":          {DefaultLimit, swift("defaultLimit")},
		"maxLimit":              {MaxLimit, swift("maxLimit")},
		"maxCoordinateDecimals": {MaxCoordinateDecimals, swift("maxCoordinateDecimals")},
	}
	for name, pair := range pairs {
		if pair[0] != pair[1] {
			t.Errorf("%s: Go %d, Swift %d", name, pair[0], pair[1])
		}
	}
}
