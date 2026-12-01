# v1.1.0 fixes: execution plan (shared testing, one merge)

Date: 2026-11-29. Owner instruction: plan properly, test once after the fixes,
merge into dev; save tokens and repeated work.

## Rules from here on

- Implementers run only the targeted tests for what they change
  (`go test -run '<their tests>' ./<pkg>`), plus `go build ./... && go vet ./...`.
  No full package suites, no lint, no race per fix.
- No per-task spec + quality review rounds. Small follow-up fixes: the
  controller reads the diff. One whole-branch review before the merge.
- Everything is tested once, together, in the shared gate (step 5). Failures
  there are fixed in one batch; only the failing packages are re-run.
- Corpus runs happen once, in the gate; they double as E's acceptance.

## Steps

1. **In flight — finish as is.**
   - Plan E Tasks 6–9 review fixes (Svelte staging/remap).
   - Plan A part 2 (schema v6) through its 100 ms gate (the benchmark is its
     acceptance; it stays).
2. **Plan E acceptance (Tasks 10, 13): no separate runs.** Covered by the
   gate's compatibility run in terminal mode (`COMPAT_TTY_YES=1` accepts the
   svelte2tsx offer and the Rust toolchain), sveltekit and rust repositories.
3. **C1–C6 as one plan, one implementer, in order C1 → C6.** Each fix with a
   targeted unit test. One measurement at the end
   (`scripts/bench/profile-phases.sh … 3` on go-multimodule and ts-large)
   checks all six budgets from the C addendum together. A missed budget is
   recorded as a known limitation, not retried.
4. **Plan F part 1: CHANGELOG `[1.1.0]`** (work of this session + A–E results
   and known limitations), written while step 3 runs.
5. **Shared gate, once, on the final branch commit:**
   - `go build ./... && go vet ./...`, golangci-lint (whole module; the 7
     older issues listed, not fixed);
   - full test suite (arm64), race tests once;
   - `scripts/ci-local.sh`;
   - 15-repository compatibility run, both modes (no-terminal and
     `COMPAT_TTY_YES=1`);
   - MCP old/new output diff; public export `--verify`.
6. **One whole-branch review** (`dev..fixes/v1.1.0`), findings fixed in one
   batch, affected packages re-run.
7. **Merge `fixes/v1.1.0` into local `dev`** (merge commit; dev has the UI
   hub session's commits). Readiness report records each gate and the commit.
   No push, no tag, no release.

## Known follow-ups (readiness report, not in this release)

- npm dependencies of pinned packages are not digest-locked (lockfile).
- C# under Docker: a timed-out image check can still offer a pull.
- Go 1.24.2 here cannot fetch opentelemetry-go's dependencies (needs 1.26).
- 7 older lint issues (ux.go, guide.go, resolve.go, missed.go, uihub).
