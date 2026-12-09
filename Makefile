# Developer entry points. Release builds go through scripts/publish.sh.

.PHONY: portal-test

# Runs the portal browser tests (tests/portal). It never skips: with no Node
# it fails with "portal browser tests not run: no Node".
portal-test:
	@node=$$(scripts/test/find-node.sh) || exit 1; \
	bindir=$$(dirname "$$node"); \
	cd tests/portal && PATH="$$bindir:$$PATH" npm test
