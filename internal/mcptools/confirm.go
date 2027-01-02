package mcptools

// This file holds the opt-in MCP elicitation gate. ICLOUD_MCP_CONFIRM_EFFECTS
// makes the server ask the user before a covered effect runs. The gate wraps
// handlers once, at registration time, and it derives coverage from the tool
// annotations, so a tool added later cannot skip the question. One decision
// authorizes one attempt: a modern host receives a random request state that
// the server retires when the answer arrives.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

const (
	// confirmRequestID names the elicitation request inside one tools/call
	// round trip. A client returns the answer under the same key.
	confirmRequestID = "confirm_effect"

	// confirmRetention keeps an accepted confirmation for the short window of
	// the update and send caches, counted from the accept time. An accepted
	// confirmation with an outcome_unknown result stays for
	// idempotencyRetainedTTL, the update cache bound.
	// The send cache keeps such outcomes longer, so a later send retry asks
	// again and then replays the cached outcome.
	confirmRetention  = 15 * time.Minute
	maxConfirmRecords = 128

	// confirmStateBytes sizes one random request state. 32 bytes make the state
	// unguessable and independent of the call arguments.
	confirmStateBytes = 32
	maxConfirmStates  = 128

	maxConfirmMessageBytes = 512
	confirmFieldsBudget    = 260
	maxConfirmFieldBytes   = 64
	maxConfirmFields       = 6
)

// Public confirmation codes. They are stable and documented in
// docs/error-codes.md.
const (
	codeDeclinedByUser          = "declined_by_user"
	codeCanceledByUser          = "canceled_by_user"
	codeConfirmationUnsupported = "confirmation_unsupported"
	codeConfirmationTimeout     = "confirmation_timeout"
	codeConfirmationInvalid     = "confirmation_invalid"
	codeConfirmationFailed      = "confirmation_failed"
)

// alwaysConfirmToolNames lists the tools that dispatch an external effect even
// when an annotation would say otherwise. send_message and reply_message reach
// a third party, so the gate covers them under every policy above off, even if
// their destructiveHint changes later.
var alwaysConfirmToolNames = []string{"send_message", "reply_message"}

// confirmTextFieldNames lists the arguments that identify the target of an
// effect. Their values come from the tool call arguments, and for import_photo
// also from the stage_photo call that made the handle. The summary
// quotes them and caps their length. A move names both ends, so "from" and
// "to" are here beside "destination", and a delete names the item it removes.
var confirmTextFieldNames = []string{
	"calendar", "address_book", "list", "mailbox", "uid", "uid_validity", "id",
	"list_id", "path", "from", "to", "destination", "name", "new_name",
	"confirm_name", "album_id", "handle", "filename", "content_type", "title", "summary", "display_name",
	"subject", "mode", "operation", "version_id",
}

// confirmCountFieldNames lists the container arguments. The summary reports how
// many items each one holds, never their content.
var confirmCountFieldNames = []string{"to", "cc", "bcc", "attachments"}

// confirmSizeFieldNames lists the long free-text arguments. The summary reports
// their size, so a long body cannot flood the prompt.
var confirmSizeFieldNames = []string{"body", "text", "notes", "description", "html"}

// confirmStore remembers accepted confirmations for keyed calls, and the
// request states that one answer may use. It is scoped to one registration,
// like the update result cache.
type confirmStore struct {
	mu      sync.Mutex
	entries map[string]confirmRecord
	states  map[string]confirmState
	now     func() time.Time
}

type confirmRecord struct {
	fingerprint string
	expires     time.Time
}

// confirmState binds one issued request state to the arguments of the call that
// asked for it. The entry is deleted when the answer uses it.
type confirmState struct {
	fingerprint string
	expires     time.Time
}

func newConfirmStore() *confirmStore {
	return &confirmStore{
		entries: make(map[string]confirmRecord),
		states:  make(map[string]confirmState),
		now:     time.Now,
	}
}

// accepted reports whether this exact call already holds an accepted
// confirmation. The key comes from the tool call, so an unkeyed call always
// asks.
func (s *confirmStore) accepted(tool, key, fingerprint string) bool {
	if s == nil || tool == "" || key == "" || fingerprint == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[tool+"\x00"+key]
	if !ok {
		return false
	}
	if !entry.expires.IsZero() && !entry.expires.After(s.now()) {
		delete(s.entries, tool+"\x00"+key)
		return false
	}
	return entry.fingerprint == fingerprint
}

