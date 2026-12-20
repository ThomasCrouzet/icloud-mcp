package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

func TestVersionNonEmpty(t *testing.T) {
	if version == "" {
		t.Fatal("version must be non-empty (overridden at release via -ldflags)")
	}
}

func TestToolTimeoutBelowHTTPTimeout(t *testing.T) {
	// Production invariant: the tool deadline is less than the 30s HTTP
	// client timeout, so a tool can fail cleanly before the request times out.
	if toolTimeout >= 30*time.Second {
		t.Fatalf("toolTimeout = %v, want < 30s HTTP timeout", toolTimeout)
	}
}

func TestTimeoutMiddleware(t *testing.T) {
	mw := timeoutMiddleware(30 * time.Millisecond)
	// The handler ignores cancellation and runs until the test releases it.
	// A result while it still runs proves that the middleware did not wait
	// for it. The failsafe is more than 10 times deadline plus grace.
	release := make(chan struct{})
	defer close(release)
	slow := mw(func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		<-release
		return mcp.NewToolResultText("late"), nil
	})
	type outcome struct {
		res *mcp.CallToolResult
		err error
	}
	done := make(chan outcome, 1)
	start := time.Now()
	go func() {
		res, err := slow(context.Background(), mcp.CallToolRequest{})
		done <- outcome{res, err}
	}()
	var out outcome
	select {
	case out = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("middleware waited for the handler past deadline+grace")
	}
	elapsed := time.Since(start)
	res, err := out.res, out.err
	if err != nil {
		t.Fatalf("err = %v, want nil tool error result", err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("result = %+v, want isError timeout payload", res)
	}
	if elapsed < toolTimeoutGrace {
		t.Fatalf("elapsed = %v, want at least grace window", elapsed)
	}
}

func TestTimeoutMiddlewarePrefersLateSuccessWithinGrace(t *testing.T) {
	mw := timeoutMiddleware(20 * time.Millisecond)
	h := mw(func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		time.Sleep(40 * time.Millisecond) // after deadline, within grace
		return mcp.NewToolResultText("made-it"), nil
	})
	res, err := h(context.Background(), mcp.CallToolRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.IsError {
		t.Fatalf("want success within grace, got %+v", res)
	}
	text, ok := mcp.AsTextContent(res.Content[0])
	if !ok || text.Text != "made-it" {
		t.Fatalf("result text = %+v", res.Content)
	}
}

func TestTimeoutMiddlewareMutationReconciliation(t *testing.T) {
	mw := timeoutMiddleware(10 * time.Millisecond)
	h := mw(func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		time.Sleep(toolTimeoutGrace + 100*time.Millisecond)
		return mcp.NewToolResultText("late"), nil
	})
	var req mcp.CallToolRequest
	req.Params.Name = "update_event"
	res, err := h(context.Background(), req)
	if err != nil || res == nil || !res.IsError {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	text, _ := mcp.AsTextContent(res.Content[0])
	if text.Text == "" || !strings.Contains(text.Text, "reconciliation") || !strings.Contains(text.Text, "timeout") {
		t.Fatalf("mutation timeout payload = %q", text.Text)
	}
}

func TestTimeoutMiddlewarePasses(t *testing.T) {
	mw := timeoutMiddleware(time.Second)
	h := mw(func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("expected deadline on context")
		}
		return mcp.NewToolResultText("ok"), nil
	})
	res, err := h(context.Background(), mcp.CallToolRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || len(res.Content) == 0 {
		t.Fatal("expected result content")
	}
}

func TestTimeoutMiddlewareBoundsHandlersIgnoringCancellation(t *testing.T) {
	slots := make(chan struct{}, 1)
	release := make(chan struct{})
	var calls atomic.Int32
	mw := timeoutMiddlewareWithLimit(10*time.Millisecond, 10*time.Millisecond, slots)
	h := mw(func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		<-release
		return mcp.NewToolResultText("late"), nil
	})

	first, err := h(context.Background(), mcp.CallToolRequest{})
	if err != nil || first == nil || !first.IsError {
		t.Fatalf("first result=%+v err=%v", first, err)
	}
	if len(slots) != 1 {
		t.Fatalf("held slots = %d, want 1", len(slots))
	}

	second, err := h(context.Background(), mcp.CallToolRequest{})
	if err != nil || second == nil || !second.IsError {
		t.Fatalf("second result=%+v err=%v", second, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("handler calls = %d, want 1", calls.Load())
	}

	close(release)
	deadline := time.Now().Add(time.Second)
	for len(slots) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(slots) != 0 {
		t.Fatal("handler slot was not released")
	}
}

