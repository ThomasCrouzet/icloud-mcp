package reminders

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// Client timeouts from the protocol.
const (
	DefaultConnectTimeout  = machelper.DefaultConnectTimeout
	DefaultExchangeTimeout = machelper.DefaultExchangeTimeout
	// RequestAccessTimeout bounds the authorize exchange. The helper waits
	// at most 90 s for the person at the Mac, and the helper answer needs a
	// margin. The authorize command gives the whole exchange 120 s.
	RequestAccessTimeout = 100 * time.Second
)

// Endpoint is a running helper: its socket path and the token that the Go side
// wrote for it. The token stays in memory only.
type Endpoint = machelper.Endpoint

// LaunchOptions selects how the helper starts.
type LaunchOptions = machelper.LaunchOptions

// Launcher starts a new helper and returns its endpoint once the socket
// exists. Errors are *Error values with code unavailable.
type Launcher = machelper.Launcher

// PeerVerifier checks the process on the other end of a connected socket
// before the client writes any byte. An error means the peer is not the signed
// helper of the current user.
type PeerVerifier = machelper.PeerVerifier

// Supported reports whether this build can run the macOS helper.
func Supported() bool { return machelper.Supported() }

// DevAdhocHelper reports a development build that accepts an ad hoc signed
// helper.
const DevAdhocHelper = machelper.DevAdhocHelper

// Options configures a client. Zero timeouts select the protocol defaults.
type Options struct {
	Launcher Launcher
	Verifier PeerVerifier
	// RequestAccess starts the helper with --request-access. Only the
	// authorize command sets it.
	RequestAccess   bool
	ConnectTimeout  time.Duration
	ExchangeTimeout time.Duration
}

// Client sends one request per connection to the helper. It is safe for
// concurrent use.
type Client struct {
	launcher  Launcher
	connector machelper.Connector

	mu         sync.Mutex
	endpoint   Endpoint
	generation uint64
	launch     LaunchOptions
}

// NewClient returns a client with an injected launcher and verifier.
func NewClient(options Options) *Client {
	return &Client{
		launcher: options.Launcher,
		connector: machelper.Connector{
			Verifier:        options.Verifier,
			ConnectTimeout:  options.ConnectTimeout,
			ExchangeTimeout: options.ExchangeTimeout,
		},
		launch: LaunchOptions{
			Domains:       []string{machelper.DomainReminders},
			RequestAccess: options.RequestAccess,
		},
	}
}

// NewDefaultClient returns the production client of this platform. On a
// platform other than macOS every call fails with reason not_darwin.
func NewDefaultClient() *Client {
	return NewClient(Options{Launcher: machelper.NewLauncher(), Verifier: machelper.NewVerifier()})
}

// NewAuthorizeClient returns a production client that starts its helper with
// --request-access. Use it only for the authorize command.
func NewAuthorizeClient() *Client {
	client := NewClient(Options{
		Launcher:        machelper.NewLauncher(),
		Verifier:        machelper.NewVerifier(),
		RequestAccess:   true,
		ExchangeTimeout: RequestAccessTimeout,
	})
	return client
}

// Status returns the helper status. It never needs the TCC grant.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.call(ctx, OpStatus, nil, false, &status)
	return status, err
}

// RequestAccess asks macOS for the Reminders grant. The helper allows it only
// when it was started with --request-access.
func (c *Client) RequestAccess(ctx context.Context) (Status, error) {
	var status Status
	err := c.call(ctx, OpRequestAccess, nil, false, &status)
	return status, err
}

// ListLists returns the Reminders lists.
func (c *Client) ListLists(ctx context.Context) (ListsResult, error) {
	var result ListsResult
	if err := c.call(ctx, OpListLists, nil, false, &result); err != nil {
		return ListsResult{}, err
	}
	if len(result.Lists) > MaxLists {
		return ListsResult{}, protocolError(ReasonBadResponse, "Reminders helper returned too many lists")
	}
	if result.Lists == nil {
		result.Lists = []List{}
	}
	for index := range result.Lists {
		if err := result.Lists[index].checkColor(); err != nil {
			return ListsResult{}, protocolError(ReasonBadResponse, "Reminders helper returned an invalid list color")
		}
	}
	return result, nil
}

