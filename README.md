<div align="center">

<a id="top"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/graphlume-lockup-dark.svg">
  <img alt="GraphLume" src="docs/brand/graphlume-lockup-light.svg" width="320">
</picture>

# GraphLume

**GraphLume is a local code knowledge graph and MCP server for AI coding agents.** GraphLume answers who calls this, what breaks and which tests cover it, with `file:line` evidence and a confidence level on every edge.

*Exact when a compiler proved it. Honest when it didn't.*

Compiler-proven code intelligence for AI coding agents: the change-safety layer for your agent's edits.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.png">
  <img alt="GraphLume showing the callers of UpdateStatus marked exact, high and medium, and the route, table and test it reaches, each edge with file:line evidence" src="docs/assets/hero-light.png" width="100%">
</picture>

[![CI](https://img.shields.io/github/actions/workflow/status/sutrakam/graphlume/ci.yml?label=CI&style=flat-square&color=111315)](https://github.com/sutrakam/graphlume/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/sutrakam/graphlume?label=release&style=flat-square&color=0a7468)](https://github.com/sutrakam/graphlume/releases/latest)
[![License](https://img.shields.io/badge/license-Apache--2.0-111315?style=flat-square)](LICENSE)
[![Signed releases](https://img.shields.io/badge/releases-signed_(Sigstore)-111315?style=flat-square)](docs/operations/verifying-a-release.md)
[![High-confidence edges](https://img.shields.io/badge/high--confidence_edges-405_of_420_correct-111315?style=flat-square)](BENCHMARKS.md#accuracy)

[Quickstart](#quickstart) · [Accuracy](#measured-accuracy-and-its-limits) · [Agents](#coding-agents-graphlume-supports) · [Languages](#languages-graphlume-supports) · [Compare](#how-graphlume-compares-with-other-approaches) · [Troubleshooting](#troubleshooting-and-uninstall) · [FAQ](#faq) · [Docs](docs/USER_GUIDE.md) · [Benchmarks](BENCHMARKS.md) · [Discussions](https://github.com/sutrakam/graphlume/discussions)

<sub>Local · no network requests while indexing or answering · one Go binary · Apache-2.0 · by <a href="https://github.com/sutrakam">Sutrakam</a></sub>

</div>

<!-- mcp-name: io.github.sutrakam/graphlume -->

## Quickstart

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
cd your-project && graphlume init --all
```

`gl` is a short name for the same command (`gl init --all`, `gl status`); see [Short name](docs/CLI.md#short-name-gl).

`graphlume init --all` runs five steps for the project it is in:

- **Asks first.** GraphLume asks before it downloads anything (compiler indexers, the optional semantic search model).
- **Builds the index** in `.graphlume/`.
- **Registers the MCP server** with the coding agents it finds, and adds a short guidance block to the instruction files you already have (`CLAUDE.md`, `.cursorrules`, ...). GraphLume writes `AGENTS.md` only with `--agents-md`.
- **Installs Git hooks** that keep the index fresh and, when Claude Code is detected and has no status line, installs GraphLume's.
- **Does less on request.** Run the single steps instead (`--index`, `--agents`, `--rules`, `--hooks`), skip parts of `--all` with `--no-hooks`, `--no-statusline` and `--no-semantic`, or print every file it would write with `--dry-run`.

Then check the wiring with `graphlume agent --check`, and ask your agent:

> *What breaks if I change `<your function>`?*

**One agent only:** `graphlume install --client claude-code` registers GraphLume with that agent alone. `graphlume install --list` prints every name `--client` accepts (`cursor`, `codex-cli`, `vs-code-copilot`, `gemini-cli` and more) and which agents are detected. Per-agent notes: [coding agents](docs/guides/coding-agents.md).

**Requirements:** macOS (Intel or Apple silicon), Linux (x86-64 or ARM64) or Windows (x86-64 or ARM64). Git for history-based answers. Go 1.26+ only to build from source.

<details>
<summary>Windows, Homebrew, npm, Go, container, pipx/uv, Nix, AUR, .deb/.rpm, Claude Desktop</summary>

```powershell
irm https://raw.githubusercontent.com/sutrakam/graphlume/main/install.ps1 | iex
```

```bash
brew install sutrakam/tap/graphlume
npm install -g @sutrakam/graphlume    # or: npx -y @sutrakam/graphlume serve
pipx install graphlume                # or: uv tool install graphlume
go install github.com/sutrakam/graphlume/cmd/graphlume@latest
nix run github:sutrakam/graphlume -- version
yay -S graphlume-bin                  # Arch Linux (AUR)
```

```bash
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume init --index
```

- **From a checkout:** `make build` writes `bin/graphlume` (it passes the grammar build tags; see [development](docs/development.md)).
- **Linux packages and Claude Desktop:** each release also carries `.deb` and `.rpm` packages (x86-64 and ARM64) and a `.mcpb` bundle for Claude Desktop.
- **Semantic search model:** release binaries carry it, so nothing is downloaded by default.
- **Toolchain pack:** `| sh -s -- --full` also installs the offline toolchain pack, which holds every pinned compiler indexer and Node.js for this machine (about 150 MB).
- **Pinned versions, checksum verification and installs with no network:** [installation guide](docs/getting-started/installation.md).

Upgrading from 1.0? Run `graphlume migrate` once in each indexed project: 1.1.0 reads a newer index schema, and read-only commands and the portal say so until you do.
</details>

<details>
<summary>Let your agent install it</summary>

Paste this into any terminal-based coding agent:

```text
Read https://raw.githubusercontent.com/sutrakam/graphlume/main/llms-install.md and set up GraphLume for this repository.
```
</details>

## What an answer looks like

`graphlume callers RegisterProject` on this repository (commit `312aa11c`). Every caller was proved by the Go type checker:

```console
$ graphlume callers RegisterProject
23 caller(s) of RegisterProject (internal/multirepo/registry.go:314) are recorded, at 27 call sites.

RegisterProject (function) at internal/multirepo/registry.go:314

KIND   SYMBOL                                                    EVIDENCE                                  CONFIDENCE
CALLS  cleanJSONProject                                          internal/cli/clean_json_test.go:27        exact (compiler)
CALLS  TestCleanCommandDefault                                   internal/cli/clean_test.go:30             exact (compiler)
CALLS  TestCleanDryRunKeepsHooksAndRegistry                      internal/cli/clean_test.go:303            exact (compiler)
CALLS  newCleanLab                                               internal/cli/cleanup_test.go:59           exact (compiler)
CALLS  TestCleanRefusesHomeAndSharedNames                        internal/cli/cleanup_test.go:324          exact (compiler)
...
```

A blast radius (the code a change can reach, and the tests that reach it), as an agent receives it over MCP. The answer leads with the verdict, then states what it could not see:

```text
INCOMPLETE — rows 1-50 of 192 are shown. CanonicalPath (internal/multirepo/registry.go:101): 41 direct, 151 indirect.
Risk high or higher (70/100; the analysis was cut at depth 3).

note:   public_api (+25): The target is exported. Callers outside this repository are not indexed, ...
note:   observed_tests (+-10): 98 of the impacted symbols are test code, so a change here is at least partly guarded. ...
note: NOT VISIBLE (unexpanded_frontier): ... Symbols beyond that boundary are affected-status unknown, not unaffected.
note: This is a LOWER BOUND. Static analysis cannot see reflection, dynamic dispatch or runtime wiring, and
      unresolved references are listed above. Do not treat an empty result as proof that nothing breaks.
```

| Level | Meaning | What the agent should do |
|---|---|---|
| `exact` | A compiler proved the edge (the Go type checker, or a language's SCIP indexer, which writes compiler facts in the SCIP index format) | Act on it |
| `high` | A strong resolver rule: a stated type, an import | Act on it |
| `medium` | Scope and package boundaries | Verify it |
| `low` | A name exists that might match | Treat it as a lead |

`exact` is reserved for compiler facts, and nothing else may claim it: this is enforced in the code, in the database schema and before a run is published. When a name could mean too many things, GraphLume refuses to guess and says so. More: [what the confidence levels mean](docs/confidence.md) and the [glossary](docs/glossary.md).

## Measured accuracy, and its limits

**405 of 420 `high`-confidence edges were correct (96%), and 450 of 529 calls in the sampled files were found (85%)**, checked by hand on 14 open-source projects the work was not tuned on, on 13 Nov 2026 with build `8748b29` (judge: human, n=420 and n=529).

| What was checked | Result |
|---|---|
| Definitions found in 14 languages | **3,081 / 3,106**, with 12 spurious (judge: human, n=3,106) |
| Kubernetes (16,486 files, 274,838 symbols), build `bdc86c9`, 13 Nov 2026 | Indexed in 260 s; references resolved in 57 s |

<details>
<summary><b>Limitations</b></summary>

- **A compiler index is not ground truth.** `exact` is as good as the indexer that produced it, and SCIP indexers have bugs of their own.
- **Some languages have no compiler indexer.** PHP, Swift and Dart stay heuristic (PHP reaches `high` at most). Kotlin reaches `exact` only under a Gradle build.
- **Static edges miss runtime wiring.** Dependency injection, reflection, decorators and dynamic dispatch are not seen; answers say so in a LOWER BOUND note.
- **The figures above come from earlier builds.** The hand checks ran on build `8748b29` and the Kubernetes index on build `bdc86c9`, both recorded on 13 Nov 2026. Re-run them on your build with `graphlume accuracy` and the method in [docs/accuracy.md](docs/accuracy.md).
</details>

Methods, raw results and what is weak: [BENCHMARKS.md](BENCHMARKS.md) and [docs/accuracy.md](docs/accuracy.md).

## What GraphLume answers for coding agents

| Your agent asks | GraphLume answers with |
|---|---|
| *Who calls `UpdateStatus`?* | Every call site with `file:line`, each marked `exact (compiler)`, `high`, `medium` or `low` |
| *What breaks if I change it?* | Direct and indirect dependents, the tests that reach them, a risk score, and what it **could not** see |
| *Where do I start on the webhook retry bug?* | A bounded context pack: the few files, symbols, tests and tables that matter |
| *Which service calls this endpoint?* | HTTP, gRPC, GraphQL, WebSocket and MCP calls joined to the route that serves them, down to the tables it reads and writes, across repositories |
| *Is this pull request safe to merge?* | A blast-radius report, architecture and policy checks, and SARIF for GitHub code scanning |

## When not to use GraphLume

- **When a cold index must be fast.** GraphLume's first index is 2 to 6 times
  slower than the fastest tool in our comparison (prometheus: 42.7 s against
  7.6 s; GraphLume's own source: 19.8 s against 8.1 s), because it resolves
  references across files before it answers. Incremental updates after that
  are fast. Method, versions and hardware: [BENCHMARKS.md](BENCHMARKS.md).
- **When grep answers the question.** On a small single-language project, a
  one-file edit or a string search, `rg` is simpler and has no index to keep.
- **When you need every edge proven.** Without a compiler for a language,
  edges are heuristic (`high`, `medium`, `low`) and say so. Go is checked by
  the built-in type checker; other languages need their SCIP indexer, and for
  Java, C# and C/C++ that runs your build, which needs your consent.
- **When you want general refactoring.** GraphLume reports on changes; its
  only edits are `rename` and Go `move`, limited to sites it can defend. Use
  your IDE's language server for anything else.

## How GraphLume indexes and resolves code

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/how-it-works-dark.png">
  <img alt="How GraphLume works: your repository is indexed into a local code graph, which your coding agent queries over MCP" src="docs/assets/how-it-works-light.png" width="100%">
</picture>

1. **Index.** GraphLume parses the repository with tree-sitter and, where a compiler indexer is available, imports compiler facts (the Go type checker, or SCIP indexers for TypeScript, Java, Python and others). The index lives in `.graphlume/` and is refreshed by content hash as files change.
2. **Resolve.** References are bound to their definitions and graded `exact`, `high`, `medium` or `low`. Ambiguous names are refused, not guessed.
3. **Answer.** Agents query the graph over MCP. Every answer is bounded and paged, names its evidence, and states what it could not see.

## Coding agents GraphLume supports

`graphlume init --all` (or `graphlume install`) registers itself with 30 agents and editors, and prints the steps for 16 more. `graphlume install --list` shows which are detected on your machine.

| Agent | `--client` | Hooks |
|---|---|---|
| Claude Code | `claude-code` | pre-tool, post-tool and session (`graphlume init --claude`) |
| Codex CLI | `codex-cli` | none |
| Cursor | `cursor` | none yet (client hooks are not read) |
| VS Code (Copilot) | `vs-code-copilot` | none |
| Windsurf | `windsurf` | none yet (client hooks are not read) |
| Antigravity | `antigravity` | none |
| Gemini CLI | `gemini-cli` | none yet (client hooks are not read) |
| Zed | `zed` | none |

<details>
<summary>All agents and editors</summary>

**Registered automatically:** Amp, Antigravity, Augment (Auggie), Claude Code, Claude Desktop, Cline CLI, CodeBuddy CLI, Codebuff, Codex CLI, Continue, Copilot CLI, Cursor, Devin Desktop, Factory Droid, Gemini CLI, Goose, Junie (JetBrains), Kilo Code, Kimi Code CLI, Kiro, LM Studio, mcphub.nvim (Neovim: avante, CodeCompanion), Qoder CLI, Qwen Code, Tabnine CLI, VS Code (Copilot), Warp, Windsurf, Windsurf Next and Zed (Visual Studio instead of Zed on Windows). Claude Code, Cursor and VS Code can also be registered for one project only (`--local`); Continue is registered per project.

**Set up by hand** (`install --list` prints the exact step): Amazon Q Developer CLI, Cline (VS Code extension), JetBrains AI Assistant, Crush, Jan, Eclipse (Copilot), OpenCode, Qoder, Lingma, CodeBuddy and Trae IDEs, Raycast, Msty, Cherry Studio, 5ire, and Roo Code.

**No MCP client:** Aider and Plandex use the CLI (`graphlume install --rules` writes `CONVENTIONS.md` for Aider). **Remote MCP only:** ChatGPT and Android Studio, through `graphlume serve --http 127.0.0.1:7788`.

Manual configuration for any `mcp.json` client:

```json
{ "mcpServers": { "graphlume": { "command": "graphlume", "args": ["serve"] } } }
```

Per-agent details: [coding agents](docs/guides/coding-agents.md).
</details>

## Languages GraphLume supports

202 languages in four tiers, so you know what you get for each (`graphlume languages` prints them):

| Tier | Count | What you get |
|---|---:|---|
| **Typed** | 13 | Definitions, imports and receiver-aware references that reach `high`: C#, C++, Go, Java, JavaScript, Kotlin, PHP, Python, Ruby, Rust, Scala, TSX, TypeScript |
| **Resolved** | 36 | Definitions and references bound across files: Swift, Dart, Elixir, Lua, Bash, Zig, Haskell, Solidity, Vue, Svelte and more |
| **Parsed** | 65 | Definitions and search |
| **Text only** | 88 | Full-text search |

Where a compiler indexer runs, edges reach `exact`:

| Languages | Reaches `exact` with |
|---|---|
| Go | the Go type checker built into GraphLume |
| TypeScript, JavaScript, TSX, JSX, Vue, Svelte | `scip-typescript` |
| Python | `scip-python` |
| Java, Scala, Kotlin (Gradle builds only) | `scip-java` |
| C, C++ | `scip-clang` (runs your build; asked first) |
| C# | `scip-dotnet` (runs your build; asked first) |
| Rust | `rust-analyzer` |
| Ruby | `scip-ruby` |

PHP, Swift and Dart have no compiler indexer and stay heuristic. `graphlume indexers install` adds the pinned, checksum-verified indexers.

## GraphLume capabilities by task

| Pillar | What it answers | Key commands |
|---|---|---|
| **Understand the code** | Who calls this, what it calls, how A reaches B, where to start reading | `callers` `references` `explore` `path` `tour` |
| **Change it safely** | What a change breaks, which tests to run, what a finished change broke and which tests to run | `scope` `impact` `pr-impact` `plan-change` `rename` `compile` → `verify` `handoff` |
| **See the whole system** | Routes, tables, events, config and deployments, and links across repositories | `api` `db` `events` `infra` `system` `trace` |
| **Govern and secure** | Architecture and policy as failing checks, blind spots, owners, dependencies, licences, vulnerabilities, SBOM | `arch` `policy` `ci check` `blindspots` `owners` `vulns` `sbom` `stats` |
| **Bounded context** | The files, symbols and tests a task touches, within a token budget you set | `context` `scope` `pack` `outline` `minimize-diff` `serve --profile compact` |
| **Keep it current, share it** | A fresh index as you edit, a CI-built index, a team server, graph exports and generated docs | `watch` `hooks install` `index pull` `snapshot` `serve --http` `docs` |

Every command, by task: [capabilities](docs/capabilities.md). The same answers are served over MCP (stdio or Streamable HTTP), a REST API with OpenAPI 3.1, the CLI (`--json` everywhere), the GitHub Action and a local read-only portal (`graphlume ui`).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-dark.png">
  <img alt="The GraphLume web portal: the PR blast radius page with changed symbols, code within reach, tests and a risk score, plus the event bus and HTTP endpoints pages" src="docs/assets/portal-light.png" width="100%">
</picture>

<details>
<summary><b>MCP tool profiles</b></summary>

8 tools by default (`minimal`), 21 (`standard`), 55 (`full`, 56 over stdio or with an estate), or one front-door tool (`compact`). You decide how much schema enters the agent's context:

| Profile | Tools | Includes |
|---|---:|---|
| `minimal` | 8 | `context`, `overview`, `search`, `symbol`, `definition`, `references`, `callers`, `explore` |
| `standard` | 21 | minimal plus `impact`, `tests`, `plan`, `rename`, `endpoints`, `tables`, `config`, `outline`, `compress_diff`, `coverage`, `blindspots`, `changes`, `implementations` |
| `full` | 55 | standard plus `trace`, `callees`, `owners`, `hotspots`, `deadcode`, `arch`, `policy`, `deps`, `vulns`, `sbom`, `events`, the session tools `scope`, `prompt` and `handoff`, `skeleton`, `precheck`, `taint` and more |
| `compact` | 1 | a single front-door tool of about 1,410 tokens, which also routes `skeleton` and `handoff` |

`serve`, `init`, `install` and `setup` use `minimal` unless told otherwise; change it with `--profile <name>` or `mcp.profile` in `.graphlume.yml`. Reference: [MCP tools](docs/reference/mcp-tools.md) and [CLI reference](docs/CLI.md).
</details>

## GitHub Action

The Action reports a pull request's blast radius and what `verify` found (broken callers by confidence, new table writes and configuration keys, untested changed symbols, policy findings, and the tests to run) as a sticky comment, uploads SARIF to code scanning, and fails the check on architecture violations or high-severity blind spots. Run it on `pull_request`, never on `pull_request_target` with the pull request's head checked out.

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

All inputs and outputs are in [`action.yml`](action.yml). Recipes for [GitLab CI](docs/guides/ci/gitlab.md), [Jenkins](docs/guides/ci/jenkins.md) and [Azure Pipelines](docs/guides/ci/azure.md).

## How GraphLume compares with other approaches

Grep finds text. A language server answers in one editor and one repository. Name-matching code graphs link by name. GraphLume marks which links a compiler proved, grades the rest, and refuses names it cannot resolve.

| | grep / ripgrep | Language servers | Vector search | Name-matching code graphs | Whole-file context | Hosted code graphs | **GraphLume** |
|---|:---:|:---:|:---:|:---:|:---:|:---:|:---:|
| Callers through interfaces and methods | ✗ | ✓ in one editor | ✗ | By name only | ✗ | Varies | ✓ compiler-resolved where an indexer runs |
| Says how sure it is, per answer | ✗ | ✗ | ✗ | ✗ | ✗ | Varies | ✓ four levels |
| Refuses ambiguous matches instead of guessing | n/a | n/a (resolved by the compiler) | ✗ | ✗ | n/a | Varies | ✓ |
| Blast radius with the tests that cover it | ✗ | ✗ | ✗ | Partial | ✗ | Varies | ✓ |
| Routes, database tables and events in the graph | ✗ | ✗ | ✗ | Partial | ✗ | Varies | ✓ |
| Across repositories | ✗ | ✗ | ✗ | ✗ | ✗ | Varies | ✓ |
| Runs with no network requests | ✓ | ✓ | Varies | Varies | ✓ | ✗ | ✓ |
| **Where it wins** | A one-off string search; nothing to index | Zero setup in one editor | Finding code by meaning when no name says so | Fast to build across many languages | No setup; fine for one small file | A shared index with no local install | A change's reach, graded and with evidence |

Why a graph instead of embeddings: [docs/WHY_NOT_VECTOR_RAG.md](docs/WHY_NOT_VECTOR_RAG.md).

## Security, privacy and verified releases

- **No network.** Indexing and answering make no network requests: no telemetry, no cloud service, no API keys. A zero-egress gate checks this on every release. Every command that can reach the network, and what forbids it, is in the [egress inventory](docs/operations/egress.md).
- **Downloads only on your yes.** Compiler indexers are pinned and checksum-verified, offered with what each downloads, and anything that changes your system is asked about on its own. `GRAPHLUME_OFFLINE=1` forbids any download.
- **Secrets are redacted** (`.env*` files, keys and credential patterns) before anything is stored or returned, and the audit log records a salted hash and the shape of each call's arguments, never the arguments.
- **Safe on untrusted repositories.** A repository's own `.graphlume.yml` can only choose what to index; running a compiler indexer is allowed only by your user configuration, compiler indexes are kept in your user cache directory, and reads are confined to the repository root.
- **Verifiable releases.** Every release ships SHA-256 checksums signed with Sigstore, signed build provenance (SLSA Build L2) and CycloneDX SBOMs; the installers verify the signature when cosign or gh is installed. See [verifying a release](docs/operations/verifying-a-release.md).
- **Self-hosting.** The [threat model](docs/security/threat-model.md) lists each trust boundary, the control in code for every threat and the risks that have none; the [data flow](docs/security/data-flow.md) follows what goes where. The [team server guide](docs/guides/team-server.md) and the [Helm chart](deploy/helm/graphlume/README.md) run it with named, scoped tokens on a read-only root filesystem.

Report a vulnerability privately as described in [SECURITY.md](.github/SECURITY.md). Details: [security model](docs/security.md).

## GraphLume docs and llms.txt for agents

- [`llms.txt`](llms.txt): what GraphLume is and where each document lives, for an agent to read first.
- [`llms-install.md`](llms-install.md): step-by-step setup an agent can follow.
- The [user guide](docs/USER_GUIDE.md), [CLI reference](docs/CLI.md) and [MCP tools](docs/reference/mcp-tools.md), all plain Markdown.

## Troubleshooting and uninstall

- **Check the setup.** `graphlume doctor` checks GraphLume's prerequisites and the index. `graphlume agent --check` checks that your agent reaches GraphLume. Error messages and their fixes: [troubleshooting](docs/troubleshooting.md).
- **Remove one project's index.** `graphlume clean --dry-run` lists what `graphlume clean` would remove from the current project. Run it without `--dry-run` to remove it.
- **Remove GraphLume from this machine.** `graphlume uninstall` stops GraphLume's processes, unregisters the MCP server from every agent, and removes Git hooks, guidance blocks, each project's `.graphlume/` and `~/.graphlume`. Preview it with `graphlume uninstall --dry-run`. The binary stays unless you add `--self`.
- **Known issues and planned work:** [roadmap](docs/ROADMAP.md).


## FAQ

### When is GraphLume not worth using?

On a small single-language project, for one-file edits, or when a string search answers the question. See [when not to use GraphLume](#when-not-to-use-graphlume).

### What does `exact` mean?

A compiler proved the edge: the Go type checker built into GraphLume, or a language's SCIP indexer. Nothing else may claim it. Everything else is graded `high`, `medium` or `low`. See [confidence levels](docs/confidence.md).

### Does GraphLume send my code anywhere?

No. GraphLume runs on your machine, stores its index in `.graphlume/` inside the project, and makes no network requests while indexing or answering.

### Which AI coding agents does GraphLume work with?

Any agent that supports MCP. GraphLume registers itself with 30 agents and editors, including Claude Code, Codex CLI, Cursor, VS Code with Copilot, Windsurf, Antigravity, Gemini CLI and Zed, and prints the steps for 16 more. Agents without MCP can call the CLI with `--json` or the REST API.

### How is GraphLume different from vector search or RAG over code?

Vector search returns text that looks similar. GraphLume returns relationships that exist, resolved by syntax and, where available, a compiler, with a confidence level on each one.

### Is GraphLume a knowledge graph?

Yes. GraphLume stores definitions, calls, routes, database tables and events in one local graph, with a confidence level on every edge.

### How do I install GraphLume?

Run the install script from the [Quickstart](#quickstart), then `graphlume init --all` in your project. Homebrew, npm, pipx, Go, Docker and Nix also work.

### Which languages does GraphLume support?

202 languages in four tiers: 13 typed, 36 resolved, 65 parsed and 88 text only. Compiler-proven `exact` edges cover Go, TypeScript, JavaScript, Python, Java, Scala, Kotlin, C, C++, C#, Rust and Ruby. See [languages](#languages-graphlume-supports).

### How does GraphLume connect to my agent over MCP?

`graphlume init --all` registers GraphLume's MCP server with your agents. The default profile exposes 8 tools; the `compact` profile exposes one front-door tool of about 1,410 tokens. See [MCP tools](docs/reference/mcp-tools.md).

### Does GraphLume reduce the context my agent reads?

GraphLume returns bounded, paged answers and budgeted context packs instead of whole files. GraphLume publishes no savings figure until a paired, billed benchmark exists.

### Is GraphLume free?

Yes. GraphLume is open source under the Apache License 2.0.

More questions: [docs/FAQ.md](docs/FAQ.md).

## Community, contributing and license

Questions go to [Discussions](https://github.com/sutrakam/graphlume/discussions), and bug reports and feature requests to [GitHub Issues](https://github.com/sutrakam/graphlume/issues). Read the [contributing guide](.github/CONTRIBUTING.md) and the [code of conduct](.github/CODE_OF_CONDUCT.md) before opening a pull request. GraphLume follows [Semantic Versioning](https://semver.org), with changes recorded in the [changelog](CHANGELOG.md).

Licensed under the Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE); third-party components are listed in [THIRD_PARTY.md](THIRD_PARTY.md). GraphLume is maintained by Satyendra Singh for Sutrakam, and the project's authors are listed in [AUTHORS](AUTHORS); the GraphLume name and marks are covered in [TRADEMARKS.md](TRADEMARKS.md).

---

<div align="center">

<sub>GraphLume, by <b><a href="https://github.com/sutrakam">Sutrakam</a></b> · <i>Concise tools. Exact work.</i></sub>

[Back to top](#top)

</div>
