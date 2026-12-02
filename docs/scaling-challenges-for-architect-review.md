# GraphLume: scaling and update-path challenges, for architect review

Status: open problem statement, 2026-12-02. Not a design. It lists what is
broken, the evidence, the constraints, and the questions we want an outside
architect to answer.

## 1. What GraphLume is (one paragraph)

A pure-Go (`CGO_ENABLED=0`) CLI that indexes a repository into one SQLite file
(`.graphlume/index.db`, WAL mode) holding files, symbols, references and
resolved edges (call graph with a confidence per edge), plus FTS5 text search.
AI coding agents query it over MCP (`graphlume serve`). Updates arrive from git
hooks, a file watcher, and an agent-side "refresh before answering" check.
Compiler indexers (SCIP, go/types) add proven edges in the background
("enrichment"). One index per repository; many repositories per machine.

## 2. The failing case: the "pulse" repository

| Fact | Value |
|---|---|
| Files indexed | 33,428 (18,730 code, 2,635 config/infra, 1,934 docs) |
| Symbols / relationships | 373,101 / 574,460 (39,917 compiler-proven = 6.9%) |
| References | 2.1M rows (538k resolved, 462k ambiguous, 1.08M unresolved) |
| `index.db` / WAL | 1.6 GB / 200 MB |
| Read latency | a search answers in 0.1 s. Reads are not the problem |
| Pending change set | 1,554 untracked files (a new `agent/` tree), 8 modified, 1 deleted |
| Auto-index history | 12 passes since 14:35, **0 successes**, each ended at the 5-minute cap (304 s) with `context deadline exceeded` in `reset resolutions: edges` or `heuristic inheritance` |
| Unbounded incremental update (no cap) | still running after **21 minutes** when stopped; single core (106% CPU) |
| For comparison, a full build | about 300 files/s on a 3,370-file repo (init: 11 s) |
| Background processes | 6 `serve` processes on this one repo, plus hooks and enrichment |

Consequences seen by users: agents report "GraphLume timed out" and fall back
to grep; enrichment fails with `busy: another index is running`; the index is
stale for hours; compiler proof stays at 6.9%.

## 3. Challenges

### C1. An update is one unit of work with no durable progress
A pass is: diff the tree, parse and write each changed file, plan and run
re-resolution of every reference that might rebind, type-check Go, restore
cached compiler proof, bind tables and config. If the time cap hits during
re-resolution, the next trigger recomputes the same work from nothing. Hooks
fire every few minutes, so a repo whose delta needs more than the cap never
converges. *Question: what is the right unit of durable progress (file, batch,
reference, edge) and how is "what remains" recorded so it survives a crash?*

### C2. Incremental is slower than a full rebuild, per file
Incremental runs at roughly 2 files/s on pulse (about 0.5 s/file, serial);
a full build runs at about 300 files/s with a worker pool. Past a modest
change size, rebuilding is cheaper than updating. *Question: what is the cost
model and the crossover rule? Should a large delta build a new run beside the
old one and swap atomically (readers never blocked), and what does it do with
cached compiler proof and enrichment state?*

### C3. Re-resolve selection can balloon
Which unchanged files must be re-resolved when something changes is decided by
rules (pending references, changed definition names, importers, project
markers, layout tokens). Found so far:
- a changed configuration key (`mcpServers`) matched every source file that
  contained the word: 67 Go files and a whole-module type check, 15 s
  (fixed, commit `47d53ce`);
- adding or deleting a project marker (`pyrightconfig.json`) selects the whole
  subtree and every file naming any symbol in it;
- name-based selection is textual and over-approximates; a common name
  (`get`, `id`, `Open`) selects thousands of files.
*Question: how should "what can this change affect" be bounded soundly
(provably sufficient) yet cheaply? Is name-based invalidation the right
mechanism, or should dependency edges be materialised?*

### C4. Write amplification in SQLite
`edges` carries 7 indexes plus a UNIQUE constraint; deleting and re-adding
100,000 edges touches 8 B-trees each. FTS5 maintenance appears under
`ReplaceFile` in profiles. The WAL grows to 200 MB because long-lived `serve`
read transactions block checkpoints. *Question: schema and index strategy for
a write-heavy, read-mostly graph (drop secondary indexes during bulk work and
rebuild? partition edges per file so replacing a file is one range delete?
separate hot and cold data?)*

