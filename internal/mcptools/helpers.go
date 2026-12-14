// Package mcptools defines the MCP tools and their handlers. This protocol
// layer validates input and writes audit logs. The Calendar, Contacts, and Mail
// domain packages provide network access.
package mcptools

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// maxCalendarResultBytes bounds the text form of one result and every page a
// pager assembles.
const maxCalendarResultBytes = 256 << 10

// MaxResultBytes bounds one tool result as JSON-RPC sends it: every content
// item, including the duplicate text copy, plus structuredContent. It stays
// below the 1 MiB stdio frame of cmd/icloud-mcp, so the writer never replaces
// a result within this budget. A result that cannot fit returns the
// payload_too_large tool error.
const MaxResultBytes = 960 << 10

const (
	maxErrorMessageBytes = 64 << 10
	maxErrorDetailBytes  = 8 << 10
	maxErrorDetails      = 16
)

// datetimeParamDescription builds the description of a start or end parameter.
// It includes the configured default timezone.
//
// Start with a local-time example that has no "Z" suffix. Earlier text showed
// a leading "Z" example. One caller reused a local hour with "Z", which changed
// the intended local time to UTC. The current example removes that conversion
// step.
func datetimeParamDescription(label string, defaultLoc *time.Location) string {
	tz := defaultLocationName(defaultLoc)
	return fmt.Sprintf(
		"%s. Prefer local time without an offset (example: 2026-07-01T14:00:00), read as %s with DST. "+
			"Append Z or an offset only when the user means another timezone.",
		label, tz,
	)
}

// toolErrorPayload is the machine-readable shape of MCP tool errors.
type toolErrorPayload struct {
	Code           string            `json:"code,omitempty"`
	Message        string            `json:"message"`
	Retryable      bool              `json:"retryable,omitempty"`
	RetryAfter     int               `json:"retry_after_seconds,omitempty"`
	Reconciliation string            `json:"reconciliation,omitempty"`
	Details        map[string]string `json:"details,omitempty"`
}

// errorMessage joins the caller-facing context with the error text. A typed
// *icloud.Error already prefixes its code in Error(), so the context must not
// repeat it: "validation: validation: ..." hides the useful part of the message.
// A plain error keeps the context, because it carries no code of its own.
func errorMessage(context string, err error) string {
	if typed := icloud.AsICloudError(err); typed != nil && string(typed.Code) == context {
		return err.Error()
	}
	return fmt.Sprintf("%s: %v", context, err)
}

