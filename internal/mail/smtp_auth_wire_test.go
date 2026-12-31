package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
)

// authWireCredential is the password these tests authenticate with. No error
// text may contain it, neither the library error nor the mapped public error.
const authWireCredential = "char-credential-7f3a9c2e"

// startAuthExchangeSMTP runs the fixed greeting, EHLO, STARTTLS and post-TLS
// EHLO script of startScriptedSMTP, then answers the AUTH command with
// authReply and keeps reading client lines until the connection closes. Each
// line read after the AUTH reply is reported as an event, and a "*" line is
// answered with abortReply when abortReply is not empty. When cutDuringAuth is
// true the server closes the connection instead of answering AUTH.
func startAuthExchangeSMTP(serverTLS *tls.Config, authReply, abortReply string, cutDuringAuth bool) (net.Conn, <-chan string, <-chan error) {
	clientConn, serverConn := net.Pipe()
	events := make(chan string, 16)
	serverErr := make(chan error, 1)
	go func() {
		defer func() { _ = serverConn.Close() }()
		reader := bufio.NewReader(serverConn)
		if _, err := fmt.Fprint(serverConn, "220 smtp.test ESMTP ready\r\n"); err != nil {
			serverErr <- err
			return
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			serverErr <- err
			return
		}
		events <- smtpCommandName(line)
		if _, err := fmt.Fprint(serverConn, "250-localhost\r\n250-AUTH PLAIN\r\n250 STARTTLS\r\n"); err != nil {
			serverErr <- err
			return
		}
		line, err = reader.ReadString('\n')
		if err != nil {
			serverErr <- err
			return
		}
		events <- smtpCommandName(line)
		if _, err := fmt.Fprint(serverConn, "220 2.0.0 begin TLS\r\n"); err != nil {
			serverErr <- err
			return
		}
		tlsConn := tls.Server(serverConn, serverTLS)
		if err := tlsConn.Handshake(); err != nil {
			serverErr <- err
			return
		}
		events <- "TLS"
		reader = bufio.NewReader(tlsConn)
		line, err = reader.ReadString('\n')
		if err != nil {
			serverErr <- err
			return
		}
		events <- smtpCommandName(line)
		if _, err := fmt.Fprint(tlsConn, "250-localhost\r\n250 AUTH PLAIN\r\n"); err != nil {
			serverErr <- err
			return
		}
		line, err = reader.ReadString('\n')
		if err != nil {
			serverErr <- err
			return
		}
		events <- smtpCommandName(line)
		if cutDuringAuth {
			serverErr <- nil
			return
		}
		if _, err := fmt.Fprint(tlsConn, authReply); err != nil {
			serverErr <- err
			return
		}
		for {
			line, err = reader.ReadString('\n')
			if err != nil {
				serverErr <- nil
				return
			}
			events <- smtpCommandName(line)
			if strings.TrimSpace(line) == "*" && abortReply != "" {
				if _, err := fmt.Fprint(tlsConn, abortReply); err != nil {
					serverErr <- err
					return
				}
			}
		}
	}()
	return clientConn, events, serverErr
}

// drainSMTPEvents returns the events still buffered after the server finished.
// The server sends its result only after its last event, so the drain is
// race-free once the result was received.
func drainSMTPEvents(events <-chan string) []string {
	var out []string
	for {
		select {
		case event := <-events:
			out = append(out, event)
		default:
			return out
		}
	}
}

func requireSMTPAuthSetup(t *testing.T, events <-chan string) {
	t.Helper()
	got, want := readSMTPEvents(t, events, 5), []string{"EHLO", "STARTTLS", "TLS", "EHLO", "AUTH"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("SMTP setup order = %v, want %v", got, want)
	}
}

