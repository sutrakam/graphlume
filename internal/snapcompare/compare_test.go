package snapcompare

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/diffgraph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// buildIndex writes one committed index holding the named functions of
// pkg/api.go and the calls between them (indexes into names), and returns its
// path.
func buildIndex(t *testing.T, names []string, calls [][2]int) string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	defer func() { _ = w.Close() }()
	fileID, err := w.AddFile(ctx, &model.File{Path: "pkg/api.go", Language: "go", ContentHash: "h", SizeBytes: 100, ParseStatus: "ok"})
	if err != nil {
		t.Fatalf("add file: %v", err)
	}
	ids := make([]int64, len(names))
	for i, n := range names {
		line := 10 + 10*i
		ids[i], err = w.AddSymbol(ctx, &model.Symbol{
			Kind: model.KindFunction, Name: n, FQN: "pkg/api.go:" + n, FileID: fileID,
			Range:    model.Range{Start: model.Position{Line: line, Col: 1}, End: model.Position{Line: line + 4, Col: 1}},
			Exported: true, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode,
		})
		if err != nil {
			t.Fatalf("add symbol %s: %v", n, err)
		}
	}
	for _, c := range calls {
		if _, err := w.AddEdge(ctx, &model.Edge{
			SrcID: ids[c[0]], DstID: ids[c[1]], Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: "pkg/api.go", Range: model.Range{Start: model.Position{Line: 12, Col: 3}}, Source: model.SourceCompiler},
		}); err != nil {
			t.Fatalf("add edge: %v", err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatalf("commit run: %v", err)
	}
	return path
}

func TestCompareGraphsAddedRemoved(t *testing.T) {
	// base: a -> b, a -> c        head: a -> b, a -> d  (c removed, d added)
	snaps := map[string]string{
		"aaaaaaa": buildIndex(t, []string{"a", "b", "c"}, [][2]int{{0, 1}, {0, 2}}),
		"bbbbbbb": buildIndex(t, []string{"a", "b", "d"}, [][2]int{{0, 1}, {0, 2}}),
	}
	find := func(c string) (string, error) {
		if p, ok := snaps[c]; ok {
			return p, nil
		}
		return "", fmt.Errorf("no snapshot %s", c)
	}

	rep, err := Commits(context.Background(), find, "aaaaaaa", "bbbbbbb")
	if err != nil {
		t.Fatalf("compare: %v", err)
	}
	var added, removed []string
	for _, c := range rep.Symbols {
		switch c.Change {
		case diffgraph.SymbolAdded:
			added = append(added, c.Key.FQN)
		case diffgraph.SymbolRemoved:
			removed = append(removed, c.Key.FQN)
		}
	}
	if len(added) != 1 || added[0] != "pkg/api.go:d" || len(removed) != 1 || removed[0] != "pkg/api.go:c" {
		t.Fatalf("symbols added=%v removed=%v, want d added and c removed", added, removed)
	}
	var edgeAdded, edgeRemoved int
	for _, e := range rep.Edges {
		switch e.Change {
		case diffgraph.EdgeAdded:
			edgeAdded++
		case diffgraph.EdgeRemoved:
			edgeRemoved++
		}
	}
	if edgeAdded != 1 || edgeRemoved != 1 {
		t.Fatalf("edges added=%d removed=%d, want 1 and 1: %+v", edgeAdded, edgeRemoved, rep.Edges)
	}

	if _, err := Commits(context.Background(), find, "aaaaaaa", "ccccccc"); err == nil {
		t.Fatal("a commit with no snapshot must fail, not compare against nothing")
	}
}
