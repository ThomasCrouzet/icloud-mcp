package icloud

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// collectionsDoer answers the collection lifecycle requests with synthetic
// bodies shaped like the recorded iCloud responses: a 207 PROPFIND, a 201
// MKCALENDAR, a 207 PROPPATCH with one status per property, and a 204 DELETE.
type collectionsDoer struct {
	method  string
	path    string
	body    string
	depth   string
	status  int
	reply   string
	replies []collectionsReply
	index   int
	// calls counts the requests and depths/bodies record each one, so a test
	// can prove the read order of a destructive operation.
	calls  int
	depths []string
	bodies []string
}

type collectionsReply struct {
	status int
	body   string
}

func (d *collectionsDoer) Do(req *http.Request) (*http.Response, error) {
	d.calls++
	d.method = req.Method
	d.path = req.URL.Path
	d.depth = req.Header.Get("Depth")
	var data []byte
	if req.Body != nil {
		data, _ = io.ReadAll(req.Body)
	}
	d.body = string(data)
	d.depths = append(d.depths, d.depth)
	d.bodies = append(d.bodies, d.body)
	status, body := d.status, d.reply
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

func collectionMultistatus(rows string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:IC="http://apple.com/ns/ical/" xmlns:CS="http://calendarserver.org/ns/">` + rows + `</D:multistatus>`
}

func collectionRow(href, props string) string {
	return `<D:response><D:href>` + href + `</D:href><D:propstat><D:prop>` + props + `</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
}

// preflightBody is the recorded shape of a Depth-1 PROPFIND on one collection:
// the collection itself plus one member resource.
// preflightBody is the recorded shape of a Depth-1 PROPFIND on one collection:
// the collection itself, with the CTag the probe recorded, plus one member
// resource.
const preflightBody = `<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
	`<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>` +
	`<D:displayname>Work</D:displayname><D:getetag>"c1"</D:getetag>` +
	`<CS:getctag>ctag-1</CS:getctag>` +
	`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>` +
	`<D:response><D:href>/home/cal-1/uid-1.ics</D:href><D:propstat><D:prop>` +
	`<D:getetag>"e1"</D:getetag></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`

const emptyPreflightBody = `<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
	`<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>` +
	`<D:displayname>Work</D:displayname><CS:getctag>ctag-1</CS:getctag>` +
	`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`

// homeListingBody is the recorded shape of the Depth-1 PROPFIND on the calendar
// home set. It lists the target collection and extra event calendars, which the
// last-calendar check counts.
func homeListingBody(extra int) string {
	row := func(href, name string) string {
		return collectionRow(href, `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>`+
			`<D:displayname>`+name+`</D:displayname>`+
			`<C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`)
	}
	rows := row("/home/cal-1/", "Work")
	for i := 0; i < extra; i++ {
		rows += row(fmt.Sprintf("/home/other-%d/", i), fmt.Sprintf("Other %d", i))
	}
	return collectionMultistatus(rows)
}

// ctagBody is the recorded shape of a Depth-0 PROPFIND that reads only the
// collection CTag.
func ctagBody(ctag string) string {
	return collectionMultistatus(`<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
		`<CS:getctag>` + ctag + `</CS:getctag>` +
		`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)
}

func TestNormalizeCalendarColor(t *testing.T) {
	for _, test := range []struct {
		name string
		in   string
		want string
	}{
		{"six digits gain full alpha", "#1f6feb", "#1F6FEBFF"},
		{"eight digits are kept", "#2C6BB0FF", "#2C6BB0FF"},
		{"lowercase is upper cased", "#ff383c80", "#FF383C80"},
		{"surrounding space is ignored", "  #0088FFAA  ", "#0088FFAA"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := NormalizeCalendarColor(test.in)
			if err != nil {
				t.Fatalf("NormalizeCalendarColor(%q): %v", test.in, err)
			}
			if got != test.want {
				t.Fatalf("NormalizeCalendarColor(%q) = %q, want %q", test.in, got, test.want)
			}
		})
	}
	for _, bad := range []string{
		"", "red", "RED", "#12345", "#1234567", "#123456789", "1F6FEB", "#GGGGGG",
		"#1f6febff0", "#1F6FEB\n", "#1F6FEB;", "rgb(1,2,3)",
	} {
		if got, err := NormalizeCalendarColor(bad); err == nil {
			t.Fatalf("NormalizeCalendarColor(%q) = %q, want an error", bad, got)
		}
	}
}

