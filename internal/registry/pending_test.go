package registry

import (
	"context"
	"reflect"
	"testing"
)

func TestPendingChangesAreReplacedAndDropped(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetPendingChanges(ctx, run.ID, []PendingChange{
		{Path: "b.go", Kind: "modified"}, {Path: "a.go", Kind: "added"}, {Path: "c.go", Kind: "deleted"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetPendingChanges(ctx, other.ID, []PendingChange{{Path: "x.go", Kind: "added"}}); err != nil {
		t.Fatal(err)
	}
	got, err := r.PendingChanges(ctx, run.ID)
	want := []PendingChange{{"a.go", "added"}, {"b.go", "modified"}, {"c.go", "deleted"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("PendingChanges = %+v, %v; want %+v", got, err, want)
	}
	if err := r.DropPendingChanges(ctx, run.ID, []string{"a.go", "c.go"}); err != nil {
		t.Fatal(err)
	}
	if n, err := r.PendingChangeCount(ctx, run.ID); err != nil || n != 1 {
		t.Fatalf("count after drop = %d, %v; want 1", n, err)
	}
	if among, err := r.PendingAmong(ctx, run.ID, []string{"z.go", "b.go", "x.go"}); err != nil || !reflect.DeepEqual(among, []string{"b.go"}) {
		t.Fatalf("PendingAmong = %v, %v; want [b.go] (x.go is another run's)", among, err)
	}
	if err := r.SetPendingChanges(ctx, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.PendingChangeCount(ctx, run.ID); n != 0 {
		t.Fatalf("an empty set left %d rows", n)
	}
	if err := r.SetPendingChanges(ctx, run.ID, nil); err != nil {
		t.Fatalf("clearing an empty set failed: %v", err)
	}
	if n, _ := r.PendingChangeCount(ctx, other.ID); n != 1 {
		t.Fatalf("clearing one run touched another: %d", n)
	}
}

// TestPendingTotalKeptAndCleared: a pass that carries on part way keeps the
// total it set out with, and clearing the pending set clears the total even
// when no rows are left.
func TestPendingTotalKeptAndCleared(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	rest := []PendingChange{{Path: "c.go", Kind: "modified"}, {Path: "d.go", Kind: "modified"}}
	if err := r.SetPendingChangesOf(ctx, run.ID, rest, 4); err != nil {
		t.Fatal(err)
	}
	p, err := r.PendingProgress(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.String(); got != "index updating: 2 of 4 files" {
		t.Fatalf("progress = %q, want 2 of 4", got)
	}
	if err := r.DropPendingChanges(ctx, run.ID, []string{"c.go", "d.go"}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetPendingChanges(ctx, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	var total int
	if err := db.QueryRowContext(ctx, `SELECT pending_total FROM index_runs WHERE id = ?`, run.ID).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 0 {
		t.Fatalf("pending_total = %d after the pending set was cleared, want 0", total)
	}
}
