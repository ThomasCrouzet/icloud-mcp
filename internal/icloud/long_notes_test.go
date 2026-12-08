package icloud

import (
	"context"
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
