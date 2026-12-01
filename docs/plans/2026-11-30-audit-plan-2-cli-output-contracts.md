# CLI Output Contracts (audit plan 2) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make every agent-facing CLI answer bounded, valid and predictable: paged JSON for `api`/`db`/`config`, seed summaries for `impact --json`, JSON from `policy check --json`, one exit code for a named-symbol miss, a `doctor` that exits 0 on warnings alone, a faster `status`, correct hub and tool-list messages, a deterministic `handoff --json`, snake_case JSON keys and a truthful tool-list token figure.

**Architecture:** Every change is in the CLI layer (`internal/cli`), with three small exceptions: `multirepo.RecordIndexed` keeps the project's languages, the registry row types gain explicit `json` tags (P-3), and nothing in `internal/capability` or `internal/mcp` changes behaviour. Paging reuses the MCP vocabulary from `internal/mcp/framing.go:259-274` (`offset`, `limit`, `total`, `returned`, `next_offset`, `truncated`) through one generic helper, so CLI and MCP agree on field names.

**Tech Stack:** Go 1.26, cobra, `encoding/json`, SQLite (read-only), go-git. Tests run in-process through `run(t, root, args...)` (`internal/cli/cli_test.go:16`) with `HOME` and `USERPROFILE` isolated by `TestMain` (`internal/cli/main_test.go:131-176`) and `GRAPHLUME_CONFIG_HOME` per test by `isolate(t)` (`internal/cli/cli_test.go:30`).

---

## Ground rules for the implementer

- Work on a branch cut from local `dev`, for example `fix/cli-output-contracts`, in its own worktree (superpowers:using-git-worktrees). Never push, tag, run CI on origin or release.
- Commit as `Satyendra Singh <hi@satyendra.dev>`. No AI attribution, no `Co-Authored-By` line. Every commit step below uses:
  `git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "<message>"`
- `docs/plans/` is never committed.
- The installed Go toolchain is `GOARCH=amd64` running under Rosetta on an arm64 Mac (audit W-16). `go test` works as is. Every **binary used for measurement** must be built with `GOARCH=arm64`, or the timings are skewed:
  `GOARCH=arm64 go build -o .tmp/graphlume-audit/bin/graphlume-plan2 ./cmd/graphlume`
- Run each failing test before writing the fix and paste the failure into the task notes. A test that has never failed proves nothing.
- Everything that is not about the eight audit IDs below is out of scope. In particular the portal console's green "Command completed" for a not-found (second half of W-4) and the portal's endpoints pager (C-3) belong to the UI plan.

## What the code says (root causes confirmed 2026-11-30)

| ID | Confirmed cause | Where |
|---|---|---|
| C-4 | `api`, `db` and `config` marshal every row (`emitJSON(... "endpoints": live ...)`). `impact --json` marshals the whole `DiffReport`, and each of up to 200 `Seed`s carries a full `Report` (`Report Report \`json:"report"\``). | `internal/cli/apidb.go:80-87`, `:185-189`; `internal/cli/configdeps.go:57-61`; `internal/cli/impact_diff.go:247-249`; `internal/capability/impact/fromdiff.go:152` |
| W-3 | `emitNoPolicy` switches on `--format` only; the global `--json` (`g.JSON`) is never read by `policy check`, so the policy-present path prints text too. | `internal/cli/policy.go:94-95`, `:269-278` |
| W-4 | `symbol` prints "No definition named" and `return nil`; `callers`/`callees` return the `resolveTarget` error. | `internal/cli/query.go:563-572` vs `:313-321` |
| W-5 | `doctorExit` maps any `warn` to exit 1. The plain (non-TTY) branch of `writeChecks` prints no summary line. Every example is printed as `"at " + ex`, and `noteLines` ends a cut list with `"and N more; ..."`, so the output reads "at and 28 more". | `internal/cli/doctor_policy.go:26-55`; `internal/cli/commands.go:2196-2213`, `:2171-2173`; `internal/cli/parsesummary.go:148-151` |
| W-10 | **The audit's proposed cause is wrong.** The four `COUNT(*)`s take 0.36 s of the 3.3 s on pulse (sqlite3, measured). The run_stats triggers only *invalidate* (`UPDATE run_stats SET valid = 0`, `0001_schema.sql:1050-1072`); they maintain no counts. A CPU profile of `status --pprof cpu` on pulse shows the time in the working-tree walk `changedSinceIndex` → `fs.(*walkState)` (1.33 s), `CompilerCoverage` (0.89 s), `buildScopeBreakdown` (0.68 s), `semanticStatusFor` (0.41 s), `GoTypesCoverage` (0.37 s), all sequential. | `internal/cli/commands.go:185-239`, `:2315-2336`; `internal/registry/compilerproof.go:228-237` |
| W-15a | `runningHubURL` probes only the default or `GRAPHLUME_UI_PORT` port; `findHub` consults procreg only when the port is 0. | `internal/cli/ui_hub.go:305-315`, `:234-252` |
| W-15b | `tool list` calls `openAgentServer`, which refuses without `index.db`; `openPendingAgentServer` (same signature) already serves the same tool list without one. | `internal/cli/tool.go:81`; `internal/cli/agentserver.go:76-82`; `internal/cli/serve_noindex.go:90` |
| W-15c | `ProjectEntry.Languages` is never written: `updateProjectRegistry` does not pass it and `RecordIndexed` does not copy it. | `internal/cli/index.go:725-738`; `internal/multirepo/registry.go:300-316` |
| P-3 | `registry.SymbolHit`, `EdgeHit`, `Endpoint`, `TableUsage`, `ConfigKeyUsage` have no `json` tags, so keys are Go field names. | `internal/registry/query.go:14-25`, `:75-102`; `internal/registry/dataaccess.go:330-340`, `:395-406`; `internal/registry/configdeps.go:212-231` |
| P-4 | Two `handoff --json` runs one second apart differ only in `provenance.age_seconds` (diffed on pulse). | `internal/mcp/server.go:928-933`; `internal/cli/handoff.go:75-79` |
| P-5 | The headline is `name + description + input schema` bytes / 4 (minimal on pulse: 2,800). The wire definition (`wire_bytes`, already computed) also carries the output schema: 3,379 tokens, and the JSON-RPC envelope brings it to the audit's 3,509. | `internal/mcp/invoke.go:139-148`; `internal/cli/tool.go:98-128` |

## Compatibility decisions

1. **Paging is a contract change.** `api --json`, `db --json` and `config --json` stop returning every row by default. `--limit 0` restores the old, complete answer. The JSON carries `total`, `truncated` and `page` so no reader can mistake a page for the whole.
2. **`impact --json` keeps its top-level shape** (`report pr --impact` decodes it into `impact.DiffReport`, `internal/cli/report.go:76-79`). Only `seeds[].report` moves behind `--detail`, and `impacted` is capped with `impacted_total` beside it.
3. **`doctor` exit 1 on warnings becomes opt-in (`--strict`).** `action.yml:127` and `.github/workflows/graphlume-gate.yml:93` already tolerate 1, so they keep working.
4. **`symbol` exits 1 on a miss**, like `callers`. `--fuzzy` is a search and keeps exit 0 on an empty answer.
5. **snake_case keys (P-3) are breaking** for anyone parsing `symbols[].FilePath`. Shipped in the same release as 1-4, recorded under "Changed (breaking)" in CHANGELOG, and pinned by a golden key test so it cannot drift back.

## File Structure

| File | Change |
|---|---|
| `internal/cli/listpage.go` (new) | `listPage`, `addListPageFlags`, `listPageArgs`, `pageRows[T]`, `writePageFooter` |
| `internal/cli/listpage_test.go` (new) | paging tests for `api`, `db`, `config` |
| `internal/cli/apidb.go` | page `api` and `db` (JSON and table) |
| `internal/cli/configdeps.go` | page `config` (JSON, `--all` table, mismatch list) |
| `internal/cli/impact_diff.go` | `--detail`, `impactSeedSummary`, `summariseDiff` |
| `internal/cli/impact_diff_test.go` | summary and `--detail` tests |
| `internal/cli/policy.go` | global `--json` selects `format=json` |
| `internal/cli/policy_test.go` | `--json` test |
| `internal/cli/query.go` | `symbol` miss returns exit 1; help documents it |
| `internal/cli/query_test.go` | exit-code test; update `TestSymbolExactNotFuzzy` |
| `internal/cli/doctor_policy.go` | `doctorExit(checks, strict)`, `renderDoctor(..., strict)`, summary hint |
| `internal/cli/commands.go` | `--strict`; `exampleLine`; plain summary line; status concurrency and walk budget |
| `internal/cli/doctor_strict_test.go` (new) | warn-only exit, summary, join |
| `internal/cli/doctor_policy_test.go`, `bulkload_test.go`, `index_safety_test.go`, `parsesummary_test.go`, `edge_concurrency_test.go` | pass `--strict` where a test asserts exit 1 |
| `internal/cli/status_speed_test.go` (new) | walk budget and changed-file regression tests |
| `internal/cli/tool.go` | pending server without an index; wire tokens |
| `internal/cli/tool_list_test.go` (new) | no-index and wire-token test |
| `internal/cli/ui_hub.go` | procreg fallback in `runningHubURL` |
| `internal/cli/ui_hub_test.go` | any-port attach test |
| `internal/cli/index.go`, `internal/multirepo/registry.go` | record languages |
| `internal/cli/ui_projects_langs_test.go` (new) | LANGS test |
| `internal/cli/handoff.go` | drop `provenance.age_seconds` from `--json` |
| `internal/cli/handoff_exit_test.go` | determinism test |
| `internal/registry/query.go`, `dataaccess.go`, `configdeps.go` | snake_case `json` tags |
| `internal/cli/json_keys_test.go` (new) | golden key test |
| `CHANGELOG.md` | entries |

