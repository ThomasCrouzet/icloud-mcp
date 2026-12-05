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
	"github.com/emersion/go-imap/v2/imapclient"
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

// readerBranchWait makes NewSession reach WaitGreeting only after the go-imap
// reader stopped, so both channels are closed on each call. This is the state
// that a loaded host produces at random.
func readerBranchWait(t *testing.T) {
	t.Helper()
	saved := waitGreeting
	waitGreeting = func(c *imapclient.Client) error {
		<-c.Closed()
		return c.WaitGreeting()
	}
	t.Cleanup(func() { waitGreeting = saved })
}

func TestNewSessionClassifiesRefusedGreetingAfterReaderStopped(t *testing.T) {
	readerBranchWait(t)
	cases := []struct {
		greeting string
		kind     ErrorKind
	}{
		{"* BYE [AUTHENTICATIONFAILED] rejected\r\n", ErrorAuthentication},
		{"* bye [AUTHENTICATIONFAILED] x\r\n", ErrorAuthentication},
		{"* NO [UNAVAILABLE] try later\r\n", ErrorUnavailable},
		{"* BAD [AUTHORIZATIONFAILED]\r\n", ErrorAuthorization},
		{"* NO [authenticationfailed] x\r\n", ErrorProtocol},
	}
	for _, tc := range cases {
		t.Run(tc.greeting[:len(tc.greeting)-2], func(t *testing.T) {
			for i := 0; i < 200; i++ {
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

// closedGreetingClient starts go-imap on a connection that sends one greeting
// line and then end of stream, and returns after the reader stopped.
func closedGreetingClient(t *testing.T, line string) (*imapclient.Client, *guardedConn) {
	t.Helper()
	guarded := newGuardedConn(&closingGreetingConn{greeting: []byte(line + "\r\n")})
	client := imapclient.New(guarded, nil)
	t.Cleanup(func() { _ = client.Close() })
	select {
	case <-client.Closed():
	case <-time.After(5 * time.Second):
		t.Fatal("go-imap reader did not stop")
	}
	return client, guarded
}

// The reader branch of WaitGreeting returns an error without the IMAP status.
// The fallback must give the status of the recorded greeting.
func TestGreetingErrorRestoresStatusOnClosedClient(t *testing.T) {
	client, guarded := closedGreetingClient(t, "* BYE [AUTHENTICATIONFAILED] rejected")
	var err error
	for i := 0; ; i++ {
		if i == 1000 {
			t.Fatal("WaitGreeting never took the reader branch")
		}
		err = client.WaitGreeting()
		var imapErr *imap.Error
		if !errors.As(err, &imapErr) {
			break
		}
	}
	var refusal *imap.Error
	if !errors.As(greetingError(err, guarded), &refusal) ||
		refusal.Type != imap.StatusResponseTypeBye || refusal.Code != imap.ResponseCodeAuthenticationFailed {
		t.Fatalf("fallback for %v gave %#v", err, greetingError(err, guarded))
	}
	if got := greetingError(io.EOF, newGuardedConn(&closingGreetingConn{})); !errors.Is(got, io.EOF) {
		t.Fatalf("no recorded greeting changed the error: %v", got)
	}
}

// greetingRefusal must give the Type and Code that go-imap itself reports for
// the same greeting.
func TestGreetingRefusalMatchesGoIMAP(t *testing.T) {
	for _, line := range []string{
		"* BYE [AUTHENTICATIONFAILED] rejected",
		"* bye [AUTHENTICATIONFAILED] x",
		"* Bad [UNAVAILABLE] later",
		"* NO [authenticationfailed] x",
		"* NO [AUTHORIZATIONFAILED]",
		"* NO [BADCHARSET (UTF-8)] x",
		"* BAD [CAPABILITY IMAP4rev1] x",
		"* BYE [x] y",
		"* BYE closing",
		"* NO",
		"* bad",
	} {
		t.Run(line, func(t *testing.T) {
			client, _ := closedGreetingClient(t, line)
			var want *imap.Error
			for i := 0; !errors.As(client.WaitGreeting(), &want); i++ {
				if i == 1000 {
					t.Fatal("WaitGreeting never returned the go-imap status")
				}
			}
			got := greetingRefusal([]byte(line))
			if got == nil || got.Type != want.Type || got.Code != want.Code {
				t.Fatalf("greetingRefusal gave %#v, go-imap gave %#v", got, want)
			}
		})
	}
}

func TestGreetingRefusalParsesOnlyUntaggedStatus(t *testing.T) {
	for _, line := range []string{"", "* OK ready", "* PREAUTH ready", "A1 NO [AUTHENTICATIONFAILED] x", "* BYEBYE x", "+ BYE x", "* ok [ALERT] x"} {
		if refusal := greetingRefusal([]byte(line)); refusal != nil {
			t.Fatalf("%q parsed as refusal %#v", line, refusal)
		}
	}
	if refusal := greetingRefusal([]byte("* NO [AUTHENTICATIONFAILED")); refusal != nil {
		t.Fatalf("unterminated code parsed as refusal %#v", refusal)
	}
	for _, tc := range []struct {
		line string
		typ  imap.StatusResponseType
		code imap.ResponseCode
	}{
		{"* NO [AUTHENTICATIONFAILED] rejected", imap.StatusResponseTypeNo, imap.ResponseCodeAuthenticationFailed},
		{"* bye [AUTHENTICATIONFAILED] x", imap.StatusResponseTypeBye, imap.ResponseCodeAuthenticationFailed},
		{"* NO [authenticationfailed] x", imap.StatusResponseTypeNo, "authenticationfailed"},
	} {
		refusal := greetingRefusal([]byte(tc.line))
		if refusal == nil || refusal.Type != tc.typ || refusal.Code != tc.code {
			t.Fatalf("%q: %#v", tc.line, refusal)
		}
	}
}
