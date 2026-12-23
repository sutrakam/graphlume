# Developer entry points. Release builds go through scripts/publish.sh.

.PHONY: build grammar-check portal-test audit-gate race-gate bench-hot

# Builds bin/graphlume the way every build of GraphLume must be made: with the
# tags scripts/grammar-tags.sh prints. They choose the tree-sitter grammars the
# binary links (internal/grammarset/grammars.tsv); without them the parser
# library embeds every grammar it carries, four copyleft ones among them
# (caddy, disassembly, jq, nim). GO_TAGS adds tags, for example
# `make build GO_TAGS=embedmodel`.
comma := ,
GO_TAGS ?=
build:
	CGO_ENABLED=0 go build -tags "$$(scripts/grammar-tags.sh)$(if $(GO_TAGS),$(comma)$(GO_TAGS))" -o bin/graphlume ./cmd/graphlume

# Builds as `make build` does, then checks the grammar set under those tags and
# that the binary holds none of the grammars GraphLume does not ship.
grammar-check: build
	GRAPHLUME_REQUIRE_RELEASE_GRAMMARS=1 go test -count=1 -tags "$$(scripts/grammar-tags.sh)" ./internal/grammarset/ ./scripts/release/checkgrammars/
	go run ./scripts/release/checkgrammars bin/graphlume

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
