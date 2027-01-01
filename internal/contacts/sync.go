package contacts

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"

	"github.com/emersion/go-vcard"
)

const (
	// MaxSyncChanges bounds one page of incremental change results. CardDAV
	// ignores DAV:limit, so the client bounds the page itself and pages the
	// rest with a continuation.
	MaxSyncChanges = 200

	// maxSyncResponses bounds the parsed responses of one sync report. The
	// client must read the whole change set before it can page it without
	// skipping an item, so this bound holds more than one page.
	maxSyncResponses = 4000

	// maxSyncHydrations bounds the cards that one change read resolves when the
	// server omits address-data. One multiget REPORT or, as a fallback, one GET
	// per card reads them.
	maxSyncHydrations = 25

	// maxServerSyncTokenBytes bounds one server sync token.
	maxServerSyncTokenBytes = 512

	// MaxSyncTokenLen bounds a sealed token accepted from a caller.
	MaxSyncTokenLen = 1024

	// MaxSyncContinuationLen bounds a sealed continuation accepted from a
	// caller. A continuation carries two server tokens and one resource name,
	// so it is larger than a token.
	MaxSyncContinuationLen = 16384
)

// syncRecovery is the fixed recovery rule for an invalid sync token.
const syncRecovery = "Call get_contact_changes without sync_token to take a new baseline, then do one full search_contacts read."

// syncPageAdvice tells the caller how to read the rest of a truncated page.
const syncPageAdvice = "The change set is larger than one page. Call get_contact_changes again with this continuation and the same address_book to read the next page; do not send sync_token with a continuation."

//nolint:gosec // G101: a protocol body, not a credential value.
const syncTokenPropfind = `<?xml version="1.0" encoding="UTF-8"?>
<D:propfind xmlns:D="DAV:"><D:prop><D:sync-token/></D:prop></D:propfind>`

// syncCollectionReport builds a level-1 sync-collection REPORT for one server
// token. CardDAV keeps address-data optional, so the report asks for it and the
// caller falls back to a bounded GET.
func syncCollectionReport(serverToken string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<D:sync-collection xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">` +
		`<D:sync-token>` + xmlEscape(serverToken) + `</D:sync-token>` +
		`<D:sync-level>1</D:sync-level>` +
		`<D:prop><D:getetag/><C:address-data/></D:prop>` +
		`</D:sync-collection>`
}

// bookSyncToken reads the current sync token of one address book. A baseline
// token names a point in time; it carries no change.
func (c *Client) bookSyncToken(ctx context.Context, book bookRecord) (string, error) {
	response, err := c.propfind(ctx, book.url, "0", syncTokenPropfind, 2)
	if err != nil {
		return "", err
	}
	if response.overflow || len(response.rows) != 1 {
		return "", newError(CodeProtocolError, 0, "Contacts sync-token lookup returned an unexpected response count")
	}
	prop := successfulProp(response.rows[0])
	if prop == nil {
		return "", newError(CodeProtocolError, 0, "Contacts sync-token lookup returned an incomplete result")
	}
	token := strings.TrimSpace(prop.SyncToken)
	if token == "" || len(token) > maxServerSyncTokenBytes {
		return "", newError(CodeProtocolError, 0, "Contacts returned an invalid sync token")
	}
	return token, nil
}

// multistatusSyncToken reads the root-level sync token of a sync report.
func multistatusSyncToken(data []byte) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	depth := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return "", newError(CodeProtocolError, 0, "Contacts sync report returned no sync token")
		}
		if err != nil {
			return "", newError(CodeProtocolError, 0, "Contacts returned malformed DAV XML")
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth != 2 || value.Name.Space != davNamespace || value.Name.Local != "sync-token" {
				continue
			}
			var raw string
			if err := decoder.DecodeElement(&raw, &value); err != nil {
				return "", newError(CodeProtocolError, 0, "Contacts returned malformed DAV XML")
			}
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" || len(trimmed) > maxServerSyncTokenBytes {
				return "", newError(CodeProtocolError, 0, "Contacts returned an invalid sync token")
			}
			return trimmed, nil
		case xml.EndElement:
			depth--
		}
	}
}

