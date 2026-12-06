package mcptools

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// promptProfile is one effective configuration of the prompt tests.
type promptProfile struct {
	name string
	plan CapabilityPlan
}

// promptProfiles covers every domain that carries a prompt, and the
// combinations that leave a prompt out.
func promptProfiles() []promptProfile {
	return []promptProfile{
		{name: "calendar-read-only", plan: NewCapabilityPlan(true, false, false, false, false)},
		{name: "calendar-write", plan: NewCapabilityPlan(false, false, false, false, false)},
		{name: "contacts-only", plan: NewCapabilityPlan(true, true, false, false, false)},
		{name: "mail-only", plan: NewCapabilityPlanFromConfig(true, config.CapabilitySet{MailRead: true})},
		{name: "reminders-only", plan: NewCapabilityPlanFromConfig(false, config.CapabilitySet{RemindersRead: true})},
		{name: "reminders-write-only", plan: NewCapabilityPlanFromConfig(false, config.CapabilitySet{RemindersWrite: true})},
		{name: "every-domain", plan: NewCapabilityPlanFromConfig(false, config.CapabilitySet{
			CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
			ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
			MailRead: true, MailMutate: true, MailTrash: true, MailSend: true,
			RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
		})},
		{name: "no-read-domain", plan: NewCapabilityPlanFromConfig(true, config.CapabilitySet{})},
	}
}

// promptServer builds a server that has prompts only, without any tool.
func promptServer(t *testing.T, plan CapabilityPlan) *server.MCPServer {
	t.Helper()
	s := server.NewMCPServer("icloud-mcp", "prompt-test")
	registerPrompts(s, plan)
	return s
}

// promptMessage sends one JSON-RPC message and returns the decoded response.
func promptMessage(t *testing.T, s *server.MCPServer, message string) map[string]any {
	t.Helper()
	response := s.HandleMessage(context.Background(), []byte(message))
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	decoded := map[string]any{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode response: %v (%s)", err, encoded)
	}
	return decoded
}

// promptListNames returns the prompt names of one prompts/list response, or the
// JSON-RPC error code when the server publishes no prompt at all.
func promptListNames(t *testing.T, s *server.MCPServer) ([]string, int, string) {
	t.Helper()
	response := promptMessage(t, s, `{"jsonrpc":"2.0","id":1,"method":"prompts/list","params":{}}`)
	if failure, ok := response["error"].(map[string]any); ok {
		code, _ := failure["code"].(float64)
		message, _ := failure["message"].(string)
		return nil, int(code), message
	}
	result, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("prompts/list failed: %v", response)
	}
	entries, ok := result["prompts"].([]any)
	if !ok {
		t.Fatalf("prompts/list has no prompt array: %v", result)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		prompt, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("prompt entry is not an object: %v", entry)
		}
		name, _ := prompt["name"].(string)
		names = append(names, name)
	}
	slices.Sort(names)
	return names, 0, ""
}

// promptGet sends one prompts/get request and returns the message text, or the
// JSON-RPC error code and message.
func promptGet(t *testing.T, s *server.MCPServer, name string, arguments map[string]string) (string, int, string) {
	t.Helper()
	request := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "prompts/get",
		"params":  map[string]any{"name": name, "arguments": arguments},
	}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	response := promptMessage(t, s, string(payload))
	if failure, ok := response["error"].(map[string]any); ok {
		code, _ := failure["code"].(float64)
		message, _ := failure["message"].(string)
		return "", int(code), message
	}
	result, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("prompts/get returned no result and no error: %v", response)
	}
	messages, ok := result["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("prompts/get must return exactly one message: %v", result)
	}
	message, ok := messages[0].(map[string]any)
	if !ok {
		t.Fatalf("prompt message is not an object: %v", messages[0])
	}
	if role, _ := message["role"].(string); role != "user" {
		t.Fatalf("prompt message role = %q, want user", role)
	}
	content, ok := message["content"].(map[string]any)
	if !ok {
		t.Fatalf("prompt message content is not an object: %v", message)
	}
	if kind, _ := content["type"].(string); kind != "text" {
		t.Fatalf("prompt content type = %q, want text", kind)
	}
	text, _ := content["text"].(string)
	if text == "" {
		t.Fatal("prompt message text is empty")
	}
	return text, 0, ""
}

