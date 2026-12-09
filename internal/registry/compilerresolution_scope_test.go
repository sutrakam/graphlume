package registry

import (
	"context"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// refState is every column of every reference a settlement can change.
func refState(t *testing.T, db *store.DB, runID int64) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `
		SELECT id, file_id, start_line, start_col, name, resolution, resolution_source,
		       prior_resolution, COALESCE(resolved_symbol_id, 0)
		  FROM symbol_references WHERE index_run_id = ? ORDER BY id`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var id, file, dst int64
		var line, col int
		var name, res, src, prior string
		if err := rows.Scan(&id, &file, &line, &col, &name, &res, &src, &prior, &dst); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%d %d:%d:%d %s %s/%s/%s -> %d\n", id, file, line, col, name, res, src, prior, dst)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestScopedSettlementMatchesTheWholeRunOverlapping is the case that makes the
// order of imports matter: two imports put different definitions named Save on
// one reference. Settling after each import over the whole run, and settling
// the first over the whole run and the second over the file it wrote, leave
// every reference in the same state with the same counts, in both orders.
func TestScopedSettlementMatchesTheWholeRunOverlapping(t *testing.T) {
	ctx := context.Background()
	for _, order := range [][]string{{"Save", "OtherSave"}, {"OtherSave", "Save"}} {
		t.Run(strings.Join(order, "-then-"), func(t *testing.T) {
			whole, scoped := newCRFixture(t), newCRFixture(t)
			for step, dst := range order {
				for _, f := range []*crFixture{whole, scoped} {
					f.addCompilerEdge(t, 102, dst)
					f.addCompilerEdge(t, 100, "Save")
				}
				want, err := whole.reg.MarkCompilerResolutions(ctx, whole.runID)
				if err != nil {
					t.Fatal(err)
				}
				var got CompilerResolutionStats
				if step == 0 {
					got, err = scoped.reg.MarkCompilerResolutions(ctx, scoped.runID)
				} else {
					got, err = scoped.reg.MarkCompilerResolutionsIn(ctx, scoped.runID, []string{"use.go"})
				}
				if err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Fatalf("step %d: counts %+v, the whole run %+v", step, got, want)
				}
				if g, w := refState(t, scoped.reg.db, scoped.runID), refState(t, whole.reg.db, whole.runID); g != w {
					t.Fatalf("step %d: references differ.\nscoped:\n%s\nwhole run:\n%s", step, g, w)
				}
			}
			if r := whole.refs(t)["Save@102"]; r.dst != whole.symIDs[order[0]] {
				t.Errorf("Save@102 -> %d; the first import's definition (%d) settles it", r.dst, whole.symIDs[order[0]])
			}
		})
	}
}

// scopeFixture is a run of three files of references and the definitions they
// can name, with every reference in a random state the heuristic resolver can
// leave it in, for TestScopedSettlementMatchesTheWholeRun.
type scopeFixture struct {
	reg    *Registry
	db     *store.DB
	runID  int64
	caller int64
	defs   map[string][]int64 // name -> definitions of that name
}

var scopeFiles = []string{"a.go", "b.go", "c.go"}
var scopeNames = []string{"Save", "Load"}

