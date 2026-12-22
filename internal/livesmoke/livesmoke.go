// Package livesmoke is the opt-in smoke suite for a real iCloud account. It
// runs only on a developer machine. It never runs in CI, and no iCloud
// credential belongs in the repository or in its secrets.
//
// The suite works only on resources that it creates and names
// icloud-mcp-test-<8 hex>. It deletes each one by that exact name, also after
// a failure. Its report holds step names, pass or fail, and error codes. It
// never holds a name, an address, an identifier, a subject, or a body from the
// account.
package livesmoke

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mail"
)

// OptInVariable must hold OptInValue for the suite to run.
const (
	OptInVariable = "ICLOUD_MCP_LIVE_SMOKE"
	OptInValue    = "1"
)

// NamePrefix starts the name of every resource that the suite creates.
const NamePrefix = "icloud-mcp-test-"

const (
	credentialSourceVariable = "ICLOUD_MCP_CREDENTIAL_SOURCE" //nolint:gosec // G101: a variable name, not a credential value.
	accountVariable          = "ICLOUD_EMAIL"
	mailAddressVariable      = "ICLOUD_MAIL_ADDRESS"
	cleanupTimeout           = 90 * time.Second
)

// smokePermissions is the fixed capability list of the suite. It holds no
// send, no message change, and no other domain.
const smokePermissions = "calendar.read,calendar.write,calendar.delete,calendar.collections,calendar.collections.delete," +
	"contacts.read,contacts.write,contacts.delete,mail.read,mail.mailboxes.write,mail.mailboxes.delete"

// Preflight refuses a run that is not an explicit local run. Its errors name a
// variable and never a value.
func Preflight(lookup func(string) string) error {
	if lookup(OptInVariable) != OptInValue {
		return fmt.Errorf("live smoke suite not started: set %s=%s to opt in", OptInVariable, OptInValue)
	}
	for _, name := range []string{"CI", "GITHUB_ACTIONS"} {
		if lookup(name) != "" {
			return fmt.Errorf("live smoke suite refused: %s is set; the suite runs only on a local machine and never in CI", name)
		}
	}
	if strings.TrimSpace(lookup(accountVariable)) == "" {
		return fmt.Errorf("live smoke suite not started: %s is not set", accountVariable)
	}
	for _, name := range []string{"ICLOUD_PASSWORD", "ICLOUD_MAIL_PASSWORD"} {
		if lookup(name) != "" {
			return fmt.Errorf("live smoke suite refused: %s is set; unset it and store the credential with ICLOUD_MCP_CREDENTIAL_SOURCE", name)
		}
	}
	if strings.TrimSpace(lookup(credentialSourceVariable)) == "" {
		return fmt.Errorf("live smoke suite not started: %s is not set; use keychain, secret-service, or file:<absolute path outside the repository>", credentialSourceVariable)
	}
	return nil
}

// ConfigLookup returns the environment that the suite gives to config.LoadFrom.
// It copies only the account and the credential source. It fixes the
// permissions, so another variable cannot widen the run.
func ConfigLookup(lookup func(string) string) (func(string) string, error) {
	if err := Preflight(lookup); err != nil {
		return nil, err
	}
	account := lookup(accountVariable)
	mailAddress := lookup(mailAddressVariable)
	if strings.TrimSpace(mailAddress) == "" {
		mailAddress = account
	}
	fixed := map[string]string{
		accountVariable:              account,
		mailAddressVariable:          mailAddress,
		credentialSourceVariable:     lookup(credentialSourceVariable),
		"ICLOUD_MCP_PERMISSIONS":     smokePermissions,
		"ICLOUD_MCP_ENABLE_CONTACTS": "true",
		"ICLOUD_MCP_ENABLE_MAIL":     "true",
		"ICLOUD_MCP_READ_ONLY":       "false",
	}
	return func(name string) string { return fixed[name] }, nil
}

// NewRunID returns a fresh test resource name.
func NewRunID() string {
	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("livesmoke: no randomness: " + err.Error())
	}
	return NamePrefix + hex.EncodeToString(raw[:])
}

