package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func classWithMethods() []model.Symbol {
	mk := func(id int64, kind model.EntityKind, name string, sl, el int) model.Symbol {
		return model.Symbol{ID: id, Kind: kind, Name: name, FQN: "pkg/a.go:" + name,
			Range:      model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	}
	return []model.Symbol{
		mk(-1, model.KindClass, "Repo", 1, 20),
		mk(-2, model.KindMethod, "save", 2, 5),
		mk(-3, model.KindMethod, "load", 6, 9),
	}
}

func storedKeys(t *testing.T, r *Registry, runID int64, path string) map[int64]string {
	t.Helper()
	rows, err := r.db.QueryContext(context.Background(), `
		SELECT s.id, COALESCE(s.stable_key, '') FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var k string
		if err := rows.Scan(&id, &k); err != nil {
			t.Fatal(err)
		}
		out[id] = k
	}
	return out
}

func TestReplaceFileWritesStableKeys(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	syms := classWithMethods()
	f := &model.File{Path: "pkg/a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	if err := r.ReplaceFile(ctx, run.ID, f, syms, nil); err != nil {
		t.Fatal(err)
	}
	want := StableKeys("pkg/a.go", syms)
	got := storedKeys(t, r, run.ID, "pkg/a.go")
	for i, s := range syms {
		if got[s.ID] != want[i] {
			t.Errorf("symbol %s: stable_key %q, want %q", s.Name, got[s.ID], want[i])
		}
	}
}

func TestBackfillStableKeysFillsPreMigrationFiles(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	syms := classWithMethods()
	f := &model.File{Path: "pkg/a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	if err := r.ReplaceFile(ctx, run.ID, f, syms, nil); err != nil {
		t.Fatal(err)
	}
	want := storedKeys(t, r, run.ID, "pkg/a.go")
	if _, err := db.ExecContext(ctx, `UPDATE symbols SET stable_key = NULL`); err != nil {
		t.Fatal(err)
	}
	n, err := r.BackfillStableKeys(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(syms) {
		t.Errorf("backfilled %d keys, want %d", n, len(syms))
	}
	if got := storedKeys(t, r, run.ID, "pkg/a.go"); len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	} else {
		for id, k := range want {
			if got[id] != k {
				t.Errorf("symbol %d: backfilled %q, the write path wrote %q", id, got[id], k)
			}
		}
	}
	// A second call has nothing to do.
	if n, err := r.BackfillStableKeys(ctx, run.ID); err != nil || n != 0 {
		t.Errorf("second backfill = %d, %v; want 0, nil", n, err)
	}
}

func TestStableKeyIsUniquePerFile(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	f := &model.File{Path: "pkg/a.go", Language: "go", ContentHash: "h1", ParseStatus: "ok"}
	if err := r.ReplaceFile(ctx, run.ID, f, classWithMethods(), nil); err != nil {
		t.Fatal(err)
	}
	_, err := db.ExecContext(ctx, `UPDATE symbols SET stable_key = (SELECT stable_key FROM symbols ORDER BY id LIMIT 1)`)
	if err == nil {
		t.Fatal("two symbols of one file took the same stable_key")
	}
}
