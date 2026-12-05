package mcptools

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// noRequestDoer fails the test if the Calendar client reaches the network. A
// sync token this process did not seal must be refused locally.
type noRequestDoer struct{ calls int }

func (d *noRequestDoer) Do(*http.Request) (*http.Response, error) {
	d.calls++
	return nil, errors.New("unexpected Calendar request")
}

func changesDeps(t *testing.T, service icloud.Service, scopes string) Deps {
	t.Helper()
	return Deps{
		Service:         service,
		Audit:           security.NewAuditLogger(&discardWriter{}),
		Redactor:        security.NewRedactor("unused-secret"),
		DefaultLocation: time.UTC,
		ResourceScopes:  mustScopes(t, scopes),
	}
}

// TestGetCalendarChangesBaselineAndChanges covers both shapes of the tool
// result: a baseline carries a token and no items, an incremental call carries
// the changed events, the deleted UIDs, and the next token.
func TestGetCalendarChangesBaselineAndChanges(t *testing.T) {
	start := time.Date(2027, 3, 10, 9, 0, 0, 0, time.UTC)
	service := &icloud.MockService{
		SyncBaselineToken: "baseline-token",
		SyncResult: icloud.CalendarSyncResult{
			SyncToken: "next-token",
			Changes: []icloud.CalendarChange{{
				UID: "uid-changed", ETag: `"e2"`, Title: "Changed fixture",
				StartTime: start, EndTime: start.Add(time.Hour), Status: "CONFIRMED",
			}},
			Deleted:  []string{"uid-deleted"},
			Warnings: []string{"one warning"},
		},
	}
	handler := getCalendarChangesHandler(changesDeps(t, service, ""))

	baseline := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/home/"})
	payload := decodedPayload(t, baseline)
	if baseline.IsError {
		t.Fatalf("baseline: %s", resultText(t, baseline))
	}
	if payload["baseline"] != true || payload["syncToken"] != "baseline-token" {
		t.Fatalf("baseline payload = %v", payload)
	}
	if payload["count"] != float64(0) || len(payload["changes"].([]any)) != 0 {
		t.Fatalf("baseline returned items: %v", payload)
	}

	changes := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/home/", "sync_token": "baseline-token"})
	if changes.IsError {
		t.Fatalf("changes: %s", resultText(t, changes))
	}
	payload = decodedPayload(t, changes)
	if payload["syncToken"] != "next-token" || payload["count"] != float64(1) {
		t.Fatalf("changes payload = %v", payload)
	}
	change := payload["changes"].([]any)[0].(map[string]any)
	if change["uid"] != "uid-changed" || change["etag"] != `"e2"` || change["start"] != "2027-03-10T09:00:00+00:00" {
		t.Fatalf("change = %v", change)
	}
	deleted := payload["deletedUids"].([]any)
	if len(deleted) != 1 || deleted[0] != "uid-deleted" {
		t.Fatalf("deletedUids = %v", payload["deletedUids"])
	}
	if service.LastSyncToken != "baseline-token" {
		t.Fatalf("the tool did not pass the token: %q", service.LastSyncToken)
	}
}

// TestGetCalendarChangesReportsSyncTokenInvalid proves the public error code and
// the recovery detail reach the caller unchanged.
func TestGetCalendarChangesReportsSyncTokenInvalid(t *testing.T) {
	typed := icloud.NewError(icloud.CodeSyncTokenInvalid, http.StatusForbidden, "the sync_token is not valid for this calendar", nil)
	typed.Details = map[string]string{"recovery": "call again without sync_token"}
	service := &icloud.MockService{SyncErr: typed}
	handler := getCalendarChangesHandler(changesDeps(t, service, ""))

	result := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/home/", "sync_token": "stale"})
	if !result.IsError {
		t.Fatal("an invalid sync token was accepted")
	}
	payload := decodedPayload(t, result)
	if payload["code"] != string(icloud.CodeSyncTokenInvalid) {
		t.Fatalf("code = %v", payload["code"])
	}
	details, _ := payload["details"].(map[string]any)
	if details["recovery"] == "" {
		t.Fatalf("no recovery guidance: %v", payload)
	}
}

// TestGetCalendarChangesRefusesForeignTokenBeforeNetwork drives the real
// Calendar client: a token sealed for another calendar is refused with
// sync_token_invalid and no request.
func TestGetCalendarChangesRefusesForeignTokenBeforeNetwork(t *testing.T) {
	doer := &noRequestDoer{}
	client := icloud.NewClient(doer, "https://caldav.icloud.com", func(host string) bool { return host == "caldav.icloud.com" })
	handler := getCalendarChangesHandler(changesDeps(t, client, ""))

	result := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/allowed/", "sync_token": "not-a-sealed-token"})
	if !result.IsError {
		t.Fatal("a foreign token was accepted")
	}
	payload := decodedPayload(t, result)
	if payload["code"] != string(icloud.CodeSyncTokenInvalid) {
		t.Fatalf("code = %v", payload["code"])
	}
	if doer.calls != 0 {
		t.Fatalf("a refused token reached the network: %d calls", doer.calls)
	}

	foreign := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/allowed/", "sync_token": contractOtherCalendarToken()})
	if !foreign.IsError || decodedPayload(t, foreign)["code"] != string(icloud.CodeSyncTokenInvalid) {
		t.Fatalf("a token from another calendar was not refused: %s", resultText(t, foreign))
	}
	if doer.calls != 0 {
		t.Fatalf("a foreign token reached the network: %d calls", doer.calls)
	}
}