// Calendar is the part of the Calendar client that the suite uses.
type Calendar interface {
	ListCalendars(ctx context.Context) ([]icloud.Calendar, error)
	CreateCalendar(ctx context.Context, nc *icloud.NewCalendar) (string, error)
	CreateEvent(ctx context.Context, calendarPath string, ne *icloud.NewEvent) (string, error)
	GetEvent(ctx context.Context, calendarPath, uid string) (*icloud.EventDetail, error)
	SearchEvents(ctx context.Context, calendarPath string, start, end time.Time, opts *icloud.SearchOptions) (icloud.SearchResult, error)
	DeleteEvent(ctx context.Context, calendarPath, uid string, opts *icloud.DeleteOptions) (icloud.DeleteResult, error)
	DeleteCalendar(ctx context.Context, path string, opts *icloud.DeleteCalendarOptions) (icloud.DeleteCalendarResult, error)
}

// Services are the three domain clients. A nil client skips its domain with a
// failure, so a missing domain cannot pass silently.
type Services struct {
	Calendar Calendar
	Contacts contacts.Service
	Mail     mail.Service
}

// Report is the only output of a run.
type Report struct {
	RunID     string
	steps     []step
	leftovers []string
}

type step struct {
	name  string
	ok    bool
	class string
}

func (r *Report) record(name string, err error) bool {
	r.steps = append(r.steps, step{name: name, ok: err == nil, class: classify(err)})
	return err == nil
}

// Failed counts failed steps and resources that the cleanup did not remove.
func (r *Report) Failed() int {
	count := len(r.leftovers)
	for _, s := range r.steps {
		if !s.ok {
			count++
		}
	}
	return count
}

// Steps returns the number of recorded steps.
func (r *Report) Steps() int { return len(r.steps) }

// String renders the report. It never includes an error message.
func (r *Report) String() string {
	var b strings.Builder
	if r.RunID != "" {
		fmt.Fprintf(&b, "run %s\n", r.RunID)
	}
	for _, s := range r.steps {
		if s.ok {
			fmt.Fprintf(&b, "PASS %s\n", s.name)
		} else {
			fmt.Fprintf(&b, "FAIL %s (%s)\n", s.name, s.class)
		}
	}
	for _, left := range r.leftovers {
		fmt.Fprintf(&b, "LEFTOVER %s\n", left)
	}
	fmt.Fprintf(&b, "%d steps, %d failures\n", len(r.steps), r.Failed())
	return b.String()
}

// classify maps an error to a closed vocabulary: the domain, the stable error
// code, and the HTTP status. The error text stays out because it can carry a
// path or an identifier.
func classify(err error) string {
	if err == nil {
		return ""
	}
	var calendarErr *icloud.Error
	var contactsErr *contacts.Error
	var mailErr *mail.Error
	switch {
	case errors.As(err, &calendarErr):
		return withStatus("calendar code="+string(calendarErr.Code), calendarErr.Status)
	case errors.As(err, &contactsErr):
		return withStatus("contacts code="+string(contactsErr.Code), contactsErr.Status)
	case errors.As(err, &mailErr):
		return "mail code=" + string(mailErr.Code)
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "error"
	}
}

func withStatus(text string, status int) string {
	if status == 0 {
		return text
	}
	return fmt.Sprintf("%s http=%d", text, status)
}

// refused reports that the server answered a create with a conflict. The
// resource then exists under that name and the run did not create it, so the
// cleanup must leave it alone.
func refused(err error) bool {
	var calendarErr *icloud.Error
	var contactsErr *contacts.Error
	var mailErr *mail.Error
	switch {
	case errors.As(err, &calendarErr):
		return calendarErr.Code == icloud.CodeConflict
	case errors.As(err, &contactsErr):
		return contactsErr.Code == contacts.CodeConflict
	case errors.As(err, &mailErr):
		return mailErr.Code == mail.CodeConflict
	}
	return false
}

