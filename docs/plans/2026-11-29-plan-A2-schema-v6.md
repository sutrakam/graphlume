# A part 2. Policy rules under 100 ms: schema v6 summaries — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `acyclic_packages`, `no_new_cycles`, `max_out_degree` and `forbid_edge` read summaries kept at index time (schema v6) instead of every edge, so each rule and "all" run in under 100 ms (median of 5) on the on-disk 100k-symbol synthetic index, with every violation and note byte-identical to today's live read.

**Architecture:** Migration `0006_dep_summaries` adds `dep_dir_edges` (strongest dependency per directory pair, over all edges and over non-`_test.go` sources), `dep_symbol_fanout` (distinct targets per definition at each confidence floor) and `dep_file_dirs` (each file's directory as Go's `path.Dir` gives it). They are rebuilt and updated inside `filerollup.go`'s existing transactions, beside `file_edges`. `internal/policy/check` gains a `graphSource` that, once per evaluation and inside one read transaction, uses the summaries when the run is published and `file_rollup_dirty` has no row for it, and otherwise today's `loadDepGraphJoined`. Evidence (`path:line`, names) is read on demand for what a rule reports, through the same code that chooses it today (`buildDepGraph`, `cycleHops`, `packagePairs`, `forbidEdge`).

**Tech Stack:** Go 1.26, `modernc.org/sqlite` v1.56 (pure Go), `database/sql`. Design: `docs/plans/2026-11-29-plan-A2-schema-v6-design.md` (approved); parent `docs/plans/2026-11-29-perf-coverage-release-design.md` §A.

**Where:** the worktree `/Users/satyendra/Documents/AI-TOOLS/graphlume-fixes`, branch `fixes/v1.1.0`. Every command below runs there.

**Rules:** no `t.Skip`, retries, longer timeouts, `//nolint`, `#nosec`, weakened assertions or relaxed budgets. A budget not met is recorded, and work stops and is reported. Commit with `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`, no AI attribution, no `Co-Authored-By`. Never push. Never `git add` anything under `docs/plans/` (always name the files).

**Baseline (2026-11-29, Apple M4 Pro, arm64):** after part 1, each rule ~0.99 s on the on-disk synthetic index (`BenchmarkPolicyRules100kSymbolsOnDisk`); the gate is not met.

---

## Open design points (decided here; reviewed and accepted by the controller on 2026-11-29)

These are places where the approved design is silent or does not survive contact with the code. The plan encodes the choice on the right; nothing else in the design is changed.

| # | What the code says | Choice in this plan |
|---|---|---|
| 1 | The partial update cannot learn a **deleted** file's directory: its `files` row and its `file_edges` rows are gone (cascade), and `file_rollup_dirty` keeps only its id (`0001_schema.sql:1084-1098`: the symbols_del trigger records the deleted file id, the edges_del trigger only the surviving end; `filerollup.go:139` joins `files`, skipping deleted ids). Two files in different directories that depend only on each other, deleted in one pass, would leave a stale directory pair. | A third table, `dep_file_dirs (file_id, index_run_id, dir, is_test)`, with **no** foreign key to `files`: the partial update reads a deleted file's directory from it, then removes the row. It also gives the SQL aggregates Go's exact `path.Dir`. |
| 2 | `dep_symbol_fanout` rows of deleted definitions must go; a scan for orphans on every update costs ~20 ms on 100k rows. | `src_id REFERENCES symbols(id) ON DELETE CASCADE`, with the project's single-column `*_fk` index (`idx_dep_symbol_fanout_src_fk`, as `0001_schema.sql:949-953`). |
| 3 | The design's freshness test is "no `file_rollup_dirty` row". The triggers record nothing for an **uncommitted** run (`0001_schema.sql:1080+`, `committed = 1` in every `WHEN`) and its summaries are summed only by `CommitRun` (`registry.go:292`), so an uncommitted run reads as fresh with empty tables. | Fresh = run is committed **and** no dirty row. Otherwise the live read. |
| 4 | "All summary reads in one read transaction" + `store.OpenMemory` has **one** connection (`sqlite.go:103-108`). `Evaluate` calls `env.Arch`/`env.Contracts` between `no_new_cycles` and the other graph rules (`check.go:165-199`); a callback reading the index while the transaction holds the only connection waits forever. | `Evaluate` runs the `Arch` and `Contracts` callbacks before the graph rules and reports their results in rule order. Output is identical; the only difference is that `env.Arch` now runs even when `no_new_cycles` fails first. |
| 5 | The synthetic fixture inserts its run as committed **before** the rows (`synthetic.go:151-153`), so the rollup triggers fill `file_rollup_dirty`, and it never sums the rollups. The gate would measure the fallback. | `BuildSynthetic` ends with `RefreshFileRollup`, as every published index does. |
| 6 | On the synthetic index a one-file change touches ~35 % of files (symbol `i` is in file `i % 1000`), so `UpdateFileRollup` takes the full path (`filerollup.go:21` `rollupFullShare`, used at ~93). The "≤ 50 ms added to a one-file refresh" budget would measure the full rebuild. | The write benchmark replaces a small probe file that touches 3 of 1003 files (the scoped path, asserted). The full rebuild is measured and recorded separately. |
| 7 | **Gate risk, `forbid_edge`:** the benchmark's rules (`rules_index_bench_test.go:113-116`) match ~110 source files each, and nearly every one has a hit, so "file pairs, then the edges of those pairs" still reads all ~44k dependency out-edges of those files per rule. Estimate 30–50 ms per rule, two rules: `forbid_edge` and "all" may miss 100 ms. | Implemented as designed; Task 11 measures. If missed: record, stop, report (no relaxed budget). |
| 8 | `doctor --verify-index` checks are pure SQL (`commands.go:1855-2016`); SQL cannot compute `path.Dir`. | A Go check (`registry.VerifyDependencySummaries`) appended to `verifyGraph`. Summaries not in use (dirty row, or uncommitted) are not compared. |
| 9 | The design says `invariants_schema_test.go` is "updated"; nothing in it pins v5 (`applied[0] == 5`, `latest >= 5` still hold at v6). | Left unchanged and run; 0006 gets its own store test. |
| 10 | A CLI-level v5 → v6 rehearsal in the `schema_upgrade_test.go` pattern would run v6 writers (which write the new tables) against a v5 schema. | Rehearsed at store level (`TestMigration0006UpDown`) and at check level (`TestAnUpgradedIndexReadsEveryEdgeUntilItIsSummed`, a v5 index seeded with SQL, migrated, evaluated). The existing CLI upgrade tests keep running with their synthetic v7. |
| 11 | The maintenance needs the dependency kinds. | `internal/registry` imports `internal/policy` for `policy.DependencyKinds` (`policy` imports only `internal/arch`; no cycle). A future change to that list needs a migration that sets the whole-run mark. |
| 12 | "Visible in debug logs only": `internal/policy/check` has no logger. | `Env.Log *slog.Logger` (nil: `slog.Default()`); the CLI passes `g.Log()`. |
| 13 | Live read compares `filepath.ToSlash(evidence_file)` with changed paths. | The touched-edges query compares `evidence_file` directly where `filepath.Separator == '/'`, and `replace(evidence_file, '\', '/')` elsewhere, which is exactly `ToSlash`. |

**Directories in Go, not SQL (constraint from the brief).** `path.Dir` also cleans: `a//b.go` → `a`, `./a/x.go` → `a`, `a/../b/x.go` → `b`, `x.go` → `.`. SQL can split at the last `/` but cannot clean, so a SQL directory would differ from `rules.go` on such paths. The directory of every file is computed once in Go (`dirOf`, the same `filepath.ToSlash` + `path.Dir` as `rules.go:213/287`) when the rollup is written, stored in `dep_file_dirs`, and the aggregates join it.

---

## File map

| File | Responsibility |
|---|---|
| `internal/capability/captest/synthetic.go` (modify) | the fixture sums its rollups when built |
| `internal/policy/check/rollup_write_bench_test.go` (create) | write cost: full rebuild and one-file refresh on disk |
| `internal/policy/check/rules_index_bench_test.go` (modify) | `TestMain` removes the write fixture too |
| `internal/policy/check/rules.go` (modify) | `buildDepGraph`; `forbidEdge` per entry; `packagePairs` + `packageCycles` |
| `internal/policy/check/fanout.go` (modify) | `sortOutDegree` shared by both reads |
| `internal/policy/check/cycles.go` (modify) | `cycleNode`, `cycleHops`, `cycleGraph`, `liveCycleGraph`, `reportCycles`; `cycles` takes the graph source |
| `internal/policy/check/source.go` (create) | `graphSource`: the one choice per evaluation, and every summary-backed rule |
| `internal/policy/check/check.go` (modify) | `Env.Log`; `Evaluate` runs `Arch`/`Contracts` first and the graph rules through `graphSource` |
| `internal/policy/check/summary_parity_test.go` (create) | parity (random graphs, synthetic), staleness, upgrade, kinds |
| `internal/pipeline/depsummary_test.go` (create) | parity on a fixture repository through incremental edits, vs a full rebuild |
| `internal/store/migrations/0006_dep_summaries.sql` (create) | the three tables, indexes, whole-run mark |
| `internal/store/dep_summaries_schema_test.go` (create) | v5 → v6 up and down |
| `internal/registry/depsummary.go` (create) | `dirOf`, `DependencySummaries` (one read tx) and its reads, `VerifyDependencySummaries` |
| `internal/registry/depsummary_write.go` (create) | full rebuild and scoped update of the summaries |
| `internal/registry/filerollup.go` (modify) | call them in the same transactions; `forgetTouchedFiles` |
| `internal/registry/depedges.go` (modify) | `dependencyEdgeRefs`, `scanEdgeRefs`, `symbolNames` through a querier |
| `internal/registry/dataaccess.go` (modify) | `filePathsFrom` through a querier |
| `internal/registry/depsummary_test.go`, `depsummary_read_test.go` (create) | maintenance, verification, reads |
| `internal/cli/commands.go` (modify) | `doctor --verify-index` compares the summaries |
| `internal/cli/policy.go`, `internal/cli/verify_diff.go` (modify) | pass the logger |
| `internal/cli/depsummary_doctor_test.go` (create) | the doctor check passes, fails, and ignores unused summaries |
| `docs/git-workflow.md`, `docs/CLI.md`, `docs/reference/cli.md` (modify) | schema v6, next migration 0007; how long a policy check takes |

---

### Task 1: Preflight

**Files:** none.

- [ ] **Step 1: Confirm the worktree and record the base revision**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume-fixes
git rev-parse --abbrev-ref HEAD
git status --short
git rev-parse HEAD
```

Expected: `fixes/v1.1.0`; status shows only untracked `docs/plans/...` files; write the SHA printed last into the **Measurements** table at the end of this plan as `BASE`. Every later `golangci-lint --new-from-rev` uses it.

- [ ] **Step 2: Confirm nothing else is measuring.** The gate is a timing. Run `pgrep -fl 'go test|graphlume'`; if a benchmark or index is running, wait for it before Tasks 2 and 11.

---

### Task 2: The fixture is published as an index is; measure today's write cost

**Files:**
- Modify: `internal/capability/captest/synthetic.go` (end of `BuildSynthetic`, ~lines 287-307)
- Create: `internal/policy/check/rollup_write_bench_test.go`
- Modify: `internal/policy/check/rules_index_bench_test.go` (`TestMain`)

- [ ] **Step 1: Sum the rollups when the fixture is built.** In `BuildSynthetic`, replace

```go
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM edges WHERE index_run_id = ?`, runID).Scan(&info.Edges); err != nil {
		tb.Fatalf("count edges: %v", err)
	}
```

with

```go
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM edges WHERE index_run_id = ?`, runID).Scan(&info.Edges); err != nil {
		tb.Fatalf("count edges: %v", err)
	}

	// Published as an index is: the rows went in under a run already marked
	// committed, so the file_rollup_* triggers recorded every file as touched
	// and nothing summed them. A real index sums its rollups (and the
	// dependency summaries kept with them) before a reader sees it, and a
	// benchmark of a reader must see the same.
	reg := registry.New(db)
	if err := reg.RefreshFileRollup(ctx, runID); err != nil {
		tb.Fatalf("sum the file rollups: %v", err)
	}
```

and replace the last line of the function

```go
	return capability.NewDeps(registry.New(db), graph.New(db)), runID, info
```

with

```go
	return capability.NewDeps(reg, graph.New(db)), runID, info
```

- [ ] **Step 2: Write the write-cost benchmark.** Create `internal/policy/check/rollup_write_bench_test.go`:

```go
package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

var (
	writeOnce  sync.Once
	writeReg   *registry.Registry
	writeRunID int64
	writeDir   string
)

// syntheticWriteRegistry is a second on-disk copy of the 100k-symbol index,
// for the benchmarks that write to it, so the copy the policy benchmarks read
// stays as built. TestMain removes its directory.
func syntheticWriteRegistry(b *testing.B) (*registry.Registry, int64) {
	b.Helper()
	writeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "graphlume-rollup-bench-")
		if err != nil {
			b.Fatal(err)
		}
		writeDir = dir
		spec := captest.DefaultSyntheticSpec()
		spec.Path = filepath.Join(dir, "index.db")
		deps, runID, _ := captest.BuildSynthetic(b, spec)
		reg, ok := deps.Registry.(*registry.Registry)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real registry")
		}
		writeReg, writeRunID = reg, runID
	})
	if writeReg == nil {
		b.Fatal("the on-disk synthetic fixture for writes failed to build in an earlier benchmark")
	}
	return writeReg, writeRunID
}

// BenchmarkRollupWrite100kSymbolsOnDisk is what keeping the file rollups (and,
// from schema v6, the dependency summaries) costs a writer on the 100k-symbol
// index stored on disk. full_rebuild is RefreshFileRollup, which resolve and
// CommitRun pay. one_file_refresh replaces one small file and brings the
// rollups up to date, as an incremental index of a one-file edit does; the
// file touches three files of a thousand, so the update is the scoped one.
func BenchmarkRollupWrite100kSymbolsOnDisk(b *testing.B) {
	reg, run := syntheticWriteRegistry(b)
	ctx := context.Background()
	b.Run("full_rebuild", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := reg.RefreshFileRollup(ctx, run); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("one_file_refresh", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := replaceProbe(ctx, reg, run, i); err != nil {
				b.Fatal(err)
			}
			full, err := reg.UpdateFileRollup(ctx, run)
			if err != nil {
				b.Fatal(err)
			}
			if full {
				b.Fatal("a one-file change rewrote the whole rollup; this benchmark measures the scoped update")
			}
		}
	})
}

// replaceProbe writes probe/probe.go: two definitions, one calling the other
// and one definition elsewhere, the other referencing a third, so the update
// touches the probe and two files of the index. i varies the content.
func replaceProbe(ctx context.Context, reg *registry.Registry, run int64, i int) error {
	const path = "probe/probe.go"
	def := func(id int64, name string, line int) model.Symbol {
		return model.Symbol{ID: id, Kind: model.KindFunction, Name: name, FQN: path + ":" + name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
	}
	at := func(line int) model.Evidence {
		return model.Evidence{FilePath: path, Range: model.Range{Start: model.Position{Line: line}}, Source: model.SourceSourceCode}
	}
	syms := []model.Symbol{def(-1, "Probe", 3), def(-2, "probeHelper", 9+i%2)}
	edges := []model.Edge{
		{SrcID: -1, DstID: -2, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: at(4)},
		{SrcID: -1, DstID: 4242, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: at(5)},
		{SrcID: -2, DstID: 777, Kind: model.EdgeReferences, Confidence: model.ConfidenceMedium, Evidence: at(10)},
	}
	return reg.ReplaceFile(ctx, run, &model.File{Path: path, Language: "go", ContentHash: fmt.Sprintf("probe-%d", i)},
		syms, edges, registry.AllowCommittedRun())
}
```

- [ ] **Step 3: Remove the write fixture in `TestMain`.** In `internal/policy/check/rules_index_bench_test.go`, replace

```go
	if diskDir != "" {
		_ = os.RemoveAll(diskDir)
	}
```

with

```go
	for _, dir := range []string{diskDir, writeDir} {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}
```

- [ ] **Step 4: Build and run what the fixture change touches**

Run: `gofmt -l internal/capability internal/policy; go vet ./internal/capability/... ./internal/policy/... && go test -count=1 ./internal/capability/... ./internal/policy/...`
Expected: no gofmt output; `ok` for every package.

- [ ] **Step 5: Record the baseline write cost and gate numbers**

```bash
OUT=${TMPDIR:-/tmp}/graphlume-a2-before.txt
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkRollupWrite100kSymbolsOnDisk|BenchmarkPolicyRules100kSymbolsOnDisk' \
  -benchtime 5x -count 5 ./internal/policy/check/ | tee "$OUT"
median() { grep "^$1/" "$2" | awk '{print $1, $3}' | sort -k1,1 -k2,2n |
  awk '{n[$1]++; v[$1, n[$1]] = $2} END {for (k in n) printf "%s %.1f ms\n", k, v[k, int((n[k]+1)/2)] / 1e6}' | sort; }
median BenchmarkRollupWrite100kSymbolsOnDisk "$OUT"
median BenchmarkPolicyRules100kSymbolsOnDisk "$OUT"
```

Expected: medians for `full_rebuild`, `one_file_refresh` and each policy rule (~990 ms). Write them in the **Measurements** table ("before" column).

- [ ] **Step 6: Commit**

```bash
git add internal/capability/captest/synthetic.go internal/policy/check/rollup_write_bench_test.go internal/policy/check/rules_index_bench_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "captest: the synthetic index is published with its rollups summed

The fixture marked its run committed before writing rows, so the rollup
triggers recorded every file as touched and nothing summed them: a reader
benchmark saw an index no real run leaves behind. BuildSynthetic now sums
them as CommitRun does. A benchmark records what keeping the rollups costs
a writer on the on-disk 100k-symbol index: a full rebuild and a one-file
refresh."
```

---

### Task 3: Refactor the rules so evidence can be read for a part of the graph

No behaviour change: the same functions choose evidence, but each can run on a graph holding only some edges.

**Files:**
- Modify: `internal/policy/check/rules.go` (`loadDepGraphJoined` ~265-320, `forbidEdges` ~339-385, `acyclicPackages` ~402-470)
- Modify: `internal/policy/check/fanout.go` (sort at the end of `maxOutDegree`)
- Modify: `internal/policy/check/cycles.go` (`cycles`, ~83-215)

- [ ] **Step 1: Extract `buildDepGraph`.** In `rules.go`, replace the whole of `loadDepGraphJoined` with:

```go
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
	return buildDepGraph(refs, paths, func(ids []int64) (map[int64]string, error) { return ds.SymbolNames(ctx, ids) }), nil
}

// buildDepGraph is the dependency graph of the given edges, with their files'
// paths from paths: an edge with an end in a file paths does not hold, or
// holds as "", is left out. lookup reads names for the edges a rule reports
// (nil: the edges are never named). The whole graph (loadDepGraphJoined) and
// the parts the summaries read on demand (graphSource) are both built here,
// so an edge is placed, and where it is written chosen, the same way in both.
func buildDepGraph(refs []registry.DependencyEdgeRef, paths map[int64]string, lookup func([]int64) (map[int64]string, error)) *depGraph {
	g := &depGraph{edges: make([]depEdge, 0, len(refs)), lookup: lookup}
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
			// A file's top level has no line of its own, as loadDepGraph
			// reads it; srcNameOf names it by its path.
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
	return g
}
```

- [ ] **Step 2: One `forbid_edge` entry at a time.** Replace the whole of `forbidEdges` with:

```go
// forbidEdges implements forbid_edge: one violation per forbidden dependency,
// at the file and line that write it, in the order they are written.
func forbidEdges(g *depGraph, rules []policy.ForbidEdge) ([]Violation, []string, error) {
	var out []Violation
	var notes []string
	for i, r := range rules {
		vs, note, err := forbidEdge(g, i, r)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, vs...)
		if note != "" {
			notes = append(notes, note)
		}
	}
	return out, notes, nil
}

