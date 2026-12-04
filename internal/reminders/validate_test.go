package reminders

import (
	"strings"
	"testing"
)

func TestValidators(t *testing.T) {
	checks := []struct {
		name string
		got  bool
		want bool
	}{
		{"title ok", ValidTitle("Buy milk"), true},
		{"title blank", ValidTitle("  "), false},
		{"title newline", ValidTitle("a\nb"), false},
		{"title long", ValidTitle(strings.Repeat("a", MaxTitleBytes+1)), false},
		{"title bad utf8", ValidTitle("\xff"), false},
		{"title c1", ValidTitle("a\u0085b"), false},
		{"notes newline", ValidNotes("a\nb\tc"), true},
		{"notes cr", ValidNotes("a\rb"), false},
		{"notes long", ValidNotes(strings.Repeat("a", MaxNotesBytes+1)), false},
		{"search text", ValidSearchText("milk"), true},
		{"search long", ValidSearchText(strings.Repeat("a", MaxSearchTextBytes+1)), false},
		{"url https", ValidURL("https://example.invalid/x"), true},
		{"url mailto", ValidURL("mailto:a@example.invalid"), true},
		{"url ftp", ValidURL("ftp://example.invalid/"), false},
		{"url relative", ValidURL("/x"), false},
		{"url space", ValidURL("https://example.invalid/a b"), false},
		{"url empty host", ValidURL("https:///x"), false},
		{"url long", ValidURL("https://example.invalid/" + strings.Repeat("a", MaxURLBytes)), false},
		{"priority 9", ValidPriority(9), true},
		{"priority 10", ValidPriority(10), false},
		{"priority -1", ValidPriority(-1), false},
		{"zone paris", ValidTimeZone("Europe/Paris"), true},
		{"zone local", ValidTimeZone("Local"), false},
		{"zone bogus", ValidTimeZone("Nowhere/Invalid"), false},
		{"zone empty", ValidTimeZone(""), false},
		{"timestamp", ValidTimestamp("2026-12-04T20:54:06.389Z"), true},
		{"timestamp no ms", ValidTimestamp("2026-12-04T20:54:06Z"), false},
		{"timestamp offset", ValidTimestamp("2026-12-04T20:54:06.389+01:00"), false},
		{"timestamp invalid day", ValidTimestamp("2026-02-30T20:54:06.389Z"), false},
		{"reason ok", validReason("tcc_denied"), true},
		{"reason upper", validReason("TCC"), false},
		{"reason empty", validReason(""), false},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s = %v, want %v", check.name, check.got, check.want)
		}
	}
}

func TestParseDateValue(t *testing.T) {
	allDay, err := ParseDateValue("2026-12-05")
	if err != nil || !allDay {
		t.Fatalf("all-day = %v, %v", allDay, err)
	}
	allDay, err = ParseDateValue("2026-12-05T09:00:00+01:00")
	if err != nil || allDay {
		t.Fatalf("timed = %v, %v", allDay, err)
	}
	for _, bad := range []string{"2026-13-05", "2026-12-05T09:00:00", "tomorrow", "", strings.Repeat("9", 41)} {
		if _, err := ParseDateValue(bad); err == nil {
			t.Errorf("ParseDateValue(%q) accepted", bad)
		}
	}
}

func TestValidateSearchRange(t *testing.T) {
	cases := []struct {
		from, to, field string
	}{
		{"", "", ""},
		{"2026-01-01T00:00:00Z", "2026-12-31T00:00:00Z", ""},
		{"2026-01-01T00:00:00Z", "", "due_to"},
		{"", "2026-01-01T00:00:00Z", "due_from"},
		{"bad", "2026-01-01T00:00:00Z", "due_from"},
		{"2026-01-01T00:00:00Z", "bad", "due_to"},
		{"2026-02-01T00:00:00Z", "2026-01-01T00:00:00Z", "due_to"},
		{"2026-01-01T00:00:00Z", "2027-01-03T00:00:00Z", "due_to"},
	}
	for _, c := range cases {
		field, err := ValidateSearchRange(c.from, c.to)
		if field != c.field || (c.field == "") != (err == nil) {
			t.Errorf("ValidateSearchRange(%q, %q) = %q, %v; want field %q", c.from, c.to, field, err, c.field)
		}
	}
}

func TestAuthorizationReason(t *testing.T) {
	want := map[string]string{
		AuthorizationFullAccess: "", AuthorizationNotDetermined: ReasonTCCNotDetermined,
		AuthorizationDenied: ReasonTCCDenied, AuthorizationRestricted: ReasonTCCRestricted,
		AuthorizationWriteOnly: ReasonTCCWriteOnly, "other": "tcc_unknown",
	}
	for status, reason := range want {
		if got := AuthorizationReason(status); got != reason {
			t.Errorf("AuthorizationReason(%q) = %q, want %q", status, got, reason)
		}
	}
}

func TestErrorText(t *testing.T) {
	err := &Error{Code: CodeUnavailable, Reason: ReasonNotDarwin, Message: "m"}
	if err.Error() != "unavailable (not_darwin): m" {
		t.Fatalf("Error() = %q", err.Error())
	}
	if (&Error{Code: CodeTimeout, Message: "m"}).Error() != "timeout: m" {
		t.Fatal("Error() without reason")
	}
	var nilErr *Error
	if nilErr.Error() != "" || AsError(nil) != nil {
		t.Fatal("nil error handling")
	}
}
