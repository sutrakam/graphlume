# WS8 Graph navigation, topology and exports (G2, G3, G4) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `path`, `why`, `explore` and the MCP `trace` tool honour edge kinds and confidence consistently. Add god nodes and surprising links to `communities`, and close every verified defect in `export`. Add a Cypher exporter, `graphlume docs --report` (GRAPH_REPORT.md) and `graphlume docs --wiki`.

**Architecture:** All new behaviour is computed on demand from the committed run, with no migration and no new table. Path search keeps `graph.PathsMatching` (forward, level-synchronous BFS). One shared kind vocabulary (`model.ParseEdgeKind`, `graph.ParsePathKinds`) feeds both the CLI and MCP. Topology stays file-level inside `internal/capability/communities`, and every new figure is a raw count labelled "topological", never a confidence. Exports keep the `export.Exporter` interface. Drawing formats gain a node cap that collapses to communities. The graph report is a pure renderer in `internal/docs` with golden tests. Secret-bearing paths follow one policy, enforced through `security.IsSecretBearingPath`.

**Tech Stack:** Go 1.24 (pure Go, `CGO_ENABLED=0`), SQLite through `internal/store`, cobra, the MCP go-sdk, and `internal/analyze/{cluster,metrics}`.

All line numbers refer to commit 90d7c8f (`SNAP`).

---

## 1. Scope

| ID | Defect / gap | Task |
|---|---|---|
| G2 | MCP `trace` kinds are case-sensitive (`["calls"]` finds nothing), unknown kinds and an unknown `min_confidence` are silently accepted | 1, 2 |
| G2 | CLI `path` ignores edge kinds and confidence (`structure.go:452` passes nil kinds and no floor), follows CONTAINS/EXPOSES while help says "calls and references" | 1, 3 |
| G2 | Hop rendering can show an edge of a kind the filter excluded (`EdgeBetween` ignores filters) | 3 |
| G2 | `path X X` prints "Route 1 (0 hop(s))"; disambiguation hint says `--path` instead of `--from-path`/`--to-path` | 4 |
| G2 | `why` with an unknown symbol says "No edge ... is recorded" and exits 0 | 5 |
| G2 | `explore --min-confidence high` says "(no outgoing calls recorded)" when callees were filtered | 6 |
| G2 | `explore` lacks DB tables, config keys, owners (WS7) and rationale (WS9 G1) sections; MCP `explore` too | 7 |
| G2 | Bidirectional search is optional: a benchmark gate at 1.5M edges decides it | 8 |
| G3 | God nodes are absent; `metrics.Betweenness` (`centrality.go:204`) has no production caller; super-hubs are not excluded | 9, 11 |
| G3 | The bridge between communities is only a count, and no edge is named | 10 |
| G3 | Surfacing in CLI `communities`, MCP `communities`, and a determinism test for both new outputs | 12 |
| G4 | `export --min-confidence exact` is always empty because the floor is applied to symbol confidence (`export.go:315`), and the message (`export.go:510-521`) claims the index has no exact facts | 13 |
| G4 | `--out` overwrites a 0444 file and resets it to 0644, and replaces a symlink | 14 |
| G4 | CLI `outline` prints a secret value from `secrets/vault.py` (found while planning; see Task 15) | 15 |
| G4 | Secret-bearing paths appear in every export format, with no single policy | 16 |
| G4 | DOT: a raw newline stays inside a quoted id | 17 |
| G4 | SVG is uncapped O(n²) (808 s on 21,851 nodes) and labels clip at the right edge | 18, 19, 20 |
| G4 | No Cypher exporter; edge `source` is not in `metrics.Edge` | 21, 22 |
| G4 | No GRAPH_REPORT.md | 23, 24 |
| G4 | Optional wiki mode | 25 |
| all | Docs/help text, CHANGELOG, verification | 26, 27, 28 |

The catalog is wrong on several points. This plan follows the code:
- **No `symbol_topology` table.** Topology is computed on demand, at about 1 s on the self index, so no migration is needed.
- **Communities are not `high` confidence.** No new figure carries a confidence tier, and every one is labelled "topological".
- **`SUBSCRIBES` and `CO_CHANGES` are not edge kinds.** The real kind is `CONSUMES`, and co-change is git history, not an edge.
- **Bidirectional BFS is not needed today.** Forward BFS takes 0.16 to 0.38 s on self. Task 8 decides whether it is ever needed.
- **`export --format report` and `--format html` are out.** The report goes under `docs` (Decision D6). The HTML snapshot is Lane C's portal static export (see Rebase risk).
- **Communities stay file-level.** Symbol-level communities exceed `communities.MaxLinks` (250,000) on the large repositories BENCHMARKS.md lists (for example Elasticsearch, with 1,527,008 edges), so symbol-level topology is deferred.

## 2. Decisions needed from owner

| # | Decision | Recommended default |
|---|---|---|
| D1 | Which edge kinds `path` and `trace` follow by default | **Flow kinds:** CALLS, REFERENCES, INSTANTIATES, EXPOSES, READS, WRITES, PUBLISHES, CONSUMES. The `trace` description promises "how does this request end up writing that table", which needs EXPOSES and WRITES, so "calls and references" alone breaks a documented use. CONTAINS, IMPORTS, EXTENDS, IMPLEMENTS, TESTED_BY and the rest are followed only when named. `--kinds all` follows every kind. The help text is rewritten to list the kinds. |
| D2 | Default `path --min-confidence` | **low** (no floor), the same as MCP `trace` (`parseMinConfidence` returns low for an empty value). Every hop already prints its confidence. A `high` default would hide the only route in a heuristically resolved language. |
| D3 | `export --min-confidence` semantics | **An edge at or above the floor carries both endpoints.** A symbol is kept if its own confidence meets the floor or an edge at the floor names it. `exact` then exports the compiler-proven subgraph (78,499 edges on self). Behaviour at high, medium and low is unchanged except that endpoints of kept edges are no longer dropped as dangling. |
| D4 | One secret-path policy | **Content never; paths may be named; definitions are enumerated only on request.** Bulk surfaces omit symbols defined in secret-bearing files (`security.IsSecretBearingPath`) by default and say how many they omitted: `export` (every format), `docs --report`, `docs --wiki`, and communities' surprising links. `export --include-secret-paths` opts back in to names only. Named lookups (`symbol`, `callers`, `callees`, `why`, `path`, `explore`) still answer: hiding a caller would under-report a blast radius, and the excerpts are already redacted. `outline` of a secret-bearing file prints the suppression notice, never content. MCP gets no opt-in, because agent arguments are untrusted. Config key names stay, unless the key is defined in a secret-bearing file. |
| D5 | Drawing node cap | **2,000.** svg.go measures 1,000 nodes at 1.17 s and 2,000 at 4.58 s. The catalog's 5,000 extrapolates to about 28 s, which is not interactive. `--max-nodes` overrides it. |
| D6 | `docs --report` vs `export --format report` | **`docs --report`.** The `Exporter` interface encodes one `metrics.Graph`, while the report needs communities, history and policy. `docs` already has `--out`, `--check` and golden tests. `--check` covers GRAPH_REPORT.md only when `--report` is passed, because its hotspot section moves with every commit. |
| D7 | Surprising-link threshold | **Relationships, not file links.** A community pair joined by at most 2 relationships in total (`SurpriseMaxRelationships = 2`) counts, which is stricter than "at most 2 file links" because one link can weigh many relationships. Groups of one file are excluded. |
| D8 | Super-hub exclusion constants | **More than `max(p99 linked files, 50)` and local clustering below 0.10.** The floor of 50 is `graph/hubprune.go`'s `minHubDegree`. Excluded hubs are listed, never hidden. |
| D9 | Carry edge `source` in exports | **Add `Source` to `metrics.Edge`** and write it in DOT, GraphML, JSON and Cypher, only when it is set, so existing byte-stable outputs for edges without a source do not change. CSV and SVG state it in `Lossy()`. |
| D10 | Bidirectional BFS | **Not planned.** Task 8's benchmark decides: if unreachable-route p95 exceeds 2 s at 1.5M edges, open a follow-up plan. |

## 3. Rebase risk

| File | Lane | Risk |
|---|---|---|
| `internal/mcp/structure.go`, `internal/mcp/tools.go` (trace description, outline), `internal/mcp/explore.go`, `internal/mcp/communities.go` | A (stateless MCP, max_bytes caps), C (PR review brief prompt), G (structural boosts) | Response shaping may move. Re-apply the item additions on top of Lane A's caps; the new items go through `Response.Bound` like every other item. |
| `docs/reference/mcp-tools.md` | A, C, G | Description text conflicts. Regenerate after rebase. |
| `internal/cli/policy.go` (`evaluatePolicy`, called from Task 24) | B (policy lock, tighten-only precedence), E (verify checks policy) | If Lane B changes `evaluatePolicy`'s signature, Task 24's `graphReportInput` follows it. |
| `internal/capability/hotspots` (read by Task 24) | B (per-(repo, head_sha) cache) | Use Lane B's cached ranking if it lands first, instead of a second `hotspots.Rank`. |
| `internal/cli/export.go`, `internal/export/export.go` | C (portal static export, `TestPortalExport*`) | Lane C owns the HTML snapshot. This plan adds no `html` format. Lane C's portal should call `export.CollapseToCommunities` (Task 18) with `export.DefaultMaxDrawnNodes`. Do not duplicate its renderer. |
| `internal/cli/query.go` (`reportAmbiguity`), `resolveTarget` | C (generated-to-source redirects) | Signature change in Task 4 touches every call site. |
| `pkg/model/model.go` | any lane adding an `EdgeKind` | `TestEdgeKindsListsEveryDeclaredConstant` (Task 1) fails until `EdgeKinds()` lists the new kind. That is intended. |
| `internal/capability/neighborhood` | WS7 (owners/CODEOWNERS), WS9 G1 (rationale) | WS7 fills the `owners` section, either by emitting `OWNED_BY` edges or by replacing its spec. WS9 G1 adds a `rationale` `Section` here. Both sections are optional by presence. |

## 4. File Structure

Create:
- `pkg/model/edgekind.go`: `EdgeKinds()`, `ParseEdgeKind()`.
- `internal/graph/pathkinds.go`: `PathKinds()`, `ParsePathKinds()`.
- `internal/graph/bench_scale_test.go`: 1.5M-edge path benchmark.
- `internal/capability/neighborhood/neighborhood.go` (+ test): explore sections shared by the CLI and MCP.
- `internal/analyze/metrics/clustering.go` (+ test): `Graph.Neighbours`, `LocalClustering`.
- `internal/capability/communities/topology.go` (+ test): surprising links, god nodes, excluded hubs.
- `internal/export/collapse.go` (+ test): `CollapseToCommunities`, `DefaultMaxDrawnNodes`.
- `internal/export/cypher.go` (+ test, fuzz): Cypher exporter.
- `internal/docs/graphreport.go`, `internal/docs/wiki.go` (+ tests, goldens under `internal/docs/testdata/`).
- `internal/cli/path_test.go`, `internal/cli/outline_secret_test.go`, `internal/cli/export_target_test.go`.

Modify:
- `internal/cli/{structure.go,why.go,explore.go,query.go,communities.go,export.go,prune.go,docs.go}`
- `internal/mcp/{structure.go,tools.go,explore.go,communities.go}`
- `internal/registry/{structure.go,filelinks.go}`
- `internal/capability/communities/communities.go`
- `internal/analyze/metrics/metrics.go`
- `internal/export/{export.go,dot.go,graphml.go,json.go,csv.go,svg.go}`
- `internal/security/redact.go`
- `docs/reference/{cli.md,mcp-tools.md}`, `CHANGELOG.md`

---

## Task 1: One edge-kind vocabulary

**Files:**
- Create: `pkg/model/edgekind.go`, `pkg/model/edgekind_test.go`, `internal/graph/pathkinds.go`, `internal/graph/pathkinds_test.go`

- [ ] **Step 1: Write the failing tests**

`pkg/model/edgekind_test.go`:
```go
package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

func TestParseEdgeKindIsCaseInsensitiveAndClosed(t *testing.T) {
	for in, want := range map[string]EdgeKind{
		"calls": EdgeCalls, "CALLS": EdgeCalls, " Writes ": EdgeWrites, "configured_by": EdgeConfigures,
	} {
		if got, ok := ParseEdgeKind(in); !ok || got != want {
			t.Errorf("ParseEdgeKind(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "SUBSCRIBES", "CO_CHANGES", "call"} {
		if _, ok := ParseEdgeKind(bad); ok {
			t.Errorf("ParseEdgeKind(%q) accepted a kind the model does not declare", bad)
		}
	}
}

// TestEdgeKindsListsEveryDeclaredConstant reads model.go itself, so a kind
// added there and not to EdgeKinds fails here instead of being unreachable
// from every --kinds flag.
func TestEdgeKindsListsEveryDeclaredConstant(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "model.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "EdgeKind" {
				continue
			}
			for _, v := range vs.Values {
				s, err := strconv.Unquote(v.(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				declared = append(declared, s)
			}
		}
	}
	var listed []string
	for _, k := range EdgeKinds() {
		listed = append(listed, string(k))
	}
	sort.Strings(declared)
	sort.Strings(listed)
	if len(declared) == 0 || !reflect.DeepEqual(declared, listed) {
		t.Fatalf("EdgeKinds() = %v\nmodel.go declares %v", listed, declared)
	}
}
```

`internal/graph/pathkinds_test.go`:
```go
package graph

import (
	"reflect"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestParsePathKinds(t *testing.T) {
	got, err := ParsePathKinds([]string{"writes,calls", "CALLS"})
	if err != nil || !reflect.DeepEqual(got, []model.EdgeKind{model.EdgeCalls, model.EdgeWrites}) {
		t.Errorf("ParsePathKinds = %v, %v", got, err)
	}
	if got, err := ParsePathKinds(nil); err != nil || !reflect.DeepEqual(got, PathKinds()) {
		t.Errorf("no kinds must mean the flow kinds, got %v, %v", got, err)
	}
	if got, err := ParsePathKinds([]string{"All"}); err != nil || got != nil {
		t.Errorf("'all' must mean every kind (nil), got %v, %v", got, err)
	}
	if _, err := ParsePathKinds([]string{"subscribes"}); err == nil || !strings.Contains(err.Error(), "calls") {
		t.Errorf("an unknown kind must be refused with the valid ones named, got %v", err)
	}
	if _, err := ParsePathKinds([]string{"all", "calls"}); err == nil {
		t.Error("'all' combined with a kind must be refused")
	}
	for _, k := range PathKinds() {
		if k == model.EdgeContains || k == model.EdgeImports {
			t.Errorf("default path kinds include structural kind %s", k)
		}
	}
}

func FuzzParsePathKinds(f *testing.F) {
	for _, s := range []string{"calls", "all", "CALLS,writes", ",,", "contains, IMPORTS"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		kinds, err := ParsePathKinds([]string{s})
		if err != nil {
			return
		}
		for _, k := range kinds {
			if _, ok := model.ParseEdgeKind(string(k)); !ok {
				t.Fatalf("ParsePathKinds(%q) returned undeclared kind %q", s, k)
			}
		}
	})
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./pkg/model/ ./internal/graph/ -run 'ParseEdgeKind|EdgeKindsLists|ParsePathKinds' -count=1`
Expected: build fails with `undefined: ParseEdgeKind`, `undefined: EdgeKinds`, `undefined: ParsePathKinds`, `undefined: PathKinds`.

- [ ] **Step 3: Implement**

`pkg/model/edgekind.go`:
```go
package model

import "strings"

// EdgeKinds lists every edge kind in declaration order. A fresh slice per
// call: the vocabulary is closed, and a shared slice would be mutable state.
func EdgeKinds() []EdgeKind {
	return []EdgeKind{
		EdgeContains, EdgeImports, EdgeReferences, EdgeCalls, EdgeDocuments, EdgeInstantiates,
		EdgeExtends, EdgeImplements, EdgeDependsOn, EdgeExposes, EdgeReads, EdgeWrites,
		EdgePublishes, EdgeConsumes, EdgeTestedBy, EdgeConfigures, EdgeTracesTo, EdgeViolates,
		EdgeOwnedBy, EdgeChangedBy,
	}
}

// ParseEdgeKind reads a kind the way a person or an agent writes one: any
// case, surrounding space ignored. The stored form is upper case, and a
// filter that compared the caller's spelling to it found nothing for "calls".
func ParseEdgeKind(s string) (EdgeKind, bool) {
	want := strings.ToUpper(strings.TrimSpace(s))
	for _, k := range EdgeKinds() {
		if string(k) == want {
			return k, true
		}
	}
	return "", false
}
```

`internal/graph/pathkinds.go`:
```go
package graph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// PathKinds is what a route follows when the caller names no kinds: how
// control and data flow, not how code is nested or declared. A route from a
// compose service through CONTAINS to an endpoint is a true statement about
// the configuration, but it answers a different question from "how does this
// reach that", so it is followed only on request.
func PathKinds() []model.EdgeKind {
	return []model.EdgeKind{
		model.EdgeCalls, model.EdgeReferences, model.EdgeInstantiates, model.EdgeExposes,
		model.EdgeReads, model.EdgeWrites, model.EdgePublishes, model.EdgeConsumes,
	}
}

// ParsePathKinds turns a caller's kinds into a filter. Entries may hold
// comma-separated lists and any case. No kinds means PathKinds; "all" alone
// means every kind (nil, which the traversal reads as no filter). An unknown
// kind is an error naming the valid ones, never a filter that matches nothing.
func ParsePathKinds(raw []string) ([]model.EdgeKind, error) {
	var tokens []string
	for _, r := range raw {
		for _, p := range strings.Split(r, ",") {
			if p = strings.TrimSpace(p); p != "" {
				tokens = append(tokens, p)
			}
		}
	}
	if len(tokens) == 0 {
		return PathKinds(), nil
	}
	if len(tokens) == 1 && strings.EqualFold(tokens[0], "all") {
		return nil, nil
	}
	out := make([]model.EdgeKind, 0, len(tokens))
	seen := make(map[model.EdgeKind]bool, len(tokens))
	for _, t := range tokens {
		if strings.EqualFold(t, "all") {
			return nil, fmt.Errorf("'all' cannot be combined with other kinds")
		}
		k, ok := model.ParseEdgeKind(t)
		if !ok {
			return nil, fmt.Errorf("unknown edge kind %q: use %s, or all", t, kindNames())
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func kindNames() string {
	ks := model.EdgeKinds()
	names := make([]string, len(ks))
	for i, k := range ks {
		names[i] = strings.ToLower(string(k))
	}
	return strings.Join(names, ", ")
}
```

- [ ] **Step 4: Run them and confirm they pass**

Same command, plus `go test ./internal/graph/ -run '^$' -fuzz FuzzParsePathKinds -fuzztime 20s`. Expected: `ok` for both packages, and the fuzz run ends without a failure.

- [ ] **Step 5: Commit**

```bash
git add pkg/model/edgekind.go pkg/model/edgekind_test.go internal/graph/pathkinds.go internal/graph/pathkinds_test.go
git commit -m "Add a case-insensitive edge-kind vocabulary and the default path kinds"
```

---

## Task 2: MCP `trace` normalizes kinds, validates confidence, answers same-symbol

**Files:**
- Modify: `internal/mcp/structure.go:44` (Kinds schema), `:512-531` (validation), `:613-619` (kinds loop), after waypoint resolution (~`:575`), `internal/mcp/tools.go:628-632` (description)
- Test: `internal/mcp/trace_kinds_test.go`

- [ ] **Step 1: Write the failing test**

```go
package mcp

import (
	"strings"
	"testing"
)

func TestTraceKindsAreCaseInsensitiveAndValidated(t *testing.T) {
	fs := newFullServer(t, seedChain)
	for _, kinds := range [][]string{{"calls"}, {"CALLS"}, {"Calls"}} {
		res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf", "kinds": kinds})
		if text := resultText(res); res.IsError || !strings.Contains(text, "entry -> middle") {
			t.Errorf("kinds %v found no route:\n%s", kinds, text)
		}
	}
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf", "kinds": []string{"subscribes"}})
	if text := resultText(res); !res.IsError || !strings.Contains(text, "unknown edge kind") {
		t.Errorf("an unknown kind must be refused:\n%s", text)
	}
	res = callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "leaf", "min_confidence": "certain"})
	if !res.IsError {
		t.Errorf("an unknown min_confidence must be refused:\n%s", resultText(res))
	}
}

func TestTraceSameSymbolSaysSo(t *testing.T) {
	fs := newFullServer(t, seedChain)
	res := callTool(t, fs.sess, "trace", map[string]any{"from": "entry", "to": "entry"})
	text := resultText(res)
	if res.IsError || !strings.Contains(text, "same symbol") || strings.Contains(text, "0 hop(s)") {
		t.Errorf("from == to must say so, not print an empty route:\n%s", text)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mcp/ -run 'TraceKinds|TraceSameSymbol' -count=1`
Expected: FAIL. `kinds [calls] found no route`, `an unknown kind must be refused`, `an unknown min_confidence must be refused`, and `from == to must say so` (the output contains "0 hop(s) each").

- [ ] **Step 3: Implement**

Insert this in `traceCallPath` right after the `depth` switch (after line 531):
```go
	kinds, err := graph.ParsePathKinds(args.Kinds)
	if err != nil {
		return failWith("invalid_argument",
			"Pass kinds as edge kinds such as 'calls' or 'writes' (any case), ['all'] for every kind, or omit them.",
			"%v", err)
	}
	minConf, err := parseMinConfidence(args.MinConfidence)
	if err != nil {
		return failWith("invalid_argument",
			"Pass min_confidence as exact, high, medium or low, or omit it.", "%v", err)
	}
```
Delete lines 613-619, the old `var kinds` loop and `minConf := model.Confidence(args.MinConfidence)`. The `PathsThrough` call already takes `kinds, minConf`.

Insert this after the `through` waypoint loop (before the exclude block):
```go
	if from.Target.ID == to.Target.ID && len(waypoints) == 0 {
		return s.reply(ctx, req, &Response{
			IndexRevision: from.RunID, IndexStatus: from.Status,
			Summary: fmt.Sprintf("from and to are the same symbol, %s (%s:%d), so there is no route to show.",
				from.Target.Name, from.Target.FilePath, from.Target.StartLine),
		})
	}
```

