package synctoken

import (
	"errors"
	"strings"
	"testing"
)

const (
	testCalendar = "/1234/calendars/00000000-0000-4000-8000-0000000000A1/"
	testBook     = "book-abcdefghijklmnopqrstuv"
	// testServerToken is a synthetic token shaped like the recorded iCloud
	// value: base64 with padding and a trailing "=".
	testServerToken = "HwoQSyntheticSyncToken2AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="
)

func testCursor() Cursor {
	return Cursor{
		From:  testServerToken,
		To:    "HwoQSyntheticSyncToken1AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		After: "/1234/calendars/00000000-0000-4000-8000-0000000000A1/uid-0125.ics",
	}
}

func TestSealIsOpaqueAndDeterministic(t *testing.T) {
	sealed, err := Seal(testCalendar, testServerToken)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if strings.Contains(sealed, testServerToken) {
		t.Fatalf("sealed token contains the raw server token: %q", sealed)
	}
	if strings.Contains(sealed, testCalendar) {
		t.Fatalf("sealed token contains the raw collection identity: %q", sealed)
	}
	again, err := Seal(testCalendar, testServerToken)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if again != sealed {
		t.Fatalf("Seal is not deterministic: %q then %q", sealed, again)
	}
	if len(sealed) > maxSealedTokenBytes {
		t.Fatalf("sealed token is %d bytes, want at most %d", len(sealed), maxSealedTokenBytes)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	for _, test := range []struct {
		name       string
		collection string
		token      string
	}{
		{"calendar path", testCalendar, testServerToken},
		{"address book", testBook, "http://sabre.io/ns/sync/42"},
		{"empty server token", testCalendar, ""},
		{"long server token", testCalendar, strings.Repeat("A", 1024)},
		{"single character", "x", "y"},
	} {
		t.Run(test.name, func(t *testing.T) {
			sealed, err := Seal(test.collection, test.token)
			if err != nil {
				t.Fatalf("Seal: %v", err)
			}
			recovered, err := Open(test.collection, sealed)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if recovered != test.token {
				t.Fatalf("Open returned %q, want %q", recovered, test.token)
			}
		})
	}
}

func TestCursorRoundTrip(t *testing.T) {
	cursor := testCursor()
	sealed, err := SealCursor(testCalendar, cursor)
	if err != nil {
		t.Fatalf("SealCursor: %v", err)
	}
	if strings.Contains(sealed, cursor.From) || strings.Contains(sealed, cursor.To) || strings.Contains(sealed, cursor.After) {
		t.Fatalf("sealed cursor exposes a raw field: %q", sealed)
	}
	if len(sealed) > maxSealedCursorBytes {
		t.Fatalf("sealed cursor is %d bytes, want at most %d", len(sealed), maxSealedCursorBytes)
	}
	recovered, err := OpenCursor(testCalendar, sealed)
	if err != nil {
		t.Fatalf("OpenCursor: %v", err)
	}
	if recovered != cursor {
		t.Fatalf("OpenCursor = %#v, want %#v", recovered, cursor)
	}
}

// TestCursorAndTokenAreSeparateDomains proves the kind byte: a cursor never
// opens as a token and a token never opens as a cursor, even for the same
// collection identity.
func TestCursorAndTokenAreSeparateDomains(t *testing.T) {
	cursorSealed, err := SealCursor(testCalendar, testCursor())
	if err != nil {
		t.Fatalf("SealCursor: %v", err)
	}
	if _, err := Open(testCalendar, cursorSealed); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a cursor opened as a token: %v", err)
	}
	tokenSealed, err := Seal(testCalendar, testServerToken)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := OpenCursor(testCalendar, tokenSealed); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a token opened as a cursor: %v", err)
	}
}

func TestOpenRefusesAnotherCollection(t *testing.T) {
	sealed, err := Seal(testCalendar, testServerToken)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := Open("/1234/calendars/other/", sealed); !errors.Is(err, ErrCollectionMismatch) {
		t.Fatalf("Open for another collection = %v, want ErrCollectionMismatch", err)
	}
	if _, err := Open(testBook, sealed); !errors.Is(err, ErrCollectionMismatch) {
		t.Fatalf("Open for another collection = %v, want ErrCollectionMismatch", err)
	}
}

