package mcptools

import (
	"context"
	"testing"
	"time"
)

// TestEffectDeadlineReportsNothingBeforeAnAccept proves the zero value: a call
// whose effect no user confirmed publishes no deadline, so the tool deadline
// middleware keeps its original bound.
func TestEffectDeadlineReportsNothingBeforeAnAccept(t *testing.T) {
	holder := NewEffectDeadline()
	if deadline, ok := holder.Deadline(); ok {
		t.Fatalf("an empty holder reports %v", deadline)
	}
	var missing *EffectDeadline
	if deadline, ok := missing.Deadline(); ok {
		t.Fatalf("a nil holder reports %v", deadline)
	}
	// A context without the middleware's holder carries none.
	if got := effectDeadlineFrom(context.Background()); got != nil {
		t.Fatalf("a plain context carries a holder: %v", got)
	}
	carried := effectDeadlineFrom(holder.With(context.Background()))
	if carried != holder {
		t.Fatal("the context does not carry the holder it was given")
	}
}

// TestConfirmEffectContextPublishesTheMovedDeadline proves the effect deadline
// reaches the middleware and that only a later deadline replaces it.
func TestConfirmEffectContextPublishesTheMovedDeadline(t *testing.T) {
	parent, cancelParent := context.WithTimeout(t.Context(), time.Minute)
	defer cancelParent()
	parentDeadline, _ := parent.Deadline()
	holder := NewEffectDeadline()
	effect, stop := confirmEffectContext(holder.With(parent), 400*time.Millisecond)
	defer stop()

	effectDeadline, ok := effect.Deadline()
	if !ok {
		t.Fatal("the effect context carries no deadline")
	}
	if want := parentDeadline.Add(400 * time.Millisecond); !effectDeadline.Equal(want) {
		t.Fatalf("effect deadline = %v, want %v", effectDeadline, want)
	}
	published, ok := holder.Deadline()
	if !ok {
		t.Fatal("an accepted effect published no deadline")
	}
	if !published.Equal(effectDeadline) {
		t.Fatalf("published deadline = %v, want %v", published, effectDeadline)
	}

	// A second accept cannot shorten the published deadline.
	holder.set(effectDeadline.Add(-time.Minute))
	if shortened, _ := holder.Deadline(); !shortened.Equal(effectDeadline) {
		t.Fatalf("published deadline moved back to %v", shortened)
	}
}

// TestConfirmEffectContextPublishesWithoutAHolder proves the effect layer works
// when no timeout middleware installed a holder, as in a direct handler test.
func TestConfirmEffectContextPublishesWithoutAHolder(t *testing.T) {
	parent, cancelParent := context.WithTimeout(t.Context(), time.Minute)
	defer cancelParent()
	effect, stop := confirmEffectContext(parent, 10*time.Millisecond)
	defer stop()
	if _, ok := effect.Deadline(); !ok {
		t.Fatal("the effect context carries no deadline")
	}

	// A wait of zero moves nothing and publishes nothing.
	holder := NewEffectDeadline()
	recorded := holder.With(parent)
	unchanged, stopUnchanged := confirmEffectContext(recorded, 0)
	defer stopUnchanged()
	if unchanged != recorded {
		t.Fatal("a zero wait replaced the caller context")
	}
	if deadline, ok := holder.Deadline(); ok {
		t.Fatalf("a zero wait published %v", deadline)
	}
}
