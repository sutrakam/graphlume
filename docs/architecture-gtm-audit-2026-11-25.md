# GraphLume: Principal Architect + GTM Audit

> Prepared 2026-11-25. Based on codebase, docs, ROADMAP, NON-GOALS, FAQ, security model, protocols guide, CLI reference, MCP layer, Studio UI, VS Code extension, internal packages (`compile`, `verify`, `autorun`, `bench`, `report`, `policy`, `trace`, `arch`, `acquire`, `diffgraph`, `diffmini`, `observe`), and queued fixes.

---

## Executive Summary

GraphLume is technically excellent at a narrow, well-defended problem: **deterministic compiler-backed call-graph intelligence for AI coding agents**. The confidence-tier model, the security architecture, the honesty about limits, and the speed at scale (Linux kernel in 0.66 s) are genuinely differentiated.

The gaps are not in the core engine. They are in four areas:

1. **GTM surface**: The product is invisible in the places engineering leaders and dev-tool buyers actually look.
2. **Onboarding friction**: First-10-minutes experience is fragile and penalizes non-Go stacks.
3. **Product completeness**: Several shipped internal capabilities (`compile`, `verify`, `bench`, `autorun`, `trace`) are powerful but un-surfaced, undocumented, or gated behind flags nobody knows about.
4. **Monetization and commercial viability**: There is no pricing model, no team edition, and no enterprise story.

---

## Layer 1 — Core Engine

### Strengths
- Confidence-tier enforcement at three independent layers (Go model, SQL CHECK, registry validation pre-publish) is architecturally sound and correctly described as a trust claim, not a preference.
- `compile` package (task-contract generation from intent + context pack) is a genuinely novel capability — a deterministic brief compiler with no LLM calls. It is completely invisible to users.
- `verify` package — scope, architecture, missed callers, test coverage — is a CI-ready fact/lead split. Also invisible.
- `autorun` package correctly records git-hook re-index outcomes so `status` doesn't silently lie. Very few tools do this.
- Security model (structural, not validation-pass) is enterprise-grade and correctly prevents prompt injection, path traversal, and silent credential leaks.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **C1** | `compile` / task-contract generation is not exposed as a CLI command or MCP tool — it's only used internally by `plan`. Agents cannot ask "turn my intent into a scope-and-constraints brief" directly. | High | Medium |
| **C2** | `verify` is a CI gate but not surfaced as `graphlume verify` or as an MCP tool. The "fact vs. lead" distinction (exit 0 advisory / exit 1 fact) is the most defensible CI claim in the product. | High | Low |
| **C3** | `bench` pack benchmarking (recall + forbidden-item precision) is only documented for internal verification, not as a user-facing quality gate (`graphlume bench --case <dir>`). Users cannot prove GraphLume is helping their agents. | Medium | Low |
| **C4** | `trace` correlation (OpenTelemetry span → graph symbol) is live but completely undocumented in quickstart. It's the bridge between static and dynamic analysis — a key enterprise differentiator. | High | Medium |
| **C5** | `autorun` status is read by `status` and MCP, but no alert/notification surface exists. A failed git-hook re-index is silent outside the terminal. VS Code extension should show a warning badge; Studio UI should show a banner. | Medium | Low |
| **C6** | PHP SCIP indexer (`scip-php`) is listed as `typed` but practically unusable due to Composer/protobuf advisory block. Users see PHP in the `typed` tier but get no compiler proof. This creates a credibility gap. | High | Medium |
| **C7** | Bare-name disambiguation (item 7 in queued fixes): when a name has multiple definitions, the tool answers for the first (often a route with no callers) rather than the most-referenced. This is an accuracy failure that shows up in every demo. | High | Low |

---

## Layer 2 — Indexing & Language Coverage

