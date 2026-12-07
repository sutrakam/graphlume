package scipimport

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// indexedSym is one symbol of a committed fixture run.
type indexedSym struct {
	path, name, fqn string
	kind            model.EntityKind
	line            int
}

// indexRun commits a run holding syms and returns each one's id, by fqn.
func indexRun(t *testing.T, syms ...indexedSym) (*registry.Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fileIDs := map[string]int64{}
	ids := map[string]int64{}
	for _, s := range syms {
		fileID, ok := fileIDs[s.path]
		if !ok {
			if fileID, err = w.AddFile(ctx, &model.File{Path: s.path, Language: "go", ContentHash: "h" + s.path}); err != nil {
				t.Fatal(err)
			}
			fileIDs[s.path] = fileID
		}
		m := model.Symbol{FileID: fileID, Kind: s.kind, Name: s.name, FQN: s.fqn,
			Range:      model.Range{Start: model.Position{Line: s.line}, End: model.Position{Line: s.line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, err := w.AddSymbol(ctx, &m)
		if err != nil {
			t.Fatal(err)
		}
		ids[s.fqn] = id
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
	// Keyed as the pipeline writes them, so that a SCIP key can be recorded.
	if _, err := reg.BackfillStableKeys(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return reg, run.ID, ids
}

// edgeConfidences is the confidence of every edge from src to dst.
func edgeConfidences(t *testing.T, reg *registry.Registry, runID, src, dst int64) []model.Confidence {
	t.Helper()
	edges, err := reg.Edges(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Confidence
	for _, e := range edges {
		if e.SrcID == src && e.DstID == dst {
			out = append(out, e.Confidence)
		}
	}
	return out
}

// TestByNameMatchIsNotStoredAsProof: the compiler defines updateStatus on a
// line where the index holds nothing of that name, so the importer joins it by
// its name, unique in the file. That is the index's guess at which symbol the
// compiler meant, so the edge into it is high, not exact, with
// engine.edge_correctness at its default, and no SCIP key is recorded for it.
func TestByNameMatchIsNotStoredAsProof(t *testing.T) {
	ctx := context.Background()
	reg, runID, ids := repoIndex(t)
	svc := serviceDoc()
	// updateStatus is indexed at line 9; the compiler puts it at line 12.
	svc.Occurrences[1] = def(symUpdate, rng(11, 18, 11, 30), rng(11, 0, 14, 1))
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
		Import(ctx, scipFile(t, svc, handlerDoc()))
	if err != nil {
		t.Fatal(err)
	}
	if res.MatchedByName == 0 {
		t.Fatalf("MatchedByName = 0, want the edge into updateStatus counted\n%s", res.Summary())
	}
	got := edgeConfidences(t, reg, runID, ids["Handle"], ids["updateStatus"])
	if len(got) == 0 {
		t.Fatal("Handle -> updateStatus not written: the by-name join should still attach it")
	}
	for _, c := range got {
		if c == model.ConfidenceExact {
			t.Fatalf("Handle -> updateStatus stored exact although updateStatus was matched by name only")
		}
	}
	keys, err := reg.SCIPKeyLookup(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := keys[symUpdate]; ok {
		t.Error("a SCIP key was recorded for a definition matched by name only")
	}
	if _, ok := keys[symHandle]; !ok {
		t.Error("no SCIP key for Handle, which matched on its line")
	}
}

// TestSameLineSymbolsAreAmbiguous: two indexed symbols of one name start on
// the same line (a macro expansion, one-line overloads). The compiler's
// definition there could be either, so it matches neither: no exact edge into
// one of them and no SCIP key, instead of the last one written winning.
func TestSameLineSymbolsAreAmbiguous(t *testing.T) {
	ctx := context.Background()
	reg, runID, ids := indexRun(t,
		indexedSym{path: svcPath, name: "Service", fqn: svcPath + ":Service", kind: model.KindClass, line: 6},
		indexedSym{path: svcPath, name: "updateStatus", fqn: svcPath + ":updateStatus#1", kind: model.KindFunction, line: 9},
		indexedSym{path: svcPath, name: "updateStatus", fqn: svcPath + ":updateStatus#2", kind: model.KindFunction, line: 9},
		indexedSym{path: apiPath, name: "Handle", fqn: apiPath + ":Handle", kind: model.KindFunction, line: 4},
	)
	res, err := NewImporter(reg, runID, scip.Options{RepoRoot: "/build/repo"}).
		Import(ctx, scipFile(t, serviceDoc(), handlerDoc()))
	if err != nil {
		t.Fatal(err)
	}
	if res.SymbolsMatched != 2 {
		t.Errorf("matched %d definitions, want 2 (Service, Handle): updateStatus is ambiguous", res.SymbolsMatched)
	}
	for _, fqn := range []string{svcPath + ":updateStatus#1", svcPath + ":updateStatus#2"} {
		for _, c := range edgeConfidences(t, reg, runID, ids[apiPath+":Handle"], ids[fqn]) {
			if c == model.ConfidenceExact {
				t.Fatalf("Handle -> %s stored exact although two symbols share its line", fqn)
			}
		}
	}
	keys, err := reg.SCIPKeyLookup(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := keys[symUpdate]; ok {
		t.Error("a SCIP key was recorded for a definition two indexed symbols share a line with")
	}
}

// TestSymbolTableLookupSaysHow pins the match kinds the importer grades edges by.
func TestSymbolTableLookupSaysHow(t *testing.T) {
	pathOf := map[int64]string{1: "a.go"}
	tb := newSymbolTable([]model.Symbol{
		{ID: 10, FileID: 1, Name: "F", Range: model.Range{Start: model.Position{Line: 3}}},
		{ID: 11, FileID: 1, Name: "G", Range: model.Range{Start: model.Position{Line: 5}}},
		{ID: 12, FileID: 1, Name: "G", Range: model.Range{Start: model.Position{Line: 5}}},
	}, pathOf)
	cases := []struct {
		name   string
		line   int
		strict bool
		id     int64
		how    string
	}{
		{"F", 3, false, 10, "line and name"},
		{"F", 4, false, 10, "name"},
		{"F", 4, true, 0, "none"},
		{"G", 5, false, 0, "none"},
		{"G", 6, false, 0, "none"},
	}
	for _, c := range cases {
		id, how := tb.lookup("a.go", c.name, c.line, c.strict)
		if id != c.id || how.String() != c.how {
			t.Errorf("lookup(%s, %d, strict=%v) = %d by %s, want %d by %s",
				c.name, c.line, c.strict, id, how, c.id, c.how)
		}
	}
}
