package livesmoke

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// The guard below is a tripwire. It catches the usual ways to wire the smoke
// suite or an iCloud credential into GitHub automation. It cannot read every
// possible workflow. The protection is that no iCloud secret exists in the
// repository settings, and that rule is a decision of the owner, not a test.
//
// Every rule is case-insensitive: GitHub secret names do not depend on case.
// The guard reads every file under .github, so a workflow, a composite action,
// a reusable workflow, and a helper script all fall under it.

type guardRule struct {
	name string
	re   *regexp.Regexp
}

// space is any gap that the rules accept between two tokens: the Go \s class
// (space, tab, new line, form feed, carriage return), a vertical tab, and the
// no-break space.
const space = `[\s\x{0b}\x{a0}]*`

// rule builds a case-insensitive rule. Each "~" of the pattern stands for
// space.
func rule(name, pattern string) guardRule {
	return guardRule{name, regexp.MustCompile(`(?i)` + strings.ReplaceAll(pattern, "~", space))}
}

var guardRules = []guardRule{
	rule("the suite name", `live[ _-]?smoke`),
	rule("an iCloud credential variable", `icloud_(password|mail_password|email|mail_address|app_pw|app_password|mcp_credential_source)`),
	rule("a secret named for iCloud", `secrets~\.~[a-z0-9_-]*icloud`),
	rule("a secret read by bracket syntax", `secrets~\[`),
	rule("every secret by star", `secrets~\.~\*`),
	rule("the whole secrets context", `tojson~\(~secrets|\$\{\{~secrets~\}\}|\(~secrets~[,)]|\(~[^()]*,~secrets~\)`),
	rule("secrets: inherit", `secrets~:~["']?inherit`),
}

// encodingViolation names the rule that a file breaks when it is not plain
// UTF-8 text. GitHub reads UTF-8 and the rules above read bytes, so a file in
// another encoding (UTF-16 has NUL bytes) would pass them all unread.
func encodingViolation(data []byte) string {
	switch {
	case bytes.IndexByte(data, 0) >= 0:
		return "a NUL byte, so the rules cannot read the file"
	case !utf8.Valid(data):
		return "text that is not valid UTF-8, so the rules cannot read the file"
	}
	return ""
}

