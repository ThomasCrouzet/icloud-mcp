// Package reminders talks to the signed macOS Reminders helper over a local
// Unix socket. The helper owns EventKit and the TCC grant. This package owns
// the wire protocol (version 1), its bounds, the client, and the launcher.
// It never opens a network connection.
package reminders

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// ProtocolVersion is the only helper protocol version this client speaks.
const ProtocolVersion = 1

const (
	// MaxRequestBytes bounds one request line, newline included.
	MaxRequestBytes = 64 << 10
	// MaxResponseBytes bounds one response line, newline included.
	MaxResponseBytes = 1 << 20
	// TokenHexLength is the length of the hex encoded 32-byte token.
	TokenHexLength = 64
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
	V     int    `json:"v"`
	Token string `json:"token"`
	Op    string `json:"op"`
	Args  any    `json:"args"`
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
func encodeRequest(token, op string, args any) ([]byte, error) {
	if args == nil {
		args = emptyArgs{}
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(request{V: ProtocolVersion, Token: token, Op: op, Args: args}); err != nil {
		return nil, &Error{Code: CodeInternal, Message: "Reminders request encoding failed"}
	}
	if buffer.Len() > MaxRequestBytes {
		return nil, &Error{Code: CodePayloadTooLarge, Reason: "request_too_large", Message: "Reminders request exceeds 64 KiB"}
	}
	return buffer.Bytes(), nil
}

var errResponseTooLarge = errors.New("response too large")

// readResponseLine reads one newline-terminated line of at most
// MaxResponseBytes. It stops reading at the limit, so a helper that streams
// without end cannot grow memory or hold the caller.
func readResponseLine(reader io.Reader) ([]byte, error) {
	buffer := make([]byte, 0, 4096)
	chunk := make([]byte, 32<<10)
	for {
		n, err := reader.Read(chunk)
		if n > 0 {
			data := chunk[:n]
			if index := bytes.IndexByte(data, '\n'); index >= 0 {
				if len(buffer)+index+1 > MaxResponseBytes {
					return nil, errResponseTooLarge
				}
				return append(buffer, data[:index]...), nil
			}
			if len(buffer)+n >= MaxResponseBytes {
				return nil, errResponseTooLarge
			}
			buffer = append(buffer, data...)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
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
		return nil, protocolError("Reminders helper response is not a valid envelope")
	}
	if envelope.V != ProtocolVersion || envelope.OK == nil {
		return nil, protocolError("Reminders helper response has an unsupported version")
	}
	if *envelope.OK {
		if envelope.Error != nil || len(envelope.Result) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Result), []byte("null")) {
			return nil, protocolError("Reminders helper success has no result")
		}
		return envelope.Result, nil
	}
	if envelope.Error == nil || envelope.Result != nil {
		return nil, protocolError("Reminders helper failure has no error")
	}
	return nil, helperError(envelope.Error)
}

func protocolError(message string) error {
	return &Error{Code: CodeProtocolError, Reason: "bad_response", Message: message}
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
	typed := &Error{Code: code, Reason: reason, Message: message, fromHelper: true}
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
