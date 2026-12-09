package watch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// fakeCalendarChanges answers GetCalendarChanges the way the Calendar service
// does: a baseline call returns a token and no item, and a call with a token
// returns the scripted result.
type fakeCalendarChanges struct {
	mu            sync.Mutex
	paths         []string
	tokens        []string
	continuations []string
	pages         []icloud.CalendarSyncResult
	err           error
	calls         chan struct{}
	results       []int
}

func newFakeCalendarChanges() *fakeCalendarChanges {
	return &fakeCalendarChanges{calls: make(chan struct{}, 32)}
}

func (f *fakeCalendarChanges) GetCalendarChanges(_ context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, calendarPath)
	token, continuation := "", ""
	if opts != nil {
		token, continuation = opts.SyncToken, opts.Continuation
	}
	f.tokens = append(f.tokens, token)
	f.continuations = append(f.continuations, continuation)
	select {
	case f.calls <- struct{}{}:
	default:
	}
	if f.err != nil {
		return icloud.CalendarSyncResult{}, f.err
	}
	if token == "" && continuation == "" {
		f.results = append(f.results, 0)
		return icloud.CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: "server-0"}, nil
	}
	if len(f.pages) == 0 {
		f.results = append(f.results, 1)
		return icloud.CalendarSyncResult{Calendar: calendarPath, SyncToken: "server-idle"}, nil
	}
	result := f.pages[0]
	f.pages = f.pages[1:]
	f.results = append(f.results, 2)
	return result, nil
}

func (f *fakeCalendarChanges) snapshot() (paths, tokens, continuations []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...), append([]string(nil), f.tokens...),
		append([]string(nil), f.continuations...)
}

func withFastInterval(t *testing.T) {
	t.Helper()
	previous := minCalendarInterval
	minCalendarInterval = time.Millisecond
	t.Cleanup(func() { minCalendarInterval = previous })
}

// watchFor runs one calendar watch until the wanted number of calls, then stops
// it and returns the reports it made.
func watchFor(t *testing.T, source *CalendarSource, path string, calls int) []string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	reports := make([]string, 0, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = source.Watch(ctx, path, func() {
			mu.Lock()
			reports = append(reports, path)
			mu.Unlock()
		})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		paths, _, _ := source.Changes.(*fakeCalendarChanges).snapshot()
		if len(paths) >= calls {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the calendar watch did not stop")
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), reports...)
}

func TestCalendarSourceBaselineThenIdle(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	reports := watchFor(t, source, "1234/calendars/home/", 3)
	if len(reports) != 0 {
		t.Fatalf("reports of an idle calendar = %d, want 0", len(reports))
	}
	paths, tokens, _ := changes.snapshot()
	if paths[0] != "/1234/calendars/home/" {
		t.Fatalf("first path = %q, want the server path", paths[0])
	}
	if tokens[0] != "" {
		t.Fatalf("first token = %q, want a baseline call", tokens[0])
	}
	if len(tokens) < 2 || tokens[1] != "server-0" {
		t.Fatalf("tokens = %v, want the sealed token of the baseline", tokens)
	}
}

func TestCalendarSourceReportsOneChangePerTick(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	changes.pages = []icloud.CalendarSyncResult{
		{Calendar: "1234/calendars/home/", SyncToken: "server-1", Changes: []icloud.CalendarChange{{UID: "u1"}}},
		{Calendar: "1234/calendars/home/", SyncToken: "server-2"},
		{Calendar: "1234/calendars/home/", SyncToken: "server-3", Deleted: []string{"u2"}},
	}
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	reports := watchFor(t, source, "1234/calendars/home/", 5)
	if len(reports) != 2 {
		t.Fatalf("reports = %d, want 2", len(reports))
	}
	// Each report carries no content: the source hands the engine only the
	// fact that something changed.
	if reports[0] != "1234/calendars/home/" {
		t.Fatalf("report = %q", reports[0])
	}
	// Every poll sends the token that the previous poll returned, so the
	// scripted tokens arrive in order.
	_, tokens, _ := changes.snapshot()
	sequence := []string{"", "server-0", "server-1", "server-2", "server-3"}
	for index, want := range sequence {
		if index >= len(tokens) {
			t.Fatalf("tokens = %v, want at least %d", tokens, len(sequence))
		}
		if tokens[index] != want {
			t.Fatalf("token %d = %q, want %q (tokens %v)", index, tokens[index], want, tokens)
		}
	}
}

