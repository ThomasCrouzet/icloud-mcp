// Package synctoken seals a server WebDAV sync token so a caller cannot read,
// alter, or reuse it for another collection. The envelope is process-local: a
// restart invalidates every sealed token and the caller takes a new baseline.
package synctoken

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

const (
	// MaxTokenBytes bounds one sealed token.
	MaxTokenBytes = 1024

	maxCollectionIDBytes = 256
	maxServerTokenBytes  = 512
)

var (
	// ErrInvalidToken reports a token that this process did not seal, that was
	// altered, or that belongs to another collection.
	ErrInvalidToken = errors.New("synctoken: invalid token")
	// ErrInvalidInput reports a caller programming error, not a bad token.
	ErrInvalidInput = errors.New("synctoken: invalid input")
)

// processKey is the process-local sealing key. It never leaves memory.
var processKey = newProcessKey()

func newProcessKey() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic("synctoken: cannot read a process key")
	}
	return key
}

// Seal encrypts serverToken for collectionID and returns an opaque token. The
// collection identifier is authenticated, so Open refuses any other collection.
func Seal(collectionID, serverToken string) (string, error) {
	if collectionID == "" || len(collectionID) > maxCollectionIDBytes {
		return "", fmt.Errorf("%w: collection identifier is empty or too large", ErrInvalidInput)
	}
	if serverToken == "" || len(serverToken) > maxServerTokenBytes {
		return "", fmt.Errorf("%w: server token is empty or too large", ErrInvalidInput)
	}
	block, err := aes.NewCipher(processKey)
	if err != nil {
		return "", fmt.Errorf("%w: sealing is unavailable", ErrInvalidInput)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("%w: sealing is unavailable", ErrInvalidInput)
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(serverToken)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("%w: sealing is unavailable", ErrInvalidInput)
	}
	sealed := aead.Seal(nonce, nonce, []byte(serverToken), []byte(collectionID))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open decrypts token for collectionID and returns the server token. Every
// failure returns ErrInvalidToken without any part of the token.
func Open(collectionID, token string) (string, error) {
	if collectionID == "" || len(collectionID) > maxCollectionIDBytes {
		return "", fmt.Errorf("%w: collection identifier is empty or too large", ErrInvalidInput)
	}
	if token == "" || len(token) > MaxTokenBytes {
		return "", ErrInvalidToken
	}
	sealed, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", ErrInvalidToken
	}
	block, err := aes.NewCipher(processKey)
	if err != nil {
		return "", ErrInvalidToken
	}
	aead, err := cipher.NewGCM(block)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return "", ErrInvalidToken
	}
	plaintext, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(collectionID))
	if err != nil || len(plaintext) == 0 || len(plaintext) > maxServerTokenBytes {
		return "", ErrInvalidToken
	}
	return string(plaintext), nil
}
