# Harnesses and audit round: report (2026-12-07)

Branch `dev`, commits `d113bf9..f68cd17` (18 commits after `1285350`). Nothing is pushed.
`bin/` is rebuilt at `f68cd17` (version `1.1.0-rc-f68cd17`, from the public export).

## What was covered, and how

Each harness is a test that stays in the suite. It is run by default at a small size,
with an environment variable for a long run.

| Harness | Where | Default / long run | What it proves |
|---|---|---|---|
| Graph differential | `internal/graph/diff_test.go` | 80 seeds / `GRAPHLUME_DIFF_SEEDS=5000` (run: 202k queries) | SQL walk = CSR walk = a breadth-first reference, for random graphs and every query option; Paths entry points agree with each other and a reference |
| MCP contract | `internal/mcp/contract_test.go` | every tool (54) and front-door action (29), derived from registration | bounded replies, provenance, pending-update notes, bad arguments never crash, no-index guidance, output schema |
| Static rules | `internal/archtest/` | whole module, typed AST | writes only through the writer; walk opens only through the root; outbound requests only through `internal/download`; high confidence only with one candidate; MCP results framed in one place; no program run by a variable name without an allow-list reason; CLI files replaced atomically |
| Incremental vs full | `internal/pipeline/parity_random_test.go` | 4 seeds / `GRAPHLUME_PARITY_SEEDS=n` (run: 500, both engines) | after each of 22 random edit kinds, an update equals a full rebuild on every table |
| Fuzzing | 14 new targets (parse, masks, SFC, SCIP ranges, SQL guard against SQLite's tokenizer, sniffing, ignore files, shortlist, URL checks) | seeds in the suite / `-fuzz` (each run 60 s or more) | no panic, ranges valid, invariants per target |
| Crash injection | `internal/pipeline/crash_test.go`, `internal/store/compact_crash_test.go` | key boundaries / `GRAPHLUME_CRASH_TESTS=1` (485 subtests) | a process killed at any write boundary of index, reindex, refresh, sliced refresh, migrations, compaction, scip import and the compiler pass recovers to the clean result |
| Provisioning policy | `internal/cli/policy_matrix_test.go` | 396 cases / `GRAPHLUME_MATRIX_FULL=1` (1224) | never means no download; no prompt without a terminal; `--json` is one document; a refused install exits non-zero; config is unchanged on failure; offline means no request |
| JSON contract | `internal/cli/json_keys_test.go`, `json_contract_test.go` | about 120 commands | one document, snake_case keys, `[]` for empty lists, error codes |
| Terminal safety | `internal/cli/termsafe_test.go` | every read command, colour on and off | no indexed byte reaches the terminal as a control sequence |
| Docs | `internal/cli/docs_reference_test.go`, `docs_config_keys_test.go` | all commands | every command, subcommand and flag documented; stated defaults equal the code; config key lists equal the structs |

Four independent audits, each from a fresh agent:
- an end-to-end sweep of 159 commands, about 1,300 invocations;
- security and containment;
- docs against behaviour;
- portal plus CLI output contracts.

Every finding was reproduced by a failing test before it was fixed.

## Found and fixed

### From the harnesses: 26 bugs

- **Incremental vs full (5):**
  - an oversized manifest lost its problem row;
  - an oversized file that turned binary, or grew, was treated as unchanged;
  - an unread ambiguous-extension file got the wrong reason;
  - a header kept its old language when its neighbours changed.
- **Crash recovery (6):**
  - a crash mid-resolve left references pending for good;
  - a dead full reindex left a whole staging copy behind;
  - staged proof leaked;
  - the crash harness itself missed the writer pool, reset its counts per store, and had no boundaries in compaction.
- **Fuzzing (3):**
  - the read-only SQL check accepted `SELECT $a(') ; DELETE …` as one statement;
  - SFC positions were not fully shifted;
  - a negative vector dimension panicked.
- **MCP contract (3):** `prompt` gave no next step with no index; front-door errors named arguments it does not take.
- **Static rules (6):** reader-pool writes in the hook ledger and test helpers; a high binding with two candidates; ten non-atomic CLI writes; an unrooted folder listing; a CSR scan not opened read-only.
- **Policy matrix (8):**
  - refused or Node-blocked installs exited 0;
  - two JSON documents on one output;
  - the never policy unexplained;
  - a failed install cleared the declined list or wrote config first.

### From the audits: about 70 confirmed findings

The security findings were these:

1. A file name containing a newline could forge GraphLume's `SYSTEM METADATA` section, and an excerpt line could fake the end of an evidence block.
2. File names could send terminal escape sequences.
3. A committed `.graphlume/index.db` was served as-is.
   - Each index GraphLume builds is now stamped with a per-machine key, and an unstamped index is not read.
   - Indexes you built earlier are checked once and stamped.
   - Schema goes to v22.
4. A symlinked `.graphlume` was followed, and the index files were world-readable.
5. The portal hub returned its write token to anyone who asked.
6. The query tool allowed about 900 MB allocations and raw database pages.
7. Setup writers followed symlinks out of the repository.

The other findings:

- **Portal:**
  - stale page after an update;
  - `--print-url` named another project's URL;
  - 500s on bad numbers;
  - error codes;
  - `ui stop` used SIGKILL;
  - races between detach and runtime build;
  - a panic corrupted a response.
- **CLI:**
  - `--json` contracts across about 30 commands;
  - integer-flag minimums;
  - profile and client validation;
  - `doctor` missed a corrupt index;
  - `coverage import` wiped stored data on bad input;
  - trace and pprof write failures exited 0;
  - a stop command killed other users' processes;
  - an empty risk label;
  - assorted wrong messages.
- **Docs:**
  - 25 mismatches, including the default profile, `doctor`'s exit codes, flags that don't exist and a jq example;
  - about 44 undocumented flags;
  - the reference copy had drifted.

### Found by the final gate

- The public export would have failed its CI: a test read a private-only file, and `go.mod` and `THIRD_PARTY.md` were stale.
- The race detector rejected the SQL fuzz oracle's memory handling.

## Verification

- `go test ./...`: 134 packages pass, `internal/cli` included (two full runs after the last code change).
- `go test -tags cgo_parser ./internal/parse/...` passes.
- `go vet` and `golangci-lint` report 0 issues, with the default build and with `cgo_parser`.
- `scripts/publish.sh <out> --verify` printed "all CI checks passed" on the renamed export, including:
  - race-detector tests in all packages and the three `internal/cli` shards;
  - the end-to-end run;
  - a cross-compile without CGO;
  - govulncheck.
- **Speed, old `bin/` (`1285350`) against new (`f68cd17`), same repository copy, isolated homes:**
  - `index --full`: 18.5 s vs 18.0 s;
  - a second `--full`: 45.3 s vs 44.7 s;
  - an incremental update after a one-line edit: 12.3 s vs 12.0 s;
  - read commands: equal within 10 ms.

## Not covered, or left open

- **`TestHandoffJSONIsByteDeterministic`** failed once under full-suite load. It did not reproduce in more than 40 loaded runs or in two later full runs. It now prints the differing line if it fails again. Suspected cause, not shown: the 5-second git budget in `handoff` running out under load.
- **Timings found by the speed check, present in both builds and not investigated:**
  - a second `index --full` takes about 2.5 times the first;
  - an incremental update after a one-line edit takes about 12 s on a 2,900-file repository.
- **`init --indexers` exits 0 when an accepted install fails.** This is documented ("indexing always goes on"), and the compatibility gate depends on it. It is a product decision.
- **`clean --everything` and `uninstall`** stop all of this user's graphlume processes, not only registered ones. That is deliberate, so unregistered old processes also stop.
- **Portal hub token:** a process running as the same user can read the token file. This is documented.
- **The cgo parser** still uses the deprecated `SetTimeoutMicros`. The replacement in go-tree-sitter v0.25.0, the latest release, leaks on every parse.
- **Not exercised:**
  - Windows-specific paths (8.3 short names, junctions);
  - repository-config `KnownFields`;
  - the OS policy lock;
  - the watcher's handling of symlinked directories;
  - context cancellation in the graph harness;
  - downloads made by external tools (npm, go install, docker pull) in the policy matrix;
  - the streamed `StageProof` crash path (covered at registry level only);
  - the full `VACUUM` crash path.
- **Release items for the owner:**
  - `docs/operations/verifying-a-release.md` and `editors/vscode/README.md` still name `satyendrakumarsingh`; whether that is right depends on where the release workflow runs;
  - removing the leftover agent worktrees and branches (all fully merged);
  - origin release steps.
