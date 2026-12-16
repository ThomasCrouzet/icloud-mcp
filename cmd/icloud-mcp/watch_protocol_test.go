package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
	"github.com/ThomasCrouzet/icloud-mcp/internal/watch"
)

const watchCalendarURI = "icloud://calendar/1234/calendars/home/"

// scriptedSource is a change source a test fires by hand.
type scriptedSource struct {
	mu      sync.Mutex
	changed func()
	started chan struct{}
	stopped chan struct{}
	uris    []string
}

func newScriptedSource() *scriptedSource {
	return &scriptedSource{started: make(chan struct{}, 4), stopped: make(chan struct{}, 4)}
}

func (s *scriptedSource) Watch(ctx context.Context, id string, changed func()) error {
	s.mu.Lock()
	s.changed = changed
	s.uris = append(s.uris, id)
	s.mu.Unlock()
	s.started <- struct{}{}
	<-ctx.Done()
	s.stopped <- struct{}{}
	return ctx.Err()
}

func (s *scriptedSource) fire() bool {
	s.mu.Lock()
	changed := s.changed
	s.mu.Unlock()
	if changed == nil {
		return false
	}
	changed()
	return true
}

// watchPeer drives one stdio session of the server.
type watchPeer struct {
	t      *testing.T
	stdin  io.WriteCloser
	lines  *bufio.Scanner
	nextID int
	source *scriptedSource
}

func newWatchPeer(t *testing.T, watcherEnabled bool) *watchPeer {
	t.Helper()
	red := security.NewRedactor("synthetic-watch-secret")
	plan := mcptools.NewCapabilityPlan(false, false, false, false, false)
	cfg := &config.Config{EnableWatcher: watcherEnabled}
	s := newMCPServer(red, plan, resourceSubscriptionOptions(cfg)...)
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:         &icloud.MockService{},
		Audit:           security.NewAuditLogger(io.Discard),
		Redactor:        red,
		DefaultLocation: time.UTC,
	}, plan)

	source := newScriptedSource()
	if watcherEnabled {
		previous := newWatchSources
		newWatchSources = func(*config.Config, icloud.Service, maildomain.Service) (map[watch.Kind]watch.Source, error) {
			return map[watch.Kind]watch.Source{watch.KindCalendar: source}, nil
		}
		t.Cleanup(func() { newWatchSources = previous })
		changeWatcher, err := newChangeWatchForServer(s, cfg, &icloud.MockService{}, nil)
		if err != nil {
			t.Fatalf("newChangeWatchForServer: %v", err)
		}
		t.Cleanup(changeWatcher.Close)
	}

	stdinReader, stdinWriter := io.Pipe()
	stdoutReader, stdoutWriter := io.Pipe()
	done := make(chan struct{})
	go func() {
		_ = serveBoundedStdio(s, stdinReader, stdoutWriter, log.New(io.Discard, "", 0), red)
		_ = stdoutWriter.Close()
		close(done)
	}()
	t.Cleanup(func() {
		_ = stdinWriter.Close()
		_ = stdoutReader.Close()
		<-done
	})
	return &watchPeer{t: t, stdin: stdinWriter, lines: bufio.NewScanner(stdoutReader), source: source}
}

func (p *watchPeer) write(frame map[string]any) {
	p.t.Helper()
	encoded, err := json.Marshal(frame)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.stdin.Write(append(encoded, '\n')); err != nil {
		p.t.Fatalf("write frame: %v", err)
	}
}

func (p *watchPeer) read() map[string]any {
	p.t.Helper()
	if !p.lines.Scan() {
		p.t.Fatalf("no frame from the server: %v", p.lines.Err())
	}
	var frame map[string]any
	if err := json.Unmarshal(p.lines.Bytes(), &frame); err != nil {
		p.t.Fatalf("decode frame %q: %v", p.lines.Text(), err)
	}
	return frame
}

// request sends one request and returns its response, recording any
// notification that arrives first.
func (p *watchPeer) request(method string, params map[string]any) map[string]any {
	p.t.Helper()
	p.nextID++
	id := float64(p.nextID)
	frame := map[string]any{"jsonrpc": "2.0", "id": p.nextID, "method": method}
	if params != nil {
		frame["params"] = params
	}
	p.write(frame)
	for {
		response := p.read()
		if _, ok := response["method"]; ok {
			continue
		}
		if responseID, ok := response["id"].(float64); ok && responseID == id {
			if failure, ok := response["error"]; ok {
				p.t.Fatalf("%s failed: %v", method, failure)
			}
			return response
		}
	}
}

func (p *watchPeer) initialize() map[string]any {
	p.t.Helper()
	return p.request("initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "watch-peer", "version": "1"},
	})
}

// awaitNotification waits for one notifications/resources/updated of uri. It
// answers nothing else, so an unexpected request fails the test.
func (p *watchPeer) awaitNotification(uri string) {
	p.t.Helper()
	frame := p.read()
	method, _ := frame["method"].(string)
	if method != "notifications/resources/updated" {
		p.t.Fatalf("unexpected frame %v", frame)
	}
	params, _ := frame["params"].(map[string]any)
	if got, _ := params["uri"].(string); got != uri {
		p.t.Fatalf("notification uri = %q, want %q", got, uri)
	}
}

