package livesmoke

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mail"
)

// The fakes below hold the state of a tiny account. They let the tests of this
// package drive the whole suite, so that the package's own coverage profile
// shows the suite body. A pre-existing resource of each kind proves that a run
// never touches what it did not create.

const (
	preCalendar = "pre-existing calendar"
	preCard     = "pre-existing-card"
	preMailbox  = "INBOX"
)

type fakeAccount struct {
	calendars map[string]string // path -> name
	events    map[string]string // uid -> calendar path
	cards     map[string]string // uid -> display name
	mailboxes map[string]bool

	deleted        []string
	createRefusal  error
	failDeleteCal  bool
	failGetEvent   bool
	failGetContact bool
	panicOnSearch  bool
}

func newFakeAccount() *fakeAccount {
	return &fakeAccount{
		calendars: map[string]string{"/cal/pre/": preCalendar},
		events:    map[string]string{},
		cards:     map[string]string{preCard: "Someone"},
		mailboxes: map[string]bool{preMailbox: true},
	}
}

func (a *fakeAccount) services() Services {
	return Services{Calendar: fakeCalendar{a}, Contacts: fakeContacts{a: a}, Mail: fakeMail{a: a}}
}

func (a *fakeAccount) state() string {
	var lines []string
	for path, name := range a.calendars {
		lines = append(lines, "cal "+path+" "+name)
	}
	for uid := range a.cards {
		lines = append(lines, "card "+uid)
	}
	for name := range a.mailboxes {
		lines = append(lines, "box "+name)
	}
	sort.Strings(lines) // map order is random: a stable text is needed to compare two states
	return strings.Join(lines, "\n") + "\n"
}

type fakeCalendar struct{ a *fakeAccount }

func (f fakeCalendar) ListCalendars(context.Context) ([]icloud.Calendar, error) {
	var out []icloud.Calendar
	for path, name := range f.a.calendars {
		out = append(out, icloud.Calendar{Path: path, Name: name})
	}
	return out, nil
}

func (f fakeCalendar) CreateCalendar(_ context.Context, nc *icloud.NewCalendar) (string, error) {
	if f.a.createRefusal != nil {
		return "", f.a.createRefusal
	}
	path := "/cal/" + nc.Name + "/"
	f.a.calendars[path] = nc.Name
	return path, nil
}

func (f fakeCalendar) CreateEvent(_ context.Context, path string, ne *icloud.NewEvent) (string, error) {
	f.a.events[ne.ClientUID] = path
	return ne.ClientUID, nil
}

func (f fakeCalendar) GetEvent(_ context.Context, _, uid string) (*icloud.EventDetail, error) {
	if f.a.failGetEvent {
		return nil, errors.New("synthetic")
	}
	detail := &icloud.EventDetail{}
	detail.Title = uid
	return detail, nil
}

func (f fakeCalendar) SearchEvents(context.Context, string, time.Time, time.Time, *icloud.SearchOptions) (icloud.SearchResult, error) {
	return icloud.SearchResult{Events: make([]icloud.Event, len(f.a.events))}, nil
}

func (f fakeCalendar) DeleteEvent(_ context.Context, _, uid string, _ *icloud.DeleteOptions) (icloud.DeleteResult, error) {
	delete(f.a.events, uid)
	return icloud.DeleteResult{}, nil
}

func (f fakeCalendar) DeleteCalendar(_ context.Context, path string, opts *icloud.DeleteCalendarOptions) (icloud.DeleteCalendarResult, error) {
	if f.a.failDeleteCal {
		return icloud.DeleteCalendarResult{}, errors.New("synthetic")
	}
	name, ok := f.a.calendars[path]
	if !ok {
		return icloud.DeleteCalendarResult{}, &icloud.Error{Code: icloud.CodeNotFound, Status: 404}
	}
	if name != opts.ConfirmName {
		return icloud.DeleteCalendarResult{}, errors.New("confirm name differs")
	}
	delete(f.a.calendars, path)
	f.a.deleted = append(f.a.deleted, name)
	return icloud.DeleteCalendarResult{}, nil
}

type fakeContacts struct {
	contacts.Service
	a *fakeAccount
}

func (f fakeContacts) ListAddressBooks(context.Context) ([]contacts.AddressBook, error) {
	return []contacts.AddressBook{{Identifier: "book-1"}}, nil
}

func (f fakeContacts) CreateContact(_ context.Context, in *contacts.CreateContactInput) (contacts.CreateResult, error) {
	if f.a.createRefusal != nil {
		return contacts.CreateResult{}, &contacts.Error{Code: contacts.CodeConflict, Status: 409}
	}
	f.a.cards[in.ClientUID] = in.DisplayName
	return contacts.CreateResult{UID: in.ClientUID, ETag: `"e1"`}, nil
}

func (f fakeContacts) GetContact(_ context.Context, _, uid string) (*contacts.Contact, error) {
	if f.a.failGetContact {
		return nil, errors.New("synthetic")
	}
	card := &contacts.Contact{}
	card.DisplayName = f.a.cards[uid]
	return card, nil
}

