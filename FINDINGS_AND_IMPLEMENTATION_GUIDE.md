# GraphLume: audit findings and implementation guide

Written 2026-12-19. Work branch: `audit/e2e-perf-accuracy-fixes` (tip `d2f9720c`
at the time of writing, 27 commits above `0f5babe8`). Core branch is `dev`.
Nothing is pushed.

**Final state (2026-12-20):** every branch below is merged into `dev`, now
`04904ef2`. That is a fast-forward of `integrate/v1.1.0`, and nothing is pushed.
Sections 8–10 are updated to that state. The final figures are in
`AUDIT_AND_FIX_REPORT.md` sections 5–10.

This file is for anyone (person or model) picking the work up. It says what was
measured, what is fixed, what is open, where the evidence is, and how to
implement each open item. Every number is measured locally unless marked
otherwise. Timings were taken on a loaded machine (load average 12–28) and are
noisy; counts and accuracy figures are not affected.

## 1. Rules that bind every change

- Pure Go. `CGO_ENABLED=0` builds for darwin/arm64, linux/amd64, windows/amd64.
- Existing SQLite indexes keep working: forward migrations only, no forced rebuild.
- A heuristic edge is never `exact`. A compiler-proven `exact` edge is never
  dropped or downgraded silently.
- Reproduce first (failing fixture test or the real binary). One commit per
  defect, with a permanent regression test. Never weaken a test to pass.
- Commit author `Satyendra Singh <hi@satyendra.dev>`, no AI attribution.
  Never push, tag or release without being asked.
- Release builds use the grammar tags: `-tags "$(scripts/grammar-tags.sh)"`.
- After changing SQL in `internal/registry`, `internal/mcp` or `internal/graph`:
  `bash scripts/indexaudit-capture.sh`, then
  `GRAPHLUME_UPDATE_GOLDEN=1 go test ./internal/store -run TestIndexedBySites` if needed.
- After changing what a language extracts: bump `internal/extractver`, then
  `GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/`.
- After doc changes: `bash scripts/gen-llms-full.sh`; keep `docs/CLI.md` and
  `docs/reference/cli.md` in sync.
- `internal/cli` and `internal/pipeline` tests need `-timeout 45m` (15+ min each).
- Full agent rule sheet: `/private/tmp/claude-502/s/881988117201/scratchpad/agent-rules.md`.

## 2. Where the evidence lives

| What | Path |
|---|---|
| Competitive benchmark report | `COMPETITIVE_BENCHMARK_REPORT.md` |
| Benchmark runner, oracles (Go, TypeScript, Python) | `scripts/bench-competitive/` |
| Benchmark data | `/tmp/graphlume-competitive-bench/` (`results/`, `repos/`, `bin/`) |
| Language sweep, group 1 report + script | branch `worktree-agent-a4b7e716d561c2343`: `LANGUAGE_SWEEP_REPORT.md`, `scripts/bench-competitive/langsweep.py` |
| Language sweep, groups 2 and 3 | `/tmp/graphlume-competitive-bench/langsweep/notes-g2.md`, `notes-g3.md`, `results-g1..3/` |
| Backend framework audit | branch `worktree-agent-ae9d27016389beda9`: `FRAMEWORK_AUDIT_BACKEND.md`; data `/tmp/graphlume-competitive-bench/frameworks-be/` |
| Client, data, infra framework audit | branch `worktree-agent-a7da1cf22bee45804`: `FRAMEWORK_AUDIT_CLIENT_DATA.md`; data `/tmp/graphlume-competitive-bench/frameworks-fe/` |
| End-to-end audits (in progress) | branches `worktree-agent-ab08890a1cdd18a48` (`E2E_VERIFICATION_CLI.md`), `worktree-agent-a3603dbbf70d6f450` (`E2E_VERIFICATION_MCP.md`) |
| Original audit digest (40+ findings, file:line) | `/private/tmp/claude-502/s/881988117201/scratchpad/audit-findings-digest.md` |
| Fix plan | `internal-notes/superpowers/plans/2026-12-18-gtm-blockers-and-gaps.md` |

The framework audit reports each have a DESIGN section per gap (what to read
from the syntax tree, how to bind, confidence, fixture, size). Read them before
implementing sections 6 and 7 below.

## 3. Done and merged on the work branch

