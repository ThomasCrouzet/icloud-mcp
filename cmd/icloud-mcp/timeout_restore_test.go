package main

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

const restoreToolName = "restore_drive_file_version"

// TestRestoreToolDeadlineNestsAboveEveryInnerDeadline traces the 120 s upload
// wait of a restore from the helper to the host. Each layer outside the upload
// wait has to outlast the one inside it, or the outer layer ends the call while
// the inner one still waits, and the host reads a timeout for a write that
// lands later. The chain, innermost first:
//
//	upload wait in the helper      120 s  drive.RestoreUploadWait
//	helper work budget             135 s  drive.RestoreHelperBudget
//	connector exchange             140 s  drive.RestoreExchangeTimeout
//	tool deadline of the restore   150 s  restoreToolTimeout
//	hard cap with a confirmation   170 s  restoreToolTimeout + DefaultConfirmTimeout
func TestRestoreToolDeadlineNestsAboveEveryInnerDeadline(t *testing.T) {
	deadlines := productionToolDeadlines()
	got := deadlines.of(restoreToolName)
	if got != restoreToolTimeout {
		t.Fatalf("restore deadline = %v, want %v", got, restoreToolTimeout)
	}
	if got <= drive.RestoreExchangeTimeout {
		t.Fatalf("restore tool deadline %v must exceed the connector exchange %v", got, drive.RestoreExchangeTimeout)
	}
	if drive.RestoreExchangeTimeout <= drive.RestoreHelperBudget || drive.RestoreHelperBudget <= drive.RestoreUploadWait {
		t.Fatal("the helper budget and the exchange must nest above the upload wait")
	}
	if got+toolTimeoutGrace <= drive.RestoreExchangeTimeout {
		t.Fatal("the grace after the tool deadline cannot replace the margin over the exchange")
	}
	if want := restoreToolTimeout + mcptools.DefaultConfirmTimeout; deadlines.cap(restoreToolName) != want {
		t.Fatalf("restore cap = %v, want %v", deadlines.cap(restoreToolName), want)
	}
	for _, name := range []string{"list_drive_file_versions", "read_drive_file_version", "write_drive_file", "update_event", "download_drive_item"} {
		if deadlines.of(name) != toolTimeout {
			t.Fatalf("%s deadline = %v, want the 25 s default", name, deadlines.of(name))
		}
		if deadlines.cap(name) != toolEffectDeadlineCap {
			t.Fatalf("%s cap = %v, want %v", name, deadlines.cap(name), toolEffectDeadlineCap)
		}
	}
}

// slowVersionDrive delays the three version calls and ignores cancellation, so
// a test sees what the host receives when the helper outlasts a tool deadline.
type slowVersionDrive struct {
	mcptools.DriveService
	delay   time.Duration
	started chan struct{}
}

func (s *slowVersionDrive) wait() {
	select {
	case s.started <- struct{}{}:
	default:
	}
	time.Sleep(s.delay)
}

func (s *slowVersionDrive) ListVersions(context.Context, string) (drive.VersionList, error) {
	s.wait()
	return drive.VersionList{Path: "/a.txt", Versions: []drive.Version{}}, nil
}

func (s *slowVersionDrive) RestoreVersion(_ context.Context, args drive.RestoreArgs) (drive.RestoreResult, error) {
	s.wait()
	return drive.RestoreResult{Item: drive.Item{Path: args.Path, Name: "a.txt", Kind: "file", DownloadState: "current"}, Bytes: 4}, nil
}

func versionPeer(t *testing.T, service mcptools.DriveService, deadlines toolDeadlines) *client.Client {
	t.Helper()
	plan := mcptools.NewCapabilityPlanFromConfig(false, config.CapabilitySet{DriveRead: true, DriveWrite: true})
	red := security.NewRedactor("synthetic-version-secret")
	s := newMCPServerWithDeadlines(red, plan, deadlines, 50*time.Millisecond, make(chan struct{}, 4))
	mcptools.RegisterUnified(s, mcptools.Deps{
		DriveService: service, Audit: security.NewAuditLogger(io.Discard), Redactor: red,
	}, plan)
	peer, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	if err := peer.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = "2025-11-25"
	init.Params.ClientInfo = mcp.Implementation{Name: "restore-deadline", Version: "test"}
	if _, err := peer.Initialize(t.Context(), init); err != nil {
		t.Fatal(err)
	}
	return peer
}

func callVersionTool(t *testing.T, peer *client.Client, name string, args map[string]any) (*mcp.CallToolResult, time.Duration) {
	t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	start := time.Now()
	res, err := peer.CallTool(t.Context(), req)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res, time.Since(start)
}

// TestRestoreOutlivesTheDefaultDeadlineThroughTheProductionWrapper runs the
// real timeout middleware with short durations: the base deadline ends a slow
// list, and the longer restore deadline lets a restore of the same duration
// finish with its real result.
func TestRestoreOutlivesTheDefaultDeadlineThroughTheProductionWrapper(t *testing.T) {
	service := &slowVersionDrive{delay: 300 * time.Millisecond, started: make(chan struct{}, 4)}
	peer := versionPeer(t, service, toolDeadlines{
		base: 100 * time.Millisecond,
		per:  map[string]time.Duration{restoreToolName: 2 * time.Second},
	})

	list, _ := callVersionTool(t, peer, "list_drive_file_versions", map[string]any{"path": "/a.txt"})
	if got := timeoutConfirmCode(t, list); got != "timeout" {
		t.Fatalf("a slow list must end at the base deadline, code = %q", got)
	}

	res, elapsed := callVersionTool(t, peer, restoreToolName, map[string]any{
		"path": "/a.txt", "version_id": "QUJDREVGRw==", "modified": "2026-12-10T20:00:00.123456789Z",
	})
	if res.IsError {
		t.Fatalf("the restore ended before its own deadline after %v: %+v", elapsed, res)
	}
	if elapsed < 300*time.Millisecond {
		t.Fatalf("the restore returned after %v, before the helper finished", elapsed)
	}
}

// TestRestoreDeadlineEndsWithAnUnknownOutcomeAndNeverRepeatsTheWrite: when the
// helper outlasts even the restore deadline, the host gets the timeout result
// with reconciliation guidance, and the middleware starts no second write.
func TestRestoreDeadlineEndsWithAnUnknownOutcomeAndNeverRepeatsTheWrite(t *testing.T) {
	service := &slowVersionDrive{delay: 600 * time.Millisecond, started: make(chan struct{}, 4)}
	peer := versionPeer(t, service, toolDeadlines{
		base: 100 * time.Millisecond,
		per:  map[string]time.Duration{restoreToolName: 200 * time.Millisecond},
	})
	res, _ := callVersionTool(t, peer, restoreToolName, map[string]any{
		"path": "/a.txt", "version_id": "QUJDREVGRw==", "modified": "2026-12-10T20:00:00.123456789Z",
	})
	payload := timeoutPayload(t, res)
	if hint, _ := payload["reconciliation"].(string); payload["code"] != "timeout" || hint == "" {
		t.Fatalf("payload = %v, want a timeout with reconciliation guidance", payload)
	}
	if !isMutationToolName(restoreToolName) {
		t.Fatal("restore is not classified as a mutation, so a timeout would carry no guidance")
	}
	time.Sleep(700 * time.Millisecond)
	if len(service.started) != 1 {
		t.Fatalf("the restore started %d times, want 1", len(service.started))
	}
}
