# Audit Plan 1: Agent Answers (context, tests, callers, tool descriptions) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix the agent-answer defects in `.tmp/graphlume-audit/AUDIT_REPORT.md` section 5: B-1 (`context` takes 60 s on pulse and then falsely says "UNKNOWN — this index recorded no references at all"), C-1 (`tests` returns 0 rows of 535 and asks for "a smaller offset" at offset 0; the CLI says 603), W-1 (CLI `callers` says "rows 1-87 of 2385" above 100 rows), W-2 (two tools say they come first), and the backend half of W-11 (a callers answer has no field that separates callers from call sites).

**Architecture:** B-1 has two causes, and both were checked against the audit index (`.tmp/graphlume-audit/ws/pulse/.graphlume/index.db`). (1) `UnboundCallsInDefinition` (`internal/registry/depcalls.go:29-76`) first reads the definition's end line joined from `symbols`, and SQLite plans that as `SEARCH s USING INDEX idx_symbols_name (index_run_id=?)`: it walks all 396,616 symbols of the run, 0.38 s a call. `attachDependencySignatures` (`internal/mcp/dependency.go:138-192`) runs it once per pack item. Started from the file (`UNIQUE (index_run_id, path)`) and read `INDEXED BY idx_symbols_file`, the same read takes 0.012 s. (2) The step has no budget of its own, so it uses up the 60 s `defaultToolTimeout` (`internal/mcp/usage.go:585`). The coverage read after it then fails, and `coverageFor` (`internal/mcp/signal.go:242-277`) swallows the error into zero stats. Zero stats give `Total == 0`, which `lead()` (`signal.go:391-392`) words as "recorded no references at all". The fix reads by file id, makes one range read per file, gives the step a 2 s budget, skips it when under 5 s remain, and records a failed coverage read as `Unmeasured` ("coverage was not measured (timed out)"), graded INCOMPLETE and never as "no references". C-1: `runNotes` (`internal/mcp/capabilities.go:1050-1060`) writes one note whose command names every test. On pulse that note alone is larger than the 24 KB answer, so `boundRendered` (`internal/mcp/framing.go:928-961`) drops every row, and `pageSentence` (`framing.go:357-375`) reads `Returned == 0` as "offset past the end". The fix shortens long notes before it drops a whole page, words the offset-0 case correctly, puts the full plan in a structured `test_plan` field, shortens run commands over 400 bytes in the note, and adds `runnable`/`helpers` to `tests --json` so the CLI and MCP totals agree. W-1: the CLI line comes from `askAgentTool` (`internal/cli/agentline.go:32-60`), which runs the tool under the agent's 24 KB limit, while the CLI table under it has no such limit. The CLI's agent server gets limits without a byte cap. W-2: the description text. W-11: a `caller_counts` field.

**Tech Stack:** Go 1.26 (the toolchain is amd64 and runs under Rosetta; build the binary for manual checks with `GOARCH=arm64`), SQLite through `internal/store`, `github.com/modelcontextprotocol/go-sdk/mcp`. No new dependencies.

---

## File Structure

| File | Change | Responsibility |
|---|---|---|
| `internal/registry/depcalls.go` (24-76) | Modify | `definitionEndsSQL`, `unboundCallsSQL`, new `UnboundCallsInDefinitions` (one range read per file, by file id); the old function becomes a wrapper |
| `internal/registry/depcalls_test.go` | Create | Behaviour test and query-plan gate |
| `internal/mcp/dependency.go` (130-192) | Modify | `attachDependencySignatures`: group by file, 2 s budget, skip when under 5 s remain |
| `internal/mcp/dependency_test.go` | Modify | Short-deadline test |
| `internal/mcp/signal.go` (142-211, 242-277, 325-338, 382-430, 470-501) | Modify | `coverage.Unmeasured`; INCOMPLETE "not measured (timed out)" |
| `internal/mcp/signal_test.go` | Modify | Expired-deadline coverage test |
| `internal/mcp/framing.go` (69-251, 357-375, 624-715) | Modify | `Response.TestPlan`, `Response.CallerCounts`; notes shortened before a page is dropped; offset-0 page sentence |
| `internal/mcp/framing_test.go` | Modify | Long-note and page-sentence tests |
| `internal/mcp/capabilities.go` (1033, 1050-1060) | Modify | `runNotes` shortening; `resp.TestPlan` |
| `internal/mcp/tests_plan_test.go` | Modify | 500-test fixture and test |
| `internal/mcp/tools.go` (431-439, 1236-1245) | Modify | `context` description; `CallerCounts` |
| `internal/mcp/descriptions_test.go`, `internal/mcp/falsealarms_e_test.go` | Modify | W-2 and W-11 tests |
| `internal/cli/agentserver.go` (27-55, 96-104), `internal/cli/agentline.go` (32-60) | Modify | `agentServerOptions.Limits`; uncapped limits for the CLI line |
| `internal/cli/structure.go` (753-758) | Modify | `runnable`/`helpers` in `tests --json` |
| `internal/cli/agentline_test.go` | Modify | W-1 and C-1 CLI tests |
| `internal/mcp/server.go` (462-463), `internal/cli/agentsetup.go` (44), `docs/reference/mcp-tools.md` (43, 99), `docs/agent-integration.md` (139), `docs/getting-started/agent-integration.md` (132), `llms-full.txt` | Modify | W-2 wording (`llms-full.txt` regenerated by `scripts/gen-llms-full.sh`) |

## Before you start

- [ ] Work on `dev` from `/Users/satyendra/Documents/AI-TOOLS/graphlume`. Run `go test ./internal/registry/ ./internal/mcp/ ./internal/cli/ -count=1`. Expected: three `ok` lines. If one fails before you change anything, stop and report it.
- [ ] Every commit is authored by `Satyendra Singh <hi@satyendra.dev>` and has **no** `Co-Authored-By` or other AI attribution line. Use `git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "<message>"`. Do not push.

---

### Task 1: B-1, read a definition's unbound calls by file id, one range read per file

**Files:** Modify `internal/registry/depcalls.go:24-76`. Create `internal/registry/depcalls_test.go`.

- [ ] **Step 1: Write the failing test** (`internal/registry/depcalls_test.go`; `explain` is in `resolve_plan_test.go` and `newTestRegistry` is in `registry_test.go`)