// forbidEdge is the policy's i-th forbid_edge entry over g (i labels an entry
// with no name): at most maxForbidViolations violations, and a note when
// there were more.
func forbidEdge(g *depGraph, i int, r policy.ForbidEdge) ([]Violation, string, error) {
	id := policy.RuleID(policy.RuleForbidEdge)
	floor := floorRank(r.MinConfidence, model.ConfidenceMedium)
	kinds := map[model.EdgeKind]bool{}
	for _, k := range r.Kinds {
		kinds[model.EdgeKind(k)] = true
	}
	label := r.Name
	if label == "" {
		label = fmt.Sprintf("#%d (%s -> %s)", i+1, r.From, r.To)
	}
	// A glob is matched once per distinct file, not once per edge.
	from := newMemo(g.files, func(p string) bool { return arch.MatchPath(r.From, p) })
	to := newMemo(g.files, func(p string) bool { return arch.MatchPath(r.To, p) })
	var hits []*depEdge
	for k := range g.edges {
		e := &g.edges[k]
		if (len(kinds) > 0 && !kinds[e.Kind]) || !e.atLeast(floor) ||
			e.srcFile == e.dstFile || !from.get(e.srcFile) || !to.get(e.dstFile) {
			continue
		}
		hits = append(hits, e)
	}
	sort.Slice(hits, func(a, b int) bool { return edgeBefore(hits[a], hits[b]) })
	n := len(hits)
	if err := g.needNames(hits[:min(n, maxForbidViolations)]); err != nil {
		return nil, "", fmt.Errorf("read names: %w", err)
	}
	var out []Violation
	for _, e := range hits[:min(n, maxForbidViolations)] {
		p, line := e.where()
		out = append(out, Violation{
			Rule: policy.RuleForbidEdge, RuleID: id, Severity: r.Severity.Or(),
			Message: fmt.Sprintf("forbid_edge %s: %s (%s) %s %s (%s)",
				label, g.srcNameOf(e), g.files[e.srcFile], e.Kind, g.dstNameOf(e), g.files[e.dstFile]),
			Path: p, Line: line, Confidence: string(e.Confidence),
			Evidence: []Evidence{{Path: p, Line: line, Detail: fmt.Sprintf("%s edge, %s", e.Kind, e.Confidence)}},
		})
	}
	note := ""
	if n > maxForbidViolations {
		note = fmt.Sprintf("forbid_edge %s: %d violations, the first %d listed", label, n, maxForbidViolations)
	}
	return out, note, nil
}
```

- [ ] **Step 3: Split `acyclicPackages` into the pairs and the cycles.** Replace the whole of `acyclicPackages` (keep its doc comment above the new `acyclicPackages`) with:

```go
// acyclicPackages implements acyclic_packages: Tarjan's strongly connected
// components over the package graph, and for each component of more than one
// package one violation naming a shortest cycle through its smallest package.
// Everything is sorted, so the same index always yields the same cycles in
// the same order with the same paths.
func acyclicPackages(ctx context.Context, g *depGraph, r policy.AcyclicPackages) ([]Violation, []string, error) {
	hops := packagePairs(g, r)
	pairs := make([]pair, 0, len(hops))
	for p := range hops {
		pairs = append(pairs, p)
	}
	return packageCycles(ctx, pairs, func([]pair) (map[pair]pkgHop, error) { return hops, nil }, r)
}

// packagePairs is g's package graph as acyclic_packages reads it: a pair for
// two packages (directories), both in scope, with a dependency between them
// at or above the floor that is not written in a Go test file, and for each
// the evidence chosen (see pkgHop).
func packagePairs(g *depGraph, r policy.AcyclicPackages) map[pair]pkgHop {
	floor := floorRank(r.MinConfidence, model.ConfidenceMedium)
	type dirPair struct{ from, to int }
	best := map[dirPair]pkgHop{}
	scoped := newMemo(g.dirs, func(d string) bool { return policy.InScope(r.Scope, d) })
	// A Go test file's imports are not part of its package's import graph:
	// go builds a package's tests as a separate unit, so a cycle closed only
	// by _test.go files (fs -> config -> context -> fs, through a test of fs)
	// is legal and builds. Counting them reported cycles no build has.
	goTest := newMemo(g.files, func(f string) bool { return strings.HasSuffix(f, "_test.go") })
	for k := range g.edges {
		e := &g.edges[k]
		if e.srcDir == e.dstDir || !e.atLeast(floor) || !scoped.get(e.srcDir) || !scoped.get(e.dstDir) || goTest.get(e.srcFile) {
			continue
		}
		h := pkgHop{e.path, e.line, e.Confidence, e.rank}
		key := dirPair{e.srcDir, e.dstDir}
		// The strongest edge, then the first written: chosen by value, so
		// the order the index returned the edges in does not matter.
		if cur, seen := best[key]; !seen || h.rank > cur.rank ||
			(h.rank == cur.rank && (h.path < cur.path || (h.path == cur.path && h.line < cur.line))) {
			best[key] = h
		}
	}
	hops := make(map[pair]pkgHop, len(best))
	for k, h := range best {
		hops[pair{g.dirs[k.from], g.dirs[k.to]}] = h
	}
	return hops
}

// packageCycles is acyclic_packages over a package graph given as its pairs.
// hopsOf returns the evidence of the pairs it is given, which are the hops
// of the cycles reported: the whole graph has it for every pair already, the
// summaries read it for those pairs only.
func packageCycles(ctx context.Context, pairs []pair, hopsOf func([]pair) (map[pair]pkgHop, error), r policy.AcyclicPackages) ([]Violation, []string, error) {
	nodeSet := map[string]bool{}
	adj := map[string][]string{}
	for _, p := range pairs {
		nodeSet[p.from], nodeSet[p.to] = true, true
		adj[p.from] = append(adj[p.from], p.to)
	}
	nodes := make([]string, 0, len(nodeSet))
	for n := range nodeSet {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, v := range adj {
		sort.Strings(v)
	}

	comps, err := tarjan(ctx, nodes, adj)
	if err != nil {
		return nil, nil, err
	}
	compOf := map[string]int{}
	for i, c := range comps {
		for _, n := range c {
			compOf[n] = i
		}
	}

	type cycle struct {
		loop []string
		size int
	}
	var found []cycle
	total := 0
	for _, c := range comps {
		if len(c) < 2 {
			continue
		}
		total++
		if len(found) >= maxPackageCycles {
			continue
		}
		found = append(found, cycle{shortestCycle(adj, compOf, c[0]), len(c)})
	}

	var out []Violation
	if len(found) > 0 {
		var need []pair
		for _, c := range found {
			for i := range c.loop {
				need = append(need, pair{c.loop[i], c.loop[(i+1)%len(c.loop)]})
			}
		}
		hops, err := hopsOf(need)
		if err != nil {
			return nil, nil, err
		}
		id := policy.RuleID(policy.RuleAcyclic)
		for _, c := range found {
			out = append(out, packageCycleViolation(r.Severity.Or(), id, c.loop, c.size, hops))
		}
	}
	var notes []string
	if total > len(out) {
		notes = append(notes, fmt.Sprintf("acyclic_packages: %d package cycles, the first %d listed", total, len(out)))
	}
	return out, notes, nil
}
```

- [ ] **Step 4: Share the violation order of `max_out_degree`.** In `fanout.go`, replace the final

```go
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].Path != vs[j].Path {
			return vs[i].Path < vs[j].Path
		}
		if vs[i].Line != vs[j].Line {
			return vs[i].Line < vs[j].Line
		}
		return vs[i].Message < vs[j].Message
	})
	return vs, nil
}
```

with

```go
	sortOutDegree(vs)
	return vs, nil
}

// sortOutDegree orders max_out_degree violations by where they are, then by
// message, whichever read produced them.
func sortOutDegree(vs []Violation) {
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].Path != vs[j].Path {
			return vs[i].Path < vs[j].Path
		}
		if vs[i].Line != vs[j].Line {
			return vs[i].Line < vs[j].Line
		}
		return vs[i].Message < vs[j].Message
	})
}
```

- [ ] **Step 5: Split `cycles` into the graph, the hops and the report.** In `cycles.go`, replace the last paragraph of the doc comment above `cycles`

```go
// A change that touches no indexed file cannot create a cycle, so the graph
// is not read at all then; otherwise it is the dependency graph the other
// whole-graph rules share (getGraph), read once per evaluation. Reading its
// own copy of every file, symbol and edge cost 4.7 s on a 17,700-file index,
// with the same cost for an empty diff.
```

with

```go
// A change that touches no indexed file cannot create a cycle, so the graph
// is not read at all then; otherwise it is read the way the other
// whole-graph rules read it, once per evaluation. Reading its own copy of
// every file, symbol and edge cost 4.7 s on a 17,700-file index, with the
// same cost for an empty diff.
```

Then replace the whole body of `func cycles(...)` (from its `{` to the closing `}` before `func cycleViolation`) so the function and the new helpers read:

```go
func cycles(ctx context.Context, getGraph func() (*depGraph, error), r policy.NoNewCycles, d impact.DiffReport) ([]Violation, []string, error) {
	level := r.Level
	if level == "" {
		level = policy.LevelPackage
	}
	changed := changedIndexFiles(d)
	if len(changed) == 0 {
		return nil, nil, nil
	}
	g, err := getGraph()
	if err != nil {
		return nil, nil, err
	}
	return reportCycles(ctx, liveCycleGraph(g, level, changed), r, level, d.IndexRootPrefix)
}

// changedIndexFiles is the diff's changed files, in index space.
func changedIndexFiles(d impact.DiffReport) map[string]bool {
	changed := map[string]bool{}
	for _, c := range d.ChangedFiles {
		if p, ok := indexSpace(d.IndexRootPrefix, c); ok {
			changed[p] = true
		}
	}
	return changed
}

// cycleNode is the node of the cycle graph a file is in: the file itself at
// level file, its directory at level package.
func cycleNode(level, file string) string {
	if level == policy.LevelFile {
		return file
	}
	return path.Dir(file)
}

// cycleHops is the evidence chosen for every pair of nodes g has a dependency
// between at or above cycleFloor. A dependency inside one node is ignored.
func cycleHops(g *depGraph, level string, changed map[string]bool) map[pair]hop {
	floor := cycleFloor.Rank()
	best := map[pair]hop{}
	for k := range g.edges {
		e := &g.edges[k]
		if !cycleKinds[e.Kind] || !e.atLeast(floor) {
			continue
		}
		from, to := cycleNode(level, g.files[e.srcFile]), cycleNode(level, g.files[e.dstFile])
		if from == to {
			continue
		}
		h := hop{path: e.path, line: e.line, changed: changed[e.path]}
		key := pair{from, to}
		cur, seen := best[key]
		// A changed-file line is preferred over an unchanged one for the same
		// pair, because that is the evidence this rule is about.
		if !seen || (h.changed && !cur.changed) ||
			(h.changed == cur.changed && (h.path < cur.path || (h.path == cur.path && h.line < cur.line))) {
			best[key] = h
		}
	}
	return best
}

// cycleGraph is the dependency graph as no_new_cycles needs it: every pair of
// nodes with a dependency at or above cycleFloor, the pairs with one written
// in a changed file, and the evidence of given pairs (hopsOf), which is asked
// only for the hops of the cycles reported.
type cycleGraph struct {
	pairs   []pair
	touched map[pair]bool
	hopsOf  func([]pair) (map[pair]hop, error)
}

// liveCycleGraph is the cycle graph of the whole dependency graph g.
func liveCycleGraph(g *depGraph, level string, changed map[string]bool) cycleGraph {
	best := cycleHops(g, level, changed)
	cg := cycleGraph{touched: map[pair]bool{}, hopsOf: func([]pair) (map[pair]hop, error) { return best, nil }}
	for k, h := range best {
		cg.pairs = append(cg.pairs, k)
		if h.changed {
			cg.touched[k] = true
		}
	}
	return cg
}

// reportCycles is no_new_cycles over a cycle graph: every cycle through a
// touched pair, at most maxCycleViolations of them, in a fixed order.
func reportCycles(ctx context.Context, cg cycleGraph, r policy.NoNewCycles, level, prefix string) ([]Violation, []string, error) {
	nodes := map[string]bool{}
	adj := map[string][]string{}
	es := make([]metrics.Edge, 0, len(cg.pairs))
	for _, k := range cg.pairs {
		nodes[k.from], nodes[k.to] = true, true
		es = append(es, metrics.Edge{From: k.from, To: k.to, Weight: 1})
		adj[k.from] = append(adj[k.from], k.to)
	}
	var ns []metrics.Node
	for n := range nodes {
		ns = append(ns, metrics.Node{Key: n, Kind: model.KindFile})
	}
	for _, v := range adj {
		sort.Strings(v)
	}
	mg := metrics.NewGraph(ns, es)
	comps, err := metrics.Components(ctx, mg)
	if err != nil {
		return nil, nil, err
	}
	compOf := map[string]int{}
	size := map[int]int{}
	for _, c := range comps {
		size[c.ID] = len(c.Members)
		for _, m := range c.Members {
			compOf[m] = c.ID
		}
	}

	// Walk the touched edges in a fixed order so the same index always
	// yields the same violations.
	var touched []pair
	for k := range cg.touched {
		if compOf[k.from] == compOf[k.to] && size[compOf[k.from]] > 1 {
			touched = append(touched, k)
		}
	}
	sort.Slice(touched, func(i, j int) bool {
		if touched[i].from != touched[j].from {
			return touched[i].from < touched[j].from
		}
		return touched[i].to < touched[j].to
	})

	seenCycle := map[string]bool{}
	var loops [][]string
	total := 0
	for _, e := range touched {
		cyc := shortestPath(adj, compOf, e.to, e.from)
		if cyc == nil {
			continue // not reachable back: cannot happen inside an SCC
		}
		// cyc runs e.to ... e.from, so the cycle is e.from followed by cyc
		// without its last node (which is e.from again).
		loop := append([]string{e.from}, cyc[:len(cyc)-1]...)
		key := canonical(loop)
		if seenCycle[key] {
			continue
		}
		seenCycle[key] = true
		total++
		if len(loops) >= maxCycleViolations {
			continue
		}
		loops = append(loops, loop)
	}

	var out []Violation
	if len(loops) > 0 {
		var need []pair
		for _, loop := range loops {
			for i := range loop {
				need = append(need, pair{loop[i], loop[(i+1)%len(loop)]})
			}
		}
		best, err := cg.hopsOf(need)
		if err != nil {
			return nil, nil, err
		}
		sev := r.Severity.Or()
		id := policy.RuleID(policy.RuleNoNewCycles)
		for _, loop := range loops {
			out = append(out, cycleViolation(sev, id, level, loop, best, prefix))
		}
	}

	var notes []string
	if total > len(out) {
		notes = append(notes, fmt.Sprintf("no_new_cycles: %d further cycle(s) through changed files were not listed; "+
			"the first %d are shown and breaking those dependencies usually clears the rest", total-len(out), len(out)))
	}
	return out, notes, nil
}
```

- [ ] **Step 6: Run the package's tests — nothing changed**

Run: `gofmt -l internal/policy; go vet ./internal/policy/... && go test -count=1 ./internal/policy/...`
Expected: no gofmt output; `ok`. `rules_test.go`, `fanout_test.go`, `check_test.go` and `depgraph_test.go` pin every violation's text, so passing them is the proof the refactor changed nothing.

- [ ] **Step 7: Commit**

```bash
git add internal/policy/check/rules.go internal/policy/check/fanout.go internal/policy/check/cycles.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "policy: choose each rule's evidence from any part of the graph

The rules chose a dependency's evidence only from the whole graph. Each
choice (buildDepGraph, cycleHops, packagePairs, forbidEdge) now runs on a
graph holding any subset of the edges, and the cycle reports take their
evidence for the pairs they report only, so a later read can supply just
those edges. Behaviour and messages are unchanged."
```

---

### Task 4: The parity and staleness tests (they fail: nothing reads summaries yet)

These are written before the implementation. They are **not committed** in this task: the check package's test binary does not compile until Task 8 and the pipeline's until Task 6; each file is committed with the code that makes it pass.

**Files:**
- Create: `internal/policy/check/summary_parity_test.go`
- Create: `internal/pipeline/depsummary_test.go`

- [ ] **Step 1: Write the check-level tests.** Create `internal/policy/check/summary_parity_test.go`:

```go
package check

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// liveRegistry hides the dependency summaries, so Evaluate reads every edge
// (loadDepGraphJoined), as it does whenever the summaries are not fresh.
type liveRegistry struct{ r *registry.Registry }

func (l liveRegistry) Files(ctx context.Context, run int64) ([]model.File, error) {
	return l.r.Files(ctx, run)
}
func (l liveRegistry) Symbols(ctx context.Context, run int64) ([]model.Symbol, error) {
	return l.r.Symbols(ctx, run)
}
func (l liveRegistry) Edges(ctx context.Context, run int64) ([]model.Edge, error) {
	return l.r.Edges(ctx, run)
}
func (l liveRegistry) TopLevelEdges(ctx context.Context, run int64) ([]registry.TopLevelEdge, error) {
	return l.r.TopLevelEdges(ctx, run)
}
func (l liveRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	return l.r.DependencyEdgeRefs(ctx, run, kinds)
}
func (l liveRegistry) FilePaths(ctx context.Context, run int64) (map[int64]string, error) {
	return l.r.FilePaths(ctx, run)
}
func (l liveRegistry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return l.r.SymbolNames(ctx, ids)
}

var _ dependencyEdgeSource = liveRegistry{}

// recordingRegistry is the real registry, counting how the rules read it.
type recordingRegistry struct {
	*registry.Registry
	edgeReads    int // DependencyEdgeRefs: every edge was read
	summaryReads int // DependencySummaries: the summaries were opened
}

func (r *recordingRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	r.edgeReads++
	return r.Registry.DependencyEdgeRefs(ctx, run, kinds)
}

func (r *recordingRegistry) DependencySummaries(ctx context.Context, run int64) (*registry.DependencySummaries, error) {
	r.summaryReads++
	return r.Registry.DependencySummaries(ctx, run)
}

var _ dependencySummarySource = (*recordingRegistry)(nil)

// parityCase is one policy, and the files no_new_cycles is told changed.
type parityCase struct {
	name    string
	p       policy.Policy
	changed []string
}

// evalBoth evaluates c through the summaries and through every edge, and
// fails unless the two results are identical and the summaries were read.
func evalBoth(t *testing.T, reg *registry.Registry, run int64, c parityCase) Result {
	t.Helper()
	diff := func(context.Context, model.Confidence) (impact.DiffReport, error) {
		return impact.DiffReport{ChangedFiles: c.changed}, nil
	}
	live, err := Evaluate(context.Background(), Env{Policy: c.p, Reg: liveRegistry{reg}, RunID: run, Diff: diff})
	if err != nil {
		t.Fatalf("%s: every edge: %v", c.name, err)
	}
	rec := &recordingRegistry{Registry: reg}
	got, err := Evaluate(context.Background(), Env{Policy: c.p, Reg: rec, RunID: run, Diff: diff})
	if err != nil {
		t.Fatalf("%s: summaries: %v", c.name, err)
	}
	if rec.edgeReads != 0 {
		t.Fatalf("%s: the summaries were fresh, yet every edge was read", c.name)
	}
	if !reflect.DeepEqual(got, live) {
		t.Fatalf("%s: the summaries and every edge disagree\nsummaries:  %+v\nevery edge: %+v", c.name, got, live)
	}
	return got
}

