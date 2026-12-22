// Command icloud-mcp is a unified stdio MCP server for Apple/iCloud Calendar,
// Contacts, and Mail. See README.md at the repo root for the product spec and
// threat model.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // embed the IANA database: ICLOUD_MCP_DEFAULT_TZ and TZID parsing must not depend on the host/container having zoneinfo installed

	"github.com/emersion/go-webdav"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/health"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/maps"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/music"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// version prefers the release ldflags override, then Go module build metadata.
var version = "dev"

// startupGOOS is the platform that the start warnings compare with. Tests
// replace it to cover another platform.
var startupGOOS = runtime.GOOS

func init() {
	if version != "" && version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = info.Main.Version
	}
	if version == "" {
		version = "dev"
	}
}

// toolTimeout limits each MCP tool call to 25 seconds. This limit is lower than
// the 30-second HTTP timeout. The tool can therefore fail cleanly before the
// HTTP request reaches its timeout.
const toolTimeout = 25 * time.Second

// toolTimeoutGrace defines how long the middleware waits after cancellation.
// During this period, completed work or cancelled I/O can produce a real
// handler result instead of a synthetic timeout.
const toolTimeoutGrace = 2 * time.Second

// toolEffectDeadlineCap bounds one confirmed call end to end. The confirmation
// layer moves the deadline of an accepted effect past the caller deadline; this
// cap is the hard stop the middleware enforces, so the host never waits longer
// than the tool deadline plus the confirmation bound. docs/security.md,
// docs/agent-hosts.md, and docs/error-codes.md state this bound.
const toolEffectDeadlineCap = toolTimeout + mcptools.DefaultConfirmTimeout

// restoreToolTimeout is the tool deadline of restore_drive_file_version. The
// restore waits up to drive.RestoreUploadWait for the upload, so the 25 second
// default would end the call while the helper still works. Each layer below
// stays inside this value: upload wait 120 s, helper work budget 135 s,
// connector exchange 140 s, then this deadline. docs/drive.md and
// docs/error-codes.md state the chain.
const restoreToolTimeout = 150 * time.Second

// toolDeadlines holds the tool deadline of every call: one default and the
// longer deadline of a few named tools. The effect cap of a confirmed call
// follows the deadline of its tool.
type toolDeadlines struct {
	base time.Duration
	per  map[string]time.Duration
}

// productionToolDeadlines returns the deadlines the server runs with.
func productionToolDeadlines() toolDeadlines {
	return toolDeadlines{
		base: toolTimeout,
		per:  map[string]time.Duration{"restore_drive_file_version": restoreToolTimeout},
	}
}

// of returns the tool deadline of one tool. A named deadline never shortens
// the default.
func (t toolDeadlines) of(name string) time.Duration {
	return max(t.base, t.per[name])
}

// cap returns the hard stop of one confirmed call: the tool deadline plus the
// confirmation bound, and never below toolEffectDeadlineCap.
func (t toolDeadlines) cap(name string) time.Duration {
	return max(toolEffectDeadlineCap, t.of(name)+mcptools.DefaultConfirmTimeout)
}

// maxInFlightHandlers caps handler goroutines so dependencies that ignore
// cancellation cannot make abandoned work grow without bound.
const maxInFlightHandlers = 32

// handlerSlots bounds all in-flight handler goroutines. A slot remains held
// after a client-visible timeout until the underlying handler actually exits.
// An effect that the confirmation gate accepted can hold its slot until its
// moved deadline plus the grace, so the bound on abandoned work is unchanged
// and only the hold is longer.
var handlerSlots = make(chan struct{}, maxInFlightHandlers)

