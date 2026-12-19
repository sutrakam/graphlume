# Audit and fix report: `d2f9720c` → `7cd69aa0` (integrate/v1.1.0)

Measured 2026-12-19 on one machine: Apple M4 Pro, 14 cores, 24 GB RAM, macOS
26.5.1. Every figure is **[MEASURED LOCALLY]** unless it is tagged otherwise.
Competitor figures are **not** re-measured; they come from the 2026-12-18 run
in `COMPETITIVE_BENCHMARK_REPORT.md`.

## 1. Scope and method

Five audits were made on `d2f9720c`:

- the language sweep (`LANGUAGE_SWEEP_REPORT.md`);
- backend frameworks (`FRAMEWORK_AUDIT_BACKEND.md`);
- client, data and infrastructure frameworks (`FRAMEWORK_AUDIT_CLIENT_DATA.md`);
- the MCP server end to end (`E2E_VERIFICATION_MCP.md`);
- the CLI end to end (`E2E_VERIFICATION_CLI.md`).

The competitive benchmark had been run the day before at `8ca0b7f7`. Fourteen
fix branches and fourteen direct commits were merged onto `integrate/v1.1.0`
(section 4). This report re-measures the merged head, `7cd69aa0`, with the same
harnesses and compares it against the audit figures. **Nothing was fixed during
the measurement.**

| Area | Harness | Re-run |
|---|---|---|
| Languages | `scripts/bench-competitive/langsweep.py` steps `ts,cc,agree` | all 26 repositories, 25 languages |
| Backend frameworks | the audit's recorded MCP calls, replayed against a fresh index; `guards-agent/gate.sh` for route guards | 21 frameworks × 8 slots, plus FastAPI and gRPC-Go |
| Client / data | the audit's `ask.py`, same questions | 26 items, 131 positive and 26 negative questions |
| MCP E2E | the D-item reproductions of `E2E_VERIFICATION_MCP.md` | D1–D19 (D20–D22 not re-run) |
| CLI E2E | the P-item reproductions of `E2E_VERIFICATION_CLI.md` | 35 items |
| Timing | `bench.py cold`, `incr`, `query` | GraphLume only, 3 runs per cell; `d2f9720c` built and run the same way as the baseline |

Scoring was done by a reader who sees the old answer and the new answer side by
side and the source. A partial that becomes a hit is counted only when the new
answer names the thing the question asks for.

Working files are under `/tmp/graphlume-competitive-bench/final/`:

- `langsweep/`
- `fw-be/`, `fw-fe/`
- `e2e/RESULTS.md`
- `bench/`, `bench-old/`, `bench-arch/`
- `bisect/`
- `migr/`
- `xc/`

**Build note.** The installed Go toolchain is the darwin/amd64 build. A
`go build` without `GOARCH=arm64` therefore produces an x86_64 binary that runs
under Rosetta. The language sweep, the framework gates and the E2E items were run
with such a binary. That affects none of their counts, edges or answers, but
their wall-time and memory figures are not comparable, and none are reported as
speed results. Every timing in section 3.6 is from an arm64 build. The first
timing round, on the x86_64 build, was discarded (it measured cold index 20 to
40 % slower).

## 2. Hard constraints and how each was verified

### 2.1 Pure Go, `CGO_ENABLED=0`, three targets

```
CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -tags "$(scripts/grammar-tags.sh)" ./cmd/graphlume
go run ./scripts/release/checkgrammars <binary>
```

| Target | Build | Size | checkgrammars |
|---|---|---|---|
| darwin/arm64 | ok (11 s) | 111.8 MB | ok, none of caddy, disassembly, jq, nim |
| linux/amd64 | ok (21 s), static ELF | 116.5 MB | ok, none of caddy, disassembly, jq, nim |
| windows/amd64 | ok (21 s), PE32+ | 117.6 MB | ok, none of caddy, disassembly, jq, nim |

`go version -m` on the Linux binary reports `CGO_ENABLED=0`, with
`gotreesitter_no_copyleft` among its tags.

### 2.2 Forward migrations 0050 and 0051: an old index migrated in place

Script: `final/migr/run.sh`, output in `final/migr/run.out`. It uses a gitleaks
copy at `5f6ec56c` and a sandbox `HOME`.

