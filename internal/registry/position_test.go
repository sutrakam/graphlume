package registry

import (
	"context"
	"errors"
	"testing"
)

// TestIndexPositionMovesWithEveryMutation: the position is the committed run
// and its mutation sequence, so an in-place edit of the run moves it and a new
// committed run moves it again, and an empty store has none.
func TestIndexPositionMovesWithEveryMutation(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, _, err := r.IndexPosition(ctx); !errors.Is(err, ErrNoCommittedRun) {
		t.Fatalf("IndexPosition on an empty store = %v, want ErrNoCommittedRun", err)
	}

	first, err := r.BeginRun(ctx, "auto", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	run, seq, err := r.IndexPosition(ctx)
	if err != nil || run != first.ID {
		t.Fatalf("IndexPosition = %d/%d, %v; want run %d", run, seq, err, first.ID)
	}

	r.MarkMutated(ctx, first.ID)
	run2, seq2, err := r.IndexPosition(ctx)
	if err != nil || run2 != first.ID || seq2 != seq+1 {
		t.Fatalf("after a mutation IndexPosition = %d/%d, %v; want %d/%d", run2, seq2, err, first.ID, seq+1)
	}

	second, err := r.BeginRun(ctx, "auto", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if run3, _, err := r.IndexPosition(ctx); err != nil || run3 != second.ID {
		t.Fatalf("after a new run IndexPosition = run %d, %v; want run %d", run3, err, second.ID)
	}
}
