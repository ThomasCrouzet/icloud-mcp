package mcptools

import (
	"io/fs"
	"os"
	"path/filepath"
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
	if got := all.ToolCount(); got != 74 {
		t.Fatalf("all-on tool count = %d, want 74", got)
	}

	readmeCounts := []string{
		"**8 tools with the default read-only profile**",
		"**74 when explicit permissions and domain gates enable every capability**",
	}
	for _, claim := range readmeCounts {
		if !strings.Contains(readme, claim) {
			t.Errorf("README.md omits tool count claim %q", claim)
		}
	}
	architectureCounts := []string{
		"Default registration has eight tools",
		"enables all 74 tools",
		"at most **74** tools",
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
	for _, preset := range []struct {
		name    string
		pattern string
		ceiling int
	}{
		{"read-only", `read-only preset has a ceiling of ([\d,]+) bytes`, readOnlyPresetCeilingBytes},
		{"assistant", `assistant preset has a ceiling of ([\d,]+) bytes`, assistantPresetCeilingBytes},
	} {
		match := regexp.MustCompile(preset.pattern).FindStringSubmatch(section)
		if match == nil {
			t.Errorf("docs/setup.md does not state the %s preset ceiling", preset.name)
			continue
		}
		if stated, _ := strconv.Atoi(strings.ReplaceAll(match[1], ",", "")); stated != preset.ceiling {
			t.Errorf("docs/setup.md states a %d byte ceiling for %s, the test pins %d", stated, preset.name, preset.ceiling)
		}
	}
}

// TestArchitecturePackagesTableNamesEveryGoPackage keeps the Packages table
// of docs/architecture.md equal to the Go packages under cmd and internal:
// each directory with a non-test Go file needs one row.
func TestArchitecturePackagesTableNamesEveryGoPackage(t *testing.T) {
	page := readDocFile(t, "../../docs/architecture.md")
	start := strings.Index(page, "\n## Packages\n")
	if start < 0 {
		t.Fatal("docs/architecture.md has no Packages section")
	}
	section := page[start+1:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	rows := map[string]bool{}
	for _, match := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\|").FindAllStringSubmatch(section, -1) {
		rows[match[1]] = true
	}
	packages := map[string]bool{}
	for _, top := range []string{"cmd", "internal"} {
		root := filepath.Join("..", "..", top)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() && (name == "testdata" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			relative, err := filepath.Rel(filepath.Join("..", ".."), filepath.Dir(path))
			if err != nil {
				return err
			}
			packages[filepath.ToSlash(relative)] = true
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(packages) < 10 {
		t.Fatalf("found only %d Go packages, so the check proves little", len(packages))
	}
	for name := range packages {
		if !rows[name] {
			t.Errorf("docs/architecture.md Packages table has no row for %s", name)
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
