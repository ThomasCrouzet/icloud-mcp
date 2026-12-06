package watch

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

const (
	// MinCalendarInterval is the shortest polling interval. iCloud has no push
	// channel for a DAV client, so a watch polls the collection sync token. A
	// shorter interval would multiply the request count without a measured
	// benefit.
	MinCalendarInterval = 60 * time.Second

	// DefaultCalendarInterval is the interval the server uses. It is twice the
	// minimum, which keeps the request count of one watch far below the
	// Calendar read rate limit.
	DefaultCalendarInterval = 120 * time.Second

	// maxCalendarPagesPerTick bounds the continuation reads of one poll. The
	// first page of a change set can hold MaxSyncChanges items; a tick that
	// meets more pages reports the change and takes a new baseline on the next
	// tick.
	maxCalendarPagesPerTick = 4
)

// minCalendarInterval is the clamp applied to CalendarSource.Interval. A test
// lowers it to prove the polling loop without a minute-long wait.
var minCalendarInterval = MinCalendarInterval

// errCalendarNoProgress reports a sync result that carried neither a token nor
// a continuation. Continuing would loop on the same request.
var errCalendarNoProgress = errors.New("watch: calendar sync returned no token and no continuation")

// CalendarChanges is the Calendar operation this package needs. icloud.Client
// implements it.
type CalendarChanges interface {
	GetCalendarChanges(ctx context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error)
}

// CalendarSource polls one calendar with the sealed collection sync token of
// #277. It never reads content into the report: a page that holds a change
// reports one change of the calendar.
type CalendarSource struct {
	Changes  CalendarChanges
	Interval time.Duration

	// mu guards tokens, the last good sealed token of each watched calendar.
	// The engine restarts a source after every error, so the token lives here:
	// a restart resumes from it instead of taking a baseline over a change it
	// never reported.
	mu     sync.Mutex
	tokens map[string]string
}

// Watch polls calendarPath until ctx ends. The first call takes a baseline, so
// a watch that starts after an old change does not report it.
func (s *CalendarSource) Watch(ctx context.Context, calendarPath string, changed func()) error {
	if s.Changes == nil {
		return errors.New("watch: calendar changes are required")
	}
	interval := s.Interval
	if interval < minCalendarInterval {
		interval = minCalendarInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	path := CalendarPath(calendarPath)
	defer func() {
		// A watch that a caller stopped keeps nothing: the next subscription
		// takes its own baseline and reports nothing of the past.
		if ctx.Err() != nil {
			s.forgetToken(path)
		}
	}()
	token := s.token(path)
	for {
		if token == "" {
			baseline, err := s.Changes.GetCalendarChanges(ctx, path, nil)
			if err != nil {
				return err
			}
			if baseline.SyncToken == "" {
				return errCalendarNoProgress
			}
			token = baseline.SyncToken
			s.rememberToken(path, token)
		} else {
			next, detected, err := s.poll(ctx, path, token)
			if err != nil {
				if calendarBaselineNeeded(err) && s.forgetToken(path) {
					// The token can no longer deliver the change set, so a
					// change may have landed where this watch now cannot see
					// it. Report once: the subscriber reads the calendar again.
					changed()
				}
				return err
			}
			token = next
			s.rememberToken(path, token)
			if detected {
				changed()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// calendarBaselineNeeded reports whether a poll error means the token can no
// longer deliver the change set, so only a new baseline can read it. Every
// other error keeps the token: the next poll reports the same changes.
func calendarBaselineNeeded(err error) bool {
	var typed *icloud.Error
	if !errors.As(err, &typed) {
		return false
	}
	switch typed.Code {
	case icloud.CodeSyncTokenInvalid, icloud.CodePayloadTooLarge:
		return true
	}
	return false
}

// token returns the last good token of one calendar, or an empty value when the
// watch of it has none yet.
func (s *CalendarSource) token(path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens[path]
}

// rememberToken keeps the token one poll returned. An empty value forgets it.
func (s *CalendarSource) rememberToken(path, token string) {
	if token == "" {
		s.forgetToken(path)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tokens == nil {
		s.tokens = make(map[string]string)
	}
	s.tokens[path] = token
}

// forgetToken drops the token of one calendar and reports whether the watch had
// one, so the caller reports a resync only when a change can be missed.
func (s *CalendarSource) forgetToken(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tokens[path]; !ok {
		return false
	}
	delete(s.tokens, path)
	return true
}

// poll reads the change set of one tick. It returns the token of the first
// response, which covers every change it did not deliver, and whether the set
// held anything.
func (s *CalendarSource) poll(ctx context.Context, calendarPath, token string) (string, bool, error) {
	continuation := ""
	detected := false
	for page := 0; page < maxCalendarPagesPerTick; page++ {
		options := &icloud.CalendarSyncOptions{}
		if continuation == "" {
			options.SyncToken = token
		} else {
			options.Continuation = continuation
		}
		result, err := s.Changes.GetCalendarChanges(ctx, calendarPath, options)
		if err != nil {
			return "", false, err
		}
		if len(result.Changes) > 0 || len(result.Deleted) > 0 || result.UnidentifiedDeletions > 0 {
			detected = true
		}
		if result.SyncToken != "" {
			return result.SyncToken, detected, nil
		}
		if result.Continuation == "" {
			return "", detected, errCalendarNoProgress
		}
		continuation = result.Continuation
	}
	// The change set is larger than the page budget. The caller reads the
	// changes with its own tools, so the watch only reports the change and
	// takes a new baseline on the next tick.
	return "", true, nil
}
