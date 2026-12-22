package machelper

import (
	"context"
	"net"
	"testing"
	"time"
)

// startSlowHelper answers after delay, on one connection.
func startSlowHelper(t *testing.T, delay time.Duration, answer []byte) string {
	t.Helper()
	socket := shortSocketPath(t, "slow.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		buffer := make([]byte, 4096)
		_, _ = conn.Read(buffer)
		time.Sleep(delay)
		_, _ = conn.Write(answer)
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return socket
}

func TestExchangeTimeoutExtensionLetsALongCallFinish(t *testing.T) {
	answer := []byte(`{"v":3,"ok":true,"result":{}}` + "\n")
	socket := startSlowHelper(t, 400*time.Millisecond, answer)
	connector := Connector{Verifier: acceptingVerifier{}, ExchangeTimeout: 100 * time.Millisecond}
	ctx := WithExchangeTimeout(context.Background(), 5*time.Second)
	line, err := connector.RoundTrip(ctx, socket, []byte("{}\n"))
	if err != nil {
		t.Fatalf("RoundTrip with the extension: %v", err)
	}
	if string(line) != `{"v":3,"ok":true,"result":{}}` {
		t.Fatalf("line = %q", line)
	}
}

func TestExchangeTimeoutStaysShortWithoutTheExtension(t *testing.T) {
	socket := startSlowHelper(t, 400*time.Millisecond, []byte("{}\n"))
	connector := Connector{Verifier: acceptingVerifier{}, ExchangeTimeout: 100 * time.Millisecond}
	if _, err := connector.RoundTrip(context.Background(), socket, []byte("{}\n")); err == nil {
		t.Fatal("a call without the extension must stop at the exchange timeout")
	}
}

func TestExchangeTimeoutExtensionNeverShortensTheDefaultAndRespectsTheContext(t *testing.T) {
	if got := ExchangeTimeoutFrom(context.Background()); got != 0 {
		t.Fatalf("no extension = %v, want 0", got)
	}
	connector := Connector{Verifier: acceptingVerifier{}, ExchangeTimeout: 2 * time.Second}
	if got := connector.exchangeTimeoutFor(WithExchangeTimeout(context.Background(), time.Second)); got != 2*time.Second {
		t.Fatalf("a shorter extension must not shorten the default: %v", got)
	}
	if got := connector.exchangeTimeoutFor(WithExchangeTimeout(context.Background(), time.Hour)); got != MaxExchangeTimeout {
		t.Fatalf("an extension is capped at %v, got %v", MaxExchangeTimeout, got)
	}
	// The call context deadline still ends the exchange first.
	socket := startSlowHelper(t, 2*time.Second, []byte("{}\n"))
	ctx, cancel := context.WithTimeout(WithExchangeTimeout(context.Background(), time.Minute), 150*time.Millisecond)
	defer cancel()
	// The helper answers after 2 s, so an error proves that the context
	// deadline ended the call, not the helper.
	if _, err := connector.RoundTrip(ctx, socket, []byte("{}\n")); err == nil {
		t.Fatal("the context deadline must end the call")
	}
}
