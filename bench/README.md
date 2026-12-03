# graphlume-bench

Two tracks, one pinned image. Everything it measures is public: public
repositories pinned by commit, a pre-registered task set, and raw results.

## Deterministic track (no model)

`bench/run-deterministic.sh <graphlume-binary> <work-dir>` clones every
repository in `scripts/bench/calibrate/corpus.json` (20 public GitHub
repositories, five each in Go, TypeScript, Python and Java, pinned by sha),
then records per repository: `init`, cold `index`, `resolve`, a no-op `index`
(wall time and peak memory, via `bench/measure.py`), and warm MCP latency per
tool (p50/p95/p99, `scripts/bench/mcp-latency`). Precision per tier comes from
the same corpus through `scripts/bench/calibrate/run.sh` (judge: compiler).

Only public repositories are accepted: the script refuses any URL that is not
`https://github.com/...`.

## Agent track (real `claude -p` runs)

`bench/run-agent.sh <out-dir>` runs the task set in `benchmarks/agent/tasks`
under the rules fixed in `benchmarks/agent/PREREG.md` before any run: arms,
repeats, metrics, the decision rule and the analysis (task-clustered bootstrap,
`benchmarks/agent/analyze.py`). It needs `ANTHROPIC_API_KEY` and spends real
money: tasks × arms × repeats runs.

## Publication rules

- **Every row is published**, including tasks where control beats GraphLume,
  repositories where indexing fails, and slow steps. Nothing is dropped after
  the results are seen.
- **Competitors are anonymised.** Any arm that is not GraphLume's own
  (`control`, `gl-*`, `hook-*`) is published as `tool-A`, `tool-B`, ... through
  `bench/anonymise.py --map arms-private.json`. The map is never committed
  (`bench/.gitignore`).
- **No SWE-bench Verified.** Its maintainers withdrew it on 2026-02-23 over
  training-set contamination; a score on it says little. The task set here is
  smaller and pre-registered, and its repositories and commits are public.
- **Every figure carries its judge and n** (`docs/accuracy.md` §Method).

## Run it

```bash
docker build -f bench/Dockerfile -t graphlume-bench .
docker run --rm -v "$PWD/out:/out" graphlume-bench \
  bench/run-deterministic.sh /usr/local/bin/graphlume /out/det
docker run --rm -e ANTHROPIC_API_KEY -v "$PWD/out:/out" graphlume-bench \
  bench/run-agent.sh /out/agent --repeats 3
```

Without Docker, the scripts run the same way on macOS or Linux with Go 1.26,
Python 3 and git; the agent track also needs Claude Code on PATH.
