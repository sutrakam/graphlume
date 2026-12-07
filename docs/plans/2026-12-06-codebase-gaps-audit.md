# GraphLume Codebase Gaps Audit (Tree-sitter, Accuracy, Data Handling & Performance)

**Date:** 2026-12-06  
**Audited Packages:** `internal/parse`, `internal/resolve` (`attrib`, `gotypes`, `infer`, `scip`, `scipimport`), `internal/store`, `internal/registry`, `internal/pipeline`, `internal/graph`, `internal/semantic`, plus `docs/accuracy.md`, `docs/scaling-challenges-for-architect-review.md`, and `RELEASE_READINESS_REPORT.md`  
**Scope:** Open engineering gaps remaining in the current codebase (excluding items already resolved such as WAL guard, sliced incremental drains, parse-ahead workers, lock-starvation hand-off, and bulk-rebuild cutoff).

## Status on `dev` (2026-12-07, `7ad76c2`)

The remediation items A-1 to A-12 (defined in `docs/design/zero-node-unified-scip-plan.md`) have landed on `dev` for v1.1.0. The matrix below is the audit as written on 2026-12-06; this table says where each row stands now.

| Row | Status |
|---|---|
| P1 dual-pool write bypasses | Fixed: registry writes, checkpoint/vacuum and side-database migrations go through `BeginWrite` / the writer (A-3, A-4, A-11). Still open: `store/migrate.go` `applyOne` uses `db.BeginTx` (P3, one-shot side databases). |
| P1 `IncrementalStats.add` | Fixed (A-1). |
| P1 `Traverse` unweighted BFS | Fixed: cost-ordered search in `Traverse` and `CSRGraph.Traverse` (A-2). |
| P2 snapshot isolation in sliced drains | Decided and fixed differently: a sliced drain records the files it has not applied (migration 0021) and answers that touch them lead with `INCOMPLETE` (A-10, `docs/design/a10-sliced-drain-consistency.md`). |
| P2 SCIP UTF-16 columns | Fixed: UTF-16/UTF-32 columns become byte columns where the document's text is available (A-5). |
| P2 incremental write amplification | Partly fixed: prepared statements in the six per-row loops (A-6), embeddings of unchanged symbols kept (A-7). Open: `inPlaceRows` still rewrites `files_fts`, `file_text`, `defs_fts` and per-file tables unconditionally; more loops could reuse `txStmts`. |
| P2 full-run scans in re-resolve | Partly fixed (A-8). Open: the `NamesInFilesDefining` fallback scan on ancestry changes. |
| P2 cgo backend not wired | Fixed as a fallback: references, imports, filtering and a per-file deadline for go/java/python/typescript (A-12). It stays a medium-confidence shape fallback. |
| P2 gotreesitter arenas, `maxQueryDepth`, `tree.Release()`, C/C++ `#if` | Open. |
| P2 heuristic resolver overloads / receiver narrowing | Open (A-13, research). |
| P2 graph `LoadCSR` / percentile degree | Fixed (A-9). Open: `PathsMatchingVia` still bypasses `CSRGraph`. |
| P3 semantic shortlist, `models-v1` | Open: `BitMatrix.Shortlist` is a linear scan; the `models-v1` release is not published (owner action). |

---

## Executive Summary & Priority Matrix

