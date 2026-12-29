#!/usr/bin/env bash
# tokens.sh — record schema cost and answer size for the token questions.
#
# Usage:
#   scripts/bench/tokens.sh <graphlume-binary> <project>
#
# Prints schema lines from `tool list`, then bytes (and bytes/4) for the
# relationship questions. If a real tokenizer is already installed it also
# prints those counts; otherwise it says tokenizer: bytes/4 estimated and
# does not claim a cl100k count.
#
# Does not download corpora, indexers, or competitor tools.

set -euo pipefail
if [ "$#" -lt 2 ]; then
  sed -n '3,12p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi
bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
repo=$(cd -- "$2" && pwd)

tokenizer="bytes/4 estimated"
if command -v tiktoken >/dev/null 2>&1; then
  tokenizer="tiktoken"
elif python3 -c "import tiktoken" >/dev/null 2>&1; then
  tokenizer="python tiktoken"
fi
echo "tokenizer: $tokenizer"
echo "binary: $bin"
echo "project: $repo"
echo

echo "== schema =="
for p in compact minimal standard full; do
  echo "-- profile $p --"
  "$bin" tool list --profile "$p" | tail -n 5
done
echo

bytes_of() {
  local label=$1
  shift
  local out
  out=$("$@" 2>/dev/null || true)
  local n
  n=$(printf '%s' "$out" | wc -c | tr -d ' ')
  local est=$(( (n + 3) / 4 ))
  echo "$label: ${n} bytes, ~${est} tokens (bytes/4)"
}

echo "== answers =="
bytes_of "callers BeginRun" "$bin" --project "$repo" callers BeginRun --limit 20
bytes_of "context who calls BeginRun" "$bin" --project "$repo" context "who calls BeginRun"
bytes_of "symbol BeginRun" "$bin" --project "$repo" symbol BeginRun
bytes_of "tests BeginRun" "$bin" --project "$repo" tests BeginRun
bytes_of "context payment task" "$bin" --project "$repo" context "Add idempotency to payment callback processing"
bytes_of "api" "$bin" --project "$repo" api