func isGone(err error) bool {
	var calendarErr *icloud.Error
	var contactsErr *contacts.Error
	var mailErr *mail.Error
	switch {
	case errors.As(err, &calendarErr):
		return calendarErr.Code == icloud.CodeNotFound
	case errors.As(err, &contactsErr):
		return contactsErr.Code == contacts.CodeNotFound
	case errors.As(err, &mailErr):
		return mailErr.Code == mail.CodeNotFound
	}
	return false
}

type cleanup struct {
	label string
	done  bool
	run   func(ctx context.Context) error
}

type runner struct {
	report   *Report
	cleanups []*cleanup
}

// register queues a cleanup before its resource exists, so that an ambiguous
// create (a timeout, a signal, a lost answer) is still cleaned. The cleanup
// deletes by the exact name of the run. A create that the server refused with
// a conflict cancels its cleanup: that resource is not ours.
func (r *runner) register(label string, run func(ctx context.Context) error) *cleanup {
	c := &cleanup{label: label, run: run}
	r.cleanups = append(r.cleanups, c)
	return c
}

// finish runs every cleanup that is still open, last in first out, on a fresh
// context. A cleanup that fails is a leftover in the report.
func (r *runner) finish(parent context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), cleanupTimeout)
	defer cancel()
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		c := r.cleanups[i]
		if c.done {
			continue
		}
		err := c.run(ctx)
		if err != nil && !isGone(err) {
			r.report.record("cleanup "+c.label, err)
			r.report.leftovers = append(r.report.leftovers, c.label)
			continue
		}
		c.done = true
		r.report.record("cleanup "+c.label, nil)
	}
}

// Run executes the suite. It returns after the cleanup, also when a step
// failed or panicked.
func Run(ctx context.Context, services Services, runID string) (report *Report) {
	report = &Report{RunID: runID}
	r := &runner{report: report}
	defer func() {
		if recovered := recover(); recovered != nil {
			report.record("suite panic", errors.New("panic"))
		}
		r.finish(ctx)
	}()
	r.calendar(ctx, services.Calendar, runID)
	r.contacts(ctx, services.Contacts, runID)
	r.mail(ctx, services.Mail, runID)
	return report
}

func (r *runner) calendar(ctx context.Context, api Calendar, name string) {
	if api == nil {
		r.report.record("calendar client present", errors.New("missing"))
		return
	}
	// The calendar is the test resource. Every event lives inside it.
	var path string
	calendarCleanup := r.register("calendar "+name, func(ctx context.Context) error {
		target := path
		if target == "" {
			list, err := api.ListCalendars(ctx)
			if err != nil {
				return err
			}
			for _, candidate := range list {
				if candidate.Name == name {
					target = candidate.Path
				}
			}
			if target == "" {
				return nil
			}
		}
		_, err := api.DeleteCalendar(ctx, target, &icloud.DeleteCalendarOptions{ConfirmName: name, DeleteEvents: true})
		return err
	})
	var err error
	path, err = api.CreateCalendar(ctx, &icloud.NewCalendar{Name: name})
	if !r.report.record("calendar create", err) {
		calendarCleanup.done = refused(err)
		return
	}
	list, err := api.ListCalendars(ctx)
	found := false
	for _, candidate := range list {
		found = found || candidate.Path == path && candidate.Name == name
	}
	if err == nil && !found {
		err = errors.New("created calendar is not listed")
	}
	r.report.record("calendar list shows the test calendar", err)

	start := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Hour)
	uid, err := api.CreateEvent(ctx, path, &icloud.NewEvent{Title: name, StartTime: start, EndTime: start.Add(30 * time.Minute), ClientUID: name})
	if !r.report.record("calendar event create", err) {
		return
	}
	// The calendar cleanup deletes the calendar with its events, so the event
	// needs no cleanup of its own.
	detail, err := api.GetEvent(ctx, path, uid)
	if err == nil && detail.Title != name {
		err = errors.New("event title differs")
	}
	r.report.record("calendar event read", err)
	result, err := api.SearchEvents(ctx, path, start.Add(-time.Hour), start.Add(time.Hour), &icloud.SearchOptions{})
	if err == nil && len(result.Events) != 1 {
		err = errors.New("search did not return exactly one event")
	}
	r.report.record("calendar event search", err)
	r.report.record("calendar event delete", func() error {
		_, err := api.DeleteEvent(ctx, path, uid, &icloud.DeleteOptions{})
		return err
	}())
	if r.report.record("calendar delete", func() error {
		_, err := api.DeleteCalendar(ctx, path, &icloud.DeleteCalendarOptions{ConfirmName: name})
		return err
	}()) {
		calendarCleanup.done = true
	}
}