// errResult builds an error CallToolResult and sends its message through the
// Redactor. All tool errors use this helper. A classified *icloud.Error adds a
// stable JSON code, so agents do not need to parse English text. Another error
// gets the validation code only under an argument context. The result never
// includes raw HTTP or XML bodies.
func errResult(red *security.Redactor, context string, err error) *mcp.CallToolResult {
	msg := boundedUTF8(redact(red, errorMessage(context, err)), maxErrorMessageBytes)
	payload := toolErrorPayload{Message: msg}
	if ie := icloud.AsICloudError(err); ie != nil {
		payload.Code = string(icloud.PublicCode(ie.Code))
		// Keep concurrent_modification visible under both names for agents.
		if ie.Code == icloud.CodeConcurrentModification {
			payload.Code = string(ie.Code)
		}
		payload.Retryable = ie.Retryable
		if ie.RetryAfter > 0 {
			sec := int(ie.RetryAfter.Seconds())
			if sec > 60 {
				sec = 60
			}
			payload.RetryAfter = sec
		}
		if len(ie.Details) > 0 {
			// Keep a deterministic subset: map order would pick a different
			// subset on every call and hide details between two identical
			// failures.
			keys := make([]string, 0, len(ie.Details))
			for key := range ie.Details {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			if len(keys) > maxErrorDetails {
				keys = keys[:maxErrorDetails]
			}
			payload.Details = make(map[string]string, len(keys))
			for _, key := range keys {
				payload.Details[boundedUTF8(redact(red, key), maxErrorDetailBytes)] =
					boundedUTF8(redact(red, ie.Details[key]), maxErrorDetailBytes)
			}
			if ie.Code == icloud.CodeOutcomeUnknown {
				// Read the hint from the error, so the detail limit never
				// drops the only safe next step of an ambiguous mutation.
				payload.Reconciliation = boundedUTF8(redact(red, ie.Details["reconciliation"]), maxErrorDetailBytes)
			}
		}
	} else if isArgumentContext(context) {
		payload.Code = string(icloud.CodeValidation)
	}
	b, mErr := json.Marshal(payload)
	if mErr != nil {
		return mcp.NewToolResultError(msg)
	}
	if len(b) > maxCalendarResultBytes {
		payload.Details = nil
		payload.Reconciliation = ""
		b, mErr = json.Marshal(payload)
		if mErr != nil || len(b) > maxCalendarResultBytes {
			return mcp.NewToolResultError("internal error: error response exceeded its byte limit")
		}
	}
	return mcp.NewToolResultError(string(b))
}

// isArgumentContext reports whether a context marks an argument rejection
// before any request: "validation", "validation error", or "<field>
// parameter". A failure that can occur after a request must use an operation
// context, such as "searching events", so that it does not get this code.
// TestParameterContextsPrecedeRequests enforces the rule for "<field>
// parameter" contexts.
func isArgumentContext(context string) bool {
	return context == "validation" || context == "validation error" || strings.HasSuffix(context, " parameter")
}

func calendarMutationErrorStatus(err error) string {
	if typed := icloud.AsICloudError(err); typed != nil && typed.Code == icloud.CodeOutcomeUnknown {
		return "outcome_unknown"
	}
	return "error"
}

// writeJSON formats payload as indented JSON and returns a success
// CallToolResult. It sends the body through the Redactor to protect the MCP
// success channel, including secrets in Calendar text or echoed server data.
// It sends serialization failures through errResult.
func writeJSON(red *security.Redactor, payload any) *mcp.CallToolResult {
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return errResult(red, "formatting response", err)
	}
	text := redact(red, string(b))
	if len(text) > maxCalendarResultBytes {
		return errResult(red, "formatting response", icloud.NewError(
			icloud.CodePayloadTooLarge, 0, narrowResultMessage("MCP"), nil,
		))
	}
	return structuredOrText(text)
}

// narrowResultMessage names the arguments that make a result smaller.
func narrowResultMessage(domain string) string {
	return "serialized " + domain + " result exceeded 256 KiB; narrow the request with a cursor, a smaller limit, or a smaller body limit"
}

// resultWireBytes returns the size of one result as JSON-RPC sends it.
func resultWireBytes(result *mcp.CallToolResult) int {
	b, err := json.Marshal(result)
	if err != nil {
		return 0
	}
	return len(b)
}

// structuredOrText sends the JSON payload as structured content plus the
// duplicate text copy that hosts without structured-content support read. The
// pair is measured as it goes on the wire: when both copies together exceed
// MaxResultBytes, the text copy is sent alone, because it carries the same JSON
// and it is the form every host reads. Every caller bounds that text form
// below the budget first; textOnlyResult refuses the text form when a future
// caller does not, so no result above the budget reaches the stdio writer.
func structuredOrText(text string) *mcp.CallToolResult {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil || value == nil {
		return textOnlyResult(text)
	}
	result := mcp.NewToolResultStructured(value, text)
	if resultWireBytes(result) > MaxResultBytes {
		return textOnlyResult(text)
	}
	return result
}

// textOnlyResult returns the text form when it fits the wire budget. A text
// form that does not fit becomes the typed payload_too_large error: the stdio
// writer would otherwise replace the frame with a protocol error, which carries
// no tool code and no narrowing hint.
func textOnlyResult(text string) *mcp.CallToolResult {
	result := mcp.NewToolResultText(text)
	if resultWireBytes(result) > MaxResultBytes {
		return resultSizeRefusal()
	}
	return result
}