func TestChangeWatchProtocolSubscription(t *testing.T) {
	peer := newWatchPeer(t, true)
	initialize := peer.initialize()
	result, _ := initialize["result"].(map[string]any)
	capabilities, _ := result["capabilities"].(map[string]any)
	resources, _ := capabilities["resources"].(map[string]any)
	if subscribed, _ := resources["subscribe"].(bool); !subscribed {
		t.Fatalf("resources capability does not offer subscriptions: %v", capabilities)
	}

	templates := peer.request("resources/templates/list", nil)
	encoded, err := json.Marshal(templates)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"icloud://calendar/{+calendar}", "icloud://mail/{+mailbox}"} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("resources/templates/list is missing %q: %s", want, encoded)
		}
	}

	peer.request("resources/subscribe", map[string]any{"uri": watchCalendarURI})
	select {
	case <-peer.source.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the subscription started no watch")
	}
	peer.source.mu.Lock()
	watched := append([]string(nil), peer.source.uris...)
	peer.source.mu.Unlock()
	if len(watched) != 1 || watched[0] != "1234/calendars/home/" {
		t.Fatalf("source watched %v", watched)
	}

	// The read of a watched resource names the tool that reads the change and
	// carries no collection content.
	read := peer.request("resources/read", map[string]any{"uri": watchCalendarURI})
	contents, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contents), `\"watched\":true`) && !strings.Contains(string(contents), `"watched":true`) {
		t.Fatalf("resources/read does not report the watch: %s", contents)
	}
	if !strings.Contains(string(contents), "get_calendar_changes") {
		t.Fatalf("resources/read does not name the read tool: %s", contents)
	}

	if !peer.source.fire() {
		t.Fatal("the watch has no change handler")
	}
	peer.awaitNotification(watchCalendarURI)

	// An unsubscribe stops the watch and stops the reports.
	peer.request("resources/unsubscribe", map[string]any{"uri": watchCalendarURI})
	select {
	case <-peer.source.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the unsubscribe stopped no watch")
	}
	peer.source.fire()
	peer.request("resources/subscribe", map[string]any{"uri": "icloud://calendar/1234/calendars/other/"})
	select {
	case <-peer.source.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the second subscription started no watch")
	}
}

func TestChangeWatchProtocolRefusesAnUnwatchableSubscription(t *testing.T) {
	peer := newWatchPeer(t, true)
	peer.initialize()
	// The Mail domain has no read capability here, so the subscription is
	// accepted by the protocol and never watched.
	peer.request("resources/subscribe", map[string]any{"uri": "icloud://mail/INBOX"})
	deadline := time.After(100 * time.Millisecond)
	select {
	case <-peer.source.started:
		t.Fatal("a refused subscription started a watch")
	case <-deadline:
	}
	read := peer.request("resources/read", map[string]any{"uri": "icloud://mail/INBOX"})
	if !strings.Contains(peerFrameText(t, read), "not_subscribed") {
		t.Fatalf("resources/read hides the refusal: %v", read)
	}
}

func TestChangeWatchCapabilityIsAbsentWhenDisabled(t *testing.T) {
	peer := newWatchPeer(t, false)
	initialize := peer.initialize()
	result, _ := initialize["result"].(map[string]any)
	capabilities, _ := result["capabilities"].(map[string]any)
	if _, ok := capabilities["resources"]; ok {
		t.Fatalf("a disabled watcher advertises resources: %v", capabilities)
	}
	if _, ok := capabilities["tools"]; !ok {
		t.Fatalf("the tool capability disappeared: %v", capabilities)
	}
}

func TestChangeWatchDoctorReportsTheConfiguration(t *testing.T) {
	cfg := &config.Config{EnableWatcher: true}
	domain := doctorWatchDomain(cfg)
	if domain.Domain != "watcher" || domain.Status != "ready" {
		t.Fatalf("doctor watcher = %+v", domain)
	}
	if !strings.Contains(domain.WatchLimits, "max_subscriptions=4") {
		t.Fatalf("doctor watcher limits = %q", domain.WatchLimits)
	}
	disabled := doctorWatchDomain(&config.Config{})
	if disabled.Status != "disabled" || disabled.WatchLimits != "" {
		t.Fatalf("disabled doctor watcher = %+v", disabled)
	}
}

func TestChangeWatchStatusReportsTheState(t *testing.T) {
	red := security.NewRedactor("synthetic-watch-secret")
	plan := mcptools.NewCapabilityPlan(false, false, false, false, false)
	s := newMCPServer(red, plan, resourceSubscriptionOptions(&config.Config{EnableWatcher: true})...)
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:  &icloud.MockService{},
		Audit:    security.NewAuditLogger(io.Discard),
		Redactor: red,
	}, plan)
	source := newScriptedSource()
	changeWatcher, err := newChangeWatch(s, watch.Policy{CalendarRead: true}, map[watch.Kind]watch.Source{watch.KindCalendar: source}, nil)
	if err != nil {
		t.Fatalf("newChangeWatch: %v", err)
	}
	defer changeWatcher.Close()
	if err := changeWatcher.engine.Subscribe(watchCalendarURI); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	snapshot := changeWatcher.Snapshot()
	if !snapshot.Enabled || len(snapshot.Subscriptions) != 1 || snapshot.Subscriptions[0] != watchCalendarURI {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Limits.MaxSubscriptions != watch.MaxSubscriptions {
		t.Fatalf("snapshot limits = %+v", snapshot.Limits)
	}
	// /status publishes the same snapshot under the watcher key.
	status := collectRateLimits(nil, nil, nil, changeWatcher, nil)
	if _, ok := status["watcher"]; !ok {
		t.Fatalf("status has no watcher entry: %v", status)
	}
	if status := collectRateLimits(nil, nil, nil, nil, nil); len(status) != 0 {
		t.Fatalf("status of a disabled watcher = %v", status)
	}
}

func peerFrameText(t *testing.T, frame map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
