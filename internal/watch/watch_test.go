package watch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

func TestParseURI(t *testing.T) {
	cases := []struct {
		name string
		uri  string
		want Resource
		ok   bool
	}{
		{"calendar readable", "icloud://calendar/1234/calendars/home/", Resource{KindCalendar, "1234/calendars/home/"}, true},
		{"calendar with leading slash", "icloud://calendar//1234/calendars/home/", Resource{KindCalendar, "1234/calendars/home/"}, true},
		{"calendar template expansion", "icloud://calendar/%2F1234%2Fcalendars%2Fhome%2F", Resource{KindCalendar, "1234/calendars/home/"}, true},
		{"mailbox", "icloud://mail/INBOX", Resource{KindMail, "INBOX"}, true},
		{"mailbox with a slash", "icloud://mail/Archive/2026", Resource{KindMail, "Archive/2026"}, true},
		{"escaped space", "icloud://mail/Sent%20Items", Resource{KindMail, "Sent Items"}, true},
		{"contacts", "icloud://contacts/Default", Resource{KindContacts, "Default"}, true},
		{"unknown domain", "icloud://reminders/x", Resource{}, false},
		{"other scheme", "https://mail/INBOX", Resource{}, false},
		{"no identifier", "icloud://mail/", Resource{}, false},
		{"no domain", "icloud:///INBOX", Resource{}, false},
		{"query", "icloud://mail/INBOX?x=1", Resource{}, false},
		{"fragment", "icloud://mail/INBOX#frag", Resource{}, false},
		{"authority", "icloud://mail@host/INBOX", Resource{}, false},
		{"escaped control", "icloud://mail/IN%00BOX", Resource{}, false},
		{"long identifier", "icloud://mail/" + string(make([]byte, maxIdentifierBytes+1)), Resource{}, false},
		{"empty", "", Resource{}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ParseURI(testCase.uri)
			if !testCase.ok {
				if err == nil {
					t.Fatalf("ParseURI(%q) = %+v, want an error", testCase.uri, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseURI(%q) = %v", testCase.uri, err)
			}
			if got != testCase.want {
				t.Fatalf("ParseURI(%q) = %+v, want %+v", testCase.uri, got, testCase.want)
			}
		})
	}
}

func TestResourceURIRoundTrip(t *testing.T) {
	for _, resource := range []Resource{
		{KindCalendar, "1234/calendars/home/"},
		{KindCalendar, "1234/calendars/Mon%cal/"},
		{KindMail, "INBOX"},
		{KindMail, "Sent Items"},
		{KindMail, "Boîte de réception"},
		{KindContacts, "Default"},
	} {
		uri := resource.URI()
		decoded, err := ParseURI(uri)
		if err != nil {
			t.Fatalf("ParseURI(%q) = %v", uri, err)
		}
		if decoded != resource {
			t.Fatalf("ParseURI(%q) = %+v, want %+v", uri, decoded, resource)
		}
		// One collection, one URI: the canonical form parses back to itself.
		if again := decoded.URI(); again != uri {
			t.Fatalf("URI() of %+v = %q, want %q", decoded, again, uri)
		}
	}
}

func TestCalendarPathRestoresTheLeadingSlash(t *testing.T) {
	if got := CalendarPath("1234/calendars/home/"); got != "/1234/calendars/home/" {
		t.Fatalf("CalendarPath = %q", got)
	}
	if got := CalendarPath("/1234/calendars/home/"); got != "/1234/calendars/home/" {
		t.Fatalf("CalendarPath of a path = %q", got)
	}
}

func TestPolicyAllow(t *testing.T) {
	scopes, err := config.ParseResourceScopes("calendar.read=/1234/calendars/home/;mail.read=INBOX")
	if err != nil {
		t.Fatal(err)
	}
	policy := Policy{CalendarRead: true, MailRead: true, Scopes: scopes}
	if err := policy.Allow(Resource{KindCalendar, "1234/calendars/home/"}); err != nil {
		t.Fatalf("allow scoped calendar = %v", err)
	}
	if err := policy.Allow(Resource{KindCalendar, "1234/calendars/work/"}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("allow another calendar = %v, want ErrNotAllowed", err)
	}
	if err := policy.Allow(Resource{KindMail, "INBOX"}); err != nil {
		t.Fatalf("allow scoped mailbox = %v", err)
	}
	if err := policy.Allow(Resource{KindMail, "Sent"}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("allow another mailbox = %v, want ErrNotAllowed", err)
	}
	if err := policy.Allow(Resource{KindContacts, "Default"}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("allow contacts without a read capability = %v, want ErrNotAllowed", err)
	}
	disabled := Policy{}
	if err := disabled.Allow(Resource{KindCalendar, "1234/calendars/home/"}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("allow with no capability = %v, want ErrNotAllowed", err)
	}
}

// recorder collects the reports the engine delivers.
type recorder struct {
	mu   sync.Mutex
	uris []string
	seen chan string
}

func newRecorder() *recorder {
	return &recorder{seen: make(chan string, 8)}
}

func (r *recorder) ResourceUpdated(uri string) {
	r.mu.Lock()
	r.uris = append(r.uris, uri)
	r.mu.Unlock()
	select {
	case r.seen <- uri:
	default:
	}
}

func (r *recorder) reports() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.uris...)
}