// record stores one accepted confirmation. retain keeps it for
// idempotencyRetainedTTL, for an outcome the server cannot classify.
func (s *confirmStore) record(tool, key, fingerprint string, retain bool) {
	s.recordAt(tool, key, fingerprint, retain, s.clock())
}

// clock returns the store time. A nil store returns the zero time.
func (s *confirmStore) clock() time.Time {
	if s == nil {
		return time.Time{}
	}
	return s.now()
}

// recordAt stores one accepted confirmation that expires from the time at.
func (s *confirmStore) recordAt(tool, key, fingerprint string, retain bool, at time.Time) {
	if s == nil || tool == "" || key == "" || fingerprint == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
	if len(s.entries) >= maxConfirmRecords {
		return
	}
	record := confirmRecord{fingerprint: fingerprint}
	if retain {
		record.expires = at.Add(idempotencyRetainedTTL)
	} else {
		record.expires = at.Add(confirmRetention)
	}
	s.entries[tool+"\x00"+key] = record
}

func (s *confirmStore) purgeLocked() {
	now := s.now()
	for key, entry := range s.entries {
		if !entry.expires.IsZero() && !entry.expires.After(now) {
			delete(s.entries, key)
		}
	}
}

// issueState mints one random request state for one answer. The state binds to
// the argument fingerprint and expires with the confirmation bound, so an
// unknown, an expired, or a reused state cannot authorize an effect. It returns
// an empty string when the store is full or no random source is available, and
// the caller then refuses the call.
func (s *confirmStore) issueState(fingerprint string, ttl time.Duration) string {
	if s == nil || fingerprint == "" {
		return ""
	}
	if ttl <= 0 {
		ttl = DefaultConfirmTimeout
	}
	raw := make([]byte, confirmStateBytes)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	state := hex.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeStatesLocked()
	if len(s.states) >= maxConfirmStates {
		return ""
	}
	s.states[state] = confirmState{fingerprint: fingerprint, expires: s.now().Add(ttl)}
	return state
}

// consumeState reports whether state was issued for exactly these arguments,
// and it retires the state in the same step. One answer therefore authorizes
// one attempt: a replay of the same retry finds no state and is refused.
func (s *confirmStore) consumeState(state, fingerprint string) bool {
	if s == nil || state == "" || fingerprint == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.states[state]
	if !ok {
		return false
	}
	delete(s.states, state)
	if !entry.expires.IsZero() && !entry.expires.After(s.now()) {
		return false
	}
	return entry.fingerprint == fingerprint
}

func (s *confirmStore) purgeStatesLocked() {
	now := s.now()
	for state, entry := range s.states {
		if !entry.expires.IsZero() && !entry.expires.After(now) {
			delete(s.states, state)
		}
	}
}

// confirmPolicyEnabled reports whether a policy asks for any confirmation. The
// empty value is the default and asks nothing, so a dependency that leaves the
// field unset keeps the current behaviour.
func confirmPolicyEnabled(policy config.ConfirmPolicy) bool {
	return policy != "" && policy != config.ConfirmOff
}

// confirmCovers reports whether policy asks the user before this tool runs.
// Coverage comes from the tool annotations, so a new mutation is covered
// without a second list to maintain.
func confirmCovers(policy config.ConfirmPolicy, tool mcp.Tool) bool {
	if !confirmPolicyEnabled(policy) {
		return false
	}
	if policy == config.ConfirmAll {
		return !confirmReadOnly(tool)
	}
	if policy != config.ConfirmDestructive {
		// An unknown policy is not off: fail closed by covering every mutation.
		return !confirmReadOnly(tool)
	}
	if confirmDestructive(tool) {
		return true
	}
	for _, name := range alwaysConfirmToolNames {
		if tool.Name == name {
			return true
		}
	}
	// A mutation without a destructiveHint stays covered. A missing annotation
	// must never remove a confirmation.
	return !confirmReadOnly(tool) && tool.Annotations.DestructiveHint == nil
}

func confirmReadOnly(tool mcp.Tool) bool {
	return tool.Annotations.ReadOnlyHint != nil && *tool.Annotations.ReadOnlyHint
}

func confirmDestructive(tool mcp.Tool) bool {
	return tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint
}

