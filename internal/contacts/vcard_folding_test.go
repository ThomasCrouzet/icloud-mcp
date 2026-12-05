package contacts

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/emersion/go-vcard"
)

// cardLines splits a card into lines and fails on a terminator the writer must
// always use.
func cardLines(t *testing.T, card []byte) []string {
	t.Helper()
	if len(card) == 0 || !bytes.HasSuffix(card, []byte("\r\n")) {
		t.Fatalf("card does not end with CRLF: %q", card)
	}
	return strings.Split(strings.TrimSuffix(string(card), "\r\n"), "\r\n")
}

// unfoldCard removes every fold, as a reader does before it parses the value.
func unfoldCard(card []byte) string {
	return strings.ReplaceAll(string(card), "\r\n ", "")
}

// TestFoldCardLinesKeepsLongAsciiWithinLimit proves that no line of a written
// card exceeds 75 octets and that unfolding restores the exact value.
func TestFoldCardLinesKeepsLongAsciiWithinLimit(t *testing.T) {
	long := strings.Repeat("abcdefghij", 40)
	card := vcard.Card{vcard.FieldVersion: {{Value: "3.0"}}}
	card.SetValue(vcard.FieldFormattedName, "Folded Person")
	card.SetValue(vcard.FieldNote, long)
	encoded := foldCardLines(mustEncodeCard(t, card))
	for _, line := range cardLines(t, encoded) {
		if len(line) > foldOctets {
			t.Fatalf("line of %d octets exceeds %d: %q", len(line), foldOctets, line)
		}
	}
	if !strings.Contains(string(encoded), "\r\n ") {
		t.Fatal("long value was not folded")
	}
	decoded, err := vcard.NewDecoder(bytes.NewReader(encoded)).Decode()
	if err != nil {
		t.Fatalf("folded card does not decode: %v", err)
	}
	if decoded.Value(vcard.FieldNote) != long {
		t.Fatalf("round-trip note = %q, want %d octets", decoded.Value(vcard.FieldNote), len(long))
	}
}

// TestFoldCardLinesNeverSplitsUTF8 proves that a fold cuts only at rune
// boundaries, so every line stays valid UTF-8 and the value survives.
func TestFoldCardLinesNeverSplitsUTF8(t *testing.T) {
	long := strings.Repeat("é", 200)
	card := vcard.Card{vcard.FieldVersion: {{Value: "3.0"}}}
	card.SetValue(vcard.FieldFormattedName, "Multibyte Person")
	card.SetValue(vcard.FieldNote, long)
	encoded := foldCardLines(mustEncodeCard(t, card))
	lines := cardLines(t, encoded)
	for _, line := range lines {
		if len(line) > foldOctets {
			t.Fatalf("line of %d octets exceeds %d", len(line), foldOctets)
		}
		if !utf8Valid([]byte(line)) {
			t.Fatalf("line is not valid UTF-8: %q", line)
		}
	}
	unfolded := unfoldCard(encoded)
	if !utf8Valid([]byte(unfolded)) {
		t.Fatal("unfolded card is not valid UTF-8")
	}
	if !strings.Contains(unfolded, long) {
		t.Fatal("unfolded card lost part of the multibyte value")
	}
	decoded, err := vcard.NewDecoder(strings.NewReader(unfolded)).Decode()
	if err != nil {
		t.Fatalf("folded card does not decode: %v", err)
	}
	if decoded.Value(vcard.FieldNote) != long {
		t.Fatalf("round-trip multibyte note has %d octets, want %d",
			len(decoded.Value(vcard.FieldNote)), len(long))
	}
}

// TestFoldCardLinesKeepsShortLinesUntouched proves that a card that already
// fits is written byte for byte.
func TestFoldCardLinesKeepsShortLinesUntouched(t *testing.T) {
	card := vcard.Card{vcard.FieldVersion: {{Value: "3.0"}}}
	card.SetValue(vcard.FieldFormattedName, "Short Person")
	card.SetValue(vcard.FieldNote, strings.Repeat("a", foldOctets-len("NOTE:")))
	encoded := mustEncodeCard(t, card)
	if folded := foldCardLines(encoded); !bytes.Equal(folded, encoded) {
		t.Fatalf("fold changed a card that fits:\n%q\n%q", encoded, folded)
	}
}

