# Development

## Getting set up

**Go 1.26+. Nothing else.** No C compiler, no CGO, no system SQLite.

```bash
git clone https://github.com/sutrakam/graphlume.git && cd graphlume
go build ./... && go test -race ./...
```

If that works you have a complete development environment.

### Building a binary: the grammar tags

Build the binary with `make build` (it writes `bin/graphlume`), or pass the
same tags yourself:

```bash
go build -tags "$(scripts/grammar-tags.sh)" -o graphlume ./cmd/graphlume
```

The tags choose which tree-sitter grammars are compiled in. gotreesitter
carries 206 and embeds all of them unless told otherwise, and four come from
repositories under a copyleft licence: caddy, disassembly and jq (GPL-3.0) and
nim (MPL-2.0). GraphLume is Apache-2.0 and ships none of them.
`scripts/grammar-tags.sh` prints `grammar_subset`, `gotreesitter_no_copyleft`
and one `grammar_subset_<name>` for each grammar in
`internal/grammarset/grammars.tsv`, so a binary built with them holds those 202
grammars and no other: neither the table nor the scanner of the four.

- Every build that produces a binary passes them: the release workflow, the
  container images, CI, `make build` and the scripts under `scripts/`. A new
  build path must too. Add other tags after a comma:
  `-tags "$(scripts/grammar-tags.sh),embedmodel"`.
- `go build ./...`, `go vet ./...` and `go test ./...` work without the tags.
  `internal/grammarset`, the one package that asks gotreesitter which languages
  exist, never returns the four, so an untagged build behaves like a tagged
  one; but its binary still embeds their tables, so do not distribute it.
- `make grammar-check` builds, runs the grammar tests under the tags and runs
  `scripts/release/checkgrammars` on the binary, which fails if it finds the
  table, the scanner or the loader of any of the four. The release runs the
  same check on every binary it built.
- `graphlume version` does not list these tags: every build carries them.
- To add a grammar gotreesitter has gained, read its entry in that module's
  `licenses/grammars.json`, add a line to `grammars.tsv` and regenerate
  `THIRD_PARTY.md` (`graphlume licenses`). `internal/grammarset`'s tests fail
  until a new grammar is either listed or excluded, and on a listed grammar
  whose licence is not permissive.

The zero-CGO constraint is not a stylistic preference — it is a promise that `go
install` works on every platform and that contributors need no toolchain beyond
Go. It shapes the dependency list:

| Dependency | Role | Why this one |
|---|---|---|
| `modernc.org/sqlite` | Storage | Pure-Go SQLite. FTS5 is enabled via a codegen flag but **undocumented**, so a guarantee test pins it per platform |
| `github.com/odvcencio/gotreesitter` | Parsing | 202 of its grammars, no C runtime |
| `github.com/go-git/go-git/v5` | History | In-process git, so no `git` binary is required; when one is present, it is used only to speed up long history walks |
| `github.com/scip-code/scip/bindings/go/scip` | Compiler-backed resolution | SCIP index ingestion |
| `google.golang.org/protobuf` | SCIP wire format | SCIP indexes are protobuf; pulled in by the above |
| `github.com/modelcontextprotocol/go-sdk` | MCP | The protocol `graphlume serve` speaks |
| `github.com/fsnotify/fsnotify` | Watching | |
| `github.com/spf13/cobra` | CLI | |
| `gopkg.in/yaml.v3` | Config | Needed for `dec.KnownFields(true)`, which is what makes an unknown key in repo config a parse error |
| `go.opentelemetry.io/otel` | Observability | Off by default |

`go.mod` also requires `github.com/tree-sitter/go-tree-sitter` and the Go, Java,
Python and TypeScript grammars. Those are **not** the default parsing path —
they back the `cgo_parser` build tag, which needs a C toolchain and is
deliberately excluded from the default matrix. `go.mod` is the authoritative
list; the table above names only the dependencies whose choice needed a reason.

CI proves the promise rather than asserting it: its `build` job compiles all
five release targets (`darwin/amd64`, `darwin/arm64`, `linux/amd64`,
`linux/arm64`, `windows/amd64`) from one runner with `CGO_ENABLED=0`.

New dependencies get pushback, especially ones requiring CGO. `internal/acquire/fs`
implements `.gitignore` semantics in about 250 lines rather than taking a
dependency, and the file explains exactly why — the candidate library models a
flat pattern list, while correct semantics require every rule to remember the
directory of the file it came from.