---

### Task 1: Paged `api`, `db` and `config` (C-4, part 1)

**Files:**
- Create: `internal/cli/listpage.go`, `internal/cli/listpage_test.go`
- Modify: `internal/cli/apidb.go:31-143` (api), `:156-230` (db); `internal/cli/configdeps.go:22-124`

- [ ] **Step 1: Write the failing tests**

`internal/cli/listpage_test.go`:

```go
package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

type pagedDoc struct {
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
	Page      struct {
		Offset     int `json:"offset"`
		Limit      int `json:"limit"`
		Returned   int `json:"returned"`
		NextOffset int `json:"next_offset"`
	} `json:"page"`
	Tables    []json.RawMessage `json:"tables"`
	Endpoints []json.RawMessage `json:"endpoints"`
	Keys      []json.RawMessage `json:"keys"`
}

func pagedJSON(t *testing.T, root string, args ...string) pagedDoc {
	t.Helper()
	out, err := run(t, root, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	var d pagedDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v is not JSON: %v\n%s", args, err, out)
	}
	return d
}

// C-4: `db --json` on pulse was 304 KB. A page says how many rows exist and
// where the next page starts, the way the MCP tables tool does.
func TestDBJSONIsPaged(t *testing.T) {
	root := apidbFixture(t) // transactions, transaction_events, audit_log

	first := pagedJSON(t, root, "db", "--json", "--limit", "2")
	if len(first.Tables) != 2 || first.Total != 3 || !first.Truncated || first.Page.NextOffset != 2 {
		t.Fatalf("page 1 = %d rows, total %d, truncated %v, next %d; want 2, 3, true, 2",
			len(first.Tables), first.Total, first.Truncated, first.Page.NextOffset)
	}
	rest := pagedJSON(t, root, "db", "--json", "--limit", "2", "--offset", "2")
	if len(rest.Tables) != 1 || rest.Truncated || rest.Page.NextOffset != 0 {
		t.Errorf("page 2 = %d rows, truncated %v, next %d; want 1, false, 0",
			len(rest.Tables), rest.Truncated, rest.Page.NextOffset)
	}
	all := pagedJSON(t, root, "db", "--json", "--limit", "0")
	if len(all.Tables) != 3 || all.Truncated {
		t.Errorf("--limit 0 = %d rows, truncated %v; want every row", len(all.Tables), all.Truncated)
	}
	if def := pagedJSON(t, root, "db", "--json"); def.Page.Limit != defaultListLimit {
		t.Errorf("default limit = %d, want %d", def.Page.Limit, defaultListLimit)
	}
}

func TestAPIJSONIsPagedAndAnEmptyPageIsAnArray(t *testing.T) {
	root := apidbFixture(t) // one endpoint
	d := pagedJSON(t, root, "api", "--json", "--offset", "5")
	if d.Endpoints == nil || len(d.Endpoints) != 0 || d.Total != 1 || d.Truncated {
		t.Errorf("offset past the end = %v rows, total %d, truncated %v; want [], 1, false",
			d.Endpoints, d.Total, d.Truncated)
	}
	if _, err := run(t, root, "api", "--json", "--limit", "-1"); err == nil {
		t.Error("--limit -1 was accepted")
	}
}

func TestConfigJSONIsPagedAndKeepsItsTotals(t *testing.T) {
	root := writeFixture(t, map[string]string{".env": "A_ONE=1\nB_TWO=2\nC_THREE=3\n"})
	out, err := run(t, root, "config", "--json", "--limit", "1")
	if err != nil {
		t.Fatalf("config --json: %v\n%s", err, out)
	}
	var d struct {
		pagedDoc
		Summary struct {
			Keys int `json:"keys"`
		} `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(d.Keys) != 1 || d.Total != 3 || !d.Truncated || d.Summary.Keys != 3 {
		t.Errorf("config page = %d keys, total %d, truncated %v, summary %d; want 1, 3, true, 3",
			len(d.Keys), d.Total, d.Truncated, d.Summary.Keys)
	}
	text, err := run(t, root, "config", "--all", "--limit", "1")
	if err != nil || !strings.Contains(text, "--offset 1") {
		t.Errorf("--all --limit 1 does not name the next page (err %v):\n%s", err, text)
	}
}
```

- [ ] **Step 2: Run and see them fail**

Run: `go test ./internal/cli -run 'TestDBJSONIsPaged|TestAPIJSONIsPaged|TestConfigJSONIsPaged' -count=1`
Expected: build failure `undefined: defaultListLimit`; after a stub constant, `unknown flag: --limit` from `db`.

- [ ] **Step 3: Write the helper** — `internal/cli/listpage.go`:

```go
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// defaultListLimit is how many rows api, db and config return unless --limit
// says otherwise: the page the MCP endpoints and tables tools return. On a
// 2,795-endpoint repository the unbounded answer was 1.09 MB (audit C-4).
const defaultListLimit = 50

// listPage is where a list answer sits in the whole result, in the field
// names mcp.Page uses, so an agent reads CLI and MCP pages the same way.
type listPage struct {
	Offset     int  `json:"offset"`
	Limit      int  `json:"limit"`
	Total      int  `json:"total"`
	Returned   int  `json:"returned"`
	NextOffset int  `json:"next_offset,omitempty"`
	Truncated  bool `json:"truncated"`
}

func addListPageFlags(cmd *cobra.Command) {
	cmd.Flags().Int("limit", defaultListLimit, "rows to return; 0 returns every row")
	cmd.Flags().Int("offset", 0, "rows to skip; the output names the next page's offset")
}

func listPageArgs(cmd *cobra.Command) (offset, limit int, err error) {
	offset, limit = mustInt(cmd, "offset"), mustInt(cmd, "limit")
	if offset < 0 || limit < 0 {
		return 0, 0, errors.New("--limit and --offset must not be negative")
	}
	return offset, limit, nil
}

// pageRows cuts rows[offset:offset+limit]; limit 0 means every row. The
// slice is never nil, so JSON says [] rather than null.
func pageRows[T any](rows []T, offset, limit int) ([]T, listPage) {
	total := len(rows)
	p := listPage{Offset: offset, Limit: limit, Total: total}
	start := min(offset, total)
	end := total
	if limit > 0 && start+limit < total {
		end = start + limit
	}
	out := append([]T{}, rows[start:end]...)
	p.Returned = len(out)
	if end < total {
		p.NextOffset, p.Truncated = end, true
	}
	return out, p
}

// writePageFooter says which rows a table showed. Silent for a complete
// first page, which is every small repository.
func writePageFooter(w io.Writer, p listPage, noun string) {
	switch {
	case p.Offset == 0 && !p.Truncated:
		return
	case p.Returned == 0:
		fmt.Fprintf(w, "No %s at offset %d; there are %d.\n", noun, p.Offset, p.Total)
		return
	}
	fmt.Fprintf(w, "Showing %s %d-%d of %d.", noun, p.Offset+1, p.Offset+p.Returned, p.Total)
	if p.Truncated {
		fmt.Fprintf(w, " Next page: --offset %d (--limit 0 for every row).", p.NextOffset)
	}
	fmt.Fprintln(w)
}
```

- [ ] **Step 4: Page `api`** — in `newAPICmd` (`internal/cli/apidb.go`):

After `ctx := cmd.Context()` (line 53) add:

```go
			offset, limit, err := listPageArgs(cmd)
			if err != nil {
				return err
			}
```

The next line, `s, err := openQuery(ctx, g)`, stays as it is: `s` is new, so `:=` still compiles. Replace the JSON block (lines 80-87) with:

```go
			if g.JSON {
				rows, pg := pageRows(live, offset, limit)
				fixtures, _ := pageRows(fromTests, 0, limit)
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"index_revision":            s.runID,
					"endpoints":                 rows,
					"total":                     pg.Total,
					"truncated":                 pg.Truncated,
					"page":                      pg,
					"test_fixture_routes":       fixtures,
					"test_fixture_routes_total": len(fromTests),
					"supported_frameworks":      api.SupportedFrameworks(),
				})
			}
