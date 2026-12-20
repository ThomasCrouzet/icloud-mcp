// Package watch reports that a watched iCloud collection changed.
//
// One subscription watches one collection. A change report carries the
// resource URI and nothing else: the caller reads the change with the tools it
// already has, so the same scopes, redaction, and limits apply.
//
// The engine is the only place that owns a long-lived connection or timer. It
// holds at most MaxSubscriptions watches, each one goroutine, and it stops and
// waits for every goroutine on Close. A source that returns is restarted with
// bounded exponential backoff and jitter, so a dead server or an expired token
// costs one bounded wait, never a hot loop.
package watch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

const (
	// Scheme prefixes every watched resource URI.
	Scheme = "icloud://"

	// MaxSubscriptions bounds the watches of one process. Each watch holds at
	// most one connection, so the bound is the connection bound too.
	MaxSubscriptions = 4

	// maxIdentifierBytes bounds the collection identifier inside one URI.
	maxIdentifierBytes = 512

	// defaultCoalesce suppresses a second report of the same resource inside
	// this window. A mailbox that receives ten messages reports one change.
	defaultCoalesce = 5 * time.Second

	// backoffReset is the uptime after which a restart counts as a fresh
	// start. A session that lived this long reset the backoff, so a long-lived
	// connection that drops reconnects at once.
	backoffReset = time.Minute

	// minBackoff and maxBackoff bound the wait between two attempts.
	minBackoff = time.Second
	maxBackoff = 30 * time.Second

	// maxRefusalKinds bounds the reason counters of Snapshot.
	maxRefusalKinds = 4

	// maxWatchFailures bounds the consecutive permanent failures of one watch.
	// A resource that a source refuses, or that the server reports as gone,
	// cannot recover by retrying, so the watch ends and frees its slot.
	maxWatchFailures = 3
)

// Refusal reasons. They are stable strings because they appear in status
// output.
const (
	RefusalInvalid     = "invalid_uri"
	RefusalUnsupported = "unsupported_domain"
	RefusalNotAllowed  = "not_allowed"
	RefusalLimit       = "subscription_limit"
)

// Kind is the iCloud domain behind one watched resource.
type Kind string

const (
	KindCalendar Kind = "calendar"
	KindMail     Kind = "mail"
	KindContacts Kind = "contacts"
)

// Errors a caller can act on. A refused subscription changes nothing.
var (
	// ErrInvalidURI reports a value that is not a watched resource URI.
	ErrInvalidURI = errors.New("watch: not a watched resource URI")
	// ErrUnsupported reports a domain that has no change source in this build.
	ErrUnsupported = errors.New("watch: domain has no change source")
	// ErrNotAllowed reports a resource outside the effective capability or
	// resource scope.
	ErrNotAllowed = errors.New("watch: resource is not readable")
	// ErrTooManySubscriptions reports the subscription bound.
	ErrTooManySubscriptions = errors.New("watch: subscription limit reached")
)

// Resource identifies one watched collection. ID is the same value the read
// tools take: a calendar path or a mailbox name.
type Resource struct {
	Kind Kind
	ID   string
}

// URI returns the MCP resource URI of one collection.
//
// The identifier travels readable, so an operator can compare it with the path
// or the mailbox name that the read tools return. Only a byte that a URI cannot
// carry is percent-encoded, so two spellings of one collection cannot both
// become a watch.
func (r Resource) URI() string {
	return Scheme + string(r.Kind) + "/" + escapeIdentifier(r.ID)
}

// String returns the URI, so a log line or an error names the resource.
func (r Resource) String() string { return r.URI() }

// ParseURI decodes a watched resource URI. It accepts the readable form, the
// percent-encoded form that a resource template produces, and a leading slash
// before a calendar path, and it returns the one canonical form.
func ParseURI(uri string) (Resource, error) {
	if !strings.HasPrefix(uri, Scheme) {
		return Resource{}, ErrInvalidURI
	}
	rest := strings.TrimPrefix(uri, Scheme)
	// A query, a fragment, or a second authority is not part of this scheme.
	if strings.ContainsAny(rest, "?#") || strings.Contains(rest, "://") {
		return Resource{}, ErrInvalidURI
	}
	separator := strings.IndexByte(rest, '/')
	if separator <= 0 {
		return Resource{}, ErrInvalidURI
	}
	kind := Kind(rest[:separator])
	switch kind {
	case KindCalendar, KindMail, KindContacts:
	default:
		return Resource{}, ErrInvalidURI
	}
	id, err := decodeIdentifier(rest[separator+1:])
	if err != nil {
		return Resource{}, err
	}
	if err := validateIdentifier(id); err != nil {
		return Resource{}, err
	}
	return Resource{Kind: kind, ID: id}, nil
}