Verified after merge: `go build`, `go vet`, three cross-compiles with the grammar
check, targeted tests per area. A full `go test ./...` on the final merged tree
has NOT been run yet (see section 9).

| Area | What is now true |
|---|---|
| Licence | No tagged build carries the caddy, disassembly, jq or nim grammar; `version` flags an untagged build; release check refuses one |
| Trust | An in-repo `index.scip` is reported, never imported unverified |
| Indexers | Java in a container needs build consent, never writes the checkout, no network by default; Node indexer package is fetched in a container without the repository, index run has no network |
| Security | Text is redacted before it is cut to a length limit |
| Watch | A bulk rebuild runs resolve, so `exact` edges survive |
| Incremental | A multi-file update is resolved and type-checked once, then published once |
| Go edit | SQL writes per one-file edit 254,848 → 16,473; tool calls wait at most 2.5 s, then answer from the last snapshot with a caveat |
| Resolver | A name cut at the 1,000-candidate cap binds nothing from the cut list; same-line definitions give the same caller in every index |
| Cold index | Second parse and batch writes run beside the file loop: prometheus 19–21.5 s → 14.5–15.7 s, identical edges |
| Hooks | Write interlock matches a file by any path and denies once; session survives the no-index → index swap; `gain` counts real savings; one profile decision for init, setup, install |
| MCP | compact/minimal answer in text only; default tool list 5,648 → 3,992 tokens; callers page of 25 grouped by file; no git process per call (symbol p50 30 → 8 ms on fastapi); endpoint report memoised per index state; per-call snapshot on a read-only store |
| FastAPI | `Depends` links at parameter, route, router, app and `include_router` level: cross-layer 8/10 → 10/10 |
| Benchmark | TypeScript and Python compiler oracles added |

Go accuracy against the go/types oracle is unchanged after all merges: gitleaks
P 0.994 / F1 0.997 and prometheus P 0.974 / F1 0.987 after resolve; edge counts
identical (1,982 / 2,292 / 41,423 / 53,965).

## 4. Targets not reached

| Item | Target | Now | What it needs |
|---|---|---|---|
| Go single-file edit (prometheus) | under 3 s | about 10 s | Keep package type information across processes, or make engine v2 the default; time is the 787-file type check (5.4 s) and re-resolve (3.6 s) |
| Cold index (prometheus) | under 12 s | 14.5–15.7 s | Single SQLite writer during parse (4.3 s CPU in `RegistrySink.writeFileRows`); binding rules still serial (`infer.Resolver` and `CandidateCache` hold cross-file state) |
| Peak memory | near competitors | 870–960 MB on prometheus, 1.5–7.8× cbm everywhere | Go heap peak is only ~207 MB; the rest is outside the Go heap and its holder is not identified. Start with `vmmap`/SQLite cache and mmap settings |
| 50-question answer text | about 80 KB | 113 KB | Remaining text is excerpts, candidate rows and trust notes |

## 5. Language sweep: findings (25 languages, 26 public repositories)

Method: cold tree-sitter index; `resolve --foreground` without build consent;
agreement of heuristic call edges with compiler-proven ones where a compiler
ran; 25 random call edges and 10 definitions per repository checked by hand
(seed 20261218); codebase-memory-mcp (cbm) on the same repositories.

### 5.1 Hand check, 25 call edges per repository

| Correct | Languages |
|---|---|
| 25 | Go, Rust, C, PHP, Bash, Haskell, R, Perl |
| 24 | Python, JavaScript, Kotlin, Swift, Objective-C, Lua, OCaml |
| 23 | Ruby |
| 22 | TypeScript, Dart, Elixir |
| 21 | Java, C++, C#, Scala, Zig |
| 19 | Julia |

cbm on the same check: Rust 12, C++ 13, Ruby 14, Dart 13, PHP 20, C# 23.

### 5.2 Compiler path coverage on a machine without builds

- Runs: Go (built in), TypeScript, Python, Rust.
- Blocked (build consent or missing tool): Java, Kotlin, Scala, C, C++, C#, Objective-C, Ruby.
- No indexer exists: Swift, Dart, PHP, Elixir, Lua, Bash, Zig, Haskell, OCaml, R, Perl, Julia.

