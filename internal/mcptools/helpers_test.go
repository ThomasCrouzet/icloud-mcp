package mcptools

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// TestErrResult_StructuredCodeForClassifiedError: a classified CalDAV error
// must surface its stable code as JSON so agents can branch on it without
// parsing the English message.
func TestErrResult_StructuredCodeForClassifiedError(t *testing.T) {
	red := testDeps(&icloud.MockService{}).Redactor
	err := icloud.NewError(icloud.CodeConcurrentModification, 412, "etag mismatch", nil)
	res := errResult(red, "updating event", err)
	if !res.IsError {
		t.Fatal("expected error result")
	}
	text := resultText(t, res)
	var payload toolErrorPayload
	if jerr := json.Unmarshal([]byte(text), &payload); jerr != nil {
		t.Fatalf("error payload is not JSON: %v\n%s", jerr, text)
	}
	if payload.Code != string(icloud.CodeConcurrentModification) {
		t.Errorf("code = %q, want %q", payload.Code, icloud.CodeConcurrentModification)
	}
	if !strings.Contains(payload.Message, "updating event") {
		t.Errorf("message = %q, want context prefix", payload.Message)
	}
}

func TestErrResult_OutcomeUnknownIncludesReconciliation(t *testing.T) {
	red := testDeps(&icloud.MockService{}).Redactor
	err := &icloud.Error{
		Code:    icloud.CodeOutcomeUnknown,
		Message: "mutation outcome is unknown",
		Details: map[string]string{"reconciliation": "re-read the event before retrying"},
	}
	res := errResult(red, "creating event", err)
	var payload toolErrorPayload
	if unmarshalErr := json.Unmarshal([]byte(resultText(t, res)), &payload); unmarshalErr != nil {
		t.Fatal(unmarshalErr)
	}
	if payload.Code != string(icloud.CodeOutcomeUnknown) || payload.Reconciliation == "" {
		t.Fatalf("payload = %+v", payload)
	}
	if status := calendarMutationErrorStatus(err); status != "outcome_unknown" {
		t.Fatalf("audit status = %q", status)
	}
}

// TestErrResultKeepsTheSameDetailSubset: an error with more details than the
// payload keeps must repeat the same subset on every call. Map order would
// otherwise pick a different subset each time.
func TestErrResultKeepsTheSameDetailSubset(t *testing.T) {
	red := testDeps(&icloud.MockService{}).Redactor
	details := map[string]string{}
	want := map[string]string{}
	for index := 0; index < maxErrorDetails+8; index++ {
		key := fmt.Sprintf("field-%02d", index)
		details[key] = fmt.Sprintf("value-%02d", index)
		if index < maxErrorDetails {
			want[key] = details[key]
		}
	}
	err := &icloud.Error{Code: icloud.CodeUnavailable, Status: 503, Message: "the server is busy", Details: details}
	first := resultText(t, errResult(red, "searching events", err))
	for attempt := 0; attempt < 20; attempt++ {
		if got := resultText(t, errResult(red, "searching events", err)); got != first {
			t.Fatalf("attempt %d payload = %s, want %s", attempt, got, first)
		}
	}
	var payload toolErrorPayload
	if err := json.Unmarshal([]byte(first), &payload); err != nil {
		t.Fatalf("error payload is not JSON: %v\n%s", err, first)
	}
	if !reflect.DeepEqual(payload.Details, want) {
		t.Fatalf("details = %v, want the %d sorted keys %v", payload.Details, maxErrorDetails, want)
	}
}

// TestErrResultKeepsTheReconciliationHintAtTheDetailLimit: the recovery hint is
// the only safe next step of an ambiguous mutation, so the detail limit must
// never drop it. A version that read the hint from the kept subset lost it only
// on some map orders, so one call proved little. The details outnumber the kept
// subset by far and the test checks every payload of a repeated call.
func TestErrResultKeepsTheReconciliationHintAtTheDetailLimit(t *testing.T) {
	red := testDeps(&icloud.MockService{}).Redactor
	const hint = "re-read the event before retrying"
	details := map[string]string{"reconciliation": hint}
	for index := 0; index < maxErrorDetails*4; index++ {
		details[fmt.Sprintf("field-%02d", index)] = "value"
	}
	err := &icloud.Error{
		Code:    icloud.CodeOutcomeUnknown,
		Message: "mutation outcome is unknown",
		Details: details,
	}
	for attempt := 0; attempt < 40; attempt++ {
		var payload toolErrorPayload
		if unmarshalErr := json.Unmarshal([]byte(resultText(t, errResult(red, "updating event", err))), &payload); unmarshalErr != nil {
			t.Fatalf("attempt %d: %v", attempt, unmarshalErr)
		}
		if payload.Reconciliation != hint {
			t.Fatalf("attempt %d reconciliation = %q, want %q", attempt, payload.Reconciliation, hint)
		}
	}
}

// TestStructuredOrTextKeepsTheTextFormAtTheWireBudget: the duplicate text copy
// must not push a result above the wire budget. The text form carries the same
// JSON and is the form every host reads, so it is the copy that stays.
func TestStructuredOrTextKeepsTheTextFormAtTheWireBudget(t *testing.T) {
	small := `{"body":"` + strings.Repeat("b", 146<<10) + `"}`
	both := structuredOrText(small)
	if both.StructuredContent == nil || len(both.Content) != 1 {
		t.Fatalf("a result within the budget lost a copy: structured=%v content=%d", both.StructuredContent != nil, len(both.Content))
	}
	if resultWireBytes(both) > MaxResultBytes {
		t.Fatalf("paired result size = %d, want at most %d", resultWireBytes(both), MaxResultBytes)
	}

	large := `{"body":"` + strings.Repeat("b", 500<<10) + `"}`
	single := structuredOrText(large)
	if single.StructuredContent != nil {
		t.Fatal("duplicate text copy kept above the wire budget")
	}
	if len(single.Content) != 1 || resultWireBytes(single) > MaxResultBytes {
		t.Fatalf("reduced result content=%d size=%d", len(single.Content), resultWireBytes(single))
	}
	if resultText(t, single) != large {
		t.Fatal("reduced result lost the text form")
	}
}

// TestStructuredOrTextRefusesATextFormAboveTheWireBudget: the reduced text form
// is the last copy. A text form that is itself above the wire budget must
// become the typed payload_too_large error, because the stdio writer would
// otherwise replace the frame with a protocol error and the caller would get no
// tool error and no narrowing hint.
func TestStructuredOrTextRefusesATextFormAboveTheWireBudget(t *testing.T) {
	text := `{"body":"` + strings.Repeat("b", MaxResultBytes) + `"}`
	res := structuredOrText(text)
	if !res.IsError {
		t.Fatalf("text form above the wire budget was delivered: size=%d, budget=%d", resultWireBytes(res), MaxResultBytes)
	}
	var payload toolErrorPayload
	if err := json.Unmarshal([]byte(resultText(t, res)), &payload); err != nil {
		t.Fatalf("refusal is not the project error payload: %v\n%s", err, resultText(t, res))
	}
	if payload.Code != string(icloud.CodePayloadTooLarge) {
		t.Fatalf("code = %q, want %q", payload.Code, icloud.CodePayloadTooLarge)
	}
	if resultWireBytes(res) > MaxResultBytes {
		t.Fatalf("refusal size = %d, want at most %d", resultWireBytes(res), MaxResultBytes)
	}
}
