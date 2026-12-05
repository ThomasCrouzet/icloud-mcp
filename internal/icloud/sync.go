package icloud

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	extcaldav "github.com/emersion/go-webdav/caldav"

	"github.com/ThomasCrouzet/icloud-mcp/internal/synctoken"
)

const (
	// MaxSyncChanges bounds one incremental sync result. The probe recorded
	// that iCloud ignores DAV:limit and never answers 507, so the client caps
	// the result itself and asks the caller to resync.
	MaxSyncChanges = 200

	// maxSyncResponses bounds the parsed sync responses before the change cap
	// applies. It stops a hostile server from forcing a large parse.
	maxSyncResponses = MaxSyncChanges * 4

	// maxSyncErrorBody bounds the body read to recognise a sync precondition.
	maxSyncErrorBody = 64 << 10

	// MaxSyncTokenLen bounds a sealed token accepted from a caller.
	MaxSyncTokenLen = 4096
)

// syncTokenRecovery is the fixed recovery rule for an invalid sync token.
const syncTokenRecovery = "Call get_calendar_changes without sync_token to take a new baseline, then do one full search_events read."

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

// CalendarSyncResult is the output of GetCalendarChanges. SyncToken is empty
// when Truncated is true: a token would let the caller skip the omitted
// changes.
type CalendarSyncResult struct {
	Calendar  string
	Baseline  bool
	SyncToken string
	Changes   []CalendarChange
	Deleted   []string
	// UnidentifiedDeletions counts deleted resources whose name is not a UID.
	// The caller cannot act on them individually and must resync.
	UnidentifiedDeletions int
	Truncated             bool
	Resync                string
	Warnings              []string
}

// syncMultistatus carries the top-level sync token of a sync-collection
// response, which the ordinary REPORT decoder does not read.
type syncMultistatus struct {
	XMLName   xml.Name     `xml:"DAV: multistatus"`
	Responses []msResponse `xml:"response"`
	SyncToken string       `xml:"sync-token"`
}

// GetCalendarChanges returns the events that changed in one calendar since
// syncToken. An empty syncToken returns a baseline token and no items.
func (c *Client) GetCalendarChanges(ctx context.Context, calendarPath, syncToken string) (CalendarSyncResult, error) {
	if err := ValidateCalendarPath(calendarPath); err != nil {
		return CalendarSyncResult{}, err
	}
	if len(syncToken) > MaxSyncTokenLen {
		return CalendarSyncResult{}, syncTokenInvalid("the sync_token is too long")
	}
	// Open the token before any network access: a token this process did not
	// seal, or sealed for another collection, is refused locally.
	identity := syncCollectionIdentity(calendarPath)
	serverToken := ""
	if syncToken != "" {
		opened, err := synctoken.Open(identity, syncToken)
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
		serverToken, err := c.calendarSyncToken(ctx, calendarPath)
		if err != nil {
			return CalendarSyncResult{}, err
		}
		sealed, err := synctoken.Seal(identity, serverToken)
		if err != nil {
			return CalendarSyncResult{}, NewError(CodeInternal, 0, "sync token sealing failed", nil)
		}
		return CalendarSyncResult{Calendar: calendarPath, Baseline: true, SyncToken: sealed}, nil
	}
	return c.calendarSyncReport(ctx, calendarPath, serverToken)
}

// syncCollectionIdentity normalises the collection identity inside a sealed
// token, so a trailing slash never changes it.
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

