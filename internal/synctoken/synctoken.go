// Package synctoken seals a collection synchronization token into an opaque
// string bound to one collection.
//
// A WebDAV sync token (RFC 6578) is a server-side cursor. Returning it
// unchanged would expose the account's synchronization state and let a caller
// replay it against another collection. Seal wraps the server token with the
// collection identity and a message authentication code, so the caller gets one
// opaque value and the server can restore the pair later.
//
// The key is generated from crypto/rand once per process. Tokens therefore do
// not survive a restart: Open fails closed and the caller takes a new baseline.
// This matches the project rules: no disk write after boot, and nothing derived
// from the account credential, which can rotate and must never feed a new
// cryptographic role.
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
	// version prefixes every sealed token. A future format increments it so
	// older tokens fail closed instead of being misread.
	version = "v1"

	// maxSealedBytes bounds a sealed token accepted from a caller.
	maxSealedBytes = 4096

	// maxCollectionBytes bounds a collection identity: a calendar path or an
	// address book identifier.
	maxCollectionBytes = 1024

	// maxServerTokenBytes bounds the server token kept inside the envelope.
	maxServerTokenBytes = 2048
)

var (
	// ErrInvalid reports a token that is malformed, oversized, or not
	// authenticated by this process key.
	ErrInvalid = errors.New("synctoken: token is not a valid sealed token")
	// ErrCollectionMismatch reports a valid token sealed for another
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

// Seal returns an opaque token that carries serverToken for collectionID.
// Empty values are accepted only as noted: an empty collection identity is
// rejected, and an empty server token is preserved so a caller can round-trip
// it.
func Seal(collectionID, serverToken string) (string, error) {
	if err := validateInput(collectionID, serverToken); err != nil {
		return "", err
	}
	return sealWithKeyChecked(processKey, collectionID, serverToken)
}

// Open returns the server token sealed for collectionID. A token sealed for
// another collection returns ErrCollectionMismatch; a token this process did
// not seal returns ErrInvalid.
func Open(collectionID, token string) (string, error) {
	if collectionID == "" || len(collectionID) > maxCollectionBytes || hasControl(collectionID) {
		return "", ErrInvalid
	}
	// No trimming: a sealed token travels from a previous response of this
	// server, so added whitespace means corruption. Reject it instead of
	// guessing, and let the caller take a new baseline.
	if token == "" || len(token) > maxSealedBytes || hasControl(token) {
		return "", ErrInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != version {
		return "", ErrInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(payload) == 0 {
		return "", ErrInvalid
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(mac) != sha256.Size {
		return "", ErrInvalid
	}
	expected := sign(processKey, parts[1])
	if !hmac.Equal(mac, expected) {
		return "", ErrInvalid
	}
	collection, serverToken, ok := decodePayload(payload)
	if !ok {
		return "", ErrInvalid
	}
	if !hmac.Equal([]byte(collection), []byte(collectionID)) {
		return "", ErrCollectionMismatch
	}
	return serverToken, nil
}

func sealWithKeyChecked(key []byte, collectionID, serverToken string) (string, error) {
	sealed := sealWithKey(key, collectionID, serverToken)
	if open, err := openWithKey(key, collectionID, sealed); err != nil || open != serverToken {
		return "", fmt.Errorf("synctoken: sealed token does not round-trip")
	}
	return sealed, nil
}

func sealWithKey(key []byte, collectionID, serverToken string) string {
	payload := encodePayload(collectionID, serverToken)
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return version + "." + encoded + "." + base64.RawURLEncoding.EncodeToString(sign(key, encoded))
}

func openWithKey(key []byte, collectionID, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", ErrInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ErrInvalid
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(mac, sign(key, parts[1])) {
		return "", ErrInvalid
	}
	collection, serverToken, ok := decodePayload(payload)
	if !ok {
		return "", ErrInvalid
	}
	if collection != collectionID {
		return "", ErrCollectionMismatch
	}
	return serverToken, nil
}

// encodePayload writes the collection identity length-prefixed, so a
// collection that ends with a byte of the server token cannot be confused with
// another pair.
func encodePayload(collectionID, serverToken string) []byte {
	payload := make([]byte, 4+len(collectionID)+len(serverToken))
	binary.BigEndian.PutUint32(payload[:4], uint32(len(collectionID)))
	copy(payload[4:], collectionID)
	copy(payload[4+len(collectionID):], serverToken)
	return payload
}

func decodePayload(payload []byte) (string, string, bool) {
	if len(payload) < 4 {
		return "", "", false
	}
	length := int(binary.BigEndian.Uint32(payload[:4]))
	if length <= 0 || length > maxCollectionBytes || 4+length > len(payload) {
		return "", "", false
	}
	collection := string(payload[4 : 4+length])
	serverToken := string(payload[4+length:])
	if hasControl(collection) || len(serverToken) > maxServerTokenBytes || hasControl(serverToken) {
		return "", "", false
	}
	return collection, serverToken, true
}

func sign(key []byte, encodedPayload string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(version))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}

func validateInput(collectionID, serverToken string) error {
	if collectionID == "" {
		return fmt.Errorf("synctoken: collection identity cannot be empty")
	}
	if len(collectionID) > maxCollectionBytes {
		return fmt.Errorf("synctoken: collection identity exceeds %d bytes", maxCollectionBytes)
	}
	if hasControl(collectionID) {
		return fmt.Errorf("synctoken: collection identity contains a control character")
	}
	if len(serverToken) > maxServerTokenBytes {
		return fmt.Errorf("synctoken: server token exceeds %d bytes", maxServerTokenBytes)
	}
	if hasControl(serverToken) {
		return fmt.Errorf("synctoken: server token contains a control character")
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
