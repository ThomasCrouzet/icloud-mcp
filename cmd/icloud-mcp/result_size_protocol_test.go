package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// resultMail returns a message body of the requested size and a maximum-size
// attachment without a network connection.
type resultMail struct {
	maildomain.Service
	bodyBytes int
}

func (m resultMail) GetMessage(context.Context, maildomain.GetMessageInput) (maildomain.Message, error) {
	return maildomain.Message{
		MessageSummary: maildomain.MessageSummary{Mailbox: "INBOX", UIDValidity: 7, UID: 3, Subject: "large body"},
		Body:           strings.Repeat("b", m.bodyBytes),
		BodySource:     "text",
	}, nil
}

func (resultMail) GetAttachment(context.Context, maildomain.GetAttachmentInput) (maildomain.AttachmentResult, error) {
	return maildomain.AttachmentResult{
		Mailbox: "INBOX", UIDValidity: 7, UID: 3, PartID: "2",
		Filename: "photo.jpg", ContentType: "image/jpeg", Size: 600 << 10,
		SHA256:   strings.Repeat("a", 64),
		Delivery: maildomain.DeliveryImage, Data: make([]byte, 600<<10), DataMIME: "image/jpeg",
	}, nil
}

func (resultMail) StageAttachment(context.Context, maildomain.StageInput) (maildomain.StageResult, error) {
	return maildomain.StageResult{}, nil
}

func (resultMail) CreateDraft(context.Context, maildomain.DraftInput) (maildomain.DraftResult, error) {
	return maildomain.DraftResult{}, nil
}

// resultContacts returns a contact whose inline photo is the largest one the
// Contacts service can report.
type resultContacts struct{ contacts.Service }

func (resultContacts) GetContactWithPhoto(context.Context, string, string) (*contacts.Contact, *contacts.PhotoImage, error) {
	return &contacts.Contact{Version: "3.0", HasPhoto: true}, &contacts.PhotoImage{
		MIMEType: "image/jpeg",
		Data:     make([]byte, contacts.MaxPhotoBytes),
	}, nil
}

// resultPeer drives the production stdio writer with raw JSON-RPC frames and
// keeps every response line, however large, for inspection.
type resultPeer struct {
	t      *testing.T
	stdin  *io.PipeWriter
	stdout *bufio.Reader
	nextID int
}

func newResultPeer(t *testing.T, bodyBytes int) *resultPeer {
	t.Helper()
	red := security.NewRedactor("synthetic-result-size-secret")
	plan := mcptools.NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		CalendarRead: true, ContactsRead: true,
		MailRead: true, MailAttachmentsRead: true,
	})
	s := newMCPServer(red, plan)
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:         &icloud.MockService{},
		ContactsService: &resultContacts{},
		MailService:     &resultMail{bodyBytes: bodyBytes},
		Audit:           security.NewAuditLogger(io.Discard),
		Redactor:        red,
		DefaultLocation: time.UTC,
	}, plan)

	stdinReader, stdinWriter := io.Pipe()
	stdoutReader, stdoutWriter := io.Pipe()
	go func() {
		_ = serveBoundedStdio(s, stdinReader, stdoutWriter, log.New(io.Discard, "", 0), red)
		_ = stdoutWriter.Close()
	}()
	t.Cleanup(func() {
		_ = stdinWriter.Close()
		_ = stdoutReader.Close()
	})
	return &resultPeer{t: t, stdin: stdinWriter, stdout: bufio.NewReaderSize(stdoutReader, 4<<20)}
}

func (p *resultPeer) write(message map[string]any) {
	p.t.Helper()
	encoded, err := json.Marshal(message)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.stdin.Write(append(encoded, '\n')); err != nil {
		p.t.Fatalf("write %v: %v", message["method"], err)
	}
}

// call sends one tools/call frame and returns the response frame and its
// decoded result object.
func (p *resultPeer) call(name string, arguments map[string]any) ([]byte, map[string]any) {
	p.t.Helper()
	p.nextID++
	p.write(map[string]any{"jsonrpc": "2.0", "id": p.nextID, "method": "tools/call", "params": map[string]any{
		"name": name, "arguments": arguments, "_meta": resultProtocolMeta(),
	}})
	frame, err := p.stdout.ReadBytes('\n')
	if err != nil {
		p.t.Fatalf("read %s response: %v", name, err)
	}
	var response struct {
		ID     int             `json:"id"`
		Error  json.RawMessage `json:"error"`
		Result map[string]any  `json:"result"`
	}
	if err := json.Unmarshal(frame, &response); err != nil {
		p.t.Fatalf("decode %s response: %v", name, err)
	}
	if response.ID != p.nextID {
		p.t.Fatalf("%s response id = %d, want %d", name, response.ID, p.nextID)
	}
	if len(response.Error) > 0 && string(response.Error) != "null" {
		p.t.Fatalf("%s returned a protocol error frame of %d bytes: %s", name, len(frame), response.Error)
	}
	return frame, response.Result
}