// randomIndex publishes a random dependency graph through the registry's
// writer: files in nested directories, at the root and in Go test files;
// definitions and files' top-level code; every dependency kind and one that
// is not; every confidence; evidence in the source's file, in another file,
// or none. CommitRun sums its summaries. It returns the files' paths.
func randomIndex(t *testing.T, seed int64, nEdges int) (*registry.Registry, int64, []string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(seed))
	var paths []string
	for _, dir := range []string{"", "a", "a/b", "c", "d"} {
		for i := 0; i < 3; i++ {
			name := fmt.Sprintf("f%d.go", i)
			if i == 2 {
				name = "f_test.go"
			}
			if dir != "" {
				name = dir + "/" + name
			}
			paths = append(paths, name)
		}
	}
	type sym struct {
		id   int64
		file string
		top  bool
	}
	var syms []sym
	for _, p := range paths {
		fid, err := w.AddFile(ctx, &model.File{Path: p, Language: "go", ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 3; j++ {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "F" + strconv.Itoa(j),
				FQN: p + ":F" + strconv.Itoa(j), Range: model.Range{Start: model.Position{Line: 1 + 7*j}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			syms = append(syms, sym{id, p, false})
		}
		if rng.Intn(2) == 0 {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFile, Name: registry.FileCallerName(p),
				FQN: registry.FileCallerFQN(p), Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			syms = append(syms, sym{id, p, true})
		}
	}
	kinds := []model.EdgeKind{model.EdgeCalls, model.EdgeImports, model.EdgeReferences, model.EdgeExtends,
		model.EdgeImplements, model.EdgeInstantiates, model.EdgeReads}
	confs := []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
	for i := 0; i < nEdges; i++ {
		src, dst := syms[rng.Intn(len(syms))], syms[rng.Intn(len(syms))]
		if dst.top || dst.id == src.id {
			continue
		}
		conf := confs[rng.Intn(len(confs))]
		ev := model.Evidence{Source: model.SourceSourceCode}
		if conf == model.ConfidenceExact {
			ev.Source = model.SourceCompiler
		}
		switch rng.Intn(4) {
		case 0: // no evidence: the rules place it at its source
		case 1, 2:
			ev.FilePath, ev.Range.Start.Line = src.file, 1+rng.Intn(40)
		default:
			ev.FilePath, ev.Range.Start.Line = paths[rng.Intn(len(paths))], 1+rng.Intn(40)
		}
		e := model.Edge{SrcID: src.id, DstID: dst.id, Kind: kinds[rng.Intn(len(kinds))], Confidence: conf, Evidence: ev}
		if _, err := w.AddEdge(ctx, &e); err != nil {
			t.Fatal(err)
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
	return reg, run.ID, paths
}

// parityCases is every rule at every floor, with scopes, globs, kinds, both
// cycle levels and several sets of changed files.
func parityCases(paths []string) []parityCase {
	var cs []parityCase
	for _, floor := range []string{"", "low", "medium", "high", "exact"} {
		cs = append(cs,
			parityCase{name: "acyclic_packages " + floor, p: policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: floor}}},
			parityCase{name: "max_out_degree 0 " + floor, p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 0, MinConfidence: floor}}},
			parityCase{name: "max_out_degree 2 " + floor, p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 2, MinConfidence: floor}}},
			parityCase{name: "forbid_edge " + floor, p: policy.Policy{ForbidEdge: []policy.ForbidEdge{
				{From: "**", To: "**", MinConfidence: floor},
				{Name: "a never reaches c", From: "a/**", To: "c/**", Kinds: []string{"CALLS", "IMPORTS"}, MinConfidence: floor},
			}}},
		)
	}
	cs = append(cs,
		parityCase{name: "acyclic_packages in a", p: policy.Policy{Acyclic: &policy.AcyclicPackages{Scope: "a", MinConfidence: "low"}}},
		parityCase{name: "max_out_degree in a", p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Scope: "a", Limit: 1, MinConfidence: "low"}}},
		parityCase{name: "forbid_edge root files", p: policy.Policy{ForbidEdge: []policy.ForbidEdge{
			{From: "*.go", To: "a/b/**", Kinds: []string{"REFERENCES"}, MinConfidence: "low"}}}},
	)
	for _, level := range []string{policy.LevelPackage, policy.LevelFile} {
		cs = append(cs,
			parityCase{name: "no_new_cycles " + level + " one file", changed: []string{paths[4]},
				p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: level}}},
			parityCase{name: "no_new_cycles " + level + " two files", changed: []string{paths[0], paths[9]},
				p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: level}}},
			parityCase{name: "no_new_cycles " + level + " every file", changed: paths,
				p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: level}}},
		)
	}
	cs = append(cs, parityCase{name: "all", changed: paths[:5], p: policy.Policy{
		NoNewCycles:  &policy.NoNewCycles{},
		MaxOutDegree: &policy.MaxOutDegree{Limit: 1},
		ForbidEdge:   []policy.ForbidEdge{{From: "a/**", To: "**"}},
		Acyclic:      &policy.AcyclicPackages{},
	}})
	return cs
}

// Every rule says exactly what it says from every edge, on random graphs. The
// last graph is dense enough that forbid_edge passes its cap of 200 and
// no_new_cycles its cap of 20, so the notes are compared too.
func TestSummariesMatchTheLiveReadOnRandomGraphs(t *testing.T) {
	seen := map[string]int{}
	notes := map[string]bool{}
	for seed := int64(1); seed <= 6; seed++ {
		edges := 120
		if seed == 6 {
			edges = 1500
		}
		reg, run, paths := randomIndex(t, seed, edges)
		for _, c := range parityCases(paths) {
			res := evalBoth(t, reg, run, c)
			for _, v := range res.Violations {
				seen[v.Rule]++
			}
			for _, n := range res.Notes {
				notes[strings.SplitN(n, ":", 2)[0]] = true
			}
		}
	}
	for _, rule := range []string{policy.RuleAcyclic, policy.RuleNoNewCycles, policy.RuleMaxOutDegree, policy.RuleForbidEdge} {
		if seen[rule] == 0 {
			t.Errorf("no %s violation in any random graph: the comparison checked nothing for it", rule)
		}
	}
	for _, n := range []string{"forbid_edge #1 (** -> **)", "no_new_cycles"} {
		if !notes[n] {
			t.Errorf("no %q note in any random graph: the caps were not compared", n)
		}
	}
}

// The same on the synthetic index's shape (hubs, test files, every edge
// written in bench.go): the benchmark's own rules, and a diff naming
// bench.go, which puts every dependency in a changed file.
func TestSummariesMatchTheLiveReadOnTheSyntheticIndex(t *testing.T) {
	spec := captest.SyntheticSpec{Symbols: 6_000, LocalFan: 4, Hubs: 20, HubFan: 200, TestEvery: 20, Files: 200}
	deps, run, _ := captest.BuildSynthetic(t, spec)
	reg, ok := deps.Registry.(*registry.Registry)
	if !ok {
		t.Fatal("the synthetic fixture did not return the real registry")
	}
	forbid := []policy.ForbidEdge{
		{Name: "low packages never reach high ones", From: "pkg1*/**", To: "pkg9*/**"},
		{From: "pkg2*/**", To: "pkg3*/**", MinConfidence: "high"},
	}
	for _, c := range []parityCase{
		{name: "no_new_cycles", changed: []string{"pkg0/file0.go", "pkg5/file50.go"},
			p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}},
		{name: "no_new_cycles through every edge", changed: []string{"bench.go"},
			p: policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}},
		{name: "max_out_degree", p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 6}}},
		{name: "max_out_degree low", p: policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 6, MinConfidence: "low"}}},
		{name: "forbid_edge", p: policy.Policy{ForbidEdge: forbid}},
		{name: "acyclic_packages", p: policy.Policy{Acyclic: &policy.AcyclicPackages{}}},
		{name: "acyclic_packages high", p: policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "high"}}},
	} {
		evalBoth(t, reg, run, c)
	}
}

// The summaries are read only while they describe the run: not with a file
// touched since they were summed, not with the whole run marked for a sum,
// and again once an update or a full sum has caught up. Which read was used
// is one debug line.
func TestSummariesAreReadOnlyWhileTheyDescribeTheRun(t *testing.T) {
	ctx := context.Background()
	reg, run, _ := randomIndex(t, 7, 200)
	p := policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "low"}, MaxOutDegree: &policy.MaxOutDegree{Limit: 1}}
	check := func(when string, wantEdgeReads int) {
		t.Helper()
		var logs strings.Builder
		log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		rec := &recordingRegistry{Registry: reg}
		got, err := Evaluate(ctx, Env{Policy: p, Reg: rec, RunID: run, Log: log})
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if rec.summaryReads != 1 || rec.edgeReads != wantEdgeReads {
			t.Fatalf("%s: summaries opened %d times and every edge read %d times; want 1 and %d",
				when, rec.summaryReads, rec.edgeReads, wantEdgeReads)
		}
		live, err := Evaluate(ctx, Env{Policy: p, Reg: liveRegistry{reg}, RunID: run})
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if !reflect.DeepEqual(got, live) {
			t.Fatalf("%s: results differ\ngot:  %+v\nlive: %+v", when, got, live)
		}
		want := "read the dependency summaries"
		if wantEdgeReads == 1 {
			want = "read every edge"
		}
		if strings.Count(logs.String(), "policy:") != 1 || !strings.Contains(logs.String(), want) {
			t.Errorf("%s: debug log %q; want one line saying the rules %s", when, logs.String(), want)
		}
	}
	check("after the run was published", 0)

	syms, err := reg.Symbols(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddResolvedEdges(ctx, run, []model.Edge{{SrcID: syms[0].ID, DstID: syms[len(syms)-1].ID,
		Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
		Evidence: model.Evidence{FilePath: "zz.go", Range: model.Range{Start: model.Position{Line: 999}}, Source: model.SourceSourceCode}}}); err != nil {
		t.Fatal(err)
	}
	check("with a file touched since the sum", 1)
	if _, err := reg.UpdateFileRollup(ctx, run); err != nil {
		t.Fatal(err)
	}
	check("after the update", 0)
	if err := reg.MarkFileRollupStale(ctx, run); err != nil {
		t.Fatal(err)
	}
	check("with the whole run marked for a sum", 1)
	if err := reg.RefreshFileRollup(ctx, run); err != nil {
		t.Fatal(err)
	}
	check("after the full sum", 0)
}

