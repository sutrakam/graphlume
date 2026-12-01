# WS5 Offline vulnerability reachability (E7) — fail-closed, complete inputs, honest call paths

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `graphlume vulns` must never report clean on advisory data that is missing, unusable or stale. It must read the inputs a real scan needs: OSV `all.zip` dumps, `pnpm-lock.yaml`, and the transitive closure from `go.sum`, npm, Yarn, pnpm, Poetry, uv, Cargo and Gradle lockfiles. It must keep npm imports inside their own package, report a state per importing package, and show, for each referenced vulnerable symbol, the shortest call path from an entry point. Each hop of that path carries its kind and confidence, and the path is never `exact`.

**Architecture:** The work stays in `internal/capability/supplychain`. That package declares the interfaces it reads, so it depends on no storage type, and it needs no migration. The advisory-data status is computed when `LoadAdvisories` and `Analyze` run. The lockfile closure is read from the working tree through the existing `FileReader`.

Call paths come from a forward multi-source BFS. It starts at the index's entry points and follows `CALLS` edges to the first-party definition that holds a reference marked `external = 1`, whose qualifier binds to the vulnerable import. It does not walk backwards from the vulnerable symbol, because no edge enters third-party code.

`internal/cli/supplychain.go` adapts the registry to the new reads and maps the report to distinct exit codes. Lane D's `deps.db` is used as an optional confirmation, behind an interface that degrades to `deps_db_unavailable`.

**Tech Stack:** Go 1.26 (CGO_ENABLED=0). `archive/zip` (stdlib), `gopkg.in/yaml.v3` (already in go.mod), cobra, and the existing registry and `pkg/model`.

**Source of truth:** release/v1.1.0 at `90d7c8f`. Every `path:line` below is as of that commit.

---

## Scope

| ID | Defect / gap | Task |
|---|---|---|
| E7 / D2 | Usage errors and findings both exit 1 (`--fail-on bogus` exits 1). There are no distinct codes. | 1 |
| E7 / D1 | FAIL-OPEN: a directory of non-OSV JSON reports "0 advisory record(s)" and exits 0 under `--fail-on affected`. | 2, 3 |
| E7 / D1 | No freshness check: a dump last modified years ago passes clean. `missing_db` / `stale_db` are not machine-readable. | 2, 3 |
| E7 / D8 | `GRAPHLUME_OSV_DIR` fallback is not implemented. | 4 |
| E7 / D3 | A `.zip` advisory dump is skipped silently, whether it sits alone or beside JSON files. | 5 |
| E7 / D4 | `pnpm-lock.yaml` is not read, even for declared versions. | 6 |
| E7 / D4 | `go.sum`, `poetry.lock` and `uv.lock` are not read for the closure, and transitive dependencies are never examined. | 7, 8 |
| E7 / D4 | No fuzz targets cover the lockfile parsers or the archive reader. | 9 |
| E7 / D5 | npm reachability crosses package boundaries: web1 is "imported by web3/index.js". | 10 |
| E7 / D6 | The importer state is per dependency: pkgb, which never calls the symbol, is only listed. | 11 |
| E7 / D7 | No call path. Final hops are unmarked, because `ReferenceSite` drops `external`. | 12, 13, 14 |
| E7 / D7 | `deps.db` confirmation that the advisory symbol exists in the locked version. | 15 |
| — | The MCP `vulns` tool treats exit 2 as "no report", and its summary claims "declared only". | 16 |
| — | Docs and help text are wrong after the change: `vulns --help`, `sbom --help`, docs/CLI.md, NON-GOALS.md, mcp-tools.md. | 17 |
| — | CHANGELOG. | 18 |

Behaviour verified on 90d7c8f is kept and is not re-planned: version matching at every boundary, the npm v1/v3 and yarn readers, the three reachability states, `--ignore`, withdrawn records, UNREADABLE listing, and `sbom`. Two exit codes are renumbered on purpose, under Decision 1:

- an empty or nonexistent `--advisories` path goes from 1 to 2;
- an unreadable advisory file under `--fail-on` goes from 1 to 2.

## Decisions needed from owner

1. **Exit-code numbers.**
   - **Recommended:**
     - `0` pass.
     - `1` `--fail-on` found a finding at its level.
     - `2` unverified: advisory data is `missing_db`, `stale_db` or `incomplete_db`.
     - `3` usage or configuration error.
   - This matches `verify` (`2 unverified` = "there was nothing to check against") and Lane B's `doctor` (`2 blocking`). Usage errors cannot stay at 1, because 1 is the findings code.
   - Alternative, the brief's example: `2` usage, `3` data. It would give "2" opposite meanings in `verify` and `vulns`.
   - Precedence: data `missing_db` exits 2 always. Otherwise findings (1) outrank stale or incomplete data (2): a finding in stale data is still a finding.
2. **Freshness basis.**
   - **Recommended:** a source's age is the newest OSV `modified` among its records, withdrawn ones included.
   - For an osv-scanner report or OSV API response (a query answer, which may rightly hold no record), the file's modification time also counts, labelled `basis: query_result_file_time`.
   - A source with no timestamp is `stale_db` (age unknown).
   - The stricter alternative ignores file time. It makes every clean osv-scanner run fail `--fail-on`.
3. **`--max-age`.**
   - **Recommended:** default `7d`, always evaluated and always reported. It only changes the exit code under `--fail-on`.
   - It must be > 0. There is no "off". Accepted: `Nd` up to 3650 days, or a Go duration.
4. **Transitive state rank.**
   - **Recommended:** `transitive` ranks with `import_use_unknown` (2), so `--fail-on imported` fails on an affected transitive package and `--fail-on referenced` does not. Use that cannot be checked must not pass.
5. **NON-GOALS reversal for `vulns` only.**
   - docs/NON-GOALS.md:195-207 says `vulns` reads manifests, not lock files. E7 requires the closure.
   - **Recommended:** `vulns` reads the closure. `deps` and `sbom` stay declared-only, unchanged.
6. **Go module graph source.**
   - **Recommended:** parse `go.sum` only. A module with content hashes at several versions is `unresolved` (could_not_compare), never guessed.
   - Rejected: `go list -m all`. It needs the module cache, `GOFLAGS=-mod=mod GOPROXY=off`, and a subprocess at scan time. The supplychain package runs nothing.
7. **`GRAPHLUME_OSV_DIR`.**
   - **Recommended:** `--advisories` wins outright, so when it is given the variable is not read. Otherwise `GRAPHLUME_OSV_DIR` is used. Neither user YAML nor `.graphlume.yml` gets a key: a repository file must never choose the advisory data that clears it.
   - If Lane B's policy lock wants to pin the directory, that is a Lane B schema key with precedence over both. This plan adds no policy key.
8. **Entry points for call paths.**
   - **Recommended tiers:**
     - program: `main`/`init` (Go), route handlers (`EXPOSES`), `ServeHTTP`;
     - then exported Go API outside `internal/` and outside package-main directories;
     - then test code.
   - Python and JS exported names are not entries: the index's `exported` flag is not trusted for them.

## Rebase risk

- `internal/mcp/reports.go`, `internal/mcp/tools.go` (Task 16). Lane A is changing MCP (stateless, `max_bytes` caps, HMAC cursors). Rebase onto it, and keep the `accept` list and the summary change.
- `docs/CLI.md` exit-code table (Task 17). Lane B (`doctor` codes) and Lane E (`verify` checks A-E) edit the same table. Merge rows, then re-run `scripts/sync-cli-reference.sh` and `scripts/gen-llms-full.sh`.
- `CHANGELOG.md` `[Unreleased]` (Task 18). Every lane appends there. Keep our subsection separate.
- `internal/cli/supplychain.go` (Tasks 1, 3, 4, 8, 10, 14, 15). No other lane is known to edit it. Task 15b depends on Lane D's `internal/deps` read API.
- `internal/registry/supplychain.go` (Task 12). Lane D may add registry reads nearby. The change is one column.
- Lane C's monorepo `--workspace` adds workspace detection for indexing. Task 10's `NPMWorkspaceRoots` reads only `package.json` `workspaces` and `pnpm-workspace.yaml` through the resolver's own reader. If Lane C exports a shared detector, switch to it in a follow-up commit.
- Lane B's env/policy precedence work may centralise `GRAPHLUME_*` reads. Task 4 reads the variable in `internal/cli`, as every other `GRAPHLUME_*` variable is read today.
- **No migration.** Everything is computed on demand.

## File Structure

| File | Responsibility |
|---|---|
| `internal/capability/supplychain/freshness.go` (create) | `DataStatus`, `AdvisorySource`, `AdvisoryData`, `EvaluateAdvisoryData`, `ErrMissingDB`, `MissingData` |
| `internal/capability/supplychain/archive.go` (create) | streaming OSV `.zip` reader with entry, size and name guards |
| `internal/capability/supplychain/closure.go` (create) | `Locked`, `Resolver.Closure`, `TransitiveComponents`, the go.sum / npm / yarn / pnpm / TOML / Gradle closure readers, `Resolver.NPMWorkspaceRoots` |
| `internal/capability/supplychain/callpath.go` (create) | `CallGraph`, `Callable`, `CallEdge`, the entry-point tiers, the BFS, `CallPath`, `PathSearch` |
| `internal/capability/supplychain/signatures.go` (create) | `SignatureIndex`, `SignatureCheck` |
| `internal/capability/supplychain/osv.go` (modify) | per-source accounting, `modified`, document kinds, archives |
| `internal/capability/supplychain/report.go` (modify) | data status in `Report`, `GateFindings` / `DataReasons`, transitive accounting, lockfile coverage, call-path wiring |
| `internal/capability/supplychain/reach.go` (modify) | `ReachTransitive`, npm package scoping, `Importers`, `External`/`Call` on references |
| `internal/capability/supplychain/lock.go` (modify) | pnpm 6.x/9.x reader for declared versions |
| `internal/capability/supplychain/declared.go` (modify) | `Component.Transitive`, pnpm in the resolver, pnpm note |
| `internal/capability/supplychain/doc.go` (modify) | package comment: closure, data status, call paths |
| `internal/capability/supplychain/*_test.go` (create/modify) | `freshness_test.go`, `archive_test.go`, `lock_test.go`, `closure_test.go`, `lock_fuzz_test.go`, `workspace_test.go`, `callpath_test.go`, `callpath_bench_test.go`, `fixture_test.go` |
| `internal/registry/supplychain.go` (modify) | `ReferenceSite.External` |
| `internal/cli/supplychain.go` (modify) | exit codes, `--max-age`, `GRAPHLUME_OSV_DIR`, closure, workspaces, `CallGraph` adapter, printing |
| `internal/cli/supplychain_depsdb.go` (create, Task 15b) | Lane D `deps.db` adapter |
| `internal/cli/supplychain_test.go`, `internal/cli/supplychain_callpath_test.go` (modify/create) | CLI tests |
| `internal/mcp/reports.go`, `internal/mcp/tools.go`, `internal/mcp/reports_test.go` (modify) | MCP `vulns` accepts exit 2; honest summary |
| `docs/CLI.md`, `docs/NON-GOALS.md`, `docs/reference/mcp-tools.md` (modify); `docs/reference/cli.md`, `llms-full.txt` (regenerated) | user docs |
| `CHANGELOG.md` (modify) | `[Unreleased]` entry |

`action.yml` does not run `vulns` (checked: action.yml:1-150 runs `index`, `resolve`, `doctor`, `arch`, `blindspots` and `ci check` only), so it needs no change.

All commands below run from the repository root. `T` abbreviates `GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1`.

---

### Task 1: Distinct exit codes; usage errors stop exiting like findings

**Files:**
- Modify: `internal/cli/supplychain.go:246-396` (`newVulnsCmd`, `vulnsGate`)
- Test: `internal/cli/supplychain_test.go:114-130` (add subtest), append `vulnsExitCodes` and `vulnsExitCode`

- [ ] **Step 1: Write the failing test**

In `TestSupplyChainCommands` (supplychain_test.go:114), add before the lockfile subtest:

```go
	t.Run("vulns exit codes", func(t *testing.T) { vulnsExitCodes(t, root) })
```

Append:

```go
// vulnsExitCode runs vulns the way main does, through executeRoot, and
// returns the process exit code with standard output alone (a --json
// consumer reads only that).
func vulnsExitCode(t *testing.T, root string, args ...string) (int, string) {
	t.Helper()
	cmd := NewRoot()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(append([]string{"--project", root, "--quiet", "vulns"}, args...))
	code := executeRoot(context.Background(), cmd, &out, &errOut)
	return code, out.String()
}

// vulnsExitCodes: a CI job branches on the code, so each code means one
// thing. A typo in the command line must not read as "vulnerable".
func vulnsExitCodes(t *testing.T, root string) {
	referenced := advisoryDir(t, map[string]string{
		"a.json": osvDoc("T-REFERENCED", "Go", "github.com/spf13/cobra", everyVersion, cobraSymbols),
	})
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"a finding at the gate's level", []string{"--advisories", referenced, "--fail-on", "referenced"}, 1},
		{"no gate never fails on findings", []string{"--advisories", referenced}, 0},
		{"a mistyped level", []string{"--advisories", referenced, "--fail-on", "bogus"}, 3},
		{"an unknown flag", []string{"--advisories", referenced, "--no-such-flag"}, 3},
		{"a stray argument", []string{"--advisories", referenced, "extra"}, 3},
		{"a --limit that is not a number", []string{"--advisories", referenced, "--limit", "many"}, 3},
		{"a path that does not exist", []string{"--advisories", filepath.Join(referenced, "nope.json"), "--fail-on", "affected"}, 2},
	}
	for _, tc := range cases {
		if code, out := vulnsExitCode(t, root, tc.args...); code != tc.want {
			t.Errorf("%s: exit %d, want %d\n%s", tc.name, code, tc.want, out)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run 'TestSupplyChainCommands/vulns_exit_codes' ./internal/cli/`

Expected: FAIL. Each of these reports `exit 1, want 3`:
- `a mistyped level`
- `an unknown flag`
- `a stray argument`
- `a --limit that is not a number`

`a path that does not exist` reports `exit 1, want 2`.

- [ ] **Step 3: Implement**

In `internal/cli/supplychain.go`, above `newVulnsCmd`:

```go
// vulns exit codes. 0 is a pass; each other code is one verdict a CI job can
// branch on.
const (
	// vulnsExitFindings: --fail-on found a finding at its level.
	vulnsExitFindings = 1
	// vulnsExitUnverified: the advisory data cannot support an answer
	// (missing_db, stale_db, incomplete_db). The number verify uses for
	// "unverified": there was nothing trustworthy to check against.
	vulnsExitUnverified = 2
	// vulnsExitUsage: the command line was wrong, so nothing was checked.
	vulnsExitUsage = 3
)

// vulnsUsage marks err as a usage error with its own exit code.
func vulnsUsage(err error) error {
	return &ExitCodeError{Code: vulnsExitUsage, Err: fmt.Errorf("%w: %w", errInvalidArgument, err)}
}
```

In `newVulnsCmd`, replace `Args: cobra.NoArgs,` (supplychain.go:312) with:

```go
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.NoArgs(cmd, args); err != nil {
				return vulnsUsage(err)
			}
			return nil
		},
```

Replace the `--fail-on` validation (supplychain.go:315-327) with:

```go
			if failOn != "" {
				level, ok := supplychain.ParseGateLevel(failOn)
				if !ok {
					return vulnsUsage(fmt.Errorf("--fail-on %q: want referenced, imported or affected", failOn))
				}
				gate = level
				// A gate with nothing to check always passes, which is the
				// one thing a gate must never do silently.
				if len(advisories) == 0 {
					return &ExitCodeError{Code: vulnsExitUnverified, Err: errors.New("--fail-on needs --advisories: " +
						"with no advisories there is nothing to check, and a gate that checked nothing must not pass")}
				}
			}
```

Replace the `LoadAdvisories` error return (supplychain.go:355-358) with:

```go
			set, err := supplychain.LoadAdvisories(advisories)
			if err != nil {
				return &ExitCodeError{Code: vulnsExitUnverified, Err: err}
			}
```

Before `return cmd` (supplychain.go:383), add:

```go
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return vulnsUsage(err) })
```

Replace `vulnsGate` (supplychain.go:386-396) with:

```go
// vulnsGate turns --fail-on into an exit status. With no level it never fails.
func vulnsGate(rep supplychain.Report, level supplychain.GateLevel) error {
	if level == "" {
		return nil
	}
	reasons := rep.Gate(level)
	if len(reasons) == 0 {
		return nil
	}
	return &ExitCodeError{Code: vulnsExitFindings,
		Err: fmt.Errorf("%s (--fail-on %s)", strings.Join(reasons, "; "), level)}
}
```

- [ ] **Step 4: Run it and see it pass**

Run: `T -run 'TestSupplyChainCommands' ./internal/cli/`

Expected: PASS. `vulnsFailOn` still passes, because an `ExitCodeError` is still a non-nil error whose message names the gate.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/supplychain.go internal/cli/supplychain_test.go
git commit -m "vulns: give usage errors, missing advisories and findings their own exit codes"
```

---

### Task 2: Advisory data status in the capability: missing_db, stale_db, incomplete_db

**Files:**
- Create: `internal/capability/supplychain/freshness.go`, `internal/capability/supplychain/freshness_test.go`
- Modify: `internal/capability/supplychain/osv.go:88-106` (AdvisorySet), `:113-208` (LoadAdvisories), `:210-223` (readAdvisoryFile), `:238-293` (parseAdvisoryJSON), `:313-335` (osvRecord)
- Modify: `internal/capability/supplychain/report.go:111-120` (Report), `:143-150` (Options), `:154-163` (Analyze), `:615-646` (Gate)
- Modify: `internal/capability/supplychain/fixture_test.go:331-339` (`osv` stamps `modified`), `internal/cli/supplychain_test.go:96-102` (`osvDoc` stamps `modified`)

- [ ] **Step 1: Write the failing tests**

`internal/capability/supplychain/freshness_test.go`:

```go
package supplychain

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNoUsableRecordIsNotACleanResult reproduces the fail-open: a directory
// holding only JSON that is not OSV produced "0 advisories" and passed every
// gate.
func TestNoUsableRecordIsNotACleanResult(t *testing.T) {
	rep := analyzeFixture(t, fixtureIndex(), map[string]string{"hello.json": `{"hello": "world"}`}, Options{})
	for _, level := range []GateLevel{GateReferenced, GateImported, GateAffected} {
		if len(rep.Gate(level)) == 0 {
			t.Errorf("--fail-on %s passed on a directory with no OSV record in it", level)
		}
	}
}

// TestStaleAdvisoriesAreNotACleanResult: records last modified in 2020 clear
// yaml.v3 and the report passed as clean.
func TestStaleAdvisoriesAreNotACleanResult(t *testing.T) {
	old := `{"id": "T-OLD", "modified": "2020-01-02T03:04:05Z", "affected": [{"package": {"ecosystem": "Go", ` +
		`"name": "gopkg.in/yaml.v3"}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": "3.0.0"}]}]}]}`
	rep := analyzeFixture(t, fixtureIndex(), map[string]string{"old.json": old}, Options{})
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %d, want none: yaml.v3 3.0.1 is outside the range", len(rep.Findings))
	}
	if len(rep.Gate(GateAffected)) == 0 {
		t.Error("--fail-on affected passed on advisories last modified in 2020")
	}
}

func TestEvaluateAdvisoryData(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	src := func(s AdvisorySource) AdvisorySet { return AdvisorySet{Sources: []AdvisorySource{s}} }
	cases := []struct {
		name string
		set  AdvisorySet
		want DataStatus
	}{
		{"no source at all", AdvisorySet{}, DataMissing},
		{"only withdrawn records", src(AdvisorySource{Path: "d", Records: 2}), DataMissing},
		{"fresh records", src(AdvisorySource{Path: "d", Records: 3, Usable: 3, NewestModified: now.Add(-2 * time.Hour)}), DataOK},
		{"no record carries modified", src(AdvisorySource{Path: "d", Records: 3, Usable: 3}), DataStale},
		{"eight days old", src(AdvisorySource{Path: "d", Records: 1, Usable: 1, NewestModified: now.Add(-8 * 24 * time.Hour)}), DataStale},
		{"a clean scanner report an hour old", src(AdvisorySource{Path: "scan.json", QueryResults: 1, QueryResultTime: now.Add(-time.Hour)}), DataOK},
		{"two days in the future", src(AdvisorySource{Path: "d", Records: 1, Usable: 1, NewestModified: now.Add(48 * time.Hour)}), DataStale},
		{"one good source, one empty", AdvisorySet{Sources: []AdvisorySource{
			{Path: "a", Records: 1, Usable: 1, NewestModified: now}, {Path: "b"}}}, DataMissing},
		{"fresh, with an unreadable file", AdvisorySet{
			Sources:    []AdvisorySource{{Path: "d", Records: 1, Usable: 1, NewestModified: now}},
			Unreadable: []LoadProblem{{Path: "d/x.json", Reason: "truncated"}}}, DataIncomplete},
	}
	for _, tc := range cases {
		if got := EvaluateAdvisoryData(tc.set, now, DefaultMaxAge); got.Status != tc.want {
			t.Errorf("%s: status %s, want %s (%+v)", tc.name, got.Status, tc.want, got.Problems)
		}
	}

	stale := EvaluateAdvisoryData(src(AdvisorySource{Path: "d", Records: 1, Usable: 1,
		NewestModified: now.Add(-8 * 24 * time.Hour)}), now, DefaultMaxAge)
	raw, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"status":"stale_db"`, `"max_age":"168h0m0s"`, `"basis":"newest_modified"`,
		`"as_of":"2026-11-19T12:00:00Z"`, `"age":"192h0m0s"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("JSON lacks %s:\n%s", want, raw)
		}
	}
}

