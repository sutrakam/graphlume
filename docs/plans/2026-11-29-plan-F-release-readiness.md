# F. v1.1.0 release readiness — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans (this plan is sequential and runs long gates; subagents are not needed). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One commit on `dev` that carries a complete `[1.1.0]` CHANGELOG and passes every release gate, with a readiness report that names the commit and each gate's result.

**Architecture:** Two edits (CHANGELOG, gate script made portable) and a gate run. Nothing reaches origin; the owner decides export, tag and release after reading the report.

**Tech Stack:** bash, Go 1.26, Python 3 (`scripts/first-run.py`, `scripts/compat/report.py`), Docker (the `linux` gate). Design: `docs/plans/2026-11-29-perf-coverage-release-design.md` §F.

**Runs after plans B, A, D, C (addendum only), E.** Their measured numbers go into the CHANGELOG entries below where marked.

**Rules:** never push, tag, run origin CI or release. Never name the private corpus in a committed file (`scripts/publish.sh` refuses it). `docs/plans/` is never committed. Commit with `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit`, no AI attribution.

---

## File map

| File | Responsibility |
|---|---|
| `CHANGELOG.md` (modify `## [1.1.0]`) | this session's changes, A–E's results, known limitations |
| `docs/plans/handoff/gates/run-gates.sh` (modify; not committed) | gates runnable from any scratch directory |
| `docs/plans/2026-11-29-v1.1.0-readiness.md` (create; not committed) | the readiness report |

---

### Task 1: CHANGELOG entries for this session's work

**Files:**
- Modify: `CHANGELOG.md`

- [ ] **Step 1: List the commits the entries cover**

Run: `git log --format='%h %s' 1823b11^..HEAD`
Expected: this session's commits (`1823b11` … `595b4f2`, then plans B/A/D/E's commits). Commits about the UI hub belong to another session and are covered by its own entries.

- [ ] **Step 2: Add the entries.** Insert each block under the named `###` heading of `## [1.1.0]` (create the heading where it does not exist, keeping the existing order):

Under `### Seeing what GraphLume is doing`:

```markdown
- At a terminal every command shares one output standard: a live line with a spinner and the elapsed time for any step that takes a while (indexer installs and runs, downloads, pulls, `bundle`, `doctor`, `blindspots`, `migrate`, `deps warm`, waiting for the index lock), replaced by its result; ✔ ⚠ ✘ ℹ marks for success, warning, error and note; commands named in any message drawn as command chips; report layouts for `doctor`, `blindspots`, `hooks status`, `install`, `indexers list`, `status` and the quality verdict. Piped and `--json` output is unchanged except where noted below.
- `resolve` ends with a five-section summary (reference binding, relationships and provenance, system topology, compiler ground truth, next steps). The resolved-share bar is green for resolved and yellow for ambiguous; "unresolved" is said to mean that no definition of that name is indexed.
- Log warnings at a terminal read as warnings (`⚠ message (key=value)`) instead of `time=… level=WARN msg=…`.
- `enrich status` shows a failed indexer's own output under its line, and `status` and the quality verdict name a failed compiler run (with `graphlume enrich status` to read why) instead of advising to install an indexer that is installed. A foreground `resolve` records its runs the same way.
```

Under `### Languages and indexers`:

```markdown
- Java and Kotlin through scip-java now index on a stock Mac: scip-java's javac stand-in failed under macOS's bash 3.2 before javac ran, and a scip-java run now gets a shim that runs only that stand-in safely (spring-petclinic: no compiler proof → 34%). A Gradle project whose wrapper pins a release older than the default JDK is built on the newest installed JDK that release supports, and Gradle is asked only to compile (spring-petclinic-kotlin: 0% → 45%).
- scip-ruby installs on Apple Silicon also when GraphLume itself runs under Rosetta (rubygems.org: 0% → 55%).
- A failed indexer's report keeps the lines that say why (a build's banner no longer crowds them out) and names known fixes: an old bash, a JDK newer than the project's Gradle.
- <E1 result: Svelte components proved through svelte2tsx — fill from plan E's measured sveltekit share.>
```

Under `### Installing`:

