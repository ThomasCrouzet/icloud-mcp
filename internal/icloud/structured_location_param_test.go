package icloud

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

// The X-TITLE and X-ADDRESS parameters of X-APPLE-STRUCTURED-LOCATION are
// parameter values, not TEXT values. A separator belongs inside a
// quoted-string, a caret and a newline use RFC 6868, and a double quote or a
// control character is refused before any request.

// encodedStructuredLocation builds one event with a pin and returns the encoded
// object text.
func encodedStructuredLocation(t *testing.T, spec *StructuredLocation) string {
	t.Helper()
	start := time.Date(2027, 3, 10, 9, 0, 0, 0, time.UTC)
	calendar, err := buildEventCalendar("uid-param", &NewEvent{
		Title:              "Fixture",
		StartTime:          start,
		EndTime:            start.Add(time.Hour),
		StructuredLocation: spec,
	})
	if err != nil {
		t.Fatalf("buildEventCalendar: %v", err)
	}
	var encoded bytes.Buffer
	if err := ical.NewEncoder(&encoded).Encode(calendar); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return encoded.String()
}

// TestStructuredLocationQuotesSeparators covers the three parameter separators.
// A value that carries one is written as a quoted-string, so it cannot be read
// as two parameters. A value without a separator stays bare, which is the shape
// the probe recorded.
func TestStructuredLocationQuotesSeparators(t *testing.T) {
	for name, test := range map[string]struct {
		title      string
		address    string
		wantTitle  string
		wantAdress string
	}{
		"comma":     {"Office, desk 2", "1 Road", `X-TITLE="Office, desk 2"`, "X-ADDRESS=1 Road"},
		"semicolon": {"Office; floor 1", "1 Road; gate 2", `X-TITLE="Office; floor 1"`, `X-ADDRESS="1 Road; gate 2"`},
		"colon":     {"Office: block B", "1 Road", `X-TITLE="Office: block B"`, "X-ADDRESS=1 Road"},
		"all three": {"Office; floor 1, desk 2", "12 rue de Paris: block B",
			`X-TITLE="Office; floor 1, desk 2"`, `X-ADDRESS="12 rue de Paris: block B"`},
	} {
		t.Run(name, func(t *testing.T) {
			spec := &StructuredLocation{Title: test.title, Address: test.address, Latitude: 48.85837, Longitude: 2.294481}
			text := encodedStructuredLocation(t, spec)
			for _, want := range []string{test.wantTitle, test.wantAdress} {
				if !strings.Contains(text, want) {
					t.Fatalf("encoded property omits %s:\n%s", want, text)
				}
			}
			// The encoded object still reads back with both values intact.
			property := decodeStructuredLocationProp(t, text)
			parsed, err := parseStructuredLocationProp(property)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if parsed.Title != test.title || parsed.Address != test.address {
				t.Fatalf("round trip = %#v, want %q and %q", parsed, test.title, test.address)
			}
		})
	}
}

// TestStructuredLocationRefusesADoubleQuote proves the refusal: the writer has
// no escape for a double quote inside a quoted-string, so the caller is asked
// to change the value.
func TestStructuredLocationRefusesADoubleQuote(t *testing.T) {
	for name, spec := range map[string]*StructuredLocation{
		"title":   {Title: `Office "annex"`, Latitude: 48.0, Longitude: 2.0},
		"address": {Address: `1 "Main" Road`, Latitude: 48.0, Longitude: 2.0},
	} {
		t.Run(name, func(t *testing.T) {
			err := ValidateStructuredLocation(spec)
			if err == nil {
				t.Fatal("a double quote was accepted")
			}
			typed := AsICloudError(err)
			if typed.Code != CodeValidation {
				t.Fatalf("code = %v, want validation", typed.Code)
			}
			if !strings.Contains(typed.Message, "double quote") {
				t.Fatalf("message does not name the rule: %s", typed.Message)
			}
			if strings.Contains(typed.Message, "annex") || strings.Contains(typed.Message, "Main") {
				t.Fatalf("message repeats the value: %s", typed.Message)
			}
		})
	}
}

