# End-to-end verification of the CLI

Subject: every `graphlume` command, built from `d2f9720c` (tip of `audit/e2e-perf-accuracy-fixes`) the way releases
are built (`CGO_ENABLED=0 GOARCH=arm64`, grammar tags from `scripts/grammar-tags.sh`), darwin/arm64, binary
`/tmp/graphlume-competitive-bench/e2e-cli/bin/graphlume`. Every result below comes from the compiled binary run in a
sandbox (`HOME`, `XDG_*`, `GOPATH`, `TMPDIR` and the git global config under `e2e-cli/home/<leg>`; `pgrep`, `launchctl`,
`open` and `osascript` replaced by logging shims; `GRAPHLUME_OFFLINE=1` and proxies pointed at a closed port for every
command that can reach the network). No product code was changed.

- Cases run: **7,596** (the config leg's share, 513, is its own approximate count; every other figure is a count of records). Passed: **7,074**. Failed: **522**, of which 55 are in the `index`-only incremental variant
  that section 2 explains is not a judge, so **467** cases show a defect. (The 900 hook-latency calls and the 465 calls
  of the read-during-write race are counted as one case per series.)
- Distinct defects: **69** — P0 **2**, P1 **5**, P2 **19**, P3 **43**. Thirty-six of them come from the `config` and
  `inputs` legs, which already have their own full reports (section 7); they are listed here in short form with their
  original ids (`CFG-n`, `IN-Dn`). The other 33 are new in this report.
- The machine was shared with other test runs for the whole session: the 1-minute load average was between 22 and 27
  on 14 cores. Every wall time here is an upper bound and none is a performance claim.

## 1. What held

| Claim | Evidence |
|---|---|
| Every command answers `--help` and refuses an unknown flag | 202 commands and subcommands (230 invocations with pass 2): 230/230 `--help` exit 0 with text; 229/230 unknown flags exit 2 (the one exception is `hook wrap`, which passes its arguments through by design). |
| No crash, no stack trace, no exit code outside 0-4 | 4,587 matrix invocations, 249 hostile-input cases, 369 damaged-index probes, 30 `kill -9` trials, 15 interrupted migrations: 0 panics, 0 Go stack traces, 0 exit codes outside 0-4. (The one "panic" the matrix flagged is `trace-lookup` echoing the `goroutine 1 [running]` line of the stack trace it was given.) |
| Bad typed flag values are refused | 417 cases of `abc`, 2^64+ and `maybe` for integer, duration and boolean flags: 412 exit 2 with the flag named; the 5 that pass are `hook wrap` passthrough (4) and `doctor --tolerance=99999999999999999999` (1). |
| Incremental index equals a fresh full index | Multi-language fixture (Go, Python, TS: 13 files), fastapi subset (56 files) and trpc subset (168 files), 13 steps each with `resolve` after every step (edit, add, delete, rename file, rename directory, restore, branch create, 2× checkout round trip): 39/39 identical, file for file, symbol for symbol, edge for edge, tier for tier. On gitleaks (239 files) 35 of 72 steps were identical (edits, signature changes with and without fixed callers, a shadowing name, a call defined later, delete and re-add, `git mv`, plain `mv`, a directory rename, an emptied and an unreadable file, 8 branch checkouts of 20 files, stash and pop, `reset --hard`, 204 files touched at once); the other 37 lacked one heuristic edge (I1). Every exact edge stayed identical in all 72 except the three syntax-error and conflict steps (I2). A fresh gitleaks run of the tail of that step set (20 rapid edits, `index compact`, `--rehash`, `--full`, `--accuracy fast/exact/auto`, `--pdg` on and off, restore, `resolve --re-resolve`): 12/12 identical. |
| Index survives `kill -9` | 30 trials (10 each during `index --full`, incremental `index` of 50 modified files, `resolve --foreground`), stopped at 0.3-24.7 s (some runs finished first): after each, `status` and `symbol` answered (exit 0), `pragma integrity_check` = `ok` where the driver could open the file, and the next `index` + `resolve` produced 4063 edges / 3893 exact, equal to a fresh index of the same tree. One exception, intermittent: N1. |
| Interrupted migration | 15 trials of a v1 index (built by v1.0.0) with up to 3 `kill -9` during `migrate`: every final `migrate` exited 0 at schema v49, integrity `ok`, `callers` answered, and the edges equalled the v1.0.0 index's edges row for row (`equal_old: true`, 3903 edges / 3893 exact). |
| Corrupted index is refused, not read | Truncated (0, 50, 90 %), random bytes, bad magic, damaged header and first page: every reader exits 3 with "the index … is corrupt … repair it with 'graphlume init'", and `init` + `index --full` + `resolve` restores a graph identical to the original (7/7). Garbage or empty WAL, removed or stale `reindex.lock`, read-only `.graphlume` or `index.db`: reads unaffected. |
| A foreign index is not read | An index whose stamp was made with another machine key, or that carries none, is refused by `symbol`, `callers`, `query`, `serve` and `doctor --verify-index` (exit 3), and `index` sets it aside and rebuilds. |
| Schema guards | v1 index: every reader says "index schema is v1 but this build expects v49 — run 'graphlume migrate'". v49 index read by v1.0.0: refused with "made by a newer graphlume". `migrate --down` steps back to v40 with a warning naming the tables it drops, and refuses below `0040_note_anchors` (no down step). |
| Reads during writes | 465 MCP calls (`symbol`, `callers`, `search`) against `serve` while `index --full` and `resolve --foreground` ran twice each: 465 answered, 0 errors. |
| `watch` keeps up | 20 of 23 watch steps converged to the fresh full graph (edit, add, delete, rename file/dir, atomic save via temp + rename, edit reverted within the debounce, 200 new files and their removal, branch switches, stash/pop), each within 28-67 s under load; `SIGTERM` stopped it in 2.8 s, the next `index` exited 0 and `ps` showed nothing left. The three that did not: W1 (2 steps), I2 (1). |
| Client configuration is merged, not clobbered | 701 cases: 33 clients × up to 24 file states (absent, empty, `{}`, realistic, tabs, CRLF, no final newline, BOM, JSONC, 2^53+1 and `1e400`, duplicate keys, unicode, truncated, garbage, an existing GraphLume entry, key not an object, top-level array, read-only file and directory, symlink, dangling symlink, mode 0600, TOML inline table, YAML anchors). Apart from C1-C4, every other server entry, comment, number, unicode string, key order, CRLF, BOM and tab survived; BOM/JSONC/truncated/garbage JSON files were refused with "edit by hand" and left byte-identical; a read-only directory was refused (exit 3); `--dry-run` wrote nothing in 701/701; a second `install` changed nothing in 701/701; symlinks were written through and kept as links. |
| Hook commands are safe and fast | 522 hook cases: Claude Code `pre-tool`, `post-tool` and `freshness` events for every tool, 138 malformed inputs (empty, truncated, wrong JSON types, missing or unknown fields and tools, stdin left open), 120 path cases (traversal, `/dev/stdin`, symlinks out), 43 shell-metacharacter commands. 520 exited 0 with a valid or empty answer; the 11 commands the hook rewrote to `graphlume hook wrap -- …` were executed next to the originals and the canary (`$(touch …)`, `;`, backticks, `\;`) never fired. Latency, 100 calls per series at load 22-26: p50 126-342 ms, p99 253-1,690 ms; 1 of the 800 hook calls took over 2 s (2.55 s). The two that failed: H1. |
| Real home untouched | `$HOME` of the real user: the GraphLume entries in `~/.claude.json` (3) and `claude_desktop_config.json` (2) were the same count before and after; the files' contents changed during the session, which matches the user's own running Claude apps (see section 6). |
| Configuration, gates, export, hostile inputs | See the `config` and `inputs` leg reports: malformed repo config fails loudly, `query` is read-only, `snapshot`/`index export` round-trip the graph digest exactly, hostile `.git/config` keys, hooks and build files never execute under 64 of 66 commands, symlink escapes are never read, `.graphlume` replaced by links is refused, permissions are 0600/0700. |

## 2. Pass/fail matrix

| Leg | Cases | Pass | Fail | P0 | P1 | P2 | P3 |
|---|---:|---:|---:|---:|---:|---:|---:|
| all-commands matrix (`matrix-runs*.jsonl`) | 4,587 | 4,488 | 99 | 0 | 0 | 3 | 96 |
| index state, upgrade, crash recovery | 613 | 585 | 28 | 0 | 2 | 7 | 19 |
| incremental = full (R: `index` + `resolve` after every step) | 123 | 86 | 37 | 0 | 0 | 37 | 0 |
| incremental = full (U: `index` only; not a judge, see below) | 85 | 30 | 55 | — | — | — | — |
| watch | 33 | 20 | 13 | 0 | 0 | 13 | 0 |
| setup: client configs | 701 | 487 | 214 | 0 | 0 | 0 | 214 |
| setup: commands (`agent`, `brief`, `statusline`, `service`, `clean`, `ui`, `workspace`, `semantic`, `gain`, `discover`, flags of `init`/`install`/`setup`) | 161 | 150 | 11 | 0 | 0 | 0 | 11 |
| setup: hooks (522) and hook latency (9 series of 100 calls) | 531 | 529 | 2 | 0 | 0 | 2 | 0 |
| config leg (own report; 428 recorded + about 85 inline, so its 513 and 472 are the leg's own approximations) | 513 | 472 | 41 | — | — | — | — |
| inputs leg (own report; severities per defect there) | 249 | 227 | 22 | — | — | — | — |
| **Total** | **7,596** | **7,074** | **522** | | | | |

How cases are counted:

- **Matrix**: a case fails when it shows one of M1-M12 or CFG-8 (30 extra positionals ignored, 19 `--json` without
  JSON, 11 path flags ignored or a missing binary accepted, 5 negative durations, 3 `compare` with revisions, 2 `tests
  --select`, 4 invalid `--base` ignored, 6 empty `--base=` passed, 3 duplicate JSON keys, 2 `-q` with stderr, 11
  `--project /does/not/exist` accepted, 3 unknown `--format`). The analyzer (`drv/matrix_analyze.py`,
  `results/matrix-analysis*.txt`) also lists cases that were reviewed and judged correct: an empty string accepted for an
  optional flag (211, it means "default"), `0` for a limit (46), commands that need no index answering in a directory
  without an index or outside git (189), hook commands printing nothing for no input (13), and 24 runs killed at the cap (22 long-running by
  design, 2 `indexers install --yes` running `scip-go` past 60 s).
- **U variant**: with `index` only, the background compiler enrichment `index` starts adds exact edges at an unknown
  moment after the command returns, so the digest taken right after `index` races it (for example `multi-U`
  `g_restore`: 17 exact edges present that the baseline, taken seconds after its own `index`, lacked). Its failures are
  kept in `incr-steps-*-U.jsonl` but not counted as defects; the R variant judges.
- **State**: 369 damage probes, 33 `kill -9` records, 15 migration trials, 15 missing-index probes, 58 upgrade, 32
  read-only, 46 registry and machine-key probes, 14 + 30 interrupted-full-rebuild trials (N1), and the 465-call read race
  as 1. Fails: N1 2, S1 5, S2 2, S3 4, S4 2, S5 2, S6 10, S7 1.
- **Client configs**: a case fails when it shows C1 (39), C2 (151), C3 (33) or C4 (2); 214 distinct cases. Eight more
  were flagged by the preservation check and are false positives of the check (a fixture without the marker it looked
  for, or a final newline only).
- **Setup commands**: C5 (2), C7 (4), C8, C9, M2 (`setup --json`), M10 (`workspace list --json`), and
  `workspace list --workspace-db /nonexistent/ws.db` (M3).

## 3. Defects

Each entry gives the setup, the command, expected and actual, and where the cause is suspected. Paths are under
`/tmp/graphlume-competitive-bench/e2e-cli/`. `gl` is a copy of gitleaks (239 files, 4063 edges, 3893 exact) indexed and
resolved; `env` means `LEG=<leg> . e2e-cli/env.sh` was sourced.

### P0

#### IN-D1. `--at <rev>` runs the repository's git hooks (inputs leg)

```
git init -q p0 && cd p0 && printf 'package main\nfunc A() {}\n' > a.go && git add . && git commit -qm one
echo '// x' >> a.go && git commit -qam two
mkdir .githooks && printf '#!/bin/sh\necho pwned >> /tmp/…/CANARY-p0\n' > .githooks/post-checkout
chmod +x .githooks/post-checkout && git config core.hooksPath .githooks
graphlume index -q && graphlume --at HEAD~1 symbol A
```

Expected: no program named by the repository runs. Actual: `CANARY-p0` is written; with hooks in `.git/hooks`,
`post-checkout`, `post-index-change` and `reference-transaction` all fire. Cause (suspected):
`internal/revision/revision.go:143` (`git worktree add`) without `-c core.hooksPath=` in
`internal/gitexec/gitexec.go:63-73`.

#### IN-D2. Credentials in Markdown headings are stored and printed unredacted (inputs leg)

`## Rotate ghp_ZZ9k3T0kenQ9x7Zr2Lm8Vb5Ny1Wc6Dj3Hs0Pa now` in `NOTES.md` → `symbols.name` holds the token; `symbol
--fuzzy ghp_`, `query`, `mentions`, `docs-check`, `outline`, `export --format json` print it, while the stored file text
reads `[REDACTED:github-token]`. 25 of 25 fake credentials in headings leak. Cause (suspected):
`internal/parse/lang_markdown.go:40` (`markdownHeadingName`) is never passed through `security.Redact`.

### P1

#### N1. After a `kill -9` during `index --full`, the next `index` drops a file that is still on disk (2 of 44 trials)

Setup: `work/state/tpl` (gitleaks, indexed and resolved). Driver `drv/state/repro_del.py 5 14` (seeded):

```
graphlume index --full --workers 1 -q &   # killed with SIGKILL after 0.68 s
graphlume index -q
```

Expected: `rep1 is up to date (239 files …)`, as in the other 13 trials of that run. Actual (trial 12):

```
Updated rep1 (revision 7)  Added: 0  Modified: 0  Deleted: 1  Unchanged: 0
```

and the committed run holds 238 files: `.gitleaks.toml` is gone from `files` although it exists unchanged in the work
tree (snapshot kept in `work/state/rep1-bad12`; `index_runs` row 7 still says 239 files). The same `Deleted: 1` ended the
`kill -9` series during `index --full` (`results/state-kill9-full.txt`, FINAL line). A third series of 30 kills at
0.3-1.2 s (`drv/state/repro_del2.py 3 30 0.3 1.2`, `results/state-repro-deleted2.txt`) did not reproduce it, so the window
is narrow. The next `index` after the loss puts the file back. Between the two, every query treats the file as absent.

Cause (suspected, not narrowed): the working-tree comparison an incremental run makes against the last committed run
after an interrupted full rebuild, `internal/pipeline/incremental.go` around `:1290` (`diff working tree`).

#### CFG-1. Gates pass on an index older than the commit they judge (config leg)

`policy check`, `ci check --fail-on violations`, `arch --fail-on high`, `pr-impact` exit 0 (`Verdict: APPROVE`) with no
staleness notice after a violating commit the index has not seen; `status --fail-if-stale` exits 1 on the same tree.
Cause (suspected): `internal/cli/policy.go:54`, `internal/cli/ci.go:40` never compare the run's revision with `--head`.

#### CFG-2. `scip import` of GraphLume's own `export --format scip` stores heuristic edges as `exact`/`compiler` (config leg)

267 new `exact` rows after the round trip; `status` then disagrees with SQL (3893 vs 4160). Cause (suspected):
`internal/resolve/scip/ingest.go:356` accepts the `graphlume-export` producer.

#### CFG-3. `graphlume index` rewrites the tracked `.graphlume.yml`, and breaks a BOM-prefixed one (config leg)

`index` prepends the `$schema` comment (dirtying the tree, so `snapshot pack` refuses); with a BOM the next `index` exits
3. Cause (suspected): `internal/cli/init.go:680` (`tagConfigSchema` on the index path),
`internal/cli/config_validate.go:68-80`.

#### CFG-4. `audit verify` reports a forged or truncated log as intact (config leg)

Unchained lines after chained ones and a removed tail exit 0. Cause (suspected): `internal/auditfile/chain.go:340-341`.

### P2

#### I1. An incremental `index` + `resolve` drops a heuristic edge from an unchanged file into a re-indexed one (37 of 72 steps)

Setup: `drv/incr.py R` on gitleaks (`work/incr/go-R/A`). Step 14 `rename_dir_no_import_fix` renames `logging/` to
`logz/` (identical to a fresh index); step 15 `rename_dir_fix_imports` rewrites the import path in 20 files, among them
`config/config.go`; then `graphlume index --json` and `graphlume resolve --foreground -q`.

Expected: the graph of a fresh `index` + `resolve` of the same tree. Actual: 4062 edges against 4063; the missing row is

```
report/sarif.go  SarifReporter.getTool (38) -> config/config.go  Config.Rules (92)  WRITES  medium  report/sarif.go:50
```

`report/sarif.go` did not change. The row stays missing through `git reset --hard` (`restore_2`), whitespace, comment,
`touch`, chmod, `.gitignore` and `go.mod` steps (steps 15-45, 31 steps) and comes back only at step 46, when
`report/sarif.go` itself is re-indexed (`file_emptied`, then `restore_9`). It is lost again the same way whenever
`config/config.go` changes and `report/sarif.go` does not: `checkout_detached_HEAD~30` and back (64-65), the merge and
rebase steps (66-69). 37 of the 72 steps differ from a fresh index by this row (plus I2's rows in 43, 66, 68); the
other 35 are identical. Exact edges are identical in every step outside I2. The `inputs` leg saw the same family the
other way (9 extra `WRITES` edges after a file was replaced by a directory), and so did `watch` (W1).

Cause (suspected): when a file is re-indexed, the heuristic edges into it from files that were not re-indexed are
deleted but only re-bound for some reference kinds; `WRITES` edges come from `reference.write` references
(`internal/resolve/infer/resolver.go:2806-2815`).

#### I2. Edges into a package that no longer type-checks stay `exact` after an incremental index (and under `watch`)

Setup: as I1. Step `syntax_error_introduced` inserts `func broken( {` into `detect/detect.go`; step
`merge_conflict_markers` leaves `<<<<<<<` markers in `detect/utils.go` after a failed merge. `index`, then `resolve
--foreground`.

Expected: the tiers of a fresh index + resolve of the broken tree: 3279 exact. Actual: 3352 exact (syntax error) and 3551
exact (conflict markers); 73 and 272 edges that the fresh index marks `high` or `medium` are `exact` here, e.g.

```
cmd/protect.go runProtect (29) -> detect/git.go Detector.DetectGit (19)  CALLS  exact   (fresh: high)
cmd/detect.go  runDetect (50)  -> detect/detect.go Detector.DetectSource (208)  CALLS  exact  (fresh: medium)
```

`status` meanwhile reports `type-checked (go/types): 3352 exact edge(s) across 195 of 205 Go file(s)`. `watch`
(`w_syntax_error`) keeps the same 272. Once the file is fixed both agree with a fresh index again. The facts were true at
the last successful type check and the target symbols did not move, so nothing false is asserted here; but the tier says
"a compiler proved it" for a state the compiler could not check, and incremental and full disagree.

Cause (suspected): the go/types pass keeps the previous run's exact edges for unchanged caller files when the target
package fails to type-check, instead of lowering them as a fresh run does.

#### W1. `watch` drops tracked files when `.gitignore` starts to cover them, and keeps 7 stale edges when it stops

Setup: `drv/incr_watch.py` on gitleaks with `graphlume watch` running. Append `report/` to `.gitignore` (the files stay
tracked by git), wait; then `git checkout -- .gitignore`.

Expected: what `index` does, since tracked files are indexed whatever `.gitignore` says (`incr.py`
`gitignore_hide_indexed_dir` keeps all 239 files, 3893 exact). Actual: the watcher removes `report/`: 3732 edges, 3588
exact, 305 exact edges missing (`results/incr-watchprobe.jsonl`, `w_gi_probe_1`). After `.gitignore` is restored, exact
edges come back, but 7 heuristic edges that a fresh index lacks stay (e.g. `cmd/protect.go runProtect -> …
TestIgnoreIssuesInBaseline.<locals>.findings WRITES medium`), and every later step — edits, adds, deletes, renames —
differs from the fresh graph by those 7 rows (8 of 8 later steps).

Cause (suspected): the watcher applies the ignore matcher to tracked paths; the stale rows are I1's family.

#### H1. `hook freshness` waits forever on an open, empty or partial stdin

```
(sleep 30) | graphlume hook freshness                     # stdin open, no data
(printf '{"hook_event_na'; sleep 30) | graphlume hook freshness
```

Expected: give up after a bounded wait and exit 0 with no output, as `hook pre-tool` and `hook post-tool` do (about
1.6 s in the same cases). Actual: no exit within 10 s (killed by the driver), both cases. Claude Code runs this on every
SessionStart. Cause: `internal/cli/hook_freshness.go:77` decodes JSON from stdin with no deadline.

#### S1. `status` says `READY` for an index every reader refuses

Setup A (`results/state-upgrade.jsonl`, `up:*`): a v1.0.0 index not listed in the registry, then `graphlume migrate`
(exit 0, v49). Setup B (`results/state-registry.jsonl`, `key-changed`, `stores-removed`, `home-removed`): the machine key
replaced, or `~/.graphlume` removed.

Expected: `status` reports that the index will not be read and why. Actual: `status` exits 0 with `Index: READY`, counts
and revision, while `symbol`, `callers`, `query`, `serve` exit 3 with "was not built on this machine". In setup A
`resolve` says `no committed index — run 'graphlume index' first`, which is not the reason.

Cause (suspected): `status` opens the database without `assessIndex` (`internal/cli/indextrust.go:266`).

#### S2. `index` says "up to date" on an index whose table root page is damaged

Setup: `drv/state/damage.py` case `page-edges-root` (random bytes over the root page of `edges`), and `page-symbols-root`
(`symbols`); results in `results/state-damage.jsonl`.

Expected: `index` reports the corruption and the repair, as `status`, `callers` and `doctor` do (exit 3, "the index is
corrupt … repair it with 'graphlume init'"). Actual: `graphlume index -q` exits 0 with `dmg-page-edges-root is up to
date (239 files, revision 1, …)`; the next `resolve --foreground` exits 3 `database disk image is malformed`. Same for
`symbols` (`index` exit 0, `resolve` exit 3). In the same state `query "select count(*) from edges"` exits 0 with 4063
and `search` answers, so a script that uses those sees no problem. `init` + `index --full` + `resolve` repairs both.
Cause (suspected): an incremental run with no changed file reads only `files` and the run table, and nothing checks the
other tables (`pragma quick_check`) before it reports the index current.

#### Short form (config and inputs legs; full text in their reports)

- **CFG-5** `export --min-confidence exact` writes 0 nodes/0 edges and says the index has no exact edges (it has 3893).
  `internal/cli/export.go:187-199`.
- **CFG-6** `impact --base` marks every definition in a touched file "modified". `internal/capability/impact/fromdiff.go`.
- **CFG-7** `config validate` passes configs every other command refuses (duplicate keys, out-of-range values, bad enums).
  `internal/cli/config_validate.go:40-60`.
- **CFG-8** unknown `--format` values accepted (`ci check --format xml`, `pack --format docx`) and `languages: [klingon]`.
  `internal/cli/ci.go:153`, `internal/cli/pack.go:47`.
- **CFG-9** `compat --fail-on` exits 3, not 1, for a breaking change. `internal/cli/compat.go:144`.
- **CFG-10** `snapshot pull` / `index import` install another repository's index, or one whose manifest commit was
  edited, as `READY`.
- **CFG-11** printed counts disagree with SQL (`index` references 5453 vs 5488, `resolve` edges 3903 vs 4063, go/types
  241 files vs 214). `internal/cli/index.go:864`, `internal/cli/resolve.go:390`.
- **IN-D3** a 2-16 MB text file costs over 1 GB RSS and ignores `--memory-limit`.
- **IN-D4** `.git/info/exclude` and `core.excludesFile` are not honoured. `internal/acquire/fs/ignore.go:36`.
- **IN-D5** tracked `node_modules/`, `dist/`, `build/` are indexed although the docs say they never are.
- **IN-D6** a bare repository is indexed as source (hooks samples, `HEAD`, objects).
- **IN-D7** `project.name` in the repository config can inject lines into `status` and `index` output.
- **IN-D8** `outline` prints credentials the index redacts.

### P3

Matrix (`results/matrix-runs.jsonl`, `matrix-runs2.jsonl`; reproduce any line with the sandbox env in a copy of
`work/matrix/tpl`):

- **M1. Extra positional arguments are ignored** (30 cases, 29 commands): `index extra-arg-1 … extra-arg-4` exits 0
  (`gl is up to date`), likewise `status`, `resolve`, `migrate`, `serve`, `doctor`, `version`, `init`, `install`,
  `setup`, `hooks install/status/uninstall`, `indexers install/list/fix`, `invariant add/list/review`, `blindspots`,
  `bundle`, `clean`, `guard diff`, `languages`, `licenses`, `report pr/sarif`, `workspace detect/list`. Expected exit 2
  (`cobra.NoArgs`), as 161 other commands do.
- **M2. `--json` accepted and ignored** (19): `completion [bash|zsh|fish|powershell] --json` prints the script,
  `audit report FILE --json` prints CSV, `licenses --json --notice` writes `THIRD_PARTY_NOTICES.md` and prints text;
  `setup --json --dry-run` prints text (setup leg). Expected JSON or exit 2 with "has no --json output", as `install`,
  `uninstall` and `service status` do.
- **M3. Path flags that are silently ignored** (9 matrix cases + 1): `doctor --out|--baseline-out|--enrich-log|--trace-in
  /nonexistent/dir/x`, `policy check --out /nonexistent/dir/x` (no policy block), `rename … --out /nonexistent/dir/x`
  (dry run), `workspace --workspace-db /nonexistent/dir/x`, `licenses --json --binary /nonexistent/dir/x`, and (setup
  leg) `workspace list --workspace-db /nonexistent/ws.db`: exit 0, nothing written, no warning that the flag has no effect without another flag.
- **M4. `hooks install --binary /nonexistent/dir/x` installs hooks that run a missing program** (exit 0, prints
  `Runs: /nonexistent/dir/x auto-index`); every later commit's hook then fails silently. `--binary bogus-xyz` the same.
- **M5. Negative durations accepted**: `resolve --timeout=-5s`, `enrich --timeout=-5s`, `enrich wait --timeout=-5s`,
  `gc --older-than=-5s`, `doctor --tolerance=-1` exit 0 (`init --workers -3` and `gain --days -1` are refused).
- **M6. `compare` rejects revisions and lowercases what it quotes**: `graphlume compare HEAD~1 HEAD` → `error: compare:
  "head~1" is not a commit id: give 7 to 40 hex digits` (exit 3). Usage says `<base> <head>`; every other command takes
  git revisions.
- **M7. `tests LoadBaseline --select`** → `error: unknown command "LoadBaseline" for "graphlume tests"` (exit 2); without
  `--select` the same positional is the symbol.
- **M8. Invalid `--base` silently ignored**: `tests LoadBaseline --base=no-such-rev` and `partition LoadBaseline IsNew
  --base=no-such-rev` exit 0 with the normal answer (re-run during this audit).
- **M9. Empty `--base=` falls back to the default instead of being refused**: `ci check --base=` and `pr-impact --base=`
  on `main` print `Blast radius: none risk: the range changes no file` and `Verdict: APPROVE` (exit 0); `guard diff
  --base=` prints `AST Diff Guard ()`. `impact --base=` refuses ("--base is required"). A CI job whose `$BASE` is unset
  passes.
- **M10. `workspace list --json` emits `"schema_version"` twice** in one object (`internal/cli/workspace.go:108` passes
  `multirepo.GlobalRegistry`, which has its own `SchemaVersion`, to `emitJSON`, `internal/cli/commands.go:52`, which adds
  another).
- **M11. `export --format json -q` still writes `index_revision: 1 built at commit …` to stderr.**
- **M12. `--project /does/not/exist` accepted by `statusline install/remove`, `statusline` and the `hook` commands**
  (11 cases, exit 0); `statusline install --project /does/not/exist` writes the user's `~/.claude/settings.json`.

State (`results/state-*.jsonl`):

- **S3. Broken `index.db` entries with no working repair hint**: `index.db` a directory → every command `disk I/O error
  (10)`, `init`, `index --full` exit 3 `unable to open database file (14)`; `index.db` a dangling symlink → `status`
  says `Index: ABSENT … Run 'graphlume init'`, and `init` exits 3 ("is a symbolic link"). The user is told to run a
  command that cannot succeed. `symbol` on a missing index says `run 'graphlume init --all'`, `status` says `graphlume
  init`.
- **S4. `reindex.lock` as a directory blocks every `index` and `resolve`** with the raw `open lockfile …: is a
  directory` (exit 3), no hint.
- **S5. An interrupted `migrate` leaves `.index.db.pre-migrate-<n>` and its `-journal` behind after the next successful
  `migrate`** (2 of 15 trials; `results/state-migkill.jsonl` trials 0 and 14).
- **S6. Read-only `index.db`**: `index`, `resolve`, `migrate`, `index compact` print only `attempt to write a readonly
  database (8)` (no path, no hint), while `doctor` exits 0 and reports nothing about it.
- **S7. Killed full rebuilds leave the file twice its size**: after 10 kills during `index --full`, `index.db` is
  8.9 MB against 4.9 MB for a fresh index of the same tree, and `index` does not reclaim it (`index compact` does).

Setup (`results/setup-*.jsonl`):

- **C1. `install` replaces a user's customised GraphLume entry**: an existing `"graphlume": {"command":
  "/old/path/graphlume", "args": ["serve", "--custom-flag"], "env": {"MINE": "1"}}` loses `--custom-flag` and `MINE`
  (31 of 31 clients). Same for Continue's `.continue/mcpServers/graphlume.yaml`, whose other content is replaced (8
  states).
- **C2. `install` then `clean --agents` does not round-trip**: a file `install --create` created is left behind as
  `{}`/empty (126 cases), and an empty existing file comes back as `{\n}` (30).
- **C3. `install` writes through a read-only (0444) config file** (33 of 33, the file stays 0444 with new content).
- **C4. Codex: an unparseable `config.toml` (random bytes, a truncated table) is appended to and reported `updated`**,
  where every JSON client refuses unparseable files with "edit by hand".
- **C5. `agent --write`** takes the next flag as its value (`agent --write --force` writes a file named `--force`), and
  writes outside the repository (`agent --write ../../escape-agent.md`, exit 0).
- **C6. `uninstall`** prints "The shared index store … stays: other checkouts start from it" and then "Removed
  ~/.graphlume", which holds that store.
- **C7. Contradictory or empty flags accepted by `init`**: `init --hooks --no-hooks` (while `--semantic --no-semantic`
  is refused), `init --agents --profile ""`, `init somearg`; `clean --only "" --dry-run` acts on every part.
- **C8. `ui projects --attached --available`** prints "No projects" although `--available` alone lists one.
- **C9. A failed `service install`** (`launchctl bootstrap` exit 1) leaves the plist installed; `status` then says
  "Installed … but not loaded".

Config and inputs legs (short form): **CFG-12** usage errors exit 3 instead of 2, stale `ci check --help`; **CFG-13**
invalid environment values ignored silently, `GRAPHLUME_CRASHPOINT` live in the release build; **CFG-14 / IN-D9** `pack
--no-redact` changes nothing; **CFG-15** `minimize-diff`, `edge dispute` and `invariant add` report success for inputs
that match nothing; **CFG-16** `query` comment handling and raw BLOBs; **CFG-17** config errors print Go struct types;
**CFG-18** `report sarif --path-prefix ../../../etc` unchecked; **CFG-19** `snapshot pull --from https://…` treated as a
path; **CFG-20** `status --fail-if-stale` ignores the working tree; **IN-D10** a file at a path over PATH_MAX is skipped as
`symlink_escapes_root`; **IN-D11** `outline` garbles UTF-16 and lone-CR files; **IN-D12** submodule contents left out
without a word; **IN-D13** default-excluded files counted nowhere; **IN-D14** relaxing `restrictions:` not reported;
**IN-D15** `owners` prints commit subjects unredacted; **IN-D16** `index` in an empty directory exits 0 and registers a
project; **IN-D17** an unterminated `BEGIN PRIVATE KEY` string drops the rest of the file's stored text.

## 4. Command coverage

`results/matrix-surface.json` lists the surface: 202 distinct commands and subcommands, 230 invocable paths. For each,
the matrix ran: `--help`; an unknown flag; the happy path (plain, `--json`, `-q`); in a directory without an index; in a
non-git directory (both with and without `--json`); with `--project /does/not/exist` (both); four extra positionals; a
missing required positional; and for every flag, by type: integer `abc`/`-1`/`2^64`/`0`/`3`, duration `abc`/`-5s`/`3s`,
boolean on/`maybe`, string `bogus-xyz`/empty/`/nonexistent/dir/x` (path-like names)/the first documented enum value.
Pass 2 re-ran 28 commands whose happy path needs richer arguments (`affected`, `impact`, `export`, `ci check`,
`pr-impact`, `verify`, `guard diff`, `policy check`, `compat`, `tests`, `partition`, `pattern`, `report pr/sarif`,
`snapshot pull --force`, `index import --force`, `index export`, `invariant export`, `ui export`, `docs`, `brief`,
`licenses --json`, `stats`, `audit report/verify`, `serve list-tokens`, `diff`, `hook wrap`). Exit-code tally of the
4,587 invocations: 0 → 1,693, 1 → 18, 2 → 1,294, 3 → 1,525, 4 → 33, killed at the cap → 24 (22 long-running by
design: `watch` 12, `ui` 5, `view` 4, `logs --follow` 1; plus `indexers install --yes` twice, running `scip-go` past the
60 s cap).

Deeper legs per command family:

| Family | Commands | Where |
|---|---|---|
| Index lifecycle | `index` (incremental, `--full`, `--rehash`, `--accuracy`, `--pdg`, `--timeout`), `resolve` (`--foreground`, `--re-resolve`), `migrate` (up, `--down --to`), `index compact`, `watch`, `status`, `doctor --verify-index`, `init` | state, incr, watch |
| Crash / damage | `kill -9` during `index --full`, incremental `index`, `resolve`, `migrate`; 27 damage kinds | state |
| Upgrade | v1.0.0 → this build, this build's index read by v1.0.0, machine key changed/missing/empty/unreadable, registry truncated/empty/garbage/read-only | state |
| Setup | `install` (33 clients × 24 states), `init`/`setup`/`install` flags, `clean` (every part), `uninstall`, `agent`, `brief`, `statusline`, `service`, `ui projects/attach/detach/relocate/stop`, `workspace list/prune`, `semantic`, `gain`, `discover`, `hook pre-tool/post-tool/freshness/wrap` | setup |
| Config, gates, export | see the config leg report | config |
| Hostile inputs | see the inputs leg report | inputs |

## 5. Latency

Not a performance audit; numbers at load average 22-27 on 14 cores, upper bounds only.

| Operation | Measured |
|---|---|
| incremental `index` after one gitleaks step (`incr-steps-go-R.jsonl`, 72 steps) | 0.76 s to 40.9 s; `touch` only 1.7 s |
| `index --full`, gitleaks (`incr-steps-gotail-R.jsonl`) | 7.5 s (command return; enrichment continues in the background) |
| `watch` convergence to the fresh graph after a change | 28-67 s (20 steps) |
| hook `pre-tool` / `post-tool` / `freshness`, 100 calls each | p50 126-342 ms, p99 253-1,690 ms, 1 of 900 calls over 2 s (2.55 s, `post-tool Edit`) |
| `graphlume version` (baseline for the above) | p50 46 ms, p99 93 ms |

## 6. Not tested, and why

- **Network paths**: `upgrade`, `indexers install`, `deps warm`, `semantic enable`, `index pull`, `scip pull`,
  `snapshot pull --from https://…` only checked for a clean offline refusal (no network allowed).
- **`service install` for real**: `launchctl` is a shim that logs and exits 1, so a loaded login service was never
  observed; `service install/uninstall` were run only against the shim.
- **`ui` and `view` servers**: started and killed at the 8 s cap; their HTTP surfaces were not exercised here.
- **Windows and Linux**: darwin/arm64 only.
- **The tail of the gitleaks step set in the U variant** (`rapid_20_edits` onward): the U driver crashed at that step
  (its read-only SQLite open raced an index swap); the R variant's tail was re-run with a fixed driver
  (`drv/incr_tail.py R`, results in section 2). The U variant is inconclusive anyway (section 2).
- **N1 root cause**: reproduced twice in 44 kills, not reproduced in 30 more aimed at the same window; the pre-index
  state of a failing trial was not captured.
- **Real-home check**: the GraphLume entry counts were equal before and after, but `~/.claude.json` and
  `claude_desktop_config.json` changed during the session; this is consistent with the user's own Claude apps, which
  write those files, and no sandboxed command was given the real `HOME`. Not proven by content diff, since the before
  snapshot holds hashes only.
- **`brief --agents-md --check` after drift**: one setup case (`brief.check.stale`) reported "current"; the driver step
  that should have made it stale is not recorded, so it is neither a pass nor a defect here.
- **MCP surface**: covered by `E2E_VERIFICATION_MCP.md`.

## 7. Where the data is

- Binaries: `/tmp/graphlume-competitive-bench/e2e-cli/bin/graphlume` (this build), `bin/graphlume-v100` (v1.0.0).
- Sandbox: `e2e-cli/env.sh`; homes under `e2e-cli/home/<leg>`; work trees under `e2e-cli/work/<leg>`.
- Drivers: `e2e-cli/drv/` — `matrix.py` + `matrix_analyze.py` (matrix), `state/{damage,kill9,migkill,mcp_race,oldrows,
  repro_del,repro_del2}.py` (state), `incr.py`, `incr_tail.py`, `incr_watch.py`, `gdigest.py`, `gdiff.py` (incremental and
  watch), `setup_clients.py`, `setup_hooks.py`, `setup_latency.py`, `setup_lib.sh` (setup), `inputs/` (inputs leg).
- Records: `e2e-cli/results/` — `matrix-runs.jsonl`, `matrix-runs2.jsonl`, `matrix-analysis.txt`,
  `matrix-analysis2.txt`; `state-*.jsonl`, `state-damage-summary.txt`, `state-kill9-*.txt`,
  `state-repro-deleted2.txt`; `incr-steps-*.jsonl`, `incr-*.log`, `incr-watch*.jsonl`; `setup-clients.jsonl`,
  `setup-clients-table.md`, `setup-cmds.jsonl`, `setup-hooks.jsonl`, `setup-hook-latency-loaded.json`.
- Leg reports already written: `e2e-cli/results/config-report.md` (config, environment, output claims, gates, export) and
  `e2e-cli/results/inputs-report.md` (hostile inputs, security negatives).
