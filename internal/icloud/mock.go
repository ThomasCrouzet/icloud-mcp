package icloud

import (
	"context"
	"sync"
	"time"
)

// MockService implements Service for the MCP tools tests (no network).
//
// Tests must set the configuration fields before any concurrent call. These
// fields are Calendars, Events, *Err, CreatedUID, and DeletedTitle. Calls only
// read them, so they need no protection. In contrast, each call changes the
// counters and Last* fields. GuardedService can invoke these methods from
// concurrent goroutines during retries or rate limiting. Thus, mu must protect
// those writes, even if current tests do not call them in parallel.
type MockService struct {
	Calendars []Calendar
	Events    []Event
	Detail    *EventDetail

	// EventsByPath, when non-nil, overrides Events for SearchEvents on that
	// calendar path (used to test multi-calendar query fairness).
	EventsByPath map[string][]Event

	// EventsUnexpanded is returned when SearchOptions.ExpandRecurrence is false.
	EventsUnexpanded []Event

	ListErr   error
	SearchErr error
	GetErr    error
	CreateErr error
	UpdateErr error
	DeleteErr error

	CreatedUID   string // UID returned by CreateEvent ("mock-uid" by default)
	DeletedTitle string // title returned by DeleteEvent

	// SearchTruncated is returned as SearchResult.TruncatedByExpansion.
	SearchTruncated bool

	// ExistingUIDs, when set, makes CreateEvent return conflict if ClientUID
	// is already present (idempotency / no silent overwrite).
	ExistingUIDs map[string]bool

	// RecordedMutations records PUT/DELETE-like mutations for dry-run proofs.
	// Append-only under mu.
	RecordedMutations []string

	// Calendar collection lifecycle fixtures (create_calendar,
	// update_calendar, delete_calendar).
	CreatedCalendarPath      string
	CalendarMutationErr      error
	CalendarDeleteEventCount int

	LastNewCalendar        *NewCalendar
	LastCalendarUpdatePath string
	LastCalendarUpdate     *CalendarUpdate
	LastCalendarDeletePath string
	LastCalendarDeleteOpts *DeleteCalendarOptions
	CalendarMutationCount  int

	mu sync.Mutex

	LastCreated    *NewEvent
	LastUpdateUID  string
	LastUpdatePath string
	LastUpdate     *EventUpdate
	LastDeleteUID  string
	LastDeleteOpts *DeleteOptions
	LastGetUID     string
	LastGetPath    string
	LastSearchPath string
	LastSearchFrom time.Time
	LastSearchTo   time.Time
	LastSearchOpts *SearchOptions

	// Calendar sync fixtures (get_calendar_changes).
	SyncResult           CalendarSyncResult
	SyncErr              error
	SyncBaselineToken    string // returned by a baseline call
	LastSyncPath         string
	LastSyncToken        string
	LastSyncContinuation string
	SyncCallCount        int

	// SearchPaths records each calendar path SearchEvents was called with
	// (order preserved), for multi-calendar fairness assertions.
	SearchPaths []string

	ListCallCount   int
	SearchCallCount int
	GetCallCount    int
	CreateCallCount int
	UpdateCallCount int
	DeleteCallCount int
}

var _ Service = (*MockService)(nil)

// ListCalendars returns m.Calendars (or m.ListErr).
func (m *MockService) ListCalendars(ctx context.Context) ([]Calendar, error) {
	m.mu.Lock()
	m.ListCallCount++
	m.mu.Unlock()
	if m.ListErr != nil {
		return nil, m.ListErr
	}
	return m.Calendars, nil
}

// SearchEvents returns m.Events (or m.SearchErr). When EventsByPath has an
// entry for calendarPath, that slice is used instead of m.Events.
// When opts.ExpandRecurrence is false and Events have Recurrence set, only
// events that look like masters are returned (test hook: EventsUnexpanded
// when set).
func (m *MockService) SearchEvents(ctx context.Context, calendarPath string, start, end time.Time, opts *SearchOptions) (SearchResult, error) {
	m.mu.Lock()
	m.SearchCallCount++
	m.LastSearchPath = calendarPath
	m.LastSearchFrom = start
	m.LastSearchTo = end
	m.LastSearchOpts = opts
	m.SearchPaths = append(m.SearchPaths, calendarPath)
	truncated := m.SearchTruncated
	events := m.Events
	if m.EventsByPath != nil {
		if byPath, ok := m.EventsByPath[calendarPath]; ok {
			events = byPath
		}
	}
	unexpanded := m.EventsUnexpanded
	m.mu.Unlock()
	if m.SearchErr != nil {
		return SearchResult{}, m.SearchErr
	}
	expand := true
	if opts != nil {
		expand = opts.ExpandRecurrence
	}
	if !expand && unexpanded != nil {
		return SearchResult{Events: unexpanded, TruncatedByExpansion: false}, nil
	}
	return SearchResult{Events: events, TruncatedByExpansion: truncated}, nil
}

// GetEvent returns m.Detail or synthesizes one from Events.
func (m *MockService) GetEvent(ctx context.Context, calendarPath, uid string) (*EventDetail, error) {
	m.mu.Lock()
	m.GetCallCount++
	m.LastGetUID = uid
	m.LastGetPath = calendarPath
	events := m.Events
	if m.EventsByPath != nil {
		if byPath, ok := m.EventsByPath[calendarPath]; ok {
			events = byPath
		}
	}
	m.mu.Unlock()
	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if m.Detail != nil && m.Detail.UID == uid {
		d := *m.Detail
		return &d, nil
	}
	for _, e := range events {
		if e.UID == uid {
			return &EventDetail{Event: e}, nil
		}
	}
	return nil, NewError(CodeNotFound, 404, "event not found", nil)
}