```

Replace the table block (lines 110-123) with:

```go
			rows, pg := pageRows(endpoints, offset, limit)
			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "METHOD & PATH\tHANDLER\tDECLARED AT")
			for _, e := range rows {
				handler := e.Handler
				if handler == "" {
					handler = "(not determined)"
				} else if e.HandlerPath != "" && e.HandlerPath != e.FilePath {
					handler += " (" + e.HandlerPath + ")"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s:%d\n", e.Signature, handler, e.FilePath, e.Line)
			}
			_ = tw.Flush()
			writePageFooter(out, pg, "endpoints")
			unhandled := 0
			for _, e := range endpoints {
				if e.Handler == "" {
					unhandled++
				}
			}
```

Before `return cmd` add `addListPageFlags(cmd)`.

- [ ] **Step 5: Page `db`** — in `newDBCmd`, add the same `listPageArgs` block after line 173. Replace the JSON block (185-189) with:

```go
			if g.JSON {
				rows, pg := pageRows(usage, offset, limit)
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"index_revision": s.runID, "tables": rows,
					"total": pg.Total, "truncated": pg.Truncated, "page": pg,
				})
			}
```

In the table block (201-213) keep the counting loop over `usage` for `external`/`uncertain`, but print only the page:

```go
			rows, pg := pageRows(usage, offset, limit)
			tw := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
			fmt.Fprintln(tw, "TABLE\tREADS\tWRITES\tDECLARED HERE")
			for _, u := range rows {
				declared := "yes"
				if !u.Declared {
					declared = "no — not declared in this repository"
				}
				fmt.Fprintf(tw, "%s\t%d\t%d\t%s\n", u.Table, u.Readers, u.Writers, declared)
			}
			_ = tw.Flush()
			writePageFooter(out, pg, "tables")
			var external, uncertain int
			for _, u := range usage {
				if !u.Declared {
					external++
				}
				uncertain += u.Uncertain
			}
```

Add `addListPageFlags(cmd)` before `cmd.AddCommand(newDBTableCmd(g))`. The flags are local to `db`, so `db table` is unaffected.

- [ ] **Step 6: Page `config`** — in `newConfigCmd` add the `listPageArgs` block after line 45. Move the `missing/unread/secrets` counting loop (lines 73-83) above the JSON block, then replace the JSON block (57-61) with:

```go
			if g.JSON {
				rows, pg := pageRows(keys, offset, limit)
				return emitJSON(cmd.OutOrStdout(), map[string]any{
					"index_revision": s.runID, "keys": rows,
					"total": pg.Total, "truncated": pg.Truncated, "page": pg,
					// Counted over every key, not the page: the mismatch
					// counts are the finding, and a page must not shrink them.
					"summary": map[string]int{
						"keys": len(keys), "read_not_declared": missing,
						"declared_not_read": unread, "sensitive": secrets,
					},
				})
			}
