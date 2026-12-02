# Hardening W0: Oracle, Baseline and Measurement Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the oracle every later hardening workstream is gated on (an extended digest, an incremental-equals-full equivalence harness with go/types on, a selection-superset check, mutation fuzzing with shrinking, crash injection at every write-transaction boundary, golden v7 fixtures, plan goldens for every `INDEXED BY` query), plus the measurement tools (`doctor --baseline` with a CI comparison mode, the root-cause-6 measurement, and a reader-age watchdog for the WAL pin).

**Architecture:** Nothing here changes what GraphLume writes or answers. The oracle is a new read-only digest (`registry.OracleDigest`) beside the unchanged `RegistryDigest`, test harnesses in `internal/pipeline`, and a context-carried `SelectionTrace` that the re-resolution selection writes to only when a caller asks. All runtime measurement lives in one optional `database/sql` connector wrapper in `internal/store` (`modernc.org/sqlite.NewConnector`, present in the pinned v1.56.0) that is installed only when a `GRAPHLUME_*` measurement variable is set; with none set, `store.Open` is byte-for-byte the path it is today. Baselines are JSON produced by `graphlume doctor --baseline` from a new pure package `internal/baseline`.

**Tech Stack:** Go 1.26 (toolchain go1.26.11), `modernc.org/sqlite` v1.56.0 (pinned, `go.mod:36`; `NewConnector` at `connector.go:65`), stdlib only (`database/sql/driver`, `go/ast`, `archive/tar`, `math/rand/v2`, native Go fuzzing). No new dependencies (README M19).

---

## Preconditions

1. **Clean tree.** At planning time the working tree had uncommitted changes in `internal/cli/{autoindex,index,root,watch}.go` and `internal/pipeline/{incremental,reresolve}.go`, plus new `internal/pipeline/{incremental_slices,incremental_slices_test,resolvebacklog}.go` (the resolve backlog, `ResolveCap`, parse-ahead). Every line number below for `internal/pipeline/incremental.go` and `internal/pipeline/reresolve.go` is from that working tree. Those changes belong to their owner and must be committed by them **before** W0 starts. If `git status --short internal/pipeline internal/cli` is not empty when a task starts, the executor stops and reports; it never commits or stashes someone else's work.
2. **Commits.** Every commit is authored by the repo default (Satyendra Singh <hi@satyendra.dev>), one line, `area: what changed for the user`, no `Co-Authored-By`, no AI attribution. Never push, tag or release.
3. **Known gaps are expected.** The oracle will find live bugs (README M8 predicts one). W0 records them, it does not fix them: a failing oracle case is added to `knownGaps` (Task 4) with a one-line reason and the workstream that owns the fix, so CI stays green and `GRAPHLUME_ORACLE_STRICT=1` shows every open gap.

## Corrections to the review

| # | Review statement | What the code says | What this plan does |
|---|---|---|---|
| C1 | "Extend the digest to reference outcomes and side tables" (README §5 step 1; solutions §3) | `RegistryDigest` is not only a test oracle. It is computed and stored by `CommitRun` (`internal/registry/registry.go:347`), published in index artifacts (`internal/cli/index_artifact.go:66,215`), compared by workspaces and federation (`internal/cli/workspace_sync.go:312`, `internal/cli/workspace_links.go:113`) and by `diffgraph` (`internal/diffgraph/snapshot.go:77`). Extending it in place changes every stored digest and adds a scan of ~2 M reference rows to every publish. | A separate `registry.OracleDigest` (version string `registry-oracle/v1`) with per-section digests. `RegistryDigest` v1 is left unchanged. |
| C2 | (implicit) the existing digest covers the symbol and edge content | `digest.go:135-205` omits `symbols.param_count`, `symbols.return_type`, `symbols.flags`, `edges.prior_confidence`, `edges.prior_source` and `files.detected_by`. Two runs that differ only in a symbol's parameter count have the same `RegistryDigest`. | The oracle hashes every column; a completeness test fails when a future migration adds a column no section hashes. Task 1 pins the v1 gap in a test. |
| C3 | G2: "incremental == full … with go/types and SCIP restore on" | `RestoreCompilerProof` by design restores only edges whose source document is fresh and whose target is in a replaced file (`internal/pipeline/compilerrestore.go:31-46`; `internal/resolve/scipimport/import.go:441-458`). Proof evidenced in an edited file is not restored until the next indexer run. Strict equality with a full index proven by a fresh index fails by construction. | Go/types tier: strict equality. SCIP tier: equality on everything not owned by an edited file (`OracleOptions.ExcludeFiles`), plus the caller-to-target exact edge the restore exists for. The gap inside edited files is G4's "proof restored within X minutes", measured later, not asserted here. |
| C4 | Selection superset "Changed(full) ⊆ Selected(incremental)" checked in the same runs as the `Root`-set equivalence | With `Root` set, `CheckGoTypes` re-judges calls in every Go file of the module whether or not the selection chose them, so a file can change outcome without being selected, legitimately. | The superset check runs on the heuristic tier (`Root` empty); equivalence runs on both tiers. |
| C5 | Research item 1: Changed = "files whose reference outcomes differ" | A target identity that includes the target's line makes every caller "change" when a body edit above the target shifts lines, which would falsely flag the stable-id work (README §4.1) as unsound. | A reference's target is hashed as (path, fqn, kind, ordinal among same path/fqn/kind ordered by position), not by line. |
| C6 | Pinned test cited as `reresolve_equivalence_test.go:432-447` | `TestIncrementalReResolvesOnlyWhatChanged` is at lines 433-448. | Line cite only. |
| C7 | `INDEXED BY` sites (README §2.8: "25 … dst 14, src 7, evidence 3, conf 1") | That count is edges only. Over non-test `internal/` string literals there are 47 named hints on 12 indexes in 19 files plus one dynamic hint (`internal/graph/neighbours.go:160`); four more matches are in comments. This agrees with `research/storage.md` §2. | The plan audit covers all of them, found by parsing Go string literals, not by grep. |

## File map

| File | Status | Task | Responsibility |
|---|---|---|---|
| `internal/registry/oracle.go` | create | 1 | `OracleDigest`, `OracleRows`, `OracleSectionNames`, section table |
| `internal/registry/oracle_test.go` | create | 1 | order/id independence, coverage of outcomes, completeness over schema |
| `internal/registry/oracle_outcomes.go` | create | 2 | `ReferenceOutcomesByFile`, `ChangedReferenceFiles` |
| `internal/registry/oracle_outcomes_test.go` | create | 2 | per-file outcome digests, line-shift stability |
| `internal/pipeline/selectiontrace.go` | create | 3 | `SelectionTrace`, `WithSelectionTrace` |
| `internal/pipeline/selectiontrace_test.go` | create | 3 | trace accounts for every re-resolved file |
| `internal/pipeline/reresolve.go` | modify | 3 | every `sel.add` becomes `sel.from(ctx, rule, …)` |
| `internal/pipeline/oracle_test.go` | create | 4 | harness helpers: full/incremental builds, compare, superset, precision report, replay driver |
| `internal/pipeline/oracle_gaps_test.go` | create | 4 | `knownGaps`, `oracleFail`, `oraclePass`, strict mode |
| `internal/pipeline/oracle_histories_test.go` | create | 4 | in-repo histories, `TestOracleHistories` |
| `internal/pipeline/oracle_shrink_test.go` | create | 5 | generic `ddmin` and its test |
| `internal/pipeline/oracle_git_test.go` | create | 5 | `git rev-list`/`git archive` replay, `TestOracleGitReplay`, driver test |
| `scripts/oracle-replay.sh` | create | 5 | run the git replay over named repositories |
| `internal/pipeline/oracle_scip_test.go` | create | 6 | SCIP restore tier |
| `internal/pipeline/oracle_model_test.go` | create | 7 | Java program model, renderer, edit classes |
| `internal/pipeline/oracle_mutation_test.go` | create | 8 | `TestOracleEditClasses`, `FuzzOracleEditClasses`, model shrinker |
| `internal/store/observe.go` | create | 9 | measurement connector, `GRAPHLUME_TXSTATS` |
| `internal/store/observe_test.go` | create | 9 | write-transaction records |
| `internal/store/sqlite.go` | modify | 9 | `Open` uses `openSQL`; `DB.obs`; `DB.Close` |
| `internal/store/crashpoint.go` | create | 10 | `GRAPHLUME_CRASHPOINT`, `CrashExitCode` |
| `internal/store/crashpoint_test.go` | create | 10 | list mode, firing pre/post commit |
| `internal/pipeline/crash_test.go` | create | 11 | subprocess crash harness and recovery oracle |
| `internal/store/watchdog.go` | create | 12 | `GRAPHLUME_READER_WATCHDOG` |
| `internal/store/watchdog_test.go` | create | 12 | long reader is logged with its stack |
| `internal/store/sqlcapture.go` | create | 13 | `GRAPHLUME_SQL_CAPTURE` |
| `internal/store/planaudit_test.go` | create | 13 | `EXPLAIN QUERY PLAN` goldens, site inventory, coverage |
| `internal/store/testdata/planaudit/{queries.jsonl,plans.golden,sites.golden,uncovered.golden}` | generate | 13 | captured corpus and goldens |
| `scripts/planaudit-capture.sh` | create | 13 | capture and regenerate |
| `internal/pipeline/golden_v7_test.go` | create | 14 | generator and migrate-forward test |
| `internal/pipeline/testdata/golden/v7/{mixed,incremental}.{db,json}` | generate | 14 | frozen v7 indexes and manifests |
| `internal/baseline/baseline.go` | create | 15 | types, collectors, `Compare` |
| `internal/baseline/baseline_test.go` | create | 15 | collectors and comparison |
| `internal/cli/doctor_baseline.go` | create | 16 | `doctor --baseline` and `--compare-to` |
| `internal/cli/doctor_baseline_test.go` | create | 16 | CLI behaviour and exit code |
| `internal/cli/commands.go` | modify | 16 | register the flags, dispatch |
| `docs/CLI.md`, `docs/reference/cli.md` | modify | 16 | flag rows |
| `internal/cli/enrich_lockwait.go` | create | 17 | lock-wait log lines, retries override |
| `internal/cli/enrich_lockwait_test.go` | create | 17 | each attempt is logged |
| `internal/cli/enrich.go` | modify | 17 | `lockIndexRetrying` records waits; steps record join counts |
| `internal/enrich/state.go` | modify | 17 | `Step` join and language fields |
| `internal/baseline/coverage.go` | create | 18 | coverage decomposition and the RC6 decision rule |
| `internal/baseline/coverage_test.go` | create | 18 | decomposition and decision rule |
| `internal/baseline/rc6verdict/main.go` | create | 18 | verdict from A/B/C baselines |
| `internal/pipeline/langfamily.go` | create | 18 | exported `LanguageFamily` |
| `scripts/bench/baseline.sh`, `scripts/bench/rc6-measure.sh` | create | 15, 18 | measurement drivers |
| `.github/workflows/ci.yml`, `docs/development.md` | modify | 19 | deep gates, how to run the oracle |

## Dependency order

```
T1 ─► T2 ─┐
T3 ───────┴─► T4 ─► T5 ─► T8 (also needs T7)
              T4 ─► T6
T7
T9 ─► T10 ─► T11 (also needs T1, T4, T5) ─► T14 (also needs T1, T4)
      T10 ─► T12 ─► T13          (T10, T12, T13 all edit store/observe.go: run in this order)
T9 ─► T15 ─► T16 ─► T18 (also needs T17)
T17
T1..T18 ─► T19
```

Lanes that can run in parallel from the start: {T1 → T2}, {T3}, {T7}, {T9 → T10 → T12 → T13}, {T17}. T15 needs only T9's record format, which this document fixes, so it may start as soon as T9 lands.

---

## Task 1: `registry.OracleDigest`, a digest over every fact a run holds

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/digest.go` (all; reuse `hashStr`, `hashInt`, `queryer`), `internal/registry/digest_test.go:1-110`, `internal/registry/registry_test.go:24-140` (`newTestRegistry`, `writeContent`, `fileSpec`), `internal/store/migrations/0001_schema.sql:262-560` (reference and side tables).
- Do not touch: `internal/registry/digest.go` (the v1 digest stays as it is), any migration.
- Done when: `go test ./internal/registry/ -run 'TestOracle' -count=1` passes and `go vet ./... && go test -race ./internal/registry/...` passes.

**Files:**
- Create: `internal/registry/oracle.go`
- Create: `internal/registry/oracle_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/registry/oracle_test.go`:

```go
package registry

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// oracleRun writes richContent into a fresh run, files in the given order.
func oracleRun(t *testing.T, r *Registry, order []int) (int64, map[string]int64) {
	t.Helper()
	files, edges := richContent()
	run, err := r.BeginRun(context.Background(), "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, permute(files, order), edges)
	return run.ID, ids
}

// addRef inserts one reference row; target 0 means unbound.
func addRef(t *testing.T, r *Registry, runID int64, path, name string, line int, resolution string, target int64) {
	t.Helper()
	ctx := context.Background()
	var fileID int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT id FROM files WHERE index_run_id = ? AND path = ?`, runID, path).Scan(&fileID); err != nil {
		t.Fatalf("file %s: %v", path, err)
	}
	var tgt any
	if target != 0 {
		tgt = target
	}
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, resolution, resolved_symbol_id)
		VALUES (?, ?, ?, 'reference.call', ?, ?, ?)`, runID, fileID, name, line, resolution, tgt); err != nil {
		t.Fatalf("insert reference: %v", err)
	}
}

func oracleOf(t *testing.T, r *Registry, runID int64, opts OracleOptions) OracleResult {
	t.Helper()
	res, err := r.OracleDigest(context.Background(), runID, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestOracleDigestIgnoresOrderAndIDs: two runs in one database hold the same
// content written in a different order, so every row id differs.
func TestOracleDigestIgnoresOrderAndIDs(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := oracleRun(t, r, []int{0, 1, 2})
	addRef(t, r, a, "internal/a.go", "updateStatus", 11, "resolved", ia["internal/b.go#updateStatus"])
	addRef(t, r, a, "web/c.ts", "missing", 9, "unresolved", 0)

	b, ib := oracleRun(t, r, []int{2, 0, 1})
	addRef(t, r, b, "web/c.ts", "missing", 9, "unresolved", 0)
	addRef(t, r, b, "internal/a.go", "updateStatus", 11, "resolved", ib["internal/b.go#updateStatus"])

	da, db := oracleOf(t, r, a, OracleOptions{}), oracleOf(t, r, b, OracleOptions{})
	if da.Digest != db.Digest {
		t.Fatalf("same content, different digests; sections differing: %v", da.Diff(db))
	}
	if da.Rows["references"] != 2 || da.Rows["edges"] != 4 || da.Rows["files"] != 3 {
		t.Fatalf("rows = %v, want 2 references, 4 edges, 3 files", da.Rows)
	}
}

// TestOracleDigestCoversReferenceOutcomes: the v1 digest cannot see a
// reference's outcome; the oracle must, and must name the section.
func TestOracleDigestCoversReferenceOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, r *Registry, run int64, ids map[string]int64)
	}{
		{"unresolved instead of resolved", func(t *testing.T, r *Registry, run int64, ids map[string]int64) {
			addRef(t, r, run, "internal/a.go", "updateStatus", 11, "unresolved", 0)
		}},
		{"bound to another definition", func(t *testing.T, r *Registry, run int64, ids map[string]int64) {
			addRef(t, r, run, "internal/a.go", "updateStatus", 11, "resolved", ids["internal/a.go#helper"])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newTestRegistry(t)
			a, ia := oracleRun(t, r, []int{0, 1, 2})
			addRef(t, r, a, "internal/a.go", "updateStatus", 11, "resolved", ia["internal/b.go#updateStatus"])
			b, ib := oracleRun(t, r, []int{0, 1, 2})
			tc.mutate(t, r, b, ib)
			da, db := oracleOf(t, r, a, OracleOptions{}), oracleOf(t, r, b, OracleOptions{})
			if got := da.Diff(db); !slices.Equal(got, []string{"references"}) {
				t.Fatalf("sections differing = %v, want exactly [references]", got)
			}
			if rd, _ := r.RegistryDigest(context.Background(), a); rd == "" {
				t.Fatal("registry digest empty")
			}
		})
	}
}

// TestOracleDigestCoversSymbolFieldsTheRegistryDigestOmits pins correction C2:
// RegistryDigest v1 does not hash param_count; the oracle does.
func TestOracleDigestCoversSymbolFieldsTheRegistryDigestOmits(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	a, _ := oracleRun(t, r, []int{0, 1, 2})
	b, _ := oracleRun(t, r, []int{0, 1, 2})
	if _, err := r.db.ExecContext(ctx,
		`UPDATE symbols SET param_count = 3 WHERE index_run_id = ? AND fqn = 'internal/a.go#helper'`, b); err != nil {
		t.Fatal(err)
	}
	if got := oracleOf(t, r, a, OracleOptions{}).Diff(oracleOf(t, r, b, OracleOptions{})); !slices.Contains(got, "symbols") {
		t.Fatalf("oracle sections differing = %v, want symbols among them", got)
	}
	ra, _ := r.RegistryDigest(ctx, a)
	rb, _ := r.RegistryDigest(ctx, b)
	if ra != rb {
		t.Fatal("RegistryDigest v1 now covers param_count: update correction C2 and this test")
	}
}

// TestOracleExcludeFilesDropsEverythingAFileOwns: with internal/a.go excluded,
// a change to one of its references is invisible, and so are its edges.
func TestOracleExcludeFilesDropsEverythingAFileOwns(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := oracleRun(t, r, []int{0, 1, 2})
	addRef(t, r, a, "internal/a.go", "updateStatus", 11, "resolved", ia["internal/b.go#updateStatus"])
	b, _ := oracleRun(t, r, []int{0, 1, 2})
	addRef(t, r, b, "internal/a.go", "updateStatus", 11, "unresolved", 0)
	opts := OracleOptions{ExcludeFiles: map[string]bool{"internal/a.go": true}}
	da, db := oracleOf(t, r, a, opts), oracleOf(t, r, b, opts)
	if da.Digest != db.Digest {
		t.Fatalf("excluded file still visible in %v", da.Diff(db))
	}
	if da.Rows["references"] != 0 || da.Rows["edges"] != 1 {
		t.Fatalf("rows = %v: want a.go's reference and its three evidenced edges left out", da.Rows)
	}
}

func TestOracleSkipSections(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, _ := oracleRun(t, r, []int{0, 1, 2})
	res := oracleOf(t, r, a, OracleOptions{SkipSections: map[string]bool{"files_fts": true}})
	if _, ok := res.Sections["files_fts"]; ok {
		t.Fatal("skipped section still reported")
	}
	if _, ok := res.Sections["files"]; !ok {
		t.Fatal("files section missing")
	}
}

// TestOracleCoversEveryTable is the guard for future migrations: a table or a
// column that no section hashes and no list excuses fails here, so whoever adds
// one decides whether it is a fact, a derived table, or bookkeeping.
func TestOracleCoversEveryTable(t *testing.T) {
	_, db := newTestRegistry(t)
	ctx := context.Background()
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, n)
	}
	_ = rows.Close()

	covered := map[string]bool{}
	hashed := map[string]map[string]bool{} // table -> columns some section hashes
	for _, s := range oracleSections {
		for _, c := range s.covers {
			covered[c] = true
		}
		if s.table == "" {
			continue
		}
		covered[s.table] = true
		if hashed[s.table] == nil {
			hashed[s.table] = map[string]bool{}
		}
		for _, c := range s.cols {
			hashed[s.table][c.name] = true
		}
	}
	for _, name := range tables {
		if covered[name] || oracleIgnoredTables[name] != "" ||
			strings.HasPrefix(name, "files_fts_") || strings.HasPrefix(name, "defs_fts_") {
			continue
		}
		t.Errorf("table %s is in the schema but in no oracle section and not in oracleIgnoredTables: classify it", name)
	}
	for table, cols := range hashed {
		if !slices.Contains(tables, table) {
			t.Errorf("oracle section reads table %s, which the schema does not have", table)
			continue
		}
		info, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			t.Fatal(err)
		}
		for info.Next() {
			var col string
			if err := info.Scan(&col); err != nil {
				t.Fatal(err)
			}
			if cols[col] || slices.Contains(oracleIgnoredColumns["*"], col) || slices.Contains(oracleIgnoredColumns[table], col) {
				continue
			}
			t.Errorf("column %s.%s is hashed by no oracle section and not in oracleIgnoredColumns", table, col)
		}
		_ = info.Close()
	}
}
```

- [ ] **Step 2: Run the tests to see them fail**

Run: `go test ./internal/registry/ -run 'TestOracle' -count=1`
Expected: FAIL to compile, `undefined: OracleOptions`, `undefined: OracleResult`, `r.OracleDigest undefined`, `undefined: oracleSections`.

- [ ] **Step 3: Implement**

Create `internal/registry/oracle.go`:

```go
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// oracleDigestVersion prefixes every oracle digest and every section digest.
// Bump it when any section's field set or encoding changes.
const oracleDigestVersion = "github.com/satyendrakumarsingh/graphlume/registry-oracle/v1"

// OracleOptions narrows what OracleDigest covers.
type OracleOptions struct {
	// ExcludeFiles leaves out every row a listed file owns: the file's own row,
	// its symbols, references, imports and side-table rows, and every edge
	// whose evidence is in it.
	ExcludeFiles map[string]bool
	// SkipSections leaves whole sections out, by name (OracleSectionNames).
	SkipSections map[string]bool
}

// OracleResult is an oracle digest and the per-section digests it is made of.
type OracleResult struct {
	Digest   string
	Sections map[string]string
	Rows     map[string]int
}