// confirmWrappedServers records the servers that already carry the confirmation
// wrapper. One server exists per process, so the record stays tiny, and it
// keeps a second pass from stacking a second prompt on every covered handler.
var confirmWrappedServers = struct {
	mu   sync.Mutex
	seen map[*server.MCPServer]struct{}
}{seen: make(map[*server.MCPServer]struct{})}

func claimConfirmWrapping(s *server.MCPServer) bool {
	confirmWrappedServers.mu.Lock()
	defer confirmWrappedServers.mu.Unlock()
	if _, ok := confirmWrappedServers.seen[s]; ok {
		return false
	}
	confirmWrappedServers.seen[s] = struct{}{}
	return true
}

// wrapConfirmedEffects installs the confirmation wrapper on every registered
// tool that the policy covers. It runs once, after the domains registered their
// tools, so one place decides coverage for the whole surface. It panics on a
// second pass, because another wrapper would ask the user twice per call.
func wrapConfirmedEffects(s *server.MCPServer, deps Deps) {
	if s == nil || !confirmPolicyEnabled(deps.ConfirmEffects) {
		return
	}
	if !claimConfirmWrapping(s) {
		panic("mcptools: confirmation wrappers are already installed on this server")
	}
	timeout := deps.ConfirmTimeout
	if timeout <= 0 {
		timeout = DefaultConfirmTimeout
	}
	if deps.confirm == nil {
		deps.confirm = newConfirmStore()
	}
	tools := s.ListTools()
	for _, registered := range tools {
		if registered == nil || registered.Handler == nil {
			continue
		}
		if !confirmCovers(deps.ConfirmEffects, registered.Tool) {
			continue
		}
		s.AddTool(registered.Tool, confirmHandler(s, deps, registered.Tool.Name, registered.Handler, timeout))
	}
}

// confirmHandler gates one covered tool. It asks the user through MCP
// elicitation and runs the wrapped handler only after an accept.
func confirmHandler(s *server.MCPServer, deps Deps, name string, next server.ToolHandlerFunc, timeout time.Duration) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		key := confirmIdempotencyKey(req)
		fingerprint := confirmFingerprint(name, req.GetArguments())
		if deps.confirm.accepted(name, key, fingerprint) {
			// The user already accepted this exact keyed call. The handler
			// answers a repeat from its replay cache.
			return next(ctx, req)
		}
		if !clientSupportsElicitation(ctx) {
			logConfirmDenied(deps.Audit, name, fingerprint)
			return confirmErrorResult(deps.Redactor, codeConfirmationUnsupported,
				"the client did not declare the MCP elicitation capability, so this effect needs a user decision the server cannot request",
				"Disable ICLOUD_MCP_CONFIRM_EFFECTS, or use a host that supports MCP elicitation. The server ran no effect."), nil
		}
		message := redact(deps.Redactor, buildConfirmMessage(name, confirmPromptArgs(deps, name, req.GetArguments())))
		params := confirmElicitationParams(message)
		if server.IsModernRequest(ctx) {
			if req.Params.RequestState != "" || len(req.Params.InputResponses) > 0 {
				return finishModernAnswer(ctx, req, deps, name, key, fingerprint, next)
			}
			// Protocol 2026-07-28 replaced server-initiated requests with multi
			// round-trip requests. The result carries the request and a random
			// state that binds the answer to these arguments.
			state := deps.confirm.issueState(fingerprint, timeout)
			if state == "" {
				logConfirmDenied(deps.Audit, name, fingerprint)
				return confirmErrorResult(deps.Redactor, codeConfirmationFailed,
					"the server could not issue a confirmation state for this call",
					"Retry the call and answer the new prompt. The server ran no effect."), nil
			}
			return server.NewInputRequestBuilder(state).Elicit(confirmRequestID, params).ToolResult(), nil
		}
		confirmCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		waitStarted := time.Now()
		result, err := s.RequestElicitation(confirmCtx, mcp.ElicitationRequest{
			Request: mcp.Request{Method: string(mcp.MethodElicitationCreate)},
			Params:  params,
		})
		// The wait belongs to the user, not to the effect, so the effect gets
		// the whole tool deadline back.
		waited := time.Since(waitStarted)
		if err != nil {
			logConfirmDenied(deps.Audit, name, fingerprint)
			if confirmTimedOut(confirmCtx, err) {
				return confirmErrorResult(deps.Redactor, codeConfirmationTimeout,
					"the client did not answer the confirmation request before its deadline",
					"Answer the prompt within the confirmation deadline. The 25 second tool deadline bounds this wait. The server ran no effect."), nil
			}
			return confirmErrorResult(deps.Redactor, codeConfirmationFailed,
				"the confirmation request failed before a user decision",
				"Check the host transport, then retry. The server ran no effect."), nil
		}
		return finishConfirmed(ctx, req, deps, name, key, fingerprint, result, waited, next)
	}
}