// decodeIdentifier undoes the encoding and the optional leading separator, so
// the encoded and the readable form name one collection. It refuses a second
// leading separator and a decoded "://", because the canonical URI of such an
// identifier would not parse back to it.
func decodeIdentifier(raw string) (string, error) {
	text := raw
	if strings.ContainsRune(text, '%') {
		decoded, err := url.PathUnescape(text)
		if err != nil {
			return "", ErrInvalidURI
		}
		text = decoded
	}
	text = strings.TrimPrefix(text, "/")
	if text == "" || strings.HasPrefix(text, "/") || strings.Contains(text, "://") {
		return "", ErrInvalidURI
	}
	return text, nil
}

// escapeIdentifier binds one identifier into a URI path. A byte that a URI
// cannot carry becomes its percent-encoded form; everything else stays.
func escapeIdentifier(id string) string {
	var out strings.Builder
	out.Grow(len(id))
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= 0x20 || c >= 0x7f || c == '%' || c == '?' || c == '#' || c == '"' || c == '<' || c == '>' || c == '`' || c == '\\' {
			_, _ = fmt.Fprintf(&out, "%%%02X", c)
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

func validateIdentifier(id string) error {
	if id == "" || len(id) > maxIdentifierBytes {
		return ErrInvalidURI
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidURI
		}
	}
	return nil
}

// CalendarPath returns the server path of one calendar resource identifier. A
// calendar URI carries the path without its leading slash, so an operator can
// copy it from the URI or from list_calendars.
func CalendarPath(id string) string {
	if strings.HasPrefix(id, "/") {
		return id
	}
	return "/" + id
}

// Notifier delivers one change report. It must not block: the engine calls it
// from a watch goroutine, and the caller reads the change separately.
type Notifier interface {
	ResourceUpdated(uri string)
}

// Source watches one collection of one domain until ctx ends. changed may be
// called from any goroutine and more than once per real change. A Source that
// returns is restarted by the engine, so it must return instead of looping on
// a permanent failure.
type Source interface {
	Watch(ctx context.Context, id string, changed func()) error
}

// Verifier is an optional Source capability: a source that can refuse an
// identifier without a network call, because no reachable collection of its
// domain can carry it. A refused identifier starts no watch and takes no slot.
type Verifier interface {
	Verify(id string) error
}

// Forgetter is an optional Source capability: a source that keeps state across
// restarts releases the state of one collection when a watch of it ends, so a
// later subscription takes its own baseline instead of resuming what the ended
// watch left. The engine calls Forget once, after it removes the watch and
// stops it. A watch that only failed keeps its state: the next attempt resumes
// from it.
type Forgetter interface {
	Forget(id string)
}

// Policy is the reachability rule of one subscription. It mirrors the read
// gate of the domain tools: the same capability and the same resource scope.
type Policy struct {
	CalendarRead bool
	MailRead     bool
	ContactsRead bool
	Scopes       config.ResourceScopes
}

// Allow reports whether one resource may be watched.
func (p Policy) Allow(resource Resource) error {
	switch resource.Kind {
	case KindCalendar:
		if !p.CalendarRead {
			return ErrNotAllowed
		}
		values, restricted := p.Scopes.Calendar(config.ResourceCalendarRead)
		if restricted && !scopeContains(values, CalendarPath(resource.ID)) && !scopeContains(values, resource.ID) {
			return ErrNotAllowed
		}
	case KindMail:
		if !p.MailRead {
			return ErrNotAllowed
		}
		values, restricted := p.Scopes.Mail(config.ResourceMailRead)
		if restricted && !scopeContains(values, resource.ID) {
			return ErrNotAllowed
		}
	case KindContacts:
		if !p.ContactsRead {
			return ErrNotAllowed
		}
		values, restricted := p.Scopes.Contacts(config.ResourceContactsRead)
		if restricted && !scopeContains(values, resource.ID) {
			return ErrNotAllowed
		}
	default:
		return ErrInvalidURI
	}
	return nil
}

func scopeContains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// Options configures one engine. Notifier and Sources are required.
type Options struct {
	Notifier Notifier
	Sources  map[Kind]Source
	Policy   Policy
	Logger   *slog.Logger

	// Backoff returns the wait before one restart. It may be nil.
	Backoff func(attempt int) time.Duration
	// Coalesce is the minimum delay between two reports of one resource. Zero
	// uses defaultCoalesce.
	Coalesce time.Duration
	// Now reports the current time. It may be nil.
	Now func() time.Time
}

// Snapshot is the bounded state of the engine for status and diagnostics.
type Snapshot struct {
	Enabled       bool           `json:"enabled"`
	Subscriptions []string       `json:"subscriptions"`
	Refusals      map[string]int `json:"refusals,omitempty"`
	Notifications int64          `json:"notifications"`
	Restarts      int64          `json:"restarts"`
	Limits        Limits         `json:"limits"`
}

// Limits states the bounds in force, so an operator reads them from status
// instead of from the source.
type Limits struct {
	MaxSubscriptions int `json:"maxSubscriptions"`
	CoalesceMS       int `json:"coalesceMs"`
}

// Engine owns the watches of one process.
type Engine struct {
	notifier Notifier
	sources  map[Kind]Source
	policy   Policy
	logger   *slog.Logger
	backoff  func(int) time.Duration
	coalesce time.Duration
	now      func() time.Time

	mu       sync.Mutex
	closed   bool
	watches  map[string]*watched
	refusals map[string]int
	reports  int64
	restarts int64

	wg sync.WaitGroup
}

// watched is one running subscription. Every field except the resource is
// owned by the engine lock.
type watched struct {
	resource Resource
	cancel   context.CancelFunc
	done     chan struct{}
	last     time.Time
	// pending holds a change that arrived inside the coalesce window; trailer
	// delivers it when the window ends.
	pending bool
	trailer *time.Timer
}

// New builds an engine. It starts no connection: a watch starts when a client
// subscribes to a resource.
func New(options Options) (*Engine, error) {
	if options.Notifier == nil {
		return nil, errors.New("watch: a notifier is required")
	}
	if len(options.Sources) == 0 {
		return nil, errors.New("watch: at least one source is required")
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	backoff := options.Backoff
	if backoff == nil {
		backoff = defaultBackoff
	}
	coalesce := options.Coalesce
	if coalesce == 0 {
		coalesce = defaultCoalesce
	}
	clock := options.Now
	if clock == nil {
		clock = time.Now
	}
	return &Engine{
		notifier: options.Notifier,
		sources:  options.Sources,
		policy:   options.Policy,
		logger:   logger,
		backoff:  backoff,
		coalesce: coalesce,
		now:      clock,
		watches:  make(map[string]*watched),
		refusals: make(map[string]int),
	}, nil
}

// defaultBackoff is bounded exponential backoff with jitter. The jitter keeps
// two watches of one process from reconnecting in lockstep after a network
// failure.
func defaultBackoff(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	wait := minBackoff
	for i := 0; i < attempt && wait < maxBackoff; i++ {
		wait *= 2
	}
	if wait > maxBackoff {
		wait = maxBackoff
	}
	// Jitter stays within the bounded wait: a caller sees a delay between half
	// the base and the base.
	span := int64(wait / 2)
	if span <= 0 {
		return wait
	}
	// Jitter spreads reconnects in time. It is not a security decision, so the
	// weak generator is enough and the extra cost of crypto/rand is not needed.
	return wait - time.Duration(rand.Int64N(span)) //nolint:gosec // G404: jitter choice, not a secret.
}

// Subscribe starts the watch of one resource URI. Subscribing to a URI that is
// already watched changes nothing and reports no error.
//
// The watch map is keyed on the canonical URI, so the readable form and the
// form that a resource template produces name one watch, one subscription
// slot, and one way out.
func (e *Engine) Subscribe(uri string) error {
	resource, err := ParseURI(uri)
	if err != nil {
		e.refuse(RefusalInvalid)
		return err
	}
	if err := e.policy.Allow(resource); err != nil {
		e.refuse(RefusalNotAllowed)
		return err
	}
	source, ok := e.sources[resource.Kind]
	if !ok {
		e.refuse(RefusalUnsupported)
		return ErrUnsupported
	}
	if verifier, verifiable := source.(Verifier); verifiable {
		if err := verifier.Verify(resource.ID); err != nil {
			e.refuse(RefusalInvalid)
			return err
		}
	}
	key := resource.URI()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("watch: engine is closed")
	}
	if _, exists := e.watches[key]; exists {
		e.mu.Unlock()
		return nil
	}
	if len(e.watches) >= MaxSubscriptions {
		e.mu.Unlock()
		e.refuse(RefusalLimit)
		return ErrTooManySubscriptions
	}
	ctx, cancel := context.WithCancel(context.Background())
	state := &watched{resource: resource, cancel: cancel, done: make(chan struct{})}
	e.watches[key] = state
	e.wg.Add(1)
	e.mu.Unlock()

	e.logger.Info("change watch started", "resource", key, "kind", string(resource.Kind))
	go e.run(ctx, key, state)
	return nil
}

// Unsubscribe stops one watch. It does not wait: Close waits, and the watch
// goroutine removes nothing the caller still needs.
func (e *Engine) Unsubscribe(uri string) {
	key := watchKey(uri)
	e.mu.Lock()
	state, ok := e.watches[key]
	if ok {
		delete(e.watches, key)
		if state.trailer != nil {
			state.trailer.Stop()
			state.trailer = nil
		}
	}
	e.mu.Unlock()
	if !ok {
		return
	}
	state.cancel()
	e.logger.Info("change watch stopped", "resource", key)
}

// watchKey returns the map key of one URI. The engine keys on the canonical
// form, so a spelling the parser accepts reaches the same watch.
func watchKey(uri string) string {
	resource, err := ParseURI(uri)
	if err != nil {
		return uri
	}
	return resource.URI()
}

// Close stops every watch and waits for its goroutine. It is safe to call more
// than once, and no watch outlives it.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		e.wg.Wait()
		return
	}
	e.closed = true
	states := make([]*watched, 0, len(e.watches))
	for uri, state := range e.watches {
		states = append(states, state)
		delete(e.watches, uri)
		if state.trailer != nil {
			state.trailer.Stop()
			state.trailer = nil
		}
	}
	e.mu.Unlock()
	for _, state := range states {
		state.cancel()
	}
	e.wg.Wait()
}

