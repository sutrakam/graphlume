# GraphLume benchmarks

Every number on this page comes from a result file in this repository or from a command you can run yourself, and each one names its source. Where a result is unflattering it is here too, because a benchmark page that only shows wins is not one you should trust.

**Read every time here as a ceiling, not a typical figure.** All runs were on a shared 14-core Apple M4 Pro with other work on it (load averages are in the source files). Run the commands in [Reproduce them](#reproduce-them) on your own machine before you treat any number as a target.

- [At a glance](#at-a-glance)
- [Accuracy](#accuracy)
- [Symbol lookup](#symbol-lookup)
- [Speed and memory on real repositories](#speed-and-memory-on-real-repositories)
- [Keeping up with edits](#keeping-up-with-edits)
- [What the agent pays in context](#what-the-agent-pays-in-context)
- [Against other code-graph tools](#against-other-code-graph-tools)
- [Where it is weak](#where-it-is-weak)
- [Reproduce them](#reproduce-them)

---

## At a glance

| | Result | Source |
|---|---|---|
| `high`-confidence edges that are correct | **405 / 420 (96%)**, hand-checked on 14 projects the work was not tuned on (judge: human, n=420) | hand-checked, 13 Nov 2026 |
| Calls found in the sampled files | **450 / 529 (85%)** (judge: human, n=529) | same |
| Definitions found, 14 languages | **3,081 / 3,106**, 12 spurious (judge: human, n=3,106) | same |
| Callers of one symbol in a 1.5-million-symbol index | **0.66 s** from a new process (Linux kernel) | large-repository run, 13 Nov 2026 |
| Re-index after a two-file edit, django (7,090 files) | **0.83–1.06 s** | [performance](docs/performance.md#the-update-path-on-django) |
| Re-index with nothing changed, django | **0.13–0.21 s** | same |
| MCP schema an agent loads per request | **1,468 tokens** (`compact`) to 18,618 (`full`) of name, description and input schema; `tools/list` as sent is about 1,530 to 26,105 | `graphlume tool list --profile <p>`, 30 Dec 2026 |

| Relationships in this repository proved by the Go compiler | read from `graphlume status` on the current index; the share moves with every resolve | `graphlume status` |

---

## Accuracy

Correctness was judged **by hand**, one sampled edge at a time, on 14 open-source projects in 14 languages that the resolver was not tuned on. Two rounds were run with fresh samples.

| Confidence tier | What the tier promises | Measured, round 2 |
|---|---|---|
| `exact` | A compiler proved it (Go's type checker, or an imported SCIP index) | Not sampled: a compiler's answer is the ground truth the others are judged against |
| `high` | Stated types and strong inference | **405 / 420 correct (96%)**, from 73% (C++, 22/30) to 100% by project (judge: human, n=420) |
| `medium` | Scope and package boundaries | **249 / 259 correct (96%)** over the 9 projects that have one (judge: human, n=259) |
| `low` | A hint that a name exists | **184 / 280 (66%)** by hand (judge: human, n=280); **0.0 – 2.8%** against a compiler on Go, TypeScript and Python (judge: compiler, n=218). Not a precision claim: the two judges disagree, see [§Method](docs/accuracy.md#method). Treat it as a lead, not an answer |

| Recall and extraction | Measured |
|---|---|
| Calls in the sampled files that were found | **450 / 529 (85%)**, from 55% (JavaScript) to 100% (TSX) (judge: human, n=529) |
| Definitions, the five largest files of each of 14 projects | **3,081 of 3,106** found, 12 spurious (judge: human, n=3,106) |
| Definitions in 36 further languages, three files each | **3,495 of 4,103** found (85% recall), 107 spurious (**97% precision**) (judge: human, n=4,103) |
| The first line of an answer is true of the code | **40 of 42** answers (judge: human, n=42) |

On your own code, with a compiler index imported, `graphlume accuracy` measures precision, recall and F1 per tier and per language against the compiler.

---

## Symbol lookup

Does the name an agent types find the definition it meant? Each case is a query typed the way people type names, part of it, the wrong case, snake_case for a camelCase name (or the reverse for SQL), a typo, `Owner.member`, `package.Name`, and the definitions it means. This measures entity lookup only. Opt-in semantic search is measured separately below.

**Method.** `graphlume bench` runs each query down the ladder the `symbol` action offers, with the same registry calls in the same order: exact name (case-sensitive), then `Owner.member` against qualified names, then `match=fuzzy` (prefix, substring, letters in order, a typo or two, case ignored). The first rung that returns anything answers. Over the definitions it returns:

- **precision@1**: 1 when the first definition is an expected one;
- **precision@5**: the share of the definitions shown in the first five that are expected, divided by the number shown (up to five), so returning only the right one scores 1;
- **recall@5**: the share of expected definitions in the first five.

A lookup that returns nothing scores 0. Rates are means over cases. Five cases per corpus are **held out**: they were written before the lookup was changed, kept out of its tuning, and are reported apart.

**Measured 12 Dec 2026** on this repository's index (`fixtures/bench/self-lookup.yml`, 25 cases) and the bundled payment fixture (`fixtures/bench/payment-lookup.yml`, 24 cases):

| Corpus | Set | Cases | precision@1 | precision@5 | recall@5 |
|---|---|---:|---:|---:|---:|
| self | tuning | 20 | 0.85 | 0.61 | 0.95 |
| self | held out | 5 | 1.00 | 0.84 | 1.00 |
| payment | tuning | 19 | 1.00 | 0.70 | 1.00 |
| payment | held out | 5 | 1.00 | 0.90 | 1.00 |

| Class (both corpora) | Cases | precision@1 | recall@5 |
|---|---:|---:|---:|
| partial | 9 | 1.00 | 1.00 |
| case | 6 | 1.00 | 1.00 |
| snake | 8 | 0.88 | 0.88 |
| camel (payment only) | 2 | 1.00 | 1.00 |
| typo | 8 | 1.00 | 1.00 |
| qualified | 8 | 0.88 | 1.00 |
| package | 8 | 0.88 | 1.00 |

**What changed while measuring.** `package.Name` (`registry.FuzzyScore`, `com.pay.repository.TransactionRepository`) found nothing at first in 7 of the 8 package cases, both held-out ones included; the eighth passed only because it also named the owner (`registry.Registry.FindSymbolsByName`). A definition's qualified name holds its owners but not its package, so the qualified rung now also reads the leading segments as the directories the file sits in. After the change all 8 pass, both held-out ones included.

**Same-named definitions.** A lookup by name lists production definitions before tests, test fakes and mocks, and fixture and test-data trees, then exported first, then by path. On this corpus the rates do not move (the misses below are production definitions), but `find_symbols_by_name` now puts `Registry.FindSymbolsByName` 8th instead of 14th: the six test fakes that implement it no longer come first.

**Where it misses.** `find_symbols_by_name` ranks `Registry.FindSymbolsByName` 8th, behind seven production interfaces and adapters with the same method name, and `Registry.FindSymbolsByName` ranks it second behind the `capability.Registry` interface. precision@5 is lowest for partial and wrong-case queries (0.27 and 0.61 on this repository) because fuzzy lists every definition of each similar name.

**Speed.** A fuzzy lookup on this repository's index (58,000 definitions) took 0.8 to 1.6 s in the store, 2.7 s for a whole `graphlume` call: each of up to eight trigrams read every symbol row of the run. It now reads the run's names once, from a covering index (migration 0048), in 55 to 130 ms; the whole call takes 0.45 s, and the 25-case self lookup bench runs in 1.7 s instead of 35 s.

---

## Semantic search recall (opt-in)

Semantic search is off by default (`graphlume semantic enable` turns it on). A semantic hit is a discovery mode, never a confidence: it ranks candidates and never makes an edge `high` or `exact`.

**Method.** `internal/semantic/eval` answers each query of a set written by reading the code, never by running the tool, on two surfaces: the context pack (`context`) and the MCP `search` tool (`search`), each in three arms: lexical only, hybrid (lexical plus semantic), and semantic alone. A query is `nl` (phrased in words the code does not use) or `ident` (phrased with the code's identifier words). **R@5** is the share of expected symbols (or files, for `search`) in the first five results; **MRR** is the mean reciprocal rank of the first expected one; both in points. Half of each set is held out from any tuning (`Split`, by id) and reported apart. Corpora: this repository (`testdata/graphlume.json`) and the payment fixture (`testdata/payment-platform.json`), the same two corpora as the symbol lookup sets above. Model: the pinned built-in model. The table is computed from the committed results in `internal/semantic/eval/testdata/results/` (`TestBenchmarksSemanticTableMatchesTheCommittedRuns`).

**Measured 14 Dec 2026:**

<!-- semantic-eval:begin -->
| Corpus | Model | Surface | Arm | Queries | R@5 | MRR | nl R@5 | ident R@5 | held-out R@5 |
|---|---|---|---|---:|---:|---:|---:|---:|---:|
| graphlume | blink-code-16m-int8 | context | lexical | 80 | 43.8 | 36.9 | 18.0 | 86.7 | 40.0 |
| graphlume | blink-code-16m-int8 | context | hybrid | 80 | 53.8 | 47.3 | 32.0 | 90.0 | 52.5 |
| graphlume | blink-code-16m-int8 | context | semantic | 80 | 57.5 | 44.3 | 35.0 | 95.0 | 60.0 |
| graphlume | blink-code-16m-int8 | search | lexical | 80 | 28.8 | 26.2 | 8.0 | 63.3 | 30.0 |
| graphlume | blink-code-16m-int8 | search | hybrid | 80 | 66.2 | 51.9 | 48.0 | 96.7 | 67.5 |
| graphlume | blink-code-16m-int8 | search | semantic | 80 | 61.2 | 45.9 | 40.0 | 96.7 | 60.0 |
| payment-platform | blink-code-16m-int8 | context | lexical | 32 | 59.4 | 27.7 | 40.0 | 91.7 | 56.2 |
| payment-platform | blink-code-16m-int8 | context | hybrid | 32 | 65.6 | 32.7 | 50.0 | 91.7 | 62.5 |
| payment-platform | blink-code-16m-int8 | context | semantic | 32 | 87.5 | 72.2 | 85.0 | 91.7 | 87.5 |
| payment-platform | blink-code-16m-int8 | search | lexical | 32 | 17.2 | 18.8 | 0.0 | 45.8 | 15.6 |
| payment-platform | blink-code-16m-int8 | search | hybrid | 32 | 89.1 | 77.1 | 85.0 | 95.8 | 90.6 |
| payment-platform | blink-code-16m-int8 | search | semantic | 32 | 85.9 | 70.6 | 82.5 | 91.7 | 84.4 |
<!-- semantic-eval:end -->

**Reproduce.** `graphlume semantic enable`, build an index of each corpus, then run `TestRecallHarness` with `GRAPHLUME_EVAL_DB`, `GRAPHLUME_EVAL_MODEL`, `GRAPHLUME_EVAL_QUERIES` and `GRAPHLUME_EVAL_OUT` set, and `TestRecallReport` over the results.

**Verdict.** The gate is 5 points of R@5 gained on `nl` queries without losing more than 1 point on `ident` queries, on the held-out half and on both corpora. On the `search` surface the hybrid arm met it. On the `context` surface the arm chosen on the tuning half did not: it lost 8.3 points on `ident` queries on the payment fixture. Semantic search stays an opt-in discovery aid.


---

## Speed and memory on real repositories

### Three mid-size repositories

Cloned at depth 1, indexed and resolved on `darwin/arm64`. Source: [performance, three real repositories](docs/performance.md#three-real-repositories).

| Repository | Language | Files indexed | Symbols | Edges | Index | Peak RSS |
|---|---|---:|---:|---:|---:|---:|
| prometheus | Go | 1,030 | 21,429 | 35,787 | 8.8 s | 664 MB |
| nest | TypeScript | 1,929 | 13,916 | 4,064 | 3.7 s | 590 MB |
| spring-boot | Java | 9,236 | 94,304 | 119,480 | 46.4 s | 756 MB |

### Three very large repositories

Build `ac82f38`, each cloned at depth 1 and indexed from nothing. Measured on 13 November 2026.

| | VS Code | Elasticsearch | Linux kernel |
|---|---:|---:|---:|
| Files indexed | 18,757 | 42,665 | 84,603 |
| Symbols | 443,518 | 769,904 | 1,486,461 |
| Edges | 450,989 | 1,527,008 | 1,292,516 |
| Index, wall | 580 s | 942 s | 1,538 s |
| Index, peak resident | 1.50 GB | 0.99 GB | 2.20 GB |
| Resolve, wall | 227 s | 2,088 s | 281 s |
| Resolve, peak resident | 0.62 GB | 1.01 GB | 0.71 GB |

Time to answer, from a **new process** each time (a running MCP server keeps its caches warm, so an agent sees less):

| Question | VS Code | Elasticsearch | Linux |
|---|---:|---:|---:|
| Callers of one definition | 0.46 s | 0.18 s | 0.66 s |
| References to one definition | 0.47 s | 0.18 s | 0.24 s |
| Definitions by name | 0.18 s | 0.15 s | 0.18 s |
| Text search | 0.18 s | 0.15 s | 0.16 s |
| Subtypes of a widely implemented type | 1.14 s | 2.16 s | not asked |
| Dead code, first five | 2.99 s | 7.73 s | 4.63 s |
| Task context | 7.50 s | 13.96 s | 31.28 s |

Build `bdc86c9` indexed **Kubernetes** (16,486 files, 274,838 symbols) in 260 s at 2.39 GB peak and resolved it in 57 s at 0.27 GB, recorded on 13 November 2026.

---

## Keeping up with edits

django at commit `a0f2e29`: 7,100 tracked files, 7,090 discovered. Each cell is every run, wall time. Source: [performance, the update path on django](docs/performance.md#the-update-path-on-django).

| `graphlume index` on django | Time | Peak RSS |
|---|---|---|
| Nothing changed | 0.21 / 0.13 / 0.14 s | 57 MB |
| Two files changed | 1.06 / 1.03 / 0.83 s | 188 MB |
| 200 files changed | 1.98 / 2.26 s | 222 MB |
| Cold index into an empty database, for scale | 17.09 s | |

Only files whose size or modification time moved are re-read and hashed, and a file whose content hash is unchanged is not re-parsed. Inside a running `graphlume serve`, files the agent edits are refreshed before the next tool call.

---

## What the agent pays in context

Every MCP tool's schema is sent to the model on every request, so the profile you pick is a standing cost. Measured with `graphlume tool list --profile <profile>` on the current build:

| Profile | Tools | Schema per request |
|---|---:|---:|
| `compact` | 1 (a front door to all of them) | **~1,468 tokens** (~1,530 as sent) |
| `minimal` (default for `serve`) | 8 | ~3,184 tokens (~3,565 as sent) |
| `standard` | 21 | ~9,216 tokens (~12,640 as sent) |
| `full` | 55 (56 over stdio or with an estate) | ~18,618 tokens (~26,105 as sent) |

These are the schema sizes with every tool's schema loaded. A client that defers tool schemas until a tool is searched for (Claude Code's tool search) pays the full schema only for the tools it finds, so this table is the upper bound of the standing cost, not what every session pays. Measured with `graphlume tool list --profile <p>` on one build (judge: none, a byte count; n=1 build).


Answers are bounded and paged: a list carries at most a page of rows and says how many it left out, so a function with thousands of callers does not flood the context.

---

## Against other code-graph tools

"Who calls this function?" asked of GraphLume and two other code-graph tools on the same code, on 21 November 2026. All three ran at pinned versions in one Docker container with networking off. For each repository, 25 functions defined once were sampled deterministically, without regard to whether any tool finds callers for them.

| | GraphLume | Other tool A | Other tool B |
|---|---:|---:|---:|
| **prometheus** (`06170ca`), cold index | 42.7 s | **7.6 s** | 53.1 s |
| prometheus, median answer size | **322 bytes** | 999 bytes | 971 bytes |
| prometheus, median answer time | **86 ms** | 100 ms | 430 ms |
| prometheus, callers found by this tool alone | 0 | 4 | 0 |
| **GraphLume's own source**, cold index | 19.8 s | **8.1 s** | 50.7 s |
| GraphLume's source, median answer size | **332 bytes** | 1,009 bytes | 929 bytes |
| GraphLume's source, median answer time | **88 ms** | 102 ms | 438 ms |
| GraphLume's source, callers found by this tool alone | 0 | 8 | 1 |

Agreement on callers (mean Jaccard over the symbols both tools answered): GraphLume and tool A **0.96** on prometheus and **0.92** on GraphLume's source; GraphLume and tool B **0.92** and **0.95**.

How to read it:

- **Tool A indexes fastest**, by a factor of 3 to 6. GraphLume's timed step is `init`, `index` and `resolve`, including cross-file reference resolution, and tool B is the slowest of the three.
- **GraphLume's answers are a third the size and the fastest.** That matters to an agent, which pays for every byte of an answer in context.
- **The extra callers tool A finds are mostly not calls.** On GraphLume's own source they are places where a function is passed as a value (a handler table, a callback argument). GraphLume records those as references, not calls, and `references` and `impact` include them.
- **Agreement is not correctness.** No tool here is ground truth. For precision graded against a compiler, see [Accuracy](#accuracy) and `scripts/bench/impactaccuracy`.

---

## Where it is weak

These come from the same records as the wins above.

- **The Linux kernel is read poorly.** Kernel C is written in macros the grammar cannot see through: 35,894 of 84,603 files have syntax errors, and most references that name something indexed are left unbound. Answers there open with `UNRELIABLE` and the share bound, but the counts are not useful.
- **Resolving Elasticsearch takes 35 minutes**, seven times as long as the kernel. Java has the most candidates per name, and the cause was not investigated.
- **Task context is slow from a new process** and grows with the index: 7.5 s, 14 s and 31 s on the three very large repositories. A running server keeps its catalogue in memory.
- **`low` edges are right two times in three** (judge: human, n=280). That is why they are labelled `low` and never mixed with `exact`.
- **Blast radius against real commits.** Asked to predict the other files a commit changed, `impact` scores an F1 of 0 to 0.156 on five repositories (nest scores 0). That question understates both precision and recall, because files changed together are not all dependents. With one seed file per commit the tool beats a same-directory guess everywhere it scores at all. With every changed file taken as a seed, it is behind that guess on flask, gson and zod. Method and caveats: [performance, impact-analysis accuracy](docs/performance.md#impact-analysis-accuracy).

---

## Reproduce them

```bash
# Accuracy against a compiler index you imported, per tier and language
graphlume accuracy

# Heuristic resolver against compiler facts already in this index
graphlume doctor --resolution-precision

# Graph invariants: dangling edges, orphans, exact edges without compiler evidence
graphlume doctor --verify-index

# Context retrieval quality on hand-written cases
graphlume bench fixtures/bench/self.yml

# Symbol lookup: precision@1, precision@5 and recall@5 on typed names
graphlume bench fixtures/bench/self-lookup.yml

# Schema cost per profile
graphlume tool list --profile compact

# Cold index and incremental update timings on any clone
scripts/bench/cold-index.sh  /path/to/graphlume /path/to/repo
scripts/bench/incremental.sh /path/to/graphlume /path/to/repo path/in/repo/a.py path/in/repo/b.py
```

The methods behind each number, including what each one does not measure, are in [docs/performance.md](docs/performance.md) and [docs/BENCHMARKING.md](docs/BENCHMARKING.md).
