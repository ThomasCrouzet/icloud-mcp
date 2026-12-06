package reminders

import (
	"context"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// ProtocolVersion is the helper protocol version that this package speaks. It
// is the shared one: one helper app serves every domain.
const ProtocolVersion = helperclient.ProtocolVersion

// Client timeouts from the protocol.
const (
	DefaultConnectTimeout  = machelper.DefaultConnectTimeout
	DefaultExchangeTimeout = machelper.DefaultExchangeTimeout
	// RequestAccessTimeout bounds the authorize exchange. The helper waits
	// at most 90 s for the person at the Mac, and the helper answer needs a
	// margin. The authorize command gives the whole exchange 120 s.
	RequestAccessTimeout = helperclient.RequestAccessTimeout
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

// shared returns the options of the shared transport for this domain.
func (o Options) shared() helperclient.Options {
	return helperclient.Options{
		Domain:          machelper.DomainReminders,
		Launcher:        o.Launcher,
		Verifier:        o.Verifier,
		RequestAccess:   o.RequestAccess,
		ConnectTimeout:  o.ConnectTimeout,
		ExchangeTimeout: o.ExchangeTimeout,
	}
}

// Client is the Reminders client of the helper. Every request goes through the
// shared helper transport of internal/helperclient, which owns the wire
// envelope, the bounds, the retry rule, and the error classification. This
// package owns the Reminders operations and the shape of their results. The
// client is safe for concurrent use.
type Client struct {
	helper *helperclient.Client
}

// NewClient returns a client with an injected launcher and verifier.
func NewClient(options Options) *Client {
	return &Client{helper: helperclient.NewClient(options.shared())}
}

// NewDefaultClient returns the production client of this platform. On a
// platform other than macOS every call fails with reason not_darwin.
func NewDefaultClient() *Client {
	return NewClient(Options{Launcher: machelper.NewLauncher(), Verifier: machelper.NewVerifier()})
}

// NewAuthorizeClient returns a production client that starts its helper with
// --request-access. Use it only for the authorize command.
func NewAuthorizeClient() *Client {
	return &Client{helper: helperclient.NewAuthorizeClient(machelper.DomainReminders)}
}

// Close removes the socket and token files that this client's launcher
// created. A running helper keeps serving its open listener until its idle
// exit.
func (c *Client) Close() {
	if c != nil && c.helper != nil {
		c.helper.Close()
	}
}

// Status returns the helper status. It never needs the TCC grant.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpStatus, nil, false, &status)
	return status, err
}

// RequestAccess asks macOS for the Reminders grant. The helper allows it only
// when it was started with --request-access.
func (c *Client) RequestAccess(ctx context.Context) (Status, error) {
	var status Status
	err := c.helper.Call(ctx, OpRequestAccess, nil, false, &status)
	return status, err
}

// ListLists returns the Reminders lists.
func (c *Client) ListLists(ctx context.Context) (ListsResult, error) {
	var result ListsResult
	if err := c.helper.Call(ctx, OpListLists, nil, false, &result); err != nil {
		return ListsResult{}, err
	}
	if len(result.Lists) > MaxLists {
		return ListsResult{}, protocolError(ReasonBadResponse, "the Reminders helper returned too many lists")
	}
	if result.Lists == nil {
		result.Lists = []List{}
	}
	for index := range result.Lists {
		if err := result.Lists[index].checkColor(); err != nil {
			return ListsResult{}, protocolError(ReasonBadResponse, "the Reminders helper returned an invalid list color")
		}
	}
	return result, nil
}

// Search returns reminders that match args.
func (c *Client) Search(ctx context.Context, args SearchArgs) (SearchResult, error) {
	var result SearchResult
	if err := c.helper.Call(ctx, OpSearch, args, false, &result); err != nil {
		return SearchResult{}, err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if len(result.Reminders) > limit {
		return SearchResult{}, protocolError(ReasonBadResponse, "the Reminders helper returned more reminders than the limit")
	}
	if result.Reminders == nil {
		result.Reminders = []Reminder{}
	}
	return result, nil
}

// Get returns one reminder.
func (c *Client) Get(ctx context.Context, id string) (Reminder, error) {
	var result reminderResult
	err := c.helper.Call(ctx, OpGet, getArgs{ID: id}, false, &result)
	return result.Reminder, err
}

// Create creates one reminder.
func (c *Client) Create(ctx context.Context, args CreateArgs) (Reminder, error) {
	var result reminderResult
	err := c.helper.Call(ctx, OpCreate, args, true, &result)
	return result.Reminder, err
}

// Update changes one reminder when its last_modified still matches.
func (c *Client) Update(ctx context.Context, args UpdateArgs) (Reminder, error) {
	var result reminderResult
	err := c.helper.Call(ctx, OpUpdate, args, true, &result)
	return result.Reminder, err
}

// Delete removes one reminder when its last_modified still matches.
func (c *Client) Delete(ctx context.Context, args DeleteArgs) (DeleteResult, error) {
	var result DeleteResult
	err := c.helper.Call(ctx, OpDelete, args, true, &result)
	return result, err
}

// CreateList adds one Reminders list.
func (c *Client) CreateList(ctx context.Context, args ListArgs) (ListMutationResult, error) {
	var result ListMutationResult
	err := c.helper.Call(ctx, OpCreateList, args, true, &result)
	return result, err
}

// UpdateList changes the title or color of one list.
func (c *Client) UpdateList(ctx context.Context, args ListUpdateArgs) (ListMutationResult, error) {
	var result ListMutationResult
	err := c.helper.Call(ctx, OpUpdateList, args, true, &result)
	return result, err
}

// DeleteList removes one list and, when args.DeleteReminders is true, the
// reminders it holds.
func (c *Client) DeleteList(ctx context.Context, args DeleteListArgs) (DeleteListResult, error) {
	var result DeleteListResult
	err := c.helper.Call(ctx, OpDeleteList, args, true, &result)
	return result, err
}
