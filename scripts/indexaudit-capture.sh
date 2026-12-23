#!/usr/bin/env bash
# indexaudit-capture.sh: capture every statement the reader packages' tests run
# and regenerate internal/store/testdata/queryplans.txt, the input of
# TestEveryIndexIsUsed. Runs the tests only; writes nothing outside a temp
# directory and that one testdata file.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
cd "$here"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
pkgs=("$@")
if [ ${#pkgs[@]} -eq 0 ]; then
  pkgs=(./internal/registry/... ./internal/mcp/... ./internal/graph/...)
fi
GRAPHLUME_SQL_CAPTURE="$tmp" go test "${pkgs[@]}" -count=1 >/dev/null || {
  echo "the tests failed; captured statements may be incomplete" >&2
}
echo "captured $(cat "$tmp"/statements-*.jsonl | LC_ALL=C sort -u | wc -l) distinct statements"
GRAPHLUME_INDEXAUDIT_CAPTURE="$tmp" go test ./internal/store/ -run 'TestEveryIndexIsUsed' -count=1 -update || true
echo "recorded: $(grep -c '^### ' internal/store/testdata/queryplans.txt) statements"