func TestLoadAdvisoriesAccountsForEachSource(t *testing.T) {
	dir := writeAdvisories(t, map[string]string{
		"a.json": `{"id": "T-A", "modified": "2026-11-20T00:00:00Z", "affected": []}`,
		"b.json": `{"id": "T-B", "modified": "2026-11-25T08:30:00.5Z", "withdrawn": "2026-11-25T08:30:00Z", "affected": []}`,
	})
	scan := filepath.Join(writeAdvisories(t, map[string]string{"scan.json": `{"results": []}`}), "scan.json")
	set, err := LoadAdvisories([]string{dir, scan})
	if err != nil {
		t.Fatalf("LoadAdvisories: %v", err)
	}
	if len(set.Sources) != 2 {
		t.Fatalf("sources = %+v, want one per path named", set.Sources)
	}
	d := set.Sources[0]
	if d.Path != dir || d.Records != 2 || d.Usable != 1 ||
		!d.NewestModified.Equal(time.Date(2026, 11, 25, 8, 30, 0, 5e8, time.UTC)) {
		t.Errorf("directory source = %+v: a withdrawn record still dates the database", d)
	}
	if s := set.Sources[1]; s.QueryResults != 1 || s.QueryResultTime.IsZero() || s.Usable != 0 {
		t.Errorf("scanner source = %+v, want one query result dated by its file", s)
	}
	if _, err := LoadAdvisories([]string{filepath.Join(dir, "nope")}); !errors.Is(err, ErrMissingDB) {
		t.Errorf("a missing path: err = %v, want ErrMissingDB", err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `T -run 'TestNoUsableRecord|TestStaleAdvisories|TestEvaluateAdvisoryData|TestLoadAdvisoriesAccounts' ./internal/capability/supplychain/`

Expected: FAIL to build with `undefined: DataStatus`, `EvaluateAdvisoryData`, `AdvisorySource` and `ErrMissingDB`. The gap is that no data status exists.

To confirm the first two tests reproduce the defect on their own, comment out the last two functions temporarily. The run then FAILS with:
- `--fail-on referenced passed on a directory with no OSV record in it` (and the same for the other two levels);
- `--fail-on affected passed on advisories last modified in 2020`.

Restore the two functions before Step 3.

- [ ] **Step 3: Implement**

`internal/capability/supplychain/freshness.go`:

```go
package supplychain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrMissingDB marks a load that found no usable advisory data where the
// user named some: a path that is not there, a named file that is not OSV, a
// directory with nothing to read. It is the missing_db status as an error.
var ErrMissingDB = errors.New("missing_db")

// DataStatus says whether the advisories read can support a clean result.
type DataStatus string

const (
	DataOK DataStatus = "ok"
	// DataMissing: a source named holds no usable record and no query answer.
	DataMissing DataStatus = "missing_db"
	// DataStale: a source's newest timestamp is older than the maximum age,
	// lies in the future, or does not exist.
	DataStale DataStatus = "stale_db"
	// DataIncomplete: some advisory file could not be read.
	DataIncomplete DataStatus = "incomplete_db"
)

// DefaultMaxAge is how old a source's newest advisory may be.
const DefaultMaxAge = 7 * 24 * time.Hour

// clockSkew is how far in the future a timestamp may lie before it is
// distrusted.
const clockSkew = 24 * time.Hour

// AdvisorySource is one path the user named, and what it held.
type AdvisorySource struct {
	Path string
	// Records counts records read, withdrawn ones included: a withdrawn
	// record still shows when the database was last written.
	Records int
	// Usable counts records that are not withdrawn.
	Usable int
	// QueryResults counts osv-scanner reports and OSV API responses: answers
	// to a query, which may rightly hold no record.
	QueryResults int
	// NewestModified is the latest OSV `modified` read; zero when none was.
	NewestModified time.Time
	// QueryResultTime is the latest modification time of a query-answer file.
	QueryResultTime time.Time
}

// SourceFreshness is one source as the report states it.
type SourceFreshness struct {
	Path    string     `json:"path"`
	Records int        `json:"records"`
	AsOf    string     `json:"as_of,omitempty"`
	Basis   string     `json:"basis"`
	Age     string     `json:"age,omitempty"`
	Status  DataStatus `json:"status"`
}

// DataProblem is one reason the data cannot support a clean result.
type DataProblem struct {
	Status DataStatus `json:"status"`
	Detail string     `json:"detail"`
}

// AdvisoryData is the machine-readable account of the advisory data.
type AdvisoryData struct {
	// Status is the most serious problem: missing_db, then stale_db, then
	// incomplete_db; ok when there is none.
	Status   DataStatus        `json:"status"`
	Problems []DataProblem     `json:"problems"`
	MaxAge   string            `json:"max_age"`
	Sources  []SourceFreshness `json:"sources"`
}

// MissingData is the account for advisory data that could not be read at all.
func MissingData(detail string) AdvisoryData {
	return AdvisoryData{
		Status:   DataMissing,
		Problems: []DataProblem{{Status: DataMissing, Detail: detail}},
		Sources:  []SourceFreshness{},
	}
}

// EvaluateAdvisoryData decides whether the loaded advisories can support a
// clean result at now. Each source is judged on its own: one fresh dump does
// not vouch for a stale one named beside it.
func EvaluateAdvisoryData(set AdvisorySet, now time.Time, maxAge time.Duration) AdvisoryData {
	if maxAge <= 0 {
		maxAge = DefaultMaxAge
	}
	out := AdvisoryData{Problems: []DataProblem{}, MaxAge: maxAge.String(), Sources: []SourceFreshness{}}
	add := func(s DataStatus, format string, args ...any) {
		out.Problems = append(out.Problems, DataProblem{Status: s, Detail: fmt.Sprintf(format, args...)})
	}
	if len(set.Sources) == 0 {
		add(DataMissing, "no advisory source was read")
	}
	for _, src := range set.Sources {
		sf := SourceFreshness{Path: src.Path, Records: src.Usable, Basis: "unknown", Status: DataOK}
		asOf := src.NewestModified
		if !asOf.IsZero() {
			sf.Basis = "newest_modified"
		}
		if src.QueryResultTime.After(asOf) {
			asOf, sf.Basis = src.QueryResultTime, "query_result_file_time"
		}
		if !asOf.IsZero() {
			sf.AsOf = asOf.UTC().Format(time.RFC3339)
		}
		switch {
		case src.Usable == 0 && src.QueryResults == 0:
			sf.Status = DataMissing
			add(DataMissing, "%s holds no usable OSV record", src.Path)
		case asOf.IsZero():
			sf.Status = DataStale
			add(DataStale, "%s: no record carries a `modified` time, so its age is unknown", src.Path)
		case asOf.After(now.Add(clockSkew)):
			sf.Status = DataStale
			add(DataStale, "%s: its newest timestamp %s is in the future; the clock or the data is wrong", src.Path, sf.AsOf)
		default:
			age := now.Sub(asOf).Round(time.Minute)
			if age < 0 {
				age = 0
			}
			sf.Age = age.String()
			if age > maxAge {
				sf.Status = DataStale
				add(DataStale, "%s is %s old (newest %s), older than the maximum age %s", src.Path, sf.Age, sf.AsOf, out.MaxAge)
			}
		}
		out.Sources = append(out.Sources, sf)
	}
	if n := len(set.Unreadable); n > 0 {
		add(DataIncomplete, "%d advisory file(s) could not be read", n)
	}
	out.Status = DataOK
	for _, s := range []DataStatus{DataIncomplete, DataStale, DataMissing} {
		for _, p := range out.Problems {
			if p.Status == s {
				out.Status = s
			}
		}
	}
	return out
}

// parseModified reads an OSV timestamp (RFC 3339, UTC by the schema).
func parseModified(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}
```

In `osv.go`:

- Add `Sources []AdvisorySource` to `AdvisorySet`, after `OtherEcosystems`.
- Add `Modified string `json:"modified"`` to `osvRecord`, after `Withdrawn`.

Replace `parseAdvisoryJSON` (osv.go:238-293) with this version, which returns a document kind instead of a bool:

```go
// docKind is what a JSON document turned out to be.
type docKind int

const (
	docUnrecognised docKind = iota
	// docRecords: one record, or an array of them; database content.
	docRecords
	// docQuery: an OSV API response or osv-scanner's report; the answer to a
	// query, which may rightly hold no record.
	docQuery
)

func parseAdvisoryJSON(src []byte) (records []osvRecord, kind docKind, err error) {
	src = bytes.TrimSpace(bytes.TrimPrefix(src, []byte("\xef\xbb\xbf")))
	if len(src) == 0 {
		return nil, docUnrecognised, errors.New("empty file")
	}
	if !json.Valid(src) {
		return nil, docUnrecognised, errors.New("not valid JSON")
	}
	switch src[0] {
	case '[':
		var elements []json.RawMessage
		if err := json.Unmarshal(src, &elements); err != nil {
			return nil, docUnrecognised, fmt.Errorf("not valid OSV JSON: %w", err)
		}
		for _, el := range elements {
			if !looksLikeOSV(el) {
				continue
			}
			var rec osvRecord
			if err := json.Unmarshal(el, &rec); err != nil {
				return nil, docRecords, fmt.Errorf("not valid OSV JSON: %w", err)
			}
			records = append(records, rec)
		}
		if len(elements) == 0 || len(records) > 0 {
			return records, docRecords, nil
		}
		return nil, docUnrecognised, nil
	case '{':
		if !looksLikeOSV(src) {
			return nil, docUnrecognised, nil
		}
		var env struct {
			osvRecord
			Vulns   []osvRecord `json:"vulns"`
			Results []struct {
				Packages []struct {
					Vulnerabilities []osvRecord `json:"vulnerabilities"`
				} `json:"packages"`
			} `json:"results"`
		}
		if err := json.Unmarshal(src, &env); err != nil {
			return nil, docRecords, fmt.Errorf("not valid OSV JSON: %w", err)
		}
		kind = docRecords
		if env.ID == "" && (env.Vulns != nil || env.Results != nil) {
			kind = docQuery
		}
		if env.ID != "" {
			records = append(records, env.osvRecord)
		}
		records = append(records, env.Vulns...)
		for _, r := range env.Results {
			for _, p := range r.Packages {
				records = append(records, p.Vulnerabilities...)
			}
		}
		return records, kind, nil
	}
	return nil, docUnrecognised, nil
}
```

Replace `readAdvisoryFile` (osv.go:210-223) with:

```go
func readAdvisoryFile(path string) (records []osvRecord, kind docKind, mtime time.Time, err error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, docUnrecognised, time.Time{}, err
	}
	if info.Size() > maxAdvisoryBytes {
		return nil, docUnrecognised, time.Time{}, fmt.Errorf("larger than %d MB; split it into one record per file", maxAdvisoryBytes>>20)
	}
	src, err := os.ReadFile(path) //nolint:gosec // G304: the path is the user's own --advisories argument, or a file beneath it
	if err != nil {
		return nil, docUnrecognised, time.Time{}, err
	}
	records, kind, err = parseAdvisoryJSON(src)
	return records, kind, info.ModTime(), err
}
```

The `//nolint` line above is the existing one from osv.go:218, moved unchanged. No new suppression is added.

Replace `LoadAdvisories` (osv.go:113-208) with the version below. It keeps the walk callback byte for byte, including its existing comment.

```go
// advisoryLoader accumulates one LoadAdvisories call.
type advisoryLoader struct {
	set  AdvisorySet
	seen map[string]bool
}

// take adds one document's records to the set and credits them to src.
func (l *advisoryLoader) take(src *AdvisorySource, origin string, records []osvRecord, kind docKind, mtime time.Time) {
	if kind == docQuery {
		src.QueryResults++
		if mtime.After(src.QueryResultTime) {
			src.QueryResultTime = mtime.UTC()
		}
	}
	for _, rec := range records {
		if rec.ID == "" {
			continue
		}
		src.Records++
		if t, ok := parseModified(rec.Modified); ok && t.After(src.NewestModified) {
			src.NewestModified = t
		}
		if rec.Withdrawn != "" {
			l.set.Withdrawn++
			continue
		}
		src.Usable++
		if l.seen[rec.ID] {
			l.set.Duplicates++
			continue
		}
		l.seen[rec.ID] = true
		adv := rec.advisory(origin)
		for _, a := range adv.Affected {
			if a.Ecosystem == "" && a.RawEcosystem != "" {
				l.set.OtherEcosystems[a.RawEcosystem]++
			}
		}
		l.set.Advisories = append(l.set.Advisories, adv)
	}
}

// missingDB wraps a load failure as the missing_db status.
func missingDB(err error) error { return fmt.Errorf("advisories: %w: %w", ErrMissingDB, err) }

// LoadAdvisories reads OSV records from files and directories.
//
// A path the user NAMED must exist and, if it is a file, must parse: a typo in
// a CI configuration should fail the job, not produce a clean report. Inside a
// directory the rule is softer, because an OSV dump is thousands of files and
// one stray document should not discard the rest — but every file that could
// not be used is counted and returned, never dropped. Every failure here
// wraps ErrMissingDB; a directory that loads but holds nothing usable is
// judged missing by EvaluateAdvisoryData.
func LoadAdvisories(paths []string) (AdvisorySet, error) {
	l := &advisoryLoader{set: AdvisorySet{OtherEcosystems: map[string]int{}}, seen: map[string]bool{}}
	set := &l.set
	for _, p := range paths {
		src := AdvisorySource{Path: p}
		info, err := os.Stat(p)
		if err != nil {
			return *set, missingDB(err)
		}
		if !info.IsDir() {
			set.Files++
			records, kind, mtime, err := readAdvisoryFile(p)
			if err != nil {
				return *set, missingDB(fmt.Errorf("%s: %w", p, err))
			}
			if kind == docUnrecognised {
				return *set, missingDB(fmt.Errorf("%s holds no OSV record (expected an object with "+
					"\"id\" and \"affected\", an array of them, or osv-scanner's JSON report)", p))
			}
			l.take(&src, p, records, kind, mtime)
			set.Sources = append(set.Sources, src)
			continue
		}
		// The walk only collects names; the files are read after it. WalkDir
		// visits in lexical order, so the result does not depend on the
		// filesystem's own ordering.
		var found []string
		walkErr := filepath.WalkDir(p, func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				// Recorded, not returned: one unreadable entry must not stop
				// the walk and discard every advisory after it.
				set.Unreadable = append(set.Unreadable, LoadProblem{Path: file, Reason: err.Error()})
				return nil //nolint:nilerr // the error is reported in set.Unreadable
			}
			if !d.IsDir() && strings.EqualFold(filepath.Ext(file), ".json") {
				found = append(found, file)
			}
			return nil
		})
		if walkErr != nil {
			return *set, missingDB(fmt.Errorf("%s: %w", p, walkErr))
		}
		if len(found) == 0 {
			return *set, missingDB(fmt.Errorf("%s holds no .json file (an OSV dump must be unzipped first)", p))
		}
		for _, file := range found {
			set.Files++
			records, kind, mtime, err := readAdvisoryFile(file)
			switch {
			case err != nil:
				set.Unreadable = append(set.Unreadable, LoadProblem{Path: file, Reason: err.Error()})
			case kind == docUnrecognised:
				set.NotOSV++
			default:
				l.take(&src, file, records, kind, mtime)
			}
		}
		set.Sources = append(set.Sources, src)
	}
	sort.SliceStable(set.Advisories, func(i, j int) bool { return set.Advisories[i].ID < set.Advisories[j].ID })
	sort.Slice(set.Unreadable, func(i, j int) bool { return set.Unreadable[i].Path < set.Unreadable[j].Path })
	return *set, nil
}
```

Add `"time"` to osv.go's imports.

In `report.go`:

- Add `AdvisoryData AdvisoryData `json:"advisory_data"`` to `Report`, after `Advisories`.
- Add to `Options`:

```go
	// MaxAge is how old a source's newest advisory may be; zero is
	// DefaultMaxAge. There is no "never stale": a check that cannot say how
	// old its data is cannot pass clean.
	MaxAge time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time
```

- Add the clock helper:

```go
func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}
```

In `Analyze`, after `rep.Summary.Dependencies = len(components)` (report.go:167), add:

```go
	rep.AdvisoryData = EvaluateAdvisoryData(set, opt.now(), opt.MaxAge)
```

Replace `Gate` (report.go:615-646) with `GateFindings`, `DataReasons` and `Gate`:

```go
// GateFindings returns the findings that fail the gate at a level.
//
// A dependency whose version COULD NOT BE COMPARED counts exactly as an
// affected one does: a gate that passes on a comparison nobody made reports
// "safe" without having looked.
func (r Report) GateFindings(level GateLevel) []string {
	var reasons []string
	var affected, uncompared int
	for _, f := range r.Findings {
		if f.Reachability.State.rank() < level.threshold() {
			continue
		}
		if f.Status == MatchAffected {
			affected++
		} else {
			uncompared++
		}
	}
	if affected > 0 {
		reasons = append(reasons, fmt.Sprintf("%d affected dependency finding(s) at reachability %q or stronger", affected, level))
	}
	if uncompared > 0 {
		reasons = append(reasons, fmt.Sprintf("%d finding(s) at reachability %q or stronger whose version could not be "+
			"compared, which is not the same as unaffected", uncompared, level))
	}
	return reasons
}

// DataReasons returns why the advisory data cannot support a clean pass:
// missing or stale data, and files that could not be read.
func (r Report) DataReasons() []string {
	var reasons []string
	for _, p := range r.AdvisoryData.Problems {
		if p.Status == DataMissing || p.Status == DataStale {
			reasons = append(reasons, fmt.Sprintf("%s: %s", p.Status, p.Detail))
		}
	}
	if n := len(r.Advisories.Unreadable); n > 0 {
		reasons = append(reasons, fmt.Sprintf("%d advisory file(s) could not be read, so this report may be missing advisories", n))
	}
	return reasons
}

// Gate returns every reason the report fails at a level; none means it passes.
func (r Report) Gate(level GateLevel) []string {
	return append(r.GateFindings(level), r.DataReasons()...)
}
```

Add `"time"` to report.go's imports.

Stamp `modified` in both test helpers. In `fixture_test.go:337` the `osv` return becomes:

```go
	return `{"id": "` + id + `", "modified": "` + time.Now().UTC().Format(time.RFC3339) + `", "affected": [{"package": {"ecosystem": "` +
		ecosystem + `", "name": "` + name + `"}, "ranges": [{"type": "` + rangeType + `", "events": [` + events + `]}]` + extra + `}]}`
```

`osvDoc` in `internal/cli/supplychain_test.go:100` gets the same change:

```go
	return `{"id": "` + id + `", "modified": "` + time.Now().UTC().Format(time.RFC3339) + `", "summary": "test advisory ` + id +
		`", "affected": [{"package": {"ecosystem": "` + ecosystem + `", "name": "` + name + `"}, "ranges": [{"type": "SEMVER", "events": [` +
		events + `]}]` + extra + `}]}`
```

Add `"time"` to both test files' imports. A fixture without a timestamp now describes stale data, so these stamps make existing fixtures realistic. No assertion changes.

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/ && T -run 'TestSupplyChainCommands' ./internal/cli/`

Expected: PASS, including the unchanged `TestGate` and `TestANamedFileMustBeUsable`.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/freshness.go internal/capability/supplychain/freshness_test.go \
  internal/capability/supplychain/osv.go internal/capability/supplychain/report.go \
  internal/capability/supplychain/fixture_test.go internal/cli/supplychain_test.go
git commit -m "supplychain: judge advisory data as missing, stale or incomplete, never clean by default"
```

---

### Task 3: CLI fails closed: --max-age, missing/stale exit codes, machine-readable status

**Files:**
- Modify: `internal/cli/supplychain.go:246-396` (RunE, flags, gate), `:458-561` (`printVulns`)
- Test: `internal/cli/supplychain_test.go` (add subtest and `vulnsFailsClosedOnUnusableData`)

- [ ] **Step 1: Write the failing test**

Add `t.Run("vulns fails closed on unusable data", func(t *testing.T) { vulnsFailsClosedOnUnusableData(t, root) })` to `TestSupplyChainCommands`, then append:

```go
// vulnsFailsClosedOnUnusableData reproduces the fail-open: a directory of
// JSON that is not OSV was "0 advisory records" and exited 0 under a gate.
func vulnsFailsClosedOnUnusableData(t *testing.T, root string) {
	junk := advisoryDir(t, map[string]string{"hello.json": `{"hello": "world"}`})
	stale := advisoryDir(t, map[string]string{"old.json": `{"id": "T-OLD", "modified": "2020-01-02T03:04:05Z", ` +
		`"affected": [{"package": {"ecosystem": "npm", "name": "lodash"}, "ranges": [{"type": "SEMVER", ` +
		`"events": [{"introduced": "0"}, {"fixed": "4.17.20"}]}]}]}`})
	emptyArray := filepath.Join(advisoryDir(t, map[string]string{"empty.json": `[]`}), "empty.json")
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"only non-OSV JSON, gated", []string{"--advisories", junk, "--fail-on", "affected"}, 2},
		{"only non-OSV JSON, no gate", []string{"--advisories", junk}, 2},
		{"a named empty array", []string{"--advisories", emptyArray, "--fail-on", "affected"}, 2},
		{"stale data, gated, nothing found", []string{"--advisories", stale, "--fail-on", "affected"}, 2},
		{"stale data, no gate", []string{"--advisories", stale}, 0},
		{"stale data inside a wider max age", []string{"--advisories", stale, "--fail-on", "affected", "--max-age", "3650d"}, 0},
		{"a max age that is not a duration", []string{"--advisories", stale, "--max-age", "soon"}, 3},
		{"a zero max age", []string{"--advisories", stale, "--max-age", "0d"}, 3},
		{"no advisories, gated", []string{"--fail-on", "affected"}, 2},
	}
	for _, tc := range cases {
		if code, out := vulnsExitCode(t, root, tc.args...); code != tc.want {
			t.Errorf("%s: exit %d, want %d\n%s", tc.name, code, tc.want, out)
		}
	}

	// The status is machine-readable, and stdout holds one JSON document.
	for _, dir := range []string{junk, stale} {
		code, out := vulnsExitCode(t, root, "--json", "--advisories", dir, "--fail-on", "affected")
		dec := json.NewDecoder(strings.NewReader(out))
		var doc struct {
			AdvisoryData struct {
				Status   string `json:"status"`
				Problems []struct {
					Status string `json:"status"`
				} `json:"problems"`
			} `json:"advisory_data"`
		}
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("%s: not JSON: %v\n%s", dir, err, out)
		}
		want := map[string]string{junk: "missing_db", stale: "stale_db"}[dir]
		if code != 2 || doc.AdvisoryData.Status != want || len(doc.AdvisoryData.Problems) == 0 {
			t.Errorf("%s: exit %d, advisory_data %+v; want 2 and %s", dir, code, doc.AdvisoryData, want)
		}
		if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			t.Errorf("%s: a second document followed the report on stdout (%v)", dir, err)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run 'TestSupplyChainCommands/vulns_fails_closed' ./internal/cli/`

Expected: FAIL:
- `only non-OSV JSON, gated: exit 0, want 2` (the reproduced fail-open);
- `stale data, gated, nothing found: exit 0, want 2`;
- `a max age that is not a duration: exit 3` fails with `unknown flag: --max-age` (exit 3 since Task 1). The 3 is right, but `stale data inside a wider max age` fails with `exit 3, want 0`.

- [ ] **Step 3: Implement**

In `newVulnsCmd`, add `maxAge string` to the flag vars. Register it after `--fail-on`:

```go
	cmd.Flags().StringVar(&maxAge, "max-age", "7d",
		"advisory data older than this is stale_db: Nd (days) or a Go duration such as 36h; it fails --fail-on, never a clean pass")
```

Add:

```go
// maxAgeDays bounds --max-age in days, far beyond any useful value, so the
// duration cannot overflow.
const maxAgeDays = 3650

// parseMaxAge reads --max-age: "7d" or a Go duration. It must be positive;
// there is no value that turns the check off.
func parseMaxAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days <= 0 || days > maxAgeDays {
			return 0, fmt.Errorf("--max-age %q: want 1d to %dd, or a positive duration such as 36h", s, maxAgeDays)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--max-age %q: want 1d to %dd, or a positive duration such as 36h", s, maxAgeDays)
	}
	return d, nil
}

// printAdvisoryData opens the text report when the data cannot support a
// clean result, so nobody reads the findings below it as a clearance.
func printAdvisoryData(out io.Writer, d supplychain.AdvisoryData) {
	if d.Status == supplychain.DataOK {
		return
	}
	fmt.Fprintf(out, "ADVISORY DATA CANNOT SUPPORT A CLEAN RESULT (%s)\n", d.Status)
	for _, p := range d.Problems {
		fmt.Fprintf(out, "  %s: %s\n", p.Status, p.Detail)
	}
	fmt.Fprintln(out)
}

// vulnsMissingData reports advisory data that could not be read at all, in a
// shape a --json consumer can branch on, and exits unverified whatever
// --fail-on says: nothing was checked.
func vulnsMissingData(out io.Writer, asJSON bool, runID int64, declared int, detail string) error {
	data := supplychain.MissingData(detail)
	if asJSON {
		if err := emitJSON(out, map[string]any{
			"index_revision": runID, "checked": false, "declared_dependencies": declared,
			"advisory_data": data, "how_to_obtain_advisories": advisorySources(),
		}); err != nil {
			return err
		}
	} else {
		printAdvisoryData(out, data)
	}
	return &ExitCodeError{Code: vulnsExitUnverified, Silent: asJSON, Err: errors.New(detail)}
}

// vulnsVerdict turns the report into the exit status. Data that could not be
// read at all fails whatever --fail-on says. Otherwise only a gate fails, and
// findings outrank data problems: a finding in stale data is still a finding,
// and its code says "fix a dependency", not "refresh the advisories". Under
// --json the report is the whole answer, so the error is not printed again.
func vulnsVerdict(rep supplychain.Report, level supplychain.GateLevel, asJSON bool) error {
	data := rep.DataReasons()
	if rep.AdvisoryData.Status == supplychain.DataMissing {
		return &ExitCodeError{Code: vulnsExitUnverified, Silent: asJSON, Err: errors.New(strings.Join(data, "; "))}
	}
	if level == "" {
		return nil
	}
	if found := rep.GateFindings(level); len(found) > 0 {
		return &ExitCodeError{Code: vulnsExitFindings, Silent: asJSON,
			Err: fmt.Errorf("%s (--fail-on %s)", strings.Join(append(found, data...), "; "), level)}
	}
	if len(data) > 0 {
		return &ExitCodeError{Code: vulnsExitUnverified, Silent: asJSON,
			Err: fmt.Errorf("%s (--fail-on %s)", strings.Join(data, "; "), level)}
	}
	return nil
}
```

Delete `vulnsGate`. Replace the body of `RunE`, from the `--fail-on` check through the final return (supplychain.go:314-374), with:

```go
			var gate supplychain.GateLevel
			if failOn != "" {
				level, ok := supplychain.ParseGateLevel(failOn)
				if !ok {
					return vulnsUsage(fmt.Errorf("--fail-on %q: want referenced, imported or affected", failOn))
				}
				gate = level
			}
			age, err := parseMaxAge(maxAge)
			if err != nil {
				return vulnsUsage(err)
			}

			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			components, _, err := declaredComponents(ctx, s, g)
			if err != nil {
				return err
			}

			if len(advisories) == 0 {
				if gate != "" {
					// A gate with nothing to check always passes, which is
					// the one thing a gate must never do silently.
					return vulnsMissingData(out, g.JSON, s.runID, len(components),
						"--fail-on needs advisories and none were given: a gate that checked nothing must not pass")
				}
				if g.JSON {
					return emitJSON(out, map[string]any{
						"index_revision":           s.runID,
						"checked":                  false,
						"declared_dependencies":    len(components),
						"advisory_data":            supplychain.MissingData("no advisories were given"),
						"how_to_obtain_advisories": advisorySources(),
					})
				}
				printNoAdvisories(out, components)
				return nil
			}

			set, err := supplychain.LoadAdvisories(advisories)
			if errors.Is(err, supplychain.ErrMissingDB) {
				return vulnsMissingData(out, g.JSON, s.runID, len(components), err.Error())
			}
			if err != nil {
				return err
			}
			rep, err := supplychain.Analyze(ctx, components, set,
				&supplyIndex{reg: s.reg, runID: s.runID, lines: map[string][]string{}},
				supplychain.Options{Ignore: ignore, ImportLanguages: importBindingLanguages(), MaxAge: age, Now: time.Now})
			if err != nil {
				return err
			}

			if g.JSON {
				if err := emitJSON(out, vulnsReport{IndexRevision: s.runID, Report: rep}); err != nil {
					return err
				}
			} else {
				printVulns(out, rep, showAll, limit)
			}
			return vulnsVerdict(rep, gate, g.JSON)
```

In `printVulns` (supplychain.go:458), make `printAdvisoryData(out, rep.AdvisoryData)` the first statement.

After the `Advisories:` line (supplychain.go:536-537), add:

```go
	for _, src := range rep.AdvisoryData.Sources {
		asOf := src.AsOf
		if asOf == "" {
			asOf = "unknown"
		}
		fmt.Fprintf(out, "  source %s: %d record(s), as of %s (%s), age %s, max %s — %s\n",
			src.Path, src.Records, asOf, src.Basis, src.Age, rep.AdvisoryData.MaxAge, src.Status)
	}
```

Add `"strconv"` to the imports.

- [ ] **Step 4: Run it and see it pass**

Run: `T -run 'TestSupplyChainCommands' ./internal/cli/`

Expected: PASS. This includes the unchanged `vulnsFailOn`: `an unreadable advisory file` still fails at `referenced`, now with exit 2, and its message still names `--fail-on referenced`.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/supplychain.go internal/cli/supplychain_test.go
git commit -m "vulns: exit 2 on missing or stale advisory data, add --max-age, report advisory_data in --json"
```

---

### Task 4: GRAPHLUME_OSV_DIR as a fallback for --advisories

**Files:**
- Modify: `internal/cli/supplychain.go` (RunE `LoadAdvisories` call, `vulnsReport` at :241-244, `printVulns` header at :460)
- Modify: `internal/cli/supplychain_test.go:16-75` (`supplyFixture` clears the variable)
- Test: `internal/cli/supplychain_test.go` (`vulnsReadsTheOSVDirectoryFromTheEnvironment`)

- [ ] **Step 1: Write the failing test**

In `supplyFixture`, first line after `root := isolate(t)`:

```go
	t.Setenv("GRAPHLUME_OSV_DIR", "") // a developer's own advisory directory must not leak into these tests
```

Add `t.Run("vulns reads GRAPHLUME_OSV_DIR", func(t *testing.T) { vulnsReadsTheOSVDirectoryFromTheEnvironment(t, root) })`, then:

```go
func vulnsReadsTheOSVDirectoryFromTheEnvironment(t *testing.T, root string) {
	envDir := advisoryDir(t, map[string]string{
		"a.json": osvDoc("T-ENV", "Go", "github.com/spf13/cobra", everyVersion, cobraSymbols),
	})
	t.Setenv("GRAPHLUME_OSV_DIR", envDir)

	type doc struct {
		Checked  *bool  `json:"checked"`
		From     string `json:"advisories_from"`
		Findings []struct {
			Advisory string `json:"advisory"`
		} `json:"findings"`
	}
	read := func(args ...string) doc {
		t.Helper()
		out, err := run(t, root, append([]string{"--json", "vulns"}, args...)...)
		if err != nil {
			t.Fatalf("vulns %v: %v\n%s", args, err, out)
		}
		var d doc
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		return d
	}

	d := read()
	if d.Checked != nil || d.From != "GRAPHLUME_OSV_DIR" || len(d.Findings) != 1 || d.Findings[0].Advisory != "T-ENV" {
		t.Errorf("with only GRAPHLUME_OSV_DIR set: %+v; want the T-ENV finding read from the variable", d)
	}

	// --advisories wins outright: the variable is not read at all.
	flagDir := advisoryDir(t, map[string]string{
		"b.json": osvDoc("T-FLAG", "npm", "lodash", everyVersion+`, {"fixed": "4.17.20"}`, ""),
	})
	if d := read("--advisories", flagDir); d.From != "--advisories" || len(d.Findings) != 0 {
		t.Errorf("with --advisories: %+v; want nothing from the variable", d)
	}

	// The variable feeds a gate as the flag does.
	if code, out := vulnsExitCode(t, root, "--fail-on", "referenced"); code != 1 {
		t.Errorf("--fail-on with GRAPHLUME_OSV_DIR: exit %d, want 1\n%s", code, out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run 'TestSupplyChainCommands/vulns_reads_GRAPHLUME_OSV_DIR' ./internal/cli/`

Expected: FAIL with `with only GRAPHLUME_OSV_DIR set: {Checked:0x… From: Findings:[]}`. The variable is ignored and nothing is checked.

- [ ] **Step 3: Implement**

```go
// OSVDirEnv names a directory of OSV advisories, read when --advisories is
// not given. --advisories wins outright: when it is given the variable is not
// read, so a job's explicit choice is never merged with ambient state. No
// configuration file can set it: a repository must never choose the advisory
// data that clears it.
const OSVDirEnv = "GRAPHLUME_OSV_DIR"

// advisoryPaths returns the advisory paths and where they came from.
func advisoryPaths(flag []string) (paths []string, from string) {
	if len(flag) > 0 {
		return flag, "--advisories"
	}
	if v := strings.TrimSpace(os.Getenv(OSVDirEnv)); v != "" {
		return []string{v}, OSVDirEnv
	}
	return nil, ""
}
```

Add `AdvisoriesFrom string `json:"advisories_from"`` to `vulnsReport`. In RunE, right after `defer s.close()`, add `paths, from := advisoryPaths(advisories)`.

Then make these edits in RunE:

- Replace `len(advisories) == 0` with `len(paths) == 0`.
- Replace `supplychain.LoadAdvisories(advisories)` with `supplychain.LoadAdvisories(paths)`.
- Replace `vulnsReport{IndexRevision: s.runID, Report: rep}` with `vulnsReport{IndexRevision: s.runID, AdvisoriesFrom: from, Report: rep}`.
- Call `printVulns(out, rep, showAll, limit, from)`.

In `printVulns`, add a `from string` parameter. After the header line, add:

```go
	if from == OSVDirEnv {
		fmt.Fprintf(out, "Advisories from %s=%s\n\n", OSVDirEnv, os.Getenv(OSVDirEnv))
	}
```

In the no-advisories `--fail-on` message, replace "none were given" with "none were given (--advisories or GRAPHLUME_OSV_DIR)". In `advisorySources()`, append:

```go
		"a directory of OSV records or <ecosystem>/all.zip dumps, named once in GRAPHLUME_OSV_DIR",
```

- [ ] **Step 4: Run it and see it pass**

Run: `T -run 'TestSupplyChainCommands' ./internal/cli/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/supplychain.go internal/cli/supplychain_test.go
git commit -m "vulns: read advisories from GRAPHLUME_OSV_DIR when --advisories is not given"
```

---

### Task 5: Read OSV .zip dumps in place, with zip-bomb and path guards

**Files:**
- Create: `internal/capability/supplychain/archive.go`, `internal/capability/supplychain/archive_test.go`
- Modify: `internal/capability/supplychain/osv.go` (AdvisorySet fields; LoadAdvisories named-file branch, walk filter, read loop)
- Modify: `internal/capability/supplychain/report.go:60-74` (AdvisoryStats), `:159-162` (copy counts)
- Modify: `internal/cli/supplychain.go:460-461` (header line)

- [ ] **Step 1: Write the failing tests**

`internal/capability/supplychain/archive_test.go`:

```go
package supplychain

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// writeZip writes an archive holding entries, in name order. testing.TB, so
// the Task 19 benchmark can build its archive with it.
func writeZip(t testing.TB, path string, entries map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	names := make([]string, 0, len(entries))
	for n := range entries {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate,
			Modified: time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, entries[n]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func idsOf(set AdvisorySet) string {
	var ids []string
	for _, a := range set.Advisories {
		ids = append(ids, a.ID)
	}
	return strings.Join(ids, " ")
}

// TestLoadAdvisoriesReadsOSVArchives: OSV publishes <ecosystem>/all.zip.
// Today a directory of archives is "no .json file", and an archive beside
// JSON files is skipped without a word.
func TestLoadAdvisoriesReadsOSVArchives(t *testing.T) {
	dump := t.TempDir()
	writeZip(t, filepath.Join(dump, "Go", "all.zip"), map[string]string{
		"GO-1.json": osv("GO-1", "Go", "example.com/a", "SEMVER", anyVersion, ""),
		"GO-2.json": osv("GO-2", "Go", "example.com/b", "SEMVER", anyVersion, ""),
	})
	writeZip(t, filepath.Join(dump, "npm", "all.zip"), map[string]string{
		"GHSA-1.json": osv("GHSA-1", "npm", "lodash", "SEMVER", anyVersion, ""),
	})
	set, err := LoadAdvisories([]string{dump})
	if err != nil {
		t.Fatalf("per-ecosystem all.zip layout: %v", err)
	}
	if got := idsOf(set); got != "GHSA-1 GO-1 GO-2" {
		t.Errorf("advisories = %q, want every record of both archives", got)
	}
	if set.Archives != 2 || set.ArchiveEntries != 3 {
		t.Errorf("archives %d, entries %d; want 2 and 3", set.Archives, set.ArchiveEntries)
	}

	mixed := writeAdvisories(t, map[string]string{"loose.json": osv("T-LOOSE", "Go", "example.com/c", "SEMVER", anyVersion, "")})
	writeZip(t, filepath.Join(mixed, "only.zip"), map[string]string{"GO-9.json": osv("GO-9", "Go", "example.com/d", "SEMVER", anyVersion, "")})
	if set, err := LoadAdvisories([]string{mixed}); err != nil || idsOf(set) != "GO-9 T-LOOSE" {
		t.Errorf("an archive beside JSON: %q, %v; want both read", idsOf(set), err)
	}

	if set, err := LoadAdvisories([]string{filepath.Join(dump, "Go", "all.zip")}); err != nil || idsOf(set) != "GO-1 GO-2" {
		t.Errorf("a named archive: %q, %v", idsOf(set), err)
	}
}

func TestAdvisoryArchiveGuards(t *testing.T) {
	dir := t.TempDir()
	good := osv("GO-OK", "Go", "example.com/a", "SEMVER", anyVersion, "")
	writeZip(t, filepath.Join(dir, "evil.zip"), map[string]string{
		"../escape.json": good, "/abs.json": good, `dir\win.json`: good, "c:/drive.json": good, "ok.json": good,
	})
	writeZip(t, filepath.Join(dir, "bomb.zip"), map[string]string{
		"big.json": `{"id": "BIG", "affected": []}` + strings.Repeat(" ", maxZipEntryBytes+1),
	})
	set, err := LoadAdvisories([]string{dir})
	if err != nil {
		t.Fatalf("LoadAdvisories: %v", err)
	}
	if idsOf(set) != "GO-OK" {
		t.Errorf("advisories = %q, want only ok.json", idsOf(set))
	}
	reasons := map[string]string{}
	for _, p := range set.Unreadable {
		reasons[filepath.Base(strings.SplitN(p.Path, "!", 2)[0])+"!"+strings.SplitN(p.Path, "!", 2)[1]] = p.Reason
	}
	for _, name := range []string{"evil.zip!../escape.json", "evil.zip!/abs.json", `evil.zip!dir\win.json`, "evil.zip!c:/drive.json"} {
		if !strings.Contains(reasons[name], "leaves the archive") {
			t.Errorf("%s: reason %q, want it refused by name", name, reasons[name])
		}
	}
	if !strings.Contains(reasons["bomb.zip!big.json"], "MB") {
		t.Errorf("bomb.zip!big.json: reason %q, want it refused by size, never truncated", reasons["bomb.zip!big.json"])
	}
	if _, err := LoadAdvisories([]string{filepath.Join(writeAdvisories(t, map[string]string{"x.zip": "not a zip"}), "x.zip")}); err == nil {
		t.Error("a named file that is not an archive was accepted")
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `T -run 'TestLoadAdvisoriesReadsOSVArchives|TestAdvisoryArchiveGuards' ./internal/capability/supplychain/`

Expected: FAIL to build with `undefined: maxZipEntryBytes`, `set.Archives` and `set.ArchiveEntries`. With those three references removed, the first test FAILS with `per-ecosystem all.zip layout: advisories: missing_db: … holds no .json file`, which is the reported defect.

- [ ] **Step 3: Implement**

`internal/capability/supplychain/archive.go`:

```go
package supplychain

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Bounds on one OSV archive. The largest per-ecosystem all.zip holds a few
// hundred thousand records of a few kilobytes each.
const (
	maxZipEntries    = 2_000_000
	maxZipEntryBytes = 16 << 20
	maxZipTotalBytes = 8 << 30
)

// readAdvisoryZip reads each .json entry of an OSV archive in place, one
// entry at a time, and never extracts anything to disk. An entry that cannot
// be used is recorded in problems, never dropped. An archive beyond the bounds
// stops with an error rather than a partial read presented as whole.
func readAdvisoryZip(r io.ReaderAt, size int64, name string,
	each func(origin string, records []osvRecord, kind docKind, mtime time.Time)) (entries int, problems []LoadProblem, err error) {
	zr, err := zip.NewReader(r, size)
	// ErrInsecurePath still returns a usable reader; names are checked below.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return 0, nil, fmt.Errorf("not a readable zip archive: %w", err)
	}
	if len(zr.File) > maxZipEntries {
		return 0, nil, fmt.Errorf("%d entries, more than the %d one archive may hold", len(zr.File), maxZipEntries)
	}
	var total int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		origin := name + "!" + f.Name
		if !safeEntryName(f.Name) {
			problems = append(problems, LoadProblem{Path: origin,
				Reason: "entry name leaves the archive (absolute, drive-qualified, backslashed or ..): refused"})
			continue
		}
		if !strings.EqualFold(path.Ext(f.Name), ".json") {
			continue
		}
		entries++
		if f.UncompressedSize64 > maxZipEntryBytes {
			problems = append(problems, LoadProblem{Path: origin,
				Reason: fmt.Sprintf("declares %d bytes, more than %d MB", f.UncompressedSize64, maxZipEntryBytes>>20)})
			continue
		}
		src, err := readZipEntry(f)
		if err != nil {
			problems = append(problems, LoadProblem{Path: origin, Reason: err.Error()})
			continue
		}
		total += int64(len(src))
		if total > maxZipTotalBytes {
			return entries, problems, fmt.Errorf("more than %d GB once decompressed: refused as a possible zip bomb", maxZipTotalBytes>>30)
		}
		records, kind, perr := parseAdvisoryJSON(src)
		if perr != nil {
			problems = append(problems, LoadProblem{Path: origin, Reason: perr.Error()})
			continue
		}
		each(origin, records, kind, f.Modified)
	}
	return entries, problems, nil
}

// readZipEntry decompresses one entry. The header's size is the archive's
// claim; the limited reader is the bound.
func readZipEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	src, err := io.ReadAll(io.LimitReader(rc, maxZipEntryBytes+1))
	if err != nil {
		return nil, err
	}
	if len(src) > maxZipEntryBytes {
		return nil, fmt.Errorf("larger than %d MB once decompressed", maxZipEntryBytes>>20)
	}
	return src, nil
}

// safeEntryName reports whether an entry name stays inside its archive.
// Nothing is extracted, so this is not what keeps the disk safe. An entry
// named to escape is a sign the archive is not what it claims to be.
func safeEntryName(name string) bool {
	if name == "" || strings.ContainsRune(name, '\\') || strings.HasPrefix(name, "/") {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func isArchive(name string) bool { return strings.EqualFold(filepath.Ext(name), ".zip") }

// loadArchive reads one archive into the set and credits it to src.
func (l *advisoryLoader) loadArchive(src *AdvisorySource, file string) error {
	f, err := os.Open(filepath.Clean(file))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	l.set.Archives++
	entries, problems, err := readAdvisoryZip(f, info.Size(), file, func(origin string, records []osvRecord, kind docKind, mtime time.Time) {
		if kind == docUnrecognised {
			l.set.NotOSV++
			return
		}
		l.take(src, origin, records, kind, mtime)
	})
	l.set.ArchiveEntries += entries
	l.set.Unreadable = append(l.set.Unreadable, problems...)
	return err
}
```

`os.Open(filepath.Clean(file))` passes gosec G304, whose rule does not flag a path that has been through `filepath.Clean`. No suppression is needed.

In `osv.go`, add `Archives int` and `ArchiveEntries int` to `AdvisorySet`, after `Files`, each with a comment.

In LoadAdvisories, at the top of `if !info.IsDir() {`:

```go
			if isArchive(p) {
				if err := l.loadArchive(&src, p); err != nil {
					return *set, missingDB(fmt.Errorf("%s: %w", p, err))
				}
				set.Sources = append(set.Sources, src)
				continue
			}
```

Change the walk filter to:

```go
			if !d.IsDir() && (strings.EqualFold(filepath.Ext(file), ".json") || isArchive(file)) {
```

Change the no-file message to `"%s holds no .json or .zip file"`. At the top of the `for _, file := range found` loop, add:

```go
			if isArchive(file) {
				if err := l.loadArchive(&src, file); err != nil {
					set.Unreadable = append(set.Unreadable, LoadProblem{Path: file, Reason: err.Error()})
				}
				continue
			}
```

In `report.go`, add to `AdvisoryStats`:

```go
	Archives       int `json:"archives_read"`
	ArchiveEntries int `json:"archive_entries_read"`
```

Then set `Archives: set.Archives, ArchiveEntries: set.ArchiveEntries` in `Analyze`'s literal.

In `printVulns`, change the header to:

```go
	fmt.Fprintf(out, "%d advisory record(s) from %d file(s) (%d archive(s), %d archive entr(ies)) checked against %d declared dependency(ies)\n\n",
		sum.Advisories, rep.Advisories.Files, rep.Advisories.Archives, rep.Advisories.ArchiveEntries, sum.Dependencies)
```

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/ && T -run TestSupplyChainCommands ./internal/cli/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/archive.go internal/capability/supplychain/archive_test.go \
  internal/capability/supplychain/osv.go internal/capability/supplychain/report.go internal/cli/supplychain.go
git commit -m "supplychain: read OSV all.zip dumps entry by entry with size, count and name guards"
```

---

### Task 6: Read pnpm-lock.yaml 6.x and 9.x for declared versions

**Files:**
- Modify: `internal/capability/supplychain/lock.go:34-73` (`npmLocked`), append the pnpm reader
- Modify: `internal/capability/supplychain/declared.go:90-121` (Resolver cache), `:375-376` (note)
- Modify: `internal/cli/supplychain.go:128-131` (`sbom` Long help)
- Create: `internal/capability/supplychain/lock_test.go`

- [ ] **Step 1: Write the failing test**

`internal/capability/supplychain/lock_test.go`:

```go
package supplychain

import (
	"os"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

// mapReader serves files from a map as a FileReader.
func mapReader(files map[string]string) FileReader {
	return func(rel string) ([]byte, error) {
		if s, ok := files[rel]; ok {
			return []byte(s), nil
		}
		return nil, os.ErrNotExist
	}
}

// TestPNPMLockPinsADeclaredRange: pnpmw/ declares lodash ^4.2.0 and its
// pnpm-lock.yaml pins 4.17.10. Today the dependency stays a range and every
// advisory against it is "could not compare".
func TestPNPMLockPinsADeclaredRange(t *testing.T) {
	r := NewResolver(mapReader(map[string]string{
		"pnpmw/package.json":   `{"name": "pnpmw", "dependencies": {"lodash": "^4.2.0"}}`,
		"pnpmw/pnpm-lock.yaml": "lockfileVersion: '6.0'\ndependencies:\n  lodash:\n    specifier: ^4.2.0\n    version: 4.17.10\n",
		"mono/package.json":    `{"name": "mono", "private": true}`,
		"mono/pnpm-workspace.yaml": "packages:\n  - 'apps/*'\n",
		"mono/apps/web/package.json": `{"name": "web", "dependencies": {"react": "^18.0.0"}}`,
		"mono/pnpm-lock.yaml": "lockfileVersion: '9.0'\nimporters:\n  .: {}\n  apps/web:\n    dependencies:\n      react:\n" +
			"        specifier: ^18.0.0\n        version: 18.2.0(loose-envify@1.4.0)\npackages:\n  react@18.2.0:\n    resolution: {integrity: x}\n",
		"old/package.json":   `{"name": "old", "dependencies": {"left-pad": "^1.0.0"}}`,
		"old/pnpm-lock.yaml": "lockfileVersion: 5.4\ndependencies:\n  left-pad: 1.3.0\n",
	}))
	cases := []struct {
		d       Declared
		state   VersionState
		version string
		source  string
	}{
		{Declared{Name: "lodash", Ecosystem: deps.EcosystemNPM, Version: "^4.2.0", Manifest: "pnpmw/package.json", Line: 1},
			StateLocked, "4.17.10", "pnpmw/pnpm-lock.yaml"},
		{Declared{Name: "react", Ecosystem: deps.EcosystemNPM, Version: "^18.0.0", Manifest: "mono/apps/web/package.json", Line: 1},
			StateLocked, "18.2.0", "mono/pnpm-lock.yaml"},
		{Declared{Name: "left-pad", Ecosystem: deps.EcosystemNPM, Version: "^1.0.0", Manifest: "old/package.json", Line: 1},
			StateRange, "", "old/package.json:1"},
	}
	for _, tc := range cases {
		c := r.Resolve(tc.d)
		if c.State != tc.state || c.Version != tc.version || c.VersionSource != tc.source {
			t.Errorf("%s: %s %q from %s, want %s %q from %s (%s)", tc.d.Name, c.State, c.Version, c.VersionSource,
				tc.state, tc.version, tc.source, c.Note)
		}
	}
	if c := r.Resolve(cases[2].d); !strings.Contains(c.Note, "pnpm-lock.yaml 6.x or 9.x") {
		t.Errorf("a 5.x lockfile: note %q does not say which pnpm layouts are read", c.Note)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestPNPMLockPinsADeclaredRange ./internal/capability/supplychain/`

Expected: FAIL with `lodash: range "" from pnpmw/package.json:1, want locked "4.17.10" from pnpmw/pnpm-lock.yaml`.

- [ ] **Step 3: Implement**

Append to `lock.go` (and add `"gopkg.in/yaml.v3"` to its imports):

```go
// ---------------------------------------------------------------- pnpm

// pnpmDep is one dependency of an importer.
type pnpmDep struct {
	Specifier string `yaml:"specifier"`
	Version   string `yaml:"version"`
}

// UnmarshalYAML accepts the mapping 6.x and 9.x write and the bare version
// 5.x writes, so an old lockfile decodes, and is then refused by its
// version rather than by a decode error.
func (d *pnpmDep) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		d.Version = n.Value
		return nil
	}
	type plain pnpmDep
	return n.Decode((*plain)(d))
}

type pnpmImporter struct {
	Dependencies         map[string]pnpmDep `yaml:"dependencies"`
	DevDependencies      map[string]pnpmDep `yaml:"devDependencies"`
	OptionalDependencies map[string]pnpmDep `yaml:"optionalDependencies"`
}

// pnpmLock is pnpm-lock.yaml as far as versions go.
type pnpmLock struct {
	LockfileVersion string                  `yaml:"lockfileVersion"`
	Importers       map[string]pnpmImporter `yaml:"importers"`
	pnpmImporter    `yaml:",inline"`
	Packages        map[string]struct{} `yaml:"packages"`
}

// pnpmLayoutRead reports whether a lockfileVersion is one this tool reads:
// 6.x and 9.x. 5.x spells versions differently and is not read; a
// dependency it would pin stays a range, which is true.
func pnpmLayoutRead(v string) bool {
	major, _, _ := strings.Cut(strings.TrimSpace(v), ".")
	return major == "6" || major == "9"
}

// parsePNPMLock decodes pnpm-lock.yaml; nil means not read.
func parsePNPMLock(src string) *pnpmLock {
	var lock pnpmLock
	if yaml.Unmarshal([]byte(src), &lock) != nil || !pnpmLayoutRead(lock.LockfileVersion) {
		return nil
	}
	return &lock
}

// pnpmVersion strips the peer suffix pnpm appends ("18.2.0(loose-envify@1.4.0)")
// and reports whether what is left is a release.
func pnpmVersion(v string) (string, bool) {
	v, _, _ = strings.Cut(strings.TrimSpace(v), "(")
	return v, concreteSemver.MatchString(v)
}

// importer returns the entry for the package.json at member, a path relative
// to the lockfile's directory ("" for the same directory).
func (l *pnpmLock) importer(member string) (pnpmImporter, bool) {
	if member == "" {
		member = "."
	}
	if imp, ok := l.Importers[member]; ok {
		return imp, true
	}
	// A lockfile written for one project, with no workspace, keeps that
	// project's dependencies at the top level.
	if member == "." && len(l.Importers) == 0 {
		return l.pnpmImporter, true
	}
	return pnpmImporter{}, false
}

// version is the release an importer resolved name to, or "".
func (imp pnpmImporter) version(name string) string {
	for _, m := range []map[string]pnpmDep{imp.Dependencies, imp.DevDependencies, imp.OptionalDependencies} {
		if d, ok := m[name]; ok {
			if v, ok := pnpmVersion(d.Version); ok {
				return v
			}
			return ""
		}
	}
	return ""
}

func (r *Resolver) pnpmLock(lockPath string) *pnpmLock {
	if lock, ok := r.pnpmLocks[lockPath]; ok {
		return lock
	}
	var lock *pnpmLock
	if src, ok := r.file(lockPath); ok {
		lock = parsePNPMLock(src)
	}
	r.pnpmLocks[lockPath] = lock
	return lock
}
```

In `npmLocked` (lock.go:34-73):

- Move the `member :=` line to the top of the `for _, dir := range dirs` body, so the npm branch and the new pnpm branch share it.
- After the yarn block (lock.go:65-70), inside the dir loop, add:

```go
		pnpmPath := joinRel(dir, "pnpm-lock.yaml")
		if lock := r.pnpmLock(pnpmPath); lock != nil {
			if imp, ok := lock.importer(member); ok {
				if v := imp.version(name); v != "" {
					return v, pnpmPath
				}
			}
		}
```

In `declared.go`:

- Add `pnpmLocks map[string]*pnpmLock` to `Resolver` and `pnpmLocks: map[string]*pnpmLock{}` to `NewResolver`.
- Replace the note at :375-376 with:

```go
	c.Note += "; no package-lock.json, npm-shrinkwrap.json, yarn.lock or pnpm-lock.yaml 6.x or 9.x entry pins it"
```

In the `sbom` Long help (supplychain.go:129-131), make the lockfile sentence read: "Lockfiles read for versions: package-lock.json, npm-shrinkwrap.json, yarn.lock, pnpm-lock.yaml (6.x and 9.x), Cargo.lock, poetry.lock, uv.lock, gradle.lockfile."

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/`. Expected: PASS. `TestSBOM*` is unchanged: the fixture has no pnpm lockfile.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/lock.go internal/capability/supplychain/lock_test.go \
  internal/capability/supplychain/declared.go internal/cli/supplychain.go
git commit -m "supplychain: read pnpm-lock.yaml 6.x and 9.x for the version of a declared range"
```

---

### Task 7: Lockfile closure readers (go.sum, npm v1/v3, Yarn, pnpm, Poetry, uv, Cargo, Gradle)

**Files:**
- Create: `internal/capability/supplychain/closure.go`, `internal/capability/supplychain/closure_test.go`

- [ ] **Step 1: Write the failing test**

`internal/capability/supplychain/closure_test.go`:

```go
package supplychain

import (
	"sort"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

var closureProject = map[string]string{
	"go.mod": "module example.com/app\n\ngo 1.22\n\nrequire example.com/vulnlib v1.2.0\n",
	"go.sum": "example.com/vulnlib v1.2.0 h1:A=\nexample.com/vulnlib v1.2.0/go.mod h1:B=\n" +
		"example.com/transitive v0.1.0 h1:C=\nexample.com/transitive v0.1.0/go.mod h1:D=\n" +
		"example.com/modonly v1.0.0/go.mod h1:E=\n" +
		"example.com/twice v1.0.0 h1:F=\nexample.com/twice v1.1.0 h1:G=\n",
	"web/package.json": `{"name": "web", "dependencies": {"lodash": "^4.0.0"}}`,
	"web/package-lock.json": `{"lockfileVersion": 3, "packages": {"": {"name": "web"},
		"node_modules/lodash": {"version": "4.17.20"}, "node_modules/qs": {"version": "6.5.2"},
		"node_modules/a/node_modules/qs": {"version": "6.11.0"}, "node_modules/local": {"link": true}}}`,
	"old/package.json":      `{"name": "old", "dependencies": {"express": "^4.0.0"}}`,
	"old/package-lock.json": `{"lockfileVersion": 1, "dependencies": {"express": {"version": "4.17.1", "dependencies": {"qs": {"version": "6.7.0"}}}}}`,
	"y/package.json":        `{"name": "y", "dependencies": {"minimist": "^1.2.0"}}`,
	"y/yarn.lock":           "minimist@^1.2.0:\n  version \"1.2.5\"\n\n\"y@workspace:.\":\n  version: 0.0.0-use.local\n",
	"p/package.json":        `{"name": "p", "dependencies": {"lodash": "^4.0.0"}}`,
	"p/pnpm-lock.yaml": "lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n      lodash:\n        specifier: ^4\n        version: 4.17.10\n" +
		"packages:\n  lodash@4.17.10:\n    resolution: {integrity: x}\n  '@scope/peer@1.0.0':\n    resolution: {integrity: y}\n",
	"py/pyproject.toml": "[project]\nname = \"svc\"\ndependencies = [\"requests>=2\"]\n",
	"py/uv.lock": "version = 1\n\n[[package]]\nname = \"svc\"\nversion = \"0.1.0\"\nsource = { editable = \".\" }\n\n" +
		"[[package]]\nname = \"urllib3\"\nversion = \"1.26.5\"\nsource = { registry = \"https://pypi.org/simple\" }\n",
	"po/pyproject.toml": "[project]\nname = \"po\"\ndependencies = [\"idna>=3\"]\n",
	"po/poetry.lock": "[[package]]\nname = \"idna\"\nversion = \"3.4\"\n\n[package.dependencies]\nversion = \">=1\"\n\n" +
		"[[package]]\nname = \"mylib\"\nversion = \"0.1.0\"\n\n[package.source]\ntype = \"git\"\nurl = \"https://example.invalid/mylib.git\"\n",
}

func closureComponents(t *testing.T) ([]Component, *Resolver) {
	t.Helper()
	r := NewResolver(mapReader(closureProject))
	d := func(eco deps.Ecosystem, name, version, manifest string) Declared {
		return Declared{Name: name, Ecosystem: eco, Version: version, Manifest: manifest, Line: 1}
	}
	return r.ResolveAll([]Declared{
		d(deps.EcosystemGo, "example.com/vulnlib", "v1.2.0", "go.mod"),
		d(deps.EcosystemNPM, "lodash", "^4.0.0", "web/package.json"),
		d(deps.EcosystemNPM, "express", "^4.0.0", "old/package.json"),
		d(deps.EcosystemNPM, "minimist", "^1.2.0", "y/package.json"),
		d(deps.EcosystemNPM, "lodash", "^4.0.0", "p/package.json"),
		d(deps.EcosystemPyPI, "requests", ">=2", "py/pyproject.toml"),
		d(deps.EcosystemPyPI, "idna", ">=3", "po/pyproject.toml"),
	}), r
}

// TestClosureReadsEveryLockfile: the lockfile closure is what a real scan
// examines. Today nothing reads it.
func TestClosureReadsEveryLockfile(t *testing.T) {
	components, r := closureComponents(t)
	locked, read, unread := r.Closure(components)
	var got []string
	for _, l := range locked {
		v := l.Version
		if v == "" {
			v = "?"
		}
		got = append(got, strings.Join([]string{string(l.Ecosystem), l.Name, v, l.Lockfile}, " "))
	}
	want := []string{
		"go example.com/transitive v0.1.0 go.sum",
		"go example.com/twice ? go.sum",
		"go example.com/vulnlib v1.2.0 go.sum",
		"npm @scope/peer 1.0.0 p/pnpm-lock.yaml",
		"npm express 4.17.1 old/package-lock.json",
		"npm lodash 4.17.10 p/pnpm-lock.yaml",
		"npm lodash 4.17.20 web/package-lock.json",
		"npm minimist 1.2.5 y/yarn.lock",
		"npm qs 6.11.0 web/package-lock.json",
		"npm qs 6.5.2 web/package-lock.json",
		"npm qs 6.7.0 old/package-lock.json",
		"pypi idna 3.4 po/poetry.lock",
		"pypi urllib3 1.26.5 py/uv.lock",
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("closure:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, l := range locked {
		if l.Name == "example.com/twice" && !strings.Contains(l.Note, "v1.0.0, v1.1.0") {
			t.Errorf("a module with two content hashes: note %q must name both versions", l.Note)
		}
	}
	if len(read) != 7 || len(unread) != 0 {
		t.Errorf("lockfiles read %v, unread %v; want 7 and none", read, unread)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestClosureReadsEveryLockfile ./internal/capability/supplychain/`

Expected: FAIL to build with `r.Closure undefined (type *Resolver has no field or method Closure)`. That is the gap: no lockfile closure is read anywhere.

- [ ] **Step 3: Implement**

`internal/capability/supplychain/closure.go`:

```go
package supplychain

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

// The lockfile closure: every package a lockfile records as installed, not
// only the ones a manifest declares. Most vulnerable packages are reached this
// way. A package found only here is reported as transitive: first-party code
// does not import it, so whether the dependencies that do call its vulnerable
// code is not visible to this index.

// Locked is one package a lockfile records.
type Locked struct {
	Ecosystem deps.Ecosystem
	Name      string
	// Version is the one version recorded, or "" when the lockfile records
	// several and which one is built is not decidable here (Note says why).
	Version  string
	Lockfile string
	Note     string
}

// closureLockfiles are the lockfiles read for the closure, per ecosystem.
var closureLockfiles = map[deps.Ecosystem][]string{
	deps.EcosystemGo:     {"go.sum"},
	deps.EcosystemNPM:    {"package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml"},
	deps.EcosystemPyPI:   {"poetry.lock", "uv.lock"},
	deps.EcosystemCargo:  {"Cargo.lock"},
	deps.EcosystemGradle: {"gradle.lockfile"},
}

// maxLockDepth bounds the nesting of an npm lockfileVersion 1 tree.
const maxLockDepth = 256

// LockfileStats is the account of the lockfiles the closure came from.
type LockfileStats struct {
	Read   []string      `json:"read"`
	Unread []LoadProblem `json:"unread"`
}

// Closure reads the lockfiles beside the manifests of components, and above
// them for the ecosystems whose workspaces lock at the root (all but Go: a
// go.sum belongs to the go.mod beside it). It returns every package they
// record, sorted, with the lockfiles read and those found but not readable.
func (r *Resolver) Closure(components []Component) (locked []Locked, read []string, unread []LoadProblem) {
	type lockRef struct {
		eco  deps.Ecosystem
		path string
	}
	seen := map[string]bool{}
	var todo []lockRef
	for _, c := range components {
		if c.Manifest == "" || c.Transitive {
			continue
		}
		dirs := ancestors(c.Manifest)
		if c.Ecosystem == deps.EcosystemGo {
			dirs = dirs[:1]
		}
		for _, dir := range dirs {
			for _, name := range closureLockfiles[c.Ecosystem] {
				p := joinRel(dir, name)
				if seen[p] {
					continue
				}
				seen[p] = true
				if _, ok := r.file(p); ok {
					todo = append(todo, lockRef{c.Ecosystem, p})
				}
			}
		}
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].path < todo[j].path })

	for _, ref := range todo {
		src, _ := r.file(ref.path)
		var got []Locked
		ok := true
		switch path.Base(ref.path) {
		case "go.sum":
			got = parseGoSum(src)
		case "package-lock.json", "npm-shrinkwrap.json":
			got, ok = npmLockClosure(src)
		case "yarn.lock":
			got = yarnLockClosure(src)
		case "pnpm-lock.yaml":
			got, ok = pnpmLockClosure(src)
		case "poetry.lock", "uv.lock", "Cargo.lock":
			got = tomlLockClosure(src, ref.eco)
		case "gradle.lockfile":
			got = gradleLockClosure(src)
		}
		if !ok {
			unread = append(unread, LoadProblem{Path: ref.path, Reason: "not a lockfile layout this tool reads"})
			continue
		}
		read = append(read, ref.path)
		for i := range got {
			got[i].Ecosystem, got[i].Lockfile = ref.eco, ref.path
		}
		locked = append(locked, got...)
	}

	sort.Slice(locked, func(i, j int) bool {
		a, b := locked[i], locked[j]
		if a.Ecosystem != b.Ecosystem {
			return a.Ecosystem < b.Ecosystem
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.Lockfile < b.Lockfile
	})
	out := locked[:0]
	for i, l := range locked {
		if i > 0 && l.Ecosystem == locked[i-1].Ecosystem && l.Name == locked[i-1].Name &&
			l.Version == locked[i-1].Version && l.Lockfile == locked[i-1].Lockfile {
			continue
		}
		out = append(out, l)
	}
	return out, read, unread
}

// parseGoSum reads go.sum. "module version h1:hash" records a module's
// content; "module version/go.mod h1:hash" records only its go.mod, read
// during version selection. A content line means the module's code was
// downloaded for the build, so only content lines count. A module with
// content at several versions comes back once with no version: which one
// minimal version selection picked needs the module graph, and `go list -m
// all` would need the module cache and a subprocess.
func parseGoSum(src string) []Locked {
	versions := map[string][]string{}
	for _, line := range strings.Split(src, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || !strings.HasPrefix(f[2], "h1:") || strings.HasSuffix(f[1], "/go.mod") {
			continue
		}
		if !containsString(versions[f[0]], f[1]) {
			versions[f[0]] = append(versions[f[0]], f[1])
		}
	}
	out := make([]Locked, 0, len(versions))
	for mod, vs := range versions {
		if len(vs) == 1 {
			out = append(out, Locked{Name: mod, Version: vs[0]})
			continue
		}
		sort.Strings(vs)
		out = append(out, Locked{Name: mod, Note: fmt.Sprintf("go.sum records content for %d versions (%s); "+
			"which one the build selects is not decidable from go.sum alone", len(vs), strings.Join(vs, ", "))})
	}
	return out
}

type npmV1Dep struct {
	Version      string              `json:"version"`
	Dependencies map[string]npmV1Dep `json:"dependencies"`
}

// npmLockClosure reads every installed package of a package-lock.json or
// npm-shrinkwrap.json: the "packages" map of lockfileVersion 2 and 3, or
// the nested "dependencies" tree of version 1.
func npmLockClosure(src string) ([]Locked, bool) {
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
			Link    bool   `json:"link"`
			Name    string `json:"name"`
		} `json:"packages"`
		Dependencies map[string]npmV1Dep `json:"dependencies"`
	}
	if json.Unmarshal([]byte(src), &lock) != nil {
		return nil, false
	}
	var out []Locked
	if len(lock.Packages) > 0 {
		for key, p := range lock.Packages {
			i := strings.LastIndex(key, "node_modules/")
			if i < 0 || p.Link || !concreteSemver.MatchString(p.Version) {
				continue
			}
			name := key[i+len("node_modules/"):]
			if p.Name != "" {
				name = p.Name // an alias installs one package under another's name
			}
			out = append(out, Locked{Name: name, Version: p.Version})
		}
		return out, true
	}
	var walk func(m map[string]npmV1Dep, depth int)
	walk = func(m map[string]npmV1Dep, depth int) {
		if depth > maxLockDepth {
			return
		}
		for name, d := range m {
			if concreteSemver.MatchString(d.Version) {
				out = append(out, Locked{Name: name, Version: d.Version})
			}
			walk(d.Dependencies, depth+1)
		}
	}
	walk(lock.Dependencies, 0)
	return out, true
}

// yarnLockClosure reads every resolved package of a yarn.lock, leaving out
// the project's own workspace entries and local sources.
func yarnLockClosure(src string) []Locked {
	var out []Locked
	for spec, v := range parseYarnLock(src) {
		at := strings.Index(spec[min(1, len(spec)):], "@")
		if at < 0 {
			continue
		}
		name, rng := spec[:at+1], spec[at+2:]
		if hasAnyPrefix(rng, []string{"workspace:", "link:", "file:", "portal:"}) ||
			v == "0.0.0-use.local" || !concreteSemver.MatchString(v) {
			continue
		}
		out = append(out, Locked{Name: name, Version: v})
	}
	return out
}

// pnpmLockClosure reads the packages section of a pnpm-lock.yaml 6.x or 9.x.
func pnpmLockClosure(src string) ([]Locked, bool) {
	lock := parsePNPMLock(src)
	if lock == nil {
		return nil, false
	}
	var out []Locked
	for key := range lock.Packages {
		if name, version, ok := pnpmPackageKey(key); ok {
			out = append(out, Locked{Name: name, Version: version})
		}
	}
	return out, true
}

// pnpmPackageKey splits a packages key: "/lodash@4.17.21" (6.x),
// "lodash@4.17.21" (9.x), "/@scope/pkg@1.0.0(peer@2.0.0)".
func pnpmPackageKey(key string) (name, version string, ok bool) {
	key, _, _ = strings.Cut(strings.TrimPrefix(key, "/"), "(")
	at := strings.LastIndex(key, "@")
	if at <= 0 {
		return "", "", false
	}
	name, version = key[:at], key[at+1:]
	if !concreteSemver.MatchString(version) {
		return "", "", false
	}
	return name, version, true
}

// tomlLockPackage is one [[package]] of Cargo.lock, poetry.lock or uv.lock.
type tomlLockPackage struct{ name, version, source string }

// parseTOMLLockPackages reads [[package]] tables with their source: Cargo's
// `source = "registry+..."`, uv's `source = { registry = "..." }` and
// poetry's [package.source] `type`. Keys inside other sub-tables
// ([package.dependencies], [package.metadata]) are not the package's own,
// whatever they are called.
func parseTOMLLockPackages(src string) []tomlLockPackage {
	var out []tomlLockPackage
	var cur *tomlLockPackage
	sub := ""
	flush := func() {
		if cur != nil && cur.name != "" && cur.version != "" {
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			switch {
			case line == "[[package]]":
				flush()
				cur, sub = &tomlLockPackage{}, ""
			case strings.HasPrefix(line, "[package.") || strings.HasPrefix(line, "[[package."):
				sub = strings.Trim(line, "[]")
			default:
				flush()
				sub = ""
			}
			continue
		}
		if cur == nil {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch {
		case sub == "package.source" && key == "type":
			cur.source = strings.Trim(value, `"'`)
		case sub != "":
		case key == "name":
			cur.name = strings.Trim(value, `"'`)
		case key == "version":
			cur.version = strings.Trim(value, `"'`)
		case key == "source":
			cur.source = value
		}
	}
	flush()
	return out
}

// fromRegistry reports whether a lock entry came from a package index: the
// only source an advisory's version ranges are about. A path, Git, URL or
// editable source, and the project itself, are not.
func (p tomlLockPackage) fromRegistry(eco deps.Ecosystem) bool {
	s := strings.Trim(p.source, `"'`)
	if eco == deps.EcosystemCargo {
		return strings.HasPrefix(s, "registry+") || strings.HasPrefix(s, "sparse+")
	}
	return s == "" || s == "legacy" || strings.Contains(s, "registry")
}

func tomlLockClosure(src string, eco deps.Ecosystem) []Locked {
	var out []Locked
	for _, p := range parseTOMLLockPackages(src) {
		if p.fromRegistry(eco) {
			out = append(out, Locked{Name: p.name, Version: p.version})
		}
	}
	return out
}

func gradleLockClosure(src string) []Locked {
	var out []Locked
	for coord, versions := range parseGradleLock(src) {
		for _, v := range versions {
			out = append(out, Locked{Name: coord, Version: v})
		}
	}
	return out
}
```

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/closure.go internal/capability/supplychain/closure_test.go
git commit -m "supplychain: read the lockfile closure from go.sum, npm, Yarn, pnpm, Poetry, uv, Cargo and Gradle"
```

---

### Task 8: Transitive dependencies are examined and reported as their own state

**Files:**
- Modify: `internal/capability/supplychain/declared.go:56-82` (Component), `closure.go` (append `TransitiveComponents`)
- Modify: `internal/capability/supplychain/reach.go:16-44` (state, rank), `:524-553` (`reach`, `reachSites`)
- Modify: `internal/capability/supplychain/report.go:41-58` (Summary), `:92-120` (coverage, Report), `:122-138` (caveat), `:143-150` (Options), `:154-310` (Analyze), `:477-578` (coverage)
- Modify: `internal/capability/supplychain/doc.go:28-30`, `lock.go:9-17` (comments)
- Modify: `internal/capability/supplychain/reach_test.go:380` (constant renamed)
- Modify: `internal/cli/supplychain.go` (RunE closure, `printFinding`, `reachLabel`, `printVulns`), `internal/cli/supplychain_test.go` (fixture go.sum and qs, the new subtest, text expectations at :427, :433)

- [ ] **Step 1: Write the failing test**

In `supplyFixture`:
- Add `"go.sum": "example.com/transitive v0.1.0 h1:AAAA=\nexample.com/transitive v0.1.0/go.mod h1:BBBB=\n",`.
- Add `"node_modules/qs": {"version": "6.5.2"}` to `web/package-lock.json`'s `packages`.

Add `t.Run("vulns checks the lockfile closure", func(t *testing.T) { vulnsChecksTheLockfileClosure(t, root) })`, then:

```go
// vulnsChecksTheLockfileClosure: example.com/transitive is only in go.sum and
// qs only in package-lock.json. Today neither is examined.
func vulnsChecksTheLockfileClosure(t *testing.T, root string) {
	dir := advisoryDir(t, map[string]string{
		"go.json":  osvDoc("T-TRANSITIVE-GO", "Go", "example.com/transitive", everyVersion, ""),
		"npm.json": osvDoc("T-TRANSITIVE-NPM", "npm", "qs", everyVersion+`, {"fixed": "6.5.3"}`, ""),
	})
	out, err := run(t, root, "--json", "vulns", "--advisories", dir)
	if err != nil {
		t.Fatalf("vulns: %v\n%s", err, out)
	}
	var doc struct {
		Findings []struct {
			Advisory string `json:"advisory"`
			Status   string `json:"status"`
			Package  struct {
				Version    string `json:"version"`
				Manifest   string `json:"manifest"`
				Transitive bool   `json:"transitive"`
			} `json:"package"`
			Reachability struct {
				State string `json:"state"`
			} `json:"reachability"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	want := map[string]string{
		"T-TRANSITIVE-GO":  "affected v0.1.0 go.sum transitive",
		"T-TRANSITIVE-NPM": "affected 6.5.2 web/package-lock.json transitive",
	}
	for _, f := range doc.Findings {
		got := strings.Join([]string{f.Status, f.Package.Version, f.Package.Manifest, f.Reachability.State}, " ")
		if w, ok := want[f.Advisory]; ok {
			if got != w || !f.Package.Transitive {
				t.Errorf("%s: %s (transitive %v), want %s", f.Advisory, got, f.Package.Transitive, w)
			}
			delete(want, f.Advisory)
		}
	}
	for id := range want {
		t.Errorf("%s: no finding; a lockfile-only package was not examined", id)
	}
	// Use that cannot be checked does not pass the imported gate.
	if code, out := vulnsExitCode(t, root, "--advisories", dir, "--fail-on", "imported"); code != 1 {
		t.Errorf("--fail-on imported: exit %d, want 1\n%s", code, out)
	}
	if code, out := vulnsExitCode(t, root, "--advisories", dir, "--fail-on", "referenced"); code != 0 {
		t.Errorf("--fail-on referenced: exit %d, want 0\n%s", code, out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run 'TestSupplyChainCommands/vulns_checks_the_lockfile_closure' ./internal/cli/`

Expected: FAIL with `T-TRANSITIVE-GO: no finding; a lockfile-only package was not examined`, the same for npm, and `--fail-on imported: exit 0, want 1`.

- [ ] **Step 3: Implement**

`declared.go`, in `Component`, after `Indirect`:

```go
	// Transitive marks a package no manifest declares that a lockfile
	// records; Manifest is then that lockfile and Line is 0.
	Transitive bool `json:"transitive,omitempty"`
```

Append to `closure.go`:

```go
// TransitiveComponents turns the closure into components for what no
// manifest declares: a package recorded at a version that no declared
// component of the same name already stands for. A Go module declared in
// go.mod at any version is skipped: go.mod states the selected version.
func TransitiveComponents(declared []Component, locked []Locked) []Component {
	have := map[string]bool{}
	for _, c := range declared {
		k := packageKey(c.Ecosystem, c.Name)
		have[k+"\x00"+c.Version] = true
		if c.Ecosystem == deps.EcosystemGo {
			have[k+"\x00*"] = true
		}
	}
	var out []Component
	for _, l := range locked {
		k := packageKey(l.Ecosystem, l.Name)
		if have[k+"\x00"+l.Version] || have[k+"\x00*"] {
			continue
		}
		have[k+"\x00"+l.Version] = true
		c := Component{
			Ecosystem: l.Ecosystem, Name: l.Name, Scope: "transitive", Transitive: true,
			Manifest: l.Lockfile, VersionSource: l.Lockfile,
		}
		if l.Version != "" {
			c.State, c.Version = StateLocked, l.Version
			c.Note = "recorded in " + l.Lockfile + "; no manifest declares it"
		} else {
			c.State, c.Note = StateUnresolved, l.Note
		}
		c.PURL = PURL(c.Ecosystem, c.Name, c.Version)
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool { return componentLess(out[i], out[j]) })
	return out
}

// lockfileReadFor reports whether a closure lockfile of eco was read.
func lockfileReadFor(eco deps.Ecosystem, read []string) bool {
	for _, p := range read {
		if containsString(closureLockfiles[eco], path.Base(p)) {
			return true
		}
	}
	return false
}
```

`reach.go`, add to the state constants:

```go
	// ReachTransitive: no manifest declares the package and no indexed file
	// imports it; a lockfile records it. It is reached, if at all, through
	// other dependencies' code, which this index does not hold. Use cannot
	// be determined here, so it ranks with an import that could not be
	// checked.
	ReachTransitive ReachState = "transitive"
```

Change rank's case to `case ReachImported, ReachUnknown, ReachTransitive:`. In `reachSites`, add as the first case of the `len(sites) == 0` switch:

```go
		case c.Transitive:
			out.State = ReachTransitive
			out.Detail = fmt.Sprintf("recorded only in %s: no manifest declares it and no indexed file imports it. "+
				"It is reached through other dependencies' code, which is not indexed, so whether the vulnerable "+
				"code runs is not visible here", c.Manifest)
```

Replace `reach` (reach.go:525-527) with:

```go
func (r *reacher) reach(c Component, scope SymbolScope) (Reachability, error) {
	out, err := r.reachSites(c, scope, r.imports.sitesFor(c))
	if err == nil && c.Transitive && out.State != ReachTransitive {
		out.Detail = fmt.Sprintf("no manifest declares it (%s records it), yet indexed code imports it directly: %s",
			c.Manifest, out.Detail)
	}
	return out, err
}
```

`report.go`:

- In `Summary`, change the comment on `AdvisoriesNamingNothing`: it counts advisories naming no dependency this report examined (declared or lockfile-recorded). The JSON key stays `advisories_naming_no_declared_dependency`, because the Studio deps screen parses it.
- Add to `Summary`:

```go
	// TransitiveDependencies counts packages only a lockfile records.
	TransitiveDependencies int `json:"transitive_dependencies"`
	// Transitive counts findings in the transitive state.
	Transitive int `json:"transitive"`
```

- Add `Transitive int `json:"transitive"`` to `EcosystemCoverage`, after `Concrete`.
- Add `Lockfiles LockfileStats `json:"lockfiles"`` to `Report`.
- Add `Lockfiles LockfileStats` to `Options` (the closure's account, from the caller).
- Replace `DeclaredOnlyCaveat` with:

```go
	// LockfileCaveat is the largest thing this report does not cover.
	LockfileCaveat = "Declared dependencies, and the packages the lockfiles beside them record, were checked. " +
		"A package only a lockfile records is \"transitive\": first-party code does not import it, and whether " +
		"the dependencies that do call its vulnerable code is not visible here. An ecosystem with no lockfile " +
		"has only its declared dependencies checked; the coverage section names it."
```

In `Analyze`:

- Use `Caveats: []string{LockfileCaveat, FirstPartyCaveat, NoVerdictCaveat}` and `Lockfiles: opt.Lockfiles`, with a nil `Unread` normalised to `[]LoadProblem{}`.
- Replace `rep.Summary.Dependencies = len(components)` with:

```go
	for _, c := range components {
		if c.Transitive {
			rep.Summary.TransitiveDependencies++
		} else {
			rep.Summary.Dependencies++
		}
	}
```

- In the summary switch, add `case ReachTransitive: rep.Summary.Transitive++`.
- Pass `opt.Lockfiles` as a new last argument to `coverage`.

In `coverage`, add the parameter `lock LockfileStats`, and replace the components loop with:

```go
	for _, c := range components {
		ec := entry(c.Ecosystem)
		if c.Transitive {
			ec.Transitive++
			continue
		}
		ec.Dependencies++
		if c.State.Concrete() {
			ec.Concrete++
		}
	}
```

After the per-ecosystem `switch eco {…}` block, before `out = append(out, *ec)`, add:

```go
		if ec.Dependencies > 0 && !lockfileReadFor(eco, lock.Read) {
			if names := closureLockfiles[eco]; len(names) > 0 {
				ec.Notes = append(ec.Notes, fmt.Sprintf("no lockfile was read for these manifests (looked for %s): "+
					"transitive dependencies of %s were not examined", strings.Join(names, ", "), eco))
			} else {
				ec.Notes = append(ec.Notes, fmt.Sprintf("%s records no lockfile: its transitive dependencies were not examined", eco))
			}
		}
```

Then:
- In `reach_test.go:380`, replace `DeclaredOnlyCaveat` with `LockfileCaveat`.
- In `doc.go:28-30`, replace "and that only DECLARED dependencies were examined, never a lockfile's transitive closure" with "and which lockfiles the transitive closure was read from; a package only a lockfile records is reported as transitive".
- In `lock.go:9-17`, replace the header comment with: "Lockfiles are read twice: for the version of a dependency the manifest declares as a range (the readers below), and for the transitive closure (closure.go). Each reader returns "" when it cannot name exactly one version: two versions of one crate, a Git commit where a version should be, a missing entry all leave the dependency a range, which is true."

In `internal/cli/supplychain.go`, RunE: keep the resolver from `declaredComponents` (`components, resolver, err :=`). Before `Analyze`, add:

```go
			locked, lockRead, lockUnread := resolver.Closure(components)
			examined := append(append([]supplychain.Component{}, components...),
				supplychain.TransitiveComponents(components, locked)...)
```

Pass `examined` to `Analyze`, and add `Lockfiles: supplychain.LockfileStats{Read: lockRead, Unread: lockUnread}` to its Options.

In `reachLabel`, add `case supplychain.ReachTransitive: return "TRANSITIVE: USE THROUGH DEPENDENCIES NOT VISIBLE"`.

In `printFinding`, after the `where` assignment:

```go
	if f.Package.Transitive {
		where = "TRANSITIVE, recorded in " + f.Package.Manifest
	}
```

In `printVulns`:

- Header: `"... checked against %d declared dependency(ies) and %d recorded only in lockfiles\n\n"` with `sum.TransitiveDependencies`.
- Naming-nothing line: `"%d of %d advisory record(s) name no dependency this report examined (declared, or recorded by a lockfile it read).\n"`.
- After the coverage loop:

```go
	if len(rep.Lockfiles.Read) > 0 {
		fmt.Fprintf(out, "  lockfiles read for the transitive closure: %s\n", strings.Join(rep.Lockfiles.Read, ", "))
	}
	for _, p := range rep.Lockfiles.Unread {
		fmt.Fprintf(out, "  lockfile NOT read, so its transitive packages were not examined: %s (%s)\n", p.Path, p.Reason)
	}
```

In `supplychain_test.go:427` and `:433`, the two expected strings follow the changed output:
- `"name no DECLARED dependency"` becomes `"name no dependency this report examined"`;
- `"Only DECLARED dependencies were checked"` becomes `"the packages the lockfiles beside them record, were checked"`.

The output says something new, and the assertions keep their strength.

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/ && T -run 'TestSupplyChainCommands' ./internal/cli/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/ internal/cli/supplychain.go internal/cli/supplychain_test.go
git commit -m "vulns: examine the lockfile closure and report lockfile-only packages as transitive"
```

---

### Task 9: Fuzz targets for every new parser

**Files:**
- Create: `internal/capability/supplychain/lock_fuzz_test.go`

- [ ] **Step 1: Write the fuzz targets**

```go
package supplychain

import (
	"archive/zip"
	"bytes"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

// checkLocked is the property every closure reader keeps on any input: a
// name always, a version or a note, a version that is a release where the
// format pins releases, and the same answer twice.
func checkLocked(t *testing.T, got, again []Locked, semverOnly bool) {
	t.Helper()
	less := func(l []Locked) func(i, j int) bool {
		return func(i, j int) bool { return l[i].Name+"\x00"+l[i].Version < l[j].Name+"\x00"+l[j].Version }
	}
	sort.Slice(got, less(got))
	sort.Slice(again, less(again))
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("not deterministic:\n%v\n%v", got, again)
	}
	for _, l := range got {
		if l.Name == "" || (l.Version == "") == (l.Note == "") {
			t.Fatalf("malformed %+v", l)
		}
		if semverOnly && !concreteSemver.MatchString(l.Version) {
			t.Fatalf("version %q is not a release", l.Version)
		}
	}
}

func FuzzParseGoSum(f *testing.F) {
	f.Add(closureProject["go.sum"])
	f.Add("a v1 h1:x\na v2 h1:y\nb v1/go.mod h1:z\n\n  \t\n")
	f.Fuzz(func(t *testing.T, src string) { checkLocked(t, parseGoSum(src), parseGoSum(src), false) })
}

func FuzzNPMLockClosure(f *testing.F) {
	f.Add(closureProject["web/package-lock.json"])
	f.Add(closureProject["old/package-lock.json"])
	f.Add(`{"dependencies": {"a": {"dependencies": {"a": {"dependencies": {}}}}}}`)
	f.Fuzz(func(t *testing.T, src string) {
		a, _ := npmLockClosure(src)
		b, _ := npmLockClosure(src)
		checkLocked(t, a, b, true)
	})
}

func FuzzYarnLockClosure(f *testing.F) {
	f.Add(closureProject["y/yarn.lock"])
	f.Add("\"@s/p@^1\", \"@s/p@npm:^1.2\":\n  version: 1.2.3\n@\n  version \"x\"\n")
	f.Fuzz(func(t *testing.T, src string) { checkLocked(t, yarnLockClosure(src), yarnLockClosure(src), true) })
}

func FuzzPNPMLock(f *testing.F) {
	f.Add(closureProject["p/pnpm-lock.yaml"])
	f.Add("lockfileVersion: '6.0'\ndependencies:\n  a:\n    version: 1.0.0(b@2)\npackages:\n  /a@1.0.0(b@2): {}\n")
	f.Add("lockfileVersion: 5.4\n&a [*a]\n")
	f.Fuzz(func(t *testing.T, src string) {
		a, _ := pnpmLockClosure(src)
		b, _ := pnpmLockClosure(src)
		checkLocked(t, a, b, true)
		if lock := parsePNPMLock(src); lock != nil {
			if imp, ok := lock.importer(""); ok {
				if v := imp.version("a"); v != "" && !concreteSemver.MatchString(v) {
					t.Fatalf("importer version %q is not a release", v)
				}
			}
		}
	})
}

func FuzzTOMLLockPackages(f *testing.F) {
	f.Add(closureProject["py/uv.lock"])
	f.Add(closureProject["po/poetry.lock"])
	f.Add("[[package]]\nname = \"x\"\nversion = \"1\"\nsource = \"registry+https://x\"\n[package.dependencies]\nversion = \"2\"\n")
	f.Fuzz(func(t *testing.T, src string) {
		for _, eco := range []deps.Ecosystem{deps.EcosystemPyPI, deps.EcosystemCargo} {
			checkLocked(t, tomlLockClosure(src, eco), tomlLockClosure(src, eco), false)
		}
	})
}

func FuzzReadAdvisoryZip(f *testing.F) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("GO-1.json")
	_, _ = w.Write([]byte(osv("GO-1", "Go", "example.com/a", "SEMVER", anyVersion, "")))
	w, _ = zw.Create("../x.json")
	_, _ = w.Write([]byte(`{}`))
	_ = zw.Close()
	f.Add(buf.Bytes())
	f.Add([]byte("PK\x03\x04 not really"))
	f.Fuzz(func(t *testing.T, data []byte) {
		calls := 0
		entries, problems, _ := readAdvisoryZip(bytes.NewReader(data), int64(len(data)), "fuzz.zip",
			func(origin string, records []osvRecord, kind docKind, mtime time.Time) {
				calls++
				for _, rec := range records {
					_ = rec.advisory(origin)
				}
			})
		if calls > entries || entries > len(data) {
			t.Fatalf("%d calls for %d entries from %d bytes", calls, entries, len(data))
		}
		for _, p := range problems {
			if len(p.Path) < len("fuzz.zip!") || p.Path[:len("fuzz.zip!")] != "fuzz.zip!" {
				t.Fatalf("problem not attributed to its entry: %+v", p)
			}
		}
	})
}
```

- [ ] **Step 2: Run each and see it fail on 90d7c8f**

Run on `90d7c8f`, or before Tasks 5-7 are applied: `T -run '^$' ./internal/capability/supplychain/`

Expected: build failure. `parseGoSum`, `npmLockClosure`, `yarnLockClosure`, `pnpmLockClosure`, `tomlLockClosure` and `readAdvisoryZip` are all undefined: no parser for these inputs exists, so none was fuzzed.

- [ ] **Step 3: Implement**

No production code is added. If a target finds a crash, fix the parser at the root in the same commit. Never fix it by narrowing the property.

- [ ] **Step 4: Run each target**

```bash
for f in FuzzParseGoSum FuzzNPMLockClosure FuzzYarnLockClosure FuzzPNPMLock FuzzTOMLLockPackages FuzzReadAdvisoryZip FuzzParseAdvisoryJSON; do
  GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz "^${f}\$" -fuzztime 30s ./internal/capability/supplychain/ || break
done
```

Expected: each prints `PASS` with no `testdata/fuzz` failure written.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/lock_fuzz_test.go
git commit -m "supplychain: fuzz the lockfile closure readers and the advisory archive reader"
```

---

### Task 10: Scope npm import sites to their own package, honouring workspaces

**Files:**
- Modify: `internal/capability/supplychain/reach.go:219-233` (importIndex fields), `:252-282` (newImportIndex), `:346-365` (sitesFor)
- Modify: `internal/capability/supplychain/closure.go` (append `NPMWorkspaceRoots`)
- Modify: `internal/capability/supplychain/report.go:143-150` (Options), `:188-191` (Analyze)
- Modify: `internal/cli/supplychain.go` (RunE options)
- Create: `internal/capability/supplychain/workspace_test.go`

- [ ] **Step 1: Write the failing test**

```go
package supplychain

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

func lodashComponents(manifests map[string]string) []Component {
	var d []Declared
	for manifest, version := range manifests {
		d = append(d, Declared{Name: "lodash", Ecosystem: deps.EcosystemNPM, Version: version, Manifest: manifest, Line: 1})
	}
	return NewResolver(nil).ResolveAll(d)
}

func jsIndex(files ...string) *fakeIndex {
	idx := &fakeIndex{}
	for _, f := range files {
		idx.files = append(idx.files, FileInfo{Path: f, Language: "javascript", ParseStatus: "ok"})
		idx.imports = append(idx.imports, ImportSite{File: f, Line: 1, Path: "lodash", Language: "javascript"})
	}
	return idx
}

func lodashFindings(t *testing.T, components []Component, idx *fakeIndex, opt Options) map[string]Finding {
	t.Helper()
	set, err := LoadAdvisories([]string{writeAdvisories(t, map[string]string{
		"l.json": osv("GHSA-L", "npm", "lodash", "SEMVER", `{"introduced": "0"}, {"fixed": "4.17.21"}`, ""),
	})})
	if err != nil {
		t.Fatal(err)
	}
	opt.ImportLanguages = []string{"javascript"}
	rep, err := Analyze(context.Background(), components, set, idx, opt)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Finding{}
	for _, f := range rep.Findings {
		out[f.Package.Manifest] = f
	}
	return out
}

// TestNPMImportsStayInTheirOwnPackage: web1 declares lodash and imports
// nothing; web3, a sibling project, imports it. Today web1 is "imported by
// web3/index.js".
func TestNPMImportsStayInTheirOwnPackage(t *testing.T) {
	got := lodashFindings(t, lodashComponents(map[string]string{
		"web1/package.json": "4.17.15", "web3/package.json": "4.17.20",
	}), jsIndex("web3/index.js"), Options{})
	if s := got["web1/package.json"].Reachability.State; s != ReachNotImported {
		t.Errorf("web1: %s, want not_imported: web3's import is not web1's", s)
	}
	if s := got["web3/package.json"].Reachability.State; s != ReachImported {
		t.Errorf("web3: %s, want imported", s)
	}
}

// TestWorkspaceHoistIsAttributedAndLabelled: inside a workspace a member that
// declares nothing can load a hoisted copy another member declared.
func TestWorkspaceHoistIsAttributedAndLabelled(t *testing.T) {
	got := lodashFindings(t, lodashComponents(map[string]string{"mono/packages/a/package.json": "4.17.19"}),
		jsIndex("mono/packages/b/index.js", "other/index.js"), Options{NPMWorkspaceRoots: []string{"mono"}})
	f := got["mono/packages/a/package.json"]
	if f.Reachability.State != ReachImported || f.Reachability.ImportingFileCount != 1 ||
		f.Reachability.ImportingFiles[0].Via != "workspace-hoist" {
		t.Errorf("member a: %+v; want imported by mono/packages/b/index.js via workspace-hoist, and not by other/", f.Reachability)
	}
}

func TestNPMWorkspaceRoots(t *testing.T) {
	r := NewResolver(mapReader(map[string]string{
		"package.json":       `{"name": "root", "workspaces": ["packages/*"]}`,
		"pn/pnpm-workspace.yaml": "packages: ['x/*']\n",
		"solo/package.json":  `{"name": "solo"}`,
	}))
	got := r.NPMWorkspaceRoots(lodashComponents(map[string]string{
		"packages/a/package.json": "1.0.0", "pn/x/b/package.json": "1.0.0", "solo/package.json": "1.0.0",
	}))
	if len(got) != 2 || got[0] != "" || got[1] != "pn" {
		t.Errorf("workspace roots = %q, want the root and pn", got)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run 'TestNPMImportsStay|TestWorkspaceHoist|TestNPMWorkspaceRoots' ./internal/capability/supplychain/`

Expected: FAIL to build with `unknown field NPMWorkspaceRoots` and `r.NPMWorkspaceRoots undefined`. Without the last two tests, the first FAILS with `web1: imported_symbol_use_unknown, want not_imported`, which is the reported defect.

- [ ] **Step 3: Implement**

Append to `closure.go` (add `"encoding/json"` if absent; it is present from Task 7):

```go
// NPMWorkspaceRoots lists the directories, at or above the npm manifests of
// components, that declare an npm, Yarn or pnpm workspace: a package.json
// with a "workspaces" field, or a pnpm-workspace.yaml. Inside one, a member's
// file can load a package another member declared, through the hoisted
// install.
func (r *Resolver) NPMWorkspaceRoots(components []Component) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range components {
		if c.Ecosystem != deps.EcosystemNPM || c.Transitive || c.Manifest == "" {
			continue
		}
		for _, dir := range ancestors(c.Manifest) {
			if seen[dir] {
				continue
			}
			seen[dir] = true
			if r.isNPMWorkspaceRoot(dir) {
				out = append(out, dir)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (r *Resolver) isNPMWorkspaceRoot(dir string) bool {
	if _, ok := r.file(joinRel(dir, "pnpm-workspace.yaml")); ok {
		return true
	}
	src, ok := r.file(joinRel(dir, "package.json"))
	if !ok {
		return false
	}
	var pkg struct {
		Workspaces json.RawMessage `json:"workspaces"`
	}
	return json.Unmarshal([]byte(src), &pkg) == nil && len(pkg.Workspaces) > 0 && string(pkg.Workspaces) != "null"
}
```

In `reach.go`, add to `importIndex`:

```go
	// npmDeclarers maps a lower-case npm package name to the directories of
	// the package.json files that declare it; npmWorkspaces are workspace roots.
	npmDeclarers  map[string][]string
	npmWorkspaces []string
```

Change the signature to `newImportIndex(sites []ImportSite, components []Component, workspaces []string) *importIndex`. Initialise `npmDeclarers: map[string][]string{}` and `npmWorkspaces: workspaces`. In the components loop, add:

```go
		if c.Ecosystem == deps.EcosystemNPM && !c.Transitive && c.Manifest != "" {
			key := strings.ToLower(importName(c))
			if dir := manifestDir(c.Manifest); !containsString(ix.npmDeclarers[key], dir) {
				ix.npmDeclarers[key] = append(ix.npmDeclarers[key], dir)
			}
		}
```

Add the helpers:

```go
// manifestDir is a manifest's directory, "" for the repository root.
func manifestDir(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

// isUnder reports whether dir is base or below it ("" is the root).
func isUnder(dir, base string) bool {
	return base == "" || dir == base || strings.HasPrefix(dir, base+"/")
}

// npmSiteBelongs reports whether an import in file is an import of the npm
// component c, and how. Node resolves a package from the nearest
// node_modules above the importing file, so the declaration that governs an
// import is the nearest package.json above the file that declares the name.
// With no declaration above it, a file inside a workspace can still load a
// copy another member's declaration hoisted to the root: a phantom
// dependency, labelled "workspace-hoist". A transitive component, which no
// manifest declares, owns the imports under its lockfile's directory that no
// declaration governs. Outside a workspace, a sibling project's declaration
// governs nothing.
func (ix *importIndex) npmSiteBelongs(c Component, name, file string) (bool, string) {
	home := manifestDir(c.Manifest)
	declarers := ix.npmDeclarers[strings.ToLower(name)]
	for _, dir := range ancestors(file) {
		if containsString(declarers, dir) {
			return !c.Transitive && dir == home, ""
		}
	}
	fileDir := manifestDir(file)
	if c.Transitive {
		return isUnder(fileDir, home), ""
	}
	for _, ws := range ix.npmWorkspaces {
		if isUnder(fileDir, ws) && isUnder(home, ws) {
			return true, "workspace-hoist"
		}
	}
	return false, ""
}
```

Add `"path"` to reach.go's imports. In `sitesFor`, replace the loop body with:

```go
		if !languageIn(c.Ecosystem, s.Language) || !ix.matches(c, name, s.Path) {
			continue
		}
		if c.Ecosystem == deps.EcosystemNPM {
			ok, via := ix.npmSiteBelongs(c, name, s.File)
			if !ok {
				continue
			}
			if via != "" && s.Via == "" {
				s.Via = via
			}
		}
		out = append(out, s)
```

In `report.go`, add to `Options`:

```go
	// NPMWorkspaceRoots are the directories declaring an npm, Yarn or pnpm
	// workspace (Resolver.NPMWorkspaceRoots).
	NPMWorkspaceRoots []string
```

In `Analyze`, use `newImportIndex(sites, components, opt.NPMWorkspaceRoots)`. In the CLI RunE, add `NPMWorkspaceRoots: resolver.NPMWorkspaceRoots(components)` to the Options.

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/ && T -run TestSupplyChainCommands ./internal/cli/`. Expected: PASS. The fixture's `web/src/app.js` still belongs to `web/package.json`.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/reach.go internal/capability/supplychain/closure.go \
  internal/capability/supplychain/report.go internal/capability/supplychain/workspace_test.go internal/cli/supplychain.go
git commit -m "supplychain: attribute an npm import to the package.json that governs it, labelling workspace hoists"
```

---

### Task 11: A reachability state per importing package

**Files:**
- Modify: `internal/capability/supplychain/reach.go:88-101` (Reachability), `:529-530` (split `reachSites`), add `ImporterState`, `setImporters` and `ownerFunc`
- Modify: `internal/cli/supplychain.go:563-621` (`printFinding`)
- Test: `internal/capability/supplychain/workspace_test.go` (append)

- [ ] **Step 1: Write the failing test**

```go
// TestEachImportingPackageHasItsOwnState: cmd/app calls vulnlib.Vulnerable,
// pkgb imports vulnlib and calls only Safe. Today pkgb is just an importer of
// a "referenced" dependency.
func TestEachImportingPackageHasItsOwnState(t *testing.T) {
	components := NewResolver(nil).ResolveAll([]Declared{
		{Name: "example.com/vulnlib", Ecosystem: deps.EcosystemGo, Version: "v1.2.0", Manifest: "go.mod", Line: 6},
	})
	idx := &fakeIndex{
		files: []FileInfo{{Path: "cmd/app/main.go", Language: "go", ParseStatus: "ok"}, {Path: "pkgb/b.go", Language: "go", ParseStatus: "ok"}},
		imports: []ImportSite{
			{File: "cmd/app/main.go", Line: 3, Path: "example.com/vulnlib", Language: "go"},
			{File: "pkgb/b.go", Line: 3, Path: "example.com/vulnlib", Language: "go"},
		},
		refs: []RefSite{
			{File: "cmd/app/main.go", Line: 5, Name: "Vulnerable", Receiver: "vulnlib", Kind: "reference.call"},
			{File: "pkgb/b.go", Line: 5, Name: "Safe", Receiver: "vulnlib", Kind: "reference.call"},
		},
	}
	set, err := LoadAdvisories([]string{writeAdvisories(t, map[string]string{"g.json": osv("GO-1", "Go", "example.com/vulnlib",
		"SEMVER", anyVersion, `"ecosystem_specific": {"imports": [{"path": "example.com/vulnlib", "symbols": ["Vulnerable"]}]}`)})})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Analyze(context.Background(), components, set, idx, Options{ImportLanguages: []string{"go"}})
	if err != nil {
		t.Fatal(err)
	}
	r := findingFor(t, rep, "GO-1").Reachability
	if r.State != ReachReferenced || len(r.Importers) != 2 {
		t.Fatalf("state %s, importers %+v; want referenced with two importing packages", r.State, r.Importers)
	}
	if a := r.Importers[0]; a.Package != "cmd/app" || a.State != ReachReferenced || a.References != 1 {
		t.Errorf("cmd/app = %+v, want referenced with one reference", a)
	}
	if b := r.Importers[1]; b.Package != "pkgb" || b.State != ReachImported || b.References != 0 {
		t.Errorf("pkgb = %+v, want imported_symbol_use_unknown: it never calls the named symbol", b)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestEachImportingPackageHasItsOwnState ./internal/capability/supplychain/`

Expected: FAIL to build with `r.Importers undefined (type Reachability has no field or method Importers)`. The gap: no per-package state exists.

- [ ] **Step 3: Implement**

`reach.go`, in `Reachability` after `SymbolReferences`:

```go
	// Importers is the state of each importing package: the directory of the
	// importing files (a Go package is a directory), or for npm the
	// directory of the governing package.json. State above is the strongest
	// of them; this says which package earned it.
	Importers []ImporterState `json:"importers"`
```

Add:

```go
// ImporterState is one importing package's own reachability.
type ImporterState struct {
	Package    string     `json:"package"`
	State      ReachState `json:"state"`
	Files      []string   `json:"files"`
	References int        `json:"symbol_references"`
}

// setImporters groups the importing files into packages and gives each the
// state its own references earn.
func (o *Reachability) setImporters(ownerOf func(string) string) {
	o.Importers = []ImporterState{}
	byPkg := map[string]*ImporterState{}
	var order []string
	for _, s := range o.ImportingFiles {
		p := ownerOf(s.File)
		st, ok := byPkg[p]
		if !ok {
			st = &ImporterState{Package: p, State: ReachImported, Files: []string{}}
			byPkg[p] = st
			order = append(order, p)
		}
		st.Files = append(st.Files, s.File)
	}
	for _, ref := range o.SymbolReferences {
		if st, ok := byPkg[ownerOf(ref.File)]; ok {
			st.State = ReachReferenced
			st.References++
		}
	}
	sort.Strings(order)
	for _, p := range order {
		o.Importers = append(o.Importers, *byPkg[p])
	}
}

// ownerFunc returns how an importing file is grouped into a package.
func (ix *importIndex) ownerFunc(eco deps.Ecosystem) func(string) string {
	show := func(dir string) string {
		if dir == "" {
			return "."
		}
		return dir
	}
	if eco != deps.EcosystemNPM {
		return func(file string) string { return show(manifestDir(file)) }
	}
	return func(file string) string {
		for _, dir := range ancestors(file) {
			for _, dirs := range ix.npmDeclarers {
				if containsString(dirs, dir) {
					return show(dir)
				}
			}
		}
		return show(manifestDir(file))
	}
}
```

Rename the existing `reachSites` (reach.go:530) to `reachState`, and add:

```go
// reachSites is reach with the import sites already found.
func (r *reacher) reachSites(c Component, scope SymbolScope, sites []ImportSite) (Reachability, error) {
	out, err := r.reachState(c, scope, sites)
	if err != nil {
		return out, err
	}
	out.setImporters(r.imports.ownerFunc(c.Ecosystem))
	return out, nil
}
```

In `printFinding`, after the imported-by block:

```go
	if len(r.Importers) > 1 {
		fmt.Fprintln(out, "    by importing package:")
		for _, imp := range r.Importers {
			fmt.Fprintf(out, "      %s  %s (%d reference(s))\n", imp.Package, reachLabel(imp.State), imp.References)
		}
	}
```

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/ && T -run TestSupplyChainCommands ./internal/cli/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/reach.go internal/capability/supplychain/workspace_test.go internal/cli/supplychain.go
git commit -m "supplychain: report a reachability state for each importing package"
```

---

### Task 12: Carry `external` from the index to each symbol reference

**Files:**
- Modify: `internal/registry/supplychain.go:53-105` (`ReferenceSite`, `ReferencesNamed`)
- Modify: `internal/capability/supplychain/reach.go:72-79` (RefSite), `:103-109` (SymbolReference), `:737-739`, `:818-820`, `:844-846` (set the fields)
- Modify: `internal/cli/supplychain.go:648-663` (adapter)
- Test: `internal/registry/supplychain_test.go`, `internal/capability/supplychain/reach_test.go`

- [ ] **Step 1: Write the failing tests**

Append to `internal/registry/supplychain_test.go`:

```go
// TestReferencesNamedCarriesExternal: a call the resolver marked as leaving
// the repository must say so; without it, a call path's last hop cannot be
// told from a local variable that shares the package's name.
func TestReferencesNamedCarriesExternal(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	runID := seedImportsAndRefs(t, r, 0)
	var id int64
	if err := r.db.QueryRowContext(ctx, `SELECT id FROM symbol_references WHERE name = 'ExactArgs'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkResolutions(ctx, []RefOutcome{{RefID: id, Resolution: ResolutionUnresolved, External: true}}); err != nil {
		t.Fatal(err)
	}
	refs, err := r.ReferencesNamed(ctx, runID, []string{"ExactArgs", "require"})
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || !refs[0].External || refs[1].External {
		t.Errorf("refs = %+v, want ExactArgs external and require not", refs)
	}
}
```

Append to `reach_test.go`:

```go
func TestSymbolReferencesSayExternalAndCall(t *testing.T) {
	idx := fixtureIndex()
	idx.refs[0].External = true // cobra.ExactArgs in cmd/main.go
	rep := analyzeFixture(t, idx, map[string]string{
		"r.json": osv("T-REF", "Go", "github.com/spf13/cobra", "SEMVER", anyVersion,
			`"ecosystem_specific": {"imports": [{"path": "github.com/spf13/cobra", "symbols": ["ExactArgs"]}]}`),
	}, Options{})
	refs := findingFor(t, rep, "T-REF").Reachability.SymbolReferences
	if len(refs) != 1 || !refs[0].External || !refs[0].Call {
		t.Errorf("refs = %+v, want one external call", refs)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `T -run TestReferencesNamedCarriesExternal ./internal/registry/ ; T -run TestSymbolReferencesSayExternalAndCall ./internal/capability/supplychain/`

Expected: both FAIL to build with `refs[0].External undefined`. The index records `external = 1`, and the read drops it.

- [ ] **Step 3: Implement**

`registry/supplychain.go`:

- Add to `ReferenceSite`: `External bool // resolution marked the call as leaving the repository (symbol_references.external)`.
- Add `, r.external` to the SELECT column list.
- Scan into a local `var ext int` and set `s.External = ext == 1`.

`reach.go`:

- Add `External bool` to `RefSite`.
- Add to `SymbolReference`:

```go
	// External is whether resolution marked the reference as a call out of
	// the repository; Call is whether it is a call at all.
	External bool `json:"external"`
	Call     bool `json:"call"`
```

In `reachGoPackages` and `reachPython`, add `External: ref.External, Call: strings.Contains(ref.Kind, "call")` to the `SymbolReference{…}` literal. In `reachRust`, leave both false: a `use` declaration is neither.

`cli/supplychain.go`, in `References`: `External: r.External`.

- [ ] **Step 4: Run them and see them pass**

Run: `T ./internal/registry/ ./internal/capability/supplychain/`. Expected: PASS. `TestReferencesNamedReturnsOnlyTheNamesAsked` compares whole structs. Its seed is unmarked, so `External` is false on both sides.

- [ ] **Step 5: Commit**

```bash
git add internal/registry/supplychain.go internal/registry/supplychain_test.go \
  internal/capability/supplychain/reach.go internal/capability/supplychain/reach_test.go internal/cli/supplychain.go
git commit -m "supplychain: carry the resolver's external mark onto each symbol reference"
```

---

### Task 13: The call-path search

**Why not `taint.Analyze` (internal/taint/taint.go:240)?** It matches a sink on a fixed global text `Receiver.Name` (taint.go:345-358). Here the qualifier is per file: it is the alias of that file's import of the vulnerable path, which `reachGoPackages` has already bound. It also walks each source separately with its own budget, knows only routes and `ServeHTTP` as entries, and caps text-matched hops at medium.

Here a hop with the resolver's `external` mark and a bound qualifier may be high. The entries need tiers (program, exported API, tests), and one multi-source BFS serves every target. Its rules are kept: the weakest hop sets the confidence, the ceiling is `high`, budgets are named, and an empty result is not a clean one.

**Files:**
- Create: `internal/capability/supplychain/callpath.go`, `internal/capability/supplychain/callpath_test.go`

- [ ] **Step 1: Write the failing tests**

```go
package supplychain

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// flowGraph is the graph of the TestVulnsCallPaths fixture, by hand:
// main -> Handle -> process -> do -> vulnlib.Vulnerable, a dead caller, and a
// caller only a test reaches.
func flowGraph(conf model.Confidence) *CallGraph {
	return &CallGraph{
		ExternalMarked: true,
		Callables: []Callable{
			{ID: 1, Name: "main", File: "cmd/app/main.go", Language: "go", StartLine: 5, EndLine: 7},
			{ID: 2, Name: "Handle", File: "internal/flow/flow.go", Language: "go", StartLine: 5, EndLine: 7, Exported: true},
			{ID: 3, Name: "process", File: "internal/flow/flow.go", Language: "go", StartLine: 9, EndLine: 11},
			{ID: 4, Name: "do", File: "internal/flow/flow.go", Language: "go", StartLine: 13, EndLine: 15},
			{ID: 5, Name: "unusedHelper", File: "internal/dead/dead.go", Language: "go", StartLine: 5, EndLine: 7},
			{ID: 6, Name: "helper", File: "internal/onlytest/helper.go", Language: "go", StartLine: 5, EndLine: 7},
			{ID: 7, Name: "TestHelper", File: "internal/onlytest/helper_test.go", Language: "go", StartLine: 5, EndLine: 7, Exported: true, InTest: true},
		},
		Edges: []CallEdge{
			{Src: 1, Dst: 2, Kind: model.EdgeCalls, Confidence: conf},
			{Src: 2, Dst: 3, Kind: model.EdgeCalls, Confidence: conf},
			{Src: 3, Dst: 4, Kind: model.EdgeCalls, Confidence: conf},
			{Src: 7, Dst: 6, Kind: model.EdgeCalls, Confidence: conf},
		},
	}
}

func vulnCall(file string, line int) pathTarget {
	return pathTarget{symbol: "example.com/vulnlib.Vulnerable", ref: SymbolReference{
		Symbol: "example.com/vulnlib.Vulnerable", File: file, Line: line, External: true, Call: true}}
}

// TestCallPathsFromEntryPoints: the 3-hop chain, a dead-code caller and a
// test-only caller, each in its own state.
func TestCallPathsFromEntryPoints(t *testing.T) {
	results, search := findCallPaths(context.Background(), flowGraph(model.ConfidenceExact), []pathTarget{
		vulnCall("internal/flow/flow.go", 14), vulnCall("internal/dead/dead.go", 6), vulnCall("internal/onlytest/helper.go", 6),
	}, 0)
	main := results[0]
	if main.state != PathFromEntry || main.entryKind != EntryMain {
		t.Fatalf("chain: %s from %q, want reachable from main", main.state, main.entryKind)
	}
	if main.confidence != model.ConfidenceHigh {
		t.Errorf("exact edges and a matched last hop: %s, want high (a name match is never exact)", main.confidence)
	}
	var hops []string
	for _, h := range main.hops {
		hops = append(hops, h.Kind+":"+h.Symbol)
	}
	if got, want := strings.Join(hops, " "), "entry:main call:Handle call:process call:do vulnerable_call:example.com/vulnlib.Vulnerable"; got != want {
		t.Errorf("hops = %s\nwant   %s", got, want)
	}
	if results[1].state != PathNoEntry {
		t.Errorf("dead caller: %s, want no_entry_path_found", results[1].state)
	}
	if results[2].state != PathTestOnly || results[2].entryKind != EntryTest {
		t.Errorf("test-only caller: %s from %q, want test_only from test", results[2].state, results[2].entryKind)
	}
	if search.EntryPoints[EntryMain] != 1 || search.EntryPoints[EntryTest] != 1 || search.EntryPoints[EntryExported] != 0 || search.Truncated {
		t.Errorf("search = %+v: Handle is under internal/, so it is not API", search)
	}
	paths := pathsBySymbol(results)
	if len(paths) != 1 || paths[0].State != PathFromEntry ||
		paths[0].OtherCallSites[PathTestOnly] != 1 || paths[0].OtherCallSites[PathNoEntry] != 1 {
		t.Errorf("per symbol: %+v, want the entry path with the other two counted", paths)
	}
}

func TestCallPathConfidenceIsTheWeakestHop(t *testing.T) {
	g := flowGraph(model.ConfidenceExact)
	g.Edges[1].Confidence = model.ConfidenceMedium
	g.Edges = append(g.Edges, CallEdge{Src: 1, Dst: 4, Kind: model.EdgeCalls, Confidence: model.ConfidenceLow})
	results, _ := findCallPaths(context.Background(), g, []pathTarget{vulnCall("internal/flow/flow.go", 14)}, 0)
	if r := results[0]; r.confidence != model.ConfidenceMedium || len(r.hops) != 5 || r.hops[2].Confidence != model.ConfidenceMedium {
		t.Errorf("got %s over %d hops; want the medium 3-call path, not the shorter low one", r.confidence, len(r.hops))
	}
	unmarked := vulnCall("internal/flow/flow.go", 14)
	unmarked.ref.External = false
	results, _ = findCallPaths(context.Background(), flowGraph(model.ConfidenceExact), []pathTarget{unmarked}, 0)
	if results[0].confidence != model.ConfidenceMedium {
		t.Errorf("an unmarked last hop: %s, want medium", results[0].confidence)
	}
}

func TestCallPathTopLevelCall(t *testing.T) {
	results, _ := findCallPaths(context.Background(), flowGraph(model.ConfidenceExact),
		[]pathTarget{vulnCall("internal/flow/flow.go", 1)}, 0)
	if results[0].state != PathTopLevel || results[0].confidence != model.ConfidenceHigh {
		t.Errorf("a call outside any definition: %s %s, want top_level high", results[0].state, results[0].confidence)
	}
}

func TestCallPathSearchIsBounded(t *testing.T) {
	g := &CallGraph{ExternalMarked: true}
	for i := int64(1); i <= 1000; i++ {
		g.Callables = append(g.Callables, Callable{ID: i, Name: fmt.Sprintf("f%d", i), File: "chain.go",
			Language: "go", StartLine: int(i) * 10, EndLine: int(i)*10 + 5})
		if i > 1 {
			g.Edges = append(g.Edges, CallEdge{Src: i - 1, Dst: i, Kind: model.EdgeCalls, Confidence: model.ConfidenceExact})
		}
	}
	g.Callables[0].Name = "main"
	results, search := findCallPaths(context.Background(), g, []pathTarget{vulnCall("chain.go", 10002)}, 50)
	if results[0].state != PathTruncated || !search.Truncated || search.Visited > 50 ||
		!strings.Contains(strings.Join(search.Notes, " "), "path search truncated") {
		t.Errorf("state %s, search %+v; want truncated within 50 visits and said so", results[0].state, search)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `T -run 'TestCallPath' ./internal/capability/supplychain/`

Expected: FAIL to build with `undefined: CallGraph` and `findCallPaths`. The gap: there is no call path from an entry point to a vulnerable call.

- [ ] **Step 3: Implement**

`internal/capability/supplychain/callpath.go`:

```go
package supplychain

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Call paths run from an entry point of the program, over CALLS edges
// between first-party definitions, to the definition that holds a call into
// the vulnerable symbol.
//
// The edges table holds no edge into a dependency. A dependency's symbols are
// not indexed, so a call into one is a reference marked external, not an
// edge, and a walk backwards from the vulnerable symbol has nowhere to start.
// The walk here runs forward from entry points. Its last hop, the call
// itself, is bound by qualifier and name and never proven, so a path is
// high at most and never exact, whatever its edges are. Its confidence is
// its weakest hop.

// Callable is one function or method the index holds. IDs are positive.
type Callable struct {
	ID        int64
	Name      string
	File      string
	Language  string
	StartLine int
	EndLine   int
	Exported  bool
	// InTest is whether the file is test code by naming convention.
	InTest bool
}

// CallEdge is one CALLS or EXPOSES edge.
type CallEdge struct {
	Src, Dst   int64
	Kind       model.EdgeKind
	Confidence model.Confidence
}

// CallGraph is the slice of the index a path search reads.
type CallGraph struct {
	Callables []Callable
	Edges     []CallEdge
	// ExternalMarked is whether resolution marked any reference as a call
	// out of the repository. Without it, a qualifier match is text only.
	ExternalMarked bool
}

// PathState is what the search found for one call into a vulnerable symbol.
type PathState string

const (
	PathFromEntry PathState = "reachable_from_entry_point"
	PathTopLevel  PathState = "top_level"
	PathTestOnly  PathState = "test_only"
	PathNoEntry   PathState = "no_entry_path_found"
	PathTruncated PathState = "search_truncated"
)

// Entry kinds.
const (
	EntryRoute     = "route"
	EntryServeHTTP = "serve_http"
	EntryMain      = "main"
	EntryInit      = "init"
	EntryExported  = "exported_api"
	EntryTest      = "test"
)

// PathHop is one step of a path.
type PathHop struct {
	Symbol string `json:"symbol"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	// Kind is entry, call or vulnerable_call.
	Kind string `json:"kind"`
	// Confidence is the step INTO this hop: the edge for a call, the
	// qualifier match for the vulnerable call. Empty on the entry.
	Confidence model.Confidence `json:"confidence,omitempty"`
}

// CallPath is the answer for one vulnerable symbol: its strongest call site.
type CallPath struct {
	Symbol     string           `json:"symbol"`
	State      PathState        `json:"state"`
	EntryKind  string           `json:"entry_kind,omitempty"`
	Confidence model.Confidence `json:"confidence,omitempty"`
	Hops       []PathHop        `json:"hops"`
	Detail     string           `json:"detail"`
	// OtherCallSites counts the symbol's other call sites by state.
	OtherCallSites map[PathState]int `json:"other_call_sites,omitempty"`
	// SignatureCheck is deps.db's answer about the symbol (signatures.go).
	SignatureCheck SignatureCheck `json:"signature_check,omitempty"`
}

// PathSearch is the account of a report's path search.
type PathSearch struct {
	Ran         bool           `json:"ran"`
	EntryPoints map[string]int `json:"entry_points"`
	Visited     int            `json:"visited"`
	MaxNodes    int            `json:"max_nodes"`
	Truncated   bool           `json:"truncated"`
	Notes       []string       `json:"notes"`
}

// DefaultMaxPathNodes bounds the definitions one report's search visits,
// across all its walks.
const DefaultMaxPathNodes = 250_000

type pathTarget struct {
	symbol  string
	ref     SymbolReference
	finding int
}

type pathResult struct {
	target     pathTarget
	state      PathState
	entryKind  string
	tier       int
	confidence model.Confidence
	hops       []PathHop
}

type pathSearch struct {
	byID      map[int64]Callable
	byFile    map[string][]Callable
	adj       map[int64][]CallEdge
	tiers     [3][]int64
	kindOf    map[int64]string
	maxNodes  int
	visited   int
	truncated bool
}

func newPathSearch(g *CallGraph, maxNodes int) *pathSearch {
	if maxNodes <= 0 {
		maxNodes = DefaultMaxPathNodes
	}
	s := &pathSearch{byID: map[int64]Callable{}, byFile: map[string][]Callable{}, adj: map[int64][]CallEdge{},
		kindOf: map[int64]string{}, maxNodes: maxNodes}
	for _, c := range g.Callables {
		if c.ID > 0 {
			s.byID[c.ID] = c
			s.byFile[c.File] = append(s.byFile[c.File], c)
		}
	}
	routes := map[int64]bool{}
	strongest := map[[2]int64]CallEdge{}
	for _, e := range g.Edges {
		_, srcOK := s.byID[e.Src]
		_, dstOK := s.byID[e.Dst]
		switch {
		case e.Kind == model.EdgeExposes && dstOK:
			routes[e.Dst] = true
		case e.Kind == model.EdgeCalls && srcOK && dstOK:
			k := [2]int64{e.Src, e.Dst}
			if have, ok := strongest[k]; !ok || e.Confidence.Rank() > have.Confidence.Rank() {
				strongest[k] = e
			}
		}
	}
	for _, e := range strongest {
		s.adj[e.Src] = append(s.adj[e.Src], e)
	}
	for id := range s.adj {
		sort.Slice(s.adj[id], func(i, j int) bool { return s.adj[id][i].Dst < s.adj[id][j].Dst })
	}
	mainDirs := map[string]bool{}
	for _, c := range s.byID {
		if c.Language == "go" && c.Name == "main" && !c.InTest {
			mainDirs[path.Dir(c.File)] = true
		}
	}
	for id, c := range s.byID {
		if kind := entryKind(c, routes, mainDirs); kind != "" {
			s.kindOf[id] = kind
			s.tiers[entryTier(kind)] = append(s.tiers[entryTier(kind)], id)
		}
	}
	for i := range s.tiers {
		sort.Slice(s.tiers[i], func(a, b int) bool { return s.tiers[i][a] < s.tiers[i][b] })
	}
	return s
}

func entryKind(c Callable, routes map[int64]bool, mainDirs map[string]bool) string {
	switch {
	case c.InTest:
		return EntryTest
	case routes[c.ID]:
		return EntryRoute
	case c.Name == "ServeHTTP":
		return EntryServeHTTP
	case c.Language == "go" && c.Name == "main":
		return EntryMain
	case c.Language == "go" && c.Name == "init":
		return EntryInit
	case c.Language == "go" && c.Exported && !mainDirs[path.Dir(c.File)] && !underInternal(c.File):
		return EntryExported
	}
	return ""
}

// entryTier orders the entries a path may start from: the program's own
// (0), then exported API (1), then tests (2).
func entryTier(kind string) int {
	switch kind {
	case EntryExported:
		return 1
	case EntryTest:
		return 2
	}
	return 0
}

// underInternal reports a Go file below an internal/ directory: its exported
// names cannot be imported by other modules, so they are not the API.
func underInternal(file string) bool {
	for _, seg := range strings.Split(path.Dir(file), "/") {
		if seg == "internal" {
			return true
		}
	}
	return false
}

// lastHop is how strongly the call is tied to the vulnerable symbol. The
// qualifier names an import of the vulnerable package (that is what made it a
// reference), and resolution marked the call as leaving the repository.
// Without that mark, the qualifier may be a local value of the same name.
func lastHop(ref SymbolReference) model.Confidence {
	if ref.External && ref.Call {
		return model.ConfidenceHigh
	}
	return model.ConfidenceMedium
}

func weakest(a, b model.Confidence) model.Confidence {
	if a.Rank() <= b.Rank() {
		return a
	}
	return b
}

// enclosingCallable returns the innermost definition whose lines hold line.
func enclosingCallable(defs []Callable, line int) (Callable, bool) {
	var best Callable
	found := false
	for _, d := range defs {
		if d.StartLine <= line && line <= d.EndLine &&
			(!found || d.EndLine-d.StartLine < best.EndLine-best.StartLine) {
			best, found = d, true
		}
	}
	return best, found
}

var floors = []model.Confidence{model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}

// run finds, for each target, the strongest path: the first entry tier that
// reaches it, at the highest confidence floor, by the fewest hops.
func (s *pathSearch) run(ctx context.Context, targets []pathTarget) []pathResult {
	results := make([]pathResult, len(targets))
	owner := map[int64][]int{}
	for i, t := range targets {
		results[i] = pathResult{target: t, state: PathNoEntry}
		c, ok := enclosingCallable(s.byFile[t.ref.File], t.ref.Line)
		if !ok {
			last := lastHop(t.ref)
			results[i].state, results[i].confidence = PathTopLevel, last
			results[i].hops = []PathHop{{Symbol: t.symbol, File: t.ref.File, Line: t.ref.Line, Kind: "vulnerable_call", Confidence: last}}
			continue
		}
		owner[c.ID] = append(owner[c.ID], i)
	}
	for tier := range s.tiers {
		for _, floor := range floors {
			want := map[int64]bool{}
			for id, idxs := range owner {
				for _, i := range idxs {
					if results[i].state == PathNoEntry {
						want[id] = true
					}
				}
			}
			if len(want) == 0 || s.truncated || ctx.Err() != nil {
				break
			}
			parent, conf, found := s.bfs(ctx, s.tiers[tier], floor, want)
			for _, id := range found {
				hops, entry, pathConf := s.reconstruct(id, parent, conf)
				for _, i := range owner[id] {
					if results[i].state != PathNoEntry {
						continue
					}
					last := lastHop(results[i].target.ref)
					t := results[i].target
					results[i].hops = append(append([]PathHop(nil), hops...),
						PathHop{Symbol: t.symbol, File: t.ref.File, Line: t.ref.Line, Kind: "vulnerable_call", Confidence: last})
					results[i].confidence = weakest(weakest(pathConf, last), model.ConfidenceHigh)
					results[i].entryKind, results[i].tier = s.kindOf[entry], tier
					results[i].state = PathFromEntry
					if tier == 2 {
						results[i].state = PathTestOnly
					}
				}
			}
		}
	}
	if s.truncated || ctx.Err() != nil {
		s.truncated = true
		for _, idxs := range owner {
			for _, i := range idxs {
				if results[i].state == PathNoEntry {
					results[i].state = PathTruncated
				}
			}
		}
	}
	return results
}

// bfs walks CALLS edges at or above floor from every source at once. It
// returns each definition's parent (0 for a source), the confidence of the
// edge into it, and the wanted definitions it reached. It stops when all are
// reached or the node budget, shared by every walk, is spent.
func (s *pathSearch) bfs(ctx context.Context, sources []int64, floor model.Confidence, want map[int64]bool) (map[int64]int64, map[int64]model.Confidence, []int64) {
	parent := map[int64]int64{}
	conf := map[int64]model.Confidence{}
	var found []int64
	queue := make([]int64, 0, len(sources))
	for _, id := range sources {
		if _, seen := parent[id]; !seen {
			parent[id] = 0
			queue = append(queue, id)
		}
	}
	for head := 0; head < len(queue) && len(found) < len(want); head++ {
		if s.visited >= s.maxNodes || (head%4096 == 0 && ctx.Err() != nil) {
			s.truncated = true
			break
		}
		id := queue[head]
		s.visited++
		if want[id] {
			found = append(found, id)
		}
		for _, e := range s.adj[id] {
			if !e.Confidence.AtLeast(floor) {
				continue
			}
			if _, seen := parent[e.Dst]; seen {
				continue
			}
			parent[e.Dst], conf[e.Dst] = id, e.Confidence
			queue = append(queue, e.Dst)
		}
	}
	return parent, conf, found
}

// reconstruct walks parents back from id to the entry and returns the hops,
// the entry and the weakest edge on the way.
func (s *pathSearch) reconstruct(id int64, parent map[int64]int64, conf map[int64]model.Confidence) ([]PathHop, int64, model.Confidence) {
	var rev []int64
	for cur := id; cur != 0; cur = parent[cur] {
		rev = append(rev, cur)
	}
	hops := make([]PathHop, 0, len(rev)+1)
	pathConf := model.ConfidenceExact
	for i := len(rev) - 1; i >= 0; i-- {
		c := s.byID[rev[i]]
		hop := PathHop{Symbol: c.Name, File: c.File, Line: c.StartLine, Kind: "call", Confidence: conf[rev[i]]}
		if i == len(rev)-1 {
			hop.Kind, hop.Confidence = "entry", ""
		} else {
			pathConf = weakest(pathConf, hop.Confidence)
		}
		hops = append(hops, hop)
	}
	return hops, rev[len(rev)-1], pathConf
}

// findCallPaths runs the search over g for targets.
func findCallPaths(ctx context.Context, g *CallGraph, targets []pathTarget, maxNodes int) ([]pathResult, PathSearch) {
	s := newPathSearch(g, maxNodes)
	search := PathSearch{Ran: true, EntryPoints: map[string]int{}, MaxNodes: s.maxNodes, Notes: []string{}}
	for _, kind := range s.kindOf {
		search.EntryPoints[kind]++
	}
	if len(s.tiers[0])+len(s.tiers[1]) == 0 {
		search.Notes = append(search.Notes, "no entry point is indexed (no main or init function, no route bound to a "+
			"handler, no ServeHTTP method, no exported Go API outside internal/): a call can be found reachable from "+
			"tests at most, and \"no path\" shows nothing")
	}
	if !g.ExternalMarked {
		search.Notes = append(search.Notes, "no call is marked as leaving the repository, so resolution has not run "+
			"(graphlume resolve): every last hop is medium")
	}
	results := s.run(ctx, targets)
	search.Visited, search.Truncated = s.visited, s.truncated
	if s.truncated {
		search.Notes = append(search.Notes, fmt.Sprintf("path search truncated after visiting %d definitions (budget %d): "+
			"calls it did not reach are search_truncated, not unreachable", s.visited, s.maxNodes))
	}
	return results, search
}

func stateRank(s PathState) int {
	switch s {
	case PathFromEntry:
		return 5
	case PathTopLevel:
		return 4
	case PathTruncated:
		return 3
	case PathTestOnly:
		return 2
	}
	return 1
}

func stronger(a, b pathResult) bool {
	switch {
	case stateRank(a.state) != stateRank(b.state):
		return stateRank(a.state) > stateRank(b.state)
	case a.tier != b.tier:
		return a.tier < b.tier
	case a.confidence.Rank() != b.confidence.Rank():
		return a.confidence.Rank() > b.confidence.Rank()
	case len(a.hops) != len(b.hops):
		return len(a.hops) < len(b.hops)
	case a.target.ref.File != b.target.ref.File:
		return a.target.ref.File < b.target.ref.File
	}
	return a.target.ref.Line < b.target.ref.Line
}

func pathDetail(r pathResult) string {
	switch r.state {
	case PathFromEntry:
		return fmt.Sprintf("a call path from a %s entry point: %d call edge(s), then the call into the vulnerable "+
			"symbol, bound by its qualifier (never proven, so never exact)", r.entryKind, len(r.hops)-2)
	case PathTopLevel:
		return "the call is at the top level of its file, which runs when the package or module is loaded"
	case PathTestOnly:
		return "reached only from test code"
	case PathTruncated:
		return "the path search stopped at its node budget before reaching this call: unverified, not unreachable"
	}
	return "no path from an entry point the index knows was found. Not proof the code is dead: calls through " +
		"interfaces without a compiler index, callbacks registered at run time, reflection and generated code leave no edge"
}

// pathsBySymbol keeps each symbol's strongest call site and counts the rest
// by state.
func pathsBySymbol(results []pathResult) []CallPath {
	best := map[string]int{}
	others := map[string]map[PathState]int{}
	bump := func(sym string, s PathState) {
		if others[sym] == nil {
			others[sym] = map[PathState]int{}
		}
		others[sym][s]++
	}
	var order []string
	for i, r := range results {
		j, ok := best[r.target.symbol]
		switch {
		case !ok:
			best[r.target.symbol] = i
			order = append(order, r.target.symbol)
		case stronger(r, results[j]):
			bump(r.target.symbol, results[j].state)
			best[r.target.symbol] = i
		default:
			bump(r.target.symbol, r.state)
		}
	}
	sort.Strings(order)
	out := make([]CallPath, 0, len(order))
	for _, sym := range order {
		r := results[best[sym]]
		out = append(out, CallPath{Symbol: sym, State: r.state, EntryKind: r.entryKind, Confidence: r.confidence,
			Hops: r.hops, Detail: pathDetail(r), OtherCallSites: others[sym]})
	}
	return out
}
```

`CallPath.SignatureCheck` refers to `SignatureCheck`. Create `internal/capability/supplychain/signatures.go` now with only the type, so the package builds:

```go
package supplychain

// SignatureCheck is what a dependency signature index says about an
// advisory's symbol in the version this project locks.
type SignatureCheck string
```

Task 15 completes the file.

- [ ] **Step 4: Run them and see them pass**

Run: `T -run 'TestCallPath' ./internal/capability/supplychain/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/callpath.go internal/capability/supplychain/callpath_test.go \
  internal/capability/supplychain/signatures.go
git commit -m "supplychain: find the shortest entry-point call path to a vulnerable call, never above high"
```

---

### Task 14: Attach call paths to findings and print them

**Files:**
- Modify: `internal/capability/supplychain/report.go` (Options, Report, Analyze after the findings sort at :252-270)
- Modify: `internal/capability/supplychain/reach.go:88-101` (`Reachability.CallPaths`)
- Modify: `internal/cli/supplychain.go` (`supplyIndex.CallGraph`, Options, `printFinding`, `printVulns`)
- Create: `internal/cli/supplychain_callpath_test.go`
- Test: `internal/capability/supplychain/callpath_test.go` (append)

- [ ] **Step 1: Write the failing tests**

Append to `callpath_test.go`:

```go
func TestAnalyzeAttachesCallPaths(t *testing.T) {
	graph := &CallGraph{Callables: []Callable{{ID: 1, Name: "main", File: "cmd/main.go", Language: "go", StartLine: 8, EndLine: 14}}}
	loads := 0
	opt := Options{Graph: func(context.Context) (*CallGraph, error) { loads++; return graph, nil }}
	rep := analyzeFixture(t, fixtureIndex(), map[string]string{
		"r.json": osv("T-REFERENCED", "Go", "github.com/spf13/cobra", "SEMVER", anyVersion,
			`"ecosystem_specific": {"imports": [{"path": "github.com/spf13/cobra", "symbols": ["ExactArgs"]}]}`),
	}, opt)
	paths := findingFor(t, rep, "T-REFERENCED").Reachability.CallPaths
	if len(paths) != 1 || paths[0].State != PathFromEntry || paths[0].EntryKind != EntryMain ||
		paths[0].Confidence != model.ConfidenceMedium || len(paths[0].Hops) != 2 {
		t.Fatalf("call paths = %+v; want main -> cobra.ExactArgs at medium (the fixture's reference is unmarked)", paths)
	}
	if !rep.PathSearch.Ran || loads != 1 {
		t.Errorf("path search ran %v, graph loaded %d time(s)", rep.PathSearch.Ran, loads)
	}

	loads = 0
	rep = analyzeFixture(t, fixtureIndex(), map[string]string{
		"n.json": osv("T-NOT-IMPORTED", "Go", "example.com/never", "SEMVER", anyVersion, ""),
	}, opt)
	if loads != 0 || rep.PathSearch.Ran {
		t.Errorf("with no reference to walk to, the graph was loaded %d time(s)", loads)
	}
}
```

`internal/cli/supplychain_callpath_test.go`:

```go
package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestVulnsCallPaths indexes a module whose main reaches vulnlib.Vulnerable in
// three calls, with a dead caller and a caller only a test reaches.
func TestVulnsCallPaths(t *testing.T) {
	root := isolate(t)
	t.Setenv("GRAPHLUME_OSV_DIR", "")
	writeFiles(t, root, map[string]string{
		"go.mod":                           "module example.com/app\n\ngo 1.22\n\nrequire example.com/vulnlib v1.2.0\n",
		"cmd/app/main.go":                  "package main\n\nimport \"example.com/app/internal/flow\"\n\nfunc main() {\n\tflow.Handle()\n}\n",
		"internal/flow/flow.go":            "package flow\n\nimport \"example.com/vulnlib\"\n\nfunc Handle() {\n\tprocess()\n}\n\nfunc process() {\n\tdo()\n}\n\nfunc do() {\n\tvulnlib.Vulnerable()\n}\n",
		"internal/dead/dead.go":            "package dead\n\nimport \"example.com/vulnlib\"\n\nfunc unusedHelper() {\n\tvulnlib.Vulnerable()\n}\n",
		"internal/onlytest/helper.go":      "package onlytest\n\nimport \"example.com/vulnlib\"\n\nfunc helper() {\n\tvulnlib.Vulnerable()\n}\n",
		"internal/onlytest/helper_test.go": "package onlytest\n\nimport \"testing\"\n\nfunc TestHelper(t *testing.T) {\n\thelper()\n}\n",
	})
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	dir := advisoryDir(t, map[string]string{"v.json": osvDoc("T-VULN", "Go", "example.com/vulnlib", everyVersion,
		`"ecosystem_specific": {"imports": [{"path": "example.com/vulnlib", "symbols": ["Vulnerable"]}]}`)})

	out, err := run(t, root, "--json", "vulns", "--advisories", dir)
	if err != nil {
		t.Fatalf("vulns: %v\n%s", err, out)
	}
	var doc struct {
		Findings []struct {
			Reachability struct {
				CallPaths []struct {
					Symbol     string         `json:"symbol"`
					State      string         `json:"state"`
					EntryKind  string         `json:"entry_kind"`
					Confidence string         `json:"confidence"`
					Other      map[string]int `json:"other_call_sites"`
					Signature  string         `json:"signature_check"`
					Hops       []struct {
						Symbol string `json:"symbol"`
					} `json:"hops"`
				} `json:"call_paths"`
			} `json:"reachability"`
		} `json:"findings"`
		PathSearch struct {
			Ran       bool `json:"ran"`
			Truncated bool `json:"truncated"`
		} `json:"path_search"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Findings) != 1 {
		t.Fatalf("decode: %v, %d finding(s)\n%s", err, len(doc.Findings), out)
	}
	paths := doc.Findings[0].Reachability.CallPaths
	if len(paths) != 1 {
		t.Fatalf("call paths = %+v, want one for example.com/vulnlib.Vulnerable", paths)
	}
	p := paths[0]
	var hops []string
	for _, h := range p.Hops {
		hops = append(hops, h.Symbol)
	}
	if p.State != "reachable_from_entry_point" || p.EntryKind != "main" || p.Confidence != "high" ||
		strings.Join(hops, " ") != "main Handle process do example.com/vulnlib.Vulnerable" {
		t.Errorf("path = %+v (hops %v), want main..do at high, never exact", p, hops)
	}
	if p.Other["test_only"] != 1 || p.Other["no_entry_path_found"] != 1 {
		t.Errorf("other call sites = %v, want one test-only and one with no entry path", p.Other)
	}
	if !doc.PathSearch.Ran || doc.PathSearch.Truncated {
		t.Errorf("path search = %+v", doc.PathSearch)
	}

	text, _ := run(t, root, "vulns", "--advisories", dir)
	if want := "call path (high, from main): main (cmd/app/main.go:5) -> Handle (internal/flow/flow.go:5) -> " +
		"process (internal/flow/flow.go:9) -> do (internal/flow/flow.go:13) -> " +
		"example.com/vulnlib.Vulnerable (internal/flow/flow.go:14)"; !strings.Contains(text, want) {
		t.Errorf("text lacks %q:\n%s", want, text)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `T -run TestAnalyzeAttachesCallPaths ./internal/capability/supplychain/ ; T -run TestVulnsCallPaths ./internal/cli/`

Expected:
- The first FAILS to build with `unknown field Graph in struct literal of type Options`.
- The second FAILS with `call paths = [], want one for example.com/vulnlib.Vulnerable`. Today the report names the reference and no path.

- [ ] **Step 3: Implement**

`reach.go`, in `Reachability` after `Importers`:

```go
	// CallPaths is, per vulnerable symbol, the strongest path from an entry
	// point to a call of it (callpath.go). Go and PyPI findings only.
	CallPaths []CallPath `json:"call_paths,omitempty"`
```

`report.go`:

- Add `PathSearch PathSearch `json:"path_search"`` to `Report`.
- Add to `Options`:

```go
	// Graph loads the call graph for path search. It is called only when a
	// finding has a symbol reference to walk to; nil skips the search.
	Graph func(context.Context) (*CallGraph, error)
	// MaxPathNodes bounds the search; zero is DefaultMaxPathNodes.
	MaxPathNodes int
```

In `Analyze`, initialise `rep.PathSearch = PathSearch{EntryPoints: map[string]int{}, Notes: []string{}}`. Immediately after the `sort.SliceStable(rep.Findings, …)` block, add:

```go
	if err := attachCallPaths(ctx, &rep, opt); err != nil {
		return rep, err
	}
```

Add:

```go
// pathEcosystems are those whose symbol references are calls bound by
// qualifier: Go and Python. A Rust `use` is not a call.
var pathEcosystems = map[deps.Ecosystem]bool{deps.EcosystemGo: true, deps.EcosystemPyPI: true}

func attachCallPaths(ctx context.Context, rep *Report, opt Options) error {
	var targets []pathTarget
	for i, f := range rep.Findings {
		if !pathEcosystems[f.Package.Ecosystem] {
			continue
		}
		for _, ref := range f.Reachability.SymbolReferences {
			targets = append(targets, pathTarget{symbol: ref.Symbol, ref: ref, finding: i})
		}
	}
	switch {
	case opt.Graph == nil:
		rep.PathSearch.Notes = append(rep.PathSearch.Notes, "no call graph was given, so no call path was searched")
		return nil
	case len(targets) == 0:
		rep.PathSearch.Notes = append(rep.PathSearch.Notes, "no Go or Python finding has a symbol reference to walk to")
		return nil
	}
	g, err := opt.Graph(ctx)
	if err != nil {
		return err
	}
	results, search := findCallPaths(ctx, g, targets, opt.MaxPathNodes)
	rep.PathSearch = search
	byFinding := map[int][]pathResult{}
	for _, r := range results {
		byFinding[r.target.finding] = append(byFinding[r.target.finding], r)
	}
	for i, rs := range byFinding {
		rep.Findings[i].Reachability.CallPaths = pathsBySymbol(rs)
	}
	return nil
}
```

`internal/cli/supplychain.go`. Add the imports `"path/filepath"`, `".../internal/capability"` and `".../pkg/model"` if absent. Then add:

```go
// CallGraph reads the definitions and CALLS/EXPOSES edges a call-path search
// walks. Analyze asks for it only when a finding has a reference to walk to.
func (x *supplyIndex) CallGraph(ctx stdctx.Context) (*supplychain.CallGraph, error) {
	files, err := x.reg.Files(ctx, x.runID)
	if err != nil {
		return nil, err
	}
	fileOf := make(map[int64]model.File, len(files))
	for _, f := range files {
		fileOf[f.ID] = f
	}
	symbols, err := x.reg.Symbols(ctx, x.runID)
	if err != nil {
		return nil, err
	}
	g := &supplychain.CallGraph{}
	for _, s := range symbols {
		if s.Kind != model.KindFunction && s.Kind != model.KindMethod {
			continue
		}
		f := fileOf[s.FileID]
		p := filepath.ToSlash(f.Path)
		g.Callables = append(g.Callables, supplychain.Callable{
			ID: s.ID, Name: s.Name, File: p, Language: f.Language,
			StartLine: s.Range.Start.Line, EndLine: s.Range.End.Line,
			Exported: s.Exported, InTest: capability.IsTestPath(p),
		})
	}
	edges, err := x.reg.Edges(ctx, x.runID)
	if err != nil {
		return nil, err
	}
	for _, e := range edges {
		if e.Kind == model.EdgeCalls || e.Kind == model.EdgeExposes {
			g.Edges = append(g.Edges, supplychain.CallEdge{Src: e.SrcID, Dst: e.DstID, Kind: e.Kind, Confidence: e.Confidence})
		}
	}
	external, err := x.reg.ExternalReferences(ctx, x.runID)
	if err != nil {
		return nil, err
	}
	g.ExternalMarked = external > 0
	return g, nil
}
```

In RunE, bind `idx := &supplyIndex{reg: s.reg, runID: s.runID, lines: map[string][]string{}}`, pass `idx` to `Analyze`, and add `Graph: idx.CallGraph` to the Options.

Add:

```go
func formatCallPath(p supplychain.CallPath) string {
	hops := make([]string, 0, len(p.Hops))
	for _, h := range p.Hops {
		hops = append(hops, fmt.Sprintf("%s (%s:%d)", h.Symbol, h.File, h.Line))
	}
	switch p.State {
	case supplychain.PathFromEntry, supplychain.PathTestOnly:
		return fmt.Sprintf("call path (%s, from %s): %s", p.Confidence, p.EntryKind, strings.Join(hops, " -> "))
	case supplychain.PathTopLevel:
		return fmt.Sprintf("call path (%s, top level): %s", p.Confidence, strings.Join(hops, " -> "))
	}
	return fmt.Sprintf("call path to %s: %s — %s", p.Symbol, p.State, p.Detail)
}
```

In `printFinding`, after the symbol-reference lines:

```go
	for _, p := range r.CallPaths {
		fmt.Fprintf(out, "    %s\n", formatCallPath(p))
		if len(p.OtherCallSites) > 0 {
			var parts []string
			for state, n := range p.OtherCallSites {
				parts = append(parts, fmt.Sprintf("%d %s", n, state))
			}
			sort.Strings(parts)
			fmt.Fprintf(out, "      other call sites: %s\n", strings.Join(parts, ", "))
		}
	}
```

In `printVulns`, after the coverage loop:

```go
	if ps := rep.PathSearch; ps.Ran {
		fmt.Fprintf(out, "  call paths: %d definition(s) visited of a %d budget, entry points %v\n", ps.Visited, ps.MaxNodes, ps.EntryPoints)
	}
	for _, n := range rep.PathSearch.Notes {
		fmt.Fprintf(out, "  call paths: %s\n", n)
	}
```

- [ ] **Step 4: Run them and see them pass**

Run: `T ./internal/capability/supplychain/ && T -run 'TestVulnsCallPaths|TestSupplyChainCommands' ./internal/cli/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/report.go internal/capability/supplychain/reach.go \
  internal/capability/supplychain/callpath_test.go internal/cli/supplychain.go internal/cli/supplychain_callpath_test.go
git commit -m "vulns: show the entry-point call path to each referenced vulnerable symbol"
```

---

### Task 15: Optional confirmation from Lane D's deps.db

**15a: the capability side.** This sub-task has no dependency on Lane D.

**Files:** Modify `internal/capability/supplychain/signatures.go`, `report.go` (Options, `attachCallPaths`). Test: `callpath_test.go`.

- [ ] **Step 1: Write the failing test**

```go
type fakeSignatures map[string]SignatureCheck

func (f fakeSignatures) Declares(_ context.Context, _ deps.Ecosystem, importPath, version, symbol string) (SignatureCheck, error) {
	return f[importPath+"@"+version+"#"+symbol], nil
}

func TestCallPathsCarryTheSignatureCheck(t *testing.T) {
	graph := &CallGraph{Callables: []Callable{{ID: 1, Name: "main", File: "cmd/main.go", Language: "go", StartLine: 8, EndLine: 14}}}
	adv := map[string]string{"r.json": osv("T-REFERENCED", "Go", "github.com/spf13/cobra", "SEMVER", anyVersion,
		`"ecosystem_specific": {"imports": [{"path": "github.com/spf13/cobra", "symbols": ["ExactArgs"]}]}`)}
	load := func(context.Context) (*CallGraph, error) { return graph, nil }

	rep := analyzeFixture(t, fixtureIndex(), adv, Options{Graph: load,
		Signatures: fakeSignatures{"github.com/spf13/cobra@v1.8.0#ExactArgs": SignatureFound}})
	if got := findingFor(t, rep, "T-REFERENCED").Reachability.CallPaths[0].SignatureCheck; got != SignatureFound {
		t.Errorf("with deps.db: %q, want %q", got, SignatureFound)
	}
	rep = analyzeFixture(t, fixtureIndex(), adv, Options{Graph: load})
	if got := findingFor(t, rep, "T-REFERENCED").Reachability.CallPaths[0].SignatureCheck; got != SignatureUnavailable {
		t.Errorf("without deps.db: %q, want %q", got, SignatureUnavailable)
	}
}
```

Add the `deps` import to callpath_test.go if absent.

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestCallPathsCarryTheSignatureCheck ./internal/capability/supplychain/`

Expected: FAIL to build with `unknown field Signatures` and `undefined: SignatureFound`.

- [ ] **Step 3: Implement**

Replace `signatures.go` with:

```go
package supplychain

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
)

// SignatureCheck is what a dependency signature index says about an
// advisory's symbol in the version this project locks. It is a confirmation
// only: it never changes a state, and an absent symbol clears nothing.
type SignatureCheck string

const (
	SignatureFound       SignatureCheck = "declared_in_locked_version"
	SignatureAbsent      SignatureCheck = "not_declared_in_locked_version"
	SignatureNotIndexed  SignatureCheck = "version_not_indexed"
	SignatureUnavailable SignatureCheck = "deps_db_unavailable"
)

// SignatureIndex reads a dependency's exported signatures at a version from
// files already on this machine (Lane D's .graphlume/deps.db). It never
// downloads and never runs a build.
type SignatureIndex interface {
	Declares(ctx context.Context, eco deps.Ecosystem, importPath, version, symbol string) (SignatureCheck, error)
}
```

`report.go`, add to `Options`:

```go
	// Signatures confirms an advisory's symbol exists in the locked version;
	// nil leaves every check deps_db_unavailable.
	Signatures SignatureIndex
```

At the end of `attachCallPaths`, before `return nil`:

```go
	for i := range rep.Findings {
		f := &rep.Findings[i]
		for j := range f.Reachability.CallPaths {
			p := &f.Reachability.CallPaths[j]
			p.SignatureCheck = SignatureUnavailable
			dot := strings.LastIndex(p.Symbol, ".")
			switch {
			case opt.Signatures == nil || dot <= 0:
			case f.Package.Version == "":
				p.SignatureCheck = SignatureNotIndexed
			default:
				check, err := opt.Signatures.Declares(ctx, f.Package.Ecosystem, p.Symbol[:dot], f.Package.Version, p.Symbol[dot+1:])
				if err != nil {
					rep.PathSearch.Notes = append(rep.PathSearch.Notes, "deps.db could not be read: "+err.Error())
					continue
				}
				p.SignatureCheck = check
			}
		}
	}
```

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/capability/supplychain/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capability/supplychain/signatures.go internal/capability/supplychain/report.go internal/capability/supplychain/callpath_test.go
git commit -m "supplychain: confirm a path's vulnerable symbol against a signature index when one is given"
```

**15b: the CLI adapter.** Precondition: Lane D is merged.

Before writing, run `go doc ./internal/deps`. Lane D's roadmap (docs/plans/2026-11-26-v1.1.0-release-roadmap.md §5b) specifies a read-only query path over `.graphlume/deps.db`. The adapter below uses `deps.OpenReadOnly(path) (*deps.DB, error)` and `(*DB).HasSymbol(ctx, ecosystem, importPath, version, symbol string) (found, indexed bool, err error)`.

If the merged names differ, use the merged names inside `openSignatures` only. The `depsSymbolReader` seam and the test do not change.

**Files:** Create `internal/cli/supplychain_depsdb.go` and `internal/cli/supplychain_depsdb_test.go`. Modify the `Analyze` Options in RunE.

- [ ] **Step 1: Write the failing test**

```go
package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
)

type fakeDepsReader struct {
	found, indexed bool
	err            error
}

func (f fakeDepsReader) HasSymbol(context.Context, string, string, string, string) (bool, bool, error) {
	return f.found, f.indexed, f.err
}

func TestDepsSignaturesMapsEveryAnswer(t *testing.T) {
	cases := []struct {
		r    fakeDepsReader
		want supplychain.SignatureCheck
	}{
		{fakeDepsReader{found: true, indexed: true}, supplychain.SignatureFound},
		{fakeDepsReader{indexed: true}, supplychain.SignatureAbsent},
		{fakeDepsReader{}, supplychain.SignatureNotIndexed},
		{fakeDepsReader{err: errors.New("locked")}, supplychain.SignatureUnavailable},
	}
	for _, tc := range cases {
		got, _ := depsSignatures{r: tc.r}.Declares(context.Background(), deps.EcosystemGo, "example.com/x", "v1.0.0", "F")
		if got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.r, got, tc.want)
		}
	}
	if idx, closeFn := openSignatures(t.TempDir()); idx != nil {
		closeFn()
		t.Error("a repository with no deps.db produced a signature index")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestDepsSignaturesMapsEveryAnswer ./internal/cli/`. Expected: FAIL to build with `undefined: depsSignatures` and `openSignatures`.

- [ ] **Step 3: Implement**

`internal/cli/supplychain_depsdb.go`:

```go
package cli

import (
	stdctx "context"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
	depsdb "github.com/satyendrakumarsingh/graphlume/internal/deps"
)

// depsSymbolReader is the one read vulns needs from deps.db.
type depsSymbolReader interface {
	HasSymbol(ctx stdctx.Context, ecosystem, importPath, version, symbol string) (found, indexed bool, err error)
}

// depsSignatures adapts deps.db to supplychain.SignatureIndex.
type depsSignatures struct{ r depsSymbolReader }

func (d depsSignatures) Declares(ctx stdctx.Context, eco deps.Ecosystem, importPath, version, symbol string) (supplychain.SignatureCheck, error) {
	found, indexed, err := d.r.HasSymbol(ctx, string(eco), importPath, version, symbol)
	switch {
	case err != nil:
		return supplychain.SignatureUnavailable, err
	case !indexed:
		return supplychain.SignatureNotIndexed, nil
	case found:
		return supplychain.SignatureFound, nil
	}
	return supplychain.SignatureAbsent, nil
}

// openSignatures opens the project's deps.db read-only, never filling it:
// vulns reads what is already there. No file is a nil index, and every path
// says deps_db_unavailable.
func openSignatures(root string) (supplychain.SignatureIndex, func()) {
	db, err := depsdb.OpenReadOnly(filepath.Join(root, IndexDir, "deps.db"))
	if err != nil {
		return nil, func() {}
	}
	return depsSignatures{r: db}, func() { _ = db.Close() }
}
```

In RunE, before `Analyze`, add:

```go
			signatures, closeSignatures := openSignatures(g.Config().RepoRoot)
			defer closeSignatures()
```

Add `Signatures: signatures` to the Options. In `TestVulnsCallPaths`, assert `p.Signature == "deps_db_unavailable"`: the fixture has no deps.db.

- [ ] **Step 4: Run it and see it pass**

Run: `T -run 'TestDepsSignatures|TestVulnsCallPaths' ./internal/cli/`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/supplychain_depsdb.go internal/cli/supplychain_depsdb_test.go internal/cli/supplychain.go \
  internal/cli/supplychain_callpath_test.go
git commit -m "vulns: confirm call-path symbols against deps.db when it exists, read-only"
```

---

### Task 16: MCP vulns accepts exit 2 and summarises honestly

**Files:**
- Modify: `internal/mcp/reports.go:443-495` (`reportVulns`), `internal/mcp/tools.go:333-337` (description)
- Test: `internal/mcp/reports_test.go`

- [ ] **Step 1: Write the failing test**

```go
// TestVulnsReportsUnusableAdvisoryData: the CLI exits 2 with a full JSON
// document when the advisory data is missing or stale. The tool must show
// that report, not "exited without a report".
func TestVulnsReportsUnusableAdvisoryData(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sec"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sec", "osv.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeReports{out: map[string]ReportOutput{
		"vulns|json": {Stdout: []byte(`{"checked": true, "advisory_data": {"status": "stale_db"}, "findings": []}`), ExitCode: 2},
		"vulns":      {Stdout: []byte("ADVISORY DATA CANNOT SUPPORT A CLEAN RESULT (stale_db)\n"), ExitCode: 2},
	}}
	fs := newFullServer(t, seedChain, withReports(f), withRepoRoot(root))
	_, text, isErr := reportResult(t, fs, "vulns", map[string]any{"advisories": []string{"sec/osv.json"}})
	if isErr {
		t.Fatalf("exit 2 was treated as a failure:\n%s", text)
	}
	if !strings.Contains(text, "stale_db") || !strings.Contains(text, "not a clean result") {
		t.Errorf("the summary does not say the data is stale:\n%s", text)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestVulnsReportsUnusableAdvisoryData ./internal/mcp/`

Expected: FAIL with `exit 2 was treated as a failure: … The command exited without a report.`

- [ ] **Step 3: Implement**

In `reportVulns`'s `reportRun`, add `accept: []int{2}, // vulns: advisory data missing or stale; the report is still printed`. Replace `summary` with:

```go
		summary: func(raw json.RawMessage) (string, string) {
			m := jsonFields(raw)
			// checked:false is either no advisories at all (the ungated
			// case, which Task 3 marks "no advisories were given") or
			// advisories named but unusable; both carry missing_db.
			if _, has := m["checked"]; has && !jsonBool(m, "checked") {
				if strings.Contains(string(m["advisory_data"]), "no advisories were given") {
					return fmt.Sprintf("No advisories were given, so nothing was checked. %d declared dependency(ies) would be.",
						jsonInt(m, "declared_dependencies")), ""
				}
				return "The advisories named could not be used (missing_db): nothing was checked, and this is not a clean result.", ""
			}
			if status := jsonString(jsonFields(m["advisory_data"]), "status"); status != "" && status != "ok" {
				return fmt.Sprintf("Advisory data is %s, so this is not a clean result: read advisory_data before acting on the findings.", status), ""
			}
			return "Declared dependencies and the packages their lockfiles record, checked against the advisories you " +
				"supplied, with what the index shows about their use and, where a symbol is referenced, the call path to it.", ""
		},
```

In `tools.go:333-337`, change the `vulns` description's first sentence to "Check the declared dependencies, and the packages their lockfiles record, against OSV-format advisories you supply…". Append: "Missing or stale advisory data is reported as such (advisory_data.status), never as a clean result."

- [ ] **Step 4: Run it and see it pass**

Run: `T ./internal/mcp/`. Expected: PASS, including `TestVulnsOnlyReadsAdvisoriesInsideTheRepository` and `docs_reference_test.go`. If the docs test compares the description, update `docs/reference/mcp-tools.md:77` and `:651` in this commit to the same words.

- [ ] **Step 5: Commit**

```bash
git add internal/mcp/reports.go internal/mcp/tools.go internal/mcp/reports_test.go docs/reference/mcp-tools.md
git commit -m "mcp: show vulns reports whose advisory data is missing or stale instead of failing the call"
```

---

### Task 17: User-facing docs and help

**Files:**
- Modify: `internal/cli/supplychain.go:256-311` (`vulns` Long help)
- Modify: `docs/CLI.md:98` (exit-code row), `:1639-1730` (`vulns` section); `docs/NON-GOALS.md:195-207`
- Regenerate: `docs/reference/cli.md` (`scripts/sync-cli-reference.sh`), `llms-full.txt` (`scripts/gen-llms-full.sh`)
- Test: `internal/cli/supplychain_test.go`

- [ ] **Step 1: Write the failing test**

```go
// TestVulnsHelpStatesTheContract: the help is where a CI author reads the
// exit codes and the inputs.
func TestVulnsHelpStatesTheContract(t *testing.T) {
	out, err := run(t, isolate(t), "vulns", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"0  pass", "1  --fail-on found", "2  advisory data", "3  usage", "GRAPHLUME_OSV_DIR",
		"all.zip", "--max-age", "stale_db", "missing_db", "transitive", "pnpm-lock.yaml", "go.sum", "call path"} {
		if !strings.Contains(out, want) {
			t.Errorf("vulns --help does not mention %q", want)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `T -run TestVulnsHelpStatesTheContract ./internal/cli/`. Expected: FAIL, missing `0  pass`, `GRAPHLUME_OSV_DIR` and the rest.

- [ ] **Step 3: Implement**

Rewrite the `vulns` Long help. Keep its existing sections (no network, version status, reachability). Then make these changes.

Replace the `--fail-on` paragraph with:

```
Exit codes:

  0  pass
  1  --fail-on found a finding at its level (or a version it could not compare)
  2  advisory data cannot support a clean result: missing_db (nothing usable was
     read), stale_db (a source's newest record is older than --max-age, default
     7d, or carries no time), incomplete_db (a file could not be read). Missing
     data exits 2 with or without --fail-on; stale or incomplete data exits 2
     under --fail-on when no finding exits 1 first.
  3  usage: a bad flag, value or argument; nothing was checked
```

Add an "Advisories" paragraph:

```
Advisories come from --advisories (files, directories, or OSV <ecosystem>/all.zip
dumps, read in place, entry by entry), or, when that is not given,
GRAPHLUME_OSV_DIR. No configuration file can set them.
```

Add an "Inputs" paragraph:

```
Inputs: declared dependencies, and the transitive closure from go.sum,
package-lock.json, npm-shrinkwrap.json, yarn.lock, pnpm-lock.yaml (6.x and 9.x),
poetry.lock, uv.lock, Cargo.lock and gradle.lockfile. A package only a lockfile
records is "transitive": its use through other dependencies is not visible.
```

Add `transitive` to the reachability table. Add a "Call paths" paragraph:

```
Call paths: for a referenced Go or Python symbol, the report gives the call path
from an entry point (main, init, a route handler, ServeHTTP, then exported API,
then tests) over CALLS edges to the call. Each hop carries its confidence, and a
call path is never above high.
```

In `docs/CLI.md`:
- Replace the line-98 row with `| [`vulns`](#vulns) | 0 pass; 1 `--fail-on` finding; 2 advisory data `missing_db`, `stale_db` or `incomplete_db`; 3 usage error |`.
- In the `vulns` section, add `--max-age` to the flags table, and `.zip` dumps to `--advisories`.
- Add `GRAPHLUME_OSV_DIR`, and an "Advisory data status" subsection with the `advisory_data` JSON shape (`status`, `problems`, `max_age`, `sources[]` with `as_of`, `basis`, `age`, `status`).
- Add the `transitive` state to the reachability table, and a "Per importing package" note on `importers`.
- Add a "Call paths" subsection with a `call_paths` JSON example taken from `TestVulnsCallPaths`, and the `path_search` budget note.
- Replace the "three standing caveats" paragraph: the first caveat now states the lockfile closure.

In `docs/NON-GOALS.md:195-207`:
- Replace "It examines **declared** dependencies only … not a replacement for the scanner." with: "It examines declared dependencies and the packages the lockfiles beside them record, reporting a lockfile-only package as `transitive`, because whether other dependencies call its vulnerable code is not visible to this index."
- Keep the "manifests, not lock files" paragraph, scoped to `deps`: "`deps` reads manifests, not lock files."

Then run:

```bash
scripts/sync-cli-reference.sh && scripts/gen-llms-full.sh
```

- [ ] **Step 4: Run it and see it pass**

Run: `T -run 'TestVulnsHelpStatesTheContract' ./internal/cli/ && T ./internal/mcp/ && git diff --stat docs/reference/cli.md llms-full.txt`

Expected: PASS, and both generated files changed.

- [ ] **Step 5: Commit**

```bash
git add internal/cli/supplychain.go internal/cli/supplychain_test.go docs/CLI.md docs/reference/cli.md docs/NON-GOALS.md llms-full.txt
git commit -m "docs: vulns exit codes, advisory data status, lockfile closure, archives and call paths"
```

---

### Task 18: CHANGELOG

**Files:**
- Modify: `CHANGELOG.md:8` (`## [Unreleased]`, append a subsection after `### Semantic search (opt-in)` and its bullets)

- [ ] **Step 1: Write the failing check**

Run: `grep -n 'GRAPHLUME_OSV_DIR\|stale_db' CHANGELOG.md`. Expected: no output.

- [ ] **Step 2: Confirm it fails**

The command exits 1: the change is unrecorded.

- [ ] **Step 3: Implement**

Insert after the `### Semantic search (opt-in)` bullets:

```markdown
### Vulnerability reachability (`vulns`)
- **Fails closed.** Advisory data that is missing (`missing_db`: a path that is not there, a directory of JSON that is not OSV, a named empty array), stale (`stale_db`: a source whose newest OSV `modified` is older than `--max-age`, default `7d`, or carries no time) or incomplete (`incomplete_db`: an unreadable file) is never a clean result. `--json` carries it as `advisory_data` with each source's `as_of`, `basis` and `age`.
- **Exit codes:** 0 pass, 1 `--fail-on` finding, 2 advisory data missing, stale or incomplete, 3 usage error. Previously usage errors, unreadable advisories and findings all exited 1. A missing or empty `--advisories` path now exits 2. Under `--json` a failing gate no longer prints a second JSON document after the report.
- OSV `<ecosystem>/all.zip` dumps are read in place, entry by entry, with bounds on entry size, entry count and total size, and entry names that leave the archive are refused and listed. `GRAPHLUME_OSV_DIR` names an advisory directory when `--advisories` is not given; the flag wins outright, and no configuration file can set either.
- The transitive closure is examined: `go.sum`, `package-lock.json` (v1 to v3), `npm-shrinkwrap.json`, `yarn.lock`, `pnpm-lock.yaml` (6.x, 9.x), `poetry.lock`, `uv.lock`, `Cargo.lock` and `gradle.lockfile`. A package only a lockfile records is in the new `transitive` state, which fails `--fail-on imported`. `pnpm-lock.yaml` also pins a declared range, for `vulns` and `sbom`. `sbom` itself still lists declared dependencies only.
- An npm import counts only for the `package.json` that governs it; inside a workspace, a hoisted import of another member's dependency is labelled `workspace-hoist`. Each finding lists `importers`, one reachability state per importing package.
- **Call paths.** For a referenced Go or Python symbol, `call_paths` gives the shortest path from an entry point (`main`, `init`, a route handler, `ServeHTTP`, then exported Go API, then tests) over `CALLS` edges to the call, with each hop's kind and confidence, and the other call sites counted by state (`test_only`, `no_entry_path_found`, `top_level`, `search_truncated`). The last hop is matched by qualifier, so a path is never above `high`. The search has a node budget, and when it runs out the report says so. Where `.graphlume/deps.db` exists, each path says whether the symbol is declared in the locked version.
- The JSON key `advisories_naming_no_declared_dependency` keeps its name for the Studio and now counts advisories naming no dependency examined, declared or lockfile-recorded. The first standing caveat now describes the lockfile closure.
```

- [ ] **Step 4: Run it and see it pass**

Run: `grep -c 'stale_db' CHANGELOG.md`. Expected: `1` or more.

- [ ] **Step 5: Commit**

```bash
git add CHANGELOG.md
git commit -m "changelog: vulns fails closed, reads archives and the lockfile closure, and shows call paths"
```

---

### Task 19: Verification

**Files:**
- Create: `internal/capability/supplychain/callpath_bench_test.go`, `internal/capability/supplychain/archive_bench_test.go`

- [ ] **Step 1: Write the benchmarks**

```go
package supplychain

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// BenchmarkFindCallPaths: 100,000 definitions, 400,000 edges, 200 targets of
// which half are unreachable, so every tier and floor runs. Budget: 500 ms/op.
func BenchmarkFindCallPaths(b *testing.B) {
	const n = 100_000
	g := &CallGraph{ExternalMarked: true}
	for i := int64(1); i <= n; i++ {
		g.Callables = append(g.Callables, Callable{ID: i, Name: fmt.Sprintf("f%d", i),
			File: fmt.Sprintf("p%d/f.go", i%500), Language: "go", StartLine: int(i), EndLine: int(i)})
		for k := int64(1); k <= 4; k++ {
			if dst := (i*7+k*13)%(n/2) + 1; dst != i {
				g.Edges = append(g.Edges, CallEdge{Src: i, Dst: dst, Kind: model.EdgeCalls, Confidence: model.ConfidenceHigh})
			}
		}
	}
	g.Callables[0].Name = "main"
	var targets []pathTarget
	for i := 0; i < 200; i++ {
		id := int64(i*499 + 1)
		targets = append(targets, vulnCall(g.Callables[id-1].File, int(id)))
	}
	b.ResetTimer()
	for b.Loop() {
		findCallPaths(context.Background(), g, targets, 0)
	}
}
```

```go
package supplychain

import (
	"fmt"
	"path/filepath"
	"testing"
)

// BenchmarkLoadAdvisoriesZip: one all.zip of 20,000 records against the same
// records unpacked. Budget: the archive is no slower than 1.2x the directory
// and under 2 s/op.
func BenchmarkLoadAdvisoriesZip(b *testing.B) {
	records := map[string]string{}
	for i := 0; i < 20_000; i++ {
		id := fmt.Sprintf("GO-%05d", i)
		records[id+".json"] = osv(id, "Go", fmt.Sprintf("example.com/m%d", i), "SEMVER", anyVersion, "")
	}
	dir := b.TempDir()
	writeZip(b, filepath.Join(dir, "Go", "all.zip"), records)
	unpacked := writeAdvisories(b, records)
	b.Run("zip", func(b *testing.B) {
		for b.Loop() {
			if _, err := LoadAdvisories([]string{dir}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("dir", func(b *testing.B) {
		for b.Loop() {
			if _, err := LoadAdvisories([]string{unpacked}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
```

`writeZip` already takes `testing.TB` (Task 5). Change `writeAdvisories` (fixture_test.go:316) from `t *testing.T` to `t testing.TB`. Every existing caller passes a `*testing.T`, so they all still compile.

- [ ] **Step 2: Unit, race and cross-compile checks**

```bash
PKGS="./internal/capability/supplychain/... ./internal/cli/... ./internal/registry/... ./internal/mcp/..."
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -race -count=1 -p 2 $PKGS
for p in ./internal/capability/supplychain ./internal/cli ./internal/registry ./internal/mcp; do
  GOOS=windows go vet "$p" && GOOS=windows GOPROXY=off GOFLAGS=-mod=mod go test -c -o /dev/null "$p" || exit 1
done
test -z "$(gofmt -l internal/capability/supplychain internal/cli internal/registry internal/mcp)"
go vet $PKGS
golangci-lint run ./internal/capability/supplychain/... ./internal/cli/... ./internal/registry/... ./internal/mcp/...
```

Expected:
- every test PASSes;
- the Windows vet and test compile succeed;
- `gofmt -l` is empty;
- `go vet` and golangci-lint (`.golangci.yml` v2) report nothing;
- `git grep -n 'nolint' -- internal/capability/supplychain internal/cli/supplychain*.go` shows only the two pre-existing lines (osv.go's `nilerr` and `gosec`, and supplychain.go's two `gosec`).

- [ ] **Step 3: Fuzz**

Run the Task 9 loop (each target with `-fuzztime 30s`), plus `FuzzParseAdvisoryJSON`. Expected: every target PASSes and nothing is written under `testdata/fuzz`.

- [ ] **Step 4: End to end with the built binary**

```bash
S=/private/tmp/claude-502/-Users-satyendra-Documents-AI-TOOLS-graphlume/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad
B=$S/bin/graphlume-ws5; VR=$S/verify/sec/vulnrepo; ADV=$S/verify/sec/adv
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go build -o $B ./cmd/graphlume
cd $VR && $B index && $B resolve
x() { "$@" >/tmp/ws5.out 2>&1; echo "exit=$? :: $*"; }
x $B vulns --advisories $ADV/notosvonly --fail-on affected       # D1: want exit=2
$B --json vulns --advisories $ADV/notosvonly | grep '"status": "missing_db"'
x $B vulns --advisories $ADV/emptyarr.json --fail-on affected    # want exit=2
x $B vulns --advisories $ADV/notref --fail-on affected           # stale (no modified): want exit=2
x $B vulns --advisories $ADV/notref --fail-on affected --max-age 3650d   # still exit=2: no record carries a time
x $B vulns --advisories $ADV/db --fail-on bogus                  # D2: want exit=3
x $B vulns --advisories $ADV/db --limit many                     # want exit=3
x $B vulns --advisories $ADV/nope                                # want exit=2
x $B vulns --advisories $ADV/ziponly                             # D3: want exit=0, GO-2026-0001 read from only.zip
$B --json vulns --advisories $ADV/db | grep -E '"archives_read": 1'
$B --json vulns --advisories $ADV/db | grep -A30 '"example.com/transitive"' | grep '"state": "transitive"'   # D4
$B --json vulns --advisories $ADV/db | grep -B2 -A6 'pnpmw/pnpm-lock.yaml'          # D4: lodash locked 4.17.10
$B --json vulns --advisories $ADV/db | python3 -I -c 'import json,sys; d=json.load(sys.stdin); print([f["reachability"]["state"] for f in d["findings"] if f["package"]["manifest"]=="web1/package.json"])'   # D5: ["not_imported"]
$B --json vulns --advisories $ADV/db | python3 -I -c 'import json,sys; d=json.load(sys.stdin); print([(i["package"],i["state"]) for f in d["findings"] if f["advisory"]=="GO-2026-0001" for i in f["reachability"]["importers"]])'   # D6: cmd/app referenced, pkgb imported
GRAPHLUME_OSV_DIR=$ADV/db $B --json vulns | grep '"advisories_from": "GRAPHLUME_OSV_DIR"'   # D8
```

For D7, rebuild the call-path fixture with the `writeFiles` map from Task 14. Put the same six files under `$S/verify/plan-ws5/callpath`, `git init`, and commit. Then run:

```bash
cd $S/verify/plan-ws5/callpath && $B init && $B index && $B resolve
printf '%s' '{"id":"T-VULN","modified":"'"$(date -u +%Y-%m-%dT%H:%M:%SZ)"'","affected":[{"package":{"ecosystem":"Go","name":"example.com/vulnlib"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"}]}],"ecosystem_specific":{"imports":[{"path":"example.com/vulnlib","symbols":["Vulnerable"]}]}}]}' > /tmp/ws5-vuln.json
$B vulns --advisories /tmp/ws5-vuln.json | grep 'call path (high, from main): main (cmd/app/main.go:5)'
$B --json vulns --advisories /tmp/ws5-vuln.json | grep -E '"test_only": 1|"no_entry_path_found": 1|"confidence": "exact"'
```

Expected:
- every annotated exit code matches;
- each `grep` prints its line;
- the final `grep` prints `test_only` and `no_entry_path_found` and **no** `"confidence": "exact"` line on any path or `vulnerable_call` hop. Edge hops may legitimately be exact; the path confidence must be `high`.

- [ ] **Step 5: Performance**

```bash
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -bench 'BenchmarkFindCallPaths|BenchmarkLoadAdvisoriesZip' -benchmem -count=3 ./internal/capability/supplychain/
```

Budgets:
- `BenchmarkFindCallPaths` ≤ 500 ms/op;
- `BenchmarkLoadAdvisoriesZip/zip` ≤ 2 s/op and ≤ 1.2× `/dir`.

On the repository itself, time `vulns` before and after. Use the hand advisory of docs/CLI.md:1660, cobra with `ExactArgs`, stamped with today's `modified`. Run `time $B vulns --advisories hand.json` against the 90d7c8f binary and the new one. Budget: ≤ 1.5× the 90d7c8f wall time, and under 5 s. The new cost is one Symbols and Edges read plus the BFS, paid only when a finding has a reference.

- [ ] **Step 6: Commit**

```bash
git add internal/capability/supplychain/callpath_bench_test.go internal/capability/supplychain/archive_bench_test.go \
  internal/capability/supplychain/fixture_test.go
git commit -m "supplychain: benchmarks for the call-path search and archive loading"
```

---

## Self-review

**Spec coverage.**

| Requirement | Where |
|---|---|
| Zero usable records is an error with its own exit code. | Task 2: `EvaluateAdvisoryData`, missing per source. Task 3: exit 2 always. |
| Freshness from the newest `modified`, `--max-age` with a documented default, `stale_db`, non-zero under `--fail-on`, never a clean pass. | Task 2 (basis, future skew, unknown age), Task 3 (flag, default `7d`), Task 17 (help) |
| `missing_db` / `stale_db` machine-readable in `--json`. | Task 3: `advisory_data`, a single JSON document |
| Distinct exit codes consistent with `verify` and `doctor`; action.yml checked. | Task 1, Decision 1, File Structure note |
| `.zip`: archive/zip, streamed per entry, size and count bounds, traversal rejected, no extraction; the all.zip layout tested. | Task 5 |
| go.sum (decision recorded), pnpm v6/v9, poetry.lock, uv.lock readers; `transitive` state; fuzz per parser. | Tasks 6-9, Decision 6 |
| npm scoping by nearest manifest, workspaces honoured. | Task 10 |
| Per-importing-package state. | Task 11 |
| Forward walk over CALLS to an `external = 1` reference whose qualifier binds to the vulnerable import; taint engine considered. | Tasks 12-13 (the reason for not reusing `taint.Analyze` is stated there) |
| Path confidence is the minimum over hops, at most high; entry points main, route, exported API, test. | Task 13 |
| deps.db optional, declared dependency, degrades cleanly. | Task 15 (15b gated on Lane D) |
| Shortest path per symbol, hop kind and confidence, budget with a truncated note; 3-hop, dead and test-only fixture. | Tasks 13-14 |
| `GRAPHLUME_OSV_DIR` with documented precedence. | Task 4, Decision 7 |
| Docs and help; CHANGELOG; verification with race, Windows, gofmt, vet, golangci-lint, fuzz, end to end, performance. | Tasks 17, 18, 19 |

**Placeholder scan.** Every code step has complete Go, and no step says TBD, "add error handling" or "similar to Task N".

The one external unknown is Lane D's exported API names. Task 15b confines them to `openSignatures`, and its test uses the `depsSymbolReader` seam. Nothing is skipped, retried or `//nolint`-ed. The two moved `//nolint` lines are pre-existing.

**Type consistency.** These names are used identically across Tasks 2-16:
- the `DataStatus` constants;
- `AdvisoryData.Problems` / `.Sources`;
- `Options.{MaxAge, Now, NPMWorkspaceRoots, Lockfiles, Graph, MaxPathNodes, Signatures}`;
- `Report.{AdvisoryData, Lockfiles, PathSearch}`;
- `Reachability.{Importers, CallPaths}`;
- `SymbolReference.{External, Call}`;
- `pathTarget{symbol, ref, finding}`;
- the `SignatureCheck` constants.

`newImportIndex` gains `workspaces` in Task 10, and its one call site in `Analyze` changes in the same task. `parseAdvisoryJSON`'s second result changes from `bool` to `docKind` in Task 2. Its callers, `readAdvisoryFile`, `readAdvisoryZip` and the existing fuzz target, which ignores it, compile against the new type. `printVulns` gains `from` in Task 4, and its only caller is updated in the same task.

**Rules.**
- No migration.
- No network at scan time: archives, lockfiles and deps.db are local, and nothing runs `go list`.
- No `exact` from a name match: `lastHop` ≤ high, and the path is capped at high.
- An empty result is never presented as clean: `no_entry_path_found` and `search_truncated` say why.
- One logical change per commit.
- Commits carry no attribution line.
