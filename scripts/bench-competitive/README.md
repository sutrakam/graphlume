# Competitive benchmark

Measures GraphLume against five other local code-graph MCP servers on five
public repositories. The last results are in `COMPETITIVE_BENCHMARK_REPORT.md`
at the repository root.

Everything the benchmark downloads or writes stays under `$BENCH_ROOT`
(default `/tmp/graphlume-competitive-bench`), with `HOME` pointed at
`$BENCH_ROOT/home` for every tool. Nothing here is a clone or a binary.

## Run it

```bash
scripts/bench-competitive/setup.sh
```

```bash
python3 scripts/bench-competitive/bench.py cold --tools graphlume,graphlume+resolve,cbm,codegraph,gitnexus,graphify,repowise
```

```bash
python3 scripts/bench-competitive/bench.py incr
```

```bash
python3 scripts/bench-competitive/bench.py query
```

```bash
python3 scripts/bench-competitive/bench.py schema
```

```bash
python3 scripts/bench-competitive/bench.py crosslayer
```

```bash
python3 scripts/bench-competitive/bench.py edges --tools graphlume,graphlume+resolve,cbm,codegraph,gitnexus,graphify --repos gitleaks,prometheus
```

Run the suites one at a time on an otherwise idle machine; `cold` must come
first, because `query`, `schema`, `crosslayer` and `edges` read the indexes it
leaves in `$BENCH_ROOT/work/cold/`. Results are JSON in `$BENCH_ROOT/results/`.

Accuracy against the compiler. `oracle` writes
`$BENCH_ROOT/results/edges/oracle-<repo>.tsv` for the repositories a compiler
is wired for (gitleaks and prometheus: Go; trpc: TypeScript; fastapi: Python);
`edges` writes each tool's call edges beside it; `score.py` compares the two.

```bash
python3 scripts/bench-competitive/bench.py oracle --repos gitleaks,prometheus,trpc,fastapi
```

```bash
python3 scripts/bench-competitive/bench.py edges --tools graphlume,graphlume+resolve --repos trpc,fastapi
```

```bash
python3 scripts/bench-competitive/score.py $BENCH_ROOT/results/edges/oracle-gitleaks.tsv $BENCH_ROOT/results/edges/graphlume-resolve-gitleaks.tsv
```

A call written in a function literal is attributed differently by the
oracles and by GraphLume. go/types names the named function the literal is
written in; GraphLume gives a route's inline handler a symbol of its own and
names that. The graphlume export carries, as a sixth column, the named
function around such a literal, and `score.py --literal-caller enclosing`
scores the edge under it. It is the default for the Go oracle, so the score
measures which function is called and not how a literal is named;
`--literal-caller as-is` scores the caller as written.

```bash
python3 scripts/bench-competitive/score.py $BENCH_ROOT/results/edges/oracle-trpc.tsv $BENCH_ROOT/results/edges/graphlume-trpc.tsv
```

Each oracle can also be run by hand on any repository:

```bash
(cd $BENCH_ROOT/repos/gitleaks && GOMODCACHE=$BENCH_ROOT/gomod GOPATH=$BENCH_ROOT/gopath $BENCH_ROOT/bin/oracle -dir . > oracle.tsv)
```

```bash
node scripts/bench-competitive/oracle-ts/oracle.mjs --dir /path/to/repo --ts $BENCH_ROOT/tools/ts-oracle/node_modules/typescript > oracle.tsv
```

```bash
$BENCH_ROOT/venvs/py-oracle/bin/python scripts/bench-competitive/oracle-py/oracle.py --dir /path/to/repo --langserver $BENCH_ROOT/tools/py-oracle/node_modules/pyright/langserver.index.js --python $BENCH_ROOT/venvs/py-oracle/bin/python > oracle.tsv
```

## Files

| File | What it is |
|---|---|
| `setup.sh` | Clones the corpus at pinned commits, builds GraphLume and the oracle natively, installs the competitors (checksums verified where the vendor publishes them). |
| `bench.py` | The runner: suites `cold`, `incr`, `query`, `schema`, `crosslayer`, `edges`, `oracle`. |
| `mcpclient.py` | A stdio MCP client with a deadline on every read. |
| `oracle/main.go` | Prints the call edges `go/types` binds in a Go module, as ground truth. |
| `oracle-ts/oracle.mjs` | The same rows for JavaScript and TypeScript, from the TypeScript compiler's type checker. |
| `oracle-py/oracle.py` | The same rows for Python, from pyright: its language server is asked for the definition of every call's callee. |
| `score.py` | Precision, recall and F1 of a tool's call edges against any of the three. |