// resultSizeRefusal is the tool error for a result that no copy can carry.
func resultSizeRefusal() *mcp.CallToolResult {
	payload := toolErrorPayload{
		Code:    string(icloud.CodePayloadTooLarge),
		Message: "serialized MCP result exceeded the 960 KiB wire limit",
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return mcp.NewToolResultError(`{"code":"payload_too_large","message":"serialized result exceeded the wire limit"}`)
	}
	return mcp.NewToolResultError(string(encoded))
}

// writeCalendarJSON applies the Calendar-specific serialized result budget.
// Local capability/validation tools continue to use writeJSON directly.
func writeCalendarJSON(red *security.Redactor, payload any) *mcp.CallToolResult {
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return errResult(red, "formatting response", err)
	}
	return writeCalendarEncoded(red, b)
}

func writeCalendarEncoded(red *security.Redactor, encoded []byte) *mcp.CallToolResult {
	text := redact(red, string(encoded))
	if len(text) > maxCalendarResultBytes {
		return errResult(red, "formatting response", icloud.NewError(
			icloud.CodePayloadTooLarge, 0, narrowResultMessage("Calendar"), nil,
		))
	}
	return structuredOrText(text)
}

func logCalendarMutation(audit *security.AuditLogger, tool, calendarPath, uid, status string) {
	if audit == nil {
		return
	}
	// NUL makes the calendar/UID tuple unambiguous before AuditLogger hashes
	// it into the opaque, process-scoped resource token.
	audit.LogDomainMutation(tool, "calendar", "event", calendarPath+"\x00"+uid, status)
}

func redact(red *security.Redactor, value string) string {
	if red == nil {
		// Production RegisterUnified panics on a nil redactor. Passthrough is
		// only for tightly controlled unit tests of non-secret payloads.
		return value
	}
	return red.Redact(value)
}

func boundedUTF8(value string, limit int) string {
	if !utf8.ValidString(value) {
		value = string([]rune(value))
	}
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	const suffix = "...[truncated]"
	cut := limit - len(suffix)
	if cut <= 0 {
		return suffix[:limit]
	}
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + suffix
}

func optionalStringArg(req mcp.CallToolRequest, name, defaultValue string) (string, error) {
	value, ok := req.GetArguments()[name]
	if !ok {
		return defaultValue, nil
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", name)
	}
	return text, nil
}

func optionalBoolArg(req mcp.CallToolRequest, name string, defaultValue bool) (bool, error) {
	value, ok := req.GetArguments()[name]
	if !ok {
		return defaultValue, nil
	}
	boolean, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be a boolean", name)
	}
	return boolean, nil
}

func optionalIntArg(req mcp.CallToolRequest, name string, defaultValue int) (int, error) {
	value, ok := req.GetArguments()[name]
	if !ok {
		return defaultValue, nil
	}
	var number int64
	switch typed := value.(type) {
	case int:
		return typed, nil
	case int8:
		number = int64(typed)
	case int16:
		number = int64(typed)
	case int32:
		number = int64(typed)
	case int64:
		number = typed
	case uint:
		if uint64(typed) > math.MaxInt64 {
			return 0, fmt.Errorf("%s must be an integer", name)
		}
		number = int64(typed)
	case uint8:
		number = int64(typed)
	case uint16:
		number = int64(typed)
	case uint32:
		number = int64(typed)
	case uint64:
		if typed > math.MaxInt64 {
			return 0, fmt.Errorf("%s must be an integer", name)
		}
		number = int64(typed)
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed < -1<<53 || typed > 1<<53 {
			return 0, fmt.Errorf("%s must be an integer", name)
		}
		number = int64(typed)
	case float32:
		asFloat := float64(typed)
		if math.IsNaN(asFloat) || math.IsInf(asFloat, 0) || math.Trunc(asFloat) != asFloat || asFloat < -1<<53 || asFloat > 1<<53 {
			return 0, fmt.Errorf("%s must be an integer", name)
		}
		number = int64(typed)
	case json.Number:
		// Atoi parses straight into int, so the value needs no narrowing.
		parsed, err := strconv.Atoi(string(typed))
		if err != nil {
			return 0, fmt.Errorf("%s must be an integer", name)
		}
		return parsed, nil
	default:
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	converted := int(number)
	if int64(converted) != number {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	return converted, nil
}
