# Research: agent UX, tokens, accuracy calibration and benchmarks

Track: items the final review did not fully accept (`final-review.md` §3.2 items 11, 15 and 18; the §3.3 rows on hooks, ranged reads and the compact profile; §3.4 B-M8) and `bp-skeptic-r2.md` B1, B2 and B9.

- Written 2026-12-02. The repository was read only; this file is the only write.
- Code references are `file:line` at the working tree on branch `dev`.
- External sources were fetched on the same day. Anything not checked against a primary source is marked **[unverified]**.

---

## 0. Facts found in this pass that change an earlier ruling

| # | Fact | Evidence | Effect on the ruling |
|---|---|---|---|
| F1 | **`graphlume accuracy` scores the edges that survived withdrawal.** The review marked this [unverified]; it is now confirmed. The heuristic side is read from the live `edges` table (`internal/registry/accuracy.go:240-244`), and `prior_*` columns correct only edges the compiler *upgraded*. `WithdrawContradictedCalls` **deletes** the edges it contradicts (`internal/registry/contradicted.go:45-141`), and it runs inside `resolve` (`internal/pipeline/compilerindex.go:573-586`, plus `compilerrestore.go:176`). `accuracy --help` tells users to run it after `resolve` (`internal/cli/accuracy.go:62-66`). | A heuristic edge the compiler proved wrong disappears from the table. Its call site then scores as **"no edge" (a recall miss), not as a false positive**. Published precision is inflated and recall deflated by the same edges. | B2/item 11 condition 1 is a bug in shipping code, not a precaution for future code. It applies to every `graphlume accuracy` and `doctor --resolution-precision` figure taken after a compiler import that withdrew anything. |
| F2 | **`benchmarks/run_agent_eval.sh` is not an agent eval.** It runs no model. It compares `grep -rnw` plus a full `cat` of every matching file with one `graphlume --json callers` call, in bytes (`benchmarks/run_agent_eval.sh:1-25, 100-127`). The real agent rounds were run by hand (`docs/BENCHMARKING.md:322-610`). | The B1 promotion rule ("promote only if `run_agent_eval.sh` shows fewer turns, equal success, zero truncating writes") cannot be evaluated: the script measures none of those. | A real harness is needed (§1 and §6). |
| F3 | **Claude Code defers MCP tool schemas by default.** "Only tool names and server instructions load at session start." Tool search is on by default on current models (code.claude.com/docs/en/mcp, "Scale with MCP tool search", "Configure tool search"). A server can force a tool to load up front with `_meta["anthropic/alwaysLoad"]`. | In Claude Code, the profile's schema cost (980 / 2,650 / 6,600 tokens) is **not** paid on every request. Before first use only the tool **names** are paid; after a tool loads through `ToolSearch`, its definition is paid. The "per request" argument holds only for clients that load tools up front, or with `ENABLE_TOOL_SEARCH=false`. | B9: the case for compact over minimal *in Claude Code* rests on selection and turn count, not schema bytes. Use the agent eval, not schema size. The review already said so; this makes it the only valid criterion. |
| F4 | **PostToolUse can replace a built-in tool's output.** `updatedToolOutput` "Replaces the tool's output … before it is sent to Claude", "also works for built-in tools". A value that does not match the tool's schema "is ignored and the original output is used." PreToolUse also gained a fourth decision, `"defer"` (only with `-p`). | code.claude.com/docs/en/hooks, PostToolUse and PreToolUse decision control | Adds a third Read design (§1, alternative C) that the review did not consider. |
| F5 | **SWE-bench Verified is being dropped for contamination.** OpenAI stopped reporting it on 2026-02-23 and recommends SWE-bench Pro. | openai.com/index/why-we-no-longer-evaluate-swe-bench-verified/ | Item 15's "SWE-bench token and dollar claims" should not rest on Verified (§6). |
| F6 | **There are more than two low-tier figures; there are at least ten.** `docs/accuracy.md` alone gives 0-2.8% (:30, :102), 0.3% (:1355, :1465), 8.2% / 36.0% / 0.0% per rule and 11.1% pooled (:804-809), 16.7% (:954), 18.4% (:1547), 0.0% (:1600), and 32.9-94.0% per project, hand-judged and weighted (:280-290). `BENCHMARKS.md:45` gives 66%. | Repository | B-M8 is a measurement-definition problem, not a reconciliation of two numbers (§5). |
| F7 | **Unsourced speed and token claims already ship in the docs**, beyond the blueprint: "sub-millisecond" (`docs/concepts/architecture.md:134`, `docs/DESIGN_AND_ARCHITECTURE.md:186`, `docs/getting-started/quickstart.md:587`) and "10k–30k tokens per query" against "500–1,500" (`docs/concepts/why-not-vector-rag.md:188`). | Repository | Items 3 and 7: clean these up together with the blueprint claims. |
| F8 | **The MCP server cannot tell the hook what the agent last looked at.** The audit log "carries no arguments" (`internal/mcp/auditsummary.go:164`), and the MCP server never sees Claude Code's `session_id`. A **PostToolUse hook on `mcp__graphlume__*`** sees `session_id`, `tool_input` and `tool_response`. | Repository and hooks reference | This is the only clean channel for B1's "target known from a prior explore/symbol answer" (§1). |
| F9 | A small fourth profile inconsistency: `activeProfile` reports `compact` as `minimal` in usage stats (`internal/mcp/usage.go:961-967`). | Repository | Fold it into the B9 fix. |

---

## 1. PreToolUse Read hook: deny+outline vs additionalContext vs a ranged-read rewrite