func TestOpenCursorRefusesAnotherCollection(t *testing.T) {
	sealed, err := SealCursor(testCalendar, testCursor())
	if err != nil {
		t.Fatalf("SealCursor: %v", err)
	}
	if _, err := OpenCursor("/1234/calendars/other/", sealed); !errors.Is(err, ErrCollectionMismatch) {
		t.Fatalf("OpenCursor for another collection = %v, want ErrCollectionMismatch", err)
	}
}

// TestOpenCursorRefusesTamperedCursors flips one payload character and one MAC
// character: the first changes a field, the second breaks authentication.
func TestOpenCursorRefusesTamperedCursors(t *testing.T) {
	sealed, err := SealCursor(testCalendar, testCursor())
	if err != nil {
		t.Fatalf("SealCursor: %v", err)
	}
	parts := strings.Split(sealed, ".")
	if len(parts) != 3 {
		t.Fatalf("sealed cursor has %d parts, want 3", len(parts))
	}
	flipped := func(value string) string {
		last := value[len(value)-1]
		if last == 'A' {
			return value[:len(value)-1] + "B"
		}
		return value[:len(value)-1] + "A"
	}
	cases := map[string]string{
		"empty":              "",
		"blank":              "   ",
		"raw server token":   testServerToken,
		"two parts":          parts[0] + "." + parts[1],
		"four parts":         sealed + ".extra",
		"unknown version":    "v9." + parts[1] + "." + parts[2],
		"payload swapped":    parts[0] + "." + flipped(parts[1]) + "." + parts[2],
		"mac swapped":        parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2])),
		"not base64":         "v2.!!!.###",
		"oversized":          "v2." + strings.Repeat("A", maxSealedCursorBytes) + ".AAA",
		"control characters": sealed + "\n",
	}
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := OpenCursor(testCalendar, candidate); !errors.Is(err, ErrInvalid) {
				t.Fatalf("OpenCursor = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestOpenRefusesTamperedAndMalformedTokens(t *testing.T) {
	sealed, err := Seal(testCalendar, testServerToken)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	parts := strings.Split(sealed, ".")
	if len(parts) != 3 {
		t.Fatalf("sealed token has %d parts, want 3", len(parts))
	}
	flipped := []byte(parts[1])
	if flipped[len(flipped)-1] == 'A' {
		flipped[len(flipped)-1] = 'B'
	} else {
		flipped[len(flipped)-1] = 'A'
	}
	cases := map[string]string{
		"empty":              "",
		"blank":              "   ",
		"raw server token":   testServerToken,
		"two parts":          parts[0] + "." + parts[1],
		"four parts":         sealed + ".extra",
		"unknown version":    "v9." + parts[1] + "." + parts[2],
		"payload swapped":    parts[0] + "." + string(flipped) + "." + parts[2],
		"mac swapped":        parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2])),
		"not base64":         "v2.!!!.###",
		"oversized":          "v2." + strings.Repeat("A", maxSealedTokenBytes) + ".AAA",
		"only separators":    "..",
		"control characters": "v2." + parts[1] + "." + parts[2] + "\n",
		"unicode digits":     "v2.\u00e9." + parts[2],
	}
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Open(testCalendar, candidate); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Open = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestOpenRefusesValueSealedForAnotherProcessKey(t *testing.T) {
	// A value sealed with a different key models a restart: the process key is
	// regenerated, so every earlier value must fail closed instead of
	// returning a stale server token.
	foreign := sealWithKey(make([]byte, 32), kindToken, testCalendar, []string{testServerToken})
	if _, err := Open(testCalendar, foreign); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Open = %v, want ErrInvalid", err)
	}
	foreignCursor := sealWithKey(make([]byte, 32), kindCursor, testCalendar, []string{"a", "b", "c"})
	if _, err := OpenCursor(testCalendar, foreignCursor); !errors.Is(err, ErrInvalid) {
		t.Fatalf("OpenCursor = %v, want ErrInvalid", err)
	}
}