// A canceled request must not enter a mutation handler when a slot is free.
// The slot and cancellation cases can otherwise be ready at the same time.
func TestTimeoutMiddlewareDoesNotStartCanceledRequest(t *testing.T) {
	slots := make(chan struct{}, 1)
	var calls atomic.Int32
	mw := timeoutMiddlewareWithLimit(time.Second, time.Millisecond, slots)
	h := mw(func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return mcp.NewToolResultText("unexpected"), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var request mcp.CallToolRequest
	request.Params.Name = "update_event"
	for range 256 {
		result, err := h(ctx, request)
		if err != nil || result == nil || !result.IsError {
			t.Fatalf("canceled result=%+v err=%v", result, err)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("canceled requests entered the mutation handler %d times", got)
	}
	if len(slots) != 0 {
		t.Fatalf("canceled requests retained %d handler slots", len(slots))
	}
}

// TestBootRedactorMasksEnabledDomainVariants mirrors main's credential pairs,
// including Mail SASL PLAIN forms.
func TestBootRedactorMasksEnabledDomainVariants(t *testing.T) {
	cfg := &config.Config{
		Email:        "calendar-user@example.com",
		Password:     "calendar-app-secret",
		EnableMail:   true,
		MailAddress:  "mail-user@icloud.com",
		MailPassword: "mail-app-secret",
	}
	red := newBootRedactor(cfg)
	samples := []string{
		cfg.Email,
		cfg.Password,
		base64.StdEncoding.EncodeToString([]byte(cfg.Email + ":" + cfg.Password)),
		cfg.MailAddress,
		cfg.MailPassword,
		base64.StdEncoding.EncodeToString([]byte("\x00" + cfg.MailAddress + "\x00" + cfg.MailPassword)),
		base64.StdEncoding.EncodeToString([]byte(cfg.MailAddress + "\x00" + cfg.MailAddress + "\x00" + cfg.MailPassword)),
	}
	for _, s := range samples {
		out := red.Redact("leak:" + s)
		if strings.Contains(out, s) {
			t.Errorf("secret still present after redact in %q", out)
		}
		if !strings.Contains(out, "[REDACTED]") {
			t.Errorf("expected [REDACTED] in %q", out)
		}
	}
}

func TestBootRedactorExcludesDisabledMailCredentials(t *testing.T) {
	cfg := &config.Config{
		Email:        "calendar-user@example.com",
		Password:     "calendar-app-secret",
		EnableMail:   false,
		MailAddress:  "disabled-mail@icloud.com",
		MailPassword: "disabled-mail-secret",
	}
	output := newBootRedactor(cfg).Redact(cfg.MailAddress + " " + cfg.MailPassword)
	if output != cfg.MailAddress+" "+cfg.MailPassword {
		t.Fatalf("disabled Mail credentials were unexpectedly registered: %q", output)
	}
}

func TestBootRedactorIncludesMailFrom(t *testing.T) {
	cfg := &config.Config{
		EnableMail:   true,
		MailAddress:  "login-user@icloud.com",
		MailFrom:     "alias-sender@custom.example",
		MailPassword: "mail-app-secret",
	}
	output := newBootRedactor(cfg).Redact("sent as " + cfg.MailFrom)
	if strings.Contains(output, cfg.MailFrom) || !strings.Contains(output, "[REDACTED]") {
		t.Fatalf("configured sender was not redacted: %q", output)
	}
}

func TestOptionalServiceConstructionIsLazyAndGated(t *testing.T) {
	base := config.Config{
		Email:        "calendar-user@example.com",
		Password:     "calendar-app-secret",
		MailAddress:  "mail-user@icloud.com",
		MailPassword: "mail-app-secret",
		Timeout:      time.Second,
	}
	contactsService, mailService, err := newOptionalServices(&base)
	if err != nil || contactsService != nil || mailService != nil {
		t.Fatalf("disabled optional services = contacts:%T mail:%T err:%v", contactsService, mailService, err)
	}

	contactsConfig := base
	contactsConfig.EnableContacts = true
	contactsService, mailService, err = newOptionalServices(&contactsConfig)
	if err != nil || contactsService == nil || mailService != nil {
		t.Fatalf("Contacts construction = contacts:%T mail:%T err:%v", contactsService, mailService, err)
	}

	mailConfig := base
	mailConfig.EnableMail = true
	if err := mailConfig.Validate(); err != nil {
		t.Fatal(err)
	}
	contactsService, mailService, err = newOptionalServices(&mailConfig)
	if err != nil || contactsService != nil || mailService == nil {
		t.Fatalf("Mail construction = contacts:%T mail:%T err:%v", contactsService, mailService, err)
	}

	readOnlySendConfig := base
	readOnlySendConfig.EnableMail = true
	readOnlySendConfig.EnableMailSend = true
	readOnlySendConfig.ReadOnly = true
	readOnlySendConfig.SMTPAllowedRecipients = []string{"allowed@example.com"}
	if err := readOnlySendConfig.Validate(); err != nil {
		t.Fatal(err)
	}
	_, mailService, err = newOptionalServices(&readOnlySendConfig)
	if err != nil || mailService == nil || readOnlySendConfig.EffectiveMailSend() {
		t.Fatalf("read-only Mail send construction = mail:%T effective:%t err:%v",
			mailService, readOnlySendConfig.EffectiveMailSend(), err)
	}

	legacySendConfig := base
	legacySendConfig.EnableMail = true
	legacySendConfig.EnableMailSend = true
	legacySendConfig.SMTPAllowedRecipients = []string{"allowed@example.com"}
	if err := legacySendConfig.Validate(); err != nil {
		t.Fatal(err)
	}
	_, mailService, err = newOptionalServices(&legacySendConfig)
	if err != nil || mailService == nil || legacySendConfig.EffectiveMailSend() {
		t.Fatalf("legacy Mail send flag granted an effect: mail:%T effective:%t err:%v",
			mailService, legacySendConfig.EffectiveMailSend(), err)
	}

	sendConfig := base
	sendConfig.EnableMail = true
	sendConfig.EnableMailSend = true
	sendConfig.SMTPAllowedRecipients = []string{"allowed@example.com"}
	sendConfig.Permissions, err = config.ParsePermissions("mail.send")
	if err != nil {
		t.Fatal(err)
	}
	if err := sendConfig.Validate(); err != nil {
		t.Fatal(err)
	}
	_, mailService, err = newOptionalServices(&sendConfig)
	if err != nil || mailService == nil || !sendConfig.EffectiveMailSend() {
		t.Fatalf("explicit Mail send construction = mail:%T effective:%t err:%v",
			mailService, sendConfig.EffectiveMailSend(), err)
	}
}

func TestProductionServerEnforcesStrictInputSchemas(t *testing.T) {
	redactor := security.NewRedactor("unused-secret")
	plan := mcptools.NewCapabilityPlan(true, false, false, false, false)
	mcpServer := newMCPServer(redactor, plan)
	svc := &icloud.MockService{}
	mcptools.RegisterUnified(mcpServer, mcptools.Deps{
		Service: svc, Redactor: redactor, DefaultLocation: time.UTC,
	}, plan)

	searchTool := mcpServer.ListTools()["search_events"]
	if searchTool == nil {
		t.Fatal("search_events was not registered")
	}
	additionalProperties, ok := searchTool.Tool.InputSchema.AdditionalProperties.(bool)
	if !ok || additionalProperties {
		t.Fatalf("search_events additionalProperties = %#v, want false", searchTool.Tool.InputSchema.AdditionalProperties)
	}

	inProcess, err := client.NewInProcessClient(mcpServer)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inProcess.Close() }()
	ctx := context.Background()
	if err := inProcess.Start(ctx); err != nil {
		t.Fatal(err)
	}
	initialize := mcp.InitializeRequest{}
	initialize.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initialize.Params.ClientInfo = mcp.Implementation{Name: "test-client", Version: "test"}
	if _, err := inProcess.Initialize(ctx, initialize); err != nil {
		t.Fatal(err)
	}
	request := mcp.CallToolRequest{}
	request.Params.Name = "search_events"
	request.Params.Arguments = map[string]any{
		"start": "2026-07-01T10:00:00Z", "end": "2026-07-01T11:00:00Z",
		"calendar": "/cal/home/", "unknown_argument": true,
	}
	result, err := inProcess.CallTool(ctx, request)
	if err != nil || result == nil || !result.IsError {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if svc.SearchCallCount != 0 {
		t.Fatalf("schema-invalid call reached service %d time(s)", svc.SearchCallCount)
	}
}

func TestDomainStatusAndRateLimitsHelpers(t *testing.T) {
	if got := domainStatus(true); got != "ok" {
		t.Fatalf("domainStatus(true) = %q", got)
	}
	if got := domainStatus(false); got != "disabled" {
		t.Fatalf("domainStatus(false) = %q", got)
	}
	calendar := icloud.NewGuardedService(&icloud.MockService{}, 0, 0)
	limits := collectRateLimits(calendar, nil, nil, nil, nil)
	if _, ok := limits["calendar"]; !ok {
		t.Fatalf("collectRateLimits missing calendar: %#v", limits)
	}
	if _, ok := limits["contacts"]; ok {
		t.Fatalf("unexpected contacts limits with nil service: %#v", limits)
	}
	if _, ok := limits["mail"]; ok {
		t.Fatalf("unexpected mail limits with nil service: %#v", limits)
	}
	if _, ok := limits["idempotency"]; ok {
		t.Fatalf("unexpected idempotency status with nil store: %#v", limits)
	}
	limits = collectRateLimits(nil, nil, nil, nil, mcptools.NewIdempotencyStore())
	idem, ok := limits["idempotency"].(map[string]any)
	if !ok || idem["entries"] != 0 || idem["pending"] != 0 || idem["retained"] != 0 || idem["limit"] != 1024 {
		t.Fatalf("idempotency status = %#v", limits["idempotency"])
	}
}

func TestIsMutationToolName(t *testing.T) {
	for _, name := range []string{
		"create_event", "update_event", "delete_event",
		"create_contact", "update_contact", "delete_contact",
		"set_message_flags", "move_message", "trash_message", "send_message",
	} {
		if !isMutationToolName(name) {
			t.Fatalf("isMutationToolName(%q) = false", name)
		}
	}
	if isMutationToolName("search_events") || isMutationToolName("") {
		t.Fatal("read tools must not be classified as mutations")
	}
}

func TestSMTPAllowAllBootWarningCondition(t *testing.T) {
	// Boot logs a warn when the configured policy is literal "*". Keep the
	// gate on RecipientPolicy.AllowAll so main stays a thin slog call.
	wildcard, err := config.ParseRecipientPolicy("*")
	if err != nil {
		t.Fatal(err)
	}
	if !wildcard.AllowAll() {
		t.Fatal("literal * must report AllowAll")
	}
	exact, err := config.ParseRecipientPolicy("agent@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if exact.AllowAll() {
		t.Fatal("exact policy must not report AllowAll")
	}
}

func TestStartupHealthDoesNotClaimVerifiedReadiness(t *testing.T) {
	if got := startupDomainStatus(true); got != "not_checked" {
		t.Fatalf("startupDomainStatus(true) = %q, want not_checked", got)
	}
	if got := startupDomainStatus(false); got != "disabled" {
		t.Fatalf("startupDomainStatus(false) = %q, want disabled", got)
	}
}

func TestDoctorRejectsUnknownFormatWithoutNetwork(t *testing.T) {
	cfg := &config.Config{}
	var output strings.Builder
	if code := runDoctor(cfg, "yaml", &output); code != 2 {
		t.Fatalf("runDoctor unknown format code = %d, want 2", code)
	}
	if !strings.Contains(output.String(), "text or json") {
		t.Fatalf("doctor format error = %q", output.String())
	}
}

func TestLazyDomainHelpers(t *testing.T) {
	limits := collectRateLimits(nil, nil, nil, nil, nil)
	if len(limits) != 0 {
		t.Fatalf("collectRateLimits without domains = %#v", limits)
	}
	cfg := &config.Config{Email: "calendar@example.com", Password: "calendar-app-password", Timeout: time.Second}
	if client := newCalendarClient(cfg); client == nil {
		t.Fatal("newCalendarClient returned nil")
	}
	if got := startupDomainStatus(true); got != "not_checked" {
		t.Fatalf("startupDomainStatus(true) = %q", got)
	}
	if got := startupDomainStatus(false); got != "disabled" {
		t.Fatalf("startupDomainStatus(false) = %q", got)
	}
}

// A call that arrives with a done context, or that waits for a handler slot
// until its deadline, runs no handler. It must get a retryable timeout without
// reconciliation guidance, even when the tool is a mutation.
func TestQueuedCallGetsRetryableTimeoutWithoutReconciliation(t *testing.T) {
	var calls atomic.Int32
	slots := make(chan struct{}, 1)
	h := timeoutMiddlewareWithLimit(time.Second, time.Millisecond, slots)(func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return mcp.NewToolResultText("ran"), nil
	})
	var request mcp.CallToolRequest
	request.Params.Name = "delete_drive_item"

	assertQueued := func(t *testing.T, res *mcp.CallToolResult, err error) {
		t.Helper()
		payload := timeoutPayload(t, res)
		if payload["code"] != "timeout" || payload["retryable"] != true {
			t.Fatalf("queued call payload = %v, want a retryable timeout", payload)
		}
		if _, present := payload["reconciliation"]; present {
			t.Fatalf("queued call claims a mutation may have run: %v", payload)
		}
	}

	t.Run("done-context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		res, err := h(ctx, request)
		assertQueued(t, res, err)
	})

	t.Run("waiting-for-slot", func(t *testing.T) {
		slots <- struct{}{}
		defer func() { <-slots }()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
		defer cancel()
		res, err := h(ctx, request)
		assertQueued(t, res, err)
	})

	if calls.Load() != 0 {
		t.Fatalf("queued calls ran a handler %d times", calls.Load())
	}
}

