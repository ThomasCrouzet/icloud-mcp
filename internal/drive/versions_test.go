package drive

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

const sampleVersionID = "YnBsaXN0MDDUAQIDBAUGBwpYJHZlcnNpb25ZJGFyY2hpdmVyVCR0b3BYJG9iamVjdHM="

// altID returns a valid identifier that differs from sampleVersionID.
func altID(n int) string { return "QUJD" + strings.Repeat("A", n) }

func versionRow(id string, current bool) map[string]any {
	return map[string]any{
		"version_id": id, "modified": "2026-12-10T20:00:00.123456789Z",
		"local": true, "conflict": false, "current": current,
	}
}

func TestListVersionsSendsTheCanonicalPathAndReturnsRows(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListVersions] = map[string]any{
		"path":      "/Notes/a.txt",
		"versions":  []any{versionRow(sampleVersionID, true), versionRow(altID(1), false)},
		"truncated": false,
	}
	result, err := newClient(helper).ListVersions(context.Background(), "Notes//a.txt")
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	if got := helper.last()["op"]; got != OpListVersions {
		t.Fatalf("op = %v", got)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["path"] != "/Notes/a.txt" {
		t.Fatalf("path = %v, want the canonical form", args["path"])
	}
	if len(result.Versions) != 2 || !result.Versions[0].Current || result.Versions[1].Current {
		t.Fatalf("versions = %+v", result.Versions)
	}
}

func TestListVersionsRefusesATraversalAndTheRoot(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for _, path := range []string{"../x", "/a/../b", "a\x00b", "/", ""} {
		_, err := client.ListVersions(context.Background(), path)
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
			t.Fatalf("ListVersions(%q) = %v, want validation", path, err)
		}
	}
	if helper.count() != 0 {
		t.Fatalf("a refused path reached the helper %d times", helper.count())
	}
}

func TestListVersionsBoundsTheRowsAtFifty(t *testing.T) {
	helper := newFakeHelper()
	rows := make([]any, 0, MaxVersionRows+1)
	for i := 0; i <= MaxVersionRows; i++ {
		rows = append(rows, versionRow(altID(i%3), i == 0))
	}
	helper.replies[OpListVersions] = map[string]any{"path": "/a.txt", "versions": rows, "truncated": true}
	_, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("51 rows: err = %v, want protocol_error", err)
	}
	helper.replies[OpListVersions] = map[string]any{"path": "/a.txt", "versions": rows[:MaxVersionRows], "truncated": true}
	result, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
	if err != nil || len(result.Versions) != MaxVersionRows || !result.Truncated {
		t.Fatalf("50 rows: %v %+v", err, result)
	}
}

func TestListVersionsRefusesABadRow(t *testing.T) {
	cases := map[string]map[string]any{
		"another path":       {"path": "/b.txt", "versions": []any{versionRow(sampleVersionID, true)}, "truncated": false},
		"two current rows":   {"path": "/a.txt", "versions": []any{versionRow(sampleVersionID, true), versionRow(altID(1), true)}, "truncated": false},
		"an oversized id":    {"path": "/a.txt", "versions": []any{versionRow(strings.Repeat("A", MaxVersionIDBytes+1), true)}, "truncated": false},
		"an id with a space": {"path": "/a.txt", "versions": []any{versionRow("AA AA", true)}, "truncated": false},
		"a bad date": {"path": "/a.txt", "versions": []any{map[string]any{
			"version_id": sampleVersionID, "modified": "yesterday", "local": true, "conflict": false, "current": true}}, "truncated": false},
	}
	for name, reply := range cases {
		helper := newFakeHelper()
		helper.replies[OpListVersions] = reply
		_, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
			t.Fatalf("%s: err = %v, want protocol_error", name, err)
		}
	}
}

func TestEmptyVersionListIsNotAFault(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListVersions] = map[string]any{"path": "/a.txt", "versions": []any{versionRow(sampleVersionID, true)}, "truncated": false}
	result, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
	if err != nil || len(result.Versions) != 1 {
		t.Fatalf("one current row: %v %+v", err, result)
	}
	helper.replies[OpListVersions] = map[string]any{"path": "/a.txt", "versions": []any{}, "truncated": false}
	result, err = newClient(helper).ListVersions(context.Background(), "/a.txt")
	if err != nil || result.Versions == nil || len(result.Versions) != 0 {
		t.Fatalf("an empty reply must stay an empty list: %v %+v", err, result)
	}
}

