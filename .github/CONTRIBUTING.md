# Contributing to GraphLume

Thanks for considering it. This document covers what you need to be productive.

## Getting set up

Requires **Go 1.26+**. Nothing else — no C compiler, no CGO.

```bash
git clone https://github.com/sutrakam/graphlume && cd graphlume
go build ./... && go test -race ./...
# the default run skips the slow end-to-end tests; the release gate runs them:
# go test -tags slow ./internal/cli
```

A default `go test ./internal/cli` must finish within twenty minutes; its
TestMain fails a run that takes longer. A new CLI test starts with
`parallelTest(t)` unless it sets the environment, the working directory, a
package variable or anything in the home directory (a guard test names what
it touches). An end-to-end test that needs over 20 seconds calls
`skipUnlessSlow(t)`.

If that works, you have a complete development environment.

On an Apple-silicon Mac, check `go env GOHOSTARCH` says `arm64`. An amd64 Go
installs and runs without complaint under Rosetta, but test timings and
benchmarks are then skewed and builds are x86. `scripts/ci-local.sh` warns
about it. Install the darwin-arm64 Go, or `export GOARCH=arm64` meanwhile.

## Before opening a PR

```bash
scripts/ci-local.sh
```

It runs what the CI workflow runs, in the same order, and stops at the first
failure: gofmt, vet (including the tagged builds), golangci-lint, `go mod tidy`,
the licence inventory, the race-detector tests, an end-to-end run on this
repository, the fixture benchmark, a `CGO_ENABLED=0` build of all five release
targets and govulncheck. `--quick` stops after the tests. CI itself is started
by a maintainer from the Actions tab.

## No secrets in commits

A pull request's new commits are scanned for credentials (the Secret scan
check, using `.gitleaks.toml` and `.gitleaksignore`). To check before you push:

```bash
gitleaks git . --log-opts="origin/dev..HEAD" --redact
```

A test that needs a secret-shaped value uses an obvious fake, such as a
documentation example key. If the scanner flags a fake you need, add its
fingerprint to `.gitleaksignore` with a comment saying why. A real secret
that was pushed is revoked at its provider; removing the commit does not make
it safe.

## Sign your work (DCO)

Every commit in a pull request must be signed off under the
[Developer Certificate of Origin](https://developercertificate.org): by adding
the line, you certify you wrote the change or have the right to submit it
under the project's licence (Apache-2.0). There is no CLA.

    git commit -s -m "area: what changed"

`-s` adds `Signed-off-by: Your Name <you@example.com>`, which must match the
commit's author. A check on every pull request refuses a commit without it;
`git rebase --signoff main` fixes a whole branch.

### How a merged pull request reaches the source

This repository is published from a private tree that differs only in its Go
module path. A maintainer imports each accepted pull request into that tree
with your authorship and your `Signed-off-by` kept, adds their own
`Signed-off-by` (the Linux kernel's chain of custody), and the next
publication carries your commit. The pull request here is closed as merged.

## Architecture in one minute

```
acquire → parse → resolve → registry → graph → search → context → mcp
```

- `pkg/model` — shared vocabulary. No I/O, no parsing.
- `internal/store` — SQLite, migrations, connection policy.
- `internal/parse` — language parsers behind one interface.
- `internal/resolve` — turning references into edges, with confidence.
- `internal/context` — the context engine. The core of the product.
- `internal/capability` — what queries the graph. Never parses.

**Rule:** adding a language or analyzer must never require editing the context
engine. If your change does, the interface is wrong — raise it in the issue
first.

## The three invariants

These are not style preferences. Breaking them breaks the product's promise.

**1. Every fact carries provenance.** An `Edge` without `Confidence` and
`Evidence` is invalid, rejected by `model.Edge.Validate` and by a SQL `CHECK`.
Never introduce a code path that records a relationship without recording how
it was determined.

**2. `exact` means a compiler proved it.** `ConfidenceExact` requires
`SourceCompiler`. Enforced in Go *and* in SQL, deliberately — a bug in one
writer must not be able to turn a guess into a claim.

**3. Repository config cannot cause execution.** `.graphlume.yml` is
attacker-controlled the moment someone clones an untrusted repo. It may
describe what to index; it may never influence what to run, what to download,
or whether secrets are redacted. See the package comment in
`internal/config/config.go`. `TestRepoCannotSetExecutionSettings` guards this.

## Testing expectations

Match the level of scrutiny to the risk:

- **Any bug fix** — add a test that fails before your change.
- **Parsers and anything reading untrusted input** — add a fuzz target. Hostile
  repositories are in the threat model. `FuzzSplitIdentifier` is the pattern to
  copy; it found a real Unicode bug within seconds of first running.
- **Anything touching the graph** — the invariant gate must still pass:
  `graphlume doctor --verify-index`.
- **Anything security-relevant** — write the test that proves the attack
  *fails*, not just that the happy path works.

A gate that has only ever been seen passing proves nothing. Where practical,
prove your check can fail by injecting the defect it's meant to catch — see
`TestDoctorDetectsDanglingEdges`.

## Adding language support

The highest-value contribution, and deliberately well-bounded.

| Tier | What it delivers | Where |
|---|---|---|
| 1 | Symbols, imports, outline | free — the generic path already covers 206 grammars |
| 2 | Cross-file resolution + confidence | `internal/parse/lang/<lang>/` |
| 3 | Framework awareness (routes, ORM) | same package |

For Tier 2, implement resolution and report measured precision against a SCIP
index for the same fixture. **Do not claim accuracy you have not measured** — a
published number that turns out to be optimistic costs more trust than a modest
one that holds.

## Things we will push back on

- New dependencies without a clear justification, especially ones requiring CGO.
- Returning whole files through MCP. Bounded ranges only — the point of this
  product is spending less agent context, not more.
- Presenting inference as fact anywhere in output.
- Benchmark numbers not produced by an actual run.
- Suppressing a failing test or linter rather than fixing the cause.

## Commit and PR style

Explain *why* in the body, not just what. If you fixed a bug, say what the
failure mode was — the next person to touch that code needs to know what it was
protecting against.

## Before you open a pull request

- A new tool or command follows [naming conventions](../docs/reference/naming-conventions.md); tests enforce them.
- A capability is implemented once and reaches MCP, REST and the shell through one tool. See "One Tool Surface" in [design and architecture](../docs/DESIGN_AND_ARCHITECTURE.md#35-one-tool-surface).
- A change to a query, a traversal or a tool's output is run through the size suite: `go test ./tests/scale/ -v`. See [scale testing](../docs/operations/scale-testing.md).
- A result that claims something is absent is graded and explained, never asserted.
