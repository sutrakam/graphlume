# GraphLume: Competitive Gap Analysis & CTO Market Capture Strategy

> **Perspective:** Principal Architect + CTO + GTM Owner  
> **Date:** 2026-11-25  
> **Classification:** Internal Strategy

---

## 1. The Market Landscape

The code-intelligence space in 2026 has two fault lines:

**Fault Line 1 — Static vs. Deterministic**  
Most tools (vector RAG, embedding-based retrieval, name-matching code graphs) are probabilistic. GraphLume is the only tool in the market that enforces a **legally-distinct confidence tier at three independent layers** (Go model, SQL CHECK, registry pre-publish validation). That is an architectural moat, not a feature.

**Fault Line 2 — Cloud vs. Local**  
Every SaaS code-intelligence platform ships your source to their cloud. GraphLume is **structurally local** — the binary runs on your machine, makes no network calls during indexing or serving, and redacts secrets before anything touches SQLite. This is not a marketing claim; it's enforced at the network socket level.

The market is segmenting into:
- **Solo AI power users** (Claude Code, Cursor, Codex users) — price-sensitive, conversion through demo and Word of Mouth
- **Engineering teams (10–200 engineers)** — convert on "one `impact` call before every PR", team server, GitHub Action
- **Enterprise (200+ engineers, regulated industries)** — convert on SSO, audit log, SOC 2, air-gap support, procurement process

GraphLume currently serves segment 1 exceptionally, has strong technical foundations for segment 2, and has zero commercial infrastructure for segment 3.

---

## 2. Competitive Feature Matrix

> Note: Competitor names are omitted per project convention. Categories represent classes of tools.

### Category A — Cloud-hosted Code Intelligence (SaaS)

| Feature | Cloud SaaS (typical) | GraphLume | Gap direction |
|---|:---:|:---:|---|
| Compiler-proven edges (`exact` tier) | ✅ (backend) | ✅ (local) | Parity, but GraphLume runs offline |
| Confidence tier per edge | ⚠️ (single score) | ✅ 4-tier enforced | **GraphLume wins** |
| Source code leaves machine | ✅ (required) | ❌ never | **GraphLume wins (privacy moat)** |
| Air-gap / offline operation | ❌ | ✅ | **GraphLume wins** |
| Blast radius with covering tests | ✅ | ✅ | Parity |
| HTTP routes + DB tables in graph | ⚠️ partial | ✅ | **GraphLume wins** |
| Cross-repo service links | ✅ | ✅ | Parity |
| PR impact as sticky comment | ✅ | ✅ | Parity |
| SARIF 2.1.0 | ✅ | ✅ | Parity |
| Policy-as-code (max blast radius, no cycles) | ⚠️ | ✅ | **GraphLume wins** |
| MCP native (stdio + HTTP) | ❌ (REST only) | ✅ | **GraphLume wins** |
| 206-language coverage | ❌ (top 15–20) | ✅ | **GraphLume wins** |
| SSO / SAML / OIDC | ✅ | ❌ | **Gap** |
| Multi-tenant hosted index | ✅ | ❌ | **Gap** |
| Web UI (hosted) | ✅ | ⚠️ (local only) | **Gap** |
| Team dashboard / analytics | ✅ | ❌ | **Gap** |
| Real-time co-editing awareness | ✅ some | ❌ | **Gap** |
| SOC 2 / compliance docs | ✅ | ❌ | **Gap** |
| Pricing / free tier | ✅ | ❌ no model | **Gap** |

### Category B — Open-source Static Analysis & Code Graphs

| Feature | OSS code graph tools (typical) | GraphLume | Gap direction |
|---|:---:|:---:|---|
| Multi-language (10+ languages) | ⚠️ (3–8 typically) | ✅ 206 | **GraphLume wins** |
| Incremental re-index (~1s on change) | ❌ (full rebuild) | ✅ | **GraphLume wins** |
| Confidence tier + provenance per edge | ❌ | ✅ | **GraphLume wins** |
| MCP protocol native | ❌ | ✅ | **GraphLume wins** |
| Agent auto-configuration (40+ agents) | ❌ | ✅ | **GraphLume wins** |
| Local SQLite (zero infra) | ⚠️ some use Postgres | ✅ | **GraphLume wins** |
| VS Code extension | ✅ some | ✅ | Parity |
| JetBrains plugin | ✅ some | ❌ | **Gap** |
| Neovim / Emacs LSP integration | ✅ some | ❌ | **Gap** |
| GitHub Action (1-step) | ⚠️ | ✅ | **GraphLume wins** |
| Policy-as-code gates | ❌ | ✅ | **GraphLume wins** |
| Cross-repo estate graph | ❌ | ✅ | **GraphLume wins** |
| Task-contract brief generation | ❌ | ✅ (internal `compile`) | **GraphLume wins (un-shipped)** |
| Self-benchmarking (`accuracy --compare`) | ❌ | ✅ | **GraphLume wins (un-marketed)** |
| OpenTelemetry trace correlation | ❌ | ✅ (`trace` command) | **GraphLume wins (un-marketed)** |
| CycloneDX SBOM + OSV offline vuln check | ❌ typically | ✅ | **GraphLume wins** |