### Strengths
- 206 languages, 4 tiers, deterministic — described honestly with percentages.
- Vue/Svelte mirror-staging for SCIP is clever and now shipped.
- `resolve --lsp` fallback (newly added) handles PHP, Ruby without SCIP.
- Incremental reindex in ~1 s on Django is a strong story.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **I1** | **No Jupyter / IPython support.** Data science teams (a large buyer segment) run Python in notebooks. `.ipynb` files are JSON, not Python source. GraphLume will index `.py` files in the same project but skip notebooks silently. This is never mentioned. | High | High |
| **I2** | **No monorepo workspace-level incremental index.** For a 50-service monorepo, changing one service re-indexes only that service, but `graphlume workspace sync` rebuilds cross-service links for all services. No partial workspace sync exists. | Medium | High |
| **I3** | **No `index.language_overrides` documentation in quickstart.** Power users can override language detection, but there is no first-class path for misdetected files in the getting-started guide. | Low | Low |
| **I4** | **No `watch` health indicator in Studio UI or VS Code.** `watch` can silently die (locked DB, OS event limit). The only signal is `autorun.status`, which requires polling `graphlume status`. An always-visible "graph is live / stale / error" indicator is missing. | Medium | Low |
| **I5** | **No `index --since <date/commit>`** for time-bounded partial re-indexing on huge repos where even incremental is slow. | Low | High |

---

## Layer 3 — MCP / Protocol Layer

### Strengths
- 4 profiles (compact/minimal/standard/full) with token cost documentation is best-in-class.
- Single implementation under REST/MCP/CLI means tool bugs are fixed once.
- Role-scoped tokens + audit log is enterprise-ready.
- `roots/list` workspace discovery (newly added) removes the biggest onboarding friction for no-index serve.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **M1** | **No MCP `resources` or `prompts/list` exposure for key artifacts** (index status, architecture rules, policy config). Agents using MCP 2.0 resources protocol cannot subscribe to index-state changes. | Medium | Medium |
| **M2** | **`compact` profile description in `tools/list` is too terse for agents to self-route.** The front-door tool description says "actions: context, search…" but doesn't say which action to call first or when to escalate to MCP `full`. Agents default to `overview` and then thrash. | Medium | Low |
| **M3** | **No MCP sampling / `llm/complete` forwarding.** The `compile` task-contract and the `bench` eval could optionally use the agent's own model (via MCP sampling) if the user wants richer briefs without GraphLume calling any external service. Currently impossible. | Low | Medium |
| **M4** | **No WebSocket / SSE push for index-ready events.** When `graphlume serve --http` is running and a background re-index completes, there's no way for a web client (Studio, VS Code) to be notified without polling. | Medium | Medium |
| **M5** | **OpenAPI 3.1 spec is not published to a stable URL or Swagger Hub.** Enterprise API consumers expect a versioned spec endpoint, not `localhost:7788/api/v1/openapi.json`. | Low | Low |

---

## Layer 4 — CLI User Experience

### Strengths
- Newly added incremental-flag warnings (`--workers`/`--accuracy` without `--full`).
- `printInitQualitySummary` after `init --index` is exactly the right pattern.
- `--json` on every command is a solid developer-experience decision.
- `graphlume doctor` for health/diagnostics.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **U1** | **No `graphlume status --watch` continuous terminal view.** Power users want a live "graph freshness" dashboard in the terminal, like `watch graphlume status` but with structured output and color. | Low | Low |
| **U2** | **No `graphlume ci` umbrella command.** Users stitching together `pr-impact`, `ci check`, `policy check`, `arch check`, `sbom`, `vulns` in CI have no single entry point. A `graphlume ci run` that runs all configured checks in one shot with a combined exit code and summary report is missing. | High | Medium |
| **U3** | **`graphlume setup` vs `graphlume init --all` vs `graphlume install --rules` are three overlapping entry points with unclear distinction.** A new user reading the docs encounters all three. The quickstart should canonicalize one. | Medium | Low |
| **U4** | **No progress bar / structured log for `graphlume index` on first run.** First index on a large repo is silent for minutes. The only feedback is `--verbose`. A live progress (files parsed / files total, current phase) is missing. | Medium | Medium |
| **U5** | **`graphlume accuracy --compare` (cross-tool CSV evaluation) is not documented in the README or quickstart.** This is the most powerful differentiator claim — "measure GraphLume vs. anything else on your own codebase" — and it's invisible. | High | Low |
| **U6** | **No shell completion (bash/zsh/fish/PowerShell).** `graphlume completion` is not in the CLI reference. For a tool used daily at the terminal, this is a friction point. | Medium | Low |

---

## Layer 5 — Web Portal (Studio) & VS Code Extension

