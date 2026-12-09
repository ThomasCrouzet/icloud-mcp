package icloud

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// longNotesText builds notes of total bytes. A two-byte character straddles
// byte MaxNotesLen, so a cut at MaxNotesLen must back up to a rune boundary.
func longNotesText(total int) string {
	var b strings.Builder
	for b.Len() < MaxNotesLen-1 {
		b.WriteString("Lorem ipsum ")
	}
	prefix := b.String()[:MaxNotesLen-1]
	b.Reset()
	b.WriteString(prefix)
	b.WriteString("é") // bytes MaxNotesLen-1 and MaxNotesLen
	for b.Len() < total {
		b.WriteString("x")
	}
	return b.String()
}

// foldICSLine folds a content line at 60 runes, so no fold splits a character.
func foldICSLine(line string) string {
	runes := []rune(line)
	var b strings.Builder
	for i := 0; i < len(runes); i += 60 {
		end := i + 60
		if end > len(runes) {
			end = len(runes)
		}
		if i > 0 {
			b.WriteString("\r\n ")
		}
		b.WriteString(string(runes[i:end]))
	}
	return b.String()
}

func icsWithNotes(notes string) string {
	return "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-long-notes-1\r\n" +
		"SUMMARY:Book club\r\n" +
		foldICSLine("DESCRIPTION:"+notes) + "\r\n" +
		"DTSTART:20270106T180000Z\r\n" +
		"DTEND:20270106T190000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
}

func TestClient_SearchEvents_LongNotesReadShortened(t *testing.T) {
	notes := longNotesText(5227)
	if len(notes) != 5227 {
		t.Fatalf("fixture notes = %d bytes, want 5227", len(notes))
	}
	m := newMockCalDAV(t)
	m.calendarsBody = defaultCalendarsBody()
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
	c := m.client()

	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 1, 8, 0, 0, 0, 0, time.UTC)
	res, err := c.SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	if err != nil {
		t.Fatalf("SearchEvents() error: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("SearchEvents() = %d events, want 1", len(res.Events))
	}
	got := res.Events[0].Notes
	if !res.Events[0].NotesTruncated {
		t.Errorf("NotesTruncated = false, want true")
	}
	if len(got) > MaxNotesLen {
		t.Errorf("notes = %d bytes, want <= %d", len(got), MaxNotesLen)
	}
	if !utf8.ValidString(got) {
		t.Errorf("notes are not valid UTF-8")
	}
	if !strings.HasPrefix(notes, got) || got == "" {
		t.Errorf("notes are not a non-empty prefix of the remote DESCRIPTION")
	}
}

func TestClient_GetEvent_LongNotesReadShortened(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.calendarsBody = defaultCalendarsBody()
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
	c := m.client()

	detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	if err != nil {
		t.Fatalf("GetEvent() error: %v", err)
	}
	if !detail.NotesTruncated {
		t.Errorf("NotesTruncated = false, want true")
	}
	if len(detail.Notes) > MaxNotesLen || !utf8.ValidString(detail.Notes) || detail.Notes == "" {
		t.Errorf("notes = %d bytes (valid UTF-8 %v), want 1..%d valid bytes", len(detail.Notes), utf8.ValidString(detail.Notes), MaxNotesLen)
	}
}

func TestClient_UpdateEvent_LongNotesKeptWhenNotesNotPassed(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
	c := m.client()

	newTitle := "Book club (moved)"
	if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-long-notes-1", &EventUpdate{Title: &newTitle}); err != nil {
		t.Fatalf("UpdateEvent() error: %v", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("expected 1 PUT, got %d", len(m.puts))
	}
	body := m.puts[0].body
	if !strings.Contains(body, "SUMMARY:Book club (moved)") {
		t.Errorf("PUT body should contain the new title: %s", body)
	}
	// Unfold the PUT body, then the DESCRIPTION must still hold all 5227 bytes.
	unfolded := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n ", ""), "\r\n\t", "")
	if !strings.Contains(unfolded, "DESCRIPTION:"+notes) {
		t.Errorf("PUT body lost or changed the full remote DESCRIPTION")
	}
}