## Before opening a PR

```bash
scripts/ci-local.sh           # everything the CI workflow runs, in the same order
scripts/ci-local.sh --quick   # lint and the race-detector tests only
```

`scripts/ci-local.sh` mirrors `.github/workflows/ci.yml` step for step and stops
at the first failure, so a green local run is a green CI run. Three of its steps
need what not every machine has: the portal end-to-end tests (Playwright
installed in `tests/portal`), the CGO parser differential (a C compiler) and the
zero-egress gate (a running docker and the pinned model asset, from
`GRAPHLUME_MODEL_ASSET=<file>` or rebuilt from the upstream weights by
`scripts/release/build-model.sh`; the same asset runs the `-tags embedmodel`
tests of the built-in model). Each is skipped with
a notice when its prerequisite is missing, and the run ends by listing what it
skipped; `GRAPHLUME_CI_STRICT=1` makes a skip a failure.

Tests prove the code; they do not prove what a person sees. For any change to
setup, registration, indexing output or the index's lifecycle, also run
`python3 scripts/first-run.py`: it runs GraphLume as a new user would, in a
throwaway home directory and a real terminal, and checks every case in the
[release checklist](operations/release-checklist.md). A case that is not in the
checklist is not covered; add it there and to the script together. The steps, by hand:

```bash
gofmt -l .          # must print nothing
go vet ./...
go vet -tags soak ./tests/soak/...          # go vet ./... cannot see these
go vet -tags perf ./internal/context/...
golangci-lint run
go test -race ./...
```

How CI runs it: the workflow is started by hand (Actions → CI → Run workflow),
never by a push, and its jobs form one chain on Linux (`lint`, then `test`, then
`build`), so the first failure stops everything after it. Two optional inputs add
the full suite on Windows and the slow gates (fuzz, scale, soak, latency and real
repositories). The FTS5 guarantee depends on a per-platform codegen flag, and the
symlink-containment tests take different code paths per OS, so tick the Windows
input for a change that touches either.

The enabled linters and the reason each is on are in `.golangci.yml`. Two worth
knowing: `errcheck`, because unchecked errors hide failures in an indexer, and
`errorlint`, because `%w` wrapping is what lets callers use `errors.Is`/`As`
instead of matching on strings.

`gosec`'s `G204` (subprocess execution) is excluded globally, because subprocess
execution is a core feature rather than an accident: `internal/indexer` runs
third-party SCIP indexers, which run build systems. It is governed by the trust
model in `internal/config` — a repository can never name what gets executed — and
that is enforced by `TestRepoCannotSetExecutionSettings` and the tests in
`internal/indexer`, not by suppressing the linter at every call site.

## The test tiers

Five tiers, each answering a different question. Match the level of scrutiny to
the risk. Three of them are hidden from `go test ./...` by a build tag, which is
the point — and also the hazard, so read "Tagged code rots silently" below before
adding to any of them.

### Test kinds at a glance

`scripts/ci-local.sh` is the one local entry point: it runs what the CI chain
runs, in the same order. The table is for running one kind on its own. Times are
rough, for a laptop with nothing else running; a loaded machine takes two to
three times as long.

