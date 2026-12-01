# B. Taint walk memory — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the taint walk's memory grow with the definitions it visits instead of definitions × path length, with every report unchanged.

**Architecture:** `walk` in `internal/taint/taint.go` stops copying the path into every queued item. Each walk keeps one arena of steps, each holding the index of the step before it; a queued item carries an arena index and a depth. A path is rebuilt (parents, then reversed) only when a finding is added. The current copying walk is kept in a test file as the reference, and a randomised test proves both produce identical reports.

**Tech Stack:** Go 1.26, standard library only. Design: `docs/plans/2026-11-29-perf-coverage-release-design.md` §B.

**Rules:** no `t.Skip`, retries, longer timeouts, `//nolint`, weakened assertions or relaxed budgets. Commit with `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`, no AI attribution. Never push.

---

## File map

| File | Responsibility |
|---|---|
| `internal/taint/taint.go` (modify `walk`, lines ~325–512; add `pathStep`) | the walk, now on an arena of steps |
| `internal/taint/walk_reference_test.go` (create) | the current copying walk, verbatim, renamed `walkReference`; test-only |
| `internal/taint/walk_equivalence_test.go` (create) | random subgraphs; `walk` ≡ `walkReference`; memory-shape test |
| `docs/reference/mcp-tools.md` (modify `### taint`) | the measured wide-diff limitation |

---

### Task 1: Keep the current walk as the reference

**Files:**
- Create: `internal/taint/walk_reference_test.go`

- [ ] **Step 1: Copy the current `walk` into a test file, renamed**

Run:

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
python3 - <<'EOF'
src = open('internal/taint/taint.go').read()
start = src.index('// walk walks sg from each of its sources, for each rule.\nfunc walk(')
end = src.index('\n// enclosing returns the innermost callable', start)
body = src[start:end].replace('// walk walks sg from each of its sources, for each rule.\nfunc walk(',
    '// walkReference is walk as it was before the step arena: every queued item\n'
    '// carries a copy of its whole path. It is kept, in a test file only, as the\n'
    '// reference walk_equivalence_test.go compares walk against.\nfunc walkReference(', 1)
header = 'package taint\n\nimport (\n\t"context"\n\t"fmt"\n\t"sort"\n\t"strings"\n\n\t"github.com/satyendrakumarsingh/graphlume/pkg/model"\n)\n\n'
open('internal/taint/walk_reference_test.go', 'w').write(header + body.rstrip() + '\n')
EOF
gofmt -l internal/taint; go vet ./internal/taint
```

Expected: no output from `gofmt -l`, `go vet` exits 0. If `go vet` reports an unused import, delete that import line from the header of `walk_reference_test.go` (the body is the only code in the file).

- [ ] **Step 2: Confirm the package still builds and its tests pass**

Run: `go test -count=1 ./internal/taint/`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/taint`

- [ ] **Step 3: Commit**

```bash
git add internal/taint/walk_reference_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "taint: keep the copying walk as a test reference"
```

---

### Task 2: Equivalence test on random subgraphs

**Files:**
- Create: `internal/taint/walk_equivalence_test.go`

- [ ] **Step 1: Write the test**

