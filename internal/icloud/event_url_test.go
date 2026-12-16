package icloud

import (
	"context"
	"strings"
	"testing"
	"time"

	ical "github.com/emersion/go-ical"
)

// eventURLCases are URLs that TEXT escaping would change. The long URL stays
// under MaxURLLen and is longer than one 75-octet content line.
func eventURLCases() map[string]string {
	return map[string]string{
		"comma_semicolon": "https://example.com/a?q=1,2;b",
		"all_specials":    `https://example.com/p\q;r=s:t?u=1,2;v=w\x:y`,
		"long":            "https://example.com/long?" + strings.Repeat("k=v,w;", 300) + "end",
	}
}

func icsWithURLLine(uid, urlLine string) string {
	return "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//test//EN\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:" + uid + "\r\n" +
		"SUMMARY:Planning\r\n" +
		"DTSTART:20270106T180000Z\r\n" +
		"DTEND:20270106T190000Z\r\n" +
		"DTSTAMP:20261201T000000Z\r\n" +
		urlLine + "\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
}

func TestEventURL_CreateWritesURIAndGetReturnsIt(t *testing.T) {
	for name, want := range eventURLCases() {
		t.Run(name, func(t *testing.T) {
			if len(want) > MaxURLLen {
				t.Fatalf("fixture URL is %d bytes, max %d", len(want), MaxURLLen)
			}
			m := newMockCalDAV(t)
			c := m.client()
			uid, err := c.CreateEvent(context.Background(), testHomeCalendar, &NewEvent{
				Title:     "Planning",
				StartTime: time.Date(2027, 1, 6, 18, 0, 0, 0, time.UTC),
				EndTime:   time.Date(2027, 1, 6, 19, 0, 0, 0, time.UTC),
				URL:       want,
			})
			if err != nil {
				t.Fatalf("CreateEvent() error: %v", err)
			}
			m.mu.Lock()
			if len(m.puts) != 1 {
				m.mu.Unlock()
				t.Fatalf("expected 1 PUT, got %d", len(m.puts))
			}
			put := m.puts[0]
			m.mu.Unlock()
			if !strings.Contains(put.body, "\r\nURL:"+want+"\r\n") {
				t.Errorf("PUT body does not hold the URL as one raw URI line:\n%s", put.body)
			}
			if strings.Contains(put.body, "VALUE=TEXT") {
				t.Errorf("PUT body types the URL as TEXT:\n%s", put.body)
			}

			m.mu.Lock()
			m.objects[uid] = mockObject{path: put.path, ics: put.body}
			m.mu.Unlock()
			detail, err := c.GetEvent(context.Background(), testHomeCalendar, uid)
			if err != nil {
				t.Fatalf("GetEvent() error: %v", err)
			}
			if detail.URL != want {
				t.Errorf("GetEvent URL = %q, want %q", detail.URL, want)
			}
		})
	}
}

func TestEventURL_UpdateWritesURI(t *testing.T) {
	for name, want := range eventURLCases() {
		t.Run(name, func(t *testing.T) {
			m := newMockCalDAV(t)
			m.objects["uid-url-1"] = mockObject{
				path: testHomeCalendar + "uid-url-1.ics",
				ics:  icsWithURLLine("uid-url-1", `URL;VALUE=TEXT:https://example.com/old\,x`),
			}
			c := m.client()
			newURL := want
			if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-url-1", &EventUpdate{URL: &newURL}); err != nil {
				t.Fatalf("UpdateEvent() error: %v", err)
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if len(m.puts) != 1 {
				t.Fatalf("expected 1 PUT, got %d", len(m.puts))
			}
			body := m.puts[0].body
			if !strings.Contains(body, "\r\nURL:"+want+"\r\n") {
				t.Errorf("PUT body does not hold the URL as one raw URI line:\n%s", body)
			}
			if strings.Contains(body, "VALUE=TEXT") || strings.Contains(body, "old") {
				t.Errorf("PUT body kept the old TEXT URL:\n%s", body)
			}
		})
	}
}

