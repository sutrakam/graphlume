package registry

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func inplaceSym(id int64, kind model.EntityKind, name string, sl, el, params int) model.Symbol {
	return model.Symbol{ID: id, Kind: kind, Name: name, FQN: "a.go:" + name,
		Range:      model.Range{Start: model.Position{Line: sl}, End: model.Position{Line: el}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, ParamCount: model.Arity(params)}
}

// inplaceFixture: a.go defines Save, Load and Keep; b.go's Caller calls Save
// and Keep, by edges evidenced in b.go.
func inplaceFixture(t *testing.T) (*Registry, int64, map[string]int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	a := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1),
		inplaceSym(-2, model.KindFunction, "Load", 7, 9, 0),
		inplaceSym(-3, model.KindFunction, "Keep", 11, 13, 0),
	}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "a1"}, a, nil); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{"Save": a[0].ID, "Load": a[1].ID, "Keep": a[2].ID}
	b := []model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "Caller", FQN: "b.go:Caller",
		Range:      model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 4}},
		Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	call := func(dst int64, line int) model.Edge {
		return model.Edge{SrcID: -1, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "b.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceSourceCode, Detail: "t"}}
	}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "b.go", Language: "go", ContentHash: "b1"}, b,
		[]model.Edge{call(ids["Save"], 2), call(ids["Keep"], 3)}); err != nil {
		t.Fatal(err)
	}
	ids["Caller"] = b[0].ID
	return r, run.ID, ids
}

func edgeCount(t *testing.T, r *Registry, src, dst int64) int {
	t.Helper()
	var n int
	if err := r.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM edges_v WHERE src_id = ? AND dst_id = ?`, src, dst).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func fileRowID(t *testing.T, r *Registry, runID int64, path string) int64 {
	t.Helper()
	var id int64
	if err := r.db.QueryRowContext(context.Background(),
		`SELECT id FROM files WHERE index_run_id = ? AND path = ?`, runID, path).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReplaceFileInPlaceKeepsIDsAndIncomingEdges(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	fileBefore := fileRowID(t, r, runID, "a.go")
	// Every line moves down by 10, Load goes, Fresh arrives.
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 13, 15, 1),
		inplaceSym(-2, model.KindFunction, "Keep", 21, 23, 0),
		inplaceSym(-3, model.KindFunction, "Fresh", 25, 27, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if got := fileRowID(t, r, runID, "a.go"); got != fileBefore {
		t.Errorf("file row id %d, want the kept %d", got, fileBefore)
	}
	if edited[0].ID != ids["Save"] || edited[1].ID != ids["Keep"] {
		t.Errorf("ids written back: Save %d Keep %d, want %d %d", edited[0].ID, edited[1].ID, ids["Save"], ids["Keep"])
	}
	if edited[2].ID <= 0 || edited[2].ID == ids["Load"] {
		t.Errorf("Fresh got id %d; want a new positive id", edited[2].ID)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 1 {
		t.Errorf("Caller -> Save: %d edges, want the 1 kept", n)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Keep"]); n != 1 {
		t.Errorf("Caller -> Keep: %d edges, want the 1 kept", n)
	}
	if rep.Kept != 2 || rep.Removed != 1 || rep.Added != 1 || rep.Fallback {
		t.Errorf("report %+v, want Kept 2 Removed 1 Added 1, no fallback", rep)
	}
	if len(rep.Touching) != 0 {
		t.Errorf("touching %v, want none: no edge reached Load", rep.Touching)
	}
	got := storedKeys(t, r, runID, "a.go")
	want := StableKeys("a.go", edited)
	for i, s := range edited {
		if got[s.ID] != want[i] {
			t.Errorf("%s: stable_key %q, want %q", s.Name, got[s.ID], want[i])
		}
	}
}

func TestReplaceFileInPlaceChangedSignatureDropsItsEdges(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 3, 5, 2), // one more parameter
		inplaceSym(-2, model.KindFunction, "Load", 7, 9, 0),
		inplaceSym(-3, model.KindFunction, "Keep", 11, 13, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if edited[0].ID != ids["Save"] {
		t.Errorf("Save id %d, want the kept %d", edited[0].ID, ids["Save"])
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 0 {
		t.Errorf("Caller -> Save survived a signature change (%d edges)", n)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Keep"]); n != 1 {
		t.Errorf("Caller -> Keep: %d edges, want 1", n)
	}
	if !slices.Equal(rep.Touching, []string{"b.go"}) {
		t.Errorf("touching %v, want [b.go]", rep.Touching)
	}
}

func TestReplaceFileInPlaceFallsBackOnUniqueConflict(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := inplaceFixture(t)
	fileBefore := fileRowID(t, r, runID, "a.go")
	inPlaceFault = func() error { return errors.New("constraint failed: UNIQUE constraint failed: symbols.stable_key") }
	t.Cleanup(func() { inPlaceFault = nil })
	edited := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "Save", 3, 5, 1),
		inplaceSym(-2, model.KindFunction, "Keep", 11, 13, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "a.go", Language: "go", ContentHash: "a2"}, edited, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if !rep.Fallback {
		t.Error("report does not say the update fell back")
	}
	if fileRowID(t, r, runID, "a.go") == fileBefore {
		t.Error("the fallback kept the file row; it should have re-created it")
	}
	if edited[0].ID == ids["Save"] || edited[0].ID <= 0 {
		t.Errorf("Save id %d after a delete-and-insert fallback; want a fresh id", edited[0].ID)
	}
	if n := edgeCount(t, r, ids["Caller"], ids["Save"]); n != 0 {
		t.Errorf("an edge into the old Save survived the fallback (%d)", n)
	}
}

func TestReplaceFileInPlaceNewFileInserts(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := inplaceFixture(t)
	syms := []model.Symbol{inplaceSym(-1, model.KindFunction, "New", 1, 2, 0)}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, runID, &model.File{Path: "c.go", Language: "go", ContentHash: "c1"}, syms, nil,
		WithStableIdentity(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if syms[0].ID <= 0 || rep.Fallback || rep.Added != 1 {
		t.Errorf("new file: id %d report %+v; want a positive id, Added 1, no fallback", syms[0].ID, rep)
	}
}

// TestEveryFileChildTableIsClassified: the in-place path keeps the files row,
// so no cascade clears the rows other tables hold for it. Every table with a
// foreign key to files must be cleared by replaceInPlace or be named here with
// the reason it need not be. A new table that is neither fails this test.
func TestEveryFileChildTableIsClassified(t *testing.T) {
	r, _ := newTestRegistry(t)
	handled := map[string]string{
		"symbols":           "matched rows updated, the rest deleted",
		"files_fts_map":     "deleted with its files_fts rows",
		"file_blobs":        "deleted with its files_fts rows",
		"compiler_coverage": "deleted: the compiler judged the old text",
		"file_edges":        "rollup, rebuilt from file_rollup_dirty",
		"file_symbols":      "rollup, rebuilt from file_rollup_dirty",
		"dep_file_out":      "rollup, rebuilt from file_rollup_dirty",
		"edges":             "evidenced by the file: deleted by replaceInPlace unless kept, by evidence_file_id",
	}
	for _, t := range perFileTables {
		handled[t] = "deleted by replaceInPlace"
	}
	rows, err := r.db.QueryContext(context.Background(), `
		SELECT DISTINCT m.name FROM sqlite_master m, pragma_foreign_key_list(m.name) k
		 WHERE m.type = 'table' AND k."table" = 'files'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if _, ok := handled[name]; !ok {
			t.Errorf("table %s references files and replaceInPlace does not clear it: add it to perFileTables or to this list with a reason", name)
		}
	}
}

