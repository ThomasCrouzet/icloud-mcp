package mcptools

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// skillPath is the shipped Agent Skill of this server.
const skillPath = "../../skills/icloud-mcp/SKILL.md"

// skillToken matches one lower-case identifier in backticks. It excludes the
// camelCase response fields and the upper-case variable names.
var skillToken = regexp.MustCompile("`([a-z][a-z0-9_]*)`")

// skillVocabularyPlan grants every capability, so the vocabulary below holds
// every tool name, argument name, and description of the shipped surface.
func skillVocabularyPlan(t *testing.T) CapabilityPlan {
	t.Helper()
	tokens := "calendar.read,calendar.write,calendar.delete,calendar.schedule,calendar.collections,calendar.collections.delete," +
		"contacts.read,contacts.write,contacts.delete,mail.read,mail.mutate,mail.trash,mail.send,mail.archive," +
		"mail.attachments.read,mail.attachments.send,mail.drafts,mail.mailboxes.write,mail.mailboxes.delete," +
		"reminders.read,reminders.write,reminders.delete"
	return replyScopePlan(t, tokens, false)
}

// TestAgentSkillNamesExistingIdentifiers checks that every identifier in
// backticks of the shipped skill exists in the server: a tool name, an argument
// name, an enum value, a response field in a tool description, or an error code
// of docs/error-codes.md. A renamed tool therefore fails here.
func TestAgentSkillNamesExistingIdentifiers(t *testing.T) {
	skill := readDocFile(t, skillPath)
	vocabulary := skillVocabulary(t)
	seen := map[string]bool{}
	for _, match := range skillToken.FindAllStringSubmatch(skill, -1) {
		token := match[1]
		if seen[token] {
			continue
		}
		seen[token] = true
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(token) + `\b`).MatchString(vocabulary) {
			t.Errorf("skills/icloud-mcp/SKILL.md names %q, which is not a tool, argument, value, or error code of this server", token)
		}
	}
	if len(seen) < 20 {
		t.Fatalf("the skill names only %d identifiers, so the check proves little", len(seen))
	}
}

// skillVocabulary concatenates every name and text that a skill may refer to.
func skillVocabulary(t *testing.T) string {
	t.Helper()
	plan := skillVocabularyPlan(t)
	f := newContractRuntime(t, contractProfile{name: "skill", plan: plan})
	var builder strings.Builder
	for _, name := range plan.RegisteredPrompts() {
		builder.WriteString(name + "\n")
	}
	for _, name := range plan.RegisteredTools() {
		builder.WriteString(name + "\n")
		tool, ok := f.tools[name]
		if !ok {
			t.Fatalf("the plan registers %s but the server does not publish it", name)
		}
		encoded, err := json.Marshal(contractWireTool(t, tool))
		if err != nil {
			t.Fatalf("encode the wire form of %s: %v", name, err)
		}
		builder.Write(encoded)
		builder.WriteString("\n")
	}
	builder.WriteString(readDocFile(t, "../../docs/error-codes.md"))
	return builder.String()
}

// TestAgentSkillFrontmatter checks the Agent Skills frontmatter and the ASCII
// rule of the shipped skill.
func TestAgentSkillFrontmatter(t *testing.T) {
	skill := readDocFile(t, skillPath)
	for index, r := range skill {
		if r > 0x7e || (r < 0x20 && r != '\n' && r != '\t') {
			t.Fatalf("skills/icloud-mcp/SKILL.md holds a non-ASCII byte at offset %d", index)
		}
	}
	lines := strings.Split(skill, "\n")
	if len(lines) < 4 || lines[0] != "---" {
		t.Fatal("skills/icloud-mcp/SKILL.md must start with a frontmatter block")
	}
	end := -1
	for index := 1; index < len(lines); index++ {
		if lines[index] == "---" {
			end = index
			break
		}
	}
	if end == -1 {
		t.Fatal("skills/icloud-mcp/SKILL.md has no closing frontmatter marker")
	}
	fields := map[string]string{}
	for _, line := range lines[1:end] {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			t.Fatalf("frontmatter line %q has no key", line)
		}
		fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	if fields["name"] != "icloud-mcp" {
		t.Fatalf("skill name = %q, want icloud-mcp, the directory name", fields["name"])
	}
	description := fields["description"]
	if len(description) < 40 || len(description) > 1024 {
		t.Fatalf("skill description length = %d, want 40 to 1024", len(description))
	}
	for _, dropped := range []string{"calendar", "contacts", "mail"} {
		if !strings.Contains(strings.ToLower(description), dropped) {
			t.Errorf("skill description omits the domain %q that drives skill selection", dropped)
		}
	}
	headings := 0
	inFence := false
	for _, line := range lines[end+1:] {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if !inFence && strings.HasPrefix(line, "# ") {
			headings++
		}
	}
	if headings != 1 {
		t.Fatalf("skill body has %d H1 headings, want one", headings)
	}
}
