package synctoken

import (
	"errors"
	"strings"
	"testing"
)

const otherCollection = "book-BBBBBBBBBBBBBBBBBBBBBB"

func TestSealOpenRoundTrip(t *testing.T) {
	const collection = "book-AAAAAAAAAAAAAAAAAAAAAA"
	server := "HwoQSyntheticSyncToken3AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	sealed, err := Seal(collection, server)
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	if sealed == "" || strings.Contains(sealed, server) {
		t.Fatalf("Seal() leaked or emptied the server token: %q", sealed)
	}
	if len(sealed) > MaxTokenBytes {
		t.Fatalf("Seal() token is %d bytes, want at most %d", len(sealed), MaxTokenBytes)
	}
	opened, err := Open(collection, sealed)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if opened != server {
		t.Fatalf("Open() = %q, want the sealed server token", opened)
	}
}

func TestSealUsesAFreshNonce(t *testing.T) {
	first, err := Seal("book-AAAAAAAAAAAAAAAAAAAAAA", "token")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Seal("book-AAAAAAAAAAAAAAAAAAAAAA", "token")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("Seal() returned the same token twice")
	}
}

func TestOpenRejectsAnotherCollection(t *testing.T) {
	sealed, err := Seal("book-AAAAAAAAAAAAAAAAAAAAAA", "token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(otherCollection, sealed); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("Open() for another collection error = %v, want ErrInvalidToken", err)
	}
}

func TestOpenRejectsMalformedAndTamperedTokens(t *testing.T) {
	sealed, err := Seal("book-AAAAAAAAAAAAAAAAAAAAAA", "token")
	if err != nil {
		t.Fatal(err)
	}
	tampered := []byte(sealed)
	if tampered[len(tampered)-1] == 'A' {
		tampered[len(tampered)-1] = 'B'
	} else {
		tampered[len(tampered)-1] = 'A'
	}
	cases := map[string]string{
		"empty":      "",
		"padding":    sealed + "=",
		"not-base64": "!!!!",
		"tampered":   string(tampered),
		"short":      "AAAA",
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Open("book-AAAAAAAAAAAAAAAAAAAAAA", token); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("Open(%q) error = %v, want ErrInvalidToken", name, err)
			}
		})
	}
}

func TestSealRejectsEmptyAndOversizeInput(t *testing.T) {
	if _, err := Seal("", "token"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Seal() with an empty collection error = %v, want ErrInvalidInput", err)
	}
	if _, err := Seal("book-AAAAAAAAAAAAAAAAAAAAAA", ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Seal() with an empty server token error = %v, want ErrInvalidInput", err)
	}
	oversize := strings.Repeat("a", maxServerTokenBytes+1)
	if _, err := Seal("book-AAAAAAAAAAAAAAAAAAAAAA", oversize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Seal() with an oversize server token error = %v, want ErrInvalidInput", err)
	}
	if _, err := Open("", "token"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Open() with an empty collection error = %v, want ErrInvalidInput", err)
	}
}
