package pipeline

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// proofState is every row a compiler import writes, by path and name, never by id.
func proofState(t *testing.T, db *store.DB) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'cov ' || f.path || ' ' || c.tool FROM compiler_coverage c JOIN files f ON f.id = c.file_id`,
		`SELECT 'ref ' || f.path || ' ' || r.name || ' ' || r.start_line || ' ' || r.resolution || ' ' || r.resolution_source || ' ' || r.prior_resolution || ' ' || COALESCE(s.fqn, '')
		   FROM symbol_references r JOIN files f ON f.id = r.file_id LEFT JOIN symbols s ON s.id = r.resolved_symbol_id`,
		`SELECT 'edge ' || a.fqn || ' ' || b.fqn || ' ' || e.kind || ' ' || e.confidence || ' ' || e.source || ' ' || e.evidence_file || ':' || e.evidence_line
		   FROM edges_v e JOIN symbols a ON a.id = e.src_id JOIN symbols b ON b.id = e.dst_id`,
		`SELECT 'sym ' || fqn || ' ' || confidence || ' ' || source FROM symbols`,
	} {
		rows, err := db.QueryContext(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var s sql.NullString
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s.String)
		}
		_ = rows.Close()
	}
	slices.Sort(out)
	return out
}

func forgetImports(t *testing.T, db *store.DB) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `DELETE FROM compiler_imports`); err != nil {
		t.Fatal(err)
	}
}

func TestCompilerPassSkipsAProjectWhoseProofIsCurrent(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}}
	if first := RunCompilerIndexers(ctx, reg, runID, opts); first.Err != nil || first.Imported() != 1 {
		t.Fatalf("first pass: %+v", first)
	}
	after := proofState(t, db)

	second := RunCompilerIndexers(ctx, reg, runID, opts)
	if second.Err != nil || !second.Steps[0].Reused || !second.Steps[0].Current || second.Imported() != 0 {
		t.Fatalf("second pass %+v: want the step reused, current and not imported", second.Steps)
	}
	if got := proofState(t, db); !slices.Equal(got, after) {
		t.Errorf("a pass that imported nothing changed the proof:\n got %v\nwant %v", got, after)
	}

	forgetImports(t, db)
	third := RunCompilerIndexers(ctx, reg, runID, opts)
	if third.Steps[0].Current || third.Imported() != 1 {
		t.Fatalf("third pass %+v: with no record the index is imported", third.Steps)
	}
	if got := proofState(t, db); !slices.Equal(got, after) {
		t.Errorf("a full re-import differs from the skipped pass:\n got %v\nwant %v", got, after)
	}
}

func TestCompilerPassReimportsWhenTheProofWasDisturbed(t *testing.T) {
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n"})
	opts := CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}}}
	if first := RunCompilerIndexers(ctx, reg, runID, opts); first.Imported() != 1 {
		t.Fatalf("first pass: %+v", first.Steps)
	}
	after := proofState(t, db)
	// What a re-resolve of a.ts does to the compiler's work: its coverage goes.
	if _, err := db.ExecContext(ctx, `DELETE FROM compiler_coverage`); err != nil {
		t.Fatal(err)
	}
	second := RunCompilerIndexers(ctx, reg, runID, opts)
	if second.Steps[0].Current || second.Imported() != 1 {
		t.Fatalf("second pass %+v: a disturbed proof must be imported again", second.Steps)
	}
	if got := proofState(t, db); !slices.Equal(got, after) {
		t.Errorf("the re-import did not restore the proof:\n got %v\nwant %v", got, after)
	}
}

// twoFamilies is repoWith plus b.py (greet) in the index and the tree.
func twoFamilies(t *testing.T) (string, *registry.Registry, int64, *store.DB, CompilerIndexOptions) {
	t.Helper()
	ctx := context.Background()
	root, reg, runID, db := repoWith(t, map[string]string{
		"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n",
		"pyproject.toml": "[project]\nname = \"proj\"\n", "b.py": "def greet():\n    pass\n",
	})
	sym := []model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "greet", FQN: "b.py:greet",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 2}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	if err := reg.ReplaceFile(ctx, runID, &model.File{Path: "b.py", Language: "python", ContentHash: "p1"}, sym, nil, registry.AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true, "scip-python": true}, pyIndex: true}
	return root, reg, runID, db, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake}
}

func TestCompilerPassReimportsOnlyTheChangedFamily(t *testing.T) {
	ctx := context.Background()
	stepOf := func(out CompilerIndexOutcome, lang string) CompilerIndexStep {
		for _, s := range out.Steps {
			if s.Language == lang {
				return s
			}
		}
		t.Fatalf("no %s step in %+v", lang, out.Steps)
		return CompilerIndexStep{}
	}
	run := func(forget bool) ([]string, CompilerIndexOutcome) {
		_, reg, runID, db, opts := twoFamilies(t)
		if first := RunCompilerIndexers(ctx, reg, runID, opts); first.Imported() != 2 {
			t.Fatalf("first pass: %+v", first.Steps)
		}
		if _, err := db.ExecContext(ctx, `UPDATE files SET content_hash = 'p2' WHERE path = 'b.py'`); err != nil {
			t.Fatal(err)
		}
		if forget {
			forgetImports(t, db)
		}
		out := RunCompilerIndexers(ctx, reg, runID, opts)
		return proofState(t, db), out
	}
	got, out := run(false)
	if ts := stepOf(out, "typescript"); !ts.Current {
		t.Errorf("typescript step %+v: nothing of its family changed, want current", ts)
	}
	if py := stepOf(out, "python"); !py.Ran || py.Current {
		t.Errorf("python step %+v: b.py changed, want it run and imported", py)
	}
	want, _ := run(true)
	if !slices.Equal(got, want) {
		t.Errorf("skipping the typescript import changed the result:\n got %v\nwant %v", got, want)
	}
}
