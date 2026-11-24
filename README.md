<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.svg">
  <img alt="GraphLume: a local code graph for AI coding agents, with blast radius, callers, routes, tables and tests" src="docs/assets/hero-light.svg" width="100%">
</picture>

<a id="top"></a>
# GraphLume

### Your AI agent reads code. GraphLume makes it *understand* the codebase.

A compiler-backed code graph for **Claude Code, Cursor, Codex, VS Code, Windsurf** and 40+ other agents.<br>
Callers, blast radius, routes, tables and tests in one tool call, each answer with `file:line` evidence and a confidence level.<br>
**One Go binary. Runs on your machine. Your code never leaves it.**

[![CI](https://img.shields.io/github/actions/workflow/status/satyendrakumarsingh/graphlume/ci.yml?branch=main&label=CI&style=flat-square)](https://github.com/satyendrakumarsingh/graphlume/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/satyendrakumarsingh/graphlume?style=flat-square&color=2563EB&label=release)](https://github.com/satyendrakumarsingh/graphlume/releases)
[![Local only](https://img.shields.io/badge/runs-100%25_local-2563eb?style=flat-square)](#-your-code-stays-yours)
[![Languages](https://img.shields.io/badge/languages-206-7c3aed?style=flat-square)](#-languages)
[![MCP](https://img.shields.io/badge/MCP-31_tools-059669?style=flat-square)](docs/reference/mcp-tools.md)
[![License](https://img.shields.io/badge/license-Apache--2.0-10B981?style=flat-square)](LICENSE)

<p>
  <img alt="Claude Code" src="https://img.shields.io/badge/Claude_Code-1f2937?style=flat-square&logo=claude&logoColor=white">
  <img alt="Cursor" src="https://img.shields.io/badge/Cursor-1f2937?style=flat-square&logo=cursor&logoColor=white">
  <img alt="Codex CLI" src="https://img.shields.io/badge/Codex_CLI-1f2937?style=flat-square">
  <img alt="VS Code Copilot" src="https://img.shields.io/badge/VS_Code_Copilot-1f2937?style=flat-square&logo=visualstudiocode&logoColor=white">
  <img alt="Windsurf" src="https://img.shields.io/badge/Windsurf-1f2937?style=flat-square&logo=windsurf&logoColor=white">
  <img alt="Gemini CLI" src="https://img.shields.io/badge/Gemini_CLI-1f2937?style=flat-square&logo=googlegemini&logoColor=white">
  <img alt="Zed" src="https://img.shields.io/badge/Zed-1f2937?style=flat-square&logo=zedindustries&logoColor=white">
  <img alt="JetBrains" src="https://img.shields.io/badge/JetBrains-1f2937?style=flat-square&logo=jetbrains&logoColor=white">
  <img alt="Cline" src="https://img.shields.io/badge/Cline-1f2937?style=flat-square">
  <img alt="Goose" src="https://img.shields.io/badge/Goose-1f2937?style=flat-square">
  <img alt="and 30+ more" src="https://img.shields.io/badge/+30_more-059669?style=flat-square">
</p>

**[Quickstart](#-quickstart-in-60-seconds)** · **[See it answer](#-see-it-answer)** · **[What it can do](#-what-it-can-do)** · **[Why trust it](#-why-you-can-trust-the-answers)** · **[Compare](#-how-it-compares)** · **[Docs](#-documentation)**

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/demo-dark.svg">
  <img alt="Terminal: graphlume callers lists callers marked exact (compiler); graphlume languages lists languages by tier" src="docs/assets/demo-light.svg" width="100%">
</picture>

</div>

---

## The problem

AI coding agents are excellent at writing code and poor at knowing **what else that code touches**. Ask one to change a function and it greps for the name, opens a dozen files, guesses which matches are real callers, and spends most of its context window on reading instead of thinking. Then it misses the caller that went through an interface.

**GraphLume gives the agent the map.** It indexes your repository once into a local code graph (definitions, calls, imports, HTTP routes, database tables, events and tests), keeps it current as files change, and answers the questions an agent actually needs answered:

| Your agent asks | GraphLume answers with |
|---|---|
| *"Who calls `UpdateStatus`?"* | Every call site with `file:line`, each marked `exact (compiler)`, `high`, `medium` or `low` |
| *"What breaks if I change it?"* | The blast radius: direct and indirect dependents, the tests that reach them, a risk score, and what it **could not** see |
| *"I need to fix the webhook retry bug. Where do I start?"* | A bounded context pack: the few files, symbols, tests and tables that matter, instead of the whole tree |
| *"Which service calls this endpoint?"* | Cross-repository links between HTTP clients and routes, and between readers and writers of shared tables |
| *"Is this PR safe to merge?"* | A PR blast-radius report, architecture and policy checks, and SARIF for GitHub code scanning |

<br>

<div align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg">
  <img alt="GraphLume Architecture: Codebase to Engine to AI Coding Agents" src="docs/assets/architecture-light.svg" width="100%">
</picture>
</div>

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
<summary>Windows, Docker and other options</summary>

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/install.ps1 | iex

# Scoop (by manifest URL)
scoop install https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/packaging/scoop/graphlume.json
```

```bash
# Docker
docker run --rm -v "$PWD:/workspace" ghcr.io/satyendrakumarsingh/graphlume index
```

Every option, including pinned versions and the faster cgo parser build: [installation guide](docs/getting-started/installation.md).
</details>

**2. Set up your project and your agents in one command**

```bash
cd your-project
graphlume init --all
```

This walks you through the compiler indexers your languages need (for each one it says what is missing, what it would download, from where and about how big, and asks first; toolchains and anything that runs your build default to no), builds the index in `.graphlume/index.db`, registers the MCP server in every coding agent it finds on your machine, and adds a short guidance block to `AGENTS.md` so the agent reaches for GraphLume before it reaches for grep.

**3. Ask your agent**

> *"What breaks if I change `<your function>`?"*

That's it. The index refreshes itself as you and your agent edit files.

<details>
<summary>🤖 Or let your agent install it</summary>

Paste this into Claude Code, Cursor or any terminal agent:

```text
Read https://raw.githubusercontent.com/satyendrakumarsingh/graphlume/main/llms-install.md and set up GraphLume for this repository.
```
</details>

---

## 👀 See it answer

Real output, run on this repository. Every caller below was proved by the Go type checker, not guessed from a name match:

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

And the blast radius, the way an agent receives it through MCP. It leads with the verdict, then states the limits of what it knows instead of hiding them:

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

## 🧰 What it can do

<table>
<tr>
<td width="50%" valign="top">

### 🤖 For your coding agent
**32 MCP tools** in four profiles, so you choose how much schema enters the agent's context: `minimal` (8 tools, the default), `standard`, `full`, or `compact`, a single front-door tool of about 680 tokens.

- `context`: the minimum files, symbols and tests for a task
- `callers` · `references` · `impact` · `tests`
- `explore`: definition, callers, callees, routes and tests in one call
- `trace`: how A reaches B, through waypoints you name
- `plan` · `rename` · `patch`: plan and dry-run a change before writing it
- `endpoints` · `tables` · `config` · `deadcode` · `hotspots` · `owners`
- `estate`: links, callers and impact across a multi-repository estate (`serve --estate`)

[Full tool reference →](docs/reference/mcp-tools.md)
</td>
<td width="50%" valign="top">

### 🔍 For every pull request
- `graphlume pr-impact`: changed lines → symbols → callers → tests, as a Markdown PR comment
- `graphlume ci check`: blast radius plus architecture rules, as Markdown or **SARIF 2.1.0**
- `graphlume policy check`: **policy as code** in `.graphlume.yml`, with a maximum blast radius, no new dependency cycles, architecture boundaries and cross-repo contract checks. Non-zero exit on violation, and SARIF for GitHub code scanning
- A ready-made **GitHub Action** (`action.yml`) with a sticky PR comment

</td>
</tr>
<tr>
<td valign="top">

### 🏢 For microservices and many repos
- `graphlume system`: one graph across many repositories, linking HTTP clients to the routes they call and services to the tables they share
- `graphlume system contracts`: calls whose method or path no longer matches any route
- `graphlume system callers` / `impact`: callers and blast radius across repositories, through calls into a Go module another member defines
- `graphlume workspace sync` / `links`: a persistent cross-service link database that marks a link **stale** when either side is re-indexed
- `graphlume workspace detect`: finds the services in a monorepo or a folder of repos

</td>
<td valign="top">

### 👥 For teams
- `graphlume serve --http`: one shared index over **MCP Streamable HTTP** and a **REST API with OpenAPI 3.1** (LangGraph, CrewAI, your own scripts)
- **Named tokens** with a scope (profile, tools), an expiry and a **role**. A `viewer` never writes, an `editor` may, and an `admin` also sees every project on the server
- An **audit log** that names the token behind every call
- `graphlume ui`: a local, loopback-only web portal to browse the graph
- **Index once in CI, pull everywhere**: `graphlume index pull` downloads the index CI built for your commit (a GitHub Actions artifact, fetched with your own `gh` login) and verifies it before installing

</td>
</tr>
<tr>
<td valign="top">

### 🧭 For understanding a codebase
- `graphlume tour`: a reading order from the entry points (routes, mains) along their call paths
- `graphlume communities`: groups files into modules with Leiden clustering, and ranks the most central ones by PageRank
- `graphlume hotspots`: churn × size, plus files that change together with no import between them
- `graphlume owners` · `bus-factor`: who knows the code a change lands in

</td>
<td valign="top">

### ✂️ For your token budget
- `graphlume pack`: the repository (or a prefix of it) as one XML, Markdown or JSON prompt, with secrets redacted
- `git diff | graphlume minimize-diff`: diffs without the noise
- `outline`: a file's structure without the function bodies
- Answers are **bounded and paged**, so a hub function with 5,000 callers never floods the context

</td>
</tr>
</table>

---

## ✅ Why you can trust the answers

Most code tools give an agent a list. GraphLume gives it a list **and how sure it is about every row**, because an agent that cannot tell a proven caller from a name collision will treat both the same.

> [!IMPORTANT]
> **Every relationship carries a confidence level and its evidence.**
> `exact` means a compiler proved it (Go's type checker, or a SCIP indexer for TypeScript, Java, Python and others), and nothing else may claim it. This is enforced in the code, in the database schema and at commit time. `high`, `medium` and `low` are graded heuristics. When a name could mean too many things, GraphLume **refuses to guess** and says so.

**It tells you what it cannot see.** An empty answer is reported as "nothing found", never "nothing breaks". Truncated traversals, unresolved references and files it could not parse are named in the answer, so the agent knows when to look further.

**Measured, not claimed.** Hand-checked on 14 open-source projects the work was not tuned on ([full record](docs/verification/2026-11-13/README.md)):

| What was checked | Result |
|---|---|
| Edges marked `high` that are correct | **405 / 420 (96%)** |
| Calls in the sampled files that were found | **450 / 529 (85%)** |
| Definitions found in 14 languages | **3,081 / 3,106**, with 12 spurious |
| Definitions in 36 further languages | **97% precision**, 85% recall |
| Kubernetes (16,486 files, 274,838 symbols) | Indexed in 260 s; references resolved in 57 s |
| This repository (1,394 files) | **97.3%** of 61,568 relationships compiler-proven |

---

## ⚖️ How it compares

| | grep / ripgrep | Embeddings / vector RAG | Name-matching code graphs | **GraphLume** |
|---|:---:|:---:|:---:|:---:|
| Finds callers through interfaces and methods | ❌ | ❌ | ⚠️ by name | ✅ compiler-resolved |
| Says how sure it is, per answer | ❌ | ❌ | ❌ | ✅ `exact` / `high` / `medium` / `low` |
| Refuses ambiguous matches instead of guessing | n/a | ❌ | ❌ | ✅ |
| Blast radius with the tests that cover it | ❌ | ❌ | ⚠️ | ✅ |
| HTTP routes, DB tables and events in the graph | ❌ | ❌ | ⚠️ | ✅ |
| Links services across repositories | ❌ | ❌ | ❌ | ✅ |
| Keeps up with edits without a re-index | ✅ | ❌ | ⚠️ | ✅ content-hash refresh |
| Runs fully offline, no API keys | ✅ | ❌ usually | ✅ | ✅ |

Measured side by side with two other code-graph tools, GraphLume returned the smallest and fastest answers, and one of the others indexed fastest: [benchmarks](BENCHMARKS.md#against-other-code-graph-tools).

---

## 🔌 Works with every agent

`graphlume init --all` (or `graphlume setup`) detects and configures **40+ agents and editors**: Claude Code, Claude Desktop, Cursor, Codex CLI, VS Code and Copilot, Windsurf, Zed, Gemini CLI, JetBrains AI and Junie, Cline, Roo Code, Kilo Code, Continue, Goose, Amp, Warp, Kiro, OpenCode, Qwen Code, Amazon Q, Augment and more. Use `--local` to write project-scoped configs only.

<details>
<summary>Manual configuration</summary>

**Claude Code**
```bash
claude mcp add graphlume -- graphlume serve
```

**Cursor, Windsurf, Gemini CLI and other `mcp.json` clients**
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

**Shell-first agents and scripts**: every command takes `--json`.
```bash
graphlume callers RegisterProject --json
graphlume tool call impact symbol=CanonicalPath
```

**REST**: `graphlume serve --http 127.0.0.1:7788` serves `/api/v1/tools/{name}` and `/api/v1/openapi.json`. See [protocols](docs/guides/protocols.md).
</details>

---

## 🌐 Languages

**206 languages**, in four tiers, so you know exactly what you get for each:

| Tier | Count | What you get |
|---|---:|---|
| **Typed** | 12 | Definitions, imports and receiver-aware references that reach `high`; `exact` with a compiler indexer. Go, TypeScript, JavaScript, Python, Java, Kotlin, C#, C++, Rust, Ruby, PHP, Scala |
| **Resolved** | 35 | Definitions, and references bound across files. Swift, Dart, Elixir, Lua, Bash, Zig, Haskell, Solidity, Vue, Svelte and more |
| **Parsed** | 68 | Definitions and search |
| **Text only** | 91 | Full-text search |

Go is type-checked out of the box. `graphlume indexers install` adds SCIP compiler indexers for other languages, and `graphlume languages` prints the full list.

---

## 🔒 Your code stays yours

- **No network.** Indexing and queries make no network requests: no telemetry and no cloud.
- **Secrets are redacted** (`.env*`, keys, credential patterns) before anything is stored.
- **Safe on untrusted repositories.** A repository's own `.graphlume.yml` can only choose what to index. Running a compiler indexer is something only your own user config can allow. Reads are confined to the repository root, so symlink escapes, `../` paths and FIFOs are refused.
- **Bounded memory.** Indexing runs under a memory budget, and very large repositories stream their file discovery.

Details: [security model](docs/security.md) · [architecture](docs/architecture.md).

---

## 🧹 Easy to remove

```bash
graphlume clean            # this project: index, git hooks, guidance blocks, project MCP configs
graphlume uninstall        # everything: every project, every agent config, ~/.graphlume
graphlume clean --dry-run  # show what would be removed, change nothing
```

`clean` refuses to run in your home directory or in a folder that is not a project, and it leaves Homebrew and Scoop installs to their package manager.

---

## 📚 Documentation

| | |
|---|---|
| **Start** | [Installation](docs/getting-started/installation.md) · [Quickstart](docs/getting-started/quickstart.md) · [Agent integration](docs/getting-started/agent-integration.md) |
| **Use** | [CLI reference](docs/CLI.md) · [MCP tools](docs/reference/mcp-tools.md) · [HTTP, REST and team servers](docs/guides/protocols.md) |
| **Trust** | [Benchmarks](BENCHMARKS.md) · [Accuracy](docs/accuracy.md) · [Verification records](docs/verification/2026-11-13/README.md) · [Security](docs/security.md) |
| **Build** | [Architecture](docs/architecture.md) · [Contributing](.github/CONTRIBUTING.md) · [Changelog](CHANGELOG.md) |

---

<div align="center">

**If GraphLume saves your agent a few hundred tool calls, give it a ⭐. It helps others find it.**

<sub>Apache-2.0 · Built for developers who verify before they ship.</sub>

[Back to top ↑](#top)

</div>
