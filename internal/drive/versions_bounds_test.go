package drive

import (
	"context"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
)

// The two bounds below are public limits of the version tools. The tests use
// the literal values on purpose: a test that reads the constant passes when
// the constant changes.

func TestVersionBoundsKeepTheirPublishedValues(t *testing.T) {
	if MaxVersionIDBytes != 1024 {
		t.Fatalf("MaxVersionIDBytes = %d, the published bound is 1024", MaxVersionIDBytes)
	}
	if MaxVersionRows != 50 {
		t.Fatalf("MaxVersionRows = %d, the published bound is 50", MaxVersionRows)
	}
}

func TestVersionIDIsRefusedAboveExactlyTheBound(t *testing.T) {
	if err := ValidVersionID(strings.Repeat("A", 1024)); err != nil {
		t.Fatalf("1024 characters: %v", err)
	}
	err := ValidVersionID(strings.Repeat("A", 1025))
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
		t.Fatalf("1025 characters: err = %v, want validation", err)
	}
	// The bound reaches the helper only for a value that passes it.
	helper := newFakeHelper()
	client := newClient(helper)
	_, err = client.ReadVersion(context.Background(), "/a.txt", strings.Repeat("A", 1025))
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
		t.Fatalf("read with 1025 characters: err = %v", err)
	}
	_, err = client.RestoreVersion(context.Background(), RestoreArgs{
		Path: "/a.txt", VersionID: strings.Repeat("A", 1025), Modified: "2026-12-10T20:00:00.123456789Z",
	})
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeValidation {
		t.Fatalf("restore with 1025 characters: err = %v", err)
	}
	if helper.count() != 0 {
		t.Fatalf("a refused version_id reached the helper %d times", helper.count())
	}
}

func TestAHelperRowWithAnIDAboveTheBoundIsAProtocolError(t *testing.T) {
	helper := newFakeHelper()
	helper.replies[OpListVersions] = map[string]any{
		"path": "/a.txt", "versions": []any{versionRow(strings.Repeat("A", 1025), true)}, "truncated": false,
	}
	_, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("a 1025 character id from the helper: err = %v, want protocol_error", err)
	}
	helper.replies[OpListVersions] = map[string]any{
		"path": "/a.txt", "versions": []any{versionRow(strings.Repeat("A", 1024), true)}, "truncated": false,
	}
	if _, err := newClient(helper).ListVersions(context.Background(), "/a.txt"); err != nil {
		t.Fatalf("a 1024 character id from the helper: %v", err)
	}
}

func TestAHelperListOfFiftyOneRowsIsAProtocolError(t *testing.T) {
	rows := func(n int) []any {
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, versionRow(altID(i%3), i == 0))
		}
		return out
	}
	helper := newFakeHelper()
	helper.replies[OpListVersions] = map[string]any{"path": "/a.txt", "versions": rows(51), "truncated": true}
	_, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
	if typed := helperclient.AsError(err); typed == nil || typed.Code != helperclient.CodeProtocolError {
		t.Fatalf("51 rows: err = %v, want protocol_error", err)
	}
	helper.replies[OpListVersions] = map[string]any{"path": "/a.txt", "versions": rows(50), "truncated": true}
	result, err := newClient(helper).ListVersions(context.Background(), "/a.txt")
	if err != nil || len(result.Versions) != 50 {
		t.Fatalf("50 rows: %v, %d rows", err, len(result.Versions))
	}
}
