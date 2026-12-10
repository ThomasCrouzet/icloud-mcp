package main

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// These tests drive the production timeout middleware and the real
// confirmation layer with small durations. They assert what the host receives,
// which is the contract docs/security.md, docs/agent-hosts.md, and
// docs/error-codes.md state.

// slowWriteService delays the one Calendar write of a call, so a test can run
// an effect that outlives the caller deadline. ignoreCancel models backend I/O
// that keeps running after the caller gave up, which is the case the middleware
// bound exists for.
type slowWriteService struct {
	*icloud.MockService
	delay        time.Duration
	ignoreCancel bool
	// finished reports why the write stopped: nil when it ran to completion,
	// else the context error it observed.
	finished chan error
}

func newSlowWriteService(delay time.Duration, ignoreCancel bool) *slowWriteService {
	return &slowWriteService{
		MockService:  &icloud.MockService{},
		delay:        delay,
		ignoreCancel: ignoreCancel,
		finished:     make(chan error, 1),
	}
}

func (s *slowWriteService) UpdateEvent(ctx context.Context, calendarPath, uid string, up *icloud.EventUpdate) error {
	timer := time.NewTimer(s.delay)
	defer timer.Stop()
	if s.ignoreCancel {
		<-timer.C
		s.finished <- nil
		return s.MockService.UpdateEvent(ctx, calendarPath, uid, up)
	}
	select {
	case <-timer.C:
		s.finished <- nil
	case <-ctx.Done():
		s.finished <- ctx.Err()
		return ctx.Err()
	}
	return s.MockService.UpdateEvent(ctx, calendarPath, uid, up)
}

// timeoutAnswer is a host decision that can arrive late, or never.
type timeoutAnswer struct {
	action mcp.ElicitationResponseAction
	delay  time.Duration
	silent bool
}

func (h *timeoutAnswer) Elicit(ctx context.Context, _ mcp.ElicitationRequest) (*mcp.ElicitationResult, error) {
	if h.silent {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if h.delay > 0 {
		timer := time.NewTimer(h.delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &mcp.ElicitationResult{ElicitationResponse: mcp.ElicitationResponse{
		Action:  h.action,
		Content: map[string]any{"confirm": true},
	}}, nil
}

type timeoutConfirmCase struct {
	deadline       time.Duration
	grace          time.Duration
	confirmTimeout time.Duration
	policy         config.ConfirmPolicy
	answer         *timeoutAnswer
	service        *slowWriteService
}

// timeoutConfirmPeer starts the production server stack with a short tool
// deadline and returns the in-process host that answers the prompt.
func timeoutConfirmPeer(t *testing.T, c timeoutConfirmCase) (*client.Client, chan struct{}) {
	t.Helper()
	plan := mcptools.NewCapabilityPlan(false, false, false, false, false)
	red := security.NewRedactor("synthetic-confirm-secret")
	slots := make(chan struct{}, 2)
	s := newMCPServerWithLimit(red, plan, c.deadline, c.grace, slots)
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:         c.service,
		Audit:           security.NewAuditLogger(io.Discard),
		Redactor:        red,
		DefaultLocation: time.UTC,
		ConfirmEffects:  c.policy,
		ConfirmTimeout:  c.confirmTimeout,
	}, plan)
	peer, err := client.NewInProcessClientWithOptions(s, client.WithElicitationHandler(c.answer))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	if err := peer.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = "2025-11-25"
	init.Params.ClientInfo = mcp.Implementation{Name: "timeout-confirm", Version: "test"}
	if _, err := peer.Initialize(t.Context(), init); err != nil {
		t.Fatal(err)
	}
	return peer, slots
}

// timeoutConfirmCall sends one covered update and returns its result and how
// long the host waited for it.
func timeoutConfirmCall(t *testing.T, peer *client.Client, ctx context.Context) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Name = "update_event"
	req.Params.Arguments = map[string]any{"uid": "uid-1", "calendar": "/cal/home/", "title": "New title"}
	start := time.Now()
	res, err := peer.CallTool(ctx, req)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("call failed after %v: %v", elapsed, err)
	}
	return res, elapsed
}

// timeoutConfirmCode returns the structured error code of a result, or an empty
// string for a success.
func timeoutConfirmCode(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil || len(res.Content) != 1 {
		t.Fatalf("result = %+v, want one content item", res)
	}
	text, ok := mcp.AsTextContent(res.Content[0])
	if !ok {
		t.Fatalf("non-text result: %+v", res)
	}
	var payload struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(text.Text), &payload); err != nil {
		if res.IsError {
			t.Fatalf("error result is not JSON: %q", text.Text)
		}
		return ""
	}
	return payload.Code
}

