package registry

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func newDiskRegistry(t *testing.T) (*Registry, *store.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	r := New(db)
	r.now = func() int64 { return 1_700_000_000 }
	return r, db
}

// The figures are computed while the write lock is held, so no other writer
// can commit between the read and the valid=1 that vouches for it. On the
// one-connection in-memory store they are computed on the transaction itself
// (a second borrow there would wait forever); both stores give the same rows.
func TestRunStatsTxSameFiguresOnBothStores(t *testing.T) {
	ctx := context.Background()
	files, edges := sampleContent()
	got := map[string][2]int64{}
	for name, open := range map[string]func(*testing.T) (*Registry, *store.DB){
		"memory": newTestRegistry,
		"disk":   newDiskRegistry,
	} {
		r, db := open(t)
		run, err := r.BeginRun(ctx, "auto", "rev")
		if err != nil {
			t.Fatal(err)
		}
		writeContent(t, r, run.ID, files, edges)
		if err := r.CommitRun(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
		if err := r.RefreshRunStats(ctx, run.ID); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got[name] = [2]int64{
			mustCount(t, db, `SELECT valid FROM run_stats WHERE index_run_id = ?`, run.ID),
			mustCount(t, db, `SELECT COALESCE(SUM(definitions), 0) FROM run_language_stats WHERE index_run_id = ?`, run.ID),
		}
	}
	if got["memory"] != got["disk"] || got["disk"][0] != 1 {
		t.Fatalf("run stats differ or are not valid: %v", got)
	}
}

// Ruled-out and installed-copy marks land together or not at all.
func TestCompilerVerdictsInOneTransaction(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	files, edges := sampleContent()
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, files, edges)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	var fileID int64
	for _, id := range ids {
		if err := db.QueryRowContext(ctx, `SELECT file_id FROM symbols WHERE id = ?`, id).Scan(&fileID); err != nil {
			t.Fatal(err)
		}
		break
	}
	var refIDs []int64
	for i := 0; i < 2; i++ {
		res, err := db.ExecContext(ctx, `
			INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, resolution)
			VALUES (?, ?, ?, 'call', ?, 'unresolved')`, run.ID, fileID, "f", 10+i)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		refIDs = append(refIDs, id)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := r.MarkCompilerVerdicts(cctx, refIDs[:1], refIDs[1:]); err == nil {
		t.Fatal("MarkCompilerVerdicts with a cancelled context succeeded")
	}
	if n := mustCount(t, db, `SELECT count(*) FROM symbol_references WHERE resolution_source <> ''`); n != 0 {
		t.Fatalf("%d references marked by a call that failed", n)
	}

	marked, unbound, installed, err := r.MarkCompilerVerdicts(ctx, refIDs[:1], refIDs[1:])
	if err != nil {
		t.Fatal(err)
	}
	if marked != 1 || unbound != 0 || installed != 1 {
		t.Fatalf("marked=%d unbound=%d installed=%d, want 1 0 1", marked, unbound, installed)
	}
}

// The figures are computed on the reader pool before the write lock is taken.
// A commit that lands between the scans and the write must not be vouched
// for by figures read before it: the refresh notices it (PRAGMA data_version)
// and computes again, and when writes keep landing it falls back to computing
// with the lock held. Either way what is stored equals the live figures of
// the final state. Not parallel: it sets a package hook.
func TestRunStatsRecomputedWhenAWriteLandsDuringTheScans(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		writes    int // commits made from the hook, one per call
		wantCalls int // unlocked computations attempted
	}{
		{"no write", 0, 1},
		{"one write", 1, 2},
		{"a write on every attempt", runStatsOptimisticAttempts, runStatsOptimisticAttempts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, db := newDiskRegistry(t)
			files, edges := sampleContent()
			run, err := r.BeginRun(ctx, "auto", "rev")
			if err != nil {
				t.Fatal(err)
			}
			writeContent(t, r, run.ID, files, edges)
			if err := r.CommitRun(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			calls, written := 0, 0
			runStatsComputedHook = func() {
				calls++
				if written >= tc.writes {
					return
				}
				written++
				res, err := db.Writer().ExecContext(ctx, `DELETE FROM edges WHERE id =
					(SELECT MIN(id) FROM edges_v WHERE index_run_id = ? AND kind NOT IN ('CONTAINS','DOCUMENTS'))`, run.ID)
				if err != nil {
					t.Error(err)
					return
				}
				if n, _ := res.RowsAffected(); n != 1 {
					t.Errorf("the concurrent write deleted %d edges, want 1", n)
				}
			}
			t.Cleanup(func() { runStatsComputedHook = nil })

			if err := r.RefreshRunStats(ctx, run.ID); err != nil {
				t.Fatal(err)
			}
			if calls != tc.wantCalls {
				t.Errorf("%d unlocked computations, want %d", calls, tc.wantCalls)
			}
			stored, ok, err := r.storedLanguageBindings(ctx, run.ID)
			if err != nil || !ok {
				t.Fatalf("stored language bindings: ok=%v err=%v", ok, err)
			}
			live, err := r.computeLanguageBindings(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(stored, live) {
				t.Errorf("stored figures differ from the live read:\n stored %+v\n live   %+v", stored, live)
			}
			storedTotals, ok, err := r.storedResolutionStats(ctx, run.ID)
			if err != nil || !ok {
				t.Fatalf("stored resolution stats: ok=%v err=%v", ok, err)
			}
			liveTotals, err := r.computeResolutionStats(ctx, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if storedTotals != liveTotals {
				t.Errorf("stored totals %+v differ from the live read %+v", storedTotals, liveTotals)
			}
			storedUnref, ok, err := r.StoredUnreferencedCount(ctx, run.ID)
			if err != nil || !ok {
				t.Fatalf("stored unreferenced count: ok=%v err=%v", ok, err)
			}
			liveUnref, err := r.countUnreferencedOn(ctx, r.db, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			if int64(storedUnref) != liveUnref {
				t.Errorf("stored unreferenced count %d, live %d", storedUnref, liveUnref)
			}
		})
	}
}
