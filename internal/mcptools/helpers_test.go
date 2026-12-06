package mcptools

import (
	"encoding/json"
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
