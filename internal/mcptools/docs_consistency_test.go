package mcptools

import (
	"os"
	"regexp"
	"strconv"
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

// toolListSizeTolerance is the drift, in parts per thousand of the measured
// size, that the size table of docs/setup.md may keep. A small description
// change does not force a docs change, but a stale table fails.
const toolListSizeTolerance = 2

// TestSetupPageStatesTheToolListSizes keeps the tool list size table of
// docs/setup.md equal to the sizes that TestToolListSizesStayWithinTheCeiling
// measures, and the stated ceiling equal to fullProfileCeilingBytes.
func TestSetupPageStatesTheToolListSizes(t *testing.T) {
	page := readDocFile(t, "../../docs/setup.md")
	start := strings.Index(page, "### Tool list size")
	if start < 0 {
		t.Fatal("docs/setup.md has no Tool list size section")
	}
	section := page[start:]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	type measure struct{ tools, bytes int }
	surfaces := map[string]func() measure{}
	for _, profile := range defaultSurfaceProfiles {
		env := profile.env
		label := map[string]string{
			"default": "Default profile, without any optional domain",
			"all-on":  "Calendar, Contacts, and Mail through explicit permissions",
		}[profile.name]
		if label == "" {
			continue
		}
		surfaces[label] = func() measure {
			total, perTool := measuredToolListBytes(t, surfaceServer(t, env))
			return measure{len(perTool), total}
		}
	}
	for _, name := range []string{"read-only", "assistant", "full"} {
		label := "Preset `" + name + "` on macOS, Mail address confirmed"
		if name == "full" {
			label = "Preset `full` on macOS"
		}
		surfaces[label] = func() measure {
			total, perTool := measuredToolListBytes(t, presetToolListServer(t, name))
			return measure{len(perTool), total}
		}
	}
	row := regexp.MustCompile(`(?m)^\| ([^|]+?) \| (\d+) \| ([\d,]+) \|$`)
	rows := row.FindAllStringSubmatch(section, -1)
	if len(rows) != len(surfaces) {
		t.Fatalf("docs/setup.md tool list size table has %d rows, want %d", len(rows), len(surfaces))
	}
	for _, cells := range rows {
		measured, ok := surfaces[cells[1]]
		if !ok {
			t.Errorf("docs/setup.md tool list size table has an unknown surface %q", cells[1])
			continue
		}
		got := measured()
		tools, _ := strconv.Atoi(cells[2])
		stated, _ := strconv.Atoi(strings.ReplaceAll(cells[3], ",", ""))
		if tools != got.tools {
			t.Errorf("docs/setup.md states %d tools for %q, measured %d", tools, cells[1], got.tools)
		}
		drift := stated - got.bytes
		if drift < 0 {
			drift = -drift
		}
		if drift*1000 > got.bytes*toolListSizeTolerance {
			t.Errorf("docs/setup.md states %d bytes for %q, measured %d: refresh the table", stated, cells[1], got.bytes)
		}
	}
	ceiling := regexp.MustCompile(`must stay below ([\d,]+) bytes`).FindStringSubmatch(section)
	if ceiling == nil {
		t.Fatal("docs/setup.md does not state the full profile ceiling")
	}
	if stated, _ := strconv.Atoi(strings.ReplaceAll(ceiling[1], ",", "")); stated != fullProfileCeilingBytes {
		t.Errorf("docs/setup.md states a %d byte ceiling, the test pins %d", stated, fullProfileCeilingBytes)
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
