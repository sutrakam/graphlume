# Handover: v1.1.0 batches (2026-12-06)

Read [CONTEXT.md](CONTEXT.md) first for the rules and background. This file says where the work stands and how to continue it.

## Where it stopped

The `v110-all` workflow was running all ten batches in order and was stopped on request during batch 1.

| Batch 1 task (plan: [batch-01](2026-12-06-v1.1.0-batch-01-quick-fixes.md)) | Commit |
|---|---|
| 1. C-15 tests cannot reach the network | `448b9bc` |
| 2. A-1 sliced runs report every counter | `a4d9d0f` |
| 3. A-3a registry writes use the writer connection | `40f069c` |
| 4. U-8 Recommended Action names languages once per command | `ee2523c` (committed by hand after the stop; its two `-run` tests pass) |
| 5. U-9 Android is information, not ⚠ | not started |
| 6. U-10 `init` closing line points at `graphlume status` | not started |
| 7. C-13 "Proven only" keeps routes in the Pipeline view | not started |

Batch 1 base (HEAD before any batch-1 task): `49de10000c628717fbdc678661da4d52a86…` (`49de100`). Batches 2–10 have not started, and they have no detailed plans yet. Each batch run writes its own plan.

`release-gate/e2e-audit` was merged into `dev` locally on 2026-12-06. Continue on **`dev`**. Nothing has been pushed.

Not run since the stop: the batch 1 review, the batch 1 package suites, and the full gate. `bin/` is still an old build.

## How to continue

1. `git checkout dev && git log --oneline -8`, and check that `ee2523c` (task 4) is in the history.
2. Load the `workflow-authoring` skill, then run the script in this folder, starting at batch 1, task 5, and reviewing batch 1 from its original base:

   ```
   Workflow({
     scriptPath: "docs/superpowers/plans/v110-all.workflow.js",
     args: { fromBatch: 1, fromTask: 5, base: "49de100" }
   })
   ```

   The script runs batches 1 to 10 in order. Each batch is planned, implemented one commit per task test-first, reviewed once on `git diff base..HEAD`, fixed for confirmed findings (at most 2 rounds), then checked by its package suites (one fix round on failure). A batch that fails stops the run. To resume a stopped run, re-invoke with `resumeFromRunId`, or with new `fromBatch`/`fromTask`/`base` args.
3. After batch 10: the release gate in [master plan §6](2026-12-06-v1.1.0-master.md): `go test ./...` in the background, `scripts/publish.sh <scratch>/pubcheck-final --verify`, Playwright at 1280/1440/1920, rebuild `bin/`, CHANGELOG/README.
4. Hand `bin/graphlume` to the owner. Ask before any push, tag or release.

## Files

- [CONTEXT.md](CONTEXT.md): rules, background, decisions, known pitfalls.
- [2026-12-06-v1.1.0-master.md](2026-12-06-v1.1.0-master.md): batches, verify suites, dependencies, token and test rules, release gate.
- [2026-12-06-v1.1.0-batch-01-quick-fixes.md](2026-12-06-v1.1.0-batch-01-quick-fixes.md): batch 1 tasks with full code.
- [v110-all.workflow.js](v110-all.workflow.js): the workflow script (takes `fromBatch`/`fromTask`/`base` args).
- [../../design/zero-node-unified-scip-plan.md](../../design/zero-node-unified-scip-plan.md): the design plan (rev 4) that defines every item id.
- `docs/plans/2026-12-06-codebase-gaps-audit.md` (from the other agent, on dev): the audit the design plan's §5 corrects.
