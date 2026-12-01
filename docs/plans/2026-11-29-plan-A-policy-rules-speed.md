# A. Policy rules under 100 ms — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every whole-graph policy rule (`max_out_degree`, `forbid_edge`, `acyclic_packages`, `no_new_cycles`) runs in under 100 ms on a 100k-symbol index stored on disk, with every violation unchanged.

**Architecture:** The dependency graph is read with integers for every edge (ids, file ids, start lines, kind, confidence) and file paths once per run; symbol names are read in one batched query only for the edges a rule reports. `depGraph` gains name lookup methods; `maxOutDegree` and `forbidEdges` ask for names only for what they report. A synthetic on-disk index becomes the gate; the in-memory benchmark keeps running and is reported, not gated.

**Tech Stack:** Go 1.26, `modernc.org/sqlite` (pure Go), `database/sql`. Design: `docs/plans/2026-11-29-perf-coverage-release-design.md` §A.

**Rules:** no `t.Skip`, retries, longer timeouts, `//nolint`, weakened assertions or relaxed budgets; a budget not met is recorded as a measured limitation. Commit with `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`, no AI attribution. Never push.

**Baseline (2026-11-29, Apple M4 Pro, arm64):** `BenchmarkPolicyRules100kSymbols` (in memory, ~500k edges): 1.29–1.39 s/op and ~540 MB/op for every rule. Profile: `registry.DependencyEdges` allocates 1.43 GB of 2.0 GB; 63% of CPU in SQLite's allocator mapping memory for the in-memory database. The same join on a real on-disk index of 100k edges takes 0.15 s including process start.

---

## File map

| File | Responsibility |
|---|---|
| `internal/registry/depedges.go` (modify) | `DependencyEdgeRefs` (integer read), `FilePaths`, `SymbolNames`; `DependencyEdges` removed once unused |
| `internal/registry/depedges_test.go` (create) | the three new reads against a small store |
| `internal/policy/check/rules.go` (modify) | `depEdge` without per-edge names; `depGraph` name lookup; `loadDepGraphJoined` on the new reads; `forbidEdges` returns an error |
| `internal/policy/check/fanout.go` (modify) | `maxOutDegree` asks for names of reported definitions only; returns an error |
| `internal/policy/check/check.go` (modify, lines ~200–220) | handle the new error returns |
| `internal/policy/check/depgraph_test.go` (modify) | parity test reads names through the lookup |
| `internal/capability/captest/synthetic.go` (modify) | `SyntheticSpec.Path`: build the fixture on disk |
| `internal/policy/check/rules_index_bench_test.go` (modify) | an on-disk variant of the benchmark |

---

### Task 1: The integer read, file paths and batched names in the registry

**Files:**
- Modify: `internal/registry/depedges.go`
- Create: `internal/registry/depedges_test.go`