```go
package taint

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// equivalenceRules exercise every path the walk takes: sinks matched as a
// definition ("store.Exec") and as call text ("os.Exec"), and sanitizers.
var equivalenceRules = []Rule{
	{ID: "cmd", Severity: "critical", Sinks: []string{"os.Exec", "store.Exec"}, Sanitizers: []string{"sanit"}},
	{ID: "sql", Severity: "high", Sinks: []string{"db.Query"}, Sanitizers: []string{"escape"}},
}

// randomSubgraph builds a subgraph the walk can run on: callable definitions
// in a few files, CALLS edges of mixed confidence (cycles included), sink
// definitions, sanitizers, sink call sites and dynamic call sites.
func randomSubgraph(r *rand.Rand) subgraph {
	n := 5 + r.Intn(60)
	files := []string{"api/a.go", "store/s.go", "lib/l.go"}
	confs := []model.Confidence{model.ConfidenceLow, model.ConfidenceMedium, model.ConfidenceHigh, model.ConfidenceExact}
	sg := subgraph{
		syms:   map[int64]Definition{},
		adj:    map[int64][]model.Edge{},
		byFile: map[string][]model.Symbol{},
	}
	for i := 1; i <= n; i++ {
		file := files[r.Intn(len(files))]
		name := fmt.Sprintf("f%d", i)
		switch r.Intn(10) {
		case 0:
			name = "Exec" // a sink definition when it lives in store/
		case 1:
			name = fmt.Sprintf("sanitize%d", i)
		case 2:
			name = fmt.Sprintf("escape%d", i)
		}
		line := i * 10
		s := model.Symbol{ID: int64(i), Kind: model.KindFunction, Name: name, FQN: file + ":" + name,
			Range: model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 8}}}
		sg.syms[s.ID] = Definition{Symbol: s, File: file}
		sg.byFile[file] = append(sg.byFile[file], s)
		switch r.Intn(6) {
		case 0:
			sg.sites = append(sg.sites, CallSite{File: file, Line: line + 2, Name: "Exec", Receiver: "os"})
		case 1:
			sg.sites = append(sg.sites, CallSite{File: file, Line: line + 3, Name: "Query", Receiver: "db"})
		case 2:
			sg.sites = append(sg.sites, CallSite{File: file, Line: line + 4, Name: "eval"})
		}
	}
	for i := 1; i <= n; i++ {
		for k := r.Intn(4); k > 0; k-- {
			dst := int64(1 + r.Intn(n))
			sg.adj[int64(i)] = append(sg.adj[int64(i)], model.Edge{SrcID: int64(i), DstID: dst,
				Kind: model.EdgeCalls, Confidence: confs[r.Intn(len(confs))]})
		}
	}
	for k := 1 + r.Intn(4); k > 0; k-- {
		sg.sources = append(sg.sources, int64(1+r.Intn(n)))
	}
	return sg
}

// The arena walk reports exactly what the copying walk reports: findings,
// their paths and confidences, blindspots and counts, in the same order.
func TestWalkMatchesTheCopyingWalk(t *testing.T) {
	r := rand.New(rand.NewSource(20261129))
	for i := 0; i < 2000; i++ {
		sg := randomSubgraph(r)
		opts := Options{MaxCallDepth: 1 + r.Intn(6), MaxStatesPerSource: 3 + r.Intn(60), MaxSources: 1000}
		var got, want Report
		walk(context.Background(), sg, equivalenceRules, opts, &got)
		walkReference(context.Background(), sg, equivalenceRules, opts, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d (depth %d, budget %d): reports differ\n got: %+v\nwant: %+v",
				i, opts.MaxCallDepth, opts.MaxStatesPerSource, got, want)
		}
	}
}
```

- [ ] **Step 2: Check the identifiers it uses exist**

Run: `grep -n "EdgeCalls\b\|KindFunction\b" pkg/model/*.go | head -3`
Expected: both constants are declared (`EdgeCalls`, `KindFunction`). If `EdgeCalls` is named differently, use the constant whose value is `"CALLS"`.

- [ ] **Step 3: Run it (it passes today: `walk` and `walkReference` are the same code)**

Run: `go test -count=1 -run TestWalkMatchesTheCopyingWalk ./internal/taint/`
Expected: `ok`. This is the safety net for Task 4, not the failing test.

- [ ] **Step 4: Commit**

```bash
git add internal/taint/walk_equivalence_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "taint: test that the walk matches its copying reference on random graphs"
```

---

### Task 3: Failing test — memory grows with path length

**Files:**
- Modify: `internal/taint/walk_equivalence_test.go` (append)

- [ ] **Step 1: Write the failing test**

Append:

