package imapadapter

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/emersion/go-imap/v2"
)

const (
	// PollFallbackInterval is the STATUS interval of the bounded polling
	// fallback. It applies only after the server refused IDLE twice on one
	// session, so the request count stays far below the Mail read limit.
	PollFallbackInterval = 60 * time.Second

	// DefaultIdleRefresh is the IDLE re-issue interval. A probe held IDLE for
	// 23.5 minutes with no server close, and this value stays below the
	// 29-minute server timeout recorded in ADR 0007: a re-issue must never race
	// the close that the server would send.
	DefaultIdleRefresh = 25 * time.Minute

	// maxIdleRefresh bounds a caller-supplied refresh. A longer wait would
	// let the server close an idle session before the client re-issues IDLE.
	maxIdleRefresh = DefaultIdleRefresh
)

// pollInterval is the fallback interval. A test lowers it to prove the
// fallback without a minute-long wait.
var pollInterval = PollFallbackInterval

// errUnadvertisedIdle reports a watch that cannot run: the server did not
// advertise IDLE, or the session was not built with the change observer. A
// client must not send an unadvertised command, so both cases fail closed.
var errUnadvertisedIdle = errors.New("imapadapter: IDLE is not available on this session")

// errIdleRefused reports that the server refused IDLE on an intact connection.
var errIdleRefused = errors.New("imapadapter: the server refused IDLE")

// NewWatchSession authenticates one long-lived connection and reports
// unilateral mailbox data through the change channel that IdleWatch reads. It
// is the only constructor that installs that observer.
func NewWatchSession(ctx context.Context, conn net.Conn, address, password string) (*Session, error) {
	return newSession(ctx, conn, address, password, true)
}

// IdleWatch selects mailbox read-only and runs IDLE until ctx ends or the
// connection fails, calling changed once per untagged change.
//
// It re-issues IDLE before refresh expires, so a session never sits idle past
// the server timeout. Every wait is bounded by refresh, and the command that
// IDLE blocks ends with the session: the caller closes the session, which
// closes the connection and the command.
func (s *Session) IdleWatch(ctx context.Context, mailbox string, refresh time.Duration, changed func()) error {
	if s == nil || s.changes == nil || !s.supportsIdle() {
		return errUnadvertisedIdle
	}
	if _, err := s.Select(mailbox, true); err != nil {
		return err
	}
	if refresh <= 0 || refresh > maxIdleRefresh {
		refresh = DefaultIdleRefresh
	}
	// Take the change markers before the first IDLE, so a change that arrives
	// while the server is refusing IDLE is still reported by the fallback. One
	// STATUS per session is a bounded cost.
	var baseline *MailboxState
	if state, err := s.MailboxState(mailbox); err == nil {
		baseline = &state
	}
	refusals := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.idleOnce(ctx, refresh, changed)
		switch {
		case err == nil:
			// The refresh window ended. Re-issue IDLE.
			refusals = 0
		case errors.Is(err, errIdleRefused):
			refusals++
			if refusals >= 2 {
				// The server refused IDLE twice on this session, so IDLE is
				// unavailable here. Poll with STATUS until the session ends: a
				// new session tries IDLE again.
				return s.pollChanges(ctx, mailbox, baseline, changed)
			}
		default:
			// A cancellation can end IDLE through a connection error. The
			// caller asked to stop, so report the cancellation.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
	}
}

// pollChanges is the bounded fallback of one session. It compares the two
// change markers of the mailbox at a fixed interval, so a server that refuses
// IDLE still reports a change. A deletion and an addition that keep the count
// still move UIDNEXT.
func (s *Session) pollChanges(ctx context.Context, mailbox string, baseline *MailboxState, changed func()) error {
	var previous MailboxState
	if baseline != nil {
		previous = *baseline
	} else {
		state, err := s.MailboxState(mailbox)
		if err != nil {
			return err
		}
		previous = state
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			current, err := s.MailboxState(mailbox)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return ctxErr
				}
				return err
			}
			if stateChanged(previous, current) {
				previous = current
				changed()
			}
		}
	}
}

// MailboxState returns the two change markers of one mailbox. UIDNext is zero
// when the server did not report it: a UID starts at one, so zero cannot be a
// real value.
func (s *Session) MailboxState(name string) (MailboxState, error) {
	if name == "" || boundedString(name) != nil {
		return MailboxState{}, &Error{Kind: ErrorProtocol}
	}
	data, err := s.client.Status(name, &imap.StatusOptions{NumMessages: true, UIDNext: true}).Wait()
	if err != nil {
		return MailboxState{}, classify(err, false)
	}
	// A missing MESSAGES leaves nothing to compare, so the reply is unusable. A
	// missing UIDNEXT is not a failure: RFC 9051 makes STATUS return the items
	// that the server has, and one restart per poll would cost a session for
	// nothing. The watch keeps the count and treats UIDNEXT as unknown.
	if data == nil || data.NumMessages == nil {
		return MailboxState{}, &Error{Kind: ErrorProtocol}
	}
	return MailboxState{Messages: *data.NumMessages, UIDNext: uint32(data.UIDNext)}, nil
}

// MailboxState is the change marker pair of one mailbox.
type MailboxState struct {
	Messages uint32
	UIDNext  uint32
}

// stateChanged reports whether one STATUS reply moved past another. An unknown
// UIDNext is left out of the comparison, so a server that omits it neither
// reports a change that did not happen nor restarts the watch.
//
// shortcut: while UIDNEXT stays unknown, a deletion and an addition that keep
// the count stay hidden; upgrade when a server without UIDNEXT appears, since
// iCloud sends it.
func stateChanged(previous, current MailboxState) bool {
	if current.Messages != previous.Messages {
		return true
	}
	return current.UIDNext != 0 && previous.UIDNext != 0 && current.UIDNext != previous.UIDNext
}

// idleOnce runs one IDLE window: it stops before refresh, reports each change,
// and returns when the window ends, the connection fails, or ctx ends.
func (s *Session) idleOnce(ctx context.Context, refresh time.Duration, changed func()) error {
	command, err := s.client.Idle()
	if err != nil {
		if s.client.State() == imap.ConnStateAuthenticated || s.client.State() == imap.ConnStateSelected {
			// A tagged refusal of IDLE leaves the connection usable, so the
			// caller can fall back to polling instead of reconnecting.
			return errIdleRefused
		}
		return classify(err, false)
	}
	// Wait runs until the server ends the command. Reading it in one goroutine
	// keeps a dropped connection visible at once instead of at the next
	// refresh. The wait error travels through a variable that the closing
	// channel publishes, so a stop that ignores it reads nothing else.
	var waitErr error
	ended := make(chan struct{}, 1)
	go func() {
		waitErr = command.Wait()
		ended <- struct{}{}
	}()
	timer := time.NewTimer(refresh)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = command.Close()
			<-ended
			return ctx.Err()
		case <-ended:
			if waitErr == nil {
				// The server ended the command without an error. Ending the
				// window is not a failure: a caller re-issues IDLE.
				return nil
			}
			return classify(waitErr, false)
		case <-s.changes:
			changed()
		case <-timer.C:
			closeErr := command.Close()
			<-ended
			if closeErr != nil {
				return classify(closeErr, false)
			}
			if waitErr != nil {
				return classify(waitErr, false)
			}
			return nil
		}
	}
}

// supportsIdle reports whether the server advertised IDLE after login.
func (s *Session) supportsIdle() bool {
	caps := s.client.Caps()
	return caps != nil && caps.Has(imap.CapIdle)
}