- [ ] **Step 1: Write the failing test**

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The integer read returns every dependency edge with its ends' files and the
// source's line; paths and names come from their own reads.
func TestDependencyEdgeRefsAndTheirNames(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fa, _ := w.AddFile(ctx, &model.File{Path: "a/x.go", Language: "go", ContentHash: "a"})
	fb, _ := w.AddFile(ctx, &model.File{Path: "b/y.go", Language: "go", ContentHash: "b"})
	sym := func(fid int64, name string, line int) int64 {
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := sym(fa, "A", 4), sym(fb, "B", 9)
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddResolvedEdges(ctx, run.ID, []model.Edge{
		{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "a/x.go", Range: model.Range{Start: model.Position{Line: 5}}, Source: model.SourceSourceCode}},
		{SrcID: b, DstID: a, Kind: model.EdgeReads, Confidence: model.ConfidenceHigh},
	}); err != nil {
		t.Fatal(err)
	}

	refs, err := reg.DependencyEdgeRefs(ctx, run.ID, []string{"CALLS"})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 {
		t.Fatalf("refs: %+v", refs)
	}
	r := refs[0]
	if r.SrcID != a || r.DstID != b || r.Kind != model.EdgeCalls || r.SrcFileID != fa || r.DstFileID != fb ||
		r.SrcLine != 4 || r.SrcTopLevel || r.EvidenceFile != "a/x.go" || r.EvidenceLine != 5 {
		t.Errorf("ref: %+v", r)
	}
	paths, err := reg.FilePaths(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if paths[fa] != "a/x.go" || paths[fb] != "b/y.go" {
		t.Errorf("paths: %v", paths)
	}
	names, err := reg.SymbolNames(ctx, []int64{a, b, a})
	if err != nil {
		t.Fatal(err)
	}
	if names[a] != "A" || names[b] != "B" || len(names) != 2 {
		t.Errorf("names: %v", names)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test -count=1 -run TestDependencyEdgeRefsAndTheirNames ./internal/registry/`
Expected: FAIL to compile: `reg.DependencyEdgeRefs undefined`.

- [ ] **Step 3: Implement the three reads.** Append to `internal/registry/depedges.go`:

```go
// DependencyEdgeRef is a dependency edge as a whole-graph rule reads it for
// every edge: integers for its ends and their files, the source's start line,
// and where the edge is written. Names are read only for the edges a rule
// reports (SymbolNames), paths once per run (FilePaths): decoding two names
// and two paths for each of hundreds of thousands of edges was most of a
// policy check's cost.
type DependencyEdgeRef struct {
	SrcID, DstID         int64
	Kind                 model.EdgeKind
	Confidence           model.Confidence
	EvidenceFile         string
	EvidenceLine         int
	SrcTopLevel          bool
	SrcFileID, DstFileID int64
	SrcLine              int
}

// DependencyEdgeRefs returns the run's edges of the given kinds with their
// ends' files, in one query joined only to symbols. Kind, confidence and
// evidence file repeat across edges, so each distinct value is kept once.
func (r *Registry) DependencyEdgeRefs(ctx context.Context, runID int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(kinds)+1)
	args = append(args, runID)
	for _, k := range kinds {
		args = append(args, k)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
		       ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
		  FROM edges e
		  JOIN symbols ss ON ss.id = e.src_id
		  JOIN symbols ds ON ds.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edge refs: %w", err)
	}
	defer rows.Close()
	interned := map[string]string{}
	intern := func(b []byte) string {
		if s, ok := interned[string(b)]; ok {
			return s
		}
		s := string(b)
		interned[s] = s
		return s
	}
	var out []DependencyEdgeRef
	var kind, conf, evidence sql.RawBytes
	for rows.Next() {
		var d DependencyEdgeRef
		if err := rows.Scan(&d.SrcID, &d.DstID, &kind, &conf, &evidence, &d.EvidenceLine,
			&d.SrcTopLevel, &d.SrcFileID, &d.SrcLine, &d.DstFileID); err != nil {
			return nil, fmt.Errorf("registry: dependency edge refs: scan: %w", err)
		}
		d.Kind, d.Confidence, d.EvidenceFile = model.EdgeKind(intern(kind)), model.Confidence(intern(conf)), intern(evidence)
		out = append(out, d)
	}
	return out, rows.Err()
}

// FilePaths maps each of the run's file ids to its path.
func (r *Registry) FilePaths(ctx context.Context, runID int64) (map[int64]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, path FROM files WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: file paths: %w", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, fmt.Errorf("registry: file paths: scan: %w", err)
		}
		out[id] = p
	}
	return out, rows.Err()
}

// SymbolNames returns the names of the given symbols, read in batches; a
// repeated id is read once.
func (r *Registry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	seen := make(map[int64]bool, len(ids))
	uniq := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	const batch = 500
	for start := 0; start < len(uniq); start += batch {
		part := uniq[start:min(start+batch, len(uniq))]
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := r.db.QueryContext(ctx, `SELECT id, name FROM symbols WHERE id IN (`+
			strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("registry: symbol names: %w", err)
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: symbol names: scan: %w", err)
			}
			out[id] = name
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("registry: symbol names: %w", err)
		}
	}
	return out, nil
}
```

Add `"database/sql"` to the file's imports.

- [ ] **Step 4: Run the test to verify it passes**

Run: `go test -count=1 -run TestDependencyEdgeRefsAndTheirNames ./internal/registry/`
Expected: `ok`. If `AddResolvedEdges` refuses the `READS` edge without evidence, give it the same `Evidence` as the `CALLS` edge; the test still checks that only `CALLS` comes back.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/depedges.go internal/registry/depedges_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "registry: read dependency edges as integers, with paths and names on their own"
```