// awaitReport returns the next report, or fails the test when none arrives.
func awaitReport(t *testing.T, recorder *recorder) string {
	t.Helper()
	select {
	case uri := <-recorder.seen:
		return uri
	case <-time.After(2 * time.Second):
		t.Fatal("no change report")
		return ""
	}
}

// awaitEndOfWatch returns the reports of a watch after its end report arrived,
// and proves the engine released the watch. Engine.end removes the watch from
// its map before it delivers the end report, so a test that waits on Watching
// and then reads the reports can read them before the report lands: it must
// wait on the report itself.
func awaitEndOfWatch(t *testing.T, engine *Engine, recorder *recorder, uri string) []string {
	t.Helper()
	select {
	case got := <-recorder.seen:
		if got != uri {
			t.Fatalf("report = %q, want the end report of %q", got, uri)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no end report of %q", uri)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && engine.Watching(uri) {
		time.Sleep(2 * time.Millisecond)
	}
	if engine.Watching(uri) {
		t.Fatalf("the watch of %q is still running after its end report", uri)
	}
	return recorder.reports()
}

// fakeSource is one watch loop a test drives by hand.
type fakeSource struct {
	mu      sync.Mutex
	runs    int
	lastID  string
	changed func()
	entered chan struct{}
	exited  chan struct{}
	err     error
	panic   bool
	// hold makes Watch block until ctx ends. Without it, Watch returns at once
	// with err.
	hold bool
}

func newFakeSource() *fakeSource {
	return &fakeSource{entered: make(chan struct{}, 8), exited: make(chan struct{}, 8)}
}

func (s *fakeSource) Watch(ctx context.Context, id string, changed func()) error {
	s.mu.Lock()
	s.runs++
	s.lastID = id
	s.changed = changed
	panicNow := s.panic
	s.mu.Unlock()
	s.entered <- struct{}{}
	if panicNow {
		s.exited <- struct{}{}
		panic("fake source")
	}
	if !s.hold {
		s.exited <- struct{}{}
		return s.err
	}
	<-ctx.Done()
	s.exited <- struct{}{}
	return ctx.Err()
}

func (s *fakeSource) fire() {
	s.mu.Lock()
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
}

func (s *fakeSource) runCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs
}

func (s *fakeSource) watchedID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastID
}

func newTestEngine(t *testing.T, source Source, options ...func(*Options)) (*Engine, *recorder) {
	t.Helper()
	recorder := newRecorder()
	settings := Options{
		Notifier: recorder,
		Sources:  map[Kind]Source{KindCalendar: source},
		Policy:   Policy{CalendarRead: true},
		Backoff:  func(int) time.Duration { return time.Millisecond },
	}
	for _, option := range options {
		option(&settings)
	}
	engine, err := New(settings)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(engine.Close)
	return engine, recorder
}

