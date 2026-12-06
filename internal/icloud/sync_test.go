package icloud

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

// syncDoer answers the sync baseline PROPFIND and the sync-collection REPORT.
type syncDoer struct {
	replies []collectionsReply
	index   int
	method  string
	path    string
	body    string
	calls   int
}

func (d *syncDoer) Do(req *http.Request) (*http.Response, error) {
	d.calls++
	d.method = req.Method
	d.path = req.URL.Path
	var data []byte
	if req.Body != nil {
		data, _ = io.ReadAll(req.Body)
	}
	d.body = string(data)
	status, body := http.StatusInternalServerError, ""
	if d.index < len(d.replies) {
		status, body = d.replies[d.index].status, d.replies[d.index].body
		d.index++
	}
	headers := make(http.Header)
	headers.Set("Content-Type", "application/xml")
	return &http.Response{
		StatusCode: status,
		Header:     headers,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func syncBaselineBody(token string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:">` +
		`<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
		`<D:sync-token>` + token + `</D:sync-token>` +
		`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`
}

// syncChangedRow is one changed resource of a sync page, in the recorded shape:
// an ETag and the complete event object.
func syncChangedRow(uid string) string {
	return `<D:response><D:href>/home/cal-1/` + uid + `.ics</D:href><D:propstat><D:prop>` +
		`<D:getetag>"e-` + uid + `"</D:getetag><C:calendar-data>` +
		strings.ReplaceAll("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//fixture//EN\nBEGIN:VEVENT\nUID:"+uid+
			"\nDTSTAMP:20261205T172809Z\nDTSTART:20270310T090000Z\nDTEND:20270310T100000Z\nSUMMARY:Fixture "+uid+
			"\nEND:VEVENT\nEND:VCALENDAR\n", "\n", "&#13;&#10;") +
		`</C:calendar-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
}

// syncChangesBody is the recorded shape of a sync-collection response: the
// collection itself, one changed resource with its ETag and data, and one
// deleted resource with a per-response 404 and no data.
func syncChangesBody(newToken string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
		`<D:getetag>"c1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>` +
		syncChangedRow("uid-changed") +
		`<D:response><D:href>/home/cal-1/uid-deleted.ics</D:href>` +
		`<D:status>HTTP/1.1 404 Not Found</D:status></D:response>` +
		`<D:sync-token>` + newToken + `</D:sync-token></D:multistatus>`
}

// syncDeletedRow is one deleted resource of a sync page, in the recorded shape:
// a per-response 404 and no data.
func syncDeletedRow(name string) string {
	return `<D:response><D:href>/home/cal-1/` + name + `.ics</D:href>` +
		`<D:status>HTTP/1.1 404 Not Found</D:status></D:response>`
}

// syncPageBody builds a multistatus with the given rows in the given order and
// one sync token.
func syncPageBody(newToken string, rows []string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		strings.Join(rows, "") + `<D:sync-token>` + newToken + `</D:sync-token></D:multistatus>`
}

// changeRows returns count changed rows named uid-0000.ics upward.
func changeRows(count int) []string {
	rows := make([]string, 0, count)
	for i := 0; i < count; i++ {
		rows = append(rows, syncChangedRow(fmt.Sprintf("uid-%04d", i)))
	}
	return rows
}

const syncServerToken = "HwoQSyntheticSyncToken2AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="

const syncNextServerToken = "HwoQSyntheticSyncToken1AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func sealedServerToken(t *testing.T, calendarPath, token string) string {
	t.Helper()
	sealed, err := synctoken.Seal(strings.TrimSuffix(calendarPath, "/"), token)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	return sealed
}

func TestGetCalendarChangesBaselineSealsTheServerToken(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: syncBaselineBody(syncServerToken)}}}
	client := initializedSecurityClient(doer)
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", nil)
	if err != nil {
		t.Fatalf("GetCalendarChanges: %v", err)
	}
	if doer.method != "PROPFIND" {
		t.Fatalf("method = %q, want PROPFIND", doer.method)
	}
	if !result.Baseline {
		t.Fatal("baseline flag is not set")
	}
	if len(result.Changes) != 0 || len(result.Deleted) != 0 {
		t.Fatalf("baseline returned items: %#v", result)
	}
	if result.SyncToken == "" {
		t.Fatal("baseline returned no token")
	}
	if strings.Contains(result.SyncToken, syncServerToken) {
		t.Fatalf("the raw server token reached the caller: %q", result.SyncToken)
	}
	if _, err := synctoken.Open(strings.TrimSuffix("/home/cal-1/", "/"), result.SyncToken); err != nil {
		t.Fatalf("the token does not carry the server token: %v", err)
	}
}