// Search returns reminders that match args.
func (c *Client) Search(ctx context.Context, args SearchArgs) (SearchResult, error) {
	var result SearchResult
	if err := c.call(ctx, OpSearch, args, false, &result); err != nil {
		return SearchResult{}, err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if len(result.Reminders) > limit {
		return SearchResult{}, protocolError(ReasonBadResponse, "Reminders helper returned more reminders than the limit")
	}
	if result.Reminders == nil {
		result.Reminders = []Reminder{}
	}
	return result, nil
}

// Get returns one reminder.
func (c *Client) Get(ctx context.Context, id string) (Reminder, error) {
	var result reminderResult
	err := c.call(ctx, OpGet, getArgs{ID: id}, false, &result)
	return result.Reminder, err
}

// Create creates one reminder.
func (c *Client) Create(ctx context.Context, args CreateArgs) (Reminder, error) {
	var result reminderResult
	err := c.call(ctx, OpCreate, args, true, &result)
	return result.Reminder, err
}

// Update changes one reminder when its last_modified still matches.
func (c *Client) Update(ctx context.Context, args UpdateArgs) (Reminder, error) {
	var result reminderResult
	err := c.call(ctx, OpUpdate, args, true, &result)
	return result.Reminder, err
}

// Delete removes one reminder when its last_modified still matches.
func (c *Client) Delete(ctx context.Context, args DeleteArgs) (DeleteResult, error) {
	var result DeleteResult
	err := c.call(ctx, OpDelete, args, true, &result)
	return result, err
}

// CreateList adds one Reminders list.
func (c *Client) CreateList(ctx context.Context, args ListArgs) (ListMutationResult, error) {
	var result ListMutationResult
	err := c.call(ctx, OpCreateList, args, true, &result)
	return result, err
}

// UpdateList changes the title or color of one list.
func (c *Client) UpdateList(ctx context.Context, args ListUpdateArgs) (ListMutationResult, error) {
	var result ListMutationResult
	err := c.call(ctx, OpUpdateList, args, true, &result)
	return result, err
}

// DeleteList removes one list and, when args.DeleteReminders is true, the
// reminders it holds.
func (c *Client) DeleteList(ctx context.Context, args DeleteListArgs) (DeleteListResult, error) {
	var result DeleteListResult
	err := c.call(ctx, OpDeleteList, args, true, &result)
	return result, err
}

// resultChecker is a decoded result that checks and normalizes its values.
type resultChecker interface {
	check() error
}

func (r *reminderResult) check() error {
	r.Reminder.normalize()
	if err := r.Reminder.checkDates(); err != nil {
		return err
	}
	return r.Reminder.checkDepth()
}

func (r *SearchResult) check() error {
	for index := range r.Reminders {
		r.Reminders[index].normalize()
		if err := r.Reminders[index].checkDates(); err != nil {
			return err
		}
		if err := r.Reminders[index].checkDepth(); err != nil {
			return err
		}
	}
	return nil
}

func contextError(ctx context.Context) error { return machelper.ContextError(ctx) }

// call runs one exchange. A done context fails before any launch or
// connection. A refused connection or a bad_token reply means the helper did
// not run the request, so the client starts a new helper and tries once more.
// No other failure is retried.
func (c *Client) call(ctx context.Context, op string, args any, mutation bool, out any) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	if c.launcher == nil || c.connector.Verifier == nil {
		return unavailable(ReasonNotDarwin, "Reminders need the macOS helper")
	}
	endpoint, generation, err := c.currentEndpoint(ctx)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		result, retry, err := c.exchange(ctx, endpoint, op, args, mutation)
		if err == nil {
			decodeErr := decodeStrict(result, out)
			if checked, ok := out.(resultChecker); ok && decodeErr == nil {
				decodeErr = checked.check()
			}
			if decodeErr != nil {
				if mutation {
					return outcomeUnknown("Reminders helper result is not valid; re-read the reminder before a retry")
				}
				return protocolError(ReasonBadResponse, "Reminders helper result does not match the protocol")
			}
			return nil
		}
		if !retry || attempt > 0 {
			return err
		}
		if ctxErr := contextError(ctx); ctxErr != nil {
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

// Close removes the socket and token files that this client's launcher
// created. A running helper keeps serving its open listener until its idle
// exit. Close does not stop later calls: they start a new helper.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseLocked()
	c.endpoint = Endpoint{}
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
		options.Domains = []string{machelper.DomainReminders}
	}
	endpoint, err := c.launcher.Launch(ctx, options)
	if err != nil {
		if typed := AsError(err); typed != nil {
			return Endpoint{}, c.generation, typed
		}
		if ctxErr := contextError(ctx); ctxErr != nil {
			return Endpoint{}, c.generation, ctxErr
		}
		return Endpoint{}, c.generation, unavailable(ReasonLaunchFailed, "macOS helper did not start")
	}
	if endpoint.Socket == "" || len(endpoint.Token) != TokenHexLength {
		return Endpoint{}, c.generation, unavailable(ReasonLaunchFailed, "macOS helper did not start")
	}
	c.endpoint = endpoint
	return endpoint, c.generation, nil
}

