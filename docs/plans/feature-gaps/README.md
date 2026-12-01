# Feature-gap remediation: master plan

This answers `graphlume_competitive_enterprise_feature_gaps.md` (G1–G7, E1–E12).

Every claim here was checked against the integrated release/v1.1.0 tree at **90d7c8f**: a snapshot plus a binary built from it.

Two kinds of evidence back it:

- the code was read, with file:line references;
- the features that already exist were run end to end against hand-made fixtures, covering both the positive and the edge cases.

Of those 13 features, only one, G3 community partitioning, came out enterprise-grade. Every other one has confirmed defects.

> The plans below are **not executed**. Their code was written against 90d7c8f source but has not been compiled. Line numbers will drift once the v1.1.0 lanes merge. Re-read each target before editing it.

## 1. Verdicts per catalog item

| ID | What the catalog assumed | What is actually there | Verdict | Plan |
|---|---|---|---|---|
| G1 | Missing | ADR reader; `MarkedComments` (HACK, SAFETY, INVARIANT) scanned on demand; no `WHY:`/`NOTE:` or ADR links | New | WS9 (sign-off) |
| G2 | Missing | `path`, `why`, `explore`, MCP `trace` | Usable with gaps | WS8 T1–8 |
| G3 | Missing | Deterministic Leiden and label propagation; no god nodes or surprising edges | Partitioning enterprise-grade; topology missing | WS8 T9–12 |
| G4 | Missing | `export` dot, graphml, json, csv, svg; `docs` | Usable with gaps | WS8 T13–25 |
| G5 | Missing | `hooks install\|uninstall\|status` and `auto-index` | Usable with gaps | WS7 T1–13 |
| G6 | Missing | HCL grammar, Terraform addresses, infra units | Usable with gaps; **secret handling not ready** | WS2 |
| G7 | Option choice | Exports exist; no multimodal ingestion | Out of core (Option 1) | WS9 GE-1, WS8 T22 |
| E1 | Missing | Co-change in two inconsistent implementations | Usable with gaps | WS7 T14–21 |
| E2 | Missing | Semantic vectors cover name and signature only, not bodies | New, needs calibration | WS9 (sign-off) |
| E3 | Missing | SARIF from `policy check`, `ci check` and `report sarif` | Usable with gaps | WS4 |
| E4 | Missing | Bus factor (≥50% coverage over 12 months) and owners; no CODEOWNERS | Bus factor good; owners leaks emails; CODEOWNERS absent | WS7 T22–28 |
| E5 | Missing | One root policy with per-rule scope globs | New | WS9 (sign-off) |
| E6 | Missing | `param_count` and line spans only | New (L) | WS9 (sign-off) |
| E7 | Missing | `vulns` and `sbom`: OSV, lockfiles, import-level reachability | Usable with gaps; **fails open** | WS5 |
| E8 | Missing | `analyze/events`, 13 brokers, PUBLISHES/CONSUMES | **Not ready** | WS3 |
| E9 | Missing | `stats`, audit log, OTel counters; no snapshot | Usable with gaps; **audit leaks** | WS6 |
| E10 | Missing | Guidance writer with a fixed file list | **Not ready (writes through symlinks)** | WS1 |
| E11 | Option choice | Lane E's `impact --enumerate` is Option 1; `internal/edit` already writes | Option 1 | WS9 E11 |
| E12 | Option choice | No LLM or SCM API code | Out of core (Option 1) | WS9 GE-1 |

### Corrections to the catalog that apply everywhere

These are wrong in the catalog itself:

