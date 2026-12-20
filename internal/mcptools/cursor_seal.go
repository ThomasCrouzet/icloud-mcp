package mcptools

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// cursorSealFormat names one sealed cursor domain. A token has the form
// "<version>.<base64url JSON payload>.<base64url HMAC-SHA256>". The MAC covers
// the version and the payload, and each domain uses its own version, its own
// process-local key, and its own payload struct. So a token of one tool never
// opens in another tool, even if the two keys were equal.
type cursorSealFormat struct {
	version    string
	maxPayload int
	maxToken   int
}

// cursorOpenResult tells why a token did not open. Callers that report a
// reason map it to their own vocabulary. Callers that do not report a reason
// treat every result other than cursorOpened as a refusal.
type cursorOpenResult int

const (
	cursorOpened cursorOpenResult = iota
	cursorMalformed
	cursorBadSignature
)

var (
	errCursorPayloadEncode = errors.New("cursor payload could not be encoded")
	errCursorPayloadBound  = errors.New("cursor payload exceeded its bound")
	errCursorTokenBound    = errors.New("cursor token exceeded its bound")
)

// newCursorKey returns a random process-local sealing key. A restart makes
// every earlier token invalid.
func newCursorKey() ([sha256.Size]byte, error) {
	var key [sha256.Size]byte
	_, err := rand.Read(key[:])
	return key, err
}

// seal encodes payload as JSON and signs it with key. It refuses a payload or a
// token above the bounds of the format.
func (f cursorSealFormat) seal(key *[sha256.Size]byte, payload any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", errCursorPayloadEncode
	}
	if len(raw) > f.maxPayload {
		return "", errCursorPayloadBound
	}
	signed := f.version + "." + base64.RawURLEncoding.EncodeToString(raw)
	token := signed + "." + base64.RawURLEncoding.EncodeToString(cursorMAC(key, signed))
	if len(token) > f.maxToken {
		return "", errCursorTokenBound
	}
	return token, nil
}

// open checks the shape, the bounds, and the MAC of token in constant time,
// then decodes the payload strictly into out: unknown fields and trailing data
// are refused. It does not check the expiry or the payload values.
func (f cursorSealFormat) open(key *[sha256.Size]byte, token string, out any) cursorOpenResult {
	if token == "" || len(token) > f.maxToken {
		return cursorMalformed
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != f.version || parts[1] == "" || parts[2] == "" {
		return cursorMalformed
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(raw) == 0 || len(raw) > f.maxPayload {
		return cursorMalformed
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(mac) != sha256.Size {
		return cursorBadSignature
	}
	if !hmac.Equal(cursorMAC(key, parts[0]+"."+parts[1]), mac) {
		return cursorBadSignature
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return cursorMalformed
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return cursorMalformed
	}
	return cursorOpened
}

func cursorMAC(key *[sha256.Size]byte, signed string) []byte {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte(signed))
	return mac.Sum(nil)
}

// cursorExpired reports whether a payload expiry in Unix seconds has passed at
// now. A zero or negative expiry counts as expired.
func cursorExpired(exp int64, now time.Time) bool {
	return exp <= 0 || now.Unix() >= exp
}

// cursorClock returns the time from the clock hook of a codec. Tests set the
// hook; production leaves it nil or time.Now.
func cursorClock(now func() time.Time) time.Time {
	if now != nil {
		return now()
	}
	return time.Now()
}

// cursorLifetime returns ttl when a test set it, else the default lifetime.
func cursorLifetime(ttl, fallback time.Duration) time.Duration {
	if ttl > 0 {
		return ttl
	}
	return fallback
}