// statusCode parses the numeric code of a DAV status line.
func statusCode(status string) (int, bool) {
	if strings.ContainsAny(status, "\r\n") {
		return 0, false
	}
	fields := strings.Fields(status)
	if len(fields) < 2 {
		return 0, false
	}
	if major, _, ok := http.ParseHTTPVersion(fields[0]); !ok || major != 1 {
		return 0, false
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return code, true
}

// syncRowDeleted reports whether one sync response marks a removed resource.
func syncRowDeleted(row multiStatusResponse) (bool, error) {
	if status := strings.TrimSpace(row.Status); status != "" && !statusIsOK(status) {
		code, ok := statusCode(status)
		if !ok {
			return false, newError(CodeProtocolError, 0, "Contacts sync report returned an invalid status")
		}
		if code == http.StatusNotFound {
			return true, nil
		}
		return false, newError(CodePartialFailure, 0, "Contacts sync report returned an unexpected resource status")
	}
	if successfulProp(row) != nil {
		return false, nil
	}
	for _, propstat := range row.Propstats {
		if code, ok := statusCode(propstat.Status); ok && code == http.StatusNotFound {
			return true, nil
		}
	}
	return false, newError(CodePartialFailure, 0, "Contacts sync report returned an incomplete resource result")
}

// syncResourceName keeps the last segment of a resource href. A sync report
// names a removed resource by href only, so its UID is unknown.
func syncResourceName(target *url.URL) string {
	name := path.Base(target.EscapedPath())
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}
	return truncateUTF8(name, maxDisplayNameBytes)
}

// syncCard names one changed resource after a bounded GET. A body that does
// not decode returns a nil card and no error, so the caller flags the resource
// and the read continues.
func (c *Client) syncCard(ctx context.Context, book bookRecord, target *url.URL) (*cardView, string, bool, error) {
	header := make(http.Header)
	header.Set("Accept", "text/vcard")
	response, err := c.doDAV(ctx, http.MethodGet, target, header, nil, maxCardBytes, book.url)
	if err != nil {
		return nil, "", false, err
	}
	if response.Status == http.StatusNotFound {
		return nil, "", true, nil
	}
	if response.Status/100 != 2 {
		return nil, "", false, classifyDAVError(response, false)
	}
	if !urlWithin(response.URL, book.url, false) {
		return nil, "", false, newError(CodeProtocolError, 0, "contact GET resolved outside its address book")
	}
	card, _, raw, decodeErr := decodeRawCard(response.Body)
	etag, etagErr := strongETagFromHeader(response.Header)
	if etagErr != nil {
		return nil, "", false, newError(CodeProtocolError, response.Status, "contact GET returned an invalid ETag")
	}
	if decodeErr != nil {
		return nil, etag, false, nil
	}
	return &cardView{card: card, raw: raw}, etag, false, nil
}

// addressbookMultigetReport builds one RFC 6352 section 8.7 multiget REPORT
// for the given resources. Each href is the escaped path of a resource that a
// sync report named.
func addressbookMultigetReport(targets []*url.URL) string {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<C:addressbook-multiget xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">` +
		`<D:prop><D:getetag/><C:address-data/></D:prop>`)
	for _, target := range targets {
		body.WriteString(`<D:href>` + xmlEscape(target.EscapedPath()) + `</D:href>`)
	}
	body.WriteString(`</C:addressbook-multiget>`)
	return body.String()
}

// multigetCard is one resolved resource of a multiget answer.
type multigetCard struct {
	data string
	etag string
	gone bool
}

