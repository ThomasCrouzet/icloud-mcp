package mcptools

import "testing"

// An object that an earlier version wrote has URL;VALUE=TEXT with escaped
// punctuation. get_event and search_events return the original URL.
func TestProtocolEventURLLegacyTextReadsDecoded(t *testing.T) {
	const want = "https://example.com/a?q=1,2;b"
	f := newCalendarTextProtocol(t, calendarTextObject("SUMMARY:Planning\nURL;VALUE=TEXT:https://example.com/a?q=1\\,2\\;b\n", ""))
	t.Run("get_event", func(t *testing.T) {
		var got getEventDTO
		f.call(t, "get_event", nil, false, &got)
		if got.URL != want {
			t.Errorf("get_event url = %q, want %q", got.URL, want)
		}
	})
	t.Run("search_events", func(t *testing.T) {
		var got searchEventsResponse
		f.call(t, "search_events", nil, false, &got)
		if got.Count != 1 || got.Events[0].URL != want {
			t.Errorf("search_events url mismatch: %+v", got.Events)
		}
	})
}
