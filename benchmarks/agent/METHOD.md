# Method: does GraphLume help an agent finish real code tasks?

This is the method for an external report. It is not a product feature. No run has been made. The runs cost money and are decided later. Nothing here claims a result.

[PREREG.md](PREREG.md) fixes the experiments, the arms, the tasks, the analysis and the decision rules. This file explains the method around them. If the two disagree, PREREG.md and its dated amendments win.

## 1. Question

Does an agent that can ask GraphLume finish more tasks, or finish them for less, than the same agent without it?

Two sub-questions, as in PREREG.md:

- E1: which MCP profile serves the agent best (`compact`, `minimal`, or `compact` with `anthropic/alwaysLoad`)?
- E2: with the same MCP profile, do hooks change the outcome (no hooks, deny with outline, targeted Read hint, narrowed Read)?

## 2. Arms

Every arm runs the same agent (Claude Code, `claude -p`), the same model, the same prompt and the same turn limit. Only the arm file in `arms/` differs.

| Experiment | Arm | What it is |
|---|---|---|
| E1 | `control` | No GraphLume. No MCP server, no hooks. |
| E1 | `gl-compact` | MCP server, `compact` profile. |
| E1 | `gl-minimal` | MCP server, `minimal` profile. |
| E1 | `gl-compact-alwaysload` | `compact`, with the tool schema always loaded. |
| E2 | `hook-off` | `compact` MCP, no hooks. |
| E2 | `hook-A` | `compact` MCP, pre-tool hook (deny with outline). |
| E2 | `hook-Aplus` | hook-A plus the post-tool hook (targeted Read hint). |
| E2 | `hook-B` | hook-Aplus plus `read_rewrite = "targeted"`. |

So the harness does support "with hooks" against "MCP only": compare `hook-A`, `hook-Aplus` or `hook-B` with `hook-off`.

What the harness enforces in every arm:

- the `graphlume` CLI is denied through Bash by `block-cli.py`, so the control cannot reach GraphLume through the shell, and every denial is counted as `contamination`;
- `--strict-mcp-config` and `--setting-sources project,local`, so the user's own settings and servers do not leak in;
- the child process gets a minimal environment (see `run.sh`);
- the same `--allowedTools` list: Read, Grep, Glob, Edit, Write, a few Bash prefixes (go build, vet, test, git diff, status, log, ls) and the GraphLume MCP tools.

## 3. Tasks

### 3.1 The existing set

The 25 files in `tasks/`, checked by `validate_tasks.py`:

- 20 non-control tasks in five categories: shared-method (5), interface-dispatch (4), tests-one-hop (4), impact (3), edit-mid-file (4);
- 5 controls, where the answer does not need a code graph;
- 21 read tasks and 4 edit tasks;
- four public Go repositories, each at a pinned 40-character commit.

A read task asks a question. It succeeds if the final answer holds every string in `truth.expect_all` and none in `truth.expect_none`. An edit task asks for a change. It succeeds if its `check` command exits 0 in the work tree and no file was truncated.

Every truth is computed by `scripts/bench/agenttruth` with go/types, with nothing from GraphLume. The command is in each task's `truth.source`.

Be plain about the mix: only 4 of 25 tasks are scored by running code. Most are scored by comparing an answer to a computed truth. "Task success via tests" applies to those 4. A report from this set must say so.

### 3.2 A public task set (option, not decided)

A later round may add a public set of real issue-fix tasks, where each task is a repository at a commit, an issue text, and hidden tests that fail before the fix and pass after it. Taking it needs a download decision by the maintainer. Nothing is downloaded now.

Rules if it is added:

- it is a second, labelled round with its own pre-registration, never merged into the first round's numbers;
- the task list, the sample drawn (with its seed) and the exclusions are written down before the first run;
- tasks whose tests cannot run in the bench container are dropped by a rule fixed in advance, not by looking at results;
- the harness must be extended first (see "Not yet built").

## 4. Metrics

All are columns of `results.jsonl`, one row per run.