```go
// On a call chain, what the walk allocates per definition it visits must not
// grow with the chain's length: copying each path made it grow linearly, so
// the walk's total memory grew with the square of its depth.
func TestWalkMemoryDoesNotGrowWithPathLength(t *testing.T) {
	chain := func(n int) subgraph {
		sg := subgraph{syms: map[int64]Definition{}, adj: map[int64][]model.Edge{}, byFile: map[string][]model.Symbol{}}
		for i := 1; i <= n; i++ {
			s := model.Symbol{ID: int64(i), Kind: model.KindFunction, Name: fmt.Sprintf("f%d", i), FQN: fmt.Sprintf("a/a.go:f%d", i),
				Range: model.Range{Start: model.Position{Line: i * 10}, End: model.Position{Line: i*10 + 5}}}
			sg.syms[s.ID] = Definition{Symbol: s, File: "a/a.go"}
			if i < n {
				sg.adj[int64(i)] = []model.Edge{{SrcID: int64(i), DstID: int64(i + 1), Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh}}
			}
		}
		sg.sources = []int64{1}
		return sg
	}
	perVisit := func(n int) float64 {
		sg := chain(n)
		opts := Options{MaxCallDepth: n + 1, MaxStatesPerSource: n + 1, MaxSources: 1}
		rules := []Rule{{ID: "cmd", Severity: "critical", Sinks: []string{"os.Exec"}}}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var rep Report
		walk(context.Background(), sg, rules, opts, &rep)
		runtime.ReadMemStats(&after)
		return float64(after.TotalAlloc-before.TotalAlloc) / float64(rep.VisitedStates)
	}
	short, long := perVisit(500), perVisit(4000)
	// Linear growth would make long/short about 8; a flat cost keeps it near 1.
	if long > 2*short {
		t.Fatalf("bytes per visited definition grew with the chain: %.0f at 500, %.0f at 4000", short, long)
	}
}
```

Add `"runtime"` to the file's imports.

- [ ] **Step 2: Run it to verify it fails**

Run: `go test -count=1 -run TestWalkMemoryDoesNotGrowWithPathLength ./internal/taint/`
Expected: FAIL with `bytes per visited definition grew with the chain: … at 500, … at 4000` (the long chain about 8× the short one).

---

### Task 4: The step arena

**Files:**
- Modify: `internal/taint/taint.go` (`walk`)

- [ ] **Step 1: Add the arena type** above `// walk walks sg from each of its sources`:

```go
// pathStep is one step of a walk, stored once in the walk's arena; parent is
// the index of the step before it, -1 for the source. A queued definition
// carries its step's index instead of a copy of its path, so the walk's
// memory grows with the definitions it reaches, not with their depth, and a
// path is rebuilt only when a finding needs it.
type pathStep struct {
	step   FlowStep
	parent int32
}
```

- [ ] **Step 2: Replace the queue item and add `pathTo`.** In `walk`, replace

```go
	type item struct {
		id   int64
		path []FlowStep
		conf model.Confidence
	}
```

with

```go
	type item struct {
		id    int64
		at    int32 // the step that reached id, in steps
		depth int   // calls from the source
		conf  model.Confidence
	}
	var steps []pathStep
	// pathTo is the path from the source to the step at, then last when it
	// is not nil.
	pathTo := func(at int32, last *FlowStep) []FlowStep {
		n := 0
		for i := at; i >= 0; i = steps[i].parent {
			n++
		}
		if last != nil {
			n++
		}
		p := make([]FlowStep, n)
		k := n - 1
		if last != nil {
			p[k] = *last
			k--
		}
		for i := at; i >= 0; i = steps[i].parent {
			p[k] = steps[i].step
			k--
		}
		return p
	}
```

- [ ] **Step 3: Seed each walk from the arena.** Replace

```go
			queue := []item{{id: srcID, path: []FlowStep{stepFor(src, "source")}, conf: Ceiling}}
```

with

```go
			steps = append(steps[:0], pathStep{step: stepFor(src, "source"), parent: -1})
			queue := []item{{id: srcID, at: 0, depth: 0, conf: Ceiling}}
```

- [ ] **Step 4: A sink call site builds its path on demand.** Replace

```go
					p := append(append([]FlowStep(nil), cur.path...),
						FlowStep{File: h.site.File, Line: h.site.Line, Symbol: h.sink, Kind: "sink"})
					// Matched on the call's text, not on a binding.
					addFinding(p, weaker(cur.conf, model.ConfidenceMedium), h.sink)
```

with

```go
					last := FlowStep{File: h.site.File, Line: h.site.Line, Symbol: h.sink, Kind: "sink"}
					// Matched on the call's text, not on a binding.
					addFinding(pathTo(cur.at, &last), weaker(cur.conf, model.ConfidenceMedium), h.sink)
```

- [ ] **Step 5: Depth from the item.** Replace

```go
				if len(cur.path)-1 >= opts.MaxCallDepth {
```