```markdown
- New channels, each installing the release binary byte for byte: PyPI (`pipx install graphlume`, `uvx graphlume`), `.deb` and `.rpm` packages (the `.rpm` signed when the release has a key), the AUR (`graphlume-bin`), a Nix flake (`nix run github:sutrakam/graphlume`), an aqua/mise registry entry, the VS Code Marketplace and Open VSX, and a Docker MCP Catalog entry. `docs/operations/distribution.md` lists each channel and what publishes it.
- `init` asks again, at a terminal, about an indexer, toolchain or semantic model you declined before, with no as the default: Enter keeps it declined, a typed yes forgets the earlier no. Without a terminal it stays skipped.
```

Under `### Performance`:

```markdown
- A taint walk keeps each path step once instead of copying the path into every queued definition: a change reaching most of a 100,000-definition index fell from 9.2 GB to <B: diff_reaching_most MB> MB per call, with identical reports.
- Policy rules read the dependency graph as integers and read names only for the violations they report: <A: on-disk per-rule ms> ms per rule on a 100,000-symbol index (from <A: before ms>).
```

Under `### Changed`:

```markdown
- Ctrl-C during `index`, `resolve` or `indexers install` ends with one "Stopped" line saying what was kept and exit code 130 (was 1), with no warning per stopped indexer.
- `init`'s first line no longer prints the schema version and migration count (`status`, `migrate` and `--json` still report them).
- Index summaries share one label column; the parse rows were one column off.
- A command invocation mistake prints `Usage:` and `Help:` lines on stderr (also under `--json`; stdout is unchanged).
```

Under `### Known limitations`:

```markdown
- A taint walk of a change reached by most entry points costs what a whole-index walk costs: <B: whole_index s> s on a 100,000-definition index.
- External compiler indexers set their own pace: scip-python took 4–7 minutes per project on a 24,000-file repository. GraphLume runs them in parallel and reuses unchanged results.
- `rust-analyzer` and toolchains are installed only after a yes typed at a terminal; `--yes` accepts only pinned, checksum-verified indexers.
```

Replace every `<…>` with the number measured by its plan before saving. Then confirm none remain:

Run: `grep -n "<[A-E]:" CHANGELOG.md`
Expected: no output.

- [ ] **Step 3: Check the corpus name is absent and the export accepts the file**

Run:

```bash
bash scripts/publish.sh "$(mktemp -d)/export" 2>&1 | tail -3
```

Expected: `publish: ready in …/export (nothing was pushed)`. If it names a leak, reword that line.

- [ ] **Step 4: Commit**

```bash
git add CHANGELOG.md
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "changelog: v1.1.0 entries for terminal output, indexer fixes, install channels and performance"
```

---

### Task 2: Make the gate script run from any scratch directory

**Files:**
- Modify: `docs/plans/handoff/gates/run-gates.sh` (not committed)

- [ ] **Step 1: Take the scratch root from the environment.** Replace line 7

```bash
P=/private/tmp/claude-502/-Users-satyendra--claude-spares-spare-rMysQD/b414c0c2-f604-422c-b7da-095d2162dbb0/scratchpad/p10
```

with

```bash
P=${GATES_ROOT:?set GATES_ROOT to a scratch directory for gate logs, the export and the private-corpus snapshot}
```

- [ ] **Step 2: Prepare the private-corpus snapshot the `pulse` gate reads** (a copy, never the owner's checkout):

```bash
export GATES_ROOT="$HOME/graphlume-gates"   # outside the repository; needs at least 10 GB free
mkdir -p "$GATES_ROOT"
rsync -a --exclude .graphlume /Users/satyendra/Documents/ENHANCEMENT/pulse/ "$GATES_ROOT/pulse-snap2/"
```

Expected: the copy exists; `du -sh "$GATES_ROOT/pulse-snap2"` reports its size. Check free space first (`df -g /private/tmp`); stop if under 10 GB.

- [ ] **Step 3: The `airgap` gate's model asset.** `airgap` needs `blink-code-16m-int8.glsm` under `$GATES_ROOT/sem-assets/`. Build it with `go run ./scripts/release/semanticmodel` (see `scripts/first-run.py`'s docstring for `SEMANTIC_ASSETS`) into that directory. If it cannot be built offline, run the other gates and record `airgap: not run (model asset unavailable)` in the report.

---

### Task 3: Run every gate on one commit