1. A binary built from `d2f9720c` ran `index --full` and `resolve --foreground`.
   The index was at schema v49 with 3,893 exact, 147 high and 23 medium edges,
   and `integrity_check` returned ok.
2. The final binary was pointed at that index without migrating.
   - `status` says `OUTDATED`, `Schema: v49`, and tells the user to run
     `graphlume migrate`.
   - `callers` refuses with the same message. It does not answer from an
     outdated schema.
3. `migrate --check` lists v50 `rare_kinds_index` and v51 `route_guards`.
   `migrate` reports "upgraded index schema to v51 (applied migrations:
   [50 51])".
4. After the migration:
   - schema v51 (51 rows in `schema_migrations`);
   - `idx_symbols_rare_kinds` and `route_guards` exist;
   - `integrity_check` ok;
   - **the 3,893 exact edges are row for row identical** to the old index
     (kind, caller file, FQN and line, callee file, FQN and line, evidence line);
   - `status` READY;
   - `callers Detect` answers with exact (compiler) rows.
5. A no-change `index` by the final binary re-extracts all 228 files, because
   the extractor versions changed. The exact edges are still identical.
6. A final `resolve --foreground` withdrew none of the old exact edges and
   added none: "0 edge(s) raised from heuristic to exact, 0 new".
7. A fresh index built by the final binary has the identical exact-edge set.

### 2.3 Exact edges never downgraded

- **Migration test (2.2).** No exact edge was lost or changed across migrate,
  index and resolve.
- **The schema forbids an exact edge from any other source:**
  `CHECK (confidence <> 'exact' OR source_id = 1)` on `edges`.
- **SCIP import refuses GraphLume's own export** (`43d64093`). Heuristic edges
  can therefore not come back as exact.
- **Language sweep, compiler path.** The exact share of the truth is unchanged
  where it was measured, for example zod at 2,386 exact edges before and after.
- **Caveat.** An exact edge is withdrawn when a later compiler pass proves the
  call goes elsewhere. That is the compiler's ruling, not a downgrade to a
  heuristic tier. Item I2 (section 6) is the one place where the incremental and
  fresh exact sets differ.

## 3. Findings by area, before and after

### 3.1 Languages (`LANGUAGE_SWEEP_REPORT.md` section 10)

All 26 repositories completed `ts`, `cc` and `agree`.

Heuristic edges against compiler call edges (the five repositories with a
compiler path on this machine):

| Repo | Recall | Precision (site) | Caller agreement |
|---|---|---|---|
| zod | 12.1 → 20.4 % | 90.2 → 93.9 % | 96.1 → **100 %** |
| flask | 65.7 → 65.1 % | 98.4 → 99.0 % | 94.5 → **100 %** |
| ripgrep | 86.5 → **82.9 %** | 98.8 → 98.8 % | 99.8 → **100 %** |
| gin | unchanged | unchanged | 100 % |
| express | unchanged | unchanged | 100 % |

Index changes:

- **Error nodes:** AFNetworking 839 → 24, nvm 24 → 5.
- **Symbols:** redis 16,832 → 23,081, fmt 6,740 → 8,028, Humanizer +1,165.
- **Call edges:** zod 7,420 → 16,297, fmt 5,821 → 9,704, nvm 8,490 → 10,956.
- **New inheritance edges:** Swift 39, Dart 256, Elixir 17, Haskell 133,
  OCaml 9, Perl 103, Julia 8.

### 3.2 Backend frameworks (`FRAMEWORK_AUDIT_BACKEND.md`)

168 slots (21 frameworks × 8):

| | hit | partial | miss | wrong | correct-empty | invented | n/a |
|---|---|---|---|---|---|---|---|
| Before (published) | 49 | 78 | 16 | 3 | 20 | 1 | 1 |
| After | **116** | 30 | **0** | **0** | 21 | **0** | 1 |

Hits per framework, before → after:

| Framework | Hits | Framework | Hits | Framework | Hits |
|---|---|---|---|---|---|
| rails | 1 → 6 | koa | 1 → 6 | echo | 3 → 5 |
| sinatra | 0 → 3 | fastify | 0 → 4 | chi | 6 → 6 |
| django | 1 → 5 | spring | 4 → 6 | axum | 4 → 6 |
| flask | 1 → 5 | ktor | 2 → 6 | actix | 3 → 6 |
| express | 1 → 6 | aspnet | 1 → 6 | laravel | 1 → 6 |
| nestjs | 4 → 5 | minimalapi | 1 → 5 | symfony | 2 → 6 |
| nextjs | 4 → 6 | gin | 6 → 6 | phoenix | 3 → 6 |

