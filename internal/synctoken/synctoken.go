// Package synctoken seals a collection synchronization value into an opaque
// string bound to one collection.
//
// A WebDAV sync token (RFC 6578) is a server-side cursor. Returning it
// unchanged would expose the account's synchronization state and let a caller
// replay it against another collection. Seal wraps the server token with the
// collection identity and a message authentication code, so the caller gets one
// opaque value and the server can restore the pair later.
//
// A change set larger than one response needs a second kind of value. When a
// read truncates, SealCursor carries the server token the read started from,
// the server token the first response carried, and the last delivered resource,
// so the next call can continue an ordered read. Both kinds share the envelope
// and a kind byte keeps them apart: a cursor never opens as a token, and a
// token never opens as a cursor.
//
// The key is generated from crypto/rand once per process. Values therefore do
// not survive a restart: Open and OpenCursor fail closed and the caller takes a
// new baseline. This matches the project rules: no disk write after boot, and
// nothing derived from the account credential, which can rotate and must never
// feed a new cryptographic role.
package synctoken

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const (
	// version prefixes every sealed value. A future format increments it so
	// older values fail closed instead of being misread.
	version = "v2"

	// kindToken and kindCursor separate the two envelopes. The kind is the
	// first payload byte and it is covered by the message authentication code.
	kindToken  byte = 1
	kindCursor byte = 2

	// maxSealedTokenBytes bounds a sealed token accepted from a caller.
	maxSealedTokenBytes = 4096

	// maxSealedCursorBytes bounds a sealed cursor accepted from a caller. A
	// cursor carries three bounded fields, so it is larger than a token.
	maxSealedCursorBytes = 16384

	// maxCollectionBytes bounds a collection identity: a calendar path or an
	// address book identifier.
	maxCollectionBytes = 1024

	// maxServerTokenBytes bounds the server token kept inside the envelope.
	maxServerTokenBytes = 2048

	// maxCursorFieldBytes bounds one cursor field: a server token or the
	// resource name of the last delivered item.
	maxCursorFieldBytes = 2048
)

var (
	// ErrInvalid reports a value that is malformed, oversized, of another
	// kind, or not authenticated by this process key.
	ErrInvalid = errors.New("synctoken: token is not a valid sealed token")
	// ErrCollectionMismatch reports a valid value sealed for another
	// collection.
	ErrCollectionMismatch = errors.New("synctoken: token belongs to another collection")
)

// processKey is generated once at package initialization.
var processKey = newKey()

func newKey() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("synctoken: key generation failed")
	}
	return key
}

// Cursor continues a truncated, ordered change read. From is the server token
// the read started from, To is the server token the first response carried, and
// After is the resource name of the last delivered item.
type Cursor struct {
	From  string
	To    string
	After string
}

// Seal returns an opaque token that carries serverToken for collectionID.
// Empty values are accepted only as noted: an empty collection identity is
// rejected, and an empty server token is preserved so a caller can round-trip
// it.
func Seal(collectionID, serverToken string) (string, error) {
	if err := validateCollection(collectionID); err != nil {
		return "", err
	}
	if err := validateField("server token", serverToken, maxServerTokenBytes); err != nil {
		return "", err
	}
	return sealWithKeyChecked(processKey, kindToken, collectionID, []string{serverToken})
}

// Open returns the server token sealed for collectionID. A token sealed for
// another collection returns ErrCollectionMismatch; a cursor, or a value this
// process did not seal, returns ErrInvalid.
func Open(collectionID, token string) (string, error) {
	fields, err := open(kindToken, maxSealedTokenBytes, collectionID, token)
	if err != nil {
		return "", err
	}
	if len(fields) != 1 {
		return "", ErrInvalid
	}
	return fields[0], nil
}

// SealCursor returns an opaque continuation value for collectionID. It refuses
// an empty collection identity and an empty cursor field.
func SealCursor(collectionID string, c Cursor) (string, error) {
	if err := validateCollection(collectionID); err != nil {
		return "", err
	}
	for _, field := range []struct {
		name  string
		value string
	}{
		{"cursor from token", c.From},
		{"cursor to token", c.To},
		{"cursor after resource", c.After},
	} {
		if strings.TrimSpace(field.value) == "" {
			return "", fmt.Errorf("synctoken: %s cannot be empty", field.name)
		}
		if err := validateField(field.name, field.value, maxCursorFieldBytes); err != nil {
			return "", err
		}
	}
	return sealWithKeyChecked(processKey, kindCursor, collectionID, []string{c.From, c.To, c.After})
}

// OpenCursor returns the cursor sealed for collectionID. A cursor sealed for
// another collection returns ErrCollectionMismatch; a plain token, or a value
// this process did not seal, returns ErrInvalid.
func OpenCursor(collectionID, token string) (Cursor, error) {
	fields, err := open(kindCursor, maxSealedCursorBytes, collectionID, token)
	if err != nil {
		return Cursor{}, err
	}
	if len(fields) != 3 {
		return Cursor{}, ErrInvalid
	}
	return Cursor{From: fields[0], To: fields[1], After: fields[2]}, nil
}

