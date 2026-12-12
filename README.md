<div align="center">

<a id="top"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.png">
  <img alt="GraphLume shows the function being changed, its callers marked exact, high or medium confidence, and the route, database table and test it reaches" src="docs/assets/hero-light.png" width="100%">
</picture>

# GraphLume

**The local code knowledge graph and MCP server for AI coding agents.**

Callers, blast radius, routes, database tables and tests in one tool call,<br>
every answer backed by `file:line` evidence and a confidence level.

[![CI](https://img.shields.io/github/actions/workflow/status/sutrakam/graphlume/ci.yml?label=CI&style=flat-square&color=111315)](https://github.com/sutrakam/graphlume/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/sutrakam/graphlume?label=release&style=flat-square&color=0a7468)](https://github.com/sutrakam/graphlume/releases/latest)
[![Go Reference](https://img.shields.io/badge/go-reference-111315?style=flat-square&logo=go&logoColor=white)](https://pkg.go.dev/github.com/satyendrakumarsingh/graphlume)
[![MCP tools](https://img.shields.io/badge/MCP-55_tools-111315?style=flat-square)](docs/reference/mcp-tools.md)
[![Languages](https://img.shields.io/badge/languages-206-111315?style=flat-square)](#languages)
[![License](https://img.shields.io/badge/license-Apache--2.0-111315?style=flat-square)](LICENSE)

[Quickstart](#quickstart) · [User guide](docs/USER_GUIDE.md) · [See it](#see-it-in-action) · [How it works](#how-it-works) · [Capabilities](#capabilities) · [Integrations](#interfaces-and-integrations) · [Trust](#why-the-answers-can-be-trusted) · [FAQ](#faq) · [Docs](#documentation)

</div>

---

## Contents

1. [What is GraphLume?](#what-is-graphlume)
2. [See it in action](#see-it-in-action)
   - [On the command line](#on-the-command-line)
   - [In the browser](#in-the-browser)
3. [Quickstart](#quickstart)
4. [How it works](#how-it-works)
5. [Capabilities](#capabilities)
6. [Interfaces and integrations](#interfaces-and-integrations)
   - [Coding agents](#coding-agents)
   - [GitHub Action](#github-action)
7. [Why the answers can be trusted](#why-the-answers-can-be-trusted)
   - [How confidence levels are assigned](#how-confidence-levels-are-assigned)
8. [How it compares](#how-it-compares)
9. [Languages](#languages)
10. [Security and privacy](#security-and-privacy)
11. [FAQ](#faq)
12. [Documentation](#documentation)
13. [Contributing and license](#contributing-and-license)

## What is GraphLume?

GraphLume is an open-source, local-first code intelligence engine. It indexes a repository into a **code knowledge graph** (definitions, calls, imports, HTTP routes, database tables, events, configuration and tests) and serves it to AI coding agents over the [Model Context Protocol (MCP)](https://modelcontextprotocol.io), a CLI and a REST API.

Think of it as the **change-safety layer for AI coding agents**. Agents such as Claude Code, Cursor, Codex, GitHub Copilot, Windsurf and Gemini CLI use it to answer the questions that decide whether a change is safe, without reading the whole codebase. Each relationship records how it was established (`exact`, `high`, `medium` or `low`) and where it was found, so an agent can tell a compiler-proven caller from a name match.

| Your agent asks | GraphLume answers with |
|---|---|
| *Who calls `UpdateStatus`?* | Every call site with `file:line`, each marked `exact (compiler)`, `high`, `medium` or `low` |
| *What breaks if I change it?* | Direct and indirect dependents, the tests that reach them, a risk score, and what it **could not** see |
| *Where do I start on the webhook retry bug?* | A bounded context pack: the few files, symbols, tests and tables that matter |
| *Which service calls this endpoint?* | HTTP, gRPC, GraphQL, WebSocket and MCP calls joined to the route that serves them, through gateway route tables, down to the tables it reads and writes, across repositories |
| *What did my session change?* | The indexed definitions your working-tree diff touched, their callers and the tests to run, within a token budget |
| *Is this pull request safe to merge?* | A blast-radius report, architecture and policy checks, and SARIF for GitHub code scanning |

## See it in action

Real output from the bundled demo monorepo: Go services, a TypeScript app, SQL migrations and Kafka events (`internal/cli/testdata/demo-workspace`). Long paths are shortened with `…`.

### On the command line

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/cli-tour-dark.png">
  <img alt="Four terminal sessions: graphlume callers flags an ambiguous name and lists compiler-proven callers; graphlume policy check fails with three architecture violations; graphlume api and db list routes and table reads and writes; graphlume impact reports a blast radius with a risk of 81 out of 100" src="docs/assets/cli-tour-light.png" width="100%">
</picture>

<details>
<summary><b>Text version</b>, run on this repository</summary>

Real output from this repository. Every caller below was proved by the Go type checker:

```console
$ graphlume callers RegisterProject
14 caller(s) of RegisterProject (internal/multirepo/registry.go:287) are recorded, at 18 call sites.

KIND   SYMBOL                                 EVIDENCE                                 CONFIDENCE
CALLS  TestCleanCommandDefault                internal/cli/clean_test.go:29            exact (compiler)
CALLS  newInitCmd                             internal/cli/init.go:187                 exact (compiler)
CALLS  ensureAttached                         internal/cli/ui_hub.go:89                exact (compiler)
CALLS  TestWorkspaceListCLI                   internal/cli/workspace_test.go:80        exact (compiler)
CALLS  TestProjectsActionIsScopedUnlessLocal  internal/mcp/discovery_scope_test.go:31  exact (compiler)
...
```

The blast radius, as an agent receives it over MCP. It leads with the verdict, then states the limits of what it knows:

```text
CanonicalPath (internal/multirepo/registry.go:94): 16 direct, 55 indirect.
Risk high or higher (61/100; the analysis was cut at depth 3).

note:  public_api (+25): The target is exported. Callers outside this repository are not indexed.
note:  observed_tests (-10): 37 of the impacted symbols are test code, so a change here is at least partly guarded.
note:  NOT VISIBLE (unexpanded_frontier): symbols beyond depth 3 are affected-status unknown, not unaffected.
note:  This is a LOWER BOUND. Do not treat an empty result as proof that nothing breaks.
```

</details>

### In the browser

`graphlume ui` opens a local, read-only portal over the same index: pull-request blast radius, a refactor planner with the task brief, HTTP endpoints, database tables, events, configuration, policy and CI, dependencies and advisories, a multi-repository estate, agents and tool activity, index health and blind spots, and a visual graph. One hub on port 7777 (`--port` or `GRAPHLUME_UI_PORT` to change it; `--open` opens your browser) serves every project you attach. It binds to loopback only and never writes to the index.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-dark.png">
  <img alt="The GraphLume web portal: the PR blast radius page with changed symbols, code within reach, tests and a risk of 81 out of 100, plus the event bus and HTTP endpoints pages" src="docs/assets/portal-light.png" width="100%">
</picture>

## Quickstart

**Requirements:** macOS (Intel or Apple silicon), Linux (x86-64 or ARM64) or Windows (x86-64). Git for history-based answers. Go 1.26+ only if you install with `go install`.

**1. Install**

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
```

Release binaries carry the semantic search model; other builds need `--model-dir` or `GRAPHLUME_MODEL_MIRROR`; nothing is downloaded by default. To also install the offline toolchain pack, every pinned compiler indexer and Node.js for this machine so code is compiler-proven offline from the first run (about 150 MB), end the command with `| sh -s -- --full`. The macOS and Linux archives are `.tar.xz`; the installer needs a `tar` that reads xz (macOS has one; on Linux install `xz-utils` or `xz` if it is missing).

<details>
<summary>Windows, Homebrew, npm, Go, container, pipx/uv, Nix, AUR, .deb/.rpm</summary>

```powershell
irm https://raw.githubusercontent.com/sutrakam/graphlume/main/install.ps1 | iex
```

```bash
brew install sutrakam/tap/graphlume
npm install -g @sutrakam/graphlume    # or: npx -y @sutrakam/graphlume serve
```

```bash
go install github.com/satyendrakumarsingh/graphlume/cmd/graphlume@latest
```

```bash
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume init --index
```

```bash
pipx install graphlume          # or: uv tool install graphlume
nix run github:sutrakam/graphlume -- version
yay -S graphlume-bin            # Arch Linux (AUR)
```

`.deb` and `.rpm` packages (x86-64 and ARM64), PyPI wheels, the AUR package and the Nix flake are new in v1.1.0. Pinned versions, checksum verification and offline installs: [installation guide](docs/getting-started/installation.md).
</details>

**2. Index the project and connect your agents**

```bash
cd your-project
graphlume init --all
```

This builds the index in `.graphlume/index.db`, registers the MCP server with every coding agent it finds, and adds a short guidance block to the agent instruction files you already have (`CLAUDE.md`, `.cursorrules`, ...) so the agent uses GraphLume before it falls back to grep; add `--agents-md` to write the block into `AGENTS.md` too. The compiler indexers GraphLume can install itself (pinned, checksum-verified, no npm needed) are offered together in one question, with what each downloads; anything that changes your system, such as a package manager or a build of the repository, is asked on its own; last comes the optional semantic search model (`--no-semantic` skips it). Nothing is installed without your confirmation.

Upgrading from 1.0? Run `graphlume migrate` once in each indexed project: 1.1.0 reads index schema v23, and read-only commands and the portal say so until you do. The next `graphlume index` reads every file once more, and the next `resolve` rebuilds the compiler indexes in your user cache directory.

**3. Ask your agent**

> *What breaks if I change `<your function>`?*

Agents get answers about the code as it is now: the server re-indexes edited files before it answers. To remove everything later, run `graphlume clean` (this project; `--target NAME` or `--all-projects` for others, `--list` to see them, `--only`/`--keep` to choose what goes) or `graphlume uninstall` (the whole machine); all accept `--dry-run`.

> [!TIP]
> **Next:** the [user guide](docs/USER_GUIDE.md) walks through setup, connecting each agent and every command by task, with real output.

<details>
<summary>Let your agent install it</summary>

Paste this into any terminal-based coding agent:

```text
Read https://raw.githubusercontent.com/sutrakam/graphlume/main/llms-install.md and set up GraphLume for this repository.
```
</details>

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/how-it-works-dark.png">
  <img alt="How GraphLume works: your repository is indexed into a local code graph, which your coding agent queries over MCP" src="docs/assets/how-it-works-light.png" width="100%">
</picture>

1. **Index.** GraphLume parses the repository with tree-sitter (206 languages) and, where a compiler indexer is available, imports compiler facts (the Go type checker, or SCIP indexers for TypeScript, Java, Python and others).
2. **Resolve.** References are bound to their definitions and graded `exact`, `high`, `medium` or `low`. Ambiguous names are refused, not guessed.
3. **Answer.** Agents query the graph over MCP. Every answer is bounded and paged, names its evidence, and states what it could not see.

> [!NOTE]
> The graph lives in `.graphlume/` inside your project and is refreshed by content hash as files change, so there is no full re-index after an edit.

## Capabilities

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/capabilities-dark.png">
  <img alt="Six capability pillars with their commands: understand the code, change it safely, see the whole system, govern and secure, spend fewer tokens, keep it current and share it" src="docs/assets/capabilities-light.png" width="100%">
</picture>

Six pillars, each a set of commands with a matching MCP tool:

| Pillar | What it answers | Key commands |
|---|---|---|
| **Understand the code** | Who calls this, what it calls, how A reaches B, where to start reading | `callers` `references` `explore` `path` `tour` |
| **Change it safely** | What a change breaks, which tests to run, whether a finished change matches its task | `scope` `impact` `pr-impact` `plan-change` `rename` `compile` → `verify` `handoff` |
| **See the whole system** | Routes, tables, events, config and deployments, and links across repositories | `api` `db` `events` `infra` `system` `trace` |
| **Govern and secure** | Architecture and policy as failing checks, blind spots, owners, dependencies, licences, vulnerabilities, SBOM | `arch` `policy` `ci check` `blindspots` `owners` `vulns` `sbom` `stats` |
| **Spend fewer tokens** | Exactly the context a task needs, within a budget | `context` `scope` `pack` `outline` `minimize-diff` `serve --profile compact` |
| **Keep it current, share it** | A fresh index as you edit, a CI-built index, a team server, graph exports and generated docs | `watch` `hooks install` `index pull` `snapshot` `serve --http` `docs` |

<details>
<summary><b>All commands by pillar</b>, and the MCP tool profiles</summary>

#### 1. Understand the code

Find any symbol and see how it connects, without reading files end to end.

| Command | Answers |
|---|---|
| `search`, `symbol` | Where is it defined? Full-text and exact-name lookup |
| `semantic enable` | Where is the code that does X, when no name says so? Opt-in, local, off by default; a hit is a place to start, never a proof |
| `callers`, `callees`, `references` | Who calls this, what does it call, and where is it used, each with `file:line` and a confidence |
| `why` | Why the index links A to B: each recorded edge with its kind, confidence, what produced it and the `file:line` that justifies it |
| `trace-lookup` | Which indexed definitions a pasted stack trace (Go, Java/Kotlin, Python, V8) runs through |
| `query` | One read-only `SELECT` against the index, for questions no command asks |
| `implementations` | What implements or extends this type, and what it implements |
| `explore` | Definition, callers, callees and routes for one symbol in a single call |
| `path` | How does A reach B, hop by hop |
| `outline` | A file's structure without the function bodies |
| `tour`, `communities` | Where to start reading, and which files form a module |
| `mentions` | Which documents name a symbol, and which symbols a document names |

#### 2. Change it safely

Know what a change touches before it is made, and check it after.

| Command | Answers |
|---|---|
| `impact`, `pr-impact` | What does this range of commits or pull request put at risk: changed symbols, their dependents and the tests that cover them |
| `plan-change` | An ordered refactoring plan: callers to update, risk score and the tests to run before and after |
| `rename`, `move` | Rename a symbol or move a Go declaration, editing only sites GraphLume can defend; a dry run by default, and `--apply` builds the changed Go packages again and undoes the edit if one breaks |
| `tests`, `coverage import` | Which tests reach a symbol, and what your coverage reports say about it (Go, LCOV, Cobertura, JaCoCo) |
| `compile` → `verify` | Turn a one-line request into an explicit task contract, then check the finished change against it: scope, rules and blast radius |
| `diff` | What changed in the code's facts between two indexed runs |
| `scope` | Before you code: the entry files for a task, the tests to run (strongest evidence first) and the files not to open in full |
| `handoff` | After you code: the working tree's changed definitions, their callers and the tests to run, within `--budget`. It maps lines onto definitions only when the index holds the content of the revision it diffs against, and otherwise lists files and says so |

Three more tools are MCP-only, for an agent's edit loop: `skeleton` (a file's signatures with the bodies pruned, with the reduction it measured), `precheck` (a syntax check of Go code an agent is about to write, before it touches the disk; other languages come back unverified, never passed) and `taint` (call paths from entry points to sensitive calls such as SQL and process execution, as leads to inspect: never `exact`).

#### 3. See the whole system

Follow a change past the function boundary into routes, data, events and deployments.

| Command | Answers |
|---|---|
| `api` | Which endpoints this service exposes (HTTP, gRPC, GraphQL, WebSocket and MCP tools), and the handler behind each |
| `db` | Which code reads and writes each database table, through raw SQL and through ORM models (SQLAlchemy, GORM, JPA, Prisma, Django, EF Core, TypeORM, ActiveRecord, Eloquent, Sequelize, Drizzle, Mongoose and Ent; SQLAlchemy models are resolved across files) |
| `events` | Which topics the code publishes to or consumes from: Kafka, RabbitMQ, SQS, SNS, Pub/Sub, ActiveMQ, MQTT, Redis, NATS, Socket.IO, Celery, BullMQ, Temporal |
| `config` | Where each configuration key is declared and what reads it |
| `infra` | The services, ports and settings in Dockerfiles, Compose, Kubernetes, Helm and Terraform |
| `system`, `workspace` | Callers, impact and broken HTTP contracts across several repositories and services |
| `trace` | Which indexed code an exported OpenTelemetry or Jaeger trace actually reached |

**Requests followed across services.** An outbound call is joined to the route that answers it, so an agent can follow a request from a client in one service, through a gateway, into a handler and down to the table it writes. Every join says how sure it is and why; a call that matches no route is shown as unbound, never guessed.

| Protocol | Calls read from | Joined to |
|---|---|---|
| **HTTP** | Python (`requests`, `httpx`, `aiohttp`, `urllib`), Java and Kotlin (`RestTemplate`, `WebClient`, OpenFeign, Ktor, the JDK client), C# (`HttpClient`), Ruby (HTTParty, Faraday, `Net::HTTP`), PHP (Guzzle, Laravel `Http`, curl), Rust (`reqwest`, `ureq`), Go and JavaScript (`net/http`, `fetch`, `axios`, `got`, `undici`) | Routes from the frameworks `graphlume api` lists. A URL built from a base and a path is matched by its path |
| **Gateway tables** | A Go gateway's prefix table (`{Prefix: "/api/users", ServiceName: "user-service"}`) | Every route under that prefix that the named service declares |
| **gRPC** | Generated stubs in Go, Python, Java and C# | A `.proto` service's methods, bound to the method that implements each |
| **GraphQL** | Client operations (`gql` tags, `graphql()` calls, `.graphql` documents) | Resolvers in NestJS, Spring, gqlgen, Strawberry, Graphene, Ariadne and Apollo-style maps |
| **WebSocket** | `new WebSocket(...)`, `websockets.connect`, Go `Dial`, Java and C# clients | FastAPI/Starlette, Spring, NestJS and Node `ws` endpoints |
| **MCP** | `call_tool`, `callTool`, `CallTool` with a literal name | Tools a server registers (Python, TypeScript, Go and Java SDKs) |
| **Messaging** | `publish`, `subscribe` and their equivalents | Topics, channels and subjects for MQTT, Redis, NATS and the brokers `events` lists |

#### 4. Govern and secure

Turn architecture and policy into checks that fail a build, and see the supply chain.

| Command | Answers |
|---|---|
| `arch`, `policy`, `ci check` | Does the code respect declared boundaries? Rules: `forbid_edge` (no dependency from these files to those, with a minimum confidence), `acyclic_packages` (no package cycles), `no_new_cycles`, `max_blast_radius` and `max_out_degree`. Each violation names its `file:line`; non-zero exit and SARIF on violation |
| `blindspots` | Where is the index weak: unparsed files, unresolved references, budget timeouts |
| `stats` | What agents used: calls, answer sizes, time and failures per tool from an audit log, with loops and failure streaks flagged. The log records a salted hash and the shape of each call's arguments, never the arguments |
| `dead-code`, `hotspots` | What nothing calls, and which files change most against their size |
| `owners`, `bus-factor` | Who knows the code a change lands in, and where knowledge sits with one person |
| `deps`, `licenses`, `vulns`, `sbom` | Declared dependencies and whether they are imported, their licences, advisories that affect them, and a CycloneDX SBOM |
| `arch adr` | The architecture decision records the repository keeps |

#### 5. Spend fewer tokens

Give the agent exactly what a task needs, and nothing it does not.

| Command | Answers |
|---|---|
| `context` | A ranked context pack for a plain-English task, inside a token budget |
| `prompt` | What prompt grounding would add to a short prompt: candidate symbols, tests and the diff scope. **Off by default**: turn it on with `--ground`, `prompt_grounding.enabled: true` or `GRAPHLUME_PROMPT_GROUNDING=1` (which wins over both). `prompt --hook` is a Claude Code `UserPromptSubmit` hook |
| `pack` | The repository, or part of it, as one XML, Markdown or JSON prompt with secrets redacted |
| `minimize-diff` | A unified diff compressed for an agent |
| `lesson` | A local memory of what context missed, so ranking improves over time |
| `serve --profile compact` | One front-door MCP tool of about 1,330 tokens instead of the full schema |
| `init --claude` | A Claude Code hook that shortens noisy command output (the raw output of a failure is kept in `.graphlume/tee`) and answers a whole-file read or an identifier grep from the index; `gain` adds up what it saved and `discover` what it missed. Not part of `init --all` |
| `statusline install` | Claude Code's status line shows the prompt cache: how long it stays warm, its hit ratio and context used |


> [!TIP]
> Every answer is bounded and paged, so a function with 5,000 callers never floods the context.

#### 6. Keep it current, share it

Fresh on your machine, shared across your team and CI.

| Command | Answers |
|---|---|
| `watch`, `hooks install` | Re-index as you edit, or after every commit, merge and checkout |
| `index export`, `index pull` | Build the index once in CI and install the verified copy for your commit. A pulled artifact must come from a successful run on your default branch that built that commit; its build attestation is checked when `gh` can (`--attestation required` to insist) |
| `snapshot pack`, `snapshot pull --from` | Pack the index into one checksummed file and install it from a local file. The file is untrusted: its checksum, contents, schema version and integrity are checked, and the live index is replaced only if every check passes |
| `serve --http`, `serve create-token` | A shared server with named, scoped, expiring tokens and an audit log |
| `enrich`, `scip pull` | Compiler proof in the background after `resolve` (`enrich status`, `wait`, `stop`), or imported from the indexes CI built (the Action's `upload-scip`) for the files unchanged since |
| `indexers list`, `fix`, `bundle` | Which languages have compiler proof and what is missing; `fix --safe` installs the pinned part, and `bundle` carries the pinned indexers to a machine with no network |
| `migrate` | Upgrade an existing index to this version's schema in place |
| `export` | The symbol graph as DOT, GraphML, SVG, CSV or JSON for Graphviz, Gephi, yEd or Cytoscape |
| `docs` | `ARCHITECTURE.md` and `CAPABILITIES.md` generated from the graph, with Mermaid diagrams |
| `doctor`, `accuracy` | Verify the index's integrity, and measure precision and recall against a compiler index. `doctor` exits 3 on a blocking failure and 0 when checks only warn (`--strict` makes a warning exit 1, for CI); `--locks`, `--size` and `--claude` look at lock holders, disk use and Claude Code's setup, and `--baseline` with `--compare-to` gates an index's size and timings in CI |
| `status` | Whether the index is ready, catching up, being built or stuck, and how much is left |
| `ps`, `logs` | Which servers, watchers, portals, enrichers and auto-index runs are running, and what background work wrote |

#### MCP tool profiles

55 tools in four profiles, so you decide how much schema enters the agent's context:

| Profile | Tools | Includes |
|---|---:|---|
| `minimal` | 8 | `context`, `overview`, `search`, `symbol`, `definition`, `references`, `callers`, `explore` |
| `standard` | 21 | minimal plus `impact`, `tests`, `plan`, `rename`, `endpoints`, `tables`, `config`, `outline`, `compress_diff`, `coverage`, `blindspots`, `changes`, `implementations` |
| `full` | 55 | standard plus `trace`, `callees`, `diff` (the old name of `compress_diff`), `patch`, `preview_edit`, `owners`, `hotspots`, `deadcode`, `deprecated`, `communities`, `structure`, `tour`, `arch`, `policy`, `deps`, `dependency`, `licenses`, `vulns`, `sbom`, `events`, `upkeep`, `rundiff`, `graph`, the session tools `scope`, `prompt` and `handoff`, `skeleton`, `precheck`, `taint`, `stacktrace` and more |
| `compact` | 1 | a single front-door tool of about 1,330 tokens, which also routes `skeleton` and `handoff` |


> [!NOTE]
> `serve`, `init`, `install` and `setup` use `minimal` unless told otherwise. Change it with `--profile <name>` or `mcp.profile` in `.graphlume.yml`. With `graphlume serve --profile full --estate <file>`, the `estate` tool adds callers and impact across a multi-repository estate. Full reference: [MCP tools](docs/reference/mcp-tools.md) and [CLI reference](docs/CLI.md).

</details>

## Interfaces and integrations

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/interfaces-dark.png">
  <img alt="GraphLume serves the same tools over MCP stdio, MCP over HTTP, a REST API with OpenAPI 3.1, the CLI, a GitHub Action and a local web portal" src="docs/assets/interfaces-light.png" width="100%">
</picture>

Every capability is implemented once and served through each interface with the same arguments and the same answer, so a result you see in the terminal is exactly what your agent receives.

| Interface | Built for | Start it |
|---|---|---|
| **MCP over stdio** | Claude Code, Cursor, Codex, Copilot and 40+ other agents | `graphlume serve` (registered for you by `graphlume init --all`) |
| **MCP over Streamable HTTP** | One shared index for a team, with named, scoped and expiring tokens and an audit log; `--stateless` for MCP `2026-07-28` stateless sessions, `graphlume reload` to re-read the tokens file | `graphlume serve --http 127.0.0.1:7788` |
| **REST API and OpenAPI 3.1** | Scripts and agent frameworks without MCP, such as LangGraph and CrewAI | `POST /api/v1/tools/{name}` with JSON arguments, described at `/api/v1/openapi.json` |
| **CLI** | People and shell-first agents; every command accepts `--json` | `graphlume callers <symbol> --json`, or any MCP tool with `graphlume tool call <tool>` |
| **GitHub Action** | Pull-request blast radius as a sticky comment, plus SARIF for code scanning | `uses: sutrakam/graphlume@v1` ([setup](#github-action)) |
| **Web portal** | Browsing routes, tables, events, policy, dependencies, hotspots and blind spots; read-only and loopback-only | `graphlume ui` |
| **MCP bundle** | One-click install in Claude Desktop | the `.mcpb` file for your platform on each [release](https://github.com/sutrakam/graphlume/releases) |

### Coding agents

`graphlume init --all` (or `graphlume setup`) detects and configures 30 agents and editors, and prints the steps for 16 more that are set up by hand, over 40 in all (`graphlume install --list` shows which), including Claude Code, Claude Desktop, Cursor, Codex CLI, VS Code with GitHub Copilot, Windsurf, Zed, Gemini CLI, JetBrains AI and Junie, Cline, Roo Code, Kilo Code, Continue, Goose, Amp, Warp, Kiro, OpenCode, Qwen Code, Amazon Q and Augment. Use `--local` to write project-scoped configuration only.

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

For HTTP, REST and team servers, see [protocols](docs/guides/protocols.md).
</details>

### GitHub Action

GraphLume runs as a GitHub Action that reports a pull request's blast radius and what `verify` found (broken callers by confidence, new table writes and configuration keys, untested changed symbols, policy findings, and the tests to run) as a sticky comment, uploads SARIF to code scanning, and fails the check on architecture violations or high-severity blind spots. Run it on `pull_request`, never on `pull_request_target` with the pull request's head checked out.

```yaml
name: GraphLume
on:
  pull_request:
    branches: [main]

permissions:
  contents: read
  pull-requests: write
  security-events: write

jobs:
  change-safety:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: sutrakam/graphlume@v1
        with:
          fail-on: high
      - uses: github/codeql-action/upload-sarif@v4
        if: always()
        with:
          sarif_file: graphlume-out/graphlume.sarif
          category: graphlume
```

<details>
<summary>Action inputs</summary>

| Input | Default | Purpose |
|---|---|---|
| `version` | `v1.1.0` | GraphLume release to run (`latest` is accepted) |
| `fail-on` | `high` | Lowest severity that fails the check: `high`, `medium`, `low` or `none` |
| `accuracy` | `auto` | `auto` imports compiler facts first; `fast` uses heuristic edges only |
| `comment-pr` | `true` | Post or update the sticky pull request report |
| `upload-index` | `false` | Upload the verified index as an artifact for `graphlume index pull` |
| `upload-scip` | `false` | Upload the compiler indexes as an artifact for `graphlume scip pull` |
| `cross-pr` | `false` | Name other open pull requests that change the same symbols or their direct callers and callees, in the report (needs `actions: read`) |

</details>

All inputs and outputs are in [`action.yml`](action.yml).

For GitLab CI, Jenkins and Azure Pipelines, see the recipes in [GitLab CI](docs/guides/ci/gitlab.md), [Jenkins](docs/guides/ci/jenkins.md) and [Azure Pipelines](docs/guides/ci/azure.md).

## Why the answers can be trusted

| | |
|---|---|
| `high`-confidence edges that are correct | **405 of 420 (96%)** (judge: human, n=420) |
| Calls in the sampled files that were found | **450 of 529 (85%)** (judge: human, n=529) |
| Languages, by depth | **206**: 12 typed, 35 resolved, 68 parsed, 91 text only |
| MCP tools, by profile | `minimal` 8, `standard` 21, `full` 55, `compact` 1 |
| Network requests made while indexing or answering | **0** |


> [!IMPORTANT]
> **Every relationship carries a confidence level and its evidence.** `exact` means a compiler proved it, and nothing else may claim it; this is enforced in the code, in the database schema and at commit time. `high`, `medium` and `low` are graded heuristics. When a name could mean too many things, GraphLume refuses to guess and says so.

An empty answer is reported as "nothing found", never "nothing breaks". Truncated traversals, unresolved references and files that could not be parsed are named in the answer, so the agent knows when to look further.

### How confidence levels are assigned

| Level | Where it comes from |
|---|---|
| `exact` | A compiler proved the edge: Go's type checker, built in, or a language's SCIP indexer (`graphlume indexers install`) |
| `high`, `medium`, `low` | A resolver rule, such as a stated type, an import, the same file or a name match. Each rule has its level; a name that could mean too many things is refused |

- Compiler indexers run in the background after `resolve` (`graphlume enrich status` shows how far they have got), or their output is imported from CI with `graphlume scip pull`. Proof that came from CI is marked as such in answers and SARIF, and `graphlume verify --local-proof-only` refuses it.
- A Go package with a syntax error mid-edit keeps the compiler proof of the last build that could parse it, marked in each edge's detail, until the package parses again.
- Measured levels are opt-in in 1.1.0. With `accuracy.calibrated_tiers: true` in your user config, each language and rule takes the level its edges measured against compiler truth on a pinned corpus of 20 public repositories; a rule without enough evidence keeps its level, and a language with no compiler in the corpus is capped at `medium`. The table and its method are in [docs/accuracy.md](docs/accuracy.md).
- Agents are told to act on `exact` and `high`, verify `medium` and ignore `low`. `--min-confidence` on `callers`, `callees`, `references` and `impact` sets the floor.

<details>
<summary><b>Full measurements</b> (definitions and scale)</summary>

Measured by hand on 14 open-source projects the work was not tuned on:

| What was checked | Result |
|---|---|
| Edges marked `high` that are correct | **405 / 420 (96%)** (judge: human, n=420) |
| Calls in the sampled files that were found | **450 / 529 (85%)** (judge: human, n=529) |
| Definitions found in 14 languages | **3,081 / 3,106**, with 12 spurious (judge: human, n=3,106) |
| Definitions in 36 further languages | **97% precision**, 85% recall (judge: human, n=4,103) |
| Kubernetes (16,486 files, 274,838 symbols), an earlier build | Indexed in 260 s; references resolved in 57 s |

</details>

Methods and limits: [BENCHMARKS.md](BENCHMARKS.md) and [docs/accuracy.md](docs/accuracy.md).

## How it compares

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/comparison-dark.png">
  <img alt="Comparison of grep, vector RAG, name-matching code graphs and GraphLume across eight capabilities; GraphLume supports all eight" src="docs/assets/comparison-light.png" width="100%">
</picture>

<details>
<summary><b>Text version</b></summary>

| | grep / ripgrep | Embeddings / vector RAG | Name-matching code graphs | **GraphLume** |
|---|:---:|:---:|:---:|:---:|
| Finds callers through interfaces and methods | ✗ | ✗ | By name only | ✓ compiler-resolved |
| Says how sure it is, per answer | ✗ | ✗ | ✗ | ✓ four levels |
| Refuses ambiguous matches instead of guessing | n/a | ✗ | ✗ | ✓ |
| Blast radius with the tests that cover it | ✗ | ✗ | Partial | ✓ |
| HTTP routes, database tables and events in the graph | ✗ | ✗ | Partial | ✓ |
| Links services across repositories | ✗ | ✗ | ✗ | ✓ |
| Keeps up with edits without a full re-index | ✓ | ✗ | Partial | ✓ content-hash refresh |
| Runs fully offline, no API keys | ✓ | Usually not | ✓ | ✓ |

</details>

Why a graph instead of embeddings: [docs/WHY_NOT_VECTOR_RAG.md](docs/WHY_NOT_VECTOR_RAG.md).

## When not to use GraphLume

- **When a cold index must be fast.** GraphLume's first index is 3 to 6 times
  slower than the fastest tool in our comparison (prometheus: 42.7 s against
  7.6 s; GraphLume's own source: 19.8 s against 8.1 s), because it resolves
  references across files before it answers. Incremental updates after that
  are fast. Method, versions and hardware: [BENCHMARKS.md](BENCHMARKS.md).
- **When grep answers the question.** On a small single-language project, or
  for a string search, `rg` is simpler and has no index to keep.
- **When you need every edge proven.** Without a compiler for a language,
  edges are heuristic (`high`, `medium`, `low`) and say so. Go is checked by
  the built-in type checker; other languages need their SCIP indexer, and for
  Java, C# and C/C++ that runs your build, which needs your consent.
- **When you want general refactoring.** GraphLume reports on changes; its
  only edits are `rename` and Go `move`, limited to sites it can defend. Use
  your IDE's language server for anything else.

## Languages

206 languages in four tiers, so you know what you get for each:

| Tier | Count | What you get |
|---|---:|---|
| **Typed** | 12 | Definitions, imports and receiver-aware references that reach `high`, and `exact` with a compiler indexer (not PHP, which has none and stays at `high`; Kotlin only under a Gradle build): Go, TypeScript, JavaScript, Python, Java, Kotlin, C#, C++, Rust, Ruby, PHP, Scala |
| **Resolved** | 35 | Definitions and references bound across files: Swift, Dart, Elixir, Lua, Bash, Zig, Haskell, Solidity, Vue, Svelte and more |
| **Parsed** | 68 | Definitions and search |
| **Text only** | 91 | Full-text search |

`graphlume languages` prints the full list, and `graphlume indexers install` adds compiler indexers.

## Security and privacy

- **No network.** Indexing and queries make no network requests: no telemetry, no cloud service, no API keys. Prompt grounding is off until you turn it on, and `snapshot pull` reads a local file only. Every command that can reach the network, and what forbids it, is in the [egress inventory](docs/operations/egress.md).
- **Downloads only on your yes.** Compiler indexers are pinned and checksum-verified, offered with what each downloads, and anything that changes your system is asked about on its own. `graphlume doctor --offline` says whether a machine can prove its code with no network. For semantic search, release binaries carry the model; other builds need `--model-dir` or `GRAPHLUME_MODEL_MIRROR` (verified against a SHA-256 compiled into the binary); nothing is downloaded by default, and `GRAPHLUME_OFFLINE=1` forbids any download. See [the security model](docs/security.md#the-semantic-search-model).
- **Secrets are redacted** (`.env*` files, keys and credential patterns) before anything is stored or returned.
- **Safe on untrusted repositories.** A repository's own `.graphlume.yml` can only choose what to index; running a compiler indexer is allowed only by your user configuration, and a build that runs the repository's code (Java, C#, C/C++) is asked about once per repository and language. Compiler indexes are kept in your user cache directory, so a cloned repository cannot plant compiler proof. Reads are confined to the repository root, so symlink escapes, `../` paths and FIFOs are refused.
- **Agents' arguments are not logged.** The audit log records a salted hash and the shape of each call's arguments (names, types and sizes), never the arguments. Tools that take a path refuse anything outside the repository, and `.graphlume/` and `.git/` are never served.
- **Snapshots and CI artifacts are untrusted input.** `snapshot pull` checks the file's checksum, contents, schema version and integrity before it touches the live index, and a corrupt or oversized file leaves it unchanged. `index pull` and `scip pull` accept only an artifact from a successful run on your default branch that built that commit, check its attestation when they can, and refuse to download under `GRAPHLUME_OFFLINE=1`. Answers say when `exact` proof came from CI rather than your machine.
- **Machine policy wins.** An administrator's `/etc/graphlume/policy.json` (`%ProgramData%\GraphLume\policy.json` on Windows) sets network downloads, allowed model hashes and hosts, audit redaction and repository builds; user and repository settings can only tighten it.
- **Verifiable releases.** Every release ships SHA-256 checksums signed with Sigstore, signed build provenance (SLSA Build L2) and CycloneDX SBOMs; the installers verify the signature when cosign or gh is installed. See [verifying a release](docs/operations/verifying-a-release.md).

Report a vulnerability privately as described in [SECURITY.md](.github/SECURITY.md). Details: [security model](docs/security.md).

## FAQ

**What is GraphLume used for?**
It gives AI coding agents an accurate map of a codebase: who calls a function, what a change affects, which tests cover it, and how services connect through HTTP routes and shared database tables.

**Does GraphLume send my code anywhere?**
No. It runs on your machine, stores its index in `.graphlume/` inside the project, and makes no network requests while indexing or answering.

**Which AI coding agents does it work with?**
Any agent that supports MCP, including Claude Code, Cursor, Codex CLI, GitHub Copilot in VS Code, Windsurf, Zed and Gemini CLI. Agents without MCP can call the CLI with `--json` or the REST API.

**How is it different from vector search or RAG over code?**
Embeddings return text that looks similar. GraphLume returns relationships that exist, resolved by syntax and, where available, a compiler, with a confidence level on each one.

**Which languages does it support?**
206 languages in four tiers. Go, TypeScript, JavaScript, Python, Java, Kotlin, C#, C++, Rust, Ruby, PHP and Scala get the deepest analysis.

**Is it free?**
Yes. GraphLume is open source under the Apache License 2.0.

## Documentation

| | |
|---|---|
| **Start** | [Installation](docs/getting-started/installation.md) · [Quickstart](docs/USER_GUIDE.md) · [Agent integration](docs/agent-integration.md) |
| **Use** | [CLI reference](docs/CLI.md) · [MCP tools](docs/reference/mcp-tools.md) · [HTTP, REST and team servers](docs/guides/protocols.md) · [User guide](docs/USER_GUIDE.md) |
| **Trust** | [Benchmarks](BENCHMARKS.md) · [Accuracy](docs/accuracy.md) · [Security](docs/security.md) · [Verifying a release](docs/operations/verifying-a-release.md) |
| **Build** | [Architecture](docs/architecture.md) · [Contributing](.github/CONTRIBUTING.md) · [Changelog](CHANGELOG.md) |

## Contributing and license

Bug reports and feature requests go through [GitHub Issues](https://github.com/sutrakam/graphlume/issues), and questions through [Discussions](https://github.com/sutrakam/graphlume/discussions). Read the [contributing guide](.github/CONTRIBUTING.md) and the [code of conduct](.github/CODE_OF_CONDUCT.md) before opening a pull request. GraphLume follows [Semantic Versioning](https://semver.org), with changes recorded in the [changelog](CHANGELOG.md).

Licensed under the Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE); third-party components are listed in [THIRD_PARTY.md](THIRD_PARTY.md). The project's authors are listed in [AUTHORS](AUTHORS); the GraphLume name and marks are covered in [TRADEMARKS.md](TRADEMARKS.md).

---

<div align="center">

<sub>GraphLume is built by <b><a href="https://github.com/sutrakam">Sutrakam</a></b> · <i>Concise tools. Exact work.</i></sub>

[Back to top](#top)

</div>

