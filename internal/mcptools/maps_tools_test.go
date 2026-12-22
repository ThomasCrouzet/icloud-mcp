package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/maps"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// fakeMaps records the calls of every Maps tool. It never opens a network
// connection: MapKit sits behind the helper, and the helper is not here.
type fakeMaps struct {
	mu    sync.Mutex
	calls []string
	last  any
	fail  error
}

func (f *fakeMaps) record(name string, args any) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.last = args
	f.mu.Unlock()
}

func (f *fakeMaps) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeMaps) TravelTime(_ context.Context, args maps.TravelArgs) (maps.Travel, error) {
	f.record("travel_time", args)
	if f.fail != nil {
		return maps.Travel{}, f.fail
	}
	mode := args.Mode
	if mode == "" {
		mode = maps.ModeCar
	}
	return maps.Travel{Mode: mode, DistanceMeters: 4200, TravelTimeSeconds: 780,
		Origin: maps.Coordinate{Latitude: 45.75, Longitude: 4.85}, Destination: maps.Coordinate{Latitude: 45.76, Longitude: 4.86}}, nil
}

func (f *fakeMaps) SearchPlaces(_ context.Context, args maps.SearchArgs) (maps.SearchResult, error) {
	f.record("search_places", args)
	if f.fail != nil {
		return maps.SearchResult{}, f.fail
	}
	return maps.SearchResult{Places: []maps.Place{{Name: "Cafe Test", Latitude: 45.75, Longitude: 4.85, Category: "cafe"}}}, nil
}

func (f *fakeMaps) Geocode(_ context.Context, address string) (maps.Place, error) {
	f.record("geocode", address)
	if f.fail != nil {
		return maps.Place{}, f.fail
	}
	return maps.Place{Name: "Place", Address: "1 Rue Test", Latitude: 45.75, Longitude: 4.85}, nil
}

func (f *fakeMaps) ReverseGeocode(_ context.Context, point maps.Location) (maps.Place, error) {
	f.record("reverse_geocode", point)
	if f.fail != nil {
		return maps.Place{}, f.fail
	}
	return maps.Place{Name: "Place", Address: "1 Rue Test", Latitude: *point.Latitude, Longitude: *point.Longitude}, nil
}

type mapsFixture struct {
	server *server.MCPServer
	maps   *fakeMaps
	audit  *bytes.Buffer
	plan   CapabilityPlan
	*drivePhotosFixture
}

func newMapsFixture(t *testing.T, readOnly bool, set config.CapabilitySet) *mapsFixture {
	t.Helper()
	plan := NewCapabilityPlanFromConfig(readOnly, set)
	audit := &bytes.Buffer{}
	s := server.NewMCPServer("icloud-mcp", "test",
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
		server.WithStrictInputSchemaDefault(),
	)
	service := &fakeMaps{}
	RegisterUnified(s, Deps{
		Service:         &icloud.MockService{},
		MapsService:     service,
		Audit:           security.NewAuditLogger(audit),
		Redactor:        security.NewRedactor("surface-app-password"),
		Version:         "test",
		ContactsService: noCallContactsService{},
		MailService:     noCallMailService{},
	}, plan)
	ConfigureSchemaRefusals(s, security.NewRedactor("surface-app-password"))
	return &mapsFixture{server: s, maps: service, audit: audit, plan: plan,
		drivePhotosFixture: &drivePhotosFixture{server: s, audit: audit, plan: plan}}
}

func mapsRead() config.CapabilitySet { return config.CapabilitySet{MapsRead: true} }

func TestMapsToolsFollowTheGate(t *testing.T) {
	off := NewCapabilityPlanFromConfig(false, config.CapabilitySet{})
	for _, name := range mapsReadToolNames() {
		for _, registered := range off.RegisteredTools() {
			if registered == name {
				t.Fatalf("%s is registered with the gate off", name)
			}
		}
	}
	on := NewCapabilityPlanFromConfig(false, mapsRead())
	want := sorted(mapsReadToolNames()...)
	if strings.Join(on.RegisteredTools(), ",") != strings.Join(want, ",") {
		t.Fatalf("tools = %v, want %v", on.RegisteredTools(), want)
	}
	if got := strings.Join(mapsReadToolNames(), ","); got != "get_travel_time,search_places,geocode_address,reverse_geocode" {
		t.Fatalf("names = %s", got)
	}
}

