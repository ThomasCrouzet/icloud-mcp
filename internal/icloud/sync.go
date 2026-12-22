package icloud

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	extcaldav "github.com/emersion/go-webdav/caldav"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

const (
	// MaxSyncChanges bounds one page of incremental sync results. The probe
	// recorded that iCloud ignores DAV:limit and never answers 507, so the
	// client bounds the page itself and pages the rest with a continuation.
	MaxSyncChanges = 200

	// maxSyncResponses bounds the parsed sync responses of one report. It is a
	// parse bound, not a page bound: MaxSyncChanges is the page bound. A change
	// set up to this size stays readable with a continuation, in at most 20
	// pages. A larger set cannot be delivered from any token, so the error
	// tells the caller to take a new baseline.
	maxSyncResponses = MaxSyncChanges * 20

	// maxSyncErrorBody bounds the body read to recognise a sync precondition.
	maxSyncErrorBody = 64 << 10

	// MaxSyncTokenLen bounds a sealed token accepted from a caller.
	MaxSyncTokenLen = 4096

	// MaxSyncContinuationLen bounds a sealed continuation accepted from a
	// caller. A continuation carries two server tokens and one resource name,
	// so it is larger than a token.
	MaxSyncContinuationLen = 16384
)

// syncTokenRecovery is the fixed recovery rule for an invalid sync token.
const syncTokenRecovery = "Call get_calendar_changes without sync_token to take a new baseline, then do one full search_events read." //nolint:gosec // G101: caller advice text, not a credential value.

// syncPageAdvice tells the caller how to read the rest of a truncated page.
const syncPageAdvice = "The change set is larger than one page. Call get_calendar_changes again with this continuation and the same calendar to read the next page; do not send sync_token with a continuation."

// CalendarChange is one changed event in an incremental sync result. It
// carries the summary fields search_events returns, bounded the same way.
type CalendarChange struct {
	UID        string    `json:"uid"`
	ETag       string    `json:"etag,omitempty"`
	Title      string    `json:"title,omitempty"`
	StartTime  time.Time `json:"start,omitempty"`
	EndTime    time.Time `json:"end,omitempty"`
	AllDay     bool      `json:"allDay,omitempty"`
	IsFloating bool      `json:"isFloating,omitempty"`
	Status     string    `json:"status,omitempty"`
}

// CalendarSyncOptions configures GetCalendarChanges. Set at most one field:
// SyncToken reads what changed since an earlier call, Continuation reads the
// next page of a truncated change set, and neither takes a new baseline.
type CalendarSyncOptions struct {
	SyncToken    string
	Continuation string
}

// CalendarSyncResult is the output of GetCalendarChanges.
//
// SyncToken is empty when Continuation is set. A truncated page carries no
// token, because that token would let the caller skip the changes the page did
// not deliver.
type CalendarSyncResult struct {
	Calendar  string
	Baseline  bool
	SyncToken string
	// Continuation continues a truncated change read. It is opaque and bound
	// to this collection.
	Continuation string
	Changes      []CalendarChange
	Deleted      []string
	// UnidentifiedDeletions counts deleted resources whose name is not a UID.
	// The caller cannot act on them individually and must resync.
	UnidentifiedDeletions int
	Truncated             bool
	Warnings              []string
}

// syncMultistatus carries the top-level sync token of a sync-collection
// response, which the ordinary REPORT decoder does not read.
type syncMultistatus struct {
	XMLName   xml.Name     `xml:"DAV: multistatus"`
	Responses []msResponse `xml:"response"`
	SyncToken string       `xml:"sync-token"`
}

// syncEntry is one changed resource of a sync page, kept in href order so two
// calls agree on what "the next item" means.
type syncEntry struct {
	href    string
	deleted bool
	uid     string
	change  CalendarChange
}