- **Edge kinds.** There is no `SUBSCRIBES` (the real kind is `CONSUMES`), and there are no `CO_CHANGES` or `EXPLAINS` edges.
- **Proposed tables.** The §5 tables have no `index_run_id`, so they would orphan rows. Symbol IDs change on every run, and the DB holds one run at a time. Every workstream except G1 computes its data on demand, so no other new tables are needed.
- **"exact (syntactic)" for E6 is forbidden.** The DB enforces `exact ⇒ source = compiler`.
- **`internal/export/sarif.go` → `internal/report/sarif.go`.**
- **`hook` → `hooks`.** There is no `index --incremental` or `--timeout`.
- **`retrieval_mode` → `discovery_mode`.**
- **`AuditSummary v2`, `stats --rules` and `GRAPHLUME_OSV_DIR` do not exist.**
- **E7's "reverse BFS over exact edges".** No edge enters third-party code. The honest shape is a forward walk to the first-party function that makes the external call; see WS5 T13.
- **E2's "duplicate logic".** Vectors cover name and signature only, not bodies.
- **E4's 80%/180-day bus factor** contradicts the shipped definition.

## 2. Release blockers: security defects in v1.1.0 code

All of these are in the code the v1.1.0 pipeline is gating now. "Reproduced" means I re-ran it myself; "verified" means a verification agent ran it with the built binary.

| # | Defect | Evidence | Fix |
|---|---|---|---|
| S1 | Incremental `index` (used by hooks, `watch` and auto-index) reads and indexes a **symlink pointing outside the repo**. A full index refuses the same link. | Reproduced: `LeakedSecretFn` from outside the root became searchable | WS7 T10 |
| S2 | Repository comment text (`markedNote`) renders under **SYSTEM METADATA**, the trusted framing section. This is a prompt-injection path in `explore`, `definition` and `plan`. | Confirmed in code: `mcp/marked.go:61`, `framing.go:1227` | WS9 T0 (needs no sign-off) |
| S3 | CLI `outline` prints **secret values** from secret-bearing files verbatim, including `terraform.tfstate` plaintext passwords. MCP `skeleton` also leaks Terraform values. | Reproduced: `API_KEY = "sk_live_…"` and the tfstate `password` | WS8 T15, WS2 T1 and T3 |
| S4 | `init --rules` and `install` **append through a symlinked or hard-linked CLAUDE.md** to a file outside the repo. `clean` then breaks the link and leaves the block behind. | Reproduced: the outside file grew by 2 KB, exit 0 | WS1 T1 |
| S5 | Terraform **attribute values** (`default = "hunter2"`, env values) are stored in full-text search and printed by `search`, `context`, `outline` and `explore`. | Verified | WS2 |
| S6 | `vulns --fail-on` **passes with no advisories loaded** when given a directory of non-OSV JSON. | Reproduced: 0 records, exit 0 | WS5 T2–3 |
| S7 | `audit.jsonl` persists **client-chosen argument keys and unknown tool names**, and `--purge-args` leaves them. A case-folded `"TOOL"` key bypasses the checks. | Verified | WS6 T1–4 |
| S8 | `owners` prints **author emails** in text output and in `--json` (`email` and `identity` fields). | Verified | WS7 T22, T24 |
| S9 | Exports include definitions from **secret-bearing files**. Only names are exposed, never values. | Verified | WS8 T16 |
| S10 | `clean` and `install` replace a **symlinked user-level MCP config** (e.g. `~/.claude.json`) with a regular file (`clean.go:357`, `install.go:257`). | Found while planning WS1; **no plan yet** | New task needed |

Recommendation: S1–S4 and S6–S8 block v1.1.0. S5 blocks it if Terraform support is advertised. They are small, contained fixes. Folding them in means stopping the running pipeline after its Lanes stage and adding a lane, or applying them to `release/v1.1.0` before the Gates stage. **You decide.**

## 3. Workstreams

