package imapadapter

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// loginServer is a fake IMAP server that accepts LOGIN only for the user
// names that accept returns true for. It records every LOGIN user name.
type loginServer struct {
	mu     sync.Mutex
	accept func(user string) bool
	users  []string
}

// session runs one NewSession against the fake server and returns the LOGIN
// user names that this session sent.
func (s *loginServer) session(t *testing.T, address, password string) ([]string, error) {
	t.Helper()
	s.mu.Lock()
	before := len(s.users)
	s.mu.Unlock()
	clientConn, serverConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = serverConn.Close() }()
		reader := bufio.NewReader(serverConn)
		if _, err := fmt.Fprint(serverConn, "* OK [CAPABILITY IMAP4rev1] ready\r\n"); err != nil {
			return
		}
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return
			}
			tag, verb := fields[0], strings.ToUpper(fields[1])
			switch verb {
			case "LOGIN":
				user := ""
				if len(fields) > 2 {
					user, _ = strconv.Unquote(fields[2])
				}
				s.mu.Lock()
				s.users = append(s.users, user)
				accepted := s.accept(user)
				s.mu.Unlock()
				reply := tag + " NO [AUTHENTICATIONFAILED] rejected\r\n"
				if accepted {
					reply = tag + " OK [CAPABILITY IMAP4rev1] authenticated\r\n"
				}
				if _, err := fmt.Fprint(serverConn, reply); err != nil {
					return
				}
			case "LOGOUT":
				_, _ = fmt.Fprintf(serverConn, "* BYE closing\r\n%s OK logout\r\n", tag)
				return
			default:
				_, _ = fmt.Fprintf(serverConn, "%s BAD unexpected\r\n", tag)
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	session, err := NewSession(ctx, clientConn, address, password)
	if err == nil {
		if closeErr := session.Close(); closeErr != nil {
			t.Fatalf("Close: %v", closeErr)
		}
	}
	<-done
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.users[before:]...), err
}

func (s *loginServer) setAccept(accept func(string) bool) {
	s.mu.Lock()
	s.accept = accept
	s.mu.Unlock()
}

func equalUsers(got []string, want ...string) bool {
	return strings.Join(got, "|") == strings.Join(want, "|")
}

// TestLoginRemembersTheFormThatSucceeded covers #385: a server that refuses
// the local part sees one refused LOGIN in the first call and none in the next
// calls.
func TestLoginRemembersTheFormThatSucceeded(t *testing.T) {
	forgetLoginForms()
	t.Cleanup(forgetLoginForms)
	const address = "remember@example.com"
	server := &loginServer{accept: func(user string) bool { return user == address }}
	users, err := server.session(t, address, "test-password")
	if err != nil || !equalUsers(users, "remember", address) {
		t.Fatalf("first call LOGIN users = %q, err = %v, want the refused local part then the address", users, err)
	}
	for call := 2; call <= 4; call++ {
		users, err = server.session(t, address, "test-password")
		if err != nil || !equalUsers(users, address) {
			t.Fatalf("call %d LOGIN users = %q, err = %v, want only the remembered address", call, users, err)
		}
	}
}

// TestLoginFallsBackOnceFromTheRememberedForm covers #385: a refusal of the
// remembered form falls back once to the other form, and the memory follows
// the form that succeeded.
func TestLoginFallsBackOnceFromTheRememberedForm(t *testing.T) {
	forgetLoginForms()
	t.Cleanup(forgetLoginForms)
	const address = "switch@example.com"
	server := &loginServer{accept: func(user string) bool { return user == address }}
	if users, err := server.session(t, address, "test-password"); err != nil || !equalUsers(users, "switch", address) {
		t.Fatalf("setup call LOGIN users = %q, err = %v", users, err)
	}

	server.setAccept(func(user string) bool { return user == "switch" })
	users, err := server.session(t, address, "test-password")
	if err != nil || !equalUsers(users, address, "switch") {
		t.Fatalf("fallback call LOGIN users = %q, err = %v, want the remembered address then the local part", users, err)
	}
	users, err = server.session(t, address, "test-password")
	if err != nil || !equalUsers(users, "switch") {
		t.Fatalf("next call LOGIN users = %q, err = %v, want only the updated local part", users, err)
	}
}

// TestLoginRefusedTwiceStopsAndLeaksNothing covers #385: when both forms are
// refused, each call sends exactly two LOGIN commands, the memory keeps its
// form, and the error names no address and no credential.
func TestLoginRefusedTwiceStopsAndLeaksNothing(t *testing.T) {
	forgetLoginForms()
	t.Cleanup(forgetLoginForms)
	const address = "refused@example.com"
	const password = "refused-secret-password"
	server := &loginServer{accept: func(string) bool { return false }}
	for call := 1; call <= 2; call++ {
		users, err := server.session(t, address, password)
		if !equalUsers(users, "refused", address) {
			t.Fatalf("call %d LOGIN users = %q, want one local part and one address", call, users)
		}
		if !IsLoginRejected(err) {
			t.Fatalf("call %d err = %v, want a login rejection", call, err)
		}
		for _, private := range []string{address, "refused@", password} {
			if strings.Contains(err.Error(), private) {
				t.Fatalf("the login error leaks a private value: %q", err.Error())
			}
		}
	}
}

// forgetLoginForms clears the process login memory, so a test starts from
// the default local part form.
func forgetLoginForms() {
	loginForms.Lock()
	defer loginForms.Unlock()
	clear(loginForms.byAddress)
}