// multigetCards reads the given resources with one REPORT. An answer that does
// not hold a card, or a server that refuses the REPORT, leaves the resource out
// of the result, and the caller reads it with a GET. A response that breaks a
// rule of the protocol fails the read: a resource outside the address book, a
// resource that was not requested, a duplicate, or an invalid ETag. The
// response size limit and the redirect rule are those of every DAV request.
func (c *Client) multigetCards(ctx context.Context, book bookRecord, targets []*url.URL) (map[string]multigetCard, error) {
	header := make(http.Header)
	header.Set("Content-Type", `application/xml; charset="utf-8"`)
	header.Set("Depth", "1")
	response, err := c.doDAV(ctx, "REPORT", book.url, header, []byte(addressbookMultigetReport(targets)), maxReportBytes, book.url)
	if err != nil {
		var davErr *Error
		if errors.As(err, &davErr) && davErr.Code == CodePayloadTooLarge {
			return nil, nil
		}
		return nil, err
	}
	if response.Status != http.StatusMultiStatus {
		if response.Status == http.StatusUnauthorized || response.Status == http.StatusTooManyRequests {
			return nil, classifyDAVError(response, false)
		}
		return nil, nil
	}
	rows, overflow, err := decodeMultiStatus(response.Body, len(targets)+1)
	if err != nil || overflow {
		// The answer is not a usable multiget answer. The GET path still works.
		return nil, nil //nolint:nilerr // a malformed answer falls back to GET
	}
	requested := make(map[string]struct{}, len(targets))
	for _, target := range targets {
		requested[target.Path] = struct{}{}
	}
	cards := make(map[string]multigetCard, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Href) == "" {
			return nil, newError(CodeProtocolError, 0, "Contacts multiget returned a resource without an href")
		}
		target, err := resolveAndValidate(c, response.URL, row.Href)
		if err != nil {
			return nil, err
		}
		if !urlWithin(target, book.url, false) {
			return nil, newError(CodeProtocolError, 0, "Contacts multiget returned a resource outside its address book")
		}
		if _, ok := requested[target.Path]; !ok {
			return nil, newError(CodeProtocolError, 0, "Contacts multiget returned a resource that was not requested")
		}
		if _, dup := seen[target.Path]; dup {
			return nil, newError(CodeProtocolError, 0, "Contacts multiget returned a resource twice")
		}
		seen[target.Path] = struct{}{}
		if status := strings.TrimSpace(row.Status); status != "" && !statusIsOK(status) {
			if code, ok := statusCode(status); ok && code == http.StatusNotFound {
				cards[target.Path] = multigetCard{gone: true}
			}
			continue
		}
		prop := successfulProp(row)
		if prop == nil || !prop.AddressData.Present || strings.TrimSpace(prop.AddressData.Value) == "" {
			continue
		}
		etag, etagErr := strongETagFromResponse(row)
		if etagErr != nil {
			return nil, newError(CodeProtocolError, 0, "Contacts multiget returned an invalid ETag")
		}
		cards[target.Path] = multigetCard{data: prop.AddressData.Value, etag: etag}
	}
	return cards, nil
}

// multigetPending reads, with one multiget REPORT, the resources of this page
// that the hydration loop resolves: the first maxSyncHydrations changed cards
// without address-data inside the page window. It returns no result for fewer
// than two cards.
func (c *Client) multigetPending(ctx context.Context, book bookRecord, entries []contactSyncEntry, after string) (map[string]multigetCard, error) {
	var pending []*url.URL
	window := 0
	for _, entry := range entries {
		if entry.href <= after {
			continue
		}
		if window == MaxSyncChanges {
			break
		}
		window++
		if !entry.deleted && entry.data == "" && len(pending) < maxSyncHydrations {
			pending = append(pending, entry.target)
		}
	}
	if len(pending) < 2 {
		return nil, nil
	}
	return c.multigetCards(ctx, book, pending)
}

// hydratedCard names one changed resource. It uses the multiget answer when
// that holds the resource, and the bounded GET otherwise.
func (c *Client) hydratedCard(ctx context.Context, book bookRecord, target *url.URL, resolved map[string]multigetCard) (*cardView, string, bool, error) {
	got, ok := resolved[target.Path]
	if !ok {
		return c.syncCard(ctx, book, target)
	}
	if got.gone {
		return nil, "", true, nil
	}
	card, _, raw, decodeErr := decodeRawCard([]byte(got.data))
	if decodeErr != nil {
		return nil, got.etag, false, nil
	}
	return &cardView{card: card, raw: raw}, got.etag, false, nil
}

// contactSyncEntry is one changed resource of a sync page, kept in href order
// so two calls agree on what "the next item" means.
type contactSyncEntry struct {
	href    string
	target  *url.URL
	deleted bool
	data    string
	change  ContactChange
}

// contactTokenInvalid reports a sealed value this process did not issue, or one
// it issued for another address book.
func contactTokenInvalid(message string) *Error {
	err := newError(CodeSyncTokenInvalid, http.StatusForbidden, message)
	err.Reconciliation = syncRecovery
	return err
}