// TestPromptListFollowsCapabilityPlan checks the published prompt set against the
// plan, and that the server announces the prompt capability only when it
// publishes at least one prompt.
func TestPromptListFollowsCapabilityPlan(t *testing.T) {
	for _, profile := range promptProfiles() {
		t.Run(profile.name, func(t *testing.T) {
			s := promptServer(t, profile.plan)
			want := profile.plan.RegisteredPrompts()
			got, code, message := promptListNames(t, s)
			if len(want) == 0 {
				// A server without a prompt publishes no prompt capability,
				// so prompts/list answers with the protocol method error.
				if code != -32601 {
					t.Fatalf("prompts/list on an empty surface = %d %s, want -32601", code, message)
				}
			} else if !slices.Equal(got, want) {
				t.Fatalf("prompts/list = %v, want %v", got, want)
			}
			listed := make([]string, 0, len(s.ListPrompts()))
			for name := range s.ListPrompts() {
				listed = append(listed, name)
			}
			slices.Sort(listed)
			if !slices.Equal(listed, want) {
				t.Fatalf("server prompt registry = %v, want %v", listed, want)
			}
			initialize := promptMessage(t, s, `{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"prompt-test","version":"0"}}}`)
			result, _ := initialize["result"].(map[string]any)
			capabilities, _ := result["capabilities"].(map[string]any)
			_, announced := capabilities["prompts"]
			if announced != (len(want) > 0) {
				t.Fatalf("prompt capability announced = %v with %d prompts", announced, len(want))
			}
		})
	}
}

// TestPromptManifestMatchesRegistration sweeps every read-domain combination, so
// a prompt gate that drifts from its own tools fails here.
func TestPromptManifestMatchesRegistration(t *testing.T) {
	specs := promptSpecs()
	for _, calendarRead := range []bool{false, true} {
		for _, contactsRead := range []bool{false, true} {
			for _, mailRead := range []bool{false, true} {
				for _, remindersRead := range []bool{false, true} {
					for _, remindersWrite := range []bool{false, true} {
						for _, readOnly := range []bool{false, true} {
							plan := NewCapabilityPlanFromConfig(readOnly, config.CapabilitySet{
								CalendarRead: calendarRead, CalendarWrite: calendarRead,
								ContactsRead: contactsRead, ContactsWrite: contactsRead,
								MailRead: mailRead, MailMutate: mailRead, MailSend: mailRead,
								RemindersRead: remindersRead, RemindersWrite: remindersWrite,
							})
							s := server.NewMCPServer("icloud-mcp", "prompt-test")
							registered := registerPrompts(s, plan)
							slices.Sort(registered)
							want := plan.RegisteredPrompts()
							if !slices.Equal(registered, want) {
								t.Fatalf("calendar=%v contacts=%v mail=%v remindersRead=%v remindersWrite=%v readOnly=%v: registered %v, want %v",
									calendarRead, contactsRead, mailRead, remindersRead, remindersWrite, readOnly, registered, want)
							}
							for _, spec := range specs {
								listed := slices.Contains(registered, spec.name)
								if listed != spec.available(plan) {
									t.Fatalf("prompt %s listed = %v, want %v", spec.name, listed, spec.available(plan))
								}
								// A read recipe needs a read tool. A recipe with
								// an effect step can run with effect tools only.
								if listed && !readsOnly(plan) && !spec.effects {
									t.Fatalf("prompt %s published by a plan with no read tool", spec.name)
								}
							}
						}
					}
				}
			}
		}
	}
}

// readsOnly reports whether the plan registers at least one read-only tool.
func readsOnly(plan CapabilityPlan) bool {
	readOnly := NewCapabilityPlanFromConfig(true, config.CapabilitySet{
		CalendarRead: true, CalendarCollections: true,
		ContactsRead: true, MailRead: true, MailAttachmentsRead: true, MailDrafts: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true, RemindersRead: true,
	}).RegisteredTools()
	for _, name := range plan.RegisteredTools() {
		if name != "icloud_capabilities" && slices.Contains(readOnly, name) {
			return true
		}
	}
	return false
}

