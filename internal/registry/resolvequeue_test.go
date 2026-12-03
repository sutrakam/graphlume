package registry

import (
	"context"
	"reflect"
	"testing"
)

func seedRun(t *testing.T, r *Registry) int64 {
	t.Helper()
	ctx := context.Background()
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func TestResolveQueueReplaceKeepsOrderAndOwed(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)

	if err := r.ReplaceResolveQueue(ctx, run, []string{"b.go", "a.go", "a.go"}, ResolveOwed{GoTypes: true}); err != nil {
		t.Fatal(err)
	}
	r.now = func() int64 { return 1_700_000_100 }
	if err := r.ReplaceResolveQueue(ctx, run, []string{"c.go", "a.go"}, ResolveOwed{GoTypes: true, Binders: true}); err != nil {
		t.Fatal(err)
	}
	paths, owed, err := r.ResolveQueue(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	// a.go kept its first enqueue time, so it stays ahead of c.go; b.go went.
	if want := []string{"a.go", "c.go"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("queue = %v, want %v", paths, want)
	}
	if owed != (ResolveOwed{GoTypes: true, Binders: true}) {
		t.Errorf("owed = %+v", owed)
	}
	if err := r.ReplaceResolveQueue(ctx, run, nil, ResolveOwed{}); err != nil {
		t.Fatal(err)
	}
	sel, changed, owed, err := r.ResolveQueueStats(ctx, run)
	if err != nil || sel != 0 || changed != 0 || owed.Any() {
		t.Errorf("after emptying: %d selected, %d changed, owed %+v, err %v", sel, changed, owed, err)
	}
}

// TestResetAndQueueIsOneTransaction: the files a step leaves are recorded by
// the same commit that resets the files it takes, and the changed rows whose
// names the step used are consumed by it.
func TestResetAndQueueIsOneTransaction(t *testing.T) {
	r, db := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	if _, err := db.ExecContext(ctx, `INSERT INTO resolve_queue(index_run_id, path, reason, names) VALUES(?, 'x.go', 'changed', 'X')`, run); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.ResetAndQueue(ctx, run, nil, []string{"d.go"}, ResolveOwed{GoTypes: true}, []string{"x.go"}); err != nil {
		t.Fatal(err)
	}
	paths, owed, err := r.ResolveQueue(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, []string{"d.go"}) || !owed.GoTypes {
		t.Errorf("queue %v owed %+v; want [d.go] with go types owed", paths, owed)
	}
	ch, err := r.QueuedChanges(ctx, run)
	if err != nil || len(ch) != 0 {
		t.Errorf("changed rows left: %+v (%v)", ch, err)
	}
}

func TestQueuedChangesSplitNames(t *testing.T) {
	r, db := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	if _, err := db.ExecContext(ctx, `INSERT INTO resolve_queue(index_run_id, path, reason, names) VALUES(?, 'a.go', 'changed', 'A'||char(10)||'B')`, run); err != nil {
		t.Fatal(err)
	}
	ch, err := r.QueuedChanges(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0].Path != "a.go" || !reflect.DeepEqual(ch[0].NamesBefore, []string{"A", "B"}) {
		t.Errorf("changes = %+v", ch)
	}
}