// Diff names the sections whose digests differ between a and b, sorted. A
// section present in only one of them counts as differing.
func (a OracleResult) Diff(b OracleResult) []string {
	var out []string
	for name, d := range a.Sections {
		if b.Sections[name] != d {
			out = append(out, name)
		}
	}
	for name := range b.Sections {
		if _, ok := a.Sections[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// OracleDigest is the equivalence oracle: a stable sha256 over everything one
// run holds, the facts the v1 RegistryDigest covers plus reference outcomes,
// every side table and the derived tables, each as a section of its own so a
// mismatch names what differs.
//
// It is not RegistryDigest and never replaces it: that digest is stored at
// publish and compared across machines (correction C1 in
// docs/superpowers/plans/2026-12-02-hardening-w0-oracle.md). This one is read
// by tests and measurement only, and costs a full scan of the run.
//
// The same three properties as RegistryDigest hold: rows are read in a total
// order over the hashed values; row ids are replaced by content identity (a
// file by its path, a symbol by path, fqn and position, a deployment unit by
// path, name and line); timestamps are not read. Every value is hashed
// length-prefixed.
func (r *Registry) OracleDigest(ctx context.Context, runID int64, opts OracleOptions) (OracleResult, error) {
	res := OracleResult{Sections: map[string]string{}, Rows: map[string]int{}}
	total := sha256.New()
	hashStr(total, oracleDigestVersion)
	for _, sec := range oracleSections {
		if opts.SkipSections[sec.name] {
			continue
		}
		h := sha256.New()
		hashStr(h, oracleDigestVersion)
		hashStr(h, sec.name)
		n := 0
		err := oracleScan(ctx, r.db, sec, runID, opts, func(vals []string) {
			n++
			hashInt(h, int64(len(vals)))
			for _, v := range vals {
				hashStr(h, v)
			}
		})
		if err != nil {
			return OracleResult{}, err
		}
		d := hex.EncodeToString(h.Sum(nil))
		res.Sections[sec.name] = d
		res.Rows[sec.name] = n
		hashStr(total, sec.name)
		hashStr(total, d)
	}
	res.Digest = hex.EncodeToString(total.Sum(nil))
	return res, nil
}

// OracleRows returns one section's rows, each as its hashed values joined by
// " | ", in hash order. For showing what differs, never for comparing.
func (r *Registry) OracleRows(ctx context.Context, runID int64, section string, opts OracleOptions) ([]string, error) {
	for _, sec := range oracleSections {
		if sec.name != section {
			continue
		}
		var out []string
		err := oracleScan(ctx, r.db, sec, runID, opts, func(vals []string) {
			out = append(out, strings.Join(vals, " | "))
		})
		return out, err
	}
	return nil, fmt.Errorf("registry: no oracle section %q", section)
}

// OracleSectionNames lists the sections: core ones hold facts an incremental
// pass must reproduce exactly; derived ones are recomputed summaries whose
// incremental rule is still open (README M15).
func OracleSectionNames() (core, derived []string) {
	for _, s := range oracleSections {
		if s.derived {
			derived = append(derived, s.name)
		} else {
			core = append(core, s.name)
		}
	}
	return core, derived
}

type oracleColKind int

const (
	ocPlain  oracleColKind = iota // hashed as its text value
	ocFile                        // a files.id: hashed as the file's path
	ocSymbol                      // a symbols.id: hashed as path, fqn, start line, start column
	ocUnit                        // an infra_units.id: hashed as path, name, start line
)

type oracleCol struct {
	name string
	kind oracleColKind
}

// oc builds a column list: "file:x", "sym:x" and "unit:x" mark id columns.
func oc(spec ...string) []oracleCol {
	out := make([]oracleCol, len(spec))
	for i, s := range spec {
		switch {
		case strings.HasPrefix(s, "file:"):
			out[i] = oracleCol{strings.TrimPrefix(s, "file:"), ocFile}
		case strings.HasPrefix(s, "sym:"):
			out[i] = oracleCol{strings.TrimPrefix(s, "sym:"), ocSymbol}
		case strings.HasPrefix(s, "unit:"):
			out[i] = oracleCol{strings.TrimPrefix(s, "unit:"), ocUnit}
		default:
			out[i] = oracleCol{s, ocPlain}
		}
	}
	return out
}

// rawOwner marks a raw section whose first selected column is the owning path.
const rawOwner = "#0"

type oracleSection struct {
	name    string
	table   string
	derived bool
	cols    []oracleCol
	// owner is the column whose file decides OracleOptions.ExcludeFiles; ""
	// means the section is never filtered.
	owner string
	// raw replaces the generated query: TEXT columns only, run id as ?1, a
	// total ORDER BY. covers names the tables it reads.
	raw    string
	covers []string
}

var oracleSections = []oracleSection{
	// Core: facts.
	{name: "files", table: "files", owner: "path",
		cols: oc("path", "language", "content_hash", "size_bytes", "parse_status", "parse_error", "detected_by")},
	{name: "symbols", table: "symbols", owner: "file_id",
		cols: oc("file:file_id", "fqn", "start_line", "start_col", "kind", "name", "end_line", "end_col",
			"signature", "doc", "exported", "confidence", "source", "param_count", "return_type", "flags")},
	{name: "edges", table: "edges", owner: "evidence_file",
		cols: oc("sym:src_id", "sym:dst_id", "kind", "confidence", "evidence_file", "evidence_line", "evidence_col", "source", "detail")},
	{name: "references", table: "symbol_references", owner: "file_id",
		cols: oc("file:file_id", "name", "kind", "receiver", "receiver_kind", "start_line", "start_col", "end_line", "end_col",
			"arg_count", "sym:resolved_symbol_id", "resolution", "resolution_source", "external", "value_line", "value_col", "reassigns", "flags")},
	{name: "imports", table: "file_imports", owner: "file_id", cols: oc("file:file_id", "path", "alias", "start_line")},
	{name: "table_accesses", table: "table_accesses", owner: "file_id",
		cols: oc("file:file_id", "table_name", "access", "verb", "sym:src_symbol_id", "start_line", "certain", "sym:bound_symbol_id", "binding")},
	{name: "config_usages", table: "config_usages", owner: "file_id",
		cols: oc("file:file_id", "key_name", "mechanism", "sym:src_symbol_id", "start_line", "sym:bound_symbol_id", "binding")},
	{name: "client_calls", table: "client_calls", owner: "file_id",
		cols: oc("file:file_id", "method", "path", "client", "sym:src_symbol_id", "start_line", "dynamic", "confidence", "sym:bound_symbol_id", "binding")},
	{name: "infra_units", table: "infra_units", owner: "file_id",
		cols: oc("file:file_id", "sym:symbol_id", "name", "unit_type", "format", "image", "build_context", "dockerfile", "final", "start_line")},
	{name: "infra_ports", table: "infra_ports", owner: "unit_id",
		cols: oc("unit:unit_id", "container_port", "published_port", "protocol", "name", "raw", "start_line")},
	{name: "infra_keys", table: "infra_keys", owner: "file_id",
		cols: oc("file:file_id", "unit:unit_id", "key_set", "key_set_type", "sym:symbol_id", "name", "from_source", "ref", "secret", "start_line")},
	{name: "infra_env_from", table: "infra_env_from", owner: "unit_id",
		cols: oc("unit:unit_id", "kind", "name", "prefix", "optional", "start_line")},
	{name: "infra_limits", table: "infra_limits", owner: "unit_id", cols: oc("unit:unit_id", "resource", "request_qty", "limit_qty")},
	{name: "infra_problems", table: "infra_problems", owner: "file_id", cols: oc("file:file_id", "format", "reason", "start_line")},
	{name: "generated_from", table: "generated_from", owner: "file_id",
		cols: oc("file:file_id", "ordinal", "generator", "source_path", "marker_line", "source_line")},
	{name: "schema_columns", table: "schema_columns", owner: "file_id",
		cols: oc("file:file_id", "table_name", "column_name", "data_type", "origin", "operation", "framework", "confidence", "caveat", "start_line")},
	{name: "files_fts", owner: rawOwner, covers: []string{"files_fts", "files_fts_map"}, raw: `
		SELECT f.path, COALESCE(x.path,''), COALESCE(x.content,''), COALESCE(x.expanded,'')
		  FROM files_fts_map m
		  JOIN files f ON f.id = m.file_id
		  JOIN files_fts x ON x.rowid = m.fts_rowid
		 WHERE f.index_run_id = ?1
		 ORDER BY 1, 2, 3, 4`},

	// Derived: recomputed summaries and provenance.
	{name: "edge_priors", table: "edges", derived: true, owner: "evidence_file",
		cols: oc("sym:src_id", "sym:dst_id", "kind", "evidence_file", "evidence_line", "evidence_col", "prior_confidence", "prior_source")},
	{name: "reference_priors", table: "symbol_references", derived: true, owner: "file_id",
		cols: oc("file:file_id", "name", "kind", "start_line", "start_col", "prior_resolution")},
	{name: "file_edges", table: "file_edges", derived: true, owner: "src_file_id",
		cols: oc("file:src_file_id", "file:dst_file_id", "kind", "confidence", "n")},
	{name: "file_symbols", table: "file_symbols", derived: true, owner: "file_id", cols: oc("file:file_id", "n")},
	{name: "dep_file_dirs", table: "dep_file_dirs", derived: true, owner: "file_id", cols: oc("file:file_id", "dir", "is_test")},
	{name: "dep_dir_edges", table: "dep_dir_edges", derived: true, cols: oc("src_dir", "dst_dir", "rank_all", "rank_nontest")},
	{name: "dep_file_out", table: "dep_file_out", derived: true, owner: "file_id", cols: oc("file:file_id", "edges")},
	{name: "dep_symbol_fanout", table: "dep_symbol_fanout", derived: true, owner: "src_id",
		cols: oc("sym:src_id", "n_low", "n_medium", "n_high", "n_exact")},
	{name: "run_stats", table: "run_stats", derived: true, cols: oc("valid", "by_compiler", "unreferenced")},
	{name: "run_language_stats", table: "run_language_stats", derived: true,
		cols: oc("language", "files", "definitions", "relationships", "hierarchy", "total", "resolved", "ambiguous", "unresolved", "ignored", "pending")},
	{name: "compiler_coverage", table: "compiler_coverage", derived: true, owner: "file_id", cols: oc("file:file_id", "tool")},
	{name: "coverage_files", table: "coverage_files", derived: true, owner: "path", cols: oc("path", "content_hash")},
	{name: "coverage_imports", table: "coverage_imports", derived: true,
		cols: oc("content_hash", "format", "git_revision", "files_matched", "files_unmatched")},
	{name: "symbol_coverage", table: "symbol_coverage", derived: true, owner: "symbol_id",
		cols: oc("sym:symbol_id", "covered_lines", "total_lines", "max_hits")},
	{name: "symbol_embeddings", derived: true, owner: rawOwner, covers: []string{"symbol_embeddings"}, raw: `
		SELECT sf.path, s.fqn, CAST(s.start_line AS TEXT), CAST(s.start_col AS TEXT), hex(e.text_hash)
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files sf ON sf.id = s.file_id
		 WHERE s.index_run_id = ?1
		 ORDER BY 1, 2, 3, 4, 5`},
}

// oracleIgnoredTables are schema tables no section reads, each with the reason.
// FTS5 shadow tables (files_fts_*, defs_fts_*) are excused by prefix.
var oracleIgnoredTables = map[string]string{
	"index_runs":        "run bookkeeping: ids, timestamps, counters and the stored registry digest",
	"schema_migrations": "schema bookkeeping, identical for every index one binary writes",
	"deferred_schema":   "indexes and triggers a bulk load set aside; empty once a run is published",
	"file_rollup_dirty": "a work queue the rollup drains; its rows are not facts",
	"defs_fts":          "contentless: the text cannot be read back; it is rebuilt from files_fts",
	"semantic_meta":     "model settings, not facts about the repository",
	"invariants":        "written by people (graphlume invariants), not by indexing",
}

// oracleIgnoredColumns are columns of section tables no section hashes. "*"
// applies to every table.
var oracleIgnoredColumns = map[string][]string{
	"*":                {"id", "index_run_id"},
	"files":            {"mod_time_unix"},
	"run_stats":        {"computed_unix"},
	"coverage_imports": {"imported_unix"},
}

// build returns the section's query and the index of the owner path among
// the selected columns (-1 when the section is never filtered).
func (s oracleSection) build() (string, int) {
	if s.raw != "" {
		if s.owner == rawOwner {
			return s.raw, 0
		}
		return s.raw, -1
	}
	var sel, joins []string
	owner := -1
	for i, c := range s.cols {
		if c.name == s.owner {
			owner = len(sel)
		}
		switch c.kind {
		case ocPlain:
			sel = append(sel, fmt.Sprintf("COALESCE(CAST(t.%s AS TEXT),'')", c.name))
		case ocFile:
			a := fmt.Sprintf("f%d", i)
			joins = append(joins, fmt.Sprintf("LEFT JOIN files %s ON %s.id = t.%s", a, a, c.name))
			sel = append(sel, fmt.Sprintf("COALESCE(%s.path,'')", a))
		case ocSymbol:
			sa, fa := fmt.Sprintf("s%d", i), fmt.Sprintf("sf%d", i)
			joins = append(joins, fmt.Sprintf("LEFT JOIN symbols %s ON %s.id = t.%s LEFT JOIN files %s ON %s.id = %s.file_id",
				sa, sa, c.name, fa, fa, sa))
			sel = append(sel,
				fmt.Sprintf("COALESCE(%s.path,'')", fa),
				fmt.Sprintf("COALESCE(%s.fqn,'')", sa),
				fmt.Sprintf("COALESCE(CAST(%s.start_line AS TEXT),'')", sa),
				fmt.Sprintf("COALESCE(CAST(%s.start_col AS TEXT),'')", sa))
		case ocUnit:
			ua, fa := fmt.Sprintf("u%d", i), fmt.Sprintf("uf%d", i)
			joins = append(joins, fmt.Sprintf("LEFT JOIN infra_units %s ON %s.id = t.%s LEFT JOIN files %s ON %s.id = %s.file_id",
				ua, ua, c.name, fa, fa, ua))
			sel = append(sel,
				fmt.Sprintf("COALESCE(%s.path,'')", fa),
				fmt.Sprintf("COALESCE(%s.name,'')", ua),
				fmt.Sprintf("COALESCE(CAST(%s.start_line AS TEXT),'')", ua))
		}
	}
	order := make([]string, len(sel))
	for i := range sel {
		order[i] = strconv.Itoa(i + 1)
	}
	q := "SELECT " + strings.Join(sel, ", ") + " FROM " + s.table + " t " + strings.Join(joins, " ") +
		" WHERE t.index_run_id = ?1 ORDER BY " + strings.Join(order, ", ")
	return q, owner
}

// oracleScan calls fn with each row of sec, in hash order, after the
// ExcludeFiles filter. A section whose table the schema lacks has no rows.
func oracleScan(ctx context.Context, q queryer, sec oracleSection, runID int64, opts OracleOptions, fn func([]string)) error {
	tables := sec.covers
	if sec.table != "" {
		tables = []string{sec.table}
	}
	for _, t := range tables {
		var n int
		if err := q.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, t).Scan(&n); err != nil {
			return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
		}
		if n == 0 {
			return nil
		}
	}
	query, owner := sec.build()
	rows, err := q.QueryContext(ctx, query, runID)
	if err != nil {
		return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
	}
	vals := make([]string, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("registry: oracle %s: scan: %w", sec.name, err)
		}
		if owner >= 0 && opts.ExcludeFiles[vals[owner]] {
			continue
		}
		fn(vals)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("registry: oracle %s: %w", sec.name, err)
	}
	return nil
}
```

- [ ] **Step 4: Run the tests to see them pass**

Run: `go test ./internal/registry/ -run 'TestOracle' -count=1 -v`
Expected: PASS for `TestOracleDigestIgnoresOrderAndIDs`, both subtests of `TestOracleDigestCoversReferenceOutcomes`, `TestOracleDigestCoversSymbolFieldsTheRegistryDigestOmits`, `TestOracleExcludeFilesDropsEverythingAFileOwns`, `TestOracleSkipSections`, `TestOracleCoversEveryTable`.

If `TestOracleExcludeFilesDropsEverythingAFileOwns` reports a different `edges` count, read `richContent()` (`digest_test.go:36-72`): it has four edges, three evidenced in `internal/a.go`. If `TestOracleCoversEveryTable` names a table or column, classify it in `oracleSections`, `oracleIgnoredTables` or `oracleIgnoredColumns` with a reason; do not weaken the test.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/registry/...`
Expected: no vet output; `ok  github.com/satyendrakumarsingh/graphlume/internal/registry`.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/oracle.go internal/registry/oracle_test.go
git commit -m "registry: an oracle digest covers reference outcomes and every side table, section by section"
```

---

## Task 2: Per-file reference outcomes and Changed(full)

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/oracle.go` (Task 1), `internal/registry/digest.go:255-275` (`hashStr`, `hashInt`), research rule in this plan's correction C5.
- Do not touch: `internal/registry/oracle.go`.
- Done when: `go test ./internal/registry/ -run 'TestReferenceOutcomes|TestChangedReferenceFiles' -count=1` passes; `go vet ./... && go test -race ./internal/registry/...` passes.

**Files:**
- Create: `internal/registry/oracle_outcomes.go`
- Create: `internal/registry/oracle_outcomes_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/registry/oracle_outcomes_test.go`:

```go
package registry

import (
	"context"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func outcomeRun(t *testing.T, r *Registry, targetLine int) (int64, map[string]int64) {
	t.Helper()
	files := []fileSpec{
		{path: "a.go", lang: "go", hash: "ha", syms: []symSpec{{fqn: "a.go#A", name: "A", line: 3, kind: model.KindFunction}}},
		{path: "b.go", lang: "go", hash: "hb", syms: []symSpec{{fqn: "b.go#B", name: "B", line: targetLine, kind: model.KindFunction}}},
		{path: "c.go", lang: "go", hash: "hc", syms: []symSpec{{fqn: "c.go#C", name: "C", line: 1, kind: model.KindFunction}}},
	}
	run, err := r.BeginRun(context.Background(), "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, files, nil)
	return run.ID, ids
}

func outcomes(t *testing.T, r *Registry, run int64) map[string]string {
	t.Helper()
	m, err := r.ReferenceOutcomesByFile(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestReferenceOutcomesIgnoreATargetsLine: a body edit above B moves B down.
// The caller's outcome is unchanged (correction C5), so a.go is not Changed.
func TestReferenceOutcomesIgnoreATargetsLine(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := outcomeRun(t, r, 5)
	addRef(t, r, a, "a.go", "B", 4, "resolved", ia["b.go#B"])
	b, ib := outcomeRun(t, r, 9)
	addRef(t, r, b, "a.go", "B", 4, "resolved", ib["b.go#B"])
	if got := ChangedReferenceFiles(outcomes(t, r, a), outcomes(t, r, b)); len(got) != 0 {
		t.Fatalf("changed = %v, want none: only the target's line moved", got)
	}
}

func TestChangedReferenceFilesNamesTheFileWhoseOutcomeMoved(t *testing.T) {
	r, _ := newTestRegistry(t)
	a, ia := outcomeRun(t, r, 5)
	addRef(t, r, a, "a.go", "B", 4, "resolved", ia["b.go#B"])
	addRef(t, r, a, "c.go", "X", 2, "unresolved", 0)
	b, ib := outcomeRun(t, r, 5)
	addRef(t, r, b, "a.go", "B", 4, "unresolved", 0)
	addRef(t, r, b, "c.go", "X", 2, "unresolved", 0)
	_ = ib
	got := ChangedReferenceFiles(outcomes(t, r, a), outcomes(t, r, b))
	if !slices.Equal(got, []string{"a.go"}) {
		t.Fatalf("changed = %v, want [a.go]", got)
	}
	// Every file of the run has an entry, with or without references.
	if m := outcomes(t, r, b); len(m) != 3 {
		t.Fatalf("outcomes cover %d files, want 3", len(m))
	}
}

func TestChangedReferenceFilesCountsAddedFilesAndIgnoresDeletedOnes(t *testing.T) {
	before := map[string]string{"a.go": "x", "gone.go": "y"}
	after := map[string]string{"a.go": "x", "new.go": "z"}
	if got := ChangedReferenceFiles(before, after); !slices.Equal(got, []string{"new.go"}) {
		t.Fatalf("changed = %v, want [new.go]", got)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/registry/ -run 'TestReferenceOutcomes|TestChangedReferenceFiles' -count=1`
Expected: FAIL to compile, `r.ReferenceOutcomesByFile undefined`, `undefined: ChangedReferenceFiles`.

- [ ] **Step 3: Implement**

Create `internal/registry/oracle_outcomes.go`:

```go
package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"sort"
)

const outcomeDigestVersion = "github.com/satyendrakumarsingh/graphlume/reference-outcomes/v1"

// emptyOutcome is the outcome digest of a file holding no references.
var emptyOutcome = func() string {
	h := sha256.New()
	hashStr(h, outcomeDigestVersion)
	return hex.EncodeToString(h.Sum(nil))
}()

// ReferenceOutcomesByFile returns a digest of every file's reference outcomes,
// for every file of the run (a file with no references has emptyOutcome).
//
// It is the "Changed" side of the selection-superset check: a file whose
// digest differs between two full indexes is a file an incremental pass
// between them had to re-resolve. A bound reference's target is hashed as
// (path, fqn, kind, ordinal among the file's symbols with that fqn and kind,
// ordered by position), never by line, so a body edit that only moves a
// definition does not make its callers "change".
func (r *Registry) ReferenceOutcomesByFile(ctx context.Context, runID int64) (map[string]string, error) {
	out := map[string]string{}
	files, err := r.db.QueryContext(ctx, `SELECT path FROM files WHERE index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	for files.Next() {
		var p string
		if err := files.Scan(&p); err != nil {
			_ = files.Close()
			return nil, fmt.Errorf("registry: outcomes: %w", err)
		}
		out[p] = emptyOutcome
	}
	_ = files.Close()

	rows, err := r.db.QueryContext(ctx, `
		WITH ord AS (
			SELECT s.id, f.path, s.fqn, s.kind,
			       ROW_NUMBER() OVER (PARTITION BY s.file_id, s.fqn, s.kind ORDER BY s.start_line, s.start_col) AS n
			  FROM symbols s JOIN files f ON f.id = s.file_id
			 WHERE s.index_run_id = ?1)
		SELECT rf.path, r.name, r.kind, r.receiver, r.receiver_kind,
		       CAST(r.start_line AS TEXT), CAST(r.start_col AS TEXT), CAST(r.arg_count AS TEXT),
		       r.resolution, r.resolution_source, CAST(r.external AS TEXT),
		       COALESCE(o.path,''), COALESCE(o.fqn,''), COALESCE(o.kind,''), CAST(COALESCE(o.n,0) AS TEXT)
		  FROM symbol_references r
		  JOIN files rf ON rf.id = r.file_id
		  LEFT JOIN ord o ON o.id = r.resolved_symbol_id
		 WHERE r.index_run_id = ?1
		 ORDER BY 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	defer rows.Close()
	vals := make([]string, 15)
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	cur := ""
	var h hash.Hash
	flush := func() {
		if h != nil {
			out[cur] = hex.EncodeToString(h.Sum(nil))
		}
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("registry: outcomes: scan: %w", err)
		}
		if h == nil || vals[0] != cur {
			flush()
			cur = vals[0]
			h = sha256.New()
			hashStr(h, outcomeDigestVersion)
		}
		hashInt(h, int64(len(vals)-1))
		for _, v := range vals[1:] {
			hashStr(h, v)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: outcomes: %w", err)
	}
	flush()
	return out, nil
}

// ChangedReferenceFiles returns the files of after whose outcome digest
// differs from before's, or that before lacks, sorted. Files only in before
// no longer exist and cannot be re-resolved, so they are not returned.
func ChangedReferenceFiles(before, after map[string]string) []string {
	var out []string
	for p, d := range after {
		if b, ok := before[p]; !ok || b != d {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/registry/ -run 'TestReferenceOutcomes|TestChangedReferenceFiles' -count=1 -v`
Expected: PASS for the three tests.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/registry/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/registry`.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/oracle_outcomes.go internal/registry/oracle_outcomes_test.go
git commit -m "registry: per-file reference outcomes say which files a change had to re-resolve"
```

---

## Task 3: `SelectionTrace`: which rule re-resolved each file

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/reresolve.go:1-110` (the five rules), `:200-235` (`selection`), `:236-480` (`reresolveIncremental`); `internal/pipeline/incremental_test.go:16-130` (`harness`, `newHarness`, `write`); `internal/pipeline/reresolve_equivalence_test.go:300-355` (`resolveAll`, `syncResolving`).
- Do not touch: anything in `reresolveIncremental` other than the eleven `sel.add(` call sites; `internal/pipeline/incremental.go`.
- Done when: `grep -c 'sel\.add(' internal/pipeline/reresolve.go` prints `0`; `go test ./internal/pipeline/ -run 'TestSelectionTrace|TestIncrementalEquivalence|TestIncrementalReResolvesOnlyWhatChanged' -count=1` passes; `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/selectiontrace.go`
- Create: `internal/pipeline/selectiontrace_test.go`
- Modify: `internal/pipeline/reresolve.go` (eleven call sites, lines 262-456 in the planning tree; one new method after `selection.add` at line 214)

- [ ] **Step 1: Write the failing test**

Create `internal/pipeline/selectiontrace_test.go`:

```go
package pipeline

import (
	"context"
	"slices"
	"testing"
)

// TestSelectionTraceAccountsForEveryReResolvedFile: the trace's union is the
// pass's re-resolved set, and the rules say why each file is in it.
func TestSelectionTraceAccountsForEveryReResolvedFile(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
		"c.go": "package p\n\nfunc C() { B() }\n",
		"d.go": "package p\n\nfunc D() {}\n",
	})
	h.resolveAll()
	// A signature change: rule 3 selects every file naming B.
	h.write("b.go", "package p\n\nfunc B(x int) {}\n")

	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	tr := &SelectionTrace{}
	stats, err := Incremental(WithSelectionTrace(ctx, tr), h.reg, h.runID, h.walker, changes, IncrementalOptions{Resolve: true})
	if err != nil {
		t.Fatal(err)
	}
	sel := tr.Selected()
	if int64(len(sel)) != stats.ReResolved {
		t.Fatalf("trace holds %d files %v, the pass re-resolved %d", len(sel), sel, stats.ReResolved)
	}
	rules := tr.Rules()
	if !slices.Contains(rules["changed"], "b.go") {
		t.Errorf("rule changed = %v, want b.go in it (all rules: %v)", rules["changed"], rules)
	}
	for _, p := range []string{"a.go", "c.go"} {
		if !slices.Contains(sel, p) {
			t.Errorf("%s calls B, whose signature changed, but was not selected (rules: %v)", p, rules)
		}
	}
}

// TestSelectionTraceIsOptional: without a trace the pass runs as before.
func TestSelectionTraceIsOptional(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	h.resolveAll()
	h.write("b.go", "package p\n\nfunc B(x int) {}\n")
	if stats := h.syncResolving(); stats.ReResolved == 0 {
		t.Fatal("nothing re-resolved")
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/pipeline/ -run 'TestSelectionTrace' -count=1`
Expected: FAIL to compile, `undefined: SelectionTrace`, `undefined: WithSelectionTrace`.

- [ ] **Step 3: Implement the trace**

Create `internal/pipeline/selectiontrace.go`:

```go
package pipeline

import (
	"context"
	"sort"
	"sync"
)

// SelectionTrace records which rule of the re-resolution selection
// (reresolve.go) chose each file. It is for the equivalence oracle and
// `doctor --engine`: nothing in the pipeline reads it, and a pass without one
// does exactly what it did before.
//
// Rule names: "pending", "backlog", "changed", "touching", "marker-subtree",
// "language-class", "names", "return-types", "importers", "ancestry",
// "converge-all".
type SelectionTrace struct {
	mu     sync.Mutex
	byRule map[string]map[string]struct{}
}

type selectionTraceKey struct{}

// WithSelectionTrace returns ctx carrying t; an incremental pass run with it
// records into t.
func WithSelectionTrace(ctx context.Context, t *SelectionTrace) context.Context {
	return context.WithValue(ctx, selectionTraceKey{}, t)
}

func selectionTraceFrom(ctx context.Context) *SelectionTrace {
	t, _ := ctx.Value(selectionTraceKey{}).(*SelectionTrace)
	return t
}

func (t *SelectionTrace) note(rule string, paths ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.byRule == nil {
		t.byRule = map[string]map[string]struct{}{}
	}
	set := t.byRule[rule]
	if set == nil {
		set = map[string]struct{}{}
		t.byRule[rule] = set
	}
	for _, p := range paths {
		set[p] = struct{}{}
	}
}

// Rules returns, for each rule that selected anything, the files it chose,
// sorted.
func (t *SelectionTrace) Rules() map[string][]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string][]string, len(t.byRule))
	for rule, set := range t.byRule {
		paths := make([]string, 0, len(set))
		for p := range set {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		out[rule] = paths
	}
	return out
}

// Selected returns every file any rule chose, sorted.
func (t *SelectionTrace) Selected() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	all := map[string]struct{}{}
	for _, set := range t.byRule {
		for p := range set {
			all[p] = struct{}{}
		}
	}
	out := make([]string, 0, len(all))
	for p := range all {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
```

- [ ] **Step 4: Instrument the selection**

In `internal/pipeline/reresolve.go`, directly after the `add` method (it reads `func (s selection) add(ids ...int64) {` … `}` at line 214), add:

```go
// from adds ids to the selection and, when ctx carries a SelectionTrace,
// records that rule chose them.
func (s selection) from(ctx context.Context, rule string, byID map[int64]registry.FileRef, ids ...int64) {
	s.add(ids...)
	t := selectionTraceFrom(ctx)
	if t == nil || len(ids) == 0 {
		return
	}
	paths := make([]string, 0, len(ids))
	for _, id := range ids {
		if f, ok := byID[id]; ok {
			paths = append(paths, f.Path)
		}
	}
	t.note(rule, paths...)
}
```

Then replace each call site with the Edit tool. Each `old_string` below is unique in the file:

1. `	sel.add(pending...)` → `	sel.from(ctx, "pending", byID, pending...)`
2. ```
	for _, path := range queued {
		if f, ok := byPath[path]; ok {
			sel.add(f.ID)
   ```
   → same with `sel.from(ctx, "backlog", byID, f.ID)` on the last line.
3. ```
	for path := range p.after {
		if f, ok := byPath[path]; ok {
			sel.add(f.ID)
   ```
   → last line `sel.from(ctx, "changed", byID, f.ID)`.
4. ```
	for _, path := range p.touching {
		if f, ok := byPath[path]; ok {
			sel.add(f.ID)
   ```
   → last line `sel.from(ctx, "touching", byID, f.ID)`.
5. ```
			if strings.HasPrefix(f.Path, dir+"/") {
				sel.add(f.ID)
   ```
   → last line `sel.from(ctx, "marker-subtree", byID, f.ID)`.
6. ```
		if _, ok := classes[f.Language]; ok {
			sel.add(f.ID)
   ```
   → last line `sel.from(ctx, "language-class", byID, f.ID)`.
7. `	sel.add(byName...)` → `	sel.from(ctx, "names", byID, byName...)`
8. `		sel.add(ids...)` → `		sel.from(ctx, "return-types", byID, ids...)`
9. `	sel.add(importers...)` → `	sel.from(ctx, "importers", byID, importers...)`
10. ```
				if _, ok := done[f.ID]; !ok {
					sel.add(f.ID)
    ```
    → last line `sel.from(ctx, "converge-all", byID, f.ID)`.
11. ```
			if _, ok := done[id]; !ok {
				sel.add(id)
    ```
    → last line `sel.from(ctx, "ancestry", byID, id)`.

`reresolve.go` already imports `context` and `registry`.

- [ ] **Step 5: Run to see it pass**

Run: `grep -c 'sel\.add(' internal/pipeline/reresolve.go` → expected `0`.
Run: `go test ./internal/pipeline/ -run 'TestSelectionTrace|TestIncrementalEquivalence|TestIncrementalReResolvesOnlyWhatChanged|TestReResolveRepairsEveryOutcome' -count=1`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 7: Commit**

```bash
git add internal/pipeline/selectiontrace.go internal/pipeline/selectiontrace_test.go internal/pipeline/reresolve.go
git commit -m "pipeline: an incremental pass can report which rule chose each file it re-resolved"
```

---

## Task 4: The equivalence harness: incremental equals full, and Changed ⊆ Selected

**Depends on:** Task 1, Task 2, Task 3.

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/incremental_test.go:16-162` (`harness`, `newHarness`, `write`, `remove`, `filePaths`); `internal/pipeline/reresolve_equivalence_test.go:20-110` and `:260-410` (`equivOp`, `writeOp`, `removeOp`, `applyOps`, `equivalenceCases`, `resolveAll`); `internal/pipeline/incremental.go:658-800` (`RefreshOptions`, `Refresh`); `internal/pipeline/gotypes_test.go:1-16` (`goTypesFiles`); `internal/registry/oracle.go` and `oracle_outcomes.go` (Tasks 1 and 2).
- Do not touch: any non-test file. The harness finds gaps; it does not fix them.
- Done when: `go test ./internal/pipeline/ -run 'TestOracle(EquivalenceCases|Histories|HarnessSeesADivergence)' -count=1` passes (with every live divergence recorded in `knownGaps`), and `GRAPHLUME_ORACLE_STRICT=1 go test ./internal/pipeline/ -run 'TestOracle(EquivalenceCases|Histories)' -count=1` fails listing exactly those entries.

**Files:**
- Create: `internal/pipeline/oracle_gaps_test.go`
- Create: `internal/pipeline/oracle_test.go`
- Create: `internal/pipeline/oracle_histories_test.go`

The full path a history step is compared against is what `graphlume index` followed by `graphlume resolve` does (`internal/cli/resolve.go`): `Resolve` (which mounts Go routers, `internal/pipeline/resolve.go:318`), `BindTableAccesses`, `BindConfigUsages`, `CheckGoTypes` when typed, `RefreshRunStats`, `RefreshFileRollup`. The incremental path is `Refresh` with `Rehash: true` (so a rewrite inside the same second of mtime is still seen) and `Root` set on the typed tier. Two tiers run side by side over each history: **typed** (`Root` set, go/types on) asserts equivalence only; **plain** (`Root` empty) asserts equivalence and the superset (correction C4).

- [ ] **Step 1: Write the known-gap mechanism**

Create `internal/pipeline/oracle_gaps_test.go`:

```go
package pipeline

import (
	"os"
	"testing"
)

// knownGaps are oracle failures found and recorded, not fixed, by W0. The key
// is the oracle key a check prints ("<history>/<step>/<tier>" or
// "<history>/<step>/superset"); the value is "<owning workstream>: <one line>".
// An entry turns that check's failure into a log line; GRAPHLUME_ORACLE_STRICT=1
// turns every entry back into a failure, and fails an entry whose check passes.
var knownGaps = map[string]string{}

func oracleStrict() bool { return os.Getenv("GRAPHLUME_ORACLE_STRICT") == "1" }

// oracleFail reports a failed oracle check under key. It returns true when the
// failure was reported as a test error, false when a known gap absorbed it.
func oracleFail(t testing.TB, key, format string, args ...any) bool {
	t.Helper()
	if reason, ok := knownGaps[key]; ok && !oracleStrict() {
		t.Logf("KNOWN GAP %s (%s): "+format, append([]any{key, reason}, args...)...)
		return false
	}
	t.Errorf("ORACLE %s: "+format, append([]any{key}, args...)...)
	return true
}

// oraclePass records that the check under key held. A known gap that no
// longer reproduces is stale: strict mode fails it so the entry is removed.
func oraclePass(t testing.TB, key string) {
	t.Helper()
	reason, ok := knownGaps[key]
	if !ok {
		return
	}
	if oracleStrict() {
		t.Errorf("known gap %s (%s) no longer reproduces: remove it from knownGaps", key, reason)
		return
	}
	t.Logf("known gap %s (%s) did not reproduce this time", key, reason)
}
```

- [ ] **Step 2: Write the harness helpers and a self-test**

Create `internal/pipeline/oracle_test.go`:

```go
package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// oracleFull indexes tree from scratch and runs the full resolve path.
func oracleFull(t testing.TB, tree map[string]string, withTypes bool) *harness {
	t.Helper()
	h := newHarness(t, tree)
	h.fullResolve(withTypes)
	return h
}

// fullResolve is what `graphlume resolve` runs after a full index.
func (h *harness) fullResolve(withTypes bool) {
	h.t.Helper()
	ctx := context.Background()
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.reg.BindTableAccesses(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.reg.BindConfigUsages(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if withTypes {
		if out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root}); out.Err != nil {
			h.t.Fatalf("go types: %v", out.Err)
		}
	}
	if err := h.reg.RefreshRunStats(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		h.t.Fatal(err)
	}
}

// refreshTo turns the harness's tree from `from` into `to` on disk and runs
// Refresh, the path `graphlume index` and `watch` take. tr, when not nil,
// records the selection.
func (h *harness) refreshTo(from, to map[string]string, withTypes bool, tr *SelectionTrace) IncrementalStats {
	h.t.Helper()
	for p := range from {
		if _, ok := to[p]; !ok {
			h.remove(p)
		}
	}
	for p, body := range to {
		if old, ok := from[p]; !ok || old != body {
			h.write(p, body)
		}
	}
	ctx := context.Background()
	if tr != nil {
		ctx = WithSelectionTrace(ctx, tr)
	}
	root := ""
	if withTypes {
		root = h.root
	}
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Root: root, Rehash: true})
	if err != nil {
		h.t.Fatal(err)
	}
	if stats.Remaining != 0 {
		h.t.Fatalf("refresh left %d files for a later pass; the oracle compares finished passes only", stats.Remaining)
	}
	return stats
}

func (h *harness) oracle(opts registry.OracleOptions) registry.OracleResult {
	h.t.Helper()
	res, err := h.reg.OracleDigest(context.Background(), h.runID, opts)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *harness) oracleRows(section string, opts registry.OracleOptions) []string {
	h.t.Helper()
	rows, err := h.reg.OracleRows(context.Background(), h.runID, section, opts)
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *harness) outcomes() map[string]string {
	h.t.Helper()
	m, err := h.reg.ReferenceOutcomesByFile(context.Background(), h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

// rowDiff shows at most 20 rows on each side of one section's difference.
func rowDiff(section string, got, want []string) string {
	w := map[string]int{}
	for _, r := range want {
		w[r]++
	}
	var extra []string
	for _, r := range got {
		if w[r] > 0 {
			w[r]--
			continue
		}
		extra = append(extra, r)
	}
	var missing []string
	for r, n := range w {
		for ; n > 0; n-- {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	clip := func(s []string) []string {
		if len(s) > 20 {
			return append(s[:20:20], fmt.Sprintf("... %d more", len(s)-20))
		}
		return s
	}
	return fmt.Sprintf("  section %s: %d rows, full index has %d\n    only incremental:\n      %s\n    only full:\n      %s\n",
		section, len(got), len(want), strings.Join(clip(extra), "\n      "), strings.Join(clip(missing), "\n      "))
}

// compareOracle asserts that every core section of got equals want's; derived
// sections are logged only (README M15: their incremental rule is open).
func compareOracle(t testing.TB, key string, got, want *harness, opts registry.OracleOptions) bool {
	t.Helper()
	g, w := got.oracle(opts), want.oracle(opts)
	core, _ := registry.OracleSectionNames()
	var bad []string
	for _, s := range g.Diff(w) {
		if slices.Contains(core, s) {
			bad = append(bad, s)
		} else {
			t.Logf("%s: derived section %s differs (logged, not asserted)", key, s)
		}
	}
	if len(bad) == 0 {
		oraclePass(t, key)
		return true
	}
	var b strings.Builder
	for _, s := range bad {
		b.WriteString(rowDiff(s, got.oracleRows(s, opts), want.oracleRows(s, opts)))
	}
	oracleFail(t, key, "core sections differ %v\n%s", bad, b.String())
	return false
}

// ruleReport is one selection rule's share of a step.
type ruleReport struct {
	Rule      string  `json:"rule"`
	Selected  int     `json:"selected"`
	Changed   int     `json:"changed"`
	Only      int     `json:"only"`
	Precision float64 `json:"precision"`
}

// oracleReport is one step of a history: what had to be re-resolved, what was.
type oracleReport struct {
	Key      string       `json:"key"`
	Changed  []string     `json:"changed"`
	Selected int          `json:"selected"`
	Missing  []string     `json:"missing"`
	Rules    []ruleReport `json:"rules"`
}

var reportMu sync.Mutex

// writeOracleReport appends rep as one JSON line to $GRAPHLUME_ORACLE_REPORT.
func writeOracleReport(t testing.TB, rep oracleReport) {
	t.Helper()
	path := os.Getenv("GRAPHLUME_ORACLE_REPORT")
	if path == "" {
		return
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	reportMu.Lock()
	defer reportMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the developer names
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
}

// supersetCheck asserts Changed(full) ⊆ Selected(incremental) for one step
// and reports each rule's precision: the share of the files it chose whose
// outcome did change.
func supersetCheck(t testing.TB, key string, before, after map[string]string, tr *SelectionTrace) oracleReport {
	t.Helper()
	changed := registry.ChangedReferenceFiles(before, after)
	selected := tr.Selected()
	rep := oracleReport{Key: key, Changed: changed, Selected: len(selected)}
	for _, p := range changed {
		if !slices.Contains(selected, p) {
			rep.Missing = append(rep.Missing, p)
		}
	}
	rules := tr.Rules()
	chosenBy := map[string]int{}
	for _, files := range rules {
		for _, p := range files {
			chosenBy[p]++
		}
	}
	names := make([]string, 0, len(rules))
	for r := range rules {
		names = append(names, r)
	}
	sort.Strings(names)
	for _, r := range names {
		rr := ruleReport{Rule: r, Selected: len(rules[r])}
		for _, p := range rules[r] {
			if slices.Contains(changed, p) {
				rr.Changed++
			}
			if chosenBy[p] == 1 {
				rr.Only++
			}
		}
		if rr.Selected > 0 {
			rr.Precision = float64(rr.Changed) / float64(rr.Selected)
		}
		rep.Rules = append(rep.Rules, rr)
	}
	if len(rep.Missing) > 0 {
		oracleFail(t, key+"/superset", "files whose reference outcomes changed were not selected: %v (selection by rule: %v)", rep.Missing, rules)
	} else {
		oraclePass(t, key+"/superset")
	}
	writeOracleReport(t, rep)
	return rep
}

// replay walks a history of n trees. Two incremental harnesses (typed and
// plain) start from tree(0) and are refreshed to each next tree; each step is
// compared with full indexes of that tree, and the plain step is checked for
// the superset. A tier that diverges is rebased on the full index so the next
// step tests the next change, not the accumulated one. It returns the steps
// that diverged. Trees are produced on demand so a long history is never all
// in memory.
func replay(t *testing.T, name string, n int, tree func(i int) map[string]string) []int {
	t.Helper()
	prev := tree(0)
	typed := oracleFull(t, prev, true)
	plain := oracleFull(t, prev, false)
	before := plain.outcomes()
	var diverged []int
	for i := 1; i < n; i++ {
		cur := tree(i)
		key := fmt.Sprintf("%s/%d", name, i)
		tr := &SelectionTrace{}
		typed.refreshTo(prev, cur, true, nil)
		plain.refreshTo(prev, cur, false, tr)
		fullTyped := oracleFull(t, cur, true)
		fullPlain := oracleFull(t, cur, false)
		okT := compareOracle(t, key+"/typed", typed, fullTyped, registry.OracleOptions{})
		okP := compareOracle(t, key+"/plain", plain, fullPlain, registry.OracleOptions{})
		after := fullPlain.outcomes()
		supersetCheck(t, key, before, after, tr)
		if !okT || !okP {
			diverged = append(diverged, i)
		}
		if !okT {
			typed = fullTyped
		}
		if !okP {
			plain = fullPlain
		}
		before, prev = after, cur
	}
	return diverged
}

// TestOracleHarnessSeesADivergence proves the harness can fail: an
// incremental index whose references were left unresolved must not compare
// equal to a full one.
func TestOracleHarnessSeesADivergence(t *testing.T) {
	tree := map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	}
	full := oracleFull(t, tree, false)
	broken := newHarness(t, tree) // indexed, never resolved
	g, w := broken.oracle(registry.OracleOptions{}), full.oracle(registry.OracleOptions{})
	if d := g.Diff(w); !slices.Contains(d, "references") || !slices.Contains(d, "edges") {
		t.Fatalf("an unresolved index compares equal to a resolved one on %v", d)
	}
}
```

- [ ] **Step 3: Write the histories**

Create `internal/pipeline/oracle_histories_test.go`:

```go
package pipeline

import "testing"

// history turns a base tree and a list of steps into the trees of each state.
func history(base map[string]string, steps ...[]equivOp) []map[string]string {
	out := []map[string]string{base}
	for _, s := range steps {
		out = append(out, applyOps(out[len(out)-1], s))
	}
	return out
}

var goHistory = history(map[string]string{
	"go.mod":  "module example.com/h\n\ngo 1.22\n",
	"p/a.go":  "package p\n\nfunc A() int { return B(1) }\n",
	"p/b.go":  "package p\n\nfunc B(x int) int { return x + 1 }\n",
	"p/c.go":  "package p\n\nfunc C() int { return B(2) + A() }\n",
	"q/q.go":  "package q\n\nimport \"example.com/h/p\"\n\nfunc Q() int { return p.A() }\n",
},
	// 1 body only, and B moves down a line
	[]equivOp{writeOp("p/b.go", "package p\n\n// B adds two.\nfunc B(x int) int { return x + 2 }\n")},
	// 2 rename B to Bee; callers now dangle
	[]equivOp{writeOp("p/b.go", "package p\n\nfunc Bee(x int) int { return x + 2 }\n")},
	// 3 callers follow, and Bee takes two parameters
	[]equivOp{
		writeOp("p/b.go", "package p\n\nfunc Bee(x, y int) int { return x + y }\n"),
		writeOp("p/a.go", "package p\n\nfunc A() int { return Bee(1, 2) }\n"),
		writeOp("p/c.go", "package p\n\nfunc C() int { return Bee(2, 3) + A() }\n"),
	},
	// 4 a same-name definition in a sibling package
	[]equivOp{writeOp("r/a.go", "package r\n\nfunc A() int { return 0 }\n")},
	// 5 a caller file is deleted
	[]equivOp{removeOp("p/c.go")},
)

var javaHistory = history(map[string]string{
	"pom.xml": "<project></project>\n",
	"src/main/java/com/x/Base.java": "package com.x;\n\npublic class Base {\n    public void run() {}\n}\n",
	"src/main/java/com/x/Svc.java": "package com.x;\n\nimport com.y.Util;\n\npublic class Svc extends Base {\n    public void go() { run(); Util.help(); helper(); }\n    void helper() {}\n}\n",
	"src/main/java/com/y/Util.java": "package com.y;\n\npublic class Util {\n    public static void help() {}\n}\n",
},
	// 1 helper becomes private
	[]equivOp{writeOp("src/main/java/com/x/Svc.java", "package com.x;\n\nimport com.y.Util;\n\npublic class Svc extends Base {\n    public void go() { run(); Util.help(); helper(); }\n    private void helper() {}\n}\n")},
	// 2 Util.help is no longer static
	[]equivOp{writeOp("src/main/java/com/y/Util.java", "package com.y;\n\npublic class Util {\n    public void help() {}\n}\n")},
	// 3 Svc no longer extends Base
	[]equivOp{writeOp("src/main/java/com/x/Svc.java", "package com.x;\n\nimport com.y.Util;\n\npublic class Svc {\n    public void go() { run(); Util.help(); helper(); }\n    private void helper() {}\n}\n")},
	// 4 the import goes
	[]equivOp{writeOp("src/main/java/com/x/Svc.java", "package com.x;\n\npublic class Svc {\n    public void go() { run(); Util.help(); helper(); }\n    private void helper() {}\n}\n")},
)

var pythonHistory = history(map[string]string{
	"pyproject.toml":  "[project]\nname = \"h\"\n",
	"pkg/__init__.py": "",
	"pkg/a.py":        "from pkg.b import helper\n\ndef run():\n    return helper()\n",
	"pkg/b.py":        "def helper():\n    return 1\n",
},
	// 1 rename the definition
	[]equivOp{writeOp("pkg/b.py", "def assist():\n    return 1\n")},
	// 2 a new module defines the old name
	[]equivOp{writeOp("pkg/c.py", "def helper():\n    return 2\n")},
	// 3 the project marker moves into the package
	[]equivOp{renameOp("pyproject.toml", "pkg/pyproject.toml")},
	// 4 the package marker goes
	[]equivOp{removeOp("pkg/__init__.py")},
)

func TestOracleHistories(t *testing.T) {
	for _, hc := range []struct {
		name  string
		trees []map[string]string
	}{
		{"go", goHistory},
		{"java", javaHistory},
		{"python", pythonHistory},
		{"go-types", history(goTypesFiles,
			[]equivOp{writeOp("p/w2.go", "package p\n\nfunc (W) Run() string { return \"w\" }\n")},
			[]equivOp{removeOp("p/w2.go")})},
	} {
		t.Run(hc.name, func(t *testing.T) {
			replay(t, "histories/"+hc.name, len(hc.trees), func(i int) map[string]string { return hc.trees[i] })
		})
	}
}

// TestOracleEquivalenceCases runs every existing equivalence case through the
// oracle: each is a history of two trees.
func TestOracleEquivalenceCases(t *testing.T) {
	for _, tc := range equivalenceCases {
		t.Run(tc.name, func(t *testing.T) {
			trees := []map[string]string{tc.tree, applyOps(tc.tree, tc.ops)}
			replay(t, "cases/"+tc.name, 2, func(i int) map[string]string { return trees[i] })
		})
	}
}
```

Note: `history` builds each tree from the previous one at package init. The histories are a handful of files each, so holding them all is fine; only the git replay (Task 5) is lazy.

- [ ] **Step 4: Run, and read what the oracle finds**

Run: `go test ./internal/pipeline/ -run 'TestOracle(EquivalenceCases|Histories|HarnessSeesADivergence)' -count=1 2>&1 | tee /tmp/w0-oracle-first.txt | grep -E '^(---|ok|FAIL)|ORACLE' | head -80`
Expected: `TestOracleHarnessSeesADivergence` passes. The history and case tests may FAIL with lines `ORACLE <key>: core sections differ [...]` or `ORACLE <key>/superset: files whose reference outcomes changed were not selected: [...]`. The number and identity of these cannot be known before the run: they are the live bugs W0 exists to find (README M8, research invalidation-readpath §1). A failure of any other kind (a `Fatal` from a helper, a panic, `refresh left N files`) is a harness bug: fix the harness, not the pipeline.

- [ ] **Step 5: Record every live divergence as a known gap**

For each distinct `ORACLE <key>` line, add an entry to `knownGaps` in `oracle_gaps_test.go`, with the owning workstream decided by the differing section: `references`/`edges`/`superset` → `W5`; `files_fts` → `W2`; any `*_accesses`/`config_usages`/`client_calls` → `W5`; anything else → `W5` unless the diff shows a storage error. Example form (the keys come from the run, these two are illustrative of the format only):

```go
var knownGaps = map[string]string{
	"histories/python/3/plain":    "W5: moving pyproject.toml re-roots module paths; Changed differs in pkg/a.py",
	"histories/java/2/superset":   "W5: static flag change does not select callers through Util.help",
}
```

Re-run Step 4's command: expected `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`, with `KNOWN GAP` log lines under `-v`.

Then: `GRAPHLUME_ORACLE_STRICT=1 go test ./internal/pipeline/ -run 'TestOracle(EquivalenceCases|Histories)' -count=1 2>&1 | grep -c '^    .*ORACLE'` prints the number of entries you added.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 7: Commit**

```bash
git add internal/pipeline/oracle_gaps_test.go internal/pipeline/oracle_test.go internal/pipeline/oracle_histories_test.go
git commit -m "pipeline: an oracle compares every incremental step with a full index and checks the selection covers what changed"
```

---

## Task 5: Replay real git histories, and shrink a divergence to its smallest change

**Depends on:** Task 4.

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/oracle_test.go` (Task 4: `replay`, `oracleFull`, `compareOracle`), `internal/pipeline/reresolve_equivalence_test.go:20-35` (`equivOp`), `scripts/bench/` (any one script, for the refuse-real-HOME convention).
- Do not touch: `internal/pipeline/oracle_test.go`, `oracle_gaps_test.go` (except adding gap entries the git replay of this repo's own fixture finds).
- Done when: `go test ./internal/pipeline/ -run 'TestDDMin|TestOracleGitReplayDriver' -count=1` passes; `GRAPHLUME_EQUIV_REPOS="$PWD@5" go test ./internal/pipeline/ -run TestOracleGitReplay$ -count=1 -timeout 30m` runs to the end (pass or known gaps); `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/oracle_shrink_test.go`
- Create: `internal/pipeline/oracle_git_test.go`
- Create: `scripts/oracle-replay.sh`

- [ ] **Step 1: Write the failing tests**

Create `internal/pipeline/oracle_shrink_test.go`:

```go
package pipeline

import (
	"slices"
	"sort"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// ddmin returns a 1-minimal subset of items for which fails holds, by
// Zeller's delta debugging (complements only). fails(items) must be true.
func ddmin[T any](items []T, fails func([]T) bool) []T {
	n := 2
	for len(items) >= 2 {
		chunk := (len(items) + n - 1) / n
		reduced := false
		for start := 0; start < len(items); start += chunk {
			end := min(start+chunk, len(items))
			complement := append(append([]T{}, items[:start]...), items[end:]...)
			if len(complement) > 0 && fails(complement) {
				items, n, reduced = complement, max(n-1, 2), true
				break
			}
		}
		if !reduced {
			if n >= len(items) {
				break
			}
			n = min(n*2, len(items))
		}
	}
	return items
}

// stepOps is the per-path difference between two trees, as ops.
func stepOps(from, to map[string]string) []equivOp {
	var ops []equivOp
	for p := range from {
		if _, ok := to[p]; !ok {
			ops = append(ops, removeOp(p))
		}
	}
	for p, body := range to {
		if old, ok := from[p]; !ok || old != body {
			ops = append(ops, writeOp(p, body))
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].write+ops[i].remove < ops[j].write+ops[j].remove })
	return ops
}

// shrinkStep reduces a diverging step from→to to the fewest per-path changes
// that still diverge, by the same two-tier comparison replay runs.
func shrinkStep(t *testing.T, from, to map[string]string) []equivOp {
	t.Helper()
	fails := func(ops []equivOp) bool {
		after := applyOps(from, ops)
		return !quietEquivalent(t, from, after)
	}
	return ddmin(stepOps(from, to), fails)
}

// quietEquivalent compares one step on the plain tier without reporting.
func quietEquivalent(t *testing.T, from, to map[string]string) bool {
	t.Helper()
	inc := oracleFull(t, from, false)
	inc.refreshTo(from, to, false, nil)
	full := oracleFull(t, to, false)
	core, _ := registry.OracleSectionNames()
	for _, s := range inc.oracle(registry.OracleOptions{}).Diff(full.oracle(registry.OracleOptions{})) {
		if slices.Contains(core, s) {
			return false
		}
	}
	return true
}

func TestDDMinFindsTheMinimalFailingSubset(t *testing.T) {
	items := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	got := ddmin(items, func(s []int) bool { return slices.Contains(s, 3) && slices.Contains(s, 7) })
	if !slices.Equal(got, []int{3, 7}) {
		t.Fatalf("ddmin = %v, want [3 7]", got)
	}
	if got := ddmin([]int{4}, func(s []int) bool { return len(s) > 0 }); !slices.Equal(got, []int{4}) {
		t.Fatalf("ddmin of one = %v", got)
	}
}
```

Create `internal/pipeline/oracle_git_test.go`:

```go
package pipeline

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// gitHistory returns the last n first-parent commits of repo, oldest first.
func gitHistory(t *testing.T, repo string, n int) []string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "rev-list", "--first-parent", //nolint:gosec // G204: a repo the developer names
		"--max-count="+strconv.Itoa(n), "--reverse", "HEAD").Output()
	if err != nil {
		t.Fatalf("git rev-list in %s: %v", repo, err)
	}
	return strings.Fields(string(out))
}

// gitTree reads every regular file of commit as a tree map, without a checkout.
func gitTree(t *testing.T, repo, commit string) map[string]string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "archive", "--format=tar", commit).Output() //nolint:gosec // G204: as above
	if err != nil {
		t.Fatalf("git archive %s: %v", commit, err)
	}
	tree := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(out))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		tree[hdr.Name] = string(b)
	}
	return tree
}

// replayGit replays the last n commits of repo through the oracle and shrinks
// every diverging step.
func replayGit(t *testing.T, label, repo string, n int) {
	t.Helper()
	commits := gitHistory(t, repo, n)
	if len(commits) < 2 {
		t.Skipf("%s has %d commits; need 2", repo, len(commits))
	}
	trees := func(i int) map[string]string { return gitTree(t, repo, commits[i]) }
	diverged := replay(t, label, len(commits), trees)
	for _, i := range diverged {
		from, to := gitTree(t, repo, commits[i-1]), gitTree(t, repo, commits[i])
		ops := shrinkStep(t, from, to)
		var b strings.Builder
		for _, op := range ops {
			switch {
			case op.write != "":
				fmt.Fprintf(&b, "  write %s\n", op.write)
			default:
				fmt.Fprintf(&b, "  remove %s\n", op.remove)
			}
		}
		t.Logf("%s/%d (%s..%s) shrinks to %d change(s):\n%s", label, i, commits[i-1][:10], commits[i][:10], len(ops), b.String())
	}
}

// TestOracleGitReplay replays real repositories named in GRAPHLUME_EQUIV_REPOS,
// a comma-separated list of path@commits (path alone means 20 commits).
func TestOracleGitReplay(t *testing.T) {
	spec := os.Getenv("GRAPHLUME_EQUIV_REPOS")
	if spec == "" {
		t.Skip("set GRAPHLUME_EQUIV_REPOS=path@N,... to replay git histories")
	}
	for _, item := range strings.Split(spec, ",") {
		repo, count, _ := strings.Cut(strings.TrimSpace(item), "@")
		n := 20
		if count != "" {
			v, err := strconv.Atoi(count)
			if err != nil {
				t.Fatalf("GRAPHLUME_EQUIV_REPOS: %q: %v", item, err)
			}
			n = v
		}
		t.Run(filepath.Base(repo), func(t *testing.T) { replayGit(t, "git/"+filepath.Base(repo), repo, n) })
	}
}

// TestOracleGitReplayDriver builds a three-commit repository and replays it,
// so the driver itself is tested without any real repository.
func TestOracleGitReplayDriver(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...) //nolint:gosec // G204: fixed arguments
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	commit := func(files map[string]string, msg string) {
		writeTree(t, repo, files)
		git("add", "-A")
		git("commit", "-q", "-m", msg)
	}
	commit(map[string]string{"a.go": "package p\n\nfunc A() { B() }\n", "b.go": "package p\n\nfunc B() {}\n"}, "one")
	commit(map[string]string{"b.go": "package p\n\nfunc B(x int) {}\n"}, "two")
	commit(map[string]string{"c.go": "package p\n\nfunc C() { B(1) }\n"}, "three")

	if got := gitHistory(t, repo, 10); len(got) != 3 {
		t.Fatalf("history has %d commits, want 3", len(got))
	}
	if tree := gitTree(t, repo, "HEAD"); len(tree) != 3 || tree["c.go"] == "" {
		t.Fatalf("HEAD tree = %v", tree)
	}
	replayGit(t, "git/driver", repo, 3)
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/pipeline/ -run 'TestDDMin|TestOracleGitReplayDriver' -count=1`
Expected before Step 1's files exist: `no tests to run`. After creating them, if `ddmin` were missing: `undefined: ddmin`. Write the files in the order above and run again.

- [ ] **Step 3: Run to see it pass**

Run: `go test ./internal/pipeline/ -run 'TestDDMin|TestOracleGitReplayDriver' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: `--- PASS: TestDDMinFindsTheMinimalFailingSubset`, `--- PASS: TestOracleGitReplayDriver`. If the driver reports an `ORACLE git/driver/...` failure, it is the same class of finding as Task 4 Step 5: record it in `knownGaps`.

- [ ] **Step 4: Write the driver script**

Create `scripts/oracle-replay.sh` (mode 0755):

```bash
#!/usr/bin/env bash
# oracle-replay.sh: replay the git history of real repositories through the
# equivalence oracle (docs/superpowers/plans/2026-12-02-hardening-w0-oracle.md
# Task 5). Read-only on the repositories: trees are read with `git archive`.
#
#   scripts/oracle-replay.sh <repo>[@commits] [<repo>[@commits] ...]
#
# Writes the per-step precision report to $OUT (default oracle-report.jsonl).
set -euo pipefail
if [[ $# -eq 0 ]]; then
  echo "usage: $0 <repo>[@commits] ..." >&2
  exit 2
fi
here="$(cd "$(dirname "$0")/.." && pwd)"
out="${OUT:-$PWD/oracle-report.jsonl}"
specs=()
for arg in "$@"; do
  repo="${arg%@*}"
  [[ -d "$repo/.git" ]] || { echo "not a git repository: $repo" >&2; exit 2; }
  specs+=("$(cd "$repo" && pwd)${arg#"$repo"}")
done
: > "$out"
cd "$here"
GRAPHLUME_EQUIV_REPOS="$(IFS=,; echo "${specs[*]}")" GRAPHLUME_ORACLE_REPORT="$out" \
  go test ./internal/pipeline/ -run 'TestOracleGitReplay$' -count=1 -timeout "${TIMEOUT:-60m}" -v 2>&1 \
  | grep -E 'ORACLE|KNOWN GAP|shrinks to|^(---|ok|FAIL)' || true
echo "report: $out ($(wc -l < "$out") steps)"
jq -s '[.[].rules[]] | group_by(.rule) | map({rule: .[0].rule, selected: (map(.selected)|add), changed: (map(.changed)|add)}) | map(. + {precision: (if .selected > 0 then .changed / .selected else 0 end)})' "$out" 2>/dev/null || true
```

Expected output shape: the filtered test lines, then `report: <path> (<n> steps)`, then a JSON array `[{"rule":"changed","selected":..,"changed":..,"precision":..}, ...]` (the last part only when `jq` is installed).

- [ ] **Step 5: Run once on this repository (read-only)**

Run: `GRAPHLUME_EQUIV_REPOS="$PWD@5" go test ./internal/pipeline/ -run 'TestOracleGitReplay$' -count=1 -timeout 30m 2>&1 | grep -E '^(---|ok|FAIL)|shrinks to' | head`
Expected: the test completes. Divergences found on this repository's own history go into `knownGaps` with key `git/graphlume/<i>/<tier>` only if they reproduce from the shrunk ops; otherwise leave them in the run log and say so in the commit's task report. (The run uses `git archive`; it does not check out, index, or write the repository.)

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 7: Commit**

```bash
chmod +x scripts/oracle-replay.sh
git add internal/pipeline/oracle_shrink_test.go internal/pipeline/oracle_git_test.go scripts/oracle-replay.sh
git commit -m "pipeline: the oracle replays a repository's git history and shrinks a divergence to its smallest change"
```

---

## Task 6: The SCIP tier: restored proof outside the edited files

**Depends on:** Task 4.

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/compilerrestore_test.go:1-150` (`restoreRepo`, `restoreIndex`, `restoreFiles`, `exactFrom`); `internal/pipeline/compilerindex_cpprust_test.go` helpers `defOcc`, `refOcc`, `writeScip`, `standIn`, `onlyPath`, `allowAll`, `skipWithoutShell`; `internal/pipeline/compilerrestore.go:20-80`; this plan's correction C3.
- Do not touch: `compilerrestore_test.go`, `compilerindex_cpprust_test.go`.
- Done when: `go test ./internal/pipeline/ -run TestOracleSCIPRestoreTier -count=1` passes; `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/oracle_scip_test.go`

- [ ] **Step 1: Write the test**

Create `internal/pipeline/oracle_scip_test.go`:

```go
package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	scippb "github.com/scip-code/scip/bindings/go/scip"
)

// shiftedRestoreIndex is what the compiler writes once a line is added above
// target in src/other.rs: target's definition is on line 1, not 0.
func shiftedRestoreIndex() []*scippb.Document {
	docs := restoreIndex()
	docs[1].Occurrences = []*scippb.Occurrence{defOcc(restoreTarget, 1, 7, 13, 1, 2)}
	return docs
}

// scipFull indexes tree, resolves it, and runs the stand-in indexer over docs.
func scipFull(t *testing.T, tree map[string]string, docs []*scippb.Document) *harness {
	t.Helper()
	ctx := context.Background()
	h := newHarness(t, tree)
	h.fullResolve(false)
	bins, scratch := t.TempDir(), t.TempDir()
	fixture, logFile := filepath.Join(scratch, "rust.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "rust-analyzer", docs...)
	standIn(t, bins, "rust-analyzer", rustAnalyzerBanner, " --output", fixture, logFile)
	if err := os.WriteFile(filepath.Join(bins, "cargo"), []byte("#!/bin/sh\necho "+cargoBanner+"\n"), 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}
	onlyPath(t, bins)
	probes := standInRunner{banners: map[string]string{"rust-analyzer": rustAnalyzerBanner, "cargo": cargoBanner}}
	out := RunCompilerIndexers(ctx, h.reg, h.runID, CompilerIndexOptions{Root: h.root, Config: allowAll(), AllowRepoBuild: true, Runner: probes})
	if out.Err != nil || out.Imported() != 1 {
		t.Fatalf("stand-in pass: imported %d, err %v", out.Imported(), out.Err)
	}
	if err := h.reg.RefreshRunStats(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, h.runID); err != nil {
		t.Fatal(err)
	}
	return h
}

// TestOracleSCIPRestoreTier: after the target's file is edited, an incremental
// index with the cached proof restored equals a full index with a fresh proof
// everywhere except inside the edited file (correction C3), and the one edge
// the restore exists for is exact in both.
func TestOracleSCIPRestoreTier(t *testing.T) {
	inc, _ := restoreRepo(t)
	edited := "// edited\npub fn target() {\n}\n"
	after := map[string]string{}
	for k, v := range restoreFiles {
		after[k] = v
	}
	after["src/other.rs"] = edited
	inc.refreshTo(restoreFiles, after, true, nil)

	full := scipFull(t, after, shiftedRestoreIndex())
	opts := registry.OracleOptions{
		ExcludeFiles: map[string]bool{"src/other.rs": true},
		SkipSections: map[string]bool{"compiler_coverage": true, "coverage_files": true, "coverage_imports": true},
	}
	compareOracle(t, "scip/restore/excluding-edited", inc, full, opts)
	if got, want := inc.exactFrom("caller"), full.exactFrom("caller"); got != 1 || want != 1 {
		t.Fatalf("exact edges from caller: incremental %d, full %d; want 1 and 1", got, want)
	}
}
```

The `scippb` import path is the one `compilerrestore_test.go` uses (`github.com/scip-code/scip/bindings/go/scip`).

- [ ] **Step 2: Run**

Run: `go test ./internal/pipeline/ -run TestOracleSCIPRestoreTier -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)|ORACLE|KNOWN'`
Expected: `--- PASS: TestOracleSCIPRestoreTier` (or SKIP where `skipWithoutShell` skips). This is a characterization test over code that exists: there is no red phase. If it reports `ORACLE scip/restore/excluding-edited`, record the key in `knownGaps` with owner `W6` and the differing sections from the message.

- [ ] **Step 3: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 4: Commit**

```bash
git add internal/pipeline/oracle_scip_test.go
git commit -m "pipeline: the oracle checks restored compiler proof against a fresh index outside the edited files"
```

---

## Task 7: A generated Java program model and its edit classes

**Agent brief**
- Model: sonnet
- Read first: `internal/resolve/infer/resolver.go:45-60` (`MaxCandidates = 8`, the reason for the 8↔9 class); `internal/pipeline/reresolve.go:1-110` (which edits each selection rule exists for); `internal/pipeline/reresolve.go:195-205` (`projectMarkers`, includes `pom.xml`).
- Do not touch: any non-test file; Task 4's files.
- Done when: `go test ./internal/pipeline/ -run TestJavaModel -count=1` passes; `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/oracle_model_test.go`

The model is a small Java program as data, so an edit is one field change and a failing case can be shrunk class by class. Calls are kept as text (class name, method name, argument count, static form) so an edit to a definition leaves its callers exactly as a developer's edit would: a rename leaves them calling the old name.

- [ ] **Step 1: Write the failing test**

Create `internal/pipeline/oracle_model_test.go` with only the test first:

```go
package pipeline

import (
	"maps"
	"testing"
)

func TestJavaModelRendersDeterministicallyAndEveryEditChangesTheTree(t *testing.T) {
	if a, b := render(genModel(7)), render(genModel(7)); !maps.Equal(a, b) {
		t.Fatal("the same seed rendered two different trees")
	}
	if a, b := render(genModel(7)), render(genModel(8)); maps.Equal(a, b) {
		t.Fatal("two seeds rendered the same tree")
	}
	for _, class := range editClassNames {
		for seed := uint64(1); seed <= 3; seed++ {
			_, _, before, after, edited := makeEditCase(class, seed)
			if maps.Equal(before, after) {
				t.Errorf("%s seed %d: the edit changed nothing", class, seed)
			}
			_, inBefore := before[edited]
			_, inAfter := after[edited]
			if !inBefore && !inAfter {
				t.Errorf("%s seed %d: edited path %s is in neither tree", class, seed, edited)
			}
		}
	}
	if n := len(render(siblingModel(9))); n != 11 {
		t.Fatalf("siblingModel(9) renders %d files, want 9 H.java + Main.java + pom.xml", n)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/pipeline/ -run TestJavaModel -count=1`
Expected: FAIL to compile, `undefined: render`, `undefined: genModel`, `undefined: editClassNames`, `undefined: makeEditCase`, `undefined: siblingModel`.

- [ ] **Step 3: Implement the model**

Replace the file's import block and add, below the test, the model. The complete file:

```go
package pipeline

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// jCall is a call as written in source: by name, so a later edit to the
// callee leaves it as it was.
type jCall struct {
	Class  string
	Method string
	Args   int
	Static bool // written Class.m() rather than new Class().m()
}

type jMethod struct {
	ID      int
	Name    string
	Params  int
	Ret     string
	Private bool
	Static  bool
	Extra   int // comment lines in the body: a body-only edit
	Calls   []jCall
}

type jClass struct {
	ID      int
	Dir     string
	Name    string
	Extends int // a class ID, or -1
	Imports []int
	Methods []jMethod
}

type jModel struct {
	Classes []jClass
	Markers []string // directories holding a pom.xml; "" is the root
}

const jRoot = "src/main/java/"

var (
	jDirs = []string{"com/a", "com/b", "com/c"}
	jRets = []string{"void", "int", "String"}
)

func pkgOf(dir string) string { return strings.ReplaceAll(dir, "/", ".") }

func classPath(c jClass) string { return jRoot + c.Dir + "/" + c.Name + ".java" }

func (m *jModel) class(id int) *jClass {
	for i := range m.Classes {
		if m.Classes[i].ID == id {
			return &m.Classes[i]
		}
	}
	return nil
}

func addImport(c *jClass, id int) {
	if !slices.Contains(c.Imports, id) {
		c.Imports = append(c.Imports, id)
	}
}

func (m jModel) clone() jModel {
	out := jModel{Markers: slices.Clone(m.Markers)}
	for _, c := range m.Classes {
		cc := c
		cc.Imports = slices.Clone(c.Imports)
		cc.Methods = nil
		for _, mt := range c.Methods {
			mm := mt
			mm.Calls = slices.Clone(mt.Calls)
			cc.Methods = append(cc.Methods, mm)
		}
		out.Classes = append(out.Classes, cc)
	}
	return out
}

// genModel is a random program of 4 to 7 classes in three packages. A class
// extends only an earlier one, so the hierarchy has no cycle.
func genModel(seed uint64) jModel {
	rng := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)) //nolint:gosec // G404: test data
	n := 4 + rng.IntN(4)
	m := jModel{Markers: []string{""}}
	for i := 0; i < n; i++ {
		c := jClass{ID: i, Dir: jDirs[rng.IntN(len(jDirs))], Name: fmt.Sprintf("C%d", i), Extends: -1}
		if i > 0 && rng.IntN(3) == 0 {
			c.Extends = rng.IntN(i)
		}
		for k := 0; k < 1+rng.IntN(3); k++ {
			c.Methods = append(c.Methods, jMethod{
				ID: i*10 + k, Name: fmt.Sprintf("m%d", k), Params: rng.IntN(3), Ret: jRets[rng.IntN(len(jRets))],
				Private: rng.IntN(5) == 0, Static: rng.IntN(5) == 0,
			})
		}
		m.Classes = append(m.Classes, c)
	}
	for ci := range m.Classes {
		c := &m.Classes[ci]
		if e := m.class(c.Extends); e != nil && e.Dir != c.Dir {
			addImport(c, e.ID)
		}
		for mi := range c.Methods {
			for range rng.IntN(3) {
				tc := m.Classes[rng.IntN(n)]
				tm := tc.Methods[rng.IntN(len(tc.Methods))]
				c.Methods[mi].Calls = append(c.Methods[mi].Calls, jCall{Class: tc.Name, Method: tm.Name, Args: tm.Params, Static: tm.Static})
				if tc.Dir != c.Dir {
					addImport(c, tc.ID)
				}
			}
		}
	}
	return m
}

// siblingModel is n packages s0..s(n-1) each defining H.handle, and app.Main
// calling new H().handle() without an import: n candidates for one name.
func siblingModel(n int) jModel {
	m := jModel{Markers: []string{""}}
	for k := 0; k < n; k++ {
		m.Classes = append(m.Classes, jClass{ID: k, Dir: fmt.Sprintf("s%d", k), Name: "H", Extends: -1,
			Methods: []jMethod{{ID: k * 10, Name: "handle", Ret: "void"}}})
	}
	m.Classes = append(m.Classes, jClass{ID: 100, Dir: "app", Name: "Main", Extends: -1,
		Methods: []jMethod{{ID: 1000, Name: "main", Ret: "void", Calls: []jCall{{Class: "H", Method: "handle"}}}}})
	return m
}

// render writes the model as a source tree.
func render(m jModel) map[string]string {
	out := map[string]string{}
	for _, d := range m.Markers {
		p := "pom.xml"
		if d != "" {
			p = d + "/pom.xml"
		}
		out[p] = "<project></project>\n"
	}
	for _, c := range m.Classes {
		var b strings.Builder
		fmt.Fprintf(&b, "package %s;\n\n", pkgOf(c.Dir))
		for _, id := range c.Imports {
			if ic := m.class(id); ic != nil {
				fmt.Fprintf(&b, "import %s.%s;\n", pkgOf(ic.Dir), ic.Name)
			}
		}
		b.WriteString("\npublic class " + c.Name)
		if e := m.class(c.Extends); e != nil {
			b.WriteString(" extends " + e.Name)
		}
		b.WriteString(" {\n")
		for _, mt := range c.Methods {
			vis := "public "
			if mt.Private {
				vis = "private "
			}
			static := ""
			if mt.Static {
				static = "static "
			}
			params := make([]string, mt.Params)
			for i := range params {
				params[i] = fmt.Sprintf("int p%d", i)
			}
			fmt.Fprintf(&b, "    %s%s%s %s(%s) {\n", vis, static, mt.Ret, mt.Name, strings.Join(params, ", "))
			for range mt.Extra {
				b.WriteString("        // edited\n")
			}
			for _, call := range mt.Calls {
				args := strings.TrimSuffix(strings.Repeat("0, ", call.Args), ", ")
				if call.Static {
					fmt.Fprintf(&b, "        %s.%s(%s);\n", call.Class, call.Method, args)
				} else {
					fmt.Fprintf(&b, "        new %s().%s(%s);\n", call.Class, call.Method, args)
				}
			}
			switch mt.Ret {
			case "int":
				b.WriteString("        return 0;\n")
			case "String":
				b.WriteString("        return \"\";\n")
			}
			b.WriteString("    }\n")
		}
		b.WriteString("}\n")
		out[classPath(c)] = b.String()
	}
	return out
}

// editFn changes the model's class `target` (its first method where the edit
// is to a method) and returns the path the edit touched.
type editFn func(m *jModel, target int) string

var editClasses = map[string]editFn{
	"body-only": func(m *jModel, id int) string { c := m.class(id); c.Methods[0].Extra++; return classPath(*c) },
	"rename":    func(m *jModel, id int) string { c := m.class(id); c.Methods[0].Name += "x"; return classPath(*c) },
	"param-count": func(m *jModel, id int) string {
		c := m.class(id)
		c.Methods[0].Params++
		return classPath(*c)
	},
	"return-type": func(m *jModel, id int) string {
		c := m.class(id)
		i := slices.Index(jRets, c.Methods[0].Ret)
		c.Methods[0].Ret = jRets[(i+1)%len(jRets)]
		return classPath(*c)
	},
	"private": func(m *jModel, id int) string { c := m.class(id); c.Methods[0].Private = !c.Methods[0].Private; return classPath(*c) },
	"static":  func(m *jModel, id int) string { c := m.class(id); c.Methods[0].Static = !c.Methods[0].Static; return classPath(*c) },
	"supertype": func(m *jModel, id int) string {
		c := m.class(id)
		if c.Extends >= 0 {
			c.Extends = -1
		} else {
			base := m.Classes[0]
			c.Extends = base.ID
			if base.Dir != c.Dir {
				addImport(c, base.ID)
			}
		}
		return classPath(*c)
	},
	"import": func(m *jModel, id int) string {
		c := m.class(id)
		if len(c.Imports) > 0 {
			c.Imports = c.Imports[1:]
			return classPath(*c)
		}
		for _, o := range m.Classes {
			if o.Dir != c.Dir {
				addImport(c, o.ID)
				return classPath(*c)
			}
		}
		addImport(c, m.Classes[0].ID)
		return classPath(*c)
	},
	"marker-move": func(m *jModel, id int) string {
		m.Markers = []string{jRoot + m.class(id).Dir}
		return "pom.xml"
	},
}

// editClassNames is every edit class, in a fixed order (the fuzzer's index).
var editClassNames = []string{
	"body-only", "rename", "param-count", "return-type", "private", "static",
	"supertype", "import", "sibling-8-to-9", "sibling-9-to-8", "marker-move",
}

// editCase applies one edit class to class target of m.
func editCase(m jModel, class string, target int) (before, after map[string]string, edited string) {
	a := m.clone()
	edited = editClasses[class](&a, target)
	return render(m), render(a), edited
}

// makeEditCase builds one case. target is -1 for the sibling classes, which
// are fixed programs and are not shrunk.
func makeEditCase(class string, seed uint64) (m jModel, target int, before, after map[string]string, edited string) {
	switch class {
	case "sibling-8-to-9":
		return siblingModel(8), -1, render(siblingModel(8)), render(siblingModel(9)), jRoot + "s8/H.java"
	case "sibling-9-to-8":
		return siblingModel(9), -1, render(siblingModel(9)), render(siblingModel(8)), jRoot + "s8/H.java"
	}
	m = genModel(seed)
	target = m.Classes[1+int(seed%uint64(len(m.Classes)-1))].ID
	before, after, edited = editCase(m, class, target)
	return m, target, before, after, edited
}

// onlyClasses keeps the classes whose IDs are in keep, and target. Calls and
// imports into removed classes are kept: they dangle, as they can in source.
func (m jModel) onlyClasses(keep []int, target int) jModel {
	out := m.clone()
	out.Classes = slices.DeleteFunc(out.Classes, func(c jClass) bool { return c.ID != target && !slices.Contains(keep, c.ID) })
	return out
}

// onlyMethods keeps the methods whose IDs are in keep, and targetMethod.
func (m jModel) onlyMethods(keep []int, targetMethod int) jModel {
	out := m.clone()
	for i := range out.Classes {
		out.Classes[i].Methods = slices.DeleteFunc(out.Classes[i].Methods, func(mt jMethod) bool {
			return mt.ID != targetMethod && !slices.Contains(keep, mt.ID)
		})
	}
	return out
}

func dumpTree(tree map[string]string) string {
	var b strings.Builder
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		fmt.Fprintf(&b, "=== %s\n%s", p, tree[p])
	}
	return b.String()
}

func TestJavaModelRendersDeterministicallyAndEveryEditChangesTheTree(t *testing.T) {
	// (the test from Step 1, unchanged)
}
```

Keep the Step 1 test body in place of the comment.

A class with no methods cannot arise: `genModel` gives every class at least one, and `onlyMethods` always keeps the target method. `onlyMethods` may empty a non-target class; `render` handles that.

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/pipeline/ -run TestJavaModel -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: `--- PASS: TestJavaModelRendersDeterministicallyAndEveryEditChangesTheTree`.

If a `supertype` case reports "changed nothing" it is because `target` is class 0's ID; `makeEditCase` picks from index 1 on, so it cannot. If `import` reports it, the target had no import and every class shares its directory: adding an import of class 0 still changes the text.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/oracle_model_test.go
git commit -m "pipeline: a generated Java program and eleven edit classes for the oracle to mutate"
```

---

## Task 8: Mutation tests and a fuzzer over the edit classes, with shrinking

**Depends on:** Task 4, Task 5 (`ddmin`), Task 7.

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/oracle_model_test.go` (Task 7), `internal/pipeline/oracle_test.go` (Task 4: `oracleFull`, `refreshTo`, `compareOracle`, `supersetCheck`, `outcomes`), `internal/pipeline/oracle_shrink_test.go` (Task 5: `ddmin`), `internal/pipeline/oracle_gaps_test.go`.
- Do not touch: Tasks 4, 5 and 7's files, except adding `knownGaps` entries.
- Done when: `go test ./internal/pipeline/ -run TestOracleEditClasses -count=1` passes (live gaps recorded); `go test ./internal/pipeline/ -run '^$' -fuzz FuzzOracleEditClasses -fuzztime 60s` ends without a new failure; `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/oracle_mutation_test.go`

- [ ] **Step 1: Write the tests**

Create `internal/pipeline/oracle_mutation_test.go`:

```go
package pipeline

import (
	"fmt"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// checkEdit runs one before→after edit through the plain tier: equivalence,
// the superset, and for a body-only edit that nothing outside the edited file
// changed outcome (the property stable ids, README §4.1, will rely on).
func checkEdit(t *testing.T, key string, before, after map[string]string, edited string, bodyOnly bool) bool {
	t.Helper()
	inc := oracleFull(t, before, false)
	was := inc.outcomes()
	tr := &SelectionTrace{}
	inc.refreshTo(before, after, false, tr)
	full := oracleFull(t, after, false)
	ok := compareOracle(t, key, inc, full, registry.OracleOptions{})
	rep := supersetCheck(t, key, was, full.outcomes(), tr)
	if len(rep.Missing) > 0 {
		ok = false
	}
	if bodyOnly {
		var outside []string
		for _, p := range rep.Changed {
			if p != edited {
				outside = append(outside, p)
			}
		}
		if len(outside) > 0 {
			oracleFail(t, key+"/body-only", "a body-only edit to %s changed reference outcomes in %v", edited, outside)
			ok = false
		} else {
			oraclePass(t, key+"/body-only")
		}
	}
	return ok
}

// quietEdit is checkEdit without reporting, for the shrinker.
func quietEdit(t *testing.T, before, after map[string]string) bool {
	t.Helper()
	inc := oracleFull(t, before, false)
	was := inc.outcomes()
	tr := &SelectionTrace{}
	inc.refreshTo(before, after, false, tr)
	full := oracleFull(t, after, false)
	core, _ := registry.OracleSectionNames()
	for _, s := range inc.oracle(registry.OracleOptions{}).Diff(full.oracle(registry.OracleOptions{})) {
		if slices.Contains(core, s) {
			return false
		}
	}
	sel := tr.Selected()
	for _, p := range registry.ChangedReferenceFiles(was, full.outcomes()) {
		if !slices.Contains(sel, p) {
			return false
		}
	}
	return true
}

// shrinkModel reduces a failing model to the fewest classes, then the fewest
// methods, for which the same edit still fails, and logs both trees.
func shrinkModel(t *testing.T, key, class string, m jModel, target int) {
	t.Helper()
	fails := func(mm jModel) bool {
		b, a, _ := editCase(mm, class, target)
		return !quietEdit(t, b, a)
	}
	var ids []int
	for _, c := range m.Classes {
		if c.ID != target {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) > 0 {
		m = m.onlyClasses(ddmin(ids, func(s []int) bool { return fails(m.onlyClasses(s, target)) }), target)
	}
	targetMethod := m.class(target).Methods[0].ID
	var mids []int
	for _, c := range m.Classes {
		for _, mt := range c.Methods {
			if mt.ID != targetMethod {
				mids = append(mids, mt.ID)
			}
		}
	}
	if len(mids) > 0 {
		m = m.onlyMethods(ddmin(mids, func(s []int) bool { return fails(m.onlyMethods(s, targetMethod)) }), targetMethod)
	}
	b, a, _ := editCase(m, class, target)
	t.Logf("%s shrinks to %d classes:\n--- before\n%s--- after\n%s", key, len(m.Classes), dumpTree(b), dumpTree(a))
}

func TestOracleEditClasses(t *testing.T) {
	for _, class := range editClassNames {
		for seed := uint64(1); seed <= 3; seed++ {
			t.Run(fmt.Sprintf("%s/%d", class, seed), func(t *testing.T) {
				m, target, before, after, edited := makeEditCase(class, seed)
				key := "edit/" + class
				if !checkEdit(t, key, before, after, edited, class == "body-only") && target >= 0 && testing.Verbose() {
					shrinkModel(t, key, class, m, target)
				}
			})
		}
	}
}

func FuzzOracleEditClasses(f *testing.F) {
	for i := range editClassNames {
		f.Add(uint8(i), uint64(i+1))
	}
	f.Fuzz(func(t *testing.T, ci uint8, seed uint64) {
		class := editClassNames[int(ci)%len(editClassNames)]
		m, target, before, after, edited := makeEditCase(class, seed)
		key := "edit/" + class
		if !checkEdit(t, key, before, after, edited, class == "body-only") && target >= 0 {
			shrinkModel(t, key, class, m, target)
		}
	})
}
```

Shrinking runs only under `-v` in the plain test (it costs many full builds) and always under the fuzzer, where the minimal program is what a developer needs.

- [ ] **Step 2: Run, and record what the oracle finds**

Run: `go test ./internal/pipeline/ -run TestOracleEditClasses -count=1 2>&1 | grep -E 'ORACLE|^(---|ok|FAIL)' | sort | uniq -c | head -40`
Expected: either `ok`, or `ORACLE edit/<class>...` lines. As in Task 4 Step 5, each distinct key goes into `knownGaps` with its owner (`W5` for selection and outcomes). Run once with `-v -run 'TestOracleEditClasses/<class>/1'` for each gap to get its shrunk program, and put the shrunk program's one-line summary in the gap's reason. The `sibling-8-to-9` and `sibling-9-to-8` cases are expected to need the `names` rule to select `app/Main.java`; if they diverge, owner is `W5` (README §4 "candidate-count crossing").

Re-run: expected `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 3: Fuzz for a minute**

Run: `go test ./internal/pipeline/ -run '^$' -fuzz FuzzOracleEditClasses -fuzztime 60s`
Expected: `PASS` and `ok`. A failure writes `testdata/fuzz/FuzzOracleEditClasses/<hash>`; if its key is already a known gap the fuzzer will not fail on it (the gap absorbs it). A new key is a new finding: add it to `knownGaps`, keep the corpus file (it is the regression seed), and include it in the commit.

- [ ] **Step 4: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 5: Commit**

```bash
git add internal/pipeline/oracle_mutation_test.go internal/pipeline/oracle_gaps_test.go
git add internal/pipeline/testdata/fuzz/FuzzOracleEditClasses 2>/dev/null || true
git commit -m "pipeline: every edit class is fuzzed against the oracle and a failure shrinks to a minimal program"
```

---

## Task 9: A measurement connector in `store`, and write-transaction records

**Agent brief**
- Model: sonnet
- Read first: `internal/store/sqlite.go:1-125` (`Options`, `DB`, `Open`; `sql.Open("sqlite", dsn)` and the final `return &DB{...}`); `$(go env GOMODCACHE)/modernc.org/sqlite@v1.56.0/connector.go:40-110` (`NewConnector`); `$(go env GOMODCACHE)/modernc.org/sqlite@v1.56.0/conn.go:1283-1335` (the context methods the wrapper must forward).
- Do not touch: `buildDSN`, `verifyPragmas`, any migration; any package outside `internal/store`.
- Done when: `go test ./internal/store/ -run 'TestTxStats|TestObserveOff' -count=1` passes; `go vet ./... && go test -race ./internal/store/...` passes; `go test -race ./...` still passes (the connector is off by default).

**Files:**
- Create: `internal/store/observe.go`
- Create: `internal/store/observe_test.go`
- Modify: `internal/store/sqlite.go` (`DB` struct, `Open`, a new `Close`)

Design: every measurement in W0 (transaction records, crash points, reader watchdog, SQL capture) is one `database/sql/driver` wrapper around modernc's connector, installed only when a `GRAPHLUME_*` measurement variable is set. With none set `Open` calls `sql.Open("sqlite", dsn)` exactly as today. The repository never calls `(*sql.Conn).Raw` or `Rows.ColumnTypes` (checked: `grep -rn '\.Raw(\|ColumnTypes()' internal --include='*.go'` is empty), so hiding the driver's concrete types behind the wrapper changes nothing a caller can see.

- [ ] **Step 1: Write the failing tests**

Create `internal/store/observe_test.go`:

```go
package store

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// setObserveConfigForTesting replaces the environment-derived configuration
// for one test.
func setObserveConfigForTesting(t *testing.T, c observeConfig) {
	t.Helper()
	observeOnce.Do(func() {})
	old := observeCfg
	observeCfg = c
	t.Cleanup(func() { observeCfg = old })
}

func readTxRecords(t *testing.T, path string) []txRecord {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // G304: a test temp file
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []txRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r txRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("record %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	return out
}

func TestTxStatsRecordsEachWriteTransaction(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tx.jsonl")
	setObserveConfigForTesting(t, observeConfig{txStats: out})
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	if db.obs == nil {
		t.Fatal("measurement on, but the plain driver was opened")
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE t (x INTEGER)`); err != nil { // autocommit write
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ro, err := db.BeginTx(ctx, nil) // a transaction that only reads
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := ro.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := ro.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	recs := readTxRecords(t, out)
	if len(recs) != 2 {
		t.Fatalf("records = %+v, want the CREATE and the INSERT transaction", recs)
	}
	const site = "store.TestTxStatsRecordsEachWriteTransaction"
	if recs[0].Kind != "stmt" || recs[0].Site != site || !recs[0].OK {
		t.Errorf("first record = %+v, want a statement from %s", recs[0], site)
	}
	if recs[1].Kind != "tx" || recs[1].Site != site || !recs[1].OK || recs[1].WALBytes <= 0 || recs[1].PID != os.Getpid() {
		t.Errorf("second record = %+v, want a committed transaction from %s with the WAL's size", recs[1], site)
	}
}

func TestObserveOffOpensThePlainDriver(t *testing.T) {
	setObserveConfigForTesting(t, observeConfig{})
	db, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if db.obs != nil {
		t.Fatal("no measurement variable set, but the measurement connector was installed")
	}
}

func TestObserveConfigFromEnv(t *testing.T) {
	env := map[string]string{EnvTxStats: "/x/tx.jsonl"}
	c := observeConfigFromEnv(func(k string) string { return env[k] })
	if c.txStats != "/x/tx.jsonl" || !c.enabled() {
		t.Fatalf("config = %+v", c)
	}
	if (observeConfigFromEnv(func(string) string { return "" })).enabled() {
		t.Fatal("empty environment enables measurement")
	}
}

func TestIsWriteSQL(t *testing.T) {
	for q, want := range map[string]bool{
		"INSERT INTO t VALUES (1)":                        true,
		"  update t set x = 1":                            true,
		"DELETE FROM t":                                   true,
		"CREATE INDEX i ON t(x)":                          true,
		"WITH a AS (SELECT 1) INSERT INTO t SELECT * FROM a": true,
		"-- note\nINSERT INTO t VALUES (2)":               true,
		"SELECT * FROM t":                                 false,
		"WITH a AS (SELECT 1) SELECT * FROM a":            false,
		"PRAGMA busy_timeout = 10":                        false,
	} {
		if got := isWriteSQL(q); got != want {
			t.Errorf("isWriteSQL(%q) = %v, want %v", q, got, want)
		}
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/store/ -run 'TestTxStats|TestObserve|TestIsWriteSQL' -count=1`
Expected: FAIL to compile, `undefined: observeConfig`, `undefined: observeOnce`, `undefined: txRecord`, `db.obs undefined`, `undefined: EnvTxStats`, `undefined: isWriteSQL`.

- [ ] **Step 3: Implement the connector**

Create `internal/store/observe.go`:

```go
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

// Measurement variables. Each turns on part of the measurement connector;
// with none set, Open uses the driver directly and nothing here runs.
const (
	// EnvTxStats names a file: one JSON line per write transaction.
	EnvTxStats = "GRAPHLUME_TXSTATS"
	// EnvCrashpoint lists or triggers crash points; see crashpoint.go.
	EnvCrashpoint = "GRAPHLUME_CRASHPOINT"
	// EnvReaderWatchdog is a duration: log any read open longer; see watchdog.go.
	EnvReaderWatchdog = "GRAPHLUME_READER_WATCHDOG"
	// EnvSQLCapture names a directory to record INDEXED BY queries in; see sqlcapture.go.
	EnvSQLCapture = "GRAPHLUME_SQL_CAPTURE"
)

type observeConfig struct {
	txStats string
}

func (c observeConfig) enabled() bool { return c.txStats != "" }

var (
	observeOnce sync.Once
	observeCfg  observeConfig
)

func loadObserveConfig() observeConfig {
	observeOnce.Do(func() { observeCfg = observeConfigFromEnv(os.Getenv) })
	return observeCfg
}

func observeConfigFromEnv(get func(string) string) observeConfig {
	return observeConfig{txStats: get(EnvTxStats)}
}

// openSQL opens the pool: the driver itself, or the measurement connector
// around it when a measurement variable is set.
func openSQL(dsn, path string) (*sql.DB, *observer, error) {
	cfg := loadObserveConfig()
	if !cfg.enabled() {
		db, err := sql.Open("sqlite", dsn)
		return db, nil, err
	}
	base, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, nil, err
	}
	obs := newObserver(cfg, path)
	return sql.OpenDB(&observedConnector{base: base, obs: obs}), obs, nil
}

// observer is the per-DB measurement state.
type observer struct {
	cfg  observeConfig
	path string

	mu    sync.Mutex
	txOut *os.File
}

func newObserver(cfg observeConfig, path string) *observer {
	return &observer{cfg: cfg, path: path}
}

func (o *observer) close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.txOut != nil {
		err := o.txOut.Close()
		o.txOut = nil
		return err
	}
	return nil
}

// txRecord is one write transaction (kind "tx") or one autocommit write
// statement (kind "stmt").
type txRecord struct {
	Site     string  `json:"site"`
	Kind     string  `json:"kind"`
	MS       float64 `json:"ms"`
	WALBytes int64   `json:"wal_bytes"`
	PID      int     `json:"pid"`
	OK       bool    `json:"ok"`
}

func (o *observer) walBytes() int64 {
	if o.path == "" {
		return 0
	}
	fi, err := os.Stat(o.path + "-wal")
	if err != nil {
		return 0
	}
	return fi.Size()
}

func (o *observer) record(site, kind string, began time.Time, err error) {
	if o.cfg.txStats == "" {
		return
	}
	rec := txRecord{Site: site, Kind: kind, MS: float64(time.Since(began).Microseconds()) / 1000,
		WALBytes: o.walBytes(), PID: os.Getpid(), OK: err == nil}
	b, jerr := json.Marshal(rec)
	if jerr != nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.txOut == nil {
		f, ferr := os.OpenFile(o.cfg.txStats, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the developer names
		if ferr != nil {
			return
		}
		o.txOut = f
	}
	_, _ = o.txOut.Write(append(b, '\n'))
}

const storePkg = "github.com/satyendrakumarsingh/graphlume/internal/store."

// callerSite names the first function outside database/sql, the driver, the
// runtime and this connector: the code that asked for the statement or
// transaction. "registry.(*Writer).Close", not a full import path.
func callerSite() string {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		fn := f.Function
		skip := strings.HasPrefix(fn, "database/sql.") || strings.HasPrefix(fn, "modernc.org/") ||
			strings.HasPrefix(fn, "runtime.") ||
			strings.HasPrefix(fn, storePkg+"(*observed") || strings.HasPrefix(fn, storePkg+"(*observer)") ||
			strings.HasPrefix(fn, storePkg+"callerSite")
		if !skip && fn != "" {
			return shortFunc(fn)
		}
		if !more {
			return "unknown"
		}
	}
}

func shortFunc(fn string) string {
	if i := strings.LastIndex(fn, "/"); i >= 0 {
		return fn[i+1:]
	}
	return fn
}

// isWriteSQL reports whether a statement writes to the database.
func isWriteSQL(q string) bool {
	s := strings.TrimSpace(q)
	for strings.HasPrefix(s, "--") {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = strings.TrimSpace(s[i+1:])
		} else {
			return false
		}
	}
	u := strings.ToUpper(s)
	for _, kw := range []string{"INSERT", "UPDATE", "DELETE", "REPLACE", "CREATE", "DROP", "ALTER", "VACUUM", "REINDEX", "ANALYZE"} {
		if strings.HasPrefix(u, kw) {
			return true
		}
	}
	if strings.HasPrefix(u, "WITH") {
		for _, kw := range []string{" INSERT ", " UPDATE ", " DELETE ", " REPLACE ", "\nINSERT ", "\nUPDATE ", "\nDELETE "} {
			if strings.Contains(u, kw) {
				return true
			}
		}
	}
	return false
}

type observedConnector struct {
	base driver.Connector
	obs  *observer
}

func (c *observedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &observedConn{conn: conn, obs: c.obs}, nil
}

func (c *observedConnector) Driver() driver.Driver { return c.base.Driver() }

// observedConn forwards every method database/sql uses to modernc's conn.
type observedConn struct {
	conn driver.Conn
	obs  *observer
	tx   *observedTx // the open transaction on this connection, if any
}

var errNotSupported = errors.New("store: the sqlite driver does not support this")

func (c *observedConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *observedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	p, ok := c.conn.(driver.ConnPrepareContext)
	if !ok {
		return nil, errNotSupported
	}
	s, err := p.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &observedStmt{stmt: s, conn: c, query: query}, nil
}

func (c *observedConn) Close() error { return c.conn.Close() }

func (c *observedConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *observedConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	b, ok := c.conn.(driver.ConnBeginTx)
	if !ok {
		return nil, errNotSupported
	}
	site := callerSite()
	t, err := b.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	ot := &observedTx{tx: t, conn: c, site: site, began: time.Now(), readOnly: opts.ReadOnly}
	c.tx = ot
	return ot, nil
}

// exec runs one statement, accounting for it as part of the open
// transaction or, outside one, as its own write.
func (c *observedConn) exec(query string, run func() error) error {
	write := isWriteSQL(query)
	if c.tx != nil {
		if write {
			c.tx.wrote = true
		}
		return run()
	}
	if !write {
		return run()
	}
	site := callerSite()
	began := time.Now()
	err := run()
	c.obs.record(site, "stmt", began, err)
	return err
}

func (c *observedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	e, ok := c.conn.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	var res driver.Result
	err := c.exec(query, func() error {
		var err error
		res, err = e.ExecContext(ctx, query, args)
		return err
	})
	return res, err
}

func (c *observedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := c.conn.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	if c.tx != nil && isWriteSQL(query) { // INSERT ... RETURNING
		c.tx.wrote = true
	}
	return q.QueryContext(ctx, query, args)
}

func (c *observedConn) Ping(ctx context.Context) error {
	if p, ok := c.conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *observedConn) ResetSession(ctx context.Context) error {
	if r, ok := c.conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *observedConn) IsValid() bool {
	if v, ok := c.conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

type observedTx struct {
	tx       driver.Tx
	conn     *observedConn
	site     string
	began    time.Time
	readOnly bool
	wrote    bool
}

func (t *observedTx) Commit() error {
	t.conn.tx = nil
	err := t.tx.Commit()
	if t.wrote && !t.readOnly {
		t.conn.obs.record(t.site, "tx", t.began, err)
	}
	return err
}

func (t *observedTx) Rollback() error {
	t.conn.tx = nil
	err := t.tx.Rollback()
	if t.wrote && !t.readOnly {
		t.conn.obs.record(t.site, "tx", t.began, errors.New("rolled back"))
	}
	return err
}

type observedStmt struct {
	stmt  driver.Stmt
	conn  *observedConn
	query string
}

func (s *observedStmt) Close() error  { return s.stmt.Close() }
func (s *observedStmt) NumInput() int { return s.stmt.NumInput() }

func (s *observedStmt) Exec(args []driver.Value) (driver.Result, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.ExecContext(context.Background(), named)
}

func (s *observedStmt) Query(args []driver.Value) (driver.Rows, error) {
	named := make([]driver.NamedValue, len(args))
	for i, v := range args {
		named[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return s.QueryContext(context.Background(), named)
}

func (s *observedStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	e, ok := s.stmt.(driver.StmtExecContext)
	if !ok {
		return nil, errNotSupported
	}
	var res driver.Result
	err := s.conn.exec(s.query, func() error {
		var err error
		res, err = e.ExecContext(ctx, args)
		return err
	})
	return res, err
}

func (s *observedStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := s.stmt.(driver.StmtQueryContext)
	if !ok {
		return nil, errNotSupported
	}
	if s.conn.tx != nil && isWriteSQL(s.query) {
		s.conn.tx.wrote = true
	}
	return q.QueryContext(ctx, args)
}
```

- [ ] **Step 4: Wire it into `Open`**

In `internal/store/sqlite.go`:

1. In `type DB struct`, after `busyMillis int`, add:

```go
	// obs is the measurement connector's state; nil unless a GRAPHLUME_*
	// measurement variable is set (observe.go).
	obs *observer
```

2. Replace

```go
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
```

with

```go
	db, obs, err := openSQL(dsn, path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
```

3. Replace `return &DB{DB: db, path: path, busyMillis: busyMillis(opts)}, nil` with `return &DB{DB: db, path: path, busyMillis: busyMillis(opts), obs: obs}, nil`.

4. After `func (d *DB) Path() string { return d.path }`, add:

```go
// Close closes the pool and, when measurement is on, its output.
func (d *DB) Close() error {
	err := d.DB.Close()
	if d.obs != nil {
		if cerr := d.obs.close(); err == nil {
			err = cerr
		}
	}
	return err
}
```

- [ ] **Step 5: Run to see it pass**

Run: `go test ./internal/store/ -run 'TestTxStats|TestObserve|TestIsWriteSQL' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for all four tests.

Then the whole store suite through the connector, to prove it is transparent: `GRAPHLUME_TXSTATS=$(mktemp) go test ./internal/store/ ./internal/registry/ -count=1`
Expected: `ok` for both packages.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/store/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/store`.

- [ ] **Step 7: Commit**

```bash
git add internal/store/observe.go internal/store/observe_test.go internal/store/sqlite.go
git commit -m "store: GRAPHLUME_TXSTATS records every write transaction's site, duration and WAL size"
```

---

## Task 10: `GRAPHLUME_CRASHPOINT`: list and trigger every write-transaction boundary

**Depends on:** Task 9.

**Agent brief**
- Model: sonnet
- Read first: `internal/store/observe.go` (Task 9: `observeConfig`, `observedConn.exec`, `observedTx.Commit`), `internal/store/observe_test.go` (`setObserveConfigForTesting`).
- Do not touch: `internal/store/sqlite.go`.
- Done when: `go test ./internal/store/ -run 'TestCrash' -count=1` passes; `go vet ./... && go test -race ./internal/store/...` passes.

**Files:**
- Create: `internal/store/crashpoint.go`
- Create: `internal/store/crashpoint_test.go`
- Modify: `internal/store/observe.go` (config field, four hook calls)

A boundary is a (site, when) pair: `pre-commit` and `post-commit` around a write transaction's commit, `pre-stmt` and `post-stmt` around an autocommit write. `GRAPHLUME_CRASHPOINT=list:<file>` appends `site|when` for every boundary passed, one per line; `GRAPHLUME_CRASHPOINT=<site>|<when>|<n>` exits the process with code 86 at the n-th time that boundary is reached. `os.Exit` runs no deferred function and flushes nothing, which is a process crash; it is not a power loss (SQLite's own durability under power loss is SQLite's, and `synchronous` is W2's).

- [ ] **Step 1: Write the failing tests**

Create `internal/store/crashpoint_test.go`:

```go
package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCrashSpecParses(t *testing.T) {
	for in, want := range map[string]*crashSpec{
		"list:/tmp/b.txt":                        {list: "/tmp/b.txt"},
		"registry.(*Writer).Close|pre-commit|3": {site: "registry.(*Writer).Close", when: "pre-commit", n: 3},
	} {
		got, err := parseCrashSpec(in)
		if err != nil || *got != *want {
			t.Errorf("parseCrashSpec(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"x|pre-commit", "x|sometime|1", "x|pre-commit|0", "x|pre-commit|y"} {
		if _, err := parseCrashSpec(bad); err == nil {
			t.Errorf("parseCrashSpec(%q) accepted", bad)
		}
	}
}

func crashDB(t *testing.T, spec *crashSpec) *DB {
	t.Helper()
	setObserveConfigForTesting(t, observeConfig{crash: spec})
	db, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func writeTx(t *testing.T, db *DB, v int) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (?)`, v); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestCrashpointListsEveryBoundary(t *testing.T) {
	list := filepath.Join(t.TempDir(), "boundaries.txt")
	db := crashDB(t, &crashSpec{list: list})
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	writeTx(t, db, 1)
	b, err := os.ReadFile(list) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	const site = "store.TestCrashpointListsEveryBoundary"
	want := []string{site + "|pre-stmt", site + "|post-stmt", "store.writeTx|pre-commit", "store.writeTx|post-commit"}
	if got := strings.Fields(string(b)); !slices.Equal(got, want) {
		t.Fatalf("boundaries = %v, want %v", got, want)
	}
}

func TestCrashpointFiresAtTheNthOccurrence(t *testing.T) {
	var codes []int
	old := crashExit
	crashExit = func(code int) { codes = append(codes, code) }
	t.Cleanup(func() { crashExit = old })

	db := crashDB(t, &crashSpec{site: "store.writeTx", when: "pre-commit", n: 2})
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	writeTx(t, db, 1)
	if len(codes) != 0 {
		t.Fatalf("fired at the first occurrence: %v", codes)
	}
	writeTx(t, db, 2)
	if !slices.Equal(codes, []int{CrashExitCode}) {
		t.Fatalf("exit codes = %v, want one %d at the second commit", codes, CrashExitCode)
	}
	writeTx(t, db, 3)
	if len(codes) != 1 {
		t.Fatalf("fired again after the n-th occurrence: %v", codes)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/store/ -run 'TestCrash' -count=1`
Expected: FAIL to compile, `undefined: crashSpec`, `undefined: parseCrashSpec`, `undefined: crashExit`, `undefined: CrashExitCode`, `unknown field crash in struct literal`.

- [ ] **Step 3: Implement**

Create `internal/store/crashpoint.go`:

```go
package store

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// CrashExitCode is the exit status of a process a crash point stopped.
const CrashExitCode = 86

// crashExit ends the process at a crash point; a test replaces it.
var crashExit = os.Exit

// crashSpec is a parsed GRAPHLUME_CRASHPOINT: either list (a file to append
// every boundary to) or site, when and n (the boundary to stop at).
type crashSpec struct {
	list string
	site string
	when string
	n    int
}

var crashWhens = map[string]bool{"pre-commit": true, "post-commit": true, "pre-stmt": true, "post-stmt": true}

func parseCrashSpec(s string) (*crashSpec, error) {
	if path, ok := strings.CutPrefix(s, "list:"); ok {
		if path == "" {
			return nil, fmt.Errorf("%s: list: needs a file", EnvCrashpoint)
		}
		return &crashSpec{list: path}, nil
	}
	parts := strings.Split(s, "|")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%s=%q: want list:<file> or <site>|<when>|<n>", EnvCrashpoint, s)
	}
	if !crashWhens[parts[1]] {
		return nil, fmt.Errorf("%s=%q: when must be pre-commit, post-commit, pre-stmt or post-stmt", EnvCrashpoint, s)
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil || n < 1 {
		return nil, fmt.Errorf("%s=%q: n must be a positive integer", EnvCrashpoint, s)
	}
	return &crashSpec{site: parts[0], when: parts[1], n: n}, nil
}

// boundary is called at each write-transaction boundary.
func (o *observer) boundary(site, when string) {
	c := o.cfg.crash
	if c == nil {
		return
	}
	o.mu.Lock()
	if c.list != "" {
		if o.crashList == nil {
			f, err := os.OpenFile(c.list, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the developer names
			if err == nil {
				o.crashList = f
			}
		}
		if o.crashList != nil {
			_, _ = fmt.Fprintf(o.crashList, "%s|%s\n", site, when)
		}
		o.mu.Unlock()
		return
	}
	if site != c.site || when != c.when {
		o.mu.Unlock()
		return
	}
	o.crashSeen++
	fire := o.crashSeen == c.n
	o.mu.Unlock()
	if fire {
		_, _ = fmt.Fprintf(os.Stderr, "graphlume: crash point %s|%s|%d\n", site, when, c.n)
		crashExit(CrashExitCode)
	}
}
```

In `internal/store/observe.go`:

1. Replace the config type, `enabled` and `observeConfigFromEnv` with:

```go
type observeConfig struct {
	txStats string
	crash   *crashSpec
}

func (c observeConfig) enabled() bool { return c.txStats != "" || c.crash != nil }
```

```go
func observeConfigFromEnv(get func(string) string) observeConfig {
	c := observeConfig{txStats: get(EnvTxStats)}
	if s := get(EnvCrashpoint); s != "" {
		spec, err := parseCrashSpec(s)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "graphlume:", err)
		} else {
			c.crash = spec
		}
	}
	return c
}
```

and add `"fmt"` to the imports.

2. In `type observer struct`, after `txOut *os.File`, add:

```go
	crashList *os.File
	crashSeen int
```

3. In `(o *observer) close()`, before the `if o.txOut != nil` block, add:

```go
	if o.crashList != nil {
		_ = o.crashList.Close()
		o.crashList = nil
	}
```

4. In `(c *observedConn) exec`, replace

```go
	site := callerSite()
	began := time.Now()
	err := run()
	c.obs.record(site, "stmt", began, err)
	return err
```

with

```go
	site := callerSite()
	began := time.Now()
	c.obs.boundary(site, "pre-stmt")
	err := run()
	c.obs.record(site, "stmt", began, err)
	if err == nil {
		c.obs.boundary(site, "post-stmt")
	}
	return err
```

5. Replace `(t *observedTx) Commit` with:

```go
func (t *observedTx) Commit() error {
	t.conn.tx = nil
	write := t.wrote && !t.readOnly
	if write {
		t.conn.obs.boundary(t.site, "pre-commit")
	}
	err := t.tx.Commit()
	if write {
		t.conn.obs.record(t.site, "tx", t.began, err)
		if err == nil {
			t.conn.obs.boundary(t.site, "post-commit")
		}
	}
	return err
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/store/ -run 'TestCrash|TestTxStats|TestObserve' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for `TestCrashSpecParses`, `TestCrashpointListsEveryBoundary`, `TestCrashpointFiresAtTheNthOccurrence` and Task 9's tests.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/store/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/store`.

- [ ] **Step 6: Commit**

```bash
git add internal/store/crashpoint.go internal/store/crashpoint_test.go internal/store/observe.go
git commit -m "store: GRAPHLUME_CRASHPOINT lists every write-transaction boundary and can stop the process at any one"
```

---

## Task 11: Crash at every boundary of a full index and a refresh, and recover to the same graph

**Depends on:** Task 1, Task 4, Task 5 (`stepOps`), Task 10.

**Agent brief**
- Model: sonnet
- Read first: `internal/store/crashpoint.go` (Task 10); `internal/pipeline/incremental_test.go:36-90` (how `newHarnessWithConfig` builds and commits a run); `internal/pipeline/oracle_test.go` (Task 4: `fullResolve`, `harness.oracle`); `internal/cli/index.go:355-380` (`ReclaimAbandoned` before a run, the recovery a user gets by re-running `graphlume index`); `internal/registry/read.go:18-20` (`CurrentRun`).
- Do not touch: any non-test file.
- Done when: `GRAPHLUME_CRASH_TESTS=1 go test ./internal/pipeline/ -run TestCrashRecovery -count=1 -timeout 30m` passes (with live failures in `knownGaps`); `go test ./internal/pipeline/ -run TestCrash -count=1` skips cleanly; `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/crash_test.go`

The test re-runs its own test binary as the crashing child (`os.Args[0] -test.run=^TestCrashChild$`), so a crash is a real process exit with the database left as SQLite left it. For every boundary the no-crash run lists, it crashes at that boundary's first and last occurrence, then checks the file (`integrity_check`, `foreign_key_check`, at most one committed run), then runs the recovery a user runs (the same command again) and compares the core oracle sections with the run that never crashed.

- [ ] **Step 1: Write the test**

Create `internal/pipeline/crash_test.go`:

```go
package pipeline

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// crashTree is a small two-language repository; crashAfter is it after a
// signature change with its callers.
var (
	crashTree = applyOps(goHistory[0], []equivOp{
		writeOp("java/Base.java", mixTree["java/Base.java"]),
		writeOp("java/I.java", mixTree["java/I.java"]),
		writeOp("java/Impl.java", mixTree["java/Impl.java"]),
	})
	crashAfter = applyOps(crashTree, stepOps(goHistory[0], goHistory[3]))
)

// openAt opens (migrating) the index at dbPath over root as a harness.
func openAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	walker, err := fs.NewWalker(root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, root: root, db: db, reg: registry.New(db, registry.WithProducerVersion(harnessBuild)), walker: walker}
}

// fullIndexAt is `graphlume index` from nothing, then `graphlume resolve`.
func fullIndexAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	if _, err := h.reg.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := h.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := h.reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	sink := NewRegistrySink(w)
	if _, err := NewRunner(h.walker, Options{}).Run(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	h.fullResolve(false)
	return h
}

// refreshAt is `graphlume index` over an existing index.
func refreshAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	if _, err := h.reg.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := h.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Rehash: true}); err != nil {
		t.Fatal(err)
	}
	return h
}

// recoverAt is what a user runs after a crash: `graphlume index` again, which
// refreshes a committed run or builds one when there is none.
func recoverAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(context.Background())
	if err != nil || run == nil {
		return fullIndexAt(t, dbPath, root)
	}
	return refreshAt(t, dbPath, root)
}

// TestCrashChild is the crashing process. It does nothing unless the parent
// set GRAPHLUME_CRASH_CHILD.
func TestCrashChild(t *testing.T) {
	scenario := os.Getenv("GRAPHLUME_CRASH_CHILD")
	if scenario == "" {
		t.Skip("run by TestCrashRecovery")
	}
	dbPath, root := os.Getenv("GRAPHLUME_CRASH_DB"), os.Getenv("GRAPHLUME_CRASH_ROOT")
	switch scenario {
	case "full-index":
		fullIndexAt(t, dbPath, root)
	case "refresh":
		refreshAt(t, dbPath, root)
	case "recover":
		recoverAt(t, dbPath, root)
	default:
		t.Fatalf("unknown scenario %q", scenario)
	}
}

// child runs one scenario in a fresh process and returns its exit code.
func child(t *testing.T, scenario, dbPath, root, crashpoint string) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashChild$", "-test.count=1") //nolint:gosec // G204: this test binary
	cmd.Env = append(os.Environ(),
		"GRAPHLUME_CRASH_CHILD="+scenario, "GRAPHLUME_CRASH_DB="+dbPath, "GRAPHLUME_CRASH_ROOT="+root,
		store.EnvCrashpoint+"="+crashpoint)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ee.ExitCode() != store.CrashExitCode {
			t.Logf("child %s (%s) exited %d:\n%s", scenario, crashpoint, ee.ExitCode(), out)
		}
		return ee.ExitCode()
	default:
		t.Fatalf("child %s: %v\n%s", scenario, err, out)
		return -1
	}
}

type crashScenario struct {
	name    string
	prepare func(t *testing.T) (dbPath, root string) // a fresh database and tree, ready for the scenario
}

var crashScenarios = []crashScenario{
	{"full-index", func(t *testing.T) (string, string) {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		return filepath.Join(t.TempDir(), "index.db"), root
	}},
	{"refresh", func(t *testing.T) (string, string) {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		dbPath := filepath.Join(t.TempDir(), "index.db")
		h := fullIndexAt(t, dbPath, root)
		_ = h.db.Close()
		for p := range crashTree {
			if _, ok := crashAfter[p]; !ok {
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
					t.Fatal(err)
				}
			}
		}
		writeTree(t, root, crashAfter)
		return dbPath, root
	}},
}

func readBoundaries(t *testing.T, path string) (order []string, count map[string]int) {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	count = map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		b := sc.Text()
		if count[b] == 0 {
			order = append(order, b)
		}
		count[b]++
	}
	return order, count
}

// checkFile is what must hold of the file whatever the crash: SQLite's own
// consistency, the schema's foreign keys, and one committed run at most.
func checkFile(t *testing.T, key, dbPath string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		oracleFail(t, key+"/open", "%v", err)
		return
	}
	defer func() { _ = db.Close() }()
	var ic string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
		oracleFail(t, key+"/integrity", "integrity_check = %q, %v", ic, err)
	}
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		n++
	}
	_ = rows.Close()
	if n > 0 {
		oracleFail(t, key+"/foreign-keys", "%d foreign key violations", n)
	}
	var committed int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM index_runs WHERE committed = 1`).Scan(&committed); err == nil && committed > 1 {
		oracleFail(t, key+"/runs", "%d committed runs", committed)
	}
}

func TestCrashRecovery(t *testing.T) {
	if os.Getenv("GRAPHLUME_CRASH_TESTS") != "1" {
		t.Skip("set GRAPHLUME_CRASH_TESTS=1: crashes a child process at every write-transaction boundary")
	}
	_, derived := registry.OracleSectionNames()
	skip := map[string]bool{}
	for _, s := range derived {
		skip[s] = true
	}
	opts := registry.OracleOptions{SkipSections: skip}

	for _, sc := range crashScenarios {
		t.Run(sc.name, func(t *testing.T) {
			// The run that never crashed.
			dbPath, root := sc.prepare(t)
			if code := child(t, sc.name, dbPath, root, ""); code != 0 {
				t.Fatalf("the uncrashed %s exited %d", sc.name, code)
			}
			want := recoverAt(t, dbPath, root).oracle(opts)

			// Its boundaries.
			dbPath, root = sc.prepare(t)
			list := filepath.Join(t.TempDir(), "boundaries.txt")
			if code := child(t, sc.name, dbPath, root, "list:"+list); code != 0 {
				t.Fatalf("listing boundaries: exit %d", code)
			}
			order, count := readBoundaries(t, list)
			if len(order) == 0 {
				t.Fatal("no write-transaction boundary was passed: the connector is not installed")
			}
			t.Logf("%s passes %d distinct boundaries", sc.name, len(order))

			for _, b := range order {
				occurrences := []int{1}
				if count[b] > 1 {
					occurrences = append(occurrences, count[b])
				}
				for _, n := range occurrences {
					key := fmt.Sprintf("crash/%s/%s|%d", sc.name, b, n)
					dbPath, root := sc.prepare(t)
					if code := child(t, sc.name, dbPath, root, fmt.Sprintf("%s|%d", b, n)); code != store.CrashExitCode {
						t.Errorf("%s: child exited %d, want the crash point's %d", key, code, store.CrashExitCode)
						continue
					}
					checkFile(t, key, dbPath)
					if code := child(t, "recover", dbPath, root, ""); code != 0 {
						oracleFail(t, key+"/recover", "recovery exited %d", code)
						continue
					}
					got := openAt(t, dbPath, root)
					run, err := got.reg.CurrentRun(context.Background())
					if err != nil {
						oracleFail(t, key+"/recover", "no committed run after recovery: %v", err)
						continue
					}
					got.runID = run.ID
					if d := got.oracle(opts).Diff(want); len(d) > 0 {
						oracleFail(t, key, "after recovery, core sections differ from the uncrashed run: %v", d)
					} else {
						oraclePass(t, key)
					}
				}
			}
		})
	}
}
```

- [ ] **Step 2: Run the gate-off path**

Run: `go test ./internal/pipeline/ -run 'TestCrash' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: `--- SKIP: TestCrashChild`, `--- SKIP: TestCrashRecovery`, `ok`.

- [ ] **Step 3: Run the crash matrix**

Run: `GRAPHLUME_CRASH_TESTS=1 go test ./internal/pipeline/ -run TestCrashRecovery -count=1 -timeout 30m -v 2>&1 | grep -E 'passes [0-9]+ distinct|ORACLE|KNOWN|^(---|ok|FAIL)'`
Expected: one `full-index passes N distinct boundaries` and one `refresh passes M distinct boundaries` line (N and M depend on the pipeline; record them in the commit's task report), then either `ok` or `ORACLE crash/...` lines. As in Task 4 Step 5, record each distinct failing key in `knownGaps` with owner `W2` (storage durability, `/integrity`, `/runs`) or `W5` (a recovered graph that differs). A `child exited <other code>` error is a harness bug or a crash outside a boundary: read the logged child output.

- [ ] **Step 4: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 5: Commit**

```bash
git add internal/pipeline/crash_test.go internal/pipeline/oracle_gaps_test.go
git commit -m "pipeline: a crash at any write-transaction boundary of index or refresh recovers to the uncrashed graph"
```

---

## Task 12: `GRAPHLUME_READER_WATCHDOG`: log any read held open past 30 s, with its stack

**Depends on:** Task 10 (both edit `observe.go`; run them in order).

**Agent brief**
- Model: sonnet
- Read first: `internal/store/observe.go` (Tasks 9 and 10), `docs/rfc-review/research/storage.md` (the WAL pin: a long reader stops checkpoints from resetting the log), `internal/store/observe_test.go` (`setObserveConfigForTesting`).
- Do not touch: `internal/store/sqlite.go`, `internal/store/crashpoint.go`. This task measures; it does not end or shorten any reader (that is W2).
- Done when: `go test ./internal/store/ -run 'TestReaderWatchdog' -count=1` passes; `go vet ./... && go test -race ./internal/store/...` passes.

**Files:**
- Create: `internal/store/watchdog.go`
- Create: `internal/store/watchdog_test.go`
- Modify: `internal/store/observe.go`

A read pins the WAL from the first step of a query until its rows are closed, and a transaction from begin to commit or rollback. The watchdog tracks both, and once a minute-scale threshold passes (default 30 s; `GRAPHLUME_READER_WATCHDOG=1` means 30 s, any Go duration sets it) writes the age, the site and the stack where the read began to `<index dir>/logs/reader-watchdog.log` (stderr for an in-memory database). Stacks are captured as program counters at begin and symbolized only when logged.

- [ ] **Step 1: Write the failing test**

Create `internal/store/watchdog_test.go`:

```go
package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReaderWatchdogLogsALongReader(t *testing.T) {
	setObserveConfigForTesting(t, observeConfig{watchdog: 50 * time.Millisecond})
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, Options{Path: filepath.Join(dir, "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`CREATE TABLE t (x INTEGER)`, `INSERT INTO t VALUES (1), (2)`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	// A quick read is not reported.
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := db.LongReaders(); got != 0 {
		t.Fatalf("a closed read was reported: LongReaders = %d", got)
	}

	// A read left open is.
	rows, err := db.QueryContext(ctx, `SELECT x FROM t`)
	if err != nil {
		t.Fatal(err)
	}
	rows.Next()
	deadline := time.Now().Add(5 * time.Second)
	for db.LongReaders() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if db.LongReaders() != 1 {
		t.Fatalf("LongReaders = %d, want 1", db.LongReaders())
	}
	_ = rows.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(dir, "logs", "reader-watchdog.log")) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for _, want := range []string{"read open", "store.TestReaderWatchdogLogsALongReader", "watchdog_test.go", "closed after"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
}

func TestReaderWatchdogConfig(t *testing.T) {
	for in, want := range map[string]time.Duration{"1": 30 * time.Second, "5s": 5 * time.Second, "": 0, "nonsense": 0} {
		c := observeConfigFromEnv(func(k string) string {
			if k == EnvReaderWatchdog {
				return in
			}
			return ""
		})
		if c.watchdog != want {
			t.Errorf("%s=%q: watchdog %v, want %v", EnvReaderWatchdog, in, c.watchdog, want)
		}
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/store/ -run 'TestReaderWatchdog' -count=1`
Expected: FAIL to compile, `unknown field watchdog in struct literal`, `db.LongReaders undefined`.

- [ ] **Step 3: Implement**

Create `internal/store/watchdog.go`:

```go
package store

import (
	"database/sql/driver"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultReaderWatchdog is the age past which an open read is reported.
const DefaultReaderWatchdog = 30 * time.Second

type readerEntry struct {
	site   string
	began  time.Time
	pcs    []uintptr
	logged bool
}

// readerTable tracks every open read of one DB and reports the old ones.
type readerTable struct {
	threshold time.Duration
	logPath   string

	mu   sync.Mutex
	next int64
	open map[int64]*readerEntry
	out  io.Writer
	file *os.File

	long  atomic.Int64
	stopc chan struct{}
	done  chan struct{}
}

func newReaderTable(threshold time.Duration, dbPath string) *readerTable {
	r := &readerTable{threshold: threshold, open: map[int64]*readerEntry{},
		stopc: make(chan struct{}), done: make(chan struct{})}
	if dbPath != "" {
		r.logPath = filepath.Join(filepath.Dir(dbPath), "logs", "reader-watchdog.log")
	}
	go r.run()
	return r
}

func (r *readerTable) begin(site string) int64 {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(3, pcs)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	r.open[r.next] = &readerEntry{site: site, began: time.Now(), pcs: pcs[:n]}
	return r.next
}

func (r *readerTable) end(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.open[id]
	if !ok {
		return
	}
	delete(r.open, id)
	if e.logged {
		r.writeLocked(fmt.Sprintf("%s reader-watchdog: read from %s closed after %s\n",
			time.Now().Format(time.RFC3339), e.site, time.Since(e.began).Round(time.Millisecond)))
	}
}

func (r *readerTable) scan(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.open {
		age := now.Sub(e.began)
		if e.logged || age < r.threshold {
			continue
		}
		e.logged = true
		r.long.Add(1)
		var b []byte
		b = fmt.Appendf(b, "%s reader-watchdog: read open %s at %s (pid %d)\n",
			now.Format(time.RFC3339), age.Round(time.Millisecond), e.site, os.Getpid())
		frames := runtime.CallersFrames(e.pcs)
		for {
			f, more := frames.Next()
			b = fmt.Appendf(b, "\t%s\n\t\t%s:%d\n", f.Function, f.File, f.Line)
			if !more {
				break
			}
		}
		r.writeLocked(string(b))
	}
}

func (r *readerTable) writeLocked(s string) {
	if r.out == nil {
		r.out = os.Stderr
		if r.logPath != "" {
			if err := os.MkdirAll(filepath.Dir(r.logPath), 0o700); err == nil {
				f, err := os.OpenFile(r.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // G304: a fixed name beside the index
				if err == nil {
					r.file, r.out = f, f
				}
			}
		}
	}
	_, _ = io.WriteString(r.out, s)
}

func (r *readerTable) run() {
	tick := time.NewTicker(max(r.threshold/10, 10*time.Millisecond))
	defer tick.Stop()
	defer close(r.done)
	for {
		select {
		case <-r.stopc:
			return
		case now := <-tick.C:
			r.scan(now)
		}
	}
}

func (r *readerTable) stop() {
	close(r.stopc)
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

// observedRows ends its read when closed.
type observedRows struct {
	driver.Rows
	end func()
}

func (r *observedRows) Close() error {
	err := r.Rows.Close()
	if r.end != nil {
		r.end()
		r.end = nil
	}
	return err
}

// LongReaders is how many reads the watchdog has reported as open past its
// threshold since the DB was opened; 0 when the watchdog is off.
func (d *DB) LongReaders() int64 {
	if d.obs == nil || d.obs.readers == nil {
		return 0
	}
	return d.obs.readers.long.Load()
}
```

In `internal/store/observe.go`:

1. Config:

```go
type observeConfig struct {
	txStats  string
	crash    *crashSpec
	watchdog time.Duration
}

func (c observeConfig) enabled() bool { return c.txStats != "" || c.crash != nil || c.watchdog > 0 }
```

and in `observeConfigFromEnv`, before `return c`:

```go
	switch v := get(EnvReaderWatchdog); v {
	case "":
	case "1":
		c.watchdog = DefaultReaderWatchdog
	default:
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.watchdog = d
		} else {
			_, _ = fmt.Fprintf(os.Stderr, "graphlume: %s=%q is not a duration; the watchdog is off\n", EnvReaderWatchdog, v)
		}
	}
```

2. `observer` gains `readers *readerTable`; `newObserver` becomes:

```go
func newObserver(cfg observeConfig, path string) *observer {
	o := &observer{cfg: cfg, path: path}
	if cfg.watchdog > 0 {
		o.readers = newReaderTable(cfg.watchdog, path)
	}
	return o
}
```

and `close()` begins with:

```go
	if o.readers != nil {
		o.readers.stop()
	}
```

(before `o.mu.Lock()`, since `stop` waits for the scanner).

3. `observedTx` gains `reader int64`. In `(c *observedConn) BeginTx`, after `ot := &observedTx{...}`:

```go
	if c.obs.readers != nil {
		ot.reader = c.obs.readers.begin(site)
	}
```

In both `Commit` and `Rollback`, right after `t.conn.tx = nil`:

```go
	if t.reader != 0 {
		defer t.conn.obs.readers.end(t.reader)
	}
```

4. Reads outside a transaction. In `(c *observedConn) QueryContext`, replace `return q.QueryContext(ctx, query, args)` with:

```go
	rows, err := q.QueryContext(ctx, query, args)
	return c.track(rows, err)
```

and in `(s *observedStmt) QueryContext`, replace `return q.QueryContext(ctx, args)` with:

```go
	rows, err := q.QueryContext(ctx, args)
	return s.conn.track(rows, err)
```

and add to `observe.go`:

```go
// track registers rows read outside a transaction with the watchdog; a
// transaction's reads are covered by the transaction's own entry.
func (c *observedConn) track(rows driver.Rows, err error) (driver.Rows, error) {
	if err != nil || c.obs.readers == nil || c.tx != nil {
		return rows, err
	}
	id := c.obs.readers.begin(callerSite())
	return &observedRows{Rows: rows, end: func() { c.obs.readers.end(id) }}, nil
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/store/ -run 'TestReaderWatchdog|TestTxStats|TestCrash|TestObserve' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for both watchdog tests and the earlier ones.

Then: `GRAPHLUME_READER_WATCHDOG=1 go test ./internal/store/ ./internal/registry/ -count=1` → `ok` twice (the watchdog is transparent).

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/store/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/store`.

- [ ] **Step 6: Commit**

```bash
git add internal/store/watchdog.go internal/store/watchdog_test.go internal/store/observe.go
git commit -m "store: GRAPHLUME_READER_WATCHDOG logs any read held open past 30 seconds with where it began"
```

---

## Task 13: `EXPLAIN QUERY PLAN` goldens for every `INDEXED BY` query

**Depends on:** Task 12 (edits `observe.go` after it).

**Agent brief**
- Model: sonnet
- Read first: `internal/store/observe.go` (Tasks 9-12); `internal/graph/neighbours.go:150-165` (the one hint built at run time); `internal/registry/filelinks.go:50-60` (`idx_edges_conf`, the hint the review singled out); `internal/registry/filelinks_test.go:150-175` (the existing single-query plan test, the pattern this generalizes).
- Do not touch: any file outside `internal/store` and `scripts/`. A plan that does not use its hint is reported, not fixed (W2).
- Done when: `go test ./internal/store/ -run 'TestIndexedBy|TestNormalizeSQL' -count=1` passes against committed goldens; `go vet ./... && go test -race ./internal/store/...` passes.

**Files:**
- Create: `internal/store/sqlcapture.go`
- Create: `internal/store/sqlcapture_test.go`
- Create: `internal/store/planaudit_test.go`
- Create: `scripts/planaudit-capture.sh`
- Generate: `internal/store/testdata/planaudit/{queries.jsonl,plans.golden,sites.golden,uncovered.golden}`
- Modify: `internal/store/observe.go`

Two independent inventories, cross-checked. **Sites**: every Go string literal under `internal/` (not tests) that contains `INDEXED BY`, found by parsing, with the index it names (`<dynamic>` for `neighbours.go:160`). **Queries**: the full SQL text of every `INDEXED BY` statement the test suite actually ran, captured by `GRAPHLUME_SQL_CAPTURE`. Each captured query gets its plan in `plans.golden` and must use every index it hints; each site not found inside any captured query is listed in `uncovered.golden`, so a hint no test reaches is visible.

- [ ] **Step 1: Write the failing tests**

Create `internal/store/sqlcapture_test.go`:

```go
package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeSQL(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT  a\n\t FROM t INDEXED BY idx_t WHERE x IN (?, ?,?)": "SELECT a FROM t INDEXED BY idx_t WHERE x IN (?)",
		"SELECT a FROM t WHERE x IN (?)":                            "SELECT a FROM t WHERE x IN (?)",
	} {
		if got := normalizeSQL(in); got != want {
			t.Errorf("normalizeSQL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSQLCaptureRecordsIndexedByQueriesOnce(t *testing.T) {
	dir := t.TempDir()
	setObserveConfigForTesting(t, observeConfig{sqlCapture: dir})
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`CREATE TABLE t (x INTEGER)`, `CREATE INDEX idx_t ON t(x)`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM t INDEXED BY idx_t WHERE x IN (?, ?)`, 1, 2).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "indexed-by-*.jsonl"))
	if len(files) != 1 {
		t.Fatalf("capture files = %v", files)
	}
	b, err := os.ReadFile(files[0]) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := `{"site":"store.TestSQLCaptureRecordsIndexedByQueriesOnce","sql":"SELECT count(*) FROM t INDEXED BY idx_t WHERE x IN (?)"}`
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("captured:\n%s\nwant one line:\n%s", b, want)
	}
}
```

Create `internal/store/planaudit_test.go`:

```go
package store

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type capturedQuery struct {
	Site string `json:"site"`
	SQL  string `json:"sql"`
}

const planauditDir = "testdata/planaudit"

func loadCaptured(t *testing.T) []capturedQuery {
	t.Helper()
	f, err := os.Open(filepath.Join(planauditDir, "queries.jsonl"))
	if err != nil {
		t.Skipf("no captured queries (%v): run scripts/planaudit-capture.sh", err)
	}
	defer func() { _ = f.Close() }()
	var out []capturedQuery
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		var q capturedQuery
		if err := json.Unmarshal(sc.Bytes(), &q); err != nil {
			t.Fatalf("queries.jsonl: %v", err)
		}
		out = append(out, q)
	}
	return out
}

func planGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(planauditDir, name)
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(planauditDir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path) //nolint:gosec // G304: a fixed testdata name
	if err != nil {
		t.Fatalf("%v: run scripts/planaudit-capture.sh to create it", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from what the code now produces; if the change is intended, run with GRAPHLUME_UPDATE_GOLDEN=1 and review the diff.\n--- got\n%s", name, got)
	}
}

var (
	hintRe     = regexp.MustCompile(`INDEXED BY\s+(\w+)`)
	numberedRe = regexp.MustCompile(`\?(\d+)`)
	namedRe    = regexp.MustCompile(`[:@$]([A-Za-z_]\w*)`)
	fmtVerbRe  = regexp.MustCompile(`%[-+# 0]*[0-9]*[a-zA-Z]`)
)

// nullArgs binds NULL to every parameter of q, positional and named.
func nullArgs(q string) []any {
	n := 0
	for _, m := range numberedRe.FindAllStringSubmatch(q, -1) {
		if v, _ := strconv.Atoi(m[1]); v > n {
			n = v
		}
	}
	if n == 0 {
		n = strings.Count(q, "?")
	}
	args := make([]any, n)
	seen := map[string]bool{}
	for _, m := range namedRe.FindAllStringSubmatch(q, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			args = append(args, sql.Named(m[1], nil))
		}
	}
	return args
}

