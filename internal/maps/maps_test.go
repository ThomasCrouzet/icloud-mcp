package maps

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// fakeHelper answers one canned result or failure per operation and records
// every request. No test in this package opens a network connection.
type fakeHelper struct {
	mu       sync.Mutex
	requests []map[string]any
	replies  map[string]any
	failures map[string]map[string]any
}

func newFakeHelper() *fakeHelper {
	return &fakeHelper{replies: map[string]any{}, failures: map[string]map[string]any{}}
}

func (f *fakeHelper) RoundTrip(_ context.Context, _ string, line []byte) ([]byte, error) {
	var request map[string]any
	if err := json.Unmarshal(line, &request); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.requests = append(f.requests, request)
	op, _ := request["op"].(string)
	reply, ok := f.replies[op]
	failure, failed := f.failures[op]
	f.mu.Unlock()
	var payload []byte
	if failed {
		payload, _ = json.Marshal(map[string]any{"v": ProtocolVersion, "ok": false, "error": failure})
	} else {
		if !ok {
			reply = map[string]any{}
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			return nil, err
		}
		payload, _ = json.Marshal(map[string]any{"v": ProtocolVersion, "ok": true, "result": json.RawMessage(encoded)})
	}
	return append(payload, '\n'), nil
}

func (f *fakeHelper) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeHelper) last() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1]
}

type fakeLauncher struct{}

func (fakeLauncher) Launch(_ context.Context, _ helperclient.LaunchOptions) (helperclient.Endpoint, error) {
	return helperclient.Endpoint{Socket: "/tmp/fake.sock", Token: strings.Repeat("ef", 32)}, nil
}

var fixedNow = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func newClient(helper *fakeHelper) *Client {
	client := NewClient(helperclient.Options{Launcher: fakeLauncher{}, Connector: helper})
	client.now = func() time.Time { return fixedNow }
	return client
}

func point(latitude, longitude float64) Location {
	return Location{Latitude: &latitude, Longitude: &longitude}
}

func validationOf(t *testing.T, err error, secrets ...string) {
	t.Helper()
	typed := AsError(err)
	if typed == nil || typed.Code != CodeValidation {
		t.Fatalf("error = %v, want a validation error", err)
	}
	for _, secret := range secrets {
		if strings.Contains(typed.Message, secret) || strings.Contains(typed.Error(), secret) {
			t.Fatalf("the validation message quotes a caller value: %q", typed.Message)
		}
	}
}

func TestBoundsMatchTheDecision(t *testing.T) {
	if CallsPerWindow != 12 || Window != 60*time.Second || CallTimeout != 30*time.Second || RetryAfter != 30*time.Second {
		t.Fatalf("budget %d per %s, timeout %s, retry %s", CallsPerWindow, Window, CallTimeout, RetryAfter)
	}
	if MaxQueryBytes != 256 || MaxAddressBytes != 512 || DefaultRadiusMeters != 1500 || MaxRadiusMeters != 50_000 {
		t.Fatal("text or radius bound differs from the decision")
	}
	if DefaultLimit != 10 || MaxLimit != 25 || MaxDepartureAhead != 7*24*time.Hour {
		t.Fatal("limit or departure bound differs from the decision")
	}
}

func TestEveryRequestStaysOnTheMapsDomain(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpGeocode] = PlaceResult{Place: Place{Latitude: 45.75, Longitude: 4.85}}
	if _, err := newClient(helper).Geocode(context.Background(), "1 Rue Test, Lyon"); err != nil {
		t.Fatalf("geocode: %v", err)
	}
	request := helper.last()
	if request["domain"] != "maps" || request["op"] != "geocode" {
		t.Fatalf("request = %v", request)
	}
	args, _ := request["args"].(map[string]any)
	if args["address"] != "1 Rue Test, Lyon" || len(args) != 1 {
		t.Fatalf("args = %v", args)
	}
}

func TestCoordinatesMustBeFiniteAndInRange(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for _, bad := range [][2]float64{
		{90.000001, 0}, {-90.1, 0}, {0, 180.000001}, {0, -181},
		{math.NaN(), 0}, {0, math.Inf(1)}, {math.Inf(-1), 0},
		{45.1234567, 4}, {45, 4.1234567},
	} {
		_, err := client.ReverseGeocode(context.Background(), point(bad[0], bad[1]))
		validationOf(t, err)
	}
	if helper.count() != 0 {
		t.Fatalf("an invalid coordinate reached the helper %d times", helper.count())
	}
	helper.replies[OpReverseGeocode] = PlaceResult{Place: Place{Latitude: 1, Longitude: 2}}
	for _, good := range [][2]float64{{90, 180}, {-90, -180}, {48.856614, 2.352222}, {0, 0}} {
		if _, err := client.ReverseGeocode(context.Background(), point(good[0], good[1])); err != nil {
			t.Fatalf("%v: %v", good, err)
		}
	}
}