func main() {
	healthAddr := flag.String("health", "", "HTTP healthcheck address (e.g. 127.0.0.1:8797), disabled if empty")
	auditFormatFlag := flag.String("audit-format", "json", "mutation audit format on stderr: json (default) or text")
	showVersion := flag.Bool("version", false, "print the version and exit")
	doctor := flag.Bool("doctor", false, "run bounded read-only domain probes and exit")
	doctorFormat := flag.String("doctor-format", "text", "doctor output format: text or json")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	// Subcommands run before the configuration load: setup creates the
	// configuration that a later boot reads.
	if code, handled := runSubcommand(flag.Args(), os.Stdin, os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}

	auditFormat, err := security.ParseAuditFormat(*auditFormatFlag)
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}

	// 1. Configuration: failure = os.Exit(1) BEFORE any network access.
	// config.Load errors must omit the email and password. This path uses the
	// default log sink before it installs the Redactor. See config.Validate and
	// loadCredential.
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}
	if *doctor {
		os.Exit(runDoctor(cfg, *doctorFormat, os.Stdout))
	}

	// Fixed production transports remain separate from the shared lifecycle.
	// Disabled domains construct no client and make no network request.
	capabilities := cfg.Capabilities()
	var ic *icloud.Client
	if capabilities.CalendarRead || capabilities.CalendarWrite || capabilities.CalendarDelete {
		ic = newCalendarClient(cfg)
	}
	contactsService, mailService, err := newOptionalServices(cfg)
	if err == nil {
		err = runServer(cfg, auditFormat, *healthAddr, ic, contactsService, mailService, os.Stdin, os.Stdout)
	}
	if err != nil {
		log.Printf("server failed: %s", newBootRedactor(cfg).Redact(err.Error()))
		os.Exit(1)
	}
}

// subcommandUsage names every form the binary accepts and the default form.
const subcommandUsage = "usage: icloud-mcp [flags] [helper|reminders|setup|config] [arguments]; with no subcommand it serves MCP on stdio"

// runSubcommand runs one subcommand and reports whether args named one. An
// unknown first argument is an error: it prints the valid forms and returns 2
// instead of falling through to the stdio server, which would wait on stdin
// without a message.
func runSubcommand(args []string, stdin *os.File, stdout, stderr io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "helper":
		return runHelperCommand(args[1:], stdout, stderr), true
	case "reminders":
		return runRemindersCommand(args[1:], stdout, stderr), true
	case "setup":
		return runSetupCommand(args[1:], stdin, stdout, stderr), true
	case "config":
		return runConfigCommand(args[1:], stdout, stderr), true
	default:
		_, _ = fmt.Fprintf(stderr, "icloud-mcp: %q is not a subcommand\n", args[0])
		if args[0] == "doctor" || args[0] == "version" {
			// Both exist as flags only. Name the flag before the usage line.
			_, _ = fmt.Fprintf(stderr, "Use icloud-mcp -%s\n", args[0])
		}
		_, _ = fmt.Fprintf(stderr, "%s\n", subcommandUsage)
		return 2, true
	}
}

