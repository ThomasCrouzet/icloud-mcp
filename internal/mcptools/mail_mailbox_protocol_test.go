package mcptools

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// mailboxToolsPlan grants every Mail capability, including the two mailbox
// lifecycle tokens.
func mailboxToolsPlan() CapabilityPlan {
	return NewCapabilityPlanFromConfig(false, config.CapabilitySet{
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true,
	})
}

func mailboxToolsDeps(service maildomain.Service, plan CapabilityPlan, scopes config.ResourceScopes, audit *security.AuditLogger) MailDeps {
	return MailDeps{
		Service:        service,
		Audit:          audit,
		Redactor:       security.NewRedactor("mail-test-secret"),
		ResourceScopes: scopes,
		Plan:           plan,
	}
}

func TestGetThreadResolvesTheSentMailbox(t *testing.T) {
	svc := &mailToolsFakeService{listResult: maildomain.ListMailboxesResult{Mailboxes: []maildomain.Mailbox{
		{Name: "INBOX"}, {Name: "Sent", Attributes: []string{"\\Sent"}},
	}}}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	result, err := getThreadHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "INBOX", "uid_validity": 9, "uid": 2,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("get_thread failed: %s", mailToolsText(t, result))
	}
	if svc.threadInput.SentMailbox != "Sent" {
		t.Fatalf("sent mailbox = %q, want Sent", svc.threadInput.SentMailbox)
	}
	if svc.threadInput.Mailbox != "INBOX" || svc.threadInput.UID != 2 || svc.threadInput.UIDValidity != 9 {
		t.Fatalf("thread identity = %+v", svc.threadInput)
	}
}

func TestGetThreadSkipsAnUnscopedSentMailbox(t *testing.T) {
	svc := &mailToolsFakeService{listResult: maildomain.ListMailboxesResult{Mailboxes: []maildomain.Mailbox{
		{Name: "INBOX"}, {Name: "Sent", Attributes: []string{"\\Sent"}},
	}}}
	scopes, err := config.ParseResourceScopes("mail.read=INBOX")
	if err != nil {
		t.Fatal(err)
	}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), scopes, nil)
	if _, err := getThreadHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "INBOX", "uid_validity": 9, "uid": 2,
	})); err != nil {
		t.Fatal(err)
	}
	if svc.threadInput.SentMailbox != "" {
		t.Fatalf("sent mailbox = %q, want none outside the scope", svc.threadInput.SentMailbox)
	}
}

func TestGetThreadRefusesAnUnscopedMailbox(t *testing.T) {
	svc := &mailToolsFakeService{}
	scopes, err := config.ParseResourceScopes("mail.read=INBOX")
	if err != nil {
		t.Fatal(err)
	}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), scopes, nil)
	result, err := getThreadHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "Private", "uid_validity": 9, "uid": 2,
	}))
	if err != nil {
		t.Fatal(err)
	}
	// A handler-level scope refusal keeps the published validation code, as for
	// every other mailbox check before dispatch.
	payload := mailToolsJSON(t, result)
	if payload["code"] != string(maildomain.CodeValidation) || !strings.Contains(payload["message"].(string), "resource scope") {
		t.Fatalf("scope refusal payload = %v", payload)
	}
	if svc.threadCalls != 0 {
		t.Fatalf("scope refusal reached the service %d times", svc.threadCalls)
	}
}

