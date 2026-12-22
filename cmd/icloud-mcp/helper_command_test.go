package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

type fakeAuthorizer struct {
	status      reminders.Status
	err         error
	ctx         context.Context
	requested   atomic.Int32
	statusCalls atomic.Int32
}

func (f *fakeAuthorizer) RequestAccess(ctx context.Context) (reminders.Status, error) {
	f.ctx = ctx
	f.requested.Add(1)
	return f.status, f.err
}

func (f *fakeAuthorizer) Status(ctx context.Context) (reminders.Status, error) {
	f.ctx = ctx
	f.statusCalls.Add(1)
	return f.status, f.err
}

// testDomain returns the Reminders domain of a test, with an injected client.
func testDomain(client helperClient, supported bool) helperDomain {
	return helperDomain{
		name:               "reminders",
		supported:          func() bool { return supported },
		newClient:          func(time.Duration) helperClient { return client },
		newAuthorizeClient: func() helperClient { return client },
	}
}

// TestHelperAuthorizeUsesTheAuthorizeClient proves that the authorize command
// starts the helper with --request-access. The helper refuses the access
// request of a helper started without it, so the default client can never
// show the macOS prompt.
func TestHelperAuthorizeUsesTheAuthorizeClient(t *testing.T) {
	for _, domain := range helperDomains() {
		if domain.newAuthorizeClient == nil {
			t.Fatalf("the %s domain has no authorize client", domain.name)
		}
	}
	plain := &fakeAuthorizer{err: errors.New("plain client used")}
	authorize := &fakeAuthorizer{status: reminders.Status{Authorization: reminders.AuthorizationFullAccess}}
	domain := helperDomain{
		name:               "reminders",
		supported:          func() bool { return true },
		newClient:          func(time.Duration) helperClient { return plain },
		newAuthorizeClient: func() helperClient { return authorize },
	}
	var stdout, stderr bytes.Buffer
	if code := runHelperAuthorize(context.Background(), domain, &stdout, &stderr); code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr.String())
	}
	if plain.requested.Load() != 0 || authorize.requested.Load() != 1 {
		t.Fatalf("requests: plain %d, authorize %d", plain.requested.Load(), authorize.requested.Load())
	}
}

// TestHelperDomainsCoverEveryMacDomain proves that the authorize and status
// commands reach every domain of the helper, not only Reminders.
func TestHelperDomainsCoverEveryMacDomain(t *testing.T) {
	names := make(map[string]bool)
	for _, domain := range helperDomains() {
		names[domain.name] = true
	}
	for _, want := range []string{"reminders", "drive", "photos", "maps", "music"} {
		if !names[want] {
			t.Fatalf("the helper command omits the %s domain: %v", want, names)
		}
	}
}

func TestHelperCommandUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	for _, args := range [][]string{nil, {"bogus"}, {"authorize", "calendar"}, {"authorize", "reminders", "extra"}} {
		stdout.Reset()
		stderr.Reset()
		if code := runHelperCommand(args, &stdout, &stderr); code != 2 {
			t.Fatalf("args %v exit = %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), "usage: icloud-mcp helper authorize [reminders|photos|drive|music]") || stdout.Len() != 0 {
			t.Fatalf("args %v output: stdout=%q stderr=%q", args, stdout.String(), stderr.String())
		}
	}
}

