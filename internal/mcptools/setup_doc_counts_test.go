package mcptools

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

// presetToolCount loads the environment that setup generates for one preset
// through the server configuration loader and counts the registered tools.
func presetToolCount(t *testing.T, preset onboard.Preset, goos string, mail bool) int {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "app-password")
	if err := os.WriteFile(secret, []byte("abcd-efgh-ijkl-mnop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	options := onboard.EnvironmentOptions{
		AppleID:           "person@example.com",
		CredentialSource:  "file:" + secret,
		AllowedRecipients: "friend@example.com",
		Goos:              goos,
	}
	if mail {
		options.MailAddress = "person@icloud.com"
	}
	variables, err := preset.Environment(options)
	if err != nil {
		t.Fatalf("preset %s on %s: %v", preset.Name, goos, err)
	}
	values := map[string]string{}
	for _, variable := range variables {
		values[variable.Name] = variable.Value
	}
	cfg, err := config.LoadFrom(func(name string) string { return values[name] })
	if err != nil {
		t.Fatalf("preset %s on %s: load: %v", preset.Name, goos, err)
	}
	return NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities()).ToolCount()
}

// presetCounts holds the tool counts of one preset on macOS and on another
// platform, without Mail and with a confirmed Mail address.
type presetCounts struct {
	name                                 string
	mailConfirm                          bool
	darwin, other, darwinMail, otherMail int
}

// readmePresetCell is the README form of one platform column.
func readmePresetCell(plain, mail int, mailConfirm bool) string {
	if mailConfirm {
		return fmt.Sprintf("%d (%d with Mail)", plain, mail)
	}
	return fmt.Sprintf("%d", plain)
}

// readmeAndQuickstartCountMismatches compares the preset table and the first
// call line of the README, and the count lines of each quickstart, with the
// measured counts. calendarOnly is the count of the custom preset with
// calendar.read only, which every quickstart states as its smaller block.
func readmeAndQuickstartCountMismatches(readme string, quickstarts map[string]string, presets []presetCounts, calendarOnly int) []string {
	var problems []string
	var readOnly presetCounts
	for _, preset := range presets {
		if preset.name == onboard.DefaultPresetName {
			readOnly = preset
		}
		row := regexp.MustCompile("(?m)^\\| `" + regexp.QuoteMeta(preset.name) + "`[^\\n]*\\|([^|\\n]*)\\|([^|\\n]*)\\|[ \\t]*$").FindStringSubmatch(readme)
		if row == nil {
			problems = append(problems, "README.md has no preset table row for "+preset.name)
			continue
		}
		darwin := readmePresetCell(preset.darwin, preset.darwinMail, preset.mailConfirm)
		other := readmePresetCell(preset.other, preset.otherMail, preset.mailConfirm)
		if got := strings.TrimSpace(row[1]); got != darwin {
			problems = append(problems, fmt.Sprintf("README.md preset %s states %q tools on macOS, want %q", preset.name, got, darwin))
		}
		if got := strings.TrimSpace(row[2]); got != other {
			problems = append(problems, fmt.Sprintf("README.md preset %s states %q tools elsewhere, want %q", preset.name, got, other))
		}
	}
	firstCall := regexp.MustCompile("show `readOnly` as true and (\\d+) tools, or (\\d+) tools").FindStringSubmatch(readme)
	if firstCall == nil {
		problems = append(problems, "README.md does not state the tool count of the first call")
	} else if firstCall[1] != fmt.Sprint(readOnly.darwin) || firstCall[2] != fmt.Sprint(readOnly.darwinMail) {
		problems = append(problems, fmt.Sprintf("README.md first call states %s or %s tools, want %d or %d", firstCall[1], firstCall[2], readOnly.darwin, readOnly.darwinMail))
	}
	smaller := regexp.MustCompile(`registers (\d+) tools instead of (\d+)`)
	toolCount := regexp.MustCompile("`toolCount` (\\d+)")
	for name, text := range quickstarts {
		lines := smaller.FindAllStringSubmatch(text, -1)
		counts := toolCount.FindAllStringSubmatch(text, -1)
		if len(lines) == 0 || len(counts) == 0 {
			problems = append(problems, name+" does not state the tool counts of its blocks")
		}
		for _, line := range lines {
			if line[1] != fmt.Sprint(calendarOnly) || line[2] != fmt.Sprint(readOnly.darwin) {
				problems = append(problems, fmt.Sprintf("%s states %s tools instead of %s, want %d instead of %d", name, line[1], line[2], calendarOnly, readOnly.darwin))
			}
		}
		for _, count := range counts {
			if count[1] != fmt.Sprint(readOnly.darwin) {
				problems = append(problems, fmt.Sprintf("%s states toolCount %s, want %d", name, count[1], readOnly.darwin))
			}
		}
	}
	sort.Strings(problems)
	return problems
}

