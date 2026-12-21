package mcptools

import (
	"context"
	"errors"
	"net"
	"sort"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/livesmoke"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
)

// The live smoke suite runs here against the in-process fake servers. No
// socket opens and no credential exists.

const smokeAccount = "smoke-account@icloud.com"

func smokeServices(t *testing.T) (livesmoke.Services, *contractDAVBackend, *contractDAVBackend, *contractMailBackend) {
	t.Helper()
	cal, card, mailBackend := newContractDAV(false), newContractDAV(true), &contractMailBackend{}
	mailService, err := maildomain.NewService(maildomain.Config{
		Address: smokeAccount, Password: "synthetic-contract-secret",
		EnableMailboxWrite: true, EnableMailboxDelete: true,
	}, func(context.Context) (net.Conn, error) {
		local, remote := net.Pipe()
		go func() { mailBackend.finish(mailBackend.serveIMAP(remote)) }()
		return local, nil
	}, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	return livesmoke.Services{
		Calendar: icloud.NewClient(cal, "https://caldav.icloud.com", func(h string) bool { return h == "caldav.icloud.com" }),
		Contacts: contacts.NewClient(card, "https://contacts.icloud.com", func(h string) bool { return h == "contacts.icloud.com" }),
		Mail:     mailService,
	}, cal, card, mailBackend
}

func smokeKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// smokeState is what the fakes hold. A run must leave it as it found it.
func smokeState(cal, card *contractDAVBackend, mailBackend *contractMailBackend) string {
	cal.mu.Lock()
	defer cal.mu.Unlock()
	card.mu.Lock()
	defer card.mu.Unlock()
	mailBackend.mu.Lock()
	defer mailBackend.mu.Unlock()
	parts := []string{"calendar objects: " + strings.Join(smokeKeys(cal.objects), ","), "calendar collections: " + strings.Join(smokeKeys(cal.collections), ","),
		"card objects: " + strings.Join(smokeKeys(card.objects), ","), "mailboxes: " + strings.Join(mailBackend.created, ",")}
	return strings.Join(parts, "\n")
}

func TestLiveSmokePassesAndRemovesWhatItCreated(t *testing.T) {
	services, cal, card, mailBackend := smokeServices(t)
	before := smokeState(cal, card, mailBackend)
	id := livesmoke.NewRunID()
	report := livesmoke.Run(context.Background(), services, id)
	text := report.String()
	if report.Failed() != 0 {
		t.Fatalf("run failed:\n%s", text)
	}
	for _, want := range []string{"calendar event create", "calendar event read", "contacts card create", "contacts card read", "mail test mailbox create", "mail search in the test mailbox"} {
		if !strings.Contains(text, "PASS "+want) {
			t.Fatalf("report lacks %q:\n%s", want, text)
		}
	}
	if after := smokeState(cal, card, mailBackend); after != before {
		t.Fatalf("the run left state behind:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	// The suite touches only its own names, and the fakes saw no other write.
	for _, backend := range []*contractDAVBackend{cal, card} {
		for _, request := range backend.snapshot()["requests"].([]contractDAVRequest) {
			switch request.Method {
			case "PUT", "DELETE", "MKCALENDAR":
				if strings.Contains(request.Path, "opaque") || strings.Contains(request.Path, "event.ics") {
					t.Fatalf("%s touched a pre-existing resource", request.Method)
				}
			}
		}
	}
	for _, line := range mailBackend.snapshot()["commands"].([]string) {
		upper := strings.ToUpper(line)
		if strings.Contains(upper, "FETCH") && strings.Contains(upper, "BODY") {
			t.Fatalf("mail read fetched a body: %s", line)
		}
	}
}

func TestLiveSmokeReportCarriesNoAccountValue(t *testing.T) {
	services, _, _, _ := smokeServices(t)
	report := livesmoke.Run(context.Background(), services, livesmoke.NewRunID())
	for _, forbidden := range []string{smokeAccount, "Synthetic", "reply@example.invalid", "+331234", "Original notes", "synthetic-contract-secret"} {
		if strings.Contains(report.String(), forbidden) {
			t.Fatalf("report carries %q:\n%s", forbidden, report)
		}
	}
}

type failingContacts struct {
	contacts.Service
	failRead bool
}

func (f failingContacts) GetContact(ctx context.Context, book, uid string) (*contacts.Contact, error) {
	if f.failRead {
		return nil, errors.New("synthetic read failure for smoke-account@icloud.com")
	}
	return f.Service.GetContact(ctx, book, uid)
}

type failingCalendar struct {
	livesmoke.Calendar
}

func (f failingCalendar) GetEvent(context.Context, string, string) (*icloud.EventDetail, error) {
	return nil, errors.New("synthetic read failure")
}

func (f failingCalendar) DeleteEvent(context.Context, string, string, *icloud.DeleteOptions) (icloud.DeleteResult, error) {
	return icloud.DeleteResult{}, errors.New("synthetic delete failure")
}

func TestLiveSmokeCleansUpAfterAFailure(t *testing.T) {
	services, cal, card, mailBackend := smokeServices(t)
	before := smokeState(cal, card, mailBackend)
	services.Contacts = failingContacts{Service: services.Contacts, failRead: true}
	services.Calendar = failingCalendar{Calendar: services.Calendar}
	report := livesmoke.Run(context.Background(), services, livesmoke.NewRunID())
	text := report.String()
	if report.Failed() == 0 || !strings.Contains(text, "FAIL contacts card read") || !strings.Contains(text, "FAIL calendar event read") {
		t.Fatalf("the failures are not reported:\n%s", text)
	}
	if strings.Contains(text, "smoke-account") || strings.Contains(text, "synthetic read failure") {
		t.Fatalf("report echoes an error message:\n%s", text)
	}
	if after := smokeState(cal, card, mailBackend); after != before {
		t.Fatalf("a failed run left state behind:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if strings.Contains(text, "LEFTOVER") {
		t.Fatalf("cleanup reported a leftover:\n%s", text)
	}
}

func TestLiveSmokeReportsALeftoverWhenCleanupFails(t *testing.T) {
	services, cal, _, _ := smokeServices(t)
	services.Calendar = unremovableCalendar{Calendar: services.Calendar}
	report := livesmoke.Run(context.Background(), services, "icloud-mcp-test-0badc0de")
	if !strings.Contains(report.String(), "LEFTOVER calendar icloud-mcp-test-0badc0de") {
		t.Fatalf("no leftover line:\n%s", report)
	}
	cal.mu.Lock()
	defer cal.mu.Unlock()
	if _, ok := cal.collections[contractCalendar]; !ok {
		t.Fatal("the pre-existing calendar is gone")
	}
}

type unremovableCalendar struct{ livesmoke.Calendar }

func (unremovableCalendar) DeleteCalendar(context.Context, string, *icloud.DeleteCalendarOptions) (icloud.DeleteCalendarResult, error) {
	return icloud.DeleteCalendarResult{}, errors.New("synthetic refusal")
}
