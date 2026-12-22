package maps

import (
	"os"
	"regexp"
	"strconv"
	"strings"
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

// swiftCode returns the source of a Swift file without its line comments.
func swiftCode(t *testing.T, path string) string {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return stripLineComments(string(source))
}

func stripLineComments(source string) string {
	return regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(source, "")
}

// budgetClockProblems lists what is wrong with the clock of the Maps budget in
// the text of three Swift files (comments are stripped first). It checks the
// text, not the behavior.
//
// A harmless edit passes: a type annotation on the production clock, or
// another reading of ContinuousClock. A clock that stops during sleep, a wall
// clock, or a constant fails. The check counts ContinuousClock() initializers,
// not every mention of the type name.
func budgetClockProblems(budgetSource, routerSource, domainSource string) []string {
	var problems []string
	budget := stripLineComments(budgetSource)
	router := stripLineComments(routerSource)
	domain := stripLineComments(domainSource)
	if !regexp.MustCompile(`static let productionClock(?:\s*:\s*ContinuousClock)?\s*=\s*ContinuousClock\(\)`).MatchString(budget) {
		problems = append(problems, "MapsBudget.swift does not declare the production clock as ContinuousClock()")
	}
	for _, word := range []string{
		"SuspendingClock", "systemUptime", "uptimeNanoseconds", "DispatchTime",
		"mach_absolute_time", "clock_gettime", "CLOCK_UPTIME_RAW", "ProcessInfo",
		"Date(", "Date.", "CFAbsoluteTime", "CACurrentMediaTime", "timeIntervalSince1970",
	} {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(word)).MatchString(budget) {
			problems = append(problems, "MapsBudget.swift uses "+word+": the budget clock must be ContinuousClock only")
		}
	}
	if n := len(regexp.MustCompile(`\bContinuousClock\(\)`).FindAllString(budget, -1)); n != 1 {
		problems = append(problems, "MapsBudget.swift creates ContinuousClock() "+strconv.Itoa(n)+" times, want 1 (the production clock)")
	}
	if !regexp.MustCompile(`seconds\(on: productionClock, since: origin\)`).MatchString(budget) {
		problems = append(problems, "continuousSeconds() does not read the production clock")
	}
	// The default of the init is the production reading. A constant or a
	// wall clock there passes every Swift test that injects its own clock.
	if !regexp.MustCompile(`now: @escaping @Sendable \(\) -> TimeInterval = MapsBudget\.continuousSeconds\b`).MatchString(budget) {
		problems = append(problems, "MapsBudget.init: the default now is not MapsBudget.continuousSeconds")
	}
	if !regexp.MustCompile(`monotonic: @escaping @Sendable \(\) -> TimeInterval = MapsBudget\.continuousSeconds`).MatchString(router) {
		problems = append(problems, "MapsRouter.swift: the default request clock is not MapsBudget.continuousSeconds")
	}
	if !regexp.MustCompile(`budget: MapsBudget = MapsBudget\(\)`).MatchString(domain) {
		problems = append(problems, "MapsDomain.swift: the default budget is not MapsBudget() with its production clock")
	}
	return problems
}

