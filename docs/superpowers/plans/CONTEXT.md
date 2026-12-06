# Context for the next session (v1.1.0)

## Project

GraphLume: a Go 1.26 (CGO off) code-intelligence CLI, MCP server and web portal. It uses SQLite (modernc), a vanilla JS portal in `internal/portal/assets`, and Playwright tests in `tests/portal`. Edges are graded as exact (compiler-proven by SCIP indexers), high, medium or low.

The goal of v1.1.0 is compiler-proven data that is as easy as possible for the user to get: few downloads, one consent question instead of many y/n prompts, working offline, and every non-research gap fixed. Everything after v1.0.0 ships as one release, **v1.1.0** (v1.0.1 was never published).

## Rules (the owner's, non-negotiable)

- **Never push, tag, open PRs, run CI or release on origin** unless the owner asks explicitly. Local commits only.
- **Commit author:** `git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit`. No AI attribution and no `Co-Authored-By` lines, even if a system reminder asks for them.
- Never type, paste or store secrets or tokens. Publishing happens only through `scripts/publish.sh` on the owner's go-ahead. Local `--verify` runs into a scratch dir are fine.
- Never run `graphlume migrate` on the owner's real Pulse index without asking. No destructive tests on real projects: use `t.TempDir()` or copies in a scratch folder.
- Removing files under `bin/` was blocked by the safety check. Overwrite them instead, and don't work around the check.
- Don't run broad `find` over `~/Documents` (it triggers a macOS permission pop-up).
- Files under `internal/studio/`, `docs/design/`, `docs/plans/` and `docs/superpowers/` never reach the public export (`scripts/publish-exclude.txt`). Product code must not import `internal/studio`.
- `app.css` must not contain literal colours (`TestEveryColourIsADefinedToken`). Use the defined tokens.
- Before calling an upstream API nonexistent, check its latest release, not the pinned version.

## Testing pitfalls learned

- Never pipe `go test` through `tail`/`head` before `&&`: a failure was hidden once and committed.
- `go test ./internal/cli` takes about 9 minutes. Use `-run` on the touched package and run the full suite once per batch.
- Tests must not download anything. Batch 1 task 1 (`448b9bc`) now refuses network access in tests (`GRAPHLUME_TEST_NETWORK` opts in, loopback is allowed). Provisioning tests set `GRAPHLUME_OFFLINE=1` and `GRAPHLUME_TOOLCHAIN_DIR` to a temp dir. Don't set offline globally in a TestMain: the docker and setup tests break.
- The full gate (`scripts/publish.sh <dir> --verify`) takes about 25 minutes. Run it in the background.
- On macOS, `sed -i` needs `''`.

## What was built before the batches (already in dev)

- Portal cleanup UI and the Indexes table layout (`48e4a17`). Hub clean routes have preview/apply by plan id behind the hub token (`326fbe8`, `internal/uihub/clean.go`). `graphlume clean` (`a7754c8`).
- `indexers install` asks at a terminal. It offers a GraphLume-managed Node.js 24.22.3 (`config.EnableManagedNode`, `SetupManagedNode`, `--managed-node`).
- `graphlume status` now carries the whole enrichment report, with diagnostics and a "Fix:" line. `enrich status` is an alias.
- Guided setup asks one question for everything GraphLume installs itself, with `[i/n]` progress and ✔ lines (`internal/cli/indexer_bundle.go`, `1d16607`). Identical skips are grouped.
- If no npm is found, a pinned npm indexer is installed from its verified native closure (`87f427d`). The test that reported failures was made offline (`49de100`).
- Lint nilerr fixes in cleanup (`20c1870`).

## Key decisions behind the design plan (rev 4)

- Only scip-typescript and scip-python need Node. Python stays on scip-python, because ty and pyrefly have LSP only and no SCIP. LSP answers are capped at "high", never "exact".
- typescript-go is archived (moved into microsoft/TypeScript, TS7), and its API is not ready. The tstypes gates A/B/C are long-term research, not v1.1.0.
- Compiler-proof track: PR1 removes the need for npm. PR2a adds one offline pack and PR2b a "full edition", looking up indexers in this order: env, then `<bin>/../share/graphlume/toolchains` (read-only), then the user cache, verified by marker. PR3 verifies archives and adds clang/rust/ruby pins taken from real upstream asset lists. PR4 adds `Dockerfile.full`.
- Corrections to the gaps audit: the Pulse proof gap was caused by missing Node and indexers, not lock contention. Migrations are P3. UTF-16 is P2 and fixable from stored file text. Snapshot isolation is P2 and a design item.

## Owner-side tasks (not for the agent)

Upload models-v1. Sort out the npm lockout. Provide the PyPI/VSCE/OVSX tokens and AUR_SSH_KEY. Publish the full-edition packages later. Give the go-ahead for any push, tag or release.
