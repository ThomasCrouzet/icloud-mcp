package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders/reminderstest"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

type fakeAuthorizer struct {
	status reminders.Status
	err    error
	ctx    context.Context
}

func (f *fakeAuthorizer) RequestAccess(ctx context.Context) (reminders.Status, error) {
	f.ctx = ctx
	return f.status, f.err
}

func TestRemindersCommandUsage(t *testing.T) {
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
}

func TestRemindersAuthorizeOutsideDarwinFails(t *testing.T) {
	var stdout, stderr bytes.Buffer
	called := false
	code := runRemindersAuthorize(context.Background(), false, func() remindersAuthorizer {
		called = true
		return &fakeAuthorizer{}
	}, &stdout, &stderr)
	if code == 0 || called || !strings.Contains(stderr.String(), "need macOS") {
		t.Fatalf("exit=%d called=%v stderr=%q", code, called, stderr.String())
	}
	if !reminders.Supported() {
		if code := runRemindersCommand([]string{"authorize"}, &stdout, &stderr); code == 0 {
			t.Fatal("authorize succeeded on a non-darwin build")
		}
	}
}

func TestRemindersAuthorizePrintsFinalStatus(t *testing.T) {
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
			code := runRemindersAuthorize(context.Background(), true, func() remindersAuthorizer { return c.fake }, &stdout, &stderr)
			if code != c.wantCode || !strings.Contains(stdout.String(), c.want) {
				t.Fatalf("exit=%d stdout=%s", code, stdout.String())
			}
			if !json.Valid(stdout.Bytes()) {
				t.Fatalf("stdout is not JSON: %s", stdout.String())
			}
			deadline, ok := c.fake.ctx.Deadline()
			if !ok || time.Until(deadline) > remindersAuthorizeTimeout {
				t.Fatalf("authorize context has no 30 s bound")
			}
		})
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

// TestRemindersAuthorizeClosesTheClientOnce proves that the authorize
// command closes its client exactly once, after success and after failure.
func TestRemindersAuthorizeClosesTheClientOnce(t *testing.T) {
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
			_ = runRemindersAuthorize(context.Background(), true, func() remindersAuthorizer { return c.fake }, &stdout, &stderr)
			if got := c.fake.closes.Load(); got != 1 {
				t.Fatalf("Close calls = %d, want 1", got)
			}
		})
	}
}