**(a) Why we disagreed.** The blueprint wanted `additionalContext` as the default, which adds tokens rather than saving them. The advocate's `updatedInput` ranged read has no input to choose a range from, and it risks silent truncation and permission bypass.

### (b) Research

**Claude Code hooks reference** (code.claude.com/docs/en/hooks, fetched 2026-12-02):

PreToolUse `permissionDecision`:
- It takes four values: `allow`, `deny`, `ask`, and the new `defer`.
- `allow` "skips the permission prompt".
- Deny and ask rules "are still evaluated regardless of what the hook returns".
- Precedence is deny > defer > ask > allow.

`permissionDecisionReason`:
- For `deny` it is "shown to Claude".
- For `ask` it is shown to the user.
- For `allow`/`defer` it goes to the debug log only.

So the current deny+outline does reach the model.

`updatedInput`:
- It "Replaces the entire input object".
- Permission rules are evaluated "against the input your hook returns".
- It combines with `allow` to auto-approve, or with `ask` to show the modified input to the user.
- With no decision, in auto mode "Claude Code can deny the changed call" ("a hook changed this call's input after auto mode reviewed it"), and Claude can resend.

`additionalContext`:
- It is "added to Claude's context alongside the tool result", wrapped in a system reminder.
- The docs advise phrasing it as "factual statements rather than imperative system instructions", because imperative text "can trigger Claude's prompt-injection defenses".

PostToolUse:
- `updatedToolOutput` replaces output for built-in tools too.
- A value with the wrong shape is ignored, so it fails open.
- "Telemetry captures the original output."
- `decision:"block"` only adds a reason next to the original output.
- The **Read output shape is not documented** on that page **[unverified]**.

Size limits:
- `additionalContext` and stdout are capped at 10,000 characters. Past that, the output goes to a file with a 2,000-character preview.
- `router.go:22` already bounds output at 8 KiB.

Read input:
- The documented fields are `file_path`, `offset` and `limit`.
- `pages` is not documented there, but the guard checks it anyway (`router.go:287`), which is harmless.

**Current code:**
- `router.go:284-337`: Read guard. It skips when `offset`/`limit`/`pages` are given, when the file has ≤ `ReadMinLines` lines (default **250**, `hookrouter/config.go:37`), or when the outline is not smaller than the file. Otherwise it denies with an outline that tells the agent how to read a range or the whole file (`outline()`, `router.go:381-401`).
- `types.go:90-100`: `rewrite()` sets no permission decision; `deny()`.
- The ledger records `Raw` (file bytes not read) and `Compressed` (outline bytes) per call (`router.go:85-87`).
- `gain` already labels the Read figure an **upper bound**, because "the parts read afterwards are not subtracted" (`internal/cli/gain.go:27-33`).
- No PostToolUse hook exists anywhere (grep: none).

**What other code-graph tools do** (upstream sources, 2026-12-02):

- **codebase-memory-mcp** (DeusData, README "Agent setup: skills, profiles, and hooks"):
  - "Search and read hooks: Adds relevant graph context to supported searches and flags recorded coverage gaps after supported file reads."
  - "Hook augmentation is context-only and fail-open: it does not replace or block the requested tool call."
  - Hooks are on by default, with `--no-hooks` to turn them off.
  - That is the `additionalContext` design. It is positioned as *assistance*, not as token saving.
- **Serena** (oraios/serena, `docs/02-usage/030_clients.md`; `src/serena/hooks.py`):
  - Hooks are "optional and are not generally recommended", and are an "alpha feature".
  - The `remind` PreToolUse hook counts consecutive Grep/Read calls per session, persisted under `~/.serena/hook_data/<session_id>` (thresholds 3 Grep, 3 Read, 4 mixed). It **denies** with a reminder to use the symbolic tools, then stays silent for 120 s (`_MIN_DENY_INTERVAL_SECONDS`).
  - A separate `auto-approve` hook returns `allow` for Serena's own tools.
  - So Serena uses deny, keeps per-session state, and has a cooldown.
- **CodeGraph** (colbymchenry/codegraph README):
  - It uses a **UserPromptSubmit** hook (Codex) that front-loads index context for how/where/what-affects prompts, capped by `additionalContextLimit = 10000`.
  - In its benchmark it uses a **PreToolUse deny hook to block its own CLI in both arms**. Without that block, 26 of 28 control runs reached the tool through Bash.
  - Its README also reports that its answers leave **~80% more retrieval context resident** at session end (VS Code: 67k vs 18k tokens). That is a cost axis the review did not consider.

### (c) Alternatives