// TestStructuredLocationRefusesControlCharacters covers the characters a
// quoted-string cannot carry. A newline stays allowed, because RFC 6868 encodes
// it as ^n.
func TestStructuredLocationRefusesControlCharacters(t *testing.T) {
	for name, value := range map[string]string{
		"tab":        "Office\tannex",
		"vertical":   "Office\vannex",
		"form feed":  "Office\fannex",
		"bell":       "Office\aannex",
		"delete":     "Office\x7fannex",
		"carriage":   "Office\rannex",
		"nul byte":   "Office\x00annex",
		"line break": "Office\r\nannex",
	} {
		t.Run(name, func(t *testing.T) {
			spec := &StructuredLocation{Title: value, Latitude: 48.0, Longitude: 2.0}
			if err := ValidateStructuredLocation(spec); err == nil {
				t.Fatal("a control character was accepted")
			}
		})
	}
	if err := ValidateStructuredLocation(&StructuredLocation{Title: "Floor 1\nDesk 2", Latitude: 48.0, Longitude: 2.0}); err != nil {
		t.Fatalf("a newline was refused: %v", err)
	}
}

// TestStructuredLocationEncodesCaretAndNewline proves the RFC 6868 subset: a
// caret becomes ^^ and a newline becomes ^n, and both read back unchanged.
func TestStructuredLocationEncodesCaretAndNewline(t *testing.T) {
	spec := &StructuredLocation{
		Title:     "Floor 1^n literal\nNext line",
		Address:   "1 Road ^ near the station",
		Latitude:  48.85837,
		Longitude: 2.294481,
	}
	text := encodedStructuredLocation(t, spec)
	for _, want := range []string{
		"X-TITLE=Floor 1^^n literal^nNext line",
		"X-ADDRESS=1 Road ^^ near the station",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("encoded property omits %s:\n%s", want, text)
		}
	}
	parsed, err := parseStructuredLocationProp(decodeStructuredLocationProp(t, text))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Title != spec.Title || parsed.Address != spec.Address {
		t.Fatalf("round trip = %#v, want %q and %q", parsed, spec.Title, spec.Address)
	}
}

// TestUnescapeParamTextFollowsRFC6868 covers the read side, including the
// double quote another client may have written.
func TestUnescapeParamTextFollowsRFC6868(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{"plain", "plain"},
		{"^^", "^"},
		{"^n", "\n"},
		{"^N", "\n"},
		{"^'", `"`},
		{"He said ^'hi^'", `He said "hi"`},
		{"^x", "^x"},
		{"trailing^", "trailing^"},
	} {
		if got := unescapeParamText(test.in); got != test.want {
			t.Fatalf("unescapeParamText(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}

// TestParseStructuredLocationToleratesAnEscapedQuote proves a pin another
// client wrote still reports: only the write side refuses a double quote.
func TestParseStructuredLocationToleratesAnEscapedQuote(t *testing.T) {
	prop := ical.NewProp(propStructuredLocation)
	prop.Params.Set(ical.ParamValue, "URI")
	prop.Params.Set(paramStructuredTitle, `Office ^'annex^'`)
	prop.Value = "geo:48.858370,2.294481"
	parsed, err := parseStructuredLocationProp(prop)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Title != `Office "annex"` {
		t.Fatalf("title = %q", parsed.Title)
	}
	// The value cannot be written back by this server, which is the intended
	// asymmetry: the caller must change it.
	if err := ValidateStructuredLocation(parsed); err == nil {
		t.Fatal("the write validation accepted the read value")
	}
}

// decodeStructuredLocationProp finds the structured-location property in an
// encoded object and returns it.
func decodeStructuredLocationProp(t *testing.T, text string) *ical.Prop {
	t.Helper()
	calendar := decodeFixture(t, text)
	for _, child := range calendar.Children {
		if child.Name != ical.CompEvent {
			continue
		}
		if prop := child.Props.Get(propStructuredLocation); prop != nil {
			return prop
		}
	}
	t.Fatalf("no %s property in:\n%s", propStructuredLocation, text)
	return nil
}