// calendarSyncReport runs the sync-collection REPORT and maps its result.
func (c *Client) calendarSyncReport(ctx context.Context, calendarPath, serverToken string) (CalendarSyncResult, error) {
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

	switch {
	case resp.StatusCode == 207:
		// Parsed below.
	case resp.StatusCode == http.StatusInsufficientStorage:
		tooLarge := NewError(CodePayloadTooLarge, resp.StatusCode,
			"iCloud reported that the change set is too large to deliver", nil)
		tooLarge.Details = map[string]string{"recovery": syncTokenRecovery}
		return CalendarSyncResult{}, tooLarge
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusPreconditionFailed:
		data, readErr := readBoundedCalendarBody(resp.Body, maxSyncErrorBody, "Calendar sync error response is too large")
		if readErr != nil {
			return CalendarSyncResult{}, readErr
		}
		if strings.Contains(string(data), "valid-sync-token") {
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
		return CalendarSyncResult{}, NewError(CodePayloadTooLarge, resp.StatusCode, "Calendar sync response exceeded its response limit", nil)
	}
	newToken := strings.TrimSpace(multistatus.SyncToken)
	if newToken == "" {
		return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync response has no sync token", nil)
	}
	if len(newToken) > 2048 || strings.ContainsAny(newToken, "\r\n\x00") {
		return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync token is malformed", nil)
	}

	out := CalendarSyncResult{Calendar: calendarPath}
	collectionPath := strings.TrimSuffix(calendarPath, "/")
	for _, response := range multistatus.Responses {
		href := strings.TrimSpace(response.Href)
		if href == "" {
			return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync response has an invalid href", nil)
		}
		resolved, hrefErr := c.resolveDAVHref(result.url, href, calendarPath)
		if hrefErr != nil {
			return CalendarSyncResult{}, hrefErr
		}
		resourcePath := strings.TrimSuffix(resolved.EscapedPath(), "/")
		// iCloud also reports the collection itself; it is not a change.
		if resourcePath == collectionPath {
			continue
		}
		if status := strings.TrimSpace(response.Status); status != "" && !isOKStatus(status) {
			code, ok := parseDAVStatus(status)
			if ok && code == http.StatusNotFound {
				if uid, deleted := syncDeletedUID(resolved.EscapedPath()); deleted {
					out.Deleted = append(out.Deleted, uid)
				} else {
					out.UnidentifiedDeletions++
				}
				if len(out.Deleted)+out.UnidentifiedDeletions > MaxSyncChanges {
					out.Truncated = true
					out.Resync = syncTokenRecovery
					break
				}
				continue
			}
			return CalendarSyncResult{}, NewError(CodePartialFailure, 0, "Calendar sync returned an incomplete change result", nil)
		}
		prop := mergedOKProp(response)
		if prop == nil || prop.CalendarData == "" {
			return CalendarSyncResult{}, NewError(CodePartialFailure, 0, "Calendar sync returned an incomplete change result", nil)
		}
		etag, etagErr := strongETagFromResponse(response)
		if etagErr != nil {
			return CalendarSyncResult{}, NewError(CodeProtocolError, resp.StatusCode, "Calendar sync response has an invalid ETag", nil)
		}
		cal, decodeErr := decodeRemoteCalendar(strings.NewReader(prop.CalendarData))
		if decodeErr != nil {
			return CalendarSyncResult{}, decodeErr
		}
		master, _, parseErr := parseCalendarObject(&extcaldav.CalendarObject{Path: resolved.EscapedPath(), Data: cal, ETag: etag})
		if parseErr != nil {
			return CalendarSyncResult{}, parseErr
		}
		out.Changes = append(out.Changes, CalendarChange{
			UID:        master.UID,
			ETag:       etag,
			Title:      master.Title,
			StartTime:  master.StartTime,
			EndTime:    master.EndTime,
			AllDay:     master.AllDay,
			IsFloating: master.IsFloating,
			Status:     master.Status,
		})
		if len(out.Changes)+len(out.Deleted)+out.UnidentifiedDeletions > MaxSyncChanges {
			out.Truncated = true
			out.Resync = syncTokenRecovery
			break
		}
	}
	if out.Truncated {
		out.Changes = out.Changes[:min(len(out.Changes), MaxSyncChanges)]
		out.Deleted = out.Deleted[:min(len(out.Deleted), MaxSyncChanges)]
		return out, nil
	}
	if out.UnidentifiedDeletions > 0 {
		out.Warnings = append(out.Warnings,
			fmt.Sprintf("%d deleted resource(s) do not carry a UID in their name; take a new baseline and do one full read", out.UnidentifiedDeletions))
	}
	sealed, sealErr := synctoken.Seal(syncCollectionIdentity(calendarPath), newToken)
	if sealErr != nil {
		return CalendarSyncResult{}, NewError(CodeInternal, 0, "sync token sealing failed", nil)
	}
	out.SyncToken = sealed
	return out, nil
}

// syncDeletedUID derives the UID of a deleted resource from its name. This
// server always writes <uid>.ics, so the name is the UID for its own events.
// An imported resource with another name has no recoverable UID.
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

// xmlEscape escapes text for the sync request body.
func xmlEscape(value string) string {
	var out strings.Builder
	if err := xml.EscapeText(&out, []byte(value)); err != nil {
		return ""
	}
	return out.String()
}

const propfindSyncTokenBody = `<?xml version="1.0" encoding="UTF-8"?>
<D:propfind xmlns:D="DAV:">
  <D:prop>
    <D:sync-token/>
  </D:prop>
</D:propfind>`
