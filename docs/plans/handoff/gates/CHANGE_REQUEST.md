# Change request: 1.0.1 (remediation/a33fc3e into dev)

## Title

Ship 1.0.1: cross-service request following, ORM reach, agent session tools, policy rules, and the remediation of a33fc3e

## Summary

One consolidated release on top of local `dev` (a33fc3e) merged with v1.1. It
adds protocol extraction (HTTP clients in every major language, gateway route
tables, gRPC, GraphQL, WebSocket, MCP tools, MQTT/Redis/NATS), cross-file ORM
resolution, six agent tools (`scope`, `prompt`, `handoff`, `skeleton`,
`precheck`, `taint`), the `forbid_edge` and `acyclic_packages` policy rules,
`snapshot pack` and `snapshot pull --from`, and an x-ray in `stats`. It also
removes or rewrites what a33fc3e shipped but did not do: unmeasured claims,
duplicate implementations, dead code, and two security/data-integrity defects.
The MCP `full` profile is 48 tools (was 42).

## Motivation

a33fc3e could not ship as committed: `skeleton` read any file on the machine,
`snapshot pull` could corrupt a live WAL index, the audit log persisted raw
arguments next to a "privacy" hash, grounding was "opt-in" but on by default,
`verify_symbols` passed every non-Go file, taint claimed `exact` from name
matches, and gofmt/golangci-lint failed CI. v1.1 held the protocol and data-reach
work the two lines needed to be joined. Decisions applied (final): grounding
off by default (env beats flag beats config); everything in v1.0.1; duplicates
deleted in favour of existing packages; MCP tools renamed to the repository's
single-word style; no network features by default.

## Changes by area

- **Data reach.** Outbound HTTP calls read from Python, Java, Kotlin, C#, Ruby,
  PHP, Rust, Go and JavaScript and joined to routes; Go gateway prefix tables;
  gRPC, GraphQL, WebSocket and MCP tool routes with their clients; MQTT, Redis
  and NATS events; SQLAlchemy models resolved across files, nearest-binding
  variable reads, SQL in constants and in pieces. Outbound calls are no longer
  registered as routes.
- **Agent tools.** `scope`, `prompt` (opt-in, `--hook` is a working
  `UserPromptSubmit` hook), `handoff` (maps lines only where the index aligns,
  deleted definitions first, evidence-ordered tests), `skeleton`, `precheck`
  (Go syntax only, other languages `unverified_language`), `taint` (call paths,
  never `exact`, per-entry-point budget, one analysis at a time).
- **Policy.** `forbid_edge`, `acyclic_packages`, fixed `max_out_degree`, all in
  SARIF.
- **Observability.** `stats` loops, streaks, percentiles to 60 s, CSV, `--purge-args`;
  `ps`, `logs`, `why`, `--trace-file`, `--pprof`, `doctor --locks/--size`.
- **Snapshots.** `snapshot pack` (VACUUM INTO) and `snapshot pull --from FILE`
  (SHA-256 required, bounded extraction, schema and integrity checks, atomic swap
  under the index lock).
- **Deleted.** Duplicate contract extractor, patterns/temporal/telemetry/IDE
  manifest/tour code with no production caller, the hardcoded demo data in the
  portal, and `docs/PORTAL_ARCHITECTURE_AND_FIXES.md` (replaced by
  `docs/portal-architecture.md`).
- **Documentation (this stage).** README describes every shipped feature and
  states 48 tools; the stale numbers image is removed. CHANGELOG has one
  `[1.0.1]` section grouped by theme with Known limitations. `docs/security.md`
  gains containment, audit hashing, snapshot safety and grounding sections and
  corrects its statement about the git binary. CLI.md `api`, `db` and `events`
  describe the new protocols and ORMs. USER_GUIDE has "Follow a request across
  services" and "Scope, ground and hand off a session". Profile sizes in
  BENCHMARKS.md, protocols.md, CLI.md, llms*.txt now match
  `graphlume tool list --profile <p>` (compact 813, minimal 2,420, standard
  6,161, full 14,264 tokens). `outline`'s tool description no longer quotes an
  unmeasured "10,000 to 300 tokens".
