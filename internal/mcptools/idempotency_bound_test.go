package mcptools

import (
	"fmt"
	"testing"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

func idempotencyStatusCounts(t *testing.T, s *IdempotencyStore) (entries, pending, retained, limit int) {
	t.Helper()
	status := s.Status()
	read := func(name string) int {
		value, ok := status[name].(int)
		if !ok {
			t.Fatalf("status %q = %#v, want int", name, status[name])
		}
		return value
	}
	return read("entries"), read("pending"), read("retained"), read("limit")
}

// Interrupted handlers record a nil result. Those entries stay for the
// retained bound, fill the store, and then free it again.
func TestIdempotencyStoreInterruptedEntriesExpireAfterBound(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store := newIdempotencyStore()
	store.now = func() time.Time { return now }
	for i := 0; i < maxIdempotencyEntries; i++ {
		key := fmt.Sprintf("interrupted-%04d", i)
		if _, _, _, ready, _ := store.beginContext(t.Context(), key, "hash"); !ready {
			t.Fatalf("claim %d refused", i)
		}
		store.complete(key, "hash", nil, true)
	}
	if entries, pending, retained, limit := idempotencyStatusCounts(t, store); entries != maxIdempotencyEntries || pending != 0 || retained != maxIdempotencyEntries || limit != maxIdempotencyEntries {
		t.Fatalf("status = %d/%d/%d/%d", entries, pending, retained, limit)
	}
	now = now.Add(idempotencyRetainedTTL - time.Nanosecond)
	if _, conflict, hit, ready, full := store.beginContext(t.Context(), "new-key", "hash"); conflict || hit || ready || !full {
		t.Fatalf("full store = conflict %v hit %v ready %v full %v", conflict, hit, ready, full)
	}
	now = now.Add(time.Nanosecond)
	if _, _, _, ready, full := store.beginContext(t.Context(), "new-key", "hash"); !ready || full {
		t.Fatalf("claim after the bound = ready %v full %v", ready, full)
	}
	if entries, pending, retained, _ := idempotencyStatusCounts(t, store); entries != 1 || pending != 1 || retained != 0 {
		t.Fatalf("status after the bound = %d/%d/%d", entries, pending, retained)
	}
}

// A pending claim belongs to a running handler. A purge never removes it, and
// its completion still records the outcome.
func TestIdempotencyStorePendingOwnerNeverPurged(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store := newIdempotencyStore()
	store.now = func() time.Time { return now }
	if _, _, _, ready, _ := store.beginContext(t.Context(), "owner", "hash"); !ready {
		t.Fatal("owner claim refused")
	}
	now = now.Add(10 * idempotencyRetainedTTL)
	if _, _, _, ready, _ := store.beginContext(t.Context(), "other", "hash"); !ready {
		t.Fatal("second claim refused")
	}
	if _, conflict, _, ready, _ := store.beginContext(t.Context(), "owner", "different"); !conflict || ready {
		t.Fatalf("pending owner lost its claim: conflict %v ready %v", conflict, ready)
	}
	if entries, pending, _, _ := idempotencyStatusCounts(t, store); entries != 2 || pending != 2 {
		t.Fatalf("status = %d entries, %d pending, want 2/2", entries, pending)
	}
}

// An accept with an uncertain outcome must not outlive the update cache entry.
// Otherwise a same-key retry after the bound would run a second effect without
// a new prompt.
func TestConfirmUncertainAcceptExpiresWithRetainedBound(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store := newConfirmStore()
	store.now = func() time.Time { return now }
	store.record("update_event", "key", "fingerprint", true)
	now = now.Add(idempotencyRetainedTTL - time.Nanosecond)
	if !store.accepted("update_event", "key", "fingerprint") {
		t.Fatal("uncertain accept expired before the retained bound")
	}
	now = now.Add(time.Nanosecond)
	if store.accepted("update_event", "key", "fingerprint") {
		t.Fatal("uncertain accept outlived the retained update cache entry")
	}
}

// The expiry counts from the accept time, not from the end of the effect. The
// update cache stamps its entry after the effect, so the confirmation is gone
// when the cache entry is gone.
func TestConfirmRecordExpiresFromTheAcceptTime(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store := newConfirmStore()
	store.now = func() time.Time { return now }
	accepted := store.clock()
	now = now.Add(time.Minute)
	store.recordAt("update_event", "key", "fingerprint", true, accepted)
	now = accepted.Add(idempotencyRetainedTTL - time.Nanosecond)
	if !store.accepted("update_event", "key", "fingerprint") {
		t.Fatal("confirmation expired before the bound")
	}
	now = accepted.Add(idempotencyRetainedTTL)
	if store.accepted("update_event", "key", "fingerprint") {
		t.Fatal("confirmation outlived the bound counted from the accept time")
	}
}

// The update cache keeps a timeout result for the short window only. A
// confirmation that stayed longer would let a same-key retry run a second
// effect without a new prompt.
func TestConfirmTimeoutResultIsNotRetained(t *testing.T) {
	timeout := errResult(nil, "updating event", icloud.NewError(icloud.CodeTimeout, 0, "deadline reached", nil))
	if confirmOutcomeUncertain(timeout) {
		t.Fatal("a timeout result keeps the confirmation for the long bound")
	}
	unknown := errResult(nil, "updating event", icloud.NewError(icloud.CodeOutcomeUnknown, 0, "reply lost", nil))
	if !confirmOutcomeUncertain(unknown) {
		t.Fatal("an outcome_unknown result does not keep the confirmation")
	}
}