// open parses, authenticates, and decodes one sealed value of the expected
// kind.
func open(expectedKind byte, maxSealed int, collectionID, token string) ([]string, error) {
	if collectionID == "" || len(collectionID) > maxCollectionBytes || hasControl(collectionID) {
		return nil, ErrInvalid
	}
	// No trimming: a sealed value travels from a previous response of this
	// server, so added whitespace means corruption. Reject it instead of
	// guessing, and let the caller take a new baseline.
	if token == "" || len(token) > maxSealed || hasControl(token) {
		return nil, ErrInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != version {
		return nil, ErrInvalid
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil || len(payload) == 0 {
		return nil, ErrInvalid
	}
	mac, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || len(mac) != sha256.Size {
		return nil, ErrInvalid
	}
	expected := sign(processKey, parts[1])
	if !hmac.Equal(mac, expected) {
		return nil, ErrInvalid
	}
	kind, collection, fields, ok := decodePayload(payload)
	if !ok || kind != expectedKind {
		return nil, ErrInvalid
	}
	if !hmac.Equal([]byte(collection), []byte(collectionID)) {
		return nil, ErrCollectionMismatch
	}
	return fields, nil
}

func sealWithKeyChecked(key []byte, kind byte, collectionID string, fields []string) (string, error) {
	sealed := sealWithKey(key, kind, collectionID, fields)
	open, err := openWithKey(key, kind, collectionID, sealed)
	if err != nil || len(open) != len(fields) {
		return "", fmt.Errorf("synctoken: sealed value does not round-trip")
	}
	for i := range fields {
		if open[i] != fields[i] {
			return "", fmt.Errorf("synctoken: sealed value does not round-trip")
		}
	}
	return sealed, nil
}

func sealWithKey(key []byte, kind byte, collectionID string, fields []string) string {
	payload := encodePayload(kind, collectionID, fields)
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return version + "." + encoded + "." + base64.RawURLEncoding.EncodeToString(sign(key, encoded))
}

func openWithKey(key []byte, kind byte, collectionID, token string) ([]string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalid
	}
	payload, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalid
	}
	mac, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil || !hmac.Equal(mac, sign(key, parts[1])) {
		return nil, ErrInvalid
	}
	decodedKind, collection, fields, ok := decodePayload(payload)
	if !ok || decodedKind != kind {
		return nil, ErrInvalid
	}
	if collection != collectionID {
		return nil, ErrCollectionMismatch
	}
	return fields, nil
}

// encodePayload writes the kind, then the collection identity and every field
// length-prefixed, so a collection that ends with a byte of a field cannot be
// confused with another pair.
func encodePayload(kind byte, collectionID string, fields []string) []byte {
	length := 1 + 4 + len(collectionID)
	for _, field := range fields {
		length += 4 + len(field)
	}
	payload := make([]byte, 0, length)
	payload = append(payload, kind)
	payload = appendLengthPrefixed(payload, collectionID)
	for _, field := range fields {
		payload = appendLengthPrefixed(payload, field)
	}
	return payload
}

func appendLengthPrefixed(dst []byte, value string) []byte {
	var size [4]byte
	// Every field is checked against maxServerTokenBytes or maxCursorFieldBytes
	// before the encode, so
	// the length fits uint32.
	binary.BigEndian.PutUint32(size[:], uint32(len(value))) //nolint:gosec // G115: the field bounds keep the length in uint32.
	dst = append(dst, size[:]...)
	return append(dst, value...)
}

func decodePayload(payload []byte) (byte, string, []string, bool) {
	if len(payload) < 1+4 {
		return 0, "", nil, false
	}
	kind := payload[0]
	if kind != kindToken && kind != kindCursor {
		return 0, "", nil, false
	}
	collection, rest, ok := readLengthPrefixed(payload[1:], maxCollectionBytes)
	if !ok || collection == "" || hasControl(collection) {
		return 0, "", nil, false
	}
	var fields []string
	for len(rest) > 0 {
		field, tail, ok := readLengthPrefixed(rest, maxCursorFieldBytes)
		if !ok || hasControl(field) {
			return 0, "", nil, false
		}
		fields = append(fields, field)
		rest = tail
	}
	switch kind {
	case kindToken:
		if len(fields) != 1 || len(fields[0]) > maxServerTokenBytes {
			return 0, "", nil, false
		}
	case kindCursor:
		if len(fields) != 3 {
			return 0, "", nil, false
		}
	}
	return kind, collection, fields, true
}

func readLengthPrefixed(data []byte, max int) (string, []byte, bool) {
	if len(data) < 4 {
		return "", nil, false
	}
	size := int(binary.BigEndian.Uint32(data[:4]))
	if size < 0 || size > max || 4+size > len(data) {
		return "", nil, false
	}
	return string(data[4 : 4+size]), data[4+size:], true
}

func sign(key []byte, encodedPayload string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(version))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}

func validateCollection(collectionID string) error {
	if collectionID == "" {
		return fmt.Errorf("synctoken: collection identity cannot be empty")
	}
	if len(collectionID) > maxCollectionBytes {
		return fmt.Errorf("synctoken: collection identity exceeds %d bytes", maxCollectionBytes)
	}
	if hasControl(collectionID) {
		return fmt.Errorf("synctoken: collection identity contains a control character")
	}
	return nil
}

func validateField(name, value string, max int) error {
	if len(value) > max {
		return fmt.Errorf("synctoken: %s exceeds %d bytes", name, max)
	}
	if hasControl(value) {
		return fmt.Errorf("synctoken: %s contains a control character", name)
	}
	return nil
}

func hasControl(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
