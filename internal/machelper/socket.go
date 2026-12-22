package machelper

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"time"
)

// MaxResponseBytes bounds one response line, newline included.
const MaxResponseBytes = 1 << 20

// ErrResponseTooLarge reports a response line above MaxResponseBytes.
var ErrResponseTooLarge = errors.New("response too large")

// AfterDispatchError reports a failure that happened after the request bytes
// left the client. The helper can have run the request.
type AfterDispatchError struct {
	Err error
}

func (e *AfterDispatchError) Error() string { return e.Err.Error() }

func (e *AfterDispatchError) Unwrap() error { return e.Err }

// Connector sends one request line on a new connection to a helper socket. It
// verifies the peer before it writes a byte, and it bounds the response. It is
// safe for concurrent use.
type Connector struct {
	// Verifier checks the code signature of the process on the far end.
	Verifier PeerVerifier
	// ConnectTimeout bounds the connect. Zero selects the default.
	ConnectTimeout time.Duration
	// ExchangeTimeout bounds one request and its response. Zero selects the
	// default.
	ExchangeTimeout time.Duration
}

// RoundTrip writes line and returns one response line. A dial failure returns
// unavailable with reason helper_unreachable, so the caller may start a new
// helper and try once more. A verification failure returns unavailable with
// reason helper_identity_mismatch. A context deadline returns timeout with
// reason deadline. Any other transport failure returns *AfterDispatchError.
func (c *Connector) RoundTrip(ctx context.Context, socket string, line []byte) ([]byte, error) {
	conn, err := c.dial(ctx, socket)
	if err != nil {
		if ctxErr := ContextError(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, Unavailable(ReasonHelperUnreachable, "macOS helper is not reachable")
	}
	defer func() { _ = conn.Close() }()

	deadline := time.Now().Add(c.exchangeTimeoutFor(ctx))
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	// The peer check runs before the first byte, so the token never reaches an
	// unverified process.
	if err := c.Verifier.VerifyPeer(ctx, conn, socket); err != nil {
		if ctxErr := ContextError(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, Unavailable(ReasonHelperIdentityMismatch, "macOS helper identity check failed")
	}
	if err := ContextError(ctx); err != nil {
		return nil, err
	}
	if _, err := conn.Write(line); err != nil {
		return nil, &AfterDispatchError{Err: err}
	}
	response, err := ReadResponseLine(conn)
	if err != nil {
		if errors.Is(err, ErrResponseTooLarge) {
			return nil, err
		}
		return nil, &AfterDispatchError{Err: err}
	}
	return response, nil
}

func (c *Connector) connectTimeout() time.Duration {
	if c.ConnectTimeout > 0 {
		return c.ConnectTimeout
	}
	return DefaultConnectTimeout
}

// MaxExchangeTimeout caps the exchange timeout that one call can ask for. It
// stays above the longest exchange in use (the 140 s of a Drive restore) and
// below the longest tool deadline (the 150 s of that restore).
const MaxExchangeTimeout = 145 * time.Second

type exchangeTimeoutKey struct{}

// WithExchangeTimeout returns a context that asks the connector for a longer
// exchange than the default. The context deadline still ends the exchange
// first, and a value below the default never shortens it. Only a call whose
// helper work is longer than the default asks for this, for example the
// restore of a file version.
func WithExchangeTimeout(ctx context.Context, timeout time.Duration) context.Context {
	return context.WithValue(ctx, exchangeTimeoutKey{}, timeout)
}

// ExchangeTimeoutFrom returns the extension that WithExchangeTimeout set, or 0.
func ExchangeTimeoutFrom(ctx context.Context) time.Duration {
	timeout, _ := ctx.Value(exchangeTimeoutKey{}).(time.Duration)
	return timeout
}

func (c *Connector) exchangeTimeoutFor(ctx context.Context) time.Duration {
	timeout := c.exchangeTimeout()
	if asked := min(ExchangeTimeoutFrom(ctx), MaxExchangeTimeout); asked > timeout {
		return asked
	}
	return timeout
}

func (c *Connector) exchangeTimeout() time.Duration {
	if c.ExchangeTimeout > 0 {
		return c.ExchangeTimeout
	}
	return DefaultExchangeTimeout
}

func (c *Connector) dial(ctx context.Context, socket string) (*net.UnixConn, error) {
	dialer := net.Dialer{Timeout: c.connectTimeout()}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, err
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("not a unix connection")
	}
	return unixConn, nil
}

// ReadResponseLine reads one newline-terminated line of at most
// MaxResponseBytes. It stops reading at the limit, so a helper that streams
// without end cannot grow memory or hold the caller.
func ReadResponseLine(reader io.Reader) ([]byte, error) {
	buffer := make([]byte, 0, 4096)
	chunk := make([]byte, 32<<10)
	for {
		n, err := reader.Read(chunk)
		if n > 0 {
			data := chunk[:n]
			if index := bytes.IndexByte(data, '\n'); index >= 0 {
				if len(buffer)+index+1 > MaxResponseBytes {
					return nil, ErrResponseTooLarge
				}
				return append(buffer, data[:index]...), nil
			}
			if len(buffer)+n >= MaxResponseBytes {
				return nil, ErrResponseTooLarge
			}
			buffer = append(buffer, data...)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
}