// TestPromptArgumentsAreBounded checks the accepted and refused argument forms of
// every shipped prompt, and that a refusal is a JSON-RPC invalid-params error.
func TestPromptArgumentsAreBounded(t *testing.T) {
	plan := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true,
		MailRead: true, RemindersRead: true, RemindersWrite: true,
	})
	s := promptServer(t, plan)
	cases := []struct {
		name      string
		arguments map[string]string
		want      string
	}{
		{name: promptDailyBrief, arguments: nil},
		{name: promptDailyBrief, arguments: map[string]string{"date": "2026-01-31"}, want: "2026-01-31"},
		{name: promptDailyBrief, arguments: map[string]string{"date": ""}},
		{name: promptDailyBrief, arguments: map[string]string{"date": " 2026-01-31 "}, want: "2026-01-31"},
		{name: promptPlanWeek, arguments: nil},
		{name: promptPlanWeek, arguments: map[string]string{"start_date": "2026-02-01", "days": "14"}, want: "14 days from 2026-02-01"},
		{name: promptPlanWeek, arguments: map[string]string{"days": "1"}, want: "next 1 days"},
		{name: promptTriageInbox, arguments: nil},
		{name: promptTriageInbox, arguments: map[string]string{"since": "2026-03-04", "limit": "50"}, want: "2026-03-04"},
		{name: promptTriageInbox, arguments: map[string]string{"limit": "1"}, want: "`limit` 1."},
		{name: promptScheduleMeeting, arguments: nil},
		{name: promptScheduleMeeting, arguments: map[string]string{"date": "2026-02-10"}, want: "Show the draft as `create_event` fields"},
		{name: promptScheduleMeeting, arguments: map[string]string{"duration_minutes": "45"}, want: "`duration_minutes` 45,"},
		{name: promptCaptureTask, arguments: nil, want: "set `notify_at_due` to true"},
		{name: promptCaptureTask, arguments: map[string]string{"due": "2026-02-10"}, want: "due on 2026-02-10"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name+"/"+testCase.want+strings.Join(sortedKeys(testCase.arguments), "-"), func(t *testing.T) {
			text, code, message := promptGet(t, s, testCase.name, testCase.arguments)
			if code != 0 {
				t.Fatalf("valid call refused: %d %s", code, message)
			}
			if testCase.want != "" && !strings.Contains(text, testCase.want) {
				t.Fatalf("prompt text omits %q: %s", testCase.want, text)
			}
		})
	}

	refused := []struct {
		name      string
		arguments map[string]string
		want      string
	}{
		{name: promptDailyBrief, arguments: map[string]string{"date": "31/01/2026"}, want: "YYYY-MM-DD"},
		{name: promptDailyBrief, arguments: map[string]string{"date": "2026-02-30"}, want: "YYYY-MM-DD"},
		{name: promptDailyBrief, arguments: map[string]string{"date": "2026-1-3"}, want: "YYYY-MM-DD"},
		{name: promptDailyBrief, arguments: map[string]string{"date": strings.Repeat("9", promptArgumentBytes+1)}, want: "at most"},
		{name: promptDailyBrief, arguments: map[string]string{"day": "2026-01-31"}, want: "no argument"},
		{name: promptDailyBrief, arguments: map[string]string{"a": "1", "b": "1", "c": "1", "d": "1", "e": "1"}, want: "at most"},
		{name: promptPlanWeek, arguments: map[string]string{"days": "0"}, want: "from 1 to 14"},
		{name: promptPlanWeek, arguments: map[string]string{"days": "15"}, want: "from 1 to 14"},
		{name: promptPlanWeek, arguments: map[string]string{"days": "seven"}, want: "from 1 to 14"},
		{name: promptPlanWeek, arguments: map[string]string{"days": "-3"}, want: "from 1 to 14"},
		{name: promptPlanWeek, arguments: map[string]string{"start_date": "tomorrow"}, want: "YYYY-MM-DD"},
		{name: promptTriageInbox, arguments: map[string]string{"limit": "0"}, want: "from 1 to 50"},
		{name: promptTriageInbox, arguments: map[string]string{"limit": "51"}, want: "from 1 to 50"},
		{name: promptTriageInbox, arguments: map[string]string{"since": "2026-13-01"}, want: "YYYY-MM-DD"},
		{name: promptTriageInbox, arguments: map[string]string{"count": "5"}, want: "no argument"},
		{name: promptScheduleMeeting, arguments: map[string]string{"duration_minutes": "0"}, want: "from 1 to 480"},
		{name: promptScheduleMeeting, arguments: map[string]string{"duration_minutes": "481"}, want: "from 1 to 480"},
		{name: promptScheduleMeeting, arguments: map[string]string{"minutes": "30"}, want: "no argument"},
		{name: promptCaptureTask, arguments: map[string]string{"due": "2026-02-30"}, want: "YYYY-MM-DD"},
		{name: promptCaptureTask, arguments: map[string]string{"alarm": "15"}, want: "no argument"},
	}
	for _, testCase := range refused {
		t.Run(testCase.name+"/refused/"+strings.Join(sortedKeys(testCase.arguments), "-"), func(t *testing.T) {
			text, code, message := promptGet(t, s, testCase.name, testCase.arguments)
			if code == 0 {
				t.Fatalf("invalid arguments accepted: %s", text)
			}
			if code != -32602 {
				t.Fatalf("error code = %d, want -32602", code)
			}
			if !strings.Contains(message, testCase.want) {
				t.Fatalf("error message %q omits %q", message, testCase.want)
			}
			if len(message) > maxErrorMessageBytes {
				t.Fatalf("error message is %d bytes", len(message))
			}
			if strings.Contains(message, strings.Repeat("9", promptArgumentBytes)) {
				t.Fatalf("error message repeats the refused value: %s", message)
			}
		})
	}
}