| | Design | Tokens | Correctness risk | Notes |
|---|---|---|---|---|
| A | **Deny + outline (current)** | One extra turn with the outline (≤ 8 KiB), then a ranged read | None: the agent knows it has not read the file, and Claude Code's own read-before-edit state is not set **[unverified that a denied Read leaves no read state]** | Already shipped. Weakness: the agent still has to pick the range itself. |
| A+ | **Deny + outline + targeted hint.** A PostToolUse hook on `mcp__graphlume__.*` records `(session, file, symbol, start, end)` from each `explore`/`symbol`/`context` answer in `hooks.db`. The Read deny for that file opens with: "Your last GraphLume answer named `Foo` at lines 120-188: offset=110 limit=90." | Same turn count as A. The second read is better aimed. | None new | Uses F8. Small: `hookledger` already keys by session. |
| B | **Targeted ranged rewrite (opt-in).** Only when A+'s focus record exists for this file and session (≤ N minutes old): `updatedInput` = clone with `offset`/`limit` around the recorded range; **no** `permissionDecision`. `additionalContext` says, factually: "This Read returned lines a-b of N. The file was not read in full." | Saves the extra turn when the focus is right | Silent narrowing, the truncating-Write hazard | Requires an **interlock**: a PreToolUse guard on `Write` that denies a full overwrite of a path whose only Reads in this session were narrowed. That turns the hazard into a guarantee instead of a hope. Auto mode may deny the changed call (docs), so it must fail back to A. |
| C | **PostToolUse truncation.** The Read runs. If the result is over the threshold, `updatedToolOutput` replaces it with the head of the file, the outline and an explicit "TRUNCATED by GraphLume" marker. | One turn. Disk is still read, but context is saved. | Claude Code believes the file was read in full **[unverified]**, so it needs the same Write interlock. The Read output schema is undocumented, so a wrong shape silently becomes a passthrough. | Promising, but blocked on the undocumented shape. Prototype only. |
| D | **`additionalContext` only** (codebase-memory-mcp style) | **More** tokens | None | Keep it rejected as a *saving*. Acceptable as an opt-in "assist" mode for Grep (a ≤300-token callers summary), labelled as costing tokens. |

Not recommended: B or C with `"allow"`. It is privilege escalation, as the review ruled, and the docs confirm that `allow` skips the prompt.

### (d) Recommendation

- **Default A+.** Add the PostToolUse focus recorder and the targeted line in the deny reason. Also add Serena's lesson: when the same session asks for the same whole file a **second time** after a deny, let it through. The agent insisted, and denying again costs a turn for nothing. `hookledger` already stores `Hash(path)` per session (`router.go:72`).
- **Experiment B behind `read_rewrite = "targeted"`** in `pipeline.toml`, with the Write interlock. **C** stays a spike until the Read output shape is confirmed from a real PostToolUse payload (log `tool_response` once).
- **Effort:**
  - A+: S (2-3 days: a PostToolUse subcommand, a ledger table, a deny-text change, tests).
  - B plus interlock: M.
  - C: S spike.
- **Risk:**
  - A+: low. The hint is wrong only if the agent changed target, and it is still a deny.
  - B: medium, which is why it is opt-in with the interlock.
- **Eval protocol** (new `benchmarks/agent/`, not `run_agent_eval.sh`; see F2):
  1. Use 20 or more pre-registered tasks on pinned public repositories. Each **edit** task has its change in the middle of a file of more than 250 lines; each *read* task asks a question about a symbol in such a file. Include 5 controls where the right answer is in the first 100 lines.
  2. Arms: (0) no hook, (A) deny+outline, (A+), (B), optionally (C). Run headless: `claude -p --output-format stream-json --strict-mcp-config --settings <arm>.json`, with the model and Claude Code version pinned. In **every** arm, a PreToolUse hook blocks the `graphlume` CLI through Bash, as CodeGraph found necessary.
  3. Run at least 5 repeats per task and arm, interleaved in random order.
  4. Metrics, all from stream-json:
     - task success (tests pass, plus a diff check against the reference);
     - total tokens split into input, cache-read, cache-creation and output;
     - `total_cost_usd`;
     - turns;
     - Read calls and bytes of Read results;
     - **truncating writes**: a `Write` to a path with no full Read in the session, or any write that drops lines outside the reference diff;
     - interlock fires.
  5. Decision rule, fixed before running:
     - B is promoted only if success is non-inferior to A (paired difference, lower 95% bound ≥ −3 pp), total cost is lower (paired bootstrap 95% CI below 0), and there are **zero** truncating writes.
     - A+ replaces A if it is non-inferior on success and lower on turns.
- **Verification test:**
  - Unit: the focus record produces a deny reason that contains the range.
  - A second identical whole-file Read in the same session passes through.
  - The interlock denies `Write` after a narrowed read and allows it after a full read.
  - The rewrite carries no `permissionDecision` (assert as in the existing `rewrite()` tests).

### (e) URLs
- https://code.claude.com/docs/en/hooks
- https://github.com/DeusData/codebase-memory-mcp (README, "Agent setup")
- https://github.com/oraios/serena/blob/main/src/serena/hooks.py
- https://github.com/oraios/serena/blob/main/docs/02-usage/030_clients.md
- https://github.com/colbymchenry/codegraph (README, "Benchmark Results", "Codex prompt hook")

---

## 2. Default MCP profile: compact vs minimal vs standard

**(a) Why we disagreed.** "Compact saves 10K+ tokens per turn" is wrong, and three code paths disagree on the default.

### (b) Research

**The defaults in code** (the review counted three; there are more):

| Where | Default |
|---|---|
| `config/config.go:105`, `:713` | `minimal` |
| `serve` | `minimal` |
| `cli/setup.go:27`, `:48` | `standard` |
| `cli/init.go:407` | `compact` |
| `serve_team.go:393` | team tokens, `minimal`. A different concept: a permission scope. |
| `mcp/usage.go:961-967` | reports `compact` as `minimal` |

Schema sizes come from `BENCHMARKS.md:115-123`: compact 980, minimal ~2,650 (8 tools), standard ~6,600 (19), full ~14,780 (50). The compact bound is enforced by `internal/mcp/profilebudget_test.go:15`.

**Anthropic tool-use docs** (platform.claude.com, tool search tool):
- "Claude's ability to pick the right tool degrades once you exceed 30–50 available tools."
- Use tool search with "10 or more tools" or "more than 10k tokens".
- "Keep your 3–5 most frequently used tools non-deferred."
- Deferred tools "are not included in the system-prompt prefix", so prompt caching is preserved.
- Modifying tool definitions invalidates the whole cache: tools, then system, then messages (tool-use-with-prompt-caching).

