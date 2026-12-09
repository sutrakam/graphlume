package pipeline

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// streamDump is the state the proof decides: edges, coverage and reference
// resolutions, in a stable text form.
func streamDump(t *testing.T, db *store.DB, runID int64) string {
	t.Helper()
	var lines []string
	q := func(prefix, sql string) {
		rows, err := db.QueryContext(context.Background(), sql, runID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, prefix+fmt.Sprint(vals...))
		}
	}
	q("edge ", `SELECT s.fqn, d.fqn, e.kind, e.confidence, e.source, e.evidence_file, e.evidence_line FROM edges_v e JOIN symbols s ON s.id=e.src_id JOIN symbols d ON d.id=e.dst_id WHERE e.index_run_id=?`)
	q("cov ", `SELECT f.path, c.tool FROM compiler_coverage c JOIN files f ON f.id=c.file_id WHERE c.index_run_id=?`)
	q("ref ", `SELECT f.path, r.start_line, r.name, r.resolution, r.resolution_source FROM symbol_references r JOIN files f ON f.id=r.file_id WHERE r.index_run_id=?`)
	q("sym ", `SELECT fqn, kind, confidence FROM symbols WHERE index_run_id=?`)
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func streamedRun(t *testing.T, stream bool, before func(db *store.DB, runID int64, n int)) (CompilerIndexOutcome, string, int) {
	t.Helper()
	ctx := context.Background()
	root, reg, runID, db := streamRepo(t)
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	cfg := autoConfig()
	cfg.IndexerStreamingProof = stream
	locks := 0
	opts := CompilerIndexOptions{Root: root, Config: cfg, Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) {
			if before != nil {
				before(db, runID, locks)
			}
			locks++
			return runID, func() {}, nil
		}}
	out := RunCompilerIndexers(ctx, reg, runID, opts)
	if out.Err != nil {
		t.Fatal(out.Err)
	}
	return out, streamDump(t, db, runID), locks
}

func TestStreamedProofEqualsBatch(t *testing.T) {
	_, batch, batchLocks := streamedRun(t, false, nil)
	out, streamed, streamLocks := streamedRun(t, true, nil)
	if batch != streamed {
		t.Fatalf("streamed != batch\nbatch:\n%s\nstreamed:\n%s", batch, streamed)
	}
	if out.Imported() != 2 {
		t.Fatalf("imported %d of 2", out.Imported())
	}
	if batchLocks != 1 || streamLocks != 3 {
		t.Fatalf("locks: batch %d (want 1), streamed %d (want one per project plus the final pass)", batchLocks, streamLocks)
	}
}

func TestStreamedProofShowsCoverageBeforeTheLastProject(t *testing.T) {
	var seen []int
	streamedRun(t, true, func(db *store.DB, runID int64, _ int) {
		var n int
		_ = db.QueryRowContext(context.Background(), `SELECT count(*) FROM compiler_coverage WHERE index_run_id=?`, runID).Scan(&n)
		seen = append(seen, n)
	})
	if len(seen) != 3 || seen[0] != 0 || seen[1] != 1 {
		t.Fatalf("coverage seen at each lock = %v, want [0 1 x]: the first project's file covered before the second import", seen)
	}
}

func TestStreamedProofStopsWhenTheRunIsReplaced(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, _ := streamRepo(t)
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}
	cfg := autoConfig()
	cfg.IndexerStreamingProof = true
	calls := 0
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: cfg, Runner: fake,
		BeforeImport: func(context.Context) (int64, func(), error) {
			calls++
			if calls == 1 {
				return runID, func() {}, nil
			}
			return runID + 1000, func() {}, nil
		}})
	skipped := 0
	for _, s := range out.Steps {
		if strings.Contains(s.Skipped, "replaced") {
			skipped++
		}
	}
	if skipped != 1 {
		t.Fatalf("steps = %+v", out.Steps)
	}
}

func TestDeferredPath(t *testing.T) {
	for _, c := range []struct {
		path, dir string
		pending   []string
		want      bool
	}{
		{"a.ts", ".", nil, false},
		{"a.ts", ".", []string{"sub"}, false},
		{"sub/a.ts", ".", []string{"sub"}, true},
		{"a.ts", "sub", nil, true},
		{"sub/a.ts", "sub", nil, false},
		{"sub/x/a.ts", "sub", []string{"sub/x"}, true},
	} {
		if got := deferredPath(c.path, c.dir, c.pending); got != c.want {
			t.Errorf("deferredPath(%q, %q, %v) = %v, want %v", c.path, c.dir, c.pending, got, c.want)
		}
	}
}
