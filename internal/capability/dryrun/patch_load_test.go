package dryrun

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// countingSource counts the reads a dry run makes and the symbols they return.
type countingSource struct {
	*registry.Registry
	defs, byIDs, content int
	defSymbols           int
}

func (c *countingSource) DefinitionsInFiles(ctx context.Context, runID int64, paths []string) (map[string]*registry.FileDefinitions, error) {
	c.defs++
	m, err := c.Registry.DefinitionsInFiles(ctx, runID, paths)
	for _, fd := range m {
		c.defSymbols += len(fd.Symbols)
	}
	return m, err
}

func (c *countingSource) SymbolsByIDs(ctx context.Context, runID int64, ids []int64) (map[int64]registry.SymbolHit, error) {
	c.byIDs++
	return c.Registry.SymbolsByIDs(ctx, runID, ids)
}

func (c *countingSource) FileContent(ctx context.Context, runID int64, path string) (string, error) {
	c.content++
	return c.Registry.FileContent(ctx, runID, path)
}

func TestDryRunLoadsOnlyPatchedFile(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	rng := model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}}
	add := func(path, name, sig string) int64 {
		fid, err := w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path})
		if err != nil {
			t.Fatal(err)
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Name: name, FQN: "pkg." + name, Kind: model.KindFunction,
			Signature: sig, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, Range: rng})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	target := add("pkg/service.go", "ProcessItem", "func ProcessItem(id string) error")
	for i := 0; i < 30; i++ { // unrelated files the dry run must not read
		add(fmt.Sprintf("pkg/other%d.go", i), fmt.Sprintf("Other%d", i), "func f()")
	}
	for i := 0; i < 3; i++ {
		c := add(fmt.Sprintf("pkg/caller%d.go", i), fmt.Sprintf("Caller%d", i), "func c()")
		if _, err := w.AddEdge(ctx, &model.Edge{SrcID: c, DstID: target, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "x.go", Source: model.SourceSourceCode}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	src := &countingSource{Registry: reg}
	g := graph.New(db)
	const patched = "package pkg\n\nimport \"context\"\n\nfunc ProcessItem(id string, ctx context.Context) error {\n\treturn nil\n}\n"
	rep, err := analyzePatch(ctx, src, g, run.ID, "pkg/service.go", patched)
	if err != nil {
		t.Fatal(err)
	}
	if src.defs != 1 || src.defSymbols != 1 {
		t.Fatalf("definitions reads = %d returning %d symbols, want 1 returning 1", src.defs, src.defSymbols)
	}
	if src.byIDs != 1 {
		t.Fatalf("caller resolution used %d reads, want 1 batched read", src.byIDs)
	}

	// TestDryRunResultsUnchanged: the batched path reports what the
	// per-caller path did.
	if rep.Safe || rep.BrokenCount != 3 || rep.ChangedCount != 1 {
		t.Fatalf("report = safe %v broken %d changed %d, want unsafe, 3, 1", rep.Safe, rep.BrokenCount, rep.ChangedCount)
	}
	for i, c := range rep.BrokenCallers {
		if want := fmt.Sprintf("Caller%d", i); c.CallerName != want || c.CallerPath != fmt.Sprintf("pkg/caller%d.go", i) ||
			c.CallerLine != 3 || c.TargetFQN != "pkg.ProcessItem" {
			t.Fatalf("caller %d = %+v", i, c)
		}
	}
}

func TestDryRunResultsUnchanged(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	rng := model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}}
	fileIDs := map[string]int64{}
	add := func(path, name string, kind model.EntityKind, sig string) int64 {
		fid, ok := fileIDs[path]
		if !ok {
			fid, err = w.AddFile(ctx, &model.File{Path: path, Language: "go", ContentHash: "h" + path})
			if err != nil {
				t.Fatal(err)
			}
			fileIDs[path] = fid
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Name: name, FQN: "pkg." + name, Kind: kind,
			Signature: sig, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode, Range: rng})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	edge := func(src, dst int64) {
		if _, err := w.AddEdge(ctx, &model.Edge{SrcID: src, DstID: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "x.go", Source: model.SourceSourceCode}}); err != nil {
			t.Fatal(err)
		}
	}
	changed := add("pkg/service.go", "ProcessItem", model.KindFunction, "func ProcessItem(id string) error")
	deleted := add("pkg/service.go", "Gone", model.KindFunction, "func Gone()")
	both := add("pkg/both.go", "Both", model.KindFunction, "func Both()")
	only := add("pkg/only.go", "Only", model.KindFunction, "func Only()")
	fileCaller := add("pkg/top.go", "top.go", model.KindFile, "")
	edge(both, changed)
	edge(both, deleted) // same caller across two changed symbols: two entries
	edge(both, changed) // duplicate edge: reported once
	edge(only, changed)
	edge(fileCaller, changed) // synthetic file caller: never reported
	edge(fileCaller, deleted)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}

	const patched = "package pkg\n\nimport \"context\"\n\nfunc ProcessItem(id string, ctx context.Context) error {\n\treturn nil\n}\n"
	src := &countingSource{Registry: reg}
	rep, err := analyzePatch(ctx, src, graph.New(db), run.ID, "pkg/service.go", patched)
	if err != nil {
		t.Fatal(err)
	}
	// Changed and deleted symbols share one batched caller read.
	if src.defs != 1 || src.defSymbols != 2 || src.byIDs != 1 {
		t.Fatalf("reads: defs %d (%d symbols) byIDs %d, want 1 (2 symbols) and 1", src.defs, src.defSymbols, src.byIDs)
	}
	got := map[string]bool{}
	for _, c := range rep.BrokenCallers {
		if c.CallerName == "top.go" {
			t.Fatalf("file-level caller reported: %+v", c)
		}
		key := fmt.Sprintf("%s|%s|%d|%s", c.CallerName, c.CallerPath, c.CallerLine, c.TargetFQN)
		if got[key] {
			t.Fatalf("duplicate caller %s", key)
		}
		got[key] = true
	}
	want := []string{
		"Both|pkg/both.go|3|pkg.ProcessItem",
		"Both|pkg/both.go|3|pkg.Gone",
		"Only|pkg/only.go|3|pkg.ProcessItem",
	}
	if rep.Safe || rep.BrokenCount != len(want) || len(got) != len(want) {
		t.Fatalf("report = safe %v broken %d callers %v, want unsafe and %v", rep.Safe, rep.BrokenCount, got, want)
	}
	for _, k := range want {
		if !got[k] {
			t.Fatalf("missing caller %s in %v", k, got)
		}
	}
	deletedSeen := false
	for _, d := range rep.SymbolDiffs {
		if d.Name == "Gone" && d.Change == ChangeSymbolDeleted {
			deletedSeen = true
		}
	}
	if !deletedSeen {
		t.Fatalf("deleted symbol not reported: %+v", rep.SymbolDiffs)
	}
}