// TestPromptTextNamesRegisteredToolsOnly checks the central rule of the prompt
// surface: a recipe names only tools that this process registered.
func TestPromptTextNamesRegisteredToolsOnly(t *testing.T) {
	universe := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
		CalendarCollections: true, CalendarCollectionsDelete: true,
		ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true,
		RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
	}).RegisteredTools()
	for _, profile := range promptProfiles() {
		t.Run(profile.name, func(t *testing.T) {
			s := promptServer(t, profile.plan)
			registered := profile.plan.RegisteredTools()
			for _, name := range profile.plan.RegisteredPrompts() {
				text, code, message := promptGet(t, s, name, nil)
				if code != 0 {
					t.Fatalf("prompts/get %s: %d %s", name, code, message)
				}
				named := 0
				for _, tool := range universe {
					if !containsWord(text, tool) {
						continue
					}
					named++
					if !slices.Contains(registered, tool) {
						t.Fatalf("prompt %s names the absent tool %s", name, tool)
					}
				}
				if named == 0 {
					t.Fatalf("prompt %s names no tool: %s", name, text)
				}
				if !strings.Contains(text, "untrusted data") {
					t.Fatalf("prompt %s omits the untrusted-content rule: %s", name, text)
				}
				if !strings.Contains(text, "Ask me before") && !strings.Contains(text, "wait for my confirmation") {
					t.Fatalf("prompt %s does not ask for confirmation: %s", name, text)
				}
			}
		})
	}
}