// runServer shares discovery, registration, redaction, and stdio with the
// fixture executable. Only main constructs production transports.
func runServer(cfg *config.Config, auditFormat security.AuditFormat, healthAddr string, ic *icloud.Client, contactsService contacts.Service, mailService maildomain.Service, stdin io.Reader, stdout io.Writer) error {
	// 2. Redaction: ALL stderr goes through the RedactingWriter from here on.
	// Calendar credentials are always covered. Mail credentials and SASL PLAIN
	// variants are added only when the Mail domain is enabled.
	red := newBootRedactor(cfg)
	stderr := security.NewRedactingWriter(os.Stderr, red)
	defer func() { _ = stderr.Flush() }()
	// Structured JSON logs (one object per line): the MCP host can parse them
	// and route to a log indexer. The level is configurable via
	// ICLOUD_MCP_LOG_LEVEL (debug/info/warn/error); default info. Everything
	// still flows through the redacting writer so secrets never leak.
	slog.SetDefault(slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel})))
	// The default stdlib `log` logger (and any dependency calling log.Print*)
	// writes to RAW os.Stderr by default. Redirect it explicitly so that NO
	// logging path bypasses the redaction after boot.
	log.SetOutput(stderr)
	audit := security.NewAuditLoggerWithFormat(stderr, auditFormat)
	if cfg.SMTPRecipientPolicy.AllowAll() {
		slog.Warn("SMTP recipient policy is allow-all (*); any syntactically valid address may receive mail after AUTH")
	}

	if len(cfg.DeprecatedVariables) > 0 {
		slog.Warn("deprecated variables are set and ignored: the mail.* permissions grant Mail effects; the next major release removes these variables", "variables", cfg.DeprecatedVariables)
	}

	plan := mcptools.NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities())
	if !cfg.Permissions.Configured() && (!cfg.ReadOnly || cfg.EnableMailWrite || cfg.EnableMailSend) {
		slog.Warn("v1 defaults are read-only: no switch grants a Calendar, Contacts, or Mail effect; add the exact ICLOUD_MCP_PERMISSIONS tokens to opt in")
	}

	// 4. Calendar transports are constructed only when Calendar capabilities
	// are effective. Discovery is lazy on the first Calendar tool call, so a
	// remote Calendar outage cannot prevent Mail or Contacts from starting.
	var calendarService icloud.Service
	var guardedCalendar *icloud.GuardedService
	if plan.CalendarReadEnabled() || plan.CalendarWritesEnabled() {
		if ic == nil {
			return fmt.Errorf("calendar capabilities are enabled but the Calendar client is missing")
		}
		guardedCalendar = icloud.NewGuardedService(ic, 2, 500*time.Millisecond)
		calendarService = guardedCalendar
	}

	// The Reminders client starts no helper here. The first Reminders tool
	// call or icloud_capabilities starts it on demand.
	var remindersService mcptools.RemindersService
	if plan.RemindersEnabled() {
		remindersService = newRemindersService()
		if reminders.DevAdhocHelper {
			slog.Warn(helperDevBuildWarning)
		}
		// On shutdown, remove the socket and token files of this process.
		if closer, ok := remindersService.(interface{ Close() }); ok {
			defer closer.Close()
		}
	}

	// The Drive and Photos clients start no helper here either. The first tool
	// call of each domain starts the same helper on demand.
	var driveService mcptools.DriveService
	if plan.DriveEnabled() {
		client := newDriveService()
		driveService = client
		if closer, ok := client.(interface{ Close() }); ok {
			defer closer.Close()
		}
	}
	var photosService mcptools.PhotosService
	if plan.PhotosEnabled() {
		client := newPhotosService()
		photosService = client
		if closer, ok := client.(interface{ Close() }); ok {
			defer closer.Close()
		}
	}
	// The Maps client starts no helper here. The first tool call starts the
	// helper, and MapKit sends the query to Apple (decision 0011). The server
	// process opens no network connection of its own.
	var mapsService mcptools.MapsService
	if plan.MapsEnabled() {
		client := newMapsService()
		mapsService = client
		if closer, ok := client.(interface{ Close() }); ok {
			defer closer.Close()
		}
	}

	var musicService mcptools.MusicService
	if plan.MusicEnabled() {
		client := newMusicService()
		musicService = client
		if closer, ok := client.(interface{ Close() }); ok {
			defer closer.Close()
		}
	}

	// 5. MCP server.
	s := newMCPServer(red, plan, resourceSubscriptionOptions(cfg)...)
	healthEnabled := healthAddr != ""
	idempotency := mcptools.NewIdempotencyStore()
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:          calendarService,
		ContactsService:  contactsService,
		MailService:      mailService,
		RemindersService: remindersService,
		DriveService:     driveService,
		PhotosService:    photosService,
		MapsService:      mapsService,
		MusicService:     musicService,
		Audit:            audit,
		Redactor:         red,
		DefaultLocation:  cfg.DefaultLocation,
		Version:          version,
		HealthEnabled:    healthEnabled,
		ResourceScopes:   cfg.ResourceScopes,
		ConfirmEffects:   cfg.ConfirmEffects,
		Idempotency:      idempotency,

		CalendarWriteExplicit:    cfg.Permissions.ExplicitCalendarWrite(),
		CalendarDeleteExplicit:   cfg.Permissions.ExplicitCalendarDelete(),
		CalendarScheduleExplicit: cfg.Permissions.ExplicitCalendarSchedule(),
	}, plan)

	// 5b. Change notifications (#279). Off by default. The engine starts no
	// connection and opens no timer until a client subscribes, so a host that
	// never subscribes pays nothing.
	var changeWatcher *changeWatch
	if cfg.EnableWatcher {
		watcher, watchErr := newChangeWatchForServer(s, cfg, calendarService, mailService)
		if watchErr != nil {
			return fmt.Errorf("change notification startup failed: %w", watchErr)
		}
		defer watcher.Close()
		changeWatcher = watcher
	}

	// 6. Optional healthcheck (off by default).
	if healthEnabled {
		domains := map[string]health.DomainStatus{
			"calendar": {Status: startupDomainStatus(plan.CalendarReadEnabled() || plan.CalendarWritesEnabled())},
			"contacts": {Status: startupDomainStatus(plan.ContactsEnabled())},
			"mail":     {Status: startupDomainStatus(plan.MailEnabled())},
		}
		if plan.RemindersEnabled() {
			domains["reminders"] = health.DomainStatus{Status: startupDomainStatus(true)}
		}
		if plan.DriveEnabled() {
			domains["drive"] = health.DomainStatus{Status: startupDomainStatus(true)}
		}
		if plan.PhotosEnabled() {
			domains["photos"] = health.DomainStatus{Status: startupDomainStatus(true)}
		}
		if plan.MapsEnabled() {
			domains["maps"] = health.DomainStatus{Status: startupDomainStatus(true)}
		}
		if plan.MusicEnabled() {
			domains["music"] = health.DomainStatus{Status: startupDomainStatus(true)}
		}
		if changeWatcher != nil {
			domains["watcher"] = health.DomainStatus{Status: startupDomainStatus(true)}
		}
		h, err := health.Start(healthAddr, version, domains, func() any {
			return collectRateLimits(guardedCalendar, contactsService, mailService, changeWatcher, idempotency)
		})
		if err != nil {
			return fmt.Errorf("healthcheck startup failed: %w", err)
		}
		defer func() { _ = h.Close() }()
	}

	if cfg.DefaultLocation == nil || cfg.DefaultLocation == time.UTC {
		slog.Warn("ICLOUD_MCP_DEFAULT_TZ is unset or UTC: bare local start/end times are interpreted as UTC; set ICLOUD_MCP_DEFAULT_TZ to the calendar owner's IANA timezone (e.g. Europe/Paris) to avoid offset mistakes by the calling agent")
	}
	// The Mac-only domains stay in tools/list on another platform, so the tool
	// list of a profile does not depend on the host. Each call then fails with
	// the reason not_darwin. One warning names the granted domains only.
	if startupGOOS != "darwin" {
		var macOnly []string
		if plan.RemindersEnabled() {
			macOnly = append(macOnly, "reminders")
		}
		if plan.DriveEnabled() {
			macOnly = append(macOnly, "drive")
		}
		if plan.PhotosEnabled() {
			macOnly = append(macOnly, "photos")
		}
		if plan.MapsEnabled() {
			macOnly = append(macOnly, "maps")
		}
		if plan.MusicEnabled() {
			macOnly = append(macOnly, "music")
		}
		if len(macOnly) > 0 {
			slog.Warn("granted domains work on macOS only: their tools stay listed and each call returns unavailable with reason not_darwin", "domains", macOnly, "platform", startupGOOS)
		}
	}
	slog.Info("server started",
		"readOnly", cfg.ReadOnly,
		"confirmEffects", string(cfg.ConfirmEffects),
		"calendarEnabled", plan.CalendarReadEnabled() || plan.CalendarWritesEnabled(),
		"contactsEnabled", plan.ContactsEnabled(),
		"mailEnabled", plan.MailEnabled(),
		"mailMutationsEnabled", plan.MailMutationsEnabled() || plan.MailTrashEnabled(),
		"mailSendEnabled", plan.MailSendEnabled(),
		"remindersEnabled", plan.RemindersEnabled(),
		"driveEnabled", plan.DriveEnabled(),
		"photosEnabled", plan.PhotosEnabled(),
		"mapsEnabled", plan.MapsEnabled(),
		"musicEnabled", plan.MusicEnabled(),
		"healthcheckActive", healthEnabled,
		"toolCount", plan.ToolCount(),
	)

	// 7. Stdio uses mcp-go's custom-reader Listen API so input can be bounded.
	// The error logger MUST use the redacting writer, otherwise transport logs
	// bypass stderr redaction.
	errLogger := log.New(stderr, "", log.LstdFlags)
	return serveBoundedStdio(s, stdin, stdout, errLogger, red)
}