// GetContactChanges returns the changes of one address book since a sealed sync
// token or continuation. With neither it returns a baseline token and no
// change.
//
// A page holds at most MaxSyncChanges changes in resource-name order. When more
// remain, the page carries a continuation instead of a token. Each continuation
// call repeats the report from the token the read started from and delivers the
// resources that order after the last delivered one. The change set of one
// window can only grow while a caller pages, so no change is skipped:
//   - every change committed after the first report is caught by the next sync
//     from the token that report carried;
//   - a resource delivered on two pages, or on a page and in the next sync, is
//     harmless because each entry is the current state of one resource.
//
// The token and the continuation are bound to the address book and to this
// process.
func (c *Client) GetContactChanges(ctx context.Context, input *GetContactChangesInput) (ContactChanges, error) {
	if input == nil {
		return ContactChanges{}, validationError("contact change input is required")
	}
	if strings.TrimSpace(input.SyncToken) != "" && strings.TrimSpace(input.Continuation) != "" {
		return ContactChanges{}, validationError("sync_token and continuation cannot be combined: send the continuation alone to read the next page")
	}
	if len(input.SyncToken) > MaxSyncTokenLen {
		return ContactChanges{}, contactTokenInvalid("the sync_token is too long")
	}
	if len(input.Continuation) > MaxSyncContinuationLen {
		return ContactChanges{}, contactTokenInvalid("the continuation is too long")
	}
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return ContactChanges{}, err
	}
	identity := book.public.Identifier
	serverToken := ""
	after := ""
	sealToken := ""
	// Open the sealed value before the sync report: a value this process did
	// not seal, or sealed for another address book, is refused locally.
	if input.Continuation != "" {
		cursor, err := synctoken.OpenCursor(identity, input.Continuation)
		if err != nil {
			return ContactChanges{}, contactTokenInvalid("the continuation is not valid for this address book")
		}
		serverToken = cursor.From
		after = cursor.After
		// The page reports from the first token, so a later page hands the
		// caller the token of the first response: everything after it is
		// caught by the next sync.
		sealToken = cursor.To
	} else if input.SyncToken != "" {
		opened, err := synctoken.Open(identity, input.SyncToken)
		if err != nil {
			return ContactChanges{}, contactTokenInvalid("the sync_token is not valid for this address book")
		}
		serverToken = opened
	}
	if serverToken == "" {
		token, err := c.bookSyncToken(ctx, book)
		if err != nil {
			return ContactChanges{}, err
		}
		sealed, err := synctoken.Seal(identity, token)
		if err != nil {
			return ContactChanges{}, newError(CodeInternalError, 0, "failed to seal the Contacts sync token")
		}
		return ContactChanges{AddressBook: identity, Changes: []ContactChange{}, SyncToken: sealed}, nil
	}
	return c.contactSyncReport(ctx, book, serverToken, after, sealToken)
}