func TestMapsToolsStayUnderGlobalReadOnly(t *testing.T) {
	plan := NewCapabilityPlanFromConfig(true, mapsRead())
	want := sorted(mapsReadToolNames()...)
	if strings.Join(plan.RegisteredTools(), ",") != strings.Join(want, ",") {
		t.Fatalf("read-only tools = %v, want %v", plan.RegisteredTools(), want)
	}
	fixture := newMapsFixture(t, true, mapsRead())
	for name, tool := range fixture.server.ListTools() {
		if name == "icloud_capabilities" {
			continue
		}
		annotations := tool.Tool.Annotations
		if annotations.ReadOnlyHint == nil || !*annotations.ReadOnlyHint {
			t.Fatalf("%s is not annotated read only", name)
		}
		if annotations.DestructiveHint != nil && *annotations.DestructiveHint {
			t.Fatalf("%s is annotated destructive", name)
		}
	}
}

func TestMapsToolsReachTheService(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"get_travel_time", map[string]any{
			"origin": map[string]any{"address": "1 Rue Test, Lyon"}, "destination": map[string]any{"latitude": 45.76, "longitude": 4.86},
			"mode": "walk", "departure": "2026-12-22T09:00:00Z"}, `"travel_time_seconds":780`},
		{"search_places", map[string]any{"text": "cafe", "latitude": 45.75, "longitude": 4.85}, `"name":"Cafe Test"`},
		{"geocode_address", map[string]any{"address": "1 Rue Test, Lyon"}, `"latitude":45.75`},
		{"reverse_geocode", map[string]any{"latitude": 45.75, "longitude": 4.85}, `"address":"1 Rue Test"`},
	}
	for _, c := range cases {
		call := fixture.call(t, c.tool, c.args)
		if call.result == nil || call.result.IsError {
			t.Fatalf("%s failed: %+v", c.tool, call.result)
		}
		if text := resultText(t, call.result); !strings.Contains(text, c.want) {
			t.Fatalf("%s result lacks %s: %s", c.tool, c.want, text)
		}
	}
	if fixture.maps.Count() != 4 {
		t.Fatalf("calls = %v", fixture.maps.calls)
	}
}

func TestMapsToolsRefuseBadInputBeforeTheService(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	bad := []struct {
		tool string
		args map[string]any
	}{
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": "a"}}},
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": "a"}, "destination": map[string]any{"address": "b"}, "mode": "bike"}},
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": "a"}, "destination": map[string]any{"address": "b"}, "departure": "tomorrow"}},
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": "a"}, "destination": map[string]any{"address": "b"}, "arrival": "2026-12-22T09:00:00Z"}},
		{"search_places", map[string]any{"text": "cafe", "latitude": 45.0}},
		{"search_places", map[string]any{"text": "cafe", "latitude": 45.0, "longitude": 4.0, "radius_meters": 50001}},
		{"search_places", map[string]any{"text": "cafe", "latitude": 45.0, "longitude": 4.0, "limit": 26}},
		{"search_places", map[string]any{"text": strings.Repeat("a", 257), "latitude": 45.0, "longitude": 4.0}},
		{"geocode_address", map[string]any{"address": strings.Repeat("a", 513)}},
		{"geocode_address", map[string]any{"address": "a", "extra": 1}},
		{"reverse_geocode", map[string]any{"latitude": 91.0, "longitude": 0.0}},
		{"reverse_geocode", map[string]any{"latitude": 0.0, "longitude": 181.0}},
		{"reverse_geocode", map[string]any{"latitude": 0.0}},
	}
	for _, c := range bad {
		call := fixture.call(t, c.tool, c.args)
		if call.result == nil || !call.result.IsError {
			t.Fatalf("%s %v was accepted", c.tool, c.args)
		}
	}
	if fixture.maps.Count() != 0 {
		t.Fatalf("a refused call reached the service: %v", fixture.maps.calls)
	}
}

