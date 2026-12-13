#!/usr/bin/env bash
# ==============================================================================
# The paired agent eval: real `claude -p` runs, every task in every arm.
#
# Usage:
#   benchmarks/agent/run.sh --tasks DIR --arms a,b[,c...] --repeats N --out DIR \
#       [--model ID] [--max-turns N] [--seed N] [--claude PATH] [--timeout SECONDS]
#
# For each (task, arm, repeat), in an order shuffled once with --seed:
#   1. a fresh clone of the task's repository at its pinned sha, in a temp dir;
#   2. for an arm with a GraphLume profile: init, index, resolve --accuracy fast;
#      for hook-B also read_rewrite = "targeted" in .graphlume/pipeline.toml;
#   3. claude -p with --strict-mcp-config, --setting-sources project,local and
#      the arm's settings (hooks) and MCP config; the graphlume CLI is blocked
#      through Bash in EVERY arm (block-cli.py), and blocks are counted;
#   4. the transcript summarised (parse_stream.py) and scored (score.py), one
#      JSON line appended to OUT/results.jsonl.
# A run still going after --timeout seconds (default 1800) is killed with its
# whole process group (with-timeout.py, python3 only) and recorded with
# exit_code 124 and errored 1.
# Transcripts are kept in OUT/runs/. Nothing in your checkout is touched.
#
# Run it inside the graphlume-bench container (bench/Dockerfile), with exactly
# one credential set: ANTHROPIC_API_KEY (billed per call) or
# CLAUDE_CODE_OAUTH_TOKEN (a Claude subscription, from `claude setup-token`;
# runs count against the plan's usage limits, not money). Both set is refused,
# so a run is never billed by accident. It refuses to run outside the container
# (set GRAPHLUME_BENCH_CONTAINER=1 to override knowingly). The child claude gets
# a minimal environment (PATH, HOME, TMPDIR, the one credential, GOPATH,
# GOCACHE, GOFLAGS, CLAUDE_PROJECT_DIR), so no other secret is inherited, and
# Bash is scoped to go build/vet/test, git diff/status/log and read-only
# listing. With an API key it spends real money: tasks x arms x repeats runs.
# Analyse with:  benchmarks/agent/analyze.py OUT/results.jsonl --baseline A --treatment B
# Requires git, python3, claude, and graphlume on PATH for GraphLume arms.
# ==============================================================================
set -euo pipefail

[[ -f /.dockerenv || -n "${GRAPHLUME_BENCH_CONTAINER:-}" ]] || {
  echo 'run inside the bench container (set GRAPHLUME_BENCH_CONTAINER=1 to override knowingly)' >&2; exit 2; }

# Exactly one credential reaches the child claude (PREREG amendment 2026-12-13).
if [[ -n "${ANTHROPIC_API_KEY:-}" && -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ]]; then
  echo 'set ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN, not both' >&2; exit 2
fi
if [[ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ]]; then
  AUTH=(CLAUDE_CODE_OAUTH_TOKEN="$CLAUDE_CODE_OAUTH_TOKEN"); AUTH_MODE=subscription
else
  AUTH=(ANTHROPIC_API_KEY="${ANTHROPIC_API_KEY:-}"); AUTH_MODE=api-key
fi

BENCH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TASKS="" ARMS="" REPEATS=5 OUT="" MODEL="" MAXTURNS=40 SEED=1 TIMEOUT=1800 CLAUDE="${CLAUDE:-claude}"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --tasks) TASKS="$2"; shift 2 ;;
    --arms) ARMS="$2"; shift 2 ;;
    --repeats) REPEATS="$2"; shift 2 ;;
    --out) OUT="$2"; shift 2 ;;
    --model) MODEL="$2"; shift 2 ;;
    --max-turns) MAXTURNS="$2"; shift 2 ;;
    --seed) SEED="$2"; shift 2 ;;
    --claude) CLAUDE="$2"; shift 2 ;;
    --timeout) TIMEOUT="$2"; shift 2 ;;
    *) sed -n '3,25p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2; exit 2 ;;
  esac
done
[[ -n "$TASKS" && -n "$ARMS" && -n "$OUT" ]] || { echo "need --tasks, --arms and --out" >&2; exit 2; }
mkdir -p "$OUT/runs"
CACHE="$OUT/cache"; mkdir -p "$CACHE"