func TestVersionIDRules(t *testing.T) {
	good := []string{sampleVersionID, "AAAA", "AA==", strings.Repeat("A", MaxVersionIDBytes)}
	for _, id := range good {
		if err := ValidVersionID(id); err != nil {
			t.Fatalf("ValidVersionID(%q...) = %v", id[:min(8, len(id))], err)
		}
	}
	bad := []string{"", strings.Repeat("A", MaxVersionIDBytes+1), "AA AA", "AA\nAA", "../../x", "AA-_", "AAA=A", "\u00e9\u00e9", "="}
	for _, id := range bad {
		err := ValidVersionID(id)
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
			t.Fatalf("ValidVersionID(%q) = %v, want validation", id, err)
		}
	}
}

func TestVersionIDIsNeverDecodedInGo(t *testing.T) {
	// The identifier is opaque. No Go source in this package may decode it,
	// and no source may use an unarchiver.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			switch strings.Trim(spec.Path.Value, `"`) {
			case "encoding/base64", "encoding/gob", "encoding/asn1":
				t.Fatalf("%s imports %s: version_id is opaque", entry.Name(), spec.Path.Value)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == "DecodeString" {
				t.Fatalf("%s decodes a string: version_id is opaque", entry.Name())
			}
			return true
		})
	}
}

func TestReadVersionSendsBothArgumentsAndChecksTheBound(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpReadVersion] = map[string]any{
		"path": "/a.txt", "content": "old text", "size": 8, "bytes": 8, "truncated": false, "download_state": "current",
	}
	text, err := newClient(helper).ReadVersion(context.Background(), "/a.txt", sampleVersionID)
	if err != nil || text.Content != "old text" {
		t.Fatalf("ReadVersion: %v %+v", err, text)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["path"] != "/a.txt" || args["version_id"] != sampleVersionID {
		t.Fatalf("args = %v", args)
	}
	if _, present := args["max_bytes"]; present {
		t.Fatalf("the read bound is fixed, not an argument: %v", args)
	}
	helper.replies[OpReadVersion] = map[string]any{
		"path": "/a.txt", "content": "old text", "size": 8, "bytes": 99, "truncated": false, "download_state": "current",
	}
	if _, err := newClient(helper).ReadVersion(context.Background(), "/a.txt", sampleVersionID); err == nil {
		t.Fatal("an inconsistent byte count must fail")
	}
	helper.replies[OpReadVersion] = map[string]any{
		"path": "/a.txt", "content": strings.Repeat("a", MaxReadBytes+1), "size": MaxReadBytes + 1,
		"bytes": MaxReadBytes + 1, "truncated": false, "download_state": "current",
	}
	_, err = newClient(helper).ReadVersion(context.Background(), "/a.txt", sampleVersionID)
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("text above 262144 bytes: err = %v, want protocol_error", err)
	}
}

func TestReadVersionRefusesInvalidUTF8FromTheHelper(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpReadVersion] = map[string]any{
		"path": "/a.txt", "content": "ok\ufffd", "size": 5, "bytes": 5, "truncated": false, "download_state": "current",
	}
	// U+FFFD is valid UTF-8; build a reply whose bytes are not.
	raw := []byte(`{"path":"/a.txt","content":"a` + "\xff" + `","size":2,"bytes":2,"truncated":false,"download_state":"current"}`)
	helper.replies[OpReadVersion] = json.RawMessage(raw)
	if _, err := newClient(helper).ReadVersion(context.Background(), "/a.txt", sampleVersionID); err == nil {
		t.Fatal("a reply with invalid UTF-8 must fail")
	}
}

func TestReadVersionAndRestoreRefuseABadVersionIDBeforeTheHelper(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for _, id := range []string{"", strings.Repeat("A", MaxVersionIDBytes+1), "not base64!"} {
		if _, err := client.ReadVersion(context.Background(), "/a.txt", id); helperclient.AsError(err) == nil {
			t.Fatalf("ReadVersion accepted %q", id[:min(8, len(id))])
		}
		_, err := client.RestoreVersion(context.Background(), RestoreArgs{Path: "/a.txt", VersionID: id, Modified: "2026-12-10T20:00:00.123456789Z"})
		if helperclient.AsError(err) == nil {
			t.Fatalf("RestoreVersion accepted %q", id[:min(8, len(id))])
		}
	}
	if helper.count() != 0 {
		t.Fatalf("a refused id reached the helper %d times", helper.count())
	}
}

