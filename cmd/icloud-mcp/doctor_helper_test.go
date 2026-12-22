package main

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// doctorDisabledDomainProbe reports every network domain as disabled, so a test
// stays offline and reads only the helper lines.
func doctorDisabledDomainProbe(_ *config.Config, name string) doctorDomain {
	return doctorDomain{Domain: name, Status: "disabled"}
}

// doctorHelperStub replaces the local helper probe of one run. A domain that the
// configuration does not enable must never reach it, so a missing entry fails
// the test.
func doctorHelperStub(t *testing.T, status map[string]doctorDomain) {
	t.Helper()
	previous := doctorHelperDomainProbe
	doctorHelperDomainProbe = func(_ *config.Config, domain helperDomain, _ time.Duration) doctorDomain {
		entry, ok := status[domain.name]
		if !ok {
			t.Fatalf("doctor probed the helper domain %q without a reviewed case", domain.name)
		}
		return entry
	}
	t.Cleanup(func() { doctorHelperDomainProbe = previous })
}

// TestDoctorReportsHelperDomains proves that doctor covers Reminders, iCloud
// Drive, and Photos when they are enabled: it prints their state, returns it in
// JSON, and exits 1 when one of them is not ready.
func TestDoctorReportsHelperDomains(t *testing.T) {
	cases := []struct {
		name     string
		status   string
		probe    doctorDomain
		wantExit int
		wantText []string
	}{
		{
			name:     "ready",
			status:   "ready",
			probe:    doctorDomain{Domain: "reminders", Status: "ready", HelperVersion: "1.9.0", MacOSVersion: "14.5", Authorization: "full_access"},
			wantExit: 0,
			wantText: []string{"reminders: ready", "authorization=full_access", "helper_version=1.9.0"},
		},
		{
			name:     "helper-missing",
			status:   "unavailable",
			probe:    doctorDomain{Domain: "reminders", Status: "unavailable", ErrorCode: "unavailable", Reason: "helper_not_found"},
			wantExit: 1,
			wantText: []string{"reminders: unavailable", "reason=helper_not_found"},
		},
		{
			name:     "grant-missing",
			status:   "authorization_required",
			probe:    doctorDomain{Domain: "reminders", Status: "authorization_required", ErrorCode: "authorization", Authorization: "denied"},
			wantExit: 1,
			wantText: []string{"reminders: authorization_required"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doctorHelperStub(t, map[string]doctorDomain{
				"reminders": tc.probe,
				"drive":     {Domain: "drive", Status: "disabled"},
				"photos":    {Domain: "photos", Status: "disabled"},
			})
			cfg := &config.Config{EnableReminders: true}

			var text bytes.Buffer
			if got := runDoctorWithProbe(cfg, "text", &text, doctorDisabledDomainProbe); got != tc.wantExit {
				t.Fatalf("text exit = %d, want %d; %s", got, tc.wantExit, text.String())
			}
			for _, want := range tc.wantText {
				if !strings.Contains(text.String(), want) {
					t.Fatalf("text output omits %q: %s", want, text.String())
				}
			}

			var encoded bytes.Buffer
			if got := runDoctorWithProbe(cfg, "json", &encoded, doctorDisabledDomainProbe); got != tc.wantExit {
				t.Fatalf("json exit = %d, want %d; %s", got, tc.wantExit, encoded.String())
			}
			var report doctorReport
			if err := json.Unmarshal(encoded.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			entry, ok := doctorFindDomain(report, "reminders")
			if !ok {
				t.Fatalf("json report has no reminders entry: %s", encoded.String())
			}
			if entry.Status != tc.status {
				t.Fatalf("json reminders status = %q, want %q", entry.Status, tc.status)
			}
			if tc.status == "ready" && (entry.HelperVersion != "1.9.0" || entry.Authorization != "full_access") {
				t.Fatalf("json reminders entry lost the status fields: %+v", entry)
			}
			if tc.status != "ready" && entry.ErrorCode == "" {
				t.Fatalf("json reminders entry carries no error code: %+v", entry)
			}
		})
	}
}

// TestDoctorHelperReportKeepsSetupExitCode proves that a helper domain which is
// not ready is reported without failing setup, which writes the profile before
// the signed helper is installed and authorized.
func TestDoctorHelperReportKeepsSetupExitCode(t *testing.T) {
	doctorHelperStub(t, map[string]doctorDomain{
		"reminders": {Domain: "reminders", Status: "unavailable", ErrorCode: "unavailable", Reason: "helper_not_found"},
	})
	cfg := &config.Config{EnableReminders: true}
	var out bytes.Buffer
	if got := runDoctorReport(cfg, "text", &out, doctorDisabledDomainProbe, helperStatusTimeout, false); got != 0 {
		t.Fatalf("setup exit = %d, want 0; %s", got, out.String())
	}
	if !strings.Contains(out.String(), "reminders: unavailable reason=helper_not_found") {
		t.Fatalf("setup diagnostic omitted the helper line: %s", out.String())
	}
	var flagged bytes.Buffer
	if got := runDoctorReport(cfg, "text", &flagged, doctorDisabledDomainProbe, helperStatusTimeout, true); got != 1 {
		t.Fatalf("doctor exit = %d, want 1; %s", got, flagged.String())
	}
}

// TestDoctorSkipsDisabledHelperDomains proves doctor makes no local helper call
// for a domain that the configuration does not enable.
func TestDoctorSkipsDisabledHelperDomains(t *testing.T) {
	doctorHelperStub(t, map[string]doctorDomain{})
	var out bytes.Buffer
	if got := runDoctorWithProbe(&config.Config{}, "json", &out, doctorDisabledDomainProbe); got != 0 {
		t.Fatalf("exit = %d, want 0; %s", got, out.String())
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"reminders", "drive", "photos", "maps"} {
		entry, ok := doctorFindDomain(report, name)
		if !ok {
			t.Fatalf("json report has no %s entry", name)
		}
		if entry.Status != "disabled" {
			t.Fatalf("%s status = %q, want disabled", name, entry.Status)
		}
	}
}

// TestDoctorListsEveryCapabilityToken proves the report lists every capability
// token that the configuration accepts, not a subset.
func TestDoctorListsEveryCapabilityToken(t *testing.T) {
	cfg := &config.Config{EnableReminders: true}
	doctorHelperStub(t, map[string]doctorDomain{
		"reminders": {Domain: "reminders", Status: "ready", Authorization: "full_access"},
	})
	var out bytes.Buffer
	if got := runDoctorWithProbe(cfg, "json", &out, doctorDisabledDomainProbe); got != 0 {
		t.Fatalf("exit = %d, want 0; %s", got, out.String())
	}
	var report doctorReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	// One token, calendar.schedule, is a separate grant without its own
	// CapabilitySet field.
	want := reflect.TypeOf(config.CapabilitySet{}).NumField() + 1
	if len(report.Capabilities) != want {
		t.Fatalf("capabilities = %d, want %d", len(report.Capabilities), want)
	}
	fields := reflect.TypeOf(config.CapabilitySet{})
	for index := 0; index < fields.NumField(); index++ {
		name := fields.Field(index).Name
		key := strings.ToLower(name[:1]) + name[1:]
		if _, ok := report.Capabilities[key]; !ok {
			t.Fatalf("capabilities omit %q", key)
		}
	}
	if value, ok := report.Capabilities["calendarSchedule"]; !ok {
		t.Fatal("capabilities omit calendarSchedule")
	} else if value {
		t.Fatal("calendarSchedule reported granted without the token")
	}
	if !report.Capabilities["remindersRead"] {
		t.Fatalf("capabilities lost the enabled Reminders read token: %v", report.Capabilities)
	}
}

// doctorStatusClient records the deadline of the context of its status
// exchange and answers with the status it holds.
type doctorStatusClient struct {
	status   helperclient.Status
	deadline time.Time
}

func (c *doctorStatusClient) Status(ctx context.Context) (helperclient.Status, error) {
	c.deadline, _ = ctx.Deadline()
	return c.status, nil
}

func (c *doctorStatusClient) RequestAccess(ctx context.Context) (helperclient.Status, error) {
	return c.Status(ctx)
}

// TestDoctorHelperDomainWaitsForAFirstLaunch proves that the helper probe
// waits as long as the helper status command: the first launch of a
// quarantined helper copy can exceed the network probe bound.
func TestDoctorHelperDomainWaitsForAFirstLaunch(t *testing.T) {
	client := &doctorStatusClient{status: helperclient.Status{
		HelperVersion: "1.11.0",
		MacOSVersion:  "14.5",
		Authorization: reminders.AuthorizationFullAccess,
	}}
	domain := helperDomain{
		name:      machelper.DomainReminders,
		supported: func() bool { return true },
		newClient: func(time.Duration) helperClient { return client },
	}
	entry := doctorHelperDomain(&config.Config{}, domain, helperStatusTimeout)
	if entry.Status != "ready" {
		t.Fatalf("helper status = %q, want ready", entry.Status)
	}
	if entry.HelperVersion != "1.11.0" {
		t.Fatalf("helper entry lost the status fields: %+v", entry)
	}
	if remaining := time.Until(client.deadline); remaining < helperStatusTimeout-time.Second || remaining > helperStatusTimeout {
		t.Fatalf("helper probe deadline is %s away, want %s", remaining.Round(time.Millisecond), helperStatusTimeout)
	}
}

// TestDoctorNotDarwinMessageNamesTheNextSteps proves that a macOS-only domain
// which this build cannot run keeps exit status 1 and that the report tells
// the operator what to do about it.
func TestDoctorNotDarwinMessageNamesTheNextSteps(t *testing.T) {
	doctorHelperStub(t, map[string]doctorDomain{
		"reminders": {Domain: "reminders", Status: "unavailable", ErrorCode: "unavailable", Reason: helperclient.ReasonNotDarwin},
		"drive":     {Domain: "drive", Status: "disabled"},
		"photos":    {Domain: "photos", Status: "disabled"},
	})
	var out bytes.Buffer
	if got := runDoctorWithProbe(&config.Config{EnableReminders: true}, "text", &out, doctorDisabledDomainProbe); got != 1 {
		t.Fatalf("exit = %d, want 1; %s", got, out.String())
	}
	if !strings.Contains(out.String(), "reminders: unavailable reason=not_darwin") {
		t.Fatalf("report lost the not_darwin line: %s", out.String())
	}
	for _, want := range []string{
		"this build cannot run the macOS helper app",
		"Disable Reminders, iCloud Drive, Photos, Maps and Apple Music, or use a setup preset that leaves them out",
		"ICLOUD_MCP_ENABLE_REMINDERS",
		"ICLOUD_MCP_ENABLE_DRIVE",
		"ICLOUD_MCP_ENABLE_PHOTOS",
		"ICLOUD_MCP_ENABLE_MAPS",
		"ICLOUD_MCP_ENABLE_MUSIC",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("report omits the next step %q: %s", want, out.String())
		}
	}

	// A configuration that enables no macOS-only domain prints no such advice.
	doctorHelperStub(t, map[string]doctorDomain{})
	var quiet bytes.Buffer
	if got := runDoctorWithProbe(&config.Config{}, "text", &quiet, doctorDisabledDomainProbe); got != 0 {
		t.Fatalf("exit = %d, want 0; %s", got, quiet.String())
	}
	if strings.Contains(quiet.String(), "macOS helper app") {
		t.Fatalf("report printed the not_darwin advice without such a domain: %s", quiet.String())
	}
}

