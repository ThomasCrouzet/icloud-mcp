package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// explainRedactSecret stands in for a real secret in the offline server of the
// preflight. No real secret exists in a generated environment, and the
// preflight never invokes a handler.
const explainRedactSecret = "config-explain-placeholder-secret" //nolint:gosec // G101: a placeholder, not a credential value.

// The explain preflight registers the real tool definitions on an offline
// server, so the reported names and byte size come from the production
// registration path. These services satisfy the registration checks and panic
// on any call, because the preflight serializes the tool list and never
// invokes a handler.
type explainCalendarService struct{ icloud.Service }

type explainContactsService struct{ contacts.Service }

type explainMailService struct {
	maildomain.Service
	maildomain.AttachmentService
}

type explainRemindersService struct{ mcptools.RemindersService }

type explainDriveService struct{ mcptools.DriveService }

type explainPhotosService struct{ mcptools.PhotosService }

// runConfigExplain runs "icloud-mcp config --explain" on one generated
// configuration. goos is the target platform of the configuration: the command
// passes the host platform, and tests inject another one. The preflight reads
// no store, opens no connection, and writes no file.
func runConfigExplain(generated onboard.Generated, goos string, stdout, stderr io.Writer) int {
	cfg, err := onboard.LoadEnvironment(generated.Env)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp config: %v\n", err)
		return 1
	}
	plan := mcptools.NewCapabilityPlanFromConfig(cfg.ReadOnly, cfg.Capabilities())
	names, listBytes, err := explainToolsList(cfg, plan)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp config: cannot measure the tool list: %v\n", err)
		return 1
	}
	writeConfigExplain(stdout, generated, cfg, plan, goos, names, listBytes)
	return 0
}

// explainToolsList registers the exact production tool definitions of one plan
// on an offline server and measures the serialized tools/list result. The
// server construction is the one of the running server, so the byte size is
// what a host actually receives. It returns the sorted tool names and the sum
// of the serialized lengths of the tool objects, the same measurement as
// TestToolListSizesStayWithinTheCeiling.
func explainToolsList(cfg *config.Config, plan mcptools.CapabilityPlan) ([]string, int, error) {
	red := security.NewRedactor(explainRedactSecret)
	s := newMCPServer(red, plan, resourceSubscriptionOptions(cfg)...)
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:          explainCalendarService{},
		ContactsService:  explainContactsService{},
		MailService:      explainMailService{},
		RemindersService: explainRemindersService{},
		DriveService:     explainDriveService{},
		PhotosService:    explainPhotosService{},
		PhotosLocation:   cfg.PhotosLocation,
		Audit:            security.NewAuditLogger(io.Discard),
		Redactor:         red,
		DefaultLocation:  cfg.DefaultLocation,
		Version:          version,
		ResourceScopes:   cfg.ResourceScopes,
		ConfirmEffects:   cfg.ConfirmEffects,

		CalendarWriteExplicit:    cfg.Permissions.ExplicitCalendarWrite(),
		CalendarDeleteExplicit:   cfg.Permissions.ExplicitCalendarDelete(),
		CalendarScheduleExplicit: cfg.Permissions.ExplicitCalendarSchedule(),
	}, plan)
	response, err := json.Marshal(s.HandleMessage(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)))
	if err != nil {
		return nil, 0, err
	}
	var decoded struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &decoded); err != nil {
		return nil, 0, err
	}
	names := make([]string, 0, len(decoded.Result.Tools))
	total := 0
	for _, encoded := range decoded.Result.Tools {
		total += len(encoded)
		var named struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(encoded, &named); err != nil {
			return nil, 0, err
		}
		names = append(names, named.Name)
	}
	sort.Strings(names)
	return names, total, nil
}

// explainEnvValue returns the value of one variable of a generated
// environment, or "" when the variable is absent.
func explainEnvValue(env []onboard.Variable, name string) string {
	for _, variable := range env {
		if variable.Name == name {
			return variable.Value
		}
	}
	return ""
}

// explainGroup is one capability group of one domain, with its label in the
// explain output and its effective state in the real plan.
type explainGroup struct {
	label     string
	effective bool
}