func (r *runner) contacts(ctx context.Context, api contacts.Service, name string) {
	if api == nil {
		r.report.record("contacts client present", errors.New("missing"))
		return
	}
	books, err := api.ListAddressBooks(ctx)
	if err == nil && len(books) == 0 {
		err = errors.New("no address book")
	}
	if !r.report.record("contacts address book list", err) {
		return
	}
	// Contact cards have no collection of their own. The card lives in the
	// first address book, and its UID is the test name, so the cleanup
	// deletes exactly this card.
	book := books[0].Identifier
	etag := ""
	cardCleanup := r.register("contact card "+name, func(ctx context.Context) error {
		_, err := api.DeleteContact(ctx, &contacts.DeleteContactInput{AddressBook: book, UID: name, ETag: etag})
		return err
	})
	created, err := api.CreateContact(ctx, &contacts.CreateContactInput{AddressBook: book, DisplayName: name, ClientUID: name})
	if !r.report.record("contacts card create", err) {
		cardCleanup.done = refused(err)
		return
	}
	etag = created.ETag
	card, err := api.GetContact(ctx, book, name)
	if err == nil && card.DisplayName != name {
		err = errors.New("card name differs")
	}
	r.report.record("contacts card read", err)
	found, err := api.SearchContacts(ctx, contacts.SearchOptions{AddressBook: book, Query: name, Limit: 5})
	if err == nil && len(found.Contacts) != 1 {
		err = errors.New("search did not return exactly one card")
	}
	r.report.record("contacts card search", err)
	if r.report.record("contacts card delete", func() error {
		_, err := api.DeleteContact(ctx, &contacts.DeleteContactInput{AddressBook: book, UID: name, ETag: etag})
		return err
	}()) {
		cardCleanup.done = true
	}
}

// mail proves the read path without a message from the account. It creates an
// empty mailbox with a test name, lists the mailboxes and keeps only whether
// the test mailbox is there, and runs a search inside the test mailbox. It
// never fetches a message, and it never reads a mailbox that it did not create.
func (r *runner) mail(ctx context.Context, api mail.Service, name string) {
	if api == nil {
		r.report.record("mail client present", errors.New("missing"))
		return
	}
	mailboxCleanup := r.register("mailbox "+name, func(ctx context.Context) error {
		_, err := api.DeleteMailbox(ctx, mail.DeleteMailboxInput{Name: name, ConfirmName: name})
		return err
	})
	_, err := api.CreateMailbox(ctx, mail.CreateMailboxInput{Name: name})
	if !r.report.record("mail test mailbox create", err) {
		mailboxCleanup.done = refused(err)
		return
	}
	list, err := api.ListMailboxes(ctx)
	found := false
	for _, box := range list.Mailboxes {
		found = found || box.Name == name
	}
	if err == nil && !found {
		err = errors.New("created mailbox is not listed")
	}
	r.report.record("mail list shows the test mailbox", err)
	search, err := api.SearchMessages(ctx, mail.SearchInput{Mailbox: name, Limit: 1})
	if err == nil && search.UIDValidity == 0 {
		err = errors.New("no UIDVALIDITY")
	}
	r.report.record("mail search in the test mailbox", err)
	if r.report.record("mail test mailbox delete", func() error {
		_, err := api.DeleteMailbox(ctx, mail.DeleteMailboxInput{Name: name, ConfirmName: name})
		return err
	}()) {
		mailboxCleanup.done = true
	}
}
