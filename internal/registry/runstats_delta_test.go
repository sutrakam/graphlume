package registry

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
)

// TestRunStatsDeltaEqualsRescan: after each of 100 random edits (references,
// symbols, edges, files), the figures read from the per-file shares equal a
// scan of the whole run, both before the refresh (the dirty files counted
// live) and after it (the delta stored).
func TestRunStatsDeltaEqualsRescan(t *testing.T) {
	ctx := context.Background()
	r, run := seedStatsRun(t)
	if err := r.RefreshRunStats(ctx, run); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(7))
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	pick := func(q string) (int64, bool) {
		var id int64
		if err := r.db.QueryRowContext(ctx, q, run).Scan(&id); err != nil {
			return 0, false
		}
		return id, true
	}
	resolutions := []string{"resolved", "ambiguous", "unresolved", "ignored", "pending"}
	langs := []string{"go", "python", "TypeScript"}
	line := 1000
	for i := 0; i < 100; i++ {
		line++
		switch rng.Intn(9) {
		case 0, 1:
			if f, ok := pick(`SELECT id FROM files WHERE index_run_id = ? ORDER BY random() LIMIT 1`); ok {
				exec(`INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, resolution, resolution_source)
				      VALUES (?, ?, 'n', 'reference.call', ?, ?, ?)`, run, f, line,
					resolutions[rng.Intn(len(resolutions))], []string{"", "compiler"}[rng.Intn(2)])
			}
		case 2:
			exec(`UPDATE symbol_references SET resolution = ?, resolution_source = 'compiler'
			       WHERE id = (SELECT id FROM symbol_references WHERE index_run_id = ? ORDER BY random() LIMIT 1)`,
				resolutions[rng.Intn(len(resolutions))], run)
		case 3:
			exec(`DELETE FROM symbol_references WHERE id = (SELECT id FROM symbol_references WHERE index_run_id = ? ORDER BY random() LIMIT 1)`, run)
		case 4:
			if f, ok := pick(`SELECT id FROM files WHERE index_run_id = ? ORDER BY random() LIMIT 1`); ok {
				exec(`INSERT INTO symbols (index_run_id, file_id, kind, name, fqn, confidence, source)
				      VALUES (?, ?, ?, ?, ?, 'exact', 'parse')`, run, f,
					[]string{"function", "class", "variable"}[rng.Intn(3)], fmt.Sprint("s", i), fmt.Sprint("p.s", i))
			}
		case 5:
			src, ok1 := pick(`SELECT id FROM symbols WHERE index_run_id = ? ORDER BY random() LIMIT 1`)
			dst, ok2 := pick(`SELECT id FROM symbols WHERE index_run_id = ? ORDER BY random() LIMIT 1`)
			if ok1 && ok2 {
				exec(`INSERT OR IGNORE INTO edges_v (index_run_id, src_id, dst_id, kind, confidence, source)
				      VALUES (?, ?, ?, ?, 'high', 'parse')`, run, src, dst, []string{"CALLS", "EXTENDS", "CONTAINS"}[rng.Intn(3)])
			}
		case 6:
			exec(`DELETE FROM symbols WHERE id = (SELECT id FROM symbols WHERE index_run_id = ? ORDER BY random() LIMIT 1)`, run)
		case 7:
			exec(`INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, ?, ?, 'h')`,
				run, fmt.Sprint("f", i, ".x"), langs[rng.Intn(len(langs))])
		case 8:
			if rng.Intn(2) == 0 {
				exec(`DELETE FROM files WHERE id = (SELECT id FROM files WHERE index_run_id = ? ORDER BY random() LIMIT 1)`, run)
			} else {
				exec(`UPDATE files SET language = ? WHERE id = (SELECT id FROM files WHERE index_run_id = ? ORDER BY random() LIMIT 1)`,
					langs[rng.Intn(len(langs))], run)
			}
		}

		check := func(when string) {
			t.Helper()
			wantLangs, err := r.computeLanguageBindings(ctx, run)
			if err != nil {
				t.Fatal(err)
			}
			wantTotals, err := r.computeResolutionStats(ctx, run)
			if err != nil {
				t.Fatal(err)
			}
			gotLangs, err := r.LanguageBindings(ctx, run)
			if err != nil {
				t.Fatal(err)
			}
			gotTotals, err := r.ResolutionStats(ctx, run)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotLangs, wantLangs) {
				t.Fatalf("edit %d %s: languages\n got  %+v\n want %+v", i, when, gotLangs, wantLangs)
			}
			if gotTotals != wantTotals {
				t.Fatalf("edit %d %s: totals got %+v want %+v", i, when, gotTotals, wantTotals)
			}
		}
		check("before the refresh")
		if rng.Intn(2) == 0 {
			if err := r.RefreshRunStats(ctx, run); err != nil {
				t.Fatal(err)
			}
			if _, ok, _ := r.storedResolutionStats(ctx, run); !ok {
				t.Fatalf("edit %d: the refresh left the figures invalid", i)
			}
			check("after the refresh")
		}
	}
}

// TestNoFullGroupByOnAnswerPath: once a run has its per-file shares, reading
// the binding figures after an edit never scans the run's references.
func TestNoFullGroupByOnAnswerPath(t *testing.T) {
	ctx := context.Background()
	r, run := seedStatsRun(t)
	if err := r.RefreshRunStats(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx,
		`UPDATE symbol_references SET resolution = 'unresolved' WHERE index_run_id = ? AND name = 'B'`, run); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := r.storedResolutionStats(ctx, run); ok {
		t.Fatal("the edit left the stored figures valid, so the test reads nothing new")
	}
	scans := 0
	fullFigureScanHook = func() { scans++ }
	t.Cleanup(func() { fullFigureScanHook = nil })

	st, err := r.ResolutionStats(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.LanguageBindings(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := r.RefreshRunStats(ctx, run); err != nil {
		t.Fatal(err)
	}
	if scans != 0 {
		t.Errorf("%d scans of the whole run on the answer path after a one-file edit, want 0", scans)
	}
	if st.Unresolved != 2 || st.Ambiguous != 0 {
		t.Errorf("ResolutionStats after the edit = %+v, want the new outcome counted", st)
	}
}