Heuristic vs compiler (precision / recall): Go 99.9 / 85.5 (gin), Rust 99.5 / 86.0
(ripgrep), Python 98.4 / 65.7 (flask), TypeScript 90.2 / 12.1 (zod).

### 5.3 Defect patterns and how to fix them

Each has an owner branch (section 8). File:line examples are in the sweep notes.

**P0. Wrong callers on `exact` edges.** flask: 175 of 905 exact call edges have
the evidence line outside the caller's range (163 decorator lines given to the
decorated function, 12 given to a different same-named nested function). Same
class in zod (class as caller instead of the method) and ripgrep (3 edges).
Three correct heuristic edges were withdrawn as "compiler-contradicted".
- Invariant to implement: the caller of a call edge is the innermost callable
  symbol whose range contains the evidence position; file scope when none does;
  decorators belong to the enclosing scope; same-named nested functions are told
  apart by position; a route symbol is never a caller.
- Where: `internal/resolve/scipimport` (compiler import) and
  `internal/resolve/infer/resolver.go` (`enclosingAt`, `callerAt`). Both must
  choose the caller by position the same way.
- Test: over all fixtures, zero call edges whose evidence line is outside the
  caller's range; a correct heuristic edge is not withdrawn because the compiler
  named a different caller for the same site.

**Overloads and arity ignored** (C#, Java, Kotlin, Scala, Swift, C++, Elixir,
Julia). Pick among same-named candidates by argument count (defaults, variadics,
extension receivers, Elixir pipe adds one), labels/named arguments, obvious
literal/cast/lambda types. Never bind a call to the function it sits in when
another overload matches better. If nothing singles one out, record the set as
ambiguous. Elixir needs name/arity stored at extraction.

**External receivers bound to repository methods** (Zig, Julia, Ruby). When the
receiver's declared or initialised type is visible and is not a repository type,
do not bind by name alone. Run-time-dispatch evidence is at most `medium`
(Ruby grades 369 such edges `high`).

**"Same file" graded high with several definitions** (Dart: 331 edges). `high`
only when exactly one definition is visible from the call's scope.

**Another file's local taken as callee** (TypeScript tests, Lua). A non-exported
local of another file is never a callee. A bare call with no import or local
definition (mocha `before(`) binds to nothing.

**TypeScript self-referencing package import not followed**
(`import * as z from "zod/v4"`): resolve via package.json `name` + `exports` /
`main` / tsconfig `paths`, and follow `export * from` chains. This is most of
the 12% recall.

**Missing inheritance/conformance edges:** Swift (all), Dart (all), Objective-C
protocols, Elixir (`@behaviour`, `defimpl`, `use`), Julia (`<:`), Perl
(`use parent`, `use Mojo::Base`), Haskell instances.

**Missing or wrong symbol kinds:** Rust enum variants and `mod x;`; methods
stored as `function` in Rust, Python, Kotlin; C object-like `#define` and
globals; C++ macros and some template classes (`fmt` `core.h:553`); C# const
fields and enum members; Scala `object` as `variable`; Swift names with
backticks; OCaml `method!`; Lua table-field functions; Perl `has`; Objective-C
selectors cut to the first keyword.

**Files with parse errors lose definitions:** C++ (44% of fmt files partial),
C (20%), Objective-C (bogus `function if` symbols), Bash (`nvm()` itself
missing). Recover definitions around error nodes; never emit a symbol named
after a keyword.

**Bash `\. file` / `source` not recorded as an import**, so tests are not linked
to the script they source.

**Indexer planning says untrue things:** sbt reported as needing gradle; a
Makefile C tree not planned; scip-python "ready" for a directory with no Python;
a JavaScript project planned as typescript with 64 of 6,781 symbols matched and
status OK; Kotlin listed `typed` with no indexer; a 39 s C# resolve that proves
nothing. Make plan and status truthful; skip work that cannot produce edges.

**Speed:** C# cold index is slow (Humanizer 31 s, ~5k lines/s, 1,146 MB) and
Dart is the one language where cbm is faster (22–46 s vs 9 s). Profile first.

## 6. Backend framework audit: findings (21 frameworks)

168 question slots: 49 hit, 20 correct-empty, 78 partial, 16 miss, 3 wrong,
1 invented, 1 n/a. Best: Gin, chi (7/8). Worst: Sinatra, Fastify, Laravel (1/8).
The compiler path closed no route, prefix, middleware, table or config gap.

