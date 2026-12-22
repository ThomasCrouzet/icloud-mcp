// Package helperclient is the wire client that the macOS-only domains share.
// One helper process serves every domain; this package owns the request line,
// the response line, the bounds, and the error classification. A domain
// package names its domain, its operations, and the shape of its results. The
// package never opens a network connection.
package helperclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// ProtocolVersion is the only helper protocol version this client speaks.
// The helper app serves one version for every domain, so this value must
// equal the Reminders client version and HelperEnvelope.version in Swift.
const ProtocolVersion = 3

const (
	// MaxRequestBytes bounds one request line, newline included. A JSON
	// escape grows one content byte to six bytes (\u0001), so the frame holds
	// the largest write of any domain after escaping: 256 KiB of control
	// characters need 1.5 MiB. It must stay above the worst case of every
	// domain's largest field, and the Swift helper declares the same value.
	MaxRequestBytes = 2 << 20
	// MaxResponseBytes bounds one response line, newline included.
	MaxResponseBytes = machelper.MaxResponseBytes
	// TokenHexLength is the length of the hex encoded 32-byte token.
	TokenHexLength = machelper.TokenHexLength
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
	Code                string            `json:"code"`
	Reason              string            `json:"reason,omitempty"`
	Message             string            `json:"message,omitempty"`
	CurrentLastModified string            `json:"current_last_modified,omitempty"`
	RetryAfterSeconds   int               `json:"retry_after_seconds,omitempty"`
	Details             map[string]string `json:"details,omitempty"`
}

// emptyArgs encodes as {} for operations without arguments.
type emptyArgs struct{}

// Options configures one domain client. Zero timeouts select the protocol
// defaults.
type Options struct {
	// Domain is the wire name of the domain, for example "drive".
	Domain string
	// Launcher starts the helper. A nil launcher reports not_darwin.
	Launcher Launcher
	// Verifier checks the helper code signature before the token is sent.
	Verifier PeerVerifier
	// RequestAccess starts the helper with --request-access. Only the
	// authorize command sets it.
	RequestAccess bool
	// Connector replaces the socket round trip. Tests use it; a nil
	// connector builds the production one from Verifier and the timeouts.
	Connector       RoundTripper
	ConnectTimeout  time.Duration
	ExchangeTimeout time.Duration
}

// RoundTripper sends one request line on a new connection to a helper socket
// and returns one response line.
type RoundTripper interface {
	RoundTrip(ctx context.Context, socket string, line []byte) ([]byte, error)
}

// Client sends one request per connection to the helper. It is safe for
// concurrent use.
type Client struct {
	domain    string
	launcher  Launcher
	connector RoundTripper

	mu         sync.Mutex
	endpoint   Endpoint
	generation uint64
	launch     LaunchOptions
}

// NewClient returns a client for one domain. The production transport checks
// the identity of the helper before it writes the token, so a client with no
// verifier has no usable transport: it refuses every call with reason
// not_darwin, exactly as a client with no launcher does. An injected connector
// brings its own transport and needs no verifier.
func NewClient(options Options) *Client {
	connector := options.Connector
	if connector == nil && options.Verifier != nil {
		connector = &machelper.Connector{
			Verifier:        options.Verifier,
			ConnectTimeout:  options.ConnectTimeout,
			ExchangeTimeout: options.ExchangeTimeout,
		}
	}
	return &Client{
		domain:    options.Domain,
		launcher:  options.Launcher,
		connector: connector,
		launch: LaunchOptions{
			Domains:       []string{options.Domain},
			RequestAccess: options.RequestAccess,
		},
	}
}

// RequestAccessTimeout bounds the authorize exchange. The helper waits for the
// person at the Mac, so it needs more time than a normal request.
const RequestAccessTimeout = 100 * time.Second

// NewAuthorizeClient returns a production client that starts its helper with
// --request-access. Use it only for the authorize command.
func NewAuthorizeClient(domain string) *Client {
	return NewClient(Options{
		Domain:          domain,
		Launcher:        machelper.NewLauncher(),
		Verifier:        machelper.NewVerifier(),
		RequestAccess:   true,
		ExchangeTimeout: RequestAccessTimeout,
	})
}

// NewDefaultClientWithExchange is NewDefaultClient with a longer bound for one
// request and its response. A domain whose helper call can take longer than
// the default bound uses it.
func NewDefaultClientWithExchange(domain string, exchange time.Duration) *Client {
	return NewClient(Options{
		Domain: domain, Launcher: machelper.NewLauncher(), Verifier: machelper.NewVerifier(),
		ExchangeTimeout: exchange,
	})
}

// NewDefaultClient returns a client for one domain that uses the production
// launcher and peer verifier of this platform.
func NewDefaultClient(domain string) *Client {
	return NewClient(Options{Domain: domain, Launcher: machelper.NewLauncher(), Verifier: machelper.NewVerifier()})
}

// Close removes the socket and token files that this client's launcher
// created. A running helper keeps serving its open listener until its idle
// exit.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseLocked()
	c.endpoint = Endpoint{}
}