| Priority | Subsystem | Gap | Impact |
|---|---|---|---|
| **P1** | `internal/store`, `internal/registry` | Dual-pool write bypasses on the main index (`BeginTx` / `db.ExecContext` on reader pool instead of `BeginWrite` / `Writer()`) | Risk of `SQLITE_BUSY` on deferred lock upgrades and reader-connection pragma interference (side-DB init migrations are P3) |
| **P1** | `internal/pipeline` | `IncrementalStats.add` omits 6 stat fields on sliced runs | Silent under-reporting on multi-slice incremental drains |
| **P1** | `internal/graph` | `Traverse` runs unweighted BFS and applies confidence costs only after `MaxNodes` cutoff (`KNOWN LIMITATION` in `cost.go`) | Shallow low-confidence guesses can exhaust `MaxNodes = 1000` before deeper `exact`/`high` paths are visited |
| **P2** | `internal/pipeline` | No pass-level snapshot isolation during multi-slice incremental drains (design decision, `scaling-challenges C7`) | Concurrent MCP/CLI queries can see a mix of old and new across file batches (not corrupt data) |
| **P2** | `internal/resolve/scip` | `toModelRange` leaves UTF-16 offsets unconverted to UTF-8 byte columns (deliberate streaming trade-off) | Affects only TS/Java lines with non-ASCII before the column; fixable via stored `file_text` |
| **P2** | `internal/registry` | Incremental write amplification (`inPlaceRows` deletes/rewrites FTS, embeddings, coverage unconditionally) & un-prepared per-row SQL loops | High SQLite write cost during incremental & `reresolve` passes |
| **P2** | `internal/pipeline`, `internal/registry` | Full-run Go scans (`NamesInFilesDefining`, `DistinctReceivers`, `DistinctImportRows`) & wide fallback in `splitCrossing` | `O(repo)` memory/CPU scans when common names or added/deleted files trigger re-resolution |
| **P2** | `internal/parse` | `cgoBackend` (`-tags cgo_parser`) not wired in production, 4-grammar limit, symbols-only | No production escape hatch if `gotreesitter` stalls or hits arena limits on large monorepos |
| **P2** | `internal/parse` | `gotreesitter` superlinear GLR arenas, `maxQueryDepth = 10000` bailout, missed `tree.Release()` arena returns, C/C++ `#if` / grammar gaps | ~300 MB/file near 2 MiB limit; zero symbols/refs extracted past depth 10,000; missed defs in C/C++, F#, Swift, TSX |
| **P2** | `internal/resolve/infer` | Same-arity overload ambiguity, `MaxCandidates = 8` cap drops, inactive Go receiver narrowing, zero heuristic Go `IMPLEMENTS` | Limits heuristic precision/recall when SCIP/`gotypes` cannot run |
| **P2** | `internal/graph` | Double SQL pass in `LoadCSR`, uncached `calculatePercentileDegree` in `CSRGraph.Traverse`, `PathsMatchingVia` bypassing CSR | Unnecessary latency and memory churn on large graph queries |
| **P3** | `internal/semantic` | `BitMatrix.Shortlist` `O(N * Words)` linear scan, unpublished `models-v1` release asset | Linear scaling in vector shortlist; `semantic enable` needs `models-v1` published |

---

## 1. Tree-sitter & Parsing (`internal/parse/`)

### 1.1 Production Backend & Single-Maintainer Dependency Risk
- **CGO backend (`-tags cgo_parser`) is unused in production:**
  - `ActiveBackend()` (`internal/parse/backend_purego.go:31`, `backend_cgo.go:52`) and `ActiveBackendName` (`backend_purego.go:24`, `backend_cgo.go:43`) have **no production callers**; `NewRegistry()` (`internal/parse/generic.go:254-260`) unconditionally uses `genericParser` backed by `github.com/odvcencio/gotreesitter`.
  - As documented in `internal/parse/BACKENDS.md:72-77`, routing `genericParser` through `cgoBackend` today would silently drop reference edges.
- **CGO backend parity gaps (`internal/parse/backend_cgo.go`):**
  - Covers only **4 grammars** (`go`, `java`, `python`, `typescript`), leaving 202 of the 206 embedded grammars pure-Go only (`backend_cgo.go:180-187`).
  - `cgoBackend.Symbols` (`backend_cgo.go:243-343`) extracts **definitions only**—no references, inheritance edges, constructor delegations, imports, arity, return types, visibility/trait/singleton/conditional flags, FQN qualification, signatures, clause merging, line-shape fallback, preprocessor masks, SFC (`vue`/`svelte`), or `.ipynb` support.
  - Query and filtering divergences: `cgoTagsQueries["go"]` captures local `const_spec`/`var_spec` (`backend_cgo.go:122-123`) while `queries.go:71-73` anchors them to `source_file`; `cgoBackend.Symbols` does not filter `_` (`isAnonymousName`) or keywords (`isKeywordName`), returns an error on `len(src) > MaxSourceBytes` instead of `StatusSkipped`, has no `DrainPools()`, `PoolReturnLimit`, or per-file parse deadline, and has not had memory profiled (`BACKENDS.md:176-179`).
- **Single-author upstream risk (`BACKENDS.md:51-56`):**
  - `gotreesitter` was first published 2026-02-20 with 3,426 of ~3,500 commits from a single author.