### Strengths
- Studio's Map / Impact Rings / Dependency Matrix / Risk Treemap / Call Flow is architecturally impressive.
- VS Code extension now has `callees` and `explore` (just shipped).
- `file_edges` + `file_symbols` rollup tables make the portal fast at monorepo scale.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **P1** | **Studio has no "Export to Markdown/PNG" for graphs.** A team wants to put an impact ring or dependency matrix in a PR review or architecture doc. No export exists. | Medium | Medium |
| **P2** | **Studio `lessons` and `prs` tabs return "Not available" (Playwright specs assert this as the current milestone contract).** These are the two highest-business-value pages (PR impact as a web view, learning paths). They need a shipped-milestone date in ROADMAP. | High | High |
| **P3** | **No `graphlume ui --open` flag.** `graphlume ui` starts the server but doesn't open the browser. On Linux/CI, it's unclear what URL to visit. A `--open` flag and a printed `http://127.0.0.1:<port>` on start is expected UX. | Low | Low |
| **P4** | **VS Code extension has no "Index status" in the status bar by default.** It shows only after first activation. A persistent `GraphLume: ready (97.3% exact)` or `GraphLume: stale` in the status bar gives continuous confidence. | Medium | Low |
| **P5** | **No JetBrains plugin.** JetBrains AI (Junie) is listed in `init --all` agent support, but the VS Code extension is the only editor-native integration. JetBrains users get only MCP, not inline callers/impact in the editor. JetBrains has a large enterprise install base. | High | High |

---

## Layer 6 — Go-to-Market & Positioning

### Strengths
- README positioning ("Before / After" table) is now sharp.
- `compact` profile (~680 tokens) is a concrete cost argument.
- "Measured, not claimed" with hand-verified numbers builds trust.
- 40+ agent auto-configuration is a wide distribution moat.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **G1** | **No recorded demo.** ROADMAP marks "Recorded demo" as `Planned`. Without a 2-minute screen recording showing `context` + `impact` on a real repo, the README is the only conversion surface. Tools in this category live and die on demo videos. | Critical | Low |
| **G2** | **No pricing / commercial offering.** GraphLume is Apache-2.0 with no freemium/paid tier. The team server (`serve --http`, scoped tokens, audit log) is a natural commercial product. Without a pricing page, enterprise buyers cannot evaluate a purchase, and the project has no revenue path. | Critical | Low |
| **G3** | **No GitHub Discussions engagement or community flywheel.** The FAQ says "open a discussion" but the Discussions tab is not activated in the README. No Discord, no newsletter, no "show your graphlume" thread. For an OSS developer tool, community = distribution. | High | Low |
| **G4** | **No case study or "used at X" proof.** The benchmarks are on public repos (Kubernetes, Django, Linux kernel), but there's no story of a team using GraphLume to prevent a production incident or accelerate a refactor. Even one anonymized case study doubles conversion. | High | Low |
| **G5** | **`graphlume accuracy --compare` is a category-defining capability that is never marketed.** The ability to benchmark GraphLume against any external CSV prediction on your own repo is unprecedented. It should be the centerpiece of a blog post, not a buried CLI flag. | Critical | Low |
| **G6** | **No `llms-install.md` SEO / agent-reachability verification.** `llms-install.md` is designed to be fetched by agents, but there's no test that it's discoverable, fetchable, and correctly formatted for agent consumption. Its URL is in the README but not in `llms.txt` or `llms-full.txt`. | Medium | Low |
| **G7** | **MCP registry listing (`server.json` / `smithery.yaml`) needs to be verified against the registry's current schema.** The entry was filed, but there's no CI step that validates it matches the current MCP registry spec. A malformed or stale entry means GraphLume doesn't appear in `mcp.run` or Smithery search. | High | Low |
| **G8** | **No blog / changelog posts.** The CHANGELOG is comprehensive but hidden. A "What's new in GraphLume" post on the GitHub blog or dev.to translates the CHANGELOG into distribution. | Medium | Low |

---

## Layer 7 — Enterprise & Team Readiness

### Strengths
- Role-scoped tokens (viewer/editor/admin) + audit log is enterprise-grade.
- `index pull` for CI-built index sharing is a real team workflow.
- Security model (structural config separation, symlink containment, secret redaction) would pass a security review.
- Cosign OIDC + SBOM + in-toto provenance is supply-chain ready.

### Gaps