// An unknown positional argument must name the valid subcommands and fail,
// instead of falling through to the stdio server, which waits on stdin.
func TestUnknownSubcommandPrintsUsageAndFails(t *testing.T) {
	for _, name := range []string{"doctor", "stup"} {
		var stdout, stderr bytes.Buffer
		code, handled := runSubcommand([]string{name}, os.Stdin, &stdout, &stderr)
		if !handled || code != 2 {
			t.Fatalf("%s: code=%d handled=%t, want 2 and handled", name, code, handled)
		}
		usage := stderr.String()
		if !strings.Contains(usage, name) {
			t.Fatalf("%s: error does not name the argument: %q", name, usage)
		}
		for _, form := range []string{"helper", "reminders", "setup", "config"} {
			if !strings.Contains(usage, form) {
				t.Fatalf("%s: error does not name the %s form: %q", name, form, usage)
			}
		}
		if stdout.Len() != 0 {
			t.Fatalf("%s: unknown subcommand wrote to stdout: %q", name, stdout.String())
		}
	}
}

// No argument keeps the stdio server path, and a known form is handled.
func TestSubcommandDispatchKeepsTheDefaultForm(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code, handled := runSubcommand(nil, os.Stdin, &stdout, &stderr); handled || code != 0 {
		t.Fatalf("no argument: code=%d handled=%t, want the stdio server", code, handled)
	}
	if code, handled := runSubcommand([]string{"config"}, os.Stdin, &stdout, &stderr); !handled || code != 2 {
		t.Fatalf("config: code=%d handled=%t, want a handled configuration usage error", code, handled)
	}
	if stderr.Len() == 0 {
		t.Fatal("an incomplete config command printed no usage")
	}
}

