package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestProtectedRetractionKeepsWhatThePassCouldNotJudge: an edge the pass did
// not write again is retracted unless protect says the pass could not judge it,
// in which case it stands, lowered to high, with the reason in its detail;
// once the pass proves it again the reason goes, and once the pass can judge it
// and does not prove it, it goes like any stale edge.
func TestProtectedRetractionKeepsWhatThePassCouldNotJudge(t *testing.T) {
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
	for _, path := range []string{"p.go", "q.go"} {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path, ParseStatus: "ok"})
		if err != nil {
			t.Fatal(err)
		}
		for i, name := range []string{"X", "Y"} {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: path + "." + name,
				Range:      model.Range{Start: model.Position{Line: 1 + 4*i}, End: model.Position{Line: 2 + 4*i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			ids[path+name] = id
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	const detail = "go/types (built in)"
	edge := func(src, dst, file string) model.Edge {
		return model.Edge{SrcID: ids[src], DstID: ids[dst], Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceCompiler, Detail: detail}}
	}
	// q.go's X calls p.go's Y (into a package that stops parsing); q.go's Y
	// calls q.go's X (in a file the pass can judge).
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{edge("q.goX", "p.goY", "q.go"), edge("q.goY", "q.goX", "q.go")}); err != nil {
		t.Fatal(err)
	}
	protect := func(evidence, dst string) (string, bool) {
		if dst == "p.go" {
			return "p", true
		}
		return "", false
	}
	detailOf := func(src, dst string) (string, bool) {
		var d string
		err := db.DB.QueryRowContext(ctx, `SELECT COALESCE(detail,'') FROM edges_v WHERE index_run_id = ? AND src_id = ? AND dst_id = ?`,
			run.ID, ids[src], ids[dst]).Scan(&d)
		return d, err == nil
	}

	st, err := r.RetractStaleProtected(ctx, run.ID, detail, map[EdgeKey]struct{}{}, nil, nil, protect)
	if err != nil {
		t.Fatal(err)
	}
	if st.Carried != 1 || st.Deleted != 1 {
		t.Fatalf("stats = %+v, want one edge carried and one deleted", st)
	}
	d, ok := detailOf("q.goX", "p.goY")
	if !ok || d != CarriedDetail(detail, "p") {
		t.Fatalf("the protected edge is %q (present %v), want it to stand with %q", d, ok, CarriedDetail(detail, "p"))
	}
	if reason, ok := StaleReason(d); !ok || !strings.Contains(reason, "package p") {
		t.Fatalf("StaleReason(%q) = %q, %v; want it to name package p", d, reason, ok)
	}
	if _, ok := detailOf("q.goY", "q.goX"); ok {
		t.Fatal("the edge the pass could judge and did not prove was not retracted")
	}
	var tier string
	if err := db.DB.QueryRowContext(ctx, `SELECT confidence || '/' || source FROM edges_v WHERE index_run_id = ? AND src_id = ?`,
		run.ID, ids["q.goX"]).Scan(&tier); err != nil || tier != "high/compiler" {
		t.Fatalf("the carried edge's tier is %q (%v), want high/compiler: a proof no compiler could re-check is not exact", tier, err)
	}

	// A second pass over the same state notes nothing new.
	if st, err = r.RetractStaleProtected(ctx, run.ID, detail, map[EdgeKey]struct{}{}, nil, nil, protect); err != nil || st.Carried != 0 {
		t.Fatalf("second pass: %+v, %v; want nothing re-noted", st, err)
	}

	// The package parses again and the pass proves the edge, writing it as a
	// pass does (UpgradeEdges, then the retraction): the note goes and the
	// edge is exact again, with no prior claim invented for it.
	keep := map[EdgeKey]struct{}{{Src: ids["q.goX"], Dst: ids["p.goY"], Kind: string(model.EdgeCalls), File: "q.go", Line: 2}: {}}
	if _, err := r.UpgradeEdges(ctx, run.ID, []model.Edge{edge("q.goX", "p.goY", "q.go")}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.RetractStaleProtected(ctx, run.ID, detail, keep, nil, nil, nil); err != nil {
		t.Fatalf("proved again: %v", err)
	}
	if d, _ := detailOf("q.goX", "p.goY"); d != detail {
		t.Fatalf("detail after the proof is %q, want %q", d, detail)
	}
	if err := db.DB.QueryRowContext(ctx, `SELECT confidence || '/' || source || ' prior=' || prior_confidence || '/' || prior_source FROM edges_v WHERE index_run_id = ? AND src_id = ?`,
		run.ID, ids["q.goX"]).Scan(&tier); err != nil || tier != "exact/compiler prior=/" {
		t.Fatalf("after the proof the edge is %q (%v), want exact/compiler with no prior", tier, err)
	}

	// A pass that keeps the edge without writing it stronger clears the note
	// and leaves the tier it found.
	if _, err := r.RetractStaleProtected(ctx, run.ID, detail, map[EdgeKey]struct{}{}, nil, nil, protect); err != nil {
		t.Fatal(err)
	}
	if st, err = r.RetractStaleProtected(ctx, run.ID, detail, keep, nil, nil, nil); err != nil || st.Cleared != 1 {
		t.Fatalf("kept unwritten: %+v, %v; want the note cleared", st, err)
	}
	if d, _ := detailOf("q.goX", "p.goY"); d != detail {
		t.Fatalf("detail after the note is cleared is %q, want %q", d, detail)
	}

	// Carried again, then the package parses and the pass does not prove it.
	if _, err := r.RetractStaleProtected(ctx, run.ID, detail, map[EdgeKey]struct{}{}, nil, nil, protect); err != nil {
		t.Fatal(err)
	}
	if st, err = r.RetractStaleProtected(ctx, run.ID, detail, map[EdgeKey]struct{}{}, nil, nil, nil); err != nil || st.Deleted != 1 {
		t.Fatalf("judged and disagreed: %+v, %v; want the carried edge dropped", st, err)
	}
	if _, ok := detailOf("q.goX", "p.goY"); ok {
		t.Fatal("a carried edge the real check disagrees with survived")
	}
}