- **`pureGoBackend` gap (`internal/parse/backend.go:92-168`):**
  - `pureGoBackend` holds `parsers map[string]*genericParser` but does not implement `DrainPools()` (`Drainable` in `arena.go:58`), and reconstructs `RawKind` as `"definition." + string(s.Kind)` (`backend.go:144`).

### 1.2 Memory, Arena & Time-Budget Limits
- **Superlinear GLR arena allocation (`internal/parse/arena.go`, `generic.go`):**
  - `gotreesitter` arenas grow to the largest input seen and never shrink, sitting in `sync.Pool` as strong Go references (measured at **6.7 GB peak heap** on a 2,110-file Go corpus at 2 MiB before draining, and **3 GB live arenas** on a 10,896-file run).
  - Contained—not eliminated—by `PoolReturnLimit = 128 << 10` (`generic.go:84`), `DrainInterval = 128` (`arena.go:67`), `DrainPools()`, and `DefaultMaxSourceBytes = 2 << 20` (2 MiB, where one file still costs ~300 MB peak RSS).
  - Haskell `do` blocks scale superlinearly (`slowGrammarBudgets["haskell"] = {3s, 15ms/KiB}` in `generic.go:78-80`; 30 KB takes >15 s and 924 MB).
  - `heapceiling.go:11-35` sets `GOT_PARSE_MEMORY_HARD_CEILING_MB=0` unless user-set because gotreesitter's internal 2 GiB ceiling calls STW `runtime.ReadMemStats` every 256 steps on parses >= 64 KiB (51,045 STW calls / 5.4 s of 18 s on `opentelemetry-go`).
- **Deep-AST query bailout (`internal/parse/generic.go:418-451, 601-610`):**
  - If `deeper(tree.RootNode(), maxQueryDepth)` exceeds `maxQueryDepth = 10000`, querying aborts (`StatusPartial`, `ParseReasonBudgetExceeded`) with **zero definitions and zero references** extracted.
- **Unbounded step/query intervals (`generic.go:1266-1270`):**
  - Timeout/cancellation flags are polled ~once per 1,000 parser steps, and query execution has a per-pattern work budget in gotreesitter but no wall-clock timeout.