// ResultChecker is a decoded result that checks and normalizes its values. A
// domain type implements it to refuse a result that its own contract does not
// allow. A failure counts as a protocol failure: a mutation reports
// outcome_unknown, and a read protocol_error.
type ResultChecker interface {
	Check() error
}

// Call sends one request and decodes its result into out. mutation marks a
// request that changes user data: an unconfirmed exchange then returns
// outcome_unknown instead of a retryable failure.
func (c *Client) Call(ctx context.Context, op string, args any, mutation bool, out any) error {
	if err := ContextError(ctx); err != nil {
		return err
	}
	if c.launcher == nil || c.connector == nil {
		return unavailable(ReasonNotDarwin, "this domain needs the macOS helper")
	}
	endpoint, generation, err := c.currentEndpoint(ctx)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		result, retry, err := c.exchange(ctx, endpoint, op, args, mutation)
		if err == nil {
			decodeErr := DecodeStrict(result, out)
			if checked, ok := out.(ResultChecker); ok && decodeErr == nil {
				decodeErr = checked.Check()
			}
			if decodeErr != nil {
				if mutation {
					return outcomeUnknown("the macOS helper result is not valid; read the item again before a retry")
				}
				return protocolError(ReasonBadResponse, "the macOS helper result does not match the protocol")
			}
			return nil
		}
		if !retry || attempt > 0 {
			return err
		}
		if ctxErr := ContextError(ctx); ctxErr != nil {
			return ctxErr
		}
		endpoint, generation, err = c.relaunch(ctx, generation)
		if err != nil {
			return err
		}
	}
}

func (c *Client) currentEndpoint(ctx context.Context) (Endpoint, uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.endpoint.Socket != "" {
		return c.endpoint, c.generation, nil
	}
	return c.launchLocked(ctx)
}

// relaunch starts a new helper unless another call already replaced the
// endpoint that failed.
func (c *Client) relaunch(ctx context.Context, failed uint64) (Endpoint, uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != failed && c.endpoint.Socket != "" {
		return c.endpoint, c.generation, nil
	}
	return c.launchLocked(ctx)
}

func (c *Client) releaseLocked() {
	releaser, ok := c.launcher.(interface{ Release(Endpoint) })
	if ok && c.endpoint.Socket != "" {
		releaser.Release(c.endpoint)
	}
}

func (c *Client) launchLocked(ctx context.Context) (Endpoint, uint64, error) {
	c.releaseLocked()
	c.endpoint = Endpoint{}
	c.generation++
	options := c.launch
	if len(options.Domains) == 0 {
		options.Domains = []string{c.domain}
	}
	endpoint, err := c.launcher.Launch(ctx, options)
	if err != nil {
		if typed := AsError(err); typed != nil {
			return Endpoint{}, c.generation, typed
		}
		if ctxErr := ContextError(ctx); ctxErr != nil {
			return Endpoint{}, c.generation, ctxErr
		}
		return Endpoint{}, c.generation, unavailable(ReasonLaunchFailed, "the macOS helper did not start")
	}
	if endpoint.Socket == "" || len(endpoint.Token) != TokenHexLength {
		return Endpoint{}, c.generation, unavailable(ReasonLaunchFailed, "the macOS helper did not start")
	}
	c.endpoint = endpoint
	return endpoint, c.generation, nil
}

// exchange sends one request on a new connection. retry is true only when the
// helper certainly did not run the request.
func (c *Client) exchange(ctx context.Context, endpoint Endpoint, op string, args any, mutation bool) (json.RawMessage, bool, error) {
	line, err := encodeRequest(endpoint.Token, c.domain, op, args)
	if err != nil {
		return nil, false, err
	}
	responseLine, err := c.connector.RoundTrip(ctx, endpoint.Socket, line)
	if err != nil {
		if errors.Is(err, machelper.ErrResponseTooLarge) {
			if mutation {
				return nil, false, outcomeUnknown("the macOS helper response exceeds 1 MiB; read the item again before a retry")
			}
			return nil, false, &Error{Code: CodePayloadTooLarge, Reason: ReasonResponseTooLarge, Message: "the macOS helper response exceeds 1 MiB"}
		}
		var after *machelper.AfterDispatchError
		if errors.As(err, &after) {
			return nil, false, c.afterDispatch(ctx, mutation, after.Err)
		}
		if typed := AsError(err); typed != nil {
			// A refused connection is the only failure that certainly did
			// not run the request, so the caller may start a new helper.
			return nil, typed.Reason == ReasonHelperUnreachable, typed
		}
		return nil, false, err
	}
	result, err := decodeResponse(responseLine)
	if err != nil {
		typed := AsError(err)
		if typed != nil && typed.FromHelper && typed.Code == CodeAuthorization && typed.Reason == ReasonBadToken {
			// The helper rejected the token before it ran the request.
			return nil, true, unavailable(ReasonBadToken, "the macOS helper rejected the session token")
		}
		if typed != nil && !typed.FromHelper && mutation {
			return nil, false, outcomeUnknown("the macOS helper response is not valid; read the item again before a retry")
		}
		if typed != nil && typed.FromHelper && typed.Code == CodeTimeout && mutation {
			// The helper stops waiting but cannot always cancel the work, so
			// the change can still complete after this reply.
			return nil, false, outcomeUnknown("the macOS helper did not finish the change in time; read the item again before a retry")
		}
		return nil, false, err
	}
	return result, false, nil
}