### Category C — AI Coding Agent Context Tools (Emerging)

| Feature | Context/RAG tools | GraphLume | Gap direction |
|---|:---:|:---:|---|
| Compiler-proven accuracy | ❌ vector similarity | ✅ | **GraphLume wins (core moat)** |
| Explicit blind-spot reporting | ❌ | ✅ | **GraphLume wins** |
| Token budget profiles (compact 680 tokens) | ❌ | ✅ | **GraphLume wins** |
| `context` pack (task-scoped, graph-gated) | ❌ | ✅ | **GraphLume wins** |
| Self-benchmarking of retrieval quality | ❌ | ✅ (`bench`) | **GraphLume wins (un-marketed)** |
| Runs local, zero embedding API cost | ⚠️ some | ✅ | **GraphLume wins** |
| Jupyter / notebook support | ✅ some | ❌ | **Gap** |
| Natural language query to graph | ✅ | ❌ | **Gap (intentional non-goal)** |
| Code generation from context | ✅ (they are agents) | ❌ (not a goal) | Non-goal |

---

## 3. The Gaps That Actually Lose Deals

Rank-ordered by customer loss risk:

| Rank | Gap | Segment blocked | Deal risk |
|---|---|---|---|
| 1 | **No SSO / OIDC** for `serve --http` | Enterprise | 🔴 Procurement blocker |
| 2 | **No pricing / commercial tier** | All paid segments | 🔴 No revenue path |
| 3 | **No recorded demo** | All | 🔴 Top-of-funnel blocked |
| 4 | **No JetBrains plugin** | Enterprise (Java/Kotlin heavy) | 🟠 Lost segment |
| 5 | **No Jupyter/.ipynb support** | Data/ML teams | 🟠 Lost segment |
| 6 | **No multi-tenant hub** | Platform/DevEx teams | 🟠 Lost segment |
| 7 | **No hosted `graphlume ui`** (team-shared) | Teams | 🟠 Collaboration gap |
| 8 | **`compile`/`brief` not user-facing** | Power users, agentic workflows | 🟡 Hidden value |
| 9 | **`accuracy --compare` not marketed** | Evaluators | 🟡 Conversion gap |
| 10 | **No SOC 2 documentation** | Enterprise procurement | 🟡 Procurement friction |
| 11 | **No Neovim/LSP integration** | OSS/terminal developers | 🟡 Community gap |
| 12 | **PHP SCIP unusable** (Composer advisory block) | PHP teams | 🟡 Accuracy credibility |

---

## 4. CTO Market Capture Strategy

### Vision Statement
> GraphLume is the **compiler-verified code intelligence layer** for the agentic engineering era. Every AI coding agent, every pull request, every CI pipeline — grounded in a graph that tells the agent what it cannot see, not just what it can.

### Three Horizons

```
H1 (Now → Q1 2027): Win the AI Developer mindshare  
H2 (Q2–Q3 2027):   Win the Engineering Team workflow  
H3 (Q4 2027+):     Win the Enterprise platform budget  
```

---

## 5. Horizon 1 — Win AI Developer Mindshare (Now → Q1 2027)

**Thesis:** 2026 is the year AI coding agents became mainstream. The developer who sets up GraphLume once and never goes back to grep is the word-of-mouth engine. Every ship in this horizon is about making that first 10 minutes unforgettable and that first agent session magical.

### H1-F1: `graphlume brief` — Surface the Hidden Gem
**What:** Expose `internal/compile` as `graphlume brief --intent "<task>"` and MCP `action: brief`.  
**Why it wins:** No other tool can generate a **deterministic, citation-first task contract** (scope, constraints, unknowns, acceptance criteria) without calling an LLM. This is the difference between "here are some files" and "here is exactly what you need to know, what you don't, and what not to touch."  
**GTM:** Blog post: *"Why we don't use AI to generate specs — and why that makes ours better."*