// newMCPServer builds the MCP server for one effective capability plan. The
// initialize instructions come from that plan, so a host never reads a domain
// claim that the registration omitted.
func newMCPServer(red *security.Redactor, plan mcptools.CapabilityPlan, extra ...server.ServerOption) *server.MCPServer {
	return newMCPServerWithDeadlines(red, plan, productionToolDeadlines(), toolTimeoutGrace, handlerSlots, extra...)
}

// newMCPServerWithLimit builds the same stack with an explicit tool deadline,
// cancellation grace, and handler slot budget, so a test can drive the
// production middleware with durations it can wait for. Only newMCPServer and
// tests call it.
func newMCPServerWithLimit(red *security.Redactor, plan mcptools.CapabilityPlan, d, graceDuration time.Duration, slots chan struct{}, extra ...server.ServerOption) *server.MCPServer {
	return newMCPServerWithDeadlines(red, plan, toolDeadlines{base: d}, graceDuration, slots, extra...)
}

// newMCPServerWithDeadlines is newMCPServerWithLimit with a per tool deadline
// table.
func newMCPServerWithDeadlines(red *security.Redactor, plan mcptools.CapabilityPlan, deadlines toolDeadlines, graceDuration time.Duration, slots chan struct{}, extra ...server.ServerOption) *server.MCPServer {
	options := []server.ServerOption{
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
		server.WithStrictInputSchemaDefault(),
		// RecoverRedactMiddleware runs closer to the handler and catches panics
		// first. It redacts each error before JSON-RPC serializes it. Keep
		// WithRecovery as a second safety layer.
		server.WithRecovery(),
		server.WithInstructions(plan.Instructions()),
		server.WithToolHandlerMiddleware(timeoutMiddlewareWithDeadlines(deadlines, graceDuration, slots)),
		server.WithToolHandlerMiddleware(mcptools.RecoverRedactMiddleware(red)),
	}
	// A caller adds the capabilities that depend on this configuration, such as
	// the resource subscription support of the change watcher.
	options = append(options, extra...)
	s := server.NewMCPServer("icloud-mcp", version, options...)
	mcptools.ConfigureMailNumberValidation(s)
	mcptools.ConfigureSchemaRefusals(s, red)
	return s
}

