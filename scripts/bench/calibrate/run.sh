#!/usr/bin/env bash
#
# run.sh — calibrate resolution tiers against compiler truth.
#
# Usage:
#   scripts/bench/calibrate/run.sh <graphlume-binary> <work-dir>
#
# For every repository in corpus.json it makes two clones of the pinned commit
# under <work-dir>: h/<name>, resolved with --accuracy fast --no-scip (the
# resolver's claims, never upgraded by a compiler), and c/<name>, resolved with
# --accuracy exact (the compiler's facts). It adjudicates one against the other
# into <work-dir>/evidence, then writes internal/calibration/table_gen.go and
# <work-dir>/CHANGELOG.fragment.
#
# HOME and GRAPHLUME_CONFIG_HOME point into <work-dir>, so nothing is written
# to your own ~/.graphlume or user config. Needs network (clones, indexers).
# A repository whose exact resolve fails is skipped and named; its language
# then has fewer repositories, and its cells may be held.

set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '3,18p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
  exit 2
fi

bin=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
mkdir -p "$2"
work=$(cd -- "$2" && pwd)
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(cd -- "$here/../../.." && pwd)
corpus=$here/corpus.json

# Keep Go's caches where they are: HOME moves, and go run must not refetch modules.
export GOCACHE=${GOCACHE:-$(go env GOCACHE)} GOMODCACHE=${GOMODCACHE:-$(go env GOMODCACHE)}
export HOME=$work/home GRAPHLUME_CONFIG_HOME=$work/config
mkdir -p "$HOME" "$GRAPHLUME_CONFIG_HOME" "$work/evidence" "$work/h" "$work/c"
cat >"$GRAPHLUME_CONFIG_HOME/config.yml" <<'YAML'
accuracy:
  indexers:
    provision: auto
YAML

echo "binary: $("$bin" version)"
skipped=()
while IFS=$'\t' read -r name url sha; do
  for side in h c; do
    dir=$work/$side/$name
    if [ ! -d "$dir/.git" ]; then
      git clone --quiet "$url" "$dir"
    fi
    git -C "$dir" checkout --quiet --detach "$sha"
  done
  (cd "$work/h/$name" && "$bin" init -q >/dev/null && "$bin" index --accuracy fast >/dev/null &&
    "$bin" resolve --accuracy fast --no-scip >/dev/null)
  if ! (cd "$work/c/$name" && "$bin" init -q >/dev/null && "$bin" index >/dev/null &&
    "$bin" resolve --accuracy exact >/dev/null); then
    echo "skip $name: the exact resolve failed" >&2
    skipped+=("$name")
    continue
  fi
  (cd "$root" && go run ./scripts/bench/calibrate adjudicate -repo "$name" \
    -heuristic "$work/h/$name/.graphlume/index.db" -truth "$work/c/$name/.graphlume/index.db" \
    -out "$work/evidence/$name.json")
done < <(python3 -c 'import json,sys
for r in json.load(open(sys.argv[1]))["repos"]:
    print(r["name"], r["url"], r["sha"], sep="\t")' "$corpus")

(cd "$root" && go run ./scripts/bench/calibrate table -evidence "$work/evidence" -corpus "$corpus" \
  -out internal/calibration/table_gen.go -changelog "$work/CHANGELOG.fragment" -date "$(date -u +%F)")
echo "skipped: ${skipped[*]:-none}"
echo "changelog entry: $work/CHANGELOG.fragment"