func explain(ctx context.Context, db *DB, q string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, nullArgs(q)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			return nil, err
		}
		out = append(out, detail)
	}
	return out, rows.Err()
}

// TestIndexedByPlans plans every captured INDEXED BY query against a freshly
// migrated schema: the plan must use each hinted index, and the plans are
// pinned so a schema or SQLite change that moves one is seen.
func TestIndexedByPlans(t *testing.T) {
	qs := loadCaptured(t)
	ctx := context.Background()
	db, err := OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var b strings.Builder
	for _, q := range qs {
		fmt.Fprintf(&b, "### %s\n%s\n", q.Site, q.SQL)
		plan, err := explain(ctx, db, q.SQL)
		if err != nil {
			if strings.Contains(err.Error(), "no such table") {
				fmt.Fprintf(&b, "  (needs a table its caller creates: %v)\n", err)
				continue
			}
			t.Errorf("%s: EXPLAIN QUERY PLAN failed: %v\n%s", q.Site, err, q.SQL)
			continue
		}
		for _, l := range plan {
			fmt.Fprintf(&b, "  %s\n", l)
		}
		for _, m := range hintRe.FindAllStringSubmatch(q.SQL, -1) {
			if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "INDEX "+m[1]) }) {
				t.Errorf("%s: the plan does not use the hinted %s:\n  %s", q.Site, m[1], strings.Join(plan, "\n  "))
			}
		}
	}
	planGolden(t, "plans.golden", b.String())
}