// explainDomainGroups lists the capability groups of every domain in a fixed
// order. The states come from the plan accessors, never from a second list.
func explainDomainGroups(plan mcptools.CapabilityPlan) []struct {
	name   string
	groups []explainGroup
} {
	return []struct {
		name   string
		groups []explainGroup
	}{
		{name: "calendar", groups: []explainGroup{
			{label: "read", effective: plan.CalendarReadEnabled()},
			{label: "write", effective: plan.CalendarCreateUpdateEnabled()},
			{label: "delete", effective: plan.CalendarDeleteEnabled()},
			{label: "collections", effective: plan.CalendarCollectionsEnabled()},
			{label: "collections-delete", effective: plan.CalendarCollectionsDeleteEnabled()},
		}},
		{name: "contacts", groups: []explainGroup{
			{label: "read", effective: plan.ContactsReadEnabled()},
			{label: "write", effective: plan.ContactsCreateUpdateEnabled()},
			{label: "delete", effective: plan.ContactsDeleteEnabled()},
		}},
		{name: "mail", groups: []explainGroup{
			{label: "read", effective: plan.MailReadEnabled()},
			{label: "mutate", effective: plan.MailMutationsEnabled()},
			{label: "trash", effective: plan.MailTrashEnabled()},
			{label: "send", effective: plan.MailSendEnabled()},
			{label: "reply", effective: plan.MailReplyEnabled()},
			{label: "archive", effective: plan.MailArchiveEnabled()},
			{label: "attachments-read", effective: plan.MailAttachmentsReadEnabled()},
			{label: "attachments-send", effective: plan.MailAttachmentsSendEnabled()},
			{label: "drafts", effective: plan.MailDraftsEnabled()},
			{label: "mailboxes-write", effective: plan.MailMailboxesWriteEnabled()},
			{label: "mailboxes-delete", effective: plan.MailMailboxesDeleteEnabled()},
		}},
		{name: "reminders", groups: []explainGroup{
			{label: "read", effective: plan.RemindersReadEnabled()},
			{label: "write", effective: plan.RemindersWriteEnabled()},
			{label: "delete", effective: plan.RemindersDeleteEnabled()},
			{label: "lists", effective: plan.RemindersListsEnabled()},
			{label: "lists-delete", effective: plan.RemindersListsDeleteEnabled()},
		}},
		{name: "drive", groups: []explainGroup{
			{label: "read", effective: plan.DriveReadEnabled()},
			{label: "write", effective: plan.DriveWriteEnabled()},
			{label: "delete", effective: plan.DriveDeleteEnabled()},
		}},
		{name: "photos", groups: []explainGroup{
			{label: "read", effective: plan.PhotosReadEnabled()},
			{label: "write", effective: plan.PhotosWriteEnabled()},
		}},
	}
}

// explainEffects derives the four possible effects from the real plan. Create
// and update follow the groups that register a create or update tool, delete
// follows the groups that register a delete tool, and send follows Mail send.
func explainEffects(plan mcptools.CapabilityPlan) (create, update, delete, send bool) {
	create = plan.CalendarCreateUpdateEnabled() || plan.CalendarCollectionsEnabled() ||
		plan.ContactsCreateUpdateEnabled() || plan.MailDraftsEnabled() ||
		plan.MailMailboxesWriteEnabled() || plan.RemindersWriteEnabled() ||
		plan.RemindersListsEnabled() || plan.DriveWriteEnabled() || plan.PhotosWriteEnabled()
	update = plan.CalendarCreateUpdateEnabled() || plan.CalendarCollectionsEnabled() ||
		plan.ContactsCreateUpdateEnabled() || plan.MailMutationsEnabled() ||
		plan.MailMailboxesWriteEnabled() || plan.RemindersWriteEnabled() ||
		plan.RemindersListsEnabled() || plan.DriveWriteEnabled() || plan.PhotosWriteEnabled()
	delete = plan.CalendarDeleteEnabled() || plan.CalendarCollectionsDeleteEnabled() ||
		plan.ContactsDeleteEnabled() || plan.MailTrashEnabled() ||
		plan.MailMailboxesDeleteEnabled() || plan.RemindersDeleteEnabled() ||
		plan.RemindersListsDeleteEnabled() || plan.DriveDeleteEnabled()
	send = plan.MailSendEnabled() || plan.MailReplyEnabled()
	return create, update, delete, send
}

// explainYesNo renders one boolean effect as yes or no.
func explainYesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

// explainDependencies explains the one implication the plan computes itself:
// reply_message needs both mail.read and mail.send. Every other dependency is
// refused by the server loader before the preflight runs, so it reaches the
// operator as a configuration error instead.
func explainDependencies(plan mcptools.CapabilityPlan) string {
	switch {
	case !plan.MailEnabled():
		return "none"
	case plan.MailReplyEnabled():
		return "reply_message implied by mail.read + mail.send"
	case plan.MailSendEnabled() && !plan.MailReadEnabled():
		return "reply_message not registered (mail.send without mail.read)"
	case plan.MailReadEnabled() && !plan.MailSendEnabled():
		return "reply_message not registered (mail.read without mail.send)"
	default:
		return "reply_message not registered (needs mail.read and mail.send)"
	}
}