func TestOpenRefusesNonCanonicalEncoding(t *testing.T) {
	// The last character of a raw base64 field carries unused low bits. A
	// lenient decoder maps two spellings to one byte string, so a changed
	// value could still verify. Strict decoding refuses the second spelling.
	cases := map[byte][]string{kindToken: {testServerToken}, kindCursor: {"a", "b", "c"}}
	for kind, fields := range cases {
		sealed := sealWithKey(processKey, kind, testCalendar, fields)
		if err := openKind(kind, sealed); err != nil {
			t.Fatalf("kind %d: untouched value refused: %v", kind, err)
		}
		parts := strings.Split(sealed, ".")
		for field := 1; field <= 2; field++ {
			value := parts[field]
			last := value[len(value)-1]
			index := strings.IndexByte(rawURLAlphabet, last)
			changed := append([]string(nil), parts...)
			changed[field] = value[:len(value)-1] + string(rawURLAlphabet[index^1])
			if err := openKind(kind, strings.Join(changed, ".")); !errors.Is(err, ErrInvalid) {
				t.Fatalf("kind %d field %d: err = %v, want ErrInvalid", kind, field, err)
			}
		}
	}
}

func openKind(kind byte, value string) error {
	if kind == kindToken {
		_, err := Open(testCalendar, value)
		return err
	}
	_, err := OpenCursor(testCalendar, value)
	return err
}

const rawURLAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

func TestSealRefusesOversizedInput(t *testing.T) {
	if _, err := Seal("", "token"); err == nil {
		t.Fatal("Seal accepted an empty collection identity")
	}
	if _, err := Seal(strings.Repeat("c", maxCollectionBytes+1), "token"); err == nil {
		t.Fatal("Seal accepted an oversized collection identity")
	}
	if _, err := Seal(testCalendar, strings.Repeat("t", maxServerTokenBytes+1)); err == nil {
		t.Fatal("Seal accepted an oversized server token")
	}
	if _, err := SealCursor("", testCursor()); err == nil {
		t.Fatal("SealCursor accepted an empty collection identity")
	}
	for name, cursor := range map[string]Cursor{
		"no from token":     {To: "t1", After: "a"},
		"no to token":       {From: "t0", After: "a"},
		"no after resource": {From: "t0", To: "t1"},
		"blank after":       {From: "t0", To: "t1", After: "  "},
		"oversized after":   {From: "t0", To: "t1", After: strings.Repeat("h", maxCursorFieldBytes+1)},
		"oversized from":    {From: strings.Repeat("t", maxCursorFieldBytes+1), To: "t1", After: "a"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := SealCursor(testCalendar, cursor); err == nil {
				t.Fatal("SealCursor accepted an incomplete or oversized cursor")
			}
		})
	}
}

// TestSealRefusesAValueOpenWouldRefuse proves the round-trip self-check: a pair
// whose sealed form is larger than Open accepts is refused by Seal, so a caller
// never receives a token that every later call rejects.
func TestSealRefusesAValueOpenWouldRefuse(t *testing.T) {
	collection := "/" + strings.Repeat("c", maxCollectionBytes-2) + "/"
	token := strings.Repeat("t", maxServerTokenBytes)
	if len(collection) != maxCollectionBytes {
		t.Fatalf("fixture collection is %d bytes", len(collection))
	}
	sealed := sealWithKey(processKey, kindToken, collection, []string{token})
	if len(sealed) <= maxSealedTokenBytes {
		t.Fatalf("the fixture sealed to %d bytes, want more than %d", len(sealed), maxSealedTokenBytes)
	}
	if _, err := Open(collection, sealed); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Open of the fixture = %v, want ErrInvalid", err)
	}
	if _, err := Seal(collection, token); err == nil {
		t.Fatal("Seal accepted a pair that seals to a value Open refuses")
	}
}

func TestSealRefusesControlCharacters(t *testing.T) {
	for name, test := range map[string]struct{ collection, token string }{
		"collection newline": {"a\nb", "token"},
		"collection NUL":     {"a\x00b", "token"},
		"token newline":      {testCalendar, "a\nb"},
		"token NUL":          {testCalendar, "a\x00b"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Seal(test.collection, test.token); err == nil {
				t.Fatal("Seal accepted a control character")
			}
		})
	}
	cursor := testCursor()
	cursor.After = "uid\n.ics"
	if _, err := SealCursor(testCalendar, cursor); err == nil {
		t.Fatal("SealCursor accepted a control character")
	}
}