type hintSite struct {
	pos   string // internal/<path>:<line>
	index string // the hinted index, or <dynamic>
	text  string // the literal, normalized
}

// indexedBySites parses every non-test Go file under internal/ and returns
// each INDEXED BY in a string literal.
func indexedBySites(t *testing.T) []hintSite {
	t.Helper()
	root := filepath.Join("..")
	var out []hintSite
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.Contains(s, "INDEXED BY") {
				return true
			}
			pos := fmt.Sprintf("internal/%s:%d", filepath.ToSlash(rel), fset.Position(lit.Pos()).Line)
			names := hintRe.FindAllStringSubmatch(s, -1)
			if len(names) == 0 {
				out = append(out, hintSite{pos: pos, index: "<dynamic>", text: normalizeSQL(s)})
			}
			for _, m := range names {
				out = append(out, hintSite{pos: pos, index: m[1], text: normalizeSQL(s)})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(out, func(a, b hintSite) int { return strings.Compare(a.pos+" "+a.index, b.pos+" "+b.index) })
	return out
}

// covered reports whether some captured query contains the literal: every
// piece of it between format verbs, at least 8 bytes long, in one query.
func covered(site hintSite, qs []capturedQuery) bool {
	var parts []string
	for _, p := range fmtVerbRe.Split(site.text, -1) {
		if p = strings.TrimSpace(p); len(p) >= 8 {
			parts = append(parts, p)
		}
	}
	for _, q := range qs {
		all := true
		for _, p := range parts {
			if !strings.Contains(q.SQL, p) {
				all = false
				break
			}
		}
		if all && len(parts) > 0 {
			return true
		}
	}
	return false
}

// TestIndexedBySites pins the inventory of INDEXED BY hints in the source and
// lists the ones no test runs.
func TestIndexedBySites(t *testing.T) {
	sites := indexedBySites(t)
	var b strings.Builder
	for _, s := range sites {
		fmt.Fprintf(&b, "%s %s\n", s.pos, s.index)
	}
	planGolden(t, "sites.golden", b.String())

	qs := loadCaptured(t)
	var u strings.Builder
	for _, s := range sites {
		if !covered(s, qs) {
			fmt.Fprintf(&u, "%s %s\n", s.pos, s.index)
		}
	}
	planGolden(t, "uncovered.golden", u.String())
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/store/ -run 'TestIndexedBy|TestNormalizeSQL|TestSQLCapture' -count=1`
Expected: FAIL to compile, `undefined: normalizeSQL`, `unknown field sqlCapture in struct literal`.

- [ ] **Step 3: Implement the capture**

Create `internal/store/sqlcapture.go`:

```go
package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var inListRe = regexp.MustCompile(`\(\s*\?(?:\s*,\s*\?)+\s*\)`)

// normalizeSQL collapses whitespace and every IN list of placeholders, so one
// query built for different list lengths is one entry.
func normalizeSQL(q string) string {
	return inListRe.ReplaceAllString(strings.Join(strings.Fields(q), " "), "(?)")
}

// sqlCapture records each distinct INDEXED BY statement this process runs.
type sqlCapture struct {
	dir  string
	mu   sync.Mutex
	seen map[string]bool
	file *os.File
}

func (c *sqlCapture) note(site, query string) {
	if !strings.Contains(query, "INDEXED BY") {
		return
	}
	norm := normalizeSQL(query)
	c.mu.Lock()
	defer c.mu.Unlock()
	key := site + "\x00" + norm
	if c.seen[key] {
		return
	}
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	c.seen[key] = true
	if c.file == nil {
		if err := os.MkdirAll(c.dir, 0o750); err != nil {
			return
		}
		f, err := os.OpenFile(filepath.Join(c.dir, fmt.Sprintf("indexed-by-%d.jsonl", os.Getpid())), //nolint:gosec // G304: a directory the developer names
			os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		c.file = f
	}
	b, err := json.Marshal(struct {
		Site string `json:"site"`
		SQL  string `json:"sql"`
	}{site, norm})
	if err == nil {
		_, _ = c.file.Write(append(b, '\n'))
	}
}

func (c *sqlCapture) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
}
```

In `internal/store/observe.go`:

1. `observeConfig` gains `sqlCapture string`; `enabled()` gains `|| c.sqlCapture != ""`; `observeConfigFromEnv` sets `c.sqlCapture = get(EnvSQLCapture)` before `return c`.
2. `observer` gains `capture *sqlCapture`; in `newObserver`, before `return o`:

```go
	if cfg.sqlCapture != "" {
		o.capture = &sqlCapture{dir: cfg.sqlCapture}
	}
```

and in `close()`, after the readers block:

```go
	if o.capture != nil {
		o.capture.close()
	}
```

3. Add:

```go
func (c *observedConn) captureSQL(query string) {
	if c.obs.capture != nil && strings.Contains(query, "INDEXED BY") {
		c.obs.capture.note(callerSite(), query)
	}
}
```

and call `c.captureSQL(query)` as the first statement of `(c *observedConn) PrepareContext`, `(c *observedConn) ExecContext` and `(c *observedConn) QueryContext`.

- [ ] **Step 4: Run the unit tests**

Run: `go test ./internal/store/ -run 'TestNormalizeSQL|TestSQLCapture' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for both.

- [ ] **Step 5: Write the capture script**

Create `scripts/planaudit-capture.sh` (mode 0755):

```bash
#!/usr/bin/env bash
# planaudit-capture.sh: capture every INDEXED BY statement the test suite runs
# and regenerate the plan goldens in internal/store/testdata/planaudit.
# Runs the tests only; writes nothing outside a temp directory and that one
# testdata directory.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
cd "$here"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
GRAPHLUME_SQL_CAPTURE="$tmp" go test ./internal/... -count=1 >/dev/null || {
  echo "the test suite failed; captured queries may be incomplete" >&2
}
out=internal/store/testdata/planaudit
mkdir -p "$out"
cat "$tmp"/indexed-by-*.jsonl | LC_ALL=C sort -u > "$out/queries.jsonl"
echo "captured $(wc -l < "$out/queries.jsonl") distinct INDEXED BY statements"
GRAPHLUME_UPDATE_GOLDEN=1 go test ./internal/store/ -run 'TestIndexedBy' -count=1
echo "sites: $(wc -l < "$out/sites.golden"), not run by any test: $(wc -l < "$out/uncovered.golden")"
```

Expected output shape:

```
captured <N> distinct INDEXED BY statements
ok  	github.com/satyendrakumarsingh/graphlume/internal/store	<t>s
sites: 48, not run by any test: <U>
```

- [ ] **Step 6: Generate the goldens and check them**

Run: `scripts/planaudit-capture.sh`
Expected: as above. `sites: 48` is the planning-time inventory (47 named hints on 12 indexes in 19 files plus `internal/graph/neighbours.go:160 <dynamic>`, correction C7); a different number means the source changed since planning, which is fine but goes in the task report. The run FAILS if any captured plan does not use its hinted index: that is a finding for W2, not for this task. Record it by adding to `planaudit_test.go`:

```go
// knownUnusedHints are hinted indexes a plan does not use, recorded for W2.
var knownUnusedHints = map[string]string{
	// "<site> <index>": "W2: <one line>",
}
```

and, in `TestIndexedByPlans`, guard the `t.Errorf` with `if _, ok := knownUnusedHints[q.Site+" "+m[1]]; !ok { ... }`. Fill the map from the failures, then re-run.

Then, without the update flag: `go test ./internal/store/ -run 'TestIndexedBy' -count=1` → `ok`.

Read `uncovered.golden`: these hints run in no test. List them in the commit's task report; W2 owns adding tests for them.

- [ ] **Step 7: Vet and race**

Run: `go vet ./... && go test -race ./internal/store/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/store`.

- [ ] **Step 8: Commit**

```bash
chmod +x scripts/planaudit-capture.sh
git add internal/store/sqlcapture.go internal/store/sqlcapture_test.go internal/store/planaudit_test.go internal/store/observe.go internal/store/testdata/planaudit scripts/planaudit-capture.sh
git commit -m "store: every INDEXED BY query's plan is pinned by a golden and must use the index it names"
```

---

## Task 14: Golden v7 index fixtures and a migrate-forward test

**Depends on:** Task 1, Task 4 (`fullResolve`, `refreshTo`, `harness.oracle`), Task 11 (`openAt`).

**Agent brief**
- Model: sonnet
- Read first: `internal/store/migrate.go:140-260` (`Migrate`, `SchemaVersion`, `LatestVersion`), `internal/store/migrations/` (latest is `0007_markdown_headings.sql`, so the current schema is v7), `internal/pipeline/oracle_test.go` (Task 4), `internal/pipeline/incremental.go:121-130` (`DiffWith`).
- Do not touch: any migration, any non-test file.
- Done when: `GRAPHLUME_UPDATE_GOLDEN=1 go test ./internal/pipeline/ -run TestGoldenV7Generate -count=1` writes the four fixture files; `go test ./internal/pipeline/ -run TestGoldenV7 -count=1` passes; `go vet ./... && go test -race ./internal/pipeline/...` passes.

**Files:**
- Create: `internal/pipeline/golden_v7_test.go`
- Generate: `internal/pipeline/testdata/golden/v7/mixed.db`, `mixed.json`, `incremental.db`, `incremental.json`

Two frozen v7 indexes, one built in one pass (`mixed`) and one brought to the same tree by an incremental pass (`incremental`, whose row ids and history differ). The test copies each to a temp directory, migrates it with the current binary, and checks: SQLite integrity and foreign keys; `RegistryDigest` equal to the manifest's (the v1 digest's contract is that it does not move); each oracle core section equal to the manifest's while the oracle version is the one the manifest was sealed with; and a refresh over the same tree finds nothing to do. When a later migration changes a section on purpose, `GRAPHLUME_UPDATE_GOLDEN=1` with a schema newer than 7 **reseals** the oracle part of the manifests from the migrated fixtures, after the registry digest check has passed; the `.db` files are never rewritten once the schema is past 7.

- [ ] **Step 1: Write the test and the generator**

Create `internal/pipeline/golden_v7_test.go`:

```go
package pipeline

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

const goldenV7Dir = "testdata/golden/v7"

// goldenV7Tree is every language of mixTree plus the go/types module and a
// configuration key and table access, so the side tables have rows.
var goldenV7Tree = func() map[string]string {
	t := map[string]string{}
	for k, v := range mixTree {
		t[k] = v
	}
	for k, v := range goTypesFiles {
		t[k] = v
	}
	t["p/store.go"] = "package p\n\nimport \"os\"\n\nfunc Load() string {\n\tdb.Query(\"SELECT id FROM orders\")\n\treturn os.Getenv(\"ORDERS_URL\")\n}\n"
	t["db/schema.sql"] = "CREATE TABLE orders (id INTEGER PRIMARY KEY, total INTEGER);\n"
	return t
}()

type goldenManifest struct {
	SchemaVersion  int               `json:"schema_version"`
	RunID          int64             `json:"run_id"`
	RegistryDigest string            `json:"registry_digest"`
	OracleSections map[string]string `json:"oracle_sections"`
}

func goldenCoreOpts() registry.OracleOptions {
	_, derived := registry.OracleSectionNames()
	skip := map[string]bool{}
	for _, s := range derived {
		skip[s] = true
	}
	return registry.OracleOptions{SkipSections: skip}
}

func sealManifest(t *testing.T, h *harness, version int, path string) {
	t.Helper()
	rd, err := h.reg.RegistryDigest(context.Background(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	m := goldenManifest{SchemaVersion: version, RunID: h.runID, RegistryDigest: rd, OracleSections: h.oracle(goldenCoreOpts()).Sections}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func vacuumInto(t *testing.T, h *harness, path string) {
	t.Helper()
	_ = os.Remove(path)
	if _, err := h.db.ExecContext(context.Background(), `VACUUM INTO ?`, path); err != nil {
		t.Fatal(err)
	}
}

// TestGoldenV7Generate writes the fixtures. It refuses unless the schema is
// still v7: a fixture written by a later schema would not test migrating
// from v7.
func TestGoldenV7Generate(t *testing.T) {
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") != "1" {
		t.Skip("set GRAPHLUME_UPDATE_GOLDEN=1 to write the v7 fixtures")
	}
	latest, err := store.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if latest != 7 {
		t.Skipf("schema is v%d; the v7 fixtures can only be written by a v7 build (reseal runs in TestGoldenV7MigratesForward)", latest)
	}
	if err := os.MkdirAll(goldenV7Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	mixed := oracleFull(t, goldenV7Tree, false)
	vacuumInto(t, mixed, filepath.Join(goldenV7Dir, "mixed.db"))
	sealManifest(t, mixed, 7, filepath.Join(goldenV7Dir, "mixed.json"))

	start := applyOps(goldenV7Tree, []equivOp{removeOp("p/store.go"), removeOp("java/Impl.java")})
	inc := oracleFull(t, start, false)
	inc.refreshTo(start, goldenV7Tree, false, nil)
	vacuumInto(t, inc, filepath.Join(goldenV7Dir, "incremental.db"))
	sealManifest(t, inc, 7, filepath.Join(goldenV7Dir, "incremental.json"))
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from) //nolint:gosec // G304: a fixed testdata name
	if err != nil {
		t.Fatalf("%v: generate the fixtures with GRAPHLUME_UPDATE_GOLDEN=1 go test -run TestGoldenV7Generate on a v7 build", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(to) //nolint:gosec // G304: a test temp path
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestGoldenV7MigratesForward(t *testing.T) {
	for _, name := range []string{"mixed", "incremental"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			var want goldenManifest
			b, err := os.ReadFile(filepath.Join(goldenV7Dir, name+".json")) //nolint:gosec // G304: a fixed testdata name
			if err != nil {
				t.Fatalf("%v: generate the fixtures first", err)
			}
			if err := json.Unmarshal(b, &want); err != nil {
				t.Fatal(err)
			}
			dbPath := filepath.Join(t.TempDir(), "index.db")
			copyFile(t, filepath.Join(goldenV7Dir, name+".db"), dbPath)
			root := t.TempDir()
			writeTree(t, root, goldenV7Tree)

			raw, err := store.Open(ctx, store.Options{Path: dbPath})
			if err != nil {
				t.Fatal(err)
			}
			if v, err := store.SchemaVersion(ctx, raw.DB); err != nil || v != 7 {
				t.Fatalf("fixture schema = %d, %v; want 7", v, err)
			}
			_ = raw.Close()

			h := openAt(t, dbPath, root) // migrates to the current schema
			h.runID = want.RunID
			var ic string
			if err := h.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
				t.Fatalf("integrity_check after migrating = %q, %v", ic, err)
			}
			var fk int
			if err := h.db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
				t.Fatalf("foreign key violations after migrating = %d, %v", fk, err)
			}
			rd, err := h.reg.RegistryDigest(ctx, h.runID)
			if err != nil || rd != want.RegistryDigest {
				t.Fatalf("registry digest after migrating = %s, %v; the v7 index had %s", rd, err, want.RegistryDigest)
			}
			got := h.oracle(goldenCoreOpts())
			latest, _ := store.LatestVersion()
			if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" && latest > 7 {
				sealManifest(t, h, 7, filepath.Join(goldenV7Dir, name+".json"))
				t.Logf("resealed %s.json against schema v%d", name, latest)
				return
			}
			for section, d := range want.OracleSections {
				if got.Sections[section] != d {
					t.Errorf("section %s changed by migrating: rows now\n%v", section, h.oracleRows(section, registry.OracleOptions{}))
				}
			}

			changes, err := DiffWith(ctx, h.reg, h.runID, h.walker, harnessBuild, DiffOptions{Rehash: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, ch := range changes {
				if ch.Kind != ChangeSame {
					t.Errorf("after migrating, the unchanged tree reads as changed: %s (%v)", ch.Path, ch.Kind)
				}
			}
		})
	}
}
```

`openAt` is defined in Task 11's `crash_test.go`, which is why this task depends on Task 11.

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/pipeline/ -run TestGoldenV7MigratesForward -count=1`
Expected: FAIL, `open testdata/golden/v7/mixed.json: no such file or directory: generate the fixtures first`.

- [ ] **Step 3: Generate the fixtures**

Run: `GRAPHLUME_UPDATE_GOLDEN=1 go test ./internal/pipeline/ -run TestGoldenV7Generate -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: `--- PASS: TestGoldenV7Generate`; `ls -la internal/pipeline/testdata/golden/v7` lists `mixed.db`, `mixed.json`, `incremental.db`, `incremental.json`; each `.db` is well under 5 MB (report the sizes).

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/pipeline/ -run TestGoldenV7 -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: `--- SKIP: TestGoldenV7Generate`, `--- PASS: TestGoldenV7MigratesForward/mixed`, `--- PASS: TestGoldenV7MigratesForward/incremental`.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/pipeline`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/golden_v7_test.go internal/pipeline/testdata/golden/v7
git commit -m "pipeline: frozen v7 indexes prove each migration keeps the graph and its digest"
```

---

## Task 15: `internal/baseline`: what a baseline holds, how it is read, how two compare

**Depends on:** Task 9 (the `GRAPHLUME_TXSTATS` record format; this task only reads files in that format).

**Agent brief**
- Model: sonnet
- Read first: `internal/store/observe.go` (`txRecord`, its JSON tags); `internal/phasetrace/phasetrace.go:21-30` and `:108-122` (the trace format `--trace-file` writes); `internal/cli/indexsize.go:41-120` (how dbstat is read today).
- Do not touch: `internal/cli`, `internal/store`.
- Done when: `go test ./internal/baseline/ -count=1` passes; `go vet ./... && go test -race ./internal/baseline/...` passes.

**Files:**
- Create: `internal/baseline/baseline.go`
- Create: `internal/baseline/baseline_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/baseline/baseline_test.go`:

```go
package baseline

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func write(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadDiskAndRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := store.Open(ctx, store.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{`CREATE TABLE t (x TEXT)`, `CREATE INDEX idx_t ON t(x)`, `INSERT INTO t VALUES ('a'), ('b'), ('c')`} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	d, err := ReadDisk(ctx, db.DB, path)
	if err != nil {
		t.Fatal(err)
	}
	if d.DatabaseBytes <= 0 || d.PageSize <= 0 || d.Objects["t"] <= 0 || d.Objects["idx_t"] <= 0 {
		t.Fatalf("disk = %+v", d)
	}
	if d.WALBytes > 0 && d.CheckpointSeq == 0 && d.WALHeader == "" {
		t.Fatalf("a WAL exists but its header was not read: %+v", d)
	}
	rows, err := ReadRows(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	if rows["t"] != 3 {
		t.Fatalf("rows = %v, want t: 3", rows)
	}
}

func TestReadTxStats(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 100; i++ {
		site := "registry.(*Writer).Close"
		if i > 90 {
			site = "registry.(*Registry).CommitRun"
		}
		b.WriteString(`{"site":"` + site + `","kind":"tx","ms":` + itoa(i) + `,"wal_bytes":` + itoa(i*1000) + `,"pid":1,"ok":true}` + "\n")
	}
	s, err := ReadTxStats(write(t, "tx.jsonl", b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if s.Count != 100 || s.P50MS != 50 || s.P99MS != 99 || s.MaxMS != 100 || s.WALPeakBytes != 100000 {
		t.Fatalf("stats = %+v", s)
	}
	if got := s.BySite["registry.(*Registry).CommitRun"]; got.Count != 10 || got.MaxMS != 100 {
		t.Fatalf("by site = %+v", s.BySite)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestReadTrace(t *testing.T) {
	p := write(t, "trace.json", `{"traceEvents":[
		{"name":"index","ph":"X","ts":0,"dur":2000000,"pid":1,"tid":1},
		{"name":"parse","cat":"phase","ph":"X","ts":10,"dur":500000,"pid":1,"tid":1},
		{"name":"parse","cat":"phase","ph":"X","ts":600000,"dur":250000,"pid":1,"tid":2}],"displayTimeUnit":"ms"}`)
	phases, err := ReadTrace(p)
	if err != nil {
		t.Fatal(err)
	}
	if phases["index"] != 2000 || phases["parse"] != 750 {
		t.Fatalf("phases = %v", phases)
	}
}

func TestReadEnrichLog(t *testing.T) {
	p := write(t, "enrich.log", strings.Join([]string{
		"importing go",
		"busy: another GraphLume run holds the index",
		`graphlume-lock-wait attempt=1 wait_ms=30000 outcome=busy holder="watch pid 4"`,
		`graphlume-lock-wait attempt=2 wait_ms=1200 outcome=acquired holder=""`,
		`graphlume-lock-wait attempt=4 wait_ms=30000 outcome=gave-up holder="watch pid 4"`,
	}, "\n")+"\n")
	e, err := ReadEnrichLog(p)
	if err != nil {
		t.Fatal(err)
	}
	if e.Lines != 5 || e.Busy != 1 || e.LockWaits != 3 || e.LockWaitMS != 61200 || e.GaveUp != 1 {
		t.Fatalf("enrich = %+v", e)
	}
}

func TestCompareUsesTheMedianAndFloors(t *testing.T) {
	base := Baseline{Disk: Disk{DatabaseBytes: 100 << 20}, Phases: map[string]float64{"parse": 1000, "tiny": 10}, Tx: &TxStats{P99MS: 20}}
	cur := func(db int64, parse, tiny, p99 float64) Baseline {
		return Baseline{Disk: Disk{DatabaseBytes: db}, Phases: map[string]float64{"parse": parse, "tiny": tiny}, Tx: &TxStats{P99MS: p99}}
	}
	// One slow outlier among three: the median holds.
	if r := Compare(base, []Baseline{cur(100<<20, 1000, 10, 20), cur(100<<20, 5000, 10, 20), cur(100<<20, 1050, 10, 20)}, 0.10); len(r) != 0 {
		t.Fatalf("regressions = %+v, want none", r)
	}
	// tiny tripled but stays under the 50 ms floor; parse and p99 regress.
	r := Compare(base, []Baseline{cur(101<<20, 1300, 30, 40)}, 0.10)
	var names []string
	for _, x := range r {
		names = append(names, x.Metric)
	}
	if strings.Join(names, ",") != "phases.parse,tx.p99_ms" {
		t.Fatalf("regressions = %v, want phases.parse and tx.p99_ms", names)
	}
}

func TestLoadAndWriteRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b.json")
	b := Baseline{Version: Version, Label: "x", Disk: Disk{DatabaseBytes: 7}}
	if err := Write(p, b); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil || got.Label != "x" || got.Disk.DatabaseBytes != 7 {
		t.Fatalf("load = %+v, %v", got, err)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/baseline/ -count=1`
Expected: FAIL to compile, `undefined: ReadDisk`, `undefined: ReadRows`, `undefined: ReadTxStats`, `undefined: ReadTrace`, `undefined: ReadEnrichLog`, `undefined: Compare`, `undefined: Baseline`.

- [ ] **Step 3: Implement**

Create `internal/baseline/baseline.go`:

```go
// Package baseline measures an index and the runs that wrote it, so a later
// change can be compared with a number instead of a feeling. It reads; it
// never writes to an index.
package baseline

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Version is the baseline file's format.
const Version = 1

type Baseline struct {
	Version  int                `json:"version"`
	Taken    string             `json:"taken"`
	Label    string             `json:"label,omitempty"`
	Host     Host               `json:"host"`
	Disk     Disk               `json:"disk"`
	Rows     map[string]int64   `json:"rows,omitempty"`
	RSSBytes int64              `json:"rss_bytes,omitempty"`
	Tx       *TxStats           `json:"tx,omitempty"`
	Phases   map[string]float64 `json:"phases_ms,omitempty"`
	Enrich   *EnrichLog         `json:"enrich,omitempty"`
}

type Host struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	CPUs      int    `json:"cpus"`
	GoVersion string `json:"go_version"`
}

// NewBaseline is an empty baseline stamped with the time and this host.
func NewBaseline(label string) Baseline {
	return Baseline{Version: Version, Taken: time.Now().UTC().Format(time.RFC3339), Label: label,
		Host: Host{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(), GoVersion: runtime.Version()}}
}

type Disk struct {
	DatabaseBytes int64            `json:"database_bytes"`
	WALBytes      int64            `json:"wal_bytes"`
	FreeBytes     int64            `json:"free_bytes"`
	PageSize      int64            `json:"page_size"`
	CheckpointSeq uint32           `json:"checkpoint_seq"`
	WALHeader     string           `json:"wal_header,omitempty"`
	Objects       map[string]int64 `json:"objects"`
}

// ReadDisk reads the database's size, free pages, every table's and index's
// bytes from dbstat, and the WAL's size and checkpoint sequence.
func ReadDisk(ctx context.Context, db *sql.DB, path string) (Disk, error) {
	var d Disk
	var pages, free int64
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&d.PageSize); err != nil {
		return d, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return d, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&free); err != nil {
		return d, err
	}
	d.DatabaseBytes, d.FreeBytes = pages*d.PageSize, free*d.PageSize
	d.Objects = map[string]int64{}
	rows, err := db.QueryContext(ctx, `SELECT name, SUM(pgsize) FROM dbstat GROUP BY name`)
	if err != nil {
		return d, fmt.Errorf("dbstat: %w", err)
	}
	for rows.Next() {
		var name string
		var n int64
		if err := rows.Scan(&name, &n); err != nil {
			_ = rows.Close()
			return d, err
		}
		d.Objects[name] = n
	}
	if err := rows.Close(); err != nil {
		return d, err
	}
	if path != "" {
		if fi, err := os.Stat(path + "-wal"); err == nil {
			d.WALBytes = fi.Size()
			d.CheckpointSeq, d.WALHeader = readWALHeader(path + "-wal")
		}
	}
	return d, nil
}

// readWALHeader returns the checkpoint sequence (bytes 12-15, big-endian) of
// a WAL whose magic is valid, and the magic it found.
func readWALHeader(path string) (uint32, string) {
	f, err := os.Open(path) //nolint:gosec // G304: the index's own WAL
	if err != nil {
		return 0, ""
	}
	defer func() { _ = f.Close() }()
	var h [32]byte
	if n, _ := f.Read(h[:]); n < 16 {
		return 0, "short"
	}
	magic := binary.BigEndian.Uint32(h[0:4])
	if magic != 0x377f0682 && magic != 0x377f0683 {
		return 0, fmt.Sprintf("%#x", magic)
	}
	return binary.BigEndian.Uint32(h[12:16]), fmt.Sprintf("%#x", magic)
}

// ReadRows counts every table's rows.
func ReadRows(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			_ = rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, n := range names {
		var c int64
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM "`+strings.ReplaceAll(n, `"`, `""`)+`"`).Scan(&c); err != nil { //nolint:gosec // G202: a name read from sqlite_schema, quoted
			continue // a virtual table whose module is not loaded
		}
		out[n] = c
	}
	return out, nil
}