func newScopeFixture(t *testing.T, seed int64) *scopeFixture {
	t.Helper()
	ctx := context.Background()
	rng := rand.New(rand.NewSource(seed))
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := New(db)
	run, err := reg.BeginRun(ctx, "auto", "scope")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &scopeFixture{reg: reg, db: db, runID: run.ID, defs: map[string][]int64{}}
	defFile, err := w.AddFile(ctx, &model.File{Path: "defs.go", Language: "go", ContentHash: "h-defs", ParseStatus: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	line := 10
	for _, name := range scopeNames {
		for i := 0; i < 2; i++ {
			s := model.Symbol{FileID: defFile, Kind: model.KindFunction, Name: name,
				FQN: fmt.Sprintf("defs.go:%s%d", name, i), Range: model.Range{Start: model.Position{Line: line}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			id, err := w.AddSymbol(ctx, &s)
			if err != nil {
				t.Fatal(err)
			}
			f.defs[name] = append(f.defs[name], id)
			line += 10
		}
	}
	callerSym := model.Symbol{FileID: defFile, Kind: model.KindFunction, Name: "caller", FQN: "defs.go:caller",
		Range: model.Range{Start: model.Position{Line: 1}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	if f.caller, err = w.AddSymbol(ctx, &callerSym); err != nil {
		t.Fatal(err)
	}
	for _, path := range scopeFiles {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h-" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		for l := 1; l <= 3; l++ {
			for i, n := 0, 1+rng.Intn(3); i < n; i++ {
				if err := w.AddReference(ctx, fid, Reference{
					Name: scopeNames[rng.Intn(len(scopeNames))], Kind: "reference.call",
					Line: l, Col: 4 * (i + 1), ArgCount: model.ArityUnknown,
				}); err != nil {
					t.Fatal(err)
				}
			}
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
	// What the resolver concluded, at random: unbound, undecided, or bound
	// to one of the definitions of the name.
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM symbol_references WHERE index_run_id = ? ORDER BY id`, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	type ref struct {
		id   int64
		name string
	}
	var refs []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.id, &r.name); err != nil {
			t.Fatal(err)
		}
		refs = append(refs, r)
	}
	_ = rows.Close()
	for _, r := range refs {
		switch rng.Intn(4) {
		case 0:
			_, err = db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'unresolved' WHERE id = ?`, r.id)
		case 1:
			_, err = db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'ambiguous' WHERE id = ?`, r.id)
		case 2:
			_, err = db.ExecContext(ctx, `UPDATE symbol_references SET resolution = 'resolved', resolved_symbol_id = ? WHERE id = ?`,
				f.defs[r.name][rng.Intn(2)], r.id)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// randomEdges is one import's compiler edges: a few, in a random subset of the
// files, at the columns the references sit at or between them.
func (f *scopeFixture) randomEdges(rng *rand.Rand) []model.Edge {
	var out []model.Edge
	for i, n := 0, 1+rng.Intn(5); i < n; i++ {
		name := scopeNames[rng.Intn(len(scopeNames))]
		detail := []string{"scip: a", "scip: b"}[rng.Intn(2)]
		out = append(out, model.Edge{
			SrcID: f.caller, DstID: f.defs[name][rng.Intn(2)], Kind: model.EdgeReferences,
			Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{
				FilePath: scopeFiles[rng.Intn(len(scopeFiles))],
				Range:    model.Range{Start: model.Position{Line: 1 + rng.Intn(3), Col: 2 + 2*rng.Intn(6)}},
				Source:   model.SourceCompiler, Detail: detail,
			},
		})
	}
	return out
}

// TestScopedSettlementMatchesTheWholeRun replays generated passes twice: once
// settling the whole run after every import, as every import did, and once
// settling the whole run after the first and only the files written since
// after each later one, as imports sharing a scipimport.MarkScope do. An
// import writes edges in some files, and some imports retract edges an earlier
// one wrote (as a re-run of go/types does), which also counts as writing in
// their files. Every reference's state and target, and every import's counts,
// must agree, and the edges that were there before the pass (a settled run
// from an earlier pass, then re-resolved) are part of the first settlement.
func TestScopedSettlementMatchesTheWholeRun(t *testing.T) {
	ctx := context.Background()
	var bound, steps int64
	for seed := int64(1); seed <= 60; seed++ {
		whole, scoped := newScopeFixture(t, seed), newScopeFixture(t, seed)
		rng := rand.New(rand.NewSource(seed * 7919))

		// Compiler edges left by an earlier pass, never settled since.
		before := whole.randomEdges(rng)
		for _, f := range []*scopeFixture{whole, scoped} {
			if _, err := f.reg.UpgradeEdges(ctx, f.runID, before); err != nil {
				t.Fatal(err)
			}
		}

		for step, n := 0, 2+rng.Intn(5); step < n; step++ {
			touched := map[string]struct{}{}
			if step > 0 && rng.Intn(3) == 0 {
				// Retract: keep a random part of what was written under one detail.
				detail := []string{"scip: a", "scip: b"}[rng.Intn(2)]
				keep := map[EdgeKey]struct{}{}
				rows, err := whole.db.QueryContext(ctx, `SELECT src_id, dst_id, kind, evidence_file, evidence_line
					FROM edges_v WHERE index_run_id = ? AND detail = ? ORDER BY id`, whole.runID, detail)
				if err != nil {
					t.Fatal(err)
				}
				for rows.Next() {
					var k EdgeKey
					if err := rows.Scan(&k.Src, &k.Dst, &k.Kind, &k.File, &k.Line); err != nil {
						t.Fatal(err)
					}
					if rng.Intn(2) == 0 {
						keep[k] = struct{}{}
					}
				}
				_ = rows.Close()
				if _, err := whole.reg.RetractStale(ctx, whole.runID, detail, keep); err != nil {
					t.Fatal(err)
				}
				if _, err := scoped.reg.RetractStaleNoting(ctx, scoped.runID, detail, keep,
					func(file string) { touched[file] = struct{}{} }); err != nil {
					t.Fatal(err)
				}
			} else {
				edges := whole.randomEdges(rng)
				for _, f := range []*scopeFixture{whole, scoped} {
					if _, err := f.reg.UpgradeEdges(ctx, f.runID, edges); err != nil {
						t.Fatal(err)
					}
				}
				for _, e := range edges {
					touched[e.Evidence.FilePath] = struct{}{}
				}
			}

			want, err := whole.reg.MarkCompilerResolutions(ctx, whole.runID)
			if err != nil {
				t.Fatal(err)
			}
			var got CompilerResolutionStats
			if step == 0 {
				got, err = scoped.reg.MarkCompilerResolutions(ctx, scoped.runID)
			} else {
				files := make([]string, 0, len(touched))
				for f := range touched {
					files = append(files, f)
				}
				sort.Strings(files)
				got, err = scoped.reg.MarkCompilerResolutionsIn(ctx, scoped.runID, files)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("seed %d step %d: counts %+v, the whole run %+v", seed, step, got, want)
			}
			if g, w := refState(t, scoped.db, scoped.runID), refState(t, whole.db, whole.runID); g != w {
				t.Fatalf("seed %d step %d: references differ.\nscoped:\n%s\nwhole run:\n%s", seed, step, g, w)
			}
			bound += want.Bound + want.Confirmed
			if step > 0 {
				steps++
			}
		}
	}
	if bound == 0 || steps == 0 {
		t.Fatalf("the generated passes settled nothing (%d) or had no later import (%d): the parity proves nothing", bound, steps)
	}
	t.Logf("%d references settled or confirmed over %d later imports", bound, steps)
}