// TestGetCalendarChangesPagesWithAContinuation proves the tool surface of a
// truncated page: no syncToken, a continuation, and truncation guidance, and
// the continuation reaches the service unchanged on the next call.
func TestGetCalendarChangesPagesWithAContinuation(t *testing.T) {
	service := &icloud.MockService{
		SyncResult: icloud.CalendarSyncResult{
			Continuation: "sealed-continuation",
			Truncated:    true,
			Changes:      []icloud.CalendarChange{{UID: "uid-1", ETag: `"e1"`}},
			Warnings:     []string{"the change set is larger than one page"},
		},
	}
	handler := getCalendarChangesHandler(changesDeps(t, service, ""))

	result := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/home/", "sync_token": "baseline-token"})
	if result.IsError {
		t.Fatalf("truncated page: %s", resultText(t, result))
	}
	payload := decodedPayload(t, result)
	if payload["truncated"] != true || payload["continuation"] != "sealed-continuation" || payload["syncToken"] != nil {
		t.Fatalf("truncated page payload = %v", payload)
	}

	next := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/home/", "continuation": "sealed-continuation"})
	if next.IsError {
		t.Fatalf("continuation call: %s", resultText(t, next))
	}
	if service.LastSyncContinuation != "sealed-continuation" || service.LastSyncToken != "" {
		t.Fatalf("the tool did not pass the continuation alone: token %q continuation %q",
			service.LastSyncToken, service.LastSyncContinuation)
	}
}

// TestGetCalendarChangesRefusesTokenAndContinuationTogether proves the two
// inputs are mutually exclusive and that the refusal happens before the
// service runs.
func TestGetCalendarChangesRefusesTokenAndContinuationTogether(t *testing.T) {
	service := &icloud.MockService{}
	handler := getCalendarChangesHandler(changesDeps(t, service, ""))

	result := callCollectionTool(t, handler, map[string]any{
		"calendar":     "/cal/home/",
		"sync_token":   "baseline-token",
		"continuation": "sealed-continuation",
	})
	if !result.IsError {
		t.Fatal("the tool accepted sync_token and continuation together")
	}
	if decodedPayload(t, result)["code"] != string(icloud.CodeValidation) {
		t.Fatalf("code = %v", decodedPayload(t, result)["code"])
	}
	if service.SyncCallCount != 0 {
		t.Fatalf("a refused call reached the service %d times", service.SyncCallCount)
	}
}

// TestGetCalendarChangesTrimsAnOversizedResult proves the 256 KiB budget: the
// change list is dropped and the token is withheld, so the caller cannot skip
// the omitted changes.
func TestGetCalendarChangesTrimsAnOversizedResult(t *testing.T) {
	changes := make([]icloud.CalendarChange, 0, 2000)
	for i := 0; i < 2000; i++ {
		changes = append(changes, icloud.CalendarChange{
			UID:       strings.Repeat("u", 200),
			Title:     strings.Repeat("t", 200),
			StartTime: time.Date(2027, 3, 10, 9, 0, 0, 0, time.UTC),
			EndTime:   time.Date(2027, 3, 10, 10, 0, 0, 0, time.UTC),
		})
	}
	service := &icloud.MockService{SyncResult: icloud.CalendarSyncResult{
		SyncToken: "next-token", Continuation: "sealed-continuation", Changes: changes,
	}}
	handler := getCalendarChangesHandler(changesDeps(t, service, ""))

	result := callCollectionTool(t, handler, map[string]any{"calendar": "/cal/home/", "sync_token": "baseline-token"})
	if result.IsError {
		t.Fatalf("oversized result: %s", resultText(t, result))
	}
	if len(resultText(t, result)) > maxCalendarResultBytes {
		t.Fatalf("result is %d bytes", len(resultText(t, result)))
	}
	payload := decodedPayload(t, result)
	if payload["truncated"] != true || payload["syncToken"] != nil || payload["count"] != float64(0) {
		t.Fatalf("oversized payload was not trimmed safely: %v", payload)
	}
	if payload["continuation"] != nil {
		t.Fatalf("a trimmed result kept a continuation: %v", payload)
	}
	if len(payload["warnings"].([]any)) == 0 {
		t.Fatal("no warning about the trimmed result")
	}
}

// TestGetCalendarChangesIsPartOfTheReadSurface proves the annotation contract:
// a read-only, idempotent, non-destructive tool in the default surface.
func TestGetCalendarChangesAnnotations(t *testing.T) {
	tool := newGetCalendarChangesTool()
	if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
		t.Fatal("get_calendar_changes is not read-only")
	}
	if tool.Annotations.IdempotentHint == nil || !*tool.Annotations.IdempotentHint {
		t.Fatal("get_calendar_changes is not idempotent")
	}
	if tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
		t.Fatal("get_calendar_changes is marked destructive")
	}
	names := calendarReadToolNames()
	found := false
	for _, name := range names {
		found = found || name == "get_calendar_changes"
	}
	if !found {
		t.Fatalf("get_calendar_changes is absent from the Calendar read surface: %v", names)
	}
}
