<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg">
  <img alt="GraphLume: a local, compiler-backed code graph for AI coding agents" src="docs/assets/hero-light.svg" width="100%">
</picture>

<a id="top"></a>
# GraphLume

### Your AI agent reads files. GraphLume maps the *consequences*.

A local, compiler-backed code graph for **AI coding agents, CI pipelines, and developers**.<br>
Callers, blast radius, HTTP routes, DB tables, and covering tests in one call — every answer backed by `file:line` evidence, a confidence tier, and what GraphLume **could not see**.<br>
**Single Go binary · 100% local · Zero cloud, API keys, or telemetry.**

[![CI](https://img.shields.io/github/actions/workflow/status/satyendrakumarsingh/graphlume/ci.yml?branch=main&label=CI&style=flat-square)](https://github.com/satyendrakumarsingh/graphlume/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/satyendrakumarsingh/graphlume?style=flat-square&color=2563EB&label=release)](https://github.com/satyendrakumarsingh/graphlume/releases)
[![MCP](https://img.shields.io/badge/MCP-43_tools-059669?style=flat-square)](docs/reference/mcp-tools.md)
[![Languages](https://img.shields.io/badge/languages-206-7c3aed?style=flat-square)](#-languages)
[![License](https://img.shields.io/badge/license-Apache--2.0-10B981?style=flat-square)](LICENSE)

<sub>Works with <b>Claude Code</b> · <b>Cursor</b> · <b>Codex CLI</b> · <b>VS Code Copilot</b> · <b>Windsurf</b> · <b>Gemini CLI</b> · <b>Zed</b> · <b>JetBrains</b> · <b>Cline</b> · <b>Goose</b> · <a href="#-works-with-every-agent">+30 more</a></sub>

**[Quickstart (60s)](#-quickstart-in-60-seconds)** · **[See it answer](#-see-it-answer)** · **[Product tour](#-built-for-agents-developers-and-ci)** · **[Benchmarks & trust](#-why-you-can-trust-the-answers)** · **[Compare](#-how-it-compares)** · **[Docs](#-documentation)**

</div>

---

## Why GraphLume

AI coding agents are great at writing code and bad at knowing **what else that code touches**.

| Without GraphLume | With GraphLume |
|---|---|
| Greps for a symbol name, reads 12+ files, burns context | One `context` or `impact` call returns the minimal relevant slice |
| Misses callers behind interfaces, aliases, or re-exports | Resolves calls via Go's type checker, SCIP compilers, or LSPs |
| Treats a lucky text match the same as a proven call | Tags every edge `exact` (compiler), `high`, `medium`, or `low` |
| Assumes *"no matches"* means *"safe to delete"* | Explicitly reports unexpanded depth, unparsed files, and blind spots |

| Your agent asks | GraphLume answers with |
|---|---|
| *"Who calls `UpdateStatus`?"* | Every call site with `file:line` and `exact (compiler)` / `high` / `medium` / `low` |
| *"What breaks if I change it?"* | Direct & indirect dependents, covering tests, risk score, and what it **could not** see |
| *"Where do I start on this bug?"* | A bounded `context` pack of the files, symbols, tests, and DB tables that matter |
| *"Which service calls this endpoint?"* | Cross-repo links between HTTP clients and routes, and shared database tables |
| *"Is this PR safe to merge?"* | A PR blast-radius comment, architecture & policy gates, and SARIF 2.1.0 |

---

## 👀 See it answer

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/demo-dark.svg">
  <img alt="Terminal: graphlume callers lists callers marked exact (compiler); graphlume languages lists languages by tier" src="docs/assets/demo-light.svg" width="100%">
</picture>
</div>

Real output run on this repository. Every caller below was proved by the Go type checker — not guessed from a name match:

```console
$ graphlume callers RegisterProject
10 caller(s) of RegisterProject (internal/multirepo/registry.go:247) are recorded, at 13 call sites.

KIND   SYMBOL                                 EVIDENCE                                 CONFIDENCE
CALLS  TestCleanCommandDefault                internal/cli/clean_test.go:29            exact (compiler)
CALLS  newInitCmd                             internal/cli/init.go:106                 exact (compiler)
CALLS  TestWorkspaceListCLI                   internal/cli/workspace_test.go:80        exact (compiler)
CALLS  TestProjectsActionIsScopedUnlessLocal  internal/mcp/discovery_scope_test.go:31  exact (compiler)
CALLS  TestConcurrentRegistryMutations        internal/multirepo/registry_test.go:107  exact (compiler)
...
```

And the blast radius as an agent receives it over MCP — leading with the risk verdict and **explicitly naming what could not be seen**:

```text
CanonicalPath (internal/multirepo/registry.go:69): 11 direct, 45 indirect.
Risk moderate or higher (59/100; the analysis was cut at depth 3).

note:  public_api (+25): The target is exported. Callers outside this repository are not indexed.
note:  observed_tests (-10): 38 of the impacted symbols are test code, so a change here is at least partly guarded.
note:  NOT VISIBLE (unexpanded_frontier): symbols beyond depth 3 are affected-status unknown, not unaffected.
note:  This is a LOWER BOUND. Do not treat an empty result as proof that nothing breaks.

- direct newCleanCmd        internal/cli/clean.go:198      [exact]
- direct listProjects       internal/mcp/discovery.go:305  [exact]
- direct RegisterProject    internal/multirepo/registry.go:251  [exact]
...
```

---

## ⚡ Quickstart in 60 seconds

**1. Install**

```bash
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/install.sh | sh

# Homebrew
brew install satyendrakumarsingh/tap/graphlume

# Go toolchain
go install github.com/satyendrakumarsingh/graphlume/cmd/graphlume@latest
```

<details>
<summary>Windows, Scoop, Docker, and agent-assisted install</summary>

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/install.ps1 | iex

# Scoop
scoop install https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/packaging/scoop/graphlume.json
```

```bash
# Docker
docker run --rm -v "$PWD:/workspace" ghcr.io/satyendrakumarsingh/graphlume index
```

Or paste into Claude Code / Cursor / Codex:
```text
Read https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/llms-install.md and set up GraphLume for this repository.
```

All install options (pinned releases, cgo build, verification): [installation guide](docs/getting-started/installation.md).
</details>

**2. Index your repo and wire your agents in one command**

```bash
cd your-project
graphlume init --all
```

`init --all` guides you through compiler indexers for your stack (always asking before downloading; build-executing tools default to `No`), builds `.graphlume/index.db`, registers the MCP server across detected coding agents, and adds a short `AGENTS.md` block so your agent reaches for GraphLume before `grep`.

**3. Explore or ask your agent**

* In your agent: *"What breaks if I change `<your function>`?"*
* In your browser: `graphlume ui` (local loopback graph explorer)

The graph stays current automatically via `watch`, git hooks, and working-tree checks before every `serve` call.

---

## 🧰 Built for agents, developers, and CI

<table>
<tr>
<td width="50%" valign="top">

### 🤖 For AI Coding Agents (MCP)
**43 tools** across 4 context-budgeted profiles so you control schema size:
* `compact`: 1 front-door tool (**~680 tokens**) for tight context windows
* `minimal` *(default)*: 8 core navigation tools
* `standard` (19) & `full` (43; 42 without an estate): up to 9,367 tokens

* **Understand:** `context`, `explore`, `overview`, `search`, `symbol`, `definition`, `callers`, `callees`, `references`, `implementations`, `trace`
* **Change safely:** `impact`, `tests`, `plan`, `diff`, `blindspots`, `rename`, `patch`, `coverage`
* **Inspect & save tokens:** `endpoints`, `tables`, `config`, `deadcode`, `hotspots`, `owners`, `outline`, `graphlume pack`, `minimize-diff`

[Full MCP tool reference →](docs/reference/mcp-tools.md)

</td>
<td width="50%" valign="top">

### 🖥️ For Developers (Web UI, VS Code & CLI)
Explore the exact same graph your agent queries:

* **Web Portal (`graphlume ui`):** local loopback UI with Map, Impact Rings, Dependency Matrix (with cycles), Risk Treemap, Call Flow, Trace A→B, and Rename Planner
* **VS Code Extension (`editors/vscode`):** cursor-driven `Show callers`, `Show callees`, `Explore symbol`, `Show what this could break`, `Show tests`, and `Show implementations` with confidence tiers and caveats
* **Safe Refactoring & Onboarding:** `rename` (dry-run by default), `move` (Go declarations + import rewrites), `tour` (guided reading order), `communities` (Leiden + PageRank), `hotspots`, `bus-factor`
* **Diagnostics & Scripting:** `--json` on every command, `graphlume tool call`, and `graphlume doctor`

</td>
</tr>
<tr>
<td valign="top">

### 🛡️ For Pull Requests, Architecture & Security (CI)
Gate changes and audit dependencies offline:

* `graphlume pr-impact`: changed lines → symbols → callers → tests as a Markdown PR comment
* `graphlume ci check`: blast radius + architecture rules as Markdown or **SARIF 2.1.0**
* `graphlume policy check`: policy-as-code in `.graphlume.yml` (`max_blast_radius`, `no_new_cycles`, `architecture`, `contracts`) with non-zero CI exit codes
* `graphlume arch check` / `arch adr`: enforce module boundaries and read ADRs
* `graphlume sbom` / `vulns`: offline CycloneDX 1.5 SBOMs and OSV advisory checks
* **GitHub Action (`action.yml`):** indexes, imports SCIP, checks policy, posts sticky PR comments, and uploads artifacts

</td>
<td valign="top">

### 🏢 For Microservices & Teams
Scale across repositories and engineering orgs:

* `graphlume system`: cross-repo graph linking HTTP clients to routes and services to shared DB tables; `system contracts` flags broken client calls
* `graphlume system callers` / `impact`: cross-repo Go call and method resolution
* `graphlume workspace detect` / `sync`: persistent cross-service link tracking with staleness detection
* `graphlume serve --http`: **MCP Streamable HTTP** + **REST API (OpenAPI 3.1)** with scoped role tokens (`viewer`, `editor`, `admin`) and audit logging
* `graphlume index pull`: download and verify CI-built indexes locally via `gh`

</td>
</tr>
</table>

---

## ✅ Why you can trust the answers

> [!IMPORTANT]
> **Every relationship carries a confidence tier and `file:line` evidence.**
> `exact` means a compiler proved it (Go's type checker or a pinned SCIP indexer) — enforced in code, schema, and commit checks. `high` (96% measured accuracy), `medium` (96%), and `low` (66%) are graded heuristics. When a name is ambiguous, GraphLume **refuses to guess** and lists candidates instead.

* **Audit accuracy on your own repo:** Run `graphlume accuracy` against compiler ground truth to measure per-tier and per-language precision, recall, and F1 on your codebase.
* **Explicit blind spots:** Empty means *"nothing found"*, never *"nothing breaks"*. Depth cutoffs, unresolved references, and unparsed files are always named.
* **Measured, not claimed:** Hand-checked on 14 open-source projects the resolver was not tuned on ([full verification record](docs/verification/2026-11-13/README.md) · [benchmarks](BENCHMARKS.md)):

| Benchmark | Measured result |
|---|---|
| `high`-confidence edges correct (14 projects) | **405 / 420 (96%)** |
| Calls found in sampled files | **450 / 529 (85%)** |
| Definitions found (14 primary languages / 36 further) | **3,081 / 3,106** · **97% precision** (85% recall) |
| First line of an answer matches reality | **40 / 42 answers** |
| Linux kernel (`1.5M+` symbols) single-symbol `callers` | **0.66 s** from cold process |
| Django (`7,090` files) incremental update (2-file edit / unchanged) | **0.83–1.06 s** / **0.13–0.21 s** |
| Kubernetes (`16,486` files, `274,838` symbols) | Indexed in **260 s**; resolved in **57 s** |
| This repository (`1,394` files) | **97.3%** of 61,568 relationships compiler-proven |

<br>

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <img alt="GraphLume Architecture: Codebase to Engine to AI Coding Agents" src="docs/assets/architecture-light.svg" width="100%">
</picture>
</div>

---

## ⚖️ How it compares

| Capability | grep / ripgrep | Vector RAG / Embeddings | Name-matching graphs | **GraphLume** |
|---|:---:|:---:|:---:|:---:|
| Resolves callers through interfaces & methods | ❌ | ❌ | ⚠️ by name | ✅ compiler-resolved |
| Per-edge confidence tier & evidence | ❌ | ❌ | ❌ | ✅ `exact` / `high` / `medium` / `low` |
| Refuses ambiguous matches instead of guessing | n/a | ❌ | ❌ | ✅ |
| Blast radius with covering tests & caveats | ❌ | ❌ | ⚠️ | ✅ |
| HTTP routes, DB tables & events in graph | ❌ | ❌ | ⚠️ | ✅ |
| Cross-repository service & contract links | ❌ | ❌ | ❌ | ✅ |
| Stays current with edits without full re-index | ✅ | ❌ | ⚠️ | ✅ ~1s incremental hash refresh |
| Runs 100% offline, zero API keys | ✅ | ❌ usually | ✅ | ✅ |

Side-by-side comparison against other code-graph tools: [BENCHMARKS.md](BENCHMARKS.md#against-other-code-graph-tools).

### Honest limits
* **Not semantic / vector search:** GraphLume indexes structure, symbols, calls, routes, and tables—not natural-language embeddings of docstrings.
* **Not a runtime profiler:** Dynamic reflection, `eval`, or runtime-constructed dispatch cannot be statically proved; GraphLume surfaces those gaps as blind spots rather than fabricating edges.

---

## 🔌 Works with every agent

`graphlume init --all` (or `graphlume setup`) configures **40+ agents and editors**: Claude Code, Claude Desktop, Cursor, Codex CLI, VS Code & Copilot, Windsurf, Zed, Gemini CLI, JetBrains AI & Junie, Cline, Roo Code, Kilo Code, Continue, Goose, Amp, Warp, Kiro, OpenCode, Qwen Code, Amazon Q, Augment, and more. Use `--local` for project-scoped config only.

Even if launched before indexing, `graphlume serve` stays alive, discovers workspace roots via MCP `roots/list`, and returns actionable setup guidance until the index is built.

<details>
<summary>Manual configuration (Claude Code, Cursor, Codex, CLI, REST)</summary>

**Claude Code**
```bash
claude mcp add graphlume -- graphlume serve
```

**Cursor, Windsurf, Gemini CLI, and other `mcp.json` clients**
```json
{
  "mcpServers": {
    "graphlume": { "command": "graphlume", "args": ["serve"] }
  }
}
```

**Codex CLI** (`~/.codex/config.toml`)
```toml
[mcp_servers.graphlume]
command = "graphlume"
args = ["serve"]
```

**Shell-first agents & scripts**
```bash
graphlume callers RegisterProject --json
graphlume tool call impact symbol=CanonicalPath
```

**REST & OpenAPI 3.1**: `graphlume serve --http 127.0.0.1:7788` serves `/api/v1/tools/{name}` and `/api/v1/openapi.json`. See [protocols](docs/guides/protocols.md).
</details>

---

## 🌐 Languages

**206 languages** across four explicit tiers so you always know your coverage:

| Tier | Count | What you get |
|---|---:|---|
| **Typed** | 12 | Definitions, imports, receiver-aware references (`high`), and `exact` with a compiler indexer: Go, TypeScript, JavaScript, Python, Java, Kotlin, C#, C++, Rust, Ruby, PHP, Scala |
| **Resolved** | 35 | Definitions and cross-file reference binding (Swift, Dart, Elixir, Lua, Bash, Zig, Haskell, Solidity, Vue, Svelte, and more) |
| **Parsed** | 68 | Definitions and full-text search |
| **Text only** | 91 | Full-text search |

Go is type-checked out of the box. `graphlume indexers install` adds pinned SCIP compiler indexers (including TypeScript/JavaScript, Python, Java, C#, Ruby, plus Vue/Svelte TS mirror staging), and `graphlume resolve --lsp` can query installed language servers (`ruby-lsp`, `phpactor`, `intelephense`, `typescript-language-server`, `pyright`, `rust-analyzer`, `clangd`, etc.) for unresolved references. Run `graphlume languages` for the full list.

---

## 🔒 Security & supply chain

- **Zero network calls:** Indexing and queries never phone home or send code anywhere.
- **Secrets redacted:** `.env*`, keys, and credential patterns are redacted before storage.
- **Safe on untrusted repos:** `.graphlume.yml` can only select what to index — only your user config can authorize compiler indexers or build execution. Symlink escapes, `../` traversals, and FIFOs are rejected.
- **Memory-bounded:** Enforces soft memory limits and streams discovery on massive monorepos.
- **Signed releases:** Release artifacts are signed via Cosign keyless OIDC with Syft SPDX SBOMs and GitHub in-toto provenance attestations.

Details: [security model](docs/security.md) · [architecture](docs/architecture.md).

---

## 🧹 Easy to remove

```bash
graphlume clean            # remove this project's index, hooks, guidance blocks, and local MCP config
graphlume uninstall        # remove all project indexes, agent registrations, and ~/.graphlume
graphlume clean --dry-run  # preview changes without modifying anything
```

---

## 📚 Documentation

| | |
|---|---|
| **Start** | [Installation](docs/getting-started/installation.md) · [Quickstart](docs/getting-started/quickstart.md) · [Agent integration](docs/getting-started/agent-integration.md) |
| **Use** | [CLI reference](docs/CLI.md) · [MCP tools](docs/reference/mcp-tools.md) · [HTTP, REST & team servers](docs/guides/protocols.md) |
| **Trust** | [Benchmarks](BENCHMARKS.md) · [Accuracy](docs/accuracy.md) · [Verification records](docs/verification/2026-11-13/README.md) · [Security](docs/security.md) |
| **Build** | [Architecture](docs/architecture.md) · [Contributing](.github/CONTRIBUTING.md) · [Changelog](CHANGELOG.md) |

---

<div align="center">

**If GraphLume saves your agent a few hundred tool calls, give it a ⭐.**

<sub>Apache-2.0 · Built for developers who verify before they ship.</sub>

[Back to top ↑](#top)

</div>
