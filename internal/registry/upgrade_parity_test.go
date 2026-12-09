package registry

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// parityFixture is a committed run of two files and six symbols, so that the
// rollup triggers fire on every write as they do on a published index.
func parityFixture(t *testing.T) (*Registry, *store.DB, int64, []int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := New(db)
	run, err := reg.BeginRun(ctx, "auto", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, path := range []string{"a.go", "b.go"} {
		fileID, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h-" + path})
		if err != nil {
			t.Fatal(err)
		}
		for i, name := range []string{"A", "B", "C"} {
			s := model.Symbol{
				FileID: fileID, Kind: model.KindFunction, Name: name, FQN: path + ":" + name,
				Range:      model.Range{Start: model.Position{Line: 10 * (i + 1)}, End: model.Position{Line: 10*(i+1) + 5}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
			}
			id, err := w.AddSymbol(ctx, &s)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return reg, db, run.ID, ids
}

// parityDump is everything an UpgradeEdges call can change: every column of
// every edge, ids included, and the files the triggers marked stale.
func parityDump(t *testing.T, db *store.DB) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT id, index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line,
		        evidence_col, source, quote(detail), prior_confidence, prior_source
		   FROM edges_v ORDER BY id`,
		`SELECT index_run_id, file_id FROM file_rollup_dirty ORDER BY index_run_id, file_id`,
		`SELECT name, seq FROM sqlite_sequence WHERE name = 'edges'`,
	} {
		rows, err := db.QueryContext(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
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
			fmt.Fprintln(&b, vals...)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		b.WriteString("--\n")
	}
	return b.String()
}

var parityConfidences = []model.Confidence{
	model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow,
}

var paritySources = []model.SourceType{model.SourceCompiler, model.SourceInferred, model.SourceSourceCode}

// TestUpgradeEdgesMatchesPerEdge holds the batched UpgradeEdges to the
// per-edge one it replaced (upgradeEdgesPerEdge), on generated edge sets: the
// same counts, the same error, and the same rows, ids and history columns
// included. The edges are drawn from a small set of keys, so a batch carries
// the same relationship several times at different confidences, against rows
// that already exist at every confidence, some of them upgraded before.
func TestUpgradeEdgesMatchesPerEdge(t *testing.T) {
	ctx := context.Background()
	refReg, refDB, runID, ids := parityFixture(t)
	newReg, newDB, runID2, ids2 := parityFixture(t)
	if runID != runID2 || fmt.Sprint(ids) != fmt.Sprint(ids2) {
		t.Fatalf("the two fixtures differ: run %d/%d, symbols %v/%v", runID, runID2, ids, ids2)
	}

	type key struct {
		src, dst int64
		kind     model.EdgeKind
		file     string
		line     int
	}
	randKey := func(rng *rand.Rand) key {
		return key{
			src: ids[rng.Intn(3)], dst: ids[3+rng.Intn(3)],
			kind: []model.EdgeKind{model.EdgeCalls, model.EdgeReferences}[rng.Intn(2)],
			file: []string{"a.go", "b.go"}[rng.Intn(2)], line: 1 + rng.Intn(2),
		}
	}
	randClaim := func(rng *rand.Rand) (model.Confidence, model.SourceType) {
		c := parityConfidences[rng.Intn(len(parityConfidences))]
		if c == model.ConfidenceExact {
			return c, model.SourceCompiler
		}
		return c, paritySources[rng.Intn(len(paritySources))]
	}

	var inserted, upgraded, unchanged, failed int
	for seed := int64(1); seed <= 300; seed++ {
		rng := rand.New(rand.NewSource(seed))

		// Start from the same edges in both: some keys already held, at any
		// confidence, some of them with the history an earlier upgrade left.
		var seedSQL []string
		for i, n := 0, rng.Intn(12); i < n; i++ {
			k := randKey(rng)
			c, s := randClaim(rng)
			prior, priorSrc := "", ""
			if rng.Intn(3) == 0 {
				pc, ps := randClaim(rng)
				prior, priorSrc = string(pc), string(ps)
			}
			seedSQL = append(seedSQL, fmt.Sprintf(`INSERT OR IGNORE INTO edges_v
				(index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line,
				 evidence_col, source, detail, prior_confidence, prior_source)
				VALUES (%d, %d, %d, '%s', '%s', '%s', %d, %d, '%s', 'seed', '%s', '%s')`,
				runID, k.src, k.dst, k.kind, c, k.file, k.line, rng.Intn(4), s, prior, priorSrc))
		}
		for _, db := range []*store.DB{refDB, newDB} {
			for _, q := range append([]string{`DELETE FROM edges_v`}, seedSQL...) {
				if _, err := db.ExecContext(ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.ExecContext(ctx, `DELETE FROM file_rollup_dirty`); err != nil {
				t.Fatal(err)
			}
		}

		// Then one to three calls, each a batch with repeated keys.
		for call, calls := 0, 1+rng.Intn(3); call < calls; call++ {
			batch := make([]model.Edge, rng.Intn(40))
			for i := range batch {
				k := randKey(rng)
				c, s := randClaim(rng)
				batch[i] = model.Edge{
					SrcID: k.src, DstID: k.dst, Kind: k.kind, Confidence: c,
					Evidence: model.Evidence{
						FilePath: k.file, Range: model.Range{Start: model.Position{Line: k.line, Col: rng.Intn(6)}},
						Source: s, Detail: []string{"", "scip: tool 1.0", "guess"}[rng.Intn(3)],
					},
				}
			}
			if len(batch) > 0 && rng.Intn(25) == 0 {
				// An edge Validate refuses, somewhere in the batch.
				bad := &batch[rng.Intn(len(batch))]
				bad.Confidence, bad.Evidence.Source = model.ConfidenceExact, model.SourceInferred
			}

			want, wantErr := refReg.upgradeEdgesPerEdge(ctx, runID, batch)
			got, gotErr := newReg.UpgradeEdges(ctx, runID, batch)
			if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
				t.Fatalf("seed %d call %d: error %v, the per-edge path %v", seed, call, gotErr, wantErr)
			}
			if got != want {
				t.Fatalf("seed %d call %d: %+v, the per-edge path %+v", seed, call, got, want)
			}
			if g, w := parityDump(t, newDB), parityDump(t, refDB); g != w {
				t.Fatalf("seed %d call %d: the rows differ.\nbatched:\n%s\nper edge:\n%s", seed, call, g, w)
			}
			inserted += want.Inserted
			upgraded += want.Upgraded
			unchanged += want.Unchanged
			if wantErr != nil {
				failed++
			}
		}
	}
	// The generator has to reach every outcome, or the parity is vacuous.
	if inserted == 0 || upgraded == 0 || unchanged == 0 || failed == 0 {
		t.Fatalf("the generated sets did not reach every outcome: %d inserted, %d upgraded, %d unchanged, %d refused",
			inserted, upgraded, unchanged, failed)
	}
	t.Logf("%d inserted, %d upgraded, %d unchanged, %d batches refused", inserted, upgraded, unchanged, failed)
}