- **Extra questions.** FastAPI h1 went partial → hit. gRPC-Go r1 and r3 went
  partial → hit (r3 is a judgment call).
- **Route-guard gate** (`gate.sh`, column b): 1/21 hit → **21/21** hit.
- **Score source.** laravel a1 and symfony a1 count as partial before, as the
  published table has them; `audit.json` recorded them as hit.

### 3.3 Client, data and infrastructure (`FRAMEWORK_AUDIT_CLIENT_DATA.md`)

| Questions | Before H / P / M / W | After H / P / M / W |
|---|---|---|
| 131 positives, graph tools only | 49 / 27 / 46 / 9 | **96 / 15 / 19 / 1** |
| 131 positives, any tool | 79 / 21 / 27 / 4 | **110 / 9 / 11 / 1** |
| 26 negatives (correct-empty / invented) | 26 / 0 | 26 / 0 |
| X (cross-layer), graph | 22 / 22 / 25 / 7 | 59 / 8 / 8 / 1 |
| U (usage), graph | 22 / 2 / 18 / 2 | 31 / 3 / 10 / 0 |
| D (data), graph | 5 / 3 / 3 / 0 | 6 / 4 / 1 / 0 |

Examples of graph hits per item, before → after: angular 0 → 5, prisma 2 → 5,
grpc 0 → 2, trpc 0 → 1.

### 3.4 MCP server end to end (`E2E_VERIFICATION_MCP.md`)

**Fixed (13):** D1, D2, D3, D4, D5, D6, D8, D9, D10, D12, D14, D17, D18.

- D6, `patch` on two files: 0.75–0.86 s; the tests answer in 0.80–0.84 s.
  These were measured under the x86_64 build, so they are upper bounds.

**Partial (3):**

- **D11:** a `context` answer is about 1,818 tokens for `max_tokens` 1,000,
  and gives no cursor.
- **D13:** the default kinds still call a reference route "proven".
- **D19:** U+FFFD appears in `compile_error` rows and in the handoff.

**Open, owner decision (3):** D7, D15, D16.

**Not re-run:** D20–D22. They were spot checks whose behaviour did not change.

### 3.5 CLI end to end (`E2E_VERIFICATION_CLI.md`)

**32 of 35 fixed.** These include:

- N1: 90/90 trials pass.
- I1: not reproduced; the edge is now REFERENCES exact.
- W1, H1, S1 and S2.
- Every CFG item.
- IN-D1, IN-D2 and IN-D4 to IN-D8.
- M1, M2, M4, M9 and M10.
- C1, C3 and C5.

**Partial (2):**

- **IN-D3:** a 10 MB Go file still peaks at 1,143 MB RSS and ignores
  `--memory-limit`. The figure was measured under the x86_64 build.
- **C2:** see the new defects below.

**Open (1):** I2. The incremental index holds 3,352 exact edges, a fresh index
3,279.

**New defects found by the re-run:**

- **C2:** `clean --agents` deletes a pre-existing **empty**
  `~/.gemini/settings.json`. The user created the file; GraphLume did not.
- **CFG-4:** `audit verify` reports ok on a truncated log once
  `audit.jsonl.head` is also removed.

### 3.6 Timing and memory (`COMPETITIVE_BENCHMARK_REPORT.md`, re-measured section)

Medians of 3 runs with an arm64 build, at load 6 to 8. All 90 runs finished OK.
The before column is `d2f9720c`, built and run the same way.