func TestVersionToolsApplyThePathRules(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for _, path := range []string{"../x", "/a/../b", "a\x00b", "/"} {
		if _, err := client.ReadVersion(context.Background(), path, sampleVersionID); helperclient.AsError(err) == nil {
			t.Fatalf("ReadVersion accepted %q", path)
		}
		_, err := client.RestoreVersion(context.Background(), RestoreArgs{Path: path, VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z"})
		if helperclient.AsError(err) == nil {
			t.Fatalf("RestoreVersion accepted %q", path)
		}
	}
	if helper.count() != 0 {
		t.Fatalf("a refused path reached the helper %d times", helper.count())
	}
}

func TestRestoreVersionNeedsTheCurrentModifiedValue(t *testing.T) {
	helper := newFakeHelper()
	client := newClient(helper)
	for _, modified := range []string{"", "yesterday", "2026-12-10"} {
		_, err := client.RestoreVersion(context.Background(), RestoreArgs{Path: "/a.txt", VersionID: sampleVersionID, Modified: modified})
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
			t.Fatalf("modified %q: err = %v, want validation", modified, err)
		}
	}
	if helper.count() != 0 {
		t.Fatal("a refused call reached the helper")
	}
}

func TestRestoreVersionIsOneMutatingRequest(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpRestoreVersion] = map[string]any{
		"item":  map[string]any{"path": "/a.txt", "name": "a.txt", "kind": "file", "size": 8, "modified": "2026-12-10T21:00:00.000000001Z", "download_state": "current"},
		"bytes": 8, "local_restored": true,
	}
	result, err := newClient(helper).RestoreVersion(context.Background(), RestoreArgs{
		Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z",
	})
	if err != nil || result.Bytes != 8 || result.Item.Path != "/a.txt" {
		t.Fatalf("RestoreVersion: %v %+v", err, result)
	}
	args, _ := helper.last()["args"].(map[string]any)
	if args["path"] != "/a.txt" || args["version_id"] != sampleVersionID || args["modified"] != "2026-12-10T20:00:00.123456789Z" {
		t.Fatalf("args = %v", args)
	}
	if helper.count() != 1 {
		t.Fatalf("restore sent %d requests, want exactly 1", helper.count())
	}
}

// A restore reports what is known: the local text, by a read-back of the
// helper, and never an upload. A helper reply cannot claim one.
func TestRestoreVersionNeverReportsAConfirmedUpload(t *testing.T) {
	for _, claimed := range []any{nil, "", "unconfirmed", "confirmed"} {
		helper := newFakeHelper()
		reply := map[string]any{
			"item":  map[string]any{"path": "/a.txt", "name": "a.txt", "kind": "file", "size": 8, "modified": "2026-12-10T21:00:00.000000001Z", "download_state": "current"},
			"bytes": 8, "local_restored": true,
		}
		if claimed != nil {
			reply["upload_state"] = claimed
		}
		helper.replies[OpRestoreVersion] = reply
		result, err := newClient(helper).RestoreVersion(context.Background(), restoreArgsForTest())
		if err != nil || !result.LocalRestored || result.UploadState != "unconfirmed" {
			t.Fatalf("upload_state %v: %+v, err = %v", claimed, result, err)
		}
	}
}

// A success without the read-back is no proof of the restored text. An older
// helper sends no field at all.
func TestRestoreVersionWithoutAReadBackIsAnUnknownOutcome(t *testing.T) {
	for _, readBack := range []any{nil, false} {
		helper := newFakeHelper()
		reply := map[string]any{
			"item":  map[string]any{"path": "/a.txt", "name": "a.txt", "kind": "file", "size": 8, "modified": "2026-12-10T21:00:00.000000001Z", "download_state": "current"},
			"bytes": 8,
		}
		if readBack != nil {
			reply["local_restored"] = readBack
		}
		helper.replies[OpRestoreVersion] = reply
		_, err := newClient(helper).RestoreVersion(context.Background(), restoreArgsForTest())
		requireOutcomeUnknown(t, "no read-back", err, helper.count())
	}
}

func TestRestoreVersionNeverRepeatsAWriteAfterAnUnknownOutcome(t *testing.T) {
	cases := map[string]map[string]any{
		"the helper reports an unconfirmed upload": {"code": "timeout", "reason": "change_unconfirmed", "message": "the upload did not finish"},
		"the helper work timed out":                {"code": "timeout", "reason": "work_timeout", "message": "the helper work did not finish in time"},
	}
	for name, failure := range cases {
		helper := newFakeHelper()
		helper.failures[OpRestoreVersion] = failure
		_, err := newClient(helper).RestoreVersion(context.Background(), RestoreArgs{
			Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z",
		})
		if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeOutcomeUnknown {
			t.Fatalf("%s: err = %v, want outcome_unknown", name, err)
		}
		if helper.count() != 1 {
			t.Fatalf("%s: %d requests, want 1: a write is never repeated", name, helper.count())
		}
	}
}

func TestRestoreVersionRefusesAnotherItemInTheReply(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpRestoreVersion] = map[string]any{
		"item":  map[string]any{"path": "/b.txt", "name": "b.txt", "kind": "file", "size": 8, "modified": "2026-12-10T21:00:00.000000001Z", "download_state": "current"},
		"bytes": 8, "local_restored": true,
	}
	_, err := newClient(helper).RestoreVersion(context.Background(), RestoreArgs{
		Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z",
	})
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeOutcomeUnknown {
		t.Fatalf("another item in the reply of a mutation: err = %v, want outcome_unknown", err)
	}
}

