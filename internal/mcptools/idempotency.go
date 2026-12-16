package mcptools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// The process-local cache retains known outcomes for 15 minutes after completion.
// Uncertain outcomes stay for 24 hours, so a full cache cannot block keyed
// updates until restart. Pending claims belong to a running handler and never
// expire. The entry limit bounds memory. Callers must reconcile uncertain
// outcomes before they select a new key.
const (
	idempotencyTTL         = 15 * time.Minute
	idempotencyRetainedTTL = 24 * time.Hour
	maxIdempotencyEntries  = 1024
	maxIdempotencyPayload  = 256 << 10
	maxIdempotencyKeyBytes = 512
)

// idempotencyFullMessage names the real bound. A retry with the same new key
// cannot succeed before a retained entry expires or the process restarts.
const idempotencyFullMessage = "idempotency_key cache is full. Uncertain outcomes stay for 24 hours. " +
	"Read the resource to reconcile, then retry after the oldest entry expires or after a restart"

type idempotencyOutcome struct {
	payload    string
	structured any
	isError    bool
}

// result keeps IsError and applies the domain's redaction and result size guards.
func (o idempotencyOutcome) result(write func(string) *mcp.CallToolResult) *mcp.CallToolResult {
	result := write(o.payload)
	result.IsError = result.IsError || o.isError
	// The store is scoped to this registration and its redactor, so the stored
	// structured object cannot leak across accounts or registrations.
	result.StructuredContent = o.structured
	return result
}

type idempotencyEntry struct {
	paramsHash string
	outcome    idempotencyOutcome
	expires    time.Time
	pending    bool
	done       chan struct{}
}

// IdempotencyStore keeps keyed update claims and outcomes for one registration.
type IdempotencyStore struct {
	mu      sync.Mutex
	entries map[string]*idempotencyEntry
	now     func() time.Time
}

// NewIdempotencyStore returns an empty store that uses the process clock.
func NewIdempotencyStore() *IdempotencyStore {
	return newIdempotencyStore()
}

func newIdempotencyStore() *IdempotencyStore {
	return &IdempotencyStore{
		entries: make(map[string]*idempotencyEntry),
		now:     time.Now,
	}
}

// Status reports entry counts for the health endpoint. It never reports keys.
func (s *IdempotencyStore) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purgeLocked()
	pending := 0
	for _, entry := range s.entries {
		if entry.pending {
			pending++
		}
	}
	return map[string]any{
		"entries":  len(s.entries),
		"pending":  pending,
		"retained": len(s.entries) - pending,
		"limit":    maxIdempotencyEntries,
	}
}

var defaultIdempotency = newIdempotencyStore()

func hashIdempotencyParams(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// namespacedIdempotencyKey isolates keys per tool so calendar and contacts
// cannot collide on a caller-chosen string.
func namespacedIdempotencyKey(tool, key string) string {
	if tool == "" || key == "" {
		return ""
	}
	return tool + "\x00" + key
}

// beginContext claims a key for mutation or returns a prior outcome.
// Concurrent same-key requests wait for the original owner's outcome.
func (s *IdempotencyStore) beginContext(ctx context.Context, key, paramsHash string) (outcome idempotencyOutcome, conflict, hit, ready, full bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if key == "" || paramsHash == "" || len(key) > maxIdempotencyKeyBytes {
		return idempotencyOutcome{}, false, false, false, false
	}
	for {
		s.mu.Lock()
		if ctx.Err() != nil {
			s.mu.Unlock()
			return idempotencyOutcome{}, false, false, false, false
		}
		s.purgeLocked()
		entry, ok := s.entries[key]
		if ok && !entry.pending {
			if entry.paramsHash != paramsHash {
				s.mu.Unlock()
				return idempotencyOutcome{}, true, true, false, false
			}
			outcome = entry.outcome
			s.mu.Unlock()
			return outcome, false, true, false, false
		}
		if ok && entry.pending {
			if entry.paramsHash != paramsHash {
				s.mu.Unlock()
				return idempotencyOutcome{}, true, true, false, false
			}
			wait := entry.done
			s.mu.Unlock()
			// A timeout releases only this waiter, never the owner's claim.
			timer := time.NewTimer(idempotencyTTL)
			select {
			case <-wait:
				timer.Stop()
				s.mu.Lock()
				outcome, completed := entry.outcome, !entry.pending
				s.mu.Unlock()
				if ctx.Err() != nil {
					return idempotencyOutcome{}, false, false, false, false
				}
				// Keep the owner's result even if another request purged its entry.
				if completed {
					return outcome, false, true, false, false
				}
			case <-ctx.Done():
				timer.Stop()
				return idempotencyOutcome{}, false, false, false, false
			case <-timer.C:
				return idempotencyOutcome{}, false, false, false, false
			}
			continue
		}
		if len(s.entries) >= maxIdempotencyEntries {
			s.mu.Unlock()
			return idempotencyOutcome{}, false, false, false, true
		}
		s.entries[key] = &idempotencyEntry{
			paramsHash: paramsHash,
			pending:    true,
			done:       make(chan struct{}),
		}
		s.mu.Unlock()
		return idempotencyOutcome{}, false, false, true, false
	}
}

// complete stores the guarded result and releases waiters. Uncertain outcomes
// stay for idempotencyRetainedTTL. Missing or invalid results also retain the
// claim for that bound.
func (s *IdempotencyStore) complete(key, paramsHash string, result *mcp.CallToolResult, retain bool) {
	if key == "" || paramsHash == "" {
		return
	}
	outcome := idempotencyOutcome{
		payload: `{"code":"outcome_unknown","message":"The mutation outcome could not be recorded.","reconciliation":"Read the resource before using a new idempotency key."}`,
		isError: true,
	}
	valid := false
	if result != nil && len(result.Content) == 1 {
		if text, ok := mcp.AsTextContent(result.Content[0]); ok && text.Text != "" && len(text.Text) <= maxIdempotencyPayload {
			outcome = idempotencyOutcome{payload: text.Text, structured: result.StructuredContent, isError: result.IsError}
			valid = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok || !entry.pending || entry.paramsHash != paramsHash {
		return
	}
	entry.outcome = outcome
	entry.pending = false
	if valid && !retain {
		entry.expires = s.now().Add(idempotencyTTL)
	} else {
		entry.expires = s.now().Add(idempotencyRetainedTTL)
	}
	if entry.done != nil {
		close(entry.done)
	}
}

// purgeLocked removes completed entries past their bound. It never removes a
// pending claim, because its owner still runs and will record the outcome.
func (s *IdempotencyStore) purgeLocked() {
	now := s.now()
	for key, entry := range s.entries {
		if !entry.pending && !entry.expires.IsZero() && !entry.expires.After(now) {
			delete(s.entries, key)
		}
	}
}
