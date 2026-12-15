# Developer entry points. Release builds go through scripts/publish.sh.

.PHONY: portal-test audit-gate race-gate bench-hot

# Runs the portal browser tests (tests/portal). It never skips: with no Node
# it fails with "portal browser tests not run: no Node".
portal-test:
	@node=$$(scripts/test/find-node.sh) || exit 1; \
	bindir=$$(dirname "$$node"); \
	cd tests/portal && PATH="$$bindir:$$PATH" npm test

# Runs security, epistemic, parser differential/regression, and negative-control gates.
audit-gate:
	go test -count=1 ./internal/safefile ./internal/bench ./internal/parse ./internal/mcp

# Runs the race detector across concurrency, cache, and watcher subsystems.
race-gate:
	go test -race -count=1 ./internal/symarena ./internal/parsecache ./internal/hashcache ./internal/proofcache ./internal/sched ./internal/watch

# Runs microbenchmarks with allocation tracking on hot parser/cache/graph paths.
bench-hot:
	go test -run='^$$' -bench=. -benchmem -benchtime=200ms ./internal/symarena ./internal/parsecache ./internal/graph
