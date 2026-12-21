package livesmoke

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func goodEnv() map[string]string {
	return map[string]string{
		OptInVariable:                  "1",
		"ICLOUD_EMAIL":                 "sentinel-account@example.invalid",
		"ICLOUD_MCP_CREDENTIAL_SOURCE": "keychain",
	}
}

func TestPreflightAcceptsTheExplicitLocalForm(t *testing.T) {
	if err := Preflight(env(goodEnv())); err != nil {
		t.Fatalf("preflight refused a complete local run: %v", err)
	}
}

func TestPreflightFailsClosed(t *testing.T) {
	cases := map[string]struct {
		change map[string]string
		want   string
	}{
		"no opt-in":          {map[string]string{OptInVariable: ""}, OptInVariable},
		"wrong opt-in":       {map[string]string{OptInVariable: "true"}, OptInVariable},
		"CI set":             {map[string]string{"CI": "true"}, "CI"},
		"GitHub Actions set": {map[string]string{"GITHUB_ACTIONS": "true"}, "GITHUB_ACTIONS"},
		"no account":         {map[string]string{"ICLOUD_EMAIL": ""}, "ICLOUD_EMAIL"},
		"no source":          {map[string]string{"ICLOUD_MCP_CREDENTIAL_SOURCE": ""}, "ICLOUD_MCP_CREDENTIAL_SOURCE"},
		"password in env":    {map[string]string{"ICLOUD_PASSWORD": "sentinel-secret-value"}, "ICLOUD_PASSWORD"},
		"mail password":      {map[string]string{"ICLOUD_MAIL_PASSWORD": "sentinel-secret-value"}, "ICLOUD_MAIL_PASSWORD"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			values := goodEnv()
			for key, value := range tc.change {
				values[key] = value
			}
			err := Preflight(env(values))
			if err == nil {
				t.Fatal("preflight accepted an unsafe run")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("message %q does not name %s", err, tc.want)
			}
			for _, secret := range []string{"sentinel-secret-value", "sentinel-account"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("message carries a value: %q", err)
				}
			}
		})
	}
}

func TestPreflightRefusesCIEvenWhenFalse(t *testing.T) {
	values := goodEnv()
	values["CI"] = "false"
	if err := Preflight(env(values)); err == nil {
		t.Fatal("a set CI variable must refuse the run, whatever its value")
	}
}

func TestLiveConfigUsesTheStoredCredentialAndFixedPermissions(t *testing.T) {
	dir := t.TempDir()
	secretFile := filepath.Join(dir, "secret")
	if err := os.WriteFile(secretFile, []byte("synthetic-app-password-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	values := goodEnv()
	values["ICLOUD_MCP_CREDENTIAL_SOURCE"] = "file:" + secretFile
	values["ICLOUD_MCP_PERMISSIONS"] = "calendar.read"
	values["ICLOUD_MCP_ENABLE_DRIVE"] = "true"
	lookup, err := ConfigLookup(env(values))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadFrom(lookup)
	if err != nil {
		t.Fatalf("config refused the smoke environment: %v", err)
	}
	c := cfg.Capabilities()
	for name, got := range map[string]bool{
		"calendar write": c.CalendarWrite, "calendar delete": c.CalendarDelete,
		"contacts write": c.ContactsWrite, "contacts delete": c.ContactsDelete,
		"mail read": c.MailRead, "mailbox write": c.MailMailboxesWrite, "mailbox delete": c.MailMailboxesDelete,
	} {
		if !got {
			t.Errorf("capability %s is off", name)
		}
	}
	for name, got := range map[string]bool{"mail send": c.MailSend, "mail mutate": c.MailMutate, "drive": cfg.DriveEnabled()} {
		if got {
			t.Errorf("capability %s is on", name)
		}
	}
	if cfg.Password != "synthetic-app-password-value" {
		t.Fatal("the credential did not come from the file source")
	}
}

func TestEveryCalendarContactsMailStepHasATestName(t *testing.T) {
	id := NewRunID()
	if !regexp.MustCompile(`^icloud-mcp-test-[0-9a-f]{8}$`).MatchString(id) {
		t.Fatalf("run name %q is not a test resource name", id)
	}
	if id == NewRunID() {
		t.Fatal("two runs share a name")
	}
}

func TestReportNeverEchoesAnErrorMessage(t *testing.T) {
	r := &Report{}
	r.record("calendar create", errors.New("PUT /sentinel-home/sentinel-person.ics failed for sentinel-account@example.invalid"))
	r.record("contacts create", &contacts.Error{Code: contacts.CodeNotFound, Status: 404, Message: "sentinel-person"})
	r.record("mail list", nil)
	out := r.String()
	if strings.Contains(out, "sentinel") {
		t.Fatalf("report carries error text:\n%s", out)
	}
	for _, want := range []string{"FAIL calendar create", "FAIL contacts create", "http=404", "PASS mail list"} {
		if !strings.Contains(out, want) {
			t.Fatalf("report lacks %q:\n%s", want, out)
		}
	}
	if r.Failed() == 0 {
		t.Fatal("failures not counted")
	}
}

func TestNoWorkflowRunsTheSmokeSuite(t *testing.T) {
	files, err := filepath.Glob("../../.github/workflows/*")
	if err != nil || len(files) == 0 {
		t.Fatalf("workflows not found: %v", err)
	}
	forbidden := regexp.MustCompile(`livesmoke|ICLOUD_MCP_LIVE_SMOKE|secrets\.ICLOUD|ICLOUD_PASSWORD|ICLOUD_MCP_CREDENTIAL_SOURCE`)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if match := forbidden.Find(data); match != nil {
			t.Errorf("%s names %q: the live smoke suite is local only and no iCloud credential belongs in a workflow", filepath.Base(file), match)
		}
	}
}
