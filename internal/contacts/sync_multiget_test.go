package contacts

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"golang.org/x/time/rate"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

// multigetMode selects how the fixture answers an addressbook-multiget.
type multigetMode string

const (
	multigetServes     multigetMode = "serves"
	multigetRefuses    multigetMode = "refuses"
	multigetNotAllowed multigetMode = "not-allowed"
	multigetOmitsHalf  multigetMode = "omits-half"
	multigetNoData     multigetMode = "no-data"
	multigetGone       multigetMode = "gone"
	multigetExtraHref  multigetMode = "extra-href"
	multigetOutside    multigetMode = "outside"
	multigetDuplicate  multigetMode = "duplicate"
	multigetHuge       multigetMode = "huge"
	multigetRedirect   multigetMode = "redirect"
	multigetBadETag    multigetMode = "bad-etag"
	multigetUnauth     multigetMode = "unauthorized"
	multigetThrottled  multigetMode = "throttled"
)

// multigetFixture serves an address book whose sync report names count cards
// without address-data. It answers a multiget as the mode says, and it counts
// every REPORT and GET so a test can state how many requests a read cost.
type multigetFixture struct {
	base *syncFixture
	mode multigetMode

	mu       sync.Mutex
	records  []requestRecord
	cards    map[string]string
	hrefs    []string
	multiget []string
}

func newMultigetFixture(count int, mode multigetMode) *multigetFixture {
	f := &multigetFixture{base: newSyncFixture(), mode: mode, cards: map[string]string{}}
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("c%02d.vcf", i)
		f.hrefs = append(f.hrefs, "/home/book/"+name)
		f.cards["/home/book/"+name] = v3Card(fmt.Sprintf("uid-%02d", i), fmt.Sprintf("Card %02d", i))
	}
	return f
}