Gaps, ranked (design per gap is in `FRAMEWORK_AUDIT_BACKEND.md`):

1. **Answers do not state what the index knows.** `context` lists neighbouring
   routes under a strong verdict when the asked route does not exist; `tables`
   and `config` print counts, not reader sites (`internal/mcp/discovery.go:321-325`,
   `:533-536`); `internal/registry/configdeps.go:286,360` selects `MAX(path)` and
   `MAX(line)` independently and `:268-316` keeps one declaration per key (false
   "never read"). The default `minimal` profile has no `endpoints`, `tables` or
   `config` tool; make these answerable through `context`/`search`/`definition`
   without growing the tool list (pinned under 16,000 bytes).
2. **Route readers match one line by regex.** Read the call expression from the
   syntax tree. Per framework: Rails routes DSL interpreter (`resources` options,
   `scope`, `namespace`, `member`/`collection`, `mount`, `devise_for`); Laravel
   `Route::resource` with options array (removes the invented route); Django
   `url()`, `as_view()`, DRF viewsets across files; Flask multi-line decorators
   and `methods=` forms; Actix builder tree; Axum multi-line `.route`; ASP.NET
   minimal `Map`; Koa `del`; Fastify import gate; Spring modifier order; chi
   `r.With(..).Get(`. Files: `internal/analyze/api/routes*.go`.
3. **Middleware, guards and filters are not linked to routes** (1 hit of 21).
   One `Route.Guards` model with scope (route, controller, group, global) and an
   endpoint → guard edge, written even for inline handlers
   (`internal/pipeline/sink.go:512-551`). Per-framework sources are listed in
   the report. **No owner yet**; do it after item 2 lands.
4. **Config reads exist for four languages only.** Add patterns in
   `internal/analyze/config/config.go:519-535` and extensions at `:613-616`.
5. **App-level prefixes and mounts are not composed.** Binder modelled on
   `internal/pipeline/routemounts.go`; keep the unprefixed alias.
6. **ORM readers are gated per file.** Split into a repo-wide entity → table
   registry and a use-site scan bound through imports.
7. **Inline handlers have no symbol.** Emit a synthetic handler symbol for the
   function literal of a route call.
8. **Dependency injection outside Spring** (`internal/analyze/di` is Java-only).
9. **Handlers bound by bare name** (`internal/registry/handlers.go:95-135`).
10. **Mediator and job dispatch** is not a call edge.

## 7. Client, data and infrastructure audit: findings (26 items)

131 positive questions on graph tools: 49 hit, 27 partial, 46 miss, 9 confidently
wrong. Negatives 26/26 correct. Compiler pass turned 6 of 82 misses into hits.

Wrong answers to fix first:
- `endpoints` reports requests the app sends (`api.get('/x')` on an axios
  instance) as routes it serves: 34 false endpoints. Cause
  `internal/analyze/api/routes.go:1270`, client list at `:1284`. Classify the
  receiver by its initialiser and argument shape; emit nothing when unknown.
- A declared table reported as "most likely owned by another service"
  (SQLModel `table=True`, Android Room): `internal/analyze/db/orm_sqlalchemy.go:72-94`.
- `req.user = …` read as a write to table `user`; Django `ModelSerializer`
  classes and dbt CTE names listed as tables.
- `config` "never read" for keys with bound readers; Terraform variables with
  `var.x` uses reported as unread (`internal/analyze/infra/terraform.go:32,117`).

Ranked gaps (design in `FRAMEWORK_AUDIT_CLIENT_DATA.md` section 6): table access
sites and cross-file ORM; client-side routes (vue-router, Angular Router, React
Router, React Navigation, SvelteKit, Next.js app router); references that are
not calls in TS/JS (`internal/parse/lang_javascript.go:150-173`); config readers
and declarations; mobile bindings (AndroidManifest, Hilt, Bloc, SwiftUI);
template ↔ component (Vue, Angular, Svelte); deploy chain (Compose → Dockerfile
→ entry file; `internal/registry/infra.go:337`); dbt lineage; gRPC with
duplicated protos (`internal/registry/clientcalls.go:473-531`); topics through
constants (`internal/analyze/events/events.go:124-139`); GraphQL fields and SDL
in `gql` strings.

