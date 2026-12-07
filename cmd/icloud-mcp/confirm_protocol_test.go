package main

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// The confirmation gate is verified over stdio with a raw JSON-RPC client: no
// SDK client stands between the test and the frames, so the elicitation request
// and the retry are observed exactly as a third-party host sees them.

const confirmProtocolDecisionAccept = "accept"

// confirmProtocolPeer drives the production stdio server with raw frames and
// answers each server-initiated elicitation request with one decision.
type confirmProtocolPeer struct {
	t        *testing.T
	stdin    *io.PipeWriter
	lines    *bufio.Scanner
	nextID   int
	decision string
	// withoutContent is a host that accepts and sends no form content.
	withoutContent bool
	service        *icloud.MockService
	prompts        []string
}

func newConfirmProtocolPeer(t *testing.T, policy config.ConfirmPolicy, timeout time.Duration) *confirmProtocolPeer {
	t.Helper()
	red := security.NewRedactor("synthetic-confirm-secret")
	plan := mcptools.NewCapabilityPlan(false, false, false, false, false)
	service := &icloud.MockService{}
	s := newMCPServer(red, plan)
	mcptools.RegisterUnified(s, mcptools.Deps{
		Service:         service,
		Audit:           security.NewAuditLogger(io.Discard),
		Redactor:        red,
		DefaultLocation: time.UTC,
		ConfirmEffects:  policy,
		ConfirmTimeout:  timeout,
	}, plan)

	stdinReader, stdinWriter := io.Pipe()
	stdoutReader, stdoutWriter := io.Pipe()
	go func() {
		_ = serveBoundedStdio(s, stdinReader, stdoutWriter, log.New(io.Discard, "", 0), red)
		_ = stdoutWriter.Close()
	}()
	t.Cleanup(func() {
		_ = stdinWriter.Close()
		_ = stdoutReader.Close()
	})
	return &confirmProtocolPeer{t: t, stdin: stdinWriter, lines: bufio.NewScanner(stdoutReader), service: service}
}

func (p *confirmProtocolPeer) write(frame map[string]any) {
	p.t.Helper()
	encoded, err := json.Marshal(frame)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.stdin.Write(append(encoded, '\n')); err != nil {
		p.t.Fatalf("write frame: %v", err)
	}
}

func (p *confirmProtocolPeer) read() map[string]any {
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

// request sends one request and returns its response. A server-initiated
// elicitation request is recorded and answered with the peer decision.
func (p *confirmProtocolPeer) request(method string, params map[string]any) map[string]any {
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
		if name, ok := response["method"].(string); ok {
			p.answerPrompt(name, response)
			continue
		}
		if responseID, ok := response["id"].(float64); ok && responseID == id {
			return response
		}
	}
}

func (p *confirmProtocolPeer) answerPrompt(method string, frame map[string]any) {
	p.t.Helper()
	if method != "elicitation/create" {
		p.t.Fatalf("unexpected server-initiated request %q", method)
	}
	params, _ := frame["params"].(map[string]any)
	message, _ := params["message"].(string)
	p.prompts = append(p.prompts, message)
	if p.decision == "" || p.decision == "silent" {
		// The host shows the prompt and never answers it.
		return
	}
	p.write(map[string]any{
		"jsonrpc": "2.0",
		"id":      frame["id"],
		"result":  confirmProtocolAnswer(p.decision, p.withoutContent),
	})
}

// confirmProtocolAnswer builds the answer of one decision. An accept carries
// the ticked confirm field that the gate requires, unless the host sends no
// form content at all.
func confirmProtocolAnswer(action string, withoutContent bool) map[string]any {
	answer := map[string]any{"action": action}
	if action == confirmProtocolDecisionAccept && !withoutContent {
		answer["content"] = map[string]any{"confirm": true}
	}
	return answer
}

func (p *confirmProtocolPeer) initialize(capabilities map[string]any) {
	p.t.Helper()
	responseResult(p.t, p.request("initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"clientInfo":      map[string]any{"name": "confirm-probe", "version": "1"},
		"capabilities":    capabilities,
	}))
	p.write(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
}

// confirmProtocolArgs is one Calendar update that the destructive policy covers.
func confirmProtocolArgs() map[string]any {
	return map[string]any{"uid": "uid-1", "calendar": "/cal/home/", "title": "New title"}
}