func TestGetCalendarChangesReportsChangesAndDeletions(t *testing.T) {
	baseline := &syncDoer{replies: []collectionsReply{{status: 207, body: syncBaselineBody(syncServerToken)}}}
	client := initializedSecurityClient(baseline)
	first, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", nil)
	if err != nil {
		t.Fatalf("baseline: %v", err)
	}

	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: syncChangesBody(syncNextServerToken)}}}
	client = initializedSecurityClient(doer)
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", &CalendarSyncOptions{SyncToken: first.SyncToken})
	if err != nil {
		t.Fatalf("changes: %v", err)
	}
	if doer.method != "REPORT" {
		t.Fatalf("method = %q, want REPORT", doer.method)
	}
	if !strings.Contains(doer.body, "<D:sync-token>"+syncServerToken+"</D:sync-token>") {
		t.Fatalf("the request did not carry the restored server token: %s", doer.body)
	}
	if strings.Contains(doer.body, "nresults") {
		t.Fatalf("the request sent DAV:limit, which iCloud ignores: %s", doer.body)
	}
	if len(result.Changes) != 1 {
		t.Fatalf("changes = %#v", result.Changes)
	}
	change := result.Changes[0]
	if change.UID != "uid-changed" || change.ETag != `"e-uid-changed"` || change.Title != "Fixture uid-changed" || change.Status != "" {
		t.Fatalf("change = %#v", change)
	}
	if change.StartTime.IsZero() || change.EndTime.IsZero() {
		t.Fatalf("change times = %#v", change)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "uid-deleted" {
		t.Fatalf("deleted = %#v", result.Deleted)
	}
	if result.Truncated || result.Continuation != "" {
		t.Fatalf("a small change set was marked truncated: %#v", result)
	}
	if result.SyncToken == "" || strings.Contains(result.SyncToken, syncNextServerToken) {
		t.Fatalf("next token = %q", result.SyncToken)
	}
	restored, err := synctoken.Open(strings.TrimSuffix("/home/cal-1/", "/"), result.SyncToken)
	if err != nil || restored != syncNextServerToken {
		t.Fatalf("next token = %q (%v)", restored, err)
	}
}

func TestGetCalendarChangesRefusesAnotherCalendarToken(t *testing.T) {
	sealed, err := synctoken.Seal("/home/other", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	doer := &syncDoer{}
	client := initializedSecurityClient(doer)
	_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", &CalendarSyncOptions{SyncToken: sealed})
	requireICloudCode(t, err, CodeSyncTokenInvalid)
	if doer.method != "" {
		t.Fatalf("a foreign token reached the network: %s", doer.method)
	}
}

func TestGetCalendarChangesRefusesInvalidToken(t *testing.T) {
	for _, test := range []struct {
		name string
		opts *CalendarSyncOptions
	}{
		{"foreign token", &CalendarSyncOptions{SyncToken: "not-a-token"}},
		{"short sealed shape", &CalendarSyncOptions{SyncToken: "v2.aaaa.bbbb"}},
		{"oversized token", &CalendarSyncOptions{SyncToken: strings.Repeat("x", MaxSyncTokenLen+1)}},
		{"oversized continuation", &CalendarSyncOptions{Continuation: strings.Repeat("x", MaxSyncContinuationLen+1)}},
		{"foreign continuation", &CalendarSyncOptions{Continuation: "not-a-cursor"}},
		{"token and continuation", &CalendarSyncOptions{SyncToken: "a", Continuation: "b"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			doer := &syncDoer{}
			client := initializedSecurityClient(doer)
			_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", test.opts)
			if err == nil {
				t.Fatal("an invalid sync option was accepted")
			}
			if doer.method != "" {
				t.Fatalf("invalid input reached the network: %s", doer.method)
			}
		})
	}
}

// TestGetCalendarChangesRefusesCursorOfAnotherKindAndCollection proves the
// continuation is bound to the collection and to its own envelope kind.
func TestGetCalendarChangesRefusesCursorOfAnotherKindAndCollection(t *testing.T) {
	cursorBody := strings.TrimSuffix("/home/cal-1", "/")
	foreign, err := synctoken.SealCursor("/home/other", synctoken.Cursor{From: syncServerToken, To: syncNextServerToken, After: "/home/other/uid-1.ics"})
	if err != nil {
		t.Fatal(err)
	}
	tokenAsContinuation := sealedServerToken(t, "/home/cal-1/", syncServerToken)
	cases := map[string]struct {
		path string
		opts *CalendarSyncOptions
	}{
		"another collection": {"/home/cal-1/", &CalendarSyncOptions{Continuation: foreign}},
		"plain token":        {"/home/cal-1/", &CalendarSyncOptions{Continuation: tokenAsContinuation}},
		"sealed for another": {cursorBody + "-other/", &CalendarSyncOptions{Continuation: foreign}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			doer := &syncDoer{}
			client := initializedSecurityClient(doer)
			_, err := client.GetCalendarChanges(context.Background(), test.path, test.opts)
			requireICloudCode(t, err, CodeSyncTokenInvalid)
			if doer.method != "" {
				t.Fatalf("a refused continuation reached the network: %s", doer.method)
			}
		})
	}
}