Unparsed or shallow file types: AndroidManifest and layout XML, `.gradle`,
`.kts`, `.plist`, `.ejs`, `.hbs`, Angular component HTML, Vue templates, Helm
templates, dbt Jinja SQL, Terraform expressions.

## 7a. MCP server end-to-end verification: findings

Report: branch `worktree-agent-a3603dbbf70d6f450`, `E2E_VERIFICATION_MCP.md`
(commit `75b7766d`). Data and drivers: `/tmp/graphlume-competitive-bench/e2e-mcp/`
(`results/*.jsonl`, one line per case). 22,318 cases, 1,924 failed, 22 distinct
defects. Latencies were taken at load 20–30 and are upper bounds.
**No fix branch owns these yet.**

| Id | Sev | Defect | Suspected cause |
|---|---|---|---|
| D1 | P0 | `patch` and `preview_edit` report "BREAKING CHANGE: 2 broken caller(s)" for a comment-only edit | `internal/capability/dryrun/patch.go:113-131` keys `newSignatures` and `newSymsByName` by bare name, so `Sq.Area`, `Circ.Area`, `Shape.Area` are compared with each other. Key by qualified name (receiver/container + name) |
| D2 | P1 | One valid JSON frame ends the server (exit 3, no response): a batch array, an `id` that is an object/array/bool, `"jsonrpc":"1.0"` or no `jsonrpc` member | `internal/cli/stdioframing.go:354-357` admits any valid JSON; `internal/cli/serve.go:506` turns the SDK read error into the exit. Answer with a JSON-RPC error (-32600) and keep serving |
| D3 | P1 | An unknown `root` returns a non-error `UNKNOWN` result with no `structuredContent` on `standard`/`full` (all tools), breaking the output schema | `internal/mcp/root.go:134-139`. Return `isError` or schema-valid structured content |
| D4 | P1 | `tests` omits Go tests named `Test_xxx` (counted as helpers; suggested `go test` skips the package) | `internal/capability/testfiles.go:139-151` (`IsTestName`/`startsWord` requires an uppercase letter after `Test`). Follow the `go test` rule: the rune after `Test` is not a lowercase letter |
| D5 | P1 | A not-found answer has no first-line marker while the index is known to be behind (a renamed symbol reads as "No symbol named …") | `internal/mcp/server.go:1105-1116`, `1637-1649`. Lead with the stale marker on empty results too |
| D6 | P1 | Calls over 10 s: `tests` on hub symbols (11–23 s), `licenses` on prometheus (13 s), `patch` (2.5–29.5 s), `preview_edit` | Profile on a quiet machine first |

P2 (D7–D20, reproductions in the report): `freshness: current` for about 1 s
after an edit and under `--check-edits=false`; a deleted `index.db` still served
as ready; in-flight calls not cancelled on stdin EOF or SIGTERM; request ids
`1.5` and 2^70 rewritten, `null` and duplicate in-flight ids dropped; `context`
and `changes` exceed their token budget and cut without a cursor; a `callers`
note says "bound on member NAME alone" on compiler-exact rows; `trace` says
"proven … Safe to act on" over an exact `REFERENCES` edge when the `CALLS` edge
is only medium or high; `'admin:Sup3rS3cretPassw0rd@x'` without a URL scheme is
not masked; `root` reaches any registered repository from a single-project
stdio server; `dependency package=net/http` returns `error_code: internal`;
`rundiff` errors print the absolute index path; U+FFFD replaces newlines in
`patch`, `preview_edit`, `handoff`; several tools over 1 s p50 on prometheus,
with server RSS growing 160 → 406 MB over the run.

What held: `callers`/`callees` equal the index row for row (136 cases); 217
negative-name cases invented nothing; 20,485 fuzz cases gave no crash, stack
trace or outside-repo disclosure; the SQL tool is read-only and bounded; 300
interleaved multi-root calls never mixed repositories.

Not covered: `graphlume_edit` and `rename apply=true` (they write), server modes
`--estate`, `--shared`, `--watch`, `--tool-profile`, `--read-only`, `--at`,
`--workspace`, the streamable HTTP MCP transport, a partially built index.

## 7b. CLI end-to-end verification: findings