func readSwift(t *testing.T, name string) string {
	t.Helper()
	source, err := os.ReadFile("../../helper/macos/Sources/MapsDomain/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

// TestTheBudgetClockIsTheContinuousClockInTheSource pins the clock of the Maps
// budget in the source. A unit test cannot put the Mac to sleep, so no Swift
// test proves that the clock keeps counting during sleep: every Swift test
// injects its own clock. This test fails when the budget file names a clock
// that stops during sleep (SuspendingClock, the system uptime, a dispatch or
// mach tick) or a wall clock (Date, CFAbsoluteTime), when the default of
// MapsBudget.init is not MapsBudget.continuousSeconds, and when the default of
// the router is not the budget clock. It checks the text, not the behavior.
// The behavior rests on the Apple documentation of ContinuousClock and on the
// live check on a Mac that sleeps.
func TestTheBudgetClockIsTheContinuousClockInTheSource(t *testing.T) {
	problems := budgetClockProblems(
		readSwift(t, "MapsBudget.swift"), readSwift(t, "MapsRouter.swift"), readSwift(t, "MapsDomain.swift"),
	)
	for _, problem := range problems {
		t.Error(problem)
	}
}

// budgetFixture holds the lines of MapsBudget.swift that the clock check reads.
// The test below edits this copy, not the real file, so that a harmless edit
// of the real file does not break the test of the check.
const budgetFixture = `
public init(
    calls: Int = MapsLimits.callsPerWindow,
    now: @escaping @Sendable () -> TimeInterval = MapsBudget.continuousSeconds
) {}
static let productionClock = ContinuousClock()
static let origin = productionClock.now
@Sendable public static func continuousSeconds() -> TimeInterval {
    seconds(on: productionClock, since: origin)
}
static func seconds<C: Clock>(on clock: C, since origin: C.Instant) -> TimeInterval where C.Duration == Duration {
    let elapsed = origin.duration(to: clock.now).components
    return TimeInterval(elapsed.seconds)
}
`

const (
	routerFixture = "monotonic: @escaping @Sendable () -> TimeInterval = MapsBudget.continuousSeconds"
	domainFixture = "budget: MapsBudget = MapsBudget()"
)

// TestTheBudgetClockCheckJudgesEdits runs the check on edited copies of a
// fixture. Three edits keep the clock and must pass. Every other edit changes
// the clock and must fail.
func TestTheBudgetClockCheckJudgesEdits(t *testing.T) {
	if problems := budgetClockProblems(budgetFixture, routerFixture, domainFixture); len(problems) != 0 {
		t.Fatalf("the fixture fails the check: %v", problems)
	}
	const initDefault = "now: @escaping @Sendable () -> TimeInterval = MapsBudget.continuousSeconds"
	edit := func(old, replacement string) string {
		t.Helper()
		if n := strings.Count(budgetFixture, old); n != 1 {
			t.Fatalf("the edit pattern %q occurs %d times in the fixture, want 1", old, n)
		}
		return strings.Replace(budgetFixture, old, replacement, 1)
	}
	harmless := map[string]string{
		"type annotation on the production clock": edit(
			"static let productionClock = ContinuousClock()", "static let productionClock: ContinuousClock = ContinuousClock()"),
		"another reading of ContinuousClock": edit(
			"static let origin = productionClock.now", "static let origin = ContinuousClock.now"),
		"the same reading inside seconds": edit(
			"origin.duration(to: clock.now)", "origin.duration(to: ContinuousClock.now)"),
	}
	for name, source := range harmless {
		if problems := budgetClockProblems(source, routerFixture, domainFixture); len(problems) != 0 {
			t.Errorf("a harmless edit (%s) fails the check: %v", name, problems)
		}
	}
	other := map[string]string{
		"SuspendingClock":         edit("static let productionClock = ContinuousClock()", "static let productionClock = SuspendingClock()"),
		"typed SuspendingClock":   edit("static let productionClock = ContinuousClock()", "static let productionClock: SuspendingClock = SuspendingClock()"),
		"system uptime":           edit(initDefault, "now: @escaping @Sendable () -> TimeInterval = { ProcessInfo.processInfo.systemUptime }"),
		"wall clock default":      edit(initDefault, "now: @escaping @Sendable () -> TimeInterval = { Date().timeIntervalSince1970 }"),
		"constant zero default":   edit(initDefault, "now: @escaping @Sendable () -> TimeInterval = { 0 }"),
		"wall clock reading":      edit("let elapsed = origin.duration(to: clock.now).components", "let elapsed = origin.duration(to: clock.now).components\n    _ = Date()"),
		"second production clock": edit("static let origin = productionClock.now", "static let origin = productionClock.now\nstatic let other = SuspendingClock()"),
	}
	for name, source := range other {
		if problems := budgetClockProblems(source, routerFixture, domainFixture); len(problems) == 0 {
			t.Errorf("an edit to %s passes the check", name)
		}
	}
}