func (f fakeContacts) SearchContacts(_ context.Context, opts contacts.SearchOptions) (contacts.SearchResult, error) {
	var found []contacts.ContactSummary
	for uid, name := range f.a.cards {
		if strings.Contains(uid, opts.Query) {
			found = append(found, contacts.ContactSummary{DisplayName: name})
		}
	}
	return contacts.SearchResult{Contacts: found}, nil
}

func (f fakeContacts) DeleteContact(_ context.Context, in *contacts.DeleteContactInput) (contacts.DeleteResult, error) {
	if _, ok := f.a.cards[in.UID]; !ok {
		return contacts.DeleteResult{}, &contacts.Error{Code: contacts.CodeNotFound, Status: 404}
	}
	delete(f.a.cards, in.UID)
	f.a.deleted = append(f.a.deleted, in.UID)
	return contacts.DeleteResult{}, nil
}

type fakeMail struct {
	mail.Service
	a *fakeAccount
}

func (f fakeMail) CreateMailbox(_ context.Context, in mail.CreateMailboxInput) (mail.CreateMailboxResult, error) {
	if f.a.createRefusal != nil {
		return mail.CreateMailboxResult{}, &mail.Error{Code: mail.CodeConflict}
	}
	f.a.mailboxes[in.Name] = true
	return mail.CreateMailboxResult{Name: in.Name}, nil
}

func (f fakeMail) ListMailboxes(context.Context) (mail.ListMailboxesResult, error) {
	var out mail.ListMailboxesResult
	for name := range f.a.mailboxes {
		out.Mailboxes = append(out.Mailboxes, mail.Mailbox{Name: name})
	}
	return out, nil
}

func (f fakeMail) SearchMessages(_ context.Context, in mail.SearchInput) (mail.SearchResult, error) {
	if f.a.panicOnSearch {
		panic("synthetic")
	}
	if in.Mailbox == preMailbox {
		return mail.SearchResult{}, errors.New("the suite searched a mailbox it did not create")
	}
	return mail.SearchResult{UIDValidity: 7}, nil
}

func (f fakeMail) DeleteMailbox(_ context.Context, in mail.DeleteMailboxInput) (mail.DeleteMailboxResult, error) {
	if !f.a.mailboxes[in.Name] {
		return mail.DeleteMailboxResult{}, &mail.Error{Code: mail.CodeNotFound}
	}
	if in.Name == preMailbox || !strings.HasPrefix(in.Name, NamePrefix) {
		return mail.DeleteMailboxResult{}, errors.New("the suite deleted a mailbox it did not create")
	}
	delete(f.a.mailboxes, in.Name)
	f.a.deleted = append(f.a.deleted, in.Name)
	return mail.DeleteMailboxResult{Deleted: true}, nil
}