func TestEngineSubscribeStartsOneWatch(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	engine, recorder := newTestEngine(t, source)

	if err := engine.Subscribe("icloud://calendar/1234/calendars/home/"); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	<-source.entered
	if got := source.watchedID(); got != "1234/calendars/home/" {
		t.Fatalf("source watched %q", got)
	}
	// The canonical identifier reaches the calendar source with its leading
	// slash, so it matches what list_calendars returned.
	if !engine.Watching("icloud://calendar/1234/calendars/home/") {
		t.Fatal("engine does not report the watch")
	}
	// A second subscribe of the same resource starts no second watch. The
	// subscription list is the deterministic proof: the engine starts one
	// goroutine for each entry it adds under the lock.
	if err := engine.Subscribe("icloud://calendar/%2F1234%2Fcalendars%2Fhome%2F"); err != nil {
		t.Fatalf("Subscribe twice: %v", err)
	}
	if got := engine.Snapshot().Subscriptions; len(got) != 1 {
		t.Fatalf("subscriptions = %v, want one", got)
	}

	source.fire()
	select {
	case uri := <-recorder.seen:
		if uri != "icloud://calendar/1234/calendars/home/" {
			t.Fatalf("report uri = %q", uri)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no change report")
	}
}

// TestEngineWatchesOneCollectionWhateverTheSpelling proves that two spellings
// of one collection share one watch, one subscription slot, and one way out.
func TestEngineWatchesOneCollectionWhateverTheSpelling(t *testing.T) {
	const readable = "icloud://calendar/1234/calendars/home/"
	const expanded = "icloud://calendar/%2F1234%2Fcalendars%2Fhome%2F"
	const leadingSlash = "icloud://calendar//1234/calendars/home/"

	source := newFakeSource()
	source.hold = true
	engine, _ := newTestEngine(t, source)

	if err := engine.Subscribe(readable); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	<-source.entered
	for _, uri := range []string{expanded, leadingSlash} {
		if err := engine.Subscribe(uri); err != nil {
			t.Fatalf("Subscribe(%q): %v", uri, err)
		}
	}
	if got := engine.Snapshot().Subscriptions; len(got) != 1 || got[0] != readable {
		t.Fatalf("subscriptions = %v, want %q once", got, readable)
	}
	for _, uri := range []string{readable, expanded, leadingSlash} {
		if !engine.Watching(uri) {
			t.Fatalf("Watching(%q) = false, want the one watch", uri)
		}
	}
	// A second spelling reaches no source: a second watch would start here.
	select {
	case <-source.entered:
		t.Fatal("a second spelling started a second watch")
	case <-time.After(100 * time.Millisecond):
	}

	// One collection takes one of the four slots.
	for i := 1; i < MaxSubscriptions; i++ {
		if err := engine.Subscribe(Resource{KindCalendar, "cal" + string(rune('a'+i)) + "/"}.URI()); err != nil {
			t.Fatalf("Subscribe %d: %v", i, err)
		}
		<-source.entered
	}
	if err := engine.Subscribe(Resource{KindCalendar, "extra/"}.URI()); !errors.Is(err, ErrTooManySubscriptions) {
		t.Fatalf("Subscribe beyond the bound = %v, want ErrTooManySubscriptions", err)
	}

	// Either spelling stops that one watch, and only that one.
	engine.Unsubscribe(leadingSlash)
	select {
	case <-source.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("the watch did not stop")
	}
	for _, uri := range []string{readable, expanded, leadingSlash} {
		if engine.Watching(uri) {
			t.Fatalf("Watching(%q) = true after the unsubscribe", uri)
		}
	}
	if got := len(engine.Snapshot().Subscriptions); got != MaxSubscriptions-1 {
		t.Fatalf("subscriptions = %d after the unsubscribe, want %d", got, MaxSubscriptions-1)
	}
}

// TestEngineDeliversTheLastChangeOfAWindow proves the trailing edge of the
// coalesce window: a change that lands inside the window arrives when the
// window ends, so the last change of a burst is never lost. Every decision
// reads a fake clock, so the test fixes them instead of racing them.
func TestEngineDeliversTheLastChangeOfAWindow(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	now := time.Unix(1_800_000_000, 0)
	engine, recorder := newTestEngine(t, source, func(options *Options) {
		options.Now = func() time.Time { return now }
		options.Coalesce = 40 * time.Millisecond
	})
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	<-source.entered

	// The first change opens the window and arrives at once.
	source.fire()
	if got := engine.Snapshot().Notifications; got != 1 {
		t.Fatalf("notifications after the first change = %d, want 1", got)
	}
	if got := awaitReport(t, recorder); got != uri {
		t.Fatalf("first report = %q, want %q", got, uri)
	}

	// A change inside the window sends nothing now.
	now = now.Add(10 * time.Millisecond)
	source.fire()
	if got := engine.Snapshot().Notifications; got != 1 {
		t.Fatalf("notifications inside the window = %d, want 1", got)
	}
	// The window ends and the change arrives, so it is not lost.
	if got := awaitReport(t, recorder); got != uri {
		t.Fatalf("trailing report = %q, want %q", got, uri)
	}
	if got := engine.Snapshot().Notifications; got != 2 {
		t.Fatalf("notifications after the trailing report = %d, want 2", got)
	}

	// A change after the window opens a new one and arrives at once.
	now = now.Add(50 * time.Millisecond)
	source.fire()
	if got := engine.Snapshot().Notifications; got != 3 {
		t.Fatalf("notifications after the next window = %d, want 3", got)
	}
	if got := awaitReport(t, recorder); got != uri {
		t.Fatalf("third report = %q, want %q", got, uri)
	}
}

func TestEngineCoalescesReports(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	now := time.Unix(1_800_000_000, 0)
	engine, recorder := newTestEngine(t, source, func(options *Options) {
		options.Now = func() time.Time { return now }
		options.Coalesce = 5 * time.Second
	})
	if err := engine.Subscribe("icloud://calendar/1234/calendars/home/"); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	<-source.entered

	source.fire()
	source.fire()
	source.fire()
	if got := len(recorder.reports()); got != 1 {
		t.Fatalf("reports in one window = %d, want 1", got)
	}
	now = now.Add(6 * time.Second)
	source.fire()
	if got := len(recorder.reports()); got != 2 {
		t.Fatalf("reports after the window = %d, want 2", got)
	}
	if got := engine.Snapshot().Notifications; got != 2 {
		t.Fatalf("snapshot notifications = %d, want 2", got)
	}
}

func TestEngineBoundsSubscriptions(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	engine, _ := newTestEngine(t, source)
	for i := 0; i < MaxSubscriptions; i++ {
		uri := Resource{KindCalendar, "cal" + string(rune('a'+i)) + "/"}.URI()
		if err := engine.Subscribe(uri); err != nil {
			t.Fatalf("Subscribe %d: %v", i, err)
		}
		<-source.entered
	}
	if err := engine.Subscribe(Resource{KindCalendar, "extra/"}.URI()); !errors.Is(err, ErrTooManySubscriptions) {
		t.Fatalf("Subscribe beyond the bound = %v, want ErrTooManySubscriptions", err)
	}
	snapshot := engine.Snapshot()
	if len(snapshot.Subscriptions) != MaxSubscriptions || snapshot.Refusals[RefusalLimit] != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestEngineRefusesUnreachableResources(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	engine, _ := newTestEngine(t, source, func(options *Options) {
		options.Policy = Policy{CalendarRead: true}
	})
	for _, testCase := range []struct {
		uri  string
		want error
	}{
		{"https://example.test/x", ErrInvalidURI},
		{"icloud://mail/INBOX", ErrNotAllowed},
	} {
		if err := engine.Subscribe(testCase.uri); !errors.Is(err, testCase.want) {
			t.Fatalf("Subscribe(%q) = %v, want %v", testCase.uri, err, testCase.want)
		}
	}
	snapshot := engine.Snapshot()
	if snapshot.Refusals[RefusalInvalid] != 1 || snapshot.Refusals[RefusalNotAllowed] != 1 {
		t.Fatalf("refusals = %+v", snapshot.Refusals)
	}
	if len(snapshot.Subscriptions) != 0 {
		t.Fatalf("refused subscriptions = %+v", snapshot.Subscriptions)
	}
}

// permanentSource answers the same permanent error every run, which is what a
// calendar that was deleted answers.
type permanentSource struct {
	mu   sync.Mutex
	runs int
	err  error
}

func (s *permanentSource) Watch(context.Context, string, func()) error {
	s.mu.Lock()
	s.runs++
	s.mu.Unlock()
	return s.err
}

func (s *permanentSource) runCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs
}

// TestEngineEndsTheWatchOfAVanishedCalendar proves a subscription to a calendar
// that disappears stops: the engine makes a bounded number of attempts, sends
// one last report, and frees the slot instead of polling a dead calendar for
// the life of the process.
func TestEngineEndsTheWatchOfAVanishedCalendar(t *testing.T) {
	source := &permanentSource{err: icloud.NewError(icloud.CodeNotFound, 404, "calendar is gone", nil)}
	engine, recorder := newTestEngine(t, source)
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	// The engine removes the watch before it delivers the end report, so wait
	// on the report itself instead of on Watching.
	reports := awaitEndOfWatch(t, engine, recorder, uri)
	if len(reports) != 1 || reports[0] != uri {
		t.Fatalf("reports = %v, want one last report of %q", reports, uri)
	}
	if got := source.runCount(); got != maxWatchFailures {
		t.Fatalf("source runs = %d, want %d bounded attempts", got, maxWatchFailures)
	}
	// The slot is free again.
	for i := 0; i < MaxSubscriptions; i++ {
		if err := engine.Subscribe(Resource{KindCalendar, "cal" + string(rune('a'+i)) + "/"}.URI()); err != nil {
			t.Fatalf("Subscribe %d after the ended watch: %v", i, err)
		}
	}
}

// TestEngineKeepsTheWatchOnATransientError proves the bound applies to
// permanent errors only: a dropped connection restarts the watch as before.
func TestEngineKeepsTheWatchOnATransientError(t *testing.T) {
	source := &permanentSource{err: icloud.NewError(icloud.CodeUnavailable, 503, "service unavailable", nil)}
	engine, _ := newTestEngine(t, source)
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && source.runCount() < 2*maxWatchFailures {
		time.Sleep(2 * time.Millisecond)
	}
	if !engine.Watching(uri) {
		t.Fatalf("the watch of an unavailable calendar stopped after %d runs", source.runCount())
	}
	if got := engine.Snapshot().Subscriptions; len(got) != 1 {
		t.Fatalf("subscriptions = %v, want the watch to survive", got)
	}
}

// TestEngineRefusesACalendarPathThatCannotNameACalendar proves the source
// pre-check: a path the calendar client would refuse is refused at subscribe
// time, so it never takes a slot and never polls.
func TestEngineRefusesACalendarPathThatCannotNameACalendar(t *testing.T) {
	changes := newFakeCalendarChanges()
	engine, _ := newTestEngine(t, &CalendarSource{Changes: changes})
	for _, uri := range []string{
		"icloud://calendar/1234/../calendars/home/",
		"icloud://calendar/1234/%2E%2E/calendars/home/",
	} {
		if err := engine.Subscribe(uri); err == nil {
			t.Fatalf("Subscribe(%q) was accepted", uri)
		}
		if engine.Watching(uri) {
			t.Fatalf("Subscribe(%q) started a watch", uri)
		}
	}
	if paths, _, _ := changes.snapshot(); len(paths) != 0 {
		t.Fatalf("a refused calendar path reached the service: %v", paths)
	}
	if got := engine.Snapshot().Refusals[RefusalInvalid]; got != 2 {
		t.Fatalf("invalid refusals = %d, want 2", got)
	}
}

func TestEngineRefusesADomainWithoutASource(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	engine, _ := newTestEngine(t, source, func(options *Options) {
		options.Policy = Policy{ContactsRead: true}
	})
	if err := engine.Subscribe("icloud://contacts/Default"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Subscribe contacts = %v, want ErrUnsupported", err)
	}
}

func TestEngineUnsubscribeStopsAndSilencesTheWatch(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	engine, recorder := newTestEngine(t, source)
	uri := Resource{KindCalendar, "1234/calendars/home/"}.URI()
	if err := engine.Subscribe(uri); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	<-source.entered
	engine.Unsubscribe(uri)
	select {
	case <-source.exited:
	case <-time.After(2 * time.Second):
		t.Fatal("the source did not stop")
	}
	source.fire()
	time.Sleep(20 * time.Millisecond)
	if got := recorder.reports(); len(got) != 0 {
		t.Fatalf("reports after unsubscribe = %v", got)
	}
	if engine.Watching(uri) {
		t.Fatal("engine still reports the watch")
	}
	// Unsubscribing an unknown URI is a no-op.
	engine.Unsubscribe(uri)
}

func TestEngineCloseStopsEveryWatch(t *testing.T) {
	source := newFakeSource()
	source.hold = true
	engine, _ := newTestEngine(t, source)
	for i := 0; i < 2; i++ {
		if err := engine.Subscribe(Resource{KindCalendar, "cal" + string(rune('a'+i)) + "/"}.URI()); err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		<-source.entered
	}
	engine.Close()
	if got := len(source.exited); got != 2 {
		t.Fatalf("stopped watches = %d, want 2", got)
	}
	// Close is idempotent, and a subscription after Close starts nothing.
	engine.Close()
	if err := engine.Subscribe(Resource{KindCalendar, "late/"}.URI()); err == nil {
		t.Fatal("Subscribe after Close succeeded")
	}
}

func TestEngineRestartsWithBackoff(t *testing.T) {
	source := newFakeSource()
	source.err = errors.New("connection refused")
	var mu sync.Mutex
	waits := make([]time.Duration, 0, 4)
	engine, _ := newTestEngine(t, source, func(options *Options) {
		options.Backoff = func(attempt int) time.Duration {
			mu.Lock()
			defer mu.Unlock()
			waits = append(waits, time.Duration(attempt+1)*time.Millisecond)
			return time.Duration(attempt+1) * time.Millisecond
		}
	})
	if err := engine.Subscribe(Resource{KindCalendar, "1234/calendars/home/"}.URI()); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if source.runCount() >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := source.runCount(); got < 3 {
		t.Fatalf("source runs = %d, want repeated restarts", got)
	}
	mu.Lock()
	attempts := len(waits)
	mu.Unlock()
	if attempts < 2 {
		t.Fatalf("backoff calls = %d", attempts)
	}
	snapshot := engine.Snapshot()
	if snapshot.Restarts < 2 {
		t.Fatalf("snapshot restarts = %d, want at least 2", snapshot.Restarts)
	}
	mu.Lock()
	defer mu.Unlock()
	if waits[1] <= waits[0] {
		t.Fatalf("backoff waits did not grow: %v", waits)
	}
}

func TestEngineSurvivesASourcePanic(t *testing.T) {
	source := newFakeSource()
	source.panic = true
	engine, _ := newTestEngine(t, source)
	if err := engine.Subscribe(Resource{KindCalendar, "1234/calendars/home/"}.URI()); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if engine.Snapshot().Restarts >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := engine.Snapshot().Restarts; got < 1 {
		t.Fatalf("restarts = %d after a panic", got)
	}
	engine.Close()
}

func TestNewRequiresANotifierAndASource(t *testing.T) {
	if _, err := New(Options{Sources: map[Kind]Source{KindCalendar: newFakeSource()}}); err == nil {
		t.Fatal("New accepted a nil notifier")
	}
	if _, err := New(Options{Notifier: newRecorder()}); err == nil {
		t.Fatal("New accepted no source")
	}
}

func TestDefaultBackoffIsBounded(t *testing.T) {
	for attempt := 0; attempt < 12; attempt++ {
		wait := defaultBackoff(attempt)
		if wait <= 0 || wait > maxBackoff {
			t.Fatalf("defaultBackoff(%d) = %v", attempt, wait)
		}
	}
	if defaultBackoff(0) > defaultBackoff(8) {
		t.Fatal("defaultBackoff does not grow")
	}
}
