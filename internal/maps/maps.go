// Package maps talks to the Maps domain of the signed macOS helper. The helper
// owns MapKit and the call budget; this package owns the wire shape, the
// bounds, and the client.
//
// Network boundary: this package opens no network connection. The helper sends
// each address, coordinate, or search text to Apple's Maps service and answers
// over the existing helper socket. See docs/decisions/0011-maps-domain.md.
//
// Privacy rule: an address, a coordinate, or a search text never appears in an
// error message, a log line, or an audit record. Every validation message in
// this package names the field and the bound, never the value.
package maps

import (
	"context"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// Domain is the wire name of the Maps domain in the helper.
const Domain = "maps"

// ProtocolVersion is the helper protocol version that this package speaks.
const ProtocolVersion = helperclient.ProtocolVersion

// Operation names.
const (
	OpStatus         = "status"
	OpTravelTime     = "travel_time"
	OpSearchPlaces   = "search_places"
	OpGeocode        = "geocode"
	OpReverseGeocode = "reverse_geocode"
)

// Bounds of decision 0011. The helper holds the same values in
// MapsLimits.swift, and a contract test compares both files.
const (
	// CallsPerWindow is the MapKit calls that one helper process starts in
	// any Window. A retry uses one call. An address in a travel request uses
	// one call to geocode it.
	CallsPerWindow = 12
	// Window is the length of the budget window.
	Window = 60 * time.Second
	// CallTimeout bounds one MapKit call in the helper.
	CallTimeout = 30 * time.Second
	// RetryAfter is the cool-down that the helper starts after MapKit
	// throttles. The helper reports 30 to 60 s then, and 1 to 60 s when its
	// own budget refuses a call. Neither the helper nor the server sleeps for
	// the delay: the caller retries once after it. The cool-down is longer
	// than the tool deadline, so a tool call could not hold it anyway.
	RetryAfter = 30 * time.Second
	// RequestCap bounds the MapKit waiting of one request in the helper. An
	// address pair needs three calls, so the cap, not CallTimeout, bounds
	// the sum.
	RequestCap = 32 * time.Second
	// HelperWorkBudget is the work budget that the helper socket server
	// gives a Maps request.
	HelperWorkBudget = 35 * time.Second
	// ExchangeTimeout bounds one request and its response on the socket.
	// It outlasts HelperWorkBudget, so the helper always answers first. The
	// tool deadline of the MCP layer is shorter and cuts the call earlier:
	// the helper then finishes in the background and its budget stays spent.
	ExchangeTimeout = 40 * time.Second

	// MaxQueryBytes bounds the text of one place search.
	MaxQueryBytes = 256
	// MaxAddressBytes bounds one address.
	MaxAddressBytes = 512
	// DefaultRadiusMeters is the search radius without a request value.
	DefaultRadiusMeters = 1500
	// MaxRadiusMeters bounds the search radius.
	MaxRadiusMeters = 50_000
	// DefaultLimit is the place count of a search without a limit.
	DefaultLimit = 10
	// MaxLimit bounds the places of one search.
	MaxLimit = 25
	// MaxDepartureAhead bounds how far ahead a departure lies.
	MaxDepartureAhead = 7 * 24 * time.Hour
	// DepartureSkew is how far in the past a departure may lie, for clock
	// skew between the caller and the Mac.
	DepartureSkew = 5 * time.Minute
	// MaxCoordinateDecimals is the precision of a coordinate. Six decimals
	// are about 0.1 m, far below what a place needs.
	MaxCoordinateDecimals = 6
)

// Travel modes.
const (
	ModeCar     = "car"
	ModeWalk    = "walk"
	ModeTransit = "transit"
)

// AuthorizationNotRequired is the authorization value of the Maps status.
// MapKit needs no privacy grant, no entitlement, and no Location Services.
const AuthorizationNotRequired = "not_required"

// Status is the helper status of the Maps domain. The authorization value is
// always AuthorizationNotRequired.
type Status = helperclient.Status

// Location is one end of a trip: an address, or a coordinate pair.
type Location struct {
	Address   string   `json:"address,omitempty"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

// Coordinate is a resolved point.
type Coordinate struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Place is one place that MapKit returned.
type Place struct {
	Name      string  `json:"name,omitempty"`
	Address   string  `json:"address,omitempty"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Category  string  `json:"category,omitempty"`
}

// PlaceResult wraps the one place of a geocode.
type PlaceResult struct {
	Place Place `json:"place"`
}

// SearchResult is the answer of a place search.
type SearchResult struct {
	Places    []Place `json:"places"`
	Truncated bool    `json:"truncated"`
}

// Travel is the answer of a travel time request.
type Travel struct {
	Mode              string     `json:"mode"`
	DistanceMeters    int        `json:"distance_meters"`
	TravelTimeSeconds int        `json:"travel_time_seconds"`
	ExpectedDeparture string     `json:"expected_departure,omitempty"`
	ExpectedArrival   string     `json:"expected_arrival,omitempty"`
	Origin            Coordinate `json:"origin"`
	Destination       Coordinate `json:"destination"`
}

// TravelArgs selects one travel time request.
type TravelArgs struct {
	Origin      Location
	Destination Location
	Mode        string
	Departure   *time.Time
}

// SearchArgs selects one place search around a center.
type SearchArgs struct {
	Text         string
	Latitude     *float64
	Longitude    *float64
	RadiusMeters int
	Limit        int
}

// Client is the Maps client of the helper. It is safe for concurrent use.
type Client struct {
	helper *helperclient.Client
	now    func() time.Time
}

// NewClient returns a Maps client with an injected launcher and connector.
func NewClient(options helperclient.Options) *Client {
	options.Domain = Domain
	return &Client{helper: helperclient.NewClient(options), now: time.Now}
}

// NewDefaultClient returns the production Maps client of this platform. On a
// platform other than macOS every call fails with reason not_darwin.
func NewDefaultClient() *Client {
	return &Client{helper: helperclient.NewDefaultClientWithExchange(Domain, ExchangeTimeout), now: time.Now}
}

// Close releases the socket and token files of this client's helper.
func (c *Client) Close() {
	if c != nil && c.helper != nil {
		c.helper.Close()
	}
}

// Status returns the helper status. Maps needs no grant.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpStatus, nil, false, &status)
	return status, err
}

