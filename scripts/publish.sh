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
#   4. refuse the export if it still refers to an excluded path, the private
#      module path, a personal or employer address, the private corpus, a
#      local absolute path (/Users/<name>, /home/<name>, /private/tmp/...)
#      or an AI-attribution line;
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
    -h|--help) sed -n '2,21p' "$0"; exit 0 ;;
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

from=github.com/sutrakam/graphlume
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
# The extractor-sources golden hashes source bytes, which the rename and the
# import re-sort just changed. This tree passed the check before the rename,
# so the export's golden is recomputed from the renamed sources.
(cd "$out" && GRAPHLUME_UPDATE_EXTRACTVER=1 go test -count=1 -run '^TestVersionsMoveWithTheExtractors$' ./internal/extractver/ >/dev/null) \
  || die "could not recompute the extractor-sources golden in the export"
# The registry and oracle digests are seeded with the module path, so the v7
# migration manifests (written by the private build) are resealed under the
# public one. The private tree proved the migration against them first.
(cd "$out" && GRAPHLUME_UPDATE_GOLDEN=1 go test -count=1 -run '^TestGoldenV7MigratesForward$' ./internal/pipeline/ >/dev/null) \
  || die "could not reseal the v7 migration manifests in the export"
# The package map is generated from the packages present, and the export
# leaves some out (Studio, maintainer tools), so it is regenerated here, before
# step 4 checks the export for paths it no longer has.
(cd "$out" && go test -count=1 -run '^TestPackageMapIsCurrent$' ./internal/archtest/ -update-package-map >/dev/null) \
  || die "could not regenerate the package map in the export"

# 4. Nothing private may remain.
# The GitHub username is public on purpose (the owner-only CI guard and
# CODEOWNERS name it); the private module path and repository are not.
leaks=$(cd "$out" && grep -rnI -i -e 'github.com/satyendrakumarsingh' -e 'satyendrakumarsingh/graphlume' -e 'mosambee' -e 'pinelabs' -e 'satyendra\.singh@' . 2>/dev/null || true)
[ -z "$leaks" ] || { printf '%s\n' "$leaks" | head -20 >&2; die "private names remain in the export (above)"; }
# Nothing published may point at a path the export leaves out: a link would
# be dead, and a test or script that reads one would fail in the public CI.
# A line that names a private path on purpose (a test's list of directories
# to skip when they exist) carries the marker "publish: private path" and is
# not counted; it reads nothing and links nowhere.
# llms-full.txt is generated into the docs site, not the tree, so only a link
# to it as a repository file dangles; naming it (the generator) does not.
dangling=$(cd "$out" && grep -rnI -e 'docs/verification/' -e 'docs/design/' -e 'docs/plans/' -e 'internal/studio' -e 'tests/studio' \
  -e "'internal', 'studio'" -e 'docs/superpowers' -e 'docs/rfc-review' -e 'architecture-and-implementation.md' \
  -e 'architecture-gtm' -e 'competitive-cto' -e 'RELEASE_READINESS' -e 'studio_gate' \
  -e 'scaling-challenges-for-architect-review' -e 'scripts/publish' -e 'scripts/pre-push.sh' -e 'scripts/importpr' \
  -e '](llms-full.txt' -e '](\.\./llms-full.txt' -e 'blob/main/llms-full.txt' -e 'sutrakam/graphlume/main/llms-full.txt' -e 'docs/reference/cli.md' \
  -e 'docs/alternatives.md' -e 'growth/messaging' -e 'benchmarks/agent' -e 'run_agent_eval' -e 'evals/agentic' \
  -e 'rc6-measure' -e 'rc6verdict' -e 'gopls-callers-compare' \
  --include='*.md' --include='*.go' --include='*.yml' --include='*.yaml' --include='*.txt' --include='*.sh' --include='*.py' \
  --include='*.ts' --include='*.js' . 2>/dev/null | grep -v 'publish: private path' || true)
if [ -n "$dangling" ]; then
  printf '%s\n' "$dangling" | head -30 >&2
  die "the export still refers to paths it leaves out (above): reword them in the repository, then publish again"
fi
# The private corpus GraphLume is measured on is not named in public.
leaks=$(cd "$out" && grep -rnIiw -e 'pulse' . 2>/dev/null || true)
[ -z "$leaks" ] || { printf '%s\n' "$leaks" | head -20 >&2; die "the private corpus is named in the export (above)"; }
# A local absolute path: a home directory under /Users or /home, or a macOS
# temporary directory. Each match is judged on its own (-o), so the
# placeholder names examples and tests use (/Users/you, /home/dev, the
# container's /home/graphlume) pass, and a real user name on the same line
# does not. A new placeholder goes in this list; a real name never does.
# Two test fixtures hold relative paths that only look absolute from their
# middle (./home/home.component, Features/Users/UserController.cs).
placeholders='you|me|u|x|a|alice|bob|dev|ci|deploy|someone|runner|graphlume|linuxbrew|user|username|USER|example'
leaks=$(cd "$out" && grep -rnoIE -e '/(Users|home)/[A-Za-z0-9][A-Za-z0-9._-]*' -e '/private/(tmp|var)/[A-Za-z0-9._-]+' -e '/var/folders/[A-Za-z0-9_+-]{2}/' . 2>/dev/null \
  | grep -vE ":/(Users|home)/($placeholders)\$|:/private/tmp/repo\$|:/home/home\.component\$|:/Users/UserController\.cs\$" || true)
[ -z "$leaks" ] || { printf '%s\n' "$leaks" | head -20 >&2; die "local absolute paths remain in the export (above)"; }
# Attribution to an AI tool, in a commit-style trailer or a byline.
leaks=$(cd "$out" && grep -rnIiE -e 'co-authored-by:.*(claude|anthropic|copilot|gpt|gemini|cursor|antigravity)' \
  -e 'noreply@anthropic\.com' -e 'generated (with|by) \[?claude' \
  -e '(built|written|generated|audited).{0,20}by:?[* ]*(antigravity|claude|chatgpt|copilot|gemini|an? ai)' \
  -e 'antigravity ai engine' . 2>/dev/null || true)
[ -z "$leaks" ] || { printf '%s\n' "$leaks" | head -20 >&2; die "AI attribution remains in the export (above)"; }

# 5. Build and vet; the full CI gate with --verify.
(cd "$out" && go build ./... && go vet ./...) || die "the export does not build or vet"
if [ "$verify" = 1 ]; then
  (cd "$out" && git init -q && git add -A && git -c user.name=publish -c user.email=publish@localhost commit -qm export && GRAPHLUME_LAST_RELEASE_REPO="$repo" bash scripts/ci-local.sh) \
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
