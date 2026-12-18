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

Accuracy against the compiler:

```bash
(cd $BENCH_ROOT/repos/gitleaks && GOMODCACHE=$BENCH_ROOT/gomod GOPATH=$BENCH_ROOT/gopath $BENCH_ROOT/bin/oracle -dir . > $BENCH_ROOT/results/edges/oracle-gitleaks.tsv)
```

```bash
python3 scripts/bench-competitive/score.py $BENCH_ROOT/results/edges/oracle-gitleaks.tsv $BENCH_ROOT/results/edges/graphlume-resolve-gitleaks.tsv
```

## Files

| File | What it is |
|---|---|
| `setup.sh` | Clones the corpus at pinned commits, builds GraphLume and the oracle natively, installs the competitors (checksums verified where the vendor publishes them). |
| `bench.py` | The runner: suites `cold`, `incr`, `query`, `schema`, `crosslayer`, `edges`. |
| `mcpclient.py` | A stdio MCP client with a deadline on every read. |
| `oracle/main.go` | Prints the call edges `go/types` binds, as ground truth. |
| `score.py` | Precision, recall and F1 of a tool's call edges against the oracle. |

`crosslayer` reads `$BENCH_ROOT/results/crosslayer-truth.json`: hand-verified
questions, each with the files a correct answer must name. It is not generated;
keep the one from the last run or write a new one and verify every entry by
reading the source.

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
- The oracle covers calls inside declared functions. A call in a package-level
  variable initialiser is real but absent from it, and counts against a tool
  that reports it.
- GitNexus's `cypher` command stops writing to a pipe at 64 KiB, so its edges
  are read in pages of 300.