| Cell | `d2f9720c` | `7cd69aa0` | 2026-12-18 (`8ca0b7f7`) |
|---|---|---|---|
| Cold `index`, prometheus | 20.8 s / 977 MB | 21.3 s / 866 MB | 24.9 s / 916 MB |
| Cold `index` + `resolve`, prometheus | 39.2 s | 39.0 s | 225.5 s |
| Cold `index` + `resolve`, trpc | 23.1 s | 23.8 s | 211.7 s |
| 500-file update, prometheus / trpc | 16.77 / 7.68 s | 14.82 / 6.77 s | TIMEOUT / TIMEOUT |
| No-change update, prometheus / trpc | 0.32 / 0.29 s | **0.42 / 0.39 s** | 0.36 / 0.32 s |
| One-file Go body edit, prometheus | 12.65 s | 11.80 s | 11.74 s |
| Query p50 / p95, five repos | 5.7–15.1 / 8–21 ms | 5.4–15.3 / 8–20 ms | 25.8–46.1 / 68–532 ms |
| `callers` p50 | 6.6–15.1 ms | 6.3–15.2 ms | 33–530 ms |
| First call after `initialize` | 147–216 ms | **234–307 ms** | 148–199 ms |
| Index size, prometheus | 79.4 MB | 79.6 MB | 79.4 MB |

### 3.7 Go call edges against `go/types` (`index` + `resolve`, `score.py`)

Each repository was indexed and resolved fresh with the final arm64 binary, using
the module cache the oracle was built from.

| Repo | Precision | Recall | F1 | Before (2026-12-18, section 5) |
|---|---|---|---|---|
| gitleaks | **0.9935** | 1.000 | **0.9968** | P 0.994 |
| prometheus | **0.9952** | 0.9997 | **0.9974** | P 0.974 |

With the cold suite's empty sandbox module cache (105 prometheus packages with
stubbed imports), prometheus scores P 0.9892, F1 0.9945.

## 4. Merged branches and what each fixed

Every branch below was merged onto `integrate/v1.1.0` after `d2f9720c`.

### Storage

- **`worktree-agent-a1efd5b661dbf7415`** (`35ea3087`)
  - Indexing a parent folder no longer removes the index of a project below it.
  - A schema-upgrading command takes the lock and keeps a backup.
  - Planner statistics are written on the writer connection.
  - Snapshot reads no longer stall writes, and the WAL is truncated after a
    checkpoint.
  - Publishing a rebuild no longer holds the write lock while the old revision
    is deleted.
  - A pass that changes nothing no longer bumps the mutation sequence.

### Accuracy and runtime

- **`worktree-agent-abd53380ee35a5952`** (`fd1f4573`)
  - The symbol table reloads only the changed files.
  - The pre-tool hook no longer opens hooks.db.
  - The enrich import waits 30 minutes for the index lock.
  - No policy rule fails on a low edge.
  - `trace`/`path` show the strongest route and say when a weaker, shorter one
    exists.

### Token and hook follow-ups

- **`audit/tok-hook-followups`** (`45fb4ea3`, then `e7349e98`)
  - Counts are read in one index pass.
  - `explore` names the tool that pages a cut list.
  - The Java JDK fetch container cannot see the repository.
  - A pre-index MCP call reaches the audit log.
  - The resident hook spools its decision.

### Caller attribution

- **`worktree-agent-a2bdb319bca73d9c5`** (`a8c3f01f`)
  - A call edge starts from the innermost enclosing definition on both the
    heuristic and the compiler path. This is caller agreement 100 %.

### Callee binding

- **`fix/callee-binding`** (`6182ba5d`, 21 commits)
  - Rare-kind reads use an index. Migration 0050 adds it.
  - Ruby core-class locals.
  - Julia `Base` method extension.
  - Zig typed locals.
  - Java, Kotlin and Scala are listed as proved only by the repository's build.
  - Overloads, external receivers, TS namespace imports, test globals and
    `super()`.

### Extraction

- **`worktree-agent-a57bb88fe0bac4cb4`** (`ce31eb22`, then `306050b2`)
  - Objective-C methods are named by their whole selector.
  - Decorators are calls, annotations are type references, and method
    references are references.
  - A panic during extraction fails only its file.
  - Lua module functions in blocks, Zig local types, Dart mixins.
  - Inheritance for several languages.
  - Elixir default-argument arities.

### Configuration answers

- **`fix/fw-answers-config`** (`672775d4`)
  - Config reads in Ruby, PHP, Elixir, C#, Rust, Kotlin and Prisma, through
    wrappers, pydantic and zod.
  - Terraform and Helm references.
  - A key declared in many files is one key.
  - `context` on an absent route opens UNKNOWN.

### Dynamic routes

- **`fix/fw-routes-dynamic`** (`4f3f4c4d`)
  - Routes are read from the syntax tree for Rails, Sinatra, Laravel, Symfony,
    Django, Flask and FastAPI.
  - DRF viewsets and class-based views.
  - Laravel `api.php` confidence.
  - A handler binds no surer than its route.