func TestClient_GetEvent_NotesBeyondReadCapStillRejected(t *testing.T) {
	notes := strings.Repeat("y", 70*1024)
	m := newMockCalDAV(t)
	m.calendarsBody = defaultCalendarsBody()
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
	c := m.client()

	_, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	ie := AsICloudError(err)
	if ie == nil || ie.Code != CodePayloadTooLarge {
		t.Fatalf("GetEvent() error = %v, want payload_too_large", err)
	}
}

// icsWithRawNotes is icsWithNotes without line folding, so invalid UTF-8 bytes
// reach the decoder unchanged.
func icsWithRawNotes(notes string) string {
	return "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-long-notes-1\r\n" +
		"SUMMARY:Book club\r\n" +
		"DESCRIPTION:" + notes + "\r\n" +
		"DTSTART:20270106T180000Z\r\n" +
		"DTEND:20270106T190000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
}

// icsRecurringWithNotes builds a weekly series whose master carries
// masterNotes and whose second occurrence is an override carrying
// overrideNotes.
func icsRecurringWithNotes(masterNotes, overrideNotes string) string {
	master := ""
	if masterNotes != "" {
		master = foldICSLine("DESCRIPTION:"+masterNotes) + "\r\n"
	}
	override := "BEGIN:VEVENT\r\n" +
		"UID:uid-rec-long-notes\r\n" +
		"RECURRENCE-ID:20270111T100000Z\r\n" +
		"SUMMARY:Weekly moved\r\n"
	if overrideNotes != "" {
		override += foldICSLine("DESCRIPTION:"+overrideNotes) + "\r\n"
	}
	override += "DTSTART:20270111T120000Z\r\n" +
		"DTEND:20270111T130000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n"
	return "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-rec-long-notes\r\n" +
		"SUMMARY:Weekly\r\n" +
		master +
		"DTSTART:20270104T100000Z\r\n" +
		"DTEND:20270104T110000Z\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=4\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		override +
		"END:VCALENDAR\r\n"
}

func mustConflict(t *testing.T, err error) {
	t.Helper()
	ie := AsICloudError(err)
	if ie == nil || ie.Code != CodeConflict || ie.Status != http.StatusConflict {
		t.Fatalf("error = %v, want conflict with HTTP 409", err)
	}
	if ie.Details["reconciliation"] == "" {
		t.Fatalf("conflict lacks a reconciliation hint: %#v", ie.Details)
	}
}

// TestClient_GetEvent_TruncatesAtRuneBoundary covers a 2-byte, 3-byte, and
// 4-byte character that straddles byte MaxNotesLen.
func TestClient_GetEvent_TruncatesAtRuneBoundary(t *testing.T) {
	cases := []struct {
		name string
		char string
		size int
	}{
		{"two-byte", "é", 2},
		{"three-byte", "€", 3},
		{"four-byte", "😀", 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pos := MaxNotesLen - (tc.size - 1)
			notes := strings.Repeat("a", pos) + tc.char + strings.Repeat("b", 200)
			m := newMockCalDAV(t)
			m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
			c := m.client()

			detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
			if err != nil {
				t.Fatalf("GetEvent() error: %v", err)
			}
			if len(detail.Notes) != pos {
				t.Errorf("notes = %d bytes, want %d at the rune boundary", len(detail.Notes), pos)
			}
			if !utf8.ValidString(detail.Notes) {
				t.Errorf("notes are not valid UTF-8")
			}
			if !strings.HasPrefix(notes, detail.Notes) || detail.Notes == "" {
				t.Errorf("notes are not a non-empty prefix of the remote DESCRIPTION")
			}
			if !detail.NotesTruncated {
				t.Errorf("NotesTruncated = false, want true")
			}
		})
	}
}

// TestClient_GetEvent_InvalidUTF8NotesNeverTruncatedToEmpty covers a long run
// of continuation bytes at the cut. The back-off must stop and never empty
// the result.
func TestClient_GetEvent_InvalidUTF8NotesNeverTruncatedToEmpty(t *testing.T) {
	notes := strings.Repeat("\x80", 5000)
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithRawNotes(notes)}
	c := m.client()

	detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	if err != nil {
		t.Fatalf("GetEvent() error: %v", err)
	}
	if detail.Notes == "" {
		t.Fatalf("notes = empty, want a non-empty prefix for a long invalid input")
	}
	if len(detail.Notes) > MaxNotesLen {
		t.Errorf("notes = %d bytes, want <= %d", len(detail.Notes), MaxNotesLen)
	}
	if !strings.HasPrefix(notes, detail.Notes) {
		t.Errorf("notes are not a prefix of the remote DESCRIPTION")
	}
	if !detail.NotesTruncated {
		t.Errorf("NotesTruncated = false, want true")
	}
}