// TestFoldCardLinesNeverEndsALineWithBackslash proves that a fold cannot leave
// an escaping backslash at the end of a line, which would escape the fold.
func TestFoldCardLinesNeverEndsALineWithBackslash(t *testing.T) {
	// The backslash of the escaped comma falls on the fold boundary.
	line := []byte("NOTE:" + strings.Repeat("a", foldOctets-len("NOTE:")-1) + `\,` + strings.Repeat("b", 40))
	folded := string(foldLine(line))
	parts := strings.Split(folded, "\r\n ")
	if len(parts) < 2 {
		t.Fatalf("escaped line was not folded: %q", folded)
	}
	for _, part := range parts {
		if strings.HasSuffix(part, `\`) {
			t.Fatalf("folded line ends with a backslash: %q", folded)
		}
	}
	if joined := strings.Join(parts, ""); joined != string(line) {
		t.Fatalf("unfolding changed the line:\n%q\n%q", joined, line)
	}
}

func mustEncodeCard(t *testing.T, card vcard.Card) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := vcard.NewEncoder(&buffer).Encode(card); err != nil {
		t.Fatalf("encode card: %v", err)
	}
	return buffer.Bytes()
}

func utf8Valid(data []byte) bool { return utf8.Valid(data) }

// TestWrittenCardFoldsAndRoundTrips proves that a created and then updated
// contact is folded on the wire and keeps its long values after a read.
func TestWrittenCardFoldsAndRoundTrips(t *testing.T) {
	ascii := strings.Repeat("long ascii note ", 12)
	multibyte := strings.Repeat("éàçü", 60)
	fixture := &crudFixture{href: "/home/book/folded.vcf", etag: `"f1"`}
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	if _, err := client.CreateContact(context.Background(), &CreateContactInput{
		AddressBook: book.Identifier,
		DisplayName: "Folded Card",
		Notes:       ascii,
	}); err != nil {
		t.Fatalf("CreateContact() error = %v", err)
	}
	created := fixture.recordsFor(http.MethodPut)[0].body
	for _, line := range cardLines(t, []byte(created)) {
		if len(line) > foldOctets {
			t.Fatalf("created line of %d octets exceeds %d", len(line), foldOctets)
		}
	}
	card, version, _, err := decodeRawCard([]byte(created))
	if err != nil {
		t.Fatalf("created card does not decode: %v", err)
	}
	if card.Value(vcard.FieldNote) != ascii || version != "3.0" {
		t.Fatalf("created note does not round-trip: %q", card.Value(vcard.FieldNote))
	}

	// An update rewrites the card through the patch encoder, which must fold
	// again and keep a multibyte value intact.
	if _, err := client.UpdateContact(context.Background(), &UpdateContactInput{
		AddressBook: book.Identifier, UID: card.Value(vcard.FieldUID),
		Patch: ContactPatch{Notes: &multibyte},
	}); err != nil {
		t.Fatalf("UpdateContact() error = %v", err)
	}
	updated := fixture.recordsFor(http.MethodPut)[1].body
	lines := cardLines(t, []byte(updated))
	for _, line := range lines {
		if len(line) > foldOctets {
			t.Fatalf("updated line of %d octets exceeds %d", len(line), foldOctets)
		}
		if !utf8Valid([]byte(line)) {
			t.Fatalf("updated line is not valid UTF-8: %q", line)
		}
	}
	updatedCard, _, _, err := decodeRawCard([]byte(updated))
	if err != nil {
		t.Fatalf("updated card does not decode: %v", err)
	}
	if got := updatedCard.Value(vcard.FieldNote); got != multibyte {
		t.Fatalf("updated note does not round-trip: %d octets, want %d", len(got), len(multibyte))
	}
}

// TestEncodeNewCardPropagatesPhotoError proves that the create encoder reports
// a photo it cannot decode instead of writing a card without that photo.
func TestEncodeNewCardPropagatesPhotoError(t *testing.T) {
	input := &CreateContactInput{
		DisplayName: "Photo Card",
		Photo:       &PhotoInput{MIMEType: "image/png", DataBase64: "not-base64"},
	}
	_, err := encodeNewCard(input, "photo-uid", 0)
	if err == nil {
		t.Fatal("encodeNewCard accepted an undecodable photo")
	}
	requireCode(t, err, CodeValidation)
}

// TestEncodePatchedCardPropagatesPhotoError proves that the patch encoder
// reports a photo it cannot decode instead of writing a card without that
// photo.
func TestEncodePatchedCardPropagatesPhotoError(t *testing.T) {
	raw, err := parseRawCard([]byte(v3Card("photo-uid", "Photo Card", "X-UNKNOWN:keep me")))
	if err != nil {
		t.Fatalf("parse raw card: %v", err)
	}
	card, version, _, err := decodeRawCard([]byte(v3Card("photo-uid", "Photo Card", "X-UNKNOWN:keep me")))
	if err != nil || version != "3.0" {
		t.Fatalf("decode card: %v", err)
	}
	badPhoto := &PhotoInput{MIMEType: "image/png", DataBase64: "not-base64"}
	_, err = encodePatchedCard(raw, card, ContactPatch{Photo: badPhoto}, 0)
	if err == nil {
		t.Fatal("encodePatchedCard accepted an undecodable photo")
	}
	requireCode(t, err, CodeValidation)
}