func TestGetCalendarChangesMapsValidSyncTokenPrecondition(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusPreconditionFailed} {
		t.Run(fmt.Sprintf("status-%d", status), func(t *testing.T) {
			doer := &syncDoer{replies: []collectionsReply{{
				status: status,
				body:   `<?xml version='1.0' encoding='UTF-8'?><error xmlns='DAV:'><valid-sync-token/></error>`,
			}}}
			client := initializedSecurityClient(doer)
			_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
				&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
			requireICloudCode(t, err, CodeSyncTokenInvalid)
			typed := AsICloudError(err)
			if typed.Details["recovery"] == "" {
				t.Fatalf("no recovery guidance: %#v", typed.Details)
			}
		})
	}
}

func TestGetCalendarChangesMapsInvalidV1TokenPreconditionOnAContinuation(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{
		status: http.StatusForbidden,
		body:   `<?xml version='1.0' encoding='UTF-8'?><error xmlns='DAV:'><valid-sync-token/></error>`,
	}}}
	client := initializedSecurityClient(doer)
	cursor, err := synctoken.SealCursor("/home/cal-1", synctoken.Cursor{
		From: syncServerToken, To: syncNextServerToken, After: "/home/cal-1/uid-0000.ics",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", &CalendarSyncOptions{Continuation: cursor})
	requireICloudCode(t, err, CodeSyncTokenInvalid)
	if !strings.Contains(doer.body, "<D:sync-token>"+syncServerToken+"</D:sync-token>") {
		t.Fatalf("the continuation did not re-report from the first token: %s", doer.body)
	}
}

// TestGetCalendarChangesParsesTheSyncPrecondition proves the precondition is
// detected as an XML element, not as a substring. Only a DAV:error document
// with a valid-sync-token element maps to sync_token_invalid; a body that only
// mentions the name keeps its HTTP classification, which fails closed.
func TestGetCalendarChangesParsesTheSyncPrecondition(t *testing.T) {
	cases := map[string]struct {
		body     string
		wantCode Code
	}{
		"recorded default namespace": {
			body:     `<?xml version='1.0' encoding='UTF-8'?>` + "\n" + `<error xmlns='DAV:'>` + "\n" + `<valid-sync-token/>` + "\n" + `</error>`,
			wantCode: CodeSyncTokenInvalid,
		},
		"prefixed element": {
			body:     `<D:error xmlns:D="DAV:"><D:valid-sync-token/></D:error>`,
			wantCode: CodeSyncTokenInvalid,
		},
		"unqualified root": {
			body:     `<error><valid-sync-token/></error>`,
			wantCode: CodeSyncTokenInvalid,
		},
		"text mentions the name": {
			body:     `<error xmlns="DAV:"><responsedescription>valid-sync-token is required</responsedescription></error>`,
			wantCode: CodeForbidden,
		},
		"other root element": {
			body:     `<note><valid-sync-token/></note>`,
			wantCode: CodeForbidden,
		},
		"other precondition": {
			body:     `<error xmlns="DAV:"><need-privileges/></error>`,
			wantCode: CodeForbidden,
		},
		// A truncated document that already declares the element is a match:
		// the element is real, and the recovery rule is the same.
		"unclosed document": {
			body:     `<error xmlns="DAV:"><valid-sync-token/>`,
			wantCode: CodeSyncTokenInvalid,
		},
		"plain text": {
			body:     `valid-sync-token`,
			wantCode: CodeForbidden,
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			doer := &syncDoer{replies: []collectionsReply{{
				status: http.StatusForbidden,
				body:   test.body,
			}}}
			client := initializedSecurityClient(doer)
			_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
				&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
			requireICloudCode(t, err, test.wantCode)
		})
	}
}