func TestClient_GetEvent_NotesReadCapBoundary(t *testing.T) {
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{
		path: testHomeCalendar + "uid-long-notes-1.ics",
		ics:  icsWithNotes(strings.Repeat("y", maxRemoteNotesBytes)),
	}
	c := m.client()

	detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	if err != nil {
		t.Fatalf("GetEvent() at %d bytes: %v", maxRemoteNotesBytes, err)
	}
	if !detail.NotesTruncated || len(detail.Notes) != MaxNotesLen {
		t.Errorf("notes = %d bytes truncated=%v, want %d bytes truncated", len(detail.Notes), detail.NotesTruncated, MaxNotesLen)
	}

	m.objects["uid-long-notes-1"] = mockObject{
		path: testHomeCalendar + "uid-long-notes-1.ics",
		ics:  icsWithNotes(strings.Repeat("y", maxRemoteNotesBytes+1)),
	}
	_, err = c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	ie := AsICloudError(err)
	if ie == nil || ie.Code != CodePayloadTooLarge {
		t.Fatalf("GetEvent() at %d bytes error = %v, want payload_too_large", maxRemoteNotesBytes+1, err)
	}
}

func TestClient_GetEvent_OverrideWithLongNotesIsTruncated(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-rec-long-notes"] = mockObject{
		path: testHomeCalendar + "uid-rec-long-notes.ics",
		ics:  icsRecurringWithNotes("short master", notes),
	}
	c := m.client()

	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	res, err := c.SearchEvents(context.Background(), testHomeCalendar, start, end, nil)
	if err != nil {
		t.Fatalf("SearchEvents() error: %v", err)
	}
	var override *Event
	for i := range res.Events {
		if res.Events[i].IsOverride {
			override = &res.Events[i]
			break
		}
	}
	if override == nil {
		t.Fatalf("no override in results: %+v", res.Events)
	}
	if !override.NotesTruncated {
		t.Errorf("override NotesTruncated = false, want true")
	}
	if len(override.Notes) > MaxNotesLen || override.Notes == "" || !utf8.ValidString(override.Notes) {
		t.Errorf("override notes = %d bytes (valid UTF-8 %v), want 1..%d valid bytes", len(override.Notes), utf8.ValidString(override.Notes), MaxNotesLen)
	}
}

// TestClient_UpdateEvent_RefusesNotesReplacementOfLongStoredNotes covers the
// copy-back of a shortened read and an in-place edit of that text. Both must
// fail before any PUT.
func TestClient_UpdateEvent_RefusesNotesReplacementOfLongStoredNotes(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
	c := m.client()

	detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	if err != nil {
		t.Fatalf("GetEvent() error: %v", err)
	}
	copyBack := detail.Notes
	mustConflict(t, c.UpdateEvent(context.Background(), testHomeCalendar, "uid-long-notes-1", &EventUpdate{Notes: &copyBack}))

	edited := strings.Replace(copyBack, "Lorem", "LOREM", 1)
	mustConflict(t, c.UpdateEvent(context.Background(), testHomeCalendar, "uid-long-notes-1", &EventUpdate{Notes: &edited}))

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("PUTs = %d, want 0", len(m.puts))
	}
}

func TestClient_UpdateEvent_ClearsLongStoredNotes(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: icsWithNotes(notes)}
	c := m.client()

	empty := ""
	if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-long-notes-1", &EventUpdate{Notes: &empty}); err != nil {
		t.Fatalf("UpdateEvent() clear error: %v", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("PUTs = %d, want 1", len(m.puts))
	}
	body := strings.ReplaceAll(strings.ReplaceAll(m.puts[0].body, "\r\n ", ""), "\r\n	", "")
	if strings.Contains(body, "DESCRIPTION:") {
		t.Errorf("cleared event still carries a DESCRIPTION")
	}
}