// TestDoctorHelperProbeBoundStaysSeparate proves that the two bounds stay
// separate: a -doctor run gives the helper status exchange the bound of the
// helper status command, and a caller that states no helper bound keeps the
// network probe bound, which the setup diagnostic uses.
func TestDoctorHelperProbeBoundStaysSeparate(t *testing.T) {
	var bounds []time.Duration
	previous := doctorHelperDomainProbe
	doctorHelperDomainProbe = func(_ *config.Config, domain helperDomain, helperTimeout time.Duration) doctorDomain {
		bounds = append(bounds, helperTimeout)
		return doctorDomain{Domain: domain.name, Status: "ready"}
	}
	t.Cleanup(func() { doctorHelperDomainProbe = previous })
	if doctorProbeTimeout >= helperStatusTimeout {
		t.Fatalf("network bound %s must stay below the helper bound %s", doctorProbeTimeout, helperStatusTimeout)
	}
	cfg := &config.Config{EnableReminders: true}
	var out bytes.Buffer
	if got := runDoctorWithProbe(cfg, "text", &out, doctorDisabledDomainProbe); got != 0 {
		t.Fatalf("doctor exit = %d, want 0; %s", got, out.String())
	}
	if got := runDoctorReport(cfg, "text", &out, doctorDisabledDomainProbe, 0, false); got != 0 {
		t.Fatalf("setup exit = %d, want 0; %s", got, out.String())
	}
	want := []time.Duration{helperStatusTimeout, doctorProbeTimeout}
	if len(bounds) != len(want) {
		t.Fatalf("helper probes = %v, want %v", bounds, want)
	}
	for index, bound := range bounds {
		if bound != want[index] {
			t.Fatalf("helper probe %d bound = %s, want %s", index, bound, want[index])
		}
	}
}