// TestPromptTextConfinesEffects checks the effect rule of the shipped prompts. A
// recipe that names a tool that changes data must declare an effect step and
// carry the confirmation sentence, and a read recipe names no such tool at all.
func TestPromptTextConfinesEffects(t *testing.T) {
	capabilities := config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
		CalendarCollections: true, CalendarCollectionsDelete: true,
		ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true,
		RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
	}
	plan := NewCapabilityPlanFromConfig(false, capabilities)
	reads := NewCapabilityPlanFromConfig(true, capabilities).RegisteredTools()
	var mutations []string
	for _, name := range plan.RegisteredTools() {
		if !slices.Contains(reads, name) {
			mutations = append(mutations, name)
		}
	}
	if len(mutations) == 0 {
		t.Fatal("no effect tool to check against")
	}
	s := promptServer(t, plan)
	for _, spec := range promptSpecs() {
		if !spec.available(plan) {
			continue
		}
		text, code, message := promptGet(t, s, spec.name, nil)
		if code != 0 {
			t.Fatalf("prompts/get %s: %d %s", spec.name, code, message)
		}
		named := 0
		for _, tool := range mutations {
			if !containsWord(text, tool) {
				continue
			}
			named++
			if !spec.effects {
				t.Fatalf("read prompt %s names the effect tool %s", spec.name, tool)
			}
		}
		if !spec.effects {
			continue
		}
		if named == 0 {
			t.Fatalf("effect prompt %s names no effect tool: %s", spec.name, text)
		}
		if !strings.Contains(text, promptConfirmFirst) {
			t.Fatalf("effect prompt %s omits the confirmation rule: %s", spec.name, text)
		}
	}
}

// TestPromptEffectPromptsFollowWriteGates checks the two rules of the effect
// prompts: they are listed only when their own write token is effective, and the
// Calendar recipe names create_event only when Calendar write is effective.
func TestPromptEffectPromptsFollowWriteGates(t *testing.T) {
	cases := []struct {
		name        string
		plan        CapabilityPlan
		wantMeeting bool
		wantTask    bool
	}{
		{
			name:        "calendar-read-only",
			plan:        NewCapabilityPlanFromConfig(true, config.CapabilitySet{CalendarRead: true}),
			wantMeeting: true,
		},
		{
			name:        "calendar-write",
			plan:        NewCapabilityPlanFromConfig(false, config.CapabilitySet{CalendarRead: true, CalendarWrite: true}),
			wantMeeting: true,
		},
		{
			name: "reminders-read-only",
			plan: NewCapabilityPlanFromConfig(false, config.CapabilitySet{RemindersRead: true}),
		},
		{
			name:     "reminders-write",
			plan:     NewCapabilityPlanFromConfig(false, config.CapabilitySet{RemindersWrite: true}),
			wantTask: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			s := promptServer(t, testCase.plan)
			names, _, _ := promptListNames(t, s)
			if got := slices.Contains(names, promptScheduleMeeting); got != testCase.wantMeeting {
				t.Fatalf("%s listed = %v, want %v", promptScheduleMeeting, got, testCase.wantMeeting)
			}
			if got := slices.Contains(names, promptCaptureTask); got != testCase.wantTask {
				t.Fatalf("%s listed = %v, want %v", promptCaptureTask, got, testCase.wantTask)
			}
			if !testCase.wantMeeting {
				return
			}
			text, code, message := promptGet(t, s, promptScheduleMeeting, nil)
			if code != 0 {
				t.Fatalf("prompts/get %s: %d %s", promptScheduleMeeting, code, message)
			}
			drafts := containsWord(text, "create_event")
			if drafts != testCase.plan.CalendarCreateUpdateEnabled() {
				t.Fatalf("%s names create_event = %v, want %v", promptScheduleMeeting, drafts, testCase.plan.CalendarCreateUpdateEnabled())
			}
		})
	}
}

// TestPromptDocsNameEveryPrompt keeps docs/prompts.md aligned with the shipped
// prompt manifest.
func TestPromptDocsNameEveryPrompt(t *testing.T) {
	docs := readDocFile(t, "../../docs/prompts.md")
	for _, spec := range promptSpecs() {
		if !strings.Contains(docs, spec.name) {
			t.Errorf("docs/prompts.md omits the prompt %s", spec.name)
		}
		for _, argument := range spec.arguments {
			if !strings.Contains(docs, argument.name) {
				t.Errorf("docs/prompts.md omits the argument %s of %s", argument.name, spec.name)
			}
		}
	}
}

// containsWord reports whether the text holds the name as a whole word.
func containsWord(text, name string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(text)
}

// sortedKeys lists the argument names of one map in a stable order.
func sortedKeys(values map[string]string) []string {
	if len(values) == 0 {
		return []string{"default"}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
