package main

import (
	"context"
	"encoding/json"
	"io"
	"sync"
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
	// gate, when set, holds a write that ignores cancellation until the test
	// releases it. The test then orders the host result before the effect
	// end without a race against the wall clock.
	gate chan struct{}
	// started reports that the write began.
	started chan struct{}
	// finished reports why the write stopped: nil when it ran to completion,
	// else the context error it observed.
	finished chan error
}

func newSlowWriteService(delay time.Duration, ignoreCancel bool) *slowWriteService {
	return &slowWriteService{
		MockService:  &icloud.MockService{},
		delay:        delay,
		ignoreCancel: ignoreCancel,
		started:      make(chan struct{}, 1),
		finished:     make(chan error, 1),
	}
}

// newGatedWriteService returns a write that ignores cancellation and runs
// until release is called. Defer release in the test: a deferred call runs
// before the peer cleanup, so a failed test still ends.
func newGatedWriteService() (*slowWriteService, func()) {
	s := newSlowWriteService(0, true)
	s.gate = make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(s.gate) }) }
	return s, release
}

func (s *slowWriteService) UpdateEvent(ctx context.Context, calendarPath, uid string, up *icloud.EventUpdate) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	if s.gate != nil {
		<-s.gate
		s.finished <- nil
		return s.MockService.UpdateEvent(ctx, calendarPath, uid, up)
	}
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

