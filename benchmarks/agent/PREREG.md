# Pre-registration: the paired agent eval

Written before any run. Change it only by adding a dated amendment below, never in place.

The method around this file, with power reasoning, threats and what is not yet built, is in [METHOD.md](METHOD.md).

## 1. Questions

- (E1) Does `compact`, `minimal` or `compact` with `anthropic/alwaysLoad` serve agents best, with Claude Code tool search on?
- (E2) Does the targeted Read hint (hook-Aplus) or the narrowed Read (hook-B) beat deny with outline (hook-A)?

## 2. Arms

- E1: `control`, `gl-compact`, `gl-minimal`, `gl-compact-alwaysload`.
- E2: `hook-off`, `hook-A`, `hook-Aplus`, `hook-B`.

The graphlume CLI is blocked in every arm, and blocks are reported as `contamination`.

## 3. Tasks

The 25 files in `tasks/`, at the commit that adds this file. Tasks added later go to a second, labelled round.
Every truth is computed with go/types by `scripts/bench/agenttruth`, with nothing from GraphLume; the exact command is in each task's `truth.source`.

## 4. n

5 repeats per task and arm, in an order shuffled with `--seed 1`.

## 5. Pinned

Model id, Claude Code version (`claude --version`), date, and the bench image digest. All are recorded in each row (`model`, `claude_code_version`) and in the report.

## 6. Metrics

- primary: `success`;
- secondary: `cost_usd`, `total_tokens` (input + cache read + cache creation + output), `turns`, `residual_context_tokens`, `read_bytes`, `truncating_writes`, `blind_writes`, `interlock_fires`, `contamination`, `wall_s`.

## 7. Analysis

`benchmarks/agent/analyze.py` at this commit, paired by task, bootstrap over tasks, 10,000 resamples, seed 1. Every category is reported, including those where the treatment loses.

## 8. Decision rules

- A treatment is promoted to default only if all three hold: success is non-inferior (lower 95% bound >= -3 pp), cost is lower (upper bound < 0), and there are zero truncating writes.
- hook-Aplus replaces hook-A if success is non-inferior and turns are lower (upper bound < 0).
- The profile default (`config.DefaultProfile`) changes only on the E1 rule.

## 9. Budget

At $0.3-2.4 per run (the published range of another code-graph tool, an estimate), 25 tasks x 4 arms x 5 repeats = 500 runs per experiment, about $150-1,200.
**MAINTAINER ACTION:** approve the spend, and run it in the bench container (`run.sh` refuses to run outside one).

## 10. Publication

Raw `results.jsonl` and transcripts, the per-task table, and this file's commit sha.
**MAINTAINER ACTION:** tag the commit (for example `bench-prereg-r1`) before the first run. Tagging is left to the maintainer.

## Amendments

### 2026-12-12 (before any run): which secondary metrics are tested

Section 6 lists `wall_s`, `read_bytes`, `truncating_writes`, `blind_writes`, `interlock_fires` and `contamination` as secondary metrics. Section 7 says the analysis is `analyze.py`, which computes paired differences with intervals only for `success`, `cost_usd`, `total_tokens`, `turns` and `residual_context_tokens`, and counts `truncating_writes` per arm. The others are recorded in every row of `results.jsonl` and are reported as per-arm means, as description, with no interval and no decision rule. No decision in section 8 uses them except `truncating_writes`. Nothing else in this file changes. See [METHOD.md](METHOD.md).