func resultProtocolMeta() map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "result-size", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
	}
}

// imageBytes returns the decoded length of the image content item, or -1 when
// the result carries no image.
func imageBytes(t *testing.T, result map[string]any) int {
	t.Helper()
	items, ok := result["content"].([]any)
	if !ok {
		t.Fatalf("result content = %v", result["content"])
	}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok || object["type"] != "image" {
			continue
		}
		data, _ := object["data"].(string)
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			t.Fatalf("image content is not base64: %v", err)
		}
		return len(decoded)
	}
	return -1
}

func assertDelivered(t *testing.T, tool string, frame []byte, result map[string]any) {
	t.Helper()
	if result["isError"] == true {
		t.Fatalf("%s was refused instead of delivered: %s", tool, frame)
	}
	if len(frame) > maxStdioFrameBytes {
		t.Fatalf("%s frame length = %d, above the %d byte stdio limit", tool, len(frame), maxStdioFrameBytes)
	}
	if strings.Contains(string(frame), "exceeded its safe byte limit") {
		t.Fatalf("%s frame was replaced by a transport error: %s", tool, frame[:200])
	}
}

// TestStdioDeliversBoundedResults proves that the largest documented result of
// get_message, get_attachment, and a get_contact photo passes the bounded stdio
// writer unchanged.
func TestStdioDeliversBoundedResults(t *testing.T) {
	t.Run("mail-body", func(t *testing.T) {
		peer := newResultPeer(t, 146<<10)
		frame, result := peer.call("get_message", map[string]any{
			"mailbox": "INBOX", "uid_validity": 7, "uid": 3, "max_body_bytes": 200 << 10,
		})
		assertDelivered(t, "get_message", frame, result)
		if len(frame) < 146<<10 {
			t.Fatalf("get_message frame length = %d, want the 146 KiB body on the wire", len(frame))
		}
		if !strings.Contains(string(frame), strings.Repeat("b", 64)) {
			t.Fatal("get_message frame does not carry the message body")
		}
	})

	t.Run("maximum-attachment", func(t *testing.T) {
		peer := newResultPeer(t, 146<<10)
		frame, result := peer.call("get_attachment", map[string]any{
			"mailbox": "INBOX", "uid_validity": 7, "uid": 3, "part_id": "2",
		})
		assertDelivered(t, "get_attachment", frame, result)
		if got := imageBytes(t, result); got != 600<<10 {
			t.Fatalf("attachment image length = %d, want %d", got, 600<<10)
		}
		if len(frame) <= 600<<10 {
			t.Fatalf("get_attachment frame length = %d, want the encoded image on the wire", len(frame))
		}
	})

	t.Run("oversized-result", func(t *testing.T) {
		peer := newResultPeer(t, 300<<10)
		frame, result := peer.call("get_message", map[string]any{
			"mailbox": "INBOX", "uid_validity": 7, "uid": 3,
		})
		if len(frame) > maxMCPResultFrameBytes {
			t.Fatalf("oversized result frame length = %d, want a bounded tool error", len(frame))
		}
		if result["isError"] != true {
			t.Fatalf("oversized result is not a tool error: %s", frame)
		}
		items, ok := result["content"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("oversized result content = %v", result["content"])
		}
		text, _ := items[0].(map[string]any)
		payload, _ := text["text"].(string)
		if !strings.Contains(payload, `"code":"payload_too_large"`) || !strings.Contains(payload, "cursor") {
			t.Fatalf("oversized result does not name payload_too_large and the narrowing hint: %s", payload)
		}
	})

	t.Run("maximum-contact-photo", func(t *testing.T) {
		peer := newResultPeer(t, 146<<10)
		frame, result := peer.call("get_contact", map[string]any{
			"address_book": "book-AAAAAAAAAAAAAAAAAAAAAA", "uid": "contact-1", "include_photo": true,
		})
		assertDelivered(t, "get_contact", frame, result)
		if got := imageBytes(t, result); got != contacts.MaxPhotoBytes {
			t.Fatalf("contact photo length = %d, want %d", got, contacts.MaxPhotoBytes)
		}
	})
}