```go
package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// seedUnboundCalls is svc/pay.go with charge (lines 5-9, two unbound calls),
// refund (12-15, one) and a call outside both at line 20.
func seedUnboundCalls(t *testing.T) (*Registry, int64) {
	t.Helper()
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "svc/pay.go", Language: "go", ContentHash: "p1", ParseStatus: "ok"}
	fid, err := w.AddFile(ctx, &f)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		name       string
		start, end int
	}{{"charge", 5, 9}, {"refund", 12, 15}} {
		s := model.Symbol{FileID: fid, Kind: model.KindFunction, Name: d.name, FQN: "svc." + d.name,
			Range:      model.Range{Start: model.Position{Line: d.start}, End: model.Position{Line: d.end}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		if _, err := w.AddSymbol(ctx, &s); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Flush(ctx)
	_ = w.Close()
	if err := r.ReplaceFileReferences(ctx, run.ID, fid, []Reference{
		{Name: "New", Kind: "reference.call", Receiver: "stripe", ReceiverKind: "name", Line: 6, Col: 6},
		{Name: "Capture", Kind: "reference.call", Receiver: "stripe.Charge", ReceiverKind: "type", Line: 8, Col: 1},
		{Name: "Refund", Kind: "reference.call", Receiver: "stripe", ReceiverKind: "name", Line: 13, Col: 2},
		{Name: "Println", Kind: "reference.call", Receiver: "fmt", ReceiverKind: "name", Line: 20, Col: 1},
	}, []Import{{Path: "example.com/stripe", Line: 3}}); err != nil {
		t.Fatal(err)
	}
	return r, run.ID
}

func callNames(cs []UnboundCall) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

// TestUnboundCallsInDefinitionsReadsEachDefinitionOfAFile: one call for several
// definitions of one file, each bounded by its own end line and limit.
func TestUnboundCallsInDefinitionsReadsEachDefinitionOfAFile(t *testing.T) {
	r, runID := seedUnboundCalls(t)
	calls, truncated, err := r.UnboundCallsInDefinitions(context.Background(), runID, "svc/pay.go", []int{5, 12, 0}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := callNames(calls[5]); got != "New" || !truncated[5] {
		t.Errorf("charge, limit 1: got %q truncated=%v, want New truncated=true", got, truncated[5])
	}
	if got := callNames(calls[12]); got != "Refund" || truncated[12] {
		t.Errorf("refund: got %q truncated=%v, want Refund truncated=false", got, truncated[12])
	}
	if got := callNames(calls[0]); got != "New" || !truncated[0] {
		t.Errorf("line 0 reads the whole file: got %q truncated=%v", got, truncated[0])
	}
	one, _, err := r.UnboundCallsInDefinition(context.Background(), runID, "svc/pay.go", 5, 10)
	if err != nil || callNames(one) != "New,Capture" {
		t.Errorf("the single-definition form: got %q, %v", callNames(one), err)
	}
}

// TestUnboundCallReadsStartFromTheFile: audit B-1. Joined from the symbol side,
// the end-line read planned as idx_symbols_name (index_run_id=?) and walked
// every symbol of the run: 0.38 s a call on pulse, once per pack item.
func TestUnboundCallReadsStartFromTheFile(t *testing.T) {
	ends := explain(t, definitionEndsSQL, 1, "svc/pay.go", 1)
	if !strings.Contains(ends, "idx_symbols_file (file_id=?)") || strings.Contains(ends, "idx_symbols_name") {
		t.Errorf("the definition range is not read by file id:\n%s", ends)
	}
	calls := explain(t, unboundCallsSQL, 1, "svc/pay.go", 1, 5, 9, 201)
	if !strings.Contains(calls, "idx_refs_file_line (file_id=? AND start_line>? AND start_line<?)") {
		t.Errorf("the calls are not read by file id and line:\n%s", calls)
	}
	for _, plan := range []string{ends, calls} {
		if !strings.Contains(plan, "sqlite_autoindex_files_1 (index_run_id=? AND path=?)") {
			t.Errorf("the read does not start from the file:\n%s", plan)
		}
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/registry/ -run 'TestUnboundCall' -count=1`. Expected: build failure `undefined: definitionEndsSQL`, `undefined: unboundCallsSQL`, `r.UnboundCallsInDefinitions undefined`.

- [ ] **Step 3: Implement.** Replace `depcalls.go:24-76` (from the `UnboundCallsInDefinition` comment to the end of that function) with:

```go
// definitionEndsSQL is the furthest end line of the definitions starting on
// each line of one file. It starts from the file (UNIQUE (index_run_id, path))
// and reads that file's symbols by file id. Joined from the symbol side, the
// planner chose idx_symbols_name (index_run_id=?) and walked every symbol of
// the run: 0.38 s a read on a 396,616-symbol index, once per cited definition.
const definitionEndsSQL = `
	SELECT s.start_line, max(s.end_line)
	  FROM files f
	  CROSS JOIN symbols s INDEXED BY idx_symbols_file ON s.file_id = f.id
	 WHERE f.index_run_id = ? AND f.path = ? AND s.index_run_id = ?
	 GROUP BY s.start_line`

// unboundCallsSQL is the unbound calls of one file between two lines.
const unboundCallsSQL = `
	SELECT f.path, f.language, r.start_line, r.name, r.receiver, r.receiver_kind
	  FROM files f
	  CROSS JOIN symbol_references r INDEXED BY idx_refs_file_line ON r.file_id = f.id
	 WHERE f.index_run_id = ? AND f.path = ? AND r.index_run_id = ?
	   AND r.start_line BETWEEN ? AND ?
	   AND r.kind LIKE 'reference.call%'
	   AND r.resolution <> 'resolved'
	 ORDER BY r.start_line, r.start_col, r.id
	 LIMIT ?`

// UnboundCallsInDefinition returns the unbound calls inside the definition
// that starts at line of the file at path: from that line to the furthest end
// line of the definitions starting there. A line of 0 reads the whole file.
// The order is line, column and reference id; at most limit rows, and
// truncated is true when more existed.
func (r *Registry) UnboundCallsInDefinition(ctx context.Context, runID int64, path string, line, limit int) (
	calls []UnboundCall, truncated bool, err error,
) {
	byLine, trunc, err := r.UnboundCallsInDefinitions(ctx, runID, path, []int{line}, limit)
	if err != nil {
		return nil, false, err
	}
	return byLine[line], trunc[line], nil
}

// UnboundCallsInDefinitions is UnboundCallsInDefinition for several
// definitions of one file: one read for their end lines, then one indexed
// range read each. Keyed by start line; at most limit calls per definition.
func (r *Registry) UnboundCallsInDefinitions(ctx context.Context, runID int64, path string, lines []int, limit int) (
	calls map[int][]UnboundCall, truncated map[int]bool, err error,
) {
	if limit <= 0 {
		limit = 1000
	}
	calls, truncated = map[int][]UnboundCall{}, map[int]bool{}
	spans := map[int]int{} // start line -> end line
	for _, l := range lines {
		if l <= 0 {
			spans[0] = 1 << 30
		} else {
			spans[l] = l
		}
	}
	if len(spans) > 1 || spans[0] == 0 {
		rows, err := r.db.QueryContext(ctx, definitionEndsSQL, runID, path, runID)
		if err != nil {
			return nil, nil, fmt.Errorf("registry: unbound calls: definition range: %w", err)
		}
		for rows.Next() {
			var start, end int
			if err := rows.Scan(&start, &end); err != nil {
				_ = rows.Close()
				return nil, nil, fmt.Errorf("registry: unbound calls: definition range: scan: %w", err)
			}
			if cur, ok := spans[start]; ok && start > 0 && end > cur {
				spans[start] = end
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, nil, fmt.Errorf("registry: unbound calls: definition range: %w", err)
		}
		_ = rows.Close()
	}
	for start, end := range spans {
		found, err := r.unboundCallsBetween(ctx, runID, path, start, end, limit+1)
		if err != nil {
			return nil, nil, err
		}
		if len(found) > limit {
			found, truncated[start] = found[:limit], true
		}
		calls[start] = found
	}
	return calls, truncated, nil
}

func (r *Registry) unboundCallsBetween(ctx context.Context, runID int64, path string, from, to, limit int) ([]UnboundCall, error) {
	rows, err := r.db.QueryContext(ctx, unboundCallsSQL, runID, path, runID, from, to, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: unbound calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []UnboundCall
	for rows.Next() {
		var c UnboundCall
		if err := rows.Scan(&c.File, &c.Language, &c.Line, &c.Name, &c.Receiver, &c.ReceiverKind); err != nil {
			return nil, fmt.Errorf("registry: unbound calls: scan: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: unbound calls: %w", err)
	}
	return out, nil
}
```