func TestACoordinateNeedsBothValues(t *testing.T) {
	latitude := 1.0
	_, err := newClient(newFakeHelper()).ReverseGeocode(context.Background(), Location{Latitude: &latitude})
	validationOf(t, err)
}

func TestTextBounds(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	secret := "cabinet du docteur Secret"
	_, err := client.SearchPlaces(context.Background(), SearchArgs{
		Text: secret + strings.Repeat("x", MaxQueryBytes), Latitude: ptr(1.0), Longitude: ptr(1.0),
	})
	validationOf(t, err, "Secret", "docteur")
	_, err = client.SearchPlaces(context.Background(), SearchArgs{Text: strings.Repeat("\u00e9", 129), Latitude: ptr(1.0), Longitude: ptr(1.0)})
	validationOf(t, err)
	_, err = client.SearchPlaces(context.Background(), SearchArgs{Text: "   ", Latitude: ptr(1.0), Longitude: ptr(1.0)})
	validationOf(t, err)
	_, err = client.SearchPlaces(context.Background(), SearchArgs{Text: "a\nb", Latitude: ptr(1.0), Longitude: ptr(1.0)})
	validationOf(t, err)
	_, err = client.Geocode(context.Background(), strings.Repeat("a", MaxAddressBytes+1))
	validationOf(t, err)
	_, err = client.Geocode(context.Background(), "12 Rue Secrete\x00")
	validationOf(t, err, "Secrete")
	if helper.count() != 0 {
		t.Fatal("a refused text reached the helper")
	}
	helper.replies[OpSearchPlaces] = SearchResult{Places: []Place{{Latitude: 1, Longitude: 1}}}
	helper.replies[OpGeocode] = PlaceResult{Place: Place{Latitude: 1, Longitude: 1}}
	if _, err := client.SearchPlaces(context.Background(), SearchArgs{Text: strings.Repeat("\u00e9", 128), Latitude: ptr(1.0), Longitude: ptr(1.0)}); err != nil {
		t.Fatalf("256 bytes must pass: %v", err)
	}
	if _, err := client.Geocode(context.Background(), strings.Repeat("a", MaxAddressBytes)); err != nil {
		t.Fatalf("512 bytes must pass: %v", err)
	}
}

func ptr(value float64) *float64 { return &value }

func TestRadiusAndLimitBounds(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	base := SearchArgs{Text: "cafe", Latitude: ptr(1), Longitude: ptr(1)}
	for _, radius := range []int{-1, MaxRadiusMeters + 1} {
		args := base
		args.RadiusMeters = radius
		_, err := client.SearchPlaces(context.Background(), args)
		validationOf(t, err)
	}
	for _, limit := range []int{-1, MaxLimit + 1} {
		args := base
		args.Limit = limit
		_, err := client.SearchPlaces(context.Background(), args)
		validationOf(t, err)
	}
	if helper.count() != 0 {
		t.Fatal("a refused bound reached the helper")
	}
	helper.replies[OpSearchPlaces] = SearchResult{Places: []Place{{Latitude: 1, Longitude: 1}}}
	if _, err := client.SearchPlaces(context.Background(), base); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["radius_meters"] != float64(DefaultRadiusMeters) || args["limit"] != float64(DefaultLimit) {
		t.Fatalf("defaults sent = %v", args)
	}
	edge := base
	edge.RadiusMeters, edge.Limit = MaxRadiusMeters, MaxLimit
	if _, err := client.SearchPlaces(context.Background(), edge); err != nil {
		t.Fatalf("edges: %v", err)
	}
}

func TestSearchRefusesMoreThanTheLimit(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpSearchPlaces] = SearchResult{Places: []Place{{Latitude: 1, Longitude: 1}, {Latitude: 1, Longitude: 2}}}
	args := SearchArgs{Text: "cafe", Latitude: ptr(1), Longitude: ptr(1), Limit: 1}
	_, err := newClient(helper).SearchPlaces(context.Background(), args)
	if typed := AsError(err); typed == nil || typed.Code != CodeProtocolError {
		t.Fatalf("error = %v, want protocol_error", err)
	}
}

func TestTravelValidation(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	here, there := point(45.75, 4.85), point(45.76, 4.86)
	cases := map[string]TravelArgs{
		"mode":        {Origin: here, Destination: there, Mode: "bike"},
		"both place":  {Origin: Location{Address: "x", Latitude: ptr(1), Longitude: ptr(1)}, Destination: there},
		"no place":    {Origin: Location{}, Destination: there},
		"long place":  {Origin: Location{Address: strings.Repeat("a", MaxAddressBytes+1)}, Destination: there},
		"bad point":   {Origin: point(91, 0), Destination: there},
		"too far":     {Origin: here, Destination: there, Departure: ptrTime(fixedNow.Add(MaxDepartureAhead + time.Second))},
		"in the past": {Origin: here, Destination: there, Departure: ptrTime(fixedNow.Add(-DepartureSkew - time.Second))},
	}
	for name, args := range cases {
		if _, err := client.TravelTime(context.Background(), args); AsError(err) == nil || AsError(err).Code != CodeValidation {
			t.Fatalf("%s: error = %v", name, err)
		}
	}
	if helper.count() != 0 {
		t.Fatalf("a refused travel request reached the helper %d times", helper.count())
	}
}