func TestGetCalendarChangesKeepsOtherStatuses(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: http.StatusForbidden, body: ""}}}
	client := initializedSecurityClient(doer)
	_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	requireICloudCode(t, err, CodeForbidden)
}

func TestGetCalendarChangesMapsInsufficientStorage(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: 507}}}
	client := initializedSecurityClient(doer)
	_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	requireICloudCode(t, err, CodePayloadTooLarge)
}

// TestGetCalendarChangesPagesALargeChangeSetWithoutLossOrDuplicates drives
// 450 synthetic changes over three calls. No change is lost and none is
// delivered twice when nothing changes between the calls. The last page returns
// the token of the FIRST report, never the token of a later one, so every
// change after the first token is caught by the next sync.
func TestGetCalendarChangesPagesALargeChangeSetWithoutLossOrDuplicates(t *testing.T) {
	rows := changeRows(450)
	doer := &syncDoer{replies: []collectionsReply{
		{status: 207, body: syncPageBody("token-1", rows)},
		{status: 207, body: syncPageBody("token-2", rows)},
		{status: 207, body: syncPageBody("token-3", rows)},
	}}
	client := initializedSecurityClient(doer)

	first, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if !first.Truncated || first.Continuation == "" || first.SyncToken != "" {
		t.Fatalf("page 1 = %#v", first)
	}
	if len(first.Changes) != MaxSyncChanges {
		t.Fatalf("page 1 delivered %d items, want %d", len(first.Changes), MaxSyncChanges)
	}
	if first.Changes[0].UID != "uid-0000" || first.Changes[MaxSyncChanges-1].UID != "uid-0199" {
		t.Fatalf("page 1 range = %s..%s", first.Changes[0].UID, first.Changes[MaxSyncChanges-1].UID)
	}

	second, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{Continuation: first.Continuation})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if !second.Truncated || second.Continuation == "" || second.SyncToken != "" {
		t.Fatalf("page 2 = %#v", second)
	}
	if len(second.Changes) != MaxSyncChanges {
		t.Fatalf("page 2 delivered %d items, want %d", len(second.Changes), MaxSyncChanges)
	}
	if second.Changes[0].UID != "uid-0200" || second.Changes[MaxSyncChanges-1].UID != "uid-0399" {
		t.Fatalf("page 2 range = %s..%s", second.Changes[0].UID, second.Changes[MaxSyncChanges-1].UID)
	}

	third, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{Continuation: second.Continuation})
	if err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if third.Truncated || third.Continuation != "" {
		t.Fatalf("page 3 = %#v", third)
	}
	if len(third.Changes) != 50 {
		t.Fatalf("page 3 delivered %d items, want 50", len(third.Changes))
	}
	if third.Changes[0].UID != "uid-0400" || third.Changes[49].UID != "uid-0449" {
		t.Fatalf("page 3 range = %s..%s", third.Changes[0].UID, third.Changes[49].UID)
	}
	if third.SyncToken == "" {
		t.Fatal("the last page returned no token")
	}
	restored, err := synctoken.Open(strings.TrimSuffix("/home/cal-1/", "/"), third.SyncToken)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if restored != "token-1" {
		t.Fatalf("the last page returned %q, want the first report token token-1", restored)
	}

	seen := map[string]bool{}
	for _, page := range [][]CalendarChange{first.Changes, second.Changes, third.Changes} {
		for _, change := range page {
			if seen[change.UID] {
				t.Fatalf("change %s was delivered twice", change.UID)
			}
			seen[change.UID] = true
		}
	}
	if len(seen) != 450 {
		t.Fatalf("delivered %d distinct changes, want 450", len(seen))
	}
}