- **Numbers removed or re-measured.** Removed, because no run backs them: "4
  minutes instead of 18", "6.9 s instead of 18.2 s", "5 ms instead of 4.7 s",
  "845 MB to 2.4 GB", "370-820 ms". Re-measured on this branch's build:
  `stats` 0.46 s / 0.65 s for 100,000 lines at about 52 MB; a 658 KB one-line
  file of 20,000 functions indexes in about 7 s. Kept, with their logs:
  grounding 189 of 200 prompts at p50 145 ms and p95 203 ms; taint first call
  3.6 s, repeats 5 to 6 ms; handoff Known-limitations figures (12 edits, 10.7 to
  34.8 s, one timeout; no-edit calls 3.4 to 10.2 s). Source logs are in the
  p10 scratchpad: `ztest/prompt-b2.json`, `ztest/taint-new.json`,
  `ztest/ho-new.json`.
- **Test fixes.** `TestSystemContractsSayWhenAMembersCallsAreNotExtracted` used a
  Java member as its example of an unread language; Java's client calls are read
  since v1.1, so it failed on the merge base. It now uses Swift. Two more stale
  tests were corrected (see Test evidence).

## Security notes

- Path-taking tools refuse absolute, `..`, symlink-escape, `.graphlume/`, `.git/`,
  secret-bearing and oversized files; FIFOs are never opened.
- The audit log keeps a salted hash and the shape of arguments only; the salt is
  per user (`audit.salt`, 0600). Logs from before 1.0.1 may hold raw arguments:
  `stats --purge-args`.
- Snapshots are untrusted: checksum required, bounded decompression, schema and
  integrity verified before the live index is replaced.
- No network by default: no model endpoint, no OTLP export, no snapshot pull by
  URL. Grounding is off until enabled in user config, by flag or by environment.
- The publish leak check refuses local absolute paths, the private corpus name
  and AI-attribution lines. `.mcp.json` is still tracked in the private repository
  and is excluded from the export.

## Breaking changes

Relative to v1.0.0 (a33fc3e's names were never released):
- The audit log no longer records call arguments (`arg_shape` and `arg_hash`
  replace them).
- `skeleton`, `outline`: absolute, outside-repository, `.graphlume/`, `.git/`
  and secret paths are refused.
- `max_out_degree` counts dependency edges only and matches scopes by whole
  path segments; policy results can change.
- Full profile is 48 tools; compact reports about 810 tokens (was documented as
  about 720).
Relative to unreleased a33fc3e: `taint_check` is `taint` and `verify_symbols` is
`precheck`; `precheck` returns `passed: null` for non-Go languages instead of
`true`; grounding is off by default.

## Test evidence (this stage)

Observed in this stage:
- `go build ./...`, `go vet ./internal/mcp/ ./internal/cli/`, `gofmt -l .`: clean.
- `go test ./internal/mcp/...`: ok (16.8 s).
- `go test ./internal/cli -run 'TestEveryCommandIsDocumented|TestTheCLIReferenceCopyMatches|TestOutlineHelp|TestInstallationPage|TestGateWorkflow'`: ok;
  `TestToolReferenceMatchesTheServer` and the other mcp docs tests: ok.
- `go test ./...` on commit 0b02d7b: every package passed except two stale
  tests, `TestUserLevelRegistrationNamesNoProject` (it still expected local paths
  in the project `.mcp.json`, which 1.0.1 no longer writes) and
  `TestEveryToolAnswerStaysBoundedAtScale` (it had no call for the six new
  tools). Both were fixed in 2993869 and re-run: ok. internal/cli took 365 s.
- `golangci-lint run ./tests/scale/... ./internal/cli/... ./internal/mcp/...`: 0 issues.
  `scripts/publish.sh <out>` (export, leak check, build, vet): rc 0.
- `tool list` counts confirmed against the built binary: minimal 8, standard 19,
  full 48, compact 1; `graphlume languages`: 206 (12/35/68/91).

From earlier stages (logs in the p10 scratchpad): race runs of mcp, cli, context
and observe passed (`edgework/logs/race_*.log`); fuzz targets for the diff,
porcelain, template URL, snapshot and GraphQL parsers ran 2 minutes each
(`edgework/logs/fuzz_all.log`). The race run across every touched package was
not completed before the last stage's report, so it is not claimed here.

## Known limitations

See CHANGELOG `[1.0.1]` Known limitations. In short: `precheck` has no language
server; `taint` is call-path, not data flow, and not diff-scoped; no semantic
retrieval; no symbol-level temporal or ADR advisories; no network features;
`handoff` after an edit is slow on a 17,700-file index; no built-in audit
rotation; ORMs and route styles not read are listed there. Open measurement items
(budgets not met, attached rather than relaxed): handoff p95 above 2 s, taint
cold call above 400 ms, whole-graph policy above 100 ms on a large index, and a
10 to 29 percent peak-RSS increase against v1.1 whose cause was not established.