// TestDoctorAndVersionArgumentsPrintTheFlagHint covers #389: the first
// arguments doctor and version name the flag form before the usage line and
// keep exit status 2.
func TestDoctorAndVersionArgumentsPrintTheFlagHint(t *testing.T) {
	for _, name := range []string{"doctor", "version"} {
		var stdout, stderr bytes.Buffer
		code, handled := runSubcommand([]string{name}, os.Stdin, &stdout, &stderr)
		if !handled || code != 2 {
			t.Fatalf("%s: code=%d handled=%t, want 2 and handled", name, code, handled)
		}
		text := stderr.String()
		hint := strings.Index(text, "Use icloud-mcp -"+name+"\n")
		usage := strings.Index(text, subcommandUsage)
		if hint < 0 || usage < 0 || hint > usage {
			t.Fatalf("%s: the hint does not precede the usage line: %q", name, text)
		}
		if stdout.Len() != 0 {
			t.Fatalf("%s: wrote to stdout: %q", name, stdout.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code, _ := runSubcommand([]string{"stup"}, os.Stdin, &stdout, &stderr); code != 2 || strings.Contains(stderr.String(), "Use icloud-mcp -") {
		t.Fatalf("another unknown argument got a flag hint: code=%d %q", code, stderr.String())
	}
}