// RequestAccess has nothing to request: Maps needs no grant. It returns the
// status, so the helper authorize command reports the same answer as status.
func (c *Client) RequestAccess(ctx context.Context) (Status, error) {
	return c.Status(ctx)
}

// TravelTime returns the travel time between two places.
func (c *Client) TravelTime(ctx context.Context, args TravelArgs) (Travel, error) {
	mode := args.Mode
	if mode == "" {
		mode = ModeCar
	}
	switch mode {
	case ModeCar, ModeWalk, ModeTransit:
	default:
		return Travel{}, validation("mode must be car, walk, or transit")
	}
	origin, err := checkLocation("origin", args.Origin)
	if err != nil {
		return Travel{}, err
	}
	destination, err := checkLocation("destination", args.Destination)
	if err != nil {
		return Travel{}, err
	}
	wire := travelWire{Origin: origin, Destination: destination, Mode: mode}
	if args.Departure != nil {
		now := c.now()
		switch {
		case args.Departure.After(now.Add(MaxDepartureAhead)):
			return Travel{}, validation("departure must be at most 7 days ahead")
		case args.Departure.Before(now.Add(-DepartureSkew)):
			return Travel{}, validation("departure must not be in the past")
		}
		wire.Departure = args.Departure.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	var result Travel
	if err := c.helper.Call(ctx, OpTravelTime, wire, false, &result); err != nil {
		return Travel{}, err
	}
	if result.Mode != mode {
		return Travel{}, protocol("the Maps helper returned another travel mode")
	}
	if result.DistanceMeters < 0 || result.TravelTimeSeconds < 0 {
		return Travel{}, protocol("the Maps helper returned a negative distance or time")
	}
	if !validPoint(result.Origin.Latitude, result.Origin.Longitude) || !validPoint(result.Destination.Latitude, result.Destination.Longitude) {
		return Travel{}, protocol("the Maps helper returned a coordinate out of range")
	}
	for _, moment := range []string{result.ExpectedDeparture, result.ExpectedArrival} {
		if moment != "" && !helperclient.ValidTimestamp(moment) {
			return Travel{}, protocol("the Maps helper returned an invalid time")
		}
	}
	return result, nil
}

// SearchPlaces returns the places that match a text around a center.
func (c *Client) SearchPlaces(ctx context.Context, args SearchArgs) (SearchResult, error) {
	text, err := checkText("text", args.Text, MaxQueryBytes)
	if err != nil {
		return SearchResult{}, err
	}
	if args.Latitude == nil || args.Longitude == nil {
		return SearchResult{}, validation("latitude and longitude are required")
	}
	if err := checkPoint("center", *args.Latitude, *args.Longitude); err != nil {
		return SearchResult{}, err
	}
	radius := args.RadiusMeters
	if radius == 0 {
		radius = DefaultRadiusMeters
	}
	if radius < 1 || radius > MaxRadiusMeters {
		return SearchResult{}, validation("radius_meters must be between 1 and 50000")
	}
	limit := args.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	if limit < 1 || limit > MaxLimit {
		return SearchResult{}, validation("limit must be between 1 and 25")
	}
	wire := searchWire{Text: text, Latitude: *args.Latitude, Longitude: *args.Longitude, RadiusMeters: radius, Limit: limit}
	var result SearchResult
	if err := c.helper.Call(ctx, OpSearchPlaces, wire, false, &result); err != nil {
		return SearchResult{}, err
	}
	if len(result.Places) > limit {
		return SearchResult{}, protocol("the Maps helper returned more places than the limit")
	}
	if result.Places == nil {
		result.Places = []Place{}
	}
	for _, place := range result.Places {
		if !validPoint(place.Latitude, place.Longitude) {
			return SearchResult{}, protocol("the Maps helper returned a coordinate out of range")
		}
	}
	return result, nil
}

// Geocode returns the place of one address.
func (c *Client) Geocode(ctx context.Context, address string) (Place, error) {
	text, err := checkText("address", address, MaxAddressBytes)
	if err != nil {
		return Place{}, err
	}
	return c.onePlace(ctx, OpGeocode, geocodeWire{Address: text})
}

// ReverseGeocode returns the address of one coordinate.
func (c *Client) ReverseGeocode(ctx context.Context, point Location) (Place, error) {
	if point.Latitude == nil || point.Longitude == nil {
		return Place{}, validation("latitude and longitude are required")
	}
	if err := checkPoint("coordinate", *point.Latitude, *point.Longitude); err != nil {
		return Place{}, err
	}
	return c.onePlace(ctx, OpReverseGeocode, Coordinate{Latitude: *point.Latitude, Longitude: *point.Longitude})
}

func (c *Client) onePlace(ctx context.Context, op string, wire any) (Place, error) {
	var result PlaceResult
	if err := c.helper.Call(ctx, op, wire, false, &result); err != nil {
		return Place{}, err
	}
	if !validPoint(result.Place.Latitude, result.Place.Longitude) {
		return Place{}, protocol("the Maps helper returned a coordinate out of range")
	}
	return result.Place, nil
}

type travelWire struct {
	Origin      Location `json:"origin"`
	Destination Location `json:"destination"`
	Mode        string   `json:"mode"`
	Departure   string   `json:"departure,omitempty"`
}

type searchWire struct {
	Text         string  `json:"text"`
	Latitude     float64 `json:"latitude"`
	Longitude    float64 `json:"longitude"`
	RadiusMeters int     `json:"radius_meters"`
	Limit        int     `json:"limit"`
}

type geocodeWire struct {
	Address string `json:"address"`
}

// checkLocation accepts an address or a coordinate pair, never both.
func checkLocation(key string, location Location) (Location, error) {
	hasAddress := location.Address != ""
	hasPoint := location.Latitude != nil || location.Longitude != nil
	switch {
	case hasAddress == hasPoint:
		return Location{}, validation(key + " must hold an address, or a latitude and a longitude")
	case hasAddress:
		text, err := checkText(key+" address", location.Address, MaxAddressBytes)
		if err != nil {
			return Location{}, err
		}
		return Location{Address: text}, nil
	}
	if location.Latitude == nil || location.Longitude == nil {
		return Location{}, validation(key + " needs a latitude and a longitude")
	}
	if err := checkPoint(key, *location.Latitude, *location.Longitude); err != nil {
		return Location{}, err
	}
	return location, nil
}

// checkText returns the trimmed text. The message names the field and the
// bound, never the text.
func checkText(key, value string, limit int) (string, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", validation(key + " must not be empty")
	}
	if len(text) > limit {
		return "", validation(key + " must be at most " + itoa(limit) + " bytes")
	}
	if !utf8.ValidString(text) {
		return "", validation(key + " must be valid UTF-8")
	}
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			return "", validation(key + " must be one line without control characters")
		}
	}
	return text, nil
}

func checkPoint(key string, latitude, longitude float64) error {
	if !validPoint(latitude, longitude) {
		return validation(key + " needs a finite latitude from -90 to 90 and a longitude from -180 to 180")
	}
	if !withinDecimals(latitude) || !withinDecimals(longitude) {
		return validation(key + " takes at most 6 decimals")
	}
	return nil
}

func validPoint(latitude, longitude float64) bool {
	if math.IsNaN(latitude) || math.IsInf(latitude, 0) || math.IsNaN(longitude) || math.IsInf(longitude, 0) {
		return false
	}
	return latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180
}

func withinDecimals(value float64) bool {
	scaled := value * math.Pow(10, MaxCoordinateDecimals)
	return math.Abs(scaled-math.Round(scaled)) < 1e-4
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := []byte{}
	for ; value > 0; value /= 10 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
	}
	return string(digits)
}