Report: branch `worktree-agent-ab08890a1cdd18a48`, `E2E_VERIFICATION_CLI.md`
(commit `19bb05ed`; every defect has reproduction, expected vs got, suspected
file:line). Data and drivers: `/tmp/graphlume-competitive-bench/e2e-cli/`.
7,596 cases, 522 failed (467 real), 69 distinct defects: P0 2, P1 5, P2 19,
P3 43. Fix branch: `fix/cli-e2e`.

| Sev | Defect | Suspected cause |
|---|---|---|
| P0 | `--at <rev>` runs the repository's git hooks | `revision.go:143`, `gitexec.go:63-73`: run git with hooks disabled (`-c core.hooksPath=/dev/null`) for every internal checkout/worktree |
| P0 | Credentials in Markdown headings stored and printed unredacted | `lang_markdown.go:40`: redact heading text like other text |
| P1 | After kill -9 during `index --full`, the next `index` reported "Deleted: 1" for a file still on disk (2 of 74 trials) | around `pipeline/incremental.go:1290` (working-tree diff after an interrupted run) |
| P1 | Gates pass on a stale index | config leg CFG-1 |
| P1 | `scip import` turns heuristic edges into exact | CFG-2 |
| P1 | `index` rewrites a tracked `.graphlume.yml` | CFG-3 |
| P1 | `audit verify` accepts a forged log | CFG-4 |
| P2 | Incremental + resolve misses a heuristic WRITES edge from an unchanged file into a re-indexed one (37 of 72 steps) | I1 |
| P2 | After a syntax error or conflict markers, 73–272 edges stay `exact` where a fresh index says high/medium; `watch` too | I2 |
| P2 | `watch` drops tracked files newly covered by `.gitignore`, leaves 7 stale edges after the line is removed | W1 |
| P2 | `hook freshness` hangs past 10 s on open empty stdin | `hook_freshness.go:77` (no read deadline) |
| P2 | `status` says READY for an index every reader refuses | S1 |
| P2 | `index` says "up to date" on a damaged table root page | S2 |

P3: 43 items (extra positionals ignored by 29 commands, `--json` with non-JSON
output, empty `--base=` falls back so `pr-impact` says APPROVE, duplicate JSON
key in `workspace list --json`, `agent --write` writes outside the repository,
`install` drops custom args/env, `clean` leaves files), listed in the report.

What held: no panics, exit codes within 0–4; incremental equals full on
multi-language, fastapi and trpc fixtures (39/39); 30 kill -9 trials and 15
interrupted migrations left the index intact apart from the P1 above; corrupt
indexes refused and repaired by `init`; client config merges keep other entries.

## 8. Fix branches: merged and verified

Every branch listed here is merged onto `integrate/v1.1.0`, and that branch is
fast-forwarded into `dev` at `04904ef2`. The table's verified results are from
the re-measurement at `7cd69aa0`; later merges are in the second table. The
merged result was re-measured on 2026-12-19 with the audits' own harnesses. Full figures, the branch-by-branch list, and the evidence paths are in
`AUDIT_AND_FIX_REPORT.md`. The language tables are in section 10 of
`LANGUAGE_SWEEP_REPORT.md`, and the timings in the re-measured section of
`COMPETITIVE_BENCHMARK_REPORT.md`.

