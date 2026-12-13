#!/usr/bin/env bash
#
# run-agent.sh — the agent track of graphlume-bench.
#
# Usage:
#   bench/run-agent.sh <out-dir> [--arms a,b,...] [--repeats N] [--model ID]
#
# Runs the pre-registered task set (benchmarks/agent/tasks, PREREG.md) through
# benchmarks/agent/run.sh, then benchmarks/agent/analyze.py for each arm
# against control. Needs one credential, ANTHROPIC_API_KEY (billed per call) or
# CLAUDE_CODE_OAUTH_TOKEN (a Claude subscription: `claude setup-token`, no
# per-call charge, usage limits apply), and graphlume on PATH. The mode used is
# written to <out-dir>/auth-mode. Every task is reported, including the ones control wins. Competitor
# arms, if any, are relabelled with anonymise.py before anything is published.
#
# Defaults: --arms control,gl-compact,gl-minimal,hook-A,hook-B --repeats 3.

set -euo pipefail

if [ "$#" -lt 1 ]; then
  sed -n '3,15p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
out=$1
shift
arms=control,gl-compact,gl-minimal,hook-A,hook-B
repeats=3
model=
while [ "$#" -gt 0 ]; do
  case $1 in
    --arms) arms=$2; shift 2 ;;
    --repeats) repeats=$2; shift 2 ;;
    --model) model=$2; shift 2 ;;
    *) echo "unknown flag $1" >&2; exit 2 ;;
  esac
done
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
agent=$here/../benchmarks/agent
if [ -n "${ANTHROPIC_API_KEY:-}" ] && [ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ]; then
  echo 'set ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN, not both' >&2; exit 2
fi
if [ -n "${CLAUDE_CODE_OAUTH_TOKEN:-}" ]; then auth_mode=subscription
elif [ -n "${ANTHROPIC_API_KEY:-}" ]; then auth_mode=api-key
else echo 'the agent track runs claude -p and needs ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN' >&2; exit 2
fi
mkdir -p "$out"
printf '%s\n' "$auth_mode" >"$out/auth-mode"

python3 "$agent/validate_tasks.py" "$agent/tasks"
extra=()
[ -n "$model" ] && extra=(--model "$model")
"$agent/run.sh" --tasks "$agent/tasks" --arms "$arms" --repeats "$repeats" --out "$out" "${extra[@]}"
IFS=, read -r -a list <<<"$arms"
for arm in "${list[@]}"; do
  [ "$arm" = control ] && continue
  python3 "$agent/analyze.py" "$out/results.jsonl" --baseline control --treatment "$arm" >"$out/analysis-$arm.txt"
  echo "== $arm"; cat "$out/analysis-$arm.txt"
done