// doctorFindDomain returns one domain entry of a report.
func doctorFindDomain(report doctorReport, name string) (doctorDomain, bool) {
	for _, domain := range report.Domains {
		if domain.Domain == name {
			return domain, true
		}
	}
	return doctorDomain{}, false
}

// TestDoctorLaunchGetsTheHelperStatusBudget proves that the doctor gives the
// helper launch the bound of the helper status command, for the LaunchServices
// open step and for the socket wait, where a tool call keeps 10 s and 5 s.
func TestDoctorLaunchGetsTheHelperStatusBudget(t *testing.T) {
	recorder := recordLaunches(t)
	var domain helperDomain
	for _, candidate := range helperDomains() {
		if candidate.name == machelper.DomainReminders {
			domain = candidate
		}
	}
	if domain.newClient == nil {
		t.Fatal("the helper command serves no reminders domain")
	}
	// The platform gate is off on a build that is not for macOS. This test
	// reads the launch bound, which the gate does not change.
	domain.supported = func() bool { return true }

	entry := doctorHelperDomain(&config.Config{}, domain, helperStatusTimeout)
	if entry.Status != "unavailable" {
		t.Fatalf("helper status = %q, want unavailable; %+v", entry.Status, entry)
	}
	if len(recorder.options) != 1 {
		t.Fatalf("launches = %d, want 1", len(recorder.options))
	}
	open, poll, message := recorder.options[0].Bounds()
	if open != helperStatusTimeout {
		t.Fatalf("doctor launch open bound = %s, want %s", open, helperStatusTimeout)
	}
	if poll != helperStatusTimeout {
		t.Fatalf("doctor launch socket wait = %s, want %s", poll, helperStatusTimeout)
	}
	if !strings.Contains(message, "30 s") {
		t.Fatalf("doctor launch failure message = %q, want the effective bound", message)
	}
}