// TestClient_UpdateEvent_OccurrenceWithoutNotesKeepsFullDescription proves a
// title-only occurrence update never shortens the copied master DESCRIPTION.
func TestClient_UpdateEvent_OccurrenceWithoutNotesKeepsFullDescription(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-rec-long-notes"] = mockObject{
		path: testHomeCalendar + "uid-rec-long-notes.ics",
		ics:  icsRecurringWithNotes(notes, ""),
	}
	c := m.client()

	recID := time.Date(2027, 1, 18, 10, 0, 0, 0, time.UTC)
	title := "Only this one"
	if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-rec-long-notes", &EventUpdate{
		Title:        &title,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	}); err != nil {
		t.Fatalf("UpdateEvent() error: %v", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 1 {
		t.Fatalf("PUTs = %d, want 1", len(m.puts))
	}
	body := strings.ReplaceAll(strings.ReplaceAll(m.puts[0].body, "\r\n ", ""), "\r\n	", "")
	if got := strings.Count(body, "DESCRIPTION:"+notes); got != 2 {
		t.Errorf("full DESCRIPTION appears %d times in the PUT, want 2 (master and new override)", got)
	}
}

func TestClient_UpdateEvent_OccurrenceRefusesNotesReplacementOfLongOverride(t *testing.T) {
	notes := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-rec-long-notes"] = mockObject{
		path: testHomeCalendar + "uid-rec-long-notes.ics",
		ics:  icsRecurringWithNotes(notes, notes),
	}
	c := m.client()

	recID := time.Date(2027, 1, 11, 10, 0, 0, 0, time.UTC)
	replacement := "short replacement"
	mustConflict(t, c.UpdateEvent(context.Background(), testHomeCalendar, "uid-rec-long-notes", &EventUpdate{
		Notes:        &replacement,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	}))

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("PUTs = %d, want 0", len(m.puts))
	}
}

// icsWithDuplicateDescriptions builds one event with two DESCRIPTION
// properties. Reads use the first. A notes write replaces both.
func icsWithDuplicateDescriptions(first, second string) string {
	return "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-long-notes-1\r\n" +
		"SUMMARY:Book club\r\n" +
		foldICSLine("DESCRIPTION:"+first) + "\r\n" +
		foldICSLine("DESCRIPTION:"+second) + "\r\n" +
		"DTSTART:20270106T180000Z\r\n" +
		"DTEND:20270106T190000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
}

// TestClient_UpdateEvent_RefusesNotesReplacementOfLongestDescription covers an
// event with two DESCRIPTION properties where the second is above the write
// limit. A read shows only the first, so the guard must inspect every
// DESCRIPTION before it allows a write that replaces all of them.
func TestClient_UpdateEvent_RefusesNotesReplacementOfLongestDescription(t *testing.T) {
	long := longNotesText(5227)
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{
		path: testHomeCalendar + "uid-long-notes-1.ics",
		ics:  icsWithDuplicateDescriptions("short", long),
	}
	c := m.client()

	detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-long-notes-1")
	if err != nil {
		t.Fatalf("GetEvent() error: %v", err)
	}
	if detail.Notes != "short" || detail.NotesTruncated {
		t.Fatalf("GetEvent() notes = %q truncated=%v, want the first DESCRIPTION", detail.Notes, detail.NotesTruncated)
	}

	replacement := "x"
	mustConflict(t, c.UpdateEvent(context.Background(), testHomeCalendar, "uid-long-notes-1", &EventUpdate{Notes: &replacement}))

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("PUTs = %d, want 0", len(m.puts))
	}
}