func TestEventURL_UpdateWithoutURLKeepsStoredBytes(t *testing.T) {
	for name, line := range map[string]string{
		"legacy_text": `URL;VALUE=TEXT:https://example.com/a?q=1\,2\;b`,
		"uri":         `URL:https://example.com/p\q;r=s:t?u=1,2;v=w`,
		"uri_param":   `URL;X-TAG=keep:https://example.com/a?q=1,2;b`,
	} {
		t.Run(name, func(t *testing.T) {
			m := newMockCalDAV(t)
			m.objects["uid-url-2"] = mockObject{path: testHomeCalendar + "uid-url-2.ics", ics: icsWithURLLine("uid-url-2", line)}
			c := m.client()
			title := "Planning (moved)"
			if err := c.UpdateEvent(context.Background(), testHomeCalendar, "uid-url-2", &EventUpdate{Title: &title}); err != nil {
				t.Fatalf("UpdateEvent() error: %v", err)
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if len(m.puts) != 1 {
				t.Fatalf("expected 1 PUT, got %d", len(m.puts))
			}
			body := m.puts[0].body
			if !strings.Contains(body, "SUMMARY:Planning (moved)") {
				t.Fatalf("PUT body lost the title change:\n%s", body)
			}
			if !strings.Contains(body, "\r\n"+line+"\r\n") {
				t.Errorf("PUT body changed the stored URL line %q:\n%s", line, body)
			}
		})
	}
}

func TestEventURL_LegacyTextURLReadsDecoded(t *testing.T) {
	const want = "https://example.com/a?q=1,2;b"
	for name, line := range map[string]string{
		"upper":  `URL;VALUE=TEXT:https://example.com/a?q=1\,2\;b`,
		"lower":  `URL;VALUE=text:https://example.com/a?q=1\,2\;b`,
		"mixed":  `URL;VALUE=TeXt:https://example.com/a?q=1\,2\;b`,
		"folded": "URL;VALUE=TEXT:https://example.com/a?q=1\\,\r\n 2\\;b",
	} {
		t.Run(name, func(t *testing.T) {
			m := newMockCalDAV(t)
			m.calendarsBody = defaultCalendarsBody()
			m.objects["uid-url-3"] = mockObject{path: testHomeCalendar + "uid-url-3.ics", ics: icsWithURLLine("uid-url-3", line)}
			c := m.client()
			detail, err := c.GetEvent(context.Background(), testHomeCalendar, "uid-url-3")
			if err != nil {
				t.Fatalf("GetEvent() error: %v", err)
			}
			if detail.URL != want {
				t.Errorf("GetEvent URL = %q, want %q", detail.URL, want)
			}
			res, err := c.SearchEvents(context.Background(), testHomeCalendar,
				time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 8, 0, 0, 0, 0, time.UTC), nil)
			if err != nil {
				t.Fatalf("SearchEvents() error: %v", err)
			}
			if len(res.Events) != 1 || res.Events[0].URL != want {
				t.Errorf("SearchEvents URL mismatch: %+v", res.Events)
			}
		})
	}
}

// A URL that is not typed TEXT is a raw URI value: backslashes, commas,
// semicolons, and colons stay as stored. A TEXT URL with an invalid escape
// keeps its raw value, as before, and the read does not fail. The read does
// not change the stored property.
func TestEventURL_ReadKeepsRawValueOutsideValidText(t *testing.T) {
	for name, tc := range map[string]struct {
		valueType string
		raw       string
	}{
		"default":        {"", `https://example.com/p\q;r=s:t?u=1,2;v=w\,x`},
		"uri":            {"URI", `https://example.com/a?q=1\,2;b`},
		"other_type":     {"BINARY", `https://example.com/a?q=1\,2`},
		"invalid_escape": {"TEXT", `https://example.com/a\x`},
		"trailing_slash": {"TEXT", `https://example.com/a\`},
	} {
		t.Run(name, func(t *testing.T) {
			event := ical.NewEvent()
			prop := ical.NewProp(ical.PropURL)
			if tc.valueType != "" {
				prop.Params.Set(ical.ParamValue, tc.valueType)
			}
			prop.Value = tc.raw
			event.Props.Set(prop)
			parsed, _, _, err := parseVEvent(event, testHomeCalendar+"raw.ics")
			if err != nil {
				t.Fatalf("parseVEvent() error: %v", err)
			}
			if parsed.URL != tc.raw {
				t.Errorf("URL = %q, want raw %q", parsed.URL, tc.raw)
			}
			stored := event.Props.Get(ical.PropURL)
			if stored.Value != tc.raw || stored.Params.Get(ical.ParamValue) != tc.valueType {
				t.Errorf("read changed the stored property: %+v", stored)
			}
		})
	}
}
