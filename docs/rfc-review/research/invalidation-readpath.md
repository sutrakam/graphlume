# Research: incremental invalidation, read path, process model

Status: research for the items in [final-review.md](../final-review.md) §2.3, §2.4 and §5, and [README.md](../README.md) §2.7, §3 and §4 that were rejected, deferred or left unproven. Branch `dev`, 2026-12-02. Read-only on the code.

Every repository fact below was checked in code while writing this file. Web facts come from the primary source linked under each item. Anything not confirmed is marked **[unverified]**.

## 0. Facts found here that change an earlier ruling

| # | Fact | Evidence | What it changes |
|---|---|---|---|
| F1 | Claude Code hooks are not only processes. The handler types are `command`, `http`, `mcp_tool`, `prompt` and `agent`. An `mcp_tool` hook calls a tool on an MCP server that is already connected. Its text output is parsed like a command hook's stdout. | code.claude.com/docs/en/hooks (handler-type table; "MCP tool hook fields") | The ruling "a hook cannot beat process start (~20 ms)" (README §1.5, §2.2 "Enqueue < 200 µs") holds only for `type: command`. A PreToolUse answer served by the already-running `graphlume serve` pays no process start. See item 5. |
| F2 | About 14 ms of the ~23 ms binary start is Go package `init`. 6.6 ms of that is one package: `modernc.org/libc/honnef.co/go/netdb`. | `GODEBUG=inittrace=1 ~/bin/graphlume --version`: 357 inits, 14.1 ms, 12.3 MB allocated. Wall time p50 27.4 ms against 4.0 ms for `/usr/bin/true` under the same harness (arm64, 30 runs). | "Process start is 20 ms" is mostly our own init work, not the OS. A command hook could still get cheaper. See item 5. |
| F3 | `mmap_size` is **already** 256 MiB on every normal connection, and modernc compiles `SQLITE_MAX_MMAP_SIZE = 2147418112` for darwin, linux and windows on amd64 and arm64. The hook's `FastReadOnly` profile does not set it. | `internal/store/sqlite.go:171-180` (normal), `:164-169` (FastReadOnly), `internal/cli/opendb.go:66`; `modernc.org/sqlite@v1.56.0/lib/sqlite_g_0000000000063fff.go:13` | "Would `mmap_size` alone give most of the win?" The win is already taken. Any remaining read cost is SQL execution and row decoding, not I/O. See item 3. |
| F4 | The audit log **already** avoids the shared-`O_APPEND` problem. No writer keeps the file open. Each line is lock → open → size check → rotate → write → close, under `audit.lock`, with a 500 ms wait and a `Dropped` counter. | `internal/auditfile/auditfile.go:1-20, 152-200`; used by `internal/cli/agentserver.go:160` and `internal/download/ledger.go:115` | Plan §5.1 step 9 "per-process audit files" is not needed for correctness. The only open question is lock contention, which `Dropped` already counts. See item 6. |
| F5 | SQLite's default busy handler sleeps on a fixed escalating schedule (1, 2, 5 … 100 ms) and keeps no queue. A newcomer can win against a waiter that is asleep. | `_sqliteDefaultBusyCallback`, `modernc.org/sqlite@v1.56.0/lib/sqlite_g_0000000000000154.go:31663`; sqlite.org/c3ref/busy_handler.html (no ordering promised) | Confirms the "unfair lock" mechanism at the SQLite layer as well as at `reindex.lock` (25 ms polling, `internal/cli/editrefresh.go:412-430`). See item 9. |
| F6 | rust-analyzer's stable item id is `hash(kind, name, parent id)` plus an index for duplicates. It deliberately does **not** include the signature. | `rust-analyzer/crates/span/src/ast_id.rs` (module doc) | Refines the agreed key `(fqn, kind, owner, SymbolSignature.Key())`. The signature should break ties between overloads, not be part of identity. See item 2. |
| F7 | Go on Windows still opens files without `FILE_SHARE_DELETE`. A proposal to change this was declined in 2019. | `$GOROOT/src/syscall/syscall_windows.go:395` (go1.26.11); golang/go#32088 | Confirms the Windows rotation argument. It also means a memory-mapped CSR file cannot be deleted while it is mapped (item 3). |

---

## 1. Invalidation: Layer A ("body edits invalidate nothing") and Layer C (the DF > 500 breaker)

### (a) Why we disagreed

- **Layer A** is false while `ReplaceFile` re-inserts every symbol under a new AUTOINCREMENT id (`internal/store/migrations/0001_schema.sql:125-126`).
  - The id churn is what drives rule 2 of `internal/pipeline/reresolve.go:36-40`: "evidences an edge that touched a definition of a changed … file".
  - Rule 3 already ignores body-only edits: changed names are diffed on `SymbolSignature.Key()` (`reresolve.go:482-512`).
- **Layer C** leaves known-wrong edges in place. It was replaced by the per-scope crossing of `MaxCandidates = 8` (`internal/resolve/infer/resolver.go:54`).

### (b) What production systems do