// timeoutConfirmCallWithin is timeoutConfirmCall with a failsafe: the test
// fails when the host has no result after limit. Use it when a gated effect
// would otherwise hold a broken bound open forever.
func timeoutConfirmCallWithin(t *testing.T, peer *client.Client, limit time.Duration) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	type outcome struct {
		res *mcp.CallToolResult
		err error
	}
	done := make(chan outcome, 1)
	req := mcp.CallToolRequest{}
	req.Params.Name = "update_event"
	req.Params.Arguments = map[string]any{"uid": "uid-1", "calendar": "/cal/home/", "title": "New title"}
	start := time.Now()
	go func() {
		res, err := peer.CallTool(t.Context(), req)
		done <- outcome{res, err}
	}()
	select {
	case out := <-done:
		elapsed := time.Since(start)
		if out.err != nil {
			t.Fatalf("call failed after %v: %v", elapsed, out.err)
		}
		return out.res, elapsed
	case <-time.After(limit):
		t.Fatalf("host had no result after %v: the bound waited for the effect", limit)
		return nil, 0
	}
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
	// receive its real result. The upper bound is 10 times the nominal 900 ms,
	// so a loaded race run cannot trip it.
	if elapsed < 850*time.Millisecond {
		t.Fatalf("host waited %v, want the real result after about 900 ms", elapsed)
	}
	if elapsed > 10*time.Second {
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
	service, release := newGatedWriteService()
	defer release()
	peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline:       300 * time.Millisecond,
		grace:          100 * time.Millisecond,
		confirmTimeout: 2 * time.Second,
		policy:         config.ConfirmDestructive,
		answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionAccept, delay: 100 * time.Millisecond},
		service:        service,
	})
	// The answer took 100 ms of the 300 ms deadline. The effect deadline moves
	// to 400 ms, so the host hears back at about 500 ms. The effect is held
	// until release, so a result proves the bound ended the call first. The
	// failsafe is 10 times the nominal 500 ms.
	res, elapsed := timeoutConfirmCallWithin(t, peer, 5*time.Second)
	if elapsed < 420*time.Millisecond {
		t.Fatalf("host waited %v, want the extended deadline plus the grace", elapsed)
	}
	if code := timeoutConfirmCode(t, res); code != "timeout" {
		t.Fatalf("code = %q, want timeout", code)
	}
	if held := len(slots); held != 1 {
		t.Fatalf("held slots = %d, want 1 until the effect exits", held)
	}
	release()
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
	service, release := newGatedWriteService()
	defer release()
	peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline: 300 * time.Millisecond,
		grace:    100 * time.Millisecond,
		policy:   config.ConfirmOff,
		service:  service,
	})
	// The effect is held until release, so a result proves that the call
	// ended at the tool deadline plus the grace and not at the effect end.
	// The failsafe is 10 times the nominal 400 ms.
	res, elapsed := timeoutConfirmCallWithin(t, peer, 4*time.Second)
	if elapsed < 380*time.Millisecond {
		t.Fatalf("host waited %v, want the tool deadline plus the grace", elapsed)
	}
	if code := timeoutConfirmCode(t, res); code != "timeout" {
		t.Fatalf("code = %q, want timeout", code)
	}
	if got := len(slots); got != 1 {
		t.Fatalf("held slots = %d, want 1 until the handler exits", got)
	}
	release()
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
	// A late or missing answer comes 10 times or more after the 400 ms bound
	// (tool deadline plus grace). A bound that waits for the answer therefore
	// fails the 4 s check by a wide margin, and a loaded race run cannot
	// trip it. The early decline gets a long tool deadline, so its decision
	// code alone proves that it ended the call before the deadline.
	cases := []struct {
		name           string
		answer         *timeoutAnswer
		deadline       time.Duration
		confirmTimeout time.Duration
		wantCode       string
		late           bool
	}{
		{
			name:           "decline-before-the-deadline",
			answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionDecline, delay: 100 * time.Millisecond},
			deadline:       30 * time.Second,
			confirmTimeout: 30 * time.Second,
			wantCode:       "declined_by_user",
		},
		{
			name:           "decline-after-the-deadline",
			answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionDecline, delay: 20 * time.Second},
			deadline:       300 * time.Millisecond,
			confirmTimeout: 30 * time.Second,
			late:           true,
		},
		{
			name:           "cancel-after-the-deadline",
			answer:         &timeoutAnswer{action: mcp.ElicitationResponseActionCancel, delay: 20 * time.Second},
			deadline:       300 * time.Millisecond,
			confirmTimeout: 30 * time.Second,
			late:           true,
		},
		{
			name:           "unanswered",
			answer:         &timeoutAnswer{silent: true},
			deadline:       300 * time.Millisecond,
			confirmTimeout: 30 * time.Second,
			late:           true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service, release := newGatedWriteService()
			defer release()
			peer, slots := timeoutConfirmPeer(t, timeoutConfirmCase{
				deadline:       tc.deadline,
				grace:          100 * time.Millisecond,
				confirmTimeout: tc.confirmTimeout,
				policy:         config.ConfirmDestructive,
				answer:         tc.answer,
				service:        service,
			})
			// An answered decision never waits for an effect deadline, and an
			// unanswered prompt ends at the tool deadline plus the grace.
			res, elapsed := timeoutConfirmCallWithin(t, peer, 4*time.Second)
			if !res.IsError {
				t.Fatalf("a refusal returned success after %v", elapsed)
			}
			code := timeoutConfirmCode(t, res)
			if !tc.late && code != tc.wantCode {
				t.Fatalf("code = %q, want %q before the deadline", code, tc.wantCode)
			}
			select {
			case <-service.started:
				t.Fatal("a refusal started the effect")
			default:
			}
			if got := service.MutationCount(); got != 0 {
				t.Fatalf("mutations = %d, want 0 without an accept", got)
			}
			// The handler can still be on its way out when the host has the
			// result, so wait for the slot instead of reading it once. Count
			// the mutations again after the slot is free: a late effect that
			// started after the result would show here.
			timeoutSlotsDrain(t, slots)
			select {
			case <-service.started:
				t.Fatal("a refusal started the effect after the result")
			default:
			}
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
	// The effect and the tool deadline are both 30 s. A call that waits for
	// the extension instead of the grace ends about 30 s after the cancel,
	// far past the 2 s bound, which is more than 10 times the 150 ms grace.
	service := newSlowWriteService(30*time.Second, false)
	peer, _ := timeoutConfirmPeer(t, timeoutConfirmCase{
		deadline:       30 * time.Second,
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
	if after > 2*time.Second {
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
