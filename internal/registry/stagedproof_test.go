package registry

import (
	"context"
	"testing"
)

func TestStagedProofAppliesInOneTransaction(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := seedRuledOutReferences(t)
	batch, err := r.StageProof(ctx, ProofBatch{RuledOut: ids[:1]})
	if err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM proof_staging`); n != 1 {
		t.Fatalf("%d staged rows, want 1", n)
	}
	res, err := r.ApplyStagedProof(ctx, runID, batch, map[string][]string{"scip-go": {"a.go"}})
	if err != nil {
		t.Fatal(err)
	}
	// ids[0] was bound by the resolver: it is unbound and stamped.
	if res.Files != 1 || res.RuledOut != 1 || res.Unbound != 1 || res.InstalledCopy != 0 {
		t.Fatalf("applied %+v", res)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM proof_staging`); n != 0 {
		t.Fatalf("%d staged rows left after apply", n)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM compiler_coverage WHERE index_run_id = ?`, runID); n != 1 {
		t.Fatalf("coverage rows = %d", n)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM symbol_references WHERE id = ? AND resolution = 'unresolved' AND resolution_source = ?`, ids[0], ResolutionSourceRuledOut); n != 1 {
		t.Fatal("the bound reference was not ruled out")
	}
}

// The staged apply writes the rows the three direct writes did.
func TestStagedProofMarksTheSameRowsAsTheDirectWrites(t *testing.T) {
	ctx := context.Background()
	dump := func(r *Registry) string {
		rows, err := r.db.QueryContext(ctx, `SELECT id, resolution, prior_resolution, resolution_source, COALESCE(resolved_symbol_id,0) FROM symbol_references ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		out := ""
		for rows.Next() {
			var id, sym int64
			var a, b, c string
			if err := rows.Scan(&id, &a, &b, &c, &sym); err != nil {
				t.Fatal(err)
			}
			out += a + "|" + b + "|" + c + "|" + string(rune('0'+sym%10)) + ";"
		}
		return out
	}
	direct, runA, idsA := seedRuledOutReferences(t)
	if _, _, _, err := direct.MarkCompilerVerdicts(ctx, idsA, nil); err != nil {
		t.Fatal(err)
	}
	staged, runB, idsB := seedRuledOutReferences(t)
	batch, err := staged.StageProof(ctx, ProofBatch{RuledOut: idsB})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := staged.ApplyStagedProof(ctx, runB, batch, nil); err != nil {
		t.Fatal(err)
	}
	_ = runA
	if a, b := dump(direct), dump(staged); a != b {
		t.Fatalf("direct %q\nstaged %q", a, b)
	}
}

func TestStagedProofFailureChangesNothing(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := seedRuledOutReferences(t)
	batch, err := r.StageProof(ctx, ProofBatch{RuledOut: ids})
	if err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.ApplyStagedProof(cctx, runID, batch, map[string][]string{"t": {"a.go"}}); err == nil {
		t.Fatal("apply with a cancelled context succeeded")
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM symbol_references WHERE resolution_source <> ''`); n != 0 {
		t.Fatalf("%d references changed by a failed apply", n)
	}
	if err := r.DiscardStagedProof(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM proof_staging`); n != 0 {
		t.Fatal("discard left staged rows")
	}
}

func TestReferencesInPathsMatchesCoveredReferences(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := seedRuledOutReferences(t)
	var a, b []RefSite
	if err := r.ReferencesInPaths(ctx, runID, []string{"a.go"}, func(s RefSite) error { a = append(a, s); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RecordCompilerCoverage(ctx, runID, "t", []string{"a.go"}); err != nil {
		t.Fatal(err)
	}
	if err := r.CoveredReferences(ctx, runID, func(s RefSite) error { b = append(b, s); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(a) != 2 || len(a) != len(b) {
		t.Fatalf("ReferencesInPaths %d rows, CoveredReferences %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("row %d: %+v vs %+v", i, a[i], b[i])
		}
	}
	langs, err := r.LanguagesOfPaths(ctx, runID, []string{"a.go", "nope.go"})
	if err != nil || len(langs) != 1 || langs[0] != "go" {
		t.Fatalf("languages %v, %v", langs, err)
	}
}

// TestReclaimAbandonedDropsStagedProof: a process that died between staging a
// proof batch and applying it left the batch behind, and nothing else ever
// deletes it. ReclaimAbandoned, the crash-recovery entry point (no other
// writer is open when it runs), drops it.
func TestReclaimAbandonedDropsStagedProof(t *testing.T) {
	ctx := context.Background()
	r, _, ids := seedRuledOutReferences(t)
	if _, err := r.StageProof(ctx, ProofBatch{RuledOut: ids[:1]}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM proof_staging`); n != 0 {
		t.Fatalf("%d staged rows left by a dead import after ReclaimAbandoned", n)
	}
}