// GetCalendarChanges returns the events that changed in one calendar since a
// sealed token or continuation. With neither option it returns a baseline token
// and no items.
//
// A page holds at most MaxSyncChanges items in href order. When more remain,
// the result carries a continuation instead of a token. Each continuation call
// repeats the REPORT from the token the first call started from and delivers
// the items whose resource name orders after the last delivered one. The set of
// changes in (T0, T1] can only grow while a caller pages, so no change is
// skipped:
//   - every change committed after T1 is reported by the next sync from T1,
//     which the caller takes once the last page returns that token;
//   - an item delivered on two pages, or on a page and in the next sync, is
//     harmless because every item is the current state of one resource.
func (c *Client) GetCalendarChanges(ctx context.Context, calendarPath string, opts *CalendarSyncOptions) (CalendarSyncResult, error) {
	if err := ValidateCalendarPath(calendarPath); err != nil {
		return CalendarSyncResult{}, err
	}
	if opts == nil {
		opts = &CalendarSyncOptions{}
	}
	if opts.SyncToken != "" && opts.Continuation != "" {
		return CalendarSyncResult{}, NewValidationError("sync_token and continuation cannot be combined: send the continuation alone to read the next page")
	}
	if len(opts.SyncToken) > MaxSyncTokenLen {
		return CalendarSyncResult{}, syncTokenInvalid("the sync_token is too long")
	}
	if len(opts.Continuation) > MaxSyncContinuationLen {
		return CalendarSyncResult{}, syncTokenInvalid("the continuation is too long")
	}
	// Open the sealed value before any network access: a value this process
	// did not seal, or sealed for another collection, is refused locally.
	identity := syncCollectionIdentity(calendarPath)
	serverToken := ""
	after := ""
	sealToken := ""
	if opts.Continuation != "" {
		cursor, err := synctoken.OpenCursor(identity, opts.Continuation)
		if err != nil {
			return CalendarSyncResult{}, syncTokenInvalid("the continuation is not valid for this calendar")
		}
		serverToken = cursor.From
		after = cursor.After
		// The page reports from the first token, so a later page must still
		// hand the caller the token of the first response: everything after it
		// is caught by the next sync.
		sealToken = cursor.To
	} else if opts.SyncToken != "" {
		opened, err := synctoken.Open(identity, opts.SyncToken)
		if err != nil {
			return CalendarSyncResult{}, syncTokenInvalid("the sync_token is not valid for this calendar")
		}
		serverToken = opened
	}
	if err := c.discover(ctx); err != nil {
		return CalendarSyncResult{}, err
	}
	if err := c.validateAgentCalendarPath(calendarPath); err != nil {
		return CalendarSyncResult{}, err
	}
	if serverToken == "" {
		token, err := c.calendarSyncToken(ctx, calendarPath)
		if err != nil {
			return CalendarSyncResult{}, err
		}
		sealed, err := synctoken.Seal(identity, token)
		if err != nil {
			return CalendarSyncResult{}, NewError(CodeInternal, 0, "sync token sealing failed", nil)
		}
		return CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: sealed}, nil
	}
	return c.calendarSyncReport(ctx, calendarPath, serverToken, after, sealToken)
}

// syncCollectionIdentity normalises the collection identity inside a sealed
// value, so a trailing slash never changes it.
func syncCollectionIdentity(calendarPath string) string {
	return strings.TrimSuffix(calendarPath, "/")
}

func syncTokenInvalid(message string) *Error {
	err := NewError(CodeSyncTokenInvalid, http.StatusForbidden, message, nil)
	err.Details = map[string]string{"recovery": syncTokenRecovery}
	return err
}