**Prompt caching prices** (prompt-caching page):
- Cache reads cost 0.1× base input, **0.05× on Opus 5.5 / Sonnet 5.5**.
- 5-minute writes cost 1.25×; 1-hour writes 2×.

**Claude Code** (code.claude.com/docs/en/mcp):
- Tool search is on by default. Only names and server instructions load up front (F3).
- Server instructions and up-front descriptions are cut at 4,096 characters; descriptions loaded through search at 16,384.
- `_meta["anthropic/alwaysLoad"]` lets one tool load up front.

**Cost arithmetic:**
- In a client that loads up front with caching, standard's ~6.6k tokens cost about 6.6k × 1.25 once, then about 6.6k × 0.05-0.1 per request. Over a 40-request session on Opus 5.5 that is ≈ 8.3k + 13k ≈ **21k token-equivalents**, against ≈ 3.1k for compact.
- That is real but small next to the ~58k fixed per-run overhead the repository measured (`docs/BENCHMARKING.md:357`).
- In Claude Code with tool search, the difference is a few dozen tokens of names.

Other clients:
- Cursor and others may load all tools up front and may cap tool counts **[unverified]**.
- In those clients the per-request cost and the 30-50-tool selection cliff apply in full. Only `full` (50) is in the cliff.

### (c) Alternatives

| | Option | For | Against |
|---|---|---|---|
| 1 | `compact` everywhere | Smallest in every client. One name to discover. Already `init`'s choice. | The front door hides 19+ actions behind an `action` enum, so selection moves inside one schema. Whether agents use it as well is unmeasured. |
| 2 | `minimal` everywhere | Named tools (`callers`, `search`) match how agents phrase needs, which helps tool search. | 2.7× compact's schema in clients that load up front. |
| 3 | Per-client default | Compact for clients that load up front, minimal for Claude Code (deferral makes the size moot) | More code paths. Clients change behaviour, so it drifts. |

### (d) Recommendation

1. **Define one constant now**: `config.DefaultProfile`. Make `config.go:713`, `setup.go` and `init.go` read it, and make `usage.go:961` stop folding compact into minimal. Add a test asserting that the three flag defaults equal the constant. **Effort S, risk low.** Pick `compact` for now (status quo for `init`, which most users run) until the eval says otherwise.
2. **Decide compact vs minimal with the §1 harness.** Two arms × the same 20 or more tasks × at least 5 repeats, on Claude Code with tool search **on**, plus one client that loads up front.
   - Primary metric: task success.
   - Secondary: `total_cost_usd`, turns, and whether the agent used GraphLume at all. Discoverability under tool search is the real risk for a single tool called `graphlume`.
   - Test a third arm: compact with `_meta["anthropic/alwaysLoad"]: true` on the front door. It is ~980 tokens up front and cached, and saves the `ToolSearch` turn.
3. **Docs:**
   - Replace "per request" in `BENCHMARKS.md:115` with "per request in clients that load tools up front; in Claude Code (tool search on) only the name loads until first use".
   - Keep the server instructions under 4,096 characters, because that is where tool search finds GraphLume.
4. **Verification:** `TestDefaultProfileAgreement`; `graphlume tool list --profile $(default)` in CI.

### (e) URLs
- https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-search-tool
- https://platform.claude.com/docs/en/agents-and-tools/tool-use/tool-use-with-prompt-caching
- https://platform.claude.com/docs/en/build-with-claude/prompt-caching
- https://code.claude.com/docs/en/mcp ("Scale with MCP tool search", "MCP output limits and warnings")

---

## 3. "explore under 1 ms": what latency to publish instead

**(a) Why we disagreed.** An MCP call crosses stdio JSON-RPC and several SQL reads. Sub-ms is not plausible end to end and has never been measured.

### (b) Research

What the repository already measures:
- From a new process, CLI answers take 0.15-0.66 s on very large repositories (`BENCHMARKS.md:79-90`).
- The median answer is 86-88 ms in the competitor run (`BENCHMARKS.md:133-141`; the measurement path, CLI vs MCP, is **[unverified]**).
- The refresh check has a warm p95 of 248 ms with the check and 133 ms without on a 17,700-file repository (`internal/mcp/refresh.go:42-47`).

The MCP audit already keeps a per-tool latency histogram with p50/p95/p99 (`internal/mcp/auditsummary.go:159-161, 176-178`). But its first bucket is ≤5 ms, so it cannot resolve anything under 5 ms.

Existing Go benchmarks run in-process on a 100k-symbol synthetic index (`internal/mcp/perf_bench_test.go:94, 150`). They measure function cost, not what an agent waits for.

What an agent waits for is the client's tool-call round trip. Claude Code only exposes timeouts (`MCP_TOOL_TIMEOUT`); there is no documented latency metric to quote.

### (c) Alternatives

1. **Report in-process microbenchmarks (µs).**
   - For: precise.
   - Against: misleading as "what the agent sees". This is how "sub-ms" claims arise.
2. **Report warm server round trip, p50/p95/p99 per tool**, over a fixed query mix on named, pinned repositories, measured by a stdio MCP client (`go-sdk` client) from request write to response read.
   - For: honest and reproducible.
   - Against: needs a small harness.
3. **Report the cold CLI (new process).** Already published. It is the worst case.

### (d) Recommendation