// exchange sends one request on a new connection. retry is true only when the
// helper certainly did not run the request.
func (c *Client) exchange(ctx context.Context, endpoint Endpoint, op string, args any, mutation bool) (json.RawMessage, bool, error) {
	line, err := encodeRequest(endpoint.Token, machelper.DomainReminders, op, args)
	if err != nil {
		return nil, false, err
	}
	response, err := c.connector.RoundTrip(ctx, endpoint.Socket, line)
	if err != nil {
		if errors.Is(err, machelper.ErrResponseTooLarge) {
			if mutation {
				return nil, false, outcomeUnknown("Reminders helper response exceeds 1 MiB; re-read the reminder before a retry")
			}
			return nil, false, &Error{Code: CodePayloadTooLarge, Reason: ReasonResponseTooLarge, Message: "Reminders helper response exceeds 1 MiB"}
		}
		var after *machelper.AfterDispatchError
		if errors.As(err, &after) {
			return nil, false, c.afterDispatch(ctx, mutation, after.Err)
		}
		if typed := AsError(err); typed != nil {
			// A refused connection is the only failure that certainly did not
			// run the request, so the caller may start a new helper.
			return nil, typed.Reason == ReasonHelperUnreachable, typed
		}
		return nil, false, err
	}
	result, err := decodeResponse(response)
	if err != nil {
		typed := AsError(err)
		if typed != nil && typed.FromHelper && typed.Code == CodeAuthorization && typed.Reason == ReasonBadToken {
			// The helper rejected the token before it ran the request.
			return nil, true, unavailable(ReasonBadToken, "Reminders helper rejected the session token")
		}
		if typed != nil && !typed.FromHelper && mutation {
			return nil, false, outcomeUnknown("Reminders helper response is not valid; re-read the reminder before a retry")
		}
		if typed != nil && typed.FromHelper && typed.Code == CodeTimeout && mutation {
			// The helper stops waiting for EventKit but cannot cancel it, so
			// the write can still complete after this reply.
			return nil, false, outcomeUnknown("Reminders helper did not finish the change in time; re-read the reminder before a retry")
		}
		return nil, false, err
	}
	return result, false, nil
}

// afterDispatch classifies a failure after the request bytes left. A read gets
// timeout or unavailable. A mutation gets outcome_unknown, because the helper
// can have saved the change.
func (c *Client) afterDispatch(ctx context.Context, mutation bool, err error) error {
	var netErr interface{ Timeout() bool }
	timedOut := ctx.Err() != nil || (errors.As(err, &netErr) && netErr.Timeout())
	if mutation {
		return outcomeUnknown("Reminders helper did not confirm the change; re-read the reminder before a retry")
	}
	if timedOut {
		return &Error{Code: CodeTimeout, Reason: ReasonDeadline, Message: "Reminders helper did not answer in time", Retryable: true}
	}
	return unavailable(ReasonHelperClosed, "Reminders helper closed the connection without a reply")
}

func outcomeUnknown(message string) *Error {
	return &Error{Code: CodeOutcomeUnknown, Reason: "unconfirmed", Message: message}
}
