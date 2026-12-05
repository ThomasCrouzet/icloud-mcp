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
	if len(sealed) > maxSealedBytes {
		t.Fatalf("sealed token is %d bytes, want at most %d", len(sealed), maxSealedBytes)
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
		"not base64":         "v1.!!!.###",
		"oversized":          "v1." + strings.Repeat("A", maxSealedBytes) + ".AAA",
		"only separators":    "..",
		"control characters": "v1." + parts[1] + "." + parts[2] + "\n",
		"unicode digits":     "v1.\u00e9." + parts[2],
	}
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Open(testCalendar, candidate); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Open = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestOpenRefusesTokenSealedForAnotherProcessKey(t *testing.T) {
	// A token sealed with a different key models a restart: the process key is
	// regenerated, so every earlier token must fail closed instead of
	// returning a stale server token.
	foreign := sealWithKey(make([]byte, 32), testCalendar, testServerToken)
	if _, err := Open(testCalendar, foreign); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Open = %v, want ErrInvalid", err)
	}
}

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
}