| Kind | What it covers | Command | CI job | Rough time |
|---|---|---|---|---|
| Unit | Each package's own tests, beside the code | `go test ./internal/<pkg>/` | `test` (with `-race`), `macos` (`-short`) | seconds to 2 min a package |
| Race | The unit and integration tests under the race detector | `go test -race ./...` (leave `internal/cli` out; run it sharded as `test-cli` does) | `test`, `test-cli` (3 shards) | 25 to 30 min each |
| Integration | Cross-package suites in `tests/` (`tests/integration`, `tests/architecture`, `tests/regression`). A directory, not a build tag: `go test ./...` runs them | `go test ./tests/integration/` | `test`, `macos` | 15 s to 2 min |
| Release gate | Known answers from the December 2026 audit, golden questions, answer sizes, processor time, and an index made by the last release (built from its tag) | `scripts/regression/gate.sh` | `test` | 2 to 5 min |
| Slow (`-tags slow`) | `internal/cli` end-to-end tests behind `skipUnlessSlow`; the default run skips them to stay inside its budget | `go test -tags slow ./internal/cli/` | `test-cli`, `windows` | 20 to 30 min |
| End to end | The built binary on this repository (init, index, resolve, compile, verify, accuracy, docs determinism) and the retrieval benchmark on `fixtures/payment-platform` | the "end-to-end" steps in `scripts/ci-local.sh` | `test` | 3 to 5 min |
| Portal | `graphlume ui` in Chromium through Playwright, at 1280, 1440 and 1920 wide | `make portal-test` | `portal-e2e` | 5 to 10 min |
| Wall-clock parser | Parser time bounds, without the race detector (they skip under it) | the `go test -count=1 -run '...' ./internal/parse/` line in `ci.yml` | `build` | under 1 min |
| CGO parser (`-tags cgo_parser`) | The CGO and pure-Go parsers agree | `CGO_ENABLED=1 go test -tags cgo_parser -run 'Differential\|TestBothBackendsLoadAndParse\|TestCGO' ./internal/parse/` | `cgo-differential` | 2 to 5 min |
| Zero egress | No network connection during index, resolve and serve, every connect traced | `scripts/verify-zero-egress.sh --model-asset <file>` | `zero-egress` | 10 to 20 min |
| Fuzz | Untrusted-input parsers; see Tier 4 | `go test -run=NONE -fuzz=FuzzSplitIdentifier -fuzztime=5m ./internal/search/` | `deep` (on demand) | 5 to 10 min a target |
| Scale | Index and query budgets on generated repositories | `go test ./tests/scale/` | `deep` (on demand, larger sizes) | 1 to 4 min default |
| Soak (`-tags soak`) | Long-running watcher and indexing; see Tier 3 | `go test -tags soak -race ./tests/soak/...` | `deep` (on demand) | 2 min short, 8 min a test in CI |
| Latency (`-tags perf`) | p95 context assembly on a large registry; see Tier 5 | `go test -tags perf -run 'TestP95\|TestCatalogueCacheRemoves' ./internal/context/` | `deep` (on demand) | 10 to 25 min |
| Coverage floors | Each package's own-test coverage against `tests/coverage/ci-floors.txt` | see "Coverage" below | `coverage` | seconds (after `test` and `test-sharded`) |

### Coverage

Every CI run measures coverage in the `test` job (`go test -race
-covermode=atomic`, every package but `internal/cli`, `internal/mcp`,
`internal/parse` and `internal/pipeline`) and in the `test-sharded` jobs: two
for `internal/mcp`, four for `internal/parse` and twelve for
`internal/pipeline`. The `coverage` job joins those profiles, lists each
package's figure in its summary and keeps the joined profile as the `coverage`
artifact for 7 days. `internal/cli` runs sharded without a profile. These
figures credit a package only with its own tests.

`tests/coverage/ci-floors.txt` holds floors for some packages; a run fails when
one of them is more than two points below its floor
(`TestCoverageHoldsTheCIFloors`), so noise never fails it and a real drop does.
A package without a floor is reported and never fails the run. The first floors
were measured on 2026-12-12 without `-race` on 15 packages only (not the whole
repository): together 86.0% of their statements, from 63.4% (`internal/safefile`)
to 100% (`internal/extractver`); `internal/mcp` 85.2%, `internal/store` 78.5%,
`internal/parse` 89.6% (no floor: nine of its test files skip under the race
detector, so its CI figure is lower). To add or raise a
floor, take the figure from a CI run's summary; lower one only with a reason in
the commit. To check a profile by hand:

```bash
go test -covermode=atomic -coverprofile=/tmp/cover.out ./internal/mcp/ ./internal/store/
GRAPHLUME_CI_COVER_PROFILE=/tmp/cover.out go test -count=1 -v -run TestCoverageHoldsTheCIFloors ./tests/coverage/
```

The weekly workflow measures the other way, cross-package (`-coverpkg=./...`:
a function counts as covered when any test in the module ran it), and holds
those figures to `tests/coverage/floors.txt` with no margin. The two files hold
different numbers on purpose: do not copy one into the other.

### Flaky tests

A test that fails only on a loaded machine is a bug in the test or in the
product, never a reason to rerun. In order of likelihood:

- **Background work after return.** A command or server returns while a
  goroutine still writes into `.graphlume`, and `t.TempDir` cleanup fails with
  "directory not empty". Fix the product: the command waits for, or stops, its
  background work before it returns.
