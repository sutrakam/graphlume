#!/usr/bin/env bash
# planaudit-capture.sh: capture every INDEXED BY statement the test suite runs
# and regenerate the plan goldens in internal/store/testdata/planaudit.
# Runs the tests only; writes nothing outside a temp directory and that one
# testdata directory.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
cd "$here"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
GRAPHLUME_SQL_CAPTURE="$tmp" go test ./internal/... -count=1 >/dev/null || {
  echo "the test suite failed; captured queries may be incomplete" >&2
}
out=internal/store/testdata/planaudit
mkdir -p "$out"
cat "$tmp"/indexed-by-*.jsonl | LC_ALL=C sort -u > "$out/queries.jsonl"
echo "captured $(wc -l < "$out/queries.jsonl") distinct INDEXED BY statements"
GRAPHLUME_UPDATE_GOLDEN=1 go test ./internal/store/ -run 'TestIndexedBy' -count=1
echo "sites: $(wc -l < "$out/sites.golden"), not run by any test: $(wc -l < "$out/uncovered.golden")"
