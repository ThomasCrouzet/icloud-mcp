package imapadapter

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

// closingGreetingConn delivers one greeting line and then end of stream, as a
// server that refuses the session at the greeting and closes the connection.
type closingGreetingConn struct {
	mu       sync.Mutex
	greeting []byte
	closed   bool
}

func (c *closingGreetingConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, net.ErrClosed
	}
	if len(c.greeting) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.greeting)
	c.greeting = c.greeting[n:]
	return n, nil
}

func (c *closingGreetingConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *closingGreetingConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}
func (c *closingGreetingConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *closingGreetingConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *closingGreetingConn) SetDeadline(time.Time) error      { return nil }
func (c *closingGreetingConn) SetReadDeadline(time.Time) error  { return nil }
func (c *closingGreetingConn) SetWriteDeadline(time.Time) error { return nil }

// go-imap closes both the greeting channel and the reader channel after a BYE
// greeting. WaitGreeting selects between them at random when both are closed,
// and the reader branch loses the greeting status. The session must classify
// the refusal from the greeting every time, whichever branch the select takes.
func TestNewSessionClassifiesRefusedGreetingDeterministically(t *testing.T) {
	cases := []struct {
		greeting string
		kind     ErrorKind
	}{
		{"* BYE [AUTHENTICATIONFAILED] rejected\r\n", ErrorAuthentication},
		{"* BYE [UNAVAILABLE] try later\r\n", ErrorUnavailable},
		{"* BYE [AUTHORIZATIONFAILED]\r\n", ErrorAuthorization},
		{"* BYE closing\r\n", ErrorProtocol},
	}
	for _, tc := range cases {
		t.Run(tc.greeting[:len(tc.greeting)-2], func(t *testing.T) {
			for i := 0; i < 500; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				session, err := NewSession(ctx, &closingGreetingConn{greeting: []byte(tc.greeting)}, "fixture@icloud.com", "secret")
				cancel()
				if session != nil {
					t.Fatal("refused greeting returned a session")
				}
				var adapterErr *Error
				if !errors.As(err, &adapterErr) || adapterErr.Kind != tc.kind {
					t.Fatalf("attempt %d: error %#v, want kind %v", i, err, tc.kind)
				}
			}
		})
	}
}

func TestGreetingRefusalParsesOnlyUntaggedStatus(t *testing.T) {
	for _, line := range []string{"", "* OK ready", "* PREAUTH ready", "A1 NO [AUTHENTICATIONFAILED] x", "* BYEBYE x", "+ BYE x", "* bye [AUTHENTICATIONFAILED] x"} {
		if refusal := greetingRefusal([]byte(line)); refusal != nil {
			t.Fatalf("%q parsed as refusal %#v", line, refusal)
		}
	}
	if refusal := greetingRefusal([]byte("* NO [AUTHENTICATIONFAILED")); refusal != nil {
		t.Fatalf("unterminated code parsed as refusal %#v", refusal)
	}
	refusal := greetingRefusal([]byte("* NO [AUTHENTICATIONFAILED] rejected"))
	if refusal == nil || refusal.Code != imap.ResponseCodeAuthenticationFailed || refusal.Type != imap.StatusResponseTypeNo {
		t.Fatalf("coded refusal: %#v", refusal)
	}
}
