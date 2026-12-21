package mcptools

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/emersion/go-vcard"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

// contractPhotoBase64 is a minimal PNG-signature payload used by the Contacts
// photo contract fixtures.
const contractPhotoBase64 = "iVBORw0KGgoAAAAAAAAAAA=="

const contractCalendar = "/cal/allowed/"
const contractBookPath = "/books/main/"
const contractETag = `"v1"`

// The synthetic backend reports these WebDAV sync tokens (RFC 6578). The
// baseline one is read with a Depth-0 PROPFIND, the next one comes back on a
// sync-collection REPORT.
const contractSyncBaseline = "contract-sync-1"
const contractCollectionCTag = "contract-ctag-1"
const contractSyncNext = "contract-sync-2"

// contractSyncToken seals the baseline token the way the Calendar client does,
// so a fixture can present a token this process accepts.
// contractOtherCalendarToken seals the baseline token for another calendar, so
// a fixture can prove the client refuses a token that is not its own.
func contractOtherCalendarToken() string {
	token, err := synctoken.Seal("/cal/other", contractSyncBaseline)
	if err != nil {
		panic(err)
	}
	return token
}

func contractSyncToken() string {
	token, err := synctoken.Seal(strings.TrimSuffix(contractCalendar, "/"), contractSyncBaseline)
	if err != nil {
		panic(err)
	}
	return token
}

// contractContinuation seals a continuation cursor that continues the same
// window. The cursor name orders before every fixture object, so a page
// delivers the whole change set.
func contractContinuation() string {
	cursor, err := synctoken.SealCursor(strings.TrimSuffix(contractCalendar, "/"), synctoken.Cursor{
		From:  contractSyncBaseline,
		To:    contractSyncNext,
		After: "/cal/0.ics",
	})
	if err != nil {
		panic(err)
	}
	return cursor
}

type contractDAVBackend struct {
	mu               sync.Mutex
	card             bool
	objects          map[string]string
	collections      map[string]string
	requests         []contractDAVRequest
	mutations        int
	collection       string
	failureStatus    int
	extraCollections []string
}

type contractDAVRequest struct{ Method, Path, Body, IfMatch, IfNoneMatch string }

func newContractDAV(card bool) *contractDAVBackend {
	b := &contractDAVBackend{card: card, objects: map[string]string{}, collections: map[string]string{"": "Synthetic"}, collection: contractCalendar}
	if card {
		b.collection = contractBookPath
	}
	b.collections[contractCalendar] = "Synthetic"
	b.collections[contractBookPath] = "Synthetic"
	if card {
		b.objects[contractBookPath+"opaque.vcf"] = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:contact\r\nFN:Synthetic Person\r\nN:Person;Synthetic;;;\r\nEMAIL:reply@example.invalid\r\nTEL:+331234\r\nNOTE:Original notes\r\nPHOTO;ENCODING=b;TYPE=PNG:" + contractPhotoBase64 + "\r\nEND:VCARD\r\n"
		b.objects[contractBookPath+"opaque-group.vcf"] = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:group\r\nFN:Synthetic Group\r\nN:Synthetic Group;;;;\r\nX-ADDRESSBOOKSERVER-KIND:group\r\nX-ADDRESSBOOKSERVER-MEMBER:urn:uuid:contact\r\nEND:VCARD\r\n"
	} else {
		b.objects[contractCalendar+"event.ics"] = strings.ReplaceAll("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//Contract fixture//EN\nBEGIN:VEVENT\nUID:event\nDTSTAMP:20260701T000000Z\nDTSTART:20260701T100000Z\nDTEND:20260701T110000Z\nSUMMARY:Synthetic event\nLOCATION:Room\nDESCRIPTION:Original notes\nSTATUS:CONFIRMED\nTRANSP:OPAQUE\nRRULE:FREQ=DAILY;COUNT=2\nEND:VEVENT\nEND:VCALENDAR\n", "\n", "\r\n")
	}
	return b
}

func contractEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
func contractMulti(rows string) string {
	return `<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="urn:ietf:params:xml:ns:carddav" xmlns:CS="http://calendarserver.org/ns/">` + rows + `</D:multistatus>`
}
func contractRow(href, props string) string {
	return `<D:response><D:href>` + contractEscape(href) + `</D:href><D:propstat><D:prop>` + props + `</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`
}