func TestCalendarSourcePagesATruncatedChangeSet(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	changes.pages = []icloud.CalendarSyncResult{{
		Calendar:     "1234/calendars/home/",
		Continuation: "cursor-1",
		Truncated:    true,
		Changes:      []icloud.CalendarChange{{UID: "u1"}},
	}, {
		Calendar:  "1234/calendars/home/",
		SyncToken: "server-1",
	}}
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	reports := watchFor(t, source, "1234/calendars/home/", 4)
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1 for a paged change set", len(reports))
	}
	_, tokens, _ := changes.snapshot()
	// A continuation call sends no sync token: the sealed cursor carries the
	// start token.
	for index, token := range tokens {
		if index == 2 && token != "" {
			t.Fatalf("token on the continuation call = %q, want empty", token)
		}
	}
}

func TestCalendarSourceResumesTheChangeSetWhenThePageBudgetEnds(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	pages := make([]icloud.CalendarSyncResult, 0, maxCalendarPagesPerTick+2)
	for page := 0; page < maxCalendarPagesPerTick; page++ {
		pages = append(pages, icloud.CalendarSyncResult{
			Calendar:     "1234/calendars/home/",
			Continuation: "cursor-" + string(rune('a'+page)),
			Truncated:    true,
			Changes:      []icloud.CalendarChange{{UID: "u"}},
		})
	}
	pages = append(pages, icloud.CalendarSyncResult{Calendar: "1234/calendars/home/", SyncToken: "server-1"})
	changes.pages = pages
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	reports := watchFor(t, source, "1234/calendars/home/", 1+maxCalendarPagesPerTick+1)
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want one report for the change set", len(reports))
	}
	_, tokens, continuations := changes.snapshot()
	// The tick after the page budget ends reads the rest of the same change
	// set: it sends the continuation the budget kept and no sync token. A
	// baseline here would hide every change the pages did not reach. The
	// sequence of calls up to that one does not depend on timing: a baseline,
	// then the pages of the one change set.
	next := maxCalendarPagesPerTick + 1
	if len(continuations) <= next {
		t.Fatalf("calls = %d, want at least %d", len(continuations), next+1)
	}
	if continuations[next] == "" || tokens[next] != "" {
		t.Fatalf("call after the page budget = token %q continuation %q, want the continuation alone",
			tokens[next], continuations[next])
	}
	baselines := 0
	for index := range tokens {
		if tokens[index] == "" && continuations[index] == "" {
			baselines++
		}
	}
	if baselines != 1 {
		t.Fatalf("baseline calls = %d, want one (tokens %v continuations %v)", baselines, tokens, continuations)
	}
}

func TestCalendarSourceReturnsAnError(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	changes.err = errors.New("calendar unavailable")
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	err := source.Watch(context.Background(), "1234/calendars/home/", func() {})
	if err == nil {
		t.Fatal("Watch returned no error for a failing baseline")
	}
}

func TestCalendarSourceRefusesWithoutAService(t *testing.T) {
	source := &CalendarSource{}
	if err := source.Watch(context.Background(), "1234/calendars/home/", func() {}); err == nil {
		t.Fatal("Watch returned no error without a Calendar service")
	}
}

func TestCalendarSourceRequiresABaselineToken(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	changes.err = nil
	source := &CalendarSource{Changes: &emptyBaseline{changes: changes}, Interval: time.Millisecond}
	err := source.Watch(context.Background(), "1234/calendars/home/", func() {})
	if !errors.Is(err, errCalendarNoProgress) {
		t.Fatalf("Watch = %v, want errCalendarNoProgress", err)
	}
}

// emptyBaseline drops the baseline token, which the real service never does.
type emptyBaseline struct{ changes *fakeCalendarChanges }

func (e *emptyBaseline) GetCalendarChanges(ctx context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error) {
	return icloud.CalendarSyncResult{Calendar: calendarPath}, nil
}

