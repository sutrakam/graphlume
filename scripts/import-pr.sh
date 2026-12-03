#!/usr/bin/env bash
# import-pr.sh: bring a pull request from the public repository into this
# private one, keeping the contributor's author and Signed-off-by.
#
#   scripts/import-pr.sh <pr-number> [--repo sutrakam/graphlume]
#   scripts/import-pr.sh --patch FILE      (an mbox from git format-patch)
#
# It never pushes and never changes the current branch. Steps:
#   1. fetch the pull request as patches (gh pr diff --patch);
#   2. export HEAD with scripts/publish.sh and apply the patches there with
#      `git am -3 -s`, as the public repository holds them;
#   3. port each commit into a new branch in a temporary worktree
#      (scripts/importpr), with the commit's author, date and message;
#   4. build and vet the branch, export it again, and require every touched
#      file to equal the patched export.
# Then review the branch and merge it yourself.
set -euo pipefail

die() { printf 'import-pr: %s\n' "$*" >&2; exit 1; }

pr="" patch="" public="sutrakam/graphlume"
while [ $# -gt 0 ]; do
  case "$1" in
    --patch) patch="${2:-}"; shift 2 ;;
    --repo) public="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
    -*) die "unknown flag $1" ;;
    *) pr="$1"; shift ;;
  esac
done
[ -n "$pr" ] || [ -n "$patch" ] || die "usage: scripts/import-pr.sh <pr-number> | --patch FILE"

repo=$(git rev-parse --show-toplevel)
cd "$repo"
[ -z "$(git status --porcelain --untracked-files=no)" ] || die "commit or stash your changes first"

work=$(mktemp -d "${TMPDIR:-/tmp}/import-pr.XXXXXX")
cleanup() { git -C "$repo" worktree remove --force "$work/private" 2>/dev/null || true; rm -rf "$work"; }
trap cleanup EXIT

# 1. The patches.
if [ -n "$pr" ]; then
  gh pr diff "$pr" --repo "$public" --patch > "$work/pr.mbox" || die "could not fetch pull request $pr"
else
  cp "$patch" "$work/pr.mbox"
fi
[ -s "$work/pr.mbox" ] || die "the patch is empty"

# 2. The public view of HEAD, with the pull request applied.
bash scripts/publish.sh "$work/export" >/dev/null || die "scripts/publish.sh failed on HEAD"
git -C "$work/export" init -q
git -C "$work/export" add -A
git -C "$work/export" -c user.name=export -c user.email=export@localhost commit -qm base
base=$(git -C "$work/export" rev-parse HEAD)
me_name="$(git config user.name)"; me_email="$(git config user.email)"
git -C "$work/export" -c user.name="$me_name" -c user.email="$me_email" am -3 -s "$work/pr.mbox" \
  || die "the pull request does not apply to an export of HEAD; publish HEAD first or ask for a rebase"

# 3. Port commit by commit.
branch="import-pr-${pr:-patch}-$(date +%s)"
git worktree add -q -b "$branch" "$work/private" HEAD
for c in $(git -C "$work/export" rev-list --reverse "$base"..HEAD); do
  git -C "$work/export" diff --name-status --no-renames "$c^" "$c" > "$work/changes"
  rm -rf "$work/e1"; mkdir "$work/e1"
  git -C "$work/export" archive "$c" | tar -x -C "$work/e1"
  go run ./scripts/importpr -private "$work/private" -export-new "$work/e1" \
    -changes "$work/changes" -exclude scripts/publish-exclude.txt
  git -C "$work/export" log -1 --format=%B "$c" > "$work/msg"
  git -C "$work/private" add -A
  echo "import-pr: ---- full diff of $(git -C "$work/export" log -1 --format='%h %s' "$c") as it will be committed ----"
  git -C "$work/private" --no-pager diff --cached --no-color
  echo "import-pr: ---- end of diff ----"
  git -C "$work/private" -c user.name="$me_name" -c user.email="$me_email" commit -q \
    --author="$(git -C "$work/export" log -1 --format='%an <%ae>' "$c")" \
    --date="$(git -C "$work/export" log -1 --format=%aI "$c")" -F "$work/msg"
done

# 4. Prove it.
(cd "$work/private" && go build ./... && go vet ./...) || die "the imported branch does not build or vet"
(cd "$work/private" && bash scripts/publish.sh "$work/check" >/dev/null) || die "the imported branch does not export"
rm -rf "$work/e1"; mkdir "$work/e1"
git -C "$work/export" archive HEAD | tar -x -C "$work/e1"
git -C "$work/export" diff --name-only --no-renames "$base" HEAD | while IFS= read -r f; do
  if [ -e "$work/e1/$f" ] || [ -e "$work/check/$f" ]; then
    cmp -s "$work/e1/$f" "$work/check/$f" || die "after import, $f exports differently from the pull request (a reverse-rewrite bug)"
  fi
done
echo "import-pr: export matches the pull request for every touched file"
echo "import-pr: imported into branch $branch (not merged, nothing pushed)"
echo "  review:  git log --format='%h %an <%ae>%n%b' HEAD..$branch"
echo "  merge:   git merge --ff-only $branch"