// confirmEffectContext returns the context of the effect itself. Time spent
// waiting for the user decision must not consume the budget of the effect, so
// the deadline moves by exactly that wait: the effect keeps the deadline it
// would have had, and the whole call stays bounded by the tool deadline plus
// the confirmation timeout. The context carries the values of the call and a
// real cancellation still stops the effect; only the caller deadline is
// replaced, because it already paid for the wait.
//
// The moved deadline is also published to the tool deadline middleware, which
// would otherwise answer the host at the caller deadline with a synthetic
// timeout while this effect keeps running. Only an accepted effect reaches this
// function, so no other call can move its deadline.
func confirmEffectContext(ctx context.Context, waited time.Duration) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if waited <= 0 || !ok {
		return ctx, func() {}
	}
	moved := deadline.Add(waited)
	effect, cancelEffect := context.WithDeadline(context.WithoutCancel(ctx), moved)
	if extension := effectDeadlineFrom(ctx); extension != nil {
		extension.set(moved)
	}
	stop := context.AfterFunc(ctx, func() {
		if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			return
		}
		cancelEffect()
	})
	return effect, func() {
		stop()
		cancelEffect()
	}
}

// finishConfirmed applies one user decision. Only accept runs the effect.
// waited is the time the answer took, which the effect gets back.
func finishConfirmed(ctx context.Context, req mcp.CallToolRequest, deps Deps, name, key, fingerprint string, answer *mcp.ElicitationResult, waited time.Duration, next server.ToolHandlerFunc) (*mcp.CallToolResult, error) {
	if answer == nil {
		logConfirmDenied(deps.Audit, name, fingerprint)
		return confirmErrorResult(deps.Redactor, codeConfirmationInvalid,
			"the confirmation answer was empty or did not match this call",
			"Retry the call and answer the prompt. The server ran no effect."), nil
	}
	switch answer.Action {
	case mcp.ElicitationResponseActionAccept:
		if !confirmApproved(answer.Content) {
			logConfirmDenied(deps.Audit, name, fingerprint)
			return confirmErrorResult(deps.Redactor, codeDeclinedByUser,
				"the confirmation form came back without a ticked confirm field, so the answer counts as a decline",
				"Do not retry the same call. Ask the user what to change. The server ran no effect."), nil
		}
		effectCtx, cancel := confirmEffectContext(ctx, waited)
		defer cancel()
		// The record expires from a time before the effect. The update
		// cache stamps its entry after the effect, so the confirmation
		// never outlives the cached result.
		accepted := deps.confirm.clock()
		result, err := next(effectCtx, req)
		deps.confirm.recordAt(name, key, fingerprint, confirmOutcomeUncertain(result), accepted)
		return result, err
	case mcp.ElicitationResponseActionDecline:
		logConfirmDenied(deps.Audit, name, fingerprint)
		return confirmErrorResult(deps.Redactor, codeDeclinedByUser,
			"the user declined this effect in the confirmation prompt",
			"Do not retry the same call. Ask the user what to change. The server ran no effect."), nil
	case mcp.ElicitationResponseActionCancel:
		logConfirmDenied(deps.Audit, name, fingerprint)
		return confirmErrorResult(deps.Redactor, codeCanceledByUser,
			"the user cancelled the confirmation prompt, so the decision is unknown",
			"Do not retry the same call automatically. Ask the user before another attempt. The server ran no effect."), nil
	default:
		logConfirmDenied(deps.Audit, name, fingerprint)
		return confirmErrorResult(deps.Redactor, codeConfirmationInvalid,
			"the confirmation answer carried an unsupported action",
			"Retry the call and answer the prompt with accept, decline, or cancel. The server ran no effect."), nil
	}
}

// confirmApproved reports whether an accepted answer also ticked the confirm
// field of the form. Only a form that carries a true confirm field approves the
// effect: an accept with no content, an unticked box, a missing field, or a
// value that is not a boolean is not an approval, so the gate fails closed.
func confirmApproved(content any) bool {
	form, ok := content.(map[string]any)
	if !ok {
		return false
	}
	ticked, ok := form["confirm"].(bool)
	return ok && ticked
}

