package livesmoke

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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

var guardRules = []guardRule{
	{"the suite name", regexp.MustCompile(`(?i)live[ _-]?smoke`)},
	{"an iCloud credential variable", regexp.MustCompile(`(?i)icloud_(password|mail_password|email|mail_address|app_pw|app_password|mcp_credential_source)`)},
	{"a secret named for iCloud", regexp.MustCompile(`(?i)secrets\s*\.\s*[a-z0-9_-]*icloud`)},
	{"a secret read by bracket syntax", regexp.MustCompile(`(?i)secrets\s*\[`)},
	{"the whole secrets context", regexp.MustCompile(`(?i)tojson\(\s*secrets|\$\{\{\s*secrets\s*\}\}|\(\s*secrets\s*[,)]|\(\s*[^()]*,\s*secrets\s*\)`)},
	{"secrets: inherit", regexp.MustCompile(`(?i)secrets\s*:\s*["']?inherit`)},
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
		for _, rule := range guardRules {
			if rule.re.Match(data) {
				violations = append(violations, filepath.ToSlash(relative)+": "+rule.name)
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