- **Missed `tree.Release()` arena returns (not a memory leak):**
  - `gotreesitter.Tree.Release()` decrements arena references held by a tree (`generic.go:670-671` releases the replaced tree's arena before re-parsing). Because the tree is pure Go, `generic.go:756` setting `tree = nil` (and `sfc.go:184-187` `dropForeignMethods` omitting `Release()`) still allows GC collection and is not a leak; at most it misses returning the arena to the pool early.
- **Hard walker caps:**
  - `shapeMaxDepth = 400`, `shapeMaxReceiver = 240` (`shape.go:66, 70`), `pyMaxDepth = 400` (`pyscope.go:129`), `constructorDelegations` depth cap `200` (`delegation.go:47`), `maxSignatureBytes = 240` / `maxSignatureLines = 6` (`signature.go:11-12`), and `maskRetryErrorLimit["swift"] = 100` (`cmacro.go:778`).

### 1.3 Grammar, Preprocessor & Language Extraction Blind Spots
- **Text-only grammars (`generic.go:335-343`, `definitions.go:14-16`):** Over half of the 206 embedded grammars ship no `@definition.` query and are marked `ParseReasonTextOnly` (and plain `.txt` files without Vim help markers have no grammar, `docs/accuracy.md:2778`).
- **2 MiB cap (`DefaultMaxSourceBytes = 2 << 20`):** Files larger than 2 MiB are skipped (`model.ParseReasonTooLarge`, `generic.go:555-558`) from both AST parsing and text search.
- **C/C++ `#if` & shared mask retry (`internal/parse/cond.go`, `cmacro.go`, `docs/accuracy.md:2772`):**
  - `cond.go:47-57, 71-73` only runs on `c`, `cpp`, `objc`, `c_sharp`, `fsharp`; it does not evaluate preprocessor conditions—it keeps the first non-`0`/non-`false` branch and blanks `#else` branches.
  - `#if` inside declarations or initializer lists drops subsequent definitions (`fmt/core.h`, `leveldb/util/env_posix.cc`), and Linux kernel files hit syntax errors in 35,894 of 84,603 files (`docs/accuracy.md:2780`).
  - `cmacro.go:844-855` shares one retry between macro masking and conditional masking: if either fails `maskGuard`, both are discarded.
- **Per-language extraction gaps:**
  - **F#:** Weakest non-text-only language (`162/333` and `67/158` definitions on larger files, `accuracy.md:2771`).
  - **Line-shape error recovery (`fallback.go:125-152`):** Runs only for `perl` and `swift` (Swift skips `extension`, `init`, `deinit`, `subscript`).
  - **Groovy (`generic.go:467-476, 780-795`):** Uses `keepsPreCoreEngine` workaround for gotreesitter v0.58+ regressions and drops call tags colliding with definition `StartByte`.
  - **Notebooks:** `notebook.Is(path)` extraction only runs for `"python"` (`generic.go:542-552`).
  - **TSX / Scala / Kotlin / PHP (`accuracy.md:2773-2776`):** TSX arrow functions followed by a next-line ternary; Scala `private[os] def`; Kotlin secondary constructors; PHP leading-backslash calls (`\Foo::bar()`).
  - **Query metadata gaps:**
    - `arityDialects` (`queries.go:1226-1277`) omits Python (`arity_langs.go` covers Go, Java, TS, TSX, Kotlin, Scala, C#, C++); variadic/defaulted/same-line multi-call sites emit `ArityUnknown`.
    - `statedTypes` (`lang_statedtypes.go:41-67`) covers only Crystal, GDScript, D (plain identifier receivers only).
    - `returnTypeNodes` (`returns.go:37-61`) covers 11 languages and strips generic wrappers.
    - `privateDefNodes` (`private.go:36-74`) covers 11 languages; otherwise `isExported` (`generic.go:1989-1998`) checks leading ASCII `'A'..'Z'`.
    - `isSFC` (`sfc.go:301-303`) handles only `vue` and `svelte`.
    - C# `base_list` distinguishes interfaces via `^I[A-Z][a-z]` (`queries.go:492-515`); Rust inheritance filters 44 prelude traits and blanket `impl<T: Bound> Trait for T` (`queries.go:585-633`, `implementer.go:13-33`); Ruby `extend M` cannot be distinguished from `include M`/`prepend M` (`queries.go:645-658`).
    - Any unrecognized `@definition.<kind>` silently defaults to `model.KindFunction` (`generic.go:1961-1966`).

---

## 2. Accuracy & Resolution Gaps (`internal/resolve/` & `internal/graph/`)

### 2.1 Heuristic Resolver (`internal/resolve/infer/`)
1. **Same-arity overload ambiguity (`docs/accuracy.md:2767`):** Resolution matches `ParamCount`/`ArgCount` only, never argument types—causing wrong `low` edges in Java (12/30), Kotlin (21/30), C# (15/30), and C++ (`FormatKV` binding 47 calls to the first overload).
2. **`MaxCandidates = 8` cap drops & inactive receiver narrowing:**
   - References whose symbol name has `> 8` candidates (`resolver.go:55`, `MaxCandidates`) are dropped (`CapDropped++`, 47.3% of ambiguous refs on GraphLume itself) unless rescued by `pickCapped` (`resolver.go:1135-1187`).
   - `narrowByReceiver` requires `ReceiverDenotesType`, which is `false` for Go and ~190 fallback grammars (`language.go:1555-1563`). Local Go receiver type inference was attempted and reverted (`accuracy.md:1425-1457`) because tier 2 sat above `pickSameDir` and diluted `high` precision (`98.6% -> 98.3%`).
3. **Go heuristic `IMPLEMENTS`/`EXTENDS` gap (`accuracy.md:2768`):** Without `gotypes` or SCIP, Go produces zero interface-implementation edges.
4. **`low` confidence noise & stem misfires (`accuracy.md:2766, 2777`):** `low` tier precision in round 2 was Python 8/30, Kotlin 9/30, C# 14/30, Java 18/30; `"receiver named like the type"` still misfires (e.g., Ruby `URI::Parser` bound to `Multipart::Parser.parse` at `high`).
5. **Hardcoded heuristics & unmodeled constructs:**
   - **Alias/monorepo paths:** `pathAliasPrefixes` (`qualifier.go:190`) hardcodes `@/`, `~/`, `#/`, `src/` (plus `$lib/` for `.svelte`), ignoring `tsconfig.json` `paths`/`baseUrl`; `subprojectOf` (`resolver.go:692-707`) hardcodes 14 directory names.
   - **ASCII-only identifier/type casing:** `isIdentByte` (`resolver.go:2208-2217`), `capitalised` (`calltraits.go:638-640`), and `spelledAsClass` (`static.go:147-149`) only treat ASCII `'A'..'Z'` as uppercase and reject `b >= 0x80` in identifier checks.
   - **Chained & indirect calls:** `ResolveFile` (`resolver.go:772-775`) marks `.indirect` calls unresolved; `callReturned` (`returned.go:26-80`) skips chained calls (`repo.find(id).save()`) and inherited methods on returned types; `deferInherited` (`inherited.go:245-252`) skips bare `this.settle()`.
   - **Language-specific blind spots:**
     - `languageOfPath` (`language.go:1598-1666`) maps extensions for 28 languages (missing Fortran, Julia, Haskell, OCaml, F#, CUDA, HCL, GDScript, Crystal, Nim, etc., returning `""` if `c.Language` is absent).
     - `knownLanguages` (`language.go:1699-1709`) covers 13 languages; `bindableAcross` fails open for unlisted languages (guarded by `languageFamilies` in `calltraits.go`).
     - `static.go:765-776`: Python `from pkg import X` only resolves single-hop unique module-level definitions, not multi-hop re-export chains.
     - `rustuse.go:41-93`: `self::`/`super::`/`Self::` return `nil`, and `rustSrc` requires a `src` path segment (missing `tests/` and cross-workspace crates).
     - `modules.go:55-58, 591-593`: F# `.fsproj` compilation order is ignored; Perl `$self->f()` misses subclass overrides.
     - `filemodules.go:55-57`: Nim style-insensitivity (case after first char and underscores) is ignored.
     - `cmake.go:42-44`: ignores transitive `include()` chains and `CMAKE_MODULE_PATH`.
     - `matlab.go:44, 54-55` & `gdscript.go:52-53, 247-254`: `ReceiverValue`/`ReceiverExpr` calls return `unresolvedCall` (and GDScript multi-segment receivers ignore middle segments).
     - `transitive.go:39-40`: ignores dynamic paths, `Import-Module Name`, and `-I` compiler include flags.
     - `reexport.go:79-100`: colliding suffixes in `bySuffix` are marked `\x00ambiguous` and return false.
     - `enclosing` (`resolver.go:2242-2262`): symbols with `EndLine == 0` cover only `StartLine`.

### 2.2 SCIP Ingestion & `gotypes` (`internal/resolve/scip/`, `scipimport/`, `gotypes/`)
1. **UTF-16 vs UTF-8 column trade-off (P2, `scip/ingest.go:763-777`):** `toModelRange` intentionally leaves UTF-16 character offsets unconverted to UTF-8 byte columns to keep ingestion streaming. It affects only TypeScript and Java lines containing non-ASCII characters before the column, and a fix in `scipimport` does not need to re-read files from disk—GraphLume already stores `file_text`, so only UTF-16 documents containing non-ASCII text need conversion.
2. **Dropped SCIP information (`scip/ingest.go:240-247, 483-487`, `scip/kinds.go`):**
   - `Index.external_symbols`, `ForwardDefinition` (as definitions), `is_type_definition`, `is_definition`, `Occurrence.syntax_kind`, and `Occurrence.diagnostics` are ignored; only `IsImplementation` relationships emit edges.
   - `ReadAccess`/`WriteAccess` roles fold into generic `EdgeReferences`; richer SCIP symbol kinds (`Struct`, `Enum`, `Union`, `Macro`, `Constructor`, `Getter`) collapse into GraphLume's smaller kind enum.
   - `exported` (`kinds.go:222`) guesses `!IsLocalSymbol`, treating all global SCIP symbols as exported.
   - `unnamedPackage` (`ingest.go:389-404`): tools emitting empty package fields (e.g., `scip-clang`) cannot separate repo vs external symbols by package.
   - `maxSymbolInfoCache = 1 << 18` (`ingest.go:410, 432-434`): drops and reallocates `infoCache` once exceeded.
3. **`scipimport` matching boundaries (`scipimport/import.go`, `proof.go`):**
   - `symbolTable.lookup` falls back to `byPathName` only when `len(ids) == 1` in a file; `ImportFacts` enforces `strict: true` (line 446), and `model.KindFile` symbols are skipped because committed runs refuse symbol inserts.
   - `scip.PromoteCalls` (`scip/calls.go:329-474`) leaves calls as `REFERENCES` whenever `HasCall` is missing, receiver flags match, column counts mismatch, or two distinct `DstID`s sit on the same column.
4. **`gotypes` scope & degradation boundaries (`internal/resolve/gotypes/`):**
   - Host `GOOS`/`GOARCH` build tags only; `cgo` uses `FakeImportC: true`; generic types/interfaces and promoted methods are skipped from `implements` emission (`implements.go:25-48, 157-163`).
   - Any parse error in a unit skips the whole variant (`loader.go:623-632`), and dot-importing a stub skips all uses in the file (`extract.go:42-44`).
   - `memoryExceeded` (`loader.go:1234-1264`) checks `ReadMemStats` every 8 dependency loads and stubs all remaining dependencies if `HeapInuse > 2 GiB`.
   - `parseGoMod` (`gomod.go:29-60`) is line-based with naive `//` comment stripping and no full MVS walk (`gowork.go`).

### 2.3 Graph Traversal Truncation Bug (`internal/graph/cost.go`, `traverse.go`)
- **`KNOWN LIMITATION, NOT YET FIXED` (`cost.go:15-28`, `traverse.go:105-116`):**
  - `Traverse` runs unweighted hop-by-hop BFS and only reorders survivors by accumulated edge cost (`costExact=1`, `costHigh=2`, `costMedium=5`, `costLow=13`) **after** stopping.
  - When `MaxNodes` (default `1000`) fills during expansion, shallow low-confidence edges consume the cap and prevent deeper `exact`/`high` paths from ever being discovered.

---

## 3. Data Handling, SQLite Concurrency & Incremental Correctness (`internal/store/`, `internal/registry/`, `internal/pipeline/`)

### 3.1 Dual-Pool Write Bypasses (`internal/store/sqlite.go`)
`sqlite.go:46-52, 76-94` establishes a reader pool (up to 8 deferred-transaction connections) and a single-connection writer pool (`_txlock=immediate`), requiring every write to go through `BeginWrite` / `Writer()`. The following paths bypass that invariant on the reader pool:

- **Write transactions via `r.db.BeginTx` on main index (P1 — deferred lock upgrade risks immediate `SQLITE_BUSY`):**
  - `internal/registry/stablekey_store.go:72` (`BackfillStableKeys`)
  - `internal/registry/keptedges.go:17` (`RevertKeptCompilerEdges`)
  - `internal/registry/scipkeys.go:22` (`RecordSCIPKeys`)
- **Side-DB init migrations via `db.BeginTx` (P3 — low risk):**
  - `internal/store/deps_schema.go:136` (`migrateDeps`), `hooks_schema.go:115` (`migrateHooks`), `workspace_schema.go:233` (`migrateWorkspace`) run once right after opening small side databases (`InitDepsDB`, etc.) with nothing else writing.
- **Direct autocommit writes & maintenance PRAGMAs on `r.db` / `db`:**
  - `internal/registry/references.go:230-238` (`EachFilePageWithRefs` — `UPDATE symbol_references`)
  - `internal/registry/registry.go:140` (`BeginRun`), `:223` (`AddRecoveredPanics`), `:692` (`StampProducer`), `:718` (`StampGitRevision`)
  - `internal/registry/inplace.go:125` (`MarkUpdated`), `:144` (`MarkMutated`)
  - `internal/registry/filerollup.go:54` (`MarkFileRollupStale`)
  - `internal/store/compact.go:161` (`Compact` running `PRAGMA incremental_vacuum` on `db`), `:193` (`checkpointWAL` acquiring `db.Conn(ctx)` from the reader pool and mutating `PRAGMA busy_timeout = 0`)
- **Long write-lock holds:**
  - `internal/registry/runstats.go` (`RefreshRunStats`) holds `BeginWrite` while running 5 parallel read queries on `r.db`.
  - `internal/registry/filetext.go:64-149` (`CompressFileText`) holds a single `BeginWrite` transaction across 500-row batches rewriting all `files_fts` and `file_text` rows.

### 3.2 Incremental Correctness, Consistency & Write Amplification
1. **Sliced stats omission (`internal/pipeline/incremental_slices.go:71-82`):**
   - `IncrementalStats.add` omits `DefinitionsBackfilled`, `ScopedBinders`, `ScopedClientCalls`, `GoTypesFiles`, `DurableFiles`, and `ReResolvedPaths`.
2. **No pass-level snapshot isolation during sliced drains (P2, design decision in `scaling-challenges C7`):**
   - Multi-slice drains commit each `batch` in place onto the live `runID`, so concurrent readers can see a mix of old and new across file batches (not corrupt data) until all slices finish.
3. **Unconditional churn & un-prepared SQL loops (`internal/registry/replace_inplace.go:193-270`):**
   - `inPlaceRows` unconditionally deletes/re-inserts `files_fts`, `files_fts_map`, `file_text`, `defs_fts`, `symbol_embeddings` (line 219 deletes embeddings even for kept symbols), `symbol_coverage`, `compiler_coverage`, and all `perFileTables`, and runs 2-pass `UPDATE symbols` (`start_line = -id, stable_key = NULL` then full update) per matched symbol.
   - `DeferBulkObjects` (`bulkload.go`) drops/rebuilds secondary indexes and `run_stats_*`/`file_rollup_*` triggers only for full loads, not incremental passes.
   - Multiple incremental/analysis helpers issue **un-prepared** `tx.ExecContext` inside per-row loops (`replaceFileReferencesTx` in `references.go:142-162`, `replaceFileAnalysisTx` in `dataaccess.go:566-593`, `replaceFileCallsTx` in `clientcalls.go:758-772`, `replaceFileInfraTx` in `infra.go:1188-1262`, `SetImportTargets` in `importtargets.go:33-50`, `ReplaceDerivedEndpoints` in `routemounts.go:398-454` including `instr(fqn, ?)` scans, `DeleteEdges` in `withdraw.go:83-94`, `retractStale` in `retract.go:182-211`, `dropChangedVectors` in `vectors_inplace.go:244-256`, `runSums.write` in `rollupsum.go:324-437`, and `CompressFileText` in `filetext.go:118-137`).
4. **Full-run Go scans during re-resolve selection (`internal/pipeline/reresolve.go`, `internal/registry/reresolve.go`):**
   - On ancestry changes, `NamesInFilesDefining` (`registry/reresolve.go:401-428`) loads **every** symbol in the run (`kind <> 'file'`) and filters `strings.Contains(fqn, w)` in Go.
   - `filesNaming` loads all `DistinctReceivers` of the run and splits segments in Go; `filesImporting` loads all `DistinctImportRows` and scans per frontier hop (`pipeline/reresolve.go:875-942`).
   - `splitCrossing` v2 (`pipeline/reresolve.go:501-518`) falls back to wide selection whenever any file was added or deleted (`len(p.oldPaths) > 0`).
5. **Enrichment vs incremental lock contention & multi-repo isolation (`scaling-challenges C8–C9`):**
   - Background SCIP/`gotypes` enrichment shares the single SQLite writer lock with incremental updates and can be invalidated by file replacement. (Note: `pulse` staying at 6.9% proof was caused by missing Node leaving Python [9,504 files] and TypeScript [7,681 files] unindexed, plus Android Java being unindexable by `scip-java`—not lock contention.)
   - No machine-wide coordinator manages CPU/memory across multiple repositories (6 concurrent `serve` processes observed on one repo in `pulse`).

---

## 4. Performance, Memory, Graph & Semantic Scale

1. **`CSRGraph` double-pass loading & per-query work (`internal/graph/csr.go`, `graph.go`, `paths.go`, `floors.go`):**
   - `LoadCSR` (`csr.go:164-316`) runs **two full SQL scans** over `edges` while `csrFor` (`graph.go:174-193`) holds `g.csrMu.Lock()` across the rebuild, blocking concurrent readers, and caches only a single `(csrRunID, csrSeq)` snapshot.
   - `CSRGraph.Traverse` (`csr.go:549-570`) allocates per-query maps and recomputes `calculatePercentileDegree` (allocating + `sort.Ints` across all nodes) on **every** traversal when `HubPercentile > 0 && HubDegreeLimit == 0` instead of reusing `Graph.hubLimits`.
   - `PathsMatchingVia` (`paths.go:18-22, 125-185`) bypasses `CSRGraph` using Go maps up to `pathsNodeCap = 100_000`.
   - `floorPasses` (`floors.go:1-72`) runs `g.Traverse` up to 4 times sequentially when `engine.EdgeCorrectness()` is enabled.
2. **Duplicate I/O, polling & cache invalidation churn:**
   - `routeMountTouched` (`incremental.go:806-842`) reads file content + runs regex before `parseAhead` reads/parses the same changed files again.
   - `walGuard` (`walguard.go:17, 79-80`) polls `os.Stat` on `-wal` every `5 ms` whenever `!autocheckpointOff`; `semantic/fetch` `lockCache` polls every `50 ms`.
   - `maybeDrain` (`pipeline.go:774-792`) calls STW `runtime.ReadMemStats` (rate-limited to `500 ms`) against `DefaultDrainThreshold = 256 MiB`.
   - `RegistrySink` (`sink.go`) serializes file batch writes under a single `sync.Mutex`.
   - `adjacencyCache` (`registry/adjacency.go`, 64 MiB limit) discards the entire cache on any `seq` bump; `CandidateCache` (`registry/candidates.go`, 500k rows / `DefaultPerNameLimit = 1000`) clears its entire `paths`/`kinds` intern maps when hitting `5,000`/`500`.
3. **Semantic search linear scan & unpublished model (`internal/semantic/`):**
   - `BitMatrix.Shortlist` (`vector.go:61-89`) performs an unindexed `O(N * Words)` linear Hamming scan over all stored vectors.
   - `tokenizer.go` (`splitAdded`) scans `pats` linearly at every rune; `fetch.go` (`readPinned`) loads the full model bytes into RAM to verify SHA-256.
   - `internal/semantic/registry.go:31-35` notes `models-v1` (`blink-code-16m-int8.glsm`) is not yet published on origin.
4. **Measured large-repo & platform baselines (`RELEASE_READINESS_REPORT.md:62-66`, `accuracy.md:2779-2782`):**
   - Private 28k–30k corpus: **882 s** init, **6.3 GB** peak RSS (`1,175 s` delta).
   - Public large repos: VS Code **580 s** index / **7.5 s** cold CLI `context`; Elasticsearch **942 s** index + **2,088 s** resolve / **14 s** cold `context`; Linux kernel **1,538 s** index / **31 s** cold `context`.
   - 100k–300k file monorepos (~10–16 GB SQLite DB extrapolated) remain untested (`scaling-challenges C10`).
   - Windows `install.ps1` and Nov accuracy suites on Windows/Linux were noted as unverified in `accuracy.md:2782`.

---

## 5. Recommended Remediation Order

1. **Data Integrity & Concurrency (P1):**
   - Route every write/migration/vacuum/checkpoint path in `registry/` and `store/` through `BeginWrite` / `Writer()`.
   - Fix `IncrementalStats.add` (`incremental_slices.go`) to merge all 6 omitted counters.
   - Convert `CSRGraph.Traverse` / `graph.Traverse` to a min-heap (cost-ordered Dijkstra) so `MaxNodes` truncation never drops deeper `exact`/`high` paths behind shallow guesses.
2. **Incremental Write & Scan Performance (P1–P2):**
   - Prepare SQL statements in `replaceFileReferencesTx`, `replaceFileAnalysisTx`, `replaceFileCallsTx`, `replaceFileInfraTx`, `SetImportTargets`, and `ReplaceDerivedEndpoints`.
   - Skip `DELETE FROM symbol_embeddings` for kept symbols whose semantic text/signature didn't change in `inPlaceRows`.
   - Replace `NamesInFilesDefining` and `DistinctReceivers` full-run Go scans with indexed prefix/materialized lookup tables, and preserve `splitCrossing` v2 across added/deleted files.
3. **Graph & SCIP Accuracy (P2):**
   - Convert UTF-16 character columns to UTF-8 byte offsets during `scipimport` using GraphLume's stored `file_text` only for UTF-16 documents that contain non-ASCII text.
   - Cache `calculatePercentileDegree` via `Graph.hubLimits` inside `CSRGraph` and collapse `LoadCSR` from two SQL scans to one pass (or cached edge count).
4. **Tree-sitter Resilience & Heuristic Recall (P2):**
   - Complete reference/import extraction in `backend_cgo.go` so `-tags cgo_parser` can serve as a true production fallback for `go`/`java`/`python`/`typescript`.
   - Add type-aware overload tie-breaking and directory-is-package-safe receiver narrowing (ordered below `pickSameDir`) in `internal/resolve/infer/`.
