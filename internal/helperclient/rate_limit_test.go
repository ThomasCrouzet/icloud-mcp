package helperclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func rateLimitLine(retryAfter any, details any) []byte {
	body := map[string]any{"code": "rate_limited", "reason": "apple_rate_limit", "message": "Apple limits the Maps calls"}
	if retryAfter != nil {
		body["retry_after_seconds"] = retryAfter
	}
	if details != nil {
		body["details"] = details
	}
	line, _ := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": false, "error": body})
	return append(line, '\n')
}

func callRateLimited(t *testing.T, line []byte) *Error {
	t.Helper()
	tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) { return line, nil }}
	client, _ := newTestClient(t, tripper)
	var out sample
	err := client.Call(context.Background(), "get", nil, false, &out)
	typed := AsError(err)
	if typed == nil {
		t.Fatalf("error = %v, want a typed error", err)
	}
	return typed
}

func TestRateLimitedKeepsTheReasonAndTheRetryDelay(t *testing.T) {
	typed := callRateLimited(t, rateLimitLine(30, nil))
	if typed.Code != CodeRateLimited || typed.Reason != ReasonAppleRateLimit {
		t.Fatalf("code %q reason %q", typed.Code, typed.Reason)
	}
	if typed.RetryAfterSeconds != 30 {
		t.Fatalf("retry delay = %d, want 30", typed.RetryAfterSeconds)
	}
	if !typed.Retryable || !typed.FromHelper {
		t.Fatalf("retryable %v from helper %v, want both true", typed.Retryable, typed.FromHelper)
	}
}

func TestRetryDelayIsBounded(t *testing.T) {
	for _, value := range []any{0, -1, 3601, 1.5, "30"} {
		line := rateLimitLine(value, nil)
		tripper := &fakeTripper{reply: func(map[string]any) ([]byte, error) { return line, nil }}
		client, _ := newTestClient(t, tripper)
		var out sample
		typed := AsError(client.Call(context.Background(), "get", nil, false, &out))
		if typed == nil {
			t.Fatalf("delay %v: no typed error", value)
		}
		if typed.RetryAfterSeconds != 0 && (typed.RetryAfterSeconds < 1 || typed.RetryAfterSeconds > MaxRetryAfterSeconds) {
			t.Fatalf("delay %v: kept %d outside 1..%d", value, typed.RetryAfterSeconds, MaxRetryAfterSeconds)
		}
		if value == 0 || value == -1 || value == 3601 {
			if typed.RetryAfterSeconds != 0 {
				t.Fatalf("delay %v: kept %d, want 0", value, typed.RetryAfterSeconds)
			}
		}
	}
}

func TestOnlyARateLimitCarriesARetryDelay(t *testing.T) {
	line, _ := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": false,
		"error": map[string]any{"code": "unavailable", "reason": "upstream", "message": "x", "retry_after_seconds": 30}})
	typed := callRateLimited(t, append(line, '\n'))
	if typed.RetryAfterSeconds != 0 {
		t.Fatalf("an unavailable error kept a retry delay of %d", typed.RetryAfterSeconds)
	}
}

func TestUpstreamDetailsAreKeptAndBounded(t *testing.T) {
	line, _ := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": false,
		"error": map[string]any{"code": "unavailable", "reason": "upstream", "message": "x",
			"details": map[string]string{"domain": "MKErrorDomain", "code": "7", "address": "1 Rue Secrete", "extra": strings.Repeat("a", 100)}}})
	typed := callRateLimited(t, append(line, '\n'))
	if typed.Details["domain"] != "MKErrorDomain" || typed.Details["code"] != "7" {
		t.Fatalf("details = %v", typed.Details)
	}
	if len(typed.Details) != 2 {
		t.Fatalf("details = %v, want only domain and code", typed.Details)
	}
	hostile, _ := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": false,
		"error": map[string]any{"code": "unavailable", "reason": "upstream", "message": "x",
			"details": map[string]string{"domain": "1 Rue Secrete, Paris", "code": "7"}}})
	typed = callRateLimited(t, append(hostile, '\n'))
	if _, kept := typed.Details["domain"]; kept {
		t.Fatalf("a free-text domain survived: %v", typed.Details)
	}
}