| Branch | Merge | Scope | Verified result |
|---|---|---|---|
| `worktree-agent-a2bdb319bca73d9c5` | `a8c3f01f` | Caller attribution, both paths | Caller agreement 100 % on gin, zod, express, flask, ripgrep (was 96.1 / 94.5 / 99.8 % on zod / flask / ripgrep) |
| `fix/callee-binding` | `6182ba5d` | Overloads, external receivers, TS namespace imports, test globals, `super()`, rare-kind index (0050) | zod recall 12.1 → 20.4 %, precision (site) 90.2 → 93.9 %; ripgrep recall 86.5 → 82.9 % (regression, section 6 of the report) |
| `worktree-agent-a57bb88fe0bac4cb4` | `ce31eb22` | Extraction: inheritance, kinds, parse-error recovery | AFNetworking error nodes 839 → 24; inheritance new in Swift, Dart, Elixir, Haskell, OCaml, Perl, Julia |
| `worktree-agent-a1efd5b661dbf7415` | `35ea3087` | Storage backlog, nested-index deletion | Migration test passes; 0 data races |
| `worktree-agent-abd53380ee35a5952` | `fd1f4573` | Accuracy and runtime backlog | See E2E items in the report |
| `audit/tok-hook-followups` (was `worktree-agent-a5d59b8cb68e9003c`) | `45fb4ea3` | Token and hook leftovers | – |
| `fix/fw-answers-config` | `672775d4` | Config answers, absent routes | Backend f/g slots, client config items |
| `fix/fw-routes-dynamic` | `4f3f4c4d` | Rails, Sinatra, Laravel, Symfony, Django, Flask, Phoenix routes | Backend hits 49 → 116 of 168; 0 miss, 0 wrong, 0 invented |
| `fix/fw-routes-static` | `4f6cc7e4` | Express … ASP.NET routes, gRPC impls | (same total) |
| `fix/fw-guards` | `3b3bfc09` | Route guards (0051) | Guard gate 1/21 → 21/21 |
| `fix/fw-orm-di-t` (folded `-g`, `-i`) | `2dab452c` | ORM, DI, tables, dbt, events | Client/data graph hits 49 → 96 of 131 |
| `fix/fw-client-mobile` | `152dfae8` | Client routes, templates, mobile, deploy chain, GraphQL | (same total); angular 0 → 5 graph hits |
| `fix/mcp-e2e` | `63dc9015` | MCP D-items | 13 fixed, 3 partial (D11, D13, D19), 3 owner decisions (D7, D15, D16) |
| `fix/cli-e2e` | `83b95617` | CLI P-items | 32 of 35 fixed; IN-D3 partial; I2 open; new: C2, CFG-4 |

Merged after the re-measurement, all into `integrate/v1.1.0` and so into `dev`:

| Branch | Merge | Scope | Verified result |
|---|---|---|---|
| `fix/regress-perf` | `b1d3b05a` | No-change update, first MCP call, C2, CFG-4 | gitleaks no-change 0.54–0.59 → 0.38–0.42 s (`d2f9720c` 0.39–0.45); first call 229 → 136 ms (`d2f9720c` 138); `clean --agents` keeps a user's empty config; a missing audit head file is reported |
| `fix/regress-recall` | `6e6dbff9` | ripgrep and luarocks call edges; gin, ktor, minimalapi route answers | ripgrep recall 83.2 % (23 lost edges restored); luarocks +53 correct / −38 wrong edges; inline-lambda callees shown; gin group handler and group-scoped guards |
| `fix/regress-answers` | `7adc0c9e` | aspnet, grpc-go, chi, vue, kafka, celery answers | Add.Command AMBIGUOUS with both types; interceptors per server; chi flag read at use; vue V4 2 callers (medium); kafka 1 producing / 3 consuming; celery false note gone |
| direct | `96da9d66` | Lua binding guard; query plans | archtest `TestHighBindingsHaveOneCandidate` passes |
| `feat/owner-exact` | `62ad5d2a` | I2: a stale proof is `high` with the reason (migration 0052) | hcl incremental exact 1,473 → 1,426 = fresh index |
| `feat/owner-root` | `519060e5` | D15 root confinement, `--allow-any-root` | wire budget 15,960 B |
| `feat/owner-locale` | `6915398b` | One `locale` symbol per translation file | Humanizer symbols 84,625 → 12,334, index 127 → 62 MiB |
| `feat/owner-fresh` | `c969fb32` | D7/D16: current means disk matches the index | `--check-edits=false` first answer 115 → 163 ms; default unchanged |
| direct | `d41fb3ff`, `04904ef2` | Query-plan goldens; `LowerMarked` through the writer | full suite 196 ok after the fix |

The regressions found by the re-measurement are all fixed. Evidence and
before/after figures are in section 6 of the report.

Constraints verified:

- `CGO_ENABLED=0` builds for darwin/arm64, linux/amd64 and windows/amd64, each
  passing checkgrammars.
- An index built by `d2f9720c` migrates in place to v51 with its 3,893 exact
  edges row for row identical. (Measured at `7cd69aa0`.)
- Go oracle with `resolve`: gitleaks P 0.9935 / F1 0.9968, prometheus
  P 0.9952 / F1 0.9974.
  The same after the regression fixes. Not re-run after the owner changes
  (benchmark folder deleted). A fresh index of this repository's own Go code
  has identical edge counts at every confidence, old binary against new.
- Final schema v52 (migrations 0050, 0051, 0052).