// calendarSyncToken reads the collection sync token with a Depth-0 PROPFIND,
// as the probe recorded.
func (c *Client) calendarSyncToken(ctx context.Context, calendarPath string) (string, error) {
	target, err := resolvePathOnBase(c.shardBase, calendarPath)
	if err != nil {
		return "", NewError(CodeProtocolError, 0, "Calendar path is invalid", nil)
	}
	result, err := c.propfind(ctx, target, "0", propfindSyncTokenBody, calendarPath)
	if err != nil {
		return "", fmt.Errorf("reading the sync token: %w", err)
	}
	for _, response := range result.multistatus.Responses {
		prop := mergedOKProp(response)
		if prop == nil {
			continue
		}
		if token := strings.TrimSpace(prop.SyncToken); token != "" {
			if len(token) > 2048 || strings.ContainsAny(token, "\r\n\x00") {
				return "", NewError(CodeProtocolError, 0, "Calendar sync token is malformed", nil)
			}
			return token, nil
		}
	}
	return "", NewError(CodeProtocolError, 0, "iCloud returned no sync token for this calendar", nil)
}

// calendarSyncReport runs one sync-collection REPORT from serverToken, keeps
// the items that order after the last delivered resource, and bounds the page.
// sealToken, when set, is the token to return once the page is complete; it
// comes from the first report of a paged read, never from a later page.
func (c *Client) calendarSyncReport(ctx context.Context, calendarPath, serverToken, after, sealToken string) (CalendarSyncResult, error) {
	target, err := resolvePathOnBase(c.shardBase, calendarPath)
	if err != nil {
		return CalendarSyncResult{}, NewError(CodeProtocolError, 0, "Calendar path is invalid", nil)
	}
	body := `<?xml version="1.0" encoding="utf-8"?>` +
		`<D:sync-collection xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">` +
		`<D:sync-token>` + xmlEscape(serverToken) + `</D:sync-token>` +
		`<D:sync-level>1</D:sync-level>` +
		`<D:prop><D:getetag/><C:calendar-data/></D:prop>` +
		`</D:sync-collection>`
	headers := make(http.Header)
	headers.Set("Content-Type", `application/xml; charset="utf-8"`)
	headers.Set("Depth", "1")
	result, err := c.doCalendarRequest(ctx, "REPORT", target, headers, []byte(body), calendarPath)
	if err != nil {
		return CalendarSyncResult{}, fmt.Errorf("reading calendar changes: %w", err)
	}
	resp := result.response
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case 207:
		// Parsed below.
	case http.StatusInsufficientStorage:
		tooLarge := NewError(CodePayloadTooLarge, resp.StatusCode,
			"iCloud reported that the change set is too large to deliver", nil)
		tooLarge.Details = map[string]string{"recovery": syncTokenRecovery}
		return CalendarSyncResult{}, tooLarge
	case http.StatusForbidden, http.StatusPreconditionFailed:
		data, readErr := readBoundedCalendarBody(resp.Body, maxSyncErrorBody, "Calendar sync error response is too large")
		if readErr != nil {
			return CalendarSyncResult{}, readErr
		}
		if hasDAVErrorElement(data, "valid-sync-token") {
			return CalendarSyncResult{}, syncTokenInvalid("iCloud rejected the sync_token as expired or unknown")
		}
		return CalendarSyncResult{}, classifyStatus(resp.StatusCode)
	default:
		return CalendarSyncResult{}, classifyStatus(resp.StatusCode)
	}

	data, err := readBoundedCalendarBody(resp.Body, maxReportBodySize, "Calendar sync response exceeded its byte limit")
	if err != nil {
		return CalendarSyncResult{}, err
	}
	if err := validateReportMultiStatus(data, resp.StatusCode); err != nil {
		return CalendarSyncResult{}, err
	}
	var multistatus syncMultistatus
	if err := xml.Unmarshal(data, &multistatus); err != nil {
		return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync response is malformed", nil)
	}
	if len(multistatus.Responses) > maxSyncResponses {
		// No token can deliver this change set, so a retry with the same token
		// fails again. The recovery detail says to take a new baseline.
		tooLarge := NewError(CodePayloadTooLarge, resp.StatusCode, "Calendar change set is larger than this server can deliver", nil)
		tooLarge.Details = map[string]string{"recovery": syncTokenRecovery}
		return CalendarSyncResult{}, tooLarge
	}
	newToken := strings.TrimSpace(multistatus.SyncToken)
	if newToken == "" {
		return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync response has no sync token", nil)
	}
	if len(newToken) > 2048 || strings.ContainsAny(newToken, "\r\n\x00") {
		return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync token is malformed", nil)
	}

	entries, err := c.syncEntries(result.url, calendarPath, resp.StatusCode, multistatus.Responses)
	if err != nil {
		return CalendarSyncResult{}, err
	}
	// The server does not guarantee an order, so both the first page and a
	// continuation page sort by resource name before they apply the cursor.
	sort.Slice(entries, func(i, j int) bool { return entries[i].href < entries[j].href })

	// The token to hand the caller is the one the first report of this read
	// returned. A later page must never replace it: every change after it is
	// caught by the next sync, and a change after a later token is not.
	finalToken := newToken
	if sealToken != "" {
		finalToken = sealToken
	}

	out := CalendarSyncResult{Calendar: calendarPath}
	delivered := 0
	lastHref := ""
	truncated := false
	for _, entry := range entries {
		if entry.href <= after {
			continue
		}
		if delivered == MaxSyncChanges {
			truncated = true
			break
		}
		if entry.deleted {
			if entry.uid != "" {
				out.Deleted = append(out.Deleted, entry.uid)
			} else {
				out.UnidentifiedDeletions++
			}
		} else {
			out.Changes = append(out.Changes, entry.change)
		}
		lastHref = entry.href
		delivered++
	}
	if out.UnidentifiedDeletions > 0 {
		out.Warnings = append(out.Warnings,
			fmt.Sprintf("%d deleted resource(s) do not carry a UID in their name; take a new baseline and do one full read", out.UnidentifiedDeletions))
	}
	if truncated {
		out.Truncated = true
		cursor, sealErr := synctoken.SealCursor(syncCollectionIdentity(calendarPath), synctoken.Cursor{
			From:  serverToken,
			To:    finalToken,
			After: lastHref,
		})
		if sealErr != nil {
			return CalendarSyncResult{}, NewError(CodeInternal, 0, "sync continuation sealing failed", nil)
		}
		out.Continuation = cursor
		out.Warnings = append(out.Warnings, syncPageAdvice)
		return out, nil
	}
	sealed, sealErr := synctoken.Seal(syncCollectionIdentity(calendarPath), finalToken)
	if sealErr != nil {
		return CalendarSyncResult{}, NewError(CodeInternal, 0, "sync token sealing failed", nil)
	}
	out.SyncToken = sealed
	return out, nil
}