// TestDoctorProbesMapsOnlyWhenItsGateIsOn proves that doctor reads the status
// of the Maps domain only for a configuration that grants maps.read, and that
// the status needs no grant and sends nothing to Apple.
func TestDoctorProbesMapsOnlyWhenItsGateIsOn(t *testing.T) {
	doctorHelperStub(t, map[string]doctorDomain{
		"maps": {Domain: "maps", Status: "ready", HelperVersion: "1.9.0", Authorization: "not_required"},
	})
	cfg, err := config.LoadFrom(func(key string) string {
		return map[string]string{
			"ICLOUD_MCP_EMAIL": "owner@example.invalid", "ICLOUD_MCP_ENABLE_MAPS": "true",
			"ICLOUD_MCP_PERMISSIONS": "maps.read", "ICLOUD_MCP_READ_ONLY": "true",
		}[key]
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if got := runDoctorWithProbe(cfg, "text", &out, doctorDisabledDomainProbe); got != 0 {
		t.Fatalf("exit = %d, want 0; %s", got, out.String())
	}
	if !strings.Contains(out.String(), "maps: ready") || !strings.Contains(out.String(), "authorization=not_required") {
		t.Fatalf("report omits the Maps line: %s", out.String())
	}
	if !doctorHelperAuthorized("maps", "not_required") || doctorHelperAuthorized("maps", "denied") {
		t.Fatal("the Maps domain is ready only with the not_required status")
	}
}