// TestSetupPageStatesThePresetToolCounts keeps the preset table of
// docs/setup.md, the preset table and the first call of the README, and the
// count lines of each quickstart equal to the tools each preset really
// registers.
func TestSetupPageStatesThePresetToolCounts(t *testing.T) {
	page, err := os.ReadFile("../../docs/setup.md")
	if err != nil {
		t.Fatal(err)
	}
	var presets []presetCounts
	for _, preset := range onboard.Presets() {
		row := regexp.MustCompile("(?m)^\\| `" + regexp.QuoteMeta(preset.Name) + "`.*\\|([^|]*)\\|\\s*$").FindSubmatch(page)
		if row == nil {
			t.Fatalf("docs/setup.md has no table row for preset %s", preset.Name)
		}
		got := strings.TrimSpace(string(row[1]))
		counts := presetCounts{
			name: preset.Name, mailConfirm: preset.MailConfirm,
			darwin: presetToolCount(t, preset, "darwin", false), other: presetToolCount(t, preset, "linux", false),
			darwinMail: presetToolCount(t, preset, "darwin", true), otherMail: presetToolCount(t, preset, "linux", true),
		}
		presets = append(presets, counts)
		want := fmt.Sprintf("%d / %d", counts.darwin, counts.other)
		if preset.MailConfirm {
			want += fmt.Sprintf(", or %d / %d with Mail", counts.darwinMail, counts.otherMail)
		}
		if got != want {
			t.Errorf("docs/setup.md preset %s states %q tools, want %q", preset.Name, got, want)
		}
	}

	custom, err := onboard.CustomPreset([]string{"calendar.read"})
	if err != nil {
		t.Fatal(err)
	}
	calendarOnly := presetToolCount(t, custom, "darwin", false)
	if other := presetToolCount(t, custom, "linux", false); other != calendarOnly {
		t.Fatalf("custom calendar.read preset registers %d tools on macOS and %d elsewhere", calendarOnly, other)
	}
	for _, preset := range presets {
		if preset.name == onboard.DefaultPresetName && (preset.darwin != preset.other || preset.darwinMail != preset.otherMail) {
			t.Fatalf("default preset counts differ by platform: %+v", preset)
		}
	}

	readme := readDocFile(t, "../../README.md")
	files, err := filepath.Glob(filepath.Join("..", "..", "docs", "quickstart", "*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no quickstart page: %v", err)
	}
	quickstarts := map[string]string{}
	for _, file := range files {
		quickstarts["docs/quickstart/"+filepath.Base(file)] = readDocFile(t, file)
	}
	for _, problem := range readmeAndQuickstartCountMismatches(readme, quickstarts, presets, calendarOnly) {
		t.Error(problem)
	}

	// The comparison must catch a stale number in each place it reads. The
	// fixtures come from the measured counts, so they stay valid when a count
	// changes.
	fixtureReadme := fmt.Sprintf("The first call must show `readOnly` as true and %d tools, or %d tools with Mail.\n\n", presets[0].darwin, presets[0].darwinMail)
	for _, preset := range presets {
		fixtureReadme += fmt.Sprintf("| `%s` | effects | %s | %s |\n", preset.name,
			readmePresetCell(preset.darwin, preset.darwinMail, preset.mailConfirm),
			readmePresetCell(preset.other, preset.otherMail, preset.mailConfirm))
	}
	fixtureQuickstart := fmt.Sprintf("That block registers %d tools instead of %d.\nShow `toolCount` %d.\n", calendarOnly, presets[0].darwin, presets[0].darwin)
	if problems := readmeAndQuickstartCountMismatches(fixtureReadme, map[string]string{"fixture.md": fixtureQuickstart}, presets, calendarOnly); len(problems) != 0 {
		t.Fatalf("the exact fixture fails the comparison: %v", problems)
	}
	last := presets[len(presets)-1]
	stale := map[string]struct{ readme, quickstart, old string }{
		"README row":     {readme: fixtureReadme, quickstart: fixtureQuickstart, old: fmt.Sprintf("| %d |\n", last.other)},
		"first call":     {readme: fixtureReadme, quickstart: fixtureQuickstart, old: fmt.Sprintf("as true and %d tools", presets[0].darwin)},
		"smaller block":  {readme: fixtureReadme, quickstart: fixtureQuickstart, old: fmt.Sprintf("instead of %d.", presets[0].darwin)},
		"toolCount line": {readme: fixtureReadme, quickstart: fixtureQuickstart, old: fmt.Sprintf("`toolCount` %d.", presets[0].darwin)},
	}
	for name, fixture := range stale {
		readmeText, quickstartText := fixture.readme, fixture.quickstart
		if strings.Contains(readmeText, fixture.old) {
			readmeText = strings.Replace(readmeText, fixture.old, strings.Replace(fixture.old, fmt.Sprint(firstNumber(fixture.old)), "1", 1), 1)
		} else {
			quickstartText = strings.Replace(quickstartText, fixture.old, strings.Replace(fixture.old, fmt.Sprint(firstNumber(fixture.old)), "1", 1), 1)
		}
		if readmeText == fixture.readme && quickstartText == fixture.quickstart {
			t.Fatalf("stale fixture %s changes nothing", name)
		}
		if len(readmeAndQuickstartCountMismatches(readmeText, map[string]string{"fixture.md": quickstartText}, presets, calendarOnly)) == 0 {
			t.Errorf("a stale %s count passes the comparison", name)
		}
	}
}

// firstNumber returns the first decimal number of text.
func firstNumber(text string) int {
	var n int
	if _, err := fmt.Sscan(regexp.MustCompile(`\d+`).FindString(text), &n); err != nil {
		return -1
	}
	return n
}
