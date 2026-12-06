package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
	"github.com/ThomasCrouzet/icloud-mcp/internal/watch"
)

// The watcher of #279 adds no tool: it adds resource subscriptions that report
// that one collection changed. A report carries the resource URI and nothing
// else, so the caller reads the change with the tools it already has and the
// same scopes, redaction, and limits apply. See docs/decisions/0010.
const (
	calendarResourceTemplate = "icloud://calendar/{+calendar}"
	mailResourceTemplate     = "icloud://mail/{+mailbox}"

	calendarWatchDescription = "Change feed of one calendar. Subscribe to " +
		"icloud://calendar/<path>, where <path> is a calendar path from list_calendars without its leading slash, " +
		"for example icloud://calendar/1234/calendars/home/. The server polls the collection sync token and sends " +
		"notifications/resources/updated when the calendar changed. It never sends event data."
	mailWatchDescription = "Change feed of one mailbox. Subscribe to " +
		"icloud://mail/<mailbox>, where <mailbox> is a mailbox name from list_mailboxes, for example icloud://mail/INBOX. " +
		"The server holds one IMAP IDLE session on the mailbox and sends notifications/resources/updated when it " +
		"changed. It never sends message data."
)

// changeWatchRegistration is one resource template and its read handler.
type changeWatchRegistration struct {
	template mcp.ResourceTemplate
	handler  server.ResourceTemplateHandlerFunc
}

// changeWatch holds the subscription engine and the state of the open
// subscriptions/listen streams of this process.
type changeWatch struct {
	engine *watch.Engine
	logger *slog.Logger

	mu     sync.Mutex
	listen map[any][]string
}

// mailChangeSource adapts the Mail IDLE watcher to watch.Source.
type mailChangeSource struct {
	watcher *maildomain.IdleWatcher
}

func (s mailChangeSource) Watch(ctx context.Context, mailbox string, changed func()) error {
	return s.watcher.Watch(ctx, mailbox, changed)
}

// resourceNotifier sends one change report to the client.
//
// The stdio transport has one client and it does not record a subscription
// filter, so a broadcast reaches the one client that can have subscribed. The
// watcher never reports a URI that no client subscribed to.
type resourceNotifier struct {
	server *server.MCPServer
}

func (n resourceNotifier) ResourceUpdated(uri string) {
	n.server.SendNotificationToAllClients(string(mcp.MethodNotificationResourceUpdated), map[string]any{"uri": uri})
}

// newChangeWatch builds the engine and registers the resource templates and the
// subscription hooks on one server.
func newChangeWatch(s *server.MCPServer, policy watch.Policy, sources map[watch.Kind]watch.Source, logger *slog.Logger) (*changeWatch, error) {
	if logger == nil {
		logger = slog.Default()
	}
	engine, err := watch.New(watch.Options{
		Notifier: resourceNotifier{server: s},
		Sources:  sources,
		Policy:   policy,
		Logger:   logger,
	})
	if err != nil {
		return nil, err
	}
	w := &changeWatch{engine: engine, logger: logger, listen: make(map[any][]string)}
	w.registerResourceTemplates(s)
	w.registerHooks(s)
	return w, nil
}

// Close stops every watch and waits for its goroutine.
func (w *changeWatch) Close() {
	w.engine.Close()
}

// registerResourceTemplates publishes what a client can subscribe to. A
// template needs no network: the client names one collection that a read tool
// already returned.
func (w *changeWatch) registerResourceTemplates(s *server.MCPServer) {
	registrations := []changeWatchRegistration{
		{
			template: mcp.NewResourceTemplate(calendarResourceTemplate, "calendar-changes",
				mcp.WithTemplateDescription(calendarWatchDescription),
				mcp.WithTemplateMIMEType("application/json"),
			),
			handler: w.readCalendarResource,
		},
		{
			template: mcp.NewResourceTemplate(mailResourceTemplate, "mailbox-changes",
				mcp.WithTemplateDescription(mailWatchDescription),
				mcp.WithTemplateMIMEType("application/json"),
			),
			handler: w.readMailResource,
		},
	}
	for _, registration := range registrations {
		s.AddResourceTemplate(registration.template, registration.handler)
	}
}

// registerHooks tracks every way a client states a subscription. A refusal
// removes the URI from the session store again, so the session and the engine
// never disagree about what is watched.
func (w *changeWatch) registerHooks(s *server.MCPServer) {
	hooks := s.GetHooks()
	hooks.AddAfterSubscribe(func(ctx context.Context, _ any, message *mcp.SubscribeRequest, _ *mcp.EmptyResult) {
		uri := message.Params.URI
		if err := w.engine.Subscribe(uri); err != nil {
			w.logger.Warn("change watch refused a subscription", "resource", uri, "error", err.Error())
			if session, ok := server.ClientSessionFromContext(ctx).(server.SessionWithResourceSubscriptions); ok && session != nil {
				session.UnsubscribeFromResource(uri)
			}
		}
	})
	hooks.AddBeforeUnsubscribe(func(_ context.Context, _ any, message *mcp.UnsubscribeRequest) {
		w.engine.Unsubscribe(message.Params.URI)
	})
	hooks.AddBeforeSubscriptionsListen(func(_ context.Context, id any, message *mcp.SubscriptionsListenRequest) {
		w.startListen(id, message.Params.Notifications.ResourceSubscriptions)
	})
	hooks.AddAfterSubscriptionsListen(func(_ context.Context, id any, _ *mcp.SubscriptionsListenRequest, _ *mcp.SubscriptionsListenResult) {
		w.endListen(id)
	})
}