| Plan | Scope | Tasks | Needs catalog sign-off |
|---|---|---|---|
| [ws1-instruction-files.md](ws1-instruction-files.md) | E10: safe writes, byte-exact clean, discovery, doctor, conflict advisory | 11 | No (defects); the discovery and doctor parts are E10 |
| [ws2-terraform-config.md](ws2-terraform-config.md) | G6: tfstate suppression, HCL value masking on every output, `tfvar:` keys with exact-case env joins, address-named units, env-block keys, perf | 13 | No (defects); env-block keys are G6 |
| [ws3-event-topics.md](ws3-event-topics.md) | E8: comments, annotation binding, case, placeholders, constants, wildcards, federation | 16 | No |
| [ws4-sarif.md](ws4-sarif.md) | E3: deduplication, %SRCROOT%, fingerprints, rule metadata, caps, verify/taint/vulns SARIF, offline schema check | 12 | Partly (new `taint` command) |
| [ws5-supply-chain.md](ws5-supply-chain.md) | E7: fail-closed, exit codes, zip input, lockfile closure, workspace scoping, call paths | 19 | No (defects); call paths are E7 |
| [ws6-audit-metrics.md](ws6-audit-metrics.md) | Audit privacy (S7) + E9 `metrics snapshot` | 14 | T1–6 no; T7–11 E9 |
| [ws7-git-history.md](ws7-git-history.md) | G5 hooks, E1 co-change, E4 identity, emails, merges, .mailmap, CODEOWNERS | 32 | CODEOWNERS is E4 |
| [ws8-graph.md](ws8-graph.md) | G2 path/why/explore, G3 god nodes and surprising links, G4 exports, Cypher, GRAPH_REPORT | 28 | God nodes, Cypher and the report are G3/G4 |
| [ws9-new-capabilities.md](ws9-new-capabilities.md) | G1, E5, E6, E11, E2, G7/E12 | 29 | **Yes**, every task except T0 |

### Execution order

1. **Phase 0: security blockers (S1–S10).** Run WS7 T10, WS9 T0, WS8 T15, WS1 T1–2, WS2 T1–3, WS5 T1–3, WS6 T1–4, and WS7 T22/T24 first. These tasks touch disjoint files and can run in parallel. S10 needs a small new task, using the WS1 safe-write helper.
2. **Phase 1: correctness of shipped features.** Run the remaining defect tasks in WS1–WS8. They are independent across workstreams. Within a workstream, keep the plan's task order.
3. **Phase 2: completing the existing catalog items.** CODEOWNERS (WS7), god nodes, surprising links, Cypher and GRAPH_REPORT (WS8), call paths (WS5), metrics snapshot (WS6), SARIF completeness (WS4), and env-block keys (WS2).
4. **Phase 3: WS9, only for items you mark APPROVE.** The recommended order is G1, E5, E6, E11, then E2. E2 ships only if its calibration task reaches precision ≥ 0.80 on ≥ 30 labelled pairs.

### Dependencies on the v1.1.0 lanes

| Lane | Needed by |
|---|---|
| A (audit identity, audit rotation) | WS6 T5–6 (sessions); highest rebase risk is `mcp/audit.go` |
| B (OS policy lock, doctor exit codes) | WS1 T8, WS7 T8 (doctor); WS5 T4 (policy pin) |
| C (portal export, workspace) | WS8 (HTML snapshot stays in the portal); WS3 T12 |
| D (deps.db) | WS5 T15 (optional confirmation; degrades cleanly) |
| E (verify A–E, impact --enumerate) | WS4 T6, WS7 T21 and T28, WS9 E6-0, E2 and E11 |

Start each workstream from release/v1.1.0 **after** the pipeline merges its lanes, never from 90d7c8f. Migration numbers are assigned at merge time; today only WS9 G1 adds one (`rationale`).

## 4. Definition of done (every workstream)

- Every task starts with a test that fails on 90d7c8f, either reproducing the defect or showing the capability is missing.
- `go test -race -count=1` on every touched package.
- `GOOS=windows` vet and test compile.
- gofmt, vet and golangci-lint.
- Fuzz targets for every new parser.
- An end-to-end re-run, with the built binary, of every originally failing case.
- Stated perf budgets.
- Docs, help text and CHANGELOG updated.
- Clean fixes only: no `t.Skip`, retries, longer timeouts, `//nolint`, weakened assertions or gates.
- Commits authored only as Satyendra Singh <hi@satyendra.dev>, with no AI attribution.

