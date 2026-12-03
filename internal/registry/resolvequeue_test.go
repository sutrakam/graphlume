package registry

import (
	"context"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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

// TestReplaceFileQueuesTheChangeWithItsOldNames: the names a file defined
// before it was replaced are kept with the change, in the replacing
// transaction, so a pass that dies before re-resolving still knows which
// callers the change can rebind.
func TestReplaceFileQueuesTheChangeWithItsOldNames(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	sym := func(name string) []model.Symbol {
		return []model.Symbol{{Kind: model.KindFunction, Name: name, FQN: "p." + name,
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	}
	// First write of a.go: a change with no earlier names.
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h1"}, sym("Old"), nil); err != nil {
		t.Fatal(err)
	}
	if ch, _ := r.QueuedChanges(ctx, run); len(ch) != 1 || len(ch[0].NamesBefore) != 0 {
		t.Fatalf("after the first write: %+v, want a.go with no names", ch)
	}
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h2"}, sym("New"), nil); err != nil {
		t.Fatal(err)
	}
	ch, err := r.QueuedChanges(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0].Path != "a.go" || !reflect.DeepEqual(ch[0].NamesBefore, []string{"Old"}) {
		t.Fatalf("changes = %+v, want a.go with [Old]", ch)
	}
	// Replaced again before any re-resolution: the names accumulate.
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h3"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	ch, _ = r.QueuedChanges(ctx, run)
	if len(ch) != 1 || !reflect.DeepEqual(ch[0].NamesBefore, []string{"Old", "New"}) {
		t.Fatalf("after a second replace: %+v, want [Old New]", ch)
	}
	if err := r.DeleteFile(ctx, run, "a.go"); err != nil {
		t.Fatal(err)
	}
	if ch, _ = r.QueuedChanges(ctx, run); len(ch) != 1 {
		t.Fatalf("after delete: %+v, want one row for a.go", ch)
	}
}

func TestRestampQueuesEveryFile(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	for _, p := range []string{"a.go", "b.go"} {
		if err := r.ReplaceFile(ctx, run, &model.File{Path: p, Language: "go", ContentHash: p}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.RestampAndQueueAll(ctx, run, "2.0.0"); err != nil {
		t.Fatal(err)
	}
	q, owed, err := r.ResolveQueue(ctx, run)
	if err != nil || !reflect.DeepEqual(q, []string{"a.go", "b.go"}) || !owed.GoTypes || !owed.Binders {
		t.Errorf("queue %v owed %+v (%v)", q, owed, err)
	}
	got, _ := r.Run(ctx, run)
	if got.ProducerVersion != "2.0.0" {
		t.Errorf("producer %q", got.ProducerVersion)
	}
}