### H1-F2: The 2-Minute Demo Video
**What:** Screen recording — Claude Code + `graphlume context` + `graphlume impact` on a real PR, showing `exact` edges, blind spots, and the SARIF annotation in GitHub.  
**Why it wins:** This is the #1 conversion lever. Every code-intelligence tool that grew fast had a demo video before it had a product page.  
**Target:** 10,000 views in first month via HN, dev.to, X/Twitter thread.

### H1-F3: `graphlume accuracy --compare` as a Marketing Weapon
**What:** Dedicated landing page and blog post: *"Benchmark any code-intelligence tool against compiler ground truth on your own repo."*  
**Why it wins:** No other tool lets you measure it head-to-head. This is the "we're so confident we give you the instrument to prove us right" play.  
**CTA:** `graphlume accuracy --compare <competitors-output.csv>` → paste your result → share on X.

### H1-F4: Shell Completion + Progress Bar for `index`
**What:** `graphlume completion bash|zsh|fish|powershell` and a live progress line during `index` (files parsed / total, current phase, estimated time).  
**Why it wins:** Daily-driver tools need shell completion. First-index silence loses users before they ever see a result.

### H1-F5: `graphlume ui --open` + Port Announcement
**What:** Auto-open browser on start; print `http://127.0.0.1:<port>` on the terminal.  
**Why it wins:** Zero friction to discover the portal. Currently requires knowing the default port.

### H1-F6: `graphlume verify` as a user-facing command + MCP tool
**What:** Expose `internal/verify`'s fact/lead split as `graphlume verify` (exit 0 advisory on heuristic, exit 1 fact on compiler-proven violation).  
**Why it wins:** "GraphLume can fail your CI on architecture violations proved by the compiler, not guessed from names" is the most defensible CI claim in the market.

### H1-F7: Fix Bare-Name Disambiguation
**What:** When `callers SomeFunc` has multiple definitions, rank by most-referenced, not first-found.  
**Why it wins:** This is the most visible accuracy failure in demos. It's queued item 7 and needs to ship before any recorded demo.

---

## 6. Horizon 2 — Win the Engineering Team Workflow (Q2–Q3 2027)

**Thesis:** Teams buy tools that fit their existing workflow. The engineering team buyer is the Staff/Principal Engineer or DevEx lead who wants "one CI check that provably catches blast-radius surprises". The conversion path is: GitHub Action → sticky PR comment → team meeting → license.

### H2-F1: `graphlume ci run` — One Umbrella CI Command
**What:** A single command that runs `pr-impact`, `ci check`, `policy check`, `arch check`, `sbom`, `vulns` in configured sequence, with a combined summary and single exit code.  
**Output formats:** `--format markdown|sarif|json` unified report.  
**Why it wins:** Teams currently stitch 5 commands manually. One command = one line in CI YAML.

### H2-F2: Shared Team Portal (Hosted `graphlume ui`)
**What:** `graphlume serve --http --ui` serves the full Studio UI alongside the MCP/REST API, accessible to the whole team through a shared token.  
**Add:** Per-view deep-link URLs (`/map/impact?symbol=UpdateStatus`) that engineers can paste in Slack/Jira.  
**Why it wins:** The portal is the "show your manager" surface. A shared URL beats a screenshot.

### H2-F3: JetBrains Plugin
**What:** IntelliJ Platform plugin reading the same local SQLite index — same callers/impact/tests panel as VS Code, but in IntelliJ/IDEA/GoLand/PyCharm.  
**Why it wins:** Java, Kotlin, and Scala teams (a huge enterprise segment) live in JetBrains. Without this, the VS Code extension is the only editor-native integration.

### H2-F4: Jupyter / `.ipynb` Indexing
**What:** Parse Python cells from `.ipynb` JSON, extract with line-offset mapping, index through the existing Python pipeline.  
**Why it wins:** Data science and ML engineering teams (a fast-growing buyer segment) run their Python in notebooks. Currently GraphLume silently skips them.

### H2-F5: WebSocket Push for Index-Ready Events
**What:** `graphlume serve --http` broadcasts an `index.ready` event over WebSocket when a background re-index completes.  
**Consumers:** Studio UI auto-refreshes the graph; VS Code extension clears the stale badge; CI polling loop exits cleanly.  
**Why it wins:** Eliminates polling. Studio and VS Code become live, not stale-on-reload.

