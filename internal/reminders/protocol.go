// Package reminders talks to the signed macOS helper app over a local Unix
// socket. The helper owns EventKit and the TCC grant; internal/machelper owns
// the launch and the socket. This package owns the Reminders wire protocol
// (version 2), its bounds, and the client. It never opens a network
// connection.
package reminders

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// ProtocolVersion is the only helper protocol version this client speaks.
// Version 3 adds alarms, recurrence, the reminder location, the completion
// date, and the reminder list operations.
const ProtocolVersion = 3

const (
	// MaxRequestBytes bounds one request line, newline included.
	MaxRequestBytes = 64 << 10
	// MaxResponseBytes bounds one response line, newline included.
	MaxResponseBytes = machelper.MaxResponseBytes
	// TokenHexLength is the length of the hex encoded 32-byte token.
	TokenHexLength = machelper.TokenHexLength
)

// Operation names.
const (
	OpStatus        = "status"
	OpRequestAccess = "request_access"
	OpListLists     = "list_lists"
	OpSearch        = "search"
	OpGet           = "get"
	OpCreate        = "create"
	OpUpdate        = "update"
	OpDelete        = "delete"
	OpCreateList    = "create_list"
	OpUpdateList    = "update_list"
	OpDeleteList    = "delete_list"
)

// Authorization values reported by status.
const (
	AuthorizationFullAccess    = "full_access"
	AuthorizationNotDetermined = "not_determined"
	AuthorizationDenied        = "denied"
	AuthorizationRestricted    = "restricted"
	AuthorizationWriteOnly     = "write_only"
)

type request struct {
	V      int    `json:"v"`
	Domain string `json:"domain"`
	Token  string `json:"token"`
	Op     string `json:"op"`
	Args   any    `json:"args"`
}

type response struct {
	V      int             `json:"v"`
	OK     *bool           `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *wireError      `json:"error,omitempty"`
}

type wireError struct {
	Code                string `json:"code"`
	Reason              string `json:"reason,omitempty"`
	Message             string `json:"message,omitempty"`
	CurrentLastModified string `json:"current_last_modified,omitempty"`
}

// emptyArgs encodes as {} for operations without arguments.
type emptyArgs struct{}

// encodeRequest returns one request line. It refuses a line above
// MaxRequestBytes before any byte reaches the helper.
func encodeRequest(token, domain, op string, args any) ([]byte, error) {
	if args == nil {
		args = emptyArgs{}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	envelope := request{V: ProtocolVersion, Domain: domain, Token: token, Op: op, Args: args}
	if err := encoder.Encode(envelope); err != nil {
		return nil, &Error{Code: CodeInternal, Message: "Reminders request encoding failed"}
	}
	if buffer.Len() > MaxRequestBytes {
		return nil, &Error{Code: CodePayloadTooLarge, Reason: "request_too_large", Message: "Reminders request exceeds 64 KiB"}
	}
	return buffer.Bytes(), nil
}

// decodeStrict decodes one JSON value and rejects unknown fields and
// trailing data.
func decodeStrict(data []byte, target any) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("invalid UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.More() {
		return fmt.Errorf("trailing data")
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing data")
	}
	return nil
}

// decodeResponse checks the envelope and returns the raw result of a success
// or the typed helper error of a failure.
func decodeResponse(line []byte) (json.RawMessage, error) {
	var envelope response
	if err := decodeStrict(line, &envelope); err != nil {
		return nil, protocolError(ReasonBadResponse, "Reminders helper response is not a valid envelope")
	}
	if envelope.V != ProtocolVersion {
		// An older helper, or one from a newer release, speaks another
		// protocol. Fail closed with a message that names the fix.
		return nil, protocolError(
			ReasonHelperVersionMismatch,
			"macOS helper protocol mismatch: this client speaks version 3; install the current IcloudMcpHelper.app",
		)
	}
	if envelope.OK == nil {
		return nil, protocolError(ReasonBadResponse, "Reminders helper response is not a valid envelope")
	}
	if *envelope.OK {
		if envelope.Error != nil || len(envelope.Result) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Result), []byte("null")) {
			return nil, protocolError(ReasonBadResponse, "Reminders helper success has no result")
		}
		return envelope.Result, nil
	}
	if envelope.Error == nil || envelope.Result != nil {
		return nil, protocolError(ReasonBadResponse, "Reminders helper failure has no error")
	}
	return nil, helperError(envelope.Error)
}

// helperError converts a wire error to a typed error with a known code. An
// unknown code becomes internal_error. The message is bounded.
func helperError(wire *wireError) error {
	code := CodeInternal
	switch wire.Code {
	case "validation":
		code = CodeValidation
	case "not_found":
		code = CodeNotFound
	case "conflict":
		code = CodeConflict
	case "authorization":
		code = CodeAuthorization
	case "unavailable":
		code = CodeUnavailable
	case "payload_too_large":
		code = CodePayloadTooLarge
	case "timeout":
		code = CodeTimeout
	}
	reason := wire.Reason
	if !validReason(reason) {
		reason = ""
	}
	message := boundedText(wire.Message, maxHelperMessageBytes)
	if message == "" {
		message = "Reminders helper refused the request"
	}
	typed := &Error{Code: code, Reason: reason, Message: message, FromHelper: true}
	if code == CodeConflict && validTimestamp(wire.CurrentLastModified) {
		typed.CurrentLastModified = wire.CurrentLastModified
	}
	if code == CodeTimeout || code == CodeUnavailable {
		typed.Retryable = true
	}
	return typed
}

// validReason accepts a stable lower-case reason string of at most 64 bytes.
func validReason(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

const maxHelperMessageBytes = 512

// boundedText keeps valid UTF-8 without controls and cuts it at limit bytes.
func boundedText(value string, limit int) string {
	var builder bytes.Buffer
	for _, r := range value {
		if r == utf8.RuneError || r < 0x20 || r == 0x7f {
			r = ' '
		}
		if builder.Len()+utf8.RuneLen(r) > limit {
			break
		}
		builder.WriteRune(r)
	}
	return builder.String()
}