| # | Gap | Severity | Effort |
|---|---|---|---|
| **E1** | **No SSO / SAML / OIDC authentication for `serve --http`.** The team server uses bearer tokens. Enterprise buyers require SSO. Without it, GraphLume cannot be deployed in an enterprise with an IdP (Okta, Entra ID). | Critical | High |
| **E2** | **No multi-tenant index management.** A team server (`serve --http`) serves a single project's index. An engineering org with 50 services needs a router that proxies `graphlume serve` for each service. No `graphlume hub` or index multiplexer exists. | High | High |
| **E3** | **No SOC 2 / compliance documentation.** Even a "Data Processing Summary" page stating what is stored where, and that no data leaves the machine, would remove the most common enterprise procurement blocker. | High | Low |
| **E4** | **No `graphlume audit-log export`** to SIEM (Splunk, Datadog). The audit log is in `.graphlume/audit.log` but there's no structured export or webhook. | Medium | Medium |
| **E5** | **No RBAC at the tool level for the team server.** A `viewer` token cannot call `rename` or `patch`, but it CAN call `impact` on any symbol in any project the server serves. No per-project or per-directory scoping exists. | Medium | High |

---

## Priority Matrix

### Do Now (High Impact, Low Effort)
1. **Record the 2-minute demo** (`Planned` in ROADMAP since v1.0.0 — this is the single highest-ROI action).
2. **Surface `graphlume ci run`** as a single umbrella CI command.
3. **Expose `verify` as a CLI command and MCP tool** (`graphlume verify`).
4. **Fix bare-name disambiguation** (queued item 7 — answers for first definition, not most-referenced).
5. **Write the `graphlume accuracy --compare` marketing post** and add it to the README comparison section.
6. **Add `--open` flag to `graphlume ui`** and print the port on start.
7. **Add shell completion** (`graphlume completion bash/zsh/fish`).
8. **Validate MCP registry entry** in CI against current smithery/mcp.run schema.
9. **Add `graphlume ci run` to GitHub Action** as the default composite step.

### Do Next Quarter (High Impact, Medium Effort)
10. **Publish `compile` as `graphlume brief --intent "..."` CLI command and MCP tool** (`action: brief` in frontdoor).
11. **WebSocket/SSE push for index-ready events** in Studio and VS Code.
12. **Define pricing model**: Apache-2.0 core stays free; "GraphLume Teams" (hosted `serve --http` + SSO + audit export + SLA) at \$X/seat.
13. **Jupyter/.ipynb indexing** (extract Python cells, preserve line mapping).
14. **JetBrains plugin** (IntelliJ Platform SDK, reads same local SQLite index).
15. **Fix PHP SCIP** or demote PHP from `typed` tier to `resolved` with an honest note.
16. **`watch` health indicator** in VS Code extension and Studio banner.
17. **Studio: `lessons` and `prs` tabs** — ship or remove from nav (they are the most visible `Not available` stubs).

### Roadmap (Strategic, High Effort)
18. **SSO/OIDC for `serve --http`** (enterprise prerequisite).
19. **Multi-tenant index hub** (`graphlume hub` routing multiple services).
20. **SOC 2 Type II** preparation (control mapping, evidence collection, audit log export).
21. **Partial workspace sync** (re-link only services touched by a commit).
22. **MCP resources / subscriptions** for index-state change events.

---

## Hidden Gem: `compile` Package

The `internal/compile` package turns an informal task description + assembled context pack into a **deterministic task contract** (scope, out-of-scope, constraints with cited evidence, acceptance criteria, unknowns). It is:

- Used internally by `graphlume plan`
- Zero LLM calls, byte-reproducible, citation-first
- More defensible than any AI-generated spec

**Recommended action:** Ship as `graphlume brief --intent "Add idempotency to payment callbacks"` and as MCP `action: brief` on the front-door tool. This is a category-defining capability that no other code-graph tool has. Market it explicitly.

---

## GTM Narrative Reframe

Current positioning: *"GraphLume gives the agent a verified map."*

Stronger positioning for three distinct buyers:

| Buyer | Current pain | GraphLume's specific claim |
|---|---|---|
| **Solo developer / AI power user** | Agent burns 80% of tokens re-reading files it already read | "One `context` call. The right 5 files, not 50. Proven." |
| **Engineering lead / team** | PRs break things nobody saw coming | "Know the blast radius before you merge. SARIF in GitHub, one Action." |
| **Platform / DevEx team** | No way to enforce architecture rules as code scales | "`graphlume policy check` — `max_blast_radius`, `no_new_cycles`, boundaries. Exits 2 on violation. Ships in CI today." |