func TestSMTPAuthAcceptedExchangeCharacterization(t *testing.T) {
	clientTLS, serverTLS := smtpTestTLSConfigs(t)
	clientConn, events, serverErr := startAuthExchangeSMTP(serverTLS, "235 2.7.0 authenticated\r\n", "501 5.5.2 abort accepted\r\n", false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session, err := newSMTPSessionWithTLS(ctx, clientConn, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Auth("sender@icloud.com", authWireCredential); err != nil {
		t.Fatalf("accepted AUTH returned %v", err)
	}
	_ = session.Close()
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	requireSMTPAuthSetup(t, events)
	if extra := drainSMTPEvents(events); len(extra) != 0 {
		t.Fatalf("client sent lines after the accepted AUTH reply: %v", extra)
	}
}

func TestSMTPAuthErrorReplyExchangeCharacterization(t *testing.T) {
	tests := []struct {
		name      string
		reply     string
		smtpCode  int
		code      Code
		message   string
		retryable bool
	}{
		{
			name:     "refused 535",
			reply:    "535 5.7.8 Authentication credentials invalid\r\n",
			smtpCode: 535,
			code:     CodeAuthentication,
			message:  "SMTP authentication was rejected",
		},
		{
			name:      "temporary 454",
			reply:     "454 4.7.0 Temporary authentication failure\r\n",
			smtpCode:  454,
			code:      CodeUnavailable,
			message:   "SMTP authentication is temporarily unavailable",
			retryable: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			clientTLS, serverTLS := smtpTestTLSConfigs(t)
			// The server answers an abort line, so a client that sends one
			// does not stall and the wire difference stays observable.
			clientConn, events, serverErr := startAuthExchangeSMTP(serverTLS, test.reply, "501 5.5.2 abort accepted\r\n", false)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			session, err := newSMTPSessionWithTLS(ctx, clientConn, clientTLS)
			if err != nil {
				t.Fatal(err)
			}
			authErr := session.Auth("sender@icloud.com", authWireCredential)
			var smtpErr *smtp.SMTPError
			if !errors.As(authErr, &smtpErr) || smtpErr.Code != test.smtpCode {
				t.Fatalf("AUTH error = %v, want SMTP code %d", authErr, test.smtpCode)
			}
			mapped := mapSMTPAuthError(authErr, ctx)
			public := AsError(mapped)
			if public == nil || public.Code != test.code || public.Message != test.message || public.Retryable != test.retryable {
				t.Fatalf("mapped AUTH error = %+v, want code %s message %q retryable %v", public, test.code, test.message, test.retryable)
			}
			for _, text := range []string{authErr.Error(), mapped.Error()} {
				if strings.Contains(text, authWireCredential) {
					t.Fatalf("error text contains the credential: %q", text)
				}
			}
			_ = session.Close()
			if err := <-serverErr; err != nil {
				t.Fatal(err)
			}
			requireSMTPAuthSetup(t, events)
			if extra := drainSMTPEvents(events); len(extra) != 0 {
				t.Fatalf("client sent lines after the AUTH error reply: %v", extra)
			}
		})
	}
}

func TestSMTPAuthErrorReplyReturnsAtOnceCharacterization(t *testing.T) {
	clientTLS, serverTLS := smtpTestTLSConfigs(t)
	// The server refuses AUTH and then never answers again. A client that
	// sends an abort line after the refusal waits for the reply to that line
	// until the operation deadline instead of returning the refusal at once.
	clientConn, events, serverErr := startAuthExchangeSMTP(serverTLS, "535 5.7.8 Authentication credentials invalid\r\n", "", false)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	session, err := newSMTPSessionWithTLS(ctx, clientConn, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	started := time.Now()
	authErr := session.Auth("sender@icloud.com", authWireCredential)
	elapsed := time.Since(started)
	t.Logf("AUTH refusal returned after %v", elapsed)
	var smtpErr *smtp.SMTPError
	if !errors.As(authErr, &smtpErr) || smtpErr.Code != 535 {
		t.Fatalf("AUTH error = %v, want SMTP code 535", authErr)
	}
	if got := errorCode(t, mapSMTPAuthError(authErr, ctx)); got != CodeAuthentication {
		t.Fatalf("refused AUTH classification = %s, want %s", got, CodeAuthentication)
	}
	if elapsed >= 4*time.Second {
		t.Fatalf("AUTH refusal took %v; an error reply must return at once", elapsed)
	}
	_ = session.Close()
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	requireSMTPAuthSetup(t, events)
	if extra := drainSMTPEvents(events); len(extra) != 0 {
		t.Fatalf("client sent lines after the AUTH error reply: %v", extra)
	}
}

func TestSMTPAuthConnectionCutCharacterization(t *testing.T) {
	clientTLS, serverTLS := smtpTestTLSConfigs(t)
	clientConn, events, serverErr := startAuthExchangeSMTP(serverTLS, "", "", true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session, err := newSMTPSessionWithTLS(ctx, clientConn, clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	authErr := session.Auth("sender@icloud.com", authWireCredential)
	if authErr == nil {
		t.Fatal("AUTH on a cut connection returned no error")
	}
	mapped := mapSMTPAuthError(authErr, ctx)
	for _, text := range []string{authErr.Error(), mapped.Error()} {
		if strings.Contains(text, authWireCredential) {
			t.Fatalf("error text contains the credential: %q", text)
		}
	}
	public := AsError(mapped)
	if public == nil || public.Code != CodeUnavailable || public.Message != "SMTP authentication failed" || !public.Retryable {
		t.Fatalf("cut AUTH mapped error = %+v, want retryable %s %q", public, CodeUnavailable, "SMTP authentication failed")
	}
	_ = session.Close()
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	requireSMTPAuthSetup(t, events)
	if extra := drainSMTPEvents(events); len(extra) != 0 {
		t.Fatalf("client sent lines after the cut AUTH command: %v", extra)
	}
}
