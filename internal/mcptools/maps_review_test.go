package mcptools

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// TestMapsToolDeadlineIsNotRetryableAndTheDocsSayIt pins the retryable field of
// a tool deadline in a Maps handler. The server wrapper answers every other
// tool deadline with retryable false, so Maps does the same, and the pages
// state it. A new call is safe because the tools only read, but the helper may
// still hold the first call, so the page also names the rate limit.
func TestMapsToolDeadlineIsNotRetryableAndTheDocsSayIt(t *testing.T) {
	fixture := newMapsFixture(t, false, mapsRead())
	fixture.maps.fail = context.DeadlineExceeded
	for _, tool := range mapsReadToolNames() {
		args := map[string]any{
			"get_travel_time": map[string]any{
				"origin":      map[string]any{"latitude": 45.0, "longitude": 4.0},
				"destination": map[string]any{"latitude": 45.1, "longitude": 4.1},
			},
			"search_places":   map[string]any{"text": "x", "latitude": 45.0, "longitude": 4.0},
			"geocode_address": map[string]any{"address": "x"},
			"reverse_geocode": map[string]any{"latitude": 45.0, "longitude": 4.0},
		}[tool].(map[string]any)
		payload := fixture.call(t, tool, args).errorPayload(t)
		if payload.Code != "timeout" || payload.Details["reason"] != "deadline" || payload.Retryable {
			t.Fatalf("%s payload = %+v, want timeout, reason deadline, retryable false", tool, payload)
		}
	}
	for _, path := range []string{"../../docs/maps.md", "../../docs/error-codes.md"} {
		page := readDocFile(t, path)
		var row string
		for _, line := range strings.Split(page, "\n") {
			if strings.HasPrefix(line, "| `timeout` | `deadline` |") {
				row = line
			}
		}
		if row == "" {
			t.Fatalf("%s has no row for timeout with reason deadline", path)
		}
		if !strings.Contains(row, "`retryable` is false") {
			t.Errorf("%s: the deadline row does not state that retryable is false: %s", path, row)
		}
		if strings.Contains(row, "Call again") {
			t.Errorf("%s: the deadline row says Call again, which reads as retryable: %s", path, row)
		}
	}
}

// TestRegisterMapsChecksTheCapabilityItself closes the survivor G3. The caller
// tests plan.MapsEnabled(), and MapsEnabled returns the same field as
// MapsReadEnabled, so the guard inside registerMaps never fires through that
// path: it is redundant today. It stays, as registerPhotos checks each of its
// own capabilities, so that a Maps capability added later cannot register the
// read tools without maps.read. This test calls registerMaps directly, so
// removing the guard fails it.
func TestRegisterMapsChecksTheCapabilityItself(t *testing.T) {
	off := NewCapabilityPlanFromConfig(false, config.CapabilitySet{})
	s := server.NewMCPServer("icloud-mcp", "test", server.WithToolCapabilities(false))
	if names := registerMaps(s, Deps{}, off); len(names) != 0 {
		t.Fatalf("registerMaps without maps.read returned %v", names)
	}
	if tools := s.ListTools(); len(tools) != 0 {
		t.Fatalf("registerMaps without maps.read registered %d tools", len(tools))
	}
	on := NewCapabilityPlanFromConfig(false, mapsRead())
	s = server.NewMCPServer("icloud-mcp", "test", server.WithToolCapabilities(false))
	if names := registerMaps(s, Deps{}, on); len(names) != 4 || len(s.ListTools()) != 4 {
		t.Fatalf("registerMaps with maps.read returned %v and registered %d tools", names, len(s.ListTools()))
	}
}

// TestListingAndSetupCountsFollowTheCode recomputes the counts that the
// listing copy, the setup page, and the host page state. The maximum tool
// count and the permission count come from the code. The full preset leaves
// out maps.read, so its count stays below the maximum.
func TestListingAndSetupCountsFollowTheCode(t *testing.T) {
	// The permission tokens are the cases of ParsePermissions, as scripts/check_docs.py counts them.
	source := readDocFile(t, "../../internal/config/config.go")
	start := strings.Index(source, "func ParsePermissions(")
	end := strings.Index(source[start:], "func (p Permissions) Configured()")
	if start < 0 || end < 0 {
		t.Fatal("cannot locate ParsePermissions")
	}
	tokens := map[string]bool{}
	for _, match := range regexp.MustCompile(`case "([a-z]+(?:\.[a-z]+)+)"`).FindAllStringSubmatch(source[start:start+end], -1) {
		tokens[match[1]] = true
	}
	permissions := len(tokens)
	maximum := NewCapabilityPlanFromConfig(false, allCapabilitySet()).ToolCount()
	if permissions != 32 || maximum != 81 {
		t.Fatalf("the code has %d permissions and %d tools at most; update this test and every page that states them", permissions, maximum)
	}
	full := presetToolListServer(t, "full").ListTools()
	if len(full) != 70 {
		t.Fatalf("the full preset lists %d tools, want 70", len(full))
	}
	if _, has := full["get_travel_time"]; has {
		t.Fatal("the full preset lists a Maps tool")
	}

	listing := readDocFile(t, "../../docs/distribution/listing-copy.md")
	for _, want := range []string{
		"maximum is 81.",
		"The maximum is 81 tools.",
		"one of 32 explicit permissions",
		"- 32 permissions, one for each capability.",
	} {
		if !strings.Contains(listing, want) {
			t.Errorf("listing-copy.md omits %q", want)
		}
	}
	if strings.Contains(listing, "78") || strings.Contains(listing, "31 ") {
		t.Errorf("listing-copy.md still holds a stale count")
	}
	setup := readDocFile(t, "../../docs/setup.md")
	if !strings.Contains(setup, "| `full` | every token except `maps.read`, `music.read`, and `music.write`, including") {
		t.Error("docs/setup.md does not say that the full preset leaves out maps.read")
	}
	hosts := readDocFile(t, "../../docs/agent-hosts.md")
	if !strings.Contains(hosts, "Exactly **25** product environment variables: 23 that the server uses, and 2 deprecated") {
		t.Error("docs/agent-hosts.md does not say which names the count of 24 covers")
	}
	if !strings.Contains(hosts, "and 81 when\nexplicit permissions and domain gates enable every capability") {
		t.Error("docs/agent-hosts.md does not state the maximum of 81 tools")
	}
}