- **A wall-clock bound.** Assert on work done rather than elapsed time, scale
  the bound for the race detector (`raceClockScale`, the scale suite's
  `raceFactor`) or by measured machine slowness, or lift a deadline that the
  test is not about (as `capsuleUntimed` does) while one test keeps the real
  deadline. Never raise a timeout without the reason in the commit.
- **Time in the answer.** Two calls straddle a second boundary; leave fields
  such as `age_seconds` out of an equality check.
- **Process-wide state.** Tests that call `parallelTest` must not set
  environment variables, the working directory or package variables
  (`TestParallelTestsTouchNoProcessGlobalState` enforces this in `internal/cli`).

A fix is shown with `-count=20` and `-race -count=5` while something else loads
the machine.

### Tier 1 — unit and integration, with the race detector

```bash
go test -race ./...
```

Runs in every CI run, on Linux, and on Windows when that input is ticked. This
is the tier that must stay fast, so everything slow is deliberately kept out of it.

The race detector is not optional here. Indexing is concurrent by construction —
a bounded worker pool over a concurrent directory walk, writing into a serialised
sink — and a data race in that machinery produces a nondeterministic index rather
than a crash, which is the hardest kind of bug to attribute later.

The FTS5 guarantee test lives in `tests/integration/`. To run it on its own:

```bash
go test -race -v -run 'TestFTS5' ./tests/integration/...
```

It exists because `modernc.org/sqlite` enables FTS5 through an undocumented
codegen flag whose settings are per-platform, which is why the Windows run
matters for any change near storage or search.

### Tier 2 — CGO-free build matrix

```bash
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/graphlume
```

Breaking this breaks `go install` for everyone without a C toolchain, and breaks
cross-compilation. CI cross-compiles every release target this way; run the
CGO-free test pass locally when you touch platform or storage code, since the
race detector, which the CI test job uses, needs CGO.

### Tier 3 — soak

Endurance tests: the failure modes that only appear after a process has been
running for a long time. A watcher that leaks one goroutine per deleted directory
passes every unit test in the repository and dies on a developer's machine after
an afternoon of branch switching.

Every soak file carries the `soak` build tag, so the suite is invisible to `go
test ./...`. That is deliberate: a slow test in the default path is a test people
learn to skip, and a skipped test protects nothing.

```bash
# Short run, before a commit
go test -tags soak -race -v ./tests/soak/...

# A real run
go test -tags soak -timeout 2h ./tests/soak/... -soak.duration=1h
```

`-soak.duration` is the budget for **each** test, not the suite, so wall time is
roughly the duration times the number of tests (currently four). Set `-timeout`
accordingly — Go's default 10-minute test timeout will kill anything longer.

Flags, each with a `GRAPHLUME_SOAK_*` environment equivalent so CI can configure a
run without rewriting the command line:

| Flag | Environment variable | Default |
|---|---|---|
| `-soak.duration` | `GRAPHLUME_SOAK_DURATION` | 30s |
| `-soak.files` | `GRAPHLUME_SOAK_FILES` | 200 |
| `-soak.interval` | `GRAPHLUME_SOAK_INTERVAL` | 3ms |
| `-soak.seed` | `GRAPHLUME_SOAK_SEED` | 1 |

Run with `-v`. Every test logs a resource report — sampled goroutine counts, heap
trend, iterations, events — because **a soak test whose only output is PASS
teaches nothing** about how close the system is to the cliff.

What the four cover:

| Test | Covers |
|---|---|
| `TestWatcherEndurance` | Sustained churn through the watcher, convergence checked after quiesce |
| `TestWatcherDirectoryChurn` | Repeated directory create/delete; asserts watch descriptors are released |
| `TestIndexQueryConcurrencySoak` | Continuous incremental indexing under four concurrent readers |
| `TestRepeatedFullIndexStability` | The same tree indexed N times; digest and resource footprint compared |

House rules for anything added to `tests/soak`:

1. Never touch the real repository. Everything runs against a synthetic tree
   under `t.TempDir()`.
2. Never call `t.Parallel()`. Goroutine counts are process-wide, so a second test
   running alongside makes the leak check meaningless.
3. Sample only after settling. Go's GC is lazy and a returned goroutine is still
   counted for a moment; an unsettled sample produces exactly the flaky failure
   that gets a soak suite deleted.

This suite has already earned its keep. It is what found that foreign keys were
off on 97% of connections — a 30-second concurrent soak produced 1,010 dangling
symbols and 505 orphaned FTS rows.