The `spans[0] == 0` test reads "a line > 0 was asked for". `spans[0]` is `1<<30` when line 0 was asked for, and the key is absent (zero value) otherwise, so the end-line read is skipped only for a request that is line 0 alone.

- [ ] **Step 4: Run.** `go test ./internal/registry/ -run 'TestUnboundCall' -count=1`, then `go test ./internal/registry/ ./internal/mcp/ -count=1`. Expected: `ok` for both packages. `TestContextAttachesDependencySignatures` must still pass.

- [ ] **Step 5: Commit.** `gofmt -l internal/registry` prints nothing. `git add internal/registry/depcalls.go internal/registry/depcalls_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "registry: read a definition's unbound calls by file id, one range read per file"`

---

### Task 2: B-1, dependency signatures get their own 2 s budget

**Files:** Modify `internal/mcp/dependency.go:130-192` and `internal/mcp/dependency_test.go`.

- [ ] **Step 1: Write the failing test.** Append it to `dependency_test.go` and add `"time"` and `devctx "github.com/satyendrakumarsingh/graphlume/internal/context"` to the imports.

```go
// TestDependencySignaturesStayOutOfAShortDeadline: audit B-1. The step had no
// budget of its own, used up the call's 60 s, and the coverage read after it
// failed. With under 5 s left it is skipped, and the answer says so.
func TestDependencySignaturesStayOutOfAShortDeadline(t *testing.T) {
	root, _ := depsRepo(t)
	fs := newFullServer(t, seedStripeCaller, withRepoRoot(root))
	runID, _, err := fs.srv.currentRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	items := []devctx.Item{{Path: "svc/pay.go", Line: 5}, {Path: "svc/pay.go", Line: 5}}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp := &Response{}
	fs.srv.attachDependencySignatures(ctx, runID, items, resp)
	if len(resp.Items) != 0 {
		t.Errorf("signatures were read with under 5s left: %+v", resp.Items)
	}
	if !strings.Contains(strings.Join(resp.Notes, "\n"), "Dependency signatures were not attached: less than 5s of this call was left") {
		t.Errorf("the skip is not said: %q", resp.Notes)
	}

	resp = &Response{}
	fs.srv.attachDependencySignatures(context.Background(), runID, items, resp)
	if len(resp.Items) != 2 {
		t.Fatalf("with time to spare: want New and Charge.Capture once each, got %+v", resp.Items)
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/mcp/ -run TestDependencySignaturesStayOutOfAShortDeadline -count=1`. Expected: FAIL with `signatures were read with under 5s left` and `the skip is not said`.

- [ ] **Step 3: Implement.** Add `"errors"` and `"time"` to the imports of `dependency.go`. Replace lines 134-192 (the comment above `attachDependencySignatures` through the end of the function) with:

```go
// depSignatureBudget bounds the dependency-signature step of a context pack,
// and depSignatureMinLeft is the least time the call must have left for the
// step to run. On pulse the step took the whole 60 s tool deadline, and the
// coverage read after it failed (audit B-1). Signatures are an extra; the
// pack and its coverage verdict are the answer.
const (
	depSignatureBudget  = 2 * time.Second
	depSignatureMinLeft = 5 * time.Second
)

// attachDependencySignatures adds, after the pack's own items, the signatures
// of the dependency symbols the cited definitions call, read from deps.db.
// What it cannot attach it says in a note; a failure to read is a note, not
// a failed pack. One read per file, whatever the number of items in it.
func (s *Server) attachDependencySignatures(ctx stdctx.Context, runID int64, items []devctx.Item, resp *Response) {
	svc := s.dependencyService()
	if svc == nil || len(items) == 0 {
		return
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < depSignatureMinLeft {
		resp.Notes = append(resp.Notes, fmt.Sprintf("Dependency signatures were not attached: less than %s of this call "+
			"was left, and the rest of the answer needs it.", depSignatureMinLeft))
		return
	}
	ctx, cancel := stdctx.WithTimeout(ctx, depSignatureBudget)
	defer cancel()

	var order []string
	lines := map[string][]int{}
	for _, it := range items {
		if deps.EcosystemOfLanguage(languageOfPath(it.Path)) == "" || security.IsSecretBearingPath(it.Path) {
			continue
		}
		if _, ok := lines[it.Path]; !ok {
			order = append(order, it.Path)
		}
		lines[it.Path] = append(lines[it.Path], it.Line)
	}
	var calls []deps.Call
	for _, path := range order {
		byLine, _, err := s.deps.Registry.UnboundCallsInDefinitions(ctx, runID, path, lines[path], 200)
		if err != nil {
			resp.Notes = append(resp.Notes, depSignatureFailure(err))
			return
		}
		var binds []deps.ImportBinding
		read := false
		seen := map[int]bool{}
		for _, line := range lines[path] {
			if seen[line] || len(byLine[line]) == 0 {
				continue
			}
			seen[line] = true
			if !read {
				rows, err := s.deps.Registry.ImportsOfFile(ctx, runID, path)
				if err != nil {
					resp.Notes = append(resp.Notes, depSignatureFailure(err))
					return
				}
				binds, read = importBindings(rows), true
			}
			for _, c := range byLine[line] {
				calls = append(calls, deps.Call{Language: c.Language, File: c.File, Line: c.Line, Name: c.Name,
					Receiver: c.Receiver, ReceiverKind: c.ReceiverKind, Imports: binds})
			}
		}
	}
	if len(calls) == 0 {
		return
	}
	sigs, notes, err := svc.Signatures(ctx, calls, maxCitedSignatures)
	if err != nil {
		resp.Notes = append(resp.Notes, depSignatureFailure(err))
		return
	}
	for _, sig := range sigs {
		it := dependencyItem(sig.Package, sig.Version, sig.Symbol, "full")
		it.Kind = "dependency_" + it.Kind
		it.Why = fmt.Sprintf("called at %s; declared in %s %s, read from the pinned source",
			strings.Join(sig.Sites, ", "), sig.Package, sig.Version)
		resp.Items = append(resp.Items, it)
	}
	if len(sigs) > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d dependency signature(s) for calls the cited code makes are attached after the pack's items, "+
			"at high confidence: read from the pinned version, not proof that a call binds to them.", len(sigs)))
	}
	resp.Notes = append(resp.Notes, notes...)
}

// depSignatureFailure is the note for a read that failed: running out of the
// step's budget is said as that, not as a raw "context deadline exceeded".
func depSignatureFailure(err error) string {
	if errors.Is(err, stdctx.DeadlineExceeded) {
		return fmt.Sprintf("Dependency signatures were not attached: reading them took longer than %s.", depSignatureBudget)
	}
	return "Dependency signatures are unresolved: " + err.Error()
}
```