```

In the "READ BUT NOT DECLARED" section, print at most `limit` rows (when `limit > 0`) and then `fmt.Fprintf(out, "  …and %d more (config --json --limit 0 lists them)\n", missing-shown)`. In the `--all` table (107-116) range over `rows, pg := pageRows(keys, offset, limit)` and call `writePageFooter(out, pg, "keys")` after `tw.Flush()`. Add `addListPageFlags(cmd)` after the `--all` flag.

- [ ] **Step 7: Run the tests**

Run: `go test ./internal/cli -run 'TestDBJSONIsPaged|TestAPIJSONIsPaged|TestConfigJSONIsPaged|TestAPI|TestDB|TestConfig|TestEmptyResults' -count=1`
Expected: `ok`.

- [ ] **Step 8: Commit**

```bash
git add internal/cli/listpage.go internal/cli/listpage_test.go internal/cli/apidb.go internal/cli/configdeps.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "api, db, config: page JSON and tables at 50 rows with total, truncated and next offset"
```

---

### Task 2: `impact --json` emits seed summaries; full reports behind `--detail` (C-4, part 2)

**Files:**
- Modify: `internal/cli/impact_diff.go:105-113` (flags), `:123` (enumerate refusals), `:247-249` (JSON)
- Test: `internal/cli/impact_diff_test.go` (append)

- [ ] **Step 1: Write the failing test** (append to `internal/cli/impact_diff_test.go`):

```go
// C-4: on pay-core `impact --json` was 1.7 MB, because each of 200 seeds
// carried its whole Report. The default names each seed and counts its blast
// radius; --detail is the old document.
func TestImpactDiffJSONSummarisesSeedsUnlessDetailed(t *testing.T) {
	r := impactFixture(t)

	out, err := execImpact(t, r.root, true, "--base", "HEAD~1", "--head", "HEAD")
	if err != nil {
		t.Fatalf("impact --json: %v\n%s", err, out)
	}
	var sum struct {
		Seeds []map[string]json.RawMessage `json:"seeds"`
		Impacted      []json.RawMessage `json:"impacted"`
		ImpactedTotal int               `json:"impacted_total"`
	}
	if err := json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatalf("parse: %v\n%s", err, out)
	}
	if len(sum.Seeds) == 0 {
		t.Fatal("no seeds")
	}
	for _, sd := range sum.Seeds {
		if _, ok := sd["report"]; ok {
			t.Fatal("a seed carries its full report without --detail")
		}
		for _, k := range []string{"name", "change_kind", "direct", "indirect", "risk_level"} {
			if _, ok := sd[k]; !ok {
				t.Errorf("seed summary lacks %q: %v", k, sd)
			}
		}
	}
	if sum.ImpactedTotal < len(sum.Impacted) {
		t.Errorf("impacted_total %d < %d rows", sum.ImpactedTotal, len(sum.Impacted))
	}
	// report pr reads this file as an impact.DiffReport; it must still decode.
	var asReport impact.DiffReport
	if err := json.Unmarshal([]byte(out), &asReport); err != nil || asReport.BaseRev != "HEAD~1" {
		t.Errorf("summary no longer decodes as a DiffReport: %v", err)
	}

	detailed, err := execImpact(t, r.root, true, "--base", "HEAD~1", "--head", "HEAD", "--detail")
	if err != nil {
		t.Fatalf("impact --json --detail: %v\n%s", err, detailed)
	}
	if !strings.Contains(detailed, `"report": {`) {
		t.Error("--detail dropped the per-seed reports")
	}

	capped, err := execImpact(t, r.root, true, "--base", "HEAD~1", "--head", "HEAD", "--limit", "1")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Impacted          []json.RawMessage `json:"impacted"`
		ImpactedTotal     int               `json:"impacted_total"`
		ImpactedTruncated bool              `json:"impacted_truncated"`
	}
	_ = json.Unmarshal([]byte(capped), &c)
	if len(c.Impacted) > 1 || (c.ImpactedTotal > 1 && !c.ImpactedTruncated) {
		t.Errorf("--limit 1: %d rows of %d, truncated %v", len(c.Impacted), c.ImpactedTotal, c.ImpactedTruncated)
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestImpactDiffJSONSummarisesSeedsUnlessDetailed -count=1`
Expected: `FAIL ... a seed carries its full report without --detail`.

- [ ] **Step 3: Implement** — in `internal/cli/impact_diff.go`:

Add the flag beside the others (after line 112):

```go
	cmd.Flags().Bool("detail", false, "with --json, include every seed's full blast-radius report (large: about 8 KB per seed)")
```

Add `"detail"` to the refused list at line 123:
`for _, f := range []string{"base", "head", "depth", "min-confidence", "max-seeds", "detail"} {`

Replace lines 247-249 with:

```go
	if g.JSON {
		if detail, _ := cmd.Flags().GetBool("detail"); detail {
			return emitJSON(cmd.OutOrStdout(), rep)
		}
		return emitJSON(cmd.OutOrStdout(), summariseDiff(rep, mustInt(cmd, "limit")))
	}
```

Add below `runImpactDiff`:

```go
// defaultImpactJSONRows bounds `impacted` in `impact --json` when --limit is
// not given: about 10k tokens.
const defaultImpactJSONRows = 200

// impactSeedSummary is one changed symbol as `impact --json` reports it by
// default: who it is, what git did to its file, and how far its blast radius
// reached. The whole per-seed Report is `--detail`.
type impactSeedSummary struct {
	capability.Symbol
	ChangeKind  acquiregit.ChangeKind `json:"change_kind"`
	IndexedPath string                `json:"indexed_path"`
	Direct      int                   `json:"direct"`
	Indirect    int                   `json:"indirect"`
	RiskLevel   string                `json:"risk_level"`
	RiskScore   int                   `json:"risk_score"`
	Truncated   bool                  `json:"truncated,omitempty"`
}

// impactDiffSummary is the DiffReport with seeds summarised and impacted
// capped. Its outer Seeds and Impacted shadow the embedded ones (encoding/json
// prefers the shallower field), so every other key, and the document's shape
// as report pr reads it, is unchanged.
type impactDiffSummary struct {
	impact.DiffReport
	Seeds             []impactSeedSummary `json:"seeds"`
	Impacted          []impact.Impacted   `json:"impacted"`
	ImpactedTotal     int                 `json:"impacted_total"`
	ImpactedTruncated bool                `json:"impacted_truncated"`
	DetailHint        string              `json:"detail_hint"`
}

func summariseDiff(rep impact.DiffReport, limit int) impactDiffSummary {
	if limit <= 0 {
		limit = defaultImpactJSONRows
	}
	seeds := make([]impactSeedSummary, 0, len(rep.Seeds))
	for _, sd := range rep.Seeds {
		seeds = append(seeds, impactSeedSummary{
			Symbol: sd.Symbol, ChangeKind: sd.ChangeKind, IndexedPath: sd.IndexedPath,
			Direct: len(sd.Report.Direct), Indirect: len(sd.Report.Indirect),
			RiskLevel: sd.Report.Risk.Level, RiskScore: sd.Report.Risk.Score,
			Truncated: sd.Report.Truncated,
		})
	}
	impacted, pg := pageRows(rep.Impacted, 0, limit)
	return impactDiffSummary{
		DiffReport: rep, Seeds: seeds,
		Impacted: impacted, ImpactedTotal: pg.Total, ImpactedTruncated: pg.Truncated,
		DetailHint: "per-seed reports are omitted; pass --detail for them",
	}
}
```

Update the help text (`Long`, after the `--json` example at line 64) with one line: `--json names each changed symbol and counts its blast radius; --detail adds each symbol's full report.`

- [ ] **Step 4: Run the impact and report tests**

Run: `go test ./internal/cli -run 'TestImpactDiff|TestReportPR' -count=1`
Expected: `ok`. `TestImpactDiffJSONCarriesTheReport` still passes: every key it reads is kept.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/impact_diff.go internal/cli/impact_diff_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "impact: --json summarises each seed and caps impacted; --detail keeps the full reports"
```

---

### Task 3: `policy check --json` is JSON with or without a policy (W-3)

**Files:**
- Modify: `internal/cli/policy.go:91-95`
- Test: `internal/cli/policy_test.go` (append)

- [ ] **Step 1: Write the failing test**

```go
// W-3: the global --json printed "No policy: block ..." as text, so an agent
// parsing the answer failed (audit: json_valid=false on both repositories).
func TestPolicyCheckHonoursTheGlobalJSONFlag(t *testing.T) {
	r := blastRepo(t)
	out, code := exitCode(t, r.root, "policy", "check", "--base", "HEAD~1", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("policy check --json without a policy is not JSON: %v\n%s", err, out)
	}
	if doc["passed"] != true {
		t.Errorf("passed = %v, want true", doc["passed"])
	}
	// An explicit --format still wins.
	out, _ = exitCode(t, r.root, "policy", "check", "--base", "HEAD~1", "--json", "--format", "sarif")
	if !strings.Contains(out, `"version"`) {
		t.Errorf("--format sarif lost to --json:\n%s", out)
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestPolicyCheckHonoursTheGlobalJSONFlag -count=1`
Expected: `FAIL ... is not JSON: invalid character 'N'`.

- [ ] **Step 3: Implement** — first lines of the `RunE` in `newPolicyCheckCmd` (before `cfg := g.Config()`, line 93):

```go
			// The global --json asks for JSON like every other command does;
			// an explicit --format (sarif for code scanning) still decides.
			if g.JSON && !cmd.Flags().Changed("format") {
				format = "json"
			}
```

- [ ] **Step 4: Run** `go test ./internal/cli -run 'TestPolicy' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/policy.go internal/cli/policy_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "policy check: the global --json selects JSON, with or without a policy block"
```

---

### Task 4: A named-symbol miss exits 1 everywhere (W-4)

**Files:**
- Modify: `internal/cli/query.go:499-508` (help), `:554-572`
- Test: `internal/cli/query_test.go:171-187` (update), append a new test

- [ ] **Step 1: Write the failing test** (append to `internal/cli/query_test.go`):

```go
// W-4: `symbol` exited 0 on a miss while `callers` exited 1. The rule is
// one: a name that matches no definition is exit 1, in text and JSON. A
// --fuzzy search with nothing near is an empty search, exit 0.
func TestNamedSymbolMissExitsOne(t *testing.T) {
	root := queryFixture(t)
	for _, args := range [][]string{
		{"symbol", "Settl"}, {"symbol", "Settl", "--json"}, {"callers", "Settl"}, {"callees", "Settl"},
	} {
		if out, code := exitCode(t, root, args...); code != 1 {
			t.Errorf("%v: exit %d, want 1\n%s", args, code, out)
		}
	}
	out, _ := exitCode(t, root, "symbol", "Settl", "--json")
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Errorf("a miss with --json must still print the JSON answer: %v\n%s", err, out)
	}
	if out, code := exitCode(t, root, "symbol", "Zzzqqq", "--fuzzy"); code != 0 {
		t.Errorf("--fuzzy with no match: exit %d, want 0\n%s", code, out)
	}
}
```

In `TestSymbolExactNotFuzzy` replace

```go
	out, err := run(t, root, "symbol", "Settl")
	if err != nil {
		t.Fatalf("symbol: %v", err)
	}
```

with

```go
	out, code := exitCode(t, root, "symbol", "Settl")
	if code != 1 {
		t.Fatalf("symbol miss: exit %d, want 1\n%s", code, out)
	}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run 'TestNamedSymbolMissExitsOne|TestSymbolExactNotFuzzy' -count=1`
Expected: `FAIL ... [symbol Settl]: exit 0, want 1`.

- [ ] **Step 3: Implement** — in `newSymbolCmd`, define the error once after the `redirects` block (before line 554):

```go
			// A name that matches nothing is exit 1, as callers and callees
			// are: a script must not read "not found" as success. The answer
			// itself is already printed, so the error is silent.
			var miss error
			if len(syms) == 0 && !fuzzy {
				miss = &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("no definition named %q", name)}
			}
```

Change the JSON branch to

```go
			if g.JSON {
				if err := emitJSON(cmd.OutOrStdout(), map[string]any{
					"name": name, "kind": kind, "index_revision": s.runID, "fuzzy": fuzzy,
					"symbols": syms, "suggestions": suggestionNames(suggestions),
					"redirects": redirects,
				}); err != nil {
					return err
				}
				return miss
			}
```

and the text miss branch's final `return nil` (line 572) to `return miss`.

Append to the `Long` help (after line 508):

```
Exit status: 0 when a definition is found, 1 when none has the name (the
same rule as callers and callees). With --fuzzy an empty answer is exit 0.
```

- [ ] **Step 4: Run** `go test ./internal/cli -run 'TestSymbol|TestNamedSymbol|TestCallers|TestCallees' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/query.go internal/cli/query_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "symbol: exit 1 when no definition has the name, as callers and callees do"
```

---

### Task 5: `doctor` — warnings alone exit 0 unless `--strict`; summary line; "at and" (W-5)

**Files:**
- Modify: `internal/cli/doctor_policy.go:17-55`; `internal/cli/commands.go:906-1150` (flag, call sites 963, 1073, 1142, help 929-930), `:2165-2213` (`writeChecks`)
- Create: `internal/cli/doctor_strict_test.go`
- Modify tests that assert exit 1: `internal/cli/doctor_policy_test.go:30`, `bulkload_test.go:69`, `index_safety_test.go:114`, `:279`, `parsesummary_test.go:166`, `edge_concurrency_test.go:164`

- [ ] **Step 1: Write the failing test** — `internal/cli/doctor_strict_test.go`:

```go
package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// W-5: on pulse doctor exited 1 with one [warn] (files over the size limit),
// printed no summary, and rendered the "and 28 more" line as "at and 28 more".
func TestDoctorWarningsAloneExitZeroUnlessStrict(t *testing.T) {
	checks := []check{
		{Name: "go runtime", Status: "ok", Detail: "go1.26"},
		{Name: "size limit", Status: "warn", Detail: "38 files over the size limit are not in the index",
			Examples: []string{"db/big.sql (62.9 MiB)", `and 28 more; list them with: graphlume query "SELECT path FROM files"`}},
	}
	for _, tc := range []struct {
		strict bool
		want   int
	}{{false, 0}, {true, doctorDegraded}} {
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		err := renderDoctor(cmd, &Global{}, checks, nil, tc.strict)
		if got := doctorCode(t, err); got != tc.want {
			t.Errorf("strict=%v: exit %d, want %d", tc.strict, got, tc.want)
		}
		text := out.String()
		if strings.Contains(text, "at and") {
			t.Errorf("the cut-list line is printed as a location:\n%s", text)
		}
		if !strings.Contains(text, "1 of 2 checks need attention") {
			t.Errorf("no summary line:\n%s", text)
		}
		if !tc.strict && !strings.Contains(text, "--strict") {
			t.Errorf("a warn-only run must say how to make warnings fail:\n%s", text)
		}

		var js bytes.Buffer
		cmd.SetOut(&js)
		_ = renderDoctor(cmd, &Global{JSON: true}, checks, nil, tc.strict)
		var doc map[string]any
		if err := json.Unmarshal(js.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if got, _ := doc["exit_code"].(float64); int(got) != tc.want {
			t.Errorf("strict=%v: JSON exit_code %v, want %d", tc.strict, doc["exit_code"], tc.want)
		}
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestDoctorWarningsAloneExitZeroUnlessStrict -count=1`
Expected: build failure `too many arguments in call to renderDoctor`.

- [ ] **Step 3: Implement the exit rule** — `internal/cli/doctor_policy.go`, replace lines 17-55:

```go
// Doctor's exit status: every check ok (or, without --strict, only warnings),
// warnings under --strict, or at least one blocking failure.
const (
	doctorHealthy  = 0
	doctorDegraded = 1
	doctorBlocking = 2
)

// doctorExit is the exit status for checks. A warning says what to do and
// does not stop anything from working, so it fails the run only when the
// caller asked for that (--strict, for a CI gate).
func doctorExit(checks []check, strict bool) int {
	code := doctorHealthy
	for _, c := range checks {
		switch c.Status {
		case "fail":
			return doctorBlocking
		case "warn":
			if strict {
				code = doctorDegraded
			}
		}
	}
	return code
}

// renderDoctor prints the checks and returns doctor's exit status as an error.
func renderDoctor(cmd *cobra.Command, g *Global, checks []check, prec *precisionReport, strict bool) error {
	code := doctorExit(checks, strict)
	if err := writeChecks(cmd, g, checks, prec, map[string]any{"exit_code": code}); err != nil {
		return err
	}
	if !g.JSON && !strict && countStatus(checks, "warn") > 0 && countStatus(checks, "fail") == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "Warnings do not fail doctor; pass --strict to exit 1 on them.")
	}
	switch code {
	case doctorBlocking:
		return &ExitCodeError{Code: code, Err: fmt.Errorf("%d check(s) failed", countStatus(checks, "fail"))}
	case doctorDegraded:
		return &ExitCodeError{Code: code, Silent: true,
			Err: fmt.Errorf("%d check(s) degraded", countStatus(checks, "warn"))}
	}
	return nil
}
```

- [ ] **Step 4: Flag and call sites** — in `newDoctorCmd` (`internal/cli/commands.go`): add `var strict bool` beside the other vars (line 913); add after line 1144:

```go
	cmd.Flags().BoolVar(&strict, "strict", false, "exit 1 when any check warns, for CI gates; without it warnings alone exit 0")
```

Pass `strict` as the new last argument at lines 963, 1073 and 1142. Replace the help sentence at lines 929-930 with:

```
Exit status: 0 when every check is ok or only warns, 1 when one warns and
--strict is given, 2 when one is blocking (a failure).
```

- [ ] **Step 5: The join and the plain summary** — in `writeChecks`, add above it:

```go
// exampleLine is one example under a check. noteLines ends a cut list with
// "and N more; list them with: ...", a sentence rather than a location:
// prefixing it with "at" printed "at and 28 more".
func exampleLine(ex string) string {
	if strings.HasPrefix(ex, "and ") {
		return "… " + ex
	}
	return "at " + ex
}
```

Line 2172 becomes `fmt.Fprintf(out, "    %s%s%s\n", ansiDim, exampleLine(ex), ansiReset)` and line 2205 becomes `_, _ = fmt.Fprintf(w, "\t\t  %s\n", exampleLine(ex))`. After `w.Flush()` in the plain branch (line 2211-2213) add the same summary the colour branch prints:

```go
			warns, fails := countStatus(checks, "warn"), countStatus(checks, "fail")
			out := cmd.OutOrStdout()
			switch {
			case fails > 0:
				fmt.Fprintf(out, "\n%d of %d checks failed%s.\n", fails, len(checks), plusWarnings(warns))
			case warns > 0:
				fmt.Fprintf(out, "\n%d of %d checks need attention.\n", warns, len(checks))
			default:
				fmt.Fprintf(out, "\nAll %d checks passed.\n", len(checks))
			}
```

- [ ] **Step 6: Keep the existing exit-1 assertions meaningful** — they assert "a warning is exit 1", which is now the `--strict` contract:
  - `doctor_policy_test.go:30`: `runWithPolicy(t, pf, root, nil, "--json", "doctor", "--strict")`.
  - `bulkload_test.go:69`, `parsesummary_test.go:166`, `index_safety_test.go:279`: `run(t, root, "doctor", "--strict")`.
  - `index_safety_test.go:114`, `edge_concurrency_test.go:164`: add `"--strict"` after `"--verify-index"`.
  - Update the comment above `TestDoctorExitCodes` (`doctor_policy_test.go:47-48`) to "1 when one is degraded and --strict is given".

- [ ] **Step 7: Run**

Run: `go test ./internal/cli -run 'Doctor|Bulk|ParseSummary|IndexSafety|EdgeConcurrency|Policy' -count=1`
Expected: `ok`.

- [ ] **Step 8: Commit**

```bash
git add internal/cli/doctor_policy.go internal/cli/commands.go internal/cli/doctor_strict_test.go \
  internal/cli/doctor_policy_test.go internal/cli/bulkload_test.go internal/cli/index_safety_test.go \
  internal/cli/parsesummary_test.go internal/cli/edge_concurrency_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "doctor: warnings alone exit 0 unless --strict; print a summary; fix the 'at and N more' line"
```

---

### Task 6: `status` stops waiting on the working-tree walk (W-10, status part)

The audit proposed reading counts from `run_stats`. That would not help: the counts cost 0.36 s, and `run_stats` stores no file, symbol or edge counts (its triggers only clear `valid`). The fix targets the measured cost: run the 1.33 s walk and the 0.89 s `CompilerCoverage` in parallel with the other reads, and bound the walk.

**Files:**
- Modify: `internal/cli/commands.go:142-239` (status `RunE`), `:513-519` (render), `:2315` (walk)
- Create: `internal/cli/status_speed_test.go`

- [ ] **Step 1: Write the failing tests** — `internal/cli/status_speed_test.go`:

```go
package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func statusRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init --index: %v\n%s", err, out)
	}
	return root
}

// W-10: the walk took 1.3 s of status's 3.4 s on pulse, and status waited for
// it. A walk past its budget is reported as not measured, never waited for.
func TestStatusDoesNotWaitPastTheWalkBudget(t *testing.T) {
	root := statusRepo(t)
	oldFn, oldBudget := changedSinceIndexFn, statusWalkBudget
	t.Cleanup(func() { changedSinceIndexFn, statusWalkBudget = oldFn, oldBudget })
	changedSinceIndexFn = func(ctx context.Context, _ *Global, _ *store.DB, _ int64) int {
		<-ctx.Done() // a walk that never finishes on its own
		return 0
	}
	statusWalkBudget = 50 * time.Millisecond

	start := time.Now()
	out, err := run(t, root, "status", "--json")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("status waited %s for a walk past its budget", took)
	}
	var st struct {
		Changed int `json:"changed_since_index"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.Changed != -1 {
		t.Errorf("changed_since_index = %d (err %v), want -1", st.Changed, err)
	}
	text, err := run(t, root, "status")
	if err != nil || !strings.Contains(text, "not measured") {
		t.Errorf("status must say the comparison was not measured (err %v):\n%s", err, text)
	}
}

// Regression guard for the concurrent path: an edit is still counted.
// Passes before and after the change.
func TestStatusStillCountsAnEditedFile(t *testing.T) {
	root := statusRepo(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { println(1) }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Changed int `json:"changed_since_index"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.Changed < 1 {
		t.Errorf("changed_since_index = %d (err %v), want >= 1", st.Changed, err)
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run 'TestStatusDoesNotWaitPastTheWalkBudget|TestStatusStillCountsAnEditedFile' -count=1`
Expected: build failure `undefined: changedSinceIndexFn` and `undefined: statusWalkBudget`.

- [ ] **Step 3: Implement the bounded, concurrent walk** — beside `changedSinceIndex` (line 2315):

```go
// changedSinceIndexFn is the working-tree comparison status runs; a variable
// so a test can stand in a walk that does not finish.
var changedSinceIndexFn = changedSinceIndex

// statusWalkBudget is how long status waits for that comparison. It walks the
// whole tree (1.3 s on a 32,626-file repository), so status starts it first
// and reports "not measured" rather than wait longer than this.
var statusWalkBudget = 1500 * time.Millisecond

// startChangedSinceIndex starts the comparison and returns the function that
// collects it: the count, or -1 when it failed or ran past the budget.
func startChangedSinceIndex(ctx context.Context, g *Global, db *store.DB, runID int64) func() int {
	wctx, cancel := context.WithCancel(ctx)
	ch := make(chan int, 1)
	start := time.Now()
	go func() { ch <- changedSinceIndexFn(wctx, g, db, runID) }()
	return func() int {
		defer cancel()
		t := time.NewTimer(max(statusWalkBudget-time.Since(start), 0))
		defer t.Stop()
		select {
		case n := <-ch:
			return n
		case <-t.C:
			return -1
		}
	}
}
```

- [ ] **Step 4: Start both slow reads early** — in the status `RunE`, right after the `switch` that sets `runID` (after line 152), add:

```go
			// Started before the counts: the walk and the coverage query are
			// the two slowest reads (1.3 s and 0.9 s on pulse) and depend on
			// nothing below. The pool allows 8 read-only connections.
			collectChanged := startChangedSinceIndex(ctx, g, db, runID)
			type coverage struct {
				langs []registry.CheckedLanguage
				err   error
			}
			covCh := make(chan coverage, 1)
			go func() {
				l, err := registry.New(db).CompilerCoverage(ctx, runID, gotypes.Detail)
				covCh <- coverage{l, err}
			}()
```

Replace line 211 (`langs, err := registry.New(db).CompilerCoverage(ctx, runID, gotypes.Detail)`) with:

```go
			cov := <-covCh
			langs, err := cov.langs, cov.err
```

Replace line 239 with `st.ChangedSinceIndex = collectChanged()`. Both channels are buffered, so the early `return`s between these points leave no goroutine blocked.

- [ ] **Step 5: Say "not measured"** — in the render switch (lines 514-519) add a third case:

```go
		case st.ChangedSinceIndex < 0:
			_, _ = fmt.Fprintf(w, "Changed since:\tnot measured (the comparison with the files on disk did not finish in time); 'graphlume diff' lists the changes\n")
```

- [ ] **Step 6: Run with the race detector**

Run: `go test ./internal/cli -race -run 'TestStatus' -count=1`
Expected: `ok`, no `DATA RACE`.

- [ ] **Step 7: Measure on pulse** (arm64 build)

```bash
GOARCH=arm64 go build -o .tmp/graphlume-audit/bin/graphlume-plan2 ./cmd/graphlume
cd .tmp/graphlume-audit/ws/pulse
for i in 1 2 3; do /usr/bin/time -p ../../bin/graphlume-plan2 status >/dev/null; done
```

Expected: median `real` ≤ 2.0 s (audit 3.37 s). If it is not, profile with `--pprof cpu --pprof-out /tmp/status.pprof`, write the top five cumulative entries into the task notes, and stop: do not raise the budget or drop a section to make the number.

- [ ] **Step 8: Commit**

```bash
git add internal/cli/commands.go internal/cli/status_speed_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "status: run the working-tree walk and coverage query concurrently; bound the walk"
```

---

### Task 7: `tool list` works without an index and counts the wire (W-15b, P-5)

**Files:**
- Modify: `internal/cli/tool.go:66-131`
- Create: `internal/cli/tool_list_test.go`

- [ ] **Step 1: Write the failing test** — `internal/cli/tool_list_test.go`:

```go
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// W-15: tool list refused to run without an index, though the tool list does
// not depend on one. P-5: its headline (2,800 on minimal) was about 17% under
// the definitions tools/list sends (3,379 by wire_bytes, 3,509 with the
// JSON-RPC envelope).
func TestToolListWorksWithoutAnIndexAndCountsTheWire(t *testing.T) {
	root := isolate(t)
	out, err := run(t, root, "tool", "list", "--profile", "minimal", "--json")
	if err != nil {
		t.Fatalf("tool list without an index: %v\n%s", err, out)
	}
	var doc struct {
		Tools []struct {
			Name       string `json:"name"`
			WireBytes  int    `json:"wire_bytes"`
			WireTokens int    `json:"wire_tokens"`
		} `json:"tools"`
		TotalEstimated int `json:"total_estimated_tokens"`
		TotalWire      int `json:"total_wire_tokens"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(doc.Tools) == 0 {
		t.Fatal("no tools listed")
	}
	want := 0
	for _, tl := range doc.Tools {
		w := int(devmcp.EstimateTokens(int64(tl.WireBytes)))
		if tl.WireTokens != w {
			t.Errorf("%s: wire_tokens %d, want %d", tl.Name, tl.WireTokens, w)
		}
		want += w
	}
	if doc.TotalWire != want || doc.TotalWire <= doc.TotalEstimated {
		t.Errorf("total_wire_tokens = %d, want %d (> schema estimate %d)", doc.TotalWire, want, doc.TotalEstimated)
	}
	if _, err := os.Stat(filepath.Join(root, IndexDir)); err == nil {
		t.Error("tool list created .graphlume in a project nobody initialised")
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestToolListWorksWithoutAnIndexAndCountsTheWire -count=1`
Expected: `FAIL ... tool list without an index: no index at .../index.db — run 'graphlume init' and 'graphlume index' first`.

- [ ] **Step 3: Implement** — in `newToolListCmd`'s `RunE`, replace line 81 with:

```go
		// The tool list does not depend on the index: serve lists the same
		// tools before one exists (openPendingAgentServer), so this does too.
		open, noIndex := openAgentServer, false
		if _, err := os.Stat(g.DBPath()); errors.Is(err, os.ErrNotExist) {
			open, noIndex = openPendingAgentServer, true
		}
		srv, closeServer, err := open(ctx, g, agentServerOptions{Profile: config.MCPProfile(*profile)})
```

Replace the totals and rows (lines 98-116) with:

```go
		total, wire := 0, 0
		for _, t := range tools {
			total += t.EstimatedTokens
			wire += int(devmcp.EstimateTokens(int64(t.WireBytes)))
		}
		if g.JSON {
			type row struct {
				devmcp.ToolInfo
				WireTokens int    `json:"wire_tokens"`
				Profile    string `json:"profile"`
			}
			rows := make([]row, 0, len(tools))
			for _, t := range tools {
				rows = append(rows, row{ToolInfo: t, WireTokens: int(devmcp.EstimateTokens(int64(t.WireBytes))), Profile: tier(t.Name)})
			}
			return emitJSON(cmd.OutOrStdout(), map[string]any{
				"profile":                *profile,
				"tools":                  rows,
				"total_estimated_tokens": total,
				"total_wire_tokens":      wire,
				"index":                  !noIndex,
				"mcp_version":            devmcp.Version,
			})
		}
```

and the summary lines (127-129) with:

```go
		fmt.Fprintf(out, "\n%d tool(s) on the %q profile: about %d tokens per request as tools/list sends them "+
			"(%d for name, description and input schema alone).\n", len(tools), *profile, wire, total)
		if noIndex {
			fmt.Fprintln(out, "No index yet: these are the tools an agent will have. Calling one needs "+
				"'graphlume init' and 'graphlume index'.")
		}
```

Add `"errors"` and `"os"` to the imports if missing. In the `Long` help, replace "estimated as bytes / 4" with "estimated as bytes / 4, both for the whole definition tools/list sends and for the name, description and input schema alone".

- [ ] **Step 4: Run** `go test ./internal/cli -run 'TestToolList|TestTool' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/tool.go internal/cli/tool_list_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "tool list: list tools without an index; report the tokens tools/list actually sends"
```

---

### Task 8: `ui attach` finds a hub on any port (W-15a)

**Files:**
- Modify: `internal/cli/ui_hub.go:303-315`
- Test: `internal/cli/ui_hub_test.go` (append)

- [ ] **Step 1: Write the failing test** (not parallel: it sets an environment variable, and Go resumes parallel tests only after the sequential ones finish, so no other hub is live):

```go
// W-15: a hub serving on a non-default port answered, and attach said "No hub
// is running". The configured port is the first place to look, not the only.
func TestUIAttachFindsAHubOnAnyPort(t *testing.T) {
	a, b := hubRepo(t, "hub-anyport-a"), hubRepo(t, "hub-anyport-b")
	registered(t, b, "hub-anyport-b")
	t.Setenv("GRAPHLUME_UI_PORT", "1") // nothing answers on the configured port

	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	defer cancel()
	buf := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- execUI(ctx, a, buf, "--foreground", "--port", "0", "--json") }()
	u, err := url.Parse(waitForURL(t, buf))
	if err != nil {
		t.Fatal(err)
	}

	out, err := runUICommand(t, t.TempDir(), "attach", b, "--json")
	if err != nil {
		t.Fatalf("attach: %v\n%s", err, out)
	}
	var j map[string]any
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	if got, _ := j["url"].(string); !strings.Contains(got, ":"+u.Port()+"/") {
		t.Errorf("attach url = %q, want the hub on port %s", got, u.Port())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("hub exited with %v", err)
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestUIAttachFindsAHubOnAnyPort -count=1`
Expected: `FAIL ... attach url = "", want the hub on port 5xxxx`.

- [ ] **Step 3: Implement** — replace `runningHubURL` (lines 303-315):

```go
// runningHubURL is the project's URL on a running hub, or "" when none
// answers. The configured port is tried first; then every hub procreg
// recorded, newest first, because `ui --port N` and a hub that lost the
// default port both serve elsewhere.
func runningHubURL(id string) string {
	if port, err := uiPort(defaultUIPort, false); err == nil {
		if info, res, _ := findHub(defaultUIHost, port); res == probeIsHub {
			return projectURL(info.Address, id)
		}
	}
	if info, res, _ := findHub(defaultUIHost, 0); res == probeIsHub {
		return projectURL(info.Address, id)
	}
	return ""
}
```

- [ ] **Step 4: Run** `go test ./internal/cli -run 'TestUI' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/ui_hub.go internal/cli/ui_hub_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "ui attach: find a running hub on any port through procreg"
```

---

### Task 9: `ui projects` shows the languages of an indexed repository (W-15c)

**Files:**
- Modify: `internal/cli/index.go:226`, `:583`, `:725-738`; `internal/multirepo/registry.go:309-318`
- Create: `internal/cli/ui_projects_langs_test.go`

- [ ] **Step 1: Write the failing test**

```go
package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// W-15: `ui projects` printed LANGS — for an indexed Java repository, because
// nothing wrote the registry entry's languages.
func TestUIProjectsListsTheIndexedLanguages(t *testing.T) {
	root := isolate(t)
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "A.java"),
		[]byte("package a;\n\npublic class A {\n    void run() {}\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, t.TempDir(), "ui", "projects", "--json")
	if err != nil {
		t.Fatalf("ui projects: %v\n%s", err, out)
	}
	var doc struct {
		Projects []struct {
			Path      string   `json:"path"`
			Languages []string `json:"languages"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	want := multirepo.CanonicalPath(root)
	for _, p := range doc.Projects {
		if multirepo.CanonicalPath(p.Path) == want {
			if !slices.Contains(p.Languages, "java") {
				t.Errorf("languages = %v, want java", p.Languages)
			}
			return
		}
	}
	t.Fatalf("%s is not listed:\n%s", root, out)
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestUIProjectsListsTheIndexedLanguages -count=1`
Expected: `FAIL ... languages = [], want java`.

- [ ] **Step 3: Record the languages** — `internal/multirepo/registry.go`, inside the matching-entry branch of `RecordIndexed` after `p.LastIndexedAt = entry.LastIndexedAt` (line 311):

```go
			if len(entry.Languages) > 0 {
				p.Languages = entry.Languages
			}
```

`internal/cli/index.go`: change the signature to
`func updateProjectRegistry(ctx context.Context, repoRoot, projectName, dbPath, gitRev string, langs []string)` and add `Languages: langs,` to the `ProjectEntry` literal. At line 226 pass `indexedLanguages(ctx, reg, current.ID)`; at line 583 pass `indexedLanguages(ctx, reg, run.ID)`. Add:

```go
// indexedLanguages names the run's code languages, most files first, at most
// five: the LANGS column of `ui projects`. Prose and data formats are left
// out, as status leaves them out of compiler coverage.
func indexedLanguages(ctx context.Context, reg *registry.Registry, runID int64) []string {
	counts, err := reg.LanguageCounts(ctx, runID)
	if err != nil {
		return nil
	}
	langs := make([]string, 0, len(counts))
	for l := range counts {
		if !documentLanguage[l] {
			langs = append(langs, l)
		}
	}
	sort.Slice(langs, func(i, j int) bool {
		if counts[langs[i]] != counts[langs[j]] {
			return counts[langs[i]] > counts[langs[j]]
		}
		return langs[i] < langs[j]
	})
	if len(langs) > 5 {
		langs = langs[:5]
	}
	return langs
}
```

Add `"sort"` to the imports if `index.go` lacks it.

- [ ] **Step 4: Run** `go test ./internal/cli ./internal/multirepo -run 'TestUIProjects|TestRecordIndexed|TestIndex' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/index.go internal/multirepo/registry.go internal/cli/ui_projects_langs_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "index: record the project's languages so ui projects can show them"
```

---

### Task 10: `handoff --json` is byte-deterministic (P-4)

**Files:**
- Modify: `internal/cli/handoff.go:75-79`
- Test: `internal/cli/handoff_exit_test.go` (append)

- [ ] **Step 1: Write the failing test**

```go
// P-4: the help says deterministic, and two runs differed in
// provenance.age_seconds alone. last_resolve_at already says when the index
// was built and does not move with the clock.
func TestHandoffJSONIsByteDeterministic(t *testing.T) {
	root := isolate(t)
	gitRepo(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "a.go": "package m\n\nfunc A() {}\n"})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	first, err := run(t, root, "handoff", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(first, "age_seconds") {
		t.Errorf("handoff --json carries a clock-dependent age_seconds:\n%s", first)
	}
	second, err := run(t, root, "handoff", "--json")
	if err != nil || second != first {
		t.Errorf("two runs differ (err %v)", err)
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestHandoffJSONIsByteDeterministic -count=1`
Expected: `FAIL ... carries a clock-dependent age_seconds`.

- [ ] **Step 3: Implement** — after `res, err := inv.Call(...)` and its error check (line 78):

```go
			if g.JSON && !res.IsError && len(res.Structured) > 0 {
				if res.Structured, err = stableHandoffJSON(res.Structured); err != nil {
					return err
				}
			}
```

and below `newHandoffCmd`:

```go
// stableHandoffJSON drops provenance.age_seconds, the one field that changes
// with the clock alone, so `handoff --json` is the same bytes for the same
// tree and index, as its help promises. provenance.last_resolve_at keeps
// when the index was built.
func stableHandoffJSON(raw json.RawMessage) (json.RawMessage, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("handoff: decode the answer: %w", err)
	}
	if p, ok := doc["provenance"].(map[string]any); ok {
		delete(p, "age_seconds")
	}
	return json.Marshal(doc)
}
```

`emitJSON` re-indents the map; Go sorts map keys, so the output is stable.

- [ ] **Step 4: Run** `go test ./internal/cli -run 'TestHandoff' -count=1` → `ok`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/handoff.go internal/cli/handoff_exit_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "handoff: drop the clock-dependent age_seconds from --json so it is byte-deterministic"
```

---

### Task 11: snake_case JSON keys on the registry rows (P-3, breaking)

**Files:**
- Modify: `internal/registry/query.go:14-25` (`SymbolHit`), `:75-102` (`EdgeHit`); `internal/registry/dataaccess.go:330-340` (`TableUsage`), `:395-406` (`Endpoint`); `internal/registry/configdeps.go:212-231` (`ConfigKeyUsage`)
- Create: `internal/cli/json_keys_test.go`

- [ ] **Step 1: Write the failing golden key test**

```go
package cli

import (
	"encoding/json"
	"regexp"
	"testing"
)

// P-3: symbols[].FilePath and callers[].SrcID beside index_revision. Every
// key in these documents is snake_case; this pins it.
var notSnake = regexp.MustCompile(`"[A-Za-z0-9_]*[A-Z][A-Za-z0-9_]*":`)

func TestCLIJSONKeysAreSnakeCase(t *testing.T) {
	q := queryFixture(t)
	a := apidbFixture(t)
	for _, tc := range []struct {
		root string
		args []string
	}{
		{q, []string{"symbol", "Save", "--json"}},
		{q, []string{"callers", "Save", "--json"}},
		{q, []string{"callees", "Settle", "--json"}},
		{a, []string{"api", "--json"}},
		{a, []string{"db", "--json"}},
		{a, []string{"config", "--json"}},
	} {
		out, err := run(t, tc.root, tc.args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", tc.args, err, out)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("%v: not JSON", tc.args)
		}
		if m := notSnake.FindAllString(out, 5); len(m) > 0 {
			t.Errorf("%v: keys not snake_case: %v", tc.args, m)
		}
	}
}
```

- [ ] **Step 2: Run and see it fail**

Run: `go test ./internal/cli -run TestCLIJSONKeysAreSnakeCase -count=1`
Expected: `FAIL ... [symbol Save --json]: keys not snake_case: ["ID": "Name": "FQN": ...]`.

- [ ] **Step 3: Add the tags** (field names, order and comments unchanged):

`SymbolHit`: `ID` `json:"symbol_id"`, `Name` `json:"name"`, `FQN` `json:"fqn"`, `Kind` `json:"kind"`, `FilePath` `json:"file_path"`, `StartLine` `json:"start_line"`, `EndLine` `json:"end_line"`, `Confidence` `json:"confidence"`, `Source` `json:"source"`, `Exported` `json:"exported"` (the names `capability.Symbol` already uses, `internal/capability/symbols.go:21-28`).

`EdgeHit`: `src_id`, `src_name`, `src_qualified`, `src_path`, `dst_id`, `dst_name`, `kind`, `confidence`, `source`, `detail`, `evidence_file`, `evidence_line`, `evidence_col`.

`Endpoint`: `symbol_id`, `signature`, `file_path`, `line`, `handler`, `handler_id`, `handler_path`, `detail`.

`TableUsage`: `symbol_id`, `table`, `declared`, `readers`, `writers`, `accesses`, `uncertain`.

`ConfigKeyUsage`: `symbol_id`, `name`, `file_path`, `line`, `secret`, `readers`, `declared` (`read_by` is already tagged).

- [ ] **Step 4: Find every other consumer**

Run: `grep -rnE '\.(FilePath|SrcID|SrcName|StartLine|DstName)\b' internal/portal/assets internal/studio/assets editors/vscode/src`
Expected: no output (checked 2026-11-30; repeat it, the portal changes often). Then run the whole suite, since MCP structured answers embed these types too:

Run: `go test ./... -count=1`
Expected: `ok` everywhere. A failure that compares a literal key (for example `"FilePath"`) is updated to the snake_case key; a failure anywhere else is a real regression and is fixed, not re-baselined.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/query.go internal/registry/dataaccess.go internal/registry/configdeps.go internal/cli/json_keys_test.go
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "registry: snake_case JSON keys for symbol, edge, endpoint, table and config rows"
```

---

### Task 12: CHANGELOG, help and the audit re-run

**Files:**
- Modify: `CHANGELOG.md` (the `## [1.1.0]` section: everything after 1.0.0 ships as 1.1.0; if the owner has opened `## [Unreleased]` by then, use that instead)

- [ ] **Step 1: CHANGELOG** — add:

```markdown
### Changed (breaking for JSON readers)
- **CLI JSON keys are snake_case.** `symbol`, `callers`, `callees`, `api`, `db` and `config` emitted Go field names (`FilePath`, `SrcID`, `StartLine`) beside `index_revision`. They now use `file_path`, `src_id`, `start_line` and so on, the names MCP answers already use.
- **`api`, `db` and `config` page at 50 rows.** JSON carries `total`, `truncated` and `page` (`offset`, `limit`, `returned`, `next_offset`, as MCP pages do); tables name the next `--offset`. `--limit 0` returns every row. On a large repository `config --json` was 16.8 MB.
- **`impact --json` summarises each changed symbol** (name, change kind, direct and indirect counts, risk) and caps `impacted` with `impacted_total`. `--detail` restores every seed's full report. `report pr --impact` reads both.
- **`doctor` exits 0 when checks only warn.** `--strict` makes a warning exit 1, for CI gates. Plain output ends with a summary line.
- **`symbol` exits 1 when no definition has the name**, as `callers` and `callees` do. `--fuzzy` with no match still exits 0.

### Fixed
- `policy check --json` printed text when the repository had no `policy:` block.
- `doctor` printed "at and 28 more" under a check with a cut list.
- `status` no longer waits for the working-tree comparison: it runs beside the other reads and, past 1.5 s, is reported as not measured (3.4 s → under 2 s on a 32,626-file repository).
- `ui attach` said "No hub is running" when a hub served on a port other than the configured one.
- `tool list` refused to run before the project was indexed, and its total counted only name, description and input schema; it now also reports the tokens `tools/list` sends (`total_wire_tokens`).
- `ui projects` showed `LANGS —` for every repository.
- `handoff --json` differed between runs in `provenance.age_seconds`; the field is dropped from the CLI answer (`last_resolve_at` remains).
```

- [ ] **Step 2: Full checks**

```bash
go vet ./...
go test ./... -count=1
go test ./internal/cli -race -count=1
golangci-lint run ./...
```

Expected: all pass, 0 lint issues.

- [ ] **Step 3: Re-run the audit matrix** (arm64 binary, both repositories)

```bash
GOARCH=arm64 go build -o .tmp/graphlume-audit/bin/graphlume-plan2 ./cmd/graphlume
A=.tmp/graphlume-audit
python3 $A/cli_matrix.py $A/bin/graphlume-plan2 pay-core $A/ws/pay-core $A/params-paycore.json $A/out/cli-pay-core-plan2.json
python3 $A/cli_matrix.py $A/bin/graphlume-plan2 pulse $A/ws/pulse $A/params-pulse.json $A/out/cli-pulse-plan2.json
```

Then check the acceptance criteria with:

```bash
python3 - <<'EOF'
import json
B = {  # id: (max est_tokens, expected exit, must be valid JSON)
 "impact-diff": (30000, 0, True), "api": (6000, 0, True), "db": (3000, 0, True),
 "config": (5000, 0, True), "policy-check": (None, 0, True),
 "neg-symbol-nonexistent": (None, 1, None), "neg-callers-nonexistent": (None, 1, None),
 "doctor": (None, 0, None), "handoff-json": (None, 0, True), "tool-list": (None, 0, True),
}
for ws in ("pay-core", "pulse"):
    rows = {r["id"]: r for r in json.load(open(f".tmp/graphlume-audit/out/cli-{ws}-plan2.json"))["results"]}
    for cid, (tok, code, valid) in B.items():
        r = rows[cid]; bad = []
        if tok and r["est_tokens"] > tok: bad.append(f"tokens {r['est_tokens']} > {tok}")
        if r["exit"] != code and not (cid == "impact-diff" and ws == "pulse"): bad.append(f"exit {r['exit']} != {code}")
        if valid and r["json_valid"] is False: bad.append("invalid JSON")
        if cid == "handoff-json" and not r["deterministic"]: bad.append("not deterministic")
        print(ws, cid, "OK" if not bad else "FAIL " + "; ".join(bad))
    print(ws, "status ms", rows["status"]["ms_median"])
EOF
```

Expected: every line `OK`; pulse `status ms` ≤ 2000. (`impact-diff` on pulse exited 1 in the audit for a reason outside this plan; its exit is not judged.)

- [ ] **Step 4: Spot checks the matrix does not make**

```bash
cd .tmp/graphlume-audit/ws/pulse
../../bin/graphlume-plan2 doctor | grep -c "at and"                                  # 0
../../bin/graphlume-plan2 doctor | tail -2                                            # summary + --strict hint
../../bin/graphlume-plan2 doctor --strict >/dev/null; echo $?                         # 1
../../bin/graphlume-plan2 symbol friendlyMessage --json | grep -c '"FilePath"'        # 0
../../bin/graphlume-plan2 tool list --profile minimal --json | python3 -c 'import json,sys;print(json.load(sys.stdin)["total_wire_tokens"])'   # within 5% of 3,509
../../bin/graphlume-plan2 tool list --project ../unindexed >/dev/null; echo $?        # 0
../../bin/graphlume-plan2 ui projects | grep -E "pay-core|pulse"                      # LANGS filled after one re-index of each
```

- [ ] **Step 5: Commit**

```bash
git add CHANGELOG.md
git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit -m "changelog: CLI output contracts (paging, impact summary, doctor --strict, snake_case keys)"
```

Do not push. Report the matrix output and the branch name to the owner.

---

## Acceptance criteria (tied to the audit evidence)

| ID | Audit evidence | Done when |
|---|---|---|
| C-4 | pay-core `impact-diff` 428,067 tokens; pulse `config` 4,201,607, `api` 273,390, `db` 75,944 | re-run: `impact-diff` ≤ 30,000, `api` ≤ 6,000, `config` ≤ 5,000, `db` ≤ 3,000 tokens, all `json_valid` |
| W-3 | `policy-check json_valid=false` on both | `json_valid=true`, exit 0 |
| W-4 | `neg-symbol-nonexistent` exit 0 vs `neg-callers-nonexistent` exit 1 | both exit 1; `symbol --help` states the rule |
| W-5 | pulse `doctor` exit 1, "at and 28 more", no summary | exit 0, `--strict` exit 1, summary present, no "at and" |
| W-10 | pulse `status` 3,371 ms | median ≤ 2,000 ms (arm64 build); `changed_since_index` still counted |
| W-15 | "No hub is running"; `tool list` refuses; `LANGS —` | Task 7-9 tests pass; spot checks in Task 12 Step 4 |
| P-3 | `symbols[].FilePath`, `callers[].SrcID` | `TestCLIJSONKeysAreSnakeCase` passes; CHANGELOG says breaking |
| P-4 | `handoff-json deterministic=false` (pulse) | `deterministic=true` on both |
| P-5 | estimate 2,800 vs 3,509 measured | `total_wire_tokens` within 5% of 3,509 on minimal/pulse |

## Self-review

- **Spec coverage.** C-4 (Tasks 1-2), W-3 (3), W-4 (4), W-5 (5), W-10 status part (6), W-15 three parts (7, 8, 9), P-3 (11), P-4 (10), P-5 (7). Backward compatibility is decided per change (section above) and recorded in CHANGELOG (Task 12). The portal-side halves of W-4 and C-3 are out of scope and named as such.
- **Deviation from the audit, stated.** W-10's suggested fix (counts from `run_stats`) was checked against the schema and a CPU profile and rejected: the triggers only invalidate, and the counts are 11% of the time. Task 6 targets the walk and the coverage query, which the profile names.
- **Placeholders.** None: every step names the file and lines, the test code, the command and the expected failure. The only conditional is Task 6 Step 7 (what to do if the 2.0 s target is missed), and it says what to record and to stop.
- **Type consistency.** `pageRows` returns `([]T, listPage)` and is used that way in Tasks 1 and 2. `renderDoctor` gains `strict bool` as its last parameter at all three call sites and in the test. `changedSinceIndexFn` has `changedSinceIndex`'s signature `(context.Context, *Global, *store.DB, int64) int`. `updateProjectRegistry` gains `langs []string` at both call sites. `impactSeedSummary.ChangeKind` is `acquiregit.ChangeKind`, the alias `impact_diff.go` already imports.
- **Shadowing.** `impactDiffSummary` relies on encoding/json preferring the shallower `seeds`/`impacted` field over the embedded `DiffReport` ones; Task 2's test decodes the summary back into `impact.DiffReport` to prove `report pr` still reads it.
- **Test isolation.** Every new test uses `isolate(t)` or a fixture built on it; `HOME` is the throwaway one from `TestMain`. The two tests that change package state (Task 6 stub, Task 8 `t.Setenv`) are not parallel and restore it in `t.Cleanup`.
- **Risk left open.** Task 6 shares the read-only pool between goroutines; `-race` in Step 6 is the check. Task 11 changes MCP structured output too (same types); the full `go test ./...` run is the check, and the CHANGELOG entry names it as breaking.
