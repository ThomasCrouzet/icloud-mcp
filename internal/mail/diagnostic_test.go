package mail

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

func TestIssue77RejectMalformedDiagnosticMetadata(t *testing.T) {
	for _, tc := range []struct{ stage, reason string }{
		{"private-stage", "eof"},
		{"tls", "private-reason"},
		{"authentication", "certificate_verification"},
		{"connect", "rejected"},
		{"tls", "dns"},
		{"", "eof"},
		{"tls", ""},
		{strings.Repeat("private-stage", 10000), strings.Repeat("private-reason", 10000)},
	} {
		err := &Error{Code: CodeUnavailable, Message: "mail service is temporarily unavailable", diagnosticStage: tc.stage, diagnosticReason: tc.reason}
		if stage, reason := err.Diagnostic(); stage != "" || reason != "" {
			t.Fatal("invalid diagnostic pair was not discarded")
		}
		data, marshalErr := json.Marshal(err)
		if marshalErr != nil || strings.Contains(string(data), "private-") || strings.Contains(string(data), "stage") || strings.Contains(string(data), "reason") {
			t.Fatal("private diagnostic metadata reached Mail JSON")
		}
	}
	var err Error
	if e := json.Unmarshal([]byte(`{"code":"unavailable","stage":"tls","reason":"private-reason"}`), &err); e != nil {
		t.Fatal(e)
	}
	if stage, reason := err.Diagnostic(); stage != "" || reason != "" {
		t.Fatal("input JSON injected diagnostic provenance")
	}
	var absent *Error
	if stage, reason := absent.Diagnostic(); stage != "" || reason != "" {
		t.Fatal("nil error reported a diagnostic")
	}
}

// doneLaterContext reports an expired context through Err but offers no Done
// channel. tls.Conn.HandshakeContext then starts no interrupt goroutine, so the
// handshake always ends on the EOF from the closed peer while the context is
// already over. This is the order that made tls-deadline flaky (#266).
type doneLaterContext struct {
	context.Context
	err error
}

func (c doneLaterContext) Done() <-chan struct{} { return nil }
func (c doneLaterContext) Err() error            { return c.err }

func TestIssue266ExpiredContextWinsOverSetupEOF(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		err          error
	}{
		{"deadline", "deadline", context.DeadlineExceeded},
		{"canceled", "canceled", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := doneLaterContext{Context: context.Background(), err: tc.err}
			dial := security.NewIMAPDialer(func(context.Context, string, string) (net.Conn, error) {
				local, remote := net.Pipe()
				go func() {
					defer func() { _ = remote.Close() }()
					header := make([]byte, 5)
					if _, err := io.ReadFull(remote, header); err != nil {
						return
					}
					_, _ = io.CopyN(io.Discard, remote, int64(header[3])<<8|int64(header[4]))
				}()
				return local, nil
			})
			_, dialErr := dial(ctx, "tcp", security.IMAPAddress)
			if stage, reason := security.IMAPFailureDetails(dialErr); stage != "tls" || reason != "eof" {
				t.Fatalf("setup failure = %q/%q, want tls/eof from the closed peer", stage, reason)
			}
			public := AsError(mapIMAPError(dialErr, ctx, false, ""))
			if public == nil || public.Code != CodeTimeout {
				t.Fatalf("mapped error = %v, want code timeout", public)
			}
			if stage, reason := public.Diagnostic(); stage != "tls" || reason != tc.reason {
				t.Fatalf("diagnostic = %q/%q, want tls/%s", stage, reason, tc.reason)
			}
		})
	}
}