### Static routes

- **`fix/fw-routes-static`** (`4f6cc7e4`)
  - Route mounts and imported handlers.
  - ASP.NET conventions.
  - gRPC implementations in Java, Python, C# and Node.
  - Rust module-path handlers.
  - Apollo cache policies are no longer counted as resolvers.

### Route guards

- **`fix/fw-guards`** (`3b3bfc09`)
  - Records what runs before each route, in order. Migration 0051,
    `route_guards`.
  - A Go route no longer inherits every router's `Use`.
  - Middleware handlers in other files are linked.

### ORM, DI and tables

- **`fix/fw-orm-di-t`** (`2dab452c`, 61 commits)
  - PHP namespaces and Elixir aliases for models.
  - Rails models only under `app/models`.
  - EF Core contexts.
  - Phoenix Repo calls.
  - Unbound model rows.
  - DI, dbt and events.

### Client and mobile

- **`fix/fw-client-mobile`** (`152dfae8`)
  - Android manifest classes.
  - GraphQL resolver maps and RTK Query.
  - Template-to-component calls in Angular and Vue.
  - The deploy chain from compose service to Dockerfile stage to entry file
    to CI.
  - TS type positions and Dart inheritance are references.

### MCP end to end

- **`fix/mcp-e2e`** (`63dc9015`)
  - Redaction in outline, skeleton and search.
  - `patch` runs its two type checks side by side in one session.
  - Clamped `max_tokens` is said.
  - UNRELIABLE is shown while the index file is deleted.
  - `trace` hop kinds.
  - The `callers` note leaves out compiler-proven calls.

### CLI end to end

- **`fix/cli-e2e`** (`83b95617`, 39 commits)
  - git runs with hooks disabled.
  - Redaction in headings and outline.
  - `audit verify` detects a removed tail.
  - `index` leaves `.graphlume.yml` alone.
  - Gates refuse an older index.
  - The walk honours git's exclude files.
  - `--json` is honoured or refused, never ignored.
  - Stray arguments are refused.
  - `clean` removes an emptied config.
  - Chunked FTS rows.
  - Bare repositories are refused.

### Direct commits after the merges

| Commit | Change |
|---|---|
| `5933499b` | route text readers answer a long file once |
| `81d9f77c` | Dart supertypes read once |
| `99982c59` | Swift calls reach the Objective-C selector |
| `b1bf7f11` | gofmt |
| `b8123e9a` | goldens |
| `5c9e293a` | archtest allowance |
| `b3289bde` | SvelteKit test |
| `20873838` | shipped-text check |
| `48090fb1` | function-literal route handlers keep their calls on both paths |
| `0518f2c0` | Go oracle scores a literal under its enclosing function |
| `541090b2` | scip-java language row test |
| `1f910ccf` | the WAL backstop resets the log while the guard backs off |
| `a4414f2a` | Julia `AddsMethod` summary hash test |
| `7cd69aa0` | router fixtures for vue-router, angular-router, react-router and react-navigation |

Audit reports committed on the branch: `615be078`, `ca41db50`, `4bb09c82`,
`41cdf148`, `9418f588`.

## 5. Test suite and race detector

These figures come from the coordinator's runs on `integrate/v1.1.0` before this
measurement. They were not repeated here.

- **`go test ./...`:** 193 packages ok, plus 4 that failed on the first run and
  were fixed (`541090b2`, `1f910ccf`, `a4414f2a`, `7cd69aa0`).
- **`go test -race ./...`:** **0 data races.** Four tests failed only under the
  load of the full race run, and each passes alone:
  - `TestAFunctionPassedAsAValueIsNotReportedAsHavingNoCallers`
  - `TestCallersLexicalKnownEdgesAcrossFiles`
  - `TestPendingServerFirstCallDoesNotWaitOutRootsRetries`
  - `TestStatusStillCountsAnEditedFile`

## 6. Regressions found by this re-measurement