// Snapshot returns the bounded state of the engine.
func (e *Engine) Snapshot() Snapshot {
	e.mu.Lock()
	uris := make([]string, 0, len(e.watches))
	for uri := range e.watches {
		uris = append(uris, uri)
	}
	sort.Strings(uris)
	refusals := make(map[string]int, len(e.refusals))
	for reason, count := range e.refusals {
		refusals[reason] = count
	}
	reports, restarts := e.reports, e.restarts
	e.mu.Unlock()
	return Snapshot{
		Enabled:       true,
		Subscriptions: uris,
		Refusals:      refusals,
		Notifications: reports,
		Restarts:      restarts,
		Limits: Limits{
			MaxSubscriptions: MaxSubscriptions,
			CoalesceMS:       int(e.coalesce / time.Millisecond),
		},
	}
}

// Watching reports whether one URI is watched now. Any spelling that the
// parser accepts answers for the one watch of that collection.
func (e *Engine) Watching(uri string) bool {
	key := watchKey(uri)
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.watches[key]
	return ok
}

func (e *Engine) refuse(reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.refusals) < maxRefusalKinds || e.refusals[reason] > 0 {
		e.refusals[reason]++
	}
}

// run keeps one source alive until the watch is cancelled.
func (e *Engine) run(ctx context.Context, uri string, state *watched) {
	defer e.wg.Done()
	defer close(state.done)
	source := e.sources[state.resource.Kind]
	changed := func() { e.report(uri, state) }
	attempt := 0
	failures := 0
	for {
		started := e.now()
		err := callSource(ctx, source, state.resource.ID, changed)
		if ctx.Err() != nil {
			return
		}
		if permanentWatchError(err) {
			failures++
		} else {
			failures = 0
		}
		if failures >= maxWatchFailures {
			e.end(uri, state, failures)
			return
		}
		if e.now().Sub(started) >= backoffReset {
			attempt = 0
		}
		wait := e.backoff(attempt)
		attempt++
		e.countRestart()
		e.logger.Warn("change watch restarting",
			"resource", uri,
			"error", errText(err),
			"waitMs", int(wait/time.Millisecond),
			"attempt", attempt,
		)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// permanentWatchError reports an error that a retry cannot fix: the client
// refused the resource, the server reports it gone, or the account may not read
// it. Every other error keeps the watch alive with backoff.
func permanentWatchError(err error) bool {
	var typed *icloud.Error
	if !errors.As(err, &typed) {
		return false
	}
	switch typed.Code {
	case icloud.CodeValidation, icloud.CodeNotFound, icloud.CodeForbidden,
		icloud.CodeAuthorization, icloud.CodeAuthentication, icloud.CodeAuthenticationRefused:
		return true
	}
	return false
}

// end stops one watch that cannot recover and frees its slot. The subscriber
// gets one last report, not coalesced: the watch is over, so the report is the
// only way it learns that the collection must be read again and subscribed
// again.
func (e *Engine) end(uri string, state *watched, failures int) {
	e.mu.Lock()
	if e.watches[uri] != state {
		e.mu.Unlock()
		return
	}
	delete(e.watches, uri)
	if state.trailer != nil {
		state.trailer.Stop()
		state.trailer = nil
	}
	state.pending = false
	e.reports++
	e.mu.Unlock()
	state.cancel()
	// The watch is over, so the source drops what the next attempt would
	// resume from. This runs before the report: a subscriber that resubscribes
	// at once starts on a fresh baseline.
	if forgetter, forgettable := e.sources[state.resource.Kind].(Forgetter); forgettable {
		forgetter.Forget(state.resource.ID)
	}
	e.notify(uri)
	e.logger.Warn("change watch ended",
		"resource", uri,
		"failures", failures,
	)
}

// callSource turns a panic in one source into a restart. A source bug must not
// stop the server or leak a goroutine.
func callSource(ctx context.Context, source Source, id string, changed func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("watch: source panicked: %v", recovered)
		}
	}()
	return source.Watch(ctx, id, changed)
}