### H2-F6: `watch` Health Indicator Everywhere
**What:**  
- Studio: banner `"Graph is live (last updated 2s ago)"` or `"Graph is stale — re-index running"` or `"Watch failed: DB locked"`.  
- VS Code: status bar item `GraphLume: live ✓` / `GraphLume: stale ⚠`.  
- `autorun.status` feeds both.  
**Why it wins:** Silent staleness is the #1 trust-eroder for a tool that claims to give you current answers.

### H2-F7: GraphLume Teams Pricing Tier (Commercial Launch)
**What:** Apache-2.0 core remains free forever. Introduce:

| Tier | Price | What you get |
|---|---|---|
| **Community** | Free | Full CLI, MCP stdio, VS Code extension, `graphlume ui` local |
| **Teams** | \$29/engineer/month (or \$249/month flat for ≤10) | Shared `serve --http`, scoped tokens, audit log, `index pull` from CI, shared Studio UI, priority support |
| **Enterprise** | Custom | SSO/OIDC, multi-tenant hub, SOC 2 BAA, air-gap installation, SLA, SIEM export |

**GTM:** "Free for solo developers, forever. \$29/engineer to never be surprised by a PR again."

---

## 7. Horizon 3 — Win the Enterprise Platform Budget (Q4 2027+)

**Thesis:** Enterprise buyers don't buy tools; they buy platforms. The enterprise play for GraphLume is to become the **code-intelligence bus** that every internal developer tool (IDEs, CI, ChatOps bots, internal portals, security scanners) talks to.

### H3-F1: SSO / OIDC Authentication for `serve --http`
**What:** OIDC/OAuth 2.0 middleware before the MCP/REST endpoint. Support Okta, Entra ID (Azure AD), Google Workspace, GitHub Enterprise. Map IdP groups to GraphLume roles (`viewer`, `editor`, `admin`).  
**Why it wins:** This is the #1 enterprise procurement blocker. Without it, InfoSec says no.

### H3-F2: Multi-Tenant Index Hub (`graphlume hub`)
**What:** A router process that proxies `graphlume serve` for N projects. Routes by URL path (`/project/<name>/mcp`) or token scope. Each project index is isolated. Hub maintains a directory of registered projects.  
**Why it wins:** A platform team needs one endpoint, not 50. This is the "we replaced our internal tooling" story.

### H3-F3: SOC 2 Type II Preparation
**What:** Control mapping document, evidence collection scripts, audit log in JSONL + export to Splunk/Datadog webhook. "Data Processing Summary" page (what is stored, where, retention, deletion).  
**Why it wins:** Removes the most common procurement blocker in regulated industries (fintech, healthcare, government).

### H3-F4: MCP Resources + Subscriptions for Index State
**What:** Expose index status, architecture rules, and policy config as MCP `resources`. Agents can subscribe to index-state changes and be notified when a re-index completes.  
**Why it wins:** MCP 2.0 resources are the agent-native equivalent of a live database. GraphLume serving resources positions it as the **ground-truth layer** for the agent ecosystem.

### H3-F5: Neovim / LSP Integration
**What:** A lightweight Lua plugin (or LSP server wrapper) that queries GraphLume via CLI `--json` and surfaces callers/impact in the Neovim float window.  
**Why it wins:** Neovim users are heavy CLI users, security researchers, and OSS contributors — the community that writes the blog posts and HN comments that drive OSS adoption.

### H3-F6: GitLab CI / Azure DevOps Native Actions
**What:** GitLab CI template (`.gitlab-ci.yml` include) and Azure DevOps pipeline task (`@graphlume/azure-devops-task`).  
**Why it wins:** GitHub Actions is covered. GitLab is the dominant enterprise DevOps platform. Azure DevOps is mandatory in Microsoft-shop enterprises.

---

## 8. The 5 Moat-Deepening Features (Structural Advantages)

These are features that *cannot be replicated by a SaaS competitor without changing their architecture*:

