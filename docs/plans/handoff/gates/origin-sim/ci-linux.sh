#!/usr/bin/env bash
# ci.yml lint/test/test-cli/build jobs, as on ubuntu-latest (run inside golang:1.26.11).
set -euo pipefail
cd /src
git config --global --add safe.directory '*'
git config --global user.name ci; git config --global user.email ci@local
step(){ echo; echo "==> $*"; }
step gofmt; u=$(gofmt -l .); [ -z "$u" ] || { echo "$u"; exit 1; }
step vet; go vet ./...; go vet -tags soak ./tests/soak/...; go vet -tags perf ./internal/context/...
step golangci-lint; go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 >/dev/null 2>&1; "$(go env GOPATH)"/bin/golangci-lint run ./...
step tidy; cp go.mod /tmp/gm; cp go.sum /tmp/gs; go mod tidy; cmp go.mod /tmp/gm && cmp go.sum /tmp/gs
step licenses; go run ./cmd/graphlume licenses --check
step "race tests (not cli)"; mapfile -t pkgs < <(go list ./... | grep -v '/internal/cli$'); go test -race -timeout 30m "${pkgs[@]}"
for s in 1 2 3; do
  step "cli shard $s"
  tests=$(go test -list . ./internal/cli/ | grep -E '^(Test|Example|Fuzz)' | awk -v n=3 -v s="$s" 'NR % n == s % n')
  test -n "$tests"
  go test -race -timeout 25m -run "^($(echo "$tests" | paste -sd '|' -))\$" ./internal/cli/
done
step e2e; T=$(mktemp -d); go build -o $T/graphlume ./cmd/graphlume; gl=$T/graphlume
w=$(mktemp -d); cp -a /src/. $w/; cd $w
"$gl" init && "$gl" index && "$gl" resolve
"$gl" compile "Add a confidence floor to impact traversal" --json > $T/contract.json; test -s $T/contract.json
set +e; "$gl" verify --contract $T/contract.json --changed internal/capability/impact/impact.go; code=$?; set -e
[ "$code" -lt 2 ] || { echo "verify exit $code"; exit 1; }
"$gl" accuracy > $T/acc.txt 2>&1 || { cat $T/acc.txt; exit 1; }; grep -q "NOT MEASURED\|Not measured" $T/acc.txt
"$gl" docs --out $T/da && "$gl" docs --out $T/db
diff -u $T/da/ARCHITECTURE.md $T/db/ARCHITECTURE.md; diff -u $T/da/CAPABILITIES.md $T/db/CAPABILITIES.md
step bench; cd $w/fixtures/payment-platform; "$gl" init && "$gl" index && "$gl" resolve; "$gl" bench ../../fixtures/bench/payment.yml --fail-on-regression
cd /src
step "wall-clock parser tests"; go test -count=1 -run 'TestSwiftMaskRetryIsSkippedForAFileWithManyErrors|TestAnAbsurdlyNestedFileIsRecordedAsPartialQuickly|TestRetriesDoNotDisturbConcurrentParses|TestStatedTypesLinear|TestStatedTypesAdversarialScope' ./internal/parse/
step cross-compile; for t in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64; do CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -trimpath -o /dev/null ./cmd/graphlume; done
step govulncheck; go run golang.org/x/vuln/cmd/govulncheck@latest ./... 
echo; echo "LINUX CI PASSED"