`crosslayer` reads `$BENCH_ROOT/results/crosslayer-truth.json`: hand-verified
questions, each with the files a correct answer must name. It is not generated;
keep the one from the last run or write a new one and verify every entry by
reading the source.

## The three oracles

All three print `caller_file, caller_name, callee_file, callee_name, kind`,
tab-separated, with bare names and paths relative to the repository, for calls
whose callee is declared in the repository. `score.py` reads them alike:
recall is measured on `static` rows (one function with a body), and the other
kinds are credited to a tool that reports them without being required.

| | Go | TypeScript | Python |
|---|---|---|---|
| What binds the call | `go/types`, through `go/packages` | `tsc`'s checker: `getResolvedSignature`, then the callee's symbol | pyright: `textDocument/definition` at the callee's name, for every call `ast` finds |
| Projects | the module | every `tsconfig.json`, nearest first; files in none are read with default options | the repository root, with the interpreter given by `--python` |
| Kinds | `static`, `interface` | `static`, `interface` (a member or declaration with no body), `new` (callee is the class) | `static`, `new`, `dynamic` (pyright names several functions) |
| Caller | the enclosing declared function | the innermost enclosing named function, else `<module>` | the innermost enclosing `def`, else `<module>` |

pyright has no command that exports call resolution, which is why the Python
oracle drives its language server. The binding is the one its type checker
makes; only the enumeration of call sites is this script's.

What they cannot see, and what that does to a score:

- **Dynamic dispatch.** A call through a function value (a callback
  parameter, a handler stored in a map, `getattr`) has no declaration a
  compiler can name. It is absent from every oracle, so a tool that reports
  the real target is charged a false positive. A call through an interface
  (Go, TypeScript) is bound to the interface's member, not to the
  implementations; Python has no such row, and a call on a value typed as a
  base class is bound to the base's method.
