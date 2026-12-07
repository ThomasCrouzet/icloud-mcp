// This file holds the one value the confirmation layer publishes to the tool
// deadline middleware: the deadline an accepted effect runs under. The two
// live in different packages. Without it the middleware answers the host with a
// synthetic timeout at the caller deadline while the accepted effect keeps
// running and its result is thrown away.

package mcptools

import (
	"context"
	"sync"
	"time"
)

// DefaultConfirmTimeout bounds the wait for one user decision on a host that
// predates multi round-trip requests. It stays below the 25 second tool
// deadline, so a slow decision returns confirmation_timeout instead of a
// generic tool timeout. The production timeout middleware derives the hard cap
// of a confirmed call from this bound plus that deadline.
const DefaultConfirmTimeout = 20 * time.Second

// effectDeadlineKey carries the EffectDeadline of one tool call. The key type is
// unexported and so is effectDeadlineFrom, so a tool handler cannot read the
// holder out of its context, and it has nothing to move its own deadline with.
type effectDeadlineKey struct{}

// EffectDeadline publishes the deadline of an effect that the user accepted.
// The tool deadline middleware creates one holder per call, carries it in the
// handler context, and reads it when the caller deadline fires.
type EffectDeadline struct {
	mu       sync.Mutex
	deadline time.Time
}

// NewEffectDeadline returns an empty holder for one tool call.
func NewEffectDeadline() *EffectDeadline {
	return &EffectDeadline{}
}

// With returns a context that carries this holder to the handler chain.
func (e *EffectDeadline) With(ctx context.Context) context.Context {
	return context.WithValue(ctx, effectDeadlineKey{}, e)
}

// Deadline reports the deadline the confirmation layer published. The false
// result means no accepted effect moved its deadline, so the caller deadline
// still bounds the call.
func (e *EffectDeadline) Deadline() (time.Time, bool) {
	if e == nil {
		return time.Time{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.deadline, !e.deadline.IsZero()
}

// set publishes the deadline of an accepted effect. It stays unexported so the
// confirmation layer is the only writer, and a later value never shortens an
// earlier one.
func (e *EffectDeadline) set(deadline time.Time) {
	if e == nil || deadline.IsZero() {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if deadline.After(e.deadline) {
		e.deadline = deadline
	}
}

// effectDeadlineFrom returns the holder carried by ctx, or nil when the call
// did not come through the timeout middleware.
func effectDeadlineFrom(ctx context.Context) *EffectDeadline {
	holder, _ := ctx.Value(effectDeadlineKey{}).(*EffectDeadline)
	return holder
}