// finishModernAnswer applies the answer of a multi round-trip retry. The state
// must be one this server issued for exactly these arguments, and it is retired
// here, so a replay of the same retry is refused instead of running the effect
// twice.
func finishModernAnswer(ctx context.Context, req mcp.CallToolRequest, deps Deps, name, key, fingerprint string, next server.ToolHandlerFunc) (*mcp.CallToolResult, error) {
	if !deps.confirm.consumeState(req.Params.RequestState, fingerprint) {
		logConfirmDenied(deps.Audit, name, fingerprint)
		return confirmErrorResult(deps.Redactor, codeConfirmationInvalid,
			"the confirmation state is unknown, expired, or bound to different arguments",
			"Retry the call and answer the prompt. The server ran no effect."), nil
	}
	return finishConfirmed(ctx, req, deps, name, key, fingerprint, server.ElicitationResponse(req.Params.InputResponses, confirmRequestID), 0, next)
}

// clientSupportsElicitation reports whether the peer declared the elicitation
// capability for this request. A modern request carries its own capabilities,
// so the server never infers them from an earlier request.
func clientSupportsElicitation(ctx context.Context) bool {
	if info := server.RequestProtocolInfoFromContext(ctx); info != nil && info.Modern {
		return info.ClientCapabilities != nil && info.ClientCapabilities.Elicitation != nil
	}
	session := server.ClientSessionFromContext(ctx)
	withInfo, ok := session.(server.SessionWithClientInfo)
	if !ok {
		return false
	}
	capabilities := withInfo.GetClientCapabilities()
	return capabilities.Elicitation != nil
}

// confirmTimedOut reports whether the wait for a decision hit its own deadline.
// A client that cancels the call is not a timeout: the wait has no deadline of
// its own then.
func confirmTimedOut(confirmCtx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return errors.Is(confirmCtx.Err(), context.DeadlineExceeded)
}

// confirmOutcomeUncertain reports whether a result leaves the effect
// undecided, so the accepted confirmation must outlive the retention window.
func confirmOutcomeUncertain(result *mcp.CallToolResult) bool {
	if result == nil || !result.IsError || len(result.Content) != 1 {
		return false
	}
	text, ok := mcp.AsTextContent(result.Content[0])
	if !ok {
		return false
	}
	var payload struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(text.Text), &payload); err != nil {
		return false
	}
	// A timeout is not in this list. The update cache can keep a timeout
	// result for the short window only, and the confirmation must not
	// outlive the cached result.
	return payload.Code == string(icloud.CodeOutcomeUnknown)
}

// confirmIdempotencyKey returns the replay key of this call. Only a call that
// carries one can reuse an accepted confirmation.
func confirmIdempotencyKey(req mcp.CallToolRequest) string {
	value, ok := req.GetArguments()["idempotency_key"]
	if !ok {
		return ""
	}
	text, ok := value.(string)
	if !ok || len(text) > maxIdempotencyKeyBytes {
		return ""
	}
	return text
}

// confirmFingerprint binds one decision to one exact call. The arguments come
// from the request, so a changed argument asks again.
func confirmFingerprint(name string, args map[string]any) string {
	encoded, err := json.Marshal(args)
	if err != nil {
		encoded = []byte(fmt.Sprintf("%v", args))
	}
	sum := sha256.Sum256(append([]byte(name+"\x00"), encoded...))
	return hex.EncodeToString(sum[:])
}

func confirmElicitationParams(message string) mcp.ElicitationParams {
	return mcp.ElicitationParams{
		Mode:    mcp.ElicitationModeForm,
		Message: message,
		RequestedSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"confirm": map[string]any{
					"type":        "boolean",
					"title":       "Confirm this effect",
					"description": "Accept runs the effect. Decline or cancel runs nothing.",
					"default":     true,
				},
			},
		},
	}
}

// confirmPromptArgs adds the name and the type of the staged file to the
// arguments of import_photo, which name it by an opaque handle only. Both are
// caller values of stage_photo. They go to the prompt and nowhere else: the
// fingerprint and the audit keep the original arguments.
func confirmPromptArgs(deps Deps, name string, args map[string]any) map[string]any {
	handle, _ := args["handle"].(string)
	if name != "import_photo" || handle == "" {
		return args
	}
	file, ok := deps.PhotosService.Staged(handle)
	if !ok {
		return args
	}
	shown := maps.Clone(args)
	shown["filename"], shown["content_type"] = file.Filename, file.ContentType
	return shown
}