func (b *contractDAVBackend) Do(req *http.Request) (*http.Response, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var data []byte
	if req.Body != nil {
		var err error
		data, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	body := string(data)
	path := req.URL.Path
	b.requests = append(b.requests, contractDAVRequest{req.Method, path, body, req.Header.Get("If-Match"), req.Header.Get("If-None-Match")})
	response := func(status int, body string) *http.Response {
		contentType := "application/xml"
		if req.Method == http.MethodGet {
			contentType = "text/calendar; charset=utf-8"
			if b.card {
				contentType = "text/vcard; charset=utf-8"
			}
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}, "Etag": []string{contractETag}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}
	}
	expectedHost := "caldav.icloud.com"
	if b.card {
		expectedHost = "contacts.icloud.com"
	}
	if req.URL.Scheme != "https" || req.URL.Host != expectedHost {
		return nil, fmt.Errorf("unexpected synthetic DAV authority")
	}
	if b.failureStatus != 0 {
		return response(b.failureStatus, ""), nil
	}
	switch req.Method {
	case "PROPFIND":
		switch path {
		case "/":
			return response(207, contractMulti(contractRow("/", `<D:current-user-principal><D:href>/principal/</D:href></D:current-user-principal>`))), nil
		case "/principal/":
			prop := `<C:calendar-home-set><D:href>/cal/</D:href></C:calendar-home-set>`
			if b.card {
				prop = `<A:addressbook-home-set><D:href>/books/</D:href></A:addressbook-home-set>`
			}
			return response(207, contractMulti(contractRow(path, prop))), nil
		case "/cal/":
			props := `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype><D:displayname>Synthetic</D:displayname><C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>`
			rows := contractRow(b.collection, props)
			for _, extra := range b.extraCollections {
				rows += contractRow(extra, props)
			}
			// MKCALENDAR adds a collection that the home listing then shows
			// under the display name the request carried.
			created := make([]string, 0, len(b.collections))
			for key := range b.collections {
				if strings.HasPrefix(key, "/cal/") && key != "/cal/" && key != b.collection {
					created = append(created, key)
				}
			}
			sort.Strings(created)
			for _, key := range created {
				rows += contractRow(key, strings.ReplaceAll(props, "<D:displayname>Synthetic</D:displayname>", "<D:displayname>"+contractEscape(b.collections[key])+"</D:displayname>"))
			}
			return response(207, contractMulti(rows)), nil
		case contractBookPath:
			return response(207, contractMulti(contractRow(contractBookPath, `<D:sync-token>contract-sync-1</D:sync-token>`))), nil
		case "/books/":
			props := `<D:resourcetype><D:collection/><A:addressbook/></D:resourcetype><D:displayname>Synthetic</D:displayname><A:supported-address-data><A:address-data-type content-type="text/vcard" version="3.0"/></A:supported-address-data>`
			rows := contractRow(contractBookPath, props)
			for _, extra := range b.extraCollections {
				rows += contractRow(extra, strings.ReplaceAll(props, "Synthetic", "Other"))
			}
			return response(207, contractMulti(rows)), nil
		}
		// Depth-0/1 PROPFIND on one calendar collection: the collection itself
		// plus its member resources. delete_calendar uses it to read the
		// display name and count events.
		if strings.HasPrefix(path, "/cal/") && strings.HasSuffix(path, "/") {
			collection := path
			rows := contractRow(collection, `<D:resourcetype><D:collection/><C:calendar/></D:resourcetype><D:displayname>`+b.collectionName(collection)+`</D:displayname><D:getetag>`+contractEscape(contractETag)+`</D:getetag><D:sync-token>`+contractSyncBaseline+`</D:sync-token>`+
				`<CS:getctag>`+contractCollectionCTag+`</CS:getctag>`)
			keys := make([]string, 0, len(b.objects))
			for key := range b.objects {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if strings.HasPrefix(key, collection) {
					rows += contractRow(key, `<D:getetag>`+contractEscape(contractETag)+`</D:getetag>`)
				}
			}
			return response(207, contractMulti(rows)), nil
		}
	case "REPORT":
		if strings.Contains(body, "sync-collection") {
			if path != b.collection && path+"/" != b.collection {
				return response(404, ""), nil
			}
			// RFC 6578 shape: the changed members, then one new token. A sync
			// token the client did not keep would come back as 403 with
			// <D:valid-sync-token/>, which the client maps to
			// sync_token_invalid.
			if !strings.Contains(body, contractSyncBaseline) {
				return response(403, `<D:error xmlns:D="DAV:"><D:valid-sync-token/></D:error>`), nil
			}
			keys := make([]string, 0, len(b.objects))
			for key := range b.objects {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			var rows strings.Builder
			for _, key := range keys {
				if !strings.HasPrefix(key, path) {
					continue
				}
				property := "C:calendar-data"
				if b.card {
					property = "A:address-data"
				}
				rows.WriteString(contractRow(key, `<D:getetag>`+contractEscape(contractETag)+`</D:getetag><`+property+`>`+contractEscape(b.objects[key])+`</`+property+`>`))
			}
			if b.card {
				// CardDAV reports a removed member by href only, with no
				// address data.
				rows.WriteString(`<D:response><D:href>` + contractBookPath + `gone.vcf</D:href><D:status>HTTP/1.1 404 Not Found</D:status></D:response>`)
			}
			rows.WriteString(`<D:sync-token>` + contractSyncNext + `</D:sync-token>`)
			return response(207, contractMulti(rows.String())), nil
		}
		collection := b.collection
		property := "C:calendar-data"
		if b.card {
			property = "A:address-data"
		}
		permitted := path == collection
		for _, extra := range b.extraCollections {
			permitted = permitted || path == extra
		}
		if _, made := b.collections[path]; made && strings.HasPrefix(path, "/cal/") && path != "/cal/" {
			permitted = true
		}
		if !permitted {
			return response(404, ""), nil
		}
		keys := make([]string, 0, len(b.objects))
		for key := range b.objects {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var rows strings.Builder
		lookup := ""
		decoder := xml.NewDecoder(strings.NewReader(body))
		uidFilter := false
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			if start, ok := token.(xml.StartElement); ok {
				if start.Name.Local == "prop-filter" {
					uidFilter = false
					for _, a := range start.Attr {
						if a.Name.Local == "name" && a.Value == "UID" {
							uidFilter = true
						}
					}
				}
				if start.Name.Local == "text-match" && uidFilter {
					_ = decoder.DecodeElement(&lookup, &start)
				}
			}
		}
		for _, key := range keys {
			if !strings.HasPrefix(key, path) {
				continue
			}
			if b.card && lookup != "" {
				card, err := vcard.NewDecoder(strings.NewReader(b.objects[key])).Decode()
				if err != nil {
					return nil, err
				}
				if card.Value(vcard.FieldUID) != lookup {
					continue
				}
			}
			rows.WriteString(contractRow(key, `<D:getetag>`+contractEscape(contractETag)+`</D:getetag><`+property+`>`+contractEscape(b.objects[key])+`</`+property+`>`))
		}
		return response(207, contractMulti(rows.String())), nil
	case http.MethodGet:
		if object, ok := b.objects[path]; ok {
			return response(200, object), nil
		}
		return response(404, ""), nil
	case http.MethodPut:
		_, exists := b.objects[path]
		if exists && req.Header.Get("If-Match") != contractETag || !exists && req.Header.Get("If-None-Match") != "*" {
			return response(412, ""), nil
		}
		b.mutations++
		b.objects[path] = body
		status := 201
		if exists {
			status = 204
		}
		return response(status, ""), nil
	case "MKCALENDAR":
		if !strings.HasPrefix(path, "/cal/") {
			return response(403, ""), nil
		}
		if !strings.Contains(body, `name="VEVENT"`) {
			return nil, fmt.Errorf("synthetic MKCALENDAR without a VEVENT component set")
		}
		b.mutations++
		b.collections[path] = "Synthetic"
		if match := regexp.MustCompile(`displayname[^>]*>([^<]*)<`).FindStringSubmatch(body); match != nil {
			b.collections[path] = html.UnescapeString(match[1])
		}
		return response(201, ""), nil
	case "PROPPATCH":
		if _, ok := b.collections[path]; !ok && path != b.collection {
			return response(404, ""), nil
		}
		b.mutations++
		// One 200 propstat, as the recorded iCloud answer carries one status
		// per property.
		return response(207, contractMulti(contractRow(path, `<D:displayname></D:displayname>`))), nil
	case http.MethodDelete:
		if strings.HasSuffix(path, "/") {
			if _, ok := b.collections[path]; !ok && path != b.collection {
				return response(404, ""), nil
			}
			b.mutations++
			delete(b.collections, path)
			for key := range b.objects {
				if strings.HasPrefix(key, path) {
					delete(b.objects, key)
				}
			}
			return response(204, ""), nil
		}
		if _, exists := b.objects[path]; !exists {
			return response(404, ""), nil
		}
		if req.Header.Get("If-Match") != contractETag {
			return response(412, ""), nil
		}
		b.mutations++
		delete(b.objects, path)
		return response(204, ""), nil
	}
	return nil, fmt.Errorf("unexpected synthetic DAV request %s %s", req.Method, path)
}

func (b *contractDAVBackend) snapshot() map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	return map[string]any{"requests": append([]contractDAVRequest(nil), b.requests...), "mutations": b.mutations}
}

// collectionName returns the display name of one synthetic collection. The
// default collection answers "Synthetic", as the home listing does.
func (b *contractDAVBackend) collectionName(path string) string {
	if name, ok := b.collections[path]; ok && name != "" {
		return name
	}
	return "Synthetic"
}