// TxStats summarizes a GRAPHLUME_TXSTATS file.
type TxStats struct {
	Count        int                 `json:"count"`
	P50MS        float64             `json:"p50_ms"`
	P99MS        float64             `json:"p99_ms"`
	MaxMS        float64             `json:"max_ms"`
	WALPeakBytes int64               `json:"wal_peak_bytes"`
	BySite       map[string]SiteStat `json:"by_site,omitempty"`
}

type SiteStat struct {
	Count int     `json:"count"`
	P99MS float64 `json:"p99_ms"`
	MaxMS float64 `json:"max_ms"`
}

type txLine struct {
	Site     string  `json:"site"`
	Kind     string  `json:"kind"`
	MS       float64 `json:"ms"`
	WALBytes int64   `json:"wal_bytes"`
}

// percentile is the nearest-rank percentile of sorted values.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func ReadTxStats(path string) (*TxStats, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a file the developer names
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var all []float64
	bySite := map[string][]float64{}
	s := &TxStats{BySite: map[string]SiteStat{}}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var l txLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		all = append(all, l.MS)
		bySite[l.Site] = append(bySite[l.Site], l.MS)
		s.WALPeakBytes = max(s.WALPeakBytes, l.WALBytes)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	sort.Float64s(all)
	s.Count = len(all)
	s.P50MS, s.P99MS = percentile(all, 0.50), percentile(all, 0.99)
	if len(all) > 0 {
		s.MaxMS = all[len(all)-1]
	}
	for site, v := range bySite {
		sort.Float64s(v)
		s.BySite[site] = SiteStat{Count: len(v), P99MS: percentile(v, 0.99), MaxMS: v[len(v)-1]}
	}
	return s, nil
}