// smokeGuardViolations lists "<file>: <rule>" for each rule that a file under
// root breaks. It follows no symbolic link.
func smokeGuardViolations(t *testing.T, root string) (violations []string, files int) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // G304: a file of the repository .github tree.
		if err != nil {
			return err
		}
		files++
		relative, _ := filepath.Rel(root, path)
		if text := encodingViolation(data); text != "" {
			violations = append(violations, filepath.ToSlash(relative)+": "+text)
		}
		for _, r := range guardRules {
			if r.re.Match(data) {
				violations = append(violations, filepath.ToSlash(relative)+": "+r.name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return violations, files
}

const githubTree = "../../.github"

func TestNoWorkflowRunsTheSmokeSuite(t *testing.T) {
	violations, files := smokeGuardViolations(t, githubTree)
	if files < 5 {
		t.Fatalf("the guard read %d files under .github; the tree moved", files)
	}
	for _, violation := range violations {
		t.Errorf("%s: the live smoke suite is local only and no iCloud credential belongs in GitHub automation", violation)
	}
}

// bypasses are files that a person could add to wire the suite or a credential
// into GitHub automation. The guard must refuse each one.
var bypasses = map[string]struct{ file, text string }{
	"suite name in a workflow":  {".github/workflows/zz.yml", "jobs:\n  x:\n    steps:\n      - run: go test -tags livesmoke ./cmd/icloud-mcp\n"},
	"suite name, mixed case":    {".github/workflows/zz.yml", "run: ICLOUD_mcp_Live_Smoke=1 go test -run TestLiveSmoke ./cmd/icloud-mcp\n"},
	"suite name with a dash":    {".github/workflows/zz.yml", "run: make live-smoke\n"},
	"lower case secret":         {".github/workflows/zz.yml", "env:\n  X: ${{ secrets.icloud_app_pw }}\n"},
	"secret with icloud inside": {".github/workflows/zz.yml", "env:\n  X: ${{ secrets.MY_ICLOUD_PW }}\n"},
	"spaces around the dot":     {".github/workflows/zz.yml", "env:\n  X: ${{ secrets . ICLOUD_APP_PW }}\n"},
	"bracket, single quote":     {".github/workflows/zz.yml", "env:\n  X: ${{ secrets['ICLOUD_APP_PW'] }}\n"},
	"bracket, double quote":     {".github/workflows/zz.yml", "env:\n  X: ${{ secrets[\"icloud_app_pw\"] }}\n"},
	"bracket, built name":       {".github/workflows/zz.yml", "env:\n  X: ${{ secrets[format('{0}_PW', 'ICLOUD_APP')] }}\n"},
	"toJSON of secrets":         {".github/workflows/zz.yml", "env:\n  ALL: ${{ toJSON(secrets) }}\n"},
	"toJSON, spaces and case":   {".github/workflows/zz.yml", "env:\n  ALL: ${{ tojson( secrets ) }}\n"},
	"fromJSON of toJSON":        {".github/workflows/zz.yml", "env:\n  ALL: ${{ fromJSON(toJSON(secrets)).X }}\n"},
	"format with secrets":       {".github/workflows/zz.yml", "env:\n  ALL: ${{ format('{0}', secrets) }}\n"},
	"the bare context":          {".github/workflows/zz.yml", "env:\n  ALL: ${{ secrets }}\n"},
	"secrets inherit":           {".github/workflows/zz.yml", "jobs:\n  x:\n    uses: ./.github/workflows/ci.yml\n    secrets: inherit\n"},
	"secrets inherit, quoted":   {".github/workflows/zz.yml", "jobs:\n  x:\n    uses: ./.github/workflows/ci.yml\n    SECRETS: \"Inherit\"\n"},
	"composite action":          {".github/actions/zz/action.yml", "runs:\n  using: composite\n  steps:\n    - shell: bash\n      run: ICLOUD_MCP_LIVE_SMOKE=1 go test -tags livesmoke ./cmd/icloud-mcp\n"},
	"composite action, yaml":    {".github/actions/zz/action.yaml", "runs:\n  using: composite\n  steps:\n    - shell: bash\n      run: echo ${{ secrets['ICLOUD_APP_PW'] }}\n"},
	"script in .github":         {".github/scripts/zz.sh", "#!/bin/sh\nexport ICLOUD_PASSWORD=x\n"},
	"credential source":         {".github/workflows/zz.yml", "env:\n  ICLOUD_MCP_CREDENTIAL_SOURCE: file:/tmp/x\n"},

	"every secret by star":              {".github/workflows/zz.yml", "env:\n  X: ${{ secrets.* }}\n"},
	"every secret by star, no spaces":   {".github/workflows/zz.yml", "env:\n  X: ${{secrets.*}}\n"},
	"every secret by star, spaced dot":  {".github/workflows/zz.yml", "env:\n  X: ${{ SECRETS . * }}\n"},
	"every secret by star, a new line":  {".github/workflows/zz.yml", "env:\n  X: ${{\n    secrets\n    .\n    *\n  }}\n"},
	"every secret by star, tab":         {".github/workflows/zz.yml", "env:\n  X: ${{\tsecrets\t.\t*\t}}\n"},
	"join of every secret":              {".github/workflows/zz.yml", "env:\n  X: ${{ join(secrets.*, ',') }}\n"},
	"join of every secret, case":        {".github/workflows/zz.yml", "env:\n  X: ${{ JOIN( Secrets.* , ',' ) }}\n"},
	"toJSON of secrets, space before (": {".github/workflows/zz.yml", "env:\n  ALL: ${{ toJSON (secrets) }}\n"},
	"toJSON of secrets, upper case":     {".github/workflows/zz.yml", "env:\n  ALL: ${{ TOJSON(SECRETS) }}\n"},
	"toJSON of secrets, new line":       {".github/workflows/zz.yml", "env:\n  ALL: ${{ toJSON(\n    secrets\n  ) }}\n"},
	"toJSON of secrets, no break space": {".github/workflows/zz.yml", "env:\n  ALL: ${{ toJSON(\u00a0secrets\u00a0) }}\n"},
	"the bare context, upper case":      {".github/workflows/zz.yml", "env:\n  ALL: ${{SECRETS}}\n"},
	"the bare context, new lines":       {".github/workflows/zz.yml", "env:\n  ALL: ${{\n    secrets\n  }}\n"},
	"UTF-16 file with the suite name":   {".github/workflows/zz.yml", "\xff\xfer\x00u\x00n\x00:\x00 \x00l\x00i\x00v\x00e\x00s\x00m\x00o\x00k\x00e\x00\n\x00"},
	"UTF-16 file without a BOM":         {".github/workflows/zz.yml", "r\x00u\x00n\x00:\x00 \x00m\x00a\x00k\x00e\x00\n\x00"},
	"a NUL byte in a text file":         {".github/workflows/zz.yml", "name: x\x00\njobs: {}\n"},
	"not valid UTF-8":                   {".github/workflows/zz.yml", "name: caf\xe9\njobs: {}\n"},
	"not valid UTF-8, in an action":     {".github/actions/zz/action.yaml", "runs:\n  using: composite\n  steps: \xc3\x28\n"},
}

func TestWorkflowGuardCatchesEveryBypass(t *testing.T) {
	for name, bypass := range bypasses {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS(githubTree)); err != nil {
				t.Fatal(err)
			}
			if before, _ := smokeGuardViolations(t, root); len(before) != 0 {
				t.Fatalf("the copy of .github is not clean before the mutation: %v", before)
			}
			target := filepath.Join(root, strings.TrimPrefix(bypass.file, ".github/"))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // G301: a temporary test tree.
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(bypass.text), 0o600); err != nil {
				t.Fatal(err)
			}
			violations, _ := smokeGuardViolations(t, root)
			want := strings.TrimPrefix(bypass.file, ".github/")
			for _, violation := range violations {
				if strings.HasPrefix(violation, want+":") {
					return
				}
			}
			t.Fatalf("the guard accepted %s:\n%s", bypass.file, bypass.text)
		})
	}
}