- Publish **(2) and (3)** side by side, per repository size band (small / ~20k files / ~80k files), with p50/p95/p99, n, machine, load average and build.
- Add 1 ms and 2 ms buckets to `latencyBucketBounds`, so that `graphlume stats` can show the same metric from real sessions.
- Wording: "warm `explore` answers in X ms p50 / Y ms p95 on <repo> (n = 500 calls)".
- Delete the "sub-millisecond" lines (F7), or reword them as "in-process graph traversal of N edges in X µs (microbenchmark)".
- **Effort:** S (a `scripts/bench/mcp-latency` client, bucket change, docs). **Risk:** low. Note the bucket change alters `auditsummary` output, so update the tests.
- **Verification:** the harness emits JSON with per-tool percentiles; a CI smoke run on GraphLume's own repository asserts the JSON shape, not thresholds, in line with the repository's no-gate rule (`accuracy.go:38-41`).

### (e) URLs
- https://code.claude.com/docs/en/mcp (timeouts; no latency metric)
- https://modelcontextprotocol.io/specification (stdio transport) **[not re-fetched this pass]**

---

## 4. Self-calibrating resolver: an offline table, and how to calibrate

**(a) Why we disagreed.** Runtime per-repository demotion breaks determinism. An offline table is acceptable only with conditions: pre-withdrawal scoring, typed rule ids, minimum n, and caps for languages with no oracle.

### (b) Research

**Repository facts:**
- F1 shows survivorship is live today.
- Rule identity is still a free-text `detail` string. The typed `ResolutionReason` (C5) must come first, as the review said.
- The method already has good bones:
  - judging only lines the compiler resolved to one target, and only when that target is the callee (`docs/accuracy.md:487-518`, `:387-405`);
  - per-rule tables (`docs/accuracy.md:782-809`);
  - population-weighted hand samples (`docs/accuracy.md:273-290`).
- One clustering example in the repository: one name produced 144 wrong `high` edges on scrapy (`docs/accuracy.md:55-70`). **Edges are not independent.**

**Methods:**

- **Wilson score interval** (Wilson 1927; Brown, Cai & DasGupta 2001, *Statistical Science* 16(2)): good coverage at small n and p near 0 or 1. It assumes i.i.d. trials, which clustered edges violate.
- **Beta-binomial / empirical-Bayes shrinkage**: treat each (language, rule, repository) precision as drawn from a Beta prior fitted across repositories, so small cells shrink toward the rule's pooled rate. The between-repository variance is estimated, not assumed away. This fits the actual structure here: the same rule, many repositories, very uneven n.
- **Cluster bootstrap** (resampling repositories, or target names, with replacement): gives an honest interval under within-cluster correlation. It is the simplest correct tool here.
- **Isotonic regression** (Zadrozny & Elkan 2002): calibrates a *continuous* score into probabilities. GraphLume's rules are categorical and the tiers discrete, so there is no score to make monotone. Not applicable, unless rules gain a numeric evidence score later.
- **Conformal prediction / conformal risk control** (Angelopoulos & Bates, arXiv:2107.07511; Angelopoulos et al., "Conformal Risk Control", arXiv:2208.02814): gives finite-sample guarantees under **exchangeability**. A new user repository is not exchangeable with the corpus, so the guarantee would be on paper only. Not recommended for tier assignment. Useful vocabulary for a disclaimer.

**How static-analysis tools set confidence:**

- **CodeQL**: `@precision` ∈ {low, medium, high, very-high}, "the percentage of query results that are true positives". The style guide says these are "added by GitHub staff after the query has been tested", with **no published numeric mapping**. It is a staff-assigned label, not a calibrated estimate.
- **Semgrep**: rule metadata `confidence` HIGH / MEDIUM / LOW is defined qualitatively ("high true positives", "some false positives", "a fair amount of false positives") and tied to rule technique (taint and metavariable checks vs search mode). It is also author-assigned.
- **Google Tricorder / "Lessons from building static analysis tools at Google"** (Sadowski et al., ICSE 2015; CACM 2018) used an "effective false positive" rate measured from developer feedback, with a bar of about 10% for analyses shown at review time **[figure from memory, unverified this pass]**.
- **Facebook Infer** (Distefano et al., CACM 2019, "Scaling static analyses at Facebook"): uses fix rate on diff-time reports as the quality signal **[unverified this pass]**.
- **Takeaway:** the industry norm is author-assigned labels, plus field signals at best. A measured, interval-bounded, per-language table would be **stricter than CodeQL or Semgrep**. That is an honest differentiator, provided the method is published.

### (c) Alternatives