with

```go
				if cur.depth >= opts.MaxCallDepth {
```

and in the depth blind spot replace `cur.path[len(cur.path)-1].Symbol` with `steps[cur.at].step.Symbol`.

- [ ] **Step 6: A sink definition and the next definition.** Replace

```go
					if sink, ok := ri.sinkSyms[dst.ID]; ok {
						addFinding(append(append([]FlowStep(nil), cur.path...), stepFor(dst, "sink")), conf, sink)
						continue
					}
					queue = append(queue, item{
						id:   dst.ID,
						path: append(append([]FlowStep(nil), cur.path...), stepFor(dst, "propagate")),
						conf: conf,
					})
```

with

```go
					if sink, ok := ri.sinkSyms[dst.ID]; ok {
						last := stepFor(dst, "sink")
						addFinding(pathTo(cur.at, &last), conf, sink)
						continue
					}
					steps = append(steps, pathStep{step: stepFor(dst, "propagate"), parent: cur.at})
					queue = append(queue, item{id: dst.ID, at: int32(len(steps) - 1), depth: cur.depth + 1, conf: conf})
```

- [ ] **Step 7: Build and vet**

Run: `gofmt -l internal/taint; go vet ./internal/taint/`
Expected: no output, exit 0. `grep -n "cur.path" internal/taint/taint.go` prints nothing.

- [ ] **Step 8: Run the memory test — it passes now**

Run: `go test -count=1 -run TestWalkMemoryDoesNotGrowWithPathLength ./internal/taint/`
Expected: `ok`

- [ ] **Step 9: Run the equivalence test and the whole package**

Run: `go test -count=1 ./internal/taint/`
Expected: `ok` — `TestWalkMatchesTheCopyingWalk` proves 2,000 random reports are identical.

- [ ] **Step 10: Commit**

```bash
git add internal/taint/taint.go internal/taint/walk_equivalence_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "taint: walk on an arena of steps instead of copying each path

Every queued definition copied the whole path before it, so a walk's memory
grew with definitions x depth: 9.2 GB per run on a diff reaching most of a
100k-symbol index. Each step is now stored once with the index of the step
before it, and a path is rebuilt only when a finding is added. Reports are
unchanged: 2,000 random subgraphs give identical reports to the copying walk."
```

---

### Task 5: Measure and record

**Files:**
- Modify: `docs/reference/mcp-tools.md` (`### taint` section)

- [ ] **Step 1: Run the benchmark on a native build**

Run:

```bash
GOARCH=arm64 go test -run '^$' -bench 'BenchmarkTaintDiffScoped' -benchtime 5x -benchmem ./internal/mcp/ | grep '^Benchmark'
```

Expected: three lines. Before this change they were: `diff_scoped` 14.6 ms, 7.2 MB/op; `diff_reaching_most` 5.1 s, 9.2 GB/op; `whole_index` 4.7 s, 9.1 GB/op. Acceptance: `diff_reaching_most` and `whole_index` under **1 GB/op**; `diff_scoped` still well under 400 ms. Write the three new lines down.

- [ ] **Step 2: If any acceptance number fails, stop.** Do not change the benchmark or the budget; report the measured numbers and the profile (`-cpuprofile`/`-memprofile`, `go tool pprof -top`) to the owner.

- [ ] **Step 3: Record the wide-diff time as a known limitation.** In `docs/reference/mcp-tools.md`, in `### taint`, after the bullet that begins `- Either way, only what the walked entry points reach is read`, add (numbers from Step 1):

```markdown
- **Cost on a wide change.** A change reached by most entry points is walked
  like the whole index: on a 100,000-definition synthetic index that took
  <whole_index seconds> s and <whole_index MB> MB per call (Apple M4 Pro), and
  memory grows with the definitions reached, not with path length. The
  narrow case, one changed file, took <diff_scoped ms> ms.
```

Replace each `<…>` with the measured number before saving; the file must contain no `<` placeholder afterwards (`grep -n "<whole_index\|<diff_scoped" docs/reference/mcp-tools.md` prints nothing).

- [ ] **Step 4: Commit**

```bash
git add docs/reference/mcp-tools.md
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "docs: state what a taint walk of a wide change costs, measured"
```

The CHANGELOG line for this change is written in plan F.