| System | Technique | Transferable idea |
|---|---|---|
| **rust-analyzer / salsa** | **ItemTree**: "a simplified AST that only contains items". It is an "invalidation barrier": body edits leave it unchanged, so name resolution is not recomputed. **Early cutoff**: if a recomputed value equals the old one, "the propagation of invalidation stops". **Durability**: inputs carry a level, with one version counter per level. Standard-library files are durable; a user edit bumps only the volatile counter, which saved about 300 ms per edit. | Per-file *resolution summary* plus an equality cutoff. A durability tier for vendored, generated and SCIP-restored inputs. |
| **rust-analyzer AstIdMap** | Ids from kind + name + parent, with an index for duplicates. Parents are numbered before children, so adding a child does not move top-level ids. | The stable-id key (item 2). |
| **Bazel Skyframe** | Bottom-up invalidation of the reverse transitive closure. **Change pruning**: a node that recomputes to an equal value "resurrects" its dependents. Correctness depends on every input being a *registered* dependency; an "unregistered dependency" causes incorrect incremental builds. | The soundness discipline: everything the resolver reads from another file must flow through a recorded, hashed accessor. |
| **gopls v0.12+** | Separate compilation per package, with summaries in an on-disk cache. A change forces recompilation of dependants only "if it alters an import summary". A syntactic reference graph prunes packages that cannot be affected. | This is the design already planned for the go/types scope (README §4.6). The export-summary equality is early cutoff by another name. |
| **Sorbet** | The fast path deletes a file's old definitions and defines its new ones. Edits that change classes or modules take the slow path. Slow-path edits fell from 19% to 10%. | Even mature systems keep a conservative slow path for structural edits. Our "fall back to a full resolve past N rounds" (`maxAncestryRounds`) is the same honest choice. |
| **Glean (Meta)** | Facts are owned by **units** (for example files). References are owned by OR (A ∥ B); **derived facts by AND** (O1 && … && On). An incremental DB is stacked on the old one and *hides* changed units. Ownership adds about 7% to DB size. Caveat: derived facts in stacked DBs can lose an owner; incremental derivation on stacked DBs is not implemented. | The precise ownership model for resolver edges: an edge is AND-owned by the evidence file and every file whose summary its resolution read. That is the formal target that "dependency tracking by name" approximates. |
| **GitHub stack-graphs** | Every file is analysed "completely in isolation". Resolution happens at query time by path-finding over merged per-file graphs, so work is linear in changed files. | The extreme form: no stored cross-file edges at all. It does not fit, because GraphLume stores resolved edges, proof and reference outcomes that 31+ files query by SQL. Useful only as a framing: our per-file facts should not depend on other files. |
| **Kythe / SCIP** | Per-compilation-unit indexing; cross-unit links by symbol name (a VName or a SCIP symbol string), never by row id. | Joins by stable key, not by id (item 2). |

### (c) Alternatives

1. **Name-based selection plus stable ids, no hashing (the current plan, README §4).**
   - Rule 2 disappears for unchanged signatures; rule 3 plus the per-scope crossing stays.
   - Pro: small, and builds on code that exists.
   - Con: precision is limited by name collisions, for example common names like `get`.