func TestRunPassesAndLeavesTheAccountAsItFoundIt(t *testing.T) {
	account := newFakeAccount()
	before := account.state()
	report := Run(context.Background(), account.services(), NewRunID())
	if report.Failed() != 0 {
		t.Fatalf("run failed:\n%s", report)
	}
	if after := account.state(); after != before {
		t.Fatalf("state changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	for _, name := range account.deleted {
		if !strings.HasPrefix(name, NamePrefix) {
			t.Fatalf("deleted %q, which is not a test resource", name)
		}
	}
	if report.Steps() < 15 || !strings.Contains(report.String(), "0 failures") {
		t.Fatalf("report:\n%s", report)
	}
}

func TestRunCleansUpAfterFailedSteps(t *testing.T) {
	account := newFakeAccount()
	before := account.state()
	account.failGetEvent, account.failGetContact = true, true
	report := Run(context.Background(), account.services(), NewRunID())
	text := report.String()
	for _, want := range []string{"FAIL calendar event read", "FAIL contacts card read"} {
		if !strings.Contains(text, want) {
			t.Fatalf("report lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "LEFTOVER") || account.state() != before {
		t.Fatalf("a failed run left state behind:\n%s\n%s", text, account.state())
	}
}

func TestRunCleansUpAfterAPanic(t *testing.T) {
	account := newFakeAccount()
	before := account.state()
	account.panicOnSearch = true
	report := Run(context.Background(), account.services(), NewRunID())
	if !strings.Contains(report.String(), "FAIL suite panic") || account.state() != before {
		t.Fatalf("panic not cleaned:\n%s\n%s", report, account.state())
	}
}

func TestRunReportsALeftoverWhenTheCleanupFails(t *testing.T) {
	account := newFakeAccount()
	account.failDeleteCal = true
	report := Run(context.Background(), account.services(), "icloud-mcp-test-0badc0de")
	if !strings.Contains(report.String(), "LEFTOVER calendar icloud-mcp-test-0badc0de") || report.Failed() == 0 {
		t.Fatalf("no leftover line:\n%s", report)
	}
}

// A create that the server refuses with a conflict did not create anything. The
// cleanup must not delete the resource that holds that name.
func TestRunDoesNotCleanUpAResourceThatItDidNotCreate(t *testing.T) {
	account := newFakeAccount()
	id := "icloud-mcp-test-c0ffee00"
	account.calendars["/cal/"+id+"/"] = id
	account.cards[id] = id
	account.mailboxes[id] = true
	account.createRefusal = &icloud.Error{Code: icloud.CodeConflict, Status: 409}
	before := account.state()
	report := Run(context.Background(), account.services(), id)
	if got := account.state(); got != before || len(account.deleted) != 0 {
		t.Fatalf("the run deleted a resource that it did not create: %v\n%s", account.deleted, got)
	}
	if report.Failed() != 3 {
		t.Fatalf("want 3 failed creates:\n%s", report)
	}
}

func TestRunFindsAnAmbiguouslyCreatedCalendarByItsName(t *testing.T) {
	account := newFakeAccount()
	id := "icloud-mcp-test-0dd0dd00"
	services := account.services()
	services.Calendar = lostCreate{fakeCalendar: fakeCalendar{account}}
	Run(context.Background(), services, id)
	for path, name := range account.calendars {
		if name == id {
			t.Fatalf("calendar %s survived", path)
		}
	}
	if _, ok := account.calendars["/cal/pre/"]; !ok {
		t.Fatal("the pre-existing calendar is gone")
	}
}

// lostCreate creates the calendar and then loses the answer.
type lostCreate struct{ fakeCalendar }

func (l lostCreate) CreateCalendar(ctx context.Context, nc *icloud.NewCalendar) (string, error) {
	_, _ = l.fakeCalendar.CreateCalendar(ctx, nc)
	return "", context.DeadlineExceeded
}

// A create can apply on the server and lose its answer (a timeout, a cut
// connection). The cleanup must then delete the card and the mailbox, as it
// does for the calendar. These tests fail when a cleanup is skipped after a
// create error that is not a conflict.
type lostCard struct{ fakeContacts }

func (l lostCard) CreateContact(ctx context.Context, in *contacts.CreateContactInput) (contacts.CreateResult, error) {
	_, _ = l.fakeContacts.CreateContact(ctx, in)
	return contacts.CreateResult{}, context.DeadlineExceeded
}

type lostMailbox struct{ fakeMail }

func (l lostMailbox) CreateMailbox(ctx context.Context, in mail.CreateMailboxInput) (mail.CreateMailboxResult, error) {
	_, _ = l.fakeMail.CreateMailbox(ctx, in)
	return mail.CreateMailboxResult{}, context.DeadlineExceeded
}

func TestRunDeletesACardWhoseCreateAnswerWasLost(t *testing.T) {
	account := newFakeAccount()
	before := account.state()
	id := "icloud-mcp-test-0dd0dd01"
	services := account.services()
	services.Contacts = lostCard{fakeContacts{a: account}}
	report := Run(context.Background(), services, id)
	if _, ok := account.cards[id]; ok {
		t.Fatalf("card %s survived a create with an unknown outcome:\n%s", id, report)
	}
	if !strings.Contains(report.String(), "PASS cleanup contact card "+id) {
		t.Fatalf("the cleanup of the card is not reported:\n%s", report)
	}
	if got := account.state(); got != before {
		t.Fatalf("the run changed the account:\n%s", got)
	}
}

func TestRunDeletesAMailboxWhoseCreateAnswerWasLost(t *testing.T) {
	account := newFakeAccount()
	before := account.state()
	id := "icloud-mcp-test-0dd0dd02"
	services := account.services()
	services.Mail = lostMailbox{fakeMail{a: account}}
	report := Run(context.Background(), services, id)
	if account.mailboxes[id] {
		t.Fatalf("mailbox %s survived a create with an unknown outcome:\n%s", id, report)
	}
	if !strings.Contains(report.String(), "PASS cleanup mailbox "+id) {
		t.Fatalf("the cleanup of the mailbox is not reported:\n%s", report)
	}
	if got := account.state(); got != before {
		t.Fatalf("the run changed the account:\n%s", got)
	}
}

func TestRunWithoutClientsFailsEveryDomain(t *testing.T) {
	report := Run(context.Background(), Services{}, NewRunID())
	text := report.String()
	for _, want := range []string{"FAIL calendar client present", "FAIL contacts client present", "FAIL mail client present"} {
		if !strings.Contains(text, want) {
			t.Fatalf("report lacks %q:\n%s", want, text)
		}
	}
}

func TestClassifyUsesAClosedVocabulary(t *testing.T) {
	cases := map[string]error{
		"calendar code=not_found http=404": &icloud.Error{Code: icloud.CodeNotFound, Status: 404, Message: "sentinel-path"},
		"contacts code=conflict http=409":  &contacts.Error{Code: contacts.CodeConflict, Status: 409, Message: "sentinel-path"},
		"mail code=not_found":              &mail.Error{Code: mail.CodeNotFound},
		"timeout":                          context.DeadlineExceeded,
		"canceled":                         context.Canceled,
		"error":                            errors.New("sentinel-path"),
		"":                                 nil,
	}
	for want, err := range cases {
		if got := classify(err); got != want {
			t.Errorf("classify(%v) = %q, want %q", err, got, want)
		}
	}
}
