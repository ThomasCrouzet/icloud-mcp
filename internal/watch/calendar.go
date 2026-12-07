package watch

import (
	"context"
	"errors"
	"fmt"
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

	// maxCalendarPagesPerTick bounds the continuation reads of one poll. A tick
	// that meets more pages reports the change and keeps the continuation, so
	// the next tick reads the rest of the same change set.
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

	// mu guards progress, what one watch of each calendar delivered so far. The
	// engine restarts a source after every error, so this state lives here: a
	// restart resumes from it instead of taking a baseline over a change it
	// never reported.
	mu       sync.Mutex
	progress map[string]calendarProgress
}

// calendarProgress is where the next poll of one calendar starts: the sealed
// token of the last complete poll, or the sealed continuation of a change set
// that the page budget cut short.
type calendarProgress struct {
	token        string
	continuation string
}

// empty reports whether the watch has nothing to resume from.
func (p calendarProgress) empty() bool {
	return p.token == "" && p.continuation == ""
}

// Verify refuses a calendar identifier that cannot name a calendar, before any
// network access. Existence needs the account, so the first poll proves it, and
// the engine ends the watch when the calendar is gone.
func (s *CalendarSource) Verify(id string) error {
	if err := icloud.ValidateCalendarPath(CalendarPath(id)); err != nil {
		return fmt.Errorf("watch: %w", err)
	}
	return nil
}

// Forget drops where the next poll of one calendar starts. The engine calls it
// when a watch of that calendar ends, so a later subscription takes its own
// baseline instead of resuming a token that no watch polls. A watch that only
// failed keeps its progress: the restart resumes from the last good token, so a
// change that landed in between is still reported.
func (s *CalendarSource) Forget(id string) {
	s.forgetProgress(CalendarPath(id))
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
		// A caller that stops the watch keeps nothing: ctx is done, so the
		// next subscription takes its own baseline. Every other return keeps
		// the progress, because the engine may restart this watch: only the
		// engine knows whether the watch ended, and it calls Forget then.
		if ctx.Err() != nil {
			s.forgetProgress(path)
		}
	}()
	progress := s.resume(path)
	for {
		if progress.empty() {
			baseline, err := s.Changes.GetCalendarChanges(ctx, path, nil)
			if err != nil {
				return err
			}
			if baseline.SyncToken == "" {
				return errCalendarNoProgress
			}
			progress = calendarProgress{token: baseline.SyncToken}
			s.rememberProgress(path, progress)
		} else {
			next, detected, err := s.poll(ctx, path, progress)
			if err != nil {
				if calendarBaselineNeeded(err) && s.forgetProgress(path) {
					// The token can no longer deliver the change set, so a
					// change may have landed where this watch now cannot see
					// it. Report once: the subscriber reads the calendar again.
					changed()
				}
				return err
			}
			progress = next
			s.rememberProgress(path, progress)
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

// resume returns where the next poll of one calendar starts, or an empty
// progress when the watch of it has none yet.
func (s *CalendarSource) resume(path string) calendarProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.progress[path]
}

// rememberProgress keeps where the next poll of one calendar starts. An empty
// progress forgets the entry.
func (s *CalendarSource) rememberProgress(path string, progress calendarProgress) {
	if progress.empty() {
		s.forgetProgress(path)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.progress == nil {
		s.progress = make(map[string]calendarProgress)
	}
	s.progress[path] = progress
}

// forgetProgress drops the progress of one calendar and reports whether the
// watch had any, so the caller reports a resync only when a change can be
// missed.
func (s *CalendarSource) forgetProgress(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.progress[path]; !ok {
		return false
	}
	delete(s.progress, path)
	return true
}

// poll reads the change set of one tick. It returns where the next tick starts
// and whether the set held anything. The last page hands back the token of the
// first response, which covers every change it did not deliver.
func (s *CalendarSource) poll(ctx context.Context, calendarPath string, from calendarProgress) (calendarProgress, bool, error) {
	continuation := from.continuation
	detected := false
	for page := 0; page < maxCalendarPagesPerTick; page++ {
		options := &icloud.CalendarSyncOptions{}
		if continuation == "" {
			options.SyncToken = from.token
		} else {
			options.Continuation = continuation
		}
		result, err := s.Changes.GetCalendarChanges(ctx, calendarPath, options)
		if err != nil {
			return calendarProgress{}, false, err
		}
		if len(result.Changes) > 0 || len(result.Deleted) > 0 || result.UnidentifiedDeletions > 0 {
			detected = true
		}
		if result.SyncToken != "" {
			return calendarProgress{token: result.SyncToken}, detected, nil
		}
		if result.Continuation == "" {
			return calendarProgress{}, detected, errCalendarNoProgress
		}
		continuation = result.Continuation
	}
	// The page budget ends before the token arrives. The next tick continues
	// the same change set: a new baseline here would hide every change the
	// pages did not reach.
	return calendarProgress{continuation: continuation}, true, nil
}