// timeoutMiddleware bounds the execution time of each tool call. It cancels
// the handler context at the deadline. It then waits briefly for cancelled I/O
// or work that just finished. If no result arrives, it returns a synthetic
// timeout.
// An effect that the user accepted through the confirmation layer gets the
// deadline it would have had without the wait, and this middleware waits for it
// up to toolEffectDeadlineCap. The host then receives the real result instead of
// a synthetic timeout for work that is still running.
// Mutation tools get reconciliation guidance because a late server apply is
// still possible after the client-visible deadline.
func timeoutMiddleware(d time.Duration) server.ToolHandlerMiddleware {
	return timeoutMiddlewareWithLimit(d, toolTimeoutGrace, handlerSlots)
}

func timeoutMiddlewareWithLimit(d, graceDuration time.Duration, slots chan struct{}) server.ToolHandlerMiddleware {
	return timeoutMiddlewareWithDeadlines(toolDeadlines{base: d}, graceDuration, slots)
}

func timeoutMiddlewareWithDeadlines(deadlines toolDeadlines, graceDuration time.Duration, slots chan struct{}) server.ToolHandlerMiddleware {
	return func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			d := deadlines.of(req.Params.Name)
			effectCap := deadlines.cap(req.Params.Name)
			// caller keeps the caller cancellation. The timeout below adds the
			// tool deadline, and only that deadline may let an accepted effect
			// outlive the call.
			caller := ctx
			start := time.Now()
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			if ctx.Err() != nil {
				return toolQueuedTimeoutResult(), nil
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return toolQueuedTimeoutResult(), nil
			}
			if ctx.Err() != nil {
				<-slots
				return toolQueuedTimeoutResult(), nil
			}
			// The confirmation layer publishes the deadline of an effect it
			// accepted here. A handler that no user confirmed never writes to
			// this holder, so it cannot move its own deadline.
			extension := mcptools.NewEffectDeadline()
			ctx = extension.With(ctx)
			ch := make(chan toolOutcome, 1)
			go func() {
				defer func() { <-slots }()
				res, err := next(ctx, req)
				ch <- toolOutcome{res: res, err: err}
			}()
			select {
			case out := <-ch:
				return out.res, out.err
			case <-ctx.Done():
			}
			// The caller deadline fired, or the caller canceled the call. A
			// cancellation ends the call after the grace, because the effect is
			// already being stopped. Only the caller deadline may wait for an
			// accepted effect.
			wait := graceDuration
			deadlineFired := caller.Err() == nil
			if deadlineFired {
				wait = max(wait, extensionWait(start, time.Now(), graceDuration, extension, effectCap))
			}
			if out, ok := awaitToolOutcome(ch, wait); ok {
				// Prefer a real handler result after cancel (success or
				// classified error) over a synthetic timeout.
				return out.res, out.err
			}
			if deadlineFired {
				// An accept that landed just after the caller deadline
				// publishes its deadline during the grace. Read the holder once
				// more so that accept also gets its result.
				if extended := extensionWait(start, time.Now(), graceDuration, extension, effectCap); extended > 0 {
					if out, ok := awaitToolOutcome(ch, extended); ok {
						return out.res, out.err
					}
				}
			}
			// The buffered channel lets the handler finish without a receiver;
			// its slot is released by the handler goroutine.
			return toolTimeoutResult(req.Params.Name), nil
		}
	}
}