### C5. Single writer, coarse advisory lock
One file lock (`reindex.lock`) is held for a whole pass. Waiters: the agent
refresh check (2 s), hooks (5 s), enrichment (30 s), the watcher (2 min),
`index` (long). Past the wait they give up and answer stale or fail. SQLite
allows one writer, so true lock-freedom is not available; the question is how
to make the writer short and fair. *Question: batch size, lock hand-off
between slices, queue vs. lock, and priorities (an agent's edit of one file
should preempt a bulk drain).*

### C6. Serial pipeline
Parsing, analysis (event extraction, shell, API, config) and SQLite writes run
one file at a time on one core in the incremental path. A parse-ahead worker
pool is being added (writes stay ordered and single-threaded). *Question:
where should the parallel/serial boundary be, and how does memory stay
bounded?*

### C7. Reads must stay consistent while the graph is partially updated
Incremental updates mutate the live run in place; a half-applied change means
edges may point at stale resolutions. Today this is "atomic per file", not per
pass. *Question: what consistency do agents need (snapshot isolation per
query? an explicit "pending N files" flag on every answer?) and what does it
cost?*

### C8. Compiler enrichment and incremental updates interact badly
SCIP/go-type proof is slow to produce (minutes) and is invalidated by file
replacement; incremental restores cached proof for changed files. Enrichment
runs detached and needs the same writer lock, so it starves when updates
fail. Proof stays at 6.9% on pulse. *Question: how should proof be stored so a
file replacement invalidates only what it must, and how should enrichment be
scheduled against updates?*

### C9. Many indexes on one machine
Each repository has its own database, lock, `serve` processes, hooks and
enrichers, with no machine-level coordinator. Ten large repos means ten
independent background workloads competing for one disk and CPU, plus idle
`serve` processes (six on pulse). *Question: a per-user daemon that owns all
indexing and schedules it globally, versus per-repo processes with a
machine-wide token/limit? How do agents find and reuse a server?*

### C10. Scale targets are undefined
We have a failing 33k-file repository and no stated target. A monorepo 5-10x
larger is 170k-330k files, 3-6M relationships, a 10-16 GB database. *Question:
what are the right targets (time to first index, update latency at p50/p99,
memory ceiling, disk footprint), and what architecture meets them? Is SQLite
still the right store at that size (we believe so for the current bottlenecks,
which are algorithmic, but we want it challenged)?*

### C11. Trigger storms and deltas that are not edits
Branch switches, large merges, generated or vendored trees appearing, and
formatters touching thousands of files produce deltas that are not edits.
Hooks fire per event with no coalescing beyond a boolean "pending" flag.
*Question: coalescing, debouncing and recognising bulk events (git HEAD
change vs. working-tree edit).*

### C12. Observability of an update
When a pass fails or yields, the user sees a log line. There is no progress
estimate, no ETA, no "N files remain" in `status` for a background drain, and
no way to see why a pass chose to re-resolve N files. *Question: what the
status model and traces should expose so a stuck update is diagnosable in one
command.*

## 4. Constraints (non-negotiable unless the architect argues otherwise)

- Pure Go, `CGO_ENABLED=0`, cross-compiles to macOS/Linux/Windows (no CGO,
  therefore no DuckDB or native RocksDB).
- Zero-install, single binary; no server process required for basic use.
- Local-first: nothing leaves the machine.
- Existing indexes must keep working (schema migrations, not rebuilds).
- Every relationship carries a confidence and evidence; the update path must
  not silently downgrade proven edges.

## 5. What is already done or in progress (so it is not redone)

- Config keys no longer drive re-resolve selection (`47d53ce`).
- Spinners and progress text on silent commands (`392f1ed`, `0869637`).
- In progress, uncommitted: time-sliced update (batches of 100 files, 30 s
  budget, lock released between slices, remaining count reported); parse-ahead
  workers; a change-size threshold that falls back to a full rebuild; a
  per-step cap on re-resolve with a durable backlog file.

## 6. What we want back from the architect

1. A cost model and the update-vs-rebuild rule (C2).
2. A sound, bounded invalidation scheme (C3).
3. A consistency and concurrency model for readers, the writer, and enrichment
   (C5, C7, C8).
4. A machine-level design for many indexes (C9).
5. Stated scale targets and the evidence needed to hold us to them (C10).
6. A schema and index plan for write amplification (C4).
7. A migration plan that keeps existing indexes valid.

## 7. Data we can supply

The pulse index (1.6 GB) can be cloned for experiments; profiles
(`--trace-file`, `sample`) and `auto-index.log` are available; the repository
is `github.com/satyendrakumarsingh/graphlume`.
