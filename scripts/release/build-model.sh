#!/usr/bin/env bash
# Puts the pinned semantic model where a release build embeds it
# (internal/semantic/builtin), for `go build -tags embedmodel`.
#
#   scripts/release/build-model.sh [--from FILE] [--out FILE]
#
# Without --from it downloads the upstream weights at the pinned commit from
# Hugging Face and converts them with scripts/release/semanticmodel, which is
# deterministic. With --from (or GRAPHLUME_MODEL_ASSET) it copies an asset
# built earlier. Either way the result must match the pin's size and SHA-256
# in internal/semantic/registry.go, or the script fails and leaves nothing.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$root"
from="${GRAPHLUME_MODEL_ASSET:-}"
out="internal/semantic/builtin/blink-code-16m-int8.glsm"
while [ $# -gt 0 ]; do
  case "$1" in
    --from) from="$2"; shift 2 ;;
    --out) out="$2"; shift 2 ;;
    -h|--help) sed -n '2,11p' "$0"; exit 0 ;;
    *) echo "build-model.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done

tool=(go run ./scripts/release/semanticmodel)
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

if [ -n "$from" ]; then
  cp "$from" "$tmp/asset.glsm"
else
  read -r repo commit < <("${tool[@]}" -upstream)
  mkdir -p "$tmp/in"
  for f in model.safetensors tokenizer.json config.json; do
    curl -fsSL --retry 3 -o "$tmp/in/$f" "https://huggingface.co/${repo}/resolve/${commit}/${f}"
  done
  "${tool[@]}" -in "$tmp/in" -out "$tmp/asset.glsm" >/dev/null
fi

"${tool[@]}" -check "$tmp/asset.glsm"
mkdir -p "$(dirname "$out")"
mv "$tmp/asset.glsm" "$out"
echo "model ready for -tags embedmodel: $out"