func allCapabilitySet() config.CapabilitySet {
	return config.CapabilitySet{
		CalendarRead: true, CalendarWrite: true, CalendarDelete: true,
		CalendarCollections: true, CalendarCollectionsDelete: true,
		ContactsRead: true, ContactsWrite: true, ContactsDelete: true,
		MailRead: true, MailMutate: true, MailTrash: true, MailSend: true, MailArchive: true,
		MailAttachmentsRead: true, MailAttachmentsSend: true, MailDrafts: true,
		MailMailboxesWrite: true, MailMailboxesDelete: true,
		RemindersRead: true, RemindersWrite: true, RemindersDelete: true,
		RemindersLists: true, RemindersListsDelete: true,
		DriveRead: true, DriveWrite: true, DriveDelete: true,
		PhotosRead: true, PhotosWrite: true,
		MapsRead: true, MusicRead: true, MusicWrite: true,
	}
}

// TestAnOlderHelperIsNamedInTheMapsTroubleshooting covers F10. A helper from a
// release before Maps exits at start with "does not serve: maps", and the Go
// client sees launch_failed. The pages tell the caller to update the helper.
func TestAnOlderHelperIsNamedInTheMapsTroubleshooting(t *testing.T) {
	for _, path := range []string{"../../docs/maps.md", "../../docs/error-codes.md"} {
		page := readDocFile(t, path)
		found := false
		for _, line := range strings.Split(page, "\n") {
			if strings.Contains(line, "`launch_failed`") && strings.Contains(line, "older release") &&
				strings.Contains(line, "same release as the binary") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s has no launch_failed row about a helper from an older release", path)
		}
	}
}

// TestPagesDoNotClaimThatTheFullPresetGrantsEveryEffect pins the pages that
// describe the full preset. No shipped preset grants maps.read, so the full
// preset does not grant every effect: a Maps call sends text to Apple. The
// README row, the setup page, and the summary in the setup menu all say so.
func TestPagesDoNotClaimThatTheFullPresetGrantsEveryEffect(t *testing.T) {
	readme := readDocFile(t, "../../README.md")
	if !strings.Contains(readme, "| `full` | Every effect except Maps and Music, including each delete and Mail send.") {
		t.Error("README.md: the full preset row does not say that Maps stays out")
	}
	if strings.Contains(readme, "| `full` | Every effect, including") {
		t.Error("README.md: the full preset row still claims every effect")
	}
	setup := readDocFile(t, "../../docs/setup.md")
	if !strings.Contains(setup, "`full` grants every effect except Maps and Music.") {
		t.Error("docs/setup.md: the full preset paragraph does not say that Maps stays out")
	}
	if strings.Contains(setup, "`full` grants every effect.") {
		t.Error("docs/setup.md: the full preset paragraph still claims every effect")
	}
}

// TestPagesStateTheBudgetSlotRuleAndThatCodeFiveIsForDirectionsOnly pins two
// sentences of the second review. A request keeps the budget slots that it
// reserved, also when it stops early, and MapKit error 5 gives no_direction
// for directions only. Each page that names error 5 says which calls it covers.
func TestPagesStateTheBudgetSlotRuleAndThatCodeFiveIsForDirectionsOnly(t *testing.T) {
	maps := readDocFile(t, "../../docs/maps.md")
	flat := strings.Join(strings.Fields(maps), " ")
	for _, want := range []string{
		"A request keeps the slots that it reserved, also when it stops early",
		"a slot that a request reserved but did not use is not given back",
		"Error 5 gives `no_direction` for directions only.",
		"A geocode, a reverse geocode, or a search that fails with error 5 is `upstream`",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("docs/maps.md lacks %q", want)
		}
	}
	for _, path := range []string{"../../docs/maps.md", "../../docs/error-codes.md", "../../docs/decisions/0011-maps-domain.md"} {
		page := readDocFile(t, path)
		for _, line := range strings.Split(page, "\n") {
			if !strings.HasPrefix(line, "| `unavailable` | `no_direction` |") && !strings.HasPrefix(line, "| `MKErrorDomain` 5") {
				continue
			}
			if !strings.Contains(line, "directions call") && !strings.Contains(line, "on a geocode") {
				t.Errorf("%s: a row about error 5 does not say that it covers directions calls: %s", path, line)
			}
		}
	}
	errors := strings.Join(strings.Fields(readDocFile(t, "../../docs/error-codes.md")), " ")
	if !strings.Contains(errors, "Error 5 on a geocode, a reverse geocode, or a search is `upstream`, not `no_direction`") {
		t.Error("docs/error-codes.md does not say that error 5 on a place call is upstream")
	}
	adr := strings.Join(strings.Fields(readDocFile(t, "../../docs/decisions/0011-maps-domain.md")), " ")
	if !strings.Contains(adr, "Code 5 gives `no_direction` for directions only") {
		t.Error("ADR 0011 does not say that code 5 gives no_direction for directions only")
	}
}