// A run being written has no summaries yet (CommitRun sums them), and its
// writes record nothing in file_rollup_dirty, so it is read whole.
func TestAnUnpublishedRunIsReadWhole(t *testing.T) {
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
	var ids []int64
	for _, p := range []string{"a/x.go", "b/y.go"} {
		fid, err := w.AddFile(ctx, &model.File{Path: p, Language: "go", ContentHash: p})
		if err != nil {
			t.Fatal(err)
		}
		id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: "F", FQN: p + ":F",
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, e := range []model.Edge{
		{SrcID: ids[0], DstID: ids[1], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: model.Evidence{Source: model.SourceSourceCode}},
		{SrcID: ids[1], DstID: ids[0], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: model.Evidence{Source: model.SourceSourceCode}},
	} {
		if _, err := w.AddEdge(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rec := &recordingRegistry{Registry: reg}
	res, err := Evaluate(ctx, Env{Policy: policy.Policy{Acyclic: &policy.AcyclicPackages{}}, Reg: rec, RunID: run.ID})
	if err != nil {
		t.Fatal(err)
	}
	if rec.edgeReads != 1 || len(res.Violations) != 1 {
		t.Fatalf("an unpublished run: every edge read %d times, %d violations; want 1 and the a <-> b cycle", rec.edgeReads, len(res.Violations))
	}
}

// migrationsThrough is the build's migrations up to version last, so a test
// can write an index as that older build did.
func migrationsThrough(t *testing.T, last int) fs.FS {
	t.Helper()
	shipped := store.EmbeddedMigrations()
	entries, err := fs.ReadDir(shipped, ".")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, e := range entries {
		v, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			t.Fatal(err)
		}
		if v > last {
			continue
		}
		body, err := fs.ReadFile(shipped, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: body}
	}
	return out
}

// An index written by a v5 build has no summaries. Upgraded, its run is
// marked for a full sum, so the rules read every edge until the next index
// or resolve sums them, and say the same before and after.
func TestAnUpgradedIndexReadsEveryEdgeUntilItIsSummed(t *testing.T) {
	ctx := context.Background()
	restore := store.WithMigrationsForTesting(migrationsThrough(t, 5))
	t.Cleanup(restore)
	db, err := store.Open(ctx, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	// Written while uncommitted, as an index is, so the rollup triggers
	// recorded nothing; then published.
	for _, s := range []string{
		`INSERT INTO index_runs (id, status, started_unix) VALUES (1, 'indexing', 0)`,
		`INSERT INTO files (id, index_run_id, path, content_hash) VALUES (1, 1, 'a/x.go', 'a'), (2, 1, 'b/y.go', 'b')`,
		`INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
		 VALUES (1, 1, 1, 'function', 'X', 'a.X', 3, 'high', 'source_code'), (2, 1, 2, 'function', 'Y', 'b.Y', 5, 'high', 'source_code')`,
		`INSERT INTO edges (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, source)
		 VALUES (1, 1, 2, 'CALLS', 'high', 'a/x.go', 4, 'source_code'), (1, 2, 1, 'CALLS', 'high', 'b/y.go', 6, 'source_code')`,
		`UPDATE index_runs SET status = 'ready', committed = 1 WHERE id = 1`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed a v5 index: %v", err)
		}
	}
	restore()
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatalf("upgrade to v6: %v", err)
	}
	var marked int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM file_rollup_dirty WHERE index_run_id = 1 AND file_id = 0`).Scan(&marked); err != nil {
		t.Fatal(err)
	}
	if marked != 1 {
		t.Fatalf("the upgrade marked the published run %d times for a full sum; want 1", marked)
	}

	reg := registry.New(db)
	p := policy.Policy{Acyclic: &policy.AcyclicPackages{}}
	rec := &recordingRegistry{Registry: reg}
	before, err := Evaluate(ctx, Env{Policy: p, Reg: rec, RunID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rec.edgeReads != 1 || len(before.Violations) != 1 {
		t.Fatalf("upgraded: every edge read %d times, %d violations; want 1 and the a <-> b cycle", rec.edgeReads, len(before.Violations))
	}
	if err := reg.RefreshFileRollup(ctx, 1); err != nil {
		t.Fatal(err)
	}
	rec = &recordingRegistry{Registry: reg}
	after, err := Evaluate(ctx, Env{Policy: p, Reg: rec, RunID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rec.edgeReads != 0 || !reflect.DeepEqual(after, before) {
		t.Fatalf("summed: every edge read %d times; result\n%+v\nwant 0 and\n%+v", rec.edgeReads, after, before)
	}
}

// no_new_cycles reads its graph from summaries of policy.DependencyKinds,
// which is right only while its own kinds are that same set.
func TestCycleKindsAreTheDependencyKinds(t *testing.T) {
	if len(cycleKinds) != len(policy.DependencyKinds) {
		t.Fatalf("cycleKinds has %d kinds, policy.DependencyKinds %d", len(cycleKinds), len(policy.DependencyKinds))
	}
	for _, k := range policy.DependencyKinds {
		if !cycleKinds[model.EdgeKind(k)] {
			t.Errorf("%s is a dependency kind but not a cycle kind", k)
		}
	}
}
```

- [ ] **Step 2: Write the fixture-repository test.** Create `internal/pipeline/depsummary_test.go`:

```go
package pipeline

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	policycheck "github.com/satyendrakumarsingh/graphlume/internal/policy/check"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// depFixture is rollupFixture plus a package cycle (core <-> api through
// core/hooks.py), a root-level module with top-level code, and two modules in
// directories of their own that depend only on each other.
func depFixture() map[string]string {
	files := rollupFixture()
	files["core/hooks.py"] = "from api.routes import wire\n\ndef on_start():\n    return wire()\n"
	files["main.py"] = "from api.routes import wire\n\nwire()\n"
	files["lone/a.py"] = "from solo.b import fb\n\ndef fa():\n    return fb()\n"
	files["solo/b.py"] = "from lone.a import fa\n\ndef fb():\n    return fa()\n"
	return files
}

// depLiveRegistry hides the dependency summaries: Evaluate reads every edge.
type depLiveRegistry struct{ r *registry.Registry }

func (l depLiveRegistry) Files(ctx context.Context, run int64) ([]model.File, error) {
	return l.r.Files(ctx, run)
}
func (l depLiveRegistry) Symbols(ctx context.Context, run int64) ([]model.Symbol, error) {
	return l.r.Symbols(ctx, run)
}
func (l depLiveRegistry) Edges(ctx context.Context, run int64) ([]model.Edge, error) {
	return l.r.Edges(ctx, run)
}
func (l depLiveRegistry) TopLevelEdges(ctx context.Context, run int64) ([]registry.TopLevelEdge, error) {
	return l.r.TopLevelEdges(ctx, run)
}
func (l depLiveRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	return l.r.DependencyEdgeRefs(ctx, run, kinds)
}
func (l depLiveRegistry) FilePaths(ctx context.Context, run int64) (map[int64]string, error) {
	return l.r.FilePaths(ctx, run)
}
func (l depLiveRegistry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return l.r.SymbolNames(ctx, ids)
}

// depRecordingRegistry counts the reads of every edge.
type depRecordingRegistry struct {
	*registry.Registry
	edgeReads int
}

func (r *depRecordingRegistry) DependencyEdgeRefs(ctx context.Context, run int64, kinds []string) ([]registry.DependencyEdgeRef, error) {
	r.edgeReads++
	return r.Registry.DependencyEdgeRefs(ctx, run, kinds)
}

type depCase struct {
	name    string
	p       policy.Policy
	changed []string
}

func depCases() []depCase {
	changed := []string{"core/hooks.py", "api/routes.py", "main.py"}
	return []depCase{
		{"acyclic_packages", policy.Policy{Acyclic: &policy.AcyclicPackages{}}, nil},
		{"acyclic_packages low", policy.Policy{Acyclic: &policy.AcyclicPackages{MinConfidence: "low"}}, nil},
		{"max_out_degree", policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 0, MinConfidence: "low"}}, nil},
		{"forbid_edge", policy.Policy{ForbidEdge: []policy.ForbidEdge{
			{From: "core/**", To: "api/**"}, {From: "**", To: "**", MinConfidence: "low"}}}, nil},
		{"no_new_cycles package", policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}, changed},
		{"no_new_cycles file", policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelFile}}, changed},
	}
}

// depSummaryRows is every summary row of the run, readable and sorted.
func (h *harness) depSummaryRows() []string {
	h.t.Helper()
	rows, err := h.db.QueryContext(context.Background(), `
		SELECT 'dir ' || src_dir || ' -> ' || dst_dir || ' ' || rank_all || '/' || rank_nontest
		  FROM dep_dir_edges WHERE index_run_id = ?1
		UNION ALL
		SELECT 'fanout ' || s.fqn || '@' || sf.path || ' ' || f.n_low || '/' || f.n_medium || '/' || f.n_high || '/' || f.n_exact
		  FROM dep_symbol_fanout f JOIN symbols s ON s.id = f.src_id JOIN files sf ON sf.id = s.file_id
		 WHERE f.index_run_id = ?1
		UNION ALL
		SELECT 'file ' || f.path || ' in ' || d.dir || ' ' || d.is_test
		  FROM dep_file_dirs d JOIN files f ON f.id = d.file_id WHERE d.index_run_id = ?1`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func (h *harness) dirPair(from, to string) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM dep_dir_edges WHERE index_run_id = ? AND src_dir = ? AND dst_dir = ?`,
		h.runID, from, to).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// assertDepSummaries checks the summaries three ways: against the edges
// (VerifyDependencySummaries), through every rule against every edge, and
// against a full sum of the run, which it leaves in place.
func (h *harness) assertDepSummaries(when string) policycheck.Result {
	h.t.Helper()
	ctx := context.Background()
	diff, inUse, err := h.reg.VerifyDependencySummaries(ctx, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	if !inUse {
		h.t.Fatalf("%s: the summaries are not in use: a write is still recorded as pending", when)
	}
	if len(diff) > 0 {
		h.t.Fatalf("%s: the summaries disagree with the edges:\n%s", when, strings.Join(diff, "\n"))
	}
	var acyclic policycheck.Result
	for _, c := range depCases() {
		d := func(context.Context, model.Confidence) (impact.DiffReport, error) {
			return impact.DiffReport{ChangedFiles: c.changed}, nil
		}
		live, err := policycheck.Evaluate(ctx, policycheck.Env{Policy: c.p, Reg: depLiveRegistry{h.reg}, RunID: h.runID, Diff: d})
		if err != nil {
			h.t.Fatalf("%s, %s: every edge: %v", when, c.name, err)
		}
		rec := &depRecordingRegistry{Registry: h.reg}
		got, err := policycheck.Evaluate(ctx, policycheck.Env{Policy: c.p, Reg: rec, RunID: h.runID, Diff: d})
		if err != nil {
			h.t.Fatalf("%s, %s: summaries: %v", when, c.name, err)
		}
		if rec.edgeReads != 0 {
			h.t.Fatalf("%s, %s: the summaries were fresh, yet every edge was read", when, c.name)
		}
		if !reflect.DeepEqual(got, live) {
			h.t.Fatalf("%s, %s: the summaries and every edge disagree\nsummaries:  %+v\nevery edge: %+v", when, c.name, got, live)
		}
		if c.name == "acyclic_packages low" {
			acyclic = got
		}
	}
	kept := h.depSummaryRows()
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if full := h.depSummaryRows(); !reflect.DeepEqual(kept, full) {
		h.t.Fatalf("%s: the scoped update left\n%s\nand a full sum gives\n%s", when, strings.Join(kept, "\n"), strings.Join(full, "\n"))
	}
	return acyclic
}

// The summaries follow every write an index makes to a published run:
// resolve, a small change, two files deleted together that only depended on
// each other, a rename, and a change to most files.
func TestDependencySummariesFollowEveryWrite(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, depFixture())
	if err := h.reg.MarkFileRollupStale(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	h.resolveAll()
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	if h.dirPair("lone", "solo") == 0 || h.dirPair("solo", "lone") == 0 {
		t.Fatal("the fixture has no lone <-> solo dependency, so deleting it below would check nothing")
	}
	if res := h.assertDepSummaries("after resolve"); len(res.Violations) == 0 {
		t.Fatal("the fixture's package cycles are not reported, so the comparison above checked nothing")
	}

	h.write("api/routes.py", "from api.handlers import put\nfrom core.util import helper\n\ndef wire():\n    put()\n    helper()\n")
	h.write("jobs/weekly.py", "from core.model import Model\n\ndef run():\n    return Model().save()\n")
	h.syncResolving()
	h.assertDepSummaries("after a small change")

	h.remove("lone/a.py")
	h.remove("solo/b.py")
	h.syncResolving()
	if n := h.dirPair("lone", "solo") + h.dirPair("solo", "lone"); n != 0 {
		t.Fatalf("after deleting lone/a.py and solo/b.py, %d directory pairs between them remain", n)
	}
	h.assertDepSummaries("after deleting two files that only depended on each other")

	h.rename("core/hooks.py", "hooks/hooks.py")
	h.syncResolving()
	h.assertDepSummaries("after a rename")

	for i := 0; i < 20; i++ {
		h.write(fmt.Sprintf("misc/m%02d.py", i), fmt.Sprintf("from core.util import helper\n\ndef f%02d():\n    return helper()\n", i))
	}
	h.syncResolving()
	h.assertDepSummaries("after a change to most files")
}
```

- [ ] **Step 3: Confirm they fail for the right reason**

Run: `go vet ./internal/policy/check/ ./internal/pipeline/ 2>&1 | head -20`
Expected: compile errors only, naming the API that does not exist yet: `DependencySummaries`, `VerifyDependencySummaries`, `dependencySummarySource`, unknown field `Log` in `Env`. Leave both files uncommitted.

---

### Task 5: Migration 0006

**Files:**
- Create: `internal/store/dep_summaries_schema_test.go`
- Create: `internal/store/migrations/0006_dep_summaries.sql`

- [ ] **Step 1: Write the failing test.** Create `internal/store/dep_summaries_schema_test.go`:

```go
package store

import (
	"context"
	"errors"
	"testing"
)

// TestMigration0006UpDown verifies v5 -> v6 adds the dependency summaries,
// marks every published run (and only those) for a full sum so the policy
// rules read the edges until the next refresh, and that a v5 build refuses
// the upgraded index.
func TestMigration0006UpDown(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	onlyMigrations(t, 5)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if v, _ := SchemaVersion(ctx, db.DB); v != 5 {
		t.Fatalf("v5 build wrote schema v%d", v)
	}
	if tableExists(t, db, "dep_dir_edges") {
		t.Fatal("the v5 schema already has dep_dir_edges")
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, committed, started_unix) VALUES(1, 'ready', 1, 0)`,
		`INSERT INTO index_runs(id, status, started_unix) VALUES(2, 'indexing', 0)`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	latest, err := LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest < 6 {
		t.Fatalf("this build ships schema v%d; the dependency summaries are v6", latest)
	}
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil {
		t.Fatalf("upgrade to v6: %v", err)
	}
	if len(applied) == 0 || applied[0] != 6 {
		t.Fatalf("applied %v, want v6 first", applied)
	}
	for _, table := range []string{"dep_file_dirs", "dep_dir_edges", "dep_symbol_fanout"} {
		if !tableExists(t, db, table) {
			t.Fatalf("the upgrade did not create %s", table)
		}
	}

	rows, err := db.QueryContext(ctx, `SELECT index_run_id, file_id FROM file_rollup_dirty ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	var marks [][2]int64
	for rows.Next() {
		var m [2]int64
		if err := rows.Scan(&m[0], &m[1]); err != nil {
			t.Fatal(err)
		}
		marks = append(marks, m)
	}
	_ = rows.Close()
	if len(marks) != 1 || marks[0] != [2]int64{1, 0} {
		t.Fatalf("file_rollup_dirty after the upgrade: %v; want the whole-run mark on the published run only", marks)
	}

	for _, bad := range []string{
		`INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest) VALUES (1, 'a', 'a', 3, 3)`,
		`INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest) VALUES (1, 'a', 'b', 0, 0)`,
		`INSERT INTO dep_file_dirs (file_id, index_run_id, dir, is_test) VALUES (7, 1, 'a', 2)`,
	} {
		if _, err := db.ExecContext(ctx, bad); err == nil {
			t.Errorf("accepted a row the schema must refuse: %s", bad)
		}
	}
	if again, err := Migrate(ctx, db.DB, fixedClock()); err != nil || len(again) != 0 {
		t.Fatalf("re-running Migrate applied %v (%v); want nothing", again, err)
	}

	onlyMigrations(t, 5)
	var newer *ErrSchemaNewer
	if _, err := Migrate(ctx, db.DB, fixedClock()); !errors.As(err, &newer) {
		t.Fatalf("v5 migrating v6 index = %v, want ErrSchemaNewer", err)
	}
	if err := CheckVersion(ctx, db.DB); !errors.As(err, &newer) {
		t.Fatalf("v5 reading v6 index = %v, want ErrSchemaNewer", err)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test -count=1 -run TestMigration0006UpDown ./internal/store/`
Expected: FAIL: `this build ships schema v5; the dependency summaries are v6`.

- [ ] **Step 3: Write the migration.** Create `internal/store/migrations/0006_dep_summaries.sql`:

```sql
-- 0006_dep_summaries: the dependency graph summed for the whole-graph policy
-- rules (acyclic_packages, no_new_cycles, max_out_degree, forbid_edge).
--
-- Those rules read every dependency edge of the index, hundreds of thousands
-- on a large tree, to report a handful: about a second on 100,000 symbols.
-- What they decide on is far smaller: the strongest dependency between two
-- directories, and how many distinct definitions one definition depends on.
-- These tables hold exactly that, kept with the file rollups (file_edges), so
-- a check reads thousands of rows and then the edges of what it reports.
--
-- "Dependency" is policy.DependencyKinds: CALLS, EXTENDS, IMPLEMENTS,
-- IMPORTS, INSTANTIATES, REFERENCES. Ranks are model.Confidence.Rank: exact
-- 4, high 3, medium 2, low 1. Changing either needs a migration that marks
-- every run for a full sum, as this one does.
--
-- MAINTENANCE. Rewritten whole with file_edges (registry.RefreshFileRollup,
-- CommitRun), and for the touched files only in registry.UpdateFileRollup,
-- in the same transaction. The rules read them only while the run is
-- published and file_rollup_dirty holds no row for it (registry.
-- DependencySummaries); otherwise they read every edge, which is correct and
-- slower. `graphlume doctor --verify-index` compares them with the edges.

-- The directory of each file of a run, and whether it is a Go test file, as
-- the rules compute them from its path (filepath.ToSlash, then path.Dir,
-- which also cleans: "a//b.go" is in "a", a root-level file in "."). SQL
-- cannot clean a path, so the directory is computed in Go when the rollup is
-- written and the sums below join it.
--
-- No foreign key to files, on purpose: when a file is deleted its row stays
-- until the next rollup update has read the directory it was in (nothing
-- else still knows it) and summed that directory again; the update then
-- removes the row. A file with no path is not in the rules' graph and has no
-- row.
CREATE TABLE dep_file_dirs (
    file_id      INTEGER PRIMARY KEY,
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    dir          TEXT    NOT NULL,
    is_test      INTEGER NOT NULL CHECK (is_test IN (0,1))
);
-- The files of a directory, for the scoped update; also the run's foreign-key
-- index.
CREATE INDEX idx_dep_file_dirs_run_dir ON dep_file_dirs (index_run_id, dir);

-- One row per ordered pair of different directories with a dependency from a
-- file of the first to a file of the second: rank_all is the strongest such
-- dependency, rank_nontest the strongest whose source file does not end in
-- _test.go (0 when every one does; acyclic_packages ignores those, as go
-- builds a package's tests as a separate unit). No evidence: the rules read
-- the edges of the pairs they report.
CREATE TABLE dep_dir_edges (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    src_dir      TEXT    NOT NULL,
    dst_dir      TEXT    NOT NULL,
    rank_all     INTEGER NOT NULL CHECK (rank_all BETWEEN 1 AND 4),
    rank_nontest INTEGER NOT NULL CHECK (rank_nontest BETWEEN 0 AND 4),
    CHECK (src_dir <> dst_dir),
    PRIMARY KEY (index_run_id, src_dir, dst_dir)
) WITHOUT ROWID;

-- For each definition with a dependency, how many distinct definitions it
-- depends on through an edge of at least each rank (n_low counts every
-- target, n_exact those reached by an exact edge). Two definitions of one
-- file count, unlike in file_edges. Distinct targets do not add up across
-- ranks, so each floor has its own count. A deleted definition takes its row
-- with it.
CREATE TABLE dep_symbol_fanout (
    index_run_id INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    src_id       INTEGER NOT NULL REFERENCES symbols(id) ON DELETE CASCADE,
    n_low        INTEGER NOT NULL,
    n_medium     INTEGER NOT NULL,
    n_high       INTEGER NOT NULL,
    n_exact      INTEGER NOT NULL,
    CHECK (n_low > 0 AND n_low >= n_medium AND n_medium >= n_high AND n_high >= n_exact AND n_exact >= 0),
    PRIMARY KEY (index_run_id, src_id)
) WITHOUT ROWID;
-- max_out_degree's default floor; the other floors scan this narrow table.
CREATE INDEX idx_dep_symbol_fanout_medium ON dep_symbol_fanout (index_run_id, n_medium);
-- Foreign-key index: the primary key leads with the run, and a symbol's
-- cascade knows only its id (as idx_edges_src_fk).
CREATE INDEX idx_dep_symbol_fanout_src_fk ON dep_symbol_fanout (src_id);

-- An upgraded index has no summaries yet: mark its published run for a full
-- sum. Until the next `graphlume index` or `graphlume resolve` sums it, the
-- rules read every edge.
INSERT OR IGNORE INTO file_rollup_dirty (index_run_id, file_id)
SELECT id, 0 FROM index_runs WHERE committed = 1;
```

- [ ] **Step 4: Run the store tests**

Run: `go test -count=1 ./internal/store/`
Expected: `ok` — `TestMigration0006UpDown`, the unchanged `TestMigration0005UpDown` (it now applies `[5 6]`; `applied[0] == 5` and the refusal still hold) and the fresh/upgrade/idempotent/interrupted tests.

- [ ] **Step 5: Commit**

```bash
git add internal/store/migrations/0006_dep_summaries.sql internal/store/dep_summaries_schema_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "store: schema v6 keeps the dependency graph summed for the policy rules

dep_dir_edges holds the strongest dependency between two directories, over
all sources and over non-test ones; dep_symbol_fanout each definition's
distinct targets at each confidence floor; dep_file_dirs each file's
directory as the rules compute it, kept past a file's deletion so the
update can sum its directory again. An upgraded index's published run is
marked for a full sum, so its rules read the edges until then."
```

---

### Task 6: Keep the summaries with the file rollups, and verify them

**Files:**
- Modify: `internal/registry/dataaccess.go` (`filePaths`, ~269-285)
- Modify: `internal/registry/depedges.go` (`DependencyEdgeRefs`)
- Create: `internal/registry/depsummary.go`
- Create: `internal/registry/depsummary_write.go`
- Modify: `internal/registry/filerollup.go`
- Create: `internal/registry/depsummary_test.go`

- [ ] **Step 1: Write the failing tests.** Create `internal/registry/depsummary_test.go`:

```go
package registry

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// depRun is a published run for the summary tests: directories with a
// root-level file, a Go test file and a path written with a doubled slash;
// definitions and a file's top-level code; dependencies of every confidence,
// one without evidence, and one that is not a dependency kind. Twenty-four
// filler files keep a one-file change under rollupFullShare.
type depRun struct {
	t    *testing.T
	r    *Registry
	db   *store.DB
	run  int64
	sym  map[string]int64
	file map[string]int64
}

func newDepRun(t *testing.T) *depRun {
	t.Helper()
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
	d := &depRun{t: t, r: r, db: db, run: run.ID, sym: map[string]int64{}, file: map[string]int64{}}
	type fileSpec struct {
		path string
		syms []string
	}
	files := []fileSpec{
		{"lone/a.go", []string{"A"}}, {"solo/b.go", []string{"B"}}, {"core/c.go", []string{"C", "C2"}},
		{"core/c_test.go", []string{"TestC"}}, {"main.go", []string{"Main"}}, {"e//u.go", []string{"U"}},
	}
	for i := 0; i < 24; i++ {
		files = append(files, fileSpec{fmt.Sprintf("misc/m%02d.go", i), []string{fmt.Sprintf("M%02d", i)}})
	}
	for _, f := range files {
		fid, err := w.AddFile(ctx, &model.File{Path: f.path, Language: "go", ContentHash: f.path})
		if err != nil {
			t.Fatal(err)
		}
		d.file[f.path] = fid
		for i, name := range f.syms {
			id, err := w.AddSymbol(ctx, &model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: f.path + ":" + name,
				Range: model.Range{Start: model.Position{Line: 3 + 10*i}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
			if err != nil {
				t.Fatal(err)
			}
			d.sym[name] = id
		}
	}
	top, err := w.AddSymbol(ctx, &model.Symbol{FileID: d.file["main.go"], Kind: model.KindFile, Name: FileCallerName("main.go"),
		FQN: FileCallerFQN("main.go"), Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode})
	if err != nil {
		t.Fatal(err)
	}
	d.sym["top"] = top
	for _, e := range []model.Edge{
		d.edge("A", "B", model.EdgeCalls, model.ConfidenceHigh, "lone/a.go", 4),
		d.edge("B", "A", model.EdgeCalls, model.ConfidenceMedium, "solo/b.go", 4),
		d.edge("TestC", "A", model.EdgeCalls, model.ConfidenceExact, "core/c_test.go", 4),
		d.edge("top", "C", model.EdgeImports, model.ConfidenceHigh, "", 0),
		d.edge("C", "U", model.EdgeReferences, model.ConfidenceLow, "core/c.go", 4),
		d.edge("C", "U", model.EdgeCalls, model.ConfidenceMedium, "core/c.go", 5),
		d.edge("C", "C2", model.EdgeCalls, model.ConfidenceHigh, "core/c.go", 6),
		d.edge("C", "B", model.EdgeReads, model.ConfidenceHigh, "core/c.go", 7),
	} {
		if _, err := w.AddEdge(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return d
}

// edge is a relationship between two of the run's definitions, written at
// file:line ("" for none).
func (d *depRun) edge(src, dst string, kind model.EdgeKind, conf model.Confidence, file string, line int) model.Edge {
	source := model.SourceSourceCode
	if conf == model.ConfidenceExact {
		source = model.SourceCompiler
	}
	return model.Edge{SrcID: d.sym[src], DstID: d.sym[dst], Kind: kind, Confidence: conf,
		Evidence: model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: line}}, Source: source}}
}

// summaryRows is every summary row of the run, readable and sorted, without
// the filler files' directories.
func (d *depRun) summaryRows() []string {
	d.t.Helper()
	rows, err := d.db.QueryContext(context.Background(), `
		SELECT 'dir ' || src_dir || ' -> ' || dst_dir || ' ' || rank_all || '/' || rank_nontest
		  FROM dep_dir_edges WHERE index_run_id = ?1
		UNION ALL
		SELECT 'fanout ' || s.name || ' ' || f.n_low || '/' || f.n_medium || '/' || f.n_high || '/' || f.n_exact
		  FROM dep_symbol_fanout f JOIN symbols s ON s.id = f.src_id WHERE f.index_run_id = ?1
		UNION ALL
		SELECT 'file ' || f.path || ' in ' || fd.dir || CASE fd.is_test WHEN 1 THEN ' (test)' ELSE '' END
		  FROM dep_file_dirs fd JOIN files f ON f.id = fd.file_id
		 WHERE fd.index_run_id = ?1 AND f.path NOT LIKE 'misc/%'`, d.run)
	if err != nil {
		d.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			d.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		d.t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// assertMatchesTheEdges fails unless the summaries are in use, agree with a
// recompute from the edges, and equal a full sum (which it leaves in place).
func (d *depRun) assertMatchesTheEdges(when string) {
	d.t.Helper()
	ctx := context.Background()
	diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run)
	if err != nil {
		d.t.Fatal(err)
	}
	if !inUse {
		d.t.Fatalf("%s: the summaries are not in use", when)
	}
	if len(diff) > 0 {
		d.t.Fatalf("%s: the summaries disagree with the edges:\n%s", when, strings.Join(diff, "\n"))
	}
	kept := d.summaryRows()
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		d.t.Fatal(err)
	}
	if full := d.summaryRows(); !reflect.DeepEqual(kept, full) {
		d.t.Fatalf("%s: the scoped update left\n%s\nand a full sum gives\n%s", when, strings.Join(kept, "\n"), strings.Join(full, "\n"))
	}
}

func (d *depRun) contains(rows []string, want ...string) {
	d.t.Helper()
	have := map[string]bool{}
	for _, r := range rows {
		have[r] = true
	}
	for _, w := range want {
		if !have[w] {
			d.t.Errorf("missing %q in\n%s", w, strings.Join(rows, "\n"))
		}
	}
}

func (d *depRun) lacks(rows []string, prefixes ...string) {
	d.t.Helper()
	for _, r := range rows {
		for _, p := range prefixes {
			if strings.HasPrefix(r, p) {
				d.t.Errorf("unexpected %q", r)
			}
		}
	}
}

// dirOf is filepath.ToSlash then path.Dir, as rules.go computes a package.
func TestDirOfIsTheRulesDirectory(t *testing.T) {
	for _, c := range []struct {
		path, dir string
		test      bool
	}{
		{"a/b.go", "a", false}, {"x.go", ".", false}, {"a//b.go", "a", false}, {"./a/x.go", "a", false},
		{"a/../b/x_test.go", "b", true}, {"/abs/f.go", "/abs", false}, {"a/b/", "a/b", false},
	} {
		dir, test, ok := dirOf(c.path)
		if !ok || dir != c.dir || test != c.test || dir != path.Dir(filepath.ToSlash(c.path)) {
			t.Errorf("dirOf(%q) = %q, %v, %v; want %q, %v, true", c.path, dir, test, ok, c.dir, c.test)
		}
	}
	if _, _, ok := dirOf(""); ok {
		t.Error("dirOf(\"\") is ok; a file with no path is not in the rules' graph")
	}
}

// A published run's summaries, row by row.
func TestDependencySummariesOfAPublishedRun(t *testing.T) {
	d := newDepRun(t)
	want := []string{
		"dir . -> core 3/3",
		"dir core -> e 2/2",
		"dir core -> lone 4/0",
		"dir lone -> solo 3/3",
		"dir solo -> lone 2/2",
		"fanout (top level of main.go) 1/1/1/0",
		"fanout A 1/1/1/0",
		"fanout B 1/1/0/0",
		"fanout C 2/2/1/0",
		"fanout TestC 1/1/1/1",
		"file core/c.go in core",
		"file core/c_test.go in core (test)",
		"file e//u.go in e",
		"file lone/a.go in lone",
		"file main.go in .",
		"file solo/b.go in solo",
	}
	if got := d.summaryRows(); !reflect.DeepEqual(got, want) {
		t.Fatalf("summaries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	d.assertMatchesTheEdges("after publishing")
}

// A replaced file's old dependencies leave the summaries, inbound ones
// included (top's import of C), and its new ones come in, by the scoped
// update.
func TestDependencySummariesFollowAReplacedFile(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	if err := d.r.ReplaceFile(ctx, d.run, &model.File{Path: "core/c.go", Language: "go", ContentHash: "c2"},
		[]model.Symbol{{ID: -1, Kind: model.KindFunction, Name: "C", FQN: "core/c.go:C",
			Range: model.Range{Start: model.Position{Line: 3}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}},
		[]model.Edge{{SrcID: -1, DstID: d.sym["B"], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
			Evidence: model.Evidence{FilePath: "core/c.go", Range: model.Range{Start: model.Position{Line: 4}}, Source: model.SourceSourceCode}}},
		AllowCommittedRun()); err != nil {
		t.Fatal(err)
	}
	full, err := d.r.UpdateFileRollup(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	if full {
		t.Fatal("a one-file change rewrote the whole rollup; this test is about the scoped update")
	}
	rows := d.summaryRows()
	d.contains(rows, "dir core -> solo 3/3", "dir core -> lone 4/0", "fanout C 1/1/1/0")
	d.lacks(rows, "dir core -> e", "dir . -> core", "fanout (top level of main.go)", "fanout C2")
	d.assertMatchesTheEdges("after replacing core/c.go")
}

// Two files in directories of their own that depend only on each other,
// deleted in one pass: no file still in the run is touched, and their
// directories are known only from the rows dep_file_dirs kept for them.
func TestDependencySummariesForgetFilesDeletedTogether(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	ids := map[string]int64{}
	for _, f := range []struct{ path, name string }{{"x/p.go", "P"}, {"y/q.go", "Q"}} {
		if err := d.r.ReplaceFile(ctx, d.run, &model.File{Path: f.path, Language: "go", ContentHash: f.path},
			[]model.Symbol{{ID: -1, Kind: model.KindFunction, Name: f.name, FQN: f.path + ":" + f.name,
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}, nil, AllowCommittedRun()); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := d.db.QueryRowContext(ctx, `SELECT id FROM symbols WHERE index_run_id = ? AND name = ?`, d.run, f.name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[f.name] = id
	}
	ev := func(file string) model.Evidence {
		return model.Evidence{FilePath: file, Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceSourceCode}
	}
	if _, err := d.r.AddResolvedEdges(ctx, d.run, []model.Edge{
		{SrcID: ids["P"], DstID: ids["Q"], Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: ev("x/p.go")},
		{SrcID: ids["Q"], DstID: ids["P"], Kind: model.EdgeCalls, Confidence: model.ConfidenceMedium, Evidence: ev("y/q.go")},
	}); err != nil {
		t.Fatal(err)
	}
	if full, err := d.r.UpdateFileRollup(ctx, d.run); err != nil || full {
		t.Fatalf("UpdateFileRollup = %v, %v; want the scoped update", full, err)
	}
	d.contains(d.summaryRows(), "dir x -> y 3/3", "dir y -> x 2/2")
	d.assertMatchesTheEdges("after adding x/p.go and y/q.go")

	for _, p := range []string{"x/p.go", "y/q.go"} {
		if err := d.r.DeleteFile(ctx, d.run, p, AllowCommittedRun()); err != nil {
			t.Fatal(err)
		}
	}
	var touched int
	if err := d.db.QueryRowContext(ctx, `SELECT count(*) FROM file_rollup_dirty t JOIN files f ON f.id = t.file_id
		WHERE t.index_run_id = ?`, d.run).Scan(&touched); err != nil {
		t.Fatal(err)
	}
	if touched != 0 {
		t.Fatalf("%d files still in the run are touched; this test is about the case where none is", touched)
	}
	if full, err := d.r.UpdateFileRollup(ctx, d.run); err != nil || full {
		t.Fatalf("UpdateFileRollup = %v, %v; want the scoped update", full, err)
	}
	d.lacks(d.summaryRows(), "dir x", "dir y", "fanout P", "fanout Q", "file x/", "file y/")
	d.assertMatchesTheEdges("after deleting x/p.go and y/q.go together")
}

// A first index sets indexes and triggers aside while it loads. The
// summaries' indexes serve a foreign key and the scoped update, so they are
// not among them, and the rollup triggers the summaries rely on are restored
// with the rest (TestDeferAndRestoreReturnTheSchemaExactly).
func TestBulkLoadKeepsTheDependencySummaryIndexes(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	during := schemaObjects(t, db.DB)
	for _, name := range []string{"idx_dep_file_dirs_run_dir", "idx_dep_symbol_fanout_medium", "idx_dep_symbol_fanout_src_fk"} {
		if _, ok := during[name]; !ok {
			t.Errorf("index %s was set aside for the load", name)
		}
	}
	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
}

// VerifyDependencySummaries finds a row no edge stands for, and does not
// compare summaries no rule reads.
func TestVerifyDependencySummariesFindsAStaleRow(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	if _, err := d.db.ExecContext(ctx, `UPDATE dep_dir_edges SET rank_all = 1 WHERE index_run_id = ? AND src_dir = 'lone'`, d.run); err != nil {
		t.Fatal(err)
	}
	diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run)
	if err != nil || !inUse || len(diff) != 1 || !strings.Contains(diff[0], "lone -> solo") {
		t.Fatalf("VerifyDependencySummaries = %q, %v, %v; want one line about lone -> solo", diff, inUse, err)
	}
	if err := d.r.MarkFileRollupStale(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if diff, inUse, err := d.r.VerifyDependencySummaries(ctx, d.run); err != nil || inUse || diff != nil {
		t.Fatalf("with the run marked for a sum: %q, %v, %v; want nothing compared", diff, inUse, err)
	}
}
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test -count=1 -run 'DirOf|DependencySummaries|BulkLoadKeeps|VerifyDependency' ./internal/registry/`
Expected: FAIL to compile: `undefined: dirOf`, `d.r.VerifyDependencySummaries undefined`.

- [ ] **Step 3: Read file paths through a transaction.** In `internal/registry/dataaccess.go`, replace `filePaths` with:

```go
func (r *Registry) filePaths(ctx context.Context, runID int64) (map[int64]string, error) {
	return filePathsFrom(ctx, r.db, runID)
}

// filePathsFrom is filePaths through q, a connection or a transaction.
func filePathsFrom(ctx context.Context, q rowsQuerier, runID int64) (map[int64]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, path FROM files WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: read file paths: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			return nil, err
		}
		out[id] = path
	}
	return out, rows.Err()
}
```

- [ ] **Step 4: Read dependency edges through a transaction.** In `internal/registry/depedges.go`, replace the whole of `DependencyEdgeRefs` with:

```go
// DependencyEdgeRefs returns the run's edges of the given kinds with their
// ends' files, in one query joined only to symbols. Kind, confidence and
// evidence file repeat across edges, so each distinct value is kept once.
func (r *Registry) DependencyEdgeRefs(ctx context.Context, runID int64, kinds []string) ([]DependencyEdgeRef, error) {
	return dependencyEdgeRefs(ctx, r.db, runID, kinds)
}

// dependencyEdgeRefs is DependencyEdgeRefs through q, a connection or a
// transaction.
func dependencyEdgeRefs(ctx context.Context, q rowsQuerier, runID int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(kinds)+1)
	args = append(args, runID)
	for _, k := range kinds {
		args = append(args, k)
	}
	query := `
		SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
		       ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
		  FROM edges e
		  JOIN symbols ss ON ss.id = e.src_id
		  JOIN symbols ds ON ds.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edge refs: %w", err)
	}
	out, err := scanEdgeRefs(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: dependency edge refs: %w", err)
	}
	return out, nil
}

// scanEdgeRefs reads rows of (src_id, dst_id, kind, confidence,
// evidence_file, evidence_line, source is top level, source file_id, source
// start_line, target file_id) and closes them. keep, when set, sees every
// edge and may fill it in; an edge it refuses is left out.
func scanEdgeRefs(rows *sql.Rows, keep func(*DependencyEdgeRef) bool) ([]DependencyEdgeRef, error) {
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
			return nil, fmt.Errorf("scan: %w", err)
		}
		d.Kind, d.Confidence, d.EvidenceFile = model.EdgeKind(intern(kind)), model.Confidence(intern(conf)), intern(evidence)
		if keep != nil && !keep(&d) {
			continue
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
```

- [ ] **Step 5: The read transaction, the directory rule and the verification.** Create `internal/registry/depsummary.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

// Dependency summaries (migration 0006): the dependency graph summed for the
// whole-graph policy rules. dep_file_dirs holds each file's directory as the
// rules compute it, dep_dir_edges the strongest dependency between two
// directories, dep_symbol_fanout each definition's distinct targets at each
// floor. They are kept with the file rollups (depsummary_write.go) and read
// only while they describe the run (DependencySummaries.Fresh).

// dirOf is a file's directory and whether it is a Go test file, exactly as
// the policy rules compute them from its path: slash form, then path.Dir,
// which also cleans ("a//b.go" is in "a", a root-level file in "."). ok is
// false for an empty path, which the rules leave out of their graph.
func dirOf(p string) (dir string, test, ok bool) {
	s := filepath.ToSlash(p)
	if s == "" {
		return "", false, false
	}
	return path.Dir(s), strings.HasSuffix(s, "_test.go"), true
}

// DependencySummaries is one read transaction over a run's dependency
// summaries: every read through it sees the same snapshot, the freshness
// check included. Close it when done. On an in-memory store, which has one
// connection, nothing else can read the index while it is open.
type DependencySummaries struct {
	tx    *sql.Tx
	runID int64
	fresh bool
}

// DependencySummaries opens a read transaction on the run's summaries and
// records whether they describe its edges: the run is the published one and
// file_rollup_dirty holds no row for it (no touched file, and no whole-run
// mark, which migration 0006 sets on the run it upgrades). An unpublished run
// is never fresh: its writes are not recorded, and it is summed when
// CommitRun publishes it. A caller reads the edges when Fresh is false.
func (r *Registry) DependencySummaries(ctx context.Context, runID int64) (*DependencySummaries, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("registry: dependency summaries: begin: %w", err)
	}
	var fresh bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM index_runs WHERE id = ?1 AND committed = 1)
		   AND NOT EXISTS (SELECT 1 FROM file_rollup_dirty WHERE index_run_id = ?1)`, runID).Scan(&fresh); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("registry: dependency summaries: freshness: %w", err)
	}
	return &DependencySummaries{tx: tx, runID: runID, fresh: fresh}, nil
}

// Fresh reports whether the summaries describe the run's edges.
func (s *DependencySummaries) Fresh() bool { return s.fresh }

// Close ends the read transaction.
func (s *DependencySummaries) Close() error { return s.tx.Rollback() }

// FilePaths is the path of every file of the run, keyed by id.
func (s *DependencySummaries) FilePaths(ctx context.Context) (map[int64]string, error) {
	return filePathsFrom(ctx, s.tx, s.runID)
}

// DirEdge is one row of dep_dir_edges: the strongest dependency from a file
// of directory Src to a file of directory Dst, over every source file
// (RankAll) and over those that are not Go test files (RankNonTest, 0 when
// none). Ranks are model.Confidence.Rank.
type DirEdge struct {
	Src, Dst             string
	RankAll, RankNonTest int
}

// DirEdges is every directory pair of the run.
func (s *DependencySummaries) DirEdges(ctx context.Context) ([]DirEdge, error) {
	rows, err := s.tx.QueryContext(ctx,
		`SELECT src_dir, dst_dir, rank_all, rank_nontest FROM dep_dir_edges WHERE index_run_id = ?`, s.runID)
	if err != nil {
		return nil, fmt.Errorf("registry: directory dependencies: %w", err)
	}
	defer rows.Close()
	var out []DirEdge
	for rows.Next() {
		var d DirEdge
		if err := rows.Scan(&d.Src, &d.Dst, &d.RankAll, &d.RankNonTest); err != nil {
			return nil, fmt.Errorf("registry: directory dependencies: scan: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// VerifyDependencySummaries recomputes the run's summaries in Go from its
// dependency edges, read the way the policy rules read them, and lists every
// stored row that disagrees, sorted. inUse is false, and nothing is
// compared, when the summaries do not describe the run (see Fresh): the
// rules do not read them then.
func (r *Registry) VerifyDependencySummaries(ctx context.Context, runID int64) (diff []string, inUse bool, err error) {
	s, err := r.DependencySummaries(ctx, runID)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = s.Close() }()
	if !s.Fresh() {
		return nil, false, nil
	}
	refs, err := dependencyEdgeRefs(ctx, s.tx, runID, policy.DependencyKinds)
	if err != nil {
		return nil, true, err
	}
	paths, err := filePathsFrom(ctx, s.tx, runID)
	if err != nil {
		return nil, true, err
	}

	type dirPair struct{ src, dst string }
	type ranks struct{ all, nontest int }
	liveDirs := map[dirPair]ranks{}
	liveFan := map[int64]map[int64]int{} // source -> target -> strongest rank
	for _, e := range refs {
		sd, test, ok1 := dirOf(paths[e.SrcFileID])
		dd, _, ok2 := dirOf(paths[e.DstFileID])
		rank := e.Confidence.Rank()
		if !ok1 || !ok2 || rank == 0 {
			continue
		}
		to := liveFan[e.SrcID]
		if to == nil {
			to = map[int64]int{}
			liveFan[e.SrcID] = to
		}
		to[e.DstID] = max(to[e.DstID], rank)
		if sd == dd {
			continue
		}
		k := dirPair{sd, dd}
		cur := liveDirs[k]
		cur.all = max(cur.all, rank)
		if !test {
			cur.nontest = max(cur.nontest, rank)
		}
		liveDirs[k] = cur
	}

	kept, err := s.DirEdges(ctx)
	if err != nil {
		return nil, true, err
	}
	for _, d := range kept {
		k := dirPair{d.Src, d.Dst}
		live, ok := liveDirs[k]
		switch {
		case !ok:
			diff = append(diff, fmt.Sprintf("dep_dir_edges %s -> %s: kept %d/%d, no such dependency", d.Src, d.Dst, d.RankAll, d.RankNonTest))
		case live.all != d.RankAll || live.nontest != d.RankNonTest:
			diff = append(diff, fmt.Sprintf("dep_dir_edges %s -> %s: kept %d/%d, live %d/%d", d.Src, d.Dst, d.RankAll, d.RankNonTest, live.all, live.nontest))
		}
		delete(liveDirs, k)
	}
	for k, live := range liveDirs {
		diff = append(diff, fmt.Sprintf("dep_dir_edges %s -> %s: missing, live %d/%d", k.src, k.dst, live.all, live.nontest))
	}

	// counts is n_low, n_medium, n_high, n_exact of a definition's targets.
	counts := func(to map[int64]int) [4]int {
		var c [4]int
		for _, rank := range to {
			for i := 0; i < rank && i < 4; i++ {
				c[i]++
			}
		}
		return c
	}
	rows, err := s.tx.QueryContext(ctx,
		`SELECT src_id, n_low, n_medium, n_high, n_exact FROM dep_symbol_fanout WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, true, fmt.Errorf("registry: verify fan-out: %w", err)
	}
	for rows.Next() {
		var id int64
		var c [4]int
		if err := rows.Scan(&id, &c[0], &c[1], &c[2], &c[3]); err != nil {
			_ = rows.Close()
			return nil, true, fmt.Errorf("registry: verify fan-out: scan: %w", err)
		}
		to, ok := liveFan[id]
		switch {
		case !ok:
			diff = append(diff, fmt.Sprintf("dep_symbol_fanout %d: kept %v, no dependency", id, c))
		case counts(to) != c:
			diff = append(diff, fmt.Sprintf("dep_symbol_fanout %d: kept %v, live %v", id, c, counts(to)))
		}
		delete(liveFan, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, true, fmt.Errorf("registry: verify fan-out: %w", err)
	}
	_ = rows.Close()
	for id, to := range liveFan {
		diff = append(diff, fmt.Sprintf("dep_symbol_fanout %d: missing, live %v", id, counts(to)))
	}
	sort.Strings(diff)
	return diff, true, nil
}
```

- [ ] **Step 6: Write the maintenance.** Create `internal/registry/depsummary_write.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
)

// depKindsSQL is policy.DependencyKinds as an SQL list: the edge kinds the
// summaries count. Changing that list changes what stored rows mean, so it
// needs a migration that marks every run for a full sum.
var depKindsSQL = sqlList(policy.DependencyKinds)

// rankSQL is model.Confidence.Rank of the confidence column col.
func rankSQL(col string) string {
	return `CASE ` + col + ` WHEN 'exact' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END`
}

// rollupTx is the part of *sql.Tx the rollup statements need: they write,
// and the dependency summaries also read the files' paths.
type rollupTx interface {
	execer
	rowsQuerier
}

// fileDir is a row of dep_file_dirs.
type fileDir struct {
	id   int64
	dir  string
	test bool
}

// writeFileDirs stores the files' directories, replacing any row they had,
// in one statement.
func writeFileDirs(ctx context.Context, tx execer, runID int64, files []fileDir) error {
	if len(files) == 0 {
		return nil
	}
	rows := make([][3]any, len(files))
	for i, f := range files {
		test := 0
		if f.test {
			test = 1
		}
		rows[i] = [3]any{f.id, f.dir, test}
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: encode directories: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO dep_file_dirs (file_id, index_run_id, dir, is_test)
		SELECT json_extract(value, '$[0]'), ?1, json_extract(value, '$[1]'), json_extract(value, '$[2]')
		  FROM json_each(?2)`, runID, string(b)); err != nil {
		return fmt.Errorf("registry: dependency summaries: store directories: %w", err)
	}
	return nil
}

// depDirEdgesSQL sums file_edges to directory pairs. dirs is an extra
// condition on the source directory (sd.dir), "" for every directory.
// Arguments: ?1 the run, then whatever dirs names.
func depDirEdgesSQL(dirs string) string {
	return `
		INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest)
		SELECT ?1, sd.dir, dd.dir, max(` + rankSQL("fe.confidence") + `),
		       max(CASE WHEN sd.is_test = 1 THEN 0 ELSE ` + rankSQL("fe.confidence") + ` END)
		  FROM dep_file_dirs sd
		  JOIN file_edges fe ON fe.index_run_id = ?1 AND fe.src_file_id = sd.file_id
		  JOIN dep_file_dirs dd ON dd.file_id = fe.dst_file_id AND dd.index_run_id = ?1
		 WHERE sd.index_run_id = ?1 AND fe.kind IN (` + depKindsSQL + `) AND sd.dir <> dd.dir` + dirs + `
		 GROUP BY sd.dir, dd.dir`
}

// depFanoutSQL counts each source definition's distinct targets at or above
// each rank, over edges whose two ends are in files of the run with a path,
// as the rules read them; two definitions of one file count. sources yields
// the source files as sf (dep_file_dirs rows). Arguments: ?1 the run, then
// whatever sources names.
func depFanoutSQL(sources string) string {
	return `
		INSERT INTO dep_symbol_fanout (index_run_id, src_id, n_low, n_medium, n_high, n_exact)
		SELECT ?1, src_id, count(*), sum(r >= 2), sum(r >= 3), sum(r >= 4)
		  FROM (SELECT e.src_id AS src_id, max(` + rankSQL("e.confidence") + `) AS r
		          FROM ` + sources + `
		          JOIN symbols ss ON ss.file_id = sf.file_id
		          JOIN edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
		          JOIN symbols ds ON ds.id = e.dst_id
		          JOIN dep_file_dirs df ON df.file_id = ds.file_id AND df.index_run_id = ?1
		         WHERE sf.index_run_id = ?1 AND e.kind IN (` + depKindsSQL + `)
		         GROUP BY e.src_id, e.dst_id)
		 WHERE r > 0
		 GROUP BY src_id`
}

// rebuildDepSummaries replaces every summary row of the run. It runs after
// file_edges is summed, which the directory pairs are summed from.
func rebuildDepSummaries(ctx context.Context, tx rollupTx, runID int64) error {
	paths, err := filePathsFrom(ctx, tx, runID)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: %w", err)
	}
	files := make([]fileDir, 0, len(paths))
	for id, p := range paths {
		if dir, test, ok := dirOf(p); ok {
			files = append(files, fileDir{id, dir, test})
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dep_file_dirs WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear directories: %w", err)
	}
	if err := writeFileDirs(ctx, tx, runID, files); err != nil {
		return err
	}
	for _, stmt := range []struct{ what, sql string }{
		{"clear directory edges", `DELETE FROM dep_dir_edges WHERE index_run_id = ?1`},
		{"sum directory edges", depDirEdgesSQL("")},
		{"clear fan-out", `DELETE FROM dep_symbol_fanout WHERE index_run_id = ?1`},
		{"count fan-out", depFanoutSQL(`dep_file_dirs sf`)},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, runID); err != nil {
			return fmt.Errorf("registry: dependency summaries: %s: %w", stmt.what, err)
		}
	}
	return nil
}

// updateTouchedDepSummaries brings the summaries up to date with the files
// file_rollup_dirty records, after file_edges and before the records are
// forgotten.
//
// Every changed edge records the file at each end that survives, and a
// deleted file records itself, so the source file of every changed edge is
// recorded. Its definitions' fan-out is counted again (a deleted definition's
// row went with it, by foreign key), and every directory pair whose source
// directory holds, or held, a recorded file is summed again. A deleted file's
// directory is known only from the row dep_file_dirs kept for it; the row is
// then removed.
func updateTouchedDepSummaries(ctx context.Context, tx rollupTx, runID int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT d.file_id, f.path
		  FROM file_rollup_dirty d
		  LEFT JOIN files f ON f.id = d.file_id AND f.index_run_id = d.index_run_id
		 WHERE d.index_run_id = ? AND d.file_id <> 0`, runID)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: read touched files: %w", err)
	}
	var touched, present []int64
	var files []fileDir
	for rows.Next() {
		var id int64
		var p sql.NullString
		if err := rows.Scan(&id, &p); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: dependency summaries: read touched files: %w", err)
		}
		touched = append(touched, id)
		if !p.Valid {
			continue // deleted since
		}
		if dir, test, ok := dirOf(p.String); ok {
			files = append(files, fileDir{id, dir, test})
			present = append(present, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("registry: dependency summaries: read touched files: %w", err)
	}
	_ = rows.Close()
	if len(touched) == 0 {
		return nil
	}

	dirs := map[string]bool{}
	for _, f := range files {
		dirs[f.dir] = true
	}
	old, err := tx.QueryContext(ctx,
		`SELECT DISTINCT dir FROM dep_file_dirs WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(touched))
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: read touched directories: %w", err)
	}
	for old.Next() {
		var d string
		if err := old.Scan(&d); err != nil {
			_ = old.Close()
			return fmt.Errorf("registry: dependency summaries: read touched directories: %w", err)
		}
		dirs[d] = true
	}
	if err := old.Err(); err != nil {
		_ = old.Close()
		return fmt.Errorf("registry: dependency summaries: read touched directories: %w", err)
	}
	_ = old.Close()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM dep_file_dirs WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(touched)); err != nil {
		return fmt.Errorf("registry: dependency summaries: clear touched directories: %w", err)
	}
	if err := writeFileDirs(ctx, tx, runID, files); err != nil {
		return err
	}

	dirList := make([]string, 0, len(dirs))
	for d := range dirs {
		dirList = append(dirList, d)
	}
	sort.Strings(dirList)
	dirJSON, err := json.Marshal(dirList)
	if err != nil {
		return fmt.Errorf("registry: dependency summaries: encode directories: %w", err)
	}
	for _, stmt := range []struct{ what, sql, arg string }{
		{"clear touched directories' edges",
			`DELETE FROM dep_dir_edges WHERE index_run_id = ?1 AND src_dir IN (SELECT value FROM json_each(?2))`, string(dirJSON)},
		{"sum touched directories' edges",
			depDirEdgesSQL(` AND sd.dir IN (SELECT value FROM json_each(?2))`), string(dirJSON)},
		{"clear touched files' fan-out",
			`DELETE FROM dep_symbol_fanout WHERE index_run_id = ?1
			    AND src_id IN (SELECT s.id FROM symbols s WHERE s.file_id IN (SELECT value FROM json_each(?2)))`, jsonIDs(present)},
		{"count touched files' fan-out",
			depFanoutSQL(`json_each(?2) t JOIN dep_file_dirs sf ON sf.file_id = t.value`), jsonIDs(present)},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, runID, stmt.arg); err != nil {
			return fmt.Errorf("registry: dependency summaries: %s: %w", stmt.what, err)
		}
	}
	return nil
}
```

- [ ] **Step 7: Call them in the rollup transactions.** In `internal/registry/filerollup.go`:

Replace the `switch` in `UpdateFileRollup` with:

```go
	switch {
	case stale > 0:
		// A writer marked the run for a full sum and did not get to it.
		full = true
		if err := rebuildFileRollup(ctx, tx, runID); err != nil {
			return false, err
		}
	case touched == 0:
		// No file_edges row to rewrite: only deleted files, whose rows the
		// cascade took. The dependency summaries' directory pairs are keyed
		// by path, which no cascade reaches, so they are summed again.
		if err := updateTouchedDepSummaries(ctx, tx, runID); err != nil {
			return false, err
		}
		if err := forgetTouchedFiles(ctx, tx, runID); err != nil {
			return false, err
		}
	case touched*rollupFullShare > files:
		full = true
		if err := rebuildFileRollup(ctx, tx, runID); err != nil {
			return false, err
		}
	default:
		if err := updateTouchedFiles(ctx, tx, runID); err != nil {
			return false, err
		}
		if err := updateTouchedDepSummaries(ctx, tx, runID); err != nil {
			return false, err
		}
		if err := forgetTouchedFiles(ctx, tx, runID); err != nil {
			return false, err
		}
	}
```

Replace `rebuildFileRollup` with:

```go
// rebuildFileRollup replaces every rollup row of the run, the dependency
// summaries included, and forgets the touched files, which the rewrite has
// covered.
func rebuildFileRollup(ctx context.Context, tx rollupTx, runID int64) error {
	for _, stmt := range []struct{ what, sql string }{
		{"clear file edges", `DELETE FROM file_edges WHERE index_run_id = ?`},
		{"sum file edges", `
			INSERT INTO file_edges (index_run_id, src_file_id, dst_file_id, kind, confidence, n)
			SELECT e.index_run_id, s.file_id, d.file_id, e.kind, e.confidence, count(*)
			  FROM edges e
			  JOIN symbols s ON s.id = e.src_id
			  JOIN symbols d ON d.id = e.dst_id
			 WHERE e.index_run_id = ?1 AND s.file_id <> d.file_id
			 GROUP BY s.file_id, d.file_id, e.kind, e.confidence`},
		{"clear file symbols", `DELETE FROM file_symbols WHERE index_run_id = ?`},
		{"count file symbols", `
			INSERT INTO file_symbols (file_id, index_run_id, n)
			SELECT file_id, index_run_id, count(*) FROM symbols
			 WHERE index_run_id = ?1
			 GROUP BY file_id`},
	} {
		if _, err := tx.ExecContext(ctx, stmt.sql, runID); err != nil {
			return fmt.Errorf("registry: file rollup: %s: %w", stmt.what, err)
		}
	}
	if err := rebuildDepSummaries(ctx, tx, runID); err != nil {
		return err
	}
	return forgetTouchedFiles(ctx, tx, runID)
}

// forgetTouchedFiles empties the run's file_rollup_dirty rows, the whole-run
// mark among them: the rollups now cover every write they recorded.
func forgetTouchedFiles(ctx context.Context, tx execer, runID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_rollup_dirty WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: file rollup: forget touched files: %w", err)
	}
	return nil
}
```

In `updateTouchedFiles`, delete the last element of its statement list,

```go
		{"forget touched files", `DELETE FROM file_rollup_dirty WHERE index_run_id = ?1`},
```

and change its doc comment's first sentence to: `// updateTouchedFiles rewrites the file_edges and file_symbols rows that have a touched file at either end; the caller forgets the touched files once every rollup has read them.` Update the package comment at the top of the file to say: `RefreshFileRollup rewrites a run's rows (and its dependency summaries, depsummary_write.go) from scratch; UpdateFileRollup ...`.

`CommitRun` (`registry.go:292`) passes its `*sql.Tx`, which satisfies `rollupTx`; no change there.

- [ ] **Step 8: Run the registry tests**

Run: `gofmt -l internal/registry; go vet ./internal/registry/ && go test -count=1 ./internal/registry/`
Expected: no gofmt output; `ok`, the new tests and every existing one (`TestDeferAndRestoreReturnTheSchemaExactly` now restores a schema that also holds the 0006 objects).

- [ ] **Step 9: Run the pipeline's rollup test (unchanged)**

Run: `go test -count=1 -run 'TestFileRollupMatchesTheLiveGrouping' ./internal/pipeline/`
Expected: `ok`. The Task 4 file in this package compiles now (`VerifyDependencySummaries` exists) but is not run by this filter; it passes only once Task 8 makes the rules read the summaries.

- [ ] **Step 10: Commit**

```bash
git add internal/registry/dataaccess.go internal/registry/depedges.go internal/registry/depsummary.go \
  internal/registry/depsummary_write.go internal/registry/filerollup.go internal/registry/depsummary_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "registry: keep the dependency summaries with the file rollups

The full rebuild sums them for the run; the scoped update counts the
touched files' definitions again and sums every directory a touched file is
or was in, a deleted file's directory read from the row kept for it. Both
run in the rollup's own transaction, so a reader sees them change with
file_edges. VerifyDependencySummaries recomputes them from the edges as
the policy rules read them."
```

---

### Task 7: The reads the rules need

**Files:**
- Modify: `internal/registry/depedges.go` (`SymbolNames`)
- Modify: `internal/registry/depsummary.go` (append)
- Create: `internal/registry/depsummary_read_test.go`

- [ ] **Step 1: Write the failing tests.** Create `internal/registry/depsummary_read_test.go`:

```go
package registry

import (
	"context"
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The summaries are fresh only for the published run with nothing pending.
func TestDependencySummariesAreFreshOnlyWithNothingPending(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	fresh := func(run int64) bool {
		t.Helper()
		s, err := d.r.DependencySummaries(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		f := s.Fresh()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return f
	}
	if !fresh(d.run) {
		t.Fatal("a published run with nothing pending is not fresh")
	}
	if _, err := d.r.AddResolvedEdges(ctx, d.run, []model.Edge{d.edge("A", "U", model.EdgeCalls, model.ConfidenceLow, "lone/a.go", 9)}); err != nil {
		t.Fatal(err)
	}
	if fresh(d.run) {
		t.Error("fresh with a touched file")
	}
	if _, err := d.r.UpdateFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if !fresh(d.run) {
		t.Error("not fresh after the update")
	}
	if err := d.r.MarkFileRollupStale(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if fresh(d.run) {
		t.Error("fresh with the whole run marked for a sum")
	}
	if err := d.r.RefreshFileRollup(ctx, d.run); err != nil {
		t.Fatal(err)
	}
	if !fresh(d.run) {
		t.Error("not fresh after the full sum")
	}
	staging, err := d.r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	if fresh(staging.ID) {
		t.Error("a run being written is fresh; nothing is summed until it is published")
	}
}

// Each read returns what the rules ask for, through one transaction.
func TestDependencySummaryReads(t *testing.T) {
	ctx := context.Background()
	d := newDepRun(t)
	s, err := d.r.DependencySummaries(ctx, d.run)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	des, err := s.DirEdges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) != 5 {
		t.Errorf("DirEdges: %+v; want 5 pairs", des)
	}
	paths, err := s.FilePaths(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if paths[d.file["e//u.go"]] != "e//u.go" {
		t.Errorf("FilePaths: %v", paths)
	}

	over, err := s.FanoutAbove(ctx, model.ConfidenceMedium, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(over) != 1 || over[0] != (SymbolFanout{SrcID: d.sym["C"], FileID: d.file["core/c.go"], SrcLine: 3, N: 2}) {
		t.Errorf("FanoutAbove(medium, 1) = %+v; want C with 2", over)
	}
	all, err := s.FanoutAbove(ctx, model.ConfidenceLow, 0)
	if err != nil {
		t.Fatal(err)
	}
	var top *SymbolFanout
	for i := range all {
		if all[i].SrcID == d.sym["top"] {
			top = &all[i]
		}
	}
	if len(all) != 5 || top == nil || !top.SrcTopLevel || top.FileID != d.file["main.go"] || top.N != 1 {
		t.Errorf("FanoutAbove(low, 0) = %+v; want 5 definitions, the top level of main.go among them", all)
	}

	pairSet := func(ps []FilePair) map[FilePair]bool {
		m := map[FilePair]bool{}
		for _, p := range ps {
			m[p] = true
		}
		return m
	}
	f := d.file
	medium, err := s.FilePairs(ctx, policy.DependencyKinds, model.ConfidenceMedium, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantMedium := map[FilePair]bool{
		{f["lone/a.go"], f["solo/b.go"]}: true, {f["solo/b.go"], f["lone/a.go"]}: true, {f["core/c_test.go"], f["lone/a.go"]}: true,
		{f["main.go"], f["core/c.go"]}: true, {f["core/c.go"], f["e//u.go"]}: true,
	}
	if got := pairSet(medium); len(got) != len(wantMedium) || len(medium) != len(wantMedium) {
		t.Errorf("FilePairs(medium) = %v; want %v", got, wantMedium)
	} else {
		for p := range wantMedium {
			if !got[p] {
				t.Errorf("FilePairs(medium) lacks %v", p)
			}
		}
	}
	high, err := s.FilePairs(ctx, policy.DependencyKinds, model.ConfidenceHigh, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(high) != 3 {
		t.Errorf("FilePairs(high) = %v; want a->b, c_test->a, main->c", high)
	}
	fromC, err := s.FilePairs(ctx, policy.DependencyKinds, model.ConfidenceLow, []int64{f["core/c.go"]}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromC) != 1 || fromC[0] != (FilePair{f["core/c.go"], f["e//u.go"]}) {
		t.Errorf("FilePairs(from core/c.go) = %v; want core/c.go -> e//u.go (READS is not a dependency)", fromC)
	}

	between, err := s.EdgesBetween(ctx, []int64{f["core/c.go"]}, []int64{f["e//u.go"]}, policy.DependencyKinds)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range between {
		if e.SrcID != d.sym["C"] || e.DstID != d.sym["U"] || e.DstFileID != f["e//u.go"] || e.SrcFileID != f["core/c.go"] {
			t.Errorf("EdgesBetween: unexpected %+v", e)
		}
		kinds = append(kinds, string(e.Kind))
	}
	sort.Strings(kinds)
	if len(kinds) != 2 || kinds[0] != "CALLS" || kinds[1] != "REFERENCES" {
		t.Errorf("EdgesBetween(core/c.go, e//u.go) kinds %v; want CALLS and REFERENCES", kinds)
	}

	written, err := s.EdgesWrittenIn(ctx, []string{"lone/a.go"}, []int64{f["main.go"]}, policy.DependencyKinds)
	if err != nil {
		t.Fatal(err)
	}
	var sawA, sawTop bool
	for _, e := range written {
		switch e.SrcID {
		case d.sym["A"]:
			sawA = e.EvidenceFile == "lone/a.go" && e.DstFileID == f["solo/b.go"]
		case d.sym["top"]:
			sawTop = e.SrcTopLevel && e.EvidenceFile == "" && e.SrcFileID == f["main.go"]
		default:
			t.Errorf("EdgesWrittenIn: unexpected %+v", e)
		}
	}
	if !sawA || !sawTop || len(written) != 2 {
		t.Errorf("EdgesWrittenIn = %+v; want A -> B (written in lone/a.go) and main.go's top-level import (no evidence)", written)
	}

	names, err := s.SymbolNames(ctx, []int64{d.sym["A"], d.sym["U"], d.sym["A"]})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[d.sym["A"]] != "A" || names[d.sym["U"]] != "U" {
		t.Errorf("SymbolNames = %v", names)
	}
}
```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test -count=1 -run 'TestDependencySummar' ./internal/registry/`
Expected: FAIL to compile: `s.FanoutAbove undefined`, `undefined: SymbolFanout`, `undefined: FilePair`.

- [ ] **Step 3: Read names through a transaction.** In `internal/registry/depedges.go`, replace the signature line and first statement of `SymbolNames` so it delegates, and rename its body:

```go
// SymbolNames returns the names of the given symbols, read in batches; a
// repeated id is read once.
func (r *Registry) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return symbolNames(ctx, r.db, ids)
}

// symbolNames is SymbolNames through q, a connection or a transaction.
func symbolNames(ctx context.Context, q rowsQuerier, ids []int64) (map[int64]string, error) {
```

followed by the old body unchanged except `r.db.QueryContext(` becomes `q.QueryContext(`.

- [ ] **Step 4: Append the reads to `internal/registry/depsummary.go`.** Add `"encoding/json"` and `"github.com/satyendrakumarsingh/graphlume/pkg/model"` to its imports, then append:

```go
// SymbolFanout is a definition with more distinct dependencies than a limit:
// N targets reached by an edge at or above the floor asked for. FileID and
// SrcLine place it; SrcTopLevel marks a file's top-level code.
type SymbolFanout struct {
	SrcID, FileID int64
	SrcLine       int
	SrcTopLevel   bool
	N             int
}

// fanoutColumn is the dep_symbol_fanout count for a floor. Below low (a floor
// the policy did not name validly) every edge counts, as the rules count it.
func fanoutColumn(floor model.Confidence) string {
	switch r := floor.Rank(); {
	case r >= 4:
		return "n_exact"
	case r == 3:
		return "n_high"
	case r == 2:
		return "n_medium"
	}
	return "n_low"
}

// FanoutAbove is every definition with more than limit distinct targets at or
// above floor.
func (s *DependencySummaries) FanoutAbove(ctx context.Context, floor model.Confidence, limit int) ([]SymbolFanout, error) {
	col := fanoutColumn(floor)
	q := `SELECT f.src_id, s.file_id, s.start_line, s.kind = 'file', f.` + col + `
	        FROM dep_symbol_fanout f JOIN symbols s ON s.id = f.src_id
	       WHERE f.index_run_id = ? AND f.` + col + ` > ?`
	rows, err := s.tx.QueryContext(ctx, q, s.runID, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: fan-out: %w", err)
	}
	defer rows.Close()
	var out []SymbolFanout
	for rows.Next() {
		var f SymbolFanout
		if err := rows.Scan(&f.SrcID, &f.FileID, &f.SrcLine, &f.SrcTopLevel, &f.N); err != nil {
			return nil, fmt.Errorf("registry: fan-out: scan: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FilePair is a source and a target file with a dependency between them.
type FilePair struct{ Src, Dst int64 }

// FilePairs is every pair of files (from file_edges) with a dependency of the
// given kinds at or above floor, from one of srcFiles into one of dstFiles; a
// nil list means every file.
func (s *DependencySummaries) FilePairs(ctx context.Context, kinds []string, floor model.Confidence, srcFiles, dstFiles []int64) ([]FilePair, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	q := `SELECT DISTINCT src_file_id, dst_file_id FROM file_edges
	       WHERE index_run_id = ? AND kind IN (` + sqlList(kinds) + `)
	         AND confidence IN (` + sqlList(tiersAtLeast(floor)) + `)`
	args := []any{s.runID}
	if srcFiles != nil {
		q += ` AND src_file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(srcFiles))
	}
	if dstFiles != nil {
		q += ` AND dst_file_id IN (SELECT value FROM json_each(?))`
		args = append(args, jsonIDs(dstFiles))
	}
	rows, err := s.tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: file dependencies: %w", err)
	}
	defer rows.Close()
	var out []FilePair
	for rows.Next() {
		var p FilePair
		if err := rows.Scan(&p.Src, &p.Dst); err != nil {
			return nil, fmt.Errorf("registry: file dependencies: scan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// EdgesBetween is every edge of the given kinds from a definition in one of
// srcFiles to one in one of dstFiles, as DependencyEdgeRefs returns them. The
// targets are read first and matched in Go, so each edge costs one row read
// and no lookup of its target.
func (s *DependencySummaries) EdgesBetween(ctx context.Context, srcFiles, dstFiles []int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(srcFiles) == 0 || len(dstFiles) == 0 || len(kinds) == 0 {
		return nil, nil
	}
	dstFile := map[int64]int64{}
	rows, err := s.tx.QueryContext(ctx,
		`SELECT id, file_id FROM symbols WHERE file_id IN (SELECT value FROM json_each(?))`, jsonIDs(dstFiles))
	if err != nil {
		return nil, fmt.Errorf("registry: edges between files: targets: %w", err)
	}
	for rows.Next() {
		var id, fid int64
		if err := rows.Scan(&id, &fid); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("registry: edges between files: targets: %w", err)
		}
		dstFile[id] = fid
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("registry: edges between files: targets: %w", err)
	}
	_ = rows.Close()

	q := `SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
	             ss.kind = 'file', ss.file_id, ss.start_line, 0
	        FROM symbols ss
	        JOIN edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
	       WHERE ss.file_id IN (SELECT value FROM json_each(?2))
	         AND e.kind IN (` + sqlList(kinds) + `)`
	edges, err := s.tx.QueryContext(ctx, q, s.runID, jsonIDs(srcFiles))
	if err != nil {
		return nil, fmt.Errorf("registry: edges between files: %w", err)
	}
	out, err := scanEdgeRefs(edges, func(d *DependencyEdgeRef) bool {
		fid, ok := dstFile[d.DstID]
		d.DstFileID = fid
		return ok
	})
	if err != nil {
		return nil, fmt.Errorf("registry: edges between files: %w", err)
	}
	return out, nil
}

// EdgesWrittenIn is every edge of the given kinds whose evidence is in one of
// paths (slash paths, compared with the evidence in slash form, as the rules
// compare them), and every one with no evidence whose source is in one of
// srcFiles (the rules place such an edge at its source).
func (s *DependencySummaries) EdgesWrittenIn(ctx context.Context, paths []string, srcFiles []int64, kinds []string) ([]DependencyEdgeRef, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	ev := `e.evidence_file`
	if filepath.Separator != '/' {
		ev = `replace(e.evidence_file, '` + string(filepath.Separator) + `', '/')`
	}
	list, err := json.Marshal(paths)
	if err != nil {
		return nil, fmt.Errorf("registry: edges written in files: %w", err)
	}
	kl := sqlList(kinds)
	q := `SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
	             ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
	        FROM edges e
	        JOIN symbols ss ON ss.id = e.src_id
	        JOIN symbols ds ON ds.id = e.dst_id
	       WHERE e.index_run_id = ?1 AND ` + ev + ` IN (SELECT value FROM json_each(?2))
	         AND e.kind IN (` + kl + `)
	      UNION ALL
	      SELECT e.src_id, e.dst_id, e.kind, e.confidence, e.evidence_file, e.evidence_line,
	             ss.kind = 'file', ss.file_id, ss.start_line, ds.file_id
	        FROM symbols ss
	        JOIN edges e ON e.index_run_id = ?1 AND e.src_id = ss.id
	        JOIN symbols ds ON ds.id = e.dst_id
	       WHERE ss.file_id IN (SELECT value FROM json_each(?3)) AND e.evidence_file = ''
	         AND e.kind IN (` + kl + `)`
	rows, err := s.tx.QueryContext(ctx, q, s.runID, string(list), jsonIDs(srcFiles))
	if err != nil {
		return nil, fmt.Errorf("registry: edges written in files: %w", err)
	}
	out, err := scanEdgeRefs(rows, nil)
	if err != nil {
		return nil, fmt.Errorf("registry: edges written in files: %w", err)
	}
	return out, nil
}

// SymbolNames is Registry.SymbolNames inside the transaction.
func (s *DependencySummaries) SymbolNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return symbolNames(ctx, s.tx, ids)
}
```

- [ ] **Step 5: Run the registry tests**

Run: `gofmt -l internal/registry; go vet ./internal/registry/ && go test -count=1 ./internal/registry/`
Expected: no gofmt output; `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/depedges.go internal/registry/depsummary.go internal/registry/depsummary_read_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "registry: the summary reads the whole-graph policy rules need

Inside one read transaction: definitions over a fan-out limit, the file
pairs with a dependency between given files, the edges between two sets of
files, the edges written in given files, and names. Each reads what a rule
decides on or reports, not every edge."
```

---

### Task 8: The rules read the summaries

**Files:**
- Create: `internal/policy/check/source.go`
- Modify: `internal/policy/check/check.go` (`Env`, `Evaluate`)
- Modify: `internal/policy/check/cycles.go` (`cycles`)
- Commit with: `internal/policy/check/summary_parity_test.go` (Task 4)

- [ ] **Step 1: Write the graph source.** Create `internal/policy/check/source.go`:

```go
package check

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"path/filepath"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/arch"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// dependencySummarySource is the registry's dependency summaries (schema v6):
// the graph summed to directory pairs and per-definition fan-out, read in one
// transaction (registry.DependencySummaries).
type dependencySummarySource interface {
	DependencySummaries(ctx context.Context, runID int64) (*registry.DependencySummaries, error)
}

// graphSource is how the whole-graph rules of one evaluation read the
// dependency graph. At the first rule that needs it, it chooses once: the
// summaries when the registry keeps them and they describe the run, read in
// one transaction held until Evaluate returns; otherwise every edge, read
// once (loadDepGraph). Each rule computes the same answer either way: the
// summaries say which pairs and definitions there are, and the edges of what
// a rule reports are read and chosen by the same functions the whole graph
// uses.
type graphSource struct {
	ctx   context.Context
	reg   Registry
	runID int64
	log   *slog.Logger

	decided bool
	sum     *registry.DependencySummaries // set: the rules read the summaries
	graph   *depGraph                     // set: the rules read every edge

	// With the summaries only, read once.
	paths        map[int64]string   // every file of the run, as stored
	dirFiles     map[string][]int64 // directory (slash) -> its files
	pathFiles    map[string][]int64 // slash path -> its files
	dirEdges     []registry.DirEdge
	haveDirEdges bool
}

func newGraphSource(ctx context.Context, reg Registry, runID int64, log *slog.Logger) *graphSource {
	if log == nil {
		log = slog.Default()
	}
	return &graphSource{ctx: ctx, reg: reg, runID: runID, log: log}
}

// ready makes the choice, once.
func (s *graphSource) ready() error {
	if s.decided {
		return nil
	}
	if src, ok := s.reg.(dependencySummarySource); ok {
		sum, err := src.DependencySummaries(s.ctx, s.runID)
		if err != nil {
			return fmt.Errorf("read dependency summaries: %w", err)
		}
		if sum.Fresh() {
			paths, err := sum.FilePaths(s.ctx)
			if err != nil {
				_ = sum.Close()
				return fmt.Errorf("read file paths: %w", err)
			}
			s.sum, s.decided = sum, true
			s.indexFiles(paths)
			s.log.Debug("policy: the whole-graph rules read the dependency summaries", "run", s.runID)
			return nil
		}
		if err := sum.Close(); err != nil {
			return fmt.Errorf("close dependency summaries: %w", err)
		}
		s.log.Debug("policy: the dependency summaries are being brought up to date; the whole-graph rules read every edge", "run", s.runID)
	}
	g, err := loadDepGraph(s.ctx, s.reg, s.runID)
	if err != nil {
		return err
	}
	s.graph, s.decided = g, true
	return nil
}

// close ends the summaries' transaction, if one is open.
func (s *graphSource) close() {
	if s.sum != nil {
		_ = s.sum.Close()
		s.sum = nil
	}
}

func (s *graphSource) indexFiles(paths map[int64]string) {
	s.paths = paths
	s.dirFiles = map[string][]int64{}
	s.pathFiles = map[string][]int64{}
	for id, p := range paths {
		sp := filepath.ToSlash(p)
		if sp == "" {
			continue
		}
		s.pathFiles[sp] = append(s.pathFiles[sp], id)
		d := path.Dir(sp)
		s.dirFiles[d] = append(s.dirFiles[d], id)
	}
}

func (s *graphSource) names(ids []int64) (map[int64]string, error) {
	return s.sum.SymbolNames(s.ctx, ids)
}

// subgraph is the dependency graph of the edges from srcFiles into dstFiles,
// built as the whole graph is, names read on demand.
func (s *graphSource) subgraph(srcFiles, dstFiles []int64) (*depGraph, error) {
	refs, err := s.sum.EdgesBetween(s.ctx, srcFiles, dstFiles, policy.DependencyKinds)
	if err != nil {
		return nil, fmt.Errorf("read dependency edges: %w", err)
	}
	return buildDepGraph(refs, s.paths, s.names), nil
}

func (s *graphSource) dirEdgeRows() ([]registry.DirEdge, error) {
	if !s.haveDirEdges {
		des, err := s.sum.DirEdges(s.ctx)
		if err != nil {
			return nil, fmt.Errorf("read directory dependencies: %w", err)
		}
		s.dirEdges, s.haveDirEdges = des, true
	}
	return s.dirEdges, nil
}

// maxOutDegree is max_out_degree. From the summaries: the definitions over
// the limit at the floor, filtered by scope on their file's path, named and
// placed as the whole graph names and places them.
func (s *graphSource) maxOutDegree(r policy.MaxOutDegree) ([]Violation, error) {
	if s.sum == nil {
		return maxOutDegree(s.graph, r)
	}
	floorConf := floorOf(r.MinConfidence, model.ConfidenceMedium)
	rows, err := s.sum.FanoutAbove(s.ctx, floorConf, r.Limit)
	if err != nil {
		return nil, fmt.Errorf("read fan-out: %w", err)
	}
	type over struct {
		file string
		line int
		top  bool
		id   int64
		n    int
	}
	var found []over
	var ids []int64
	for _, f := range rows {
		p := filepath.ToSlash(s.paths[f.FileID])
		if p == "" || !policy.InScope(r.Scope, p) {
			continue
		}
		line := f.SrcLine
		if f.SrcTopLevel {
			line = 0
		}
		found = append(found, over{p, line, f.SrcTopLevel, f.SrcID, f.N})
		if !f.SrcTopLevel {
			ids = append(ids, f.SrcID)
		}
	}
	names := map[int64]string{}
	if len(ids) > 0 {
		got, err := s.names(ids)
		if err != nil {
			return nil, fmt.Errorf("read names: %w", err)
		}
		for _, id := range ids {
			n, ok := got[id]
			if !ok {
				return nil, fmt.Errorf("read names: symbol %d is no longer in the index; it changed during the check", id)
			}
			names[id] = n
		}
	}
	id := policy.RuleID(policy.RuleMaxOutDegree)
	var vs []Violation
	for _, f := range found {
		name := f.file // a file's top-level code is named by its path
		if !f.top {
			name = names[f.id]
		}
		vs = append(vs, Violation{
			Rule: policy.RuleMaxOutDegree, RuleID: id, Severity: r.Severity.Or(),
			Confidence: string(floorConf), Path: f.file, Line: f.line,
			Message: fmt.Sprintf("%s has %d outgoing dependencies (limit %d)", name, f.n, r.Limit),
		})
	}
	sortOutDegree(vs)
	return vs, nil
}

// forbidEdges is forbid_edge. From the summaries, each entry is evaluated by
// forbidEdge over the part of the graph it can match (forbidCandidates).
func (s *graphSource) forbidEdges(rules []policy.ForbidEdge) ([]Violation, []string, error) {
	if s.sum == nil {
		return forbidEdges(s.graph, rules)
	}
	var out []Violation
	var notes []string
	for i, r := range rules {
		g, err := s.forbidCandidates(r)
		if err != nil {
			return nil, nil, err
		}
		vs, note, err := forbidEdge(g, i, r)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, vs...)
		if note != "" {
			notes = append(notes, note)
		}
	}
	return out, notes, nil
}

// forbidCandidates is the part of the graph a forbid_edge entry can match:
// the edges between the files that file_edges says have a dependency of the
// entry's kinds at or above its floor, from a file its from glob matches into
// one its to glob matches. forbidEdge filters them as it filters the whole
// graph, so it reports the same edges, in the same order, with the same
// count.
func (s *graphSource) forbidCandidates(r policy.ForbidEdge) (*depGraph, error) {
	kinds := policy.DependencyKinds
	if len(r.Kinds) > 0 {
		kinds = nil
		for _, k := range r.Kinds {
			if dependencyKinds[model.EdgeKind(k)] {
				kinds = append(kinds, k)
			}
		}
	}
	var from, to []int64
	for sp, ids := range s.pathFiles {
		if arch.MatchPath(r.From, sp) {
			from = append(from, ids...)
		}
		if arch.MatchPath(r.To, sp) {
			to = append(to, ids...)
		}
	}
	empty := &depGraph{lookup: s.names}
	if len(kinds) == 0 || len(from) == 0 || len(to) == 0 {
		return empty, nil
	}
	pairs, err := s.sum.FilePairs(s.ctx, kinds, floorOf(r.MinConfidence, model.ConfidenceMedium), from, to)
	if err != nil {
		return nil, fmt.Errorf("read file dependencies: %w", err)
	}
	if len(pairs) == 0 {
		return empty, nil
	}
	srcSet, dstSet := map[int64]bool{}, map[int64]bool{}
	for _, p := range pairs {
		srcSet[p.Src], dstSet[p.Dst] = true, true
	}
	return s.subgraph(sortedIDs(srcSet), sortedIDs(dstSet))
}

// acyclicPackages is acyclic_packages. From the summaries: the package graph
// is the directory pairs whose strongest non-test dependency reaches the
// floor, and the evidence of a reported hop is chosen by packagePairs from
// the edges between its two directories.
func (s *graphSource) acyclicPackages(r policy.AcyclicPackages) ([]Violation, []string, error) {
	if s.sum == nil {
		return acyclicPackages(s.ctx, s.graph, r)
	}
	des, err := s.dirEdgeRows()
	if err != nil {
		return nil, nil, err
	}
	floor := floorRank(r.MinConfidence, model.ConfidenceMedium)
	var pairs []pair
	for _, d := range des {
		if d.RankNonTest < floor || d.RankNonTest == 0 || !policy.InScope(r.Scope, d.Src) || !policy.InScope(r.Scope, d.Dst) {
			continue
		}
		pairs = append(pairs, pair{d.Src, d.Dst})
	}
	return packageCycles(s.ctx, pairs, func(need []pair) (map[pair]pkgHop, error) {
		hops := map[pair]pkgHop{}
		for _, p := range need {
			if _, done := hops[p]; done {
				continue
			}
			g, err := s.subgraph(s.dirFiles[p.from], s.dirFiles[p.to])
			if err != nil {
				return nil, err
			}
			h, ok := packagePairs(g, r)[p]
			if !ok {
				return nil, fmt.Errorf("the summaries hold %s -> %s but no edge of the index makes it; the index changed during the check", p.from, p.to)
			}
			hops[p] = h
		}
		return hops, nil
	}, r)
}

// cycleGraphFor is the cycle graph of no_new_cycles at the level. From the
// summaries: the pairs are the directory pairs at cycleFloor (level package)
// or the file pairs of file_edges (level file); the touched pairs come from
// the edges written in a changed file; the evidence of a reported hop is
// chosen by cycleHops from the edges between its two nodes.
func (s *graphSource) cycleGraphFor(level string, changed map[string]bool) (cycleGraph, error) {
	if s.sum == nil {
		return liveCycleGraph(s.graph, level, changed), nil
	}
	floor := cycleFloor.Rank()
	cg := cycleGraph{touched: map[pair]bool{}}
	filesOf := s.dirFiles
	if level == policy.LevelFile {
		filesOf = s.pathFiles
		fps, err := s.sum.FilePairs(s.ctx, policy.DependencyKinds, cycleFloor, nil, nil)
		if err != nil {
			return cg, fmt.Errorf("read file dependencies: %w", err)
		}
		seen := map[pair]bool{}
		for _, fp := range fps {
			a, b := filepath.ToSlash(s.paths[fp.Src]), filepath.ToSlash(s.paths[fp.Dst])
			k := pair{a, b}
			if a == "" || b == "" || a == b || seen[k] {
				continue
			}
			seen[k] = true
			cg.pairs = append(cg.pairs, k)
		}
	} else {
		des, err := s.dirEdgeRows()
		if err != nil {
			return cg, err
		}
		for _, d := range des {
			if d.RankAll >= floor {
				cg.pairs = append(cg.pairs, pair{d.Src, d.Dst})
			}
		}
	}

	var changedPaths []string
	var changedFiles []int64
	for p := range changed {
		changedPaths = append(changedPaths, p)
		changedFiles = append(changedFiles, s.pathFiles[p]...)
	}
	sort.Strings(changedPaths)
	refs, err := s.sum.EdgesWrittenIn(s.ctx, changedPaths, changedFiles, policy.DependencyKinds)
	if err != nil {
		return cg, fmt.Errorf("read dependencies written in changed files: %w", err)
	}
	written := buildDepGraph(refs, s.paths, nil)
	for k := range written.edges {
		e := &written.edges[k]
		if !cycleKinds[e.Kind] || !e.atLeast(floor) || !changed[e.path] {
			continue
		}
		from, to := cycleNode(level, written.files[e.srcFile]), cycleNode(level, written.files[e.dstFile])
		if from != to {
			cg.touched[pair{from, to}] = true
		}
	}

	cg.hopsOf = func(need []pair) (map[pair]hop, error) {
		hops := map[pair]hop{}
		for _, p := range need {
			if _, done := hops[p]; done {
				continue
			}
			g, err := s.subgraph(filesOf[p.from], filesOf[p.to])
			if err != nil {
				return nil, err
			}
			h, ok := cycleHops(g, level, changed)[p]
			if !ok {
				return nil, fmt.Errorf("the summaries hold %s -> %s but no edge of the index makes it; the index changed during the check", p.from, p.to)
			}
			hops[p] = h
		}
		return hops, nil
	}
	return cg, nil
}

func sortedIDs(set map[int64]bool) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
```

- [ ] **Step 2: `cycles` reads through the source.** In `cycles.go`, replace `func cycles(...)` with:

```go
func cycles(ctx context.Context, gs *graphSource, r policy.NoNewCycles, d impact.DiffReport) ([]Violation, []string, error) {
	level := r.Level
	if level == "" {
		level = policy.LevelPackage
	}
	changed := changedIndexFiles(d)
	if len(changed) == 0 {
		return nil, nil, nil
	}
	if err := gs.ready(); err != nil {
		return nil, nil, err
	}
	cg, err := gs.cycleGraphFor(level, changed)
	if err != nil {
		return nil, nil, err
	}
	return reportCycles(ctx, cg, r, level, d.IndexRootPrefix)
}
```

- [ ] **Step 3: `Env.Log` and `Evaluate`.** In `check.go`, add `"log/slog"` to the imports and, at the end of `Env`, add:

```go
	// Log receives debug lines about how the evaluation read the index (the
	// dependency summaries, or every edge). Nil: slog.Default().
	Log *slog.Logger
```

Replace everything in `Evaluate` from the comment `// The whole-graph rules read the index once between them.` down to (not including) the final `sort.SliceStable(res.Violations, ...)` with:

```go
	// The architecture and contracts rules read an index through their
	// callbacks. They run here, before the whole-graph rules open their read
	// transaction: an in-memory index has one connection, and a callback
	// reading it while the transaction holds it would wait forever. Their
	// results are reported below in rule order, as if they had run there.
	var archRep architecture.Report
	var archErr error
	if p.Architecture != nil {
		archRep, archErr = env.Arch(ctx)
	}
	var conVs []Violation
	var conNotes []string
	var conErr error
	if r := p.Contracts; r != nil {
		conVs, conNotes, conErr = contracts(ctx, env, *r)
	}

	// The whole-graph rules read the index through one source, which chooses
	// once between the dependency summaries and every edge (graphSource).
	gs := newGraphSource(ctx, env.Reg, env.RunID, env.Log)
	defer gs.close()

	if r := p.NoNewCycles; r != nil {
		// The cycle rule needs the changed files, which only the diff holds,
		// but not any particular floor: the default is fine.
		d, err := getDiff(impact.DefaultMinConfidence)
		if err != nil {
			return res, fmt.Errorf("no_new_cycles: %w", err)
		}
		vs, notes, err := cycles(ctx, gs, *r, d)
		if err != nil {
			return res, fmt.Errorf("no_new_cycles: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleNoNewCycles)
		res.Violations = append(res.Violations, vs...)
		res.Notes = append(res.Notes, notes...)
	}

	if r := p.Architecture; r != nil {
		if archErr != nil {
			return res, fmt.Errorf("architecture: %w", archErr)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleArchitecture)
		res.Violations = append(res.Violations, archViolations(*r, archRep)...)
	}

	if p.Contracts != nil {
		if conErr != nil {
			return res, fmt.Errorf("contracts: %w", conErr)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleContracts)
		res.Violations = append(res.Violations, conVs...)
		res.Notes = append(res.Notes, conNotes...)
	}

	if r := p.MaxOutDegree; r != nil {
		if err := gs.ready(); err != nil {
			return res, fmt.Errorf("max_out_degree: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleMaxOutDegree)
		vs, err := gs.maxOutDegree(*r)
		if err != nil {
			return res, fmt.Errorf("max_out_degree: %w", err)
		}
		res.Violations = append(res.Violations, vs...)
	}

	if len(p.ForbidEdge) > 0 {
		if err := gs.ready(); err != nil {
			return res, fmt.Errorf("forbid_edge: %w", err)
		}
		vs, notes, err := gs.forbidEdges(p.ForbidEdge)
		if err != nil {
			return res, fmt.Errorf("forbid_edge: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleForbidEdge)
		res.Violations = append(res.Violations, vs...)
		res.Notes = append(res.Notes, notes...)
	}

	if r := p.Acyclic; r != nil {
		if err := gs.ready(); err != nil {
			return res, fmt.Errorf("acyclic_packages: %w", err)
		}
		vs, notes, err := gs.acyclicPackages(*r)
		if err != nil {
			return res, fmt.Errorf("acyclic_packages: %w", err)
		}
		res.Evaluated = append(res.Evaluated, policy.RuleAcyclic)
		res.Violations = append(res.Violations, vs...)
		res.Notes = append(res.Notes, notes...)
	}

```

- [ ] **Step 4: Run the package's tests, the new ones included**

Run: `gofmt -l internal/policy; go vet ./internal/policy/... && go test -count=1 ./internal/policy/...`
Expected: no gofmt output; `ok`. The Task 4 tests now compile and pass: parity on random graphs and on the synthetic shape, staleness (touched file, whole-run mark, update, full sum, one debug line each), the unpublished run, the upgraded index, the kinds; and every existing test still pins every message.

If a parity case fails, the message shows both results. Fix the summary path; never the test or the live read.

- [ ] **Step 5: Commit**

```bash
git add internal/policy/check/source.go internal/policy/check/check.go internal/policy/check/cycles.go internal/policy/check/summary_parity_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "policy: the whole-graph rules read the dependency summaries

While the summaries describe the published run, max_out_degree,
forbid_edge, acyclic_packages and no_new_cycles read directory pairs,
fan-out counts and file pairs, then the edges of what they report only,
in one read transaction; otherwise every edge, as before. Each rule's
violations and notes are identical either way, which parity tests check
on random graphs, the synthetic index, an unpublished run and an upgraded
index. The choice is one debug line."
```

---

### Task 9: The fixture repository, through every kind of write

**Files:**
- Commit: `internal/pipeline/depsummary_test.go` (Task 4)

- [ ] **Step 1: Run it**

Run: `go test -count=1 -run 'TestDependencySummariesFollowEveryWrite|TestFileRollupMatchesTheLiveGrouping' ./internal/pipeline/`
Expected: `ok`. If the guard `the fixture has no lone <-> solo dependency` fires, the Python resolver did not bind the circular import: print `h.edgeSet()` in the test, adjust the two fixture files to a shape `rollupFixture` already resolves (`from core.util import helper`), and re-run; do not drop the deletion step.

- [ ] **Step 2: Run the whole pipeline package**

Run: `go test -count=1 ./internal/pipeline/`
Expected: `ok`.

- [ ] **Step 3: Commit**

```bash
git add internal/pipeline/depsummary_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "pipeline: the dependency summaries follow every write an index makes

A Python repository with a package cycle, top-level code and two modules
that depend only on each other is resolved, edited, has those two deleted
together, renamed and mostly rewritten. After each pass the summaries
agree with the edges, every rule says what it says from every edge, and
the scoped update equals a full sum."
```

---

### Task 10: `doctor --verify-index` and the CLI logger

**Files:**
- Create: `internal/cli/depsummary_doctor_test.go`
- Modify: `internal/cli/commands.go` (`verifyGraph`, end ~2016-2036)
- Modify: `internal/cli/policy.go` (~184-213), `internal/cli/verify_diff.go` (~370-385)

- [ ] **Step 1: Write the failing test.** Create `internal/cli/depsummary_doctor_test.go`:

```go
package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// doctor --verify-index compares the dependency summaries with the edges:
// it passes a summed index, fails one holding a dependency no edge makes,
// and does not compare summaries no rule reads (the run marked for a sum).
func TestDoctorComparesTheDependencySummariesWithTheEdges(t *testing.T) {
	root := isolate(t)
	if _, err := run(t, root, "init"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	withDB := func(f func(db *store.DB)) {
		t.Helper()
		db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile)})
		if err != nil {
			t.Fatal(err)
		}
		f(db)
		_ = db.Close()
	}
	withDB(func(db *store.DB) {
		seed(t, db, ctx)
		// Summed as an index is when it finishes writing.
		if err := registry.New(db).RefreshFileRollup(ctx, 1); err != nil {
			t.Fatal(err)
		}
	})
	out, err := run(t, root, "doctor", "--verify-index")
	if err != nil {
		t.Fatalf("doctor failed on a summed index: %v\n%s", err, out)
	}
	if !strings.Contains(out, "stale dependency summaries") {
		t.Fatalf("doctor did not check the dependency summaries:\n%s", out)
	}

	withDB(func(db *store.DB) {
		if _, err := db.ExecContext(ctx, `INSERT INTO dep_dir_edges (index_run_id, src_dir, dst_dir, rank_all, rank_nontest)
			VALUES (1, 'nowhere', 'elsewhere', 3, 3)`); err != nil {
			t.Fatal(err)
		}
	})
	out, err = run(t, root, "doctor", "--verify-index")
	if err == nil {
		t.Fatalf("doctor passed summaries holding a dependency no edge makes:\n%s", out)
	}
	if !strings.Contains(out, "stale dependency summaries") || !strings.Contains(out, "FAIL") {
		t.Errorf("expected a stale-summaries FAIL, got:\n%s", out)
	}

	withDB(func(db *store.DB) {
		if err := registry.New(db).MarkFileRollupStale(ctx, 1); err != nil {
			t.Fatal(err)
		}
	})
	if out, err := run(t, root, "doctor", "--verify-index"); err != nil {
		t.Fatalf("doctor compared summaries no rule reads (the run is marked for a sum): %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test -count=1 -run TestDoctorComparesTheDependencySummariesWithTheEdges ./internal/cli/`
Expected: FAIL: `doctor did not check the dependency summaries`.

- [ ] **Step 3: Add the check.** In `internal/cli/commands.go`, at the end of `verifyGraph`, replace

```go
		out = append(out, c)
	}
	return out
}
```

(the end of the invariants loop and the function) with

```go
		out = append(out, c)
	}
	return append(out, depSummaryCheck(ctx, db))
}

// depSummaryCheck compares the policy rules' dependency summaries (schema v6)
// with a recompute from the edges. The directory of a file is path.Dir of
// its path, which SQL cannot compute, so this check is Go rather than one of
// the SQL invariants above. Summaries the rules do not read (a write pending
// in file_rollup_dirty, or no published run) are not compared.
func depSummaryCheck(ctx context.Context, db *store.DB) check {
	const name = "stale dependency summaries"
	var runID int64
	err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return check{Name: name, Status: "ok", Detail: "no published run"}
	}
	if err != nil {
		return check{Name: name, Status: "fail", Detail: err.Error()}
	}
	diff, inUse, err := registry.New(db).VerifyDependencySummaries(ctx, runID)
	if err != nil {
		return check{Name: name, Status: "fail", Detail: err.Error()}
	}
	if !inUse {
		return check{Name: name, Status: "ok",
			Detail: "not in use until the next 'graphlume index' or 'graphlume resolve' sums them; the policy rules read the edges meanwhile"}
	}
	if len(diff) == 0 {
		return check{Name: name, Status: "ok", Detail: "none"}
	}
	return check{
		Name:     name,
		Status:   "fail",
		Detail:   fmt.Sprintf("%d found — dep_dir_edges or dep_symbol_fanout rows that disagree with the edges they sum", len(diff)),
		Impact:   "policy check (acyclic_packages, no_new_cycles, max_out_degree, forbid_edge) may report dependencies the index no longer holds, or miss ones it does",
		Remedy:   "run 'graphlume resolve' — it sums them again; report it if the count survives",
		Examples: diff[:min(3, len(diff))],
	}
}
```

`commands.go` already imports `context`, `errors`, `database/sql`, `fmt`, `registry` and `store`.

- [ ] **Step 4: Pass the CLI's logger.** In `internal/cli/policy.go`, in the `policycheck.Env{...}` of `evaluatePolicy`, add after `LocalIndex: g.DBPath(),`:

```go
		Log:        g.Log(),
```

In `internal/cli/verify_diff.go`, in its `policycheck.Env{...}`, add after `LocalIndex: p.g.DBPath(),`:

```go
		Log:        p.g.Log(),
```

- [ ] **Step 5: Run the CLI tests that touch doctor, policy and upgrades**

Run: `gofmt -l internal/cli; go vet ./internal/cli/ && go test -count=1 -run 'Doctor|Policy|Upgrade|Outdated|Migrate|Artifact|Snapshot|Verify' ./internal/cli/`
Expected: no gofmt output; `ok`. The pull/bundle gates call `verifyGraph` too, so a pulled index from this build is checked against its summaries as well.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/commands.go internal/cli/policy.go internal/cli/verify_diff.go internal/cli/depsummary_doctor_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "doctor: compare the dependency summaries with the edges

verify-index recomputes the summaries the policy rules read and fails on
any row that disagrees, unless no rule reads them yet. The policy command
passes its logger, so --debug shows which read a check used."
```

---

### Task 11: Measure the gate and the write cost

**Files:** none changed unless a number is recorded in this plan's Measurements table.

- [ ] **Step 1: Nothing else running.** `pgrep -fl 'go test|graphlume'` shows nothing heavy.

- [ ] **Step 2: Run the gate**

```bash
OUT=${TMPDIR:-/tmp}/graphlume-a2-after.txt
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkPolicyRules100kSymbolsOnDisk' -benchtime 5x -count 5 ./internal/policy/check/ | tee "$OUT"
median() { grep "^$1/" "$2" | awk '{print $1, $3}' | sort -k1,1 -k2,2n |
  awk '{n[$1]++; v[$1, n[$1]] = $2} END {for (k in n) printf "%s %.1f ms\n", k, v[k, int((n[k]+1)/2)] / 1e6}' | sort; }
median BenchmarkPolicyRules100kSymbolsOnDisk "$OUT"
```

Acceptance: `no_new_cycles`, `max_out_degree`, `forbid_edge`, `acyclic_packages` and `all` each **< 100.0 ms** (median of 5). Write every median in the Measurements table.

- [ ] **Step 3: Run the write cost**

```bash
OUT=${TMPDIR:-/tmp}/graphlume-a2-after-write.txt
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkRollupWrite100kSymbolsOnDisk' -benchtime 5x -count 5 ./internal/policy/check/ | tee "$OUT"
median BenchmarkRollupWrite100kSymbolsOnDisk "$OUT"
```

Acceptance: `one_file_refresh` median after minus before (Task 2) **≤ 50 ms**. `full_rebuild` is recorded, not gated. Write both in the Measurements table.

- [ ] **Step 4: Report the in-memory numbers too** (not gated):

```bash
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkPolicyRules100kSymbols$' -benchtime 5x -count 5 ./internal/policy/check/ | grep '^Benchmark'
```

- [ ] **Step 5: If any gate is missed, stop.** Do not change a benchmark, a budget or a rule. Record the number, then profile the slowest case and include the top of the profile in the report:

```bash
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkPolicyRules100kSymbolsOnDisk/forbid_edge' -benchtime 5x \
  -cpuprofile ${TMPDIR:-/tmp}/a2.cpu ./internal/policy/check/ && go tool pprof -top -nodecount 25 ${TMPDIR:-/tmp}/a2.cpu
```

(substitute the sub-benchmark that missed). Report: the medians, the profile's top, and which read dominates (see Open design point 7). Tasks 12–13 wait for the owner.

---

### Task 12: Docs

**Files:**
- Modify: `docs/git-workflow.md` (~172-178)
- Modify: `docs/CLI.md` and `docs/reference/cli.md` (after the `no_new_cycles` paragraph, ~2045-2056)

- [ ] **Step 1: Schema version.** In `docs/git-workflow.md`, replace

```
source says about each table column, and `0005_invariants` stores approved
architectural invariants, so `graphlume status` reports schema v5 and the next
migration is `0006_`. Their comments say why each table, column and
```

with

```
source says about each table column, `0005_invariants` stores approved
architectural invariants, and `0006_dep_summaries` keeps the dependency graph
summed for the policy rules, so `graphlume status` reports schema v6 and the
next migration is `0007_`. Their comments say why each table, column and
```

- [ ] **Step 2: How long a check takes.** In both `docs/CLI.md` and `docs/reference/cli.md`, after the paragraph that ends ``level: file` treats each file as one.`` and before the `| Subcommand and flag | Effect |` table, insert (fill the measured medians from Task 11):

```markdown
**How long a check takes.** `max_out_degree`, `forbid_edge`,
`acyclic_packages` and `no_new_cycles` read summaries the index keeps for them
(schema v6: the strongest dependency between each two directories, and each
definition's number of distinct dependencies at each confidence), then the
individual edges only of what they report. On a 100,000-symbol index each
takes under 100 ms (measured on the synthetic benchmark index: <rule: ms, ...>).
While an index is being written, and after an upgrade to schema v6 until the
next `graphlume index` or `graphlume resolve`, they read every edge instead:
the same answers, in about a second at that size. `graphlume doctor
--verify-index` checks the summaries against the edges.
```

- [ ] **Step 3: Check the two CLI references still match each other where they did**

Run: `diff docs/CLI.md docs/reference/cli.md`
Expected: only the differences that were there before (relative link prefixes such as `../USER_GUIDE.md`).

- [ ] **Step 4: Commit**

```bash
git add docs/git-workflow.md docs/CLI.md docs/reference/cli.md
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "docs: schema v6 and how long a policy check takes

On-disk 100k-symbol index, median of 5: <no_new_cycles> / <max_out_degree> /
<forbid_edge> / <acyclic_packages> / <all> ms (was ~990 ms each). One-file
refresh +<n> ms, full rollup rebuild <before> -> <after> ms."
```

Replace each `<…>` with the measured number before committing.

---

### Task 13: Final verification

- [ ] **Step 1: Build and vet everything**

Run: `go build ./... && go vet ./...`
Expected: no output.

- [ ] **Step 2: The packages this plan touched**

Run: `go test -count=1 ./internal/store/... ./internal/registry/... ./internal/policy/... ./internal/pipeline/... ./internal/capability/... ./internal/cli/...`
Expected: `ok` for every package. A failure is fixed in the code, never by skipping, retrying or loosening the test.

- [ ] **Step 3: Lint what changed**

Run: `golangci-lint run --new-from-rev=<BASE> ./...` (BASE from the Measurements table)
Expected: `0 issues.` A gosec finding is fixed in the code (for example, build a query in a variable from constants only), never with `//nolint` or `#nosec`.

- [ ] **Step 4: Formatting and commit hygiene**

```bash
gofmt -l $(git diff --name-only <BASE> -- '*.go')
git log --format='%an <%ae>%n%b' <BASE>..HEAD | grep -i -E 'co-authored|claude|anthropic' || echo clean
git status --short
```

Expected: no gofmt output; `clean`; only untracked `docs/plans/...` remain. Nothing is pushed.

---

## Spec coverage (self-review)

| Design / brief requirement | Task |
|---|---|
| 0006 with `dep_dir_edges`, `dep_symbol_fanout`, index on `n_medium`, whole-run mark on committed runs | 5 (+ `dep_file_dirs`, FK index: Open points 1–2) |
| Maintenance only in `filerollup.go` full rebuild and scoped update, same transaction | 6 |
| Bulk load: nothing new silently dropped or left un-restored | 6 (`TestBulkLoadKeepsTheDependencySummaryIndexes`; existing `TestDeferAndRestoreReturnTheSchemaExactly`) |
| Directory = `path.Dir` of the slash path, root files `.`; Go vs SQL justified | 6 (`dirOf`, `TestDirOfIsTheRulesDirectory`), header note |
| Optional interface checked before `dependencyEdgeSource`; one read transaction | 8 (`dependencySummarySource`, `graphSource`), Open point 4 |
| Fall back when `file_rollup_dirty` has a row (sentinel included) | 6–8, tests in 4 (Open point 3 adds "published") |
| Evidence on demand with today's choice rules | 3 (shared functions), 8 |
| `no_new_cycles` touched pairs from evidence files plus evidence-less edges from changed sources | 7 (`EdgesWrittenIn`), 8 |
| Byte-identical violations and notes; parity on synthetic, fixtures, random graphs, after ReplaceFile/DeleteFile vs full rebuild | 4, 6, 8, 9 |
| Staleness test with a recording registry; decision in debug logs only | 4, 8 (`Env.Log`) |
| v5 → v6 rehearsal; upgraded index falls back until refreshed; invariants test | 4, 5 (Open points 9–10) |
| `doctor --verify-index` checks both tables | 6 (`VerifyDependencySummaries`), 10 |
| Agent-facing output unchanged | no MCP file is touched; `Evaluate`'s results are pinned by parity |
| Gate < 100 ms each rule and "all"; write cost recorded, one-file ≤ 50 ms; stop if missed | 2, 11 (Open points 5–7) |
| Build, vet, tests, lint from BASE, docs, commits without attribution, never push, never add docs/plans | 12, 13 |

---

## Measurements (filled in during execution)

| What | Before (Task 2) | After (Task 11) | Budget |
|---|---|---|---|
| BASE revision | 0402f37dfa1cab4f2a63f651c468f1f8c76d7d26 | | |
| no_new_cycles (on disk, median of 5) | 1026.3 ms, 381.9 MB/op | 9.0 ms, 8.3 MB/op | < 100 ms |
| max_out_degree | 1011.8 ms, 378.4 MB/op | 0.6 ms, 0.4 MB/op | < 100 ms |
| forbid_edge | 1056.6 ms, 374.5 MB/op | **1019.2 ms**, 28.9 MB/op (MISSED) | < 100 ms |
| acyclic_packages | 1048.7 ms, 378.0 MB/op | **780.7 ms**, 9.4 MB/op (MISSED) | < 100 ms |
| all | 1123.6 ms, 391.7 MB/op | **1801.4 ms**, 42.5 MB/op (MISSED) | < 100 ms |
| one_file_refresh | 1026.0 ms | **1928.5 ms** (+902.5 ms, MISSED) | after − before ≤ 50 ms |
| full_rebuild | 4336.5 ms | 6552.5 ms | recorded |

Load (1/5/15 min): before 4.92/3.90/4.06 at start, 9.64/5.74/4.64 at end; after (rules) 5.51/5.26/4.79 -> 5.53/5.18/4.82; after (write) 5.53/5.18/4.82 -> 4.38/4.44/4.58. Apple M4 Pro, GOARCH=arm64, -benchtime 5x -count 5.