func timeoutSlotsDrain(t *testing.T, slots chan struct{}) {
	t.Helper()
	limit := time.Now().Add(3 * time.Second)
	for len(slots) != 0 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	if len(slots) != 0 {
		t.Fatalf("handler slot was not released: %d held", len(slots))
	}
}

// TestAcceptedEffectResultReachesTheHost is the host-visible contract of item 3:
// a slow accept moves the effect deadline past the caller deadline, and the
// middleware waits for that effect instead of answering with the synthetic
// timeout while the write keeps running.
func TestAcceptedEffectResultReachesTheHost(t *testing.T) {
	service := newSlowWriteService(500*time.Millisecond, false)
	peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline:       600 * time.Millisecond,
		grace:          200 * time.Millisecond,
		confirmTimeout: 2 * time.Second,
		policy:         config.ConfirmDestructive,
		answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionAccept, delay: 400 * time.Millisecond},
		service:        service,
	})
	res, elapsed := timeoutConfirmCall(t, peer, t.Context())
	// The answer took 400 ms of the 600 ms deadline, so 200 ms were left plus
	// the 200 ms grace: 400 ms. The effect needs 500 ms and the host must still
	// receive its real result.
	if elapsed < 850*time.Millisecond {
		t.Fatalf("host waited %v, want the real result after about 900 ms", elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("host waited %v, want the extended deadline plus the grace", elapsed)
	}
	if res.IsError {
		t.Fatalf("host received code %q, want the real effect result", timeoutConfirmCode(t, res))
	}
	if got := service.MutationCount(); got != 1 {
		t.Fatalf("mutations = %d, want 1", got)
	}
	select {
	case err := <-service.finished:
		if err != nil {
			t.Fatalf("the effect ended with %v, want completion", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the effect never finished")
	}
	timeoutSlotsDrain(t, slots)
	t.Logf("host_waited=%v result=real", elapsed)
}

// TestEffectSlowerThanTheExtendedDeadlineEndsInTimeout proves the bound still
// exists: an effect that outruns the moved deadline ends in the synthetic
// timeout at the grace of that deadline, and it keeps its handler slot until it
// exits.
func TestEffectSlowerThanTheExtendedDeadlineEndsInTimeout(t *testing.T) {
	service := newSlowWriteService(1500*time.Millisecond, true)
	peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline:       300 * time.Millisecond,
		grace:          100 * time.Millisecond,
		confirmTimeout: 2 * time.Second,
		policy:         config.ConfirmDestructive,
		answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionAccept, delay: 100 * time.Millisecond},
		service:        service,
	})
	res, elapsed := timeoutConfirmCall(t, peer, t.Context())
	// The answer took 100 ms of the 300 ms deadline. The effect deadline moves
	// to 400 ms, so the host hears back at about 500 ms.
	if elapsed < 420*time.Millisecond {
		t.Fatalf("host waited %v, want the extended deadline plus the grace", elapsed)
	}
	if elapsed > 1100*time.Millisecond {
		t.Fatalf("host waited %v, want the bound near 500 ms", elapsed)
	}
	if code := timeoutConfirmCode(t, res); code != "timeout" {
		t.Fatalf("code = %q, want timeout", code)
	}
	if held := len(slots); held != 1 {
		t.Fatalf("held slots = %d, want 1 until the effect exits", held)
	}
	select {
	case err := <-service.finished:
		if err != nil {
			t.Fatalf("the effect ended with %v, want completion", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the effect never finished")
	}
	timeoutSlotsDrain(t, slots)
	t.Logf("host_waited=%v retained_until_completion=true", elapsed)
}

// TestUnconfirmedHandlerKeepsTheOriginalBound is the control: without a
// confirmation there is nothing to extend, so the call still ends at the tool
// deadline plus the grace.
func TestUnconfirmedHandlerKeepsTheOriginalBound(t *testing.T) {
	service := newSlowWriteService(1500*time.Millisecond, true)
	peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline: 300 * time.Millisecond,
		grace:    100 * time.Millisecond,
		policy:   config.ConfirmOff,
		service:  service,
	})
	res, elapsed := timeoutConfirmCall(t, peer, t.Context())
	if elapsed < 380*time.Millisecond {
		t.Fatalf("host waited %v, want the tool deadline plus the grace", elapsed)
	}
	if elapsed > 700*time.Millisecond {
		t.Fatalf("host waited %v, want no extension", elapsed)
	}
	if code := timeoutConfirmCode(t, res); code != "timeout" {
		t.Fatalf("code = %q, want timeout", code)
	}
	if got := len(slots); got != 1 {
		t.Fatalf("held slots = %d, want 1 until the handler exits", got)
	}
	select {
	case err := <-service.finished:
		if err != nil {
			t.Fatalf("the effect ended with %v, want completion", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the effect never finished")
	}
	timeoutSlotsDrain(t, slots)
}

// TestDeclinedAndUnansweredConfirmationsNeverExtend proves that only an accept
// can move the deadline: a decline, a cancel, and a prompt nobody answers all
// end within the tool deadline plus the grace, and none of them runs an effect.
func TestDeclinedAndUnansweredConfirmationsNeverExtend(t *testing.T) {
	cases := []struct {
		name           string
		answer         *timeoutAnswer
		confirmTimeout time.Duration
		wantCode       string
		late           bool
	}{
		{
			name:           "decline-before-the-deadline",
			answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionDecline, delay: 100 * time.Millisecond},
			confirmTimeout: 2 * time.Second,
			wantCode:       "declined_by_user",
		},
		{
			name:           "decline-after-the-deadline",
			answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionDecline, delay: 500 * time.Millisecond},
			confirmTimeout: 2 * time.Second,
			late:           true,
		},
		{
			name:           "cancel-after-the-deadline",
			answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionCancel, delay: 500 * time.Millisecond},
			confirmTimeout: 2 * time.Second,
			late:           true,
		},
		{
			name:           "unanswered",
			answer:         &timeoutAnswer{silent: true},
			confirmTimeout: 2 * time.Second,
			late:           true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := newSlowWriteService(1500*time.Millisecond, true)
			peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
				deadline:       300 * time.Millisecond,
				grace:          100 * time.Millisecond,
				confirmTimeout: tc.confirmTimeout,
				policy:         config.ConfirmDestructive,
				answer:         tc.answer,
				service:        service,
			})
			res, elapsed := timeoutConfirmCall(t, peer, t.Context())
			if !res.IsError {
				t.Fatalf("a refusal returned success after %v", elapsed)
			}
			if code := timeoutConfirmCode(t, res); code != tc.wantCode && !tc.late {
				t.Fatalf("code = %q, want %q", code, tc.wantCode)
			}
			// An answered decision never waits for an effect deadline, and an
			// unanswered prompt ends at the tool deadline plus the grace.
			if elapsed > 700*time.Millisecond {
				t.Fatalf("host waited %v, want no extension", elapsed)
			}
			if !tc.late && elapsed > 290*time.Millisecond {
				t.Fatalf("host waited %v, want the decision result before the deadline", elapsed)
			}
			if got := service.MutationCount(); got != 0 {
				t.Fatalf("mutations = %d, want 0 without an accept", got)
			}
			// The handler can still be on its way out when the host has the
			// result, so wait for the slot instead of reading it once. Count
			// the mutations again after the slot is free: a late effect that
			// started after the result would show here.
			timeoutSlotsDrain(t, slots)
			if got := service.MutationCount(); got != 0 {
				t.Fatalf("mutations = %d after the handler exit, want 0 without an accept", got)
			}
		})
	}
}