// ReadTrace sums the duration of every phase in a --trace-file trace, by
// name, in milliseconds.
func ReadTrace(path string) (map[string]float64, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file the developer names
	if err != nil {
		return nil, err
	}
	var tr struct {
		TraceEvents []struct {
			Name string `json:"name"`
			Ph   string `json:"ph"`
			Dur  int64  `json:"dur"`
		} `json:"traceEvents"`
	}
	if err := json.Unmarshal(b, &tr); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]float64{}
	for _, e := range tr.TraceEvents {
		if e.Ph == "X" {
			out[e.Name] += float64(e.Dur) / 1000
		}
	}
	return out, nil
}

// EnrichLog counts what the enricher's log says about contention.
type EnrichLog struct {
	Lines      int   `json:"lines"`
	Busy       int   `json:"busy"`
	LockWaits  int   `json:"lock_waits"`
	LockWaitMS int64 `json:"lock_wait_ms"`
	GaveUp     int   `json:"gave_up"`
}

var lockWaitRe = regexp.MustCompile(`^graphlume-lock-wait attempt=(\d+) wait_ms=(\d+) outcome=(\S+)`)

func ReadEnrichLog(path string) (*EnrichLog, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the index's own log
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	e := &EnrichLog{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		e.Lines++
		if strings.HasPrefix(line, "busy:") || strings.Contains(line, " busy: ") {
			e.Busy++
		}
		if m := lockWaitRe.FindStringSubmatch(line); m != nil {
			e.LockWaits++
			ms, _ := strconv.ParseInt(m[2], 10, 64)
			e.LockWaitMS += ms
			if m[3] == "gave-up" {
				e.GaveUp++
			}
		}
	}
	return e, sc.Err()
}