### Tier 4 — fuzzing

On demand (Actions → CI → Run workflow, with "slow gates" ticked), never blocking a PR.

```bash
go test -fuzz FuzzSplitIdentifier -fuzztime 5m ./internal/search/
go test -fuzz FuzzIgnoreMatcher   -fuzztime 5m ./internal/acquire/fs/
go test -fuzz FuzzParseGo         -fuzztime 5m ./internal/parse/
go test -fuzz FuzzIngest          -fuzztime 5m ./internal/resolve/scip/
go test -fuzz FuzzRedact          -fuzztime 5m ./internal/security/
```

**No count is given here on purpose.** The target list grows faster than this
page does, so get it from the tree rather than from a number someone wrote down:

```bash
grep -rn 'func Fuzz' --include='*.go' .
```

Two mechanics that catch people out:

- `-fuzz` takes **one target at a time**. Go's fuzzer does not run several in one
  invocation, and the argument is a regexp, so `-fuzz FuzzParse` matches more
  than one target in a package that has several.
- Target names are **not unique across packages** — `FuzzParse` exists in
  `internal/analyze/db`, `internal/analyze/deps` and `internal/trace`. Always
  pass the package path.

**Only `FuzzSplitIdentifier` runs in CI** (on demand, `-fuzztime 5m`). Every other
target exists and passes on demand, but nothing schedules it. Treat "the fuzz
suite is green" as a claim about one target unless you ran the rest yourself.

Anything reading untrusted input should have a target. Hostile repositories are
in the threat model, and `FuzzSplitIdentifier` is the pattern to copy: it found a
real Unicode bug (U+0130 is two bytes but folds to the single character "i", so a
byte-length check let noise tokens into the search index) within seconds of first
running. The failing input is committed as a seed, which is what stops the bug
coming back silently.

Corpus entries live under `testdata/` and are committed. Treat a new seed as part
of the fix, not as an artefact.

### Tier 5 — latency gates

On demand, behind the `perf` build tag.

```bash
go test -tags perf -timeout 25m -v -run 'TestP95|TestCatalogueCacheRemoves' ./internal/context/
```

A wall-clock threshold does not belong on the push path. On a shared runner it
eventually fails for reasons unrelated to the commit, and a gate that cries wolf
gets switched off. Building the 94,000-symbol registry these tests need also took
`internal/context` from 26 s to 578 s under `-race`, which is a cost every
unrelated pull request would otherwise have paid.

