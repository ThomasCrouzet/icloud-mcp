// Package reminderstest provides a fake Reminders helper on a real Unix
// socket, a fake launcher, and a fake peer verifier. Tests in several
// packages use it to count the requests that reach the helper.
package reminderstest

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// Request is one request that the fake helper received.
type Request struct {
	Token  string          `json:"token"`
	Domain string          `json:"domain"`
	Op     string          `json:"op"`
	Args   json.RawMessage `json:"args"`
	V      int             `json:"v"`
}

// Behavior selects how the fake helper answers one request.
type Behavior int

// Behaviors.
const (
	// Answer writes Reply (or the default reply) and closes.
	Answer Behavior = iota
	// Hang reads the request and never answers.
	Hang
	// CloseEarly reads the request and closes without a reply.
	CloseEarly
	// Oversized streams more than 1 MiB without a newline.
	Oversized
)

// Reply is the helper answer to one request.
type Reply struct {
	Behavior Behavior
	// Result is the success result. Ignored when Error is set.
	Result any
	// Error is the failure error object.
	Error map[string]any
	// Raw replaces the whole line when it is not nil.
	Raw []byte
}

// Handler computes the reply for one request.
type Handler func(Request) Reply

// Helper is a fake helper bound to a real Unix socket.
type Helper struct {
	Socket string
	Token  string

	listener    net.Listener
	handler     atomic.Value
	connections atomic.Int64
	requests    atomic.Int64
	mu          sync.Mutex
	received    []Request
	done        chan struct{}
	wg          sync.WaitGroup
}

// NewHelper starts a fake helper. It uses a socket in t.TempDir() when the
// path fits the sun_path limit, else a Linux abstract socket.
func NewHelper(t testing.TB, handler Handler) *Helper {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "h.sock")
	if len(socket) > 100 {
		socket = "@icloud-mcp-reminders-test-" + randomHex(8)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen fake helper: %v", err)
	}
	helper := &Helper{Socket: socket, Token: randomHex(32), listener: listener, done: make(chan struct{})}
	helper.SetHandler(handler)
	helper.wg.Add(1)
	go helper.serve()
	t.Cleanup(helper.Close)
	return helper
}

func randomHex(n int) string {
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return hex.EncodeToString(raw)
}

// SetHandler replaces the reply handler.
func (h *Helper) SetHandler(handler Handler) {
	if handler == nil {
		handler = func(Request) Reply { return Reply{Result: map[string]any{}} }
	}
	h.handler.Store(handler)
}

// Connections returns the number of accepted connections.
func (h *Helper) Connections() int64 { return h.connections.Load() }

// Requests returns the number of connections that carried at least one byte.
func (h *Helper) Requests() int64 { return h.requests.Load() }

// Received returns a copy of the decoded requests.
func (h *Helper) Received() []Request {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Request(nil), h.received...)
}

// Close stops the helper and waits for its connections.
func (h *Helper) Close() {
	select {
	case <-h.done:
		return
	default:
	}
	close(h.done)
	_ = h.listener.Close()
	h.wg.Wait()
}

func (h *Helper) serve() {
	defer h.wg.Done()
	for {
		conn, err := h.listener.Accept()
		if err != nil {
			return
		}
		h.connections.Add(1)
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			h.handle(conn)
		}()
	}
}

func (h *Helper) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReaderSize(conn, 4096)
	first, err := reader.Peek(1)
	if err != nil || len(first) == 0 {
		return
	}
	h.requests.Add(1)
	line, err := reader.ReadBytes('\n')
	if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
		return
	}
	var request Request
	_ = json.Unmarshal(line, &request)
	h.mu.Lock()
	h.received = append(h.received, request)
	h.mu.Unlock()

	handler, _ := h.handler.Load().(Handler)
	reply := handler(request)
	if request.Token != h.Token && reply.Raw == nil && reply.Error == nil && reply.Behavior == Answer {
		reply = Reply{Error: map[string]any{"code": "authorization", "reason": "bad_token", "message": "bad token"}}
	}
	switch reply.Behavior {
	case Hang:
		select {
		case <-h.done:
		case <-time.After(30 * time.Second):
		}
		return
	case CloseEarly:
		return
	case Oversized:
		chunk := make([]byte, 64<<10)
		for i := range chunk {
			chunk[i] = 'a'
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		for written := 0; written <= helperclient.MaxResponseBytes+len(chunk); written += len(chunk) {
			if _, err := conn.Write(chunk); err != nil {
				return
			}
		}
		return
	}
	var out []byte
	if reply.Raw != nil {
		out = reply.Raw
	} else {
		envelope := map[string]any{"v": reminders.ProtocolVersion}
		if reply.Error != nil {
			envelope["ok"] = false
			envelope["error"] = reply.Error
		} else {
			envelope["ok"] = true
			result := reply.Result
			if result == nil {
				result = map[string]any{}
			}
			envelope["result"] = result
		}
		out, _ = json.Marshal(envelope)
		out = append(out, '\n')
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Write(out)
}

// Launcher is a fake launcher that returns the helper endpoint.
type Launcher struct {
	Helper *Helper
	// Err, when set, is returned instead of an endpoint.
	Err      error
	launches atomic.Int64
	// RequestAccess records whether the last launch asked for access.
	RequestAccess atomic.Bool
}

// Launch implements reminders.Launcher.
func (l *Launcher) Launch(ctx context.Context, options reminders.LaunchOptions) (reminders.Endpoint, error) {
	l.launches.Add(1)
	l.RequestAccess.Store(options.RequestAccess)
	if l.Err != nil {
		return reminders.Endpoint{}, l.Err
	}
	if err := ctx.Err(); err != nil {
		return reminders.Endpoint{}, err
	}
	return reminders.Endpoint{Socket: l.Helper.Socket, Token: l.Helper.Token}, nil
}

// Launches returns the number of launches.
func (l *Launcher) Launches() int64 { return l.launches.Load() }

// Verifier is a fake peer verifier.
type Verifier struct {
	// Reject makes every check fail.
	Reject atomic.Bool
	checks atomic.Int64
}

// VerifyPeer implements reminders.PeerVerifier.
func (v *Verifier) VerifyPeer(context.Context, *net.UnixConn, string) error {
	v.checks.Add(1)
	if v.Reject.Load() {
		return errors.New("identity mismatch")
	}
	return nil
}

// Checks returns the number of peer checks.
func (v *Verifier) Checks() int64 { return v.checks.Load() }

// NewClient returns a client wired to helper with a fake launcher and an
// accepting verifier.
func NewClient(helper *Helper, exchangeTimeout time.Duration) (*reminders.Client, *Launcher, *Verifier) {
	launcher := &Launcher{Helper: helper}
	verifier := &Verifier{}
	client := reminders.NewClient(reminders.Options{
		Launcher: launcher, Verifier: verifier, ExchangeTimeout: exchangeTimeout,
	})
	return client, launcher, verifier
}

// SampleReminder returns a reminder in list listID.
func SampleReminder(id, listID string) map[string]any {
	return map[string]any{
		"id": id, "external_id": "ext-" + id, "list_id": listID, "list_title": "Errands",
		"title": "Buy milk", "notes": nil, "url": nil, "priority": 0, "completed": false,
		"completion_date": nil, "due": "2026-12-05", "due_time_zone": "", "start": nil,
		"location": nil, "alarms": []any{}, "recurrence": nil, "created": "2026-12-04T20:54:06.389Z",
		"last_modified": "2026-12-04T20:54:06.389Z",
	}
}