| Metric | Column | How it is measured |
|---|---|---|
| Task success (primary) | `success` | `score.py`, as in 3.1. An errored or failed run scores 0 (intention to treat). |
| Errored run | `errored`, `exit_code` | `errored` is 1 when the transcript has no result event: the run crashed, was killed or wrote nothing. `exit_code` is the exit status of `claude`, or 124 when `run.sh` killed the run for passing `--timeout` (default 1800 seconds, run through `with-timeout.py`, which needs only python3). A timed-out run is always errored, whatever its partial transcript holds. A run that hits the turn limit has a result event, so it is a failure, not errored. |
| Cost | `cost_usd` | `total_cost_usd` from the run's result event. Errored runs are left out of the cost, token, turn and time means. |
| Tokens | `total_tokens` | input + cache read + cache creation + output, from the result event. |
| Turns | `turns` | `num_turns`. |
| Wall time | `wall_s` | Seconds around the `claude` call. Index time is not included. |
| Context at the end | `residual_context_tokens` | What the model saw on its last turn. |
| Reading | `read_calls`, `read_bytes` | Read tool calls and the bytes they returned. |
| GraphLume use | `graphlume_calls` | Calls to `mcp__graphlume__*`. |
| Damage | `truncating_writes`, `blind_writes`, `interlock_fires` | See below. |
| Contamination | `contamination` | Denied attempts to run the CLI. |

Wrong edits. The harness has no single "wrong-edit rate". It has these proxies, all on edit tasks and all reported:

- edit-task failure, which is `1 - success` on the 4 edit tasks (the `check` failed);
- `truncating_writes`: files that lost more than half their lines, unless the task allows a rewrite;
- `blind_writes`: a Write to a file with no full Read of it first.

A rate over wrong edits that passed the `check` is not measured. See "Not yet built".

Tool calls. `turns`, `read_calls` and `graphlume_calls` are recorded. A count of all tool calls is not. See "Not yet built".

## 5. Sample size and power

Design: each task is run in every arm, 5 repeats per task and arm. The unit of analysis is the task. Repeats of one task are not independent, so a task's repeats are averaged first, then arms are compared task by task.

Runs per experiment: 25 tasks x 4 arms x 5 repeats = 500.

What this can detect. Let `s` be the standard deviation, across tasks, of the paired difference in per-task mean success. The 95% interval for the mean difference has a half-width of about `1.96 * s / sqrt(N)`, where `N` is the number of tasks (25).

- The success rule is non-inferiority with a margin of 3 percentage points: the lower bound must be at least -0.03.
- If the true difference is 0, the rule passes only when `1.96 * s / 5 <= 0.03`, so `s <= 0.077`.
- With 5 repeats, a task's mean success moves in steps of 0.2. A single task that differs by one repeat adds 0.2 to the spread.

So the 3-point margin passes only if the two arms are almost identical on nearly every task, for example when both are at or near 100%. On a set where arms differ on several tasks, the interval will be wider than 3 points and the rule will fail even if GraphLume is no worse. That is a property of 25 tasks, not a flaw to hide. The report must say which of these happened. If it fails for lack of power, the right wording is "not shown non-inferior", never "no difference".

For cost, the rule needs the upper bound below 0. With the same formula, a mean saving of `d` needs `s_cost <= d * sqrt(N) / 1.96`, with `s_cost` the spread of per-task cost differences. Plug in the observed spread from a pilot, not a guess.

Before the paid runs, fix `s` from a small pilot (see 9) and decide whether to add tasks or repeats. More repeats shrink noise inside a task but not the spread across tasks. Only more tasks shrink the latter.

## 6. Randomisation and seeds

- `run.sh` builds the full list of (task, arm, repeat) and shuffles it once with `random.Random(seed)`. The default and pre-registered seed is `--seed 1`. The order mixes arms, so drift in time (model load, cache state, network) is spread across arms instead of landing on one.
- Runs are sequential. Each run starts from a fresh clone at the pinned commit, so no run sees another's edits.
- The bootstrap in `analyze.py` is seeded (`--seed 1`, 10,000 resamples) and is deterministic.
- The model samples with its own randomness. The harness does not fix a model seed, and Claude Code offers none. Repeats exist to measure that noise.