func TestCalendarSourceClampsTheInterval(t *testing.T) {
	changes := newFakeCalendarChanges()
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = source.Watch(ctx, "1234/calendars/home/", func() {})
	}()
	select {
	case <-changes.calls:
	case <-time.After(2 * time.Second):
		t.Fatal("no baseline call")
	}
	// The clamp applies to the whole interval, so a second call cannot arrive
	// before the minimum.
	select {
	case <-changes.calls:
		t.Fatal("a second call arrived before the minimum interval")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	<-done
}

// expiringChanges returns a valid baseline and then rejects the token, which is
// what iCloud answers for an expired sync token.
type expiringChanges struct {
	mu        sync.Mutex
	baselines int
	polls     int
}

func (e *expiringChanges) GetCalendarChanges(_ context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if opts == nil || (opts.SyncToken == "" && opts.Continuation == "") {
		e.baselines++
		return icloud.CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: "sealed-0"}, nil
	}
	e.polls++
	return icloud.CalendarSyncResult{}, icloud.NewError(icloud.CodeSyncTokenInvalid, 403, "sync token expired", nil)
}

func (e *expiringChanges) counts() (baselines, polls int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.baselines, e.polls
}

// flakyChanges answers a baseline, then fails one poll, then reports one
// change: a 503 that the HTTP retry layer could not absorb looks like this.
type flakyChanges struct {
	mu     sync.Mutex
	tokens []string
	polls  int
}

func (f *flakyChanges) GetCalendarChanges(_ context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	token := ""
	if opts != nil {
		token = opts.SyncToken
	}
	f.tokens = append(f.tokens, token)
	if token == "" {
		return icloud.CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: "sealed-0"}, nil
	}
	f.polls++
	if f.polls == 1 {
		return icloud.CalendarSyncResult{}, icloud.NewError(icloud.CodeUnavailable, 503, "calendar unavailable", nil)
	}
	return icloud.CalendarSyncResult{Calendar: calendarPath, SyncToken: "sealed-1", Changes: []icloud.CalendarChange{{UID: "u1"}}}, nil
}

func (f *flakyChanges) seenTokens() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.tokens...)
}