// toolOutcome carries what one handler returned to the middleware.
type toolOutcome struct {
	res *mcp.CallToolResult
	err error
}

// awaitToolOutcome waits up to wait for the handler result. A wait of zero or
// less reads the channel once without blocking.
func awaitToolOutcome(ch <-chan toolOutcome, wait time.Duration) (toolOutcome, bool) {
	if wait <= 0 {
		select {
		case out := <-ch:
			return out, true
		default:
			return toolOutcome{}, false
		}
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case out := <-ch:
		return out, true
	case <-timer.C:
		return toolOutcome{}, false
	}
}

// extensionWait returns how long the middleware keeps waiting for an accepted
// effect measured from now. Zero means no accepted effect moved its deadline.
func extensionWait(start, now time.Time, graceDuration time.Duration, extension *mcptools.EffectDeadline, effectCap time.Duration) time.Duration {
	deadline, ok := extension.Deadline()
	if !ok {
		return 0
	}
	return effectWaitBoundFor(start, now, deadline, graceDuration, effectCap)
}

// effectWaitBound returns how long the middleware keeps waiting from now for an
// effect whose deadline is effectDeadline: up to the grace after that deadline,
// and never past toolEffectDeadlineCap from the start of the call.
func effectWaitBound(start, now, effectDeadline time.Time, graceDuration time.Duration) time.Duration {
	return effectWaitBoundFor(start, now, effectDeadline, graceDuration, toolEffectDeadlineCap)
}

// effectWaitBoundFor is effectWaitBound with the cap of one tool.
func effectWaitBoundFor(start, now, effectDeadline time.Time, graceDuration, effectCap time.Duration) time.Duration {
	wait := min(effectDeadline.Add(graceDuration).Sub(now), start.Add(effectCap).Sub(now))
	return max(wait, 0)
}

// toolQueuedTimeoutResult answers a call whose deadline expired before its
// handler started: either the context was already done, or every handler slot
// stayed busy. Nothing ran, so the call is safe to retry and it gets no
// reconciliation guidance.
func toolQueuedTimeoutResult() *mcp.CallToolResult {
	return mcp.NewToolResultError(`{"code":"timeout","message":"tool deadline exceeded before the call started","retryable":true}`)
}

func toolTimeoutResult(toolName string) *mcp.CallToolResult {
	if isMutationToolName(toolName) {
		if toolName == "send_message" || toolName == "reply_message" {
			return mcp.NewToolResultError(`{"code":"timeout","message":"tool deadline exceeded after SMTP submission may have been dispatched","retryable":false,"reconciliation":"Do not resend automatically. Check Sent and confirm with recipients; absence from Sent does not prove submission failed. For keyed calls, keep the same idempotency_key and unchanged parameters in this process when checking the original outcome. Do not change keys or restart to retry an uncertain submission."}`)
		}
		return mcp.NewToolResultError(`{"code":"timeout","message":"tool deadline exceeded after a mutation may have been dispatched","retryable":false,"reconciliation":"Re-read the target before retrying. Prefer idempotency_key and etag on writes; Contacts creates also accept client_uid."}`)
	}
	return mcp.NewToolResultError(`{"code":"timeout","message":"tool deadline exceeded","retryable":false}`)
}