## 7. Blinding

The scorer is a program, not a person. `score.py` takes the task and the work tree and decides success by string match or by running `check`. It does not use the arm to decide. The arm name is written to the row afterwards.

What this does not cover:

- the person who reads results can see arm names in `results.jsonl`;
- an agent can see its own tools, so it is not blind to its arm.

If anyone reads transcripts to judge quality, they must get them with the arm hidden. The harness has no tool for this. See "Not yet built". The pre-registered analysis does not depend on any human judgement.

## 8. Analysis

As in PREREG.md section 7 and 8, with no change:

- `analyze.py RESULTS.jsonl --baseline A --treatment B`, paired by task, bootstrap over tasks, 10,000 resamples, seed 1;
- the mean paired difference with a 95% interval for `success`, `cost_usd`, `total_tokens`, `turns` and `residual_context_tokens`, overall and per category;
- truncating writes per arm;
- the decision rule: promote only if success is non-inferior (lower bound >= -3 points), cost is lower (upper bound < 0) and the treatment has zero truncating writes.

Every category is reported, including those where GraphLume loses. Categories hold 3 to 5 tasks, so per-category intervals are wide. They are descriptive, not tests.

Errored runs. Success is intention to treat: an errored run counts as a failure, so a crash cannot make an arm look better. Cost, tokens, turns and context are means over runs that did not error, because an errored run has no real cost. A task whose runs all errored in one arm drops out of those metrics for that pair, and stays in success. The report gives the errored count per arm, and a sensitivity table with errored runs dropped from every metric, success included. The decision rule uses the main table, not the sensitivity table.

The metrics `wall_s`, `read_bytes`, `read_calls` and `graphlume_calls` (means over runs that did not error) and `truncating_writes`, `blind_writes`, `interlock_fires` and `contamination` (totals over every run) are in `results.jsonl`. `analyze.py` prints them per arm. They have no interval and no decision rule, and are labelled descriptive.

No analysis choice may be made after seeing results. Anything extra is labelled exploratory.

## 9. Cost estimate

Write the cost of a round as a formula, then fill in values on the day of the run.

```
runs   = tasks * arms * repeats
tokens = I*p_in + CR*p_cr + CC*p_cc + O*p_out        per run
cost   = sum over runs of tokens cost
```

- `I`, `CR`, `CC`, `O`: input, cache-read, cache-creation and output tokens of a run (the harness records all four);
- `p_in`, `p_cr`, `p_cc`, `p_out`: the model's price per token for each, taken from the provider's price list on the day, and recorded in the report with the date;
- the harness records `cost_usd` per run as reported by Claude Code. Use it for the actual cost. Use the formula for the estimate before the run.

To estimate before the run, do a pilot: a few tasks, all arms, 1 repeat. Take the mean `cost_usd` per run `c` and the mean wall time `w`. Then:

```
estimate = runs * c * (1 + safety)
duration = runs * w          (runs are sequential)
```

`safety` is a margin chosen in advance for outliers and retries. PREREG.md section 9 gives a price range per run taken from another published study. It is an estimate for planning, not a measurement of this harness. Replace it with `c` from the pilot.

The pilot's runs are not part of the study. Its results are kept and published as a pilot.

## 10. Threats to validity