func TestMapsDepartureIsBoundedAtSevenDays(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	far := time.Now().Add(maps.MaxDepartureAhead + time.Hour).UTC().Format(time.RFC3339)
	call := fixture.call(t, "get_travel_time", map[string]any{
		"origin": map[string]any{"address": "a"}, "destination": map[string]any{"address": "b"}, "departure": far})
	// The tool passes the value on. The client enforces the bound, because
	// only the client holds the clock, and a unit test in internal/maps
	// proves it. Here the fake service accepts, so the tool never rejects.
	if call.result == nil {
		t.Fatal("no result")
	}
	args, _ := fixture.maps.last.(maps.TravelArgs)
	if args.Departure == nil {
		t.Fatal("the departure did not reach the service")
	}
}

func TestMapsErrorsKeepTheirReasonAndTheRetryDelay(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	fixture.maps.fail = &maps.Error{Code: maps.CodeRateLimited, Reason: maps.ReasonAppleRateLimit,
		Message: "the Maps call budget is spent; retry later", Retryable: true, RetryAfterSeconds: 30}
	call := fixture.call(t, "geocode_address", map[string]any{"address": "1 Rue Test"})
	payload := call.errorPayload(t)
	if payload.Code != "rate_limited" || payload.Details["reason"] != "apple_rate_limit" || payload.RetryAfter != 30 || !payload.Retryable {
		t.Fatalf("payload = %+v", payload)
	}
	fixture.maps.fail = &maps.Error{Code: maps.CodeUnavailable, Reason: maps.ReasonUpstream,
		Message: "Apple Maps returned an error", Details: map[string]string{"domain": "MKErrorDomain", "code": "2"}}
	payload = fixture.call(t, "search_places", map[string]any{"text": "x", "latitude": 1.0, "longitude": 1.0}).errorPayload(t)
	if payload.Code != "unavailable" || payload.Details["reason"] != "upstream" || payload.Details["domain"] != "MKErrorDomain" || payload.Details["code"] != "2" {
		t.Fatalf("payload = %+v", payload)
	}
	for _, reason := range []string{maps.ReasonNoResult, maps.ReasonNoDirection} {
		fixture.maps.fail = &maps.Error{Code: maps.CodeNotFound, Reason: reason, Message: "nothing found"}
		payload = fixture.call(t, "geocode_address", map[string]any{"address": "x"}).errorPayload(t)
		if payload.Code != "not_found" || payload.Details["reason"] != reason {
			t.Fatalf("%s payload = %+v", reason, payload)
		}
	}
}

// TestMapsQueriesNeverReachAnErrorOrTheAuditLog sends a marker as every kind
// of caller value, through each failure path, and looks for it in the result,
// the error, and the audit log.
func TestMapsQueriesNeverReachAnErrorOrTheAuditLog(t *testing.T) {
	const marker = "SECRETMARKER"
	fixture := newMapsFixture(t, false, mapsRead())
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"geocode_address", map[string]any{"address": marker + strings.Repeat("a", 600)}},
		{"geocode_address", map[string]any{"address": marker, "extra": marker}},
		{"search_places", map[string]any{"text": marker + strings.Repeat("a", 300), "latitude": 45.0, "longitude": 4.0}},
		{"search_places", map[string]any{"text": marker, "latitude": 45.0, "longitude": 4.0, "limit": 99}},
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": marker}, "destination": map[string]any{"address": marker}, "mode": marker}},
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": marker}, "destination": map[string]any{"address": marker}, "departure": marker}},
		{"reverse_geocode", map[string]any{"latitude": 91.0, "longitude": 4.0, "label": marker}},
	}
	for _, c := range calls {
		text := fixture.call(t, c.tool, c.args)
		if text.result != nil && strings.Contains(resultText(t, text.result), marker) {
			t.Fatalf("%s result quotes a caller value: %s", c.tool, resultText(t, text.result))
		}
	}
	fixture.maps.fail = &maps.Error{Code: maps.CodeUnavailable, Reason: maps.ReasonUpstream, Message: "Apple Maps returned an error"}
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"geocode_address", map[string]any{"address": marker}},
		{"search_places", map[string]any{"text": marker, "latitude": 45.0, "longitude": 4.0}},
		{"get_travel_time", map[string]any{"origin": map[string]any{"address": marker}, "destination": map[string]any{"address": marker}}},
	} {
		call := fixture.call(t, c.tool, c.args)
		if strings.Contains(resultText(t, call.result), marker) {
			t.Fatalf("%s error quotes a caller value", c.tool)
		}
	}
	fixture.maps.fail = nil
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"geocode_address", map[string]any{"address": marker}},
		{"search_places", map[string]any{"text": marker, "latitude": 45.0, "longitude": 4.0}},
	} {
		fixture.call(t, c.tool, c.args)
	}
	if strings.Contains(fixture.audit.String(), marker) {
		t.Fatalf("the audit log holds a caller value: %s", fixture.audit.String())
	}
	if fixture.audit.Len() != 0 {
		t.Fatalf("a read only Maps tool wrote an audit record: %s", fixture.audit.String())
	}
}