func TestCreateCalendarSendsMeasuredMKCalendar(t *testing.T) {
	doer := &collectionsDoer{status: http.StatusCreated}
	client := initializedSecurityClient(doer)
	order := 3
	path, err := client.CreateCalendar(context.Background(), &NewCalendar{Name: "Work", Color: "#1f6feb", Order: &order})
	if err != nil {
		t.Fatalf("CreateCalendar: %v", err)
	}
	if doer.method != "MKCALENDAR" {
		t.Fatalf("method = %q, want MKCALENDAR", doer.method)
	}
	if !strings.HasPrefix(path, "/home/") || !strings.HasSuffix(path, "/") {
		t.Fatalf("path = %q, want a collection under the home set", path)
	}
	if doer.path != path {
		t.Fatalf("requested path = %q, want %q", doer.path, path)
	}
	for _, want := range []string{
		`<D:displayname>Work</D:displayname>`,
		`<C:comp name="VEVENT"/>`,
		`<IC:calendar-color>#1F6FEBFF</IC:calendar-color>`,
		`<IC:calendar-order>3</IC:calendar-order>`,
	} {
		if !strings.Contains(doer.body, want) {
			t.Fatalf("MKCALENDAR body omits %s: %s", want, doer.body)
		}
	}
	if strings.Contains(doer.body, "VTODO") {
		t.Fatalf("MKCALENDAR body must request only VEVENT: %s", doer.body)
	}
}

func TestCreateCalendarEscapesDisplayName(t *testing.T) {
	doer := &collectionsDoer{status: http.StatusCreated}
	client := initializedSecurityClient(doer)
	if _, err := client.CreateCalendar(context.Background(), &NewCalendar{Name: `A & B <C>`}); err != nil {
		t.Fatalf("CreateCalendar: %v", err)
	}
	if !strings.Contains(doer.body, `<D:displayname>A &amp; B &lt;C&gt;</D:displayname>`) {
		t.Fatalf("display name is not XML escaped: %s", doer.body)
	}
	if strings.Contains(doer.body, "<C>") {
		t.Fatalf("display name injected an element: %s", doer.body)
	}
}

func TestCreateCalendarRefusesInvalidInput(t *testing.T) {
	for _, test := range []struct {
		name string
		nc   *NewCalendar
	}{
		{"nil", nil},
		{"empty name", &NewCalendar{}},
		{"blank name", &NewCalendar{Name: "   "}},
		{"newline name", &NewCalendar{Name: "a\nb"}},
		{"too long name", &NewCalendar{Name: strings.Repeat("n", MaxCalendarNameLen+1)}},
		{"color name", &NewCalendar{Name: "Work", Color: "red"}},
		{"short color", &NewCalendar{Name: "Work", Color: "#12345"}},
		{"negative order", &NewCalendar{Name: "Work", Order: intPtr(-1)}},
		{"large order", &NewCalendar{Name: "Work", Order: intPtr(MaxCalendarOrder + 1)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			doer := &collectionsDoer{status: http.StatusCreated}
			client := initializedSecurityClient(doer)
			if _, err := client.CreateCalendar(context.Background(), test.nc); err == nil {
				t.Fatal("CreateCalendar accepted invalid input")
			}
			if doer.method != "" {
				t.Fatalf("invalid input reached the network: %s %s", doer.method, doer.path)
			}
		})
	}
}

func TestCreateCalendarClassifiesRefusedStatus(t *testing.T) {
	doer := &collectionsDoer{status: http.StatusForbidden}
	client := initializedSecurityClient(doer)
	_, err := client.CreateCalendar(context.Background(), &NewCalendar{Name: "Work"})
	requireICloudCode(t, err, CodeForbidden)
}

func TestCreateCalendarTransportFailureIsOutcomeUnknown(t *testing.T) {
	client := initializedSecurityClient(calendarDoerFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	}))
	client.http = NewRetryClassifier(client.http)
	_, err := client.CreateCalendar(context.Background(), &NewCalendar{Name: "Work"})
	requireICloudCode(t, err, CodeOutcomeUnknown)
}