| Area | Regression | Evidence |
|---|---|---|
| Timing | No-change update +0.10 s: 0.32 → 0.42 s (prometheus), 0.29 → 0.39 s (trpc) | Bisected on gitleaks, 3 runs per build, to `aa097ea7` "fs: the walk honours .git/info/exclude and core.excludesFile": `eb39d6a6` 0.42 s, `aa097ea7` 0.56 s. `final/bisect/` |
| Timing | First MCP tool call after `initialize` +~90 ms (234–307 ms, was 147–216 ms) | `final/bench/results/query-run{1,2,3}.json` against `final/bench-old/results/query-run1.json`. Not bisected |
| Languages | ripgrep recall 86.5 → 82.9 %: 20 fewer of the compiler's edges in the heuristic index (6,789 → 6,769), against a larger truth (7,849 → 8,163) | `LANGUAGE_SWEEP_REPORT.md` 10.2, `final/langsweep/compare.json` |
| Languages | Fewer call edges: express −59, luarocks −40, zls −92, ripgrep −23 | section 10.1 |
| Backend | gin a1 hit → partial: an inline function-literal handler says "no handler recorded" | `final/fw-be/rescore/gin.json` |
| Backend | gin lists `AuthMiddleware` as a guard of `GET /api/ping`, which is on `r`, not the `v1` group | `final/fw-be/gate/gin.b.txt` |
| Backend | ktor `explore(configureRouting)` 4 callees → 0; minimalapi `MapTodos` lost `AsTodoItem` (calls inside inline lambdas) | `final/fw-be/rescore/{ktor,minimalapi}.json` |
| Backend | aspnet `references(Add.Command)` shows a Followers publisher; grpc-go r3 lists another example's interceptor second; chi f cites the flag declaration as the read | `final/fw-be/rescore/` |
| Client | vue V4 partial → miss: `callers updateUser` now 0, "INCOMPLETE — 4 of the 4 references…" | `final/fw-fe/rescore/scores.json` |
| Client | kafka X5 miss → wrong: topic `orders` reports 0 producers and 3 consumers; the source has one producer and two consumers | same |
| Client | celery Z5 carries a false "not declared anywhere" note | same |
| CLI | C2 and CFG-4 (section 3.5) | `final/e2e/RESULTS.md` |

What was suspected and is **not** a regression: cold index, `index` + `resolve`
and incremental A, B and C on prometheus agree with `d2f9720c` within the
spread or are faster. The large slowdowns of the first timing round were the
x86_64 build (section 1).

## 7. Open items and owner decisions

- **I2: exact edges after an incremental update cannot be re-checked.** The
  incremental index holds 3,352 exact edges, a fresh index 3,279. Decide whether
  incremental keeps the compiler's earlier rulings or re-proves them.
- **D7 / D16: freshness with uncommitted edits.** Answers over files edited
  but not committed. Decide what "fresh" means against the working tree.
- **D15: single-project root confinement.** Whether a single-project server
  answers for paths outside its root.
- **Translation keys:** one symbol per key; many keys can swamp the symbol
  table. Keep it or fold them.
- **Method or function kind.** Languages disagree on whether a receiver-less
  method is a method or a function. Pick one rule.
- **Prometheus memory:** 866 MB cold peak RSS and 895 MB for the 500-file
  update. The levers are the Go GC target and the SQLite page cache and mmap
  size. Both trade speed for memory.

## 8. Remaining gaps listed by the agents

- **Client/data questions still missed:** R5, T5, P2, P4, P5, O5, Q2, Q3, C2,
  W1, W3, W5, J4, B3, Z4, H3, H4, X4.
- **Backend:** 30 partials remain. The most common is a `c` slot (who calls a
  handler) that lists the route but not every caller. Calls inside inline
  lambdas and function literals are thin on ktor, minimalapi and gin.
- **MCP:** D11 token budget and cursor, D13 "proven" wording, D19 U+FFFD.
- **CLI:** IN-D3 (memory on a very large file ignores `--memory-limit`), C2,
  CFG-4.
- **Languages:** Java, Kotlin, C, C++, C#, Swift, Scala, Objective-C, Zig and
  all of group 3 still have no compiler call edges without build consent.
  AFNetworking resolved calls 30.2 → 28.8 %, because of whole-selector naming.
- **Competitive gaps:**
  - Cold index is still 2 to 4× behind cbm (gap 3).
  - A Go one-file edit is 11.8 s (gap 4).
  - Answer size is 3× cbm (gap 6).
  - The default `tools/list` is still behind cbm (gap 7).