// TestClient_UpdateEvent_OccurrenceRefusesNotesReplacementOfLongestOverrideDescription
// covers the same duplicate with the target override, not the master.
func TestClient_UpdateEvent_OccurrenceRefusesNotesReplacementOfLongestOverrideDescription(t *testing.T) {
	long := longNotesText(5227)
	override := "BEGIN:VEVENT\r\n" +
		"UID:uid-rec-long-notes\r\n" +
		"RECURRENCE-ID:20270111T100000Z\r\n" +
		"SUMMARY:Weekly moved\r\n" +
		foldICSLine("DESCRIPTION:short") + "\r\n" +
		foldICSLine("DESCRIPTION:"+long) + "\r\n" +
		"DTSTART:20270111T120000Z\r\n" +
		"DTEND:20270111T130000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n"
	ics := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-rec-long-notes\r\n" +
		"SUMMARY:Weekly\r\n" +
		"DESCRIPTION:short master\r\n" +
		"DTSTART:20270104T100000Z\r\n" +
		"DTEND:20270104T110000Z\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=4\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		override +
		"END:VCALENDAR\r\n"
	m := newMockCalDAV(t)
	m.objects["uid-rec-long-notes"] = mockObject{path: testHomeCalendar + "uid-rec-long-notes.ics", ics: ics}
	c := m.client()

	recID := time.Date(2027, 1, 11, 10, 0, 0, 0, time.UTC)
	replacement := "x"
	mustConflict(t, c.UpdateEvent(context.Background(), testHomeCalendar, "uid-rec-long-notes", &EventUpdate{
		Notes:        &replacement,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	}))

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("PUTs = %d, want 0", len(m.puts))
	}
}

// TestClient_UpdateEvent_BinaryDescriptionGuardIsProtocolError covers a
// DESCRIPTION that eventText cannot decode. Reads already reject the event
// with protocol_error, so the guard returns the same public code and message
// instead of the raw go-ical error.
func TestClient_UpdateEvent_BinaryDescriptionGuardIsProtocolError(t *testing.T) {
	ics := strings.Replace(icsWithNotes("short"),
		"DESCRIPTION:short", "DESCRIPTION;VALUE=BINARY;ENCODING=BASE64:c2VjcmV0", 1)
	m := newMockCalDAV(t)
	m.objects["uid-long-notes-1"] = mockObject{path: testHomeCalendar + "uid-long-notes-1.ics", ics: ics}
	c := m.client()

	replacement := "x"
	err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-long-notes-1", &EventUpdate{Notes: &replacement})
	ie := AsICloudError(err)
	if ie == nil {
		t.Fatalf("UpdateEvent() error = %v, want a typed protocol_error", err)
	}
	if ie.Code != CodeProtocolError || ie.Status != 0 || ie.Message != "Calendar event notes are invalid" {
		t.Fatalf("UpdateEvent() error = code %q status %d message %q, want protocol_error status 0 with the read-path message",
			ie.Code, ie.Status, ie.Message)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("PUTs = %d, want 0", len(m.puts))
	}
}

// TestClient_UpdateEvent_OccurrenceGuardMatchesFixedOffsetOverride covers an
// override whose RECURRENCE-ID uses an Apple fixed-offset TZID. The guard must
// match that override by its instant. Otherwise it reads the short master
// notes and lets a write replace the long override notes.
func TestClient_UpdateEvent_OccurrenceGuardMatchesFixedOffsetOverride(t *testing.T) {
	notes := longNotesText(5227)
	ics := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-rec-fixed-offset\r\n" +
		"SUMMARY:Standup\r\n" +
		"DESCRIPTION:short\r\n" +
		"DTSTART;TZID=GMT+0200:20270104T120000\r\n" +
		"DTEND;TZID=GMT+0200:20270104T123000\r\n" +
		"RRULE:FREQ=WEEKLY;COUNT=4\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:uid-rec-fixed-offset\r\n" +
		"SUMMARY:Standup\r\n" +
		foldICSLine("DESCRIPTION:"+notes) + "\r\n" +
		"RECURRENCE-ID;TZID=GMT+0200:20270111T120000\r\n" +
		"DTSTART;TZID=GMT+0200:20270111T120000\r\n" +
		"DTEND;TZID=GMT+0200:20270111T123000\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	m := newMockCalDAV(t)
	m.objects["uid-rec-fixed-offset"] = mockObject{
		path: testHomeCalendar + "uid-rec-fixed-offset.ics",
		ics:  ics,
	}
	c := m.client()

	recID := time.Date(2027, 1, 11, 10, 0, 0, 0, time.UTC)
	replacement := "short replacement"
	mustConflict(t, c.UpdateEvent(context.Background(), testHomeCalendar, "uid-rec-fixed-offset", &EventUpdate{
		Notes:        &replacement,
		Scope:        ScopeOccurrence,
		RecurrenceID: &recID,
	}))

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.puts) != 0 {
		t.Fatalf("PUTs = %d, want 0", len(m.puts))
	}
}
