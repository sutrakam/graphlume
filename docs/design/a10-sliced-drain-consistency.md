# A-10: Consistency of sliced incremental drains

Status: decided (2026-12-07). Implements item A-10 of `zero-node-unified-scip-plan.md` (revision 4) and answers scaling question C7.

## The problem

`incrementalInSlices` (`internal/pipeline/incremental_slices.go`) applies a large change a step at a time and commits each step onto the live run. A pass can stop between steps (budget spent, another writer waiting) and the next pass finds the rest again. Between steps, and between passes, the run holds some changed files at their new text and some at their old. Rows are never corrupt (each file is applied atomically), but an answer can join a new caller to an old callee.

Today nothing says so while a pass is running: `indexhealth` reads the autorun outcome, which is written only when the pass ends, and the resolve queue, which holds only files whose references wait. Mid-pass, health says "ready".

## Options considered

1. **Stage every step into a copy of the run and swap at the end.** True isolation. Rejected: copying a run costs about as much as rebuilding it, doubles the database while it runs, and loses the property slicing exists for (progress committed step by step survives an interruption).
2. **One write transaction across all steps.** Readers keep the old snapshot under WAL. Rejected: it holds the single writer for minutes, blocks the edit refresher, and an interruption throws the whole pass away.
3. **One read transaction per MCP tool call.** Makes one answer internally consistent at one instant. Not chosen here: it does not address the mix across steps (the committed state itself is mixed), and it touches hundreds of read sites. It stays a separate, later item.
4. **Record what is not applied yet, and say so.** Chosen.

## Decision

- The run records, in `pending_changes`, the changed files an incremental pass found and has not applied. A sliced pass writes the whole set before its first step and drops each step's files after the step commits. A pass that applies everything (sliced or not) leaves the set empty.
- **Invariant:** the set always holds every file the index has not caught up with for the current pass. It may briefly hold more (a step committed, its rows not yet dropped; a step that failed), never fewer.
- `indexhealth` counts the set: a non-empty set means state `draining` with `pending_files`, even before the pass records an outcome. A non-empty set with no pass running for 15 minutes is `stuck`, as other leftover work is.
- Every MCP answer on a run with a non-empty set carries a note giving the count. An answer whose items sit in a pending file leads with `INCOMPLETE` and names those files: what it shows for them may describe their earlier text.

## Cost

One indexed `COUNT(*)` per MCP answer and per status call. A sliced pass adds one write transaction before its first step and one after each step. An unsliced pass writes nothing when the set is already empty.

## Not covered

The resolve queue (files whose references wait for re-resolution) is already counted by health and is unchanged. Snapshot reads per tool call (option 3) remain open.
