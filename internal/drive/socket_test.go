package drive

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// socketHelper is a fake helper on a real Unix socket. It records one request
// line per connection, so a test sees the exact framing that reaches the
// helper.
type socketHelper struct {
	t      *testing.T
	socket string
	reply  []byte

	mu    sync.Mutex
	lines []string
}

func newSocketHelper(t *testing.T, reply []byte) *socketHelper {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "h.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	helper := &socketHelper{t: t, socket: socket, reply: reply}
	go helper.serve(listener)
	t.Cleanup(func() { _ = listener.Close() })
	return helper
}

func (h *socketHelper) serve(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return
		}
		h.mu.Lock()
		h.lines = append(h.lines, line)
		h.mu.Unlock()
		_, _ = conn.Write(h.reply)
		_ = conn.Close()
	}
}

// lastLine returns the request line of the last connection.
func (h *socketHelper) lastLine() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.lines) == 0 {
		return ""
	}
	return h.lines[len(h.lines)-1]
}

func (h *socketHelper) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.lines)
}

// socketLauncher reports the socket of socketHelper as the helper endpoint.
type socketLauncher struct{ socket string }

func (l socketLauncher) Launch(context.Context, helperclient.LaunchOptions) (helperclient.Endpoint, error) {
	return helperclient.Endpoint{Socket: l.socket, Token: strings.Repeat("ab", 32)}, nil
}

// socketVerifier accepts the peer of a test socket.
type socketVerifier struct{}

func (socketVerifier) VerifyPeer(context.Context, *net.UnixConn, string) error { return nil }

func newSocketClient(t *testing.T, helper *socketHelper) *Client {
	t.Helper()
	return NewClient(helperclient.Options{
		Launcher:  socketLauncher{socket: helper.socket},
		Verifier:  socketVerifier{},
		Connector: nil,
	})
}

// TestClientWithoutVerifierRefusesBeforeTheSocket keeps the refusal that the
// shared transport owes every domain. A Drive client built with a launcher and
// no verifier has no production transport, because the identity check runs
// before the token is written: the call fails with not_darwin, and no byte
// reaches the socket.
func TestClientWithoutVerifierRefusesBeforeTheSocket(t *testing.T) {
	helper := newSocketHelper(t, itemReply(t, "/a.txt", 1))
	client := NewClient(helperclient.Options{Launcher: socketLauncher{socket: helper.socket}})
	_, err := client.Status(context.Background())
	typed := AsError(err)
	if typed == nil || typed.Reason != ReasonNotDarwin {
		t.Fatalf("error = %v, want unavailable not_darwin", err)
	}
	if helper.count() != 0 {
		t.Fatalf("requests = %d, want 0", helper.count())
	}
}

func itemReply(t *testing.T, path string, size int) []byte {
	t.Helper()
	payload, err := json.Marshal(ItemResult{Item: Item{
		Path: path, Name: nameOf(path), Kind: "file", Size: int64Ptr(int64(size)),
		DownloadState: "current",
	}})
	if err != nil {
		t.Fatalf("marshal item: %v", err)
	}
	line, err := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": true, "result": json.RawMessage(payload)})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return append(line, '\n')
}

func int64Ptr(value int64) *int64 { return &value }

// TestWriteFileThroughTheSocketAtTheAdvertisedBound sends the whole advertised
// text range over the real socket framing. The helper request line holds the
// content after JSON escaping, so a write of MaxWriteBytes leaves the client.
func TestWriteFileThroughTheSocketAtTheAdvertisedBound(t *testing.T) {
	helper := newSocketHelper(t, itemReply(t, "/big.txt", MaxWriteBytes))
	client := newSocketClient(t, helper)
	cases := map[string]string{
		"70 KiB":     strings.Repeat("x", 70<<10),
		"200 KiB":    strings.Repeat("x", 200<<10),
		"maximum":    strings.Repeat("x", MaxWriteBytes),
		"escaped":    strings.Repeat("\x01", MaxWriteBytes),
		"quotes":     strings.Repeat(`"`, MaxWriteBytes),
		"multibyte":  strings.Repeat("\u00e9", MaxWriteBytes/2),
		"linefeeds":  strings.Repeat("\n", MaxWriteBytes),
		"mixed text": strings.Repeat("abc\u0002Hello\n", MaxWriteBytes/10),
	}
	for label, content := range cases {
		t.Run(label, func(t *testing.T) {
			before := helper.count()
			item, err := client.WriteFile(context.Background(), WriteArgs{Path: "/big.txt", Content: content})
			if err != nil {
				t.Fatalf("write %d bytes of %s: %v", len(content), label, err)
			}
			if item.Path != "/big.txt" {
				t.Fatalf("item = %+v", item)
			}
			if helper.count() != before+1 {
				t.Fatalf("requests = %d, want %d", helper.count(), before+1)
			}
			line := helper.lastLine()
			var request struct {
				Op   string    `json:"op"`
				Args WriteArgs `json:"args"`
			}
			if err := json.Unmarshal([]byte(line), &request); err != nil {
				t.Fatalf("decode request line: %v", err)
			}
			if request.Op != OpWriteFile || request.Args.Content != content {
				t.Fatalf("the helper received %d bytes of content, want %d", len(request.Args.Content), len(content))
			}
			// The escaping of the worst case is six bytes per content byte,
			// so the line is what the frame must hold.
			if len(line) > helperclient.MaxRequestBytes {
				t.Fatalf("request line = %d bytes, above the %d byte frame", len(line), helperclient.MaxRequestBytes)
			}
		})
	}
}

// TestWriteFileRefusesOneByteOverTheBoundOverTheSocket proves the refusal
// happens before any byte reaches the helper.
func TestWriteFileRefusesOneByteOverTheBoundOverTheSocket(t *testing.T) {
	helper := newSocketHelper(t, itemReply(t, "/big.txt", 1))
	client := newSocketClient(t, helper)
	_, err := client.WriteFile(context.Background(), WriteArgs{
		Path: "/big.txt", Content: strings.Repeat("x", MaxWriteBytes+1),
	})
	typed := helperclient.AsError(err)
	if typed == nil || typed.Code != helperclient.CodeValidation {
		t.Fatalf("error = %v, want validation", err)
	}
	if helper.count() != 0 {
		t.Fatalf("requests = %d, want 0", helper.count())
	}
}

// TestRequestFrameHoldsTheWorstCaseWrite pins the frame to the escaping of the
// largest accepted write, so a later change to either bound fails here.
func TestRequestFrameHoldsTheWorstCaseWrite(t *testing.T) {
	worstCase := MaxWriteBytes * 6
	if worstCase+4096 > helperclient.MaxRequestBytes {
		t.Fatalf("a worst-case write needs %d bytes, above the %d byte frame",
			worstCase+4096, helperclient.MaxRequestBytes)
	}
}
