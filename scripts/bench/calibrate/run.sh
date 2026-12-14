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
#
# --allow-repo-build: scip-java (Java, Kotlin), rust-analyzer (Cargo build
# scripts) and scip-dotnet (MSBuild restore) run the repository's own build,
# which executes code from the repository (plugins, wrapper scripts, build.rs).
# This script passes the flag ONLY for corpus repositories whose language is
# java, kotlin, rust or csharp, on the
# disposable clones it makes under <work-dir>, never for any other repository or
# language, and it installs scip-java under <work-dir>/home. Do not copy that flag
# into anything that resolves code you have not pinned and reviewed. Java builds
# need Maven and a JDK 17 on PATH or in JAVA_HOME (JDK 25 breaks several of the
# pinned builds); export JAVA_HOME before running. A Java repository that scip-java cannot
# build yields no truth (the resolve still exits 0), so its evidence is empty and
# its language's cells may be held; check the Compiler line of the resolve output.

set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '3,29p' "${BASH_SOURCE[0]}" | sed 's|^# \{0,1\}||' >&2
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
while IFS=$'\t' read -r name url sha lang oracle; do
  if [ "$oracle" != 1 ]; then
    echo "skip $name: no compiler indexer for $lang (deterministic track only)" >&2
    continue
  fi
  allow=()
  case $lang in java | kotlin | rust | csharp) allow=(--allow-repo-build) ;; esac
  for side in h c; do
    dir=$work/$side/$name
    if [ ! -d "$dir/.git" ]; then
      git clone --quiet "$url" "$dir"
    fi
    git -C "$dir" checkout --quiet --detach "$sha"
  done
  (cd "$work/h/$name" && "$bin" init -q >/dev/null && "$bin" index --accuracy fast >/dev/null &&
    "$bin" resolve --accuracy fast --no-scip >/dev/null)
  # The image has the .NET 10 SDK; a repository's global.json may pin a newer one.
  if [ "$lang" = csharp ] && [ -f "$work/c/$name/global.json" ]; then
    rm -f "$work/c/$name/global.json"
  fi
  # A Gradle build that asks for a JDK 21 toolchain finds the one in the bench
  # image through a project-level property, in this disposable clone only.
  if [ -d /opt/jdk21 ] && [ -f "$work/c/$name/gradlew" ]; then
    printf '\norg.gradle.java.installations.paths=/opt/jdk21\n' >>"$work/c/$name/gradle.properties"
  fi
  # resolve installs nothing: without the indexer a language gets no compiler
  # truth, its resolve still exits 0 and every edge adjudicates as
  # unadjudicable. Install the pinned, digest-checked indexer first.
  if ! (cd "$work/c/$name" && "$bin" init -q >/dev/null && "$bin" index >/dev/null &&
    "$bin" indexers install --yes --managed-node ${allow[@]+"${allow[@]}"} >/dev/null &&
    "$bin" resolve --accuracy exact ${allow[@]+"${allow[@]}"} >/dev/null); then
    echo "skip $name: the exact resolve failed" >&2
    skipped+=("$name")
    continue
  fi
  (cd "$root" && go run ./scripts/bench/calibrate adjudicate -repo "$name" \
    -heuristic "$work/h/$name/.graphlume/index.db" -truth "$work/c/$name/.graphlume/index.db" \
    -out "$work/evidence/$name.json")
done < <(python3 -c 'import json,sys
d = json.load(open(sys.argv[1]))
for r in d["repos"]:
    print(r["name"], r["url"], r["sha"], r["language"], int(r["language"] in d["oracle"]), sep="\t")' "$corpus")

(cd "$root" && go run ./scripts/bench/calibrate table -evidence "$work/evidence" -corpus "$corpus" \
  -out internal/calibration/table_gen.go -changelog "$work/CHANGELOG.fragment" -date "$(date -u +%F)")
echo "skipped: ${skipped[*]:-none}"
echo "changelog entry: $work/CHANGELOG.fragment"