// TestCalendarSourceKeepsTheTokenAfterAFailedPoll proves that a change which
// lands between two ticks survives one failed poll: the restart resumes from
// the last good token, so the next poll reads the change instead of taking a
// baseline that already includes it.
func TestCalendarSourceKeepsTheTokenAfterAFailedPoll(t *testing.T) {
	withFastInterval(t)
	changes := &flakyChanges{}
	recorder := newRecorder()
	engine, err := New(Options{
		Notifier: recorder,
		Sources:  map[Kind]Source{KindCalendar: &CalendarSource{Changes: changes, Interval: time.Millisecond}},
		Policy:   Policy{CalendarRead: true},
		Backoff:  func(int) time.Duration { return time.Millisecond },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer engine.Close()
	if err := engine.Subscribe(Resource{KindCalendar, "1234/calendars/home/"}.URI()); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if got := awaitReport(t, recorder); got != (Resource{KindCalendar, "1234/calendars/home/"}).URI() {
		t.Fatalf("report = %q", got)
	}
	tokens := changes.seenTokens()
	baselines := 0
	for _, token := range tokens {
		if token == "" {
			baselines++
		}
	}
	if baselines != 1 {
		t.Fatalf("baseline calls = %d, want one (tokens %v)", baselines, tokens)
	}
	if len(tokens) < 3 || tokens[2] != "sealed-0" {
		t.Fatalf("tokens = %v, want the poll after the failure to resume from sealed-0", tokens)
	}
}

func TestExpiredCalendarTokenReportsOneResync(t *testing.T) {
	withFastInterval(t)
	changes := &expiringChanges{}
	recorder := newRecorder()
	engine, err := New(Options{
		Notifier: recorder,
		Sources:  map[Kind]Source{KindCalendar: &CalendarSource{Changes: changes, Interval: time.Millisecond}},
		Policy:   Policy{CalendarRead: true},
		Backoff:  func(int) time.Duration { return time.Millisecond },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer engine.Close()
	if err := engine.Subscribe(Resource{KindCalendar, "1234/calendars/home/"}.URI()); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		baselines, polls := changes.counts()
		if baselines >= 2 && polls >= 1 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	baselines, polls := changes.counts()
	if baselines < 2 {
		t.Fatalf("baselines = %d, want a new baseline after the expired token", baselines)
	}
	if polls < 1 {
		t.Fatalf("polls = %d, want the rejected poll", polls)
	}
	if got := engine.Snapshot().Restarts; got < 1 {
		t.Fatalf("restarts = %d, want the watch to restart", got)
	}
	// The token can no longer deliver the change set, so the watch takes a new
	// baseline: a change may have landed where the old token would have found
	// it, and the subscriber must read the calendar again.
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if reports := recorder.reports(); len(reports) != 1 || reports[0] != uri {
		t.Fatalf("reports = %v, want one resync report of %q", reports, uri)
	}
}

// vanishedChanges answers one baseline, then the 404 of a calendar the account
// deleted. The engine ends such a watch after a bounded number of attempts.
type vanishedChanges struct {
	mu        sync.Mutex
	baselines int
	polls     int
}

func (v *vanishedChanges) GetCalendarChanges(_ context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if opts == nil || (opts.SyncToken == "" && opts.Continuation == "") {
		v.baselines++
		return icloud.CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: "sealed-0"}, nil
	}
	v.polls++
	return icloud.CalendarSyncResult{}, icloud.NewError(icloud.CodeNotFound, 404, "calendar is gone", nil)
}

func (v *vanishedChanges) count() (baselines, polls int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.baselines, v.polls
}

// TestCalendarSourceForgetsTheProgressOfAnEndedWatch proves a watch that the
// engine ended takes nothing with it: the progress map stays bounded by the
// subscriptions, and a later subscription of the same calendar takes its own
// baseline instead of resuming a token the ended watch will never poll.
func TestCalendarSourceForgetsTheProgressOfAnEndedWatch(t *testing.T) {
	withFastInterval(t)
	changes := &vanishedChanges{}
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	recorder := newRecorder()
	engine, err := New(Options{
		Notifier: recorder,
		Sources:  map[Kind]Source{KindCalendar: source},
		Policy:   Policy{CalendarRead: true},
		Backoff:  func(int) time.Duration { return time.Millisecond },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer engine.Close()
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	// The engine removes the watch before it delivers the end report, so
	// waiting on Watching alone can return before the report lands. Waiting on
	// the report proves both that the watch ended and that the subscriber
	// heard of it.
	reports := awaitEndOfWatch(t, engine, recorder, uri)
	if len(reports) != 1 || reports[0] != uri {
		t.Fatalf("reports = %v, want the one end report of %q", reports, uri)
	}
	baselines, polls := changes.count()
	if baselines < 1 || polls < 1 {
		t.Fatalf("calls = %d baselines, %d polls, want a baseline then the 404", baselines, polls)
	}
	source.mu.Lock()
	entries := len(source.progress)
	source.mu.Unlock()
	if entries != 0 {
		t.Fatalf("progress entries after the ended watch = %d, want 0", entries)
	}
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe after the ended watch: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if next, _ := changes.count(); next > baselines {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if next, polls := changes.count(); next == baselines {
		t.Fatalf("baselines = %d after the resubscription, want a fresh baseline (polls %d)", next, polls)
	}
}

// spuriousChanges answers a baseline, one idle poll, one error that the client
// classifies as permanent, and a change that lands while the watch is down. The
// error is spurious: the server honors the same token on the next attempt.
type spuriousChanges struct {
	mu        sync.Mutex
	tokens    []string
	baselines int
	landed    bool
}

func (s *spuriousChanges) GetCalendarChanges(_ context.Context, calendarPath string, opts *icloud.CalendarSyncOptions) (icloud.CalendarSyncResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token := ""
	if opts != nil {
		token = opts.SyncToken
	}
	s.tokens = append(s.tokens, token)
	if token == "" {
		s.baselines++
		// A baseline answers the state of the collection at the moment of the
		// call, so it already includes a change that landed before it and it
		// reports none.
		if s.landed {
			return icloud.CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: "sealed-2"}, nil
		}
		return icloud.CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: "sealed-0"}, nil
	}
	switch {
	case token == "sealed-0":
		return icloud.CalendarSyncResult{Calendar: calendarPath, SyncToken: "sealed-1"}, nil
	case token == "sealed-1" && !s.landed:
		s.landed = true
		return icloud.CalendarSyncResult{}, icloud.NewError(icloud.CodeNotFound, 404, "calendar not found", nil)
	case token == "sealed-1":
		return icloud.CalendarSyncResult{Calendar: calendarPath, SyncToken: "sealed-2", Changes: []icloud.CalendarChange{{UID: "u1"}}}, nil
	default:
		return icloud.CalendarSyncResult{Calendar: calendarPath, SyncToken: "sealed-3"}, nil
	}
}

func (s *spuriousChanges) seen() (tokens []string, baselines int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.tokens...), s.baselines
}

// TestCalendarSourceKeepsTheTokenAfterASpuriousPermanentError proves that an
// error the client classifies as permanent keeps the progress of the watch: the
// restart resumes from the last good token, so the change that landed while the
// watch was down is reported once instead of vanishing into a fresh baseline.
func TestCalendarSourceKeepsTheTokenAfterASpuriousPermanentError(t *testing.T) {
	withFastInterval(t)
	changes := &spuriousChanges{}
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	engine, recorder := newTestEngine(t, source)
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if got := awaitReport(t, recorder); got != uri {
		t.Fatalf("report = %q, want %q", got, uri)
	}
	// The watch keeps polling, so a duplicate report would arrive before this
	// loop ends: the change reports once and the recovery poll continues.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if tokens, _ := changes.seen(); len(tokens) >= 5 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if reports := recorder.reports(); len(reports) != 1 {
		t.Fatalf("reports = %v, want the one change report", reports)
	}
	tokens, baselines := changes.seen()
	if baselines != 1 {
		t.Fatalf("baselines = %d, want the one baseline of the watch (tokens %v)", baselines, tokens)
	}
	if len(tokens) < 4 || tokens[3] != "sealed-1" {
		t.Fatalf("tokens = %v, want the attempt after the failed poll to resume from sealed-1", tokens)
	}
	source.mu.Lock()
	entries := len(source.progress)
	source.mu.Unlock()
	if entries != 1 {
		t.Fatalf("progress entries = %d, want the watch to keep its progress", entries)
	}
}

// awaitProgress waits until the source holds the wanted number of progress
// entries, so a test reads the map only after the watch reached that state.
func awaitProgress(t *testing.T, source *CalendarSource, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		source.mu.Lock()
		entries := len(source.progress)
		source.mu.Unlock()
		if entries == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	source.mu.Lock()
	entries := len(source.progress)
	source.mu.Unlock()
	t.Fatalf("progress entries = %d, want %d", entries, want)
}

// TestCalendarSourceUnsubscribeForgetsTheProgress proves that a caller stop
// releases the progress of the watch, so the next subscription of the same
// calendar takes its own baseline.
func TestCalendarSourceUnsubscribeForgetsTheProgress(t *testing.T) {
	withFastInterval(t)
	changes := newFakeCalendarChanges()
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	engine, recorder := newTestEngine(t, source)
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	awaitProgress(t, source, 1)
	engine.Unsubscribe(uri)
	awaitProgress(t, source, 0)
	if reports := recorder.reports(); len(reports) != 0 {
		t.Fatalf("reports = %v, want none for a watch that no change touched", reports)
	}
}

// TestCalendarSourceKeepsTheProgressAfterATransientFailure proves that one 503
// keeps the progress of the watch: the next attempt resumes from the last good
// token instead of taking a baseline over a change it has not reported.
func TestCalendarSourceKeepsTheProgressAfterATransientFailure(t *testing.T) {
	withFastInterval(t)
	changes := &flakyChanges{}
	source := &CalendarSource{Changes: changes, Interval: time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- source.Watch(ctx, "1234/calendars/home/", func() {}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Watch returned no error for a failed poll")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the calendar watch did not return the failed poll")
	}
	awaitProgress(t, source, 1)
	source.mu.Lock()
	progress := source.progress["/1234/calendars/home/"]
	source.mu.Unlock()
	if progress.token != "sealed-0" {
		t.Fatalf("progress token = %q, want the token of the last good poll", progress.token)
	}
}
