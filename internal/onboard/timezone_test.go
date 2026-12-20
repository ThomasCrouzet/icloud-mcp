package onboard

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	_ "time/tzdata" // the zone names must not depend on the zoneinfo files of the host
)

func noLocaltime() (string, error) { return "", errors.New("no /etc/localtime") }

func localtimeTarget(target string) func() (string, error) {
	return func() (string, error) { return target, nil }
}

// TestDetectZoneReadsTheSourcesInOrder covers #388: TZ first, then the target
// of /etc/localtime, then the local zone name. Every source is injected, so
// the zone of the test host has no effect.
func TestDetectZoneReadsTheSourcesInOrder(t *testing.T) {
	cases := []struct {
		name    string
		sources ZoneSources
		want    string
	}{
		{"TZ name", ZoneSources{TZ: "Europe/Berlin", Localtime: localtimeTarget("/usr/share/zoneinfo/Asia/Tokyo")}, "Europe/Berlin"},
		{"TZ with colon", ZoneSources{TZ: ":America/New_York", Localtime: noLocaltime}, "America/New_York"},
		{"TZ as a zoneinfo path", ZoneSources{TZ: "/usr/share/zoneinfo/Europe/Rome", Localtime: noLocaltime}, "Europe/Rome"},
		{"invalid TZ falls back to localtime", ZoneSources{TZ: "Mars/Olympus", Localtime: localtimeTarget("/usr/share/zoneinfo/Asia/Tokyo")}, "Asia/Tokyo"},
		{"relative localtime target", ZoneSources{Localtime: localtimeTarget("../usr/share/zoneinfo/Europe/Paris")}, "Europe/Paris"},
		{"macOS localtime target", ZoneSources{Localtime: localtimeTarget("/var/db/timezone/zoneinfo/Australia/Sydney")}, "Australia/Sydney"},
		{"local zone name", ZoneSources{Localtime: noLocaltime, LocalName: "Europe/Madrid"}, "Europe/Madrid"},
		{"Local is not a zone", ZoneSources{Localtime: noLocaltime, LocalName: "Local"}, ""},
		{"localtime outside zoneinfo", ZoneSources{Localtime: localtimeTarget("/etc/custom-zone"), LocalName: "Local"}, ""},
		{"dot segments are refused", ZoneSources{TZ: "../../etc/passwd", Localtime: localtimeTarget("/usr/share/zoneinfo/../../../etc/passwd")}, ""},
		{"nil localtime source", ZoneSources{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectZone(tc.sources); got != tc.want {
				t.Fatalf("DetectZone() = %q, want %q", got, tc.want)
			}
		})
	}
}

// zoneSetup returns interactive read-only setup options for the generic host
// with an injected system zone. The answers are the Apple ID, the password,
// the preset, the Mail address, and then the extra answers.
func zoneSetup(t *testing.T, zone string, extra string) (SetupOptions, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	input := inputPipe(t, "owner@example.invalid\napp-specific-password\n\n\n"+extra)
	options := setupOptions(t, input, &out)
	options.HostName = "generic"
	options.SystemZone = func() string { return zone }
	return options, &out
}

func TestSetupOffersTheSystemTimeZone(t *testing.T) {
	options, out := zoneSetup(t, "Europe/Paris", "\n")
	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.String(), "Time zone [Europe/Paris]: ") {
		t.Fatalf("setup did not offer the system zone: %s", out.String())
	}
	if !strings.Contains(result.Block, `"ICLOUD_MCP_DEFAULT_TZ": "Europe/Paris"`) {
		t.Fatalf("the block omits the accepted zone: %s", result.Block)
	}
}

func TestSetupAsksAgainAfterAnAnswerThatIsNotAZone(t *testing.T) {
	options, out := zoneSetup(t, "Europe/Paris", "Mars/Olympus\nLocal\nAmerica/New_York\n")
	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := strings.Count(out.String(), "Time zone [Europe/Paris]: "); got != 3 {
		t.Fatalf("time zone questions = %d, want 3: %s", got, out.String())
	}
	if !strings.Contains(result.Block, `"ICLOUD_MCP_DEFAULT_TZ": "America/New_York"`) {
		t.Fatalf("the block omits the answered zone: %s", result.Block)
	}
}

func TestSetupWithoutAReadableZoneAsksNoTimeZone(t *testing.T) {
	options, out := zoneSetup(t, "", "")
	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(out.String(), "Time zone") || strings.Contains(result.Block, "ICLOUD_MCP_DEFAULT_TZ") {
		t.Fatalf("a host without a readable zone changed the flow: %s\n%s", out.String(), result.Block)
	}
}

func TestSetupTimeZoneFlagAndNonInteractiveModeAskNothing(t *testing.T) {
	options, out := zoneSetup(t, "Europe/Paris", "")
	options.DefaultTimezone = "Asia/Tokyo"
	result, err := Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(out.String(), "Time zone") || !strings.Contains(result.Block, `"ICLOUD_MCP_DEFAULT_TZ": "Asia/Tokyo"`) {
		t.Fatalf("the flag did not replace the question: %s\n%s", out.String(), result.Block)
	}

	var plain bytes.Buffer
	options = setupOptions(t, inputPipe(t, "app-specific-password\n"), &plain)
	options.NonInteractive = true
	options.Email = "owner@example.invalid"
	options.HostName = "generic"
	options.SystemZone = func() string { return "Europe/Paris" }
	result, err = Run(options)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(result.Block, "ICLOUD_MCP_DEFAULT_TZ") {
		t.Fatalf("non-interactive setup used the system zone: %s", result.Block)
	}
}