## 5. Decisions waiting on you

Each plan has a "Decisions needed from owner" section with a recommended default for every item. Collected:

- **Cross-cutting**
  - Fold S1–S10 into v1.1.0, or ship them as an immediate patch.
  - Approve, defer or reject each WS9 item: G1, E5, E6, E11, E2, G7/E12.
- **WS1:** exit code for skipped versus failed files; GraphLume writing its own file inside rules directories; nested files are cleaned but never written; Windows symlink tests fail rather than skip; the platform `links_*.go` file pair; doctor statuses; `clean` deleting project MCP configs that are GraphLume-only.
- **WS2:** mask every `.tf` literal, including module source and version; exact-case env joins (this changes lenient matches such as `database_url` vs `DATABASE_URL`); accept the tree-bound memory budget, since about 1.6 GB for an 8 MiB `.tf` is not reachable below 400 MB, and keep large `.tf` files opt-in; units renamed `web` → `aws_instance.web`.
- **WS3:** the confidence tier table; never reading config values; tiers for unresolved topics and test sites; the AMQP import gate; RabbitMQ wildcard scope; no case folding.
- **WS4:**
  - keep the shipped slash rule IDs;
  - SRCROOT without an absolute URI;
  - helpUri host (sutrakam);
  - taint security-severity of 5.5;
  - add `santhosh-tekuri/jsonschema/v5` as a test-only dependency;
  - vendor the OASIS schema;
  - add the `taint` command;
  - fingerprints without the path.
- **WS5:** exit codes 0/1/2/3 (2 = data missing or stale, matching `verify`); freshness taken from `modified`; `--max-age 7d`; a `transitive` state; reversing NON-GOALS so lockfiles are read; Go transitive versions from `go.sum` only; `GRAPHLUME_OSV_DIR` precedence; entry-point tiers.
- **WS6:** what "declared" means; `git_revision` included, `repo_id` opt-in; the hotspot definition; non-evaluable rules reported as `not_evaluated`; OTel opt-in.
- **WS7:** the identity rule; skipping merges in owners; a shared admission rule with separate windows; following renames; CODEOWNERS file order; the email policy; bus-factor fields; `info/exclude` only; the timeout setting lives in user config; Lefthook gets a snippet only.
- **WS8:**
  - the default path kinds, and `low` as the default floor;
  - the exact-export semantics;
  - the secret-path policy;
  - a 2,000-node SVG cap;
  - `docs --report`;
  - the surprising-link threshold;
  - bidirectional search gated on a benchmark.
- **WS9:** persisting rationale versus extending `MarkedComments`; the E5 rule-type whitelist; E6 thresholds; the E2 calibration rule.

## 6. Not yet planned

- **Lane E `test-plan` output (in flight; flagged by the automated commit security review).**
  - Where: `internal/cli/structure.go:822` in commit b72ccd2 on the lane-e branch prints `(cd <dir>) <command>`.
  - Two problems:
    - The directory is unquoted, so a crafted directory name can inject shell when the line is copied and run.
    - The `cd` happens in a subshell, so the command does not run in that directory at all.
  - Fix: `cd <quoted dir> && <command>`, using the runner's `shellQuote`. Apply the same fix to `internal/mcp/capabilities.go` `runNotes`.
  - This belongs to the v1.1.0 pipeline's Review/Fix stage. Check it is fixed before the release GO.

- **S10:** symlinked user-level MCP configs are replaced (see §2).
- **Path search cap:** at its 100,000-node cap, path search reports "No route found" with no truncation note. That breaks the "empty means unresolved" rule. It should be a small WS8 follow-up task.
- **Plan length:** the plans run 3,300–5,200 lines each against a 600–1,500 target, because every step carries complete code. WS8 offered to split into separate G2, G3 and G4 plans.