- [ ] **Step 1: Freeze the commit**

Run: `git status --short | grep -v '^?? docs/plans/'` → expected: no output. Then `git rev-parse --short HEAD` and write the SHA down; every gate below runs on it.

- [ ] **Step 2: The handoff gates**

Run (long; in the background):

```bash
bash docs/plans/handoff/gates/run-gates.sh . 1.1.0 hygiene ci publish firstrun linux release pulse airgap
```

Expected: `$GATES_ROOT/gates/<sha>/SUMMARY` lists each gate with `PASS` or `FAIL` and its log path.

- [ ] **Step 3: The full test suite on both architectures**

```bash
go test -count=1 ./... 2>&1 | grep -v "^ok\|no test files" | head
GOARCH=arm64 CGO_ENABLED=0 go test -count=1 ./... 2>&1 | grep -v "^ok\|no test files" | head
go test -count=1 -race ./internal/... 2>&1 | grep -v "^ok\|no test files" | head
```

Expected: no output from any of the three (every package `ok`).

- [ ] **Step 4: The compatibility corpus, both modes**

```bash
COMPAT_INIT_FLAGS="--yes --allow-repo-build" sh scripts/compat/run.sh -b "$GATES_ROOT/gates/<sha>/bin/graphlume" -w "$GATES_ROOT/compat-yes"
COMPAT_TTY_YES=1 sh scripts/compat/run.sh -b "$GATES_ROOT/gates/<sha>/bin/graphlume" -w "$GATES_ROOT/compat-tty"
python3 -I scripts/compat/report.py "$GATES_ROOT/compat-yes/raw" --out "$GATES_ROOT/compat-yes/report" --date "$(date +%F)"
python3 -I scripts/compat/report.py "$GATES_ROOT/compat-tty/raw" --out "$GATES_ROOT/compat-tty/report" --date "$(date +%F)"
```

(`COMPAT_TTY_YES` exists after plan E.) Expected: every repository `Indexed: yes`; compare each repository's Exact share with the 2026-11-29 record in `docs/verification/compat/README.md` — a fall is a regression to report.

- [ ] **Step 5: Agent-facing output unchanged against v1.0.0** — the MCP tool answers and the piped/`--json` CLI output, compared with a build of `v1.0.0`:

```bash
git worktree add "$GATES_ROOT/v100" v1.0.0 && (cd "$GATES_ROOT/v100" && go build -o "$GATES_ROOT/graphlume-v100" ./cmd/graphlume) && git worktree remove "$GATES_ROOT/v100"
```

Then run one MCP session per profile (`minimal`, `standard`, `compact`, `full`) against both binaries on `fixtures/` (initialize, `tools/list`, one `tools/call` per tool, `resources/list`, `prompts/list`) and diff the normalised responses (timestamps and ages removed). Expected: differences only where the CHANGELOG says behaviour changed; list each in the report.

---

### Task 4: The readiness report

**Files:**
- Create: `docs/plans/2026-11-29-v1.1.0-readiness.md` (not committed)

- [ ] **Step 1: Write the report** with exactly these sections:

```markdown
# v1.1.0 readiness — <sha>, <date>

## Gates
| Gate | Result | Log |
|---|---|---|
(one row per gate in Task 3: hygiene, ci, publish, firstrun, linux, release, pulse, airgap, tests amd64, tests arm64, race, compat --yes, compat tty, agent-facing diff)

## Budgets
| Budget | Target | Measured |
|---|---|---|
| Taint, one changed file (p95) | ≤ 400 ms | (plan B) |
| Taint, wide change, memory | < 1 GB/op | (plan B) |
| Policy rules, on-disk 100k symbols | < 100 ms per rule | (plan A) |
| Stats summary, 100k lines (median) | < 0.8 s | (re-run BenchmarkStatsSummary100kLines) |

## Failures and their causes
(each FAIL above: what failed, the cause, the fix or the owner decision it needs)

## Owner decisions
- fast-forward dev · export to the public repository · publish models-v1 · tag and release v1.1.0 · store accounts and secrets (docs/operations/distribution.md)
```

Every cell holds a measured value or `PASS`/`FAIL` with a log path; no cell is left empty.

- [ ] **Step 2: Hand the report to the owner.** Nothing is pushed, tagged or published by this plan.
