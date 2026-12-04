package mcptools

import (
	"context"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
)

// TestSearchContactsCancelledContextReturnsTimeoutResult is the issue #253
// regression test for the first gap: a request whose context is already done
// reached the contacts service, returned a page, and kept a cursor snapshot for
// it. The fake service ignores the context on purpose, like a transport that
// completes before it observes the cancellation.
func TestSearchContactsCancelledContextReturnsTimeoutResult(t *testing.T) {
	service := newPaginationFakeService()
	codec := newContactsCursorCodec()
	handler := searchContactsHandler(paginationDeps(t, service, codec))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := handler(ctx, newReq(map[string]any{"cursor": "start", "limit": 10}))
	if err != nil {
		t.Fatal(err)
	}
	payload := contactsErrorPayloadFromResult(t, res)
	if payload.Code != string(contacts.CodeTimeout) {
		t.Fatalf("code = %q, want %q (%s)", payload.Code, contacts.CodeTimeout, payload.Message)
	}
	if payload.Message == "" {
		t.Fatal("cancelled search returned an empty message")
	}
	if payload.Retryable {
		t.Fatal("cancelled search reported retryable, want not retryable")
	}
	if got := service.searchCount(); got != 0 {
		t.Fatalf("cancelled search reached the service %d times, want 0", got)
	}
	if got := codec.snapshotCount(); got != 0 {
		t.Fatalf("cancelled search retained %d snapshots, want 0", got)
	}
}

// cancellationDuringSearchService completes its search and then cancels the
// caller context, which models a cancellation that arrives after the backend
// answered but before the handler stores a snapshot.
type cancellationDuringSearchService struct {
	*paginationFakeService
	cancel context.CancelFunc
}

func (s *cancellationDuringSearchService) SearchContacts(ctx context.Context, opts contacts.SearchOptions) (contacts.SearchResult, error) {
	result, err := s.paginationFakeService.SearchContacts(ctx, opts)
	s.cancel()
	return result, err
}

// TestSearchContactsCancellationDuringWalkStoresNoSnapshot is the issue #253
// regression test for the second gap: a cancellation observed only after the
// walk still stored a snapshot and advertised a continuation token.
func TestSearchContactsCancellationDuringWalkStoresNoSnapshot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := &cancellationDuringSearchService{paginationFakeService: newPaginationFakeService(), cancel: cancel}
	codec := newContactsCursorCodec()
	handler := searchContactsHandler(paginationDeps(t, service, codec))

	res, err := handler(ctx, newReq(map[string]any{"cursor": "start", "limit": 10}))
	if err != nil {
		t.Fatal(err)
	}
	payload := contactsErrorPayloadFromResult(t, res)
	if payload.Code != string(contacts.CodeTimeout) {
		t.Fatalf("code = %q, want %q (%s)", payload.Code, contacts.CodeTimeout, payload.Message)
	}
	if got := codec.snapshotCount(); got != 0 {
		t.Fatalf("canceled walk retained %d snapshots, want 0", got)
	}
}

// TestSearchContactsCancelledCursorReplayReturnsTimeout covers the replay path:
// a retained snapshot must not be served to a caller that has gone away.
func TestSearchContactsCancelledCursorReplayReturnsTimeout(t *testing.T) {
	service := newPaginationFakeService()
	codec := newContactsCursorCodec()
	handler := searchContactsHandler(paginationDeps(t, service, codec))

	first, err := handler(context.Background(), newReq(map[string]any{"cursor": "start", "limit": 10}))
	if err != nil || first.IsError {
		t.Fatalf("first page: %v %s", err, resultText(t, first))
	}
	var page contacts.SearchResult
	decodeResult(t, first, &page)
	if page.NextCursor == "" {
		t.Fatal("first page of a bounded walk returned no continuation token")
	}
	if got := codec.snapshotCount(); got != 1 {
		t.Fatalf("first page retained %d snapshots, want 1", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := handler(ctx, newReq(map[string]any{"cursor": page.NextCursor, "limit": 10}))
	if err != nil {
		t.Fatal(err)
	}
	payload := contactsErrorPayloadFromResult(t, res)
	if payload.Code != string(contacts.CodeTimeout) {
		t.Fatalf("code = %q, want %q (%s)", payload.Code, contacts.CodeTimeout, payload.Message)
	}
	if got := codec.snapshotCount(); got != 1 {
		t.Fatalf("snapshots after a cancelled replay = %d, want 1", got)
	}
}