- Small, narrow task set. 25 tasks in 4 Go repositories, 4 of them edits. Results do not carry to other languages or to large repositories.
- Tasks chosen to suit a code graph. Most categories (callers, impact, dispatch) are questions a graph answers well. Controls are 5 of 25. The report must say that the set is not a sample of everyday work.
- Truth from go/types. It is independent of GraphLume, but it can be wrong or incomplete itself. Read tasks use string match, so a correct answer in a different format fails, in every arm alike.
- Model drift. A hosted model can change under the same id. The model id and the Claude Code version are recorded per row. Run all arms of a round close in time.
- Prompt caching. Cache state can lower cost for runs that follow similar ones. The shuffle spreads this across arms but does not remove it.
- Failed runs. A crashed run has no cost. `errored` marks it, success counts it as 0, and cost leaves it out, so it cannot make an arm look cheaper. If one arm errors much more often, its cost mean rests on fewer runs. The errored count and the sensitivity table show this. A run killed by the timeout is errored. A slow but healthy run can hit the timeout, so set it well above the longest run seen in the pilot.
- Index time. GraphLume arms pay index time before the run, and `wall_s` leaves it out. The report states the index time separately.
- Turn limit. `--max-turns 40` ends long runs as failures. It is the same in every arm, but it can favour whichever arm is faster.
- Hook and profile are tuned together. E2 arms differ in more than one detail, so a win cannot be pinned on one part.
- Contamination. The CLI is blocked, but an agent might read GraphLume's data files with Read. The harness counts CLI attempts, not file reads.
- Author bias. The authors of the tool wrote the tasks and the harness. This is why the method is fixed first, and why raw data, scripts and losses are published.
- Multiple comparisons. Many metrics and categories. Only the pre-registered rule decides. Everything else is descriptive.

## 11. How to reproduce

Needs: the bench container (`bench/Dockerfile`), `ANTHROPIC_API_KEY`, `git`, `python3`, `claude`, and `graphlume` on PATH for GraphLume arms. `run.sh` refuses to run outside a container. It spends real money.

First, the checks that spend nothing:

```bash
cd benchmarks/agent
python3 validate_tasks.py tasks
python3 -m unittest test_analyze test_harness
```

A dry run of the harness uses `stub-claude.sh` in place of the model: it runs the whole pipeline and spends nothing, but it needs the container and network to clone the repositories (pass `--claude benchmarks/agent/stub-claude.sh` and set `STUB_ANSWER`). Do it only when the run is approved.

The paid run, for example for E1:

```bash
benchmarks/agent/run.sh --tasks benchmarks/agent/tasks \
  --arms control,gl-compact,gl-minimal,gl-compact-alwaysload \
  --repeats 5 --seed 1 --timeout 1800 --out results/agent-e1 --model <MODEL_ID>
```

Then, for each treatment arm:

```bash
python3 benchmarks/agent/analyze.py results/agent-e1/results.jsonl \
  --baseline control --treatment gl-compact
```

Before the first paid run, per PREREG.md: the maintainer approves the spend and tags the commit (for example `bench-prereg-r1`).

## 12. What will be published

- raw `results.jsonl` and every transcript (`runs/*/transcript.jsonl`), summaries, diffs and stderr logs;
- the task files, the arm files, and the scripts, at the tagged commit;
- the analysis output for every arm pair, per category and per task, with losing rows kept;
- the pinned model id, Claude Code version, date, bench image digest, and the prices used;
- runs that errored, with counts per arm;
- negative and inconclusive results, with the wording "not shown" where power was short;
- any deviation from this file or PREREG.md, as a dated amendment, with the reason.

Nothing is dropped because it looks bad. If a result is withheld, the report says that it was and why.

## 13. Not yet built

These are needed by the method above and the harness does not have them. They are not described as present anywhere in this file.

- A count of all tool calls per run (only `turns`, `read_calls`, `graphlume_calls` exist).
- A wrong-edit rate on edits that pass `check`. It needs a second check or a diff review.
- Intervals and a decision rule for `wall_s`, `read_bytes`, `graphlume_calls` and the damage counters. They are only descriptive now.
- A power or minimum-detectable-effect calculation from a pilot, as a script.
- A tool that hides arm names when a person reviews transcripts.
- A way to count reads of GraphLume's data files as contamination.
- Support for the public task set: an importer that turns each task into a `tasks/` file, a runner for its hidden tests, and a build image per repository.
- Support for languages other than Go in `validate_tasks.py` and the truth tool.
- A cost estimator that reads a pilot's `results.jsonl` and prints the estimate from section 9.