---

### Task 2: Build the fixture on disk

**Files:**
- Modify: `internal/capability/captest/synthetic.go` (`SyntheticSpec`, `BuildSynthetic` ~line 124)
- Modify: `internal/policy/check/rules_index_bench_test.go`

- [ ] **Step 1: Add the field.** In `SyntheticSpec`, after `Refs Refs`, add:

```go
	// Path, when set, builds the index in that SQLite file instead of in
	// memory: what a real index is, so a benchmark gated on time measures
	// what users run. The caller owns the file (t.TempDir()).
	Path string
```

- [ ] **Step 2: Open the store by path.** In `BuildSynthetic`, replace

```go
	db, err := store.OpenMemory(ctx)
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
```

with

```go
	var db *store.DB
	var err error
	if spec.Path == "" {
		db, err = store.OpenMemory(ctx)
	} else {
		db, err = store.Open(ctx, store.Options{Path: spec.Path})
		if err == nil {
			if _, err = store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
				_ = db.Close()
			}
		}
	}
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
```

- [ ] **Step 3: Add the on-disk benchmark.** In `internal/policy/check/rules_index_bench_test.go`, below `syntheticRegistry`, add:

```go
var (
	diskOnce  sync.Once
	diskReg   *registry.Registry
	diskRunID int64
	diskDir   string
)

// syntheticDiskRegistry is the same 100k-symbol index written to a file, as
// every real index is. Its directory outlives the benchmark that built it
// (shared through sync.Once) and is removed with the test binary's temp root.
func syntheticDiskRegistry(b *testing.B) (*registry.Registry, int64) {
	b.Helper()
	diskOnce.Do(func() {
		dir, err := os.MkdirTemp("", "graphlume-policy-bench-")
		if err != nil {
			b.Fatal(err)
		}
		diskDir = dir
		spec := captest.DefaultSyntheticSpec()
		spec.Path = filepath.Join(dir, "index.db")
		deps, runID, _ := captest.BuildSynthetic(b, spec)
		reg, ok := deps.Registry.(*registry.Registry)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real registry")
		}
		diskReg, diskRunID = reg, runID
	})
	if diskReg == nil {
		b.Fatal("the on-disk synthetic fixture failed to build in an earlier benchmark")
	}
	return diskReg, diskRunID
}
```

Then make the existing `BenchmarkPolicyRules100kSymbols` body a helper `benchPolicyRules(b *testing.B, reg *registry.Registry, runID int64)` (move everything after `reg, runID := syntheticRegistry(b)` into it unchanged), and define:

```go
func BenchmarkPolicyRules100kSymbols(b *testing.B) {
	reg, runID := syntheticRegistry(b)
	benchPolicyRules(b, reg, runID)
}

// BenchmarkPolicyRules100kSymbolsOnDisk is the gate: each rule under 100 ms.
func BenchmarkPolicyRules100kSymbolsOnDisk(b *testing.B) {
	reg, runID := syntheticDiskRegistry(b)
	benchPolicyRules(b, reg, runID)
}
```

Add `"os"` and `"path/filepath"` to the imports.

- [ ] **Step 4: Record the on-disk baseline before changing the load**

Run:

```bash
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkPolicyRules100kSymbolsOnDisk' -benchtime 5x -benchmem ./internal/policy/check/ | grep '^Benchmark'
```