func (f *multigetFixture) syncReport() string {
	rows := make([]string, 0, len(f.hrefs))
	for i, href := range f.hrefs {
		rows = append(rows, fmt.Sprintf(`<D:response><D:href>%s</D:href><D:propstat><D:prop><D:getetag>"s%02d"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, href, i))
	}
	return syncReportXML("srv-next", rows...)
}

func multigetRow(href, etag, data string) string {
	card := ""
	if data != "" {
		card = `<C:address-data>` + xmlEscape(data) + `</C:address-data>`
	}
	return `<D:response><D:href>` + href + `</D:href><D:propstat><D:prop><D:getetag>` + etag + `</D:getetag>` + card +
		`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
}

var multigetHrefPattern = regexp.MustCompile(`<D:href>([^<]*)</D:href>`)

func (f *multigetFixture) Do(req *http.Request) (*http.Response, error) {
	if req.Method != "REPORT" && req.Method != http.MethodGet {
		return f.base.Do(req)
	}
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, requestRecord{
		method: req.Method, path: req.URL.Path, requestURI: req.URL.RequestURI(),
		header: req.Header.Clone(), body: string(body),
	})
	if req.Method == http.MethodGet {
		card, ok := f.cards[req.URL.Path]
		if !ok {
			return httpResponse(req, http.StatusNotFound, "", nil), nil
		}
		return httpResponse(req, http.StatusOK, card, map[string]string{"Content-Type": "text/vcard", "ETag": `"g1"`}), nil
	}
	if !strings.Contains(string(body), "addressbook-multiget") {
		return httpResponse(req, http.StatusMultiStatus, f.syncReport(), nil), nil
	}
	var requested []string
	for _, match := range multigetHrefPattern.FindAllStringSubmatch(string(body), -1) {
		requested = append(requested, match[1])
	}
	f.multiget = append(f.multiget, requested...)
	rows := make([]string, 0, len(requested))
	for i, href := range requested {
		rows = append(rows, multigetRow(href, fmt.Sprintf(`"m%02d"`, i), f.cards[href]))
	}
	multi := func(rows ...string) string {
		return syncReportXML("", rows...)
	}
	switch f.mode {
	case multigetRefuses:
		return httpResponse(req, http.StatusForbidden, "", nil), nil
	case multigetNotAllowed:
		return httpResponse(req, http.StatusNotImplemented, "", nil), nil
	case multigetUnauth:
		return httpResponse(req, http.StatusUnauthorized, "", nil), nil
	case multigetThrottled:
		return httpResponse(req, http.StatusTooManyRequests, "", nil), nil
	case multigetOmitsHalf:
		return httpResponse(req, http.StatusMultiStatus, multi(rows[:len(rows)/2]...), nil), nil
	case multigetNoData:
		for i, href := range requested {
			rows[i] = multigetRow(href, `"m"`, "")
		}
	case multigetGone:
		rows[0] = `<D:response><D:href>` + requested[0] + `</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>`
	case multigetExtraHref:
		rows = append(rows, multigetRow("/home/book/not-requested.vcf", `"x"`, v3Card("uid-x", "Not Requested")))
	case multigetOutside:
		rows = append(rows, multigetRow("/home/other/c00.vcf", `"x"`, v3Card("uid-x", "Outside")))
	case multigetDuplicate:
		rows = append(rows, rows[0])
	case multigetBadETag:
		rows[0] = multigetRow(requested[0], `W/"weak"`, f.cards[requested[0]])
	case multigetHuge:
		return httpResponse(req, http.StatusMultiStatus, strings.Repeat(" ", maxReportBytes+1), nil), nil
	case multigetRedirect:
		return httpResponse(req, http.StatusFound, "", map[string]string{"Location": "https://contacts.icloud.com/elsewhere/"}), nil
	}
	return httpResponse(req, http.StatusMultiStatus, multi(rows...), nil), nil
}

func (f *multigetFixture) count(method, contains string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, record := range f.records {
		if record.method == method && strings.Contains(record.body, contains) {
			n++
		}
	}
	return n
}

func (f *multigetFixture) read(t *testing.T) (ContactChanges, error) {
	t.Helper()
	client := NewClient(f, "https://contacts.icloud.com/", allowContactsHost)
	client.readLimit = rate.NewLimiter(rate.Inf, 1)
	book := discoveredBook(t, client)
	sealed, err := synctoken.Seal(book.Identifier, "srv-token-1")
	if err != nil {
		t.Fatal(err)
	}
	return client.GetContactChanges(context.Background(), &GetContactChangesInput{AddressBook: book.Identifier, SyncToken: sealed})
}

func (f *multigetFixture) mustRead(t *testing.T) ContactChanges {
	t.Helper()
	changes, err := f.read(t)
	if err != nil {
		t.Fatalf("GetContactChanges() error = %v", err)
	}
	return changes
}

func requireResolved(t *testing.T, changes ContactChanges, count int) {
	t.Helper()
	if len(changes.Changes) != count {
		t.Fatalf("change count = %d, want %d", len(changes.Changes), count)
	}
	for i, change := range changes.Changes {
		wantUID := fmt.Sprintf("uid-%02d", i)
		if change.UID != wantUID || change.DisplayName != fmt.Sprintf("Card %02d", i) || change.Deleted || change.Undecodable {
			t.Fatalf("change %d = %#v, want uid %s resolved", i, change, wantUID)
		}
	}
}

func TestContactChangesResolveTwentyFiveCardsWithOneMultiget(t *testing.T) {
	f := newMultigetFixture(25, multigetServes)
	changes := f.mustRead(t)
	requireResolved(t, changes, 25)
	if changes.Unresolved != 0 {
		t.Fatalf("unresolved = %d, want 0", changes.Unresolved)
	}
	if got := f.count("REPORT", "addressbook-multiget"); got != 1 {
		t.Fatalf("multiget REPORT count = %d, want 1", got)
	}
	if got := f.count("GET", ""); got != 0 {
		t.Fatalf("GET count = %d, want 0", got)
	}
	if len(f.multiget) != 25 {
		t.Fatalf("multiget named %d hrefs, want 25", len(f.multiget))
	}
	var report requestRecord
	for _, record := range f.records {
		if strings.Contains(record.body, "addressbook-multiget") {
			report = record
		}
	}
	for _, want := range []string{"<C:address-data/>", "<D:getetag/>"} {
		if !strings.Contains(report.body, want) {
			t.Fatalf("multiget body lacks %s", want)
		}
	}
	if report.path != "/home/book/" {
		t.Fatalf("multiget path = %q, want the address book", report.path)
	}
	if got := report.header.Get("Content-Type"); !strings.Contains(got, "application/xml") {
		t.Fatalf("Content-Type = %q", got)
	}
	if changes.Changes[0].ETag != `"s00"` {
		t.Fatalf("etag = %q, want the sync report etag", changes.Changes[0].ETag)
	}
}

func TestContactChangesMultigetKeepsTheHydrationBound(t *testing.T) {
	f := newMultigetFixture(30, multigetServes)
	changes := f.mustRead(t)
	if len(changes.Changes) != 30 || changes.Unresolved != 5 {
		t.Fatalf("changes = %d, unresolved = %d, want 30 and 5", len(changes.Changes), changes.Unresolved)
	}
	if len(f.multiget) != maxSyncHydrations {
		t.Fatalf("multiget named %d hrefs, want %d", len(f.multiget), maxSyncHydrations)
	}
	if got := f.count("GET", ""); got != 0 {
		t.Fatalf("GET count = %d, want 0", got)
	}
}

func TestContactChangesUseGETForASingleCard(t *testing.T) {
	f := newMultigetFixture(1, multigetServes)
	requireResolved(t, f.mustRead(t), 1)
	if got := f.count("REPORT", "addressbook-multiget"); got != 0 {
		t.Fatalf("multiget REPORT count = %d, want 0 for one card", got)
	}
	if got := f.count("GET", ""); got != 1 {
		t.Fatalf("GET count = %d, want 1", got)
	}
}

func TestContactChangesFallBackToGETWhenTheServerRefusesMultiget(t *testing.T) {
	for _, mode := range []multigetMode{multigetRefuses, multigetNotAllowed} {
		t.Run(string(mode), func(t *testing.T) {
			f := newMultigetFixture(25, mode)
			changes := f.mustRead(t)
			requireResolved(t, changes, 25)
			if got := f.count("REPORT", "addressbook-multiget"); got != 1 {
				t.Fatalf("multiget REPORT count = %d, want one attempt", got)
			}
			if got := f.count("GET", ""); got != 25 {
				t.Fatalf("GET count = %d, want 25", got)
			}
			if changes.Changes[0].ETag != `"s00"` {
				t.Fatalf("etag = %q, want the sync report etag", changes.Changes[0].ETag)
			}
		})
	}
}

func TestContactChangesFetchOmittedCardsWithGET(t *testing.T) {
	f := newMultigetFixture(25, multigetOmitsHalf)
	requireResolved(t, f.mustRead(t), 25)
	if got := f.count("GET", ""); got != 25-12 {
		t.Fatalf("GET count = %d, want %d", got, 25-12)
	}
}

func TestContactChangesFetchCardsWithoutAddressDataWithGET(t *testing.T) {
	f := newMultigetFixture(25, multigetNoData)
	requireResolved(t, f.mustRead(t), 25)
	if got := f.count("GET", ""); got != 25 {
		t.Fatalf("GET count = %d, want 25", got)
	}
}

func TestContactChangesMultigetReportsAGoneCardAsDeleted(t *testing.T) {
	f := newMultigetFixture(25, multigetGone)
	changes := f.mustRead(t)
	if !changes.Changes[0].Deleted || changes.Changes[0].UID != "" {
		t.Fatalf("first change = %#v, want deleted", changes.Changes[0])
	}
	if got := f.count("GET", ""); got != 0 {
		t.Fatalf("GET count = %d, want 0", got)
	}
}

// A refusal of the multiget (403, 501) falls back to GET, because the GET path
// still works. A 401 or a 429 is not a refusal of the REPORT: it says that the
// credential or the rate limit blocks every request. The fallback must not hide
// it, and it must not send 25 more requests into the same refusal.
func TestContactChangesDoNotHideAuthenticationOrRateLimitBehindTheGETFallback(t *testing.T) {
	cases := map[multigetMode]Code{multigetUnauth: CodeAuthentication, multigetThrottled: CodeRateLimited}
	for mode, code := range cases {
		t.Run(string(mode), func(t *testing.T) {
			f := newMultigetFixture(25, mode)
			_, err := f.read(t)
			requireCode(t, err, code)
			if got := f.count("GET", ""); got != 0 {
				t.Fatalf("GET count = %d, want 0 after a 401 or 429 on the multiget", got)
			}
		})
	}
}

func TestContactChangesRefuseAMultigetHrefThatWasNotRequested(t *testing.T) {
	for _, mode := range []multigetMode{multigetExtraHref, multigetOutside, multigetDuplicate} {
		t.Run(string(mode), func(t *testing.T) {
			f := newMultigetFixture(25, mode)
			_, err := f.read(t)
			requireCode(t, err, CodeProtocolError)
			if got := f.count("GET", ""); got != 0 {
				t.Fatalf("GET count = %d, want 0 after a refused response", got)
			}
		})
	}
}

func TestContactChangesRefuseAnInvalidMultigetETag(t *testing.T) {
	f := newMultigetFixture(25, multigetBadETag)
	_, err := f.read(t)
	requireCode(t, err, CodeProtocolError)
}

func TestContactChangesApplyTheResponseLimitToMultiget(t *testing.T) {
	f := newMultigetFixture(25, multigetHuge)
	requireResolved(t, f.mustRead(t), 25)
	if got := f.count("GET", ""); got != 25 {
		t.Fatalf("GET count = %d, want 25 after an oversize multiget", got)
	}
}

func TestContactChangesApplyTheRedirectRuleToMultiget(t *testing.T) {
	f := newMultigetFixture(25, multigetRedirect)
	_, err := f.read(t)
	requireCode(t, err, CodeProtocolError)
	if got := f.count("GET", ""); got != 0 {
		t.Fatalf("GET count = %d, want 0 after a refused redirect", got)
	}
}

func TestMultigetReportEscapesHrefs(t *testing.T) {
	target, err := url.Parse("https://contacts.icloud.com/home/book/a&b%20c.vcf")
	if err != nil {
		t.Fatal(err)
	}
	body := addressbookMultigetReport([]*url.URL{target})
	if !strings.Contains(body, "<D:href>/home/book/a&amp;b%20c.vcf</D:href>") {
		t.Fatalf("multiget body = %s", body)
	}
}