// contactSyncReport runs one sync-collection REPORT from serverToken, keeps the
// resources that order after the last delivered one, and bounds the page.
// sealToken, when set, is the token to return once the page is complete; it
// comes from the first report of a paged read, never from a later page.
func (c *Client) contactSyncReport(ctx context.Context, book bookRecord, serverToken, after, sealToken string) (ContactChanges, error) {
	header := make(http.Header)
	header.Set("Content-Type", `application/xml; charset="utf-8"`)
	header.Set("Depth", "1")
	response, err := c.doDAV(ctx, "REPORT", book.url, header, []byte(syncCollectionReport(serverToken)), maxReportBytes, book.url)
	if err != nil {
		return ContactChanges{}, err
	}
	if response.Status != http.StatusMultiStatus {
		return ContactChanges{}, classifyDAVError(response, false)
	}
	rows, overflow, err := decodeMultiStatus(response.Body, maxSyncResponses)
	if err != nil {
		return ContactChanges{}, err
	}
	if overflow {
		// A page must know the whole change set before it bounds itself, so a
		// report above the parse bound cannot be paged without loss.
		return ContactChanges{}, newError(CodePayloadTooLarge, response.Status,
			"the change set exceeds the parse bound; take a new baseline and do one full search_contacts read")
	}
	nextServerToken, err := multistatusSyncToken(response.Body)
	if err != nil {
		return ContactChanges{}, err
	}

	entries := make([]contactSyncEntry, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Href) == "" {
			return ContactChanges{}, newError(CodeProtocolError, 0, "Contacts sync report returned a resource without an href")
		}
		target, err := resolveAndValidate(c, response.URL, row.Href)
		if err != nil {
			return ContactChanges{}, err
		}
		if !urlWithin(target, book.url, false) {
			return ContactChanges{}, newError(CodeProtocolError, 0, "Contacts sync report returned a resource outside its address book")
		}
		deleted, err := syncRowDeleted(row)
		if err != nil {
			return ContactChanges{}, err
		}
		entry := contactSyncEntry{
			href:    target.EscapedPath(),
			target:  target,
			deleted: deleted,
			change:  ContactChange{Resource: syncResourceName(target), Deleted: deleted},
		}
		if !deleted {
			etag, etagErr := strongETagFromResponse(row)
			if etagErr != nil {
				return ContactChanges{}, newError(CodeProtocolError, 0, "Contacts sync report returned an invalid ETag")
			}
			entry.change.ETag = etag
			if prop := successfulProp(row); prop != nil && prop.AddressData.Present && strings.TrimSpace(prop.AddressData.Value) != "" {
				entry.data = prop.AddressData.Value
			}
		}
		entries = append(entries, entry)
	}
	// The server does not guarantee an order, so both the first page and a
	// continuation page sort by resource name before they apply the cursor.
	sort.Slice(entries, func(i, j int) bool { return entries[i].href < entries[j].href })

	// The token to hand the caller is the one the first report of this read
	// returned. A later page must never replace it.
	finalToken := nextServerToken
	if sealToken != "" {
		finalToken = sealToken
	}

	// One multiget REPORT reads the cards that the loop below would read with a
	// GET each. A single card costs one GET either way, so it skips the REPORT.
	resolved, err := c.multigetPending(ctx, book, entries, after)
	if err != nil {
		return ContactChanges{}, err
	}

	result := ContactChanges{AddressBook: book.public.Identifier, Changes: []ContactChange{}}
	hydrations := 0
	lastHref := ""
	truncated := false
	for _, entry := range entries {
		if entry.href <= after {
			continue
		}
		if len(result.Changes) == MaxSyncChanges {
			truncated = true
			break
		}
		change := entry.change
		if !entry.deleted {
			switch {
			case entry.data != "":
				// A card that does not decode is reported as changed with
				// the undecodable flag and no content, so one bad card does
				// not stop every later read.
				card, _, raw, decodeErr := decodeRawCard([]byte(entry.data))
				if decodeErr != nil {
					change.Undecodable = true
					break
				}
				change.UID = card.Value(vcard.FieldUID)
				change.DisplayName = truncateUTF8(displayName(newCardView(card, raw)), maxDisplayNameBytes)
			case hydrations < maxSyncHydrations:
				hydrations++
				view, cardETag, gone, getErr := c.hydratedCard(ctx, book, entry.target, resolved)
				if getErr != nil {
					return ContactChanges{}, getErr
				}
				if gone {
					change = ContactChange{Resource: change.Resource, Deleted: true}
					break
				}
				if change.ETag == "" {
					change.ETag = cardETag
				}
				if view == nil {
					change.Undecodable = true
					break
				}
				change.UID = view.card.Value(vcard.FieldUID)
				change.DisplayName = truncateUTF8(displayName(*view), maxDisplayNameBytes)
			default:
				result.Unresolved++
			}
		}
		result.Changes = append(result.Changes, change)
		lastHref = entry.href
	}
	if truncated {
		cursor, sealErr := synctoken.SealCursor(book.public.Identifier, synctoken.Cursor{
			From:  serverToken,
			To:    finalToken,
			After: lastHref,
		})
		if sealErr != nil {
			return ContactChanges{}, newError(CodeInternalError, 0, "failed to seal the Contacts sync continuation")
		}
		result.Truncated = true
		result.Continuation = cursor
		result.Warnings = append(result.Warnings, syncPageAdvice)
		if !resultFits(result) {
			return ContactChanges{}, newError(CodePayloadTooLarge, 0, "contact changes exceed the result limit")
		}
		return result, nil
	}
	sealed, sealErr := synctoken.Seal(book.public.Identifier, finalToken)
	if sealErr != nil {
		return ContactChanges{}, newError(CodeInternalError, 0, "failed to seal the Contacts sync token")
	}
	result.SyncToken = sealed
	if !resultFits(result) {
		return ContactChanges{}, newError(CodePayloadTooLarge, 0, "contact changes exceed the result limit")
	}
	return result, nil
}