- **Untyped values.** TypeScript's `any` and Python values pyright infers as
  `Unknown` (an unannotated parameter, a pytest fixture, the result of an
  uninstalled package's function) bind nothing. On fastapi 7,023 of 24,925
  call sites got no definition, 6,446 of them in `tests/`.
- **Decorators.** A decorated Python function is bound by name to its `def`,
  whatever the decorator returns. A call the framework makes because of a
  decorator or a marker (`@app.get`, `Depends(get_db)`, a pytest fixture
  parameter) is not a call expression and is absent; GraphLume's
  `Depends` edges therefore count against it on fastapi. TypeScript
  decorators and JSX elements are not read as calls either.
- **Re-exports.** Both checkers follow a re-export to the definition, so the
  callee file is where the function is written, not the barrel that
  re-exports it. An import the checker cannot resolve binds nothing: the
  TypeScript oracle resolves an unbuilt workspace package to its sources by
  the package's `exports` (with `dist/` read as `src/`), which is a rule of
  this script, not of the compiler, and a package outside that convention
  stays unresolved.
- **Constructors.** `new C()` and `C()` are `new` rows whose callee is the
  class. A tool that records construction as its own relationship and not as
  a call (GraphLume: INSTANTIATES) is neither credited nor charged for them.
- **Caller names.** Tools disagree about the caller of a call in a callback,
  a variable initialiser or a class body. The oracles name the innermost
  enclosing named function, so a call in a nested function belongs to the
  nested one, and a decorator expression or a parameter default
  (`@app.get("/")`, `= Depends(get_db)`) belongs to the scope the `def` is
  written in, usually `<module>`, because that is where Python evaluates it.
  A tool that gives such a call to the decorated function, or a nested
  function's call to the outer one, is charged a false positive and a miss
  for the same call. The strict score requires the oracle's caller;
  `callee_only` in `score.py`'s output drops the caller's name and scores
  (caller file, callee file, callee name). Read the two together: a large
  gap between them is a disagreement about callers, not about callees.
- **Independence.** GraphLume's `resolve` runs scip-typescript and
  scip-python when they are installed; they are built on the TypeScript
  compiler and on pyright. A `graphlume+resolve` score on trpc or fastapi
  measures how faithfully that proof was imported, not an independent
  agreement. The heuristic index (`graphlume`) shares nothing with the
  oracles.
- **Dependencies.** The TypeScript oracle is run on a copy of trpc with the
  dependencies of `packages/*` installed (`pnpm install --ignore-scripts`);
  the examples and the website are checked without theirs, so a call there on
  a value a third-party package returns is unbound.

## Rules the runner enforces

- **Caps.** 300 s per cold index, 120 s per incremental update, 60 s per MCP
  call (`BENCH_COLD_CAP`, `BENCH_INCR_CAP`, `BENCH_QUERY_CAP`). A run past its
  cap is killed with every process below it and recorded as `TIMEOUT`. Nothing
  is retried.
- **Isolation.** Each tool indexes its own fresh copy of a repository, so no
  tool sees another's index directory.
- **Cold means cold.** A tool's lingering daemon is stopped and an index it
  keeps outside the working copy is deleted before a cold run. Without this,
  codebase-memory-mcp (database under `~/.cache`, keyed by path) reports a
  no-op update as a cold build.
- **Memory.** Peak resident memory is the larger of `/usr/bin/time`'s figure
  and the summed resident memory of the whole process tree, sampled five times
  a second and followed by parent link, because some tools index in a worker
  that the timer does not account for.
- **No model.** API keys are removed from every tool's environment.

## Known limits

- Memory sampling at 5 Hz can miss a short peak; runs under about two seconds
  are the least reliable.
- `repowise update` works from commits. The incremental scenarios edit the
  working tree without committing, so it reports "Already up to date"; its
  incremental figures are not comparable.
- The Go oracle covers calls inside declared functions. A call in a
  package-level variable initialiser is real but absent from it, and counts
  against a tool that reports it.
- GitNexus's `cypher` command stops writing to a pipe at 64 KiB, so its edges
  are read in pages of 300.

## The language sweep (`langsweep.py`)

One public repository per language, measured on both of GraphLume's paths: the
tree-sitter index and the compiler path (`graphlume resolve`), with
codebase-memory-mcp indexed on the same copies. The repositories, their pinned
commits and the file extensions counted for each language are in
`langsweep-repos.tsv` (one row per repository; the first column is a group
name, so several runs can share the file).

```
export LANGSWEEP_ROOT=/tmp/graphlume-competitive-bench/langsweep
mkdir -p $LANGSWEEP_ROOT/bin
CGO_ENABLED=0 GOARCH=arm64 go build -tags "$(scripts/grammar-tags.sh)" \
    -o $LANGSWEEP_ROOT/bin/graphlume ./cmd/graphlume      # as a release is built
python3 scripts/bench-competitive/langsweep.py clone --group g1
python3 scripts/bench-competitive/langsweep.py run   --group g1    # A, B, C, D, E
python3 scripts/bench-competitive/langsweep.py table --group g1    # Markdown tables
```

It writes `$LANGSWEEP_ROOT/results-<group>/<repo>.json` (every figure),
`<repo>.log` (each command and its `/usr/bin/time -l` output),
`<repo>.resolve.json` (resolve's own report) and `<repo>.sample.txt` (the
spot-check sample with its source lines).

| step | what it measures |
|---|---|
| `ts` (A) | fresh copy, `graphlume index --full -q`: wall, peak RSS, load average, files indexed against files on disk, files not parsed cleanly, symbols by kind, references by resolution, edges by kind and confidence, and the call edges whose evidence line is outside their caller symbol |
| `cc` (B) | a second fresh copy, the same index, then `graphlume resolve --foreground --json` with no build consent: the indexer plan, wall, RSS, edges raised to exact, new exact edges, edges withdrawn, the same index statistics afterwards |
| `agree` (C) | the heuristic call edges of copy A against the compiler's call edges of copy B. The definitions are the docstring of `agreement()` and are stored in every result under `C_agreement.definition` |
| `sample` (D) | 25 call edges of the heuristic index and 10 definition lines of the source, drawn with `LANGSWEEP_SEED` (default 20261218). The script prints the lines; a person judges them |
| `cbm` (E) | codebase-memory-mcp cold index on a third copy (its database removed first), wall and RSS, its call edges, and a comparison at the level a tool with no call-site line can take part in |

Two more steps recompute from the copies already on disk without timing
anything again: `restat` (the index statistics of A and B) and `cbmedges`
(E's export and comparison).

What the sweep does not do: it installs no indexer, runs no build of a
repository (`resolve` is never given `--allow-repo-build`), and reaches no
network after the clone (`GOPROXY=off`, `npm_config_offline=true`,
`PIP_NO_INDEX=1`). A language whose compiler indexer is absent, or needs a
build, is recorded with resolve's own reason and has no step C figure. The
compiler indexers found on `PATH` run without the repository's dependencies
installed, which is the state resolve calls "degraded".

Limits of the sweep:

- codebase-memory-mcp runs one daemon per user account and refuses to start
  when a daemon with another cache directory is alive. Two sweeps on one
  machine therefore cannot run step E at the same time; the refusal is
  recorded as `ERROR(exit 1)` with the message in `<repo>.log`.
- Its CLI hands the work to that daemon, so the RSS recorded for it is the
  process tree sampled at 5 Hz, not one process's high-water mark.
- Step C's truth is what the compiler pass wrote into the index, not an
  independent oracle. Where the import itself is wrong, step C inherits it;
  the count of call edges outside their caller's line range is the check on
  that, and step D is the check that does not depend on either path.