// ReadRSS is a process's resident memory, from ps.
func ReadRSS(pid int) (int64, error) {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // G204: a pid
	if err != nil {
		return 0, err
	}
	kb, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, err
	}
	return kb * 1024, nil
}

func Load(path string) (Baseline, error) {
	var b Baseline
	data, err := os.ReadFile(path) //nolint:gosec // G304: a file the developer names
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}

func Write(path string, b Baseline) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// Regression is one measurement that grew past its tolerance.
type Regression struct {
	Metric  string  `json:"metric"`
	Base    float64 `json:"base"`
	Current float64 `json:"current"`
	Limit   float64 `json:"limit"`
}

// floors are the smallest growth that counts, per metric family, so noise on
// a small number is never a regression.
var floors = map[string]float64{
	"disk.":            1 << 20,
	"rss_bytes":        16 << 20,
	"tx.wal_peak":      1 << 20,
	"tx.p99_ms":        5,
	"phases.":          50,
}

func floorFor(metric string) float64 {
	for prefix, f := range floors {
		if strings.HasPrefix(metric, prefix) {
			return f
		}
	}
	return 0
}

func metrics(b Baseline) map[string]float64 {
	m := map[string]float64{
		"disk.database_bytes": float64(b.Disk.DatabaseBytes),
		"disk.wal_bytes":      float64(b.Disk.WALBytes),
	}
	if b.RSSBytes > 0 {
		m["rss_bytes"] = float64(b.RSSBytes)
	}
	if b.Tx != nil {
		m["tx.p99_ms"] = b.Tx.P99MS
		m["tx.wal_peak_bytes"] = float64(b.Tx.WALPeakBytes)
	}
	for name, ms := range b.Phases {
		m["phases."+name] = ms
	}
	return m
}