| Feature | Why it's a moat |
|---|---|
| **`accuracy --compare`** | Only a local tool can run the same compiler ground truth on a customer's private repo that it uses to benchmark itself. SaaS can't offer this without receiving the source. |
| **`compile`/`brief` determinism** | A citation-first task contract generated from a local graph, with no LLM, is byte-reproducible. SaaS tools using LLMs cannot guarantee this. |
| **Confidence tier enforcement at 3 layers** | The SQL CHECK and `model.Edge.Validate` make it structurally impossible to emit a false `exact` edge. SaaS tools can't offer this guarantee without open-sourcing their pipeline. |
| **Policy-as-code with compiler-proven violations** | `graphlume policy check` exits 1 on a violation proved by the Go type checker. A heuristic-only tool's policy gate is advisory by definition. |
| **Zero-network indexing + secrets-never-stored** | Structural: no network socket during index. No value field on the config scanner. These are verifiable by reading the source. SaaS architecturally cannot match this claim. |

---

## 9. 5-Quarter Execution Roadmap

```
Q4 2026 (Now):
  ✅ Svelte/Ruby SCIP, PHP/Ruby LSP fallback
  ✅ MCP frontdoor parity, roots/list discovery  
  ✅ CLI UX (init quality summary, incremental warnings)
  ✅ Studio UI feedback, VS Code callees/explore
  🔲 Record 2-minute demo [H1-F2]
  🔲 Fix bare-name disambiguation [H1-F7]
  🔲 `graphlume verify` command [H1-F6]
  🔲 Shell completion + index progress bar [H1-F4]
  🔲 `graphlume ui --open` [H1-F5]

Q1 2027:
  🔲 `graphlume brief` / `action: brief` [H1-F1]
  🔲 `accuracy --compare` marketing push [H1-F3]
  🔲 `graphlume ci run` umbrella command [H2-F1]
  🔲 WebSocket push for index-ready [H2-F5]
  🔲 `watch` health indicator in Studio + VS Code [H2-F6]
  🔲 Teams pricing page + billing infra [H2-F7]

Q2 2027:
  🔲 Shared team portal (`serve --http --ui`) [H2-F2]
  🔲 JetBrains plugin (IntelliJ Platform) [H2-F3]
  🔲 Jupyter/.ipynb indexing [H2-F4]
  🔲 PHP SCIP fix or tier demotion [gap from audit]
  🔲 Neovim plugin [H3-F5]

Q3 2027:
  🔲 SSO/OIDC for `serve --http` [H3-F1]
  🔲 `graphlume hub` multi-tenant router [H3-F2]
  🔲 SOC 2 control mapping + audit log export [H3-F3]
  🔲 GitLab CI template + Azure DevOps task [H3-F6]

Q4 2027+:
  🔲 MCP resources + subscriptions [H3-F4]
  🔲 Enterprise self-hosted installer (air-gap) 
  🔲 Partial workspace sync (monorepo at scale)
  🔲 `graphlume hub` tenant analytics dashboard
```

---

## 10. GTM Narrative by Segment

### Segment 1 — Solo AI Developer
**Hook:** *"Your agent reads files. GraphLume proves which ones matter — and which calls it's about to get wrong."*  
**Channel:** HN, dev.to, X/Twitter, Claude/Cursor subreddits, agent marketplace listings  
**CTA:** `brew install graphlume && graphlume init --all` in 60 seconds  
**Conversion proof:** The demo video + accuracy numbers

### Segment 2 — Engineering Team / Staff Engineer
**Hook:** *"One `graphlume impact` call before every PR. Blast radius, covering tests, architecture violations — in CI, as SARIF, as a sticky comment."*  
**Channel:** GitHub Marketplace, internal engineering blogs, conference talks (KubeCon, PlatformCon, GoConf)  
**CTA:** `uses: satyendrakumarsingh/graphlume@v1` in your GitHub workflow  
**Conversion proof:** The PR sticky comment + SARIF screenshot in a real repo

### Segment 3 — Platform / DevEx Team
**Hook:** *"Policy as code. `max_blast_radius`, `no_new_cycles`, architecture boundaries — compiler-proven, not guessed. Exits 2 on violation."*  
**Channel:** Internal DevEx Slack communities, platform engineering newsletters, internal champions  
**CTA:** GraphLume Teams trial → `graphlume hub` POC  
**Conversion proof:** SOC 2 doc + SSO demo + compliance checklist

---

## 11. The One-Sentence Investor / Executive Summary

> GraphLume is the **only code-intelligence tool that enforces a hardware-grade trust boundary between compiler-proven facts and heuristic guesses**, runs entirely on the developer's machine with zero network calls, and already serves 40+ AI coding agents over MCP — making it the natural ground-truth layer for the agentic engineering stack that every engineering org is building in 2026–2027.