// confirmResultCode returns the structured error code of a tools/call result,
// or an empty string for a successful result.
func confirmResultCode(t *testing.T, result map[string]any) string {
	t.Helper()
	if result["isError"] != true {
		return ""
	}
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("error result has no content: %v", result)
	}
	item, ok := content[0].(map[string]any)
	if !ok {
		t.Fatalf("error content is not an object: %v", content[0])
	}
	text, _ := item["text"].(string)
	var payload struct {
		Code           string `json:"code"`
		Message        string `json:"message"`
		Reconciliation string `json:"reconciliation"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("confirmation error is not JSON: %v", text)
	}
	return payload.Code
}

// confirmModernMeta builds the per-request metadata of protocol 2026-07-28.
func confirmModernMeta(capabilities map[string]any) map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "confirm-probe", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": capabilities,
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
	}
}

func confirmElicitationCapabilities() map[string]any {
	return map[string]any{"elicitation": map[string]any{}}
}

// TestConfirmProtocolLegacyDecisions covers accept, decline, and cancel on the
// server-initiated elicitation request that hosts before 2026-07-28 use.
func TestConfirmProtocolLegacyDecisions(t *testing.T) {
	cases := []struct {
		name           string
		decision       string
		withoutContent bool
		code           string
		mutates        int
	}{
		{name: "accept", decision: confirmProtocolDecisionAccept, code: "", mutates: 1},
		{name: "decline", decision: "decline", code: "declined_by_user", mutates: 0},
		{name: "cancel", decision: "cancel", code: "canceled_by_user", mutates: 0},
		{name: "accept-without-content", decision: confirmProtocolDecisionAccept, withoutContent: true, code: "declined_by_user", mutates: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
			peer.decision = tc.decision
			peer.withoutContent = tc.withoutContent
			peer.initialize(confirmElicitationCapabilities())
			response := peer.request("tools/call", map[string]any{"name": "update_event", "arguments": confirmProtocolArgs()})
			if code := confirmResultCode(t, responseResult(t, response)); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
			if len(peer.prompts) != 1 {
				t.Fatalf("prompts = %d, want 1", len(peer.prompts))
			}
			if got := peer.service.MutationCount(); got != tc.mutates {
				t.Fatalf("mutations = %d, want %d", got, tc.mutates)
			}
		})
	}
}

// TestConfirmProtocolLegacyWithoutCapability proves the fail-closed path: a
// host that does not declare elicitation gets a stable code and no silent pass.
func TestConfirmProtocolLegacyWithoutCapability(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
	peer.initialize(map[string]any{})
	response := peer.request("tools/call", map[string]any{"name": "update_event", "arguments": confirmProtocolArgs()})
	if code := confirmResultCode(t, responseResult(t, response)); code != "confirmation_unsupported" {
		t.Fatalf("code = %q, want confirmation_unsupported", code)
	}
	if len(peer.prompts) != 0 {
		t.Fatalf("a prompt reached a host without the capability: %v", peer.prompts)
	}
	if got := peer.service.MutationCount(); got != 0 {
		t.Fatalf("mutations = %d, want 0", got)
	}
}

// TestConfirmProtocolLegacyTimeout proves the defined timeout: a host that
// never answers gets confirmation_timeout and no effect runs.
func TestConfirmProtocolLegacyTimeout(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 100*time.Millisecond)
	peer.decision = "silent"
	peer.initialize(confirmElicitationCapabilities())
	response := peer.request("tools/call", map[string]any{"name": "update_event", "arguments": confirmProtocolArgs()})
	if code := confirmResultCode(t, responseResult(t, response)); code != "confirmation_timeout" {
		t.Fatalf("code = %q, want confirmation_timeout", code)
	}
	if got := peer.service.MutationCount(); got != 0 {
		t.Fatalf("mutations = %d, want 0", got)
	}
}

// TestConfirmProtocolOffIsSilent proves the default asks nothing.
func TestConfirmProtocolOffIsSilent(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmOff, 2*time.Second)
	peer.decision = "decline"
	peer.initialize(confirmElicitationCapabilities())
	response := peer.request("tools/call", map[string]any{"name": "update_event", "arguments": confirmProtocolArgs()})
	if code := confirmResultCode(t, responseResult(t, response)); code != "" {
		t.Fatalf("code = %q, want no confirmation", code)
	}
	if len(peer.prompts) != 0 {
		t.Fatalf("a disabled gate asked the user: %v", peer.prompts)
	}
	if got := peer.service.MutationCount(); got != 1 {
		t.Fatalf("mutations = %d, want 1", got)
	}
}

// TestConfirmProtocolModernDecisions covers protocol 2026-07-28, where the
// server returns one input_required result and the client retries with the
// answer.
func TestConfirmProtocolModernDecisions(t *testing.T) {
	cases := []struct {
		name           string
		action         string
		withoutContent bool
		code           string
		mutates        int
	}{
		{name: "accept", action: "accept", code: "", mutates: 1},
		{name: "decline", action: "decline", code: "declined_by_user", mutates: 0},
		{name: "cancel", action: "cancel", code: "canceled_by_user", mutates: 0},
		{name: "accept-without-content", action: "accept", withoutContent: true, code: "declined_by_user", mutates: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
			meta := confirmModernMeta(confirmElicitationCapabilities())
			first := responseResult(t, peer.request("tools/call", map[string]any{
				"name": "update_event", "arguments": confirmProtocolArgs(), "_meta": meta,
			}))
			if first["resultType"] != "input_required" {
				t.Fatalf("first result type = %v, want input_required", first["resultType"])
			}
			requests, ok := first["inputRequests"].(map[string]any)
			if !ok || len(requests) != 1 {
				t.Fatalf("inputRequests = %v", first["inputRequests"])
			}
			request, ok := requests["confirm_effect"].(map[string]any)
			if !ok || request["method"] != "elicitation/create" {
				t.Fatalf("input request = %v", requests)
			}
			params, _ := request["params"].(map[string]any)
			message, _ := params["message"].(string)
			if message == "" {
				t.Fatalf("input request carries no message: %v", params)
			}
			state, _ := first["requestState"].(string)
			if state == "" {
				t.Fatal("input_required result carries no requestState")
			}
			second := peer.request("tools/call", map[string]any{
				"name":           "update_event",
				"arguments":      confirmProtocolArgs(),
				"_meta":          meta,
				"requestState":   state,
				"inputResponses": map[string]any{"confirm_effect": confirmProtocolAnswer(tc.action, tc.withoutContent)},
			})
			if code := confirmResultCode(t, responseResult(t, second)); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
			if got := peer.service.MutationCount(); got != tc.mutates {
				t.Fatalf("mutations = %d, want %d", got, tc.mutates)
			}
		})
	}
}

// TestConfirmProtocolModernWithoutCapability proves the modern fail-closed
// path. The server must not send an input request the host cannot fulfil.
func TestConfirmProtocolModernWithoutCapability(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
	response := responseResult(t, peer.request("tools/call", map[string]any{
		"name": "update_event", "arguments": confirmProtocolArgs(), "_meta": confirmModernMeta(map[string]any{}),
	}))
	if response["resultType"] == "input_required" {
		t.Fatal("server asked a host that declared no elicitation capability")
	}
	if code := confirmResultCode(t, response); code != "confirmation_unsupported" {
		t.Fatalf("code = %q, want confirmation_unsupported", code)
	}
	if got := peer.service.MutationCount(); got != 0 {
		t.Fatalf("mutations = %d, want 0", got)
	}
}

// TestConfirmProtocolModernStaleStateFailsClosed proves an answer bound to
// different arguments cannot authorize this call.
func TestConfirmProtocolModernStaleStateFailsClosed(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
	meta := confirmModernMeta(confirmElicitationCapabilities())
	first := responseResult(t, peer.request("tools/call", map[string]any{
		"name": "update_event", "arguments": confirmProtocolArgs(), "_meta": meta,
	}))
	if first["resultType"] != "input_required" {
		t.Fatalf("first result type = %v, want input_required", first["resultType"])
	}
	other := confirmProtocolArgs()
	other["title"] = "Different title"
	second := peer.request("tools/call", map[string]any{
		"name":           "update_event",
		"arguments":      other,
		"_meta":          meta,
		"requestState":   first["requestState"],
		"inputResponses": map[string]any{"confirm_effect": confirmProtocolAnswer(confirmProtocolDecisionAccept, false)},
	})
	if code := confirmResultCode(t, responseResult(t, second)); code != "confirmation_invalid" {
		t.Fatalf("code = %q, want confirmation_invalid", code)
	}
	if got := peer.service.MutationCount(); got != 0 {
		t.Fatalf("mutations = %d, want 0", got)
	}
}

// TestConfirmProtocolModernRetryIsSingleUse proves one accepted answer
// authorizes one attempt. A host that replays the identical retry finds the
// state retired and receives confirmation_invalid instead of a second effect.
func TestConfirmProtocolModernRetryIsSingleUse(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
	meta := confirmModernMeta(confirmElicitationCapabilities())
	first := responseResult(t, peer.request("tools/call", map[string]any{
		"name": "update_event", "arguments": confirmProtocolArgs(), "_meta": meta,
	}))
	state, _ := first["requestState"].(string)
	if state == "" {
		t.Fatal("input_required result carries no requestState")
	}
	retry := map[string]any{
		"name":           "update_event",
		"arguments":      confirmProtocolArgs(),
		"_meta":          meta,
		"requestState":   state,
		"inputResponses": map[string]any{"confirm_effect": confirmProtocolAnswer(confirmProtocolDecisionAccept, false)},
	}
	if code := confirmResultCode(t, responseResult(t, peer.request("tools/call", retry))); code != "" {
		t.Fatalf("accepted retry code = %q, want no error", code)
	}
	if got := peer.service.MutationCount(); got != 1 {
		t.Fatalf("mutations = %d, want 1", got)
	}
	if code := confirmResultCode(t, responseResult(t, peer.request("tools/call", retry))); code != "confirmation_invalid" {
		t.Fatalf("replayed retry code = %q, want confirmation_invalid", code)
	}
	if got := peer.service.MutationCount(); got != 1 {
		t.Fatalf("a replayed answer ran the effect again: mutations = %d, want 1", got)
	}
}

// TestConfirmProtocolModernUnknownStateFailsClosed proves a state the server
// never issued cannot authorize an effect.
func TestConfirmProtocolModernUnknownStateFailsClosed(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
	meta := confirmModernMeta(confirmElicitationCapabilities())
	response := peer.request("tools/call", map[string]any{
		"name":           "update_event",
		"arguments":      confirmProtocolArgs(),
		"_meta":          meta,
		"requestState":   "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff",
		"inputResponses": map[string]any{"confirm_effect": confirmProtocolAnswer(confirmProtocolDecisionAccept, false)},
	})
	if code := confirmResultCode(t, responseResult(t, response)); code != "confirmation_invalid" {
		t.Fatalf("code = %q, want confirmation_invalid", code)
	}
	if got := peer.service.MutationCount(); got != 0 {
		t.Fatalf("mutations = %d, want 0", got)
	}
}

// TestConfirmProtocolModernKeyedReplayAnswersFromCache covers the one exception
// to the single-use rule: a keyed retry that the tool replay cache can answer
// re-enters the tool without a second prompt and without a second effect.
func TestConfirmProtocolModernKeyedReplayAnswersFromCache(t *testing.T) {
	peer := newConfirmProtocolPeer(t, config.ConfirmDestructive, 2*time.Second)
	meta := confirmModernMeta(confirmElicitationCapabilities())
	args := confirmProtocolArgs()
	args["idempotency_key"] = "confirm-key"
	first := responseResult(t, peer.request("tools/call", map[string]any{
		"name": "update_event", "arguments": args, "_meta": meta,
	}))
	state, _ := first["requestState"].(string)
	if state == "" {
		t.Fatalf("input_required result carries no requestState: %v", first)
	}
	retry := map[string]any{
		"name":           "update_event",
		"arguments":      args,
		"_meta":          meta,
		"requestState":   state,
		"inputResponses": map[string]any{"confirm_effect": confirmProtocolAnswer(confirmProtocolDecisionAccept, false)},
	}
	if code := confirmResultCode(t, responseResult(t, peer.request("tools/call", retry))); code != "" {
		t.Fatalf("accepted retry code = %q, want no error", code)
	}
	if got := peer.service.MutationCount(); got != 1 {
		t.Fatalf("mutations = %d, want 1", got)
	}
	if code := confirmResultCode(t, responseResult(t, peer.request("tools/call", retry))); code != "" {
		t.Fatalf("keyed replay code = %q, want the cached result", code)
	}
	if got := peer.service.MutationCount(); got != 1 {
		t.Fatalf("a keyed replay ran the effect again: mutations = %d, want 1", got)
	}
	if len(peer.prompts) != 0 {
		t.Fatalf("a keyed replay asked the user: %v", peer.prompts)
	}
}