# The schedule: every (task, arm, repeat), shuffled once, reproducibly.
SCHEDULE="$(python3 - "$TASKS" "$ARMS" "$REPEATS" "$SEED" <<'PY'
import glob, os, random, sys
tasks = sorted(glob.glob(os.path.join(sys.argv[1], "*.json")))
arms = sys.argv[2].split(",")
runs = [(t, a, r) for t in tasks for a in arms for r in range(int(sys.argv[3]))]
random.Random(int(sys.argv[4])).shuffle(runs)
for t, a, r in runs:
    print(t, a, r)
PY
)"

while read -r TASK ARM REP; do
  [[ -n "$TASK" ]] || continue
  ID="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["id"])' "$TASK")"
  URL="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["repo"])' "$TASK")"
  SHA="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["sha"])' "$TASK")"
  PROMPT="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["prompt"])' "$TASK")"
  ARMFILE="$BENCH/arms/$ARM.json"
  [[ -f "$ARMFILE" ]] || { echo "no arm $ARM" >&2; exit 2; }
  RUN="$OUT/runs/$ID.$ARM.$REP"; mkdir -p "$RUN"
  echo "==> $ID $ARM #$REP" >&2

  # 1. a fresh clone at the pinned sha (one mirror per repository, cached)
  MIRROR="$CACHE/$(echo "$URL" | tr -c 'A-Za-z0-9' '_')"
  [[ -d "$MIRROR" ]] || git clone --quiet --mirror "$URL" "$MIRROR"
  W="$(mktemp -d "${TMPDIR:-/tmp}/glbench-XXXXXX")/repo"
  git clone --quiet "$MIRROR" "$W"
  git -C "$W" checkout --quiet "$SHA"

  # 2. the index, for an arm that serves GraphLume
  PROFILE="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("profile",""))' "$ARMFILE")"
  if [[ -n "$PROFILE" ]]; then
    (cd "$W" && graphlume init >/dev/null && graphlume index >/dev/null && graphlume resolve --accuracy fast >/dev/null)
    if [[ "$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("read_rewrite",""))' "$ARMFILE")" == "targeted" ]]; then
      printf 'read_rewrite = "targeted"\n' >> "$W/.graphlume/pipeline.toml"
    fi
  fi

  # 3. the run
  read -r SETTINGS MCP < <(python3 "$BENCH/settings.py" "$ARMFILE" "$BENCH" "$W" "$RUN")
  START=$(date +%s)
  (cd "$W" && python3 "$BENCH/with-timeout.py" "$TIMEOUT" env -i PATH="$PATH" HOME="$HOME" TMPDIR="${TMPDIR:-/tmp}" "${AUTH[@]}" \
      ${GOPATH:+GOPATH="$GOPATH"} ${GOCACHE:+GOCACHE="$GOCACHE"} ${GOFLAGS:+GOFLAGS="$GOFLAGS"} ${STUB_ANSWER:+STUB_ANSWER="$STUB_ANSWER"} ${STUB_SLEEP:+STUB_SLEEP="$STUB_SLEEP"} \
      CLAUDE_PROJECT_DIR="$W" "$CLAUDE" -p "$PROMPT" --output-format stream-json --verbose \
      --strict-mcp-config --mcp-config "$MCP" --settings "$SETTINGS" --setting-sources project,local \
      --permission-mode acceptEdits --allowedTools "Read,Grep,Glob,Edit,Write,Bash(go build:*),Bash(go vet:*),Bash(go test:*),Bash(git diff:*),Bash(git status:*),Bash(git log:*),Bash(ls:*),mcp__graphlume__*" \
      --max-turns "$MAXTURNS" --no-session-persistence ${MODEL:+--model "$MODEL"} \
      > "$RUN/transcript.jsonl" 2> "$RUN/stderr.log") && RC=0 || RC=$?
  WALL=$(( $(date +%s) - START ))

  # 4. summary and score
  python3 "$BENCH/parse_stream.py" "$RUN/transcript.jsonl" > "$RUN/summary.json"
  python3 "$BENCH/score.py" "$TASK" "$W" "$RUN/summary.json" "$ARM" "$REP" "$RC" \
    | python3 -c 'import json,sys;r=json.loads(sys.stdin.read());r["wall_s"]=int(sys.argv[1]);print(json.dumps(r))' "$WALL" \
    >> "$OUT/results.jsonl"
  git -C "$W" diff > "$RUN/diff.patch" || true
  rm -rf "$(dirname "$W")"
done <<< "$SCHEDULE"
echo "==> results in $OUT/results.jsonl" >&2