func TestUpdateCalendarSendsMeasuredPropPatch(t *testing.T) {
	doer := &collectionsDoer{status: 207, reply: collectionMultistatus(
		`<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
			`<D:displayname></D:displayname><IC:calendar-color/>` +
			`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`)}
	client := initializedSecurityClient(doer)
	if err := client.UpdateCalendar(context.Background(), "/home/cal-1/", &CalendarUpdate{
		Name: strPtr("Renamed"), Color: strPtr("#2c6bb0"), Order: intPtr(7),
	}); err != nil {
		t.Fatalf("UpdateCalendar: %v", err)
	}
	if doer.method != "PROPPATCH" {
		t.Fatalf("method = %q, want PROPPATCH", doer.method)
	}
	for _, want := range []string{
		`<D:displayname>Renamed</D:displayname>`,
		`<IC:calendar-color>#2C6BB0FF</IC:calendar-color>`,
		`<IC:calendar-order>7</IC:calendar-order>`,
	} {
		if !strings.Contains(doer.body, want) {
			t.Fatalf("PROPPATCH body omits %s: %s", want, doer.body)
		}
	}
}

func TestUpdateCalendarRefusesFailedPropertyStatus(t *testing.T) {
	doer := &collectionsDoer{status: 207, reply: collectionMultistatus(
		`<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
			`<D:displayname></D:displayname>` +
			`</D:prop><D:status>HTTP/1.1 403 Forbidden</D:status></D:propstat></D:response>`)}
	client := initializedSecurityClient(doer)
	err := client.UpdateCalendar(context.Background(), "/home/cal-1/", &CalendarUpdate{Name: strPtr("Renamed")})
	requireICloudCode(t, err, CodePartialFailure)
}

func TestUpdateCalendarRefusesEmptyOrInvalidUpdate(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		up   *CalendarUpdate
	}{
		{"nil update", "/home/cal-1/", nil},
		{"empty update", "/home/cal-1/", &CalendarUpdate{}},
		{"blank name", "/home/cal-1/", &CalendarUpdate{Name: strPtr("  ")}},
		{"bad color", "/home/cal-1/", &CalendarUpdate{Color: strPtr("blue")}},
		{"bad order", "/home/cal-1/", &CalendarUpdate{Order: intPtr(-5)}},
		{"path outside home", "/other/cal-1/", &CalendarUpdate{Name: strPtr("Renamed")}},
		{"home set itself", "/home/", &CalendarUpdate{Name: strPtr("Renamed")}},
	} {
		t.Run(test.name, func(t *testing.T) {
			doer := &collectionsDoer{status: 207}
			client := initializedSecurityClient(doer)
			if err := client.UpdateCalendar(context.Background(), test.path, test.up); err == nil {
				t.Fatal("UpdateCalendar accepted invalid input")
			}
			if doer.method != "" {
				t.Fatalf("invalid input reached the network: %s %s", doer.method, doer.path)
			}
		})
	}
}

func TestDeleteCalendarRequiresMatchingConfirmName(t *testing.T) {
	doer := &collectionsDoer{replies: deletePreflightReplies(preflightBody, homeListingBody(1), "ctag-1", "ctag-1")}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Personal"})
	requireICloudCode(t, err, CodeValidation)
	if doer.method == http.MethodDelete {
		t.Fatalf("a refused confirmation must stop before DELETE, got %q", doer.method)
	}
	if doer.calls != 2 {
		t.Fatalf("the delete read the collection %d times, want the CTag and the preflight", doer.calls)
	}
}

func TestDeleteCalendarRefusesNonEmptyCalendar(t *testing.T) {
	doer := &collectionsDoer{replies: deletePreflightReplies(preflightBody, homeListingBody(1), "ctag-1", "ctag-1")}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Work"})
	requireICloudCode(t, err, CodeConflict)
	if doer.method == http.MethodDelete {
		t.Fatalf("a refused delete must stop before DELETE, got %q", doer.method)
	}
	typed := AsICloudError(err)
	if typed == nil || typed.Details["eventCount"] != "1" {
		t.Fatalf("details do not report the event count: %#v", typed)
	}
}

// deletePreflightReplies builds the reads of one calendar delete in the order
// the client performs them: the CTag before the count, the Depth-1 preflight,
// the home-set listing that counts the remaining event calendars, and the CTag
// read before the DELETE.
func deletePreflightReplies(preflight, homeListing, ctagBefore, ctagAfter string) []collectionsReply {
	replies := []collectionsReply{
		{status: 207, body: ctagBody(ctagBefore)},
		{status: 207, body: collectionMultistatus(preflight)},
	}
	// A collection that does not support events skips the home-set listing.
	if homeListing != "" {
		replies = append(replies, collectionsReply{status: 207, body: homeListing})
	}
	return append(replies, collectionsReply{status: 207, body: ctagBody(ctagAfter)})
}

func TestDeleteCalendarWithDeleteEventsUsesDepthInfinity(t *testing.T) {
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(preflightBody, homeListingBody(1), "ctag-1", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	result, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{
		ConfirmName: "Work", DeleteEvents: true,
	})
	if err != nil {
		t.Fatalf("DeleteCalendar: %v", err)
	}
	if doer.method != http.MethodDelete || doer.path != "/home/cal-1/" {
		t.Fatalf("request = %s %s, want DELETE /home/cal-1/", doer.method, doer.path)
	}
	if doer.depth != "infinity" {
		t.Fatalf("Depth = %q, want infinity", doer.depth)
	}
	if result.EventCount != 1 || result.Name != "Work" || !result.Deleted {
		t.Fatalf("result = %#v", result)
	}
}

func TestDeleteCalendarOfEmptyCalendarNeedsNoFlag(t *testing.T) {
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(emptyPreflightBody, homeListingBody(1), "ctag-1", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	if _, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Work"}); err != nil {
		t.Fatalf("DeleteCalendar: %v", err)
	}
	if doer.method != http.MethodDelete {
		t.Fatalf("method = %q, want DELETE", doer.method)
	}
}

func TestDeleteCalendarDryRunEmitsNoDeletion(t *testing.T) {
	doer := &collectionsDoer{replies: deletePreflightReplies(preflightBody, homeListingBody(1), "ctag-1", "ctag-1")}
	client := initializedSecurityClient(doer)
	result, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{
		ConfirmName: "Work", DeleteEvents: true, DryRun: true,
	})
	if err != nil {
		t.Fatalf("DeleteCalendar: %v", err)
	}
	if doer.method == http.MethodDelete {
		t.Fatalf("dry run sent %q", doer.method)
	}
	if result.Deleted || !result.WouldMutate || result.EventCount != 1 {
		t.Fatalf("result = %#v", result)
	}
}

// TestDeleteCalendarRefusesAChangedCalendar proves the CTag re-check: an event
// created between the count and the DELETE stops the delete with the conflict
// code and no DELETE request.
func TestDeleteCalendarRefusesAChangedCalendar(t *testing.T) {
	doer := &collectionsDoer{replies: deletePreflightReplies(emptyPreflightBody, homeListingBody(1), "ctag-1", "ctag-2")}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Work"})
	requireICloudCode(t, err, CodeConflict)
	typed := AsICloudError(err)
	if typed.Details["reason"] != "calendar_changed" || typed.Details["reconciliation"] == "" {
		t.Fatalf("details do not explain the change: %#v", typed.Details)
	}
	if doer.method == http.MethodDelete {
		t.Fatal("a changed calendar was deleted anyway")
	}
}

// TestDeleteCalendarReadsTheCTagBeforeTheCount proves the order that makes the
// check meaningful: a CTag read after the count would already contain a change
// the count missed.
func TestDeleteCalendarReadsTheCTagBeforeTheCount(t *testing.T) {
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(preflightBody, homeListingBody(1), "ctag-1", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	if _, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{
		ConfirmName: "Work", DeleteEvents: true,
	}); err != nil {
		t.Fatalf("DeleteCalendar: %v", err)
	}
	want := []string{"0", "1", "1", "0", "infinity"}
	if len(doer.depths) != len(want) {
		t.Fatalf("request depths = %v, want %v", doer.depths, want)
	}
	for i := range want {
		if doer.depths[i] != want[i] {
			t.Fatalf("request depths = %v, want %v", doer.depths, want)
		}
	}
	if !strings.Contains(doer.bodies[0], "getctag") || strings.Contains(doer.bodies[0], "displayname") {
		t.Fatalf("the first request does not read only the CTag: %s", doer.bodies[0])
	}
	if !strings.Contains(doer.bodies[3], "getctag") || strings.Contains(doer.bodies[3], "displayname") {
		t.Fatalf("the last read does not read only the CTag: %s", doer.bodies[3])
	}
}

// TestDeleteCalendarRefusesWithoutACTag proves the fail-closed path: without
// the collection CTag this server cannot confirm that the count is current.
func TestDeleteCalendarRefusesWithoutACTag(t *testing.T) {
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(emptyPreflightBody, homeListingBody(1), "", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Work"})
	requireICloudCode(t, err, CodeProtocolError)
	if AsICloudError(err).Details["reconciliation"] == "" {
		t.Fatal("no reconciliation guidance for a missing CTag")
	}
	if doer.method == http.MethodDelete {
		t.Fatal("a calendar without a CTag was deleted")
	}
}

// TestDeleteCalendarRefusesTheLastEventCalendar proves the last-calendar rule:
// the account has no server-designated default calendar, so the server refuses
// to delete the only collection that holds events.
func TestDeleteCalendarRefusesTheLastEventCalendar(t *testing.T) {
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(emptyPreflightBody, homeListingBody(0), "ctag-1", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Work"})
	requireICloudCode(t, err, CodeConflict)
	typed := AsICloudError(err)
	if typed.Details["reason"] != "last_calendar" || typed.Details["reconciliation"] == "" {
		t.Fatalf("details do not explain the last calendar: %#v", typed.Details)
	}
	if doer.method == http.MethodDelete {
		t.Fatal("the last event calendar was deleted")
	}
}

// TestDeleteCalendarRefusesTheLastEventCalendarOnADryRun proves a dry run
// reports the refusal instead of a silent wouldMutate.
func TestDeleteCalendarRefusesTheLastEventCalendarOnADryRun(t *testing.T) {
	doer := &collectionsDoer{replies: []collectionsReply{
		{status: 207, body: ctagBody("ctag-1")},
		{status: 207, body: collectionMultistatus(emptyPreflightBody)},
		{status: 207, body: homeListingBody(0)},
	}}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{
		ConfirmName: "Work", DryRun: true,
	})
	requireICloudCode(t, err, CodeConflict)
	if AsICloudError(err).Details["reason"] != "last_calendar" {
		t.Fatalf("a dry run did not report the last calendar: %#v", AsICloudError(err).Details)
	}
}

// TestDeleteCalendarAllowsAVtodoCollection proves the rule applies only to a
// collection that holds events.
func TestDeleteCalendarAllowsAVtodoCollection(t *testing.T) {
	vtodoPreflight := `<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
		`<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>` +
		`<D:displayname>Tasks</D:displayname>` +
		`<C:supported-calendar-component-set><C:comp name="VTODO"/></C:supported-calendar-component-set>` +
		`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(vtodoPreflight, "", "ctag-1", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	if _, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Tasks"}); err != nil {
		t.Fatalf("DeleteCalendar: %v", err)
	}
	if doer.method != http.MethodDelete {
		t.Fatalf("method = %q, want DELETE", doer.method)
	}
	if doer.calls != 4 {
		t.Fatalf("a task collection made %d requests, want two CTag reads, the preflight, and the DELETE", doer.calls)
	}
}

// TestDeleteCalendarTreatsAnUnknownComponentSetAsEventCalendar proves the
// conservative side: without a component set the collection is protected.
func TestDeleteCalendarTreatsAnUnknownComponentSetAsEventCalendar(t *testing.T) {
	unknown := `<D:response><D:href>/home/cal-1/</D:href><D:propstat><D:prop>` +
		`<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>` +
		`<D:displayname>Work</D:displayname>` +
		`</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
	doer := &collectionsDoer{replies: append(
		deletePreflightReplies(unknown, homeListingBody(0), "ctag-1", "ctag-1"),
		collectionsReply{status: http.StatusNoContent},
	)}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/cal-1/", &DeleteCalendarOptions{ConfirmName: "Work"})
	requireICloudCode(t, err, CodeConflict)
	if AsICloudError(err).Details["reason"] != "last_calendar" {
		t.Fatalf("an unknown component set was not protected: %#v", AsICloudError(err).Details)
	}
	if doer.method == http.MethodDelete {
		t.Fatal("a collection with an unknown component set was deleted")
	}
}

func TestDeleteCalendarRefusesMissingCollection(t *testing.T) {
	doer := &collectionsDoer{status: http.StatusNotFound}
	client := initializedSecurityClient(doer)
	_, err := client.DeleteCalendar(context.Background(), "/home/missing/", &DeleteCalendarOptions{ConfirmName: "Work"})
	requireICloudCode(t, err, CodeNotFound)
}

func TestDeleteCalendarRefusesInvalidInput(t *testing.T) {
	for _, test := range []struct {
		name string
		path string
		opts *DeleteCalendarOptions
	}{
		{"nil options", "/home/cal-1/", nil},
		{"empty confirm name", "/home/cal-1/", &DeleteCalendarOptions{}},
		{"path traversal", "/home/../etc/", &DeleteCalendarOptions{ConfirmName: "Work"}},
		{"path outside home", "/elsewhere/cal/", &DeleteCalendarOptions{ConfirmName: "Work"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			doer := &collectionsDoer{status: http.StatusNoContent}
			client := initializedSecurityClient(doer)
			if _, err := client.DeleteCalendar(context.Background(), test.path, test.opts); err == nil {
				t.Fatal("DeleteCalendar accepted invalid input")
			}
			if doer.method != "" {
				t.Fatalf("invalid input reached the network: %s %s", doer.method, doer.path)
			}
		})
	}
}

func TestListCalendarsReportsOrder(t *testing.T) {
	rows := collectionRow("/home/cal-1/", `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>`+
		`<D:displayname>Work</D:displayname><IC:calendar-color>#1F6FEBFF</IC:calendar-color>`+
		`<IC:calendar-order>1011</IC:calendar-order>`+
		`<C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`) +
		collectionRow("/home/cal-2/", `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>`+
			`<D:displayname>No order</D:displayname>`)
	doer := &collectionsDoer{status: 207, reply: collectionMultistatus(rows)}
	client := initializedSecurityClient(doer)
	calendars, err := client.ListCalendars(context.Background())
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if len(calendars) != 2 {
		t.Fatalf("count = %d, want 2", len(calendars))
	}
	if calendars[0].Order != 1011 {
		t.Fatalf("order = %d, want 1011", calendars[0].Order)
	}
	if calendars[1].Order != 0 {
		t.Fatalf("missing order = %d, want 0", calendars[1].Order)
	}
}

func TestListCalendarsReportsMeasuredCollectionProperties(t *testing.T) {
	rows := collectionRow("/home/cal-1/", `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>`+
		`<D:displayname>Work</D:displayname>`+
		`<D:quota-available-bytes>1071634508</D:quota-available-bytes>`+
		`<C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`+
		`<C:calendar-timezone>BEGIN:VCALENDAR`+"\n"+`BEGIN:VTIMEZONE`+"\n"+`TZID:Europe/Paris`+"\n"+`END:VTIMEZONE`+"\n"+`END:VCALENDAR</C:calendar-timezone>`)
	doer := &collectionsDoer{status: 207, reply: collectionMultistatus(rows)}
	client := initializedSecurityClient(doer)
	calendars, err := client.ListCalendars(context.Background())
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if len(calendars) != 1 {
		t.Fatalf("count = %d, want 1", len(calendars))
	}
	cal := calendars[0]
	if cal.QuotaAvailableBytes != 1071634508 {
		t.Fatalf("quota = %d", cal.QuotaAvailableBytes)
	}
	if cal.Timezone != "Europe/Paris" {
		t.Fatalf("timezone = %q, want Europe/Paris", cal.Timezone)
	}
	if len(cal.Components) != 1 || cal.Components[0] != "VEVENT" {
		t.Fatalf("components = %v", cal.Components)
	}
}

func TestListCalendarsRefusesUnparsableQuota(t *testing.T) {
	rows := collectionRow("/home/cal-1/", `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype>`+
		`<D:displayname>Work</D:displayname><D:quota-available-bytes>-1</D:quota-available-bytes>`)
	doer := &collectionsDoer{status: 207, reply: collectionMultistatus(rows)}
	client := initializedSecurityClient(doer)
	calendars, err := client.ListCalendars(context.Background())
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	if calendars[0].QuotaAvailableBytes != 0 {
		t.Fatalf("negative quota was reported: %d", calendars[0].QuotaAvailableBytes)
	}
}

func strPtr(value string) *string { return &value }
func intPtr(value int) *int       { return &value }
