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
}

func (d *syncDoer) Do(req *http.Request) (*http.Response, error) {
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

// syncChangesBody is the recorded shape of a sync-collection response: the
// collection itself, one changed resource with its ETag and data, and one
// deleted resource with a per-response 404 and no data.
func syncChangesBody(newToken string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
		`<D:getetag>"c1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>` +
		`<D:response><D:href>/home/cal-1/uid-changed.ics</D:href><D:propstat><D:prop>` +
		`<D:getetag>"e2"</D:getetag><C:calendar-data>` +
		strings.ReplaceAll("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//fixture//EN\nBEGIN:VEVENT\nUID:uid-changed\nDTSTAMP:20261205T172809Z\nDTSTART:20270310T090000Z\nDTEND:20270310T100000Z\nSUMMARY:Changed fixture\nSTATUS:CONFIRMED\nEND:VEVENT\nEND:VCALENDAR\n", "\n", "&#13;&#10;") +
		`</C:calendar-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>` +
		`<D:response><D:href>/home/cal-1/uid-deleted.ics</D:href>` +
		`<D:status>HTTP/1.1 404 Not Found</D:status></D:response>` +
		`<D:sync-token>` + newToken + `</D:sync-token></D:multistatus>`
}

const syncServerToken = "HwoQSyntheticSyncToken2AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="

func TestGetCalendarChangesBaselineSealsTheServerToken(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: syncBaselineBody(syncServerToken)}}}
	client := initializedSecurityClient(doer)
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", "")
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
	first, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", "")
	if err != nil {
		t.Fatalf("baseline: %v", err)
	}

	next := "HwoQSyntheticSyncToken1AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: syncChangesBody(next)}}}
	client = initializedSecurityClient(doer)
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", first.SyncToken)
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
	if change.UID != "uid-changed" || change.ETag != `"e2"` || change.Title != "Changed fixture" || change.Status != "CONFIRMED" {
		t.Fatalf("change = %#v", change)
	}
	if change.StartTime.IsZero() || change.EndTime.IsZero() {
		t.Fatalf("change times = %#v", change)
	}
	if len(result.Deleted) != 1 || result.Deleted[0] != "uid-deleted" {
		t.Fatalf("deleted = %#v", result.Deleted)
	}
	if result.Truncated {
		t.Fatal("a small change set was marked truncated")
	}
	if result.SyncToken == "" || strings.Contains(result.SyncToken, next) {
		t.Fatalf("next token = %q", result.SyncToken)
	}
	restored, err := synctoken.Open(strings.TrimSuffix("/home/cal-1/", "/"), result.SyncToken)
	if err != nil || restored != next {
		t.Fatalf("next token = %q (%v)", restored, err)
	}
}

func TestGetCalendarChangesRefusesAnotherCalendarToken(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: syncBaselineBody(syncServerToken)}}}
	client := initializedSecurityClient(doer)
	sealed, err := synctoken.Seal("/home/other", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	doer2 := &syncDoer{}
	client = initializedSecurityClient(doer2)
	_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
	requireICloudCode(t, err, CodeSyncTokenInvalid)
	if doer2.method != "" {
		t.Fatalf("a foreign token reached the network: %s", doer2.method)
	}
}

func TestGetCalendarChangesRefusesInvalidToken(t *testing.T) {
	for _, token := range []string{"not-a-token", "v1.aaaa.bbbb", strings.Repeat("x", 5000)} {
		doer := &syncDoer{}
		client := initializedSecurityClient(doer)
		_, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", token)
		requireICloudCode(t, err, CodeSyncTokenInvalid)
		if doer.method != "" {
			t.Fatalf("an invalid token reached the network: %s", doer.method)
		}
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
			sealed, err := synctoken.Seal("/home/cal-1", syncServerToken)
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
			requireICloudCode(t, err, CodeSyncTokenInvalid)
			typed := AsICloudError(err)
			if typed.Details["recovery"] == "" {
				t.Fatalf("no recovery guidance: %#v", typed.Details)
			}
		})
	}
}

func TestGetCalendarChangesKeepsOtherStatuses(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: http.StatusForbidden, body: ""}}}
	client := initializedSecurityClient(doer)
	sealed, err := synctoken.Seal("/home/cal-1", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
	requireICloudCode(t, err, CodeForbidden)
}

func TestGetCalendarChangesMapsInsufficientStorage(t *testing.T) {
	doer := &syncDoer{replies: []collectionsReply{{status: 507}}}
	client := initializedSecurityClient(doer)
	sealed, err := synctoken.Seal("/home/cal-1", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
	requireICloudCode(t, err, CodePayloadTooLarge)
}

func TestGetCalendarChangesTruncatesLocally(t *testing.T) {
	var rows strings.Builder
	for i := 0; i < MaxSyncChanges+5; i++ {
		uid := fmt.Sprintf("uid-%03d", i)
		rows.WriteString(`<D:response><D:href>/home/cal-1/` + uid + `.ics</D:href><D:propstat><D:prop>` +
			`<D:getetag>"e` + uid + `"</D:getetag><C:calendar-data>` +
			strings.ReplaceAll("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//fixture//EN\nBEGIN:VEVENT\nUID:"+uid+
				"\nDTSTAMP:20261205T172809Z\nDTSTART:20270310T090000Z\nDTEND:20270310T100000Z\nSUMMARY:Fixture\nEND:VEVENT\nEND:VCALENDAR\n", "\n", "&#13;&#10;") +
			`</C:calendar-data></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
	}
	body := `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		rows.String() + `<D:sync-token>next-token</D:sync-token></D:multistatus>`
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: body}}}
	client := initializedSecurityClient(doer)
	sealed, err := synctoken.Seal("/home/cal-1", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
	if err != nil {
		t.Fatalf("GetCalendarChanges: %v", err)
	}
	if !result.Truncated {
		t.Fatal("a large change set was not marked truncated")
	}
	if len(result.Changes) > MaxSyncChanges {
		t.Fatalf("changes = %d, want at most %d", len(result.Changes), MaxSyncChanges)
	}
	if result.SyncToken != "" {
		t.Fatalf("a truncated result returned a token, which would skip changes: %q", result.SyncToken)
	}
	if result.Resync == "" {
		t.Fatal("a truncated result gives no resync guidance")
	}
}

func TestGetCalendarChangesRefusesMissingTokenInResponse(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:">` +
		`<D:response><D:href>/home/cal-1/uid-1.ics</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>` +
		`</D:multistatus>`
	doer := &syncDoer{replies: []collectionsReply{{status: 207, body: body}}}
	client := initializedSecurityClient(doer)
	sealed, err := synctoken.Seal("/home/cal-1", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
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
	sealed, err := synctoken.Seal("/home/cal-1", syncServerToken)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.GetCalendarChanges(context.Background(), "/home/cal-1/", sealed)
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
		name  string
		path  string
		token string
	}{
		{"path traversal", "/home/../x/", ""},
		{"path outside home", "/elsewhere/cal/", ""},
		{"oversized token", "/home/cal-1/", strings.Repeat("z", 5000)},
	} {
		t.Run(test.name, func(t *testing.T) {
			doer := &syncDoer{}
			client := initializedSecurityClient(doer)
			if _, err := client.GetCalendarChanges(context.Background(), test.path, test.token); err == nil {
				t.Fatal("invalid input was accepted")
			}
			if doer.method != "" {
				t.Fatalf("invalid input reached the network: %s", doer.method)
			}
		})
	}
}
