package contacts

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"

	"github.com/emersion/go-vcard"
)

const (
	// maxSyncChanges bounds the responses accepted from one sync report.
	maxSyncChanges = 1000
	// maxSyncHydrations bounds the GET requests used to name changed resources
	// when the server omits address-data.
	maxSyncHydrations = 25
	// maxServerSyncTokenBytes bounds one server sync token.
	maxServerSyncTokenBytes = 512
)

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

// syncCard names one changed resource after a bounded GET.
func (c *Client) syncCard(ctx context.Context, book bookRecord, target *url.URL) (vcard.Card, string, bool, error) {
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
	card, _, _, err := decodeRawCard(response.Body)
	if err != nil {
		return nil, "", false, err
	}
	etag, etagErr := strongETagFromHeader(response.Header)
	if etagErr != nil {
		return nil, "", false, newError(CodeProtocolError, response.Status, "contact GET returned an invalid ETag")
	}
	return card, etag, false, nil
}

// GetContactChanges returns the changes of one address book since a sealed sync
// token, or a baseline token when the caller sends none. A token is bound to
// the address book and to this process.
func (c *Client) GetContactChanges(ctx context.Context, input *GetContactChangesInput) (ContactChanges, error) {
	if input == nil {
		return ContactChanges{}, validationError("contact change input is required")
	}
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return ContactChanges{}, err
	}
	result := ContactChanges{AddressBook: book.public.Identifier, Changes: []ContactChange{}}
	if strings.TrimSpace(input.SyncToken) == "" {
		serverToken, err := c.bookSyncToken(ctx, book)
		if err != nil {
			return ContactChanges{}, err
		}
		sealed, err := synctoken.Seal(book.public.Identifier, serverToken)
		if err != nil {
			return ContactChanges{}, newError(CodeInternalError, 0, "failed to seal the Contacts sync token")
		}
		result.SyncToken = sealed
		return result, nil
	}
	serverToken, err := synctoken.Open(book.public.Identifier, input.SyncToken)
	if err != nil {
		return ContactChanges{}, newError(CodeSyncTokenInvalid, 0, "the sync token is invalid for this address book or expired with the process; request a new baseline")
	}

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
	rows, overflow, err := decodeMultiStatus(response.Body, maxSyncChanges)
	if err != nil {
		return ContactChanges{}, err
	}
	nextServerToken, err := multistatusSyncToken(response.Body)
	if err != nil {
		return ContactChanges{}, err
	}

	hydrations := 0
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
		change := ContactChange{Resource: syncResourceName(target)}
		deleted, err := syncRowDeleted(row)
		if err != nil {
			return ContactChanges{}, err
		}
		if deleted {
			change.Deleted = true
			result.Changes = append(result.Changes, change)
			continue
		}
		etag, etagErr := strongETagFromResponse(row)
		if etagErr != nil {
			return ContactChanges{}, newError(CodeProtocolError, 0, "Contacts sync report returned an invalid ETag")
		}
		change.ETag = etag
		if prop := successfulProp(row); prop != nil && prop.AddressData.Present && strings.TrimSpace(prop.AddressData.Value) != "" {
			card, _, _, decodeErr := decodeRawCard([]byte(prop.AddressData.Value))
			if decodeErr != nil {
				return ContactChanges{}, decodeErr
			}
			change.UID = card.Value(vcard.FieldUID)
			change.DisplayName = truncateUTF8(preferredFormattedName(card), maxDisplayNameBytes)
		} else if hydrations < maxSyncHydrations {
			hydrations++
			card, cardETag, gone, getErr := c.syncCard(ctx, book, target)
			if getErr != nil {
				return ContactChanges{}, getErr
			}
			if gone {
				change.Deleted = true
				result.Changes = append(result.Changes, change)
				continue
			}
			change.UID = card.Value(vcard.FieldUID)
			change.DisplayName = truncateUTF8(preferredFormattedName(card), maxDisplayNameBytes)
			if change.ETag == "" {
				change.ETag = cardETag
			}
		} else {
			result.Unresolved++
		}
		result.Changes = append(result.Changes, change)
	}
	result.Truncated = overflow
	if overflow {
		// A truncated list must not advance the caller: a new token would hide
		// the changes it never saw.
		result.SyncToken = ""
	} else {
		sealed, err := synctoken.Seal(book.public.Identifier, nextServerToken)
		if err != nil {
			return ContactChanges{}, newError(CodeInternalError, 0, "failed to seal the Contacts sync token")
		}
		result.SyncToken = sealed
	}
	if !resultFits(result) {
		return ContactChanges{}, newError(CodePayloadTooLarge, 0, "contact changes exceed the result limit")
	}
	return result, nil
}
