package mcptools

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// writeOutputSchemaTools are the write tools of Calendar, Contacts, and Mail
// and validate_event. Each one declares an output schema, so a caller reads the
// new UID, ETag, or moved UID from structuredContent instead of free text.
var writeOutputSchemaTools = []string{
	"create_calendar", "update_calendar", "delete_calendar",
	"validate_event", "create_event", "update_event", "delete_event",
	"create_contact", "update_contact", "delete_contact",
	"set_message_flags", "move_message", "trash_message",
	"send_message", "reply_message", "stage_attachment", "create_draft",
}

// allWritesPlan grants Calendar, Contacts, and Mail with every permission.
func allWritesPlan() CapabilityPlan {
	return NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
		CalendarCollections: true, CalendarCollectionsDelete: true,
		ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true,
	})
}

// TestEveryWriteProfileToolDeclaresOutputSchema lists the tools of the profile
// with Calendar, Contacts, and Mail and every write permission. Each tool must
// declare an object output schema with properties.
func TestEveryWriteProfileToolDeclaresOutputSchema(t *testing.T) {
	f := newContractRuntime(t, contractProfile{plan: allWritesPlan()})
	if len(f.tools) != 42 {
		t.Fatalf("profile lists %d tools, want 42", len(f.tools))
	}
	for _, name := range writeOutputSchemaTools {
		if _, ok := f.tools[name]; !ok {
			t.Errorf("profile does not list %s", name)
		}
	}
	var missing []string
	for name, tool := range f.tools {
		wire := contractWireTool(t, tool)
		output, declared := wire["outputSchema"].(map[string]any)
		if !declared || output["type"] != "object" || len(output["properties"].(map[string]any)) == 0 {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("%d tools declare no output schema: %v", len(missing), missing)
	}
}

// writeSchemaValidate checks that a successful result carries structured
// content that validates against the tools/list schema, and that the text
// copy holds the same JSON.
func writeSchemaValidate(t *testing.T, tool mcp.Tool, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	if result.IsError {
		t.Fatalf("%s failed: %s", tool.Name, resultText(t, result))
	}
	output, declared := contractWireTool(t, tool)["outputSchema"]
	if !declared {
		t.Fatalf("%s declares no output schema", tool.Name)
	}
	if result.StructuredContent == nil {
		t.Fatalf("%s returned no structured content", tool.Name)
	}
	encoded := contractReplayJSON(t, result.StructuredContent)
	value, err := jsonschema.UnmarshalJSON(bytes.NewBufferString(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if err := contractCompileSchema(t, output).Validate(value); err != nil {
		t.Fatalf("%s structured content %s violates its output schema: %v", tool.Name, encoded, err)
	}
	var text, structured map[string]any
	if err := json.Unmarshal([]byte(resultText(t, result)), &text); err != nil {
		t.Fatalf("%s text copy is not JSON: %v", tool.Name, err)
	}
	if err := json.Unmarshal([]byte(encoded), &structured); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(text, structured) {
		t.Fatalf("%s text %v differs from structured content %v", tool.Name, text, structured)
	}
	return structured
}

// TestWriteToolResultsValidateAgainstOutputSchema dispatches each write tool
// through the real services and the synthetic backends, on success and for
// each refusal that the tool returns as a result, and validates the result
// against the schema of tools/list.
func TestWriteToolResultsValidateAgainstOutputSchema(t *testing.T) {
	type step struct {
		tool  string
		extra map[string]any
		check func(t *testing.T, payload map[string]any)
	}
	field := func(name string, want any) func(*testing.T, map[string]any) {
		return func(t *testing.T, payload map[string]any) {
			t.Helper()
			if !reflect.DeepEqual(payload[name], want) {
				t.Fatalf("%s = %v, want %v in %v", name, payload[name], want, payload)
			}
		}
	}
	cases := map[string][]step{
		"create_calendar":         {{tool: "create_calendar", check: field("success", true)}},
		"update_calendar":         {{tool: "update_calendar", check: field("success", true)}},
		"delete_calendar dry run": {{tool: "delete_calendar", extra: map[string]any{"dry_run": true, "delete_events": true}, check: field("dryRun", true)}},
		"delete_calendar":         {{tool: "delete_calendar", extra: map[string]any{"delete_events": true}, check: field("deleted", true)}},
		"validate_event":          {{tool: "validate_event", check: field("ok", true)}},
		"validate_event refusal": {{tool: "validate_event", extra: map[string]any{"start": "2026-07-01T11:00:00Z", "end": "2026-07-01T10:00:00Z"}, check: func(t *testing.T, payload map[string]any) {
			if payload["ok"] != false || len(payload["errors"].([]any)) == 0 {
				t.Fatalf("refusal lost: %v", payload)
			}
		}}},
		"create_event":           {{tool: "create_event", check: field("success", true)}},
		"update_event":           {{tool: "update_event", check: field("success", true)}},
		"update_event replay":    {{tool: "update_event", extra: map[string]any{"idempotency_key": "replay-key"}}, {tool: "update_event", extra: map[string]any{"idempotency_key": "replay-key"}, check: field("success", true)}},
		"delete_event dry run":   {{tool: "delete_event", extra: map[string]any{"dry_run": true}, check: field("dryRun", true)}},
		"delete_event":           {{tool: "delete_event", check: field("success", true)}},
		"create_contact":         {{tool: "create_contact", extra: map[string]any{"client_uid": "created"}, check: field("uid", "created")}},
		"update_contact":         {{tool: "update_contact", check: field("uid", "contact")}},
		"update_contact replay":  {{tool: "update_contact", extra: map[string]any{"idempotency_key": "replay-key"}}, {tool: "update_contact", extra: map[string]any{"idempotency_key": "replay-key"}, check: field("uid", "contact")}},
		"delete_contact dry run": {{tool: "delete_contact", extra: map[string]any{"dry_run": true}, check: field("dryRun", true)}},
		"delete_contact":         {{tool: "delete_contact", check: field("uid", "contact")}},
		"set_message_flags":      {{tool: "set_message_flags", check: field("uid", float64(2))}},
		"move_message":           {{tool: "move_message", check: field("destination", "Archive")}},
		"trash_message":          {{tool: "trash_message", check: field("destination", "Trash")}},
		"send_message":           {{tool: "send_message", check: field("status", "accepted")}},
		"reply_message":          {{tool: "reply_message", check: field("status", "accepted")}},
		"stage_attachment":       {{tool: "stage_attachment", check: field("size", float64(5))}},
		"create_draft":           {{tool: "create_draft", check: field("mailbox", "Drafts")}},
		"create_draft staged":    {{tool: "stage_attachment"}, {tool: "create_draft", extra: map[string]any{"staged": "$handle"}, check: field("mailbox", "Drafts")}},
	}
	covered := map[string]bool{}
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			f := newContractRuntime(t, contractProfile{plan: allWritesPlan()}, func(f *contractRuntime) {
				// A second calendar lets delete_calendar pass its last
				// calendar guard, and a Drafts mailbox lets create_draft
				// append.
				f.calendar.extraCollections = []string{"/cal/other/"}
				f.mail.drafts = true
			})
			handle := ""
			for _, s := range cases[name] {
				tool, ok := f.tools[s.tool]
				if !ok {
					t.Fatalf("%s is not listed", s.tool)
				}
				args := f.arguments(s.tool, "")
				for key, value := range s.extra {
					if value == "$handle" {
						value = []any{handle}
					}
					args[key] = value
				}
				payload := writeSchemaValidate(t, tool, f.call(t, s.tool, args))
				if s.tool == "stage_attachment" {
					handle, _ = payload["handle"].(string)
				}
				if s.check != nil {
					s.check(t, payload)
				}
			}
		})
		for _, s := range cases[name] {
			covered[s.tool] = true
		}
	}
	for _, tool := range writeOutputSchemaTools {
		if !covered[tool] {
			t.Errorf("%s has no dispatch case", tool)
		}
	}
}
