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

// swiftCode returns the source of a Swift file without its comments.
func swiftCode(t *testing.T, path string) string {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(string(source), "")
}

// TestTheBudgetClockIsTheContinuousClockInTheSource pins the clock of the Maps
// budget in the source. A unit test cannot put the Mac to sleep, so no Swift
// test proves that the clock keeps counting during sleep: every Swift test
// injects its own clock. This test fails when the budget file names a clock
// that stops during sleep (SuspendingClock, the system uptime, a dispatch or
// mach tick) or a wall clock (Date, CFAbsoluteTime), and when the default of
// the router is not the budget clock. It checks the text, not the behavior.
// The behavior rests on the Apple documentation of ContinuousClock and on the
// live check on a Mac that sleeps.
func TestTheBudgetClockIsTheContinuousClockInTheSource(t *testing.T) {
	budget := swiftCode(t, "../../helper/macos/Sources/MapsDomain/MapsBudget.swift")
	if !regexp.MustCompile(`static let productionClock = ContinuousClock\(\)`).MatchString(budget) {
		t.Error("MapsBudget.swift does not declare the production clock as ContinuousClock()")
	}
	for _, word := range []string{
		"SuspendingClock", "systemUptime", "uptimeNanoseconds", "DispatchTime",
		"mach_absolute_time", "clock_gettime", "CLOCK_UPTIME_RAW", "ProcessInfo",
		"Date(", "Date.", "CFAbsoluteTime", "CACurrentMediaTime", "timeIntervalSince1970",
	} {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(word)).MatchString(budget) {
			t.Errorf("MapsBudget.swift uses %q: the budget clock must be ContinuousClock only", word)
		}
	}
	if n := len(regexp.MustCompile(`\bContinuousClock\b`).FindAllString(budget, -1)); n != 1 {
		t.Errorf("MapsBudget.swift names ContinuousClock %d times, want 1 (the production clock)", n)
	}
	if !regexp.MustCompile(`seconds\(on: productionClock, since: origin\)`).MatchString(budget) {
		t.Error("continuousSeconds() does not read the production clock")
	}
	router := swiftCode(t, "../../helper/macos/Sources/MapsDomain/MapsRouter.swift")
	if !regexp.MustCompile(`monotonic: @escaping @Sendable \(\) -> TimeInterval = MapsBudget\.continuousSeconds`).MatchString(router) {
		t.Error("MapsRouter.swift: the default request clock is not MapsBudget.continuousSeconds")
	}
	domain := swiftCode(t, "../../helper/macos/Sources/MapsDomain/MapsDomain.swift")
	if !regexp.MustCompile(`budget: MapsBudget = MapsBudget\(\)`).MatchString(domain) {
		t.Error("MapsDomain.swift: the default budget is not MapsBudget() with its production clock")
	}
}
