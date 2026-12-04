package mcptools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

func searchEventsErrorCode(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected an error result, got %s", resultText(t, res))
	}
	var payload struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(resultText(t, res)), &payload); err != nil {
		t.Fatalf("error payload is not JSON: %v", err)
	}
	return payload.Code
}

// TestSearchEventsCancelledContextReturnsTimeout covers issue #256: a done
// context returns the public timeout code and makes no Calendar request.
func TestSearchEventsCancelledContextReturnsTimeout(t *testing.T) {
	cases := map[string]map[string]any{
		"explicit calendar": {"start": "2026-07-01T00:00:00Z", "end": "2026-07-08T00:00:00Z", "calendar": "/cal/home/"},
		"discovery":         {"start": "2026-07-01T00:00:00Z", "end": "2026-07-08T00:00:00Z"},
	}
	for name, args := range cases {
		for _, deadline := range []bool{false, true} {
			svc := &icloud.MockService{
				Calendars: []icloud.Calendar{{Path: "/cal/home/", Name: "Home"}},
				Events:    []icloud.Event{{UID: "1", Title: "Meeting", StartTime: time.Date(2026, 7, 2, 9, 0, 0, 0, time.UTC), EndTime: time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)}},
			}
			ctx, cancel := context.WithCancel(context.Background())
			if deadline {
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			}
			cancel()
			res, err := searchEventsHandler(testDeps(svc))(ctx, newReq(args))
			if err != nil {
				t.Fatalf("%s: unexpected protocol error: %v", name, err)
			}
			if code := searchEventsErrorCode(t, res); code != string(icloud.CodeTimeout) {
				t.Fatalf("%s (deadline=%v): code = %q, want %q: %s", name, deadline, code, icloud.CodeTimeout, resultText(t, res))
			}
			if svc.ListCallCount != 0 || svc.SearchCallCount != 0 {
				t.Fatalf("%s (deadline=%v): cancelled search reached the service: list=%d search=%d",
					name, deadline, svc.ListCallCount, svc.SearchCallCount)
			}
		}
	}
}

// TestSearchEventsValidationKeepsPriorityOverCancelledContext checks that
// argument and scope errors are reported before the timeout.
func TestSearchEventsValidationKeepsPriorityOverCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	svc := &icloud.MockService{}
	res, err := searchEventsHandler(testDeps(svc))(ctx, newReq(map[string]any{
		"start": "not a date", "end": "2026-07-08T00:00:00Z",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if code := searchEventsErrorCode(t, res); code == string(icloud.CodeTimeout) {
		t.Fatalf("invalid date returned %q, want a validation error", code)
	}

	deps := testDeps(svc)
	deps.ResourceScopes = mustScopes(t, "calendar.read=/cal/work/")
	res, err = searchEventsHandler(deps)(ctx, newReq(map[string]any{
		"start": "2026-07-01T00:00:00Z", "end": "2026-07-08T00:00:00Z", "calendar": "/cal/home/",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if code := searchEventsErrorCode(t, res); code != string(icloud.CodeAuthorization) {
		t.Fatalf("out-of-scope calendar code = %q, want %q", code, icloud.CodeAuthorization)
	}
	if svc.ListCallCount != 0 || svc.SearchCallCount != 0 {
		t.Fatalf("invalid requests reached the service: list=%d search=%d", svc.ListCallCount, svc.SearchCallCount)
	}
}

// cancellingSearchService cancels the request context inside the first
// SearchEvents call, so the cancellation happens during the search.
type cancellingSearchService struct {
	*icloud.MockService
	cancel context.CancelFunc
}

func (s *cancellingSearchService) SearchEvents(ctx context.Context, path string, start, end time.Time, opts *icloud.SearchOptions) (icloud.SearchResult, error) {
	s.cancel()
	return s.MockService.SearchEvents(ctx, path, start, end, opts)
}

// TestSearchEventsCancelledDuringSearchReturnsTimeout covers the check after
// the search: a context cancelled during the search still gives timeout.
func TestSearchEventsCancelledDuringSearchReturnsTimeout(t *testing.T) {
	for _, args := range []map[string]any{
		{"start": "2026-07-01T00:00:00Z", "end": "2026-07-08T00:00:00Z", "calendar": "/cal/home/"},
		{"start": "2026-07-01T00:00:00Z", "end": "2026-07-08T00:00:00Z"},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		svc := &cancellingSearchService{MockService: &icloud.MockService{
			Calendars: []icloud.Calendar{{Path: "/cal/home/", Name: "Home"}},
		}, cancel: cancel}
		deps := testDeps(svc.MockService)
		deps.Service = svc
		res, err := searchEventsHandler(deps)(ctx, newReq(args))
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if code := searchEventsErrorCode(t, res); code != string(icloud.CodeTimeout) {
			t.Fatalf("args %v: code = %q, want %q: %s", args, code, icloud.CodeTimeout, resultText(t, res))
		}
	}
}

// TestSearchEventsMalformedCursorKeepsPriorityOverCancelledContext checks that
// cursor validation runs before the context check.
func TestSearchEventsMalformedCursorKeepsPriorityOverCancelledContext(t *testing.T) {
	svc := &icloud.MockService{Calendars: []icloud.Calendar{{Path: "/cal/a/"}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := searchEventsHandler(testDeps(svc))(ctx, newReq(cursorBaseArgs("/cal/a/", 2, 0, "not-a-cursor")))
	if err != nil {
		t.Fatal(err)
	}
	if code := searchEventsErrorCode(t, res); code != string(icloud.CodeValidation) {
		t.Fatalf("code = %q, want %q: %s", code, icloud.CodeValidation, resultText(t, res))
	}
	if svc.ListCallCount != 0 || svc.SearchCallCount != 0 {
		t.Fatalf("malformed cursor reached the service: list=%d search=%d", svc.ListCallCount, svc.SearchCallCount)
	}
}

// TestFindFreeSlotsCancelledContextReturnsTimeout checks the same contract for
// find_free_slots, which shares the calendar selection code.
func TestFindFreeSlotsCancelledContextReturnsTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	base := map[string]any{"start": "2026-07-01T09:00:00Z", "end": "2026-07-03T00:00:00Z", "duration_minutes": float64(60)}
	for _, selection := range []map[string]any{{}, {"calendar": "/cal/home/"}, {"calendars": "/cal/home/,/cal/work/"}} {
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		for k, v := range selection {
			args[k] = v
		}
		svc := &icloud.MockService{Calendars: []icloud.Calendar{{Path: "/cal/home/", Name: "Home"}}}
		res, err := findFreeSlotsHandler(testDeps(svc))(ctx, newReq(args))
		if err != nil {
			t.Fatal(err)
		}
		if code := searchEventsErrorCode(t, res); code != string(icloud.CodeTimeout) {
			t.Fatalf("selection %v: code = %q, want %q: %s", selection, code, icloud.CodeTimeout, resultText(t, res))
		}
		if svc.ListCallCount != 0 || svc.SearchCallCount != 0 {
			t.Fatalf("selection %v reached the service: list=%d search=%d", selection, svc.ListCallCount, svc.SearchCallCount)
		}
	}
	svc := &icloud.MockService{}
	bad := map[string]any{"calendar": "../bad"}
	for k, v := range base {
		bad[k] = v
	}
	res, err := findFreeSlotsHandler(testDeps(svc))(ctx, newReq(bad))
	if err != nil {
		t.Fatal(err)
	}
	if code := searchEventsErrorCode(t, res); code != string(icloud.CodeValidation) {
		t.Fatalf("invalid path code = %q, want %q", code, icloud.CodeValidation)
	}
}