// The read-only registration gate removes every effectful tool, including SMTP.
// Derive this set from the full manifest so new mutations cannot miss timeout
// guidance.
var mutationToolNames = func() []string {
	all := mcptools.NewCapabilityPlanFromConfig(false, allCapabilities()).RegisteredTools()
	reads := mcptools.NewCapabilityPlanFromConfig(true, allCapabilities()).RegisteredTools()
	names := slices.DeleteFunc(all, func(name string) bool { return slices.Contains(reads, name) })
	names = append(names, effectfulReadToolNames...)
	slices.Sort(names)
	return names
}()

// effectfulReadToolNames names the tools that a read token registers and that
// still change state: download_drive_item writes a local copy on the Mac. The
// registered read-only annotation is false for each of them, and
// TestProtocolTimeoutRegisteredManifest fails if this list is incomplete.
var effectfulReadToolNames = []string{"download_drive_item"}

// allCapabilities grants every capability token, so the plan built from it
// holds every tool this process can register.
func allCapabilities() config.CapabilitySet {
	return config.CapabilitySet{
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
		MapsRead:  true,
		MusicRead: true, MusicWrite: true,
	}
}

// newDriveService builds the production iCloud Drive client. Tests replace it.
var newDriveService = func() mcptools.DriveService { return drive.NewDefaultClient() }

// newMapsService builds the production Maps client. Tests replace it.
var newMapsService = func() mcptools.MapsService { return maps.NewDefaultClient() }

// newPhotosService builds the production Photos client. Tests replace it.
var newPhotosService = func() mcptools.PhotosService { return photos.NewDefaultClient() }

// newMusicService builds the production Apple Music client. Tests replace it.
var newMusicService = func() mcptools.MusicService { return music.NewDefaultClient() }

// newRemindersService builds the production Reminders client. Tests replace
// it with a client wired to a fake helper.
var newRemindersService = func() mcptools.RemindersService { return reminders.NewDefaultClient() }

func isMutationToolName(name string) bool {
	return slices.Contains(mutationToolNames, name)
}

func domainStatus(enabled bool) string {
	if enabled {
		return "ok"
	}
	return "disabled"
}

func startupDomainStatus(enabled bool) string {
	if enabled {
		return "not_checked"
	}
	return "disabled"
}

type rateLimitReporter interface {
	RateLimitStatus() map[string]any
}

func collectRateLimits(calendar *icloud.GuardedService, contactsService contacts.Service, mailService maildomain.Service, changeWatcher *changeWatch, idempotency *mcptools.IdempotencyStore) map[string]any {
	out := map[string]any{}
	if calendar != nil {
		out["calendar"] = calendar.RateLimitStatus()
	}
	if reporter, ok := contactsService.(rateLimitReporter); ok {
		out["contacts"] = reporter.RateLimitStatus()
	}
	if reporter, ok := mailService.(rateLimitReporter); ok {
		out["mail"] = reporter.RateLimitStatus()
	}
	if changeWatcher != nil {
		out["watcher"] = changeWatcher.Snapshot()
	}
	if idempotency != nil {
		out["idempotency"] = idempotency.Status()
	}
	return out
}

func newCalendarClient(cfg *config.Config) *icloud.Client {
	calendarCredentials := security.CredentialPair{
		Username: strings.Clone(cfg.Email),
		Password: strings.Clone(cfg.Password),
	}
	httpClient := security.NewICloudHTTPClient(cfg.Timeout)
	authHTTP := webdav.HTTPClientWithBasicAuth(httpClient, calendarCredentials.Username, calendarCredentials.Password)
	doer := icloud.NewRetryClassifier(authHTTP)
	return icloud.NewClient(doer, security.ICloudBaseURL, security.IsICloudHost)
}

func newBootRedactor(cfg *config.Config) *security.Redactor {
	capabilities := cfg.Capabilities()
	var credentials []security.CredentialPair
	if capabilities.CalendarRead || capabilities.CalendarWrite || capabilities.CalendarDelete ||
		capabilities.ContactsRead || capabilities.ContactsWrite || capabilities.ContactsDelete {
		credentials = append(credentials, security.CredentialPair{
			Username: cfg.Email,
			Password: cfg.Password,
		})
	}
	if capabilities.MailRead || capabilities.MailMutate || capabilities.MailTrash || capabilities.MailSend {
		credentials = append(credentials, security.CredentialPair{
			Username: cfg.MailAddress,
			Password: cfg.MailPassword,
		})
		if cfg.MailFrom != "" {
			// The sender is an identity too, but never a login: no password variants.
			credentials = append(credentials, security.CredentialPair{Username: cfg.MailFrom})
		}
	}
	return security.NewRedactor(security.RedactionVariants(credentials...)...)
}