func TestGetThreadRejectsUnsupportedArguments(t *testing.T) {
	deps := mailboxToolsDeps(&mailToolsFakeService{}, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	result, err := getThreadHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "INBOX", "uid_validity": 9, "uid": 2, "limit": 3,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.Contains(mailToolsText(t, result), "unsupported argument") {
		t.Fatalf("unsupported argument accepted: %s", mailToolsText(t, result))
	}
}

func TestGetMailQuotaReturnsBytes(t *testing.T) {
	svc := &mailToolsFakeService{quotaResult: maildomain.QuotaResult{UsedBytes: 1024, LimitBytes: 2048}}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	result, err := getMailQuotaHandler(deps)(context.Background(), mailToolsRequest(map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	payload := mailToolsJSON(t, result)
	if payload["usedBytes"] != float64(1024) || payload["limitBytes"] != float64(2048) {
		t.Fatalf("quota payload = %v", payload)
	}
}

func TestGetMailQuotaReportsAServiceError(t *testing.T) {
	svc := &mailToolsFakeService{quotaErr: &maildomain.Error{Code: maildomain.CodeProtocolError, Message: "no quota"}}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	result, err := getMailQuotaHandler(deps)(context.Background(), mailToolsRequest(map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if payload := mailToolsJSON(t, result); payload["code"] != string(maildomain.CodeProtocolError) {
		t.Fatalf("error payload = %v", payload)
	}
}

func TestCreateMailboxHandlerScopesAndAudits(t *testing.T) {
	svc := &mailToolsFakeService{createResult: maildomain.CreateMailboxResult{Name: "Projects", Delimiter: "/"}}
	var audit bytes.Buffer
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, security.NewAuditLoggerWithFormat(&audit, security.AuditFormatText))
	result, err := createMailboxHandler(deps)(context.Background(), mailToolsRequest(map[string]any{"name": "Projects"}))
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("create_mailbox failed: %s", mailToolsText(t, result))
	}
	if svc.createInput.Name != "Projects" || svc.createCalls != 1 {
		t.Fatalf("create call = %+v", svc.createInput)
	}
	record := audit.String()
	if !strings.Contains(record, "resourceType=mailbox") || !strings.Contains(record, "status=success") {
		t.Fatalf("audit record = %q", record)
	}
	if strings.Contains(record, "Projects") {
		t.Fatalf("audit record leaked a mailbox name: %q", record)
	}

	scopes, err := config.ParseResourceScopes("mail.read=INBOX")
	if err != nil {
		t.Fatal(err)
	}
	denied := mailboxToolsDeps(&mailToolsFakeService{}, mailboxToolsPlan(), scopes, nil)
	refused, err := createMailboxHandler(denied)(context.Background(), mailToolsRequest(map[string]any{"name": "Projects"}))
	if err != nil {
		t.Fatal(err)
	}
	if payload := mailToolsJSON(t, refused); payload["code"] != string(maildomain.CodeValidation) {
		t.Fatalf("scope refusal = %v", payload)
	}
}

func TestMailboxToolScopesNameTheTargets(t *testing.T) {
	scopes, err := config.ParseResourceScopes("mail.mailboxes.write=Projects;mail.mailboxes.delete=Projects")
	if err != nil {
		t.Fatal(err)
	}
	if err := authorizeMailbox(scopes, "mail.mailboxes.write", "Projects"); err != nil {
		t.Fatalf("allowed rename target refused: %v", err)
	}
	if err := authorizeMailbox(scopes, "mail.mailboxes.write", "Other"); err == nil {
		t.Fatal("an out-of-scope rename target was allowed")
	}
	if err := authorizeMailbox(scopes, "mail.mailboxes.delete", "Other"); err == nil {
		t.Fatal("an out-of-scope delete target was allowed")
	}
	// A delete scope falls back to the write scope, then to the read scope.
	writeOnly, err := config.ParseResourceScopes("mail.mailboxes.write=Projects")
	if err != nil {
		t.Fatal(err)
	}
	if err := authorizeMailbox(writeOnly, "mail.mailboxes.delete", "Projects"); err != nil {
		t.Fatalf("delete fallback refused: %v", err)
	}
	readOnly, err := config.ParseResourceScopes("mail.read=Projects")
	if err != nil {
		t.Fatal(err)
	}
	if err := authorizeMailbox(readOnly, "mail.mailboxes.write", "Projects"); err != nil {
		t.Fatalf("write fallback to read refused: %v", err)
	}
	if err := authorizeMailbox(readOnly, "mail.mailboxes.write", "Other"); err == nil {
		t.Fatal("write fallback to read allowed another name")
	}
}

func TestDeleteMailboxHandlerRequiresTheExactName(t *testing.T) {
	svc := &mailToolsFakeService{}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	result, err := deleteMailboxHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"name": "Projects", "confirm_name": "Other",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || svc.deleteCalls != 0 {
		t.Fatalf("mismatched confirmation reached the service: %s", mailToolsText(t, result))
	}
	ok, err := deleteMailboxHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"name": "Projects", "confirm_name": "Projects",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if ok.IsError || svc.deleteCalls != 1 || svc.deleteInput.ConfirmName != "Projects" {
		t.Fatalf("confirmed delete = %s calls=%d", mailToolsText(t, ok), svc.deleteCalls)
	}
}

func TestRenameMailboxHandlerRejectsAnUnchangedName(t *testing.T) {
	svc := &mailToolsFakeService{}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	result, err := renameMailboxHandler(deps)(context.Background(), mailToolsRequest(map[string]any{
		"name": "Projects", "new_name": "Projects",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || svc.renameCalls != 0 {
		t.Fatalf("unchanged rename reached the service: %s", mailToolsText(t, result))
	}
}

func TestMailboxToolsFollowTheirOwnTokens(t *testing.T) {
	for _, test := range []struct {
		name string
		set  config.CapabilitySet
		want []string
	}{
		{"read only", config.CapabilitySet{MailRead: true},
			[]string{"get_message", "get_thread", "list_mailboxes", "search_messages"}},
		{"write only", config.CapabilitySet{MailRead: true, MailMailboxesWrite: true},
			[]string{"create_mailbox", "get_message", "get_thread", "list_mailboxes", "rename_mailbox", "search_messages"}},
		{"delete only", config.CapabilitySet{MailRead: true, MailMailboxesDelete: true},
			[]string{"delete_mailbox", "get_message", "get_thread", "list_mailboxes", "search_messages"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := server.NewMCPServer("mail-test", "test", server.WithToolCapabilities(false))
			plan := NewCapabilityPlanFromConfig(false, test.set)
			got := RegisterMail(s, MailDeps{
				Service: &mailToolsFakeService{}, Redactor: security.NewRedactor("mail-test-secret"),
				Plan: plan,
			}, true, false, false, false, false)
			want := append(append([]string(nil), test.want...), "get_mail_quota")
			if strings.Join(sortedCopy(got), ",") != strings.Join(sortedCopy(want), ",") {
				t.Fatalf("registered = %v, want %v", got, want)
			}
		})
	}
}

func sortedCopy(values []string) []string {
	out := append([]string(nil), values...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func TestSetMessageFlagsHandlerAcceptsOneColor(t *testing.T) {
	svc := &mailToolsFakeService{}
	deps := mailboxToolsDeps(svc, mailboxToolsPlan(), config.ResourceScopes{}, nil)
	handler := setMessageFlagsHandler(deps)
	result, err := handler(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "INBOX", "uid_validity": 9, "uid": 2, "operation": "add", "color": "purple",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("color-only call failed: %s", mailToolsText(t, result))
	}
	if svc.flagsInput.Color != maildomain.ColorPurple || len(svc.flagsInput.Flags) != 0 {
		t.Fatalf("flags input = %+v", svc.flagsInput)
	}
	none, err := handler(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "INBOX", "uid_validity": 9, "uid": 2, "operation": "add",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if payload := mailToolsJSON(t, none); payload["code"] != string(maildomain.CodeValidation) {
		t.Fatalf("empty flag request = %v", payload)
	}
	unknown, err := handler(context.Background(), mailToolsRequest(map[string]any{
		"mailbox": "INBOX", "uid_validity": 9, "uid": 2, "operation": "add",
		"flags": []any{"seen", "deleted"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if payload := mailToolsJSON(t, unknown); payload["code"] != string(maildomain.CodeValidation) {
		t.Fatalf("unsupported flag = %v", payload)
	}
}

func TestMailboxToolAnnotations(t *testing.T) {
	readOnly := []mcp.Tool{newGetThreadTool(), newGetMailQuotaTool()}
	for _, tool := range readOnly {
		if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not read-only", tool.Name)
		}
		if tool.Annotations.IdempotentHint == nil || !*tool.Annotations.IdempotentHint {
			t.Errorf("%s is not idempotent", tool.Name)
		}
		if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
			t.Errorf("%s claims a destructive effect", tool.Name)
		}
	}
	create := newCreateMailboxTool()
	rename := newRenameMailboxTool()
	for _, tool := range []mcp.Tool{create, rename} {
		if tool.Annotations.ReadOnlyHint == nil || *tool.Annotations.ReadOnlyHint {
			t.Errorf("%s claims to be read-only", tool.Name)
		}
		if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
			t.Errorf("%s claims a destructive effect", tool.Name)
		}
	}
	remove := newDeleteMailboxTool()
	if remove.Annotations.DestructiveHint == nil || !*remove.Annotations.DestructiveHint {
		t.Error("delete_mailbox does not declare its destructive effect")
	}
}