// buildConfirmMessage renders the user-facing summary. Every part comes from
// the tool name and caller values: the server never copies remote
// Calendar, Contacts, or Mail text into a confirmation prompt. Values are
// quoted, single-line, and capped.
func buildConfirmMessage(name string, args map[string]any) string {
	parts := make([]string, 0, maxConfirmFields)
	add := func(value string) {
		if len(parts) < maxConfirmFields {
			parts = append(parts, value)
		}
	}
	// Counts come first so a long caller value can never hide how many
	// recipients a send reaches. The quoted values follow, then the sizes, so a
	// long body cannot push the subject out of the prompt.
	for _, field := range confirmCountFieldNames {
		if count, ok := confirmItemCount(args[field]); ok {
			add(fmt.Sprintf("%s=%d", field, count))
		}
	}
	for _, field := range confirmTextFieldNames {
		if value, ok := confirmFieldValue(args[field]); ok {
			add(field + "=" + confirmQuote(value))
		}
	}
	for _, field := range confirmSizeFieldNames {
		if value, ok := args[field].(string); ok && value != "" {
			add(fmt.Sprintf("%s=%d bytes", field, len(value)))
		}
	}
	message := "Confirm " + name + " on iCloud."
	if len(parts) > 0 {
		// The field list has its own budget, so the trailing guidance is never
		// the part that gets cut.
		message += " Request: " + boundedUTF8(strings.Join(parts, ", "), confirmFieldsBudget) + "."
	}
	message += " Accept runs the effect. Decline or cancel runs nothing."
	return boundedUTF8(message, maxConfirmMessageBytes)
}

// confirmFieldValue renders one identifying argument. A Mail identity arrives
// as text for a mailbox and as a number for a UID, so a whole number is quoted
// like a text value and a fraction names nothing.
func confirmFieldValue(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, typed != ""
	case float64:
		if typed != float64(int64(typed)) {
			return "", false
		}
		return strconv.FormatInt(int64(typed), 10), true
	case int:
		return strconv.Itoa(typed), true
	}
	return "", false
}

// confirmItemCount reports how many entries a container argument holds. Only an
// array counts: a string argument that happens to be named "to" is a path or a
// name, and the summary quotes it instead.
func confirmItemCount(value any) (int, bool) {
	if items, ok := value.([]any); ok {
		return len(items), true
	}
	return 0, false
}

// confirmQuote bounds one caller-supplied value and keeps it on one line. It
// replaces control characters, DEL, quotes, the Unicode line separators, and
// every character that reorders text without breaking the line, so a caller
// value cannot make the quoted target read as something else.
func confirmQuote(value string) string {
	if !utf8.ValidString(value) {
		value = strings.ToValidUTF8(value, "")
	}
	var builder strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == '"' || confirmQuoteReplaced(r) {
			builder.WriteByte('\'')
			continue
		}
		builder.WriteRune(r)
	}
	return "\"" + boundedUTF8(builder.String(), maxConfirmFieldBytes) + "\""
}

// confirmQuoteReplaced reports whether one rune must not reach the prompt. The
// line separators end a line. The direction controls (U+061C, U+200E, U+200F,
// U+202A to U+202E, U+2066 to U+2069) keep a value on one line while reversing
// its visual order, so they go too.
func confirmQuoteReplaced(r rune) bool {
	switch {
	case r == 0x2028 || r == 0x2029:
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200e, r == 0x200f, r == 0x061c:
		return true
	}
	return false
}

// confirmErrorResult builds the stable structured error of a refused effect.
func confirmErrorResult(red *security.Redactor, code, message, reconciliation string) *mcp.CallToolResult {
	payload := toolErrorPayload{Code: code, Message: message, Reconciliation: reconciliation}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return mcp.NewToolResultError(message)
	}
	return mcp.NewToolResultError(boundedUTF8(redact(red, string(encoded)), maxErrorMessageBytes))
}

// logConfirmDenied records a refused effect without naming an argument. The
// record tells the operator that a covered tool was called and that no effect
// ran.
func logConfirmDenied(audit *security.AuditLogger, tool, fingerprint string) {
	if audit == nil {
		return
	}
	audit.LogDomainMutation(tool, "confirmation", "effect", tool+"\x00"+fingerprint, "denied")
}