func TestVersionErrorsKeepTheirReasons(t *testing.T) {
	cases := []struct {
		op      string
		code    string
		reason  string
		want    helperclient.Code
		wantWhy string
	}{
		{OpReadVersion, "not_found", ReasonVersionNotFound, helperclient.CodeNotFound, ReasonVersionNotFound},
		{OpReadVersion, "validation", ReasonVersionNotForItem, helperclient.CodeValidation, ReasonVersionNotForItem},
		{OpReadVersion, "unavailable", ReasonNotDownloaded, helperclient.CodeUnavailable, ReasonNotDownloaded},
		{OpReadVersion, "unavailable", "not_text", helperclient.CodeUnavailable, "not_text"},
		{OpRestoreVersion, "conflict", ReasonStale, helperclient.CodeConflict, ReasonStale},
	}
	for _, tc := range cases {
		helper := newFakeHelper()
		helper.failures[tc.op] = map[string]any{"code": tc.code, "reason": tc.reason, "message": "refused"}
		var err error
		if tc.op == OpReadVersion {
			_, err = newClient(helper).ReadVersion(context.Background(), "/a.txt", sampleVersionID)
		} else {
			_, err = newClient(helper).RestoreVersion(context.Background(), RestoreArgs{
				Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z",
			})
		}
		typed := helperclient.AsError(err)
		if typed == nil || typed.Code != tc.want || typed.Reason != tc.wantWhy {
			t.Fatalf("%s %s: err = %+v, want %s/%s", tc.op, tc.reason, typed, tc.want, tc.wantWhy)
		}
	}
}

// TestRestoreDeadlinesNestInOrder traces the 120 s upload wait through every
// deadline below the tool timeout. Each outer deadline must exceed the inner
// one, or an outer layer ends the call while the inner one still waits.
func TestRestoreDeadlinesNestInOrder(t *testing.T) {
	if RestoreUploadWait != 120*time.Second {
		t.Fatalf("RestoreUploadWait = %v, want 120s", RestoreUploadWait)
	}
	chain := []struct {
		name  string
		value time.Duration
	}{
		{"upload wait", RestoreUploadWait},
		{"helper work budget", RestoreHelperBudget},
		{"connector exchange", RestoreExchangeTimeout},
	}
	for i := 1; i < len(chain); i++ {
		if chain[i].value <= chain[i-1].value {
			t.Fatalf("%s (%v) must exceed %s (%v)", chain[i].name, chain[i].value, chain[i-1].name, chain[i-1].value)
		}
	}
	if RestoreHelperBudget-RestoreUploadWait < 5*time.Second {
		t.Fatalf("the helper needs room beside the upload wait for the coordination and the reply")
	}
}

type deadlineProbe struct {
	deadline time.Time
	hasIt    bool
	exchange time.Duration
}

func (p *deadlineProbe) RoundTrip(ctx context.Context, _ string, _ []byte) ([]byte, error) {
	p.deadline, p.hasIt = ctx.Deadline()
	p.exchange = machelper.ExchangeTimeoutFrom(ctx)
	payload, _ := json.Marshal(map[string]any{"v": ProtocolVersion, "ok": true, "result": map[string]any{
		"item":  map[string]any{"path": "/a.txt", "name": "a.txt", "kind": "file", "size": 1, "modified": "2026-12-10T21:00:00.000000001Z", "download_state": "current"},
		"bytes": 1, "local_restored": true,
	}})
	return append(payload, '\n'), nil
}

func TestRestoreAsksForTheLongExchangeAndOtherWritesDoNot(t *testing.T) {
	probe := &deadlineProbe{}
	client := NewClient(helperclient.Options{Launcher: &fakeLauncher{}, Connector: probe})
	_, err := client.RestoreVersion(context.Background(), RestoreArgs{
		Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z",
	})
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if probe.exchange != RestoreExchangeTimeout {
		t.Fatalf("restore exchange timeout = %v, want %v", probe.exchange, RestoreExchangeTimeout)
	}
	_, _ = client.WriteFile(context.Background(), WriteArgs{Path: "/a.txt", Content: "x"})
	if probe.exchange != 0 {
		t.Fatalf("a normal write asked for a longer exchange: %v", probe.exchange)
	}
}

func TestRestoreFailsFastWhenTheContextIsDone(t *testing.T) {
	helper := newFakeHelper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newClient(helper).RestoreVersion(ctx, RestoreArgs{
		Path: "/a.txt", VersionID: sampleVersionID, Modified: "2026-12-10T20:00:00.123456789Z",
	})
	if err == nil || helper.count() != 0 {
		t.Fatalf("a done context must stop before the helper: %v, %d calls", err, helper.count())
	}
}