// afterDispatch classifies a failure after the request bytes left. A read gets
// timeout or unavailable. A mutation gets outcome_unknown, because the helper
// can have made the change.
func (c *Client) afterDispatch(ctx context.Context, mutation bool, err error) error {
	var netErr interface{ Timeout() bool }
	timedOut := ctx.Err() != nil || (errors.As(err, &netErr) && netErr.Timeout())
	if mutation {
		return outcomeUnknown("the macOS helper did not confirm the change; read the item again before a retry")
	}
	if timedOut {
		return &Error{Code: CodeTimeout, Reason: ReasonDeadline, Message: "the macOS helper did not answer in time", Retryable: true}
	}
	return unavailable(ReasonHelperClosed, "the macOS helper closed the connection without a reply")
}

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
		return nil, &Error{Code: CodeInternal, Message: "macOS helper request encoding failed"}
	}
	if buffer.Len() > MaxRequestBytes {
		return nil, &Error{
			Code:    CodePayloadTooLarge,
			Reason:  "request_too_large",
			Message: fmt.Sprintf("the macOS helper request exceeds %d bytes; shorten the text", MaxRequestBytes),
		}
	}
	return buffer.Bytes(), nil
}

// DecodeStrict decodes one JSON value and rejects unknown fields and trailing
// data. A domain uses it on a raw result that it parses itself.
func DecodeStrict(data []byte, target any) error {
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
	if err := DecodeStrict(line, &envelope); err != nil {
		return nil, protocolError(ReasonBadResponse, "the macOS helper response is not a valid envelope")
	}
	if envelope.V != ProtocolVersion {
		return nil, protocolError(
			ReasonHelperVersionMismatch,
			fmt.Sprintf(
				"macOS helper protocol mismatch: this client speaks version %d; install the current IcloudMcpHelper.app",
				ProtocolVersion,
			),
		)
	}
	if envelope.OK == nil {
		return nil, protocolError(ReasonBadResponse, "the macOS helper response is not a valid envelope")
	}
	if *envelope.OK {
		if envelope.Error != nil || len(envelope.Result) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Result), []byte("null")) {
			return nil, protocolError(ReasonBadResponse, "the macOS helper success has no result")
		}
		return envelope.Result, nil
	}
	if envelope.Error == nil || envelope.Result != nil {
		return nil, protocolError(ReasonBadResponse, "the macOS helper failure has no error")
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
	case "rate_limited":
		code = CodeRateLimited
	}
	reason := wire.Reason
	if !validReason(reason) {
		reason = ""
	}
	message := BoundedText(wire.Message, maxHelperMessageBytes)
	if message == "" {
		message = "the macOS helper refused the request"
	}
	// An older helper refuses an operation it does not know before it reads
	// the domain, so both reasons mean the same thing here.
	if code == CodeValidation && (reason == "unknown_domain" || reason == "unknown_op") {
		message = "the installed macOS helper does not serve this operation; install IcloudMcpHelper.app from the same release as the binary"
	}
	typed := &Error{Code: code, Reason: reason, Message: message, FromHelper: true}
	if code == CodeConflict && (ValidTimestamp(wire.CurrentLastModified) || ValidNanoTimestamp(wire.CurrentLastModified)) {
		typed.CurrentLastModified = wire.CurrentLastModified
	}
	if code == CodeTimeout || code == CodeUnavailable || code == CodeRateLimited {
		typed.Retryable = true
	}
	if code == CodeRateLimited && wire.RetryAfterSeconds >= 1 && wire.RetryAfterSeconds <= MaxRetryAfterSeconds {
		typed.RetryAfterSeconds = wire.RetryAfterSeconds
	}
	if code == CodeUnavailable {
		typed.Details = upstreamDetails(wire.Details)
	}
	return typed
}

// upstreamDetails keeps the error domain and the error code of an upstream
// failure, and only when both are short machine values. A caller value never
// passes: the helper names a domain from a fixed list and a code made of
// digits, or the word call_timeout.
func upstreamDetails(wire map[string]string) map[string]string {
	domain, code := wire["domain"], wire["code"]
	switch domain {
	case "MKErrorDomain", "kCLErrorDomain", "NSURLErrorDomain", "other", "helper":
	default:
		return nil
	}
	if code != "call_timeout" {
		digits := strings.TrimPrefix(code, "-")
		if digits == "" || len(digits) > 6 || strings.Trim(digits, "0123456789") != "" {
			return nil
		}
	}
	return map[string]string{"domain": domain, "code": code}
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

// BoundedText keeps valid UTF-8 without controls and cuts it at limit bytes.
func BoundedText(value string, limit int) string {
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
