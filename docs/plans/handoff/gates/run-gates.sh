#!/usr/bin/env bash
# Local release gates for a GraphLume worktree. Nothing touches origin.
# usage: run-gates.sh <worktree> <version> [gate ...]
#   gates: hygiene ci publish firstrun linux release pulse [airgap]   (default: the first seven; v1.1.0 passes airgap explicitly)
# Logs: $P/gates/<sha>/<gate>.log ; summary: $P/gates/<sha>/SUMMARY
set -uo pipefail
P=${GATES_ROOT:?set GATES_ROOT to a scratch directory for gate logs and the export}
WT=$(cd "$1" && pwd); VER=$2; shift 2
GATES=${*:-hygiene ci publish firstrun linux release pulse}
SHA=$(git -C "$WT" rev-parse --short HEAD)
OUT=$P/gates/$SHA; mkdir -p "$OUT"; EXP=$OUT/export; BIN=$OUT/bin/graphlume
res(){ echo "$1 $2" >> "$OUT/SUMMARY"; echo "== $1: $2"; }
build(){ [ -x "$BIN" ] || (cd "$WT" && go build -o "$BIN" ./cmd/graphlume); }
for g in $GATES; do
  L=$OUT/$g.log
  case $g in
  hygiene) (cd "$WT" && set -e; u=$(gofmt -l .); [ -z "$u" ] || { echo "gofmt: $u"; exit 1; }
           go vet ./... && go vet -tags soak ./tests/soak/... && go vet -tags perf ./internal/context/...
           golangci-lint run ./... && GOOS=windows golangci-lint run ./...
           cp go.mod /tmp/gl-gm.$$; cp go.sum /tmp/gl-gs.$$; go mod tidy; cmp go.mod /tmp/gl-gm.$$ && cmp go.sum /tmp/gl-gs.$$
           go run ./cmd/graphlume licenses --check) > "$L" 2>&1 ;;
  ci)      (cd "$WT" && bash scripts/ci-local.sh) > "$L" 2>&1 ;;
  publish) rm -rf "$EXP"; (cd "$WT" && scripts/publish.sh "$EXP" --verify) > "$L" 2>&1 ;;
  firstrun) build; (cd "$WT" && docker build -q -t "graphlume:gate-$SHA" . && SEMANTIC_ASSETS=$P/sem-assets GRAPHLUME_IMAGE="graphlume:gate-$SHA" python3 scripts/first-run.py "$BIN") > "$L" 2>&1 ;;
  linux)   [ -d "$EXP" ] || (cd "$WT" && scripts/publish.sh "$EXP") > "$OUT/export.log" 2>&1
           S=$OUT/linux-src; rm -rf "$S"; cp -a "$EXP" "$S"; (cd "$S" && rm -rf .git && git init -q && git add -A && git -c user.name=ci -c user.email=ci@local commit -qm sim) >/dev/null 2>&1
           docker volume create glgocache >/dev/null; docker volume create glgomod >/dev/null
           docker run --rm --cpus 4 -e GOMAXPROCS=4 -v "$S":/src -v $P/origin-sim/ci-linux.sh:/ci.sh:ro \
             -v glgocache:/root/.cache/go-build -v glgomod:/go/pkg/mod golang:1.26.11 bash /ci.sh > "$L" 2>&1 ;;
  release) [ -d "$EXP" ] || (cd "$WT" && scripts/publish.sh "$EXP") > "$OUT/export.log" 2>&1
           R=$OUT/rel; rm -rf "$R"; cp -a "$EXP" "$R"; bash $P/release-dryrun.sh "$R" "$VER" > "$L" 2>&1 ;;
  pulse)   build; (cd $P/pulse-snap2 && rm -rf .graphlume && "$BIN" init && "$BIN" index && GRAPHLUME_ENRICH=foreground "$BIN" resolve --accuracy fast \
             && cd $P/pulse-audit && python3 -I audit.py $P/pulse-snap2 --out "$OUT/pulse-audit" --compare $P/pulse-audit/results.json) > "$L" 2>&1 ;;
  airgap)  if [ -x "$WT/scripts/verify-zero-egress.sh" ]; then (cd "$WT" && scripts/verify-zero-egress.sh --model-asset "$P/sem-assets/blink-code-16m-int8.glsm") > "$L" 2>&1; else echo "scripts/verify-zero-egress.sh missing" > "$L"; false; fi ;;
  *) echo "unknown gate $g"; exit 2 ;;
  esac
  rc=$?; [ $rc -eq 0 ] && res "$g" PASS || { res "$g" "FAIL(rc=$rc) see $L"; }
done
cat "$OUT/SUMMARY"