Expected: five lines (`no_new_cycles`, `max_out_degree`, `forbid_edge`, `acyclic_packages`, `all`). Write the ns/op and B/op down; they are the "before" for Task 5.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/captest/synthetic.go internal/policy/check/rules_index_bench_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "policy: benchmark the rules on an index stored on disk, as real indexes are"
```

---

### Task 3: Names on demand in the dependency graph

**Files:**
- Modify: `internal/policy/check/rules.go`
- Modify: `internal/policy/check/depgraph_test.go`

- [ ] **Step 1: Change the parity test to read names through the graph.** In `TestJoinedDependencyGraphMatchesTheGeneralRead`, replace the `norm` function with:

```go
	norm := func(g *depGraph) []flat {
		all := make([]*depEdge, len(g.edges))
		for i := range g.edges {
			all[i] = &g.edges[i]
		}
		if err := g.needNames(all); err != nil {
			t.Fatal(err)
		}
		var out []flat
		for i := range g.edges {
			e := &g.edges[i]
			out = append(out, flat{string(e.Confidence), "", string(e.Kind), g.srcNameOf(e), g.dstNameOf(e),
				g.files[e.srcFile], g.files[e.dstFile], g.dirs[e.srcDir], g.dirs[e.dstDir], e.path, e.line, e.srcLine})
		}
		sort.Slice(out, func(i, j int) bool {
			return out[i].path+out[i].srcName+out[i].kind < out[j].path+out[j].srcName+out[j].kind
		})
		return out
	}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test -count=1 -run TestJoinedDependencyGraphMatchesTheGeneralRead ./internal/policy/check/`
Expected: FAIL to compile: `g.needNames undefined`.

- [ ] **Step 3: Add the lookup to `depEdge` and `depGraph`.** In `rules.go`, in `depEdge`, replace `srcName, dstName string` with:

```go
	// srcName and dstName are set by the general read. The joined read
	// leaves them empty and names are read for reported edges only
	// (depGraph.needNames); srcTop marks a file's top-level code, named by
	// its path.
	srcName, dstName string
	srcTop           bool
```

Replace the `depGraph` type with:

```go
type depGraph struct {
	edges []depEdge
	files []string // interned file paths
	dirs  []string // interned package paths
	// lookup reads symbol names by id; nil when the edges carry their names.
	lookup func(ids []int64) (map[int64]string, error)
	names  map[int64]string
}