func TestRemindersCommandIsDeprecatedButStillRuns(t *testing.T) {
	var stdout, stderr bytes.Buffer
	for _, args := range [][]string{nil, {"status"}, {"authorize", "extra"}} {
		stdout.Reset()
		stderr.Reset()
		if code := runRemindersCommand(args, &stdout, &stderr); code != 2 {
			t.Fatalf("args %v exit = %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), "usage: icloud-mcp reminders authorize") || stdout.Len() != 0 {
			t.Fatalf("args %v output: stdout=%q stderr=%q", args, stdout.String(), stderr.String())
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := runRemindersCommand([]string{"authorize"}, &stdout, &stderr); code == 2 {
		t.Fatalf("authorize exit = %d", code)
	}
	if !strings.Contains(stderr.String(), "is deprecated") {
		t.Fatalf("stderr = %q, want a deprecation line", stderr.String())
	}
}

func TestHelperAuthorizeOutsideDarwinFails(t *testing.T) {
	var stdout, stderr bytes.Buffer
	client := &fakeAuthorizer{}
	code := runHelperAuthorize(context.Background(), testDomain(client, false), &stdout, &stderr)
	if code == 0 || client.requested.Load() != 0 || !strings.Contains(stderr.String(), "needs macOS") {
		t.Fatalf("exit=%d requests=%d stderr=%q", code, client.requested.Load(), stderr.String())
	}
	if !reminders.Supported() {
		if code := runHelperCommand([]string{"authorize"}, &stdout, &stderr); code == 0 {
			t.Fatal("authorize succeeded on a non-darwin build")
		}
		if code := runHelperCommand([]string{"status"}, &stdout, &stderr); code == 0 {
			t.Fatal("status succeeded on a non-darwin build")
		}
	}
}

// TestHelperAuthorizeAcceptsMapsWithoutAGrant proves that the authorize command
// for every domain exits 0 when Maps, which has no grant, answers not_required.
// The same answer from a domain that needs a grant stays a failure.
func TestHelperAuthorizeAcceptsMapsWithoutAGrant(t *testing.T) {
	run := func(answers map[string]string) (int, string, string) {
		domains := helperDomains()
		for i := range domains {
			authorization := "full_access"
			if domains[i].name == musicDomain {
				authorization = "authorized"
			}
			if answer, ok := answers[domains[i].name]; ok {
				authorization = answer
			}
			client := &fakeAuthorizer{status: reminders.Status{Authorization: authorization}}
			domains[i].supported = func() bool { return true }
			domains[i].newAuthorizeClient = func() helperClient { return client }
		}
		var stdout, stderr bytes.Buffer
		code := runHelperDomains(context.Background(), "authorize", domains, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	code, stdout, stderr := run(map[string]string{mapsDomain: "not_required"})
	if code != 0 || strings.Contains(stderr, "not granted") {
		t.Fatalf("exit = %d, stderr = %q", code, stderr)
	}
	if !strings.Contains(stdout, `"authorization": "not_required"`) {
		t.Fatalf("stdout omits the Maps status: %s", stdout)
	}
	if got, want := strings.Count(stderr, helperAuthorizeWaiting), len(helperDomains())-1; got != want {
		t.Fatalf("dialog hints = %d, want %d: Maps shows no dialog", got, want)
	}
	decoder := json.NewDecoder(strings.NewReader(stdout))
	for _, domain := range helperDomains() {
		var document struct {
			Domain string `json:"domain"`
		}
		if err := decoder.Decode(&document); err != nil || document.Domain != domain.name {
			t.Fatalf("status document = %+v, error = %v, want domain %s", document, err, domain.name)
		}
	}
	failing := testDomain(&fakeAuthorizer{err: &reminders.Error{Code: reminders.CodeUnavailable, Reason: reminders.ReasonHelperNotFound, Message: "missing"}}, true)
	failing.name = mapsDomain
	var failureOut, failureErr bytes.Buffer
	if code := runHelperAuthorize(context.Background(), failing, &failureOut, &failureErr); code != 1 || !strings.Contains(failureOut.String(), `"reason": "helper_not_found"`) {
		t.Fatalf("a Maps failure: exit = %d, stdout = %s", code, failureOut.String())
	}
	for _, name := range []string{machelper.DomainReminders, driveDomain, photosDomain, musicDomain} {
		code, _, stderr := run(map[string]string{mapsDomain: "not_required", name: "not_required"})
		if code != 1 || !strings.Contains(stderr, name+" access is not granted") {
			t.Fatalf("%s: exit = %d, stderr = %q", name, code, stderr)
		}
	}
}

// TestHelperAuthorizeUsesTheMusicGrant proves that Apple Music succeeds with
// its own grant value, that every other value fails, and that the Music value
// is no grant for another domain.
func TestHelperAuthorizeUsesTheMusicGrant(t *testing.T) {
	cases := []struct {
		domain, authorization string
		want                  int
	}{
		{musicDomain, "authorized", 0},
		{musicDomain, "denied", 1},
		{musicDomain, "restricted", 1},
		{musicDomain, "not_determined", 1},
		{musicDomain, "not_required", 1},
		{musicDomain, "", 1},
		{machelper.DomainReminders, "authorized", 1},
		{driveDomain, "authorized", 1},
		{photosDomain, "authorized", 1},
		{mapsDomain, "authorized", 1},
	}
	for _, c := range cases {
		t.Run(c.domain+"/"+c.authorization, func(t *testing.T) {
			var status reminders.Status
			status.Authorization = c.authorization
			domain := testDomain(&fakeAuthorizer{status: status}, true)
			domain.name = c.domain
			var stdout, stderr bytes.Buffer
			if code := runHelperAuthorize(context.Background(), domain, &stdout, &stderr); code != c.want {
				t.Fatalf("exit = %d, want %d, stderr = %q", code, c.want, stderr.String())
			}
			if refused := strings.Contains(stderr.String(), "access is not granted"); refused != (c.want != 0) {
				t.Fatalf("stderr = %q", stderr.String())
			}
		})
	}
}

func TestHelperAuthorizePrintsFinalStatus(t *testing.T) {
	cases := []struct {
		name     string
		fake     *fakeAuthorizer
		wantCode int
		want     string
	}{
		{"granted", &fakeAuthorizer{status: reminders.Status{HelperVersion: "1.0.0", MacOSVersion: "15.1", Authorization: "full_access"}}, 0, `"authorization": "full_access"`},
		{"denied", &fakeAuthorizer{status: reminders.Status{Authorization: "denied"}}, 1, `"authorization": "denied"`},
		{"helper missing", &fakeAuthorizer{err: &reminders.Error{Code: reminders.CodeUnavailable, Reason: reminders.ReasonHelperNotFound, Message: "missing"}}, 1, `"reason": "helper_not_found"`},
		{"untyped", &fakeAuthorizer{err: context.Canceled}, 1, `"code": "internal_error"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runHelperAuthorize(context.Background(), testDomain(c.fake, true), &stdout, &stderr)
			if code != c.wantCode || !strings.Contains(stdout.String(), c.want) {
				t.Fatalf("exit=%d stdout=%s", code, stdout.String())
			}
			if !strings.Contains(stdout.String(), `"domain": "reminders"`) {
				t.Fatalf("stdout names no domain: %s", stdout.String())
			}
			if !json.Valid(stdout.Bytes()) {
				t.Fatalf("stdout is not JSON: %s", stdout.String())
			}
			deadline, ok := c.fake.ctx.Deadline()
			if !ok || time.Until(deadline) > helperAuthorizeTimeout {
				t.Fatalf("authorize context has no %v bound", helperAuthorizeTimeout)
			}
			if !strings.Contains(stderr.String(), "accept the confirmation and the privacy dialog") {
				t.Fatalf("stderr = %q, want the dialog hint", stderr.String())
			}
		})
	}
}

func TestHelperStatusPrintsTheStatusWithoutAskingForAccess(t *testing.T) {
	var stdout, stderr bytes.Buffer
	client := &fakeAuthorizer{status: reminders.Status{HelperVersion: "1.0.0", MacOSVersion: "15.1", Authorization: "not_determined"}}
	if code := runHelperStatus(context.Background(), testDomain(client, true), &stdout, &stderr); code != 0 {
		t.Fatalf("status exit = %d, stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"authorization": "not_determined"`) || !strings.Contains(stdout.String(), `"domain": "reminders"`) {
		t.Fatalf("stdout = %s", stdout.String())
	}
	if !json.Valid(stdout.Bytes()) {
		t.Fatalf("stdout is not JSON: %s", stdout.String())
	}
	if client.requested.Load() != 0 || client.statusCalls.Load() != 1 {
		t.Fatalf("requests=%d status=%d, want no access request", client.requested.Load(), client.statusCalls.Load())
	}

	stdout.Reset()
	stderr.Reset()
	failing := &fakeAuthorizer{err: &reminders.Error{Code: reminders.CodeUnavailable, Reason: reminders.ReasonLaunchFailed, Message: "no socket"}}
	if code := runHelperStatus(context.Background(), testDomain(failing, true), &stdout, &stderr); code == 0 {
		t.Fatal("status succeeded without a helper")
	}
	if !strings.Contains(stdout.String(), `"reason": "launch_failed"`) {
		t.Fatalf("stdout = %s", stdout.String())
	}
}

func TestMutationToolNamesIncludeReminderWrites(t *testing.T) {
	for _, name := range []string{"create_reminder", "update_reminder", "delete_reminder"} {
		if !isMutationToolName(name) {
			t.Errorf("%s lacks mutation timeout guidance", name)
		}
	}
	for _, name := range []string{"list_reminder_lists", "search_reminders", "get_reminder"} {
		if isMutationToolName(name) {
			t.Errorf("%s is a read", name)
		}
	}
	if !slices.IsSorted(mutationToolNames) {
		t.Fatal("mutation tool names are not sorted")
	}
}

// TestRunServerRemindersOnlyStartsNoHelper boots a reminders-only server,
// lists tools, and proves that startup did not contact the helper.
func TestRunServerRemindersOnlyStartsNoHelper(t *testing.T) {
	helper := reminderstest.NewHelper(t, nil)
	client, launcher, _ := reminderstest.NewClient(helper, 0)
	previous := newRemindersService
	newRemindersService = func() mcptools.RemindersService { return client }
	t.Cleanup(func() { newRemindersService = previous })

	permissions, err := config.ParsePermissions("reminders.read")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{EnableReminders: true, Permissions: permissions, Timeout: time.Second}
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}` + "\n"
	var output bytes.Buffer
	if err := runServer(cfg, security.AuditFormatJSON, "", nil, nil, nil, strings.NewReader(input), &output); err != nil {
		t.Fatalf("runServer: %v", err)
	}
	for _, name := range []string{"list_reminder_lists", "search_reminders", "get_reminder", "icloud_capabilities"} {
		if !strings.Contains(output.String(), `"name":"`+name+`"`) {
			t.Errorf("tools/list omits %s", name)
		}
	}
	if strings.Contains(output.String(), `"name":"list_calendars"`) {
		t.Error("reminders-only server registered Calendar tools")
	}
	if launcher.Launches() != 0 || helper.Connections() != 0 {
		t.Fatalf("startup contacted the helper: launches=%d connections=%d", launcher.Launches(), helper.Connections())
	}
}

// closingService counts Close calls. The embedded service stays nil: the
// tests that use it never call a Reminders tool.
type closingService struct {
	mcptools.RemindersService
	closes atomic.Int32
}

func (s *closingService) Close() { s.closes.Add(1) }

// TestRunServerClosesTheRemindersServiceOnce proves that the server closes
// the Reminders client exactly once when stdin ends, so the client removes
// its own helper files.
func TestRunServerClosesTheRemindersServiceOnce(t *testing.T) {
	service := &closingService{}
	previous := newRemindersService
	newRemindersService = func() mcptools.RemindersService { return service }
	t.Cleanup(func() { newRemindersService = previous })

	permissions, err := config.ParsePermissions("reminders.read")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{EnableReminders: true, Permissions: permissions, Timeout: time.Second}
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n"
	var output bytes.Buffer
	if err := runServer(cfg, security.AuditFormatJSON, "", nil, nil, nil, strings.NewReader(input), &output); err != nil {
		t.Fatalf("runServer: %v", err)
	}
	if got := service.closes.Load(); got != 1 {
		t.Fatalf("Close calls after stdin EOF = %d, want 1", got)
	}
}

type closingAuthorizer struct {
	fakeAuthorizer
	closes atomic.Int32
}

func (a *closingAuthorizer) Close() { a.closes.Add(1) }

// TestHelperCommandsCloseTheClientOnce proves that the authorize and status
// commands close their client exactly once, after success and after failure.
func TestHelperCommandsCloseTheClientOnce(t *testing.T) {
	for _, c := range []struct {
		name string
		fake *closingAuthorizer
	}{
		{"granted", &closingAuthorizer{fakeAuthorizer: fakeAuthorizer{status: reminders.Status{Authorization: "full_access"}}}},
		{"denied", &closingAuthorizer{fakeAuthorizer: fakeAuthorizer{status: reminders.Status{Authorization: "denied"}}}},
		{"error", &closingAuthorizer{fakeAuthorizer: fakeAuthorizer{err: &reminders.Error{Code: reminders.CodeUnavailable, Reason: reminders.ReasonHelperNotFound, Message: "missing"}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			_ = runHelperAuthorize(context.Background(), testDomain(c.fake, true), &stdout, &stderr)
			if got := c.fake.closes.Load(); got != 1 {
				t.Fatalf("authorize Close calls = %d, want 1", got)
			}
			c.fake.closes.Store(0)
			stdout.Reset()
			stderr.Reset()
			_ = runHelperStatus(context.Background(), testDomain(c.fake, true), &stdout, &stderr)
			if got := c.fake.closes.Load(); got != 1 {
				t.Fatalf("status Close calls = %d, want 1", got)
			}
		})
	}
}

// TestAuthorizeBudgetLetsThePersonAnswer keeps the authorize budget at 120 s or
// more, so the two macOS dialogs and a slow answer fit in the budget.
func TestAuthorizeBudgetLetsThePersonAnswer(t *testing.T) {
	if helperAuthorizeTimeout < 120*time.Second {
		t.Fatalf("helperAuthorizeTimeout = %v, want at least 120 s", helperAuthorizeTimeout)
	}
	if helperStatusTimeout > helperAuthorizeTimeout {
		t.Fatalf("helperStatusTimeout = %v, want at most the authorize budget", helperStatusTimeout)
	}
}

// launchRecorder records the launch options of every launch and reports that
// macOS did not start the helper, so no test opens a socket.
type launchRecorder struct {
	options []machelper.LaunchOptions
}

func (l *launchRecorder) Launch(_ context.Context, options machelper.LaunchOptions) (machelper.Endpoint, error) {
	l.options = append(l.options, options)
	return machelper.Endpoint{}, machelper.Unavailable(machelper.ReasonLaunchFailed, "the test launcher starts no helper")
}

// recordLaunches replaces the production launcher of the commands with a
// recorder for the length of one test.
func recordLaunches(t *testing.T) *launchRecorder {
	t.Helper()
	recorder := &launchRecorder{}
	previous := newHelperLauncher
	newHelperLauncher = func() machelper.Launcher { return recorder }
	t.Cleanup(func() { newHelperLauncher = previous })
	return recorder
}

// TestHelperStatusLaunchGetsTheCommandBudget proves that the status command
// gives the helper launch the bound of the command, for the LaunchServices open
// step and for the socket wait, on every domain of the helper.
func TestHelperStatusLaunchGetsTheCommandBudget(t *testing.T) {
	recorder := recordLaunches(t)
	domains := helperDomains()
	for _, domain := range domains {
		client := domain.newClient(helperStatusTimeout)
		if client == nil {
			t.Fatalf("the %s domain builds no status client", domain.name)
		}
		if _, err := client.Status(context.Background()); err == nil {
			t.Fatalf("the %s status succeeded without a helper", domain.name)
		}
	}
	if len(recorder.options) != len(domains) {
		t.Fatalf("launches = %d, want %d", len(recorder.options), len(domains))
	}
	for index, options := range recorder.options {
		open, poll, message := options.Bounds()
		if open != helperStatusTimeout {
			t.Fatalf("launch %d open bound = %s, want %s", index, open, helperStatusTimeout)
		}
		if poll != helperStatusTimeout {
			t.Fatalf("launch %d socket wait = %s, want %s", index, poll, helperStatusTimeout)
		}
		if !strings.Contains(message, "30 s") {
			t.Fatalf("launch %d failure message = %q, want the effective bound", index, message)
		}
	}
}

// TestToolCallKeepsTheDefaultLaunchBudget proves that the helper status bound
// stays out of the tool path: a client without a command bound keeps the
// default launch options, which a tool call shares.
func TestToolCallKeepsTheDefaultLaunchBudget(t *testing.T) {
	recorder := &launchRecorder{}
	client := reminders.NewClient(reminders.Options{Launcher: recorder, Verifier: machelper.NewVerifier()})
	if _, err := client.Status(context.Background()); err == nil {
		t.Fatal("the status succeeded without a helper")
	}
	if len(recorder.options) != 1 {
		t.Fatalf("launches = %d, want 1", len(recorder.options))
	}
	open, poll, message := recorder.options[0].Bounds()
	if open != 10*time.Second || poll != 5*time.Second {
		t.Fatalf("tool call bounds = %s and %s, want 10 s and 5 s", open, poll)
	}
	if !strings.Contains(message, "5 s") {
		t.Fatalf("tool call failure message = %q, want the 5 s bound", message)
	}
}