// syncEntries maps the REPORT responses to bounded entries. It reads every
// response, because a page must know the whole change set before it can bound
// itself without skipping an item.
func (c *Client) syncEntries(base *url.URL, calendarPath string, status int, responses []msResponse) ([]syncEntry, error) {
	collectionPath := strings.TrimSuffix(calendarPath, "/")
	entries := make([]syncEntry, 0, len(responses))
	for _, response := range responses {
		href := strings.TrimSpace(response.Href)
		if href == "" {
			return nil, NewError(CodeProtocolError, status, "Calendar sync response has an invalid href", nil)
		}
		resolved, hrefErr := c.resolveDAVHref(base, href, calendarPath)
		if hrefErr != nil {
			return nil, hrefErr
		}
		resourcePath := strings.TrimSuffix(resolved.EscapedPath(), "/")
		// iCloud also reports the collection itself; it is not a change.
		if resourcePath == collectionPath {
			continue
		}
		if statusText := strings.TrimSpace(response.Status); statusText != "" && !isOKStatus(statusText) {
			code, ok := parseDAVStatus(statusText)
			if ok && code == http.StatusNotFound {
				uid, deleted := syncDeletedUID(resolved.EscapedPath())
				entry := syncEntry{href: resourcePath, deleted: true}
				if deleted {
					entry.uid = uid
				}
				entries = append(entries, entry)
				continue
			}
			return nil, NewError(CodePartialFailure, 0, "Calendar sync returned an incomplete change result", nil)
		}
		prop := mergedOKProp(response)
		if prop == nil || prop.CalendarData == "" {
			return nil, NewError(CodePartialFailure, 0, "Calendar sync returned an incomplete change result", nil)
		}
		etag, etagErr := strongETagFromResponse(response)
		if etagErr != nil {
			return nil, NewError(CodeProtocolError, status, "Calendar sync response has an invalid ETag", nil)
		}
		cal, decodeErr := decodeRemoteCalendar(strings.NewReader(prop.CalendarData))
		if decodeErr != nil {
			return nil, decodeErr
		}
		master, _, parseErr := parseCalendarObject(&extcaldav.CalendarObject{Path: resolved.EscapedPath(), Data: cal, ETag: etag})
		if parseErr != nil {
			return nil, parseErr
		}
		entries = append(entries, syncEntry{
			href: resourcePath,
			change: CalendarChange{
				UID:        master.UID,
				ETag:       etag,
				Title:      master.Title,
				StartTime:  master.StartTime,
				EndTime:    master.EndTime,
				AllDay:     master.AllDay,
				IsFloating: master.IsFloating,
				Status:     master.Status,
			},
		})
	}
	return entries, nil
}