// TestGetCalendarChangesPagesInHrefOrder proves the page boundary does not
// depend on the order the server uses.
func TestGetCalendarChangesPagesInHrefOrder(t *testing.T) {
	ordered := changeRows(250)
	shuffled := make([]string, 0, len(ordered))
	for i := len(ordered) - 1; i >= 0; i-- {
		shuffled = append(shuffled, ordered[i])
	}
	doer := &syncDoer{replies: []collectionsReply{
		{status: 207, body: syncPageBody("token-1", shuffled)},
		{status: 207, body: syncPageBody("token-2", shuffled)},
	}}
	client := initializedSecurityClient(doer)

	first, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if !first.Truncated {
		t.Fatal("a 250-item page was not truncated")
	}
	for i, change := range first.Changes {
		want := fmt.Sprintf("uid-%04d", i)
		if change.UID != want {
			t.Fatalf("item %d = %s, want %s", i, change.UID, want)
		}
	}
	second, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{Continuation: first.Continuation})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if second.Truncated || len(second.Changes) != 50 {
		t.Fatalf("page 2 = %#v", second)
	}
	if second.Changes[0].UID != "uid-0200" || second.Changes[49].UID != "uid-0249" {
		t.Fatalf("page 2 range = %s..%s", second.Changes[0].UID, second.Changes[49].UID)
	}
}

// TestGetCalendarChangesDeliversAnEarlierHrefInTheNextSync models a change
// that lands between two pages with a resource name before the cursor: a page
// never revisits it, and the next sync from the first token reports it.
func TestGetCalendarChangesDeliversAnEarlierHrefInTheNextSync(t *testing.T) {
	rows := changeRows(450)
	inserted := syncChangedRow("uid-000000-inserted")
	// The inserted resource exists from the second report on. It orders before
	// the cursor, so only the next sync from the first token can report it.
	withInserted := append([]string{inserted}, rows...)
	doer := &syncDoer{replies: []collectionsReply{
		{status: 207, body: syncPageBody("token-1", rows)},
		{status: 207, body: syncPageBody("token-2", withInserted)},
		{status: 207, body: syncPageBody("token-3", withInserted)},
		{status: 207, body: syncPageBody("token-4", withInserted)},
	}}
	client := initializedSecurityClient(doer)

	first, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	second, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{Continuation: first.Continuation})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	for _, change := range second.Changes {
		if change.UID == "uid-000000-inserted" {
			t.Fatal("a page after the cursor re-delivered a change that orders before it")
		}
	}
	third, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{Continuation: second.Continuation})
	if err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if third.SyncToken == "" {
		t.Fatal("the last page returned no token")
	}
	// The next sync uses the token of the first report, so the inserted change
	// is still inside the reported window.
	next, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: third.SyncToken})
	if err != nil {
		t.Fatalf("next sync: %v", err)
	}
	if !strings.Contains(doer.body, "<D:sync-token>token-1</D:sync-token>") {
		t.Fatalf("the next sync did not report from the first report token: %s", doer.body)
	}
	found := false
	for _, change := range next.Changes {
		found = found || change.UID == "uid-000000-inserted"
	}
	if !found {
		t.Fatalf("the next sync from the first token lost the inserted change: %d items", len(next.Changes))
	}
}

