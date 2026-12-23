#!/usr/bin/env bash
#
# smoke-npm.sh — install the packed npm tarballs as a user would, offline, and
# run the command they install.
#
# Into an empty project, it installs the launcher and the platform package
# for this machine from the tarballs build-npm.sh wrote, with --offline so
# nothing is fetched (an install that tried to download a binary would fail
# here). Then it checks that:
#   - no package declares an install script;
#   - npm left the other platforms' optional packages out;
#   - `graphlume version`, through node_modules/.bin, prints <version>;
#   - the exit status of the binary comes back through the launcher.
#
# Usage:
#   scripts/release/smoke-npm.sh <version> <npm-out-dir>
set -euo pipefail

if [ "$#" -ne 2 ]; then
  sed -n '2,/^set -euo/p' "$0" | sed -e '$d' -e 's/^# \{0,1\}//'
  exit 2
fi
ver="${1#v}"
out="$(cd "$2" && pwd)"

case "$(node -p 'process.platform + "-" + process.arch')" in
  darwin-arm64|darwin-x64|linux-arm64|linux-x64|win32-arm64|win32-x64) target="$(node -p 'process.platform + "-" + process.arch')" ;;
  *) echo "smoke-npm: no package for this machine" >&2; exit 1 ;;
esac

main="$out/sutrakam-graphlume-${ver}.tgz"
plat="$out/sutrakam-graphlume-${target}-${ver}.tgz"
for f in "$main" "$plat"; do
  [ -f "$f" ] || { echo "smoke-npm: $f is missing" >&2; exit 1; }
done

# No package may run anything at install time.
while IFS= read -r f; do
  if tar -xOzf "$out/$f" package/package.json | jq -e '.scripts // {} | (has("preinstall") or has("install") or has("postinstall"))' >/dev/null; then
    echo "smoke-npm: $f declares an install script" >&2
    exit 1
  fi
done < "$out/NPM_PACKAGES"

proj="$(mktemp -d)"
trap 'rm -rf "$proj"' EXIT
cd "$proj"
printf '{ "name": "smoke", "version": "0.0.0", "private": true }\n' > package.json
# An empty cache of its own, as on a fresh runner: what installs here installs
# from the two tarballs alone.
npm install --offline --cache "$proj/.npm-cache" --no-audit --no-fund --loglevel=error "$plat" "$main" >/dev/null

for t in darwin-arm64 darwin-x64 linux-arm64 linux-x64 win32-arm64 win32-x64; do
  if [ "$t" != "$target" ] && [ -e "node_modules/@sutrakam/graphlume-$t" ]; then
    echo "smoke-npm: npm installed @sutrakam/graphlume-$t on $target" >&2
    exit 1
  fi
done

got="$(./node_modules/.bin/graphlume version)"
echo "$got"
case "$got" in
  "graphlume v${ver} "*) ;;
  *) echo "smoke-npm: wanted graphlume v${ver}, got: $got" >&2; exit 1 ;;
esac

rc=0
./node_modules/.bin/graphlume no-such-command >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || { echo "smoke-npm: a failing command exited 0 through the launcher" >&2; exit 1; }

echo "npm smoke OK: @sutrakam/graphlume ${ver} on ${target}"
