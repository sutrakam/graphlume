#!/usr/bin/env bash
# publish.sh: produce the public source tree (github.com/sutrakam/graphlume)
# from this repository's committed HEAD, and prove it before anything leaves
# the machine.
#
#   scripts/publish.sh <out-dir> [--verify] [--compare <public-checkout>]
#
# It never pushes, tags or talks to a remote. Steps:
#   1. export HEAD (committed files only; a dirty tree is refused);
#   2. drop the paths in scripts/publish-exclude.txt;
#   3. rename the module and repository path to github.com/sutrakam/graphlume
#      and let gofmt re-sort the imports that moves;
#   4. refuse the export if it still names an excluded path, the private
#      module path, or a personal or employer address;
#   5. build and vet it; with --verify, run scripts/ci-local.sh inside it,
#      the same gate as the public CI, and the VS Code extension's tests;
#   6. with --compare, summarise how it differs from a public checkout.
set -euo pipefail

die() { printf 'publish: %s\n' "$*" >&2; exit 1; }

out="" verify=0 compare=""
while [ $# -gt 0 ]; do
  case "$1" in
    --verify) verify=1 ;;
    --compare) shift; compare="${1:-}"; [ -n "$compare" ] || die "--compare needs a directory" ;;
    -h|--help) sed -n '2,18p' "$0"; exit 0 ;;
    -*) die "unknown flag $1" ;;
    *) [ -z "$out" ] || die "one output directory only"; out="$1" ;;
  esac
  shift
done
[ -n "$out" ] || die "usage: scripts/publish.sh <out-dir> [--verify] [--compare <public-checkout>]"

repo=$(git rev-parse --show-toplevel)
cd "$repo"
[ -z "$(git status --porcelain --untracked-files=no)" ] || die "commit or stash your changes first: the export is of HEAD"
[ ! -e "$out" ] || [ -z "$(ls -A "$out" 2>/dev/null)" ] || die "$out exists and is not empty"
mkdir -p "$out"
out=$(cd "$out" && pwd)
case "$out" in "$repo"|"$repo"/*) die "the output directory must be outside the repository" ;; esac

from=github.com/satyendrakumarsingh/graphlume
to=github.com/sutrakam/graphlume

printf 'publish: exporting %s\n' "$(git rev-parse --short HEAD)"
git archive HEAD | tar -x -C "$out"

# 2. Exclusions.
removed=0
while IFS= read -r line; do
  line="${line%%#*}"; line="$(printf '%s' "$line" | sed 's/[[:space:]]*$//')"
  [ -n "$line" ] || continue
  case "$line" in
    */) target="$out/${line%/}"; [ -e "$target" ] && { rm -rf "$target"; removed=$((removed+1)); } ;;
    *\*) for f in "$out"/${line}; do [ -e "$f" ] && { rm -rf "$f"; removed=$((removed+1)); }; done ;;
    *) target="$out/$line"; [ -e "$target" ] && { rm -rf "$target"; removed=$((removed+1)); } ;;
  esac
done < scripts/publish-exclude.txt
printf 'publish: left out %d paths\n' "$removed"

# 3. Module and repository path.
(cd "$out" && grep -rlI --exclude-dir=.git -e "$from" -e 'satyendrakumarsingh/graphlume' . 2>/dev/null | while IFS= read -r f; do
  sed -i.bak -e "s#$from#$to#g" -e 's#satyendrakumarsingh/graphlume#sutrakam/graphlume#g' "$f" && rm -f "$f.bak"
done)
(cd "$out" && find . -name '*.go' -not -path '*/testdata/*' -exec gofmt -w {} +)

# 4. Nothing private may remain.
# The GitHub username is public on purpose (the owner-only CI guard and
# CODEOWNERS name it); the private module path and repository are not.
leaks=$(cd "$out" && grep -rnI -i -e 'github.com/satyendrakumarsingh' -e 'satyendrakumarsingh/graphlume' -e 'mosambee' -e 'pinelabs' -e 'satyendra\.singh@' . 2>/dev/null || true)
[ -z "$leaks" ] || { printf '%s\n' "$leaks" | head -20 >&2; die "private names remain in the export (above)"; }
dangling=$(cd "$out" && grep -rnI -e 'docs/verification/' -e 'docs/design/' -e 'docs/plans/' -e 'internal/studio' -e 'tests/studio' -e 'llms-full.txt' \
  --include='*.md' --include='*.go' --include='*.yml' --include='*.yaml' --include='*.txt' --include='*.sh' --include='*.py' . 2>/dev/null || true)
if [ -n "$dangling" ]; then
  printf '%s\n' "$dangling" | head -30 >&2
  die "the export still refers to paths it leaves out (above): reword them in the repository, then publish again"
fi

# 5. Build and vet; the full CI gate with --verify.
(cd "$out" && go build ./... && go vet ./...) || die "the export does not build or vet"
if [ "$verify" = 1 ]; then
  (cd "$out" && git init -q && git add -A && git -c user.name=publish -c user.email=publish@localhost commit -qm export && bash scripts/ci-local.sh) \
    || die "scripts/ci-local.sh failed on the export"
  rm -rf "$out/.git"
  # The VS Code extension is not in ci.yml or the release; its tests run here.
  if command -v npm >/dev/null 2>&1; then
    (cd "$out/editors/vscode" && npm ci --ignore-scripts --no-audit --no-fund >/dev/null && npm test >/dev/null) \
      || die "the VS Code extension's tests failed on the export"
    rm -rf "$out/editors/vscode/node_modules" "$out/editors/vscode/out"
  else
    printf 'publish: npm not found, so the VS Code extension was not tested\n' >&2
  fi
fi

# 6. Compare.
if [ -n "$compare" ]; then
  printf 'publish: differences from %s\n' "$compare"
  diff -rq -x .git "$compare" "$out" | sed "s#$compare#public#; s#$out#export#" | sort | head -200 || true
fi

printf 'publish: ready in %s (nothing was pushed)\n' "$out"
