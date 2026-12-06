package mcptools

import (
	"os"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// TestDocumentedToolManifest keeps the public tool counts and names aligned
// with the exact registration manifest. The documentation is read from the
// repository, so drift fails the normal package test run.
func TestDocumentedToolManifest(t *testing.T) {
	readme := readDocFile(t, "../../README.md")
	architecture := readDocFile(t, "../../docs/architecture.md")

	legacy := NewCapabilityPlan(false, true, true, true, true)
	all := NewCapabilityPlanFromConfig(false, config.CapabilitySet{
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
	})
	defaultPlan := NewCapabilityPlan(true, false, false, false, false)
	readOnly := NewCapabilityPlan(true, false, false, false, false)

	if got := defaultPlan.ToolCount(); got != 8 {
		t.Fatalf("default tool count = %d, want 8", got)
	}
	if got := readOnly.ToolCount(); got != 8 {
		t.Fatalf("read-only tool count = %d, want 8", got)
	}
	if got := legacy.ToolCount(); got != 33 {
		t.Fatalf("legacy all-on tool count = %d, want 33", got)
	}
	if got := all.ToolCount(); got != 67 {
		t.Fatalf("all-on tool count = %d, want 67", got)
	}

	readmeCounts := []string{
		"**8 tools with the default read-only profile**",
		"**67 when explicit permissions and domain gates enable every capability**",
	}
	for _, claim := range readmeCounts {
		if !strings.Contains(readme, claim) {
			t.Errorf("README.md omits tool count claim %q", claim)
		}
	}
	architectureCounts := []string{
		"Default registration has eight tools",
		"enables all 67 tools",
		"at most **67** tools",
		"The default surface has eight read-only tools",
		"complete surface has exactly",
	}
	for _, claim := range architectureCounts {
		if !strings.Contains(architecture, claim) {
			t.Errorf("docs/architecture.md omits tool count claim %q", claim)
		}
	}

	// README keeps a representative table and points to the complete
	// inventory. The architecture inventory must name every registered tool.
	for _, name := range all.RegisteredTools() {
		if quoted := "`" + name + "`"; !strings.Contains(architecture, quoted) {
			t.Errorf("docs/architecture.md omits tool %q", name)
		}
	}
}

func readDocFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}