// report delivers one change report, coalesced per resource. The first change
// of a window arrives at once. A change that lands inside the window arms one
// trailing report, so the last change of a burst is never lost.
func (e *Engine) report(uri string, state *watched) {
	e.mu.Lock()
	if e.closed || e.watches[uri] != state {
		e.mu.Unlock()
		return
	}
	now := e.now()
	if !state.last.IsZero() && now.Sub(state.last) < e.coalesce {
		state.pending = true
		if state.trailer == nil {
			wait := e.coalesce - now.Sub(state.last)
			state.trailer = time.AfterFunc(wait, func() { e.deliverPending(uri, state) })
		}
		e.mu.Unlock()
		return
	}
	// This report covers the change that a trailer was waiting for.
	if state.trailer != nil {
		state.trailer.Stop()
		state.trailer = nil
	}
	state.pending = false
	state.last = now
	e.reports++
	e.mu.Unlock()
	e.notify(uri)
}

// deliverPending sends the trailing report of one coalesce window. A watch that
// stopped, or a window that another report already covered, sends nothing.
func (e *Engine) deliverPending(uri string, state *watched) {
	e.mu.Lock()
	state.trailer = nil
	if e.closed || e.watches[uri] != state || !state.pending {
		e.mu.Unlock()
		return
	}
	state.pending = false
	state.last = e.now()
	e.reports++
	e.mu.Unlock()
	e.notify(uri)
}

// notify delivers one report. A notifier bug must not kill the watch goroutine.
func (e *Engine) notify(uri string) {
	defer func() {
		_ = recover()
	}()
	e.notifier.ResourceUpdated(uri)
}

func (e *Engine) countRestart() {
	e.mu.Lock()
	e.restarts++
	e.mu.Unlock()
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