The CI `lint` job vets the package under the tag on every run, so it always
compiles; the gate itself runs only when the slow gates are requested. See
[performance.md](performance.md#context-assembly-at-scale) for what it measures.

### Tagged code rots silently

`soak`, `perf`, `cgo_parser`, `otel` and `graphlume_nootlp` each hide code from every
default `go build` and `go test`. That is what makes the tiers work, and it is
also how a tagged file stops compiling for weeks without anyone noticing, until
a slow-gate run fails long after the commit that broke it.

CI compensates by vetting the tagged builds explicitly:

```bash
go vet -tags soak ./tests/soak/...
go vet -tags perf ./internal/context/...
go vet -tags otel ./internal/observe/...
```

`cgo_parser` needs a C toolchain; the release workflow builds it for Linux, so
a change to a `cgo_parser` file must be built locally with
`CGO_ENABLED=1 go build -tags cgo_parser ./...` before it is tagged. **Run the
two vets above before pushing a change to any tagged file**: `go vet ./...` will
not tell you.

### A note on `tests/`

`tests/` holds the suites that cross package lines: `tests/architecture`
(layering), `tests/integration`, `tests/scale` and `tests/soak`. Unit tests live
beside the code they test.

`tests/architecture/layering_test.go` is worth knowing about specifically,
because it is [§1 and §4.2](#engineering-rules) executed rather than audited: the domain
core's purity, the Repository adapter's import direction, confinement of the SQL
driver, and the absence of the process-wide cache that violated §4.2. Every
assertion names the clause it enforces, so a failure points at the rule rather
than at a package list.

```bash
go test ./tests/architecture/
```

## The correctness gates

"Error-free" is not shippable. Defects made loud and early is.

| Gate | Catches | How to run |
|---|---|---|
| Race detector on every test | Concurrency bugs in the worker pool and the walker | `go test -race ./...` |
| **Determinism** — index twice, compare digest | Map-iteration order, races, ordering bugs anywhere in the pipeline | `graphlume index --full --digest` twice |
| **Incremental == full re-index** | Incremental updates drifting from ground truth | `TestIncrementalMatchesFullReindex` |
| FTS5 dependency guarantee | `modernc.org/sqlite` silently dropping an undocumented feature | `go test -run TestFTS5 ./tests/integration/...` |
| Graph invariants | Dangling edges, orphans, cross-run edges, unproven `exact` claims | `graphlume doctor --verify-index` |
| Migration tests | Fresh / upgrade / interrupted / edited-migration | `go test ./internal/store/...` |
| Config security tests | Repo-supplied config gaining execution | `go test -run TestRepoCannot ./internal/config/... ./internal/indexer/...` |
| Layering | [§1 and §4.2](#engineering-rules) drifting from the code | `go test ./tests/architecture/` |
| Redaction and path containment | Secrets or escaped paths reaching the index | `go test ./internal/security/...` |
| Fuzzing | Panics and hangs on hostile input | See above |
| CGO-free build matrix | Breaking `go install` for users without a C compiler | `CGO_ENABLED=0 go build ./...` |
| `govulncheck` | Known vulnerabilities in dependencies | CI |

### The determinism gate, in detail

It is the load-bearing one, so it is worth understanding what it actually proves.

Indexing the same tree twice must produce a byte-identical registry digest. If it
does not, something in the pipeline depends on goroutine scheduling, map
iteration order, or filesystem walk order — a class of bug that is close to
undebuggable once it reaches a user.

The digest is designed to make that cheap to detect: rows are read under an
explicit total `ORDER BY` over content columns, autoincrement ids are excluded
outright (edges reference their endpoints by content identity instead), and
timestamps are excluded because `mod_time_unix` differs after a fresh clone of
the same commit.

Crucially, it is verified **both ways**:

- **Stable** across 1, 2, 4 and 8 workers.
- **Sensitive** to a single added symbol.

A digest that never changed would pass the stability half while detecting nothing
at all. Checking only stability is the most natural way to build a gate that
looks green forever and protects nothing.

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
| `GRAPHLUME_ENRICH_LOCK_RETRIES=<n>` | how many times enrichment waits 30 s for the index lock before its import gives up (default 60, half an hour) |

`graphlume doctor --baseline` writes a baseline from these and `--trace-file`;
`--compare-to` fails a CI job on a regression. `scripts/bench/baseline.sh` drives them
on a throwaway clone.

### Prove your check can fail

This is the principle the whole gate list rests on, from `CONTRIBUTING.md`:

> A gate that has only ever been seen passing proves nothing. Where practical,
> prove your check can fail by injecting the defect it's meant to catch — see
> `TestDoctorDetectsDanglingEdges`.

Every gate above has been observed failing on an injected defect, not just
passing. `TestDoctorDetectsDanglingEdges` is the pattern to copy: it deliberately
writes a dangling edge and asserts the invariant check reports it: it is the
test that keeps the other tests honest.

Applied to the smaller cases:

- **Any bug fix** — add a test that fails before your change. If you cannot make
  it fail, you have not found the bug.
- **Parsers and anything reading untrusted input** — add a fuzz target.
- **Anything touching the graph** — `graphlume doctor --verify-index` must still
  pass.
- **Anything security-relevant** — write the test that proves the attack
  *fails*, not just that the happy path works.

## Engineering rules

Code comments cite these rules by number, for example "docs/development.md §4.2".
`tests/architecture` enforces the ones a test can check.

**§1 Layering.** `pkg/model` is the domain core and imports no adapter and no
third-party package. Dependencies point inward: analysis and reporting packages
do not import the packages above them. A port (interface) is declared at its
consumer, and adapters return `pkg/model` types.

**§2 Data access and construction.** SQL lives in `internal/registry`; no
`*sql.DB`, `*sql.Rows` or driver value leaks out of it. Components with
optional settings are built with functional options.

**§3 Single responsibility and one door.** Each package has one job, and each
shared invariant has one entry point. Every command opens the index through
`openWritable` or `openReadOnly` in `internal/cli/opendb.go`, so the schema
version is always asserted. Interfaces are small (interface segregation), and
high-level code depends on ports, not concrete types (dependency inversion).

**§4.1 Cancellation.** Long-running work honours `context.Context`
cancellation and returns promptly.

**§4.2 No package-level mutable state.** Caches and registries are owned by a
value that is passed in, never held in a package-level variable.

**§4.3 Wrapped errors.** Errors returned through a port are wrapped with
context (`fmt.Errorf("...: %w", err)`), so the caller can still match them.

**§4.4 Bounded resources.** Buffers, queues, caches and query results have an
explicit bound, so one degenerate input cannot exhaust memory.

## Package boundaries

```
pkg/model             shared vocabulary. Imports fmt and nothing else.
internal/store        SQLite, migrations, connection policy. The ONLY package
                      that names a database driver.
internal/acquire/fs   discovery, gitignore, hashing.
internal/acquire/git  history, changed paths, recency.
internal/parse        language parsers behind one interface. No database.
internal/analyze      endpoints, SQL access, config reads, dependency
                      manifests. Pure, like parse. Subpackages: api, db,
                      config, deps.
internal/pipeline     concurrency, memory budget, the Sink contract.
internal/registry     the Repository adapter: index runs, atomic swap, digest,
                      invariant gate. Owns SQL; returns pkg/model.
internal/resolve      infer (heuristic), scip + scipimport (compiler-backed).
internal/indexer      detecting, provisioning and running external SCIP
                      indexers. Trust-sensitive: see internal/config.
internal/graph        traversal over the persisted graph.
internal/search       identifier tokenisation for FTS5. Imports no other
                      GraphLume package.
internal/context      retrieve, rank, budget -> one bounded context pack.
internal/capability   query layers over the graph: impact, tests,
                      architecture, runtime. None parses, none writes.
internal/arch         the declared component model and ADR discovery.
internal/compile      task contracts. No model call, no network, no clock.
internal/bench        retrieval-quality scoring against hand-written cases.
internal/trace        reads OTel/Jaeger exports. Correlates nothing itself.
internal/security     secret redaction and path containment.
internal/watch        filesystem events, debounce, reconcile.
internal/mcp          the MCP server.
internal/config       the two-file trust split.
internal/observe      logging, spans, metrics, attribute redaction.
internal/errs         error taxonomy.
internal/langdetect   which grammar reads a file.
internal/lsp          language servers, for `resolve --lsp`.
internal/diffgraph    what changed about the code's facts between two runs.
internal/diffmini     `minimize-diff`: a diff compressed for an agent.
internal/prune        `outline`: signatures without bodies.
internal/edit         rename and move; the only package that writes source.
internal/verify       checks a finished change against its task contract.
internal/policy       the `policy:` block and its rule catalogue.
internal/docs         generated architecture documents.
internal/export       the graph in interchange formats.
internal/report       SARIF and pull-request Markdown.
internal/multirepo    a read-only view across several indexes.
internal/restapi      the agent tools as HTTP and JSON, with OpenAPI.
internal/portal       the read-only web portal.
internal/autorun      the outcome of the last hook-started re-index.
internal/cli          command assembly. Owns no domain logic.
```

**The rule:** adding a language or an analyzer must never require editing the
context engine. If your change does, the interface is wrong — raise it in the
issue before writing code.

None of these is a placeholder: `internal/capability`, `internal/context`,
`internal/indexer` and `internal/security` all ship, and all four are reachable
from the CLI.

**Two import rules are enforced by `tests/architecture/layering_test.go` rather
than by review**, so breaking one fails a test rather than surviving to `main`:

- `pkg/model` imports nothing outside the standard library, and within that only
  `fmt`. Anything it picks up becomes a dependency of every consumer of
  `model.Edge` and `model.Symbol`, which is nearly the whole product.
- The arrow between `internal/registry` and the analysis layer points one way.
  The concrete violation it catches: `internal/registry` importing
  `internal/analyze/deps` to decide whether an import path uses a declared
  dependency. That compiles and works, and gives the storage layer an opinion
  about package managers; a caller-supplied `registry.ImportMatcher` keeps the
  decision with the caller.

See [§1](#engineering-rules) and [architecture.md](architecture.md) for the
statement those tests enforce.

## Adding language support

The highest-value contribution, and deliberately well-bounded.

| Tier | Delivers | Where |
|---|---|---|
| 1 | Symbols, imports, outline | Free for the grammars that infer a usable query; 115 of the 202 grammars have a definition query, and 87 have none (text-searchable only) |
| 1b | A definition query of its own for the language, replacing or adding to the inferred one | `internal/parse/lang_<language>.go`, with a fixture in `fixtures/langs/<language>/` |
| 2 | Cross-file resolution + confidence | `internal/resolve/infer` — but see below |
| 3 | Framework awareness (routes, ORM, config keys) | `internal/analyze/{api,db,config,deps}` |

There is **no `internal/parse/lang/<lang>/` directory**. Language-specific knowledge lives
in three places: a definition query per language in `internal/parse/lang_<language>.go`
(registered with `registerDefinitions`, checked by a fixture), the shared tags-query
supplements in `internal/parse/queries.go`, and framework recognition in the
`internal/analyze` subpackages. That split is what lets a framework recogniser be
added without touching a parser, and a parser without touching the context engine.

**Tier 2 has no per-language extension point today, and that is a real gap rather
than an omission from this page.** `internal/resolve/infer` is one
language-agnostic resolver: its tiers are same-file, receiver-type, same-package,
imported-package and unique-exported-name, and it contains no branch on language.
That generality is why it works at all across the languages that have a query, and it is also why
its ceiling is `high` rather than `exact`. What it does know per language is a table of call traits
(`internal/resolve/infer/calltraits.go`) whose tiers were set from hand measurement. If your language needs resolution
rules the generic tiers cannot express, raise it before writing code — the answer
may be a compiler-backed indexer (`internal/indexer`) rather than a resolver
change.

Tier 1 is not always complete out of the box, and that is worth knowing before
you start. `gotreesitter` ships zero explicit tags queries; the library infers one
per grammar from a fixed list of node names, and coverage is uneven. A hand check
of 12 November found that a query which compiles can still extract nothing from valid
code, and the work since replaced the inferred query for most languages. Start from
the procedure in [`fixtures/langs/README.md`](../fixtures/langs/README.md): write the fixture and its
`expected.tsv` first, print the syntax tree and what the query extracts with `TestDumpTree`,
write the query, and let `TestLanguageConformance` hold it to the list. Record what
cannot be extracted in `KNOWN_GAPS.md`.

For Tier 2, implement resolution and **report measured precision against a SCIP
index for the same fixture**. That is now a cheap thing to do rather than an
aspiration: `graphlume indexers list` tells you whether an indexer for your
language is on `PATH`, and `graphlume scip import` gives you compiler-proven edges
to compare against. Do not claim accuracy you have not measured — a published
number that turns out to be optimistic costs more trust than a modest one that
holds.

## Things that will get pushback

From `CONTRIBUTING.md`, and they are all consequences of positions taken
elsewhere in these docs:

- New dependencies without clear justification, especially ones requiring CGO.
- Returning whole files through MCP. Bounded ranges only — the point of this
  product is spending less agent context, not more.
- Presenting inference as fact anywhere in output.
- Benchmark numbers not produced by an actual run.
- Suppressing a failing test or linter rather than fixing the cause.

## Useful commands

```bash
# Build a binary to test against
CGO_ENABLED=0 go build -tags "$(scripts/grammar-tags.sh)" -o /tmp/graphlume ./cmd/graphlume

# Index a fixture end to end
cd fixtures/payment-platform && /tmp/graphlume init && /tmp/graphlume index --digest

# Determinism by hand: these two digests must match
/tmp/graphlume index --full --digest
/tmp/graphlume index --full --digest

# Vet what the default build cannot see
go vet -tags soak ./tests/soak/...
go vet -tags perf ./internal/context/...

# Package documentation
go doc ./internal/config
go doc ./internal/registry Registry

# Benchmarks (the observe suite asserts zero allocations on the disabled path)
go test -run '^$' -bench . -benchmem ./internal/observe/
go test -run '^$' -bench . -benchmem ./internal/registry/
go test -run '^$' -bench . -benchmem ./internal/resolve/infer/
go test -run '^$' -bench . -benchtime 1x ./internal/acquire/git/
```

**Work against a copy, not the repository.** Indexing writes `.graphlume/` into
whatever directory you point at, and the soak suite's first house rule exists for
the same reason. Copying the tree to a temp directory first also means
`graphlume index --full` runs against a fresh database, so a timing measures one
revision and not the retirement of another — see
[performance.md](performance.md#a-full-re-index-costs-about-what-a-first-index-costs).
