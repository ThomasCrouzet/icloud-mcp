package main

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

type timeoutContacts struct{ contacts.Service }
type timeoutMail struct{ maildomain.Service }

// GetAttachment, StageAttachment, and CreateDraft keep the Mail fake a valid
// attachment service, so a plan with the draft tokens registers.
func (timeoutMail) GetAttachment(context.Context, maildomain.GetAttachmentInput) (maildomain.AttachmentResult, error) {
	return maildomain.AttachmentResult{}, nil
}

func (timeoutMail) StageAttachment(context.Context, maildomain.StageInput) (maildomain.StageResult, error) {
	return maildomain.StageResult{}, nil
}

func (timeoutMail) CreateDraft(context.Context, maildomain.DraftInput) (maildomain.DraftResult, error) {
	return maildomain.DraftResult{}, nil
}

type timeoutReminders struct{ mcptools.RemindersService }
type timeoutDrive struct{ mcptools.DriveService }
type timeoutPhotos struct{ mcptools.PhotosService }
type timeoutMaps struct{ mcptools.MapsService }

func timeoutMailCapabilities() config.CapabilitySet {
	return config.CapabilitySet{MailRead: true, MailSend: true}
}

func timeoutProtocolClient(t *testing.T, s *server.MCPServer) *client.Client {
	t.Helper()
	c, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "timeout-protocol", Version: "test"}
	if _, err := c.Initialize(t.Context(), init); err != nil {
		t.Fatal(err)
	}
	return c
}

func timeoutPayload(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res == nil || len(res.Content) != 1 {
		t.Fatalf("missing result: %+v", res)
	}
	text, ok := mcp.AsTextContent(res.Content[0])
	if !ok {
		t.Fatalf("non-text result: %+v", res)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(text.Text), &payload); err != nil {
		t.Fatal(err)
	}
	t.Logf("mcp_result=%s isError=%v", text.Text, res.IsError)
	return payload
}

// TestToolEffectDeadlineCapIsTheDocumentedBound pins the hard cap that the
// timeout middleware enforces for an effect that the user confirmed. It is the
// tool deadline plus the confirmation bound, and docs/security.md,
// docs/agent-hosts.md, and docs/error-codes.md state that number, so a change
// here must change them in the same commit.
func TestToolEffectDeadlineCapIsTheDocumentedBound(t *testing.T) {
	if toolEffectDeadlineCap != 45*time.Second {
		t.Fatalf("toolEffectDeadlineCap = %v, want the documented 45 seconds", toolEffectDeadlineCap)
	}
	if want := toolTimeout + mcptools.DefaultConfirmTimeout; toolEffectDeadlineCap != want {
		t.Fatalf("toolEffectDeadlineCap = %v, want the tool deadline plus the confirmation bound %v", toolEffectDeadlineCap, want)
	}
}

// TestEffectWaitBoundStopsAtTheCap pins the arithmetic that keeps a confirmed
// call inside the documented bound: the grace after the moved deadline, and
// never past the cap measured from the start of the call.
func TestEffectWaitBoundStopsAtTheCap(t *testing.T) {
	start := time.Now()
	cases := []struct {
		name   string
		now    time.Duration
		effect time.Duration
		want   time.Duration
	}{
		{
			name:   "grace-after-the-moved-deadline",
			now:    25 * time.Second,
			effect: 40 * time.Second,
			want:   17 * time.Second,
		},
		{
			name:   "clamped-by-the-cap",
			now:    44 * time.Second,
			effect: 60 * time.Second,
			want:   time.Second,
		},
		{
			name:   "past-the-cap",
			now:    46 * time.Second,
			effect: 60 * time.Second,
			want:   0,
		},
		{
			name:   "moved-deadline-already-past",
			now:    27 * time.Second,
			effect: 20 * time.Second,
			want:   0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := effectWaitBound(start, start.Add(tc.now), start.Add(tc.effect), toolTimeoutGrace)
			if got != tc.want {
				t.Fatalf("wait = %v, want %v", got, tc.want)
			}
			if got > 0 {
				if bound := start.Add(tc.now).Add(got); bound.After(start.Add(toolEffectDeadlineCap)) {
					t.Fatalf("wait ends at %v, past the cap", bound)
				}
			}
		})
	}
}

// Registration and read-only annotations are independent of the runtime classifier.
// No second list of effectful tool names can silently omit a new tool here.
func TestProtocolTimeoutRegisteredManifest(t *testing.T) {
	plans := map[string]mcptools.CapabilityPlan{
		"legacy-all": testCapabilityPlan(false, true, true, true, true),
		"read-only":  testCapabilityPlan(true, true, true, true, true),
		// Every token, including the helper domains, so the manifest holds every
		// tool this process can register.
		"permissions-max": mcptools.NewCapabilityPlanFromConfig(false, config.CapabilitySet{
			CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
			CalendarCollections: true, CalendarCollectionsDelete: true,
			ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
			MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
			MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
			MailMailboxesWrite: true, MailMailboxesDelete: true,
			RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
			RemindersLists: true, RemindersListsDelete: true,
			DriveRead: true, DriveWrite: true, DriveDelete: true,
			PhotosRead: true, PhotosWrite: true,
			MapsRead: true,
		}),
		"send-only": mcptools.NewCapabilityPlanFromConfig(false, config.CapabilitySet{
			MailSend: true,
		}),
		"delete-only": mcptools.NewCapabilityPlanFromConfig(false, config.CapabilitySet{
			CalendarDelete: true, ContactsDelete: true, MailTrash: true,
		}),
	}
	for name, plan := range plans {
		t.Run(name, func(t *testing.T) {
			red := security.NewRedactor("synthetic-timeout-secret")
			s := newMCPServer(red, plan)
			mcptools.RegisterUnified(s, mcptools.Deps{
				Service: &icloud.MockService{}, ContactsService: &timeoutContacts{}, MailService: &timeoutMail{},
				RemindersService: &timeoutReminders{}, DriveService: &timeoutDrive{}, PhotosService: &timeoutPhotos{}, MapsService: &timeoutMaps{},
				Audit: security.NewAuditLogger(io.Discard), Redactor: red,
			}, plan)
			c := timeoutProtocolClient(t, s)
			listed, err := c.ListTools(t.Context(), mcp.ListToolsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if len(listed.Tools) != plan.ToolCount() {
				t.Fatalf("manifest size = %d, want %d", len(listed.Tools), plan.ToolCount())
			}
			for _, tool := range listed.Tools {
				t.Run(tool.Name, func(t *testing.T) {
					if tool.Annotations.ReadOnlyHint == nil {
						t.Fatal("registered tool has no read-only classification")
					}
					mutation := !*tool.Annotations.ReadOnlyHint
					// The synthetic post-dispatch timeout is the result a tool
					// gets when its handler did not answer before the deadline.
					payload := timeoutPayload(t, toolTimeoutResult(tool.Name))
					hint, _ := payload["reconciliation"].(string)
					if payload["code"] != "timeout" || payload["retryable"] != false || (hint != "") != mutation {
						t.Errorf("registered mutation=%v has incorrect timeout classification: %v", mutation, payload)
					}
					if isMutationToolName(tool.Name) != mutation {
						t.Errorf("runtime classification disagrees with registered %s", tool.Name)
					}
					if tool.Name == "send_message" || tool.Name == "reply_message" {
						assertMailTimeoutHint(t, payload)
					}
				})
			}
		})
	}
	if isMutationToolName("") || isMutationToolName("unregistered_tool") {
		t.Fatal("unknown tool classified as mutation")
	}
}