// GetCalendarChanges returns m.SyncResult (or m.SyncErr). A baseline call,
// with no option, returns m.SyncBaselineToken and no items so a test can chain
// a second call.
func (m *MockService) GetCalendarChanges(ctx context.Context, calendarPath string, opts *CalendarSyncOptions) (CalendarSyncResult, error) {
	syncToken, continuation := "", ""
	if opts != nil {
		syncToken, continuation = opts.SyncToken, opts.Continuation
	}
	m.mu.Lock()
	m.SyncCallCount++
	m.LastSyncPath = calendarPath
	m.LastSyncToken = syncToken
	m.LastSyncContinuation = continuation
	result := m.SyncResult
	m.mu.Unlock()
	if m.SyncErr != nil {
		return CalendarSyncResult{}, m.SyncErr
	}
	if syncToken == "" && continuation == "" {
		return CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: m.SyncBaselineToken}, nil
	}
	result.Calendar = calendarPath
	return result, nil
}

// CreateEvent returns m.CreatedUID (or "mock-uid" by default, or m.CreateErr).
func (m *MockService) CreateEvent(ctx context.Context, calendarPath string, ev *NewEvent) (string, error) {
	m.mu.Lock()
	m.CreateCallCount++
	m.LastCreated = ev
	m.RecordedMutations = append(m.RecordedMutations, "PUT")
	m.mu.Unlock()
	if m.CreateErr != nil {
		return "", m.CreateErr
	}
	uid := m.CreatedUID
	if uid == "" && ev != nil && ev.ClientUID != "" {
		uid = ev.ClientUID
	}
	if uid == "" {
		uid = "mock-uid"
	}
	if m.ExistingUIDs != nil && m.ExistingUIDs[uid] {
		return "", NewError(CodeConflict, 409, "event already exists (uid="+uid+")", nil)
	}
	return uid, nil
}

// UpdateEvent records the call (or returns m.UpdateErr).
func (m *MockService) UpdateEvent(ctx context.Context, calendarPath, uid string, up *EventUpdate) error {
	m.mu.Lock()
	m.UpdateCallCount++
	m.LastUpdateUID = uid
	m.LastUpdatePath = calendarPath
	m.LastUpdate = up
	m.RecordedMutations = append(m.RecordedMutations, "PUT")
	m.mu.Unlock()
	if m.UpdateErr != nil {
		return m.UpdateErr
	}
	return nil
}

// DeleteEvent returns a DeleteResult (or m.DeleteErr). Dry-run records no mutation.
func (m *MockService) DeleteEvent(ctx context.Context, calendarPath, uid string, opts *DeleteOptions) (DeleteResult, error) {
	m.mu.Lock()
	m.DeleteCallCount++
	m.LastDeleteUID = uid
	m.LastDeleteOpts = opts
	dry := opts != nil && opts.DryRun
	if !dry {
		m.RecordedMutations = append(m.RecordedMutations, "DELETE")
	}
	m.mu.Unlock()
	if m.DeleteErr != nil {
		return DeleteResult{}, m.DeleteErr
	}
	scope := string(ScopeSeries)
	if opts != nil && opts.Scope != "" {
		scope = string(opts.Scope)
	}
	return DeleteResult{
		Title:       m.DeletedTitle,
		DryRun:      dry,
		UID:         uid,
		Scope:       scope,
		WouldMutate: true,
	}, nil
}

// MutationCount returns how many mutating HTTP-like operations were recorded.
func (m *MockService) MutationCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.RecordedMutations)
}

// CreateCalendar returns CreatedCalendarPath (or m.CalendarMutationErr) and
// records one mutation.
func (m *MockService) CreateCalendar(ctx context.Context, nc *NewCalendar) (string, error) {
	m.mu.Lock()
	m.CalendarMutationCount++
	m.LastNewCalendar = nc
	m.RecordedMutations = append(m.RecordedMutations, "MKCALENDAR")
	path := m.CreatedCalendarPath
	if path == "" {
		path = "/home/mock-calendar/"
	}
	m.mu.Unlock()
	if m.CalendarMutationErr != nil {
		return "", m.CalendarMutationErr
	}
	return path, nil
}

// UpdateCalendar records one collection update (or m.CalendarMutationErr).
func (m *MockService) UpdateCalendar(ctx context.Context, path string, cu *CalendarUpdate) error {
	m.mu.Lock()
	m.CalendarMutationCount++
	m.LastCalendarUpdatePath = path
	m.LastCalendarUpdate = cu
	m.RecordedMutations = append(m.RecordedMutations, "PROPPATCH")
	err := m.CalendarMutationErr
	m.mu.Unlock()
	return err
}

// DeleteCalendar records one collection delete (or m.CalendarMutationErr).
func (m *MockService) DeleteCalendar(ctx context.Context, path string, opts *DeleteCalendarOptions) (DeleteCalendarResult, error) {
	m.mu.Lock()
	m.CalendarMutationCount++
	m.LastCalendarDeletePath = path
	m.LastCalendarDeleteOpts = opts
	dry := opts != nil && opts.DryRun
	if !dry {
		m.RecordedMutations = append(m.RecordedMutations, "DELETE")
	}
	err := m.CalendarMutationErr
	name := m.DeletedTitle
	m.mu.Unlock()
	if err != nil {
		return DeleteCalendarResult{}, err
	}
	result := DeleteCalendarResult{
		Name:        name,
		Path:        path,
		EventCount:  m.CalendarDeleteEventCount,
		DryRun:      dry,
		WouldMutate: true,
		Deleted:     !dry,
	}
	return result, nil
}