// TestGetCalendarChangesPagesAChangeSetAboveTheOldResponseLimit drives 801
// synthetic changes, one above the four pages that a change set of 800 needs.
// Every page still returns a continuation until the token arrives, so the token
// of the first report stays usable at this size.
func TestGetCalendarChangesPagesAChangeSetAboveTheOldResponseLimit(t *testing.T) {
	rows := changeRows(801)
	replies := make([]collectionsReply, 0, 6)
	for i := 0; i < 6; i++ {
		replies = append(replies, collectionsReply{status: 207, body: syncPageBody("token-1", rows)})
	}
	doer := &syncDoer{replies: replies}
	client := initializedSecurityClient(doer)

	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	if err != nil {
		t.Fatalf("page 1 of an 801-change set: %v", err)
	}
	delivered := 0
	pages := 0
	for {
		pages++
		delivered += len(result.Changes)
		if !result.Truncated {
			break
		}
		if result.Continuation == "" || result.SyncToken != "" {
			t.Fatalf("page %d = %#v", pages, result)
		}
		result, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/",
			&CalendarSyncOptions{Continuation: result.Continuation})
		if err != nil {
			t.Fatalf("page %d: %v", pages+1, err)
		}
	}
	if delivered != 801 {
		t.Fatalf("delivered %d changes, want 801", delivered)
	}
	if pages != 5 {
		t.Fatalf("pages = %d, want 5 for 801 changes", pages)
	}
	restored, err := synctoken.Open(strings.TrimSuffix("/home/cal-1/", "/"), result.SyncToken)
	if err != nil || restored != "token-1" {
		t.Fatalf("last token = %q (%v), want the first report token", restored, err)
	}
}

// TestGetCalendarChangesTellsTheCallerToResyncAboveTheResponseLimit proves that
// a change set larger than the parse bound fails with recovery guidance, so a
// caller that holds the token knows to take a new baseline instead of retrying
// the same call.
func TestGetCalendarChangesTellsTheCallerToResyncAboveTheResponseLimit(t *testing.T) {
	rows := make([]string, 0, maxSyncResponses+1)
	for i := 0; i <= maxSyncResponses; i++ {
		rows = append(rows, syncDeletedRow(fmt.Sprintf("uid-%05d", i)))
	}
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: syncPageBody("token-1", rows)}}}
	client := initializedSecurityClient(doer)
	_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	requireICloudCode(t, err, CodePayloadTooLarge)
	typed := AsICloudError(err)
	if typed.Details["recovery"] != syncTokenRecovery {
		t.Fatalf("recovery = %q, want the baseline advice", typed.Details["recovery"])
	}
}

func TestGetCalendarChangesRefusesMissingTokenInResponse(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:">` +
		`<D:response><D:href>/home/cal-1/uid-1.ics</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>` +
		`</D:multistatus>`
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: body}}}
	client := initializedSecurityClient(doer)
	_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	requireICloudCode(t, err, CodeProtocolError)
}

func TestGetCalendarChangesCountsUnidentifiableDeletion(t *testing.T) {
	// The name is not a UID: it carries a percent sign, which this server
	// never writes into a <uid>.ics name. The caller cannot act on the single
	// deletion and must resync.
	body := `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:">` +
		`<D:response><D:href>/home/cal-1/imported%25name.ics</D:href>` +
		`<D:status>HTTP/1.1 404 Not Found</D:status></D:response>` +
		`<D:sync-token>next</D:sync-token></D:multistatus>`
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: body}}}
	client := initializedSecurityClient(doer)
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/",
		&CalendarSyncOptions{SyncToken: sealedServerToken(t, "/home/cal-1/", syncServerToken)})
	if err != nil {
		t.Fatalf("GetCalendarChanges: %v", err)
	}
	if len(result.Deleted) != 0 || result.UnidentifiedDeletions != 1 {
		t.Fatalf("deleted = %#v unidentified = %d", result.Deleted, result.UnidentifiedDeletions)
	}
	if len(result.Warnings) == 0 {
		t.Fatal("no warning about the unidentifiable deletion")
	}
}

func TestGetCalendarChangesRefusesInvalidInput(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		opts *CalendarSyncOptions
	}{
		{"path traversal", "/home/../x/", nil},
		{"path outside home", "/elsewhere/cal/", nil},
		{"oversized token", "/home/cal-1/", &CalendarSyncOptions{SyncToken: strings.Repeat("z", MaxSyncTokenLen+1)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			doer := &syncDoer{}
			client := initializedSecurityClient(doer)
			if _, err := client.GetCalendarChanges(context.Background(), test.path, test.opts); err == nil {
				t.Fatal("invalid input was accepted")
			}
			if doer.method != "" {
				t.Fatalf("invalid input reached the network: %s", doer.method)
			}
		})
	}
}