func TestReplaceFileInPlaceKeepsNoGoCompilerEdgeBetweenEdits(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	oldText := "package p\n\nfunc F() {\n\tG()\n\tH()\n}\n\nfunc G() {}\n\nfunc H() {}\n"
	syms := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 3, 6, 0),
		inplaceSym(-2, model.KindFunction, "G", 8, 8, 0),
		inplaceSym(-3, model.KindFunction, "H", 10, 10, 0),
	}
	exact := func(dst int64, line int) model.Edge {
		return model.Edge{SrcID: -1, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: line}},
				Source: model.SourceCompiler, Detail: "go/types"}}
	}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms,
		[]model.Edge{exact(-2, 4), exact(-3, 5)}, WithContent(oldText)); err != nil {
		t.Fatal(err)
	}
	// A comment above F: every line moves down one; the G() line is unchanged
	// text, the H() line is edited.
	newText := "package p\n\n// F calls.\nfunc F() {\n\tG()\n\tH(1)\n}\n\nfunc G() {}\n\nfunc H() {}\n"
	cur := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 4, 7, 0),
		inplaceSym(-2, model.KindFunction, "G", 9, 9, 0),
		inplaceSym(-3, model.KindFunction, "H", 11, 11, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, cur, nil,
		WithContent(newText), WithStableIdentity(), WithKeptGoCompilerEdges(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	// The call lines sit between two edits (the comment added above F and
	// the H() line), so the prefix/suffix map keeps neither.
	if len(rep.KeptCompilerEdges) != 0 {
		t.Fatalf("kept %v; the call lines sit between two edits and must not be kept", rep.KeptCompilerEdges)
	}
}

func TestReplaceFileInPlaceKeepsGoCompilerEdgesInTheSuffix(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, _ := r.BeginRun(ctx, "auto", "rev")
	oldText := "package p\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n"
	syms := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 3, 5, 0),
		inplaceSym(-2, model.KindFunction, "G", 7, 7, 0),
	}
	edge := model.Edge{SrcID: -1, DstID: -2, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
		Evidence: model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 4}},
			Source: model.SourceCompiler, Detail: "go/types"}}
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "1"}, syms,
		[]model.Edge{edge}, WithContent(oldText)); err != nil {
		t.Fatal(err)
	}
	// Only the package clause changes, so everything after line 1 is suffix,
	// shifted by one (a blank line was added).
	newText := "package p // edited\n\n\nfunc F() {\n\tG()\n}\n\nfunc G() {}\n"
	cur := []model.Symbol{
		inplaceSym(-1, model.KindFunction, "F", 4, 6, 0),
		inplaceSym(-2, model.KindFunction, "G", 8, 8, 0),
	}
	var rep ReplaceReport
	if err := r.ReplaceFile(ctx, run.ID, &model.File{Path: "a.go", Language: "go", ContentHash: "2"}, cur, nil,
		WithContent(newText), WithStableIdentity(), WithKeptGoCompilerEdges(), WithReport(&rep)); err != nil {
		t.Fatal(err)
	}
	if len(rep.KeptCompilerEdges) != 1 {
		t.Fatalf("kept %v, want the one call edge", rep.KeptCompilerEdges)
	}
	var line int
	var prior string
	if err := r.db.QueryRowContext(ctx, `SELECT evidence_line, prior_confidence FROM edges_v WHERE id = ?`,
		rep.KeptCompilerEdges[0]).Scan(&line, &prior); err != nil {
		t.Fatal(err)
	}
	if line != 5 || prior != "" {
		t.Errorf("kept edge at line %d prior %q, want line 5 and no prior", line, prior)
	}
}