// needNames reads, in one query, the names the given edges' ends lack.
func (g *depGraph) needNames(es []*depEdge) error {
	if g.lookup == nil {
		return nil
	}
	var ids []int64
	for _, e := range es {
		if _, ok := g.names[e.SrcID]; !ok && !e.srcTop {
			ids = append(ids, e.SrcID)
		}
		if _, ok := g.names[e.DstID]; !ok {
			ids = append(ids, e.DstID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	got, err := g.lookup(ids)
	if err != nil {
		return err
	}
	if g.names == nil {
		g.names = make(map[int64]string, len(got))
	}
	for id, n := range got {
		g.names[id] = n
	}
	return nil
}

// srcNameOf is the name of an edge's source: its file's path for top-level
// code, as the general read names it.
func (g *depGraph) srcNameOf(e *depEdge) string {
	switch {
	case e.srcTop:
		return g.files[e.srcFile]
	case g.lookup == nil:
		return e.srcName
	}
	return g.names[e.SrcID]
}

func (g *depGraph) dstNameOf(e *depEdge) string {
	if g.lookup == nil {
		return e.dstName
	}
	return g.names[e.DstID]
}
```

- [ ] **Step 4: Load from the integer read.** Replace the `dependencyEdgeSource` interface and `loadDepGraphJoined` with:

```go
// dependencyEdgeSource is the registry's integer read of the dependency
// edges, with file paths and names read on their own.
type dependencyEdgeSource interface {
	DependencyEdgeRefs(ctx context.Context, runID int64, kinds []string) ([]registry.DependencyEdgeRef, error)
	FilePaths(ctx context.Context, runID int64) (map[int64]string, error)
	SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error)
}

// loadDepGraphJoined is loadDepGraph from the registry's integer read: every
// edge as ids and lines, every path once, and names only for what a rule
// reports.
func loadDepGraphJoined(ctx context.Context, reg Registry, ds dependencyEdgeSource, runID int64) (*depGraph, error) {
	refs, err := ds.DependencyEdgeRefs(ctx, runID, policy.DependencyKinds)
	if err != nil {
		return nil, fmt.Errorf("read dependency edges: %w", err)
	}
	paths, err := ds.FilePaths(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read file paths: %w", err)
	}
	g := &depGraph{edges: make([]depEdge, 0, len(refs))}
	g.lookup = func(ids []int64) (map[int64]string, error) { return ds.SymbolNames(ctx, ids) }
	fileIdx := map[int64]int{}
	dirIdx := map[string]int{}
	var fileDir []int
	intern := func(fid int64) (int, bool) {
		if i, ok := fileIdx[fid]; ok {
			return i, true
		}
		p := filepath.ToSlash(paths[fid])
		if p == "" {
			return 0, false
		}
		d := path.Dir(p)
		di, ok := dirIdx[d]
		if !ok {
			di = len(g.dirs)
			dirIdx[d] = di
			g.dirs = append(g.dirs, d)
		}
		i := len(g.files)
		fileIdx[fid] = i
		g.files = append(g.files, p)
		fileDir = append(fileDir, di)
		return i, true
	}
	for _, e := range refs {
		sf, ok1 := intern(e.SrcFileID)
		df, ok2 := intern(e.DstFileID)
		if !ok1 || !ok2 {
			continue
		}
		srcLine := e.SrcLine
		if e.SrcTopLevel {
			srcLine = 0
		}
		d := depEdge{SrcID: e.SrcID, DstID: e.DstID, Kind: e.Kind, Confidence: e.Confidence, rank: e.Confidence.Rank(),
			srcTop: e.SrcTopLevel, srcFile: sf, dstFile: df, srcDir: fileDir[sf], dstDir: fileDir[df], srcLine: srcLine,
			path: filepath.ToSlash(e.EvidenceFile), line: e.EvidenceLine}
		if d.path == "" {
			d.path, d.line = g.files[sf], srcLine
		}
		g.edges = append(g.edges, d)
	}
	return g, nil
}
```

- [ ] **Step 5: Run the parity test — it passes**

Run: `go test -count=1 -run TestJoinedDependencyGraphMatchesTheGeneralRead ./internal/policy/check/`
Expected: `ok`. The build fails before this if `forbidEdges` or `maxOutDegree` still read `e.srcName`; Task 4 fixes those, so run Task 4 Step 1–3 first if the compiler stops you here (the parity test and the rules commit together).

---

### Task 4: Rules ask for names of what they report

**Files:**
- Modify: `internal/policy/check/rules.go` (`forbidEdges`, ~line 272)
- Modify: `internal/policy/check/fanout.go` (`maxOutDegree`)
- Modify: `internal/policy/check/check.go` (~lines 200–220)

- [ ] **Step 1: `forbidEdges` reads names for the listed hits and returns an error.** Change its signature to

```go
func forbidEdges(g *depGraph, rules []policy.ForbidEdge) ([]Violation, []string, error) {
```

Before the loop `for _, e := range hits[:min(n, maxForbidViolations)] {` add:

```go
		if err := g.needNames(hits[:min(n, maxForbidViolations)]); err != nil {
			return nil, nil, fmt.Errorf("read names: %w", err)
		}
```

In the message, replace `e.srcName` with `g.srcNameOf(e)` and `e.dstName` with `g.dstNameOf(e)`. Change the final `return out, notes` to `return out, notes, nil`.

- [ ] **Step 2: `maxOutDegree` reads names for the definitions it reports.** Change its signature to

```go
func maxOutDegree(g *depGraph, r policy.MaxOutDegree) ([]Violation, error) {
```

In the `src` struct literal assignment replace `where[e.SrcID] = src{e.srcName, e.srcFile, e.srcLine}` with `where[e.SrcID] = src{"", e.srcFile, e.srcLine}` and keep a pointer to the edge: add above the second loop `first := map[int64]*depEdge{}` and inside the `if _, ok := where[e.SrcID]; !ok {` block add `first[e.SrcID] = e`. Before `id := policy.RuleID(policy.RuleMaxOutDegree)` add:

```go
	reported := make([]*depEdge, 0, len(first))
	for _, e := range first {
		reported = append(reported, e)
	}
	if err := g.needNames(reported); err != nil {
		return nil, fmt.Errorf("read names: %w", err)
	}
```

In the violation, replace `s.name` with `g.srcNameOf(first[srcID])`. Change the final `return vs` to `return vs, nil`. If the `src` struct's `name` field is now unused, remove it and the `""` from the literal.

- [ ] **Step 3: Handle the errors in `check.go`.** Replace

```go
		res.Violations = append(res.Violations, maxOutDegree(g, *r)...)
```

with

```go
		vs, err := maxOutDegree(g, *r)
		if err != nil {
			return res, fmt.Errorf("max_out_degree: %w", err)
		}
		res.Violations = append(res.Violations, vs...)
```

and replace

```go
		vs, notes := forbidEdges(g, p.ForbidEdge)
```

with

```go
		vs, notes, err := forbidEdges(g, p.ForbidEdge)
		if err != nil {
			return res, fmt.Errorf("forbid_edge: %w", err)
		}
```

Fix any other caller the compiler names: `go build ./... 2>&1 | head`.

- [ ] **Step 4: Run the package's tests**

Run: `gofmt -l internal/policy internal/registry; go vet ./internal/policy/... ./internal/registry/ && go test -count=1 ./internal/policy/... ./internal/registry/`
Expected: no gofmt output; `ok` for every package. `fanout_test.go`, `rules_test.go` and `check_test.go` assert the exact violation text, so passing them is the proof that messages are unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal/policy/check/rules.go internal/policy/check/fanout.go internal/policy/check/check.go internal/policy/check/depgraph_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "policy: read the dependency graph as integers and names only for violations

A policy check decoded two names and two paths for every dependency edge,
hundreds of thousands on a large index, and then reported a handful. The
graph is now read as ids and lines with file paths once, and names are read
in one query for the edges a rule reports. Violations are unchanged."
```

---

### Task 5: Remove the old read, measure, record

**Files:**
- Modify: `internal/registry/depedges.go`

- [ ] **Step 1: Remove `DependencyEdges` if nothing uses it**

Run: `git grep -n "DependencyEdges(\|registry.DependencyEdge{\|\[\]registry.DependencyEdge\b" -- '*.go'`
Expected: only the definition in `internal/registry/depedges.go`. Delete the `DependencyEdge` type and the `DependencyEdges` function there (keep `DependencyEdgeRef` and the new reads). If anything else still calls it, leave it and note the caller in the commit message.

- [ ] **Step 2: Build and test everything touched**

Run: `go build ./... && go vet ./... && go test -count=1 ./internal/policy/... ./internal/registry/ ./internal/capability/...`
Expected: `ok` for every package.

- [ ] **Step 3: Measure the gate**

Run:

```bash
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkPolicyRules100kSymbols' -benchtime 5x -benchmem ./internal/policy/check/ | grep '^Benchmark'
```

Acceptance: every `BenchmarkPolicyRules100kSymbolsOnDisk/*` line under **100,000,000 ns/op** (100 ms). The in-memory lines are reported beside them (before: ~1.3 s/op, ~540 MB/op).

- [ ] **Step 4: If the gate is not met, stop.** Do not change the benchmark or the budget. Profile the on-disk case (`-cpuprofile`, `go tool pprof -top`) and report the numbers; the design's next step is a pre-aggregated edge table written at resolve time (schema v6), which needs its own design.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/depedges.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "registry: drop the joined dependency read the policy check no longer uses

On-disk 100k-symbol index: <rule ns/op before> -> <after> (fill from Task 2 Step 4 and Task 5 Step 3)."
```

Replace the `<…>` in the message with the measured numbers before committing.

- [ ] **Step 6: Real corpus, when it is indexed again.** In the corpus checkout, with a `.graphlume.yml` declaring one `forbid_edge` and `acyclic_packages`, run `time graphlume policy check` (the command that evaluates the policy; confirm its name with `graphlume --help`) and record the time in the CHANGELOG line written in plan F.
