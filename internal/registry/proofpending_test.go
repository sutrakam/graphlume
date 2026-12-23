package registry

import (
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// TestLowerEditedLowersOnlyWhatTheEditTouched: exact edges into or out of an
// edited file are lowered to high with the reason naming the file; an edge
// between unchanged files, a heuristic edge and an edge of the skipped
// producer stay as they are; a later proof raises the lowered edge back to
// exact with its plain detail and no invented prior claim.
func TestLowerEditedLowersOnlyWhatTheEditTouched(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, path := range []string{"a.go", "b.go", "c.go", "d.go"} {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: strings.ToUpper(path[:1]), FQN: path,
			Range: model.Range{Start: model.Position{Line: 1}, End: model.Position{Line: 3}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		ids[path] = id
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	edge := func(src, dst string, c model.Confidence, source model.SourceType, detail string) model.Edge {
		return model.Edge{SrcID: ids[src], DstID: ids[dst], Kind: model.EdgeCalls, Confidence: c,
			Evidence: model.Evidence{FilePath: src, Range: model.Range{Start: model.Position{Line: 2}}, Source: source, Detail: detail}}
	}
	const scip = "scip: test 1"
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{
		edge("a.go", "b.go", model.ConfidenceExact, model.SourceCompiler, GoTypesDetail), // into the edited file
		edge("b.go", "c.go", model.ConfidenceExact, model.SourceCompiler, scip),          // out of it
		edge("c.go", "d.go", model.ConfidenceExact, model.SourceCompiler, GoTypesDetail), // unchanged files
		edge("d.go", "b.go", model.ConfidenceHigh, model.SourceSourceCode, "by name"),    // heuristic
	}); err != nil {
		t.Fatal(err)
	}
	state := func(src string) string {
		t.Helper()
		var s string
		if err := db.DB.QueryRowContext(ctx, `
			SELECT confidence || '|' || source || '|' || COALESCE(detail, '') || '|prior=' || prior_confidence || '/' || prior_source
			  FROM edges_v WHERE index_run_id = ? AND src_id = ?`, run.ID, ids[src]).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// The Go type check settled its own edges: only the SCIP edge out of b.go.
	if n, err := r.LowerEdited(ctx, run.ID, []string{"b.go"}, GoTypesDetail); err != nil || n != 1 {
		t.Fatalf("LowerEdited skipping go/types = %d, %v; want 1", n, err)
	}
	if got, want := state("b.go"), "high|compiler|"+EditedDetail(scip, "b.go")+"|prior=/"; got != want {
		t.Fatalf("edge out of b.go = %q, want %q", got, want)
	}
	if got := state("a.go"); !strings.HasPrefix(got, "exact|") {
		t.Fatalf("the go/types edge was lowered though its producer was skipped: %q", got)
	}
	// No producer skipped: the edge into b.go too, named by its target's file.
	if n, err := r.LowerEdited(ctx, run.ID, []string{"b.go"}, ""); err != nil || n != 1 {
		t.Fatalf("LowerEdited = %d, %v; want 1", n, err)
	}
	if got, want := state("a.go"), "high|compiler|"+EditedDetail(GoTypesDetail, "b.go")+"|prior=/"; got != want {
		t.Fatalf("edge into b.go = %q, want %q", got, want)
	}
	if got := state("c.go"); !strings.HasPrefix(got, "exact|compiler|"+GoTypesDetail+"|") {
		t.Fatalf("an edge between unchanged files changed: %q", got)
	}
	if got := state("d.go"); !strings.HasPrefix(got, "high|source_code|by name|") {
		t.Fatalf("a heuristic edge changed: %q", got)
	}
	if n, err := r.ProofPending(ctx, run.ID); err != nil || n != 2 {
		t.Fatalf("ProofPending = %d, %v; want 2", n, err)
	}
	if n, reason, err := r.ProofPendingOf(ctx, run.ID, ids["b.go"]); err != nil || n != 2 || !strings.HasPrefix(reason, "compiler proof predates the edit to b.go") {
		t.Fatalf("ProofPendingOf(b) = %d %q %v", n, reason, err)
	}
	if _, _, exact, err := r.GoTypesCoverage(ctx, run.ID, GoTypesDetail); err != nil || exact != 1 {
		t.Fatalf("GoTypesCoverage counts %d exact go/types edges (%v), want 1: the lowered one is not exact", exact, err)
	}

	// A compiler pass proves the call into b.go again.
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{edge("a.go", "b.go", model.ConfidenceExact, model.SourceCompiler, GoTypesDetail)}); err != nil {
		t.Fatal(err)
	}
	if got, want := state("a.go"), "exact|compiler|"+GoTypesDetail+"|prior=/"; got != want {
		t.Fatalf("after the proof the edge is %q, want %q", got, want)
	}
	if n, _ := r.ProofPending(ctx, run.ID); n != 1 {
		t.Fatalf("ProofPending after one proof = %d, want 1", n)
	}
}

// TestLowerMarkedKeepsNoNotedEdgeExact: an edge written at exact with the
// note (as CarryGoProof writes through UpgradeEdges) is lowered.
func TestLowerMarkedKeepsNoNotedEdgeExact(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := w.AddFile(ctx, &model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok"})
	var syms []int64
	for i, n := range []string{"A", "B"} {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: n, FQN: n,
			Range: model.Range{Start: model.Position{Line: 1 + 3*i}, End: model.Position{Line: 2 + 3*i}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		syms = append(syms, id)
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{{SrcID: syms[0], DstID: syms[1], Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
		Evidence: model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceCompiler,
			Detail: CarriedDetail(GoTypesDetail, ".")}}}); err != nil {
		t.Fatal(err)
	}
	if n, err := r.LowerMarked(ctx, run.ID); err != nil || n != 1 {
		t.Fatalf("LowerMarked = %d, %v; want 1", n, err)
	}
	var c string
	if err := db.DB.QueryRowContext(ctx, `SELECT confidence FROM edges WHERE index_run_id = ?`, run.ID).Scan(&c); err != nil || c != "high" {
		t.Fatalf("the noted edge is %q (%v), want high", c, err)
	}
}

// TestCarriedDetailMatchesMigration0052: the note the migration writes on an
// old index's carried proof is the one CarriedDetail writes, so the readers
// that find edges by it (retraction, status, ProofPending) see those rows.
func TestCarriedDetailMatchesMigration0052(t *testing.T) {
	body, err := fs.ReadFile(store.EmbeddedMigrations(), "0052_proof_predates_edit.sql")
	if err != nil {
		t.Fatal(err)
	}
	const pkg = "\x00PKG\x00"
	before, after, ok := strings.Cut(CarriedDetail("", pkg), pkg)
	if !ok {
		t.Fatal("CarriedDetail does not contain the package")
	}
	for _, part := range []string{before, after} {
		if !strings.Contains(string(body), "'"+part+"'") {
			t.Errorf("0052 does not write %q, which CarriedDetail does", part)
		}
	}
}