// startListen records the resource subscriptions of one subscriptions/listen
// stream. A stream that ends removes exactly what it started.
func (w *changeWatch) startListen(id any, uris []string) {
	if len(uris) > 2*watch.MaxSubscriptions {
		uris = uris[:2*watch.MaxSubscriptions]
	}
	accepted := make([]string, 0, len(uris))
	for _, uri := range uris {
		if err := w.engine.Subscribe(uri); err != nil {
			w.logger.Warn("change watch refused a subscription", "resource", uri, "error", err.Error())
			continue
		}
		accepted = append(accepted, uri)
	}
	w.mu.Lock()
	w.listen[id] = accepted
	w.mu.Unlock()
}

func (w *changeWatch) endListen(id any) {
	w.mu.Lock()
	uris := w.listen[id]
	delete(w.listen, id)
	w.mu.Unlock()
	for _, uri := range uris {
		w.engine.Unsubscribe(uri)
	}
}

// watchState is the payload of one resource read. It states whether the
// resource is watched now and which tool reads the change. It carries no
// account data and it makes no network request.
type watchState struct {
	URI     string `json:"uri"`
	Kind    string `json:"kind"`
	Watched bool   `json:"watched"`
	Read    string `json:"read"`
	Reason  string `json:"reason,omitempty"`
}

func (w *changeWatch) readCalendarResource(_ context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	return w.readResource(request.Params.URI, watch.KindCalendar,
		"Call get_calendar_changes with sync_token to read what changed. Call it once without sync_token for a baseline.")
}

func (w *changeWatch) readMailResource(_ context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
	return w.readResource(request.Params.URI, watch.KindMail,
		"Call search_messages on this mailbox, or check its flags, to read what changed. Keep the UIDVALIDITY that the call returns.")
}

// readResource answers one resources/read of a change feed. The answer is a
// pointer to the read tool, never collection content.
func (w *changeWatch) readResource(uri string, kind watch.Kind, read string) ([]mcp.ResourceContents, error) {
	resource, err := watch.ParseURI(uri)
	if err != nil || resource.Kind != kind {
		return nil, fmt.Errorf("resource %s: %w", uri, mcp.ErrResourceNotFound)
	}
	state := watchState{
		URI:     resource.URI(),
		Kind:    string(resource.Kind),
		Watched: w.engine.Watching(resource.URI()),
		Read:    read,
	}
	if !state.Watched {
		state.Reason = "not_subscribed"
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("resource %s: %w", uri, mcp.ErrResourceNotFound)
	}
	return []mcp.ResourceContents{
		mcp.TextResourceContents{URI: resource.URI(), MIMEType: "application/json", Text: string(encoded)},
	}, nil
}

// newWatchSources builds one source per enabled domain. A test replaces it with
// a fake source to prove the notification path without a network.
var newWatchSources = func(cfg *config.Config, calendar icloud.Service, mailService maildomain.Service) (map[watch.Kind]watch.Source, error) {
	sources := make(map[watch.Kind]watch.Source, 2)
	if calendar != nil {
		sources[watch.KindCalendar] = &watch.CalendarSource{
			Changes:  calendar,
			Interval: watch.DefaultCalendarInterval,
		}
	}
	if mailService != nil {
		mailConfig, err := mailServiceConfig(cfg)
		if err != nil {
			return nil, err
		}
		idle, err := maildomain.NewIdleWatcher(mailConfig, newIMAPDial())
		if err != nil {
			return nil, fmt.Errorf("mail change watch initialization failed: %w", err)
		}
		sources[watch.KindMail] = mailChangeSource{watcher: idle}
	}
	if len(sources) == 0 {
		// config.Validate refuses this combination at boot, so this is a
		// registration bug and not an operator error.
		return nil, errors.New("no enabled domain can be watched")
	}
	return sources, nil
}

// newChangeWatchForServer builds the engine from the effective configuration
// and registers it on the server. It connects to nothing until a client
// subscribes.
func newChangeWatchForServer(s *server.MCPServer, cfg *config.Config, calendar icloud.Service, mailService maildomain.Service) (*changeWatch, error) {
	sources, err := newWatchSources(cfg, calendar, mailService)
	if err != nil {
		return nil, err
	}
	return newChangeWatch(s, changeWatchPolicy(cfg), sources, slog.Default())
}

// Snapshot returns the bounded watcher state for /status.
func (w *changeWatch) Snapshot() watch.Snapshot {
	if w == nil {
		return watch.Snapshot{}
	}
	return w.engine.Snapshot()
}

// newIMAPDial returns the fixed-destination IMAP dial function. The watcher and
// the Mail tool sessions use the same one.
func newIMAPDial() func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		return security.DialIMAPContext(ctx, "tcp", security.IMAPAddress)
	}
}

// changeWatchPolicy mirrors the read gate of the domain tools: the same
// capability and the same resource scope. A subscription never reaches a
// collection that a read tool could not reach.
func changeWatchPolicy(cfg *config.Config) watch.Policy {
	set := cfg.Capabilities()
	return watch.Policy{
		CalendarRead: set.CalendarRead,
		MailRead:     set.MailRead,
		ContactsRead: set.ContactsRead,
		Scopes:       cfg.ResourceScopes,
	}
}

// resourceSubscriptionOptions adds the resource capabilities of the change
// watcher. Without the watcher the server advertises no resources at all, so a
// host sees the same initialize response as before.
func resourceSubscriptionOptions(cfg *config.Config) []server.ServerOption {
	if cfg == nil || !cfg.EnableWatcher {
		return nil
	}
	return []server.ServerOption{server.WithResourceCapabilities(true, false)}
}