Change line 44:
```go
	Kinds    []string `json:"kinds,omitempty" jsonschema:"Edge kinds to follow, any case, e.g. ['calls','writes']. Default: calls, references, instantiates, exposes, reads, writes, publishes, consumes. ['all'] follows every kind, contains and imports included."`
```
Change `tools.go:628-629`. The `"trace"` description opens with:
```go
		"trace": "Find how one symbol reaches another: the shortest chains of calls, references, " +
			"instantiations, route-to-handler links and data access (reads, writes, publishes, consumes) " +
			"from 'from' to 'to', hop by hop, each hop with its file, line and confidence. " +
```
Keep the rest of the description unchanged. If `model` is no longer referenced in `structure.go`, the compiler says so; it still is (`callableKinds` and `model.Confidence` elsewhere in the file).

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mcp/ -run 'Trace' -count=1`
Expected: `ok`, with `TestTraceCallPath*` still green.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/structure.go internal/mcp/tools.go internal/mcp/trace_kinds_test.go
git commit -m "trace: accept edge kinds in any case, refuse unknown kinds and confidences, answer from == to"
```

---

## Task 3: CLI `path` takes `--kinds` and `--min-confidence`; hops render the edge that matched

**Files:**
- Modify: `internal/registry/structure.go:607-634` (`EdgeBetween`), `internal/cli/structure.go:407-541` (`newPathCmd`), `internal/mcp/structure.go` `hopItem` (~`:676`)
- Test: `internal/registry/edgebetween_test.go`, `internal/cli/path_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/registry/edgebetween_test.go`:
```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestEdgeBetweenMatchingHonoursKindsAndFloor(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := New(db)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h", ParseStatus: "ok"}
	fid, _ := w.AddFile(ctx, &f)
	sym := func(name string, line int) int64 {
		s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: name, FQN: "a." + name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	a, b := sym("A", 1), sym("B", 5)
	_ = w.Flush(ctx)
	_ = w.Close()
	ev := model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceSourceCode}
	if _, err := r.AddResolvedEdges(ctx, run.ID, []model.Edge{
		{SrcID: a, DstID: b, Kind: model.EdgeReferences, Confidence: model.ConfidenceHigh, Evidence: ev},
		{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceLow, Evidence: ev},
	}); err != nil {
		t.Fatal(err)
	}
	if e, ok, err := r.EdgeBetweenMatching(ctx, run.ID, a, b, []string{"CALLS"}, ""); err != nil || !ok || e.Kind != "CALLS" {
		t.Errorf("kind filter: %+v ok=%v err=%v", e, ok, err)
	}
	if _, ok, err := r.EdgeBetweenMatching(ctx, run.ID, a, b, []string{"CALLS"}, model.ConfidenceHigh); err != nil || ok {
		t.Errorf("a low CALLS edge passed a high floor (ok=%v err=%v)", ok, err)
	}
	if e, ok, _ := r.EdgeBetween(ctx, run.ID, a, b); !ok || e.Kind != "REFERENCES" {
		t.Errorf("EdgeBetween must still return the strongest edge, got %+v", e)
	}
}
```

`internal/cli/path_test.go`:
```go
package cli

import (
	"strings"
	"testing"
)

// lowRouteFixture is verify/graph/fxlow's TypeScript pair: tsDyn reaches
// zapUnique only through a low call on an untyped receiver, and zapUnique
// calls tsFinal at high.
func lowRouteFixture(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"app/dyn.ts": "export function tsDyn(f: any) {\n  f().zapUnique();\n}\n",
		"lib/z.ts":   "export class Z {\n  zapUnique() { return tsFinal(); }\n}\n\nexport function tsFinal() { return 1; }\n",
	})
	indexProject(t, root)
	return root
}

func TestPathHonoursMinConfidence(t *testing.T) {
	root := lowRouteFixture(t)
	all, err := run(t, root, "path", "tsDyn", "tsFinal")
	if err != nil || !strings.Contains(all, "Route 1 (2 hop(s))") || !strings.Contains(all, "low") {
		t.Fatalf("the default floor must find the two-hop route through the low call: %v\n%s", err, all)
	}
	high, err := run(t, root, "path", "tsDyn", "tsFinal", "--min-confidence", "high")
	if err != nil {
		t.Fatalf("path --min-confidence high: %v\n%s", err, high)
	}
	if !strings.Contains(high, "No route found") || strings.Contains(high, "-calls->") {
		t.Errorf("a route needing a low edge was shown at --min-confidence high:\n%s", high)
	}
	if _, err := run(t, root, "path", "tsDyn", "tsFinal", "--min-confidence", "certain"); err == nil {
		t.Error("an unknown --min-confidence must be refused")
	}
}

func TestPathFollowsFlowKindsByDefault(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"docker-compose.yml": "services:\n  apisvc:\n    build: ./svc\n    ports:\n      - \"8080:8080\"\n",
		"svc/go.mod":         "module example.com/svc\n\ngo 1.22\n",
		"svc/main.go": "package main\n\nimport \"net/http\"\n\n" +
			"func handleOrders(w http.ResponseWriter, r *http.Request) { persist() }\n\nfunc persist() {}\n\n" +
			"func main() {\n\thttp.HandleFunc(\"/orders\", handleOrders)\n\t_ = http.ListenAndServe(\":8080\", nil)\n}\n",
	})
	indexProject(t, root)
	def, err := run(t, root, "path", "apisvc", "persist")
	if err != nil {
		t.Fatalf("path: %v\n%s", err, def)
	}
	if strings.Contains(def, "-contains->") {
		t.Errorf("the default walk followed a CONTAINS edge:\n%s", def)
	}
	for _, kinds := range []string{"all", "CONTAINS,exposes,Calls"} {
		out, err := run(t, root, "path", "apisvc", "persist", "--kinds", kinds)
		if err != nil || !strings.Contains(out, "-contains->") || !strings.Contains(out, "-exposes->") {
			t.Errorf("--kinds %s did not follow the compose route: %v\n%s", kinds, err, out)
		}
	}
	if _, err := run(t, root, "path", "apisvc", "persist", "--kinds", "subscribes"); err == nil {
		t.Error("an unknown --kinds value must be refused")
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/registry/ ./internal/cli/ -run 'EdgeBetweenMatching|PathHonours|PathFollowsFlow' -count=1`
Expected: build fails with `r.EdgeBetweenMatching undefined`. After Step 3's registry half: `unknown flag: --min-confidence`, then `unknown flag: --kinds`, and `the default walk followed a CONTAINS edge`.

- [ ] **Step 3: Implement**