// syncDeletedUID derives the UID of a deleted resource from its name. This
// server always writes <uid>.ics, so the name is the UID for its own events.
// iCloud keeps the name that another client chose, and the report holds no
// other identifier (research 0011, row 3). The result is then that name, and
// this function cannot detect the case.
func syncDeletedUID(escapedPath string) (string, bool) {
	name := escapedPath
	if index := strings.LastIndex(name, "/"); index >= 0 {
		name = name[index+1:]
	}
	name = strings.TrimSuffix(name, ".ics")
	if name == "" || name == escapedPath {
		return "", false
	}
	decoded, err := url.PathUnescape(name)
	if err != nil {
		return "", false
	}
	if ValidateUID(decoded) != nil {
		return "", false
	}
	return decoded, true
}

// hasDAVErrorElement reports whether the body is a DAV:error document with the
// named precondition element. A substring scan would accept a message that only
// mentions the element, so the body is parsed and the root must be DAV:error.
func hasDAVErrorElement(data []byte, name string) bool {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	root, ok := firstXMLElement(decoder)
	if !ok || root.Local != "error" {
		return false
	}
	if root.Space != davXMLNamespace && root.Space != "" {
		return false
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return false
		}
		if err != nil {
			return false
		}
		start, isStart := token.(xml.StartElement)
		if !isStart {
			continue
		}
		if start.Name.Local != name {
			continue
		}
		// The element the probe recorded inherits the default DAV: namespace.
		// An unqualified name in a DAV:error document is the same element.
		if start.Name.Space == davXMLNamespace || start.Name.Space == "" {
			return true
		}
	}
}

// firstXMLElement returns the first start element of a document.
func firstXMLElement(decoder *xml.Decoder) (xml.Name, bool) {
	for {
		token, err := decoder.Token()
		if err != nil {
			return xml.Name{}, false
		}
		if start, ok := token.(xml.StartElement); ok {
			return start.Name, true
		}
	}
}

// xmlEscape escapes text for the sync request body.
func xmlEscape(value string) string {
	var out strings.Builder
	if err := xml.EscapeText(&out, []byte(value)); err != nil {
		return ""
	}
	return out.String()
}

//nolint:gosec // G101: a protocol body, not a credential value.
const propfindSyncTokenBody = `<?xml version="1.0" encoding="UTF-8"?>
<D:propfind xmlns:D="DAV:">
  <D:prop>
    <D:sync-token/>
  </D:prop>
</D:propfind>`