// explainScopes renders the resource scopes line from the raw variable value.
// The server loader has already validated the grammar. Only the action names
// and the resource counts are printed, never the resource values.
func explainScopes(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "not set"
	}
	var parts []string
	for _, entry := range strings.Split(raw, ";") {
		key, value, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if value == "*" {
			parts = append(parts, key+"=all")
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%d", key, len(strings.Split(value, ","))))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// explainMailSend renders the recipient policy line. The addresses themselves
// are never printed.
func explainMailSend(cfg *config.Config, plan mcptools.CapabilityPlan) string {
	if !plan.MailSendEnabled() {
		return "not granted"
	}
	if cfg.SMTPRecipientPolicy.AllowAll() {
		return "recipient policy allow-all (*)"
	}
	if cfg.SMTPRecipientPolicy.Configured() {
		return fmt.Sprintf("recipient policy set to exact addresses (%d configured, values not shown)",
			len(cfg.SMTPAllowedRecipients))
	}
	return "granted without a recipient policy"
}

// explainHelperDomains lists the domains that run through the signed macOS
// helper, in the order of the documentation.
var explainHelperDomains = []struct {
	name    string
	enabled func(mcptools.CapabilityPlan) bool
}{
	{name: "reminders", enabled: mcptools.CapabilityPlan.RemindersEnabled},
	{name: "drive", enabled: mcptools.CapabilityPlan.DriveEnabled},
	{name: "photos", enabled: mcptools.CapabilityPlan.PhotosEnabled},
}

// explainPlatformWarnings derives the platform warnings from the real preset
// table and the real plan. On a platform that is not macOS, the tokens a preset
// reserves for macOS are missing from the configuration, and a helper domain
// that the configuration does grant cannot run its helper there.
func explainPlatformWarnings(preset onboard.Preset, granted []string, plan mcptools.CapabilityPlan, goos string, mail bool) []string {
	if goos == "darwin" {
		return nil
	}
	grantedSet := make(map[string]bool, len(granted))
	for _, token := range granted {
		grantedSet[token] = true
	}
	droppedDomains := map[string]bool{}
	for _, token := range preset.Tokens("darwin", mail) {
		if grantedSet[token] {
			continue
		}
		domain, _, _ := strings.Cut(token, ".")
		droppedDomains[domain] = true
	}
	var domains []string
	for domain := range droppedDomains {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	var warnings []string
	for _, domain := range domains {
		warnings = append(warnings, fmt.Sprintf("%s: macOS-only tokens are not granted on %s", domain, goos))
	}
	for _, helper := range explainHelperDomains {
		if helper.enabled(plan) {
			warnings = append(warnings, fmt.Sprintf("%s: granted on %s, but the signed macOS helper cannot run on this platform", helper.name, goos))
		}
	}
	return warnings
}

// writeConfigExplain prints the preflight of one generated configuration. Every
// value comes from the generated environment, the loaded server configuration,
// the real capability plan, or the real tools/list serialization.
func writeConfigExplain(out io.Writer, generated onboard.Generated, cfg *config.Config, plan mcptools.CapabilityPlan, goos string, names []string, listBytes int) {
	var builder strings.Builder
	tokens := explainEnvValue(generated.Env, "ICLOUD_MCP_PERMISSIONS")
	mail := explainEnvValue(generated.Env, "ICLOUD_MCP_ENABLE_MAIL") == "true"
	granted := strings.Split(tokens, ",")

	fmt.Fprintf(&builder, "preset: %s\n", generated.Preset.Name)
	fmt.Fprintf(&builder, "host: %s\n", generated.Host.Name)
	fmt.Fprintf(&builder, "platform: %s\n", goos)
	fmt.Fprintf(&builder, "read-only: %t\n", plan.ReadOnly())
	fmt.Fprintf(&builder, "tokens: %s\n", tokens)
	builder.WriteString("domains:\n")
	for _, domain := range explainDomainGroups(plan) {
		var labels []string
		for _, group := range domain.groups {
			if group.effective {
				labels = append(labels, group.label)
			}
		}
		state := "off"
		if len(labels) > 0 {
			state = strings.Join(labels, ", ")
		}
		fmt.Fprintf(&builder, "  %s: %s\n", domain.name, state)
	}
	create, update, delete, send := explainEffects(plan)
	fmt.Fprintf(&builder, "effects: create=%s update=%s delete=%s send=%s\n",
		explainYesNo(create), explainYesNo(update), explainYesNo(delete), explainYesNo(send))
	fmt.Fprintf(&builder, "dependencies: %s\n", explainDependencies(plan))
	fmt.Fprintf(&builder, "resource-scopes: %s\n", explainScopes(explainEnvValue(generated.Env, "ICLOUD_MCP_RESOURCE_SCOPES")))
	fmt.Fprintf(&builder, "mail-send: %s\n", explainMailSend(cfg, plan))
	warnings := explainPlatformWarnings(generated.Preset, granted, plan, goos, mail)
	if len(warnings) == 0 {
		builder.WriteString("platform-warnings: none\n")
	} else {
		builder.WriteString("platform-warnings:\n")
		for _, warning := range warnings {
			fmt.Fprintf(&builder, "  %s\n", warning)
		}
	}
	fmt.Fprintf(&builder, "tools: %d\n", len(names))
	fmt.Fprintf(&builder, "tools-list-bytes: %d\n", listBytes)
	builder.WriteString("tool-names:\n")
	for _, name := range names {
		fmt.Fprintf(&builder, "  %s\n", name)
	}
	_, _ = io.WriteString(out, builder.String())
}