`internal/registry/structure.go`: replace `EdgeBetween` (607-634):
```go
// EdgeBetween returns the strongest edge from srcID to dstID, of any kind.
func (r *Registry) EdgeBetween(ctx context.Context, runID, srcID, dstID int64) (EdgeHit, bool, error) {
	return r.EdgeBetweenMatching(ctx, runID, srcID, dstID, nil, "")
}

// EdgeBetweenMatching is EdgeBetween restricted to kinds (empty: every kind)
// and to edges at or above minConf (empty: no floor). A route found under a
// filter is rendered with the edge that satisfied it, never with a stronger
// parallel edge of a kind the caller excluded.
func (r *Registry) EdgeBetweenMatching(ctx context.Context, runID, srcID, dstID int64, kinds []string, minConf model.Confidence) (EdgeHit, bool, error) {
	where := `e.index_run_id = ? AND e.src_id = ? AND e.dst_id = ?`
	args := []any{runID, srcID, dstID}
	if len(kinds) > 0 {
		where += ` AND e.kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	if rank := minConf.Rank(); rank > 0 {
		where += ` AND ` + fmt.Sprintf(confidenceRankCase, "e.confidence") + ` >= ?`
		args = append(args, rank)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, src.name, srcf.path, e.dst_id, dst.name,
		       e.kind, e.confidence, e.source, COALESCE(e.detail,''),
		       e.evidence_file, e.evidence_line, e.evidence_col
		  FROM edges e
		  JOIN symbols src  ON src.id = e.src_id
		  JOIN files   srcf ON srcf.id = src.file_id
		  JOIN symbols dst  ON dst.id = e.dst_id
		 WHERE `+where+`
		 ORDER BY `+fmt.Sprintf(confidenceRankCase, "e.confidence")+` DESC, e.kind, e.evidence_line
		 LIMIT 1`, args...)
	if err != nil {
		return EdgeHit{}, false, fmt.Errorf("registry: edge %d -> %d: %w", srcID, dstID, err)
	}
	defer rows.Close()
	if !rows.Next() {
		return EdgeHit{}, false, rows.Err()
	}
	var e EdgeHit
	if err := rows.Scan(&e.SrcID, &e.SrcName, &e.SrcPath, &e.DstID, &e.DstName,
		&e.Kind, &e.Confidence, &e.Source, &e.Detail,
		&e.EvidenceFile, &e.EvidenceLine, &e.EvidenceCol); err != nil {
		return EdgeHit{}, false, fmt.Errorf("registry: scan edge: %w", err)
	}
	return e, true, rows.Err()
}
```

`internal/cli/structure.go` `newPathCmd`:
- Add `kindsFlag []string` and `minConfidence string` to the `var` block.
- Replace `Long` with:
```
Finds the shortest routes from one symbol to another.

  graphlume path handleCallback saveTransaction
  graphlume path Execute openReadOnly --max-depth 8
  graphlume path handleOrder ordersTable --min-confidence high
  graphlume path apisvc persist --kinds contains,exposes,calls

By default a route follows calls, references, instantiations, a route's link
to its handler (exposes) and data access (reads, writes, publishes, consumes).
Structural edges (contains, imports, extends, implements, tested_by and the
rest) are followed only when --kinds names them; --kinds all follows every
kind. The agent tool trace uses the same default.

--min-confidence removes weaker edges from the search itself, so a route that
needs a low edge is not shown at --min-confidence high.

Each hop is printed with the file and line that evidences it and the confidence
of that one relationship. A route is as trustworthy as its weakest hop.

Only SHORTEST routes are shown. "No route found" is not proof of independence:
a route passes only through relationships the index bound, so one unresolved
call, an interface dispatch or a callback anywhere along the way breaks it.
```
- In `RunE`, after `checkDiagramFormat`:
```go
			kinds, err := graph.ParsePathKinds(kindsFlag)
			if err != nil {
				return fmt.Errorf("--kinds: %w", err)
			}
			floor := model.Confidence(strings.ToLower(strings.TrimSpace(minConfidence)))
			if !floor.Valid() {
				return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", minConfidence)
			}
			kindNames := make([]string, len(kinds))
			for i, k := range kinds {
				kindNames[i] = string(k)
			}
```
- Replace line 452:
```go
			routes, err := graph.NewForRun(s.db, s.runID).PathsMatching(ctx, from.ID, to.ID, maxPaths, maxDepth, kinds, floor, nil)
```
- In the hop loop, replace `s.reg.EdgeBetween(ctx, s.runID, route[i], route[i+1])` with `s.reg.EdgeBetweenMatching(ctx, s.runID, route[i], route[i+1], kindNames, floor)`.
- In the JSON map, add `"kinds": kindNames, "min_confidence": floor,` (an empty `kindNames` means every kind).
- Add the flags:
```go
	cmd.Flags().StringSliceVar(&kindsFlag, "kinds", nil,
		"edge kinds to follow, comma-separated, any case (default: calls, references, instantiates, exposes, reads, writes, publishes, consumes; 'all' for every kind)")
	cmd.Flags().StringVar(&minConfidence, "min-confidence", string(model.ConfidenceLow),
		"weakest edge a route may use: exact, high, medium or low")
```

`internal/mcp/structure.go`. Change `hopItem` (line 666) to:
```go
func (s *Server) hopItem(ctx context.Context, runID, src, dst int64, pathNo, hopNo, hops int, kinds []string, minConf model.Confidence) Item {
	where := fmt.Sprintf("route %d, hop %d of %d", pathNo, hopNo, hops)
	e, ok, err := s.deps.Registry.EdgeBetweenMatching(ctx, runID, src, dst, kinds, minConf)
```
Leave the rest of the body unchanged. In `traceCallPath`, after `kinds` is parsed:
```go
	kindNames := make([]string, len(kinds))
	for i, k := range kinds {
		kindNames[i] = string(k)
	}
```
Line 649 becomes `s.hopItem(ctx, from.RunID, p[hi], p[hi+1], pi+1, hi+1, len(p)-1, kindNames, minConf)`.

- [ ] **Step 4: Run them and confirm they pass**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/registry/ ./internal/cli/ ./internal/mcp/ -run 'EdgeBetween|Path|Trace' -count=1`
Expected: `ok`, and `TestPathShowsEachHopWithEvidence` still green.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/structure.go internal/registry/edgebetween_test.go internal/cli/structure.go internal/cli/path_test.go internal/mcp/structure.go
git commit -m "path: follow flow kinds by default, add --kinds and --min-confidence, render the matching edge"
```

---

## Task 4: `path` same-symbol answer and the right disambiguation flag

**Files:**
- Modify: `internal/cli/query.go:772-783` (`reportAmbiguity`), call sites at `query.go:711,736`, `structure.go:526,527,671`, `internal/cli/ambiguity_test.go:43`, and `newPathCmd` after `resolveTarget`
- Test: `internal/cli/path_test.go`

- [ ] **Step 1: Write the failing test** (append to `path_test.go`)

```go
func TestPathAmbiguityNamesTheRightFlagAndSameSymbolSaysSo(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"go.mod":    "module example.com/fx\n\ngo 1.22\n",
		"dupa/a.go": "package dupa\n\nfunc Dup() { Tail() }\n\nfunc Tail() {}\n",
		"dupb/b.go": "package dupb\n\nfunc Dup() { Other() }\n\nfunc Other() {}\n",
	})
	indexProject(t, root)
	out, err := run(t, root, "path", "Dup", "Tail")
	if err != nil {
		t.Fatalf("path: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Pass --from-path") || strings.Contains(out, "Pass --path") {
		t.Errorf("the hint must name --from-path, the flag path has:\n%s", out)
	}
	self, err := run(t, root, "path", "Tail", "Tail")
	if err != nil || !strings.Contains(self, "same symbol") || strings.Contains(self, "0 hop(s)") {
		t.Errorf("path X X must say from and to are the same symbol: %v\n%s", err, self)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run PathAmbiguity -count=1`
Expected: FAIL with `the hint must name --from-path` and `path X X must say ...` (the output holds "Route 1 (0 hop(s))").

- [ ] **Step 3: Implement**

`query.go`: add a `flag` parameter to `reportAmbiguity`:
```go
func reportAmbiguity(w io.Writer, all []registry.SymbolHit, name, flag string) {
	if len(all) <= 1 {
		return
	}
	fmt.Fprintf(w, "\n%s definitions share the name %q; this answered for the one with the most recorded references.\n", definitionCount(len(all)), name)
	fmt.Fprintf(w, "Pass %s to choose another:\n", flag)
	for _, sym := range all {
		fmt.Fprintf(w, "  %s:%d (%s)\n", sym.FilePath, sym.StartLine, sym.Kind)
	}
}
```
Update the call sites:
- `query.go:711` and `:736` pass `"--path"`.
- `structure.go:526` passes `"--from-path"`, `:527` passes `"--to-path"`, and `:671` passes `"--path"`.
- `ambiguity_test.go:43` becomes `reportAmbiguity(&end, full, "dispose", "--path")`.

In `newPathCmd`, after both `resolveTarget` calls:
```go
			if from.ID == to.ID {
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{
						"index_revision": s.runID, "same_symbol": true, "routes": []any{},
						"from": map[string]any{"name": from.Name, "path": from.FilePath, "line": from.StartLine},
						"to":   map[string]any{"name": to.Name, "path": to.FilePath, "line": to.StartLine},
					})
				}
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "%s (%s:%d): from and to are the same symbol, so there is no route to show.\n",
					from.Name, from.FilePath, from.StartLine)
				reportAmbiguity(out, fromAll, from.Name, "--from-path")
				return nil
			}
```

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run 'PathAmbiguity|Ambiguity|Path' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/query.go internal/cli/structure.go internal/cli/ambiguity_test.go internal/cli/path_test.go
git commit -m "path: name --from-path/--to-path in the ambiguity hint and answer from == to plainly"
```

---

## Task 5: `why` refuses an unknown symbol

**Files:**
- Modify: `internal/cli/why.go:41-46`
- Test: `internal/cli/why_test.go`

- [ ] **Step 1: Write the failing test** (append)

```go
func TestWhyRejectsAnUnknownSymbol(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() { helper() }\n\nfunc helper() {}\n"})
	indexProject(t, root)
	for _, args := range [][]string{{"main", "nosuchsymbol"}, {"nosuchsymbol", "helper"}} {
		out, err := run(t, root, append([]string{"why"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), `no symbol named "nosuchsymbol"`) {
			t.Errorf("why %v must fail naming the missing symbol: %v\n%s", args, err, out)
		}
	}
	none, err := run(t, root, "why", "helper", "main")
	if err != nil || !strings.Contains(none, "unresolved, not proof") {
		t.Errorf("two known symbols with no edge are an answer, not an error: %v\n%s", err, none)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run WhyRejects -count=1`
Expected: FAIL with `why [main nosuchsymbol] must fail naming the missing symbol: <nil>`.

- [ ] **Step 3: Implement**

In `why.go`, after `defer s.close()`:
```go
			// Both names must exist, the same check path makes: "no edge is
			// recorded" between a symbol and a typo is a false statement.
			for _, name := range args {
				if _, _, err := resolveTarget(cmd.Context(), s, name, ""); err != nil {
					return err
				}
			}
```

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run 'Why' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/why.go internal/cli/why_test.go
git commit -m "why: fail with the missing symbol's name instead of reporting no edge"
```

---

## Task 6: `explore` counts what its confidence floor filtered

**Files:**
- Modify: `internal/cli/explore.go:76-86`, `:112-125` (JSON), `:147-171` (render)
- Test: `internal/cli/explore_test.go`

- [ ] **Step 1: Write the failing test** (append; `lowRouteFixture` is in `path_test.go`)

```go
func TestExploreCountsWhatTheFloorFiltered(t *testing.T) {
	root := lowRouteFixture(t)
	out, err := run(t, root, "explore", "tsDyn", "--min-confidence", "high")
	if err != nil {
		t.Fatalf("explore: %v\n%s", err, out)
	}
	if strings.Contains(out, "(no outgoing calls recorded)") || !strings.Contains(out, "1 filtered below high") {
		t.Errorf("a filtered callee was reported as no callee:\n%s", out)
	}
	up, err := run(t, root, "explore", "zapUnique", "--min-confidence", "high")
	if err != nil || !strings.Contains(up, "1 filtered below high") {
		t.Errorf("a filtered caller was not counted: %v\n%s", err, up)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run ExploreCounts -count=1`
Expected: FAIL with `a filtered callee was reported as no callee`.

- [ ] **Step 3: Implement**

After the callers and callees fetch in `explore.go`:
```go
			unfloored := registry.EdgeFilter{Kinds: callerFilter.Kinds}
			callerAll, err := s.reg.IncomingEdgeCount(ctx, s.runID, target.ID, unfloored, nil)
			if err != nil {
				return err
			}
			callerKept, err := s.reg.IncomingEdgeCount(ctx, s.runID, target.ID, callerFilter, nil)
			if err != nil {
				return err
			}
			calleeAll, err := s.reg.OutgoingEdgeCounts(ctx, s.runID, []int64{target.ID}, unfloored)
			if err != nil {
				return err
			}
			calleeKept, err := s.reg.OutgoingEdgeCounts(ctx, s.runID, []int64{target.ID}, callerFilter)
			if err != nil {
				return err
			}
			callersFiltered := callerAll - callerKept
			calleesFiltered := calleeAll[target.ID] - calleeKept[target.ID]
```
In the JSON map, add `"callers_filtered": callersFiltered, "callees_filtered": calleesFiltered`. In the text render, replace the two empty-list lines:
```go
				fmt.Fprintln(w, emptyRelationLine("  (no callers recorded in index; empty result may be ambiguous)", callersFiltered, minConf))
```
```go
				fmt.Fprintln(w, emptyRelationLine("  (no outgoing calls recorded)", calleesFiltered, minConf))
```
After each non-empty table, print `if callersFiltered > 0 { fmt.Fprintf(w, "  %d more filtered below %s\n", callersFiltered, minConf) }`, and the same for callees. Add:
```go
// emptyRelationLine says why a list is empty: nothing recorded, or every
// recorded relationship was weaker than the floor asked for. The two need
// opposite next steps, and printing the first for the second sent readers
// looking for code that was there.
func emptyRelationLine(none string, filtered int, floor model.Confidence) string {
	if filtered > 0 {
		return fmt.Sprintf("  (none at %s or better; %d filtered below %s)", floor, filtered, floor)
	}
	return none
}
```

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run Explore -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/explore.go internal/cli/explore_test.go
git commit -m "explore: say how many callers and callees the confidence floor filtered"
```

---

## Task 7: Explore sections for tables, config keys and owners (CLI and MCP)

**Files:**
- Create: `internal/capability/neighborhood/neighborhood.go`, `neighborhood_test.go`
- Modify: `internal/cli/explore.go` (after callees), `internal/mcp/explore.go` (after the callee loop, ~line 150)
- Test: `internal/mcp/explore_sections_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/capability/neighborhood/neighborhood_test.go`:
```go
package neighborhood

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

type fakeSource struct{ edges []registry.EdgeHit }

func (f fakeSource) match(filter registry.EdgeFilter) []registry.EdgeHit {
	var out []registry.EdgeHit
	for _, e := range f.edges {
		kindOK := len(filter.Kinds) == 0
		for _, k := range filter.Kinds {
			kindOK = kindOK || k == e.Kind
		}
		if kindOK && model.Confidence(e.Confidence).AtLeast(filter.MinConfidence) {
			out = append(out, e)
		}
	}
	return out
}

func (f fakeSource) OutgoingEdges(_ context.Context, _, _ int64, limit int, filter registry.EdgeFilter) ([]registry.EdgeHit, error) {
	m := f.match(filter)
	return m[:min(limit, len(m))], nil
}

func (f fakeSource) OutgoingEdgeCounts(_ context.Context, _ int64, ids []int64, filter registry.EdgeFilter) (map[int64]int, error) {
	return map[int64]int{ids[0]: len(f.match(filter))}, nil
}

func TestSectionsListTablesAndConfigAndCountTheFiltered(t *testing.T) {
	src := fakeSource{edges: []registry.EdgeHit{
		{DstName: "orders", Kind: "READS", Confidence: "high", Source: "source_code", EvidenceFile: "svc/o.go", EvidenceLine: 4},
		{DstName: "audit", Kind: "WRITES", Confidence: "low", Source: "source_code", EvidenceFile: "svc/o.go", EvidenceLine: 9},
		{DstName: "DATABASE_URL", Kind: "CONFIGURED_BY", Confidence: "high", Source: "source_code", EvidenceFile: "svc/o.go", EvidenceLine: 2},
	}}
	secs, err := Sections(context.Background(), src, 1, 7, model.ConfidenceMedium, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Section{}
	for _, s := range secs {
		got[s.Key] = s
	}
	if tb := got["tables"]; len(tb.Rows) != 1 || tb.Rows[0].Name != "orders" || tb.Rows[0].Kind != "reads" || tb.Filtered != 1 {
		t.Errorf("tables = %+v", tb)
	}
	if c := got["config"]; len(c.Rows) != 1 || c.Rows[0].Name != "DATABASE_URL" {
		t.Errorf("config = %+v", c)
	}
	if _, ok := got["owners"]; ok {
		t.Error("an empty optional section must be left out")
	}
}
```

`internal/mcp/explore_sections_test.go`:
```go
package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func seedDataAccess(ctx context.Context, reg *registry.Registry, runID int64) {
	w, err := reg.NewWriter(ctx, runID)
	if err != nil {
		panic(err)
	}
	f := model.File{Path: "svc/orders.go", Language: "go", ContentHash: "c1", ParseStatus: "ok"}
	fid, _ := w.AddFile(ctx, &f)
	add := func(kind model.EntityKind, name, fqn string, line int) int64 {
		s := model.Symbol{FileID: fid, Kind: kind, Name: name, FQN: fqn,
			Range: model.Range{Start: model.Position{Line: line}, End: model.Position{Line: line + 3}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	fn := add(model.KindFunction, "persistOrder", "svc.persistOrder", 3)
	orders := add(model.KindTable, "orders", "table:orders", 20)
	audit := add(model.KindTable, "audit", "table:audit", 30)
	key := add(model.KindConfiguration, "DATABASE_URL", "config:DATABASE_URL", 40)
	_ = w.Flush(ctx)
	_ = w.Close()
	ev := func(line int) model.Evidence {
		return model.Evidence{FilePath: f.Path, Range: model.Range{Start: model.Position{Line: line}}, Source: model.SourceSourceCode}
	}
	_, _ = reg.AddResolvedEdges(ctx, runID, []model.Edge{
		{SrcID: fn, DstID: orders, Kind: model.EdgeReads, Confidence: model.ConfidenceHigh, Evidence: ev(4)},
		{SrcID: fn, DstID: audit, Kind: model.EdgeWrites, Confidence: model.ConfidenceLow, Evidence: ev(5)},
		{SrcID: fn, DstID: key, Kind: model.EdgeConfigures, Confidence: model.ConfidenceHigh, Evidence: ev(6)},
	})
}

func TestExploreListsTablesAndConfigKeys(t *testing.T) {
	fs := newFullServer(t, seedDataAccess)
	res := callTool(t, fs.sess, "explore", map[string]any{"name": "persistOrder", "min_confidence": "medium"})
	r := decode(t, res)
	kinds := map[string]string{}
	for _, it := range r.Items {
		kinds[it.Name] = it.Kind
	}
	if kinds["orders"] != "table" || kinds["DATABASE_URL"] != "config_key" {
		t.Errorf("explore lacks the table and config sections: %v\n%s", kinds, resultText(res))
	}
	if _, ok := kinds["audit"]; ok || !strings.Contains(resultText(res), "below medium") {
		t.Errorf("the low WRITES edge must be counted, not listed:\n%s", resultText(res))
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/capability/neighborhood/ ./internal/mcp/ -run 'Sections|ExploreLists' -count=1`
Expected: the neighborhood package fails to build (`undefined: Sections`), and the MCP test fails with `explore lacks the table and config sections`.

- [ ] **Step 3: Implement**

`internal/capability/neighborhood/neighborhood.go`:
```go
// Package neighborhood reads what surrounds one symbol beyond its calls: the
// tables it reads and writes, the configuration keys it reads, and its owners.
// The CLI and the MCP explore tool render the same sections, so the two cannot
// disagree about what a symbol touches.
package neighborhood

import (
	"context"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Source is the read surface: outgoing edges, and their exact count.
type Source interface {
	OutgoingEdges(ctx context.Context, runID, symbolID int64, limit int, filter registry.EdgeFilter) ([]registry.EdgeHit, error)
	OutgoingEdgeCounts(ctx context.Context, runID int64, ids []int64, filter registry.EdgeFilter) (map[int64]int, error)
}

var _ Source = (*registry.Registry)(nil)

// Section is one kind of neighbour.
type Section struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Rows  []Row  `json:"rows"`
	// Filtered counts relationships below the caller's floor; Omitted those
	// above it that the limit left out.
	Filtered int `json:"filtered_below_floor"`
	Omitted  int `json:"omitted"`
}

// Row is one neighbour, cited.
type Row struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Confidence string `json:"confidence"`
	Source     string `json:"source"`
	File       string `json:"evidence_file"`
	Line       int    `json:"evidence_line"`
}

type spec struct {
	key, title string
	kinds      []model.EdgeKind
	// optional sections come from enrichment a repository may not have
	// (ownership is WS7's), so they are printed only when they hold something.
	optional bool
}

func specs() []spec {
	return []spec{
		{"tables", "Database Tables", []model.EdgeKind{model.EdgeReads, model.EdgeWrites}, false},
		{"config", "Config Keys", []model.EdgeKind{model.EdgeConfigures}, false},
		{"owners", "Owners", []model.EdgeKind{model.EdgeOwnedBy}, true},
	}
}

// Sections reads every section for symbolID at or above floor, at most limit
// rows each. An empty section is an unresolved answer, not proof the symbol
// touches nothing; the renderers say so.
func Sections(ctx context.Context, src Source, runID, symbolID int64, floor model.Confidence, limit int) ([]Section, error) {
	out := make([]Section, 0, len(specs()))
	for _, sp := range specs() {
		kinds := make([]string, len(sp.kinds))
		for i, k := range sp.kinds {
			kinds[i] = string(k)
		}
		kept := registry.EdgeFilter{Kinds: kinds, MinConfidence: floor}
		hits, err := src.OutgoingEdges(ctx, runID, symbolID, limit, kept)
		if err != nil {
			return nil, fmt.Errorf("neighborhood %s: %w", sp.key, err)
		}
		all, err := src.OutgoingEdgeCounts(ctx, runID, []int64{symbolID}, registry.EdgeFilter{Kinds: kinds})
		if err != nil {
			return nil, fmt.Errorf("neighborhood %s: %w", sp.key, err)
		}
		above, err := src.OutgoingEdgeCounts(ctx, runID, []int64{symbolID}, kept)
		if err != nil {
			return nil, fmt.Errorf("neighborhood %s: %w", sp.key, err)
		}
		sec := Section{Key: sp.key, Title: sp.title, Rows: make([]Row, 0, len(hits)),
			Filtered: all[symbolID] - above[symbolID], Omitted: max(above[symbolID]-len(hits), 0)}
		for _, h := range hits {
			sec.Rows = append(sec.Rows, Row{Name: h.DstName, Kind: strings.ToLower(h.Kind),
				Confidence: h.Confidence, Source: h.Source, File: h.EvidenceFile, Line: h.EvidenceLine})
		}
		if sp.optional && len(sec.Rows) == 0 && sec.Filtered == 0 {
			continue
		}
		out = append(out, sec)
	}
	return out, nil
}
```

`internal/cli/explore.go`: after the filtered counts from Task 6:
```go
			secs, err := neighborhood.Sections(ctx, s.reg, s.runID, target.ID, minConf, limit)
			if err != nil {
				return err
			}
```
Add `"sections": secs` to the JSON map. After the callees block, add `renderExploreSections(w, secs, minConf)` and:
```go
// renderExploreSections prints the neighbourhood beyond calls.
func renderExploreSections(w io.Writer, secs []neighborhood.Section, floor model.Confidence) {
	for _, sec := range secs {
		fmt.Fprintf(w, "\n--- %s (%d) ---\n", sec.Title, len(sec.Rows))
		if len(sec.Rows) == 0 {
			fmt.Fprintln(w, emptyRelationLine("  (none recorded in index; empty result may be ambiguous)", sec.Filtered, floor))
			continue
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, r := range sec.Rows {
			fmt.Fprintf(tw, "  [%s]\t%s\t%s\t%s:%d\n", r.Confidence, r.Kind, r.Name, r.File, r.Line)
		}
		_ = tw.Flush()
		if sec.Omitted > 0 {
			fmt.Fprintf(w, "  ... and %d more; raise --limit to list them\n", sec.Omitted)
		}
		if sec.Filtered > 0 {
			fmt.Fprintf(w, "  %d more filtered below %s\n", sec.Filtered, floor)
		}
	}
}
```
Imports: add `"io"` and `"github.com/satyendrakumarsingh/graphlume/internal/capability/neighborhood"`.

`internal/mcp/explore.go`: after the callee loop:
```go
	secs, err := neighborhood.Sections(ctx, s.deps.Registry, runID, target.ID, minConf, limit)
	if err != nil {
		return failFrom(err, "explore sections: %v", err)
	}
	itemKind := map[string]string{"tables": "table", "config": "config_key", "owners": "owner"}
	for _, sec := range secs {
		for _, r := range sec.Rows {
			resp.Items = append(resp.Items, Item{Kind: itemKind[sec.Key], Name: r.Name, Path: r.File, Line: r.Line,
				Confidence: r.Confidence, Source: r.Source, Why: r.Kind + " by " + target.Name})
		}
		if sec.Filtered > 0 {
			resp.Notes = append(resp.Notes, fmt.Sprintf("%d %s relationship(s) are below %s and not listed.",
				sec.Filtered, strings.ToLower(sec.Title), minConf))
		}
	}
```
WS9 G1 adds a `rationale` `Section` (Key `rationale`) to `Sections` when its store lands. Map it to item kind `rationale` in the same `itemKind` table. That is WS9's task, not a placeholder here.

- [ ] **Step 4: Run them and confirm they pass**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/capability/neighborhood/ ./internal/mcp/ ./internal/cli/ -run 'Sections|Explore' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/neighborhood internal/cli/explore.go internal/mcp/explore.go internal/mcp/explore_sections_test.go
git commit -m "explore: add database table, config key and owner sections to the CLI and MCP"
```

---

## Task 8: Path benchmark at 1.5M edges (gate for bidirectional search)

**Files:**
- Create: `internal/graph/bench_scale_test.go` (reuses `bulk`, `dropEdgeIndexes`, `createEdgeIndexes`, `percentile` and `msOf` from `bench_test.go`)

- [ ] **Step 1: Write the benchmark**

```go
package graph

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The Elasticsearch row of BENCHMARKS.md: about 1.5M edges. Every symbol calls
// its successor, so 42 reaches 46 in four hops, plus four pseudo-random calls;
// symbol scaleSymbols+1 has no edge at all, which is the worst case the path
// search has: a frontier that grows until pathsNodeCap.
const (
	scaleSymbols = 300_000
	scaleFanout  = 5
)

func buildScaleGraph(tb testing.TB) *Graph {
	tb.Helper()
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		tb.Fatalf("open store: %v", err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	res, err := db.ExecContext(ctx, `INSERT INTO index_runs (status, committed, started_unix) VALUES ('ready', 1, 0)`)
	if err != nil {
		tb.Fatalf("insert run: %v", err)
	}
	runID, _ := res.LastInsertId()
	res, err = db.ExecContext(ctx, `INSERT INTO files (index_run_id, path, language, content_hash) VALUES (?, 'scale.go', 'go', 'h')`, runID)
	if err != nil {
		tb.Fatalf("insert file: %v", err)
	}
	fileID, _ := res.LastInsertId()
	dropEdgeIndexes(tb, db)
	bulk(tb, db, `INSERT INTO symbols (id, index_run_id, file_id, kind, name, fqn, start_line, confidence, source)
		VALUES (?,?,?,'function',?,?,?,'high','source_code')`, func(emit func(...any)) {
		for i := 1; i <= scaleSymbols+1; i++ {
			name := fmt.Sprintf("s%d", i)
			emit(i, runID, fileID, name, "scale.go#"+name, i)
		}
	})
	x := uint64(20261127)
	line := 0
	bulk(tb, db, `INSERT INTO edges (index_run_id, src_id, dst_id, kind, confidence, evidence_file, evidence_line, evidence_col, source)
		VALUES (?,?,?,?,?,'scale.go',?,0,'source_code')`, func(emit func(...any)) {
		for src := 1; src <= scaleSymbols; src++ {
			for k := 0; k < scaleFanout; k++ {
				dst := src%scaleSymbols + 1
				if k > 0 {
					x = x*6364136223846793005 + 1442695040888963407 // LCG: a fixture, not security
					dst = int(x>>33)%scaleSymbols + 1
				}
				line++
				emit(runID, src, dst, string(model.EdgeCalls), string(model.ConfidenceHigh), line)
			}
		}
	})
	createEdgeIndexes(tb, db)
	return New(db)
}

func BenchmarkPathsAtScale(b *testing.B) {
	g := buildScaleGraph(b)
	ctx := context.Background()
	for _, c := range []struct {
		name     string
		from, to int64
		route    bool
	}{
		{"reachable", 42, 46, true},
		{"unreachable", 42, scaleSymbols + 1, false},
	} {
		b.Run(c.name, func(b *testing.B) {
			samples := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				got, err := g.PathsMatching(ctx, c.from, c.to, 3, 6, PathKinds(), "", nil)
				samples = append(samples, time.Since(start))
				if err != nil {
					b.Fatalf("paths: %v", err)
				}
				if (len(got) > 0) != c.route {
					b.Fatalf("route found = %v, want %v", len(got) > 0, c.route)
				}
			}
			b.ReportMetric(msOf(percentile(samples, 0.95)), "p95-ms")
		})
	}
}
```

- [ ] **Step 2: Run it**

`nice -n 10 go test ./internal/graph/ -run '^$' -bench BenchmarkPathsAtScale -benchtime 10x -count=1`
Expected: two sub-benchmark lines carrying a `p95-ms` metric.

- [ ] **Step 3: Apply the gate**

Budget: reachable p95 ≤ 100 ms, unreachable p95 ≤ 2,000 ms.
- If both hold, record the two numbers in `internal/graph/paths.go`'s `Paths` doc comment ("Measured at 1.5M edges: …"). Bidirectional search is not built.
- If unreachable exceeds 2 s, stop and raise a follow-up plan with the measurement. Do not widen the budget.

- [ ] **Step 4: Run it again**

Confirm the numbers reproduce within 20%.

- [ ] **Step 5: Commit**

```bash
git add internal/graph/bench_scale_test.go internal/graph/paths.go
git commit -m "Benchmark path search at 1.5M edges and record the result"
```

---

## Task 9: `Graph.Neighbours` and local clustering in metrics

**Files:**
- Create: `internal/analyze/metrics/clustering.go`, `clustering_test.go`

- [ ] **Step 1: Write the failing test**

```go
package metrics

import (
	"math"
	"reflect"
	"testing"
)

func TestLocalClustering(t *testing.T) {
	e := func(a, b string) Edge { return Edge{From: a, To: b} }
	n := func(keys ...string) []Node {
		out := make([]Node, len(keys))
		for i, k := range keys {
			out[i] = Node{Key: k}
		}
		return out
	}
	tri := NewGraph(n("a", "b", "c"), []Edge{e("a", "b"), e("b", "c"), e("c", "a")})
	if got := LocalClustering(tri, "a"); got != 1 {
		t.Errorf("triangle = %v, want 1", got)
	}
	star := NewGraph(n("h", "x", "y", "z"), []Edge{e("x", "h"), e("y", "h"), e("h", "z")})
	if got := LocalClustering(star, "h"); got != 0 {
		t.Errorf("star centre = %v, want 0", got)
	}
	part := NewGraph(n("h", "x", "y", "z"), []Edge{e("h", "x"), e("h", "y"), e("h", "z"), e("x", "y")})
	if got := LocalClustering(part, "h"); math.Abs(got-1.0/3) > 1e-12 {
		t.Errorf("one link among three neighbours = %v, want 1/3", got)
	}
	if got := LocalClustering(tri, "missing"); got != 0 {
		t.Errorf("unknown node = %v, want 0", got)
	}
	if nb := star.Neighbours("h"); !reflect.DeepEqual(nb, []string{"x", "y", "z"}) {
		t.Errorf("Neighbours = %v", nb)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/analyze/metrics/ -run LocalClustering -count=1`
Expected: build fails with `undefined: LocalClustering` and `star.Neighbours undefined`.

- [ ] **Step 3: Implement** `clustering.go`

```go
package metrics

import "sort"

// Neighbours returns the keys linked to key in either direction, ascending,
// without key itself.
func (g Graph) Neighbours(key string) []string {
	seen := make(map[string]bool, len(g.out[key])+len(g.in[key]))
	for _, i := range g.out[key] {
		seen[g.edges[i].To] = true
	}
	for _, i := range g.in[key] {
		seen[g.edges[i].From] = true
	}
	delete(seen, key)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LocalClustering is key's undirected, unweighted local clustering
// coefficient: the share of pairs of its neighbours that are linked to each
// other. A logger used by hundreds of files that never call each other scores
// near 0; a file inside a tight module scores high. It is the measure that
// tells a utility hub from a real chokepoint, which degree alone cannot.
//
// Cost is the sum of the neighbours' degrees, so callers compute it only for
// the few nodes they need it for.
func LocalClustering(g Graph, key string) float64 {
	nb := g.Neighbours(key)
	k := len(nb)
	if k < 2 {
		return 0
	}
	in := make(map[string]bool, k)
	for _, n := range nb {
		in[n] = true
	}
	links := 0
	for _, u := range nb {
		for _, w := range g.Neighbours(u) {
			if w > u && in[w] {
				links++
			}
		}
	}
	return float64(links) / float64(k*(k-1)/2)
}
```

- [ ] **Step 4: Run it and confirm it passes**

Same command. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/analyze/metrics/clustering.go internal/analyze/metrics/clustering_test.go
git commit -m "metrics: add undirected neighbours and the local clustering coefficient"
```

---

## Task 10: Surprising links between communities, named by symbol

**Files:**
- Modify: `internal/registry/filelinks.go` (add `FileEdge`, `EdgesBetweenFiles`), `internal/capability/communities/communities.go:69-73` (Source), `:204-263` (Report), `:283-457` (Detect), `:478-575` (partition)
- Create: `internal/capability/communities/topology.go`
- Test: `internal/registry/filelinks_edges_test.go`, `internal/capability/communities/topology_test.go`, and `communities_test.go` (fake gains `EdgesBetweenFiles`)

- [ ] **Step 1: Write the failing tests**

`communities_test.go`: add to `fakeSource`:
```go
	// symbolEdges answers EdgesBetweenFiles, keyed by (source file, destination file).
	symbolEdges map[[2]int64][]registry.FileEdge
```
and:
```go
func (f *fakeSource) symbolEdge(src, dst string, e registry.FileEdge) *fakeSource {
	if f.symbolEdges == nil {
		f.symbolEdges = map[[2]int64][]registry.FileEdge{}
	}
	k := [2]int64{f.file(src), f.file(dst)}
	f.symbolEdges[k] = append(f.symbolEdges[k], e)
	return f
}

func (f *fakeSource) EdgesBetweenFiles(_ context.Context, _ int64, srcFile, dstFile int64, _ model.Confidence, limit int) ([]registry.FileEdge, error) {
	out := f.symbolEdges[[2]int64{srcFile, dstFile}]
	return out[:min(limit, len(out))], nil
}
```

`topology_test.go`:
```go
package communities

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestSurprisingEdgesNameTheSymbolsThatBridgeTwoCommunities(t *testing.T) {
	f := twoGroups().symbolEdge("a/x3.go", "b/y1.go", registry.FileEdge{
		SrcName: "Flush", SrcPath: "a/x3.go", DstName: "Open", DstPath: "b/y1.go",
		Kind: "CALLS", Confidence: "high", Source: "source_code", EvidenceFile: "a/x3.go", EvidenceLine: 12})
	rep := detect(t, f, Options{})
	if rep.SurprisingLinks != 1 || len(rep.Surprising) != 1 {
		t.Fatalf("want one surprising link, got %d and %+v", rep.SurprisingLinks, rep.Surprising)
	}
	s := rep.Surprising[0]
	if s.From != "Flush" || s.FromFile != "a/x3.go" || s.To != "Open" || s.ToFile != "b/y1.go" ||
		s.Kind != "CALLS" || s.Confidence != model.ConfidenceHigh || s.PairRelationships != 1 || s.EvidenceLine != 12 {
		t.Errorf("surprising edge = %+v", s)
	}
	busy := twoGroups().link("a/x1.go", "b/y2.go", 2, high)
	if rep := detect(t, busy, Options{}); rep.SurprisingLinks != 0 {
		t.Errorf("communities joined by 3 relationships are not surprising: %+v", rep.Surprising)
	}
}

func TestSurprisingEdgesNeverNameASecretBearingFile(t *testing.T) {
	f := newFake()
	f.link("a/x1.go", "a/x2.go", 5, high).link("a/x2.go", "a/x3.go", 5, high).link("a/x3.go", "a/x1.go", 5, high)
	f.link("secrets/v1.py", "secrets/v2.py", 5, high).link("secrets/v2.py", "secrets/v3.py", 5, high).link("secrets/v3.py", "secrets/v1.py", 5, high)
	f.link("a/x3.go", "secrets/v1.py", 1, high)
	rep := detect(t, f, Options{})
	if len(rep.Surprising) != 0 || rep.SurprisingWithheld != 1 {
		t.Errorf("a link into a secret-bearing file must be counted, not named: %+v withheld %d", rep.Surprising, rep.SurprisingWithheld)
	}
}
```

`internal/registry/filelinks_edges_test.go`:
```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestEdgesBetweenFilesNamesTheSymbolsAboveTheFloor(t *testing.T) {
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := New(db)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	fa := model.File{Path: "a.go", Language: "go", ContentHash: "ha", ParseStatus: "ok"}
	fb := model.File{Path: "b.go", Language: "go", ContentHash: "hb", ParseStatus: "ok"}
	ida, _ := w.AddFile(ctx, &fa)
	idb, _ := w.AddFile(ctx, &fb)
	sym := func(file int64, name string, line int) int64 {
		s := model.Symbol{FileID: file, Kind: model.KindFunction, Name: name, FQN: "p." + name,
			Range: model.Range{Start: model.Position{Line: line}}, Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		id, _ := w.AddSymbol(ctx, &s)
		return id
	}
	a, b, c := sym(ida, "A", 1), sym(idb, "B", 1), sym(idb, "C", 9)
	_ = w.Flush(ctx)
	_ = w.Close()
	ev := model.Evidence{FilePath: "a.go", Range: model.Range{Start: model.Position{Line: 2}}, Source: model.SourceSourceCode}
	if _, err := r.AddResolvedEdges(ctx, run.ID, []model.Edge{
		{SrcID: a, DstID: b, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Evidence: ev},
		{SrcID: a, DstID: c, Kind: model.EdgeCalls, Confidence: model.ConfidenceLow, Evidence: ev},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := r.EdgesBetweenFiles(ctx, run.ID, ida, idb, model.ConfidenceMedium, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SrcName != "A" || got[0].DstName != "B" || got[0].DstPath != "b.go" ||
		got[0].Kind != "CALLS" || got[0].Confidence != "high" || got[0].EvidenceLine != 2 {
		t.Errorf("EdgesBetweenFiles = %+v, want only A -> B at high", got)
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/registry/ ./internal/capability/communities/ -run 'Surprising|EdgesBetweenFiles' -count=1`
Expected: build fails with `undefined: registry.FileEdge`, `rep.SurprisingLinks undefined`, `rep.Surprising undefined`.

- [ ] **Step 3: Implement**

`internal/registry/filelinks.go`, appended:
```go
// FileEdge is one relationship from a symbol in one file to a symbol in
// another, cited.
type FileEdge struct {
	SrcName, SrcFQN, SrcPath string
	DstName, DstFQN, DstPath string
	Kind, Confidence, Source string
	EvidenceFile             string
	EvidenceLine             int
}

// EdgesBetweenFiles returns up to limit relationships from a symbol in
// srcFile to a symbol in dstFile at or above floor, the same kinds
// EachFileLink counts, in FQN order. It names the few links a community
// report singles out; it is not a scan.
func (r *Registry) EdgesBetweenFiles(ctx context.Context, runID, srcFile, dstFile int64, floor model.Confidence, limit int) ([]FileEdge, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT ss.name, ss.fqn, sf.path, ds.name, ds.fqn, df.path,
		       e.kind, e.confidence, e.source, e.evidence_file, e.evidence_line
		  FROM symbols ss
		  JOIN edges e    ON e.src_id = ss.id AND e.index_run_id = ss.index_run_id
		  JOIN symbols ds ON ds.id = e.dst_id
		  JOIN files sf   ON sf.id = ss.file_id
		  JOIN files df   ON df.id = ds.file_id
		 WHERE ss.index_run_id = ? AND ss.file_id = ? AND ds.file_id = ?
		   AND e.kind NOT IN ('CONTAINS', 'DOCUMENTS')
		   AND `+fmt.Sprintf(confidenceRankCase, "e.confidence")+` >= ?
		 ORDER BY ss.fqn, ds.fqn, e.kind, e.evidence_line
		 LIMIT ?`, runID, srcFile, dstFile, floor.Rank(), limit)
	if err != nil {
		return nil, fmt.Errorf("registry: edges %d -> %d: %w", srcFile, dstFile, err)
	}
	defer rows.Close()
	var out []FileEdge
	for rows.Next() {
		var e FileEdge
		if err := rows.Scan(&e.SrcName, &e.SrcFQN, &e.SrcPath, &e.DstName, &e.DstFQN, &e.DstPath,
			&e.Kind, &e.Confidence, &e.Source, &e.EvidenceFile, &e.EvidenceLine); err != nil {
			return nil, fmt.Errorf("registry: scan file edge: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
```

`communities.go`:
- Add `EdgesBetweenFiles(ctx context.Context, runID, srcFileID, dstFileID int64, floor model.Confidence, limit int) ([]registry.FileEdge, error)` to `Source`.
- In `Detect`, keep `fileIDs = append(fileIDs, f.ID)` beside `paths` (line 346).
- Initialise `Surprising: []SurprisingEdge{}` in the `rep` literal.
- Refactor `partition` to return `(*partitioned, error)`, where:
```go
// partitioned is one clustering of the linked files and what was read off it.
type partitioned struct {
	groups     []group
	central    []CentralFile
	modularity float64
	graph      metrics.Graph
	clusterOf  map[int32]string
}
```
  `len(links) == 0` returns `&partitioned{}`, and the end returns `&partitioned{groups: out, central: central, modularity: modularity, graph: g, clusterOf: clusterOf}`. At line 403, read `p.groups`, `p.central` and `p.modularity`.
- Before `rep.Notes = notes(rep, limit)` (line 455):
```go
	size := make(map[string]int, len(p.groups))
	for _, g := range p.groups {
		size[g.id] = len(g.members)
	}
	if err := addSurprising(ctx, src, runID, rep, p, links, paths, fileIDs, size, floor); err != nil {
		return nil, err
	}
```
- Add to `Report`:
```go
	// Surprising lists, by symbol, relationships between two communities that
	// share at most SurpriseMaxRelationships of them. Topological: rare, not
	// wrong. SurprisingLinks counts the file links that qualified, and
	// SurprisingWithheld those left unnamed because a file at one end is
	// secret-bearing.
	Surprising         []SurprisingEdge `json:"surprising_edges"`
	SurprisingLinks    int              `json:"surprising_links_total"`
	SurprisingWithheld int              `json:"surprising_links_withheld"`
```

`topology.go`:
```go
package communities

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// SurpriseMaxRelationships is the most relationships two communities may
// share for a link between them to be called surprising.
const SurpriseMaxRelationships = 2

// maxSurprising bounds the relationships a report names.
const maxSurprising = 20

// SurprisingEdge is one relationship across a rarely crossed boundary.
type SurprisingEdge struct {
	FromCommunity     string           `json:"from_community"`
	ToCommunity       string           `json:"to_community"`
	PairRelationships int              `json:"community_pair_relationships"`
	From              string           `json:"from"`
	FromFile          string           `json:"from_file"`
	To                string           `json:"to"`
	ToFile            string           `json:"to_file"`
	Kind              string           `json:"kind"`
	Confidence        model.Confidence `json:"confidence"`
	Source            string           `json:"source"`
	EvidenceFile      string           `json:"evidence_file"`
	EvidenceLine      int              `json:"evidence_line"`
}

func pairKey(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

// addSurprising finds the links between two communities of two or more files
// whose pair shares at most SurpriseMaxRelationships relationships, and names
// each one's symbols. The counts already exist in the links; the only reads
// are one bounded query per named link.
func addSurprising(ctx context.Context, src Source, runID int64, rep *Report, p *partitioned,
	links []link, paths []string, fileIDs []int64, size map[string]int, floor model.Confidence) error {
	pairTotal := map[[2]string]int{}
	for _, l := range links {
		if a, b := p.clusterOf[l.src], p.clusterOf[l.dst]; a != b {
			pairTotal[pairKey(a, b)] += l.n
		}
	}
	var cands []link
	for _, l := range links {
		a, b := p.clusterOf[l.src], p.clusterOf[l.dst]
		if a == b || size[a] < 2 || size[b] < 2 || pairTotal[pairKey(a, b)] > SurpriseMaxRelationships {
			continue
		}
		cands = append(cands, l)
	}
	sort.Slice(cands, func(i, j int) bool {
		if paths[cands[i].src] != paths[cands[j].src] {
			return paths[cands[i].src] < paths[cands[j].src]
		}
		return paths[cands[i].dst] < paths[cands[j].dst]
	})
	rep.SurprisingLinks = len(cands)
	for _, l := range cands {
		if security.IsSecretBearingPath(paths[l.src]) || security.IsSecretBearingPath(paths[l.dst]) {
			rep.SurprisingWithheld++
			continue
		}
		if len(rep.Surprising) >= maxSurprising {
			continue
		}
		hits, err := src.EdgesBetweenFiles(ctx, runID, fileIDs[l.src], fileIDs[l.dst], floor, SurpriseMaxRelationships)
		if err != nil {
			return fmt.Errorf("communities: surprising links: %w", err)
		}
		a, b := p.clusterOf[l.src], p.clusterOf[l.dst]
		for _, h := range hits {
			rep.Surprising = append(rep.Surprising, SurprisingEdge{
				FromCommunity: a, ToCommunity: b, PairRelationships: pairTotal[pairKey(a, b)],
				From: h.SrcName, FromFile: h.SrcPath, To: h.DstName, ToFile: h.DstPath,
				Kind: h.Kind, Confidence: model.Confidence(h.Confidence), Source: h.Source,
				EvidenceFile: h.EvidenceFile, EvidenceLine: h.EvidenceLine,
			})
		}
	}
	return nil
}
```

- [ ] **Step 4: Run them and confirm they pass**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/registry/ ./internal/capability/communities/ -count=1`. Expected: `ok`, with the existing communities tests unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/filelinks.go internal/registry/filelinks_edges_test.go internal/capability/communities
git commit -m "communities: name the symbols behind links between rarely connected communities"
```

---

## Task 11: God nodes with sampled betweenness; utility hubs excluded and listed

**Files:**
- Modify: `internal/capability/communities/topology.go`, and `communities.go` (`Report` fields, call after `addSurprising`)
- Test: `internal/capability/communities/topology_test.go`

- [ ] **Step 1: Write the failing test** (append)

```go
func TestGodNodesReportRawCountsAndLeaveOutSuperHubs(t *testing.T) {
	f := twoGroups()
	for i := 0; i < 60; i++ {
		f.link(fmt.Sprintf("leaf/l%02d.go", i), "util/log.go", 1, high)
	}
	rep := detect(t, f, Options{})
	if len(rep.ExcludedHubs) != 1 || rep.ExcludedHubs[0].Path != "util/log.go" ||
		rep.ExcludedHubs[0].Neighbours != 60 || rep.ExcludedHubs[0].Clustering != 0 {
		t.Fatalf("the 60-file star must be excluded as a utility hub: %+v", rep.ExcludedHubs)
	}
	got := map[string]GodNode{}
	for _, gn := range rep.GodNodes {
		got[gn.Path] = gn
	}
	if _, ok := got["util/log.go"]; ok {
		t.Error("an excluded hub was ranked as a god node")
	}
	if x := got["a/x3.go"]; x.CrossCommunity != 1 || x.CommunitiesReached != 1 || x.Relationships != 11 {
		t.Errorf("a/x3.go = %+v, want 1 crossing into 1 community of 11 relationships", x)
	}
	if rep.BetweennessSources == 0 {
		t.Error("the betweenness sample size must be reported")
	}
}
```
(Add `"fmt"` to the test imports. `a/x3.go` has 5 relationships in, 5 out and 1 crossing, which makes 11.)

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/capability/communities/ -run GodNodes -count=1`
Expected: build fails with `rep.ExcludedHubs undefined`, `undefined: GodNode`.

- [ ] **Step 3: Implement**

`communities.go`: add to `Report`:
```go
	// GodNodes are the files with the most relationships into other
	// communities, raw counts and a sampled betweenness beside them, never a
	// score. ExcludedHubs are files linked to unusually many others that do
	// not link each other (a logger, an error helper): they are listed, not
	// ranked. Both are topological, not confidence tiers.
	GodNodes           []GodNode     `json:"god_nodes"`
	ExcludedHubs       []ExcludedHub `json:"excluded_hubs"`
	BetweennessSources int           `json:"betweenness_sources"`
```
Initialise both slices to empty in the `rep` literal, and call `addGodNodes(ctx, rep, p, links, paths)` after `addSurprising`, returning its error.

`topology.go`, appended (add `"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"` to the imports):
```go
const (
	// maxGodNodes bounds the list.
	maxGodNodes = 10
	// minHubNeighbours floors the super-hub threshold, as graph/hubprune.go's
	// minHubDegree floors its percentile: in a small repository the 99th
	// percentile is a handful, and excluding at a handful removes modules.
	minHubNeighbours = 50
	// hubMaxClustering: a hub whose neighbours link each other less than this
	// is a utility everyone calls, not a module.
	hubMaxClustering = 0.10
)

// GodNode is one file many communities reach through.
type GodNode struct {
	Path               string  `json:"path"`
	Community          string  `json:"community"`
	CrossCommunity     int     `json:"cross_community_relationships"`
	CommunitiesReached int     `json:"communities_reached"`
	Relationships      int     `json:"relationships"`
	Betweenness        float64 `json:"betweenness_sampled"`
}

// ExcludedHub is a file left out of the god nodes, and why.
type ExcludedHub struct {
	Path       string  `json:"path"`
	Neighbours int     `json:"linked_files"`
	Clustering float64 `json:"local_clustering"`
	Threshold  int     `json:"linked_files_threshold"`
}

func addGodNodes(ctx context.Context, rep *Report, p *partitioned, links []link, paths []string) error {
	if p.graph.Order() == 0 {
		return nil
	}
	cross, total := map[int32]int{}, map[int32]int{}
	reached := map[int32]map[string]bool{}
	reach := func(f int32, c string) {
		if reached[f] == nil {
			reached[f] = map[string]bool{}
		}
		reached[f][c] = true
	}
	for _, l := range links {
		total[l.src] += l.n
		total[l.dst] += l.n
		a, b := p.clusterOf[l.src], p.clusterOf[l.dst]
		if a == b {
			continue
		}
		cross[l.src] += l.n
		cross[l.dst] += l.n
		reach(l.src, b)
		reach(l.dst, a)
	}

	keys := p.graph.Keys()
	degree := make(map[string]int, len(keys))
	sorted := make([]int, 0, len(keys))
	for _, k := range keys {
		degree[k] = len(p.graph.Neighbours(k))
		sorted = append(sorted, degree[k])
	}
	sort.Ints(sorted)
	// Nearest rank below the maximum, so a single hub does not set its own
	// threshold: in a 67-file graph the 99th percentile is the 66th value.
	threshold := max(sorted[(len(sorted)-1)*99/100], minHubNeighbours)
	excluded := map[string]bool{}
	for _, k := range keys {
		if degree[k] <= threshold {
			continue
		}
		if c := metrics.LocalClustering(p.graph, k); c < hubMaxClustering {
			excluded[k] = true
			rep.ExcludedHubs = append(rep.ExcludedHubs, ExcludedHub{Path: k, Neighbours: degree[k], Clustering: c, Threshold: threshold})
		}
	}

	opts := metrics.DefaultBetweennessOptions()
	scores, err := metrics.Betweenness(ctx, p.graph, opts)
	if err != nil {
		return fmt.Errorf("communities: betweenness: %w", err)
	}
	between := make(map[string]float64, len(scores))
	for _, s := range scores {
		between[s.Key] = s.Value
	}
	rep.BetweennessSources = p.graph.Order()
	if opts.SampleSize > 0 && opts.SampleSize < rep.BetweennessSources {
		rep.BetweennessSources = opts.SampleSize
	}

	for f, c := range cross { // collected, then sorted on a total order
		path := paths[f]
		if excluded[path] {
			continue
		}
		rep.GodNodes = append(rep.GodNodes, GodNode{Path: path, Community: p.clusterOf[f], CrossCommunity: c,
			CommunitiesReached: len(reached[f]), Relationships: total[f], Betweenness: between[path]})
	}
	sort.Slice(rep.GodNodes, func(i, j int) bool {
		a, b := rep.GodNodes[i], rep.GodNodes[j]
		if a.CrossCommunity != b.CrossCommunity {
			return a.CrossCommunity > b.CrossCommunity
		}
		if a.Betweenness != b.Betweenness {
			return a.Betweenness > b.Betweenness
		}
		return a.Path < b.Path
	})
	if len(rep.GodNodes) > maxGodNodes {
		rep.GodNodes = rep.GodNodes[:maxGodNodes]
	}
	return nil
}
```
Also extend the `Limits` constant (`communities.go:121`) by appending `" God nodes, surprising links and excluded hubs are topology, not confidence."` Its tests compare against the constant (`communities_test.go:324`, `mcp/communities_test.go:273`), not a literal, so they follow it.

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/capability/communities/ ./internal/analyze/metrics/ -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/communities
git commit -m "communities: report god nodes with raw counts and sampled betweenness, listing excluded utility hubs"
```

---

## Task 12: Surface topology in CLI and MCP `communities`; determinism test

**Files:**
- Modify: `internal/cli/communities.go:103-150` (`renderCommunities`), `internal/mcp/communities.go:86-140`
- Test: `internal/capability/communities/topology_test.go`, `internal/cli/communities_test.go`, `internal/mcp/communities_test.go`

- [ ] **Step 1: Write the failing tests**

`topology_test.go` (add `"encoding/json"` to the imports):
```go
func TestTopologyIsByteIdenticalWhateverTheRowOrder(t *testing.T) {
	build := func(unsorted bool) []byte {
		f := twoGroups().symbolEdge("a/x3.go", "b/y1.go", registry.FileEdge{SrcName: "Flush", SrcPath: "a/x3.go",
			DstName: "Open", DstPath: "b/y1.go", Kind: "CALLS", Confidence: "high", Source: "source_code"})
		for i := 0; i < 60; i++ {
			f.link(fmt.Sprintf("leaf/l%02d.go", i), "util/log.go", 1, high)
		}
		f.unsorted = unsorted
		rep := detect(t, f, Options{})
		b, err := json.Marshal([]any{rep.GodNodes, rep.Surprising, rep.ExcludedHubs, rep.BetweennessSources})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := build(false)
	for i := 0; i < 5; i++ {
		if got := build(i%2 == 0); string(got) != string(first) {
			t.Fatalf("run %d differs:\n%s\n%s", i, got, first)
		}
	}
}
```
`internal/cli/communities_test.go`, appended (add `internal/capability/communities` and `pkg/model` to its imports):
```go
func TestRenderCommunitiesShowsTopology(t *testing.T) {
	rep := &communities.Report{Total: 2, Grouped: 6, Files: 6,
		GodNodes:     []communities.GodNode{{Path: "a/x3.go", CrossCommunity: 1, CommunitiesReached: 1, Relationships: 11, Betweenness: 4}},
		Surprising:   []communities.SurprisingEdge{{From: "Flush", FromFile: "a/x3.go", To: "Open", ToFile: "b/y1.go", Kind: "CALLS", Confidence: model.ConfidenceHigh, PairRelationships: 1}},
		ExcludedHubs: []communities.ExcludedHub{{Path: "util/log.go", Neighbours: 60, Threshold: 50}},
		BetweennessSources: 6, SurprisingLinks: 1}
	var b strings.Builder
	renderCommunities(&b, rep)
	for _, want := range []string{"GOD NODES", "a/x3.go", "SURPRISING LINKS", "Flush (a/x3.go) -calls-> Open (b/y1.go)", "UTILITY HUBS", "util/log.go", "topological"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q:\n%s", want, b.String())
		}
	}
}
```
`internal/mcp/communities_test.go`, appended:
```go
func TestTopologyItemsAreBoundedAndLabelledTopological(t *testing.T) {
	rep := &communities.Report{BetweennessSources: 3}
	for i := 0; i < 5; i++ {
		rep.GodNodes = append(rep.GodNodes, communities.GodNode{Path: fmt.Sprintf("a/f%d.go", i), CrossCommunity: 5 - i})
	}
	rep.Surprising = []communities.SurprisingEdge{{From: "Flush", FromFile: "a/x3.go", To: "Open", ToFile: "b/y1.go", Kind: "CALLS", Confidence: "high"}}
	items := topologyItems(rep, 3)
	kinds := map[string]int{}
	for _, it := range items {
		kinds[it.Kind]++
		if it.Kind == "god_node" && !strings.Contains(it.Why, "topological") {
			t.Errorf("god node not labelled topological: %q", it.Why)
		}
	}
	if kinds["god_node"] != 3 || kinds["surprising_edge"] != 1 {
		t.Errorf("items = %v", kinds)
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/capability/communities/ ./internal/cli/ ./internal/mcp/ -run 'Topology|RenderCommunitiesShowsTopology' -count=1`
Expected: build fails with `undefined: topologyItems`, then `missing "GOD NODES"`. The determinism test passes once Task 11 is in. It pins the property, and it is the required determinism test for both outputs.

- [ ] **Step 3: Implement**

`internal/cli/communities.go`, before the notes loop in `renderCommunities`:
```go
	if len(rep.GodNodes) > 0 {
		fmt.Fprintf(out, "\nGOD NODES (most relationships into other communities; raw counts, topological, not a confidence; betweenness sampled from %d sources)\n", rep.BetweennessSources)
		tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
		fmt.Fprintln(tw, "   FILE\tCROSSING\tCOMMUNITIES\tRELATIONSHIPS\tBETWEENNESS")
		for _, gn := range rep.GodNodes {
			fmt.Fprintf(tw, "   %s\t%d\t%d\t%d\t%.1f\n", gn.Path, gn.CrossCommunity, gn.CommunitiesReached, gn.Relationships, gn.Betweenness)
		}
		_ = tw.Flush()
	}
	if len(rep.Surprising) > 0 || rep.SurprisingWithheld > 0 {
		fmt.Fprintf(out, "\nSURPRISING LINKS (community pairs joined by at most %d relationships; topological: rare, not wrong)\n", communities.SurpriseMaxRelationships)
		for _, se := range rep.Surprising {
			fmt.Fprintf(out, "   %s (%s) -%s-> %s (%s)  %s  %s:%d\n", se.From, se.FromFile, strings.ToLower(se.Kind),
				se.To, se.ToFile, se.Confidence, se.EvidenceFile, se.EvidenceLine)
		}
		if rep.SurprisingWithheld > 0 {
			fmt.Fprintf(out, "   %d more touch a secret-bearing file and are not named\n", rep.SurprisingWithheld)
		}
	}
	if len(rep.ExcludedHubs) > 0 {
		fmt.Fprintln(out, "\nLEFT OUT AS UTILITY HUBS (linked to many files that do not link each other)")
		for _, h := range rep.ExcludedHubs {
			fmt.Fprintf(out, "   %s  %d files (threshold %d), local clustering %.2f\n", h.Path, h.Neighbours, h.Threshold, h.Clustering)
		}
	}
```
`internal/mcp/communities.go`:
```go
// topologyPerKind bounds each kind of topology row in one answer.
const topologyPerKind = 3

// topologyItems renders god nodes, surprising links and excluded hubs, at
// most per of each, every one labelled as topology rather than confidence.
func topologyItems(rep *communities.Report, per int) []Item {
	var items []Item
	for i, gn := range rep.GodNodes {
		if i >= per {
			break
		}
		items = append(items, Item{Kind: "god_node", Name: path.Base(gn.Path), Path: gn.Path,
			Why: fmt.Sprintf("%d relationship(s) into %d other communit(ies), %d in all; betweenness %.1f sampled from %d sources; topological, not a confidence",
				gn.CrossCommunity, gn.CommunitiesReached, gn.Relationships, gn.Betweenness, rep.BetweennessSources)})
	}
	for i, se := range rep.Surprising {
		if i >= per {
			break
		}
		items = append(items, Item{Kind: "surprising_edge", Name: se.From + " -> " + se.To, Path: se.EvidenceFile,
			Line: se.EvidenceLine, Confidence: string(se.Confidence), Source: se.Source,
			Why: fmt.Sprintf("%s into %s; one of %d relationship(s) between communities %s and %s; topological: rare, not wrong",
				strings.ToLower(se.Kind), se.ToFile, se.PairRelationships, se.FromCommunity, se.ToCommunity)})
	}
	for i, h := range rep.ExcludedHubs {
		if i >= per {
			break
		}
		items = append(items, Item{Kind: "excluded_hub", Name: path.Base(h.Path), Path: h.Path,
			Why: fmt.Sprintf("linked to %d files (threshold %d), local clustering %.2f: a utility hub, left out of the god nodes", h.Neighbours, h.Threshold, h.Clustering)})
	}
	return items
}
```
In `findCommunities`, compute `topo := topologyItems(rep, topologyPerKind)` before the members budget. Make line 92 `members = min(asked, (s.limits.MaxItems-len(topo))/n-1)`. Append `topo` after the central-file rows. If `rep.SurprisingWithheld > 0`, add a note saying how many were not named.

- [ ] **Step 4: Run them and confirm they pass**

Same command, plus `-run 'Communit'` for the CLI and MCP. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/communities.go internal/cli/communities_test.go internal/mcp/communities.go internal/mcp/communities_test.go internal/capability/communities/topology_test.go
git commit -m "communities: show god nodes, surprising links and excluded hubs in the CLI and MCP"
```

---

## Task 13: `export --min-confidence exact` keeps the compiler-proven subgraph

**Files:**
- Modify: `internal/cli/export.go:176-193` (`exportStats`), `:300-406` (`buildExportGraph`), `:455-500` (`reportExportDeltas`), `:510-531` (`emptyExportReason`)
- Test: `internal/cli/export_test.go`

- [ ] **Step 1: Write the failing test** (append)

```go
func TestExportExactFloorKeepsExactEdgesAndTheirEndpoints(t *testing.T) {
	paths := map[int64]string{1: "a/x.go"}
	sym := func(id int64, name string, line int) model.Symbol {
		return model.Symbol{ID: id, Name: name, FQN: "a/x.go:" + name, FileID: 1, Kind: model.KindFunction,
			Confidence: model.ConfidenceHigh, Range: model.Range{Start: model.Position{Line: line}}}
	}
	symbols := []model.Symbol{sym(1, "Walk", 5), sym(2, "Step", 9), sym(3, "Idle", 12)}
	edges := []model.Edge{
		{SrcID: 1, DstID: 2, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact, Evidence: model.Evidence{Source: model.SourceCompiler}},
		{SrcID: 2, DstID: 3, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh},
	}
	g, st, err := buildExportGraph(stdctx.Background(), paths, symbols, edges, model.ConfidenceExact)
	if err != nil {
		t.Fatal(err)
	}
	if g.Order() != 2 || len(g.Edges()) != 1 || contains(g.Keys(), "a/x.go:Idle") {
		t.Fatalf("want Walk -> Step only, got nodes %v edges %v", g.Keys(), g.Edges())
	}
	var stderr bytes.Buffer
	reportExportDeltas(&stderr, st, model.ConfidenceExact)
	if !strings.Contains(stderr.String(), "2 symbol(s) below --min-confidence exact are kept because an edge at or above it names them") {
		t.Errorf("the carried symbols are not accounted for:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), "this index has none") {
		t.Errorf("an index with exact edges was told it has none:\n%s", stderr.String())
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run ExportExactFloor -count=1`
Expected: FAIL with `want Walk -> Step only, got nodes [] edges []`.

- [ ] **Step 3: Implement**

`exportStats`: add `symbolsCarried int // below the floor, kept because a kept edge names them` and `exactEdges int // edges read at exact`.

`buildExportGraph`: before the first symbol loop:
```go
	// An edge at or above the floor carries both its endpoints. Symbols are
	// recorded at high at best, so a symbol floor of exact matched nothing
	// while 78,499 exact edges sat in the index; the edge is the fact a
	// compiler proved, and its endpoints exist if it does.
	carried := make(map[int64]bool)
	for _, e := range edges {
		if e.Confidence == model.ConfidenceExact {
			st.exactEdges++
		}
		if e.Confidence.AtLeast(floor) {
			carried[e.SrcID], carried[e.DstID] = true, true
		}
	}
```
Replace lines 315-318:
```go
		if !sym.Confidence.AtLeast(floor) {
			if !carried[sym.ID] {
				st.symbolsBelowFloor++
				continue
			}
			st.symbolsCarried++
		}
```
Update the "The floor is applied to symbols AND edges" paragraph of the doc comment to describe the carry rule.

`reportExportDeltas`: after the disambiguation note:
```go
	if st.symbolsCarried > 0 {
		fmt.Fprintf(errOut, "note: %d symbol(s) below --min-confidence %s are kept because an edge at or above it names them\n",
			st.symbolsCarried, floor)
	}
```
`emptyExportReason`: replace the `floor == model.ConfidenceExact` case:
```go
	case floor == model.ConfidenceExact && st.exactEdges == 0:
		return fmt.Sprintf(
			"all %d symbol(s) are below --min-confidence exact and no edge at exact names them: this index holds "+
				"no exact (compiler-proven) relationship among its %d. Exact comes only from a compiler index "+
				"(a SCIP import or background compiler enrichment); re-run with --min-confidence high (or low) "+
				"to export what it does hold", st.symbolsRead, st.edgesRead)
```
`TestExportEmptyGraphExplainsItself` keeps passing: it checks "exact", "SCIP" and "1 symbol".

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run Export -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/export.go internal/cli/export_test.go
git commit -m "export: apply the confidence floor to edges and carry their endpoints, so exact exports the proven graph"
```

---

## Task 14: `--out` refuses read-only and symlinked targets; mode is preserved

**Files:**
- Modify: `internal/cli/export.go:40-46` (`exportOptions`), `:85-90` (flags), `:112-120` (`runExport`), `:581-615` (`writeAtomic`)
- Test: `internal/cli/export_target_test.go`

- [ ] **Step 1: Write the failing test**

```go
package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeInfo struct{ mode fs.FileMode }

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return false }
func (f fakeInfo) Sys() any           { return nil }

func lstatAs(mode fs.FileMode) func(string) (fs.FileInfo, error) {
	return func(string) (fs.FileInfo, error) { return fakeInfo{mode: mode}, nil }
}

func TestExportTargetRules(t *testing.T) {
	if err := checkExportTarget("g.dot", false, lstatAs(0o444)); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("a read-only target must be refused without --force: %v", err)
	}
	if err := checkExportTarget("g.dot", true, lstatAs(0o444)); err != nil {
		t.Errorf("--force must allow a read-only target: %v", err)
	}
	if err := checkExportTarget("g.dot", true, lstatAs(fs.ModeSymlink|0o777)); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("a symlinked target must be refused even with --force: %v", err)
	}
	missing := func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
	if err := checkExportTarget("g.dot", false, missing); err != nil {
		t.Errorf("a new file is always allowed: %v", err)
	}
}

func TestWriteAtomicKeepsTheModeOfTheFileItReplaces(t *testing.T) {
	ro := filepath.Join(t.TempDir(), "ro.dot")
	if err := os.WriteFile(ro, []byte("old\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(ro, []byte("new\n")); err != nil {
		t.Fatalf("replace read-only: %v", err)
	}
	fi, err := os.Stat(ro)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o222 != 0 {
		t.Errorf("mode %v: a read-only file came back writable", fi.Mode().Perm())
	}
	if got, _ := os.ReadFile(ro); string(got) != "new\n" {
		t.Errorf("content = %q", got)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run 'ExportTargetRules|WriteAtomicKeeps' -count=1`
Expected: build fails with `undefined: checkExportTarget`. With only that function added, `a read-only file came back writable` (writeAtomic chmods to 0644).

- [ ] **Step 3: Implement**

```go
// checkExportTarget decides whether --out may replace path. A symlink is
// refused outright: the atomic rename replaces the link with a file, so the
// write would never reach what the link points at. A read-only file is
// somebody's statement that it should not change; --force overrides that and
// the mode is kept.
func checkExportTarget(path string, force bool, lstat func(string) (fs.FileInfo, error)) error {
	fi, err := lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("--out %s: %w", path, err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("--out %s is a symbolic link; export replaces the file at that path and would not write through the link. Pass the link's target instead", path)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("--out %s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o222 == 0 && !force {
		return fmt.Errorf("--out %s is read-only; pass --force to replace it (its mode is kept)", path)
	}
	return nil
}
```
`writeAtomic`: before `os.CreateTemp`:
```go
	mode := fs.FileMode(0o644)
	if fi, statErr := os.Lstat(path); statErr == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm()
		if mode&0o200 == 0 {
			// Windows refuses to rename onto a read-only file. Callers that
			// reach here have decided to replace it (export checks --force).
			if err := os.Chmod(path, mode|0o200); err != nil {
				return fmt.Errorf("make %s replaceable: %w", path, err)
			}
		}
	}
```
Replace the chmod argument `0o644` with `mode` on the existing line. Keep its existing directive comment, and reword the explanatory comment above it: "the replaced file's mode, or 0644 for a new file, which is what a shell redirection would produce."

`exportOptions`: add `Force bool`. Flag: `f.BoolVar(&opts.Force, "force", false, "replace a read-only --out file (its mode is kept)")`. In `runExport`, right after the floor validation:
```go
	if strings.TrimSpace(opts.Out) != "" {
		if err := checkExportTarget(opts.Out, opts.Force, os.Lstat); err != nil {
			return err
		}
	}
```
Imports: add `"errors"` and `"io/fs"`.

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run 'Export|WriteAtomic|IndexArtifact' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/export.go internal/cli/export_target_test.go
git commit -m "export: refuse symlinked and read-only --out targets without --force, and keep the replaced file's mode"
```

---

## Task 15: `outline` never prints a secret-bearing file

Verified while planning. `graphlume outline secrets/vault.py` on a file holding `API_KEY = "sk_live_..."` printed the value. CLI `outline` (`prune.go:61-88`) reads and prints the file with no check. MCP `outline` is caught by `Response.Bound`'s second barrier (`framing.go:559`).

**Files:**
- Modify: `internal/security/redact.go:120-132`, `internal/cli/prune.go:61-88`
- Test: `internal/cli/outline_secret_test.go`, `internal/security/redact_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/cli/outline_secret_test.go`:
```go
package cli

import (
	"strings"
	"testing"
)

func TestOutlineNeverPrintsASecretBearingFile(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"secrets/vault.py":      "API_KEY = \"synthetic_live_0001\"\n\ndef get():\n    return API_KEY\n",
		"config/credentials.py": "def load_creds():\n    return {\"key\": \"synthetic_cred_0002\"}\n",
		"app/main.py":           "def boot():\n    return 1\n",
	})
	for _, p := range []string{"secrets/vault.py", "config/credentials.py"} {
		out, err := run(t, root, "outline", p)
		if err != nil {
			t.Fatalf("outline %s: %v\n%s", p, err, out)
		}
		if strings.Contains(out, "synthetic") || strings.Contains(out, "def ") || !strings.Contains(out, "suppressed in full") {
			t.Errorf("outline %s served the file:\n%s", p, out)
		}
	}
	if out, err := run(t, root, "outline", "app/main.py"); err != nil || !strings.Contains(out, "def boot") {
		t.Errorf("an ordinary file must still be outlined: %v\n%s", err, out)
	}
}
```
`internal/security/redact_test.go`, appended:
```go
func TestSuppressedNoticeNamesSizeNotContent(t *testing.T) {
	n := SuppressedNotice("config/credentials.py", "a\nb")
	if !strings.HasPrefix(n, "[REDACTED:sensitive-file] config/credentials.py suppressed in full: 2 lines, 3 bytes.") {
		t.Errorf("notice = %q", n)
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ ./internal/security/ -run 'OutlineNever|SuppressedNotice' -count=1`
Expected: `undefined: SuppressedNotice`, and `outline secrets/vault.py served the file: API_KEY = "synthetic_live_0001"`.

- [ ] **Step 3: Implement**

`redact.go`: split the notice out of `RedactFile`:
```go
// SuppressedNotice is what is served in place of a file whose content is
// never served: its path and size, nothing of what is in it.
func SuppressedNotice(path, content string) string {
	lines := strings.Count(content, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		lines++ // a final line with no terminator still counts
	}
	return fmt.Sprintf("%s%s] %s suppressed in full: %d lines, %d bytes. "+
		"Files of this kind are credentials end to end, so GraphLume never serves their contents.",
		redactPrefix, CategorySensitiveFile, path, lines, len(content))
}

func RedactFile(path, content string) (string, []Finding) {
	if !IsSensitivePath(path) {
		return Redact(content)
	}
	return SuppressedNotice(path, content), []Finding{{Category: CategorySensitiveFile, Line: 1, Col: 0, Length: len(content)}}
}
```
`prune.go`: after `readRegularFile`:
```go
			full := resolveUserPath(g.Config().RepoRoot, filePath)
			if secretBearingFile(g.Config().RepoRoot, full) {
				notice := security.SuppressedNotice(filePath, string(src))
				if g.JSON {
					return emitJSON(cmd.OutOrStdout(), map[string]any{"path": filePath, "suppressed": true, "content": notice})
				}
				_, err := fmt.Fprintln(cmd.OutOrStdout(), notice)
				return err
			}
```
(Reuse `full` in the `readRegularFile` call above it.) Add:
```go
// secretBearingFile judges a file by its path inside the repository and by
// where it resolves to, so a link named notes.py that points at .env is
// caught, and a checkout that happens to live under a directory called
// secrets is not.
func secretBearingFile(root, full string) bool {
	base := resolvedOr(root)
	for _, p := range []string{full, resolvedOr(full)} {
		if security.IsSecretBearingPath(repoRelative(base, p)) {
			return true
		}
	}
	return false
}

func repoRelative(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.Base(p)
	}
	return filepath.ToSlash(rel)
}

func resolvedOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}
```
Imports in `prune.go`: add `"strings"` and `"github.com/satyendrakumarsingh/graphlume/internal/security"` (`filepath` is already imported).

- [ ] **Step 4: Run them and confirm they pass**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ ./internal/security/ ./internal/mcp/ -run 'Outline|Redact|Secret|Suppressed' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/security/redact.go internal/security/redact_test.go internal/cli/prune.go internal/cli/outline_secret_test.go
git commit -m "outline: print the suppression notice for secret-bearing files instead of their content"
```

---

## Task 16: Exports omit secret-bearing files by default (`--include-secret-paths`)

**Files:**
- Modify: `internal/cli/export.go` (`exportOptions`, flags, `loadExportGraph:204-230`, `exportStats`, `reportExportDeltas`)
- Test: `internal/cli/export_test.go`

- [ ] **Step 1: Write the failing test** (append)

```go
func TestExportLeavesOutSecretBearingFilesUnlessAsked(t *testing.T) {
	paths := map[int64]string{1: "app/main.py", 2: "secrets/vault.py", 3: ".env", 4: "app/settings.py"}
	sym := func(id, file int64, kind model.EntityKind, name, fqn string) model.Symbol {
		return model.Symbol{ID: id, Name: name, FQN: fqn, FileID: file, Kind: kind, Confidence: model.ConfidenceHigh,
			Range: model.Range{Start: model.Position{Line: 1}}}
	}
	symbols := []model.Symbol{
		sym(1, 1, model.KindFunction, "boot", "app/main.py:boot"),
		sym(2, 2, model.KindFunction, "get_db_password", "secrets/vault.py:get_db_password"),
		sym(3, 3, model.KindConfiguration, "DB_PASSWORD", "config:DB_PASSWORD"),
		sym(4, 4, model.KindConfiguration, "DATABASE_URL", "config:DATABASE_URL"),
	}
	edges := []model.Edge{
		{SrcID: 1, DstID: 2, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh},
		{SrcID: 1, DstID: 4, Kind: model.EdgeConfigures, Confidence: model.ConfidenceHigh},
	}
	kept, keptEdges, cut := withoutSecretPaths(paths, symbols, edges)
	if cut.symbols != 2 || cut.edges != 1 {
		t.Fatalf("cut = %+v, want 2 symbols and 1 edge", cut)
	}
	g, st, err := buildExportGraph(stdctx.Background(), paths, kept, keptEdges, model.ConfidenceLow)
	if err != nil {
		t.Fatal(err)
	}
	st = cut.apply(st)
	if contains(g.Keys(), "secrets/vault.py:get_db_password") || contains(g.Keys(), "config:DB_PASSWORD") || !contains(g.Keys(), "config:DATABASE_URL") {
		t.Errorf("keys = %v", g.Keys())
	}
	var stderr bytes.Buffer
	reportExportDeltas(&stderr, st, model.ConfidenceLow)
	for _, want := range []string{"2 in secret-bearing files", "--include-secret-paths", "1 touch a secret-bearing file"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr.String())
		}
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run ExportLeavesOutSecret -count=1`
Expected: build fails with `undefined: withoutSecretPaths`.

- [ ] **Step 3: Implement**

```go
// secretCut counts what withoutSecretPaths removed, so the export can say so.
type secretCut struct{ symbols, edges int }

// withoutSecretPaths removes every symbol defined in a secret-bearing file
// (security.IsSecretBearingPath) and every edge touching one. This is the
// bulk-surface half of the secret-path policy: an export enumerates
// definitions nobody asked about, and a credential file's definitions are
// its content. Config keys stay, unless the file defining them is
// secret-bearing.
func withoutSecretPaths(paths map[int64]string, symbols []model.Symbol, edges []model.Edge) ([]model.Symbol, []model.Edge, secretCut) {
	var cut secretCut
	dropped := make(map[int64]bool)
	kept := make([]model.Symbol, 0, len(symbols))
	for _, s := range symbols {
		if security.IsSecretBearingPath(paths[s.FileID]) {
			dropped[s.ID] = true
			cut.symbols++
			continue
		}
		kept = append(kept, s)
	}
	keptEdges := make([]model.Edge, 0, len(edges))
	for _, e := range edges {
		if dropped[e.SrcID] || dropped[e.DstID] {
			cut.edges++
			continue
		}
		keptEdges = append(keptEdges, e)
	}
	return kept, keptEdges, cut
}

// apply folds the cut into the stats as read-and-dropped, so every count
// still adds up.
func (c secretCut) apply(st exportStats) exportStats {
	st.symbolsRead += c.symbols
	st.symbolsSecretPath = c.symbols
	st.edgesRead += c.edges
	st.edgesSecretPath = c.edges
	return st
}
```
`exportStats`: add `symbolsSecretPath, edgesSecretPath int`. `edgesDropped()` adds `st.edgesSecretPath`.

`reportExportDeltas`:
- In the symbol reasons, add `if st.symbolsSecretPath > 0 { reasons = append(reasons, fmt.Sprintf("%d in secret-bearing files (pass --include-secret-paths to export their names; values are never exported)", st.symbolsSecretPath)) }`, and subtract `st.symbolsSecretPath` in `unexplained`.
- In the edge reasons, add `fmt.Sprintf("%d touch a secret-bearing file", st.edgesSecretPath)`.

`loadExportGraph` gains `includeSecret bool`. Before `buildExportGraph`:
```go
	cut := secretCut{}
	if !includeSecret {
		symbols, edges, cut = withoutSecretPaths(paths, symbols, edges)
	}
	g, st, err := buildExportGraph(ctx, paths, symbols, edges, floor)
	return g, cut.apply(st), err
```
`exportOptions`: add `IncludeSecretPaths bool`. Flag: `f.BoolVar(&opts.IncludeSecretPaths, "include-secret-paths", false, "also export definitions in secret-bearing files (.env, credentials, keys, secrets/); names only, never values")`. `runExport` passes `opts.IncludeSecretPaths`. Imports: add `"github.com/satyendrakumarsingh/graphlume/internal/security"`.

`.aws/creds_helper.py` was never indexed, because `.aws` is a hidden directory that is not in `sourceDotDirs` (`internal/acquire/fs/hidden.go`). That is correct: a credentials directory is tool state, never source. Add nothing to un-hide it.

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run Export -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/export.go internal/cli/export_test.go
git commit -m "export: leave secret-bearing files out of every format unless --include-secret-paths is given"
```

---

## Task 17: DOT escapes line breaks inside quoted ids

**Files:**
- Modify: `internal/export/dot.go:132-163` (`quoteDOTID` and its doc comment)
- Test: `internal/export/dot_test.go`

- [ ] **Step 1: Write the failing test** (append)

```go
func TestDOTEscapesLineBreaksInIDs(t *testing.T) {
	g := metrics.NewGraph(
		[]metrics.Node{{Key: "a\nb"}, {Key: "c\r\nd"}},
		[]metrics.Edge{{From: "a\nb", To: "c\r\nd", Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh}},
	)
	ex, _ := ForFormat(FormatDOT)
	var buf bytes.Buffer
	if err := ex.Write(context.Background(), &buf, g); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `"a\nb"`) || !strings.Contains(out, `"c\r\nd"`) {
		t.Errorf("line breaks were not escaped:\n%s", out)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if !(strings.HasPrefix(line, "digraph ") || line == "}" || (strings.HasPrefix(line, "  ") && strings.HasSuffix(line, ";"))) {
			t.Errorf("a statement was split across lines: %q", line)
		}
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run DOTEscapesLineBreaks -count=1`
Expected: FAIL with `line breaks were not escaped` and `a statement was split across lines: "b\" [kind=\"\"];"`.

- [ ] **Step 3: Implement**

In the loop in `quoteDOTID`:
```go
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteByte(c)
		}
	}
```
Rewrite the "Control bytes" bullet of the doc comment. Line feed and carriage return become `\n` and `\r`, so every statement stays on one line for line-based tools and for Graphviz. A literal backslash-n in a key is `\\n`, so the two never collide. Other control bytes still pass through.

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run DOT -count=1`. Expected: `ok`, with every existing DOT escaping test green.

- [ ] **Step 5: Commit**

```bash
git add internal/export/dot.go internal/export/dot_test.go
git commit -m "export dot: escape line breaks inside quoted ids"
```

---

## Task 18: Collapse a large graph to its communities

**Files:**
- Create: `internal/export/collapse.go`, `collapse_test.go`

- [ ] **Step 1: Write the failing test**

```go
package export

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// ringsGraph is rings rings of size nodes, consecutive rings joined by one
// edge, plus isolated nodes with no edge: communities a reader would draw.
func ringsGraph(rings, size, isolated int) metrics.Graph {
	var nodes []metrics.Node
	var edges []metrics.Edge
	key := func(r, i int) string { return fmt.Sprintf("r%04d/n%03d", r, i) }
	for r := 0; r < rings; r++ {
		for i := 0; i < size; i++ {
			nodes = append(nodes, metrics.Node{Key: key(r, i), Kind: model.KindFunction})
			edges = append(edges, metrics.Edge{From: key(r, i), To: key(r, (i+1)%size), Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh, Weight: 1})
		}
		if r > 0 {
			edges = append(edges, metrics.Edge{From: key(r-1, 0), To: key(r, 0), Kind: model.EdgeCalls, Confidence: model.ConfidenceLow, Weight: 1})
		}
	}
	for i := 0; i < isolated; i++ {
		nodes = append(nodes, metrics.Node{Key: fmt.Sprintf("z/iso%03d", i)})
	}
	return metrics.NewGraph(nodes, edges)
}

func TestCollapseToCommunitiesBoundsTheDrawing(t *testing.T) {
	ctx := context.Background()
	g := ringsGraph(40, 25, 30)
	out, st, err := CollapseToCommunities(ctx, g, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Collapsed() || out.Order() > 100 || st.Nodes != 1030 || st.Unlinked != 30 || st.Communities < 2 {
		t.Fatalf("collapse = %d nodes, stats %+v", out.Order(), st)
	}
	again, _, _ := CollapseToCommunities(ctx, g, 100)
	if !reflect.DeepEqual(out.Keys(), again.Keys()) || !reflect.DeepEqual(out.Edges(), again.Edges()) {
		t.Error("two collapses of one graph differ")
	}
	tight, st3, err := CollapseToCommunities(ctx, g, 10)
	if err != nil || tight.Order() > 10 || st3.Merged == 0 {
		t.Errorf("a cap below the community count must fold the rest into one node: %d nodes, %+v, %v", tight.Order(), st3, err)
	}
	small, st2, _ := CollapseToCommunities(ctx, bridgeExportGraph(), 100)
	if st2.Collapsed() || small.Order() != 5 {
		t.Error("a graph under the cap must pass through untouched")
	}
	if _, _, err := CollapseToCommunities(ctx, g, 2); err == nil {
		t.Error("a cap below 3 must be refused")
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run CollapseToCommunities -count=1`
Expected: build fails with `undefined: CollapseToCommunities`.

- [ ] **Step 3: Implement** `collapse.go`

```go
package export

import (
	"context"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/cluster"
	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// DefaultMaxDrawnNodes is the most nodes a drawing lays out one by one. The
// layout is O(n²): measured at 300 iterations, 1,000 nodes take 1.17 s and
// 2,000 take 4.58 s; 21,851 took 808 s. Lane C's portal static export uses
// the same cap.
const DefaultMaxDrawnNodes = 2000

// minDrawnNodes leaves room for one community, the unlinked node and the
// folded remainder.
const minDrawnNodes = 3

// KindCommunity is the node kind of a collapsed community.
const KindCommunity model.EntityKind = "community"

// CollapseStats says what a collapse did. Drawn is zero when nothing was
// collapsed.
type CollapseStats struct {
	Nodes, Communities, Drawn, Merged, Unlinked int
}

// Collapsed reports whether the graph was replaced by its communities.
func (s CollapseStats) Collapsed() bool { return s.Drawn > 0 }

// CollapseToCommunities returns g unchanged when it has at most maxNodes
// nodes. Otherwise it returns one node per community (deterministic Leiden
// over g, edges undirected), largest first, named by its smallest member and
// size. Nodes with no edge become one node; the communities that do not fit
// become one node; edges are summed per community pair into Weight, drawn at
// the strongest confidence among them. A community view, never a silent
// subset.
func CollapseToCommunities(ctx context.Context, g metrics.Graph, maxNodes int) (metrics.Graph, CollapseStats, error) {
	st := CollapseStats{Nodes: g.Order()}
	if maxNodes < minDrawnNodes {
		return metrics.Graph{}, st, fmt.Errorf("export: node cap %d: at least %d", maxNodes, minDrawnNodes)
	}
	if g.Order() <= maxNodes {
		return g, st, nil
	}
	opts := cluster.DefaultOptions()
	opts.Algorithm = cluster.AlgorithmLeiden
	assign, err := cluster.Detect(ctx, g, opts)
	if err != nil {
		return metrics.Graph{}, st, fmt.Errorf("export: collapse: %w", err)
	}
	linked := make(map[string]bool, g.Order())
	for _, e := range g.Edges() {
		linked[e.From], linked[e.To] = true, true
	}
	members := map[string][]string{}
	for _, a := range assign { // key-ascending
		if !linked[a.Key] {
			st.Unlinked++
			continue
		}
		members[a.ClusterID] = append(members[a.ClusterID], a.Key)
	}
	ids := make([]string, 0, len(members))
	for id := range members {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if len(members[ids[i]]) != len(members[ids[j]]) {
			return len(members[ids[i]]) > len(members[ids[j]])
		}
		return ids[i] < ids[j]
	})
	st.Communities = len(ids)
	room := maxNodes
	if st.Unlinked > 0 {
		room--
	}
	if len(ids) > room {
		room--
		st.Merged = len(ids) - room
	}
	otherSymbols := 0
	for _, id := range ids[min(room, len(ids)):] {
		otherSymbols += len(members[id])
	}
	other := fmt.Sprintf("(%d more communities, %d symbols)", st.Merged, otherSymbols)
	nodeOf := make(map[string]string, g.Order())
	var nodes []metrics.Node
	for i, id := range ids {
		name := other
		if i < room {
			name = fmt.Sprintf("%s (+%d)", id, len(members[id])-1)
			nodes = append(nodes, metrics.Node{Key: name, Kind: KindCommunity})
		}
		for _, k := range members[id] {
			nodeOf[k] = name
		}
	}
	if st.Merged > 0 {
		nodes = append(nodes, metrics.Node{Key: other, Kind: KindCommunity})
	}
	if st.Unlinked > 0 {
		nodes = append(nodes, metrics.Node{Key: fmt.Sprintf("(%d symbols with no relationship)", st.Unlinked), Kind: KindCommunity})
	}
	type pair struct{ from, to string }
	weight := map[pair]int{}
	strongest := map[pair]model.Confidence{}
	for _, e := range g.Edges() {
		p := pair{nodeOf[e.From], nodeOf[e.To]}
		if p.from == p.to {
			continue
		}
		weight[p] += max(e.Weight, 1)
		if c, ok := strongest[p]; !ok || e.Confidence.Rank() > c.Rank() {
			strongest[p] = e.Confidence
		}
	}
	edges := make([]metrics.Edge, 0, len(weight))
	for p, w := range weight { // metrics.NewGraph sorts edges; map order does not reach the output
		edges = append(edges, metrics.Edge{From: p.from, To: p.to, Weight: w, Confidence: strongest[p]})
	}
	out := metrics.NewGraph(nodes, edges)
	st.Drawn = out.Order()
	return out, st, nil
}
```

- [ ] **Step 4: Run it and confirm it passes**

Same command. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/export/collapse.go internal/export/collapse_test.go
git commit -m "export: collapse a graph over the node cap into one node per community"
```

---

## Task 19: SVG node cap, `--max-nodes`, and a layout time budget

**Files:**
- Modify: `internal/export/export.go:34-75`, `internal/export/svg.go:50-205`, `internal/export/svg_test.go:52-67` (pinned Lossy), `internal/cli/export.go` (`exportOptions`, flags, `runExport`)
- Test: `internal/export/svg_budget_test.go`

- [ ] **Step 1: Write the failing test**

```go
package export

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// svgBudget is the wall clock one svg export of an 8,000-node graph may take.
// Uncapped, the layout alone is about 73 s; collapsed it is well under a
// second, and the budget leaves room for the race detector.
const svgBudget = 20 * time.Second

func TestSVGOfALargeGraphStaysWithinItsLayoutBudget(t *testing.T) {
	g := ringsGraph(320, 25, 0)
	ex, err := ForFormat(FormatSVG)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var buf bytes.Buffer
	if err := ex.Write(context.Background(), &buf, g); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > svgBudget {
		t.Fatalf("svg of %d nodes took %s; the budget is %s", g.Order(), el, svgBudget)
	}
	circles := strings.Count(buf.String(), "<circle ")
	if circles > DefaultMaxDrawnNodes {
		t.Errorf("%d nodes laid out, cap %d", circles, DefaultMaxDrawnNodes)
	}
	if n, _ := ex.Counts(g); n != circles {
		t.Errorf("Counts says %d nodes, the drawing holds %d", n, circles)
	}
	capped, err := ForFormatWith(FormatSVG, Options{MaxNodes: 50})
	if err != nil || capped.(Drawing).MaxNodes() != 50 {
		t.Fatalf("ForFormatWith: %v", err)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run SVGOfALargeGraph -count=1 -timeout 15m`
Expected: build fails with `undefined: ForFormatWith`, `undefined: Options` and `undefined: Drawing`. With only those stubs, `svg of 8000 nodes took 1m1...s; the budget is 20s`.

- [ ] **Step 3: Implement**

`export.go`:
```go
// Drawing is an exporter that lays the graph out, at a cost that grows
// faster than the graph. Above MaxNodes it draws the community view.
type Drawing interface {
	Exporter
	MaxNodes() int
}

// Options configures an exporter beyond its format.
type Options struct {
	// MaxNodes caps what a Drawing lays out node by node. Zero means
	// DefaultMaxDrawnNodes.
	MaxNodes int
}

// ForFormatWith resolves a format with options. Formats that take none
// ignore them.
func ForFormatWith(f Format, opts Options) (Exporter, error) {
	if f != FormatSVG {
		return ForFormat(f)
	}
	if opts.MaxNodes != 0 && opts.MaxNodes < minDrawnNodes {
		return nil, fmt.Errorf("max nodes %d: at least %d", opts.MaxNodes, minDrawnNodes)
	}
	return svgExporter{maxNodes: opts.MaxNodes}, nil
}
```
`svg.go`: `type svgExporter struct{ maxNodes int }`, plus:
```go
// MaxNodes is the cap above which the drawing is the community view.
func (e svgExporter) MaxNodes() int {
	if e.maxNodes > 0 {
		return e.maxNodes
	}
	return DefaultMaxDrawnNodes
}

// Counts reports what the drawing holds: the community view above the cap.
func (e svgExporter) Counts(g metrics.Graph) (int, int) {
	if g.Order() > e.MaxNodes() {
		if cg, _, err := CollapseToCommunities(context.Background(), g, e.MaxNodes()); err == nil {
			return cg.Order(), len(cg.Edges())
		}
	}
	return g.Order(), len(g.Edges())
}
```
Change `Write`'s receiver to `(e svgExporter)`, and make its first statement:
```go
	g, _, err := CollapseToCommunities(ctx, g, e.MaxNodes())
	if err != nil {
		return err
	}
```
Replace the "No cap is added here" paragraph of `Write`'s doc with the cap rule and the measurements. Append to the `Lossy()` string, and the same text to the pinned test in `svg_test.go:52-67`:
```
"; and a graph of more than the node cap (default 2,000) is drawn as its communities, one node per community, edges weighted by the relationships they stand for"
```
`internal/cli/export.go`:
- `exportOptions` gains `MaxNodes int`, with the flag `f.IntVar(&opts.MaxNodes, "max-nodes", export.DefaultMaxDrawnNodes, "most nodes svg lays out one by one; above it the drawing is one node per community")`.
- `runExport` resolves with `export.ForFormatWith(export.Format(strings.TrimSpace(opts.Format)), export.Options{MaxNodes: opts.MaxNodes})`.
- After `reportExportDeltas`:
```go
	if d, ok := ex.(export.Drawing); ok && g.Order() > d.MaxNodes() {
		cg, cs, err := export.CollapseToCommunities(ctx, g, d.MaxNodes())
		if err != nil {
			return err
		}
		fmt.Fprintf(errOut, "note: %d nodes exceed --max-nodes %d, so the %s is drawn as %d communities in %d node(s) "+
			"(%d folded into one, %d unlinked symbols in one); raise --max-nodes, or use dot, graphml, json or cypher for every node\n",
			cs.Nodes, d.MaxNodes(), ex.Format(), cs.Communities, cs.Drawn, cs.Merged, cs.Unlinked)
		g = cg
	}
```

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ ./internal/cli/ -run 'SVG|Export' -count=1`. Expected: `ok`, with the 8,000-node test well under 20 s.

- [ ] **Step 5: Commit**

```bash
git add internal/export internal/cli/export.go
git commit -m "export svg: cap the layout at 2,000 nodes, collapse larger graphs to communities, add --max-nodes"
```

---

## Task 20: SVG labels fit the viewBox

**Files:**
- Modify: `internal/export/svg.go` (`Write` header and text emission)
- Test: `internal/export/svg_test.go`

- [ ] **Step 1: Write the failing test** (append)

```go
func TestSVGLabelsFitTheViewBox(t *testing.T) {
	var nodes []metrics.Node
	var edges []metrics.Edge
	for i := 0; i < 30; i++ {
		k := fmt.Sprintf("%02d-%s", i, strings.Repeat("y", 40))
		nodes = append(nodes, metrics.Node{Key: k})
		if i > 0 {
			edges = append(edges, metrics.Edge{From: nodes[i-1].Key, To: k, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh})
		}
	}
	e, _ := ForFormat(FormatSVG)
	var buf bytes.Buffer
	if err := e.Write(context.Background(), &buf, metrics.NewGraph(nodes, edges)); err != nil {
		t.Fatal(err)
	}
	var vbW float64
	dec := xml.NewDecoder(strings.NewReader(buf.String()))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		for _, a := range se.Attr {
			if se.Name.Local == "svg" && a.Name.Local == "viewBox" {
				f := strings.Fields(a.Value)
				vbW, _ = strconv.ParseFloat(f[2], 64)
			}
		}
		if se.Name.Local == "text" {
			var x float64
			for _, a := range se.Attr {
				if a.Name.Local == "x" {
					x, _ = strconv.ParseFloat(a.Value, 64)
				}
			}
			label, _ := dec.Token()
			if end := x + labelWidth(string(label.(xml.CharData))); end > vbW {
				t.Errorf("label ends at %.1f, viewBox width %.1f", end, vbW)
			}
		}
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run SVGLabelsFit -count=1`
Expected: build fails with `undefined: labelWidth`. With the function only, the test fails with `label ends at <x>, viewBox width 1200.0` for every label whose node sits within about 230 px of the right edge.

- [ ] **Step 3: Implement**

```go
// labelCharWidth estimates one glyph of the 9px Helvetica labels. It errs wide
// (Helvetica averages about 5px at this size): a slightly wider canvas costs
// nothing, a clipped label hides the node's name.
const labelCharWidth = 5.5

// labelOffset is how far right of its node a label starts.
const labelOffset = 7.0

func labelWidth(s string) float64 {
	return float64(utf8.RuneCountInString(stripXMLIllegal(s))) * labelCharWidth
}
```
In `Write`, after the final clamp loop:
```go
	width := float64(opts.Width)
	for i, key := range keys {
		width = math.Max(width, xs[i]+labelOffset+labelWidth(key)+10)
	}
	vbW := int(math.Ceil(width))
```
Use `vbW` for the `viewBox` width and the `width` attribute, and `xs[i]+labelOffset` for the text x. Import `unicode/utf8`. Circles stay inside `[0, Width]`, so `assertAllCoordinatesInCanvas` keeps passing.

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run SVG -count=1`. Expected: `ok` (byte stability holds because the width is a pure function of the layout).

- [ ] **Step 5: Commit**

```bash
git add internal/export/svg.go internal/export/svg_test.go
git commit -m "export svg: widen the viewBox so labels near the right edge are not clipped"
```

---

## Task 21: `metrics.Edge` carries the evidence source into exports

**Files:**
- Modify: `internal/analyze/metrics/metrics.go:59-65`, `internal/cli/export.go:396-399`, `internal/export/{dot.go,graphml.go,json.go,csv.go,svg.go}`, `internal/export/csv_test.go:43-49`, `internal/export/svg_test.go` (pinned Lossy)
- Test: `internal/export/source_test.go`

- [ ] **Step 1: Write the failing test**

```go
package export

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestEveryFaithfulFormatCarriesTheEvidenceSource(t *testing.T) {
	g := metrics.NewGraph([]metrics.Node{{Key: "a"}, {Key: "b"}},
		[]metrics.Edge{{From: "a", To: "b", Kind: model.EdgeCalls, Confidence: model.ConfidenceExact, Source: model.SourceCompiler, Weight: 1}})
	for f, want := range map[Format]string{
		FormatDOT:     `evidence_source="compiler"`,
		FormatGraphML: `<data key="esrc">compiler</data>`,
		FormatJSON:    `"evidence_source": "compiler"`,
	} {
		ex, _ := ForFormat(f)
		var buf bytes.Buffer
		if err := ex.Write(context.Background(), &buf, g); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), want) {
			t.Errorf("%s lacks %s:\n%s", f, want, buf.String())
		}
	}
}
```
Append to `TestExportKeepsEverySymbolThatSharesAnFQN`'s sibling in `internal/cli/export_test.go`:
```go
func TestExportGraphKeepsTheEdgeSource(t *testing.T) {
	paths := map[int64]string{1: "a/x.go"}
	symbols := []model.Symbol{
		{ID: 1, Name: "A", FQN: "a/x.go:A", FileID: 1, Kind: model.KindFunction, Confidence: model.ConfidenceHigh},
		{ID: 2, Name: "B", FQN: "a/x.go:B", FileID: 1, Kind: model.KindFunction, Confidence: model.ConfidenceHigh},
	}
	edges := []model.Edge{{SrcID: 1, DstID: 2, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact, Evidence: model.Evidence{Source: model.SourceCompiler}}}
	g, _, err := buildExportGraph(stdctx.Background(), paths, symbols, edges, model.ConfidenceLow)
	if err != nil || len(g.Edges()) != 1 || g.Edges()[0].Source != model.SourceCompiler {
		t.Fatalf("edge source lost: %v %v", g.Edges(), err)
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ ./internal/cli/ -run 'EvidenceSource|KeepsTheEdgeSource' -count=1`
Expected: build fails with `unknown field Source in struct literal of type metrics.Edge`.

- [ ] **Step 3: Implement**

`metrics.Edge`: add `Source model.SourceType`, with the comment "what produced the relationship (compiler, source_code, config, ...); empty when unknown".

`cli/export.go:396`: add `Source: e.Evidence.Source`.

DOT (`dot.go`, the edge printf in `Write`):
```go
		src := ""
		if e.Source != "" {
			src = ", evidence_source=" + quoteDOTID(string(e.Source))
		}
		bw.printf("  %s -> %s [kind=%s, confidence=%s, weight=%d%s, style=%s];\n",
			quoteDOTID(e.From), quoteDOTID(e.To),
			quoteDOTID(string(e.Kind)), quoteDOTID(string(e.Confidence)), e.Weight, src, dotStyle(e.Confidence))
```
GraphML (`graphml.go`): after the weight `<key>` line, add
```go
	bw.printf(`  <key id="esrc" for="edge" attr.name="evidence_source" attr.type="string"/>` + "\n")
```
and after the weight `<data>` line:
```go
		if e.Source != "" {
			bw.printf("      <data key=\"esrc\">%s</data>\n", xmlText(string(e.Source)))
		}
```
JSON (`json.go`): add `EvidenceSource string \`json:"evidence_source,omitempty"\`` to `JSONEdge`, and `EvidenceSource: string(e.Source),` in the literal in `Write`. An edge with no source serializes exactly as before.

Update each Lossy doc comment's field inventory to include `Edge.Source`.
- CSV Lossy (and `TestCSVLossyValue`): `"edge list only: nodes with no edges are omitted, node kind is not carried, edge weight and evidence source are not carried, and a cell starting with =, +, -, or @ is prefixed with a quote to block spreadsheet formula injection"`.
- SVG Lossy (and its pinned test): replace `"Node.Kind, Edge.Kind and Edge.Weight are not drawn anywhere"` with `"Node.Kind, Edge.Kind, Edge.Weight and Edge.Source are not drawn anywhere"`.

- [ ] **Step 4: Run them and confirm they pass**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ ./internal/cli/ ./internal/analyze/... ./internal/capability/communities/ ./internal/policy/... -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/analyze/metrics/metrics.go internal/cli/export.go internal/cli/export_test.go internal/export
git commit -m "export: carry each edge's evidence source in DOT, GraphML and JSON"
```

---

## Task 22: Cypher exporter

**Files:**
- Create: `internal/export/cypher.go`, `cypher_test.go`
- Modify: `internal/export/export.go:34-40,66-75` (format and registry)

- [ ] **Step 1: Write the failing test**

```go
package export

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestCypherMergesOnStableKeysAndEscapes(t *testing.T) {
	from, to := `a/x.go:It's\`, "b/y.go:Two\nLine"
	g := metrics.NewGraph(
		[]metrics.Node{{Key: from, Kind: model.KindFunction}, {Key: to, Kind: model.KindFunction}},
		[]metrics.Edge{{From: from, To: to, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact, Source: model.SourceCompiler, Weight: 1}})
	ex, err := ForFormat(FormatCypher)
	if err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	if err := ex.Write(context.Background(), &a, g); err != nil {
		t.Fatal(err)
	}
	_ = ex.Write(context.Background(), &b, g)
	if a.String() != b.String() {
		t.Fatal("two exports differ")
	}
	out := a.String()
	for _, want := range []string{
		"MERGE (n:GraphlumeSymbol {key: 'a/x.go:It\\'s\\\\'}) SET n.kind = 'function';",
		"MATCH (a:GraphlumeSymbol {key: 'a/x.go:It\\'s\\\\'}), (b:GraphlumeSymbol {key: 'b/y.go:Two\\nLine'}) MERGE (a)-[r:`CALLS` {confidence: 'exact', source: 'compiler'}]->(b) SET r.weight = 1;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s\n%s", want, out)
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if !strings.HasPrefix(line, "//") && !strings.HasSuffix(line, ";") {
			t.Errorf("a statement does not end on its line: %q", line)
		}
	}
}

// unquoteCypher reverses cypherString, for the fuzz round trip.
func unquoteCypher(t *testing.T, s string) string {
	t.Helper()
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		t.Fatalf("not a quoted literal: %q", s)
	}
	var b strings.Builder
	in := s[1 : len(s)-1]
	for i := 0; i < len(in); i++ {
		if in[i] != '\\' {
			b.WriteByte(in[i])
			continue
		}
		i++
		switch in[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u':
			var r rune
			for _, c := range in[i+1 : i+5] {
				r = r*16 + rune(strings.IndexRune("0123456789ABCDEF", c))
			}
			b.WriteRune(r)
			i += 4
		default:
			b.WriteByte(in[i])
		}
	}
	return b.String()
}

func FuzzCypherString(f *testing.F) {
	for _, s := range []string{"", "plain", `it's`, `back\slash`, "line\nbreak", "\x00\x1f\u2028"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		q := cypherString(s)
		if strings.ContainsAny(q, "\n\r") {
			t.Fatalf("raw line break in %q", q)
		}
		if utf8.ValidString(s) && unquoteCypher(t, q) != s {
			t.Fatalf("round trip of %q gave %q", s, unquoteCypher(t, q))
		}
	})
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -run Cypher -count=1`
Expected: build fails with `undefined: FormatCypher`, `undefined: cypherString`.

- [ ] **Step 3: Implement**

`export.go`: add `FormatCypher Format = "cypher"`, and register `FormatCypher: cypherExporter{}` in `registry()`.

`cypher.go`:
```go
package export

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/metrics"
)

// cypherExporter writes a Neo4j Cypher script of idempotent MERGE statements.
//
// Nodes are merged on key: the symbol's FQN, path-qualified only where two
// symbols share one (see buildExportGraph). Never a run-scoped id, which
// changes on every index, so importing a later export updates nodes in place
// instead of duplicating them. Every value is a literal written by
// cypherString; no fragment of a key ever reaches the script unquoted.
type cypherExporter struct{}

const cypherLabel = "GraphlumeSymbol"

func (cypherExporter) Format() Format { return FormatCypher }

// Lossy: every field of metrics.Node (Key, Kind) and metrics.Edge (From, To,
// Kind, Confidence, Weight, Source) is written. Only bytes that are not UTF-8
// are replaced by U+FFFD, since a Cypher string holds text, not bytes.
func (cypherExporter) Lossy() string {
	return "byte sequences that are not UTF-8 are replaced by U+FFFD in every value; every field itself is written"
}

func (cypherExporter) Counts(g metrics.Graph) (int, int) { return g.Order(), len(g.Edges()) }

func (cypherExporter) Write(ctx context.Context, w io.Writer, g metrics.Graph) error {
	bw := &errWriter{w: w}
	bw.printf("// GraphLume export. Nodes merge on key (the FQN, path-qualified where two share one), never a run-scoped id.\n")
	bw.printf("CREATE CONSTRAINT graphlume_symbol_key IF NOT EXISTS FOR (n:%s) REQUIRE n.key IS UNIQUE;\n", cypherLabel)
	for _, k := range g.Keys() {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("writing cypher nodes: %w", err)
		}
		n, _ := g.Node(k)
		bw.printf("MERGE (n:%s {key: %s}) SET n.kind = %s;\n", cypherLabel, cypherString(k), cypherString(string(n.Kind)))
	}
	for _, e := range g.Edges() {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("writing cypher edges: %w", err)
		}
		bw.printf("MATCH (a:%s {key: %s}), (b:%s {key: %s}) MERGE (a)-[r:%s {confidence: %s, source: %s}]->(b) SET r.weight = %d;\n",
			cypherLabel, cypherString(e.From), cypherLabel, cypherString(e.To), cypherIdent(string(e.Kind)),
			cypherString(string(e.Confidence)), cypherString(string(e.Source)), e.Weight)
	}
	if bw.err != nil {
		return fmt.Errorf("writing cypher: %w", bw.err)
	}
	return nil
}

// cypherString renders s as a single-quoted Cypher string literal: backslash
// and both quotes escaped, line breaks and tabs as their escapes, every other
// control character and the Unicode line separators as \uXXXX, so a
// statement never spans two lines and no key can end the literal early.
func cypherString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\'':
			b.WriteString(`\'`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f || r == 0x2028 || r == 0x2029:
			fmt.Fprintf(&b, `\u%04X`, r)
		case r == utf8.RuneError:
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// cypherIdent renders a relationship type as a backtick-quoted identifier.
// Kinds are a closed upper-case vocabulary; quoting is defence, not need.
func cypherIdent(s string) string {
	if s == "" {
		s = "RELATED"
	}
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}
```

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/export/ -count=1`, then `go test ./internal/export/ -run '^$' -fuzz FuzzCypherString -fuzztime 30s`. Expected: `ok`, and no fuzz failure. `TestForFormatResolvesEveryAdvertisedFormat` now covers cypher.

- [ ] **Step 5: Commit**

```bash
git add internal/export/cypher.go internal/export/cypher_test.go internal/export/export.go
git commit -m "export: add a Cypher format that merges on stable keys"
```

---

## Task 23: GRAPH_REPORT.md renderer with golden tests

**Files:**
- Create: `internal/docs/graphreport.go`, `internal/docs/graphreport_test.go`, `internal/docs/testdata/graph_report.golden.md`
- Modify: `internal/docs/golden_test.go:24-31`

- [ ] **Step 1: Write the failing test**

`graphreport_test.go`:
```go
package docs

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/communities"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func reportInput() ReportInput {
	return ReportInput{
		Communities: &communities.Report{
			Method: communities.MethodLeiden, Total: 2, Files: 4, Grouped: 4, Modularity: 0.42, Relationships: 9,
			Communities: []communities.Community{
				{ID: "internal/api/users.go", Label: "internal/api", LabelMethod: communities.MethodSharedPath, Files: 2, Internal: 5, External: 1,
					Directories: []communities.Directory{{Path: "internal/api", Files: 2}},
					Members:     []communities.Member{{Path: "internal/api/users.go", ReferencedWithin: 3}}, MembersOmitted: 1},
				{ID: "internal/service/user.go", Label: "internal", LabelMethod: communities.MethodSharedPath, Files: 2, Internal: 3, External: 1,
					Directories: []communities.Directory{{Path: "internal/service", Files: 1}},
					Members:     []communities.Member{{Path: "internal/service/user.go", ReferencedWithin: 1}}, MembersOmitted: 1},
			},
			GodNodes:           []communities.GodNode{{Path: "internal/service/user.go", Community: "internal/service/user.go", CrossCommunity: 1, CommunitiesReached: 1, Relationships: 4, Betweenness: 2}},
			BetweennessSources: 4,
			Surprising: []communities.SurprisingEdge{{FromCommunity: "internal/api/users.go", ToCommunity: "internal/service/user.go", PairRelationships: 1,
				From: "ListUsers", FromFile: "internal/api/users.go", To: "List", ToFile: "internal/service/user.go",
				Kind: "CALLS", Confidence: model.ConfidenceHigh, Source: "source_code", EvidenceFile: "internal/api/users.go", EvidenceLine: 32}},
			SurprisingLinks: 1,
		},
		Hotspots: &hotspots.Report{CommitsRead: 40, Hotspots: []hotspots.Hotspot{{Path: "internal/api/users.go", Commits: 12, Size: 2048, Symbols: 5, Dependents: 3}}},
		Policy:   &PolicyStatus{Rules: []string{"forbid_edge"}, Errors: 1},
	}
}

func deriveReport(t *testing.T, reg Registry) *GraphReport {
	t.Helper()
	g, err := New(reg)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := g.Report(context.Background(), 7, reportInput())
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestGraphReportIsDeterministicAndCited(t *testing.T) {
	want := deriveReport(t, smallIndex()).Markdown()
	for seed := int64(1); seed <= 5; seed++ {
		if got := deriveReport(t, smallIndex().shuffled(seed)).Markdown(); got != want {
			t.Fatalf("seed %d changed the report:\n%s", seed, firstDiff(want, got))
		}
	}
	for _, s := range []string{"## Coverage", "## Communities", "## God nodes", "## Surprising links",
		"## Hotspots", "## Database writes", "| users | CreateUser | internal/api/users.go:44 | low |", "## Policy", "topological"} {
		if !strings.Contains(want, s) {
			t.Errorf("report lacks %q:\n%s", s, want)
		}
	}
}
```
`golden_test.go`: add a case to the table:
```go
		{"graph_report.golden.md", deriveReport(t, smallIndex()).Markdown()},
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/docs/ -run 'GraphReport|Golden' -count=1`
Expected: build fails with `undefined: ReportInput`, `undefined: GraphReport`, `g.Report undefined`.

- [ ] **Step 3: Implement** `graphreport.go`

```go
package docs

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/communities"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// ReportInput is what GRAPH_REPORT.md needs beyond the index. Nil means not
// available, and the report says so in that section.
type ReportInput struct {
	Communities *communities.Report
	Hotspots    *hotspots.Report
	Policy      *PolicyStatus
}

// PolicyStatus is the configured policy evaluated at HEAD with no change to
// judge. Note is set, with the reason, when it could not be evaluated.
type PolicyStatus struct {
	Rules            []string
	Errors, Warnings int
	Note             string
}

// WriteRow is one WRITES relationship, cited.
type WriteRow struct {
	Table, Writer, File string
	Line                int
	Confidence          model.Confidence
}

// Coverage is how many relationships a compiler proved.
type Coverage struct{ Edges, Exact, High, Medium, Low int }

// GraphReport is GRAPH_REPORT.md's content: derived, bounded, deterministic.
type GraphReport struct {
	RunID                         int64
	In                            ReportInput
	Writes                        []WriteRow
	WritesOmitted, WritesWithheld int
	Coverage                      Coverage
}

const (
	maxReportWrites = 50
	maxReportRows   = 10
)

const reportPreamble = "Derived from the committed index by `graphlume docs --report`. Every row is read off " +
	"the index and regenerates byte for byte from the same index. Communities, god nodes and surprising " +
	"links are topological: they describe how the indexed code refers to itself, not a declared " +
	"architecture, and none of them is a confidence tier.\n"

// Report derives the graph report for runID.
func (g *Generator) Report(ctx context.Context, runID int64, in ReportInput) (*GraphReport, error) {
	files, err := g.reg.Files(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("docs: report files: %w", err)
	}
	symbols, err := g.reg.Symbols(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("docs: report symbols: %w", err)
	}
	edges, err := g.reg.Edges(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("docs: report edges: %w", err)
	}
	path := make(map[int64]string, len(files))
	for _, f := range files {
		path[f.ID] = f.Path
	}
	byID := make(map[int64]model.Symbol, len(symbols))
	for _, s := range symbols {
		byID[s.ID] = s
	}
	rep := &GraphReport{RunID: runID, In: in}
	for _, e := range edges {
		rep.Coverage.Edges++
		switch e.Confidence {
		case model.ConfidenceExact:
			rep.Coverage.Exact++
		case model.ConfidenceHigh:
			rep.Coverage.High++
		case model.ConfidenceMedium:
			rep.Coverage.Medium++
		default:
			rep.Coverage.Low++
		}
		if e.Kind != model.EdgeWrites {
			continue
		}
		src, dst := byID[e.SrcID], byID[e.DstID]
		if security.IsSecretBearingPath(path[src.FileID]) {
			rep.WritesWithheld++
			continue
		}
		rep.Writes = append(rep.Writes, WriteRow{Table: dst.Name, Writer: src.Name, File: e.Evidence.FilePath,
			Line: e.Evidence.Range.Start.Line, Confidence: e.Confidence})
	}
	sort.Slice(rep.Writes, func(i, j int) bool {
		a, b := rep.Writes[i], rep.Writes[j]
		if a.Table != b.Table {
			return a.Table < b.Table
		}
		if a.Writer != b.Writer {
			return a.Writer < b.Writer
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	if len(rep.Writes) > maxReportWrites {
		rep.WritesOmitted = len(rep.Writes) - maxReportWrites
		rep.Writes = rep.Writes[:maxReportWrites]
	}
	return rep, nil
}

// Markdown renders GRAPH_REPORT.md.
func (r *GraphReport) Markdown() string {
	var b strings.Builder
	b.WriteString("# Graph report\n\n")
	b.WriteString(reportPreamble)
	r.writeCoverage(&b)
	r.writeCommunities(&b)
	r.writeGodNodes(&b)
	r.writeSurprising(&b)
	r.writeHotspots(&b)
	r.writeWrites(&b)
	r.writePolicy(&b)
	return b.String()
}

func (r *GraphReport) writeCoverage(b *strings.Builder) {
	c := r.Coverage
	b.WriteString("\n## Coverage\n\n")
	if c.Edges == 0 {
		b.WriteString("The index holds no relationships.\n")
		return
	}
	fmt.Fprintf(b, "%d of %d relationships (%.1f%%) are compiler-proven (exact). The rest are inferred: %d high, %d medium, %d low.\n",
		c.Exact, c.Edges, 100*float64(c.Exact)/float64(c.Edges), c.High, c.Medium, c.Low)
}

func (r *GraphReport) writeCommunities(b *strings.Builder) {
	b.WriteString("\n## Communities\n\n")
	com := r.In.Communities
	switch {
	case com == nil:
		b.WriteString("Not computed.\n")
		return
	case com.Truncated:
		fmt.Fprintf(b, "Not computed: %s.\n", com.TruncatedReason)
		return
	case com.Total == 0:
		b.WriteString("No community of two or more files was found.\n")
		return
	}
	fmt.Fprintf(b, "%s over %d of %d files; modularity %.3f.\n\n", plural(com.Total, "community", "communities"), com.Grouped, com.Files, com.Modularity)
	b.WriteString("| # | Community | Files | Inside | Crossing | Mostly in |\n| ---: | --- | ---: | ---: | ---: | --- |\n")
	for i, c := range com.Communities {
		dir := ""
		if len(c.Directories) > 0 {
			dir = c.Directories[0].Path
		}
		fmt.Fprintf(b, "| %d | %s | %d | %d | %d | %s |\n", i+1, cell(c.Label), c.Files, c.Internal, c.External, cell(dir))
	}
	if com.Omitted > 0 {
		fmt.Fprintf(b, "\n%d smaller communities holding %d files are not listed.\n", com.Omitted, com.OmittedFiles)
	}
}

func (r *GraphReport) writeGodNodes(b *strings.Builder) {
	b.WriteString("\n## God nodes\n\n")
	com := r.In.Communities
	if com == nil || len(com.GodNodes) == 0 {
		b.WriteString("None: no file has a relationship into another community.\n")
		return
	}
	fmt.Fprintf(b, "Files with the most relationships into other communities, most first. Raw counts; betweenness is sampled from %d sources.\n\n", com.BetweennessSources)
	b.WriteString("| File | Into other communities | Communities reached | All relationships | Betweenness |\n| --- | ---: | ---: | ---: | ---: |\n")
	for i, gn := range com.GodNodes {
		if i >= maxReportRows {
			break
		}
		fmt.Fprintf(b, "| %s | %d | %d | %d | %.1f |\n", cell(gn.Path), gn.CrossCommunity, gn.CommunitiesReached, gn.Relationships, gn.Betweenness)
	}
	for _, h := range com.ExcludedHubs {
		fmt.Fprintf(b, "\nLeft out as a utility hub: %s, linked to %d files that rarely link each other (clustering %.2f).\n", cell(h.Path), h.Neighbours, h.Clustering)
	}
}

func (r *GraphReport) writeSurprising(b *strings.Builder) {
	b.WriteString("\n## Surprising links\n\n")
	com := r.In.Communities
	if com == nil || (len(com.Surprising) == 0 && com.SurprisingWithheld == 0) {
		fmt.Fprintf(b, "None: every linked pair of communities shares more than %d relationships.\n", communities.SurpriseMaxRelationships)
		return
	}
	fmt.Fprintf(b, "Relationships between two communities that share at most %d. Rare is not wrong: read each one.\n\n", communities.SurpriseMaxRelationships)
	b.WriteString("| From | To | Kind | Confidence | Cited at |\n| --- | --- | --- | --- | --- |\n")
	for _, se := range com.Surprising {
		fmt.Fprintf(b, "| %s (%s) | %s (%s) | %s | %s | %s:%d |\n", cell(se.From), cell(se.FromFile), cell(se.To), cell(se.ToFile),
			strings.ToLower(se.Kind), se.Confidence, cell(se.EvidenceFile), se.EvidenceLine)
	}
	if com.SurprisingWithheld > 0 {
		fmt.Fprintf(b, "\n%d more touch a secret-bearing file and are not named.\n", com.SurprisingWithheld)
	}
}

func (r *GraphReport) writeHotspots(b *strings.Builder) {
	b.WriteString("\n## Hotspots\n\n")
	h := r.In.Hotspots
	if h == nil || len(h.Hotspots) == 0 {
		b.WriteString("No change history was read, so no hotspot is reported.\n")
		return
	}
	fmt.Fprintf(b, "Files changed most often in the last %d commits. The columns are the raw factors; no score is computed here.\n\n", h.CommitsRead)
	b.WriteString("| File | Commits | Size (bytes) | Definitions | Inbound relationships |\n| --- | ---: | ---: | ---: | ---: |\n")
	for i, hs := range h.Hotspots {
		if i >= maxReportRows {
			break
		}
		fmt.Fprintf(b, "| %s | %d | %d | %d | %d |\n", cell(hs.Path), hs.Commits, hs.Size, hs.Symbols, hs.Dependents)
	}
}

func (r *GraphReport) writeWrites(b *strings.Builder) {
	b.WriteString("\n## Database writes\n\n")
	if len(r.Writes) == 0 && r.WritesWithheld == 0 {
		b.WriteString("No WRITES relationship is recorded. That is unresolved, not proof nothing writes.\n")
		return
	}
	b.WriteString("| Table | Written by | Cited at | Confidence |\n| --- | --- | --- | --- |\n")
	for _, w := range r.Writes {
		fmt.Fprintf(b, "| %s | %s | %s:%d | %s |\n", cell(w.Table), cell(w.Writer), cell(w.File), w.Line, w.Confidence)
	}
	if r.WritesOmitted > 0 {
		fmt.Fprintf(b, "\n%d more writes are not listed.\n", r.WritesOmitted)
	}
	if r.WritesWithheld > 0 {
		fmt.Fprintf(b, "\n%d writes from secret-bearing files are not named.\n", r.WritesWithheld)
	}
}

func (r *GraphReport) writePolicy(b *strings.Builder) {
	b.WriteString("\n## Policy\n\n")
	p := r.In.Policy
	if p == nil {
		b.WriteString("No policy is configured in .graphlume.yml.\n")
		return
	}
	fmt.Fprintf(b, "Rules configured: %s.\n", strings.Join(p.Rules, ", "))
	if p.Note != "" {
		fmt.Fprintf(b, "Not evaluated: %s\n", p.Note)
		return
	}
	fmt.Fprintf(b, "At HEAD with no change to judge: %d error(s), %d warning(s). Rules that judge a change have nothing to judge here; run 'graphlume policy check' on a range.\n",
		p.Errors, p.Warnings)
}
```

- [ ] **Step 4: Generate the golden, inspect it, and run**

`go test ./internal/docs/ -run TestGoldenDocuments -update`, then read `internal/docs/testdata/graph_report.golden.md` in full and check every section against `reportInput()` and `smallIndex()`. Expected values:
- Coverage: 0 of 8 exact.
- Two WRITES rows for `CreateUser`.
- One surprising link.
- One god node.
- Policy: 1 error.

Then `GOPROXY=off GOFLAGS=-mod=mod go test ./internal/docs/ -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/docs/graphreport.go internal/docs/graphreport_test.go internal/docs/golden_test.go internal/docs/testdata/graph_report.golden.md
git commit -m "docs: render GRAPH_REPORT.md from communities, hotspots, writes, coverage and policy"
```

---

## Task 24: `graphlume docs --report`

**Files:**
- Modify: `internal/cli/docs.go:23-58` (Long, flags), `:60-122` (`runDocs`), `:124-163` (`checkDocsDrift`, `writeDocs`)
- Test: `internal/cli/docs_report_test.go`

- [ ] **Step 1: Write the failing test**

```go
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsReportWritesGraphReport(t *testing.T) {
	root := queryFixture(t)
	out, err := run(t, root, "docs", "--report")
	if err != nil {
		t.Fatalf("docs --report: %v\n%s", err, out)
	}
	for _, want := range []string{"# Architecture", "# Graph report", "## Communities", "## Coverage"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q", want)
		}
	}
	dir := filepath.Join(root, "gen")
	if out, err := run(t, root, "docs", "--report", "--out", dir); err != nil {
		t.Fatalf("docs --report --out: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "GRAPH_REPORT.md")); err != nil {
		t.Fatalf("GRAPH_REPORT.md not written: %v", err)
	}
	if out, err := run(t, root, "docs", "--report", "--out", dir, "--check"); err != nil {
		t.Errorf("--check right after writing must pass: %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run it and confirm it fails**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run DocsReport -count=1`
Expected: FAIL with `unknown flag: --report`.

- [ ] **Step 3: Implement**

Flag: `cmd.Flags().Bool("report", false, "also derive GRAPH_REPORT.md: communities, god nodes, surprising links, hotspots, database writes, coverage and policy")`.

Append to `Long`:
```
--report adds GRAPH_REPORT.md. Its hotspot section is read from git history,
so it changes with every commit: --check compares it only when --report is
given.
```
In `runDocs`, after `files` is built:
```go
	if report, _ := cmd.Flags().GetBool("report"); report {
		in, err := graphReportInput(ctx, g, s)
		if err != nil {
			return fmt.Errorf("docs: report: %w", err)
		}
		rep, err := gen.Report(ctx, s.runID, in)
		if err != nil {
			return fmt.Errorf("docs: report: %w", err)
		}
		files["GRAPH_REPORT.md"] = rep.Markdown()
	}
```
Make the stdout loop, `checkDocsDrift` and `writeDocs` iterate `sortedNames(files)` instead of the fixed two names:
```go
func sortedNames(files map[string]string) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// graphReportInput gathers what GRAPH_REPORT.md needs beyond the index.
func graphReportInput(ctx stdctx.Context, g *Global, s *session) (docs.ReportInput, error) {
	var in docs.ReportInput
	com, err := communities.Detect(ctx, s.reg, s.runID, communities.Options{Members: 20})
	if err != nil {
		return in, err
	}
	in.Communities = com
	hs, err := hotspots.Rank(ctx, hotspotHistory{openHistory(g)}, s.reg, s.runID, hotspots.Options{})
	if err != nil {
		return in, err
	}
	in.Hotspots = hs
	cfg := g.Config()
	if cfg.Policy.Empty() {
		return in, nil
	}
	in.Policy = &docs.PolicyStatus{Rules: cfg.Policy.Configured()}
	repo, err := acquiregit.Open(cfg.RepoRoot)
	if err != nil || !repo.IsRepo() {
		in.Policy.Note = "the project is not a git repository."
		return in, nil
	}
	res, err := evaluatePolicy(ctx, g, s, repo, "HEAD", "HEAD", nil)
	if err != nil {
		in.Policy.Note = err.Error() + "."
		return in, nil
	}
	in.Policy.Errors, in.Policy.Warnings = res.Count(policy.SeverityError), res.Count(policy.SeverityWarning)
	return in, nil
}
```
Imports in `docs.go`: `sort`, `internal/capability/communities`, `internal/capability/hotspots`, `internal/policy`, and `acquiregit` (same import path and alias as `policy.go`).

- [ ] **Step 4: Run it and confirm it passes**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/cli/ -run 'Docs' -count=1`. Expected: `ok`, with the existing docs tests unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/docs.go internal/cli/docs_report_test.go
git commit -m "docs: add --report to write GRAPH_REPORT.md beside the architecture documents"
```

---

## Task 25: `graphlume docs --wiki`

**Files:**
- Create: `internal/docs/wiki.go`, `internal/docs/wiki_test.go`, `internal/docs/testdata/wiki_index.golden.md`, `internal/docs/testdata/wiki_community.golden.md`
- Modify: `internal/docs/golden_test.go`, `internal/cli/docs.go`

- [ ] **Step 1: Write the failing tests**

`wiki_test.go`:
```go
package docs

import (
	"strings"
	"testing"
)

func TestWikiPagesLinkEveryListedCommunity(t *testing.T) {
	pages := deriveReport(t, smallIndex()).WikiPages()
	idx, ok := pages["index.md"]
	if !ok {
		t.Fatal("no index.md")
	}
	for _, c := range reportInput().Communities.Communities {
		name := wikiPageName(c.ID)
		if _, ok := pages[name]; !ok || !strings.Contains(idx, "]("+name+")") {
			t.Errorf("community %s has no linked page %s", c.ID, name)
		}
		if !strings.Contains(pages[name], "[All communities](index.md)") {
			t.Errorf("%s does not link back to the index", name)
		}
	}
	if a, b := wikiPageName("a/b.go"), wikiPageName("a-b.go"); a == b {
		t.Errorf("two ids share a page name: %s", a)
	}
}
```
`golden_test.go`, adding two cases:
```go
		{"wiki_index.golden.md", deriveReport(t, smallIndex()).WikiPages()["index.md"]},
		{"wiki_community.golden.md", deriveReport(t, smallIndex()).WikiPages()[wikiPageName("internal/api/users.go")]},
```
In `internal/cli/docs_report_test.go`, add:
```go
func TestDocsWikiNeedsOutAndWritesLinkedPages(t *testing.T) {
	root := queryFixture(t)
	if _, err := run(t, root, "docs", "--wiki"); err == nil {
		t.Error("--wiki without --out must be refused")
	}
	dir := filepath.Join(root, "wiki")
	if out, err := run(t, root, "docs", "--wiki", "--out", dir); err != nil {
		t.Fatalf("docs --wiki: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.md")); err != nil {
		t.Fatalf("index.md not written: %v", err)
	}
}
```

- [ ] **Step 2: Run them and confirm they fail**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/docs/ ./internal/cli/ -run 'Wiki|Golden' -count=1`
Expected: build fails with `undefined: wikiPageName`, `WikiPages undefined`, then `unknown flag: --wiki`.

- [ ] **Step 3: Implement**

`wiki.go`:
```go
package docs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/communities"
)

// WikiPages renders the report as linked Markdown: index.md and one page per
// listed community. Relative links, which GitHub and Obsidian both follow.
func (r *GraphReport) WikiPages() map[string]string {
	pages := map[string]string{}
	listed := map[string]bool{}
	com := r.In.Communities
	if com != nil {
		for _, c := range com.Communities {
			listed[c.ID] = true
		}
	}
	var idx strings.Builder
	idx.WriteString("# Code graph\n\n")
	idx.WriteString(reportPreamble)
	r.writeCoverage(&idx)
	idx.WriteString("\n## Communities\n\n")
	if len(listed) == 0 {
		idx.WriteString("No community of two or more files was found.\n")
	} else {
		idx.WriteString("| Community | Files | Inside | Crossing |\n| --- | ---: | ---: | ---: |\n")
		for _, c := range com.Communities {
			page := wikiPageName(c.ID)
			fmt.Fprintf(&idx, "| [%s](%s) | %d | %d | %d |\n", linkText(c.Label), page, c.Files, c.Internal, c.External)
			pages[page] = r.communityPage(c, listed)
		}
	}
	r.writeGodNodes(&idx)
	r.writeSurprising(&idx)
	pages["index.md"] = idx.String()
	return pages
}

func (r *GraphReport) communityPage(c communities.Community, listed map[string]bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n[All communities](index.md)\n\n", linkText(c.Label))
	fmt.Fprintf(&b, "%s; %d relationship(s) between members, %d with a file outside. Topological, not a declared component.\n",
		plural(c.Files, "file", "files"), c.Internal, c.External)
	b.WriteString("\n## Members, most referenced first\n\n")
	for _, m := range c.Members {
		fmt.Fprintf(&b, "- %s (%d)\n", cell(m.Path), m.ReferencedWithin)
	}
	if c.MembersOmitted > 0 {
		fmt.Fprintf(&b, "- and %d more\n", c.MembersOmitted)
	}
	b.WriteString("\n## Surprising links\n\n")
	n := 0
	for _, se := range r.In.Communities.Surprising {
		other := ""
		switch c.ID {
		case se.FromCommunity:
			other = se.ToCommunity
		case se.ToCommunity:
			other = se.FromCommunity
		default:
			continue
		}
		n++
		target := cell(other)
		if listed[other] {
			target = fmt.Sprintf("[%s](%s)", linkText(other), wikiPageName(other))
		}
		fmt.Fprintf(&b, "- %s -%s-> %s, with %s (%s:%d, %s)\n", cell(se.From), strings.ToLower(se.Kind), cell(se.To),
			target, cell(se.EvidenceFile), se.EvidenceLine, se.Confidence)
	}
	if n == 0 {
		b.WriteString("None.\n")
	}
	return b.String()
}

// wikiPageName is a page name for a community id: readable, and unique
// through a hash of the id, since two ids can slug the same.
func wikiPageName(id string) string {
	var s strings.Builder
	dash := false
	for _, r := range strings.ToLower(id) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			s.WriteRune(r)
			dash = false
		} else if !dash {
			s.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(s.String(), "-")
	if len(slug) > 60 {
		slug = slug[:60]
	}
	sum := sha256.Sum256([]byte(id))
	return "community-" + slug + "-" + hex.EncodeToString(sum[:4]) + ".md"
}

// linkText escapes brackets so a label cannot end a Markdown link early.
func linkText(s string) string {
	return strings.NewReplacer("[", `\[`, "]", `\]`, "\n", " ").Replace(s)
}
```
`internal/cli/docs.go`:
- Flag: `cmd.Flags().Bool("wiki", false, "write the graph report as linked Markdown pages (index.md and one per community) to --out instead")`.
- In `runDocs`, `wiki && out == ""` returns `fmt.Errorf("--wiki needs --out: it writes one page per community")`.
In `runDocs`, after the `--report` block:
```go
	if wiki, _ := cmd.Flags().GetBool("wiki"); wiki {
		if out == "" {
			return fmt.Errorf("--wiki needs --out: it writes one page per community")
		}
		in, err := graphReportInput(ctx, g, s)
		if err != nil {
			return fmt.Errorf("docs: wiki: %w", err)
		}
		rep, err := gen.Report(ctx, s.runID, in)
		if err != nil {
			return fmt.Errorf("docs: wiki: %w", err)
		}
		files = rep.WikiPages()
		for _, stale := range staleWikiPages(out, files) {
			if check {
				fmt.Fprintf(cmd.ErrOrStderr(), "drifted: %s (no longer generated)\n", stale)
			} else {
				fmt.Fprintf(cmd.ErrOrStderr(), "note: %s is no longer generated; delete it\n", stale)
			}
		}
	}
```
Place the `out == ""` check before `openQuery`, beside the existing `--check needs --out` check, so the refusal costs nothing. Add:
```go
// staleWikiPages lists community pages in dir that this run does not write:
// a community that merged or split leaves its old page behind, and a wiki
// that links nowhere to it is still misleading. Reported, never deleted.
func staleWikiPages(dir string, files map[string]string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "community-") && strings.HasSuffix(n, ".md") && files[n] == "" {
			out = append(out, n)
		}
	}
	return out
}
```
In `--check` mode, a non-empty `staleWikiPages` result makes the command fail just as a drifted file does: count it into `checkDocsDrift`'s failure by passing the stale names in as additional drifted entries.

- [ ] **Step 4: Generate the goldens, inspect them, and run**

`go test ./internal/docs/ -run TestGoldenDocuments -update`. Read both new goldens and check the links resolve to the page names. Then `GOPROXY=off GOFLAGS=-mod=mod go test ./internal/docs/ ./internal/cli/ -run 'Wiki|Golden|Docs' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/docs/wiki.go internal/docs/wiki_test.go internal/docs/golden_test.go internal/docs/testdata/wiki_index.golden.md internal/docs/testdata/wiki_community.golden.md internal/cli/docs.go internal/cli/docs_report_test.go
git commit -m "docs: add --wiki to write the graph report as linked pages per community"
```

---

## Task 26: User-facing documentation

**Files:**
- Modify: `docs/reference/cli.md` (sections `### \`path <from> <to>\`` ~3287, `### \`explore <name>\`` ~1314, `### \`why\` and \`logs\`` ~1023, `### \`outline <file>\`` ~2288, `### \`docs\`` ~2478, `### \`export\`` ~2756, `### \`communities\`` ~3239), `docs/reference/mcp-tools.md` (lines 66 and 404, plus the `explore` and `communities` sections), `README.md` and `llms-full.txt` (wherever they list export formats)

- [ ] **Step 1: Find every inaccurate statement**

`grep -rn "chains of calls and references\|--format svg\|dot|graphml|json|csv|svg\|no outgoing calls recorded\|communities\b.*CROSSING\|graphlume docs\b" docs README.md llms*.txt`
Expected: the hits above, plus any README export list.

- [ ] **Step 2: Write each correction**

- `path`:
  - Flags line: add `--kinds` (default: calls, references, instantiates, exposes, reads, writes, publishes, consumes; `all` for every kind) and `--min-confidence` (default `low`, applied during the search).
  - Add the sentence "`path X X` says the two are the same symbol."
  - Replace "the shortest routes from one symbol to another" with the same kinds sentence as the Long help.
- `explore`: document the Database Tables, Config Keys and Owners sections (Owners appears only when ownership is indexed), and "N filtered below <floor>".
- `why`: an unknown name exits non-zero, naming it.
- `outline`: secret-bearing files print a suppression notice, never content.
- `communities`: GOD NODES, SURPRISING LINKS and UTILITY HUBS. Say "topological, not a confidence" and that communities stay file-level, with symbol level deferred because of the 250,000-link bound.
- `export`:
  - Formats line: add `cypher`.
  - New flags: `--max-nodes` (default 2,000; svg above it is the community view), `--force`, `--include-secret-paths`.
  - Restate `--min-confidence` with the carry rule.
  - `--out` refuses symlinks and read-only files.
- `docs`: `--report` (GRAPH_REPORT.md; `--check` covers it only with `--report`) and `--wiki --out DIR`.
- `mcp-tools.md`: the trace description sentence from Task 2, the `kinds` argument text, the explore item kinds `table`, `config_key` and `owner`, and the communities item kinds `god_node`, `surprising_edge` and `excluded_hub`.

- [ ] **Step 3: Verify the docs tests**

`GOPROXY=off GOFLAGS=-mod=mod go test ./internal/mcp/ -run ToolReference -count=1 && go test ./internal/cli/ -run 'Docs|Gate' -count=1`
Expected: `ok`. `TestToolReferenceMatchesTheServer` checks the argument lists; no argument was added.

- [ ] **Step 4: Proofread the rendered sections**

Read each edited section in full and compare it with `graphlume <cmd> --help` from the built binary.

- [ ] **Step 5: Commit**

```bash
git add docs/reference/cli.md docs/reference/mcp-tools.md README.md llms-full.txt
git commit -m "Document path kinds and floors, explore sections, communities topology, export and docs report changes"
```

---

## Task 27: CHANGELOG

**Files:**
- Modify: `CHANGELOG.md` (under `## [Unreleased]`, after the `### Semantic search (opt-in)` block)

- [ ] **Step 1: Write the entry**

```markdown
### Graph navigation, communities and exports
- `path` follows calls, references, instantiations, route-to-handler links and data access by default, and `--kinds` names others (`--kinds all` for every kind); `--min-confidence` drops weaker edges from the search. The `trace` tool uses the same default and now accepts kinds in any case, refusing unknown kinds and confidences. `path X X` says the two are the same symbol, and the ambiguity hint names `--from-path`/`--to-path`.
- `why` with an unknown name fails and names it. `explore` says how many callers and callees its confidence floor filtered, and lists the tables a symbol reads and writes, the configuration keys it reads, and its owners when ownership is indexed (CLI and MCP).
- `communities` reports god nodes (raw relationships into other communities, communities reached, sampled betweenness), surprising links (community pairs joined by at most two relationships, named by symbol), and the utility hubs it left out. All of it is topological, never a confidence.
- `export --min-confidence exact` exports the compiler-proven graph: an edge at the floor keeps its endpoints. `--out` refuses a symbolic link and, without `--force`, a read-only file, and keeps the mode of the file it replaces. Secret-bearing files are left out of every format unless `--include-secret-paths` is given (names only, never values). DOT escapes line breaks in ids. SVG draws at most 2,000 nodes (`--max-nodes`) and shows larger graphs as communities, and labels are no longer clipped. Edges carry their evidence source. New format: `cypher`.
- `outline` prints a suppression notice for secret-bearing files instead of their content.
- `docs --report` writes GRAPH_REPORT.md (coverage, communities, god nodes, surprising links, hotspots, database writes, policy); `docs --wiki --out DIR` writes it as linked pages per community.
```

- [ ] **Step 2: Check the format**

`head -30 CHANGELOG.md`. Expected: the block sits inside `[Unreleased]` above `## [1.0.1]`.

- [ ] **Step 3: Check nothing else moved**

`git diff --stat CHANGELOG.md`. Expected: additions only.

- [ ] **Step 4: Proofread it against the merged behaviour**

- [ ] **Step 5: Commit**

```bash
git add CHANGELOG.md
git commit -m "Changelog: graph navigation, communities topology and export changes"
```

---

## Task 28: Verification

Packages touched: `./pkg/model ./internal/graph ./internal/registry ./internal/mcp ./internal/cli ./internal/capability/neighborhood ./internal/capability/communities ./internal/analyze/metrics ./internal/export ./internal/security ./internal/docs`. Call this list `$PKGS`.

- [ ] **Step 1: Tests with the race detector**

`nice -n 10 env GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 -p 2 $PKGS`. Expected: every package `ok`.

- [ ] **Step 2: Windows**

`GOOS=windows go vet $PKGS`, then for each package: `GOOS=windows go test -c -o /dev/null ./<pkg>`. Expected: no output, exit 0.

- [ ] **Step 3: Format, vet and lint**

`gofmt -l pkg internal`, `go vet $PKGS`, and `golangci-lint run $PKGS` (the repo has `.golangci.yml`). Expected: no output and no findings. No `//nolint` was added; the one existing directive on `writeAtomic`'s chmod line is kept.

- [ ] **Step 4: Fuzz**

`go test ./internal/graph/ -run '^$' -fuzz FuzzParsePathKinds -fuzztime 30s` and `go test ./internal/export/ -run '^$' -fuzz FuzzCypherString -fuzztime 30s`. Expected: no failure.

- [ ] **Step 5: End-to-end with the built binary on the verification fixtures**

`go build -o $S/bin/graphlume ./cmd/graphlume`. Re-index `fxpath`, `fxlow`, `fxinfra`, `fxcom`, `fxsec`, `fxempty`, `fxone` and `self` under `$S/verify/graph` (`init`, `index`, `resolve`). Then re-run the original failing cases:

1. `fxlow`: `path tsDyn tsFinal --min-confidence high` prints "No route found". Without the flag, it prints a 2-hop route with a low hop.
2. `fxinfra`: `path apisvc persist` has no `-contains->`. `--kinds all` shows contains → exposes → calls.
3. `fxpath`: `tool call trace from=Alpha to=Delta 'kinds=["calls"]'` returns 3 hops, `["Calls"]` the same, and `["bogus"]` returns `error_code: invalid_argument`.
4. `fxpath`: `why Alpha NoSuchSymbol` exits 1 with `no symbol named "NoSuchSymbol"`.
5. `fxlow`: `explore tsDyn --min-confidence high` prints "1 filtered below high".
6. `fxpath`: `path Dup Delta` prints "Pass --from-path". `path Alpha Alpha` prints "same symbol".
7. `fxcom` and `self`: `communities` shows GOD NODES and SURPRISING LINKS. `communities --json` run twice is byte-identical (`cmp`), and `self` finishes in ≤ 2 s.
8. `self`: `export --format json --min-confidence exact` is non-empty, and its edge count equals `SELECT count(*) FROM edges WHERE index_run_id=<committed> AND confidence='exact'` (78,499 at SNAP) minus the self-loops and secret-path drops stderr reports.
9. `--out` onto a `chmod 0444` file is refused. With `--force` it is replaced and stays 0444. A symlink target is refused.
10. `fxsec`: for every format, `grep -c 'vault.py\|credentials.py\|prod.env.py\|DB_PASSWORD'` is 0. With `--include-secret-paths` the names appear. `grep -c 'hunter2\|sk_live\|wJalr'` is 0 in every case.
11. `fxsec`: `outline secrets/vault.py` prints the suppression notice and no value.
12. `self`: `export --format svg --out /tmp/x.svg` finishes in ≤ 30 s (it was 808 s). It has ≤ 2,000 `<circle`. stderr carries the community-view note. No `<text>` passes the viewBox width (the Task 20 check, run as a script).
13. `self`: every line of `export --format dot` matches `^(digraph .*\{|  .*;|\})$`.
14. `fxpath`: `export --format cypher`. Every non-comment line ends in `;`, and node MERGE count = node count.
15. `self`: `docs --report` run twice is byte-identical. `docs --report --out D` then `docs --report --out D --check` exits 0. `docs --wiki --out W` writes `index.md` plus one page per listed community.
16. `fxempty` and `fxone`: `communities`, `export --format svg`, `export --format cypher` and `docs --report` each exit 0 with an explained empty answer.

- [ ] **Step 6: Performance**

Budgets:
- `path` on `self` (any two symbols 3+ hops apart, best of 5): ≤ 0.5 s. It was 0.16–0.38 s.
- `communities` on `self`: ≤ 2 s, against about 1 s before god nodes. Betweenness on the file graph adds ≤ 0.5 s.
- `export --format svg` on `self`: ≤ 30 s.
- `BenchmarkPathsAtScale` (Task 8): reachable p95 ≤ 100 ms, unreachable p95 ≤ 2 s.

Record the measured numbers in the PR description.

- [ ] **Step 7: Commit**

Commit only if Step 3 or Step 6 changed a file (for example a gofmt fix or the recorded numbers):
```bash
git add -A
git commit -m "WS8 verification fixes"
```

---

## Self-review

- **Spec coverage.** Every bullet of G2, G3 and G4 maps to a task in the Scope table:
  - `path` kinds and confidence: 1, 3.
  - MCP case: 2.
  - `why`: 5.
  - `explore` filter: 6.
  - Hint: 4. `path X X`: 4.
  - BFS gate: 8.
  - `explore` sections: 7.
  - Surprising: 10. God nodes and hubs: 9, 11.
  - Surfacing and determinism: 12.
  - Exact floor: 13. `--out`: 14.
  - Secret policy: 15, 16.
  - SVG cap: 18, 19. Labels: 20.
  - DOT: 17. Cypher: 21, 22.
  - Report: 23, 24. Wiki: 25.
  - Docs: 26. CHANGELOG: 27. Verification: 28.
- **Reproduction.** Every first test fails on 90d7c8f, either with a build failure on the missing API or with an assertion naming the verified defect. Task 8 is a benchmark with a gate; it has no defect to reproduce.
- **No placeholders.** Every step carries real code or an exact command. Two pieces are declared dependencies with their extension point named, not left as placeholders: rationale (WS9 G1) and the owners source (WS7).
- **Type consistency.**
  - `ParsePathKinds` returns `[]model.EdgeKind` (nil means all), which `PathsMatching` takes.
  - `EdgeBetweenMatching` takes `[]string` kinds, the same as `EdgeFilter.Kinds`.
  - `communities.SurprisingEdge.Confidence` is `model.Confidence`, and MCP converts it with `string()`.
  - `GodNode`, `ExcludedHub`, `SurprisingEdge` and `PolicyStatus` field names match between producers, renderers and tests.
  - `svgExporter` becomes a value receiver with `maxNodes`, and `registry()` uses the zero value, which means the default.
- **Invariants.**
  - No migration (on-demand only) and no confidence on topology.
  - `exact` is still only what compiler edges carry, and the export floor reads edge confidence.
  - No network.
  - Secret values are never emitted, and names are withheld on bulk surfaces.
  - No new `t.Skip`, retries, build tags or `//nolint`, and no assertion weakened. The pinned Lossy strings change to new, more complete statements.
- **Out of scope, observed.** `graph.PathsMatchingVia` returns no route when it hits `pathsNodeCap` (`errNodeCap` → `found == false`), so "No route found" can mean "search capped". Task 8's unreachable case measures how often that happens at scale. If it does, surfacing the cap in the answer belongs with the bidirectional follow-up.