func newOptionalServices(cfg *config.Config) (contacts.Service, maildomain.Service, error) {
	capabilities := cfg.Capabilities()
	var contactsService contacts.Service
	if capabilities.ContactsRead || capabilities.ContactsWrite || capabilities.ContactsDelete {
		contactsCredentials := security.CredentialPair{
			Username: strings.Clone(cfg.Email),
			Password: strings.Clone(cfg.Password),
		}
		contactsHTTP := security.NewContactsHTTPClient(cfg.Timeout)
		contactsAuth := webdav.HTTPClientWithBasicAuth(
			contactsHTTP,
			contactsCredentials.Username,
			contactsCredentials.Password,
		)
		contactsService = contacts.NewClient(contactsAuth, security.ContactsBaseURL, security.IsContactsHost)
	}

	var mailService maildomain.Service
	if capabilities.MailRead || capabilities.MailMutate || capabilities.MailTrash || capabilities.MailSend {
		mailConfig, err := mailServiceConfig(cfg)
		if err != nil {
			return nil, nil, err
		}
		imapDial := func(ctx context.Context) (net.Conn, error) {
			return security.DialIMAPContext(ctx, "tcp", security.IMAPAddress)
		}
		var smtpDial maildomain.SMTPDialFunc
		if cfg.EffectiveMailSend() {
			smtpDial = func(ctx context.Context) (net.Conn, error) {
				return security.DialSMTPContext(ctx, "tcp", security.SMTPAddress)
			}
		}
		mailService, err = maildomain.NewService(mailConfig, imapDial, smtpDial, cfg.EffectiveMailWrite(), cfg.EffectiveMailSend())
		if err != nil {
			return nil, nil, fmt.Errorf("mail service initialization failed: %w", err)
		}
	}
	return contactsService, mailService, nil
}

// mailServiceConfig derives the Mail service configuration from the
// boot-validated configuration.
func mailServiceConfig(cfg *config.Config) (maildomain.Config, error) {
	capabilities := cfg.Capabilities()
	// Use the boot-validated recipient list only; do not re-parse the raw env.
	// A configured list also applies to create_draft when send is off.
	var recipientPolicy maildomain.RecipientPolicy
	if cfg.EffectiveMailSend() || len(cfg.SMTPAllowedRecipients) > 0 {
		var err error
		recipientPolicy, err = maildomain.RecipientPolicyFromExact(cfg.SMTPAllowedRecipients)
		if err != nil {
			return maildomain.Config{}, fmt.Errorf("mail recipient policy initialization failed: %w", err)
		}
	}
	archiveScope, _ := cfg.ResourceScopes.Mail("mail.archive")
	// APPEND to Drafts is a write. As for other Mail writes, the mail.mutate
	// scope applies and falls back to mail.read when it is not set.
	draftsScope, _ := cfg.ResourceScopes.Mail("mail.mutate")
	// A draft must stay readable, so the mail.read scope also applies.
	draftsReadScope, _ := cfg.ResourceScopes.Mail("mail.read")
	return maildomain.Config{
		Address:              strings.Clone(cfg.MailAddress),
		From:                 strings.Clone(cfg.MailFrom),
		Password:             strings.Clone(cfg.MailPassword),
		RecipientPolicy:      recipientPolicy,
		EnableSentCopy:       capabilities.MailArchive,
		ArchiveScope:         archiveScope,
		EnableAttachmentRead: capabilities.MailAttachmentsRead,
		EnableAttachmentSend: capabilities.MailAttachmentsSend && cfg.EffectiveMailSend(),
		EnableDrafts:         capabilities.MailDrafts,
		DraftsScope:          draftsScope,
		DraftsReadScope:      draftsReadScope,
		DraftsMailbox:        strings.Clone(cfg.DraftsMailbox),
		EnableMailboxWrite:   capabilities.MailMailboxesWrite,
		EnableMailboxDelete:  capabilities.MailMailboxesDelete,
	}, nil
}