func TestMapsToolsAreAbsentWithoutTheGate(t *testing.T) {
	fixture := newMapsFixture(t, false, config.CapabilitySet{})
	for _, name := range mapsReadToolNames() {
		if _, ok := fixture.server.ListTools()[name]; ok {
			t.Fatalf("%s is registered without its gate", name)
		}
	}
	if fixture.maps.Count() != 0 {
		t.Fatal("registration contacted the service")
	}
}

func TestCapabilitiesReportsMaps(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	call := fixture.call(t, "icloud_capabilities", map[string]any{})
	text := resultText(t, call.result)
	for _, want := range []string{`"maps":true`, `"mapsRead":true`, `"get_travel_time"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("capabilities omit %s: %s", want, text)
		}
	}
	var decoded struct {
		Domains map[string]bool `json:"domains"`
	}
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		t.Fatal(err)
	}
	off := newMapsFixture(t, false, config.CapabilitySet{CalendarRead: true})
	if text := resultText(t, off.call(t, "icloud_capabilities", map[string]any{}).result); strings.Contains(text, "maps") {
		t.Fatalf("the default capability output changed: %s", text)
	}
}

func TestMapsPromptsNameTheTravelStepOnlyWhenTheToolExists(t *testing.T) {
	with := NewCapabilityPlanFromConfig(false, config.CapabilitySet{CalendarRead: true, MapsRead: true})
	without := NewCapabilityPlanFromConfig(false, config.CapabilitySet{CalendarRead: true})
	for _, name := range []string{promptPlanWeek, promptScheduleMeeting} {
		for _, spec := range promptSpecs() {
			if spec.name != name {
				continue
			}
			on := spec.render(with, promptValues{})
			off := spec.render(without, promptValues{})
			if !strings.Contains(on, "get_travel_time") {
				t.Fatalf("%s does not name get_travel_time with Maps on: %s", name, on)
			}
			if strings.Contains(off, "get_travel_time") || strings.Contains(off, "travel") {
				t.Fatalf("%s names travel with Maps off: %s", name, off)
			}
			if !strings.Contains(on, "Apple") {
				t.Fatalf("%s does not say that the step sends text to Apple: %s", name, on)
			}
		}
	}
}

// mapsToolsCeilingBytes is the measured size of the four Maps tool
// definitions plus 5 percent. The Maps tools load only with their gate.
const mapsToolsCeilingBytes = 6828

func TestMapsToolDefinitionsStayWithinTheirCeiling(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	_, perTool := measuredToolListBytes(t, fixture.server)
	total := 0
	for _, name := range mapsReadToolNames() {
		size, ok := perTool[name]
		if !ok {
			t.Fatalf("%s is not listed", name)
		}
		total += size
	}
	t.Logf("maps tools: %d bytes", total)
	if total > mapsToolsCeilingBytes {
		t.Fatalf("Maps tool definitions use %d bytes, ceiling is %d", total, mapsToolsCeilingBytes)
	}
}