## 9. Open items

Decided and implemented on `dev`: I2, D7, D15, D16 and translation files
(report section 9). Fixed: C2, CFG-4, I1, every regression of report section 6,
and the gin false guard on `/api/ping`. Still open:

1. **Owner decision pending:** method-vs-function kind (Python, Kotlin, Scala,
   Rust) and the kind of a Scala/Kotlin `object`.
2. **Peak memory** (section 4). On prometheus the GC target is 416 MB against
   160 MB live, and SQLite cache and mmap account for about 320 MB. Shrinking
   them to 8 MB / off gave 671 MB, with about 250 MB unexplained. Next: a smaller
   write-connection cache and mmap, and a measurement of SQLite's high-water mark.
3. **Go edit under 3 s and cold index under 12 s** (section 4).
4. **Compiler path for languages blocked by build consent:** decide whether the
   sweep may run builds (Java, Kotlin, Scala, C, C++, C#) to measure them.
5. **End-to-end leftovers:** D11, D13, D19, IN-D3.
6. **Answer gaps:**
   - `TodoApi.cs` `todo.AsTodoItem()` unresolved.
   - axum: a global `.layer` in a multi-line `ServiceBuilder` is not read.
   - `Settings.vue` `userStore.updateUser` unbound.
   - A Kotlin consumer is listed as two rows.
   - Humanizer `status` puts C# under "Config & Infra".
   - `NS_SWIFT_NAME` renames are not followed.
7. **gettext** `.po` / `.pot` is never read by the indexer. It needs a pipeline
   change at `internal/pipeline/incremental.go:256`.
8. **FTS chunking:** AND / NEAR terms in a file over 1 MiB must fall in the same
   1 MiB chunk.
9. **Carried over:** Swift/Julia arity, C# write batching, Makefile C,
   scip-python planning.
10. **Oracle coverage:** accuracy oracles exist for Go, TypeScript and Python
    only, and no competitor has been scored on TypeScript or Python.
11. **Freshness blind spot:** a new file in a directory with no previously seen
    file is not noticed.

## 10. Finishing sequence

**Done (2026-12-20).** Steps 1–7 below were carried out and `dev` holds the
result. Where it differs from the plan:

- Merges went onto `integrate/v1.1.0`, not `audit/e2e-perf-accuracy-fixes`.
  `dev` was fast-forwarded to it at `04904ef2`.
- Step 5 ran on a shared machine, not a quiet one: `go test -count=1 -p 4 ./...`
  and a race run (report section 5.2). The full race run was not repeated after
  `04904ef2`'s one-line fix.
- Step 6 was run for the Go oracle after the regression fixes, but not after
  the owner changes (benchmark folder deleted; report section 5.3).
- Step 7 was run at `7cd69aa0`. Afterwards only the no-change update and the
  first call were re-measured, on gitleaks.
- Nothing is pushed or tagged.

1. Wait for the fix branches; review each diff (author, no attribution, scope).
2. Cherry-pick all onto `audit/e2e-perf-accuracy-fixes`; resolve conflicts per section 8.
3. Regenerate once: extractver golden, query-plan golden, plan-audit golden,
   package map, `llms-full.txt`.
4. `go build ./... && go vet ./...`; three cross-compiles with the grammar tags
   and `go run ./scripts/release/checkgrammars <binary>`.
5. One full run on a quiet machine: `go test -count=1 -timeout 90m ./...`, then
   `CGO_ENABLED=1 go test -race -count=1 -timeout 150m ./...`.
6. Accuracy gates: Go oracle scores (section 3) must not drop; re-run
   `langsweep.py` and both framework audit harnesses (`ask.py`) and compare
   against sections 5–7; zero out-of-range callers on exact edges.
7. Re-run the benchmark suites (`bench.py cold|incr|query|schema|crosslayer`),
   three runs per cell, and update `COMPETITIVE_BENCHMARK_REPORT.md`.
8. Ask the owner before merging into `dev`. No push.

Known load-sensitive tests (pass alone): `TestSettingsAreReadBounded`
(`internal/hookrouter`), `TestHotspotsSendsProgress` and
`TestAFunctionPassedAsAValueIsNotReportedAsHavingNoCallers` (`internal/mcp`),
`TestDiskFullPausesWatcher` (`internal/cli`).