2. **Per-file resolution-summary hash with early cutoff (salsa/Skyframe style), on top of option 1.**
   - Each file stores `summary_hash`: a hash of exactly what the resolver may read from it. That covers:
     - the complete `SymbolSignature`, including `Private` and `Trait`;
     - imports and re-exports;
     - the supertype list;
     - each fact family (routes, events, client calls, tables, config keys, infra units).
   - If a changed file's summary hash is equal, select **only that file** (rule 1) and skip rules 2-4 for it.
   - This is the sound form of Layer A. It is sound **only if** the summary is complete, which must be enforced mechanically:
     - a reflection test over `SymbolIndexEntry` and every fact-family row type;
     - the resolver reads other files only through a `registry` accessor whose returned fields are all covered by the hash (Skyframe's "registered dependency" rule).
3. **Recorded read sets (salsa-precise, Glean AND-ownership).**
   - While resolving file F, record every (name, scope) lookup and the set of candidate keys returned, then store it.
   - Re-resolve F only if a changed file's summary alters the answer to one of F's recorded lookups.
   - Pro: near-exact.
   - Con: storage of roughly 1 row per distinct lookup per file (a size of the same order as `symbol_references`), plus new write amplification.
   - The existing `idx_refs_name_binding` already gives the by-name half of this for free.

### (d) Recommendation

**Option 2 layered on option 1.** Option 3 only if `doctor --engine` shows that name collisions dominate fan-out.

Order:
1. Stable ids (item 2).
2. A complete `SymbolSignature`, with the failing test first (M8).
3. Store `summary_hash` per file in the same transaction as `ApplyFile`, then apply the cutoff. A body-only edit then selects exactly one file, which asserts the target of the pinned test `reresolve_equivalence_test.go:432-447` (2 → 1).
4. The per-scope crossing for name changes.
5. A durability tier: files under vendor, generated or third-party roots, and SCIP-restored facts, get a `durable` flag. A change to them bumps a run-level `durable_version` and takes the existing coarse path. This keeps the fine-grained machinery focused on hand-edited files.

Effort and risk:
- **Effort:** L in total (stable ids M, summary hash S-M, crossing M).
- **Risk:** medium. An incomplete summary is a silent equivalence bug, so the mechanical completeness test is non-negotiable.

**How to prove soundness:** the criterion is **Changed(full) ⊆ Selected(incremental)**, not "the digest matched once".
1. **Equivalence oracle.** After every incremental pass, the digest (edges + reference outcomes + side tables) must equal a full index of the same tree, with `Root` set so go/types and SCIP restore are on.
2. **Git-history replay** (differential). For each commit pair (c, c+1) of 3-5 real repositories including pulse: run incremental from c to c+1 and compare with full(c+1). Report the first diverging commit with a minimised diff.
3. **Selection-superset check.** Compute Changed = the set of files whose reference outcomes differ between full(c) and full(c+1). Assert Changed ⊆ Selected. Report precision = |Changed| / |Selected| per rule. This catches unsound skipping even when a lucky digest matches.
4. **Mutation fuzzing** with shrinking. Generate edits by class:
   - body-only;
   - rename;
   - change param count, return type, `private` or `static`;
   - add or remove a supertype;
   - add or remove an import;
   - add a same-name definition in a sibling directory (crossing 8 → 9 and 9 → 8);
   - move a project marker.

   Assert the oracle for each class. Body-only must also assert an equal `summary_hash` (metamorphic test).
5. **`doctor --engine`.** Run v1 and v2 selection side by side on a user repository; any v2 ⊄ v1 difference is reported before a default flips.

### (e) URLs

- https://rust-analyzer.github.io/blog/2023/07/24/durable-incrementality.html
- https://rust-analyzer.github.io/blog/2020/07/20/three-architectures-for-responsive-ide.html
- https://github.com/rust-lang/rust-analyzer/blob/master/crates/hir-def/src/item_tree.rs
- https://github.com/rust-lang/rust-analyzer/blob/master/crates/span/src/ast_id.rs
- https://bazel.build/reference/skyframe
- https://go.dev/blog/gopls-scalability
- https://blog.jez.io/making-sorbet-more-incremental/
- https://glean.software/docs/implementation/incrementality/
- https://github.blog/open-source/introducing-stack-graphs/ (redirects to blog.github.com)

---

## 2. Stable symbol identity: validating `(fqn, kind, owner, SymbolSignature.Key())`

### (a) Why it was set this way

The advocate's `(fqn, kind, ordinal)` is not unique: FQN is `path:name`, so two `save()` methods share it, and reordering re-points bindings. The ruling (README §3) added `owner` and the signature key, with ordinal only inside groups identical on all four.

### (b) How other tools key symbols

| Tool | Key | Overloads / duplicates | Signature in identity? |
|---|---|---|---|
| **SCIP** | `<scheme> <manager> <package> <version> <descriptor>+`. The descriptor chain is namespace `/`, type `#`, term `.`, method `name(disambiguator).`, parameter `(x)`, type parameter `[T]`, meta `:`, macro `!`. `local <id>` is used for document-local symbols. | `method(+1).` The method disambiguator is chosen by the indexer and is not specified. | No. It is an opaque tie-breaker only. |
| **Kythe VName** | `(signature, corpus, root, path, language)`. The signature is "opaque outside the analyzer" and only needs to distinguish nodes within a corpus. | Up to the analyzer; the example includes a parameter list. | Analyser's choice. |
| **LSIF monikers** | `scheme:identifier` plus `kind` (import, export, local), linked to package information. **[unverified in this pass: no primary page fetched]** | — | — |
| **rust-analyzer AstId** | `hash(kind, name, parent id)` plus an index among same-hash items. Parents are numbered breadth-first, so adding children does not move parent ids. | Index within the group. | **No.** Ids stay fixed "unless the set of items itself changes". |

Two things follow:
- Every system keys on a **containment path** (owner chain) plus kind and name.
- None puts the full signature in identity. The signature is at most a disambiguator for overloads.

### (c) Alternatives

1. **The ruled key `(fqn, kind, owner, Sig.Key())`.**
   - Sound.
   - Any signature change (one more parameter, a new return type) mints a new id. That cascades the inbound edges and resets the callers' references, exactly as today, for every signature edit.
   - This is acceptable, because a signature change must re-resolve those callers anyway. But it also drops their **proof** rows (compiler and SCIP edges into that symbol) until the next enrichment.
2. **Identity = (path, owner chain, kind, name, disambiguator); the signature is an attribute, matched in two passes.**
   - Pass 1: match exactly on identity plus `Sig.Key()`.
   - Pass 2: among the leftovers, match **1:1** groups on (path, owner chain, kind, name), keeping the id while the signature changes.
   - Groups that are n:m after pass 1 (overload sets that changed) fall back to delete plus insert **for that group only**.
   - Rule 3 still fires, because invalidation is driven by the signature diff (`changedNames`), not by the id. Callers are therefore re-resolved, and edges that no longer bind are removed by the file reset.
3. **A content-addressed id** (a hash of the normalised declaration text).
   - Rejected: any edit to a doc comment or modifier churns the id. This is the Sorbet "delete all then define all" model, without its slow path.

### (d) Recommendation

**Option 2**, which keeps the ruled key as the pass-1 matcher.

- **Store a `stable_key` TEXT column** in SCIP-descriptor style, for example `src/a.ts␟Repo#save(2).`. The disambiguator is the ordinal within the group, ordered by (`Sig.Key()`, start_line). Add `UNIQUE(index_run_id, file_id, stable_key)`.
  - The column is also the join key for SCIP reattribution. It replaces the (path, name, start line) join in `scipimport/import.go:609-731`, so proof survives line shifts.
- **Collision handling:**
  - Within a file, the ordinal makes the key unique by construction.
  - If an extractor bug still produces a duplicate, the UNIQUE constraint fails the **file's** transaction. The `ApplyFile` caller retries that file with delete-plus-insert semantics and logs it, rather than failing the pass.
- **Owner chain:** use the extractor's containment (class → method), not `namingHint`, so it is language-neutral.

**Effort:** M. **Risk:** medium (re-pointing bindings when the 1:1 match is wrong).

**Verification tests:**
- **Reorder:** swapping two same-name methods keeps both ids and no binding changes.
- **Overload:** adding an overload re-ids only that group.
- **Signature change:** the id is kept, callers are re-selected, and the digest equals full.
- **Rename:** delete plus insert.
- All mutation classes from item 1 under the oracle.

### (e) URLs

- https://github.com/sourcegraph/scip/blob/main/scip.proto (`Symbol` grammar comments)
- https://kythe.io/docs/kythe-storage.html
- https://github.com/rust-lang/rust-analyzer/blob/master/crates/span/src/ast_id.rs
- https://microsoft.github.io/language-server-protocol/specifications/lsif/0.6.0/specification/ (monikers) **[unverified: not fetched]**

---

## 3. RAM snapshot / sub-ms reads / RCU (deferred) and the mmap CSR alternative

### (a) Why we deferred

Reads are not the bottleneck: they answer in about 0.1 s. A heap snapshot costs about 87 MB for pulse and 500-770 MB at 300k files, and most tools read FTS, references and excerpts, not just the graph.

### (b) Research

- **SQLite mmap.** Mapped reads skip the kernel-to-user copy and share pages with the OS page cache, so N `serve` processes share one copy.
  - It is "mostly a benefit for queries": writes still go through `xWrite`.
  - Costs:
    - an I/O error becomes a signal (SIGBUS, a crash);
    - on Windows the file cannot be truncated, so a VACUUM or auto_vacuum shrink "fails silently";
    - cross-process sharing needs a unified buffer cache.
  - **Already on:** `mmap_size(268435456)` (`sqlite.go:178`). The compile-time cap is about 2 GiB on every shipped target (F3).
  - The hook's `FastReadOnly` open omits it on purpose (`sqlite.go:38-41`): mapping 256 MiB for one query is not free.
  - Whether WAL frames are read through mmap is not stated on sqlite.org/mmap.html. **[unverified]** My understanding is that the WAL is read with `xRead` and only `-shm` is mapped.
- **Go mmap options.**
  - `golang.org/x/exp/mmap` offers only `ReaderAt` (`At`, `ReadAt`, which copy). It gives no `[]byte` view, so it cannot back a zero-copy CSR. The pkg.go.dev page also warns the package "is not in the latest version of its module". **[unverified: whether it moved]**
  - `golang.org/x/sys` (already a dependency at v0.50.0) has `unix.Mmap`, and `windows.CreateFileMapping` plus `MapViewOfFile` (`zsyscall_windows.go:1872, 2940`). That is about 80 lines with a `[]byte` view via `unsafe.Slice`.
  - On Windows a mapped file cannot be deleted or replaced while mapped (F7), so CSR files must be generation-named (`graph.<run>.<seq>.csr`) and garbage-collected when no process maps them.

### (c) Alternatives

1. **Do nothing new; measure.**
   - The mmap win is already in place.
   - Profile handler time per tool class (G1 reworded) and find whether the time is in SQL execution, Go-side BFS, excerpt reads or JSON.
2. **A lazy, per-process heap adjacency cache keyed by `(run_id, mutation_seq)`.**
   - Only for graph-walk tools (impact, callers depth > 1, paths). Built on first use from the `(src_id, kind)` and `(dst_id, kind)` indexes; dropped when `mutation_seq` moves.
   - Pro: no file format and no cross-process consistency problem.
   - Con: per-process RAM (the objection to RCU), though bounded to edges only and built only when used.
3. **An immutable mmap CSR file** (`graph.<run>.<seq>.csr`) written at publish time.
   - Header: run id, `mutation_seq`, symbol-id → dense-index table, offsets, targets, edge kind and confidence bytes.
   - Readers check that the header equals the DB's current `mutation_seq`. On a mismatch they fall back to SQL for that call.
   - Pro: shared page cache across processes and sub-ms walks.
   - Con: a second representation that must be rebuilt on every publish (or per-file segments, see item 4); Windows GC complexity; SIGBUS on a truncated file (guard with size checks before mapping).

### (d) Recommendation

**Option 1 now, option 2 if walks dominate, option 3 only if option 2's memory fails a measured budget.**

**Effort:** 1 = S, 2 = M, 3 = L. **Risk:** option 3 high (consistency and Windows).

**Verification:**
- Per-tool p50 and p99 handler time, with 6 `serve` processes plus 1 writer (the G1 rewording).
- For option 3, a differential test: every graph tool answered from the CSR equals the SQL answer on the same `mutation_seq`, across the replay corpus.

### (e) URLs

- https://sqlite.org/mmap.html
- https://pkg.go.dev/golang.org/x/exp/mmap
- https://pkg.go.dev/golang.org/x/sys/windows#MapViewOfFile
- https://github.com/golang/go/issues/32088

---

## 4. CoW delta overlay (deferred): alternatives

### (a) Why we deferred

Go maps inside published snapshots race unless copied. The delta grows with fan-out, not edit size, and it needs stable ids first.

### (b) Research

- **Glean** stacks an incremental DB on the base and *hides* units (files) by an ownership bitmap. Its documented caveat is that derived facts in stacked DBs can be visible while their derivations are not, and incremental derivation is not implemented. Overlays of *derived* data are where the published design is incomplete.
- **SQLite WAL** is already a copy-on-write delta with snapshot isolation per read transaction.

### (c) Alternatives

1. **None: SQLite WAL is the overlay.** With stable ids (item 2) the WAL delta of a body edit is roughly one file's rows.
2. **Per-file CSR segments.** If the CSR from item 3 exists, regenerate only the segments for files whose edges changed, plus a small reverse index. Readers union base and segments, with Glean-style unit hiding by file id.
3. **Persistent immutable maps** (a HAMT) inside a daemon. This needs the daemon, a new dependency, and GC pressure.

### (d) Recommendation

**Option 1.** Revisit option 2 only together with item 3's option 3.

**Effort:** 0 / L / L. **Risk:** low / high / high.

**Verification:** WAL bytes per body edit before and after stable ids. The target is O(file), measured as a regression gate (G3 reworded).

### (e) URLs

- https://glean.software/docs/implementation/incrementality/

---

## 5. Sub-ms hooks via stat and a dirty set (rejected): cutting hook latency honestly

### (a) Why we rejected it

Process start is about 20 ms. Stat-only freshness is a downgrade from the content-hash check (`internal/hookindex/hookindex.go:161`: size + hash must match). The macOS dirty set can be 30 s stale.

### (b) Research

1. **Hook types (F1).**
   - `type: "http"` POSTs the event JSON to `url`. Headers can interpolate only env vars listed in `allowedEnvVars`. The response body uses the command-stdout schema. Non-2xx or a connection failure is a **non-blocking error**, which fits our fail-open design.
   - `type: "mcp_tool"` calls `server` / `tool` with `input` (supports `${tool_input.file_path}` substitution). The text output is parsed like stdout. `isError` is non-blocking unless `onFailure: "block"`.
   - The server "must be connected". `SessionStart` at launch and `Setup` skip `mcp_tool` hooks.
   - Admins can restrict URLs with `allowedHttpHookUrls`.
   - **[unverified]:**
     - that PreToolUse accepts `http` and `mcp_tool`: no restriction was found in the parts read, but the per-event matrix was not fully read;
     - whether the tool must appear in `tools/list` (which would cost agent tokens) or can be hidden.
2. **Binary start (F2).**
   - Of about 23 ms over the `/usr/bin/true` baseline, about 14 ms is `init`.
   - The largest are:

     | Package | Init time |
     |---|---|
     | modernc libc netdb | 6.6 ms |
     | `internal/parse` | 1.5 ms |
     | `internal/analyze/api` | 1.3 ms |
     | `analyze/licenses` | 1.0 ms |
     | `analyze/events` | 1.0 ms |

   - The hook links the whole CLI, so it pays for parsers and analyzers it never uses.
3. **The git racy-clean rule.**
   - Git trusts cached stat data (mode, mtime, ctime, uid, gid, ino, size) **except** when the file's mtime is not older than the index file's own mtime. Those "racily clean" entries are compared by content.
   - This is a known-sound way to skip hashing without trusting stat alone.
4. **The gopls forwarder** (`-remote=auto`). A thin forwarder still pays process start. It solves shared state, not start latency.

### (c) Alternatives

1. **An `mcp_tool` hook served by the running `graphlume serve`** (zero process start).
   - Add a `hook_pre_tool` tool that runs the same `hookrouter` decision and returns the stdout JSON.
   - Keep the `command` hook for clients without the MCP server connected. Do not register both for the same matcher, because both would run.
   - Inside `serve`, keep the content-hash check, made cheap by a **hash cache keyed (dev, ino, size, mtime_ns, ctime_ns)** with the git racy rule: a cached hash is trusted only if the file's mtime is older than the time the hash was taken by more than the filesystem's timestamp granularity; otherwise re-hash.
   - This is not stat-only freshness. It is git's rule.
2. **An `http` hook** to `serve --http` on loopback with a token in a header (`allowedEnvVars: ["GRAPHLUME_HOOK_TOKEN"]`).
   - Same benefit, but it needs a long-running HTTP listener per repository, which the stdio MCP deployment does not have.
   - It also interacts with the `/mcp/<token>` loopback guard (launch item 2).
3. **A slim `graphlume-hook` binary**, or build-tag the hook path so that parse and analyze `init` are not linked.
   - Expected saving about 5-8 ms (the parse/analyze inits). The netdb init (6.6 ms) stays while modernc libc is linked.
   - Pro: works everywhere. Con: a second release artefact.
   - Cheaper variant: move heavy `init()` tables in `internal/parse` and `internal/analyze/*` to `sync.OnceValue` lazily. Same binary, and it helps every command.

### (d) Recommendation

1. **Lazy `init`** in our own packages: S effort, low risk, helps every command.
2. **`mcp_tool` PreToolUse behind an opt-in `init --claude --hook=mcp`**, after a spike that confirms PreToolUse support and the `tools/list` cost. **Effort:** M. **Risk:** medium (it depends on the client and fails open).
3. Keep the hash check; add the racy-rule hash cache only inside `serve`, where the cache lives long enough to matter.

The target restated: `command` hook ≤ process start + 5 ms; `mcp_tool` hook ≤ 5 ms server-side p99.

**Verification:**
- `GODEBUG=inittrace=1` total init below 6 ms after lazy-init.
- Hook p50 and p99 over 1,000 synthetic PreToolUse events, for each of the two handler types.
- The racy test: write a file, index it, rewrite it within the same mtime second with the same size, and assert the hook answers "not known".

### (e) URLs

- https://code.claude.com/docs/en/hooks
- https://git-scm.com/docs/racy-git
- https://github.com/golang/tools/blob/master/gopls/doc/daemon.md

---

## 6. Lock-free audit ring (rejected): alternatives

### (a) Why we rejected it

A ring drops lines, and shared `O_APPEND` descriptors block rotation on Windows.

### (b) Research

- **Existing code (F4).** `internal/auditfile` already holds no descriptor open between lines.
  - Each line takes `audit.lock` (flock or LockFileEx, released by the OS on death).
  - Under the lock it opens, rotates if needed, writes and closes (`auditfile.go:177-200`).
  - It waits at most 500 ms, then drops and counts the line (`:152-170`).
  - A failed Windows rename (a reader holding the file) leaves the line in the current file.
- **POSIX `O_APPEND`.** The seek-to-end and the write are atomic with respect to other appenders on a local filesystem. `PIPE_BUF` (≥ 512 bytes) guarantees no interleaving **only for pipes and FIFOs**, not regular files. A short write can still split a large line. NFS does not honour `O_APPEND` atomically. **[unverified for this pass: from POSIX `write()`, not re-fetched]**
- **Windows.** Go maps `O_APPEND` to `FILE_APPEND_DATA` (`syscall_windows.go:393`) but opens without `FILE_SHARE_DELETE` (`:395`). A rename therefore fails while any handle is open.
- **slog.** `slog.JSONHandler` formats a record into a buffer and issues one `Write` per record under a mutex. Wrapping `auditfile.Writer` as the handler's `io.Writer` keeps one record = one locked line. **[unverified: read from memory of `log/slog/handler.go`, not re-checked]**

### (c) Alternatives

1. **Keep `auditfile` as is.** It is already lossless except on a 500 ms lock stall, and it counts drops.
2. **Add an in-process batcher in front of it.** A bounded channel (for example 4,096 lines) feeds one goroutine that takes the lock once per batch and writes all its lines. Tool calls no longer wait up to 500 ms. Overflow is counted, the same as today's drops.
3. **One file per process** (`audit.<pid>.<start>.jsonl`), merged at read time. No cross-process lock at all, but N files to rotate, prune and merge, and the readers (`graphlume audit`, the portal) must merge.

### (d) Recommendation

**Option 1, plus option 2** if `Dropped` > 0 or the audit write appears in tool p99. Option 3 only on measured lock contention.

**Effort:** S. **Risk:** low.

**Verification:**
- The existing `auditrotate_test.go`.
- A new test with 8 processes × 10k lines and rotation at 64 KiB: lines lost = `Dropped` total, and no line is split.
- A Windows CI job with a concurrent reader holding the file.

### (e) URLs

- https://pubs.opengroup.org/onlinepubs/9799919799/functions/write.html **[unverified: not fetched]**
- https://github.com/golang/go/issues/32088

---

## 7. Per-user daemon (deferred to last) and leader election

### (a) Why we deferred it

A second source of truth and execution mode; shared blast radius; macOS socket-path limits; Windows breakaway.

### (b) Research

- **The gopls daemon.**
  - A forwarder starts the daemon on demand. The daemon exits after 1 minute with no clients (`-remote.listen.timeout`). Clients share the cache "and fate".
  - The socket path is `<basename>-<6 hex of sha256(go tool buildid)>-daemon.<user>` in `$XDG_RUNTIME_DIR` or `os.TempDir()` (`gopls/internal/lsprpc/autostart_posix.go`). Keying on the **build id** makes a version handshake implicit: a different binary means a different daemon.
  - Ownership is checked by comparing the socket file's uid with the current uid. The code does not check the total path length.
- **macOS.** `sun_path` is 104 bytes **[unverified: from `<sys/un.h>`, not fetched]**. `$TMPDIR` (`/var/folders/xx/…/T/`, about 50 bytes) plus a short name fits; a path under the repository may not.
- **Windows.** Named pipes (`\\.\pipe\graphlume-<user-sid-hash>-<buildid>`) with a DACL restricted to the user SID. Go's `net` also supports AF_UNIX on Windows 10 1803+ **[unverified]**.
- **flock leases.**
  - `internal/acquire/fs/flock_unix.go` and `flock_windows.go` (`LockFileEx`) already give an OS-released, crash-safe exclusive lock. A lease is simply holding it for the process lifetime.
  - Weak on NFS (README M17).

### (c) Alternatives

1. **A writer-role lease only (the minimal safe step).**
   - Each `serve` tries `TryLock(.graphlume/writer.lease)` at start and then every 5 s or on `Invalidate`.
   - The holder runs the edit refresher and background resolves.
   - Followers never write. They record dirty hints (touch `reindex.pending`, or append to `resolve.backlog`, which already exists: `internal/pipeline/resolvebacklog.go`) and read SQLite directly.
   - The leader dies → the OS releases the lock → the next follower takes it within 5 s.
   - Disable on network filesystems (`netfs.go`): every process then behaves as today.
2. **gopls-style forwarder plus daemon**: shared caches and a single process; all the costs listed in README §2.7.
3. **Leader proxying of reads**: rejected in README §3.

### (d) Recommendation

**Option 1.** **Effort:** S-M. **Risk:** low: it degrades to today's behaviour when the lease cannot be taken.

If a daemon is ever built, copy gopls's build-id socket naming, uid check and idle timeout, and add peer credentials (`getpeereid`, `SO_PEERCRED`, `GetNamedPipeClientProcessId`).

**Verification:**
- With 6 `serve` processes on one repository, exactly one holds the lease (`doctor --locks` shows its holder).
- `kill -9` the leader: a new leader within 6 s, and no lost dirty path (a hint written during the gap is processed).
- A follower never opens a write transaction (assert with a `mutation_seq` writer-pid column or a trace).

### (e) URLs

- https://github.com/golang/tools/blob/master/gopls/doc/daemon.md
- https://github.com/golang/tools/blob/master/gopls/internal/lsprpc/autostart_posix.go
- https://learn.microsoft.com/windows/win32/ipc/named-pipe-security-and-access-rights **[unverified: not fetched]**

---

## 8. Root cause 6: "starvation causes 6.9% proof" (unproven). A measurement design

### (a) Why it is unproven

- Indexers run outside the lock. Only the import takes it, through `lockIndexRetrying`: 4 attempts × `indexLockWait` 30 s (`internal/cli/enrich.go:51, 355-368`; `internal/cli/indexlock.go:27`).
- Coverage is also capped by which indexers are installed (`compilerindex.go:273-274` installs nothing).
- 6.9% = 39,917 / 574,460 edges.

### (b) Hypotheses

| Hypothesis | Statement |
|---|---|
| H1 (starvation) | Imports fail or are delayed by lock contention, so proven edges are written late or never. |
| H0a (ceiling) | Coverage ≈ the share of edges in languages with an installed, succeeding indexer. |
| H0b (join loss) | Proof is computed but lost at import: line drift or the (path, name, line) join (`scipimport/import.go:609-731`). |
| H0c (churn) | Proof is imported, then wiped by `ReplaceFile` cascades (id churn) faster than it is re-imported. |

### (c) The measurement

1. **Instrument** (S, no behaviour change). For each import attempt, record to `enrich.log` and the state JSON:
   - start, lock wait in ms, outcome (`acquired`, `busy`), holder pid and command (`reindex.lock.pid`);
   - documents and edges pending, and edges written.

   Per project, record:
   - indexer present, exit status, documents produced;
   - occurrences matched versus unmatched at the join (H0b).
2. **Decompose coverage on pulse at one commit**, per language:

   | Quantity | Meaning |
   |---|---|
   | E_total | All edges |
   | E_lang_indexed | Edges in languages with an installed indexer |
   | E_ok | Edges in projects whose indexer succeeded |
   | E_matched | Edges the import joined |
   | E_proven_now | Edges proven in the DB |

   Ceiling = E_ok / E_total. If 6.9% ≈ ceiling, H1 is not the cause.
3. **A/B on the same commit and binary**, 3 runs each:
   - **A (quiesced):** no watch, no hooks, no `serve`.
   - **B (load):** replay a recorded agent edit trace (file and time pairs from `reindex.pending` history or the hook ledger) at the observed rate, with watch and 2 `serve` processes.
   - **C (load + unbounded wait):** B with `enrichLockRetries` set to effectively infinite (a debug env var).
4. **Churn check (H0c):** sample proven-edge count every 30 s during B. A sawtooth (rise after import, fall after edits) means proof is being wiped, not starved.

### (d) Decision rule

| Result | Conclusion |
|---|---|
| cov(A) − cov(B) ≥ 5 points, busy > 0 in B, and cov(C) ≈ cov(A) | H1 **proven** (lock). |
| cov(A) ≈ cov(B) ≈ ceiling | H1 **disproven**; the fix is indexer installation (launch item 7, `indexers list`). |
| Unmatched occurrences > 10% | H0b; the fix is the `stable_key` join (item 2). |
| Sawtooth | H0c; the fix is stable ids. |

**Effort:** S-M. **Risk:** none (measurement only). **Verification:** the numbers themselves, attached to the pulse baseline in step 1 of the plan.

### (e) URLs

None external. Repository evidence is cited inline.

---

## 9. Ticketed lock hand-off and fair scheduling

### (a) Why it is open

The plan adopts a ticketed hand-off (README §5.9; skeptic P5 conditions: liveness, maximum hold, aging, off on netfs) without a mechanism.

### (b) Research

- **Today, every layer is unfair:**
  - `reindex.lock` waiters poll `TryLock` every 25 ms (`editrefresh.go:412-430`). A holder that releases and re-acquires within 25 ms always wins.
  - SQLite's busy handler sleeps on an escalating schedule up to 100 ms, with no queue (F5).
  - Neither `flock` nor `LockFileEx` documents FIFO ordering for blocked waiters **[unverified: absence of a guarantee, from the man page and MSDN, not re-fetched]**. We use non-blocking `TryLock`, so nothing queues at all.
- **The liveness idea worth adopting.** A waiter can *hold a flock on its own ticket file*. The holder checks a ticket's liveness with `TryLock(ticket)`:
  - if that fails, the waiter is alive;
  - if it succeeds, the waiter is dead: remove the ticket.

  This replaces the pid, uid and argv identity check (skeptic P5.1) with the same OS-released lock primitive, and it works the same on Windows. No pid-reuse problem.

### (c) Alternatives

1. **Ticket files with flock liveness and cooperative yield.**
   - A waiter creates and locks `.graphlume/lock.waiters/<prio>-<unixnano>-<pid>`.
   - The holder checks the directory at each slice boundary (and at least every maximum-hold interval, for example 2 s for P0/P1 waiters). If a live ticket has priority ≥ the holder's effective priority, the holder releases and **does not re-acquire** until that ticket is gone or a grant timeout (for example 1 s) passes. That stops barging.
   - Waiters take the lock in (priority, time) order: each waiter proceeds only when it is the head of the live tickets.
   - Aging: effective priority = base − floor(wait / 30 s).
   - Pro: small; every writer joins.
   - Con: it relies on holders having slice boundaries (the bulk `runIndex`, `CommitRun` and an unbounded `drain` must declare a maximum hold).
2. **Fairness inside one process.** With the writer lease (item 7), most writes come from one process. A priority queue with aging in that process is trivially fair. Other processes (CLI `index`, `enrich` import) still need option 1, but contention falls to 2-3 parties.
3. **A bakery algorithm over files.** Correct in theory, but it needs atomic reads of other waiters' numbers. Weak on Windows and network filesystems. Not worth it.

### (d) Recommendation

**Option 2 first** (it arrives with item 7), **then option 1** for the remaining cross-process writers. Off on network filesystems. Short `busy_timeout` stays for hook and refresher reads; SQLite fairness becomes moot once writers serialise on `reindex.lock` first.

**Effort:** M. **Risk:** medium: a holder that never reaches a boundary defeats it, so assert a maximum hold in tests.

**Verification:**
- **Starvation test.** One writer loops (re-acquire immediately, 200 ms holds). A P1 importer must get the lock within one maximum hold + 50 ms, 100 of 100 times. Today's code should fail this, which is the failing test to write first.
- **Liveness test.** `kill -9` a waiter: its ticket is removed on the next check, and the next waiter proceeds.
- **Aging test.** A P2 waiter behind a stream of P1 waiters gets the lock within the aging bound.
- **Windows CI job.**

### (e) URLs

- https://www.sqlite.org/c3ref/busy_handler.html
- https://man7.org/linux/man-pages/man2/flock.2.html **[unverified: not fetched]**
- https://learn.microsoft.com/windows/win32/api/fileapi/nf-fileapi-lockfileex **[unverified: not fetched]**

---

## Summary table

| # | Item | Recommendation | Effort | Risk | Changes a ruling? |
|---|---|---|---|---|---|
| 1 | Invalidation | Stable ids + complete signature + **per-file summary-hash early cutoff** + per-scope crossing + durability tier; prove Changed(full) ⊆ Selected | L | Med | Adds the sound form of Layer A (cutoff on a complete summary hash) |
| 2 | Stable identity | Identity = path + owner chain + kind + name + disambiguator; signature as attribute; two-pass match; `stable_key` column used for the SCIP join | M | Med | Refines: the signature should not churn the id (F6) |
| 3 | Read path | Already mmapped (F3); measure, then a lazy per-process adjacency cache; CSR last | S/M/L | Low → High | Yes: "mmap_size alone" is already done |
| 4 | CoW overlay | None: the WAL is the overlay once ids are stable | 0 | Low | No |
| 5 | Hooks | Lazy `init`; opt-in **`mcp_tool` PreToolUse hook** served by `serve`; racy-git hash cache | S/M | Med | **Yes (F1, F2)** |
| 6 | Audit | Keep `auditfile` (already lock-open-write-close); add a batcher if `Dropped` > 0 | S | Low | Yes: per-process files are not needed (F4) |
| 7 | Daemon | flock writer lease only; followers write hints; gopls build-id naming if a daemon is ever built | S-M | Low | No |
| 8 | Root cause 6 | Instrument, decompose the ceiling, run A/B/C plus a churn check, with a stated decision rule | S-M | None | Pending data |
| 9 | Fairness | Fairness inside the lease holder first; ticket files with **flock-held liveness** and a no-barging grant | M | Med | Refines P5.1 (no pid check needed) |

### Item 5 spike result (W4 Task 33), 2026-12-03

**Not run live:** `claude` 2.1.89 is not logged in on this machine (`claude auth status`: `loggedIn: false`), so no session could be started. The four questions are unanswered by observation.
From the hooks documentation (read 2026-12-03, not observed): `PreToolUse` is a documented place for `mcp_tool` hooks (an unreadable MCP result there refuses the tool call; `SessionStart` at launch and `Setup` skip them). The documentation does not say what an unresolved `${...}` becomes, so Task 35's input filter (drop values starting `${`) stays required. Visibility of the tool in the model's context (question 4) is unknown, so Task 35 must register it under the hidden profile only. Tasks 35-36 therefore stay gated on a run by someone logged in.