func median(v []float64) float64 {
	sort.Float64s(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

// Compare returns the metrics whose median over currents exceeds base by
// more than tol (0.10 is ten per cent) and by more than the metric's floor,
// sorted by name. A metric missing from base or from every current is not
// compared.
func Compare(base Baseline, currents []Baseline, tol float64) []Regression {
	bm := metrics(base)
	values := map[string][]float64{}
	for _, c := range currents {
		for k, v := range metrics(c) {
			values[k] = append(values[k], v)
		}
	}
	var out []Regression
	for k, b := range bm {
		v, ok := values[k]
		if !ok {
			continue
		}
		cur := median(v)
		limit := b * (1 + tol)
		if cur > limit && cur-b > floorFor(k) {
			out = append(out, Regression{Metric: k, Base: b, Current: cur, Limit: math.Max(limit, b+floorFor(k))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metric < out[j].Metric })
	return out
}
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/baseline/ -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for all six tests.

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/baseline/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/baseline`.

- [ ] **Step 6: Commit**

```bash
git add internal/baseline
git commit -m "baseline: a measured baseline of an index and its runs, and a comparison that ignores noise"
```

---

## Task 16: `graphlume doctor --baseline` and `--compare-to`

**Depends on:** Task 15.

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/commands.go:945-1000` (`newDoctorCmd`: its `var` block ends with `var strict bool`; `RunE` begins with `if bundle {`) and `:1188-1203` (the flags; the last is `bundle-out`, then `return cmd`); `internal/cli/root.go:482-497` (`ExitCodeError`); `internal/cli/opendb.go:44-57` (`openReadOnly`); `internal/cli/cli_test.go:14-35` (`run`, `isolate`); `internal/baseline/baseline.go` (Task 15).
- Do not touch: any other doctor mode; `internal/baseline` (except nothing; it is read only here).
- Done when: `go test ./internal/cli/ -run 'TestDoctorBaseline' -count=1` passes; `go test ./internal/cli/ -run TestTheCLIReferenceCopyMatches -count=1` passes; `go vet ./... && go test -race ./internal/cli/...` passes.

**Files:**
- Create: `internal/cli/doctor_baseline.go`
- Create: `internal/cli/doctor_baseline_test.go`
- Modify: `internal/cli/commands.go` (three insertions)
- Modify: `docs/CLI.md` (doctor flag table), `docs/reference/cli.md` (regenerated)

New flags only; plain `doctor` is unchanged (M18). `--baseline` reads the index (read-only) and the files named on the command line; it writes the JSON to `--baseline-out` or stdout. `--compare-to <base.json>` compares the median of every `--current <file>` (repeatable; or, with `--baseline`, the baseline just taken) with the base and exits 1 when any measurement regressed beyond `--tolerance` and its noise floor, for CI.

- [ ] **Step 1: Write the failing tests**

Create `internal/cli/doctor_baseline_test.go`:

```go
package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

func TestDoctorBaselineWritesTheIndexMeasurements(t *testing.T) {
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	trace := filepath.Join(t.TempDir(), "trace.json")
	if err := os.WriteFile(trace, []byte(`{"traceEvents":[{"name":"index","ph":"X","ts":0,"dur":1500000,"pid":1,"tid":1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(t.TempDir(), "base.json")
	if out, err := run(t, root, "doctor", "--baseline", "--baseline-out", outPath, "--baseline-label", "test", "--trace-in", trace); err != nil {
		t.Fatalf("doctor --baseline: %v\n%s", err, out)
	}
	b, err := baseline.Load(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != baseline.Version || b.Label != "test" || b.Disk.DatabaseBytes <= 0 || b.Phases["index"] != 1500 {
		t.Fatalf("baseline = %+v", b)
	}
	if _, ok := b.Rows["files"]; !ok {
		t.Fatalf("rows lack files: %v", b.Rows)
	}
}

func TestDoctorBaselineCompareExitsOneOnARegression(t *testing.T) {
	root := isolate(t)
	dir := t.TempDir()
	base := baseline.Baseline{Version: baseline.Version, Phases: map[string]float64{"index": 1000}}
	ok := baseline.Baseline{Version: baseline.Version, Phases: map[string]float64{"index": 1020}}
	slow := baseline.Baseline{Version: baseline.Version, Phases: map[string]float64{"index": 2000}}
	for name, b := range map[string]baseline.Baseline{"base.json": base, "ok.json": ok, "slow.json": slow} {
		if err := baseline.Write(filepath.Join(dir, name), b); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(t, root, "doctor", "--compare-to", filepath.Join(dir, "base.json"), "--current", filepath.Join(dir, "ok.json")); err != nil {
		t.Fatalf("within tolerance: %v\n%s", err, out)
	}
	out, err := run(t, root, "doctor", "--compare-to", filepath.Join(dir, "base.json"), "--current", filepath.Join(dir, "slow.json"))
	var ee *ExitCodeError
	if !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("a regression: err = %v, want exit code 1\n%s", err, out)
	}
	if !strings.Contains(out, "phases.index") {
		t.Fatalf("output does not name the regressed measurement:\n%s", out)
	}
	jout, err := run(t, root, "--json", "doctor", "--compare-to", filepath.Join(dir, "base.json"), "--current", filepath.Join(dir, "slow.json"))
	var regs []baseline.Regression
	if jerr := json.Unmarshal([]byte(jout), &regs); jerr != nil || len(regs) != 1 {
		t.Fatalf("--json output = %q (%v), err %v", jout, jerr, err)
	}
}
```

`--json` is a persistent root flag (`internal/cli/root.go:196`, field `Global.JSON`), so it is accepted before the subcommand.

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/cli/ -run 'TestDoctorBaseline' -count=1`
Expected: FAIL: `unknown flag: --baseline` and `unknown flag: --compare-to`.

- [ ] **Step 3: Implement**

Create `internal/cli/doctor_baseline.go`:

```go
package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

// baselineFlags are doctor's measurement flags.
type baselineFlags struct {
	on        bool
	out       string
	label     string
	traceIn   string
	txStats   string
	enrichLog string
	rssPID    int
	compareTo string
	current   []string
	tolerance float64
	sections  []string
}

func (f *baselineFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.BoolVar(&f.on, "baseline", false, "measure the index and the named run files into a baseline (JSON): sizes per table and index, rows, WAL, and, when given, phase times, write-transaction latency, memory and enrichment lock waits; reads only")
	fl.StringVar(&f.out, "baseline-out", "", "write the --baseline JSON to this file instead of standard output")
	fl.StringVar(&f.label, "baseline-label", "", "a name recorded in the baseline, such as the scenario measured")
	fl.StringVar(&f.traceIn, "trace-in", "", "a --trace-file trace whose phase times go into the baseline")
	fl.StringVar(&f.txStats, "txstats", "", "a GRAPHLUME_TXSTATS file whose write-transaction latencies go into the baseline")
	fl.StringVar(&f.enrichLog, "enrich-log", "", "the enrichment log to count lock waits in (default: .graphlume/logs/enrich.log when present)")
	fl.IntVar(&f.rssPID, "rss-pid", 0, "record this process's resident memory in the baseline")
	fl.StringVar(&f.compareTo, "compare-to", "", "compare with this baseline and exit 1 when a measurement regressed beyond --tolerance")
	fl.StringSliceVar(&f.current, "current", nil, "a baseline to compare (repeatable; the median is compared); default: the one --baseline takes now")
	fl.Float64Var(&f.tolerance, "tolerance", 0.10, "the growth --compare-to allows, as a fraction (0.10 is ten per cent)")
	fl.StringSliceVar(&f.sections, "baseline-sections", []string{"disk", "rows", "tx", "phases", "enrich", "rss"}, "what --baseline measures")
}

func (f *baselineFlags) active() bool { return f.on || f.compareTo != "" }

func (f *baselineFlags) wants(section string) bool {
	for _, s := range f.sections {
		if strings.TrimSpace(s) == section {
			return true
		}
	}
	return false
}

// takeBaseline measures the index and the files the flags name.
func takeBaseline(cmd *cobra.Command, g *Global, f *baselineFlags) (baseline.Baseline, error) {
	ctx := cmd.Context()
	b := baseline.NewBaseline(f.label)
	dbPath := g.DBPath()
	if f.wants("disk") || f.wants("rows") {
		db, err := openReadOnly(ctx, dbPath)
		if err != nil {
			return b, err
		}
		defer func() { _ = db.Close() }()
		if f.wants("disk") {
			if b.Disk, err = baseline.ReadDisk(ctx, db.DB, dbPath); err != nil {
				return b, err
			}
		}
		if f.wants("rows") {
			if b.Rows, err = baseline.ReadRows(ctx, db.DB); err != nil {
				return b, err
			}
		}
	}
	if f.wants("tx") && f.txStats != "" {
		s, err := baseline.ReadTxStats(f.txStats)
		if err != nil {
			return b, err
		}
		b.Tx = s
	}
	if f.wants("phases") && f.traceIn != "" {
		p, err := baseline.ReadTrace(f.traceIn)
		if err != nil {
			return b, err
		}
		b.Phases = p
	}
	if f.wants("enrich") {
		path := f.enrichLog
		if path == "" {
			path = filepath.Join(filepath.Dir(dbPath), "logs", "enrich.log")
		}
		e, err := baseline.ReadEnrichLog(path)
		switch {
		case err == nil:
			b.Enrich = e
		case errors.Is(err, os.ErrNotExist) && f.enrichLog == "":
		default:
			return b, err
		}
	}
	if f.wants("rss") && f.rssPID > 0 {
		rss, err := baseline.ReadRSS(f.rssPID)
		if err != nil {
			return b, err
		}
		b.RSSBytes = rss
	}
	return b, nil
}

func runDoctorBaseline(cmd *cobra.Command, g *Global, f *baselineFlags) error {
	out := cmd.OutOrStdout()
	var taken *baseline.Baseline
	if f.on {
		b, err := takeBaseline(cmd, g, f)
		if err != nil {
			return err
		}
		taken = &b
		switch {
		case f.out != "":
			if err := baseline.Write(f.out, b); err != nil {
				return err
			}
		case f.compareTo == "":
			return emitJSON(out, b)
		}
	}
	if f.compareTo == "" {
		return nil
	}
	base, err := baseline.Load(f.compareTo)
	if err != nil {
		return err
	}
	var currents []baseline.Baseline
	for _, p := range f.current {
		c, err := baseline.Load(p)
		if err != nil {
			return err
		}
		currents = append(currents, c)
	}
	if len(currents) == 0 {
		if taken == nil {
			return fmt.Errorf("--compare-to needs --current or --baseline")
		}
		currents = append(currents, *taken)
	}
	regs := baseline.Compare(base, currents, f.tolerance)
	if g.JSON {
		if regs == nil {
			regs = []baseline.Regression{}
		}
		if err := emitJSON(out, regs); err != nil {
			return err
		}
	} else if len(regs) == 0 {
		_, _ = fmt.Fprintf(out, "No measurement grew more than %.0f%% over %s.\n", f.tolerance*100, f.compareTo)
	} else {
		_, _ = fmt.Fprintf(out, "%d measurements grew more than %.0f%% over %s:\n", len(regs), f.tolerance*100, f.compareTo)
		for _, r := range regs {
			_, _ = fmt.Fprintf(out, "  %-40s %14.1f -> %14.1f (limit %.1f)\n", r.Metric, r.Base, r.Current, r.Limit)
		}
	}
	if len(regs) > 0 {
		return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("%d measurements regressed", len(regs))}
	}
	return nil
}
```

In `internal/cli/commands.go`, `newDoctorCmd`:

1. After the line `	var strict bool` (inside `newDoctorCmd`, line ~956), add:

```go
	var bf baselineFlags
```

2. Replace the first lines of `RunE`

```go
		RunE: func(cmd *cobra.Command, _ []string) error {
			if bundle {
				return runGenerateBundle(cmd, g, bundleOut)
			}
```

with

```go
		RunE: func(cmd *cobra.Command, _ []string) error {
			if bf.active() {
				return runDoctorBaseline(cmd, g, &bf)
			}
			if bundle {
				return runGenerateBundle(cmd, g, bundleOut)
			}
```

3. Replace

```go
	cmd.Flags().StringVar(&bundleOut, "bundle-out", "", "output file path for --bundle")
	return cmd
```

with

```go
	cmd.Flags().StringVar(&bundleOut, "bundle-out", "", "output file path for --bundle")
	bf.register(cmd)
	return cmd
```

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/cli/ -run 'TestDoctorBaseline' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for both tests.

- [ ] **Step 5: Document the flags**

In `docs/CLI.md`, in the `### \`doctor\`` flag table (it starts at line 992; the last row is `--size`), add after the `--size` row:

```markdown
| `--baseline` | measure the index into a baseline (JSON): bytes per table and index from dbstat, rows per table, the write-ahead log's size and checkpoint sequence; with `--trace-in`, `--txstats`, `--rss-pid` and the enrichment log, phase times, write-transaction latency (p50, p99, by site), memory and lock waits. Reads only. `--baseline-out` writes it to a file, `--baseline-label` names it, `--baseline-sections` picks what is measured |
| `--compare-to` | compare a baseline (`--current`, repeatable, compared by median; or the one `--baseline` takes now) with this one, and exit 1 when a measurement grew more than `--tolerance` (default 0.10) and more than its noise floor (1 MiB of disk or WAL, 16 MiB of memory, 5 ms of p99, 50 ms of a phase). For CI |
```

Then run: `scripts/sync-cli-reference.sh && go test ./internal/cli/ -run TestTheCLIReferenceCopyMatches -count=1`
Expected: `ok`.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok  github.com/satyendrakumarsingh/graphlume/internal/cli`.

- [ ] **Step 7: Commit**

```bash
git add internal/cli/doctor_baseline.go internal/cli/doctor_baseline_test.go internal/cli/commands.go docs/CLI.md docs/reference/cli.md
git commit -m "doctor: --baseline measures an index into JSON and --compare-to fails CI on a regression"
```

---

## Task 17: The enricher logs every wait for the index lock, and what each import joined

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/enrich.go:48-52` (`enrichLockRetries`), `:296-312` (the step update loop: `st.Documents = cs.Import.Ingest.DocumentsMatched`), `:352-367` (`lockIndexRetrying`), `:424-450` (`enrichLogPath`, `openLogFile`); `internal/cli/indexlock.go:20-90` (`indexLockWait`, `lockIndex`, `lockHolder`); `internal/enrich/state.go:40-56` (`Step`); `internal/pipeline/compilerindex.go:83-113` (`CompilerIndexStep`).
- Do not touch: the lock itself (`lockIndex`, `lockWithin`), the retry count's default, `internal/pipeline`.
- Done when: `go test ./internal/cli/ -run 'TestLockIndexRetrying' -count=1` and `go test ./internal/enrich/ -count=1` pass; `go vet ./... && go test -race ./internal/cli/... ./internal/enrich/...` passes.

**Files:**
- Create: `internal/cli/enrich_lockwait.go`
- Create: `internal/cli/enrich_lockwait_test.go`
- Modify: `internal/cli/enrich.go` (`lockIndexRetrying`, the step update loop)
- Modify: `internal/enrich/state.go` (`Step`)

Root cause 6 asks whether enrichment loses coverage because it gives up on the index lock. Today a give-up is one `busy:` line. After this task each attempt is one line in `enrich.log`:

```
graphlume-lock-wait attempt=<n> wait_ms=<ms> outcome=<acquired|busy|gave-up|canceled> holder="<lockHolder text>"
```

and each step in `state.json` carries the import's join counts (`language`, `symbols_matched`, `symbols_unmatched`, `relations_unresolved`, `edges_written`). `GRAPHLUME_ENRICH_LOCK_RETRIES=<n>` overrides the retry count for the measurement's third run ("load with unbounded wait": a large n). Log lines are diagnostics, not behaviour; the override changes nothing unless set.

- [ ] **Step 1: Write the failing test**

Create `internal/cli/enrich_lockwait_test.go`:

```go
package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

func TestLockIndexRetryingLogsEveryAttempt(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "index.db")
	held, err := fs.TryLock(filepath.Join(dir, "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	oldWait, oldRetries := indexLockWait, enrichLockRetries
	indexLockWait, enrichLockRetries = 50*time.Millisecond, 2
	t.Cleanup(func() { indexLockWait, enrichLockRetries = oldWait, oldRetries })

	if _, err := lockIndexRetrying(context.Background(), dbPath); err == nil {
		t.Fatal("took a lock another holder has")
	}
	_ = held.Unlock()
	unlock, err := lockIndexRetrying(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	unlock()

	b, err := os.ReadFile(filepath.Join(dir, "logs", "enrich.log")) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	var waits []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(l, "graphlume-lock-wait ") {
			waits = append(waits, l)
		}
	}
	if len(waits) != 3 {
		t.Fatalf("lock-wait lines = %q, want two busy attempts, then one acquired", waits)
	}
	for i, want := range []string{"attempt=1 ", "attempt=2 ", "attempt=1 "} {
		if !strings.Contains(waits[i], want) {
			t.Errorf("line %d = %q, want %q", i, waits[i], want)
		}
	}
	if !strings.Contains(waits[1], "outcome=gave-up") || !strings.Contains(waits[2], "outcome=acquired") {
		t.Errorf("outcomes wrong: %q", waits)
	}
}

func TestEnrichLockRetriesOverride(t *testing.T) {
	t.Setenv("GRAPHLUME_ENRICH_LOCK_RETRIES", "40")
	if got := enrichRetries(); got != 40 {
		t.Fatalf("retries = %d, want 40", got)
	}
	t.Setenv("GRAPHLUME_ENRICH_LOCK_RETRIES", "x")
	if got := enrichRetries(); got != enrichLockRetries {
		t.Fatalf("an invalid override changed the retries to %d", got)
	}
}
```

The lock API is `fs.TryLock(path string) (*fs.FileLock, error)` (`internal/acquire/fs/flock_unix.go:21`) and `(*FileLock).Unlock() error` (`:39`); it is `flock`-based, so a second lock on the same file conflicts inside one process too, which is what the test relies on.

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/cli/ -run 'TestLockIndexRetrying|TestEnrichLockRetriesOverride' -count=1`
Expected: FAIL to compile, `undefined: enrichRetries`; once that exists, FAIL with `open .../logs/enrich.log: no such file or directory`.

- [ ] **Step 3: Implement**

Create `internal/cli/enrich_lockwait.go`:

```go
package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// enrichRetries is enrichLockRetries, or GRAPHLUME_ENRICH_LOCK_RETRIES when
// that is a positive integer (for measuring what an unbounded wait recovers).
func enrichRetries() int {
	if v := os.Getenv("GRAPHLUME_ENRICH_LOCK_RETRIES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return enrichLockRetries
}

// logLockWait appends one attempt to .graphlume/logs/enrich.log. A log that
// cannot be written is skipped: a diagnostic must not fail the import.
func logLockWait(dbPath string, attempt int, waited time.Duration, outcome string) {
	logPath, err := enrichLogPath(filepath.Dir(dbPath))
	if err != nil {
		return
	}
	f, err := openLogFile(logPath)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	holder := ""
	if outcome != "acquired" {
		holder = lockHolder(filepath.Join(filepath.Dir(dbPath), "reindex.lock"))
	}
	_, _ = fmt.Fprintf(f, "graphlume-lock-wait attempt=%d wait_ms=%d outcome=%s holder=%q\n",
		attempt, waited.Milliseconds(), outcome, holder)
}
```

In `internal/cli/enrich.go`, replace `lockIndexRetrying` with:

```go
// lockIndexRetrying takes the index lock for an import, waiting behind other
// writers (watch, hooks, an incremental index) a few times before giving up.
// Every attempt is logged to enrich.log (enrich_lockwait.go).
func lockIndexRetrying(ctx stdctx.Context, dbPath string) (func(), error) {
	var lastErr error
	retries := enrichRetries()
	for i := 0; i < retries; i++ {
		began := time.Now()
		unlock, err := lockIndex(ctx, dbPath)
		if err == nil {
			logLockWait(dbPath, i+1, time.Since(began), "acquired")
			return unlock, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			logLockWait(dbPath, i+1, time.Since(began), "canceled")
			return nil, ctx.Err()
		}
		outcome := "busy"
		if i == retries-1 {
			outcome = "gave-up"
		}
		logLockWait(dbPath, i+1, time.Since(began), outcome)
	}
	return nil, fmt.Errorf("busy: %w", lastErr)
}
```

(`enrich.go` already imports `time`; if not, add it.)

In `internal/enrich/state.go`, `type Step struct`, after `ImportMS  int64 \`json:"import_ms,omitempty"\``, add:

```go
	// What the import joined, for telling an indexer that saw little from a
	// join that matched little (root cause 6): the language, the indexer's
	// symbols matched to definitions and not, its relations left unresolved,
	// and the edges it wrote (inserted plus upgraded).
	Language            string `json:"language,omitempty"`
	SymbolsMatched      int    `json:"symbols_matched,omitempty"`
	SymbolsUnmatched    int    `json:"symbols_unmatched,omitempty"`
	RelationsUnresolved int    `json:"relations_unresolved,omitempty"`
	EdgesWritten        int    `json:"edges_written,omitempty"`
```

In `internal/cli/enrich.go`, replace

```go
				rec.step(cs.Dir, cs.Indexer, func(st *enrich.Step) {
					st.Documents = cs.Import.Ingest.DocumentsMatched
					st.PeakRSS = cs.PeakRSS
					st.ImportMS = cs.ImportTime.Milliseconds()
				})
```

with

```go
				rec.step(cs.Dir, cs.Indexer, func(st *enrich.Step) {
					st.Documents = cs.Import.Ingest.DocumentsMatched
					st.PeakRSS = cs.PeakRSS
					st.ImportMS = cs.ImportTime.Milliseconds()
					st.Language = cs.Language
					st.SymbolsMatched = cs.Import.SymbolsMatched
					st.SymbolsUnmatched = cs.Import.SymbolsUnmatched
					st.RelationsUnresolved = cs.Import.RelationsUnresolved
					st.EdgesWritten = cs.Import.Edges.Inserted + cs.Import.Edges.Upgraded
				})
```

Check the field type of `Ingest.DocumentsMatched` and the `Import` counters (`int` vs `int64`) with `go build ./...`; convert with `int(...)` where the compiler asks.

- [ ] **Step 4: Run to see it pass**

Run: `go test ./internal/cli/ -run 'TestLockIndexRetrying|TestEnrichLockRetriesOverride' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'` and `go test ./internal/enrich/ -count=1`
Expected: PASS for both cli tests; `ok` for enrich. The first test takes about 0.1 s (two 50 ms waits).

- [ ] **Step 5: Vet and race**

Run: `go vet ./... && go test -race ./internal/cli/... ./internal/enrich/...`
Expected: `ok` for both.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/enrich_lockwait.go internal/cli/enrich_lockwait_test.go internal/cli/enrich.go internal/enrich/state.go
git commit -m "enrich: every wait for the index lock is logged and each import records what it joined"
```

---

## Task 18: The root-cause-6 measurement: coverage against the installed-indexer ceiling, three conditions, a decision rule

**Depends on:** Task 15, Task 16, Task 17.

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/compilerindex.go:800-830` (`languageFamily(l indexer.Language) map[string]bool`; `indexer.Language` is `string`, `internal/indexer/detect.go:22`); `internal/pipeline/stepcode.go:1-15` (`CodeToolchainMissing = "toolchain_missing"`); `internal/enrich/state.go:40-100` (`Step` with Task 17's fields, `Load(indexDir) (State, bool)`); `internal/baseline/baseline.go` and `internal/cli/doctor_baseline.go` (Tasks 15-16); `scripts/bench/incremental.sh` (the throwaway-clone conventions this script follows).
- Do not touch: the enricher, the lock, `languageFamily` itself.
- Done when: `go test ./internal/baseline/... ./internal/pipeline/ -run 'TestDecompose|TestFileEdgeCounts|TestDecideRC6|TestSawtooth|TestLanguageFamily|TestVerdictFromDir' -count=1` passes; `bash -n scripts/bench/rc6-measure.sh scripts/bench/baseline.sh`; `go vet ./... && go test -race ./internal/baseline/... ./internal/cli/...` passes.

**Files:**
- Create: `internal/pipeline/langfamily.go`, `internal/pipeline/langfamily_test.go`
- Create: `internal/baseline/coverage.go`, `internal/baseline/coverage_test.go`
- Create: `internal/baseline/rc6verdict/main.go`, `internal/baseline/rc6verdict/main_test.go`
- Create: `scripts/bench/rc6-measure.sh`, `scripts/bench/baseline.sh`
- Modify: `internal/baseline/baseline.go` (`Baseline.Coverage`), `internal/cli/doctor_baseline.go` (a `coverage` section)

Definitions (all over `CALLS` and `REFERENCES` edges of the committed run, attributed to the file their evidence is in):

| Name | Meaning |
|---|---|
| `e_total` | every such edge |
| `e_lang_indexed` | edges in a file whose language an indexer reads and whose project has that indexer installed (a step not skipped as `toolchain_missing`): the ceiling |
| `e_ok` | of those, edges in a project whose indexer finished (`done` or `reused`) |
| `e_proven_now` | of `e_lang_indexed`, edges that are `exact` from `compiler` |
| `ceiling` | `e_lang_indexed / e_total` |
| `coverage` | `e_proven_now / e_lang_indexed`: the number the three conditions are compared on |
| `join_unmatched_share` | indexer symbols that matched no definition, over all indexer symbols, from the steps |

Decision rule, over the median final coverage of each condition's repetitions (A quiet, B under an editing load, C the same load with `GRAPHLUME_ENRICH_LOCK_RETRIES=1000`):

- **H1 holds** (enrichment loses proof to lock contention) when `covA − covB ≥ 0.05`, B logged at least one busy or given-up lock wait, and `|covC − covA| ≤ 0.02` (waiting longer recovers it).
- **H1 is disproven** when `|1 − covA| ≤ 0.02` and `|1 − covB| ≤ 0.02` (both reach the ceiling).
- Otherwise **H1 is inconclusive**.
- **H0b holds** (the join loses proof) when the median `join_unmatched_share` exceeds 0.10.
- **H0c holds** (proof is lost and restored as edits land) when any B repetition's coverage series has at least two rise-then-fall cycles with steps larger than 0.002.

- [ ] **Step 1: Write the failing tests**

Create `internal/pipeline/langfamily_test.go`:

```go
package pipeline

import "testing"

func TestLanguageFamilyExportsTheIndexersFileLanguages(t *testing.T) {
	if f := LanguageFamily("java"); !f["java"] || !f["kotlin"] || f["go"] {
		t.Fatalf("java family = %v", f)
	}
	if f := LanguageFamily("go"); !f["go"] || len(f) != 1 {
		t.Fatalf("go family = %v", f)
	}
}
```

`indexer.LangJava` is `"java"` and `indexer.LangGo` is `"go"` (`internal/indexer/detect.go:25-27`).

Create `internal/baseline/coverage_test.go`:

```go
package baseline

import (
	"context"
	"math"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func family(lang string) map[string]bool {
	switch lang {
	case "go":
		return map[string]bool{"go": true}
	case "java":
		return map[string]bool{"java": true, "kotlin": true}
	}
	return nil
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestDecomposeAgainstTheInstalledIndexers(t *testing.T) {
	steps := []enrich.Step{
		{Project: ".", Language: "go", Status: "done", SymbolsMatched: 90, SymbolsUnmatched: 10},
		{Project: "svc", Language: "java", Status: "skipped", Code: "missing"},
	}
	files := []FileEdges{
		{Path: "a.go", Language: "go", Edges: 10, Proven: 8},
		{Path: "svc/A.java", Language: "java", Edges: 5},
		{Path: "b.py", Language: "python", Edges: 5},
	}
	c := Decompose(files, steps, family, "missing")
	if c.Edges != 20 || c.LangIndexed != 10 || c.OK != 10 || c.ProvenNow != 8 {
		t.Fatalf("coverage = %+v", c)
	}
	if !near(c.Ceiling, 0.5) || !near(c.Coverage, 0.8) || !near(c.JoinUnmatchedShare, 0.1) {
		t.Fatalf("ratios = %+v", c)
	}
	if c.ByLanguage["go"].Edges != 10 || c.ByLanguage["go"].Proven != 8 {
		t.Fatalf("by language = %+v", c.ByLanguage)
	}
}

func TestFileEdgeCountsRunsAgainstTheSchema(t *testing.T) {
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	files, err := FileEdgeCounts(context.Background(), db.DB, 1)
	if err != nil || len(files) != 0 {
		t.Fatalf("empty index: %v, %v", files, err)
	}
}

func TestSawtoothCycles(t *testing.T) {
	if n := sawtoothCycles([]float64{0.5, 0.6, 0.55, 0.7, 0.6, 0.7}, 0.002); n != 2 {
		t.Fatalf("cycles = %d, want 2", n)
	}
	if n := sawtoothCycles([]float64{0.5, 0.6, 0.7, 0.7, 0.8}, 0.002); n != 0 {
		t.Fatalf("monotone series has %d cycles", n)
	}
}

func run(cov []float64, busy int, unmatched float64) RC6Run {
	return RC6Run{Coverage: cov, Busy: busy, Unmatched: unmatched}
}

func TestDecideRC6(t *testing.T) {
	// Contention: B loses 10 points with busy waits, C recovers.
	v := DecideRC6(
		[]RC6Run{run([]float64{0.9}, 0, 0.05), run([]float64{0.9}, 0, 0.05), run([]float64{0.91}, 0, 0.05)},
		[]RC6Run{run([]float64{0.8}, 3, 0.05), run([]float64{0.79}, 2, 0.05), run([]float64{0.81}, 1, 0.05)},
		[]RC6Run{run([]float64{0.9}, 0, 0.05), run([]float64{0.89}, 0, 0.05), run([]float64{0.9}, 0, 0.05)},
	)
	if v.H1 != "holds" || v.H0b || v.H0c {
		t.Fatalf("verdict = %+v", v)
	}
	// Both at the ceiling: H1 disproven; a high unmatched share: H0b.
	v = DecideRC6(
		[]RC6Run{run([]float64{0.99}, 0, 0.2)},
		[]RC6Run{run([]float64{0.985}, 1, 0.2)},
		[]RC6Run{run([]float64{0.99}, 0, 0.2)},
	)
	if v.H1 != "disproven" || !v.H0b {
		t.Fatalf("verdict = %+v", v)
	}
	// A sawtooth under load.
	v = DecideRC6(
		[]RC6Run{run([]float64{0.7}, 0, 0)},
		[]RC6Run{run([]float64{0.5, 0.6, 0.55, 0.7, 0.6, 0.68}, 0, 0)},
		[]RC6Run{run([]float64{0.7}, 0, 0)},
	)
	if !v.H0c || v.H1 != "inconclusive" {
		t.Fatalf("verdict = %+v", v)
	}
}
```

Create `internal/baseline/rc6verdict/main_test.go`:

```go
package main

import (
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

func TestVerdictFromDir(t *testing.T) {
	dir := t.TempDir()
	put := func(label string, cov float64, busy int) {
		b := baseline.Baseline{Version: baseline.Version, Label: label,
			Coverage: &baseline.Coverage{Coverage: cov}, Enrich: &baseline.EnrichLog{Busy: busy}}
		if err := baseline.Write(filepath.Join(dir, label+".json"), b); err != nil {
			t.Fatal(err)
		}
	}
	for _, rep := range []string{"1", "2", "3"} {
		put("A-"+rep+"-001", 0.5, 0)
		put("A-"+rep+"-002", 0.9, 0)
		put("B-"+rep+"-001", 0.5, 0)
		put("B-"+rep+"-002", 0.8, 2)
		put("C-"+rep+"-001", 0.5, 0)
		put("C-"+rep+"-002", 0.9, 0)
	}
	v, err := verdictFromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v.H1 != "holds" || v.CovA != 0.9 || v.CovB != 0.8 {
		t.Fatalf("verdict = %+v", v)
	}
}
```

- [ ] **Step 2: Run to see it fail**

Run: `go test ./internal/baseline/... ./internal/pipeline/ -run 'TestDecompose|TestFileEdgeCounts|TestDecideRC6|TestSawtooth|TestLanguageFamily|TestVerdictFromDir' -count=1`
Expected: FAIL to compile, `undefined: LanguageFamily`, `undefined: FileEdges`, `undefined: Decompose`, `undefined: RC6Run`, `undefined: DecideRC6`, `undefined: verdictFromDir`, `unknown field Coverage`.

- [ ] **Step 3: Implement**

Create `internal/pipeline/langfamily.go`:

```go
package pipeline

import "github.com/satyendrakumarsingh/graphlume/internal/indexer"

// LanguageFamily is the file languages the compiler indexer for lang reads
// (an indexer.Language value, as enrich.Step.Language records it), for
// measuring coverage against what the indexers could prove.
func LanguageFamily(lang string) map[string]bool { return languageFamily(indexer.Language(lang)) }
```

Create `internal/baseline/coverage.go`:

```go
package baseline

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

// Coverage decomposes compiler proof against what the installed indexers
// could prove; see the table in Task 18 of the W0 plan.
type Coverage struct {
	Edges              int64                   `json:"e_total"`
	LangIndexed        int64                   `json:"e_lang_indexed"`
	OK                 int64                   `json:"e_ok"`
	ProvenNow          int64                   `json:"e_proven_now"`
	Ceiling            float64                 `json:"ceiling"`
	Coverage           float64                 `json:"coverage"`
	JoinUnmatchedShare float64                 `json:"join_unmatched_share"`
	ByLanguage         map[string]LangCoverage `json:"by_language,omitempty"`
}

type LangCoverage struct {
	Edges  int64 `json:"edges"`
	Proven int64 `json:"proven"`
}

// FileEdges is one file's call and reference edges and how many of them a
// compiler proved.
type FileEdges struct {
	Path     string
	Language string
	Edges    int64
	Proven   int64
}

// FileEdgeCounts reads every file's CALLS and REFERENCES edges in run runID.
func FileEdgeCounts(ctx context.Context, db *sql.DB, runID int64) ([]FileEdges, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT f.path, f.language, count(*),
		       COALESCE(SUM(CASE WHEN e.confidence = 'exact' AND e.source = 'compiler' THEN 1 ELSE 0 END), 0)
		  FROM edges e
		  JOIN files f ON f.index_run_id = e.index_run_id AND f.path = e.evidence_file
		 WHERE e.index_run_id = ? AND e.kind IN ('CALLS', 'REFERENCES')
		 GROUP BY f.id`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FileEdges
	for rows.Next() {
		var f FileEdges
		if err := rows.Scan(&f.Path, &f.Language, &f.Edges, &f.Proven); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func inDir(path, dir string) bool {
	return dir == "" || dir == "." || path == dir || strings.HasPrefix(path, dir+"/")
}

// Decompose attributes each file to the installed indexer that reads it (the
// deepest project directory holding it, of a step whose language family has
// the file's language and that was not skipped with missingCode).
func Decompose(files []FileEdges, steps []enrich.Step, family func(string) map[string]bool, missingCode string) Coverage {
	c := Coverage{ByLanguage: map[string]LangCoverage{}}
	var matched, unmatched int
	for _, st := range steps {
		matched += st.SymbolsMatched
		unmatched += st.SymbolsUnmatched
	}
	for _, f := range files {
		c.Edges += f.Edges
		var best *enrich.Step
		for i := range steps {
			st := &steps[i]
			if st.Code == missingCode || !family(st.Language)[f.Language] || !inDir(f.Path, st.Project) {
				continue
			}
			if best == nil || len(st.Project) > len(best.Project) {
				best = st
			}
		}
		if best == nil {
			continue
		}
		c.LangIndexed += f.Edges
		c.ProvenNow += f.Proven
		if best.Status == "done" || best.Status == "reused" {
			c.OK += f.Edges
		}
		lc := c.ByLanguage[best.Language]
		lc.Edges += f.Edges
		lc.Proven += f.Proven
		c.ByLanguage[best.Language] = lc
	}
	if c.Edges > 0 {
		c.Ceiling = float64(c.LangIndexed) / float64(c.Edges)
	}
	if c.LangIndexed > 0 {
		c.Coverage = float64(c.ProvenNow) / float64(c.LangIndexed)
	}
	if matched+unmatched > 0 {
		c.JoinUnmatchedShare = float64(unmatched) / float64(matched+unmatched)
	}
	return c
}

// RC6Run is one repetition of one condition: its coverage samples in time
// order (the last is the final), the busy and given-up lock waits it logged,
// and its final join-unmatched share.
type RC6Run struct {
	Coverage  []float64
	Busy      int
	Unmatched float64
}

// RC6Verdict is the decision rule's result.
type RC6Verdict struct {
	H1        string   `json:"h1"` // holds, disproven, inconclusive
	H0b       bool     `json:"h0b"`
	H0c       bool     `json:"h0c"`
	CovA      float64  `json:"cov_a"`
	CovB      float64  `json:"cov_b"`
	CovC      float64  `json:"cov_c"`
	BusyB     int      `json:"busy_b"`
	Unmatched float64  `json:"unmatched"`
	Notes     []string `json:"notes,omitempty"`
}

func sawtoothCycles(v []float64, eps float64) int {
	cycles, rising := 0, false
	for i := 1; i < len(v); i++ {
		d := v[i] - v[i-1]
		switch {
		case d > eps:
			rising = true
		case d < -eps && rising:
			cycles++
			rising = false
		}
	}
	return cycles
}

func finals(runs []RC6Run) []float64 {
	var out []float64
	for _, r := range runs {
		if len(r.Coverage) > 0 {
			out = append(out, r.Coverage[len(r.Coverage)-1])
		}
	}
	return out
}

func medianOr0(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	n := len(c)
	if n%2 == 1 {
		return c[n/2]
	}
	return (c[n/2-1] + c[n/2]) / 2
}

// DecideRC6 applies the decision rule to the three conditions.
func DecideRC6(a, b, c []RC6Run) RC6Verdict {
	v := RC6Verdict{CovA: medianOr0(finals(a)), CovB: medianOr0(finals(b)), CovC: medianOr0(finals(c))}
	var unmatched []float64
	for _, set := range [][]RC6Run{a, b, c} {
		for _, r := range set {
			unmatched = append(unmatched, r.Unmatched)
		}
	}
	for _, r := range b {
		v.BusyB += r.Busy
	}
	v.Unmatched = medianOr0(unmatched)
	switch {
	case v.CovA-v.CovB >= 0.05 && v.BusyB > 0 && math.Abs(v.CovC-v.CovA) <= 0.02:
		v.H1 = "holds"
	case math.Abs(1-v.CovA) <= 0.02 && math.Abs(1-v.CovB) <= 0.02:
		v.H1 = "disproven"
	default:
		v.H1 = "inconclusive"
		if v.CovA-v.CovB >= 0.05 && v.BusyB == 0 {
			v.Notes = append(v.Notes, "B lost coverage without logging a lock wait: look past the lock")
		}
		if v.CovA-v.CovB >= 0.05 && math.Abs(v.CovC-v.CovA) > 0.02 {
			v.Notes = append(v.Notes, "waiting longer (C) did not recover A's coverage")
		}
	}
	v.H0b = v.Unmatched > 0.10
	for _, r := range b {
		if sawtoothCycles(r.Coverage, 0.002) >= 2 {
			v.H0c = true
		}
	}
	return v
}
```

In `internal/baseline/baseline.go`, in `type Baseline struct`, after `Enrich *EnrichLog \`json:"enrich,omitempty"\``, add:

```go
	Coverage *Coverage          `json:"coverage,omitempty"`
```

Create `internal/baseline/rc6verdict/main.go`:

```go
// Command rc6verdict applies the root-cause-6 decision rule to a directory of
// baselines written by scripts/bench/rc6-measure.sh. Each file's label is
// <condition>-<repetition>-<sample>, condition A, B or C.
//
//	go run ./internal/baseline/rc6verdict <dir>
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

func verdictFromDir(dir string) (baseline.RC6Verdict, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return baseline.RC6Verdict{}, err
	}
	type sample struct {
		seq string
		b   baseline.Baseline
	}
	runs := map[string]map[string][]sample{} // condition -> repetition -> samples
	for _, p := range paths {
		b, err := baseline.Load(p)
		if err != nil {
			return baseline.RC6Verdict{}, err
		}
		parts := strings.SplitN(b.Label, "-", 3)
		if len(parts) != 3 || b.Coverage == nil {
			continue
		}
		if runs[parts[0]] == nil {
			runs[parts[0]] = map[string][]sample{}
		}
		runs[parts[0]][parts[1]] = append(runs[parts[0]][parts[1]], sample{parts[2], b})
	}
	collect := func(cond string) []baseline.RC6Run {
		var out []baseline.RC6Run
		reps := make([]string, 0, len(runs[cond]))
		for r := range runs[cond] {
			reps = append(reps, r)
		}
		sort.Strings(reps)
		for _, rep := range reps {
			ss := runs[cond][rep]
			sort.Slice(ss, func(i, j int) bool { return ss[i].seq < ss[j].seq })
			var r baseline.RC6Run
			for _, s := range ss {
				r.Coverage = append(r.Coverage, s.b.Coverage.Coverage)
				r.Unmatched = s.b.Coverage.JoinUnmatchedShare
				if s.b.Enrich != nil {
					r.Busy = max(r.Busy, s.b.Enrich.Busy+s.b.Enrich.GaveUp)
				}
			}
			out = append(out, r)
		}
		return out
	}
	a, b, c := collect("A"), collect("B"), collect("C")
	if len(a) == 0 || len(b) == 0 || len(c) == 0 {
		return baseline.RC6Verdict{}, fmt.Errorf("%s: need samples for A, B and C; have %d, %d, %d repetitions", dir, len(a), len(b), len(c))
	}
	return baseline.DecideRC6(a, b, c), nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: rc6verdict <dir>")
		os.Exit(2)
	}
	v, err := verdictFromDir(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
	fmt.Printf("H1 (lock contention loses proof): %s   cov A %.3f  B %.3f  C %.3f  busy in B %d\n", v.H1, v.CovA, v.CovB, v.CovC, v.BusyB)
	fmt.Printf("H0b (join loses proof): %v   unmatched share %.3f\n", v.H0b, v.Unmatched)
	fmt.Printf("H0c (sawtooth under edits): %v\n", v.H0c)
	for _, n := range v.Notes {
		fmt.Println("note:", n)
	}
}
```

In `internal/cli/doctor_baseline.go`, `takeBaseline`, before `return b, nil`, add:

```go
	if f.wants("coverage") {
		db, err := openReadOnly(ctx, dbPath)
		if err != nil {
			return b, err
		}
		defer func() { _ = db.Close() }()
		var runID int64
		if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&runID); err != nil {
			return b, fmt.Errorf("coverage: no committed run: %w", err)
		}
		files, err := baseline.FileEdgeCounts(ctx, db.DB, runID)
		if err != nil {
			return b, err
		}
		st, _ := enrich.Load(filepath.Dir(dbPath))
		cov := baseline.Decompose(files, st.Steps, pipeline.LanguageFamily, pipeline.CodeToolchainMissing)
		b.Coverage = &cov
	}
```

with imports `"github.com/satyendrakumarsingh/graphlume/internal/enrich"` and `"github.com/satyendrakumarsingh/graphlume/internal/pipeline"`; and change the `--baseline-sections` help text to say `coverage` is also available (it is not in the default list: it reads every edge).

- [ ] **Step 4: Write the drivers**

Create `scripts/bench/baseline.sh` (mode 0755):

```bash
#!/usr/bin/env bash
#
# baseline.sh — take a W0 baseline of one repository.
#
# Usage:
#   scripts/bench/baseline.sh <graphlume-binary> <clone> <out-dir> [label]
#
# <clone> must be a throwaway git clone: this script deletes its .graphlume.
# It runs init, a cold index and resolve with --trace-file and
# GRAPHLUME_TXSTATS, then `doctor --baseline` over the result, and writes
# <out-dir>/<label>.json. Nothing outside <clone> and <out-dir> is written;
# GRAPHLUME_CONFIG_HOME points at a temp directory.

set -euo pipefail
if [ "$#" -lt 3 ]; then
  sed -n '3,13p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd)
mkdir -p "$3"
out=$(cd -- "$3" && pwd)
label=${4:-$(basename "$repo")}
cd "$repo"
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "baseline.sh: $repo has uncommitted changes; use a clone made for this" >&2
  exit 1
fi
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export GRAPHLUME_CONFIG_HOME="$scratch/config"
export GRAPHLUME_TXSTATS="$scratch/tx.jsonl"
rm -rf .graphlume
"$bin" init -q >/dev/null
"$bin" index --trace-file "$scratch/index.trace.json" >/dev/null
"$bin" resolve --foreground --trace-file "$scratch/resolve.trace.json" >/dev/null
unset GRAPHLUME_TXSTATS
"$bin" doctor --baseline --baseline-label "$label" --baseline-out "$out/$label.json" \
  --trace-in "$scratch/index.trace.json" --txstats "$scratch/tx.jsonl" \
  --baseline-sections disk,rows,tx,phases,enrich,coverage
"$bin" doctor --baseline --baseline-label "$label-resolve" --baseline-out "$out/$label-resolve.json" \
  --trace-in "$scratch/resolve.trace.json" --baseline-sections phases
echo "wrote $out/$label.json and $out/$label-resolve.json"
```

Expected output shape: `wrote <dir>/<label>.json and <dir>/<label>-resolve.json`; the first file is a `Baseline` JSON with `disk`, `rows`, `tx`, `phases_ms`, `coverage` and (when enrichment logged) `enrich`.

Create `scripts/bench/rc6-measure.sh` (mode 0755):

```bash
#!/usr/bin/env bash
#
# rc6-measure.sh — root cause 6: does enrichment lose compiler proof to
# contention for the index lock?
#
# Usage:
#   scripts/bench/rc6-measure.sh <graphlume-binary> <clone> <file> <out-dir> [reps] [interval]
#
# <clone> must be a throwaway git clone with at least one compiler indexer
# installed: this script deletes its .graphlume, appends newlines to <file>
# (relative to the clone) and puts it back with `git checkout` at the end.
# Three conditions, [reps] times each (default 3):
#   A  quiet: index, then enrichment in the foreground, nothing else running
#   B  load:  the same while a loop appends to <file> and runs `index` every 5 s
#   C  load, with GRAPHLUME_ENRICH_LOCK_RETRIES=1000 (an unbounded wait)
# While enrichment runs, `doctor --baseline` samples coverage every
# [interval] seconds (default 30) into <out-dir>/<cond>-<rep>-<seq>.json.
# Then rc6verdict prints the decision.

set -euo pipefail
if [ "$#" -lt 4 ]; then
  sed -n '3,19p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd)
file=$3
mkdir -p "$4"
out=$(cd -- "$4" && pwd)
reps=${5:-3}
interval=${6:-30}
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$repo"
[ -f "$file" ] || { echo "rc6-measure.sh: $file is not a file in $repo" >&2; exit 1; }
if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "rc6-measure.sh: $repo has uncommitted changes; use a clone made for this" >&2
  exit 1
fi
scratch=$(mktemp -d)
loader=""
restore() {
  [ -n "$loader" ] && kill "$loader" 2>/dev/null || true
  git checkout -q -- "$file" || true
  rm -rf "$scratch"
}
trap restore EXIT
export GRAPHLUME_CONFIG_HOME="$scratch/config"

sample() { # <label>
  "$bin" doctor --baseline --baseline-label "$1" --baseline-out "$out/$1.json" \
    --baseline-sections coverage,enrich >/dev/null 2>&1 || echo "sample $1 failed" >&2
}

load() {
  while true; do
    printf '\n' >>"$file"
    "$bin" index >/dev/null 2>&1 || true
    sleep 5
  done
}

for cond in A B C; do
  for rep in $(seq 1 "$reps"); do
    rm -rf .graphlume
    git checkout -q -- "$file"
    "$bin" init -q >/dev/null
    "$bin" index >/dev/null
    "$bin" resolve >/dev/null 2>&1 || true   # heuristic graph; enrichment below is the measured part
    [ "$cond" != A ] && { load & loader=$!; }
    if [ "$cond" = C ]; then export GRAPHLUME_ENRICH_LOCK_RETRIES=1000; else unset GRAPHLUME_ENRICH_LOCK_RETRIES; fi
    "$bin" enrich >"$scratch/enrich.out" 2>&1 &
    enricher=$!
    seq=0
    while kill -0 "$enricher" 2>/dev/null; do
      seq=$((seq + 1)); sample "$(printf '%s-%s-%03d' "$cond" "$rep" "$seq")"
      sleep "$interval"
    done
    wait "$enricher" || echo "enrich exited non-zero in $cond-$rep (see the samples)" >&2
    seq=$((seq + 1)); sample "$(printf '%s-%s-%03d' "$cond" "$rep" "$seq")"
    if [ -n "$loader" ]; then kill "$loader" 2>/dev/null || true; wait "$loader" 2>/dev/null || true; loader=""; fi
    echo "$cond-$rep: $seq samples"
  done
done
unset GRAPHLUME_ENRICH_LOCK_RETRIES
(cd "$here" && go run ./internal/baseline/rc6verdict "$out")
```

Before committing, check the enrichment command: `go run ./cmd/graphlume enrich --help` (or the binary's) must show a foreground run that returns when the indexers finish; if `enrich` detaches by default, use the flag its help names for running in the foreground (`resolve --foreground` is the documented equivalent, `internal/cli/resolve.go:559`).

Expected output shape: one `<cond>-<rep>: <n> samples` line per run, then the verdict JSON and:

```
H1 (lock contention loses proof): holds|disproven|inconclusive   cov A 0.xxx  B 0.xxx  C 0.xxx  busy in B <n>
H0b (join loses proof): true|false   unmatched share 0.xxx
H0c (sawtooth under edits): true|false
```

- [ ] **Step 5: Run to see it pass**

Run: `go test ./internal/baseline/... ./internal/pipeline/ -run 'TestDecompose|TestFileEdgeCounts|TestDecideRC6|TestSawtooth|TestLanguageFamily|TestVerdictFromDir' -count=1 -v 2>&1 | grep -E '^(---|ok|FAIL)'`
Expected: PASS for all seven tests.
Run: `bash -n scripts/bench/rc6-measure.sh && bash -n scripts/bench/baseline.sh` → no output.
Do NOT run either script against a real repository: the measurement on the user's machines (pulse and the others named in the review) is the user's to run.

- [ ] **Step 6: Vet and race**

Run: `go vet ./... && go test -race ./internal/baseline/... ./internal/cli/... ./internal/pipeline/...`
Expected: `ok` for each package.

- [ ] **Step 7: Commit**

```bash
chmod +x scripts/bench/rc6-measure.sh scripts/bench/baseline.sh
git add internal/pipeline/langfamily.go internal/pipeline/langfamily_test.go internal/baseline scripts/bench/rc6-measure.sh scripts/bench/baseline.sh internal/cli/doctor_baseline.go
git commit -m "baseline: compiler coverage against the installed indexers, and the root-cause-6 measurement and decision"
```

---

## Task 19: CI gates and the developer guide

**Depends on:** Tasks 1-18.

**Agent brief**
- Model: sonnet
- Read first: `.github/workflows/ci.yml:188-214` (the `deep` matrix), `docs/development.md:293-345` ("The correctness gates", "The incremental gate").
- Do not touch: any Go file; the non-deep jobs.
- Done when: `go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.7 .github/workflows/ci.yml` reports nothing (or, without network, `python3 -c 'import yaml,sys; yaml.safe_load(open(".github/workflows/ci.yml"))'` succeeds); `scripts/ci-local.sh --quick` passes.

**Files:**
- Modify: `.github/workflows/ci.yml`
- Modify: `docs/development.md`

The oracle's fast parts already run in Tier 1 (`go test -race ./...`): Tasks 1-4, 6-10, 12-17 are ordinary tests. The slow parts run in the manually triggered deep gates.

- [ ] **Step 1: Add the deep gates**

In `.github/workflows/ci.yml`, in the `deep` job's `matrix.include`, after the `latency` entry, add:

```yaml
          - gate: oracle-fuzz
            run: go test -run=NONE -fuzz=FuzzOracleEditClasses -fuzztime=10m ./internal/pipeline/
          - gate: crash
            run: GRAPHLUME_CRASH_TESTS=1 go test -count=1 -timeout 40m -run TestCrashRecovery ./internal/pipeline/
          - gate: oracle-replay
            run: GRAPHLUME_EQUIV_REPOS="$PWD@30" GRAPHLUME_ORACLE_REPORT=oracle-report.jsonl go test -count=1 -timeout 50m -run 'TestOracleGitReplay$' ./internal/pipeline/
```

and change that job's checkout step from `- uses: actions/checkout@v7` to:

```yaml
      - uses: actions/checkout@v7
        with: { fetch-depth: 0 }
```

(the replay reads 30 commits of history; the default checkout has one).

- [ ] **Step 2: Document**

In `docs/development.md`, replace the section `### The incremental gate` (its heading and its one paragraph, ending "question whose answer depends on stale rows.") with:

```markdown
### The incremental gate

The oracle (`registry.OracleDigest`) covers every fact a run holds, section by
section: files, symbols with every column, edges, reference outcomes, imports,
the side tables, and the full-text rows. After any add, modify, delete or
rename, an incremental index must equal a full index of the same tree in every
core section, with go/types on (`Root` set) and off. Derived tables (the
rollups, `run_stats`, coverage) are compared and logged, not asserted, until
their incremental rules are settled.

The selection must also be a superset of what changed: every file whose
reference outcomes differ between full indexes of the two trees must be one the
incremental pass re-resolved (`SelectionTrace`). This is checked with go/types
off, because the type checker re-judges Go files the selection did not choose.

| What | Where | How to run |
|---|---|---|
| Histories and the existing equivalence cases | `internal/pipeline/oracle_histories_test.go` | `go test ./internal/pipeline/ -run TestOracle` |
| Eleven edit classes, fuzzed and shrunk | `internal/pipeline/oracle_mutation_test.go` | `go test ./internal/pipeline/ -run '^$' -fuzz FuzzOracleEditClasses` |
| A repository's git history | `internal/pipeline/oracle_git_test.go` | `scripts/oracle-replay.sh <repo>@<commits>` |
| A crash at every write-transaction boundary | `internal/pipeline/crash_test.go` | `GRAPHLUME_CRASH_TESTS=1 go test ./internal/pipeline/ -run TestCrashRecovery` |
| v7 indexes migrated forward | `internal/pipeline/golden_v7_test.go` | `go test ./internal/pipeline/ -run TestGoldenV7` |
| Every `INDEXED BY` plan | `internal/store/planaudit_test.go` | `scripts/planaudit-capture.sh` to regenerate |

Gaps the oracle has found and nobody has fixed yet are listed, each with its
owner, in `knownGaps` (`internal/pipeline/oracle_gaps_test.go`). They log
instead of failing; `GRAPHLUME_ORACLE_STRICT=1` fails them all, and fails an
entry that no longer reproduces so it gets removed.

Measurement switches (all off by default, all read once per process):

| Variable | Effect |
|---|---|
| `GRAPHLUME_TXSTATS=<file>` | one JSON line per write transaction: site, milliseconds, WAL bytes |
| `GRAPHLUME_CRASHPOINT=list:<file>` or `<site>\|<when>\|<n>` | list every write-transaction boundary, or exit 86 at one |
| `GRAPHLUME_READER_WATCHDOG=1` or `<duration>` | log any read held open past 30 s (or the duration) to `.graphlume/logs/reader-watchdog.log`, with its stack |
| `GRAPHLUME_SQL_CAPTURE=<dir>` | record every `INDEXED BY` statement run |
| `GRAPHLUME_ENRICH_LOCK_RETRIES=<n>` | how many times enrichment waits for the index lock |

`graphlume doctor --baseline` writes a baseline from these and `--trace-file`;
`--compare-to` fails a CI job on a regression. `scripts/bench/baseline.sh` and
`scripts/bench/rc6-measure.sh` drive them on a throwaway clone.
```

- [ ] **Step 3: Check**

Run: `python3 -c 'import yaml; yaml.safe_load(open(".github/workflows/ci.yml"))' && scripts/ci-local.sh --quick`
Expected: no YAML error; `ci-local.sh` ends with its success line.

- [ ] **Step 4: Commit**

```bash
git add .github/workflows/ci.yml docs/development.md
git commit -m "ci: deep gates fuzz the oracle, crash at every boundary and replay git history"
```

---

## What W0 hands to the other workstreams

| Artifact | Consumer |
|---|---|
| `knownGaps` entries owned by W5 (selection, outcomes), W2 (crash recovery, plans), W6 (SCIP restore) | the owning workstream's first failing test |
| `oracle-report.jsonl` precision per selection rule | W5's choice of which rules to tighten |
| `uncovered.golden`, `knownUnusedHints` | W2's index and query work |
| `GRAPHLUME_TXSTATS` p99 and WAL peak, `reader-watchdog.log` | W2's WAL-pin and checkpoint fixes, measured before and after |
| `doctor --baseline` JSON from `scripts/bench/baseline.sh` on the user's repositories | every workstream's before/after |
| `rc6verdict` output from `scripts/bench/rc6-measure.sh` on pulse | whether W6 works on the lock (H1), the join (H0b) or restore under edits (H0c) |

Numbers on the user's machines (pulse and the other repositories the review measured) cannot be produced by an executor: the scripts are written and tested here, and the runs are the user's.
