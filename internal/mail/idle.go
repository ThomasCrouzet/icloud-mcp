package mail

import (
	"context"
	"net"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/mail/imapadapter"
)

// idleSession is the part of a watch session this package uses. The concrete
// type is imapadapter.Session; a test replaces it to prove the reconnect
// contract without a server.
type idleSession interface {
	IdleWatch(ctx context.Context, mailbox string, refresh time.Duration, changed func()) error
	Close() error
}

type idleSessionFactory func(context.Context, net.Conn, string, string) (idleSession, error)

// IdleWatcher reports changes of one mailbox through one IMAP IDLE session.
//
// It is separate from Client because the two session models differ: a tool call
// opens a session, runs one command, and closes it, while a watch holds one
// session open and sends IDLE on it. Both authenticate the same way, on the
// same fixed imap.mail.me.com destination, with the same credential.
type IdleWatcher struct {
	address  string
	password string
	refresh  time.Duration
	dial     IMAPDialFunc
	factory  idleSessionFactory
}

// NewIdleWatcher validates the configuration and returns a watcher that
// connects only when Watch runs.
func NewIdleWatcher(config Config, dial IMAPDialFunc) (*IdleWatcher, error) {
	return newIdleWatcher(config, dial, func(ctx context.Context, conn net.Conn, address, password string) (idleSession, error) {
		return imapadapter.NewWatchSession(ctx, conn, address, password)
	})
}

func newIdleWatcher(config Config, dial IMAPDialFunc, factory idleSessionFactory) (*IdleWatcher, error) {
	if dial == nil {
		return nil, validationError("an IMAP dialer is required")
	}
	if factory == nil {
		return nil, validationError("an IMAP session factory is required")
	}
	address, err := validateAddrSpec(config.Address)
	if err != nil {
		return nil, validationError("mail address must be a plain addr-spec")
	}
	if len(config.Password) < 8 {
		return nil, validationError("mail password must be at least 8 characters")
	}
	return &IdleWatcher{
		address: address, password: config.Password, refresh: imapadapter.DefaultIdleRefresh,
		dial: dial, factory: factory,
	}, nil
}

// Watch holds one IDLE session on mailbox until ctx ends or the connection
// fails, and calls changed once per untagged change. A returned error means the
// session ended: the caller reconnects with its own bounded backoff, so this
// method never retries by itself.
func (w *IdleWatcher) Watch(ctx context.Context, mailbox string, changed func()) error {
	if err := validateMailbox(mailbox); err != nil {
		return err
	}
	conn, err := w.dial(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// Our own stop is not a transport failure.
			return ctxErr
		}
		return mapIMAPError(err, ctx, false, "")
	}
	session, err := w.factory(ctx, conn, w.address, w.password)
	if err != nil {
		// The session constructor closes the connection on failure. Closing it
		// again here must not rewrite the classified error.
		safeCloseConn(conn)
		return mapIMAPError(err, ctx, false, "")
	}
	defer func() {
		_ = session.Close()
		safeCloseConn(conn)
	}()
	watchErr := session.IdleWatch(ctx, mailbox, w.refresh, changed)
	if ctxErr := ctx.Err(); ctxErr != nil {
		// A cancelled watch is a normal stop, so it keeps its own error and
		// the caller does not retry it.
		return ctxErr
	}
	return mapIMAPError(watchErr, ctx, false, "")
}