func ptrTime(moment time.Time) *time.Time { return &moment }

func TestTravelDepartureEdges(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpTravelTime] = Travel{Mode: "car", DistanceMeters: 10, TravelTimeSeconds: 20,
		Origin: Coordinate{Latitude: 45.75, Longitude: 4.85}, Destination: Coordinate{Latitude: 45.76, Longitude: 4.86}}
	client := newClient(helper)
	here, there := point(45.75, 4.85), point(45.76, 4.86)
	for _, departure := range []time.Time{fixedNow.Add(MaxDepartureAhead), fixedNow, fixedNow.Add(-DepartureSkew)} {
		if _, err := client.TravelTime(context.Background(), TravelArgs{Origin: here, Destination: there, Departure: &departure}); err != nil {
			t.Fatalf("%s: %v", departure, err)
		}
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["departure"] != "2026-12-21T09:55:00.000Z" || args["mode"] != "car" {
		t.Fatalf("args = %v", args)
	}
}

func TestTravelResultIsChecked(t *testing.T) {
	cases := map[string]Travel{
		"mode":     {Mode: "walk", DistanceMeters: 1, TravelTimeSeconds: 1},
		"negative": {Mode: "car", DistanceMeters: -1, TravelTimeSeconds: 1},
		"time":     {Mode: "car", DistanceMeters: 1, TravelTimeSeconds: -5},
		"point":    {Mode: "car", DistanceMeters: 1, TravelTimeSeconds: 1, Origin: Coordinate{Latitude: 91}},
	}
	for name, reply := range cases {
		helper := newFakeHelper()
		helper.replies[OpTravelTime] = reply
		_, err := newClient(helper).TravelTime(context.Background(), TravelArgs{Origin: point(1, 1), Destination: point(2, 2)})
		if typed := AsError(err); typed == nil || typed.Code != CodeProtocolError {
			t.Fatalf("%s: error = %v, want protocol_error", name, err)
		}
	}
}

func TestRateLimitKeepsItsReasonAndDelay(t *testing.T) {
	helper := newFakeHelper()
	helper.failures[OpGeocode] = map[string]any{
		"code": "rate_limited", "reason": "apple_rate_limit", "message": "slow down", "retry_after_seconds": 30,
	}
	_, err := newClient(helper).Geocode(context.Background(), "1 Rue Test")
	typed := AsError(err)
	if typed == nil || typed.Code != CodeRateLimited || typed.Reason != ReasonAppleRateLimit || typed.RetryAfterSeconds != 30 {
		t.Fatalf("error = %+v", typed)
	}
	if helper.count() != 1 {
		t.Fatalf("the client retried a rate limit: %d requests", helper.count())
	}
}

func TestNoNetworkAndNoRetryOnAnUpstreamFailure(t *testing.T) {
	helper := newFakeHelper()
	helper.failures[OpSearchPlaces] = map[string]any{
		"code": "unavailable", "reason": "upstream", "message": "Apple Maps returned an error",
		"details": map[string]string{"domain": "MKErrorDomain", "code": "2"},
	}
	_, err := newClient(helper).SearchPlaces(context.Background(), SearchArgs{Text: "x", Latitude: ptr(1), Longitude: ptr(1)})
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonUpstream || typed.Details["code"] != "2" {
		t.Fatalf("error = %+v", typed)
	}
	if helper.count() != 1 {
		t.Fatalf("requests = %d, want 1", helper.count())
	}
}

func TestTheDeadlineChainIsOrdered(t *testing.T) {
	// One address pair needs three MapKit calls. The helper caps the sum at
	// RequestCap, and the exchange timeout must outlast the helper work
	// budget, so a helper answer is never cut by the client.
	if CallTimeout >= RequestCap || RequestCap >= HelperWorkBudget || HelperWorkBudget >= ExchangeTimeout {
		t.Fatalf("call %s, request cap %s, helper budget %s, exchange %s", CallTimeout, RequestCap, HelperWorkBudget, ExchangeTimeout)
	}
	// The retry wait is longer than the 25 s tool deadline, so no tool call
	// can hold it: the caller waits, and the server never sleeps.
	if RetryAfter <= 25*time.Second {
		t.Fatalf("retry %s fits inside the tool deadline", RetryAfter)
	}
}