- [ ] **Step 4: Run.** `go test ./internal/mcp/ -run 'TestDependencySignaturesStayOutOfAShortDeadline|TestContextAttachesDependencySignatures|TestDependencyTool' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit.** `git add internal/mcp/dependency.go internal/mcp/dependency_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "context: dependency signatures get their own 2s budget and stay out of a short deadline"`

---

### Task 3: B-1, a coverage read that failed is "not measured", never "no references"

**Files:** Modify `internal/mcp/signal.go` and `internal/mcp/signal_test.go`.

- [ ] **Step 1: Write the failing test.** Append it to `signal_test.go` and add `"context"`, `"strings"`, `"time"` and `"github.com/satyendrakumarsingh/graphlume/internal/capability"` to its imports where they are missing.

```go
// TestCoverageThatCouldNotBeReadIsNotReportedAsNoReferences: audit B-1. The
// coverage read ran out of time on an index of 2,006,336 references, and the
// answer opened "UNKNOWN — this index recorded no references at all".
func TestCoverageThatCouldNotBeReadIsNotReportedAsNoReferences(t *testing.T) {
	fs := newFullServer(t, seedStripeCaller)
	runID, _, err := fs.srv.currentRun(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	rel := fs.srv.coverageFor(ctx, runID, "", "", capability.TargetBinding{}, aboutContext).reliability("context assembly")
	if strings.Contains(rel.Lead, "recorded no references") {
		t.Fatalf("a failed read is reported as an empty index: %q", rel.Lead)
	}
	if rel.Level != ReliabilityIncomplete || !strings.Contains(rel.Lead, "coverage was not measured (timed out)") {
		t.Errorf("want INCOMPLETE, coverage was not measured (timed out); got %s %q", rel.Level, rel.Lead)
	}
	if len(rel.Reasons) == 0 || !strings.HasPrefix(rel.Reasons[0], "INCOMPLETE — resolution coverage was not measured (timed out)") {
		t.Errorf("the caveat does not say it: %q", rel.Reasons)
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/mcp/ -run TestCoverageThatCouldNotBeReadIsNotReportedAsNoReferences -count=1`. Expected: FAIL with `a failed read is reported as an empty index: "this index recorded no references at all; nothing about ... can be concluded."`.

- [ ] **Step 3: Implement** in `signal.go`. Add `"errors"` to the imports.

(a) In `type coverage struct`, after `Known bool` (line 202), add:

```go
	// Unmeasured is non-empty when the resolution figures could not be read
	// (the call ran out of time, or the read failed), and holds why. It is not
	// "no references": zero stats from a failed read are a missing figure.
	Unmeasured string
```

(b) In `coverageFor`, replace lines 249-253 (`run, err := …` through `return c`) with:

```go
	run, err := s.capDeps.ResolutionStats(ctx, runID)
	if err != nil {
		// Not zero stats: zero reads as "this index recorded no references
		// at all", which on pulse was said of 2,006,336 references.
		c.Unmeasured = unmeasuredReason(err)
		return c
	}
```

and after `coverageFor` add:

```go
// unmeasuredReason is the parenthesis after "coverage was not measured".
func unmeasuredReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timed out"
	}
	return "the read failed: " + err.Error()
}
```

(c) In `level()` (line 326), make the first case:

```go
	case c.Unmeasured != "":
		return ReliabilityIncomplete
```

(d) In `lead()`, at the top of `case ReliabilityIncomplete:` (before `var parts []string` is used), add:

```go
		if c.Unmeasured != "" {
			return fmt.Sprintf("coverage was not measured (%s), so how much of the call graph this answer could see is not known.", c.Unmeasured)
		}
```

(e) In `caveat()`, at the top of `case ReliabilityIncomplete, ReliabilityUnverified:` after `var out []string`, add:

```go
		if c.Unmeasured != "" {
			out = append(out, "INCOMPLETE — resolution coverage was not measured ("+c.Unmeasured+"). The rows are what "+
				"the index holds; whether they are all of it is not known. Call again to measure it.")
		}
```

- [ ] **Step 4: Run.** `go test ./internal/mcp/ -count=1`. Expected: `ok`. If a test fails because it relied on a failed stats read reading as UNKNOWN, update that test's expectation to INCOMPLETE "not measured". Do not change the new behaviour.

- [ ] **Step 5: Commit.** `git add internal/mcp/signal.go internal/mcp/signal_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "mcp: a coverage read that timed out says not measured, never no references"`

---

### Task 4: C-1, a long note never costs a paged answer every row

**Files:** Modify `internal/mcp/framing.go` (357-375, 624-715) and `internal/mcp/framing_test.go`.

- [ ] **Step 1: Write the failing tests.** Append them to `framing_test.go` and add `"fmt"`/`"strings"` to the imports if they are missing.

```go
// TestALongNoteNeverCostsAPagedAnswerEveryRow: audit C-1. A 30 KB run command
// outgrew the 24 KB answer, every row was dropped, and the agent was told
// "showing rows 0 of 535 test(s) (offset 0). Pass a smaller offset".
func TestALongNoteNeverCostsAPagedAnswerEveryRow(t *testing.T) {
	items := make([]Item, 100)
	for i := range items {
		items[i] = Item{Kind: "test", Name: fmt.Sprintf("TestCase%03d", i), Path: "store/store_test.go",
			Confidence: "high", Why: "calls it directly; found by graph"}
	}
	r := &Response{Summary: "Save (store/store.go:3): 100 test(s), 100 proven by a call edge."}
	r.Notes = []string{"Run: go test ./store -run '^(" + strings.Repeat("TestCaseWithALongName|", 1500) + ")$'"}
	paginate(r, &Page{Limit: 50, noun: "test(s)", max: DefaultMaxPageItems}, items)
	r.Bound(DefaultLimits())
	if len(r.Items) == 0 {
		t.Fatalf("every row was dropped for one note; truncated: %s", r.TruncatedReason)
	}
	if strings.Contains(r.TruncatedReason, "smaller offset") {
		t.Errorf("offset 0 is told to pass a smaller offset: %s", r.TruncatedReason)
	}
	if got, limit := len(r.RenderText()), DefaultLimits().MaxTotalBytes; got > limit {
		t.Errorf("rendered %d bytes, over the %d limit", got, limit)
	}
}

func TestAnEmptyFirstPageIsNotToldToPassASmallerOffset(t *testing.T) {
	got := pageSentence(&Page{Offset: 0, Total: 535, noun: "test(s)", max: 200})
	if strings.Contains(got, "smaller offset") || !strings.Contains(got, "Pass a smaller limit") {
		t.Errorf("offset 0 of 535: %q", got)
	}
	if got := pageSentence(&Page{Offset: 600, Total: 535, noun: "test(s)", max: 200}); !strings.Contains(got, "Pass a smaller offset") {
		t.Errorf("offset past the end: %q", got)
	}
}
```

- [ ] **Step 2: Run them.** `go test ./internal/mcp/ -run 'TestALongNoteNeverCostsAPagedAnswerEveryRow|TestAnEmptyFirstPageIsNotToldToPassASmallerOffset' -count=1`. Expected: FAIL with `every row was dropped for one note` and `offset 0 of 535: "showing rows 0 of 535 test(s) (offset 0). Pass a smaller offset"`.

- [ ] **Step 3: Implement** in `framing.go`.

(a) In `pageSentence`, replace the `if p.Returned == 0 { … }` block (lines 362-365) with:

```go
	if p.Returned == 0 {
		if p.Offset < p.Total {
			// The rows exist; what was said around them took the room.
			return fmt.Sprintf("%s0 of %d %s fit in this answer from offset %d: its notes took the size limit. "+
				"Pass a smaller limit, or narrow the question", pageReasonPrefix, p.Total, noun, p.Offset)
		}
		return fmt.Sprintf("%s0 of %d %s (offset %d). Pass a smaller offset",
			pageReasonPrefix, p.Total, noun, p.Offset)
	}
```

(b) In `Bound`, right after `if l.MaxTotalBytes <= 0 && r.maxBytes <= 0 { return }` (line 698-700), insert:

```go
	// A note must not cost the answer every row. When the notes alone fill
	// the limit, the long ones are shortened first: the rows are the answer.
	if len(r.Items) > 0 && r.frameLen() >= r.byteBudget(l) {
		r.shortenNotes(maxNoteBytesUnderPressure)
	}
```

(c) After `byteBudget`, add:

```go
// maxNoteBytesUnderPressure is the longest a note stays when the notes alone
// would fill the answer.
const maxNoteBytesUnderPressure = 600

const shortenedNoteSuffix = " (shortened to leave room for the rows)"

// shortenNotes clips every note longer than max, saying that it did.
func (r *Response) shortenNotes(max int) {
	for i, n := range r.Notes {
		if len(n) > max {
			r.Notes[i] = clip(n, max-len(shortenedNoteSuffix)) + shortenedNoteSuffix
		}
	}
}
```

- [ ] **Step 4: Run.** `go test ./internal/mcp/ -count=1`. Expected: `ok` (this includes `TestRenderedLengthNeverExceedsTheCap` and `TestBoundKeepsWhatItCanFit`).

- [ ] **Step 5: Commit.** `git add internal/mcp/framing.go internal/mcp/framing_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "mcp: a long note is shortened before a page loses every row; offset 0 is never told to pass a smaller offset"`

---

### Task 5: C-1, `tests` carries the whole plan as a field and short run commands as notes

**Files:** Modify `internal/mcp/framing.go` (Response, 69-251), `internal/mcp/capabilities.go` (1033, 1050-1060) and `internal/mcp/tests_plan_test.go`.

- [ ] **Step 1: Write the failing test.** Append it to `tests_plan_test.go` and add `"fmt"` to its imports.

```go
// seedManyTestedSave is Save with n tests calling it, each with a long name,
// so the command that names them all is far larger than one answer.
func seedManyTestedSave(n int) func(context.Context, *registry.Registry, int64) {
	return func(ctx context.Context, reg *registry.Registry, runID int64) {
		w, err := reg.NewWriter(ctx, runID)
		if err != nil {
			panic(err)
		}
		src := model.File{Path: "store/store.go", Language: "go", ContentHash: "s1", ParseStatus: "ok"}
		srcID, _ := w.AddFile(ctx, &src)
		tst := model.File{Path: "store/store_test.go", Language: "go", ContentHash: "s2", ParseStatus: "ok"}
		tstID, _ := w.AddFile(ctx, &tst)
		save := model.Symbol{FileID: srcID, Kind: model.KindFunction, Name: "Save", FQN: "store.Save", Exported: true,
			Range:      model.Range{Start: model.Position{Line: 3}, End: model.Position{Line: 5}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
		saveID, _ := w.AddSymbol(ctx, &save)
		ids := make([]int64, n)
		for i := range n {
			name := fmt.Sprintf("TestSaveWritesTheRecordWhenTheCallerAsksForItInCase%03d", i)
			s := model.Symbol{FileID: tstID, Kind: model.KindFunction, Name: name, FQN: "store." + name, Exported: true,
				Range:      model.Range{Start: model.Position{Line: 10 + 5*i}, End: model.Position{Line: 13 + 5*i}},
				Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}
			ids[i], _ = w.AddSymbol(ctx, &s)
		}
		_ = w.Flush(ctx)
		_ = w.Close()
		edges := make([]model.Edge, 0, n)
		for i, id := range ids {
			edges = append(edges, model.Edge{SrcID: id, DstID: saveID, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh,
				Evidence: model.Evidence{FilePath: tst.Path, Range: model.Range{Start: model.Position{Line: 11 + 5*i}},
					Source: model.SourceSourceCode, Detail: "same package"}})
		}
		_, _ = reg.AddResolvedEdges(ctx, runID, edges)
	}
}

// TestTestsKeepsItsRowsWhenTheRunCommandIsLong: audit C-1 (require_roles on
// pulse: 535 tests, 0 rows).
func TestTestsKeepsItsRowsWhenTheRunCommandIsLong(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := newGraphTestServerAt(t, root, seedManyTestedSave(500))
	text, res := answer(t, sess, "tests", map[string]any{"symbol": "Save"})
	if res.IsError {
		t.Fatal(text)
	}
	r := wireResponse(t, res)
	if r.Page == nil || r.Page.Total != 500 || r.Page.Returned == 0 || strings.Contains(text, "smaller offset") {
		t.Fatalf("want a first page of 500 tests, got %+v:\n%s", r.Page, firstLines(text, 12))
	}
	if r.TestPlan == nil || len(r.TestPlan.Commands) != 1 || len(r.TestPlan.Commands[0].Tests) != 500 {
		t.Fatalf("test_plan does not carry the whole command: %+v", r.TestPlan)
	}
	for _, n := range r.Notes {
		if strings.HasPrefix(n, "Run: ") && (len(n) > 1024 || !strings.Contains(n, "test_plan.commands[0]")) {
			t.Errorf("run note of %d bytes does not point at test_plan: %.200s", len(n), n)
		}
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/mcp/ -run 'TestTestsKeepsItsRowsWhenTheRunCommandIsLong|TestTestsToolNamesTheRunCommand' -count=1`. Expected: build failure `r.TestPlan undefined (type Response has no field or method TestPlan)`. (With Task 4 in place, the rows assertion alone would already pass. The field and the short note are what is missing.)

- [ ] **Step 3: Implement.**

(a) `framing.go`: import `"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"`, and add this field to `Response` right after `Omitted` (line 135):

```go
	// TestPlan is the whole run plan of a tests answer: every command with
	// every test it selects. Like RenamePlan it is not trimmed, and the notes
	// carry it shortened. A command naming 535 tests outgrew the answer and
	// took every row with it (audit C-1).
	TestPlan *tests.TestPlan `json:"test_plan,omitempty"`
```

(b) `capabilities.go:1033`: replace the `runNotes` line with:

```go
	plan := tests.MinimalCommands(runnable, tests.RootWorkspace(s.deps.Config.RepoRoot))
	resp.TestPlan = &plan
	resp.Notes = append(resp.Notes, runNotes(plan)...)
```

(c) `capabilities.go:1046-1060`: replace `runNotes` and its comment with:

```go
// maxRunCommandBytes is the longest run command a note carries whole. A
// command naming each test grows with the tests; longer ones are shortened in
// the note and carried whole in Response.TestPlan.
const maxRunCommandBytes = 400

// maxUnplannedNotes is how many "run by hand" notes an answer carries.
const maxUnplannedNotes = 10

// runNotes are the commands that run the tests listed, strongest signal
// first. Each says which signal found its tests and at what confidence, so a
// command over tests matched by filename is not mistaken for one over proven
// callers.
func runNotes(plan tests.TestPlan) []string {
	var out []string
	for i, c := range plan.Commands {
		line := c.CommandLine()
		if len(line) > maxRunCommandBytes {
			line = fmt.Sprintf("%s (shortened from %d bytes: the whole command is test_plan.commands[%d] in the "+
				"structured answer, and the rows name every test)", clip(line, maxRunCommandBytes), len(line), i)
		}
		out = append(out, fmt.Sprintf("Run: %s (%d test(s), found by %s, confidence %s)",
			line, len(c.Tests), c.Signal, c.Confidence))
	}
	for i, u := range plan.Unplanned {
		if i == maxUnplannedNotes {
			out = append(out, fmt.Sprintf("%d more test(s) have no command and are run by hand; test_plan.unplanned lists them.",
				len(plan.Unplanned)-maxUnplannedNotes))
			break
		}
		out = append(out, fmt.Sprintf("Run %s (%s) by hand: %s.", u.Test, u.File, u.Reason))
	}
	return out
}
```

- [ ] **Step 4: Run.** `go test ./internal/mcp/ -count=1`. Expected: `ok`. `TestTestsToolNamesTheRunCommand` keeps its exact short command.

- [ ] **Step 5: Commit.** `git add internal/mcp/framing.go internal/mcp/capabilities.go internal/mcp/tests_plan_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "tests: the whole run plan is a field; a long command is shortened in its note"`

---

### Task 6: C-1, `tests --json` states the same total as the tool

The CLI's 603 is `len(tests)`, which counts helpers in test files. The tool's 535 counts runnable tests only (`splitRunnable`, `capabilities.go:1269`). The JSON gains the same split, and the plan is built from the same runnable set.

**Files:** Modify `internal/cli/structure.go:753-758` and `internal/cli/agentline_test.go`.

- [ ] **Step 1: Write the failing test.** Append it to `agentline_test.go` and add `"encoding/json"` to its imports.

```go
// TestTheTestsJSONCountsWhatTheToolCounts: audit C-1. tests --json said 603
// where the tool said 535: the JSON counted helpers in test files.
func TestTheTestsJSONCountsWhatTheToolCounts(t *testing.T) {
	root := indexedFiles(t, map[string]string{
		"store.py": "def save():\n    return 1\n",
		"tests/test_store.py": "from store import save\n\n\ndef _make():\n    return save()\n\n\n" +
			"def test_save_writes():\n    assert _make() == 1\n",
	})
	raw, err := run(t, root, "--json", "tests", "save")
	if err != nil {
		t.Fatalf("tests --json: %v\n%s", err, raw)
	}
	var got struct {
		Tests    []json.RawMessage `json:"tests"`
		Runnable int               `json:"runnable"`
		Helpers  int               `json:"helpers"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
	if len(got.Tests) != 2 {
		t.Fatalf("fixture: want test_save_writes and the helper _make, got %d rows:\n%s", len(got.Tests), raw)
	}
	if got.Runnable != 1 || got.Helpers != 1 {
		t.Errorf("runnable=%d helpers=%d, want 1 and 1", got.Runnable, got.Helpers)
	}
	tool, err := run(t, root, "tool", "call", "tests", "symbol=save")
	if err != nil || !strings.Contains(tool, ": 1 test(s)") {
		t.Errorf("the tool does not count 1 test: %v\n%s", err, tool)
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/cli/ -run TestTheTestsJSONCountsWhatTheToolCounts -count=1`. Expected: FAIL with `runnable=0 helpers=0, want 1 and 1`. If it fails with `fixture:` instead, the Python import did not bind. Run `graphlume callers save` in the temp project to see why before you change the fixture.

- [ ] **Step 3: Implement.** In `structure.go`, replace lines 753-758 with:

```go
			runnable, helpers := splitRunnableCLI(rep.Tests)
			plan := tests.MinimalCommands(runnable, tests.RootWorkspace(g.Config().RepoRoot))
			if g.JSON {
				// runnable is the total the tests tool states; tests also lists
				// the helpers in test files, which a runner does not run.
				return emitJSON(cmd.OutOrStdout(), struct {
					tests.TestReport
					Runnable int            `json:"runnable"`
					Helpers  int            `json:"helpers"`
					Plan     tests.TestPlan `json:"plan"`
				}{rep, len(runnable), len(helpers), plan})
			}
```

and change line 784 from `runnable, helpers := splitRunnableCLI(rep.Tests)` to nothing (delete the line; the variables now exist above).

- [ ] **Step 4: Run.** `go test ./internal/cli/ -run 'TestTheTestsJSON|Tests' -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit.** `git add internal/cli/structure.go internal/cli/agentline_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "cli: tests --json states runnable and helpers, the totals the tool states"`

---

### Task 7: W-1, the CLI's first line counts the rows the CLI prints

**Files:** Modify `internal/cli/agentserver.go` (27-55, 96-104), `internal/cli/agentline.go:32-60` and `internal/cli/agentline_test.go`.

- [ ] **Step 1: Write the failing test.** Append it to `agentline_test.go` and add `"fmt"`.

```go
// TestTheCallersCommandCountsTheRowsItPrints: audit W-1. On pulse the first
// line said "rows 1-87 of 2385 are shown" above a table of 100 rows: the tool
// behind the line was held to the agent's 24 KB, and the table is not.
func TestTheCallersCommandCountsTheRowsItPrints(t *testing.T) {
	var b strings.Builder
	b.WriteString("function target() {\n  return 1\n}\n")
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&b, "function %sCaller%03d() {\n  return target()\n}\n", strings.Repeat("Wide", 30), i)
	}
	dir := "lib/a_rather_long_directory_name_for_paging/another_long_directory_name/and_one_more"
	root := indexedFiles(t, map[string]string{dir + "/callers.js": b.String()})

	tool, err := run(t, root, "tool", "call", "callers", "name=target", "limit=100")
	if err != nil || strings.Contains(tool, "rows 1-100 of 150") {
		t.Fatalf("fixture: the agent tool must be cut below 100 rows by its byte limit: %v\n%s", err, firstLinesCLI(tool, 3))
	}
	out, err := run(t, root, "callers", "target")
	if err != nil {
		t.Fatalf("callers: %v\n%s", err, out)
	}
	if !strings.Contains(out, "\n100 caller(s).\n") {
		t.Fatalf("fixture: the table must hold 100 rows:\n%s", out)
	}
	if first := strings.SplitN(out, "\n", 2)[0]; !strings.Contains(first, "rows 1-100 of 150 are shown") {
		t.Errorf("the first line does not count the table under it: %q", first)
	}
}

func firstLinesCLI(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	return strings.Join(lines[:min(n, len(lines))], "\n")
}
```

- [ ] **Step 2: Run it.** `go test ./internal/cli/ -run TestTheCallersCommandCountsTheRowsItPrints -count=1`. Expected: FAIL with `the first line does not count the table under it: "INCOMPLETE — rows 1-N of 150 are shown …"` where N < 100.

- [ ] **Step 3: Implement.**

(a) `agentserver.go`: add this field to `agentServerOptions`, after `SessionMode` (line 54):

```go
	// Limits overrides the tool limits; the zero value keeps the defaults.
	// Only the line a CLI command prints above its own table sets it.
	Limits devmcp.Limits
```

and in `openAgentServer`, add `Limits: opts.Limits,` to the `devmcp.Deps{…}` literal (lines 96-104). `devmcp.New` keeps `DefaultLimits()` when `Limits.MaxItems == 0` (`internal/mcp/server.go:312-315`).

(b) `agentline.go`: import `devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"`. Change the first line of `askAgentTool` to:

```go
	srv, closeServer, err := openAgentServer(ctx, g, agentServerOptions{Profile: config.MCPFull, Limits: agentLineLimits()})
```

and add after `askAgentTool`:

```go
// agentLineLimits are the tool limits for the line a command prints above its
// own table. The table has no byte limit, so the line must not have one
// either: held to the agent's 24 KB, it said "rows 1-87 of 2385 are shown"
// above 100 rows. Row counts and the page cap are unchanged.
func agentLineLimits() devmcp.Limits {
	l := devmcp.DefaultLimits()
	l.MaxTotalBytes = 0
	return l
}
```

- [ ] **Step 4: Run.** `go test ./internal/cli/ -run 'TestTheCallersCommand|TestTheImplementationsCommand|TestTheTestsJSON' -count=1`, then `go test ./internal/cli/ -count=1`. Expected: `ok`.

- [ ] **Step 5: Commit.** `git add internal/cli/agentserver.go internal/cli/agentline.go internal/cli/agentline_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "cli: the agent line above a table counts the rows the table prints"`

---

### Task 8: W-2, one tool says "first"

`overview` keeps "Call this FIRST" for orientation. `context` says when it comes: before editing.

**Files:** Modify `internal/mcp/tools.go:431-439`, `internal/mcp/descriptions_test.go`, `internal/mcp/server.go:462-463`, `internal/cli/agentsetup.go:44`, `docs/reference/mcp-tools.md:43,99`, `docs/agent-integration.md:139`, `docs/getting-started/agent-integration.md:132` and `llms-full.txt`.

- [ ] **Step 1: Write the failing test.** Append it to `descriptions_test.go` and add `"regexp"`.

```go
// TestOnlyOverviewSaysCallThisFirst: audit W-2. overview said "Call this
// FIRST, before any other GraphLume tool" and context "CALL THIS FIRST when
// you are about to change code"; an agent spends a turn choosing.
func TestOnlyOverviewSaysCallThisFirst(t *testing.T) {
	first := regexp.MustCompile(`(?i)call this first`)
	for name, desc := range toolDescriptions() {
		if name != "overview" && first.MatchString(desc) {
			t.Errorf("%s also claims to be first: %.80q", name, desc)
		}
	}
	if !strings.HasPrefix(toolDescriptions()["context"], "Call this BEFORE EDITING") {
		t.Errorf("context must say when it comes: %.80q", toolDescriptions()["context"])
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/mcp/ -run 'TestOnlyOverviewSaysCallThisFirst|TestOverviewToolIsMarkedAsTheStartingPoint' -count=1`. Expected: FAIL with `context also claims to be first: "CALL THIS FIRST when you are about to change code, …"`.

- [ ] **Step 3: Implement.**

(a) `tools.go:431-432`: replace the opening of the `context` description, `"CALL THIS FIRST when you are about to change code, before exploring the " + "repository by hand. `, with:

```go
		"context": "Call this BEFORE EDITING: when you are about to change code, call it before exploring the " +
			"repository by hand (overview orients you in a repository; this plans a change). " +
```

Leave the rest of the string as it is (from `"Give it the task in plain English …"` on).

(b) `server.go:462-463`: change the comment to `// First in the list because it is the tool an agent should reach for before editing: one call instead of a dozen exploratory ones.`

(c) `agentsetup.go:44`: change the comment to `//   - context's own description opens "Call this BEFORE EDITING".`

(d) `docs/reference/mcp-tools.md`: line 43, last cell → `Call this BEFORE EDITING: when you are about to change code, call it before exploring the repository by hand.`; line 99 → replace the opening `CALL THIS FIRST when you are about to change code, before exploring the repository by hand.` with `Call this BEFORE EDITING: when you are about to change code, call it before exploring the repository by hand (overview orients you in a repository; this plans a change).`

(e) `docs/agent-integration.md:139` and `docs/getting-started/agent-integration.md:132`: the row becomes ``| Call `context` before editing | Its own description opens `Call this BEFORE EDITING`; `overview` is the one that says FIRST, for orientation. One call replaces a dozen exploratory ones. |``

(f) From the repository root run `sh scripts/gen-llms-full.sh`.

- [ ] **Step 4: Run.** `go test ./internal/mcp/ ./internal/cli/ -count=1` (this covers `TestToolReferenceMatchesTheServer` and the `TestAgentGuidance*` tests in `internal/cli/agentsetup_test.go`). Expected: `ok`. Then run `grep -rn "CALL THIS FIRST" internal docs llms-full.txt`. Expected: no output.

- [ ] **Step 5: Commit.** `git add internal/mcp/tools.go internal/mcp/descriptions_test.go internal/mcp/server.go internal/cli/agentsetup.go docs/reference/mcp-tools.md docs/agent-integration.md docs/getting-started/agent-integration.md llms-full.txt && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "mcp: only overview says call this first; context says before editing"`

---

### Task 9: W-11 (backend), callers answers carry both counts

The portal labels `page.total` (call sites) "Callers 27" while the first line says 10 callers. The UI change belongs to the portal plan. This task gives that plan a field to read so it does not have to parse prose.

**Files:** Modify `internal/mcp/framing.go` (Response), `internal/mcp/tools.go:1236-1245` and `internal/mcp/falsealarms_e_test.go`.

- [ ] **Step 1: Write the failing test.** Append it to `falsealarms_e_test.go`.

```go
// TestCallersCarriesCallersAndCallSitesApart: audit W-11. The Callers tab
// showed 27 (call sites) under a line saying 10 callers.
func TestCallersCarriesCallersAndCallSitesApart(t *testing.T) {
	fs := serverFor(t, recursiveWithTwoCallSites)
	_, res := answer(t, fs.sess, "callers", map[string]any{"name": "build_query"})
	r := wireResponse(t, res)
	if r.CallerCounts == nil || r.CallerCounts.Callers != 2 || r.CallerCounts.CallSites != 3 {
		t.Fatalf("want caller_counts {callers: 2, call_sites: 3}, got %+v", r.CallerCounts)
	}
}
```

- [ ] **Step 2: Run it.** `go test ./internal/mcp/ -run TestCallersCarriesCallersAndCallSitesApart -count=1`. Expected: build failure `r.CallerCounts undefined`.

- [ ] **Step 3: Implement.**

(a) `framing.go`: after the `TestPlan` field from Task 5, add:

```go
	// CallerCounts separates the two numbers of a callers answer: the
	// functions that call the target, and the call sites they make between
	// them (Page.Total counts sites). Present on callers answers only.
	CallerCounts *CallerCounts `json:"caller_counts,omitempty"`
```

and after the `Response` struct (line 251):

```go
// CallerCounts is "27 call sites · 10 callers" as numbers.
type CallerCounts struct {
	Callers   int `json:"callers"`
	CallSites int `json:"call_sites"`
}
```

(b) `tools.go:1241-1244`: replace the `if callers, cerr := …` block with:

```go
		if callers, cerr := s.deps.Registry.IncomingSourceCount(ctx, runID, target.ID, filter); cerr == nil {
			resp.CallerCounts = &CallerCounts{Callers: callers, CallSites: page.Total}
			if lookup.Constructions == 0 && callers < page.Total {
				resp.Summary = fmt.Sprintf("%d %s(s) of %s (%s:%d) are recorded, at %d call sites.",
					callers, label, target.Name, target.FilePath, target.StartLine, page.Total)
			}
		}
```

- [ ] **Step 4: Run.** `go test ./internal/mcp/ -count=1`. Expected: `ok` (`TestTheCrossReferenceToFindCallersQuotesNoWrongNumber` still passes).

- [ ] **Step 5: Commit.** `git add internal/mcp/framing.go internal/mcp/tools.go internal/mcp/falsealarms_e_test.go && git commit --author="Satyendra Singh <hi@satyendra.dev>" -m "callers: caller_counts carries callers and call sites apart"`

---

### Task 10: Verify against the audit evidence (manual, needs the pulse workspace)

These checks need `.tmp/graphlume-audit/ws/pulse` (840,207 relationships) and are not unit tests. Record each result in the PR description. Do not commit `.tmp`.

- [ ] **Step 1: Full suite.** `go test ./... -count=1`. Expected: every package `ok`. Then `go vet ./internal/...` and `gofmt -l internal`. Expected: no output from either.

- [ ] **Step 2: Build an arm64 binary** (the Go toolchain is amd64 under Rosetta):

```sh
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
GOARCH=arm64 go build -o .tmp/graphlume-audit/bin/graphlume ./cmd/graphlume
file .tmp/graphlume-audit/bin/graphlume
```

Expected: `Mach-O 64-bit executable arm64`.

- [ ] **Step 3: B-1.** From `.tmp/graphlume-audit/ws/pulse` run:

```sh
mkdir -p ../../out/after-plan-1
time ../../bin/graphlume tool call context "task=add retry to partner callback processing" > ../../out/after-plan-1/context.txt
head -3 ../../out/after-plan-1/context.txt
grep -c "recorded no references at all\|context deadline exceeded" ../../out/after-plan-1/context.txt
```

Acceptance: wall time **under 10 s** (audit: 60,093 ms on 3 of 3 runs; CLI `context` 3,800 ms). The first line does not contain `recorded no references at all`. The grep count is `0`. If dependency signatures were skipped, the note says `took longer than 2s`, not a raw error. Run it three times and record the median.

- [ ] **Step 4: C-1.** From the same directory run:

```sh
../../bin/graphlume tool call tests symbol=require_roles path=backend/python/shared-service/shared_service/api/deps.py > ../../out/after-plan-1/tests.txt
grep -m1 "showing rows" ../../out/after-plan-1/tests.txt
../../bin/graphlume --json tests require_roles --path backend/python/shared-service/shared_service/api/deps.py \
  | python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(d["runnable"], d["helpers"], len(d["tests"]))'
```

Acceptance: the tool shows `showing rows 1-50 of N test(s)` with N ≥ 1 rows listed, and never `Pass a smaller offset` (audit: `rows 0 of 535`). The first number the python prints equals N, and runnable + helpers equals the third number (audit: CLI 603 vs MCP 535). Repeat for `load_spec` (audit: 885 tests, 0 rows).

- [ ] **Step 5: W-1.** Run `../../bin/graphlume callers friendlyMessage | head -1` and `../../bin/graphlume callers friendlyMessage | tail -3`. Acceptance: the first line says `rows 1-100 of 2385` (audit: `1-87`), and the table ends `100 caller(s).`

- [ ] **Step 6: W-2.** Run `../../bin/graphlume tool list --profile minimal | grep -ci "call this first"`. Acceptance: `1` (overview only; audit: 2). Repeat with `--profile full`: still `1`.

- [ ] **Step 7: Stop here.** Do not push, tag or open a PR unless the owner asks. Report the measured numbers from Steps 3-6.

---

## Self-review

- **Coverage of the findings.** B-1: Tasks 1-3 cover both causes. The slow read (confirmed with `EXPLAIN QUERY PLAN` and timings on the audit index: 0.377 s to 0.012 s) is Task 1; the missing budget is Task 2; the false "no references" sentence is Task 3; Task 10 Step 3 checks it on pulse. C-1: Task 4 is the general guarantee and the offset-0 sentence, Task 5 the run plan, Task 6 the 603/535 totals, and Task 10 Step 4. W-1: Task 7 and Task 10 Step 5. W-2: Task 8 and Task 10 Step 6. W-11 backend: Task 9. The UI label is left to the portal plan, as briefed.
- **Placeholders.** None. Every step names its file and lines, gives the code and the command, and states the expected failure or pass.
- **Type consistency.** `UnboundCallsInDefinitions` returns `(map[int][]UnboundCall, map[int]bool, error)` in Task 1 and is called that way in Task 2. `Response.TestPlan *tests.TestPlan` (Task 5) and `Response.CallerCounts *CallerCounts` (Task 9) are decoded by `wireResponse` in their tests. `coverage.Unmeasured` is a string everywhere. `agentServerOptions.Limits devmcp.Limits` matches `Deps.Limits` (`internal/mcp/server.go:52`).
- **Order.** Task 5's rows assertion passes after Task 4, which is intended: its failing part is the new field. Task 9 places its field after Task 5's, so do Task 5 first, or put the field after `Omitted` if you do Task 9 alone.
- **Risks.** (1) Task 3 changes a failed stats read from UNKNOWN to INCOMPLETE for every tool that calls `coverageFor`. That is deliberate: a missing figure is not evidence of an empty index. Fix any test that asserted the old wording, not the behaviour. (2) Task 6's Python fixture depends on the import binding. Its `fixture:` guard says so before anything else is blamed. (3) Task 7 removes the byte cap only for the CLI's line (`askAgentTool`). `graphlume tool call`, `serve` and the portal keep the 24 KB limit.