1. **Wilson LB per (language, rule), n ≥ 200** (the review's version). Simple, but its interval is too narrow under clustering.
2. **Cluster-bootstrap LB per (language, rule), with at least R distinct repositories.** Honest about clustering, and still simple.
3. **Hierarchical beta-binomial** (pooled across languages for one rule, partial pooling by language and repository). Best use of sparse cells, but more machinery to explain, and it must not borrow across languages for oracle-less languages.

### (d) Recommendation: a concrete pipeline (`scripts/bench/calibrate`, offline, run per release)

1. **Corpus.** Pinned public repositories, with at least 5 per language that has an oracle (Go via go/types; TS, Python, Java, C#, C++, Rust and Ruby via pinned SCIP indexers). The manifest is committed with SHAs.
2. **Phase H (heuristic).** `index` + `resolve --no-compiler` (or the equivalent flag) gives snapshot `H.db`. Nothing is withdrawn.
3. **Phase C (oracle).** Copy `H.db`, then `scip import` **with withdrawal disabled** (a new `--no-withdraw` flag on the bench path only), or import into a separate truth DB. Adjudicate **every H edge** at edge level with the existing `accuracyCTE` predicates. Outcomes are `correct`, `wrong` or `unadjudicable`, keyed by `(language, ResolutionReason, repository, target name)`. Also add an `edge_withdrawals` audit row to the production path (id, tier, reason, run), so that `graphlume accuracy` can count withdrawn edges as false positives (this fixes F1 for users).
4. **Coverage.** Report the adjudicable fraction per cell. Cells below 30% coverage are flagged, because the adjudicable subset (in-repository targets) is not the population.
5. **Estimate.** Point precision plus a **cluster-bootstrap 95% lower bound** (10,000 resamples over repositories). Use Wilson on n_eff = n / design effect as a cross-check.
6. **Tier rule (deterministic).** Floors: `high` needs LB ≥ 0.90, `medium` LB ≥ 0.50; otherwise `low`.
   - A cell changes tier only if it has ≥ 5 repositories **and** ≥ 200 adjudicated edges **and** the LB crosses the floor by ≥ 2 pp. That hysteresis stops tiers flapping between releases.
   - Oracle-less languages: capped at `medium` and marked `uncalibrated`; never borrowed.
7. **Ship.** A generated `calibration_table.go` (language, reason → tier, n, LB, date, corpus hash). The CHANGELOG gets the table diff. The equivalence gate compares edge sets and targets, and lists tier changes separately against the table diff.

**Effort:** M after C5 lands. That is about 1 week: the `--no-withdraw` flag, the withdrawal audit table, bootstrap, codegen and CI wiring.

**Risk:**
- Medium. Tier changes alter user-visible answers, which is why there is hysteresis and a CHANGELOG entry.
- The withdrawal audit table adds write cost to `resolve`. It is small, because withdrawals are few. Measure it.

**Verification:**
- (i) **Fixture test for F1:** a two-file repository where the heuristic binds `x.Foo()` wrong and SCIP contradicts it. `accuracy` must report one FP before and after withdrawal (it fails today).
- (ii) The bootstrap is deterministic under a fixed seed.
- (iii) Codegen round trip: the table built from the committed corpus results equals the committed table.

### (e) URLs
- Brown, Cai & DasGupta, "Interval Estimation for a Binomial Proportion" (2001): https://projecteuclid.org/journals/statistical-science/volume-16/issue-2/Interval-Estimation-for-a-Binomial-Proportion/10.1214/ss/1009213286.full **[URL not re-fetched]**
- Angelopoulos & Bates, conformal tutorial: https://arxiv.org/abs/2107.07511
- Conformal risk control: https://arxiv.org/abs/2208.02814
- Zadrozny & Elkan 2002 (isotonic calibration), KDD **[not re-fetched]**
- CodeQL metadata: https://codeql.github.com/docs/writing-codeql-queries/metadata-for-codeql-queries/
- CodeQL style guide: https://github.com/github/codeql/blob/main/docs/query-metadata-style-guide.md
- Semgrep rule confidence: https://docs.semgrep.dev/contributing/contributing-to-semgrep-rules-repository
- Sadowski et al., "Lessons from building static analysis tools at Google", CACM 2018 **[unverified this pass]**

---

## 5. Low-tier precision: 66% vs 0-2.8% (and eight more figures)

**(a) Why we disagreed.** Both figures are true for their own populations. Quoting either without its judge, unit, population and n is misleading (§3.2 item 11, B-M8).

### (b) Research: why the figures differ (F6)

| Dimension | `BENCHMARKS.md:45` (66%) | `docs/accuracy.md:30` (0-2.8%) | Others in `accuracy.md` |
|---|---|---|---|
| Judge | Human | Compiler (scip-go/-typescript/-python) | Mixed |
| Unit | Sampled edge | Edge on an unambiguous line (the call-site rule was added later, :387-405) | Edge or call site (the `accuracy` command uses the *strongest tier at a site*, `registry/accuracy.go:43-48`) |
| Population | 14 projects, 14 languages; includes calls to targets the compiler cannot adjudicate | 3 languages, 5 repositories, 218 edges; in-repository targets only | Per rule, per project |
| Build / date | Round 2, 2026-11-13, after the receiver and re-tiering changes | Before the receiver fix and before rules moved between tiers (:109-131, :816-829) | Various |
| Weighting | Sample proportion (pooled) | Population | "Weighted" by rule population (:276-279) |
| Survivorship | None (hand) | Possibly post-withdrawal (F1) **[depends on build]** | — |

Two drivers matter most:
1. **Tier membership changed between builds.** Rules were re-tiered, so "low" is a different set of edges in each measurement.
2. **The compiler can adjudicate only in-repository targets on unambiguous lines.** Low edges are disproportionately the ambiguous ones, so compiler-judged low precision is taken from the hardest corner of the population.

### (c) Alternatives

1. **Publish only compiler-judged figures.** Reproducible, but blind to non-adjudicable edges, and absent for 30+ languages.
2. **Publish only hand-judged figures.** Covers everything, but has n ≈ 20-30 per cell and judge subjectivity.
3. **Stratified combination.** Compiler judgement on the adjudicable stratum, plus a hand-judged random sample of the non-adjudicable stratum, combined as P = c·P_compiler + (1−c)·P_hand with c the adjudicable fraction, and a cluster bootstrap over repositories. Both strata are reported alongside the combination.

### (d) Recommendation: one protocol, written once in `docs/accuracy.md` §Method, every number tagged

- **Unit:** an edge (CALLS + INSTANTIATES), as emitted by `resolve` **before** any withdrawal (the §4 Phase H snapshot).
- **Population:** every such edge in the tier, on a pinned corpus. The corpus hash is printed.
- **Judge:**
  - the compiler where adjudicable, using the existing rules;
  - otherwise two independent human judges on a stratified random sample, with written criteria (target is the definition actually reached at runtime for the static receiver type) and inter-rater agreement (Cohen's κ) reported.
- **Estimate:** strata plus the stratified combination, with a cluster-bootstrap CI over repositories, and a per-language row where n allows.
- **Label:** every published precision carries `judge · unit · population · n · build · date`. `BENCHMARKS.md` "At a glance" shows **only** tiers with a combined estimate; until then it shows `low` as "a hint; precision 0-66% depending on method; see accuracy.md". It must never show 66% alone.
- **Marketing rule:** never quote `low` precision as a selling point. It already is not one (`BENCHMARKS.md:162`).

**Effort:** S for the docs and labels. M for the stratified harness, which shares §4's pipeline. **Risk:** low. The headline `high` number may move down.

**Verification:**
- A docs lint, a `scripts/` check, that flags any `%` within 80 characters of "`low`"/"`medium`"/"`high`" lacking a `judge:`/`n=` tag in `BENCHMARKS.md`/README.
- The calibration harness reproduces both legacy figures when restricted to their old populations, as a sanity check.

### (e) URLs
- Cohen's κ: standard; any statistics text **[not fetched]**
- The rest is internal to the repository.

---

## 6. `graphlume-bench`: a minimal credible public benchmark

**(a) Why we disagreed.** The blueprint wanted to "prove" unbuilt targets, include a private repository and name competitors. It had no pre-registration and no variance.

### (b) Research

**Responsible practice:**

- **Pre-registration and statistics for LLM evals.** Miller, "Adding Error Bars to Evals" (Anthropic, arXiv:2411.00640) recommends:
  - reporting the standard error of the mean;
  - **clustered** standard errors when questions are grouped;
  - **paired** differences when two systems answer the same questions;
  - resampling to reduce within-question variance;
  - power analysis before running.
- **"AI Agents That Matter"** (Kapoor et al., arXiv:2407.01502) argues for:
  - reporting cost jointly with accuracy (Pareto);
  - controlling for repeated runs and variance;
  - holdouts against overfitting the benchmark.
- **SWE-bench Verified:** 500 human-validated tasks (93 annotators, three labels each). OpenAI **stopped reporting it on 2026-02-23** for training contamination and recommends SWE-bench Pro (F5). It is also a *solve-rate* benchmark, and GraphLume's claim is about cost and correctness of code navigation, which solve rate measures only indirectly.
- **CodeGraph's published method** is the closest peer precedent:
  - `claude -p` headless with `--strict-mcp-config`, model ID pinned, a date;
  - **median of 4 runs per arm**, 7 repositories, one question per repository;
  - tokens = input + cache read + cache creation + output, per turn;
  - `total_cost_usd`;
  - **CLI blocked in both arms**, with a contamination count;
  - a separate **residual-context** measurement.
  - Weak points: n = 1 question per repository, medians without intervals, vendor-run.

**The existing harness** (repository):
- `scripts/bench/cold-index.sh`, `incremental.sh` and `profile-phases.sh` (speed);
- `scripts/bench/impactaccuracy` (impact F1 vs commits);
- `scripts/bench/agenttruth` (go/types ground truth for callers and tests);
- `scripts/compare/sample.py` (competitor sampling);
- `benchmarks/run_agent_eval.sh` (bytes only, F2);
- six hand-run agent rounds with honest "no advantage" results (`docs/BENCHMARKING.md:322-597`).

### (c) Alternatives

1. **Deterministic-only bench** (accuracy, speed, answer bytes). Cheap and fully reproducible. It says nothing about agents.
2. **Agent bench on own tasks** (paired, pre-registered). This is the right claim surface. It costs model spend: about 20 tasks × 2 arms × 5 repeats ≈ 200 runs; at the CodeGraph-observed $0.3-2.4 per run, that is ~$60-500 per model per release **[estimate]**.
3. **SWE-bench Pro public subset with and without GraphLume.** Recognisable, but its solve rate is noisy at affordable n, contamination is unclear **[unverified for Pro]**, and its tasks are mostly Python.

### (d) Recommendation: a minimal credible `graphlume-bench` = 1 + 2, packaged

- **Layout.** `bench/` with a `Dockerfile` (pinned base, Go, the SCIP indexer pins from `indexers pins`), `corpus.toml` (public repositories plus SHAs; no pulse), and `tasks/*.yaml`. Each task has a question, a scoring function and a truth source (`agenttruth`, SCIP, or a test command).
- **Pre-registration.** Commit `tasks/` and `PREREG.md` (metrics, arms, the decision rule, n, the analysis script) and tag it **before** any run. The report prints the tag's SHA. Tasks added after a run go to a second, labelled round.
- **Track D (deterministic)**, every release:
  - accuracy by the §5 protocol;
  - cold index, plus incremental p50/p95 over a 20-edit trace;
  - warm MCP latency p50/p95/p99 (§3);
  - answer bytes;
  - schema per profile.
  - Losing rows are shown, e.g. cold index 3-6× slower than tool A (`BENCHMARKS.md:146`).
- **Track A (agent)**, per model per quarter:
  - at least 20 tasks across categories where the graph should help (shared method names, interface dispatch, tests one hop away, impact) **and** controls where it should not (unique names; round 1 showed parity there);
  - paired arms;
  - at least 5 repeats, randomised order;
  - pinned model ID, Claude Code version and date;
  - `--strict-mcp-config`;
  - CLI blocked in both arms, with the contamination count reported.
- **Metrics:**
  - success;
  - `total_cost_usd`;
  - tokens split into four;
  - turns;
  - wall time;
  - **residual context** at session end.
- **Report:** paired mean differences with clustered (by task) 95% CIs, the per-task table, and the raw JSONL published.
- **Competitors:** anonymised, unless their maintainers reproduce the setup.
- **Effort:** M (≈ 1-2 weeks): reuse `agenttruth`, wrap `claude -p`, write the analysis script. **Risk:** low technically. The reputational risk is that it shows no advantage, which the repository already accepts (`BENCHMARKING.md:347-366`).
- **Verification:**
  - the analysis script reproduces a frozen sample JSONL to fixed numbers in CI;
  - the Docker build in CI;
  - a dry run with a stub "model" that echoes truth, which must score 100%.

### (e) URLs
- https://arxiv.org/abs/2411.00640 (Miller, Adding Error Bars to Evals) **[URL not re-fetched; ID from memory]**
- https://arxiv.org/abs/2407.01502 (Kapoor et al., AI Agents That Matter) **[URL not re-fetched; ID from memory]**
- https://openai.com/index/introducing-swe-bench-verified/
- https://openai.com/index/why-we-no-longer-evaluate-swe-bench-verified/
- https://github.com/colbymchenry/codegraph (README, "Full benchmark details")

---

## 7. Token savings: measuring and publishing them honestly

**(a) Why we disagreed.** "10K+ per turn" is arithmetically wrong. The real schema difference is ~5.6k, paid once and cached, and in Claude Code it is now mostly deferred (F3).

### (b) Research

The repository is already disciplined in places:
- "Do not quote a token saving for GraphLume. There is no measurement that supports one." (`docs/BENCHMARKING.md:362-366`)
- `gain` marks the Read guard's figure as an upper bound and the Grep guard's as an estimate (`internal/cli/gain.go:27-33`).

But there are unsourced claims elsewhere (F7). And round 3 measured an 8.6% token saving on one task class, while rounds 1, 2, 4 and 5 measured +0.7% to +9% (`docs/BENCHMARKING.md:347, 420, 487, 521, 547`).

The token accounting is defined by the API:
- input, `cache_read_input_tokens`, `cache_creation_input_tokens`, output;
- each priced differently: cache read 0.1×, or 0.05× on Opus/Sonnet 5.5.

So "tokens" and "cost" can diverge sharply. CodeGraph reports both, plus residual context, and found context grows while throughput falls.

### (c) Alternatives

1. **Publish only schema-size differences.** True, but trivial, and misleading under tool search.
2. **Publish hook ledger savings (`gain`).** Real per-user data, but an upper bound: follow-up reads are not subtracted.
3. **Publish paired agent-eval deltas (§6 Track A).** The only honest "saves X" claim, and scoped to its task set.

### (d) Recommendation

**Rules for any token claim:**
- a paired task-level delta with a CI;
- "per task", never "per turn";
- both tokens and `total_cost_usd`;
- model, n, date and task set named;
- category breakdown, including the categories where it loses.

**Fix `gain`'s upper bound.** Add a PostToolUse recorder for `Read` (the same subcommand as §1 A+). It logs the bytes of each Read result by session and path hash, so net saving = raw − outline − Σ(follow-up reads of that path within the session). This is measurable with data the hook will see.

**Docs:**
- Remove or source F7's lines.
- Change `BENCHMARKS.md`'s profile table caption (§2).
- Add residual context to the agent bench.

**Effort:** S (docs and the PostToolUse recorder, shared with §1). **Risk:** low.

**Verification:**
- A ledger unit test: deny (raw 40 KB, outline 2 KB) followed by a ranged read of 6 KB in the same session gives net 32 KB, not 38 KB.
- The docs lint from §5 extended to "tokens" claims without a source link.

### (e) URLs
- https://platform.claude.com/docs/en/build-with-claude/prompt-caching
- https://code.claude.com/docs/en/hooks (PostToolUse `tool_response`)
- https://github.com/colbymchenry/codegraph ("A note on context")

---

## Summary table

| Item | Recommendation | Effort | Risk |
|---|---|---|---|
| 1 Hooks | Default deny+outline **plus a targeted hint** from a PostToolUse recorder on `mcp__graphlume__*`; a second ask passes. Ranged rewrite opt-in with a **Write interlock**. PostToolUse truncation is a spike. Real harness, not `run_agent_eval.sh`. | S / M / S | low / med / low |
| 2 Profile | One `DefaultProfile` constant (compact for now) plus an agreement test. Decide compact vs minimal vs compact+`alwaysLoad` by agent eval with tool search on. | S | low |
| 3 Latency | Warm MCP round trip p50/p95/p99 per tool plus cold CLI. Add 1-2 ms buckets. Delete the "sub-ms" lines. | S | low |
| 4 Calibration | Pre-withdrawal snapshot, edge-level adjudication, cluster-bootstrap LB, hysteresis, oracle-less cap, generated table. **Fix F1 in `accuracy` now.** | M (after C5) | med |
| 5 Low-tier | One protocol: stratified compiler + hand judgement, every number tagged judge/unit/population/n/build/date. | S-M | low |
| 6 Bench | A pre-registered package with a deterministic track and a paired agent track (≥20 tasks × ≥5 repeats); not SWE-bench Verified. | M | low |
| 7 Tokens | Paired per-task deltas with CIs and cost; net `gain` via a PostToolUse Read recorder; remove unsourced claims. | S | low |