// TestCanceledCallEndsWithoutWaitingForTheExtension proves a real caller
// cancellation still stops the effect and ends the call after the grace,
// instead of waiting for the extended effect deadline.
func TestCanceledCallEndsWithoutWaitingForTheExtension(t *testing.T) {
	service := newSlowWriteService(1500*time.Millisecond, false)
	peer, _ := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline:       5 * time.Second,
		grace:          150 * time.Millisecond,
		confirmTimeout: 2 * time.Second,
		policy:         config.ConfirmDestructive,
		answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionAccept, delay: 100 * time.Millisecond},
		service:        service,
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := make(chan time.Time, 1)
	go func() {
		time.Sleep(400 * time.Millisecond)
		canceled <- time.Now()
		cancel()
	}()
	req := mcp.CallToolRequest{}
	req.Params.Name = "update_event"
	req.Params.Arguments = map[string]any{"uid": "uid-1", "calendar": "/cal/home/", "title": "New title"}
	res, err := peer.CallTool(ctx, req)
	stopped := time.Now()
	if err != nil {
		t.Fatalf("call failed: %v", err)
	}
	after := stopped.Sub(<-canceled)
	if after > 900*time.Millisecond {
		t.Fatalf("call ended %v after the cancel, want the grace only", after)
	}
	select {
	case err := <-service.finished:
		if err == nil {
			t.Fatal("a canceled call let the effect complete")
		}
		if err != context.Canceled {
			t.Fatalf("the effect ended with %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancellation never reached the effect")
	}
	if res == nil || len(res.Content) == 0 {
		t.Fatal("a canceled call returned no result")
	}
	t.Logf("ended_after_cancel=%v effect=canceled", after)
}