// The release workflows use real secrets. The guard must not block them, so
// the forms below are the ones that the repository uses today.
func TestWorkflowGuardKeepsTheReleaseSecretsGreen(t *testing.T) {
	root := t.TempDir()
	legitimate := `name: release-like
on:
  workflow_call:
    secrets:
      TOKEN:
        required: false
jobs:
  secrets:
    runs-on: ubuntu-latest
  sign:
    needs: [ci, secrets, release-metadata]
    if: ${{ needs.secrets.result == 'success' && needs.ci.result == 'success' }}
    env:
      CERT: ${{ secrets.APPLE_CERTIFICATE }}
      IDENTITY: ${{ secrets.APPLE_SIGNING_IDENTITY }}
      KEY: ${{ secrets.HOMEBREW_TAP_DEPLOY_KEY }}
      API: ${{ secrets.GITHUB_TOKEN }}
    steps:
      - run: go build -o dist/icloud-mcp-linux-amd64 ./cmd/icloud-mcp
      - run: python3 scripts/helper_bundle.py check IcloudMcpHelper.app
  call:
    uses: ./.github/workflows/other.yml
    secrets:
      APPLE_TEAM_ID: ${{ secrets.APPLE_TEAM_ID }}
`
	if err := os.WriteFile(filepath.Join(root, "legit.yml"), []byte(legitimate), 0o600); err != nil {
		t.Fatal(err)
	}
	if violations, files := smokeGuardViolations(t, root); len(violations) != 0 || files != 1 {
		t.Fatalf("the guard blocks a legitimate workflow: %v", violations)
	}
}

// Valid UTF-8 that is not ASCII, a BOM, and a star outside the secrets context
// are not violations.
func TestWorkflowGuardKeepsValidTextGreen(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"bom.yml":     "\ufeffname: caf\u00e9\non: push\n",
		"unicode.yml": "# \u65e5\u672c\u8a9e, \u00fc, and an emoji \U0001F600 in a comment\nname: x\n",
		"star.yml":    "on:\n  push:\n    branches: ['*']\nenv:\n  ALL: ${{ github.* }} ${{ needs.* }} ${{ vars.* }}\n  KEY: ${{ secrets.GITHUB_TOKEN }}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if violations, count := smokeGuardViolations(t, root); len(violations) != 0 || count != len(files) {
		t.Fatalf("the guard blocks valid text: %v (%d files)", violations, count)
	}
}
