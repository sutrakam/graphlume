<div align="center">

<a id="top"></a>

<h1>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/brand/graphlume-lockup-dark.svg">
  <img alt="GraphLume" src="docs/brand/graphlume-lockup-light.svg" width="340">
</picture>
</h1>

### Compiler-proven code intelligence for AI coding agents

GraphLume is a local code knowledge graph and MCP server. It tells your agent who calls this,<br>
what breaks and which tests cover it, with `file:line` evidence and a confidence level on every edge.

[![Release](https://img.shields.io/github/v/release/sutrakam/graphlume?label=release&style=flat-square&color=0a7468)](https://github.com/sutrakam/graphlume/releases/latest)
[![License](https://img.shields.io/badge/license-Apache--2.0-111315?style=flat-square)](LICENSE)
[![High-confidence edges](https://img.shields.io/badge/high--confidence_edges-405_of_420_correct-111315?style=flat-square)](BENCHMARKS.md#accuracy)
[![Signed releases](https://img.shields.io/badge/releases-signed_(Sigstore)-111315?style=flat-square)](docs/operations/verifying-a-release.md)

**[Quickstart](#quickstart)** · **[Features](#features)** · **[Comparison](#how-graphlume-compares)** · **[Agents](#supported-agents)** · **[Languages](#supported-languages)** · **[Docs](#documentation)**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.png">
  <img alt="GraphLume showing the callers of UpdateStatus marked exact, high and medium, and the route, table and test it reaches, each edge with file:line evidence" src="docs/assets/hero-light.png" width="100%">
</picture>

*Exact when a compiler proved it. Honest when it didn't.*

</div>

<!-- mcp-name: io.github.sutrakam/graphlume -->

## Why GraphLume

AI agents search code as text, then edit on a guess. GraphLume gives them the relationships instead.

- **Proven, not guessed.** An edge marked `exact` was proved by a compiler. Everything else is graded `high`, `medium` or `low`, and a name that could mean several things is refused.
- **Honest about its limits.** Every answer says what it could not see, so an empty result is not read as "nothing breaks".
- **Local.** One Go binary. No telemetry, no API keys, and no network requests while indexing or answering.
- **Free, including the team features.** Cross-repository links, policy gates, SBOMs, audit logs and self-hosting are all Apache-2.0.

## Quickstart

**1. Install** (macOS and Linux)

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
```

**2. Set up your project.** This builds the index, connects the coding agents it finds and installs the Git hooks that keep the index fresh. It asks before it downloads anything.

```bash
cd your-project && graphlume init --all
```

**3. Ask your agent**

> *What breaks if I change `<your function>`?*

Check the connection at any time with `graphlume agent --check`. To see every file `init` would write first, add `--dry-run`.

<details>
<summary><b>Windows, Homebrew, Go, Docker, Nix and Linux packages</b></summary>

<br>

| Platform | Command |
|---|---|
| Windows (PowerShell) | `irm https://raw.githubusercontent.com/sutrakam/graphlume/main/install.ps1 \| iex` |
| Homebrew | `brew install sutrakam/tap/graphlume` |
| Go 1.26+ | `go install github.com/sutrakam/graphlume/cmd/graphlume@latest` |
| Nix | `nix run github:sutrakam/graphlume -- version` |
| Arch Linux (AUR) | `yay -S graphlume-bin` |

```bash
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/workspace" ghcr.io/sutrakam/graphlume init --index
```

Each release also carries `.deb` and `.rpm` packages and a `.mcpb` bundle for Claude Desktop. GraphLume runs on macOS, Linux and Windows, on x86-64 and ARM64. Pinned versions, checksum verification and offline installs are in the [installation guide](docs/getting-started/installation.md).

</details>

<details>
<summary><b>Let your agent install it</b></summary>

<br>

Paste this into any terminal-based coding agent:

```text
Read https://raw.githubusercontent.com/sutrakam/graphlume/main/llms-install.md and set up GraphLume for this repository.
```

</details>

> [!NOTE]
> **Upgrading from 1.0?** Run `graphlume migrate` once in each indexed project.

## What an answer looks like

```console
$ graphlume callers Capture --path …/payments/service.go
3 caller(s) of Capture (…/payments/service.go:49) are recorded.

KIND   SYMBOL                  EVIDENCE                         CONFIDENCE
CALLS  CaptureHandler.Serve    …/api/capture.go:19              exact (compiler)
CALLS  TestCapture_Happy       …/payments/service_test.go:61    exact (compiler)
CALLS  TestCapture_Idempotent  …/payments/service_test.go:73    exact (compiler)
```

<sub>From the demo project in this repository, with long paths shortened to <code>…</code>.</sub>

Every edge carries one of four levels, so an agent knows when to act and when to check:

| Level | What it means | What the agent should do |
|---|---|---|
| `exact` | A compiler proved it. Nothing else may claim this level. | Act on it |
| `high` | A strong rule: a stated type or an import | Act on it |
| `medium` | Scope and package boundaries | Verify it |
| `low` | A matching name exists | Treat it as a lead |

More: [confidence levels](docs/confidence.md) and the [glossary](docs/glossary.md).

## Features

| | What your agent can ask | Commands |
|---|---|---|
| **Understand the code** | Who calls this? How does A reach B? Where do I start reading? | `callers` `references` `explore` `path` `tour` |
| **Change it safely** | What breaks if I change this? Which tests should I run? | `impact` `pr-impact` `plan-change` `rename` `verify` |
| **See the whole system** | Which service calls this endpoint? Which tables does it write? | `api` `db` `events` `infra` `system` |
| **Govern and secure** | Does this break our architecture rules? What are we shipping? | `policy` `ci check` `owners` `vulns` `sbom` |
| **Keep context small** | Which few files matter for this task, within my token budget? | `context` `scope` `pack` `outline` |
| **Share it with a team** | Can everyone use one fresh index? | `watch` `index pull` `snapshot` `serve --http` |

Every command is listed in [capabilities](docs/capabilities.md). The sections below follow the work from one change to a whole estate.

### From task to pull request

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/change-loop-dark.svg">
  <img alt="Five steps of a change: scope the task, check its impact, edit, verify the finished change, and report on the pull request" src="docs/assets/change-loop-light.svg" width="100%">
</picture>

```bash
graphlume scope "add idempotency to payment capture"   # files to read, tests to run
graphlume impact --enumerate PaymentService.Capture    # every place that uses it
graphlume verify                                       # callers and rules your edit broke
graphlume pr-impact --base main                        # BLOCK, REVIEW or APPROVE, with reasons
```

Also here: `rename --apply` writes only when every site is proven, `trace-lookup` ties a stack trace to the code, and `handoff` briefs the next session on what changed.

### Many repositories, one portal

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-hub-dark.svg">
  <img alt="Four repositories attached to one local portal on one port. One of them is detached and attached again while its index stays. The portal answers questions that cross repositories" src="docs/assets/portal-hub-light.svg" width="100%">
</picture>

Run `graphlume ui` in any indexed repository, from any terminal. The first run starts the portal; every later one joins it. Each project gets its own address, `http://127.0.0.1:7777/p/<project>/`, and you switch between them from the selector at the top.

| To | Run |
|---|---|
| Open this repository in the portal | `graphlume ui` |
| See which projects are attached and which are available | `graphlume ui projects` |
| Attach a project | `graphlume ui attach <project>` |
| Detach a project and keep its index | `graphlume ui detach <project>` |
| Point a project at its new folder after a move | `graphlume ui relocate <project> <path>` |
| Stop the portal and keep the attached list | `graphlume ui stop` |

You can also attach and detach from the **Indexes** page. The portal opens an index only while someone is viewing it and closes it after 15 idle minutes, so ten attached projects cost about what one does.

**Ask across repositories.** List the members once in a file. GraphLume then joins the HTTP calls, Go module calls and shared tables between them. Each repository keeps its own index, and nothing is merged.

```yaml
# graphlume.system.yml
members:
  - name: billing-web
    index: ../billing-web/.graphlume/index.db
  - name: checkout-api
    index: ../checkout-api/.graphlume/index.db
```

```console
$ graphlume system --members graphlume.system.yml
CROSS-REPOSITORY EDGES (2)

  [high] billing-web -> checkout-api
    Create  src/clients/payments.ts:8
    calls POST /v1/payments  via fetch
    answered by POST /v1/payments  internal/api/routes.go:20
```

<sub>From the demo project in this repository, shortened. A match between two repositories is never marked <code>exact</code>, because no compiler sees both sides.</sub>

Agents get the same view with `graphlume serve --profile full --estate graphlume.system.yml`.

### See it in the portal

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-dark.png">
  <img alt="The GraphLume web portal's visual graph of a demo project: folders joined by lines whose colour shows whether each relationship is proven, very likely, uncertain or a guess" src="docs/assets/portal-light.png" width="100%">
</picture>

<table>
<tr>
<td width="50%" valign="top">
<a href="docs/assets/portal-impact-light.png"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-impact-dark.png">
  <img alt="The Impact view: rings of what a change to Capture reaches, nearest first, with its callers listed beside it" src="docs/assets/portal-impact-light.png" width="100%">
</picture></a>
<br><b>Impact.</b> What a change reaches, nearest first.
</td>
<td width="50%" valign="top">
<a href="docs/assets/portal-risk-light.png"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-risk-dark.png">
  <img alt="The Risk view: a treemap of files sized by how big they are and coloured by how often they change" src="docs/assets/portal-risk-light.png" width="100%">
</picture></a>
<br><b>Risk.</b> Big files that change often stand out.
</td>
</tr>
<tr>
<td width="50%" valign="top">
<a href="docs/assets/portal-estate-light.png"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-estate-dark.png">
  <img alt="The Estate page: calls from one repository into another, each with how sure GraphLume is" src="docs/assets/portal-estate-light.png" width="100%">
</picture></a>
<br><b>Estate.</b> Calls that cross repositories, each graded.
</td>
<td width="50%" valign="top">
<a href="docs/assets/portal-indexes-light.png"><picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/portal-indexes-dark.png">
  <img alt="The Indexes page: attached projects with a Remove button and available ones with an Add button" src="docs/assets/portal-indexes-light.png" width="100%">
</picture></a>
<br><b>Indexes.</b> Attach and detach projects with one click.
</td>
</tr>
</table>

The portal also has pages for routes, tables, events, dependencies, contract changes, languages, notes, policy, blind spots and agent activity, and one that says what each command does. It is read-only over your code and answers only on this machine. Tour: [portal guide](docs/guides/portal-guide.md).

### Use it wherever you work

| Where | How | Good for |
|---|---|---|
| **AI agents** | `graphlume init --all` | Answers over MCP while the agent works |
| **Command line** | any command, with `--json` for scripts | Quick questions and automation |
| **Web portal** | `graphlume ui` | Exploring and reviewing by eye |
| **Editor** | [editor extension](docs/guides/editor-extension.md) | Callers, impact and tests beside the code |
| **Pull requests** | [GitHub Action](#pull-request-checks) | A report and policy gates on every change |
| **Team server** | `graphlume serve --http 127.0.0.1:7788 --tokens-file <file>` | One shared index, with named and scoped tokens |

### Keep the index fresh, and share it

| To | Run |
|---|---|
| Update the index as files change | `graphlume watch`, or `watch --all` for every project |
| Update it on commits, merges and checkouts | `graphlume hooks` (set up by `init --all`) |
| Start from the index CI already built | `graphlume index pull` |
| Move an index to another machine as one verified file | `graphlume snapshot pack` and `snapshot pull` |
| Open an index someone sent you | `graphlume view <index>` |
| Ask about another commit, branch or tag | add `--at <revision>` to a query |

## How GraphLume compares

GraphLume is open source, and it includes features that commercial tools often keep for paid plans.

| Feature | GraphLume | Typical open-source tools | Typical enterprise tools |
|---|:---:|:---:|:---:|
| **Accuracy** | | | |
| Compiler-proven relationships | ✅ [12&nbsp;languages](#supported-languages) | Some | Some |
| Confidence level on every relationship | ✅ | Some | Some |
| Says what an answer could not see | ✅ | Some | Some |
| **Change safety** | | | |
| Impact of a change, with the tests that reach it | ✅ | Some | Some |
| Routes, database tables and events in one graph | ✅ | Some | Some |
| Pull request report and SARIF | ✅ Free | Some | Often paid |
| **Scale and governance** | | | |
| Links across repositories | ✅ Free | Some | Often paid |
| Architecture and policy gates in CI | ✅ Free | Some | Often paid |
| SBOM, licence and vulnerability reports | ✅ Free | Rarely | Often paid |
| Audit log and scoped team tokens | ✅ Free | Rarely | Often paid |
| Self-hosted, with no network needed | ✅ Free | Often | Often paid |
| Single sign-on and a user directory | ❌ | Rarely | Often paid |
| Vendor support contract | ❌ | Rarely | Often paid |
| **Price** | **Free** (Apache&#8209;2.0) | Free | Subscription |

<sub>General patterns across each category as of December 2026; individual products differ. Why a graph and not embeddings: <a href="docs/WHY_NOT_VECTOR_RAG.md">graph or vector search</a>.</sub>

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/flow-dark.svg">
  <img alt="How GraphLume works: source code, compiler facts, Git history and test coverage are indexed into one local code graph with four confidence levels, which agents, the command line, the web portal, pull requests and scripts all ask" src="docs/assets/flow-light.svg" width="100%">
</picture>

1. **Index.** GraphLume parses your code with tree-sitter and adds compiler facts where an indexer is available. The index stays in `.graphlume/`.
2. **Resolve.** Each reference is bound to its definition and graded. Ambiguous names are refused, not guessed.
3. **Answer.** Your agent asks over MCP and gets short, paged answers with evidence. Edited files are re-indexed as you work.

## Supported agents

`graphlume init --all` registers itself with 30 agents and editors, and prints the steps for 16 more.

| Agent | `--client` | Hooks |
|---|---|---|
| Claude Code | `claude-code` | Pre-tool, post-tool and session |
| Codex CLI | `codex-cli` | None |
| Cursor | `cursor` | None |
| VS Code (Copilot) | `vs-code-copilot` | None |
| Windsurf | `windsurf` | None |
| Antigravity | `antigravity` | None |
| Gemini CLI | `gemini-cli` | None |
| Zed | `zed` | None |

To connect a single agent, run `graphlume install --client <name>`. `graphlume install --list` shows every name and which agents are on your machine.

<details>
<summary><b>All agents, and manual setup</b></summary>

<br>

**Registered automatically:** Amp, Antigravity, Augment (Auggie), Claude Code, Claude Desktop, Cline CLI, CodeBuddy CLI, Codebuff, Codex CLI, Continue, Copilot CLI, Cursor, Devin Desktop, Factory Droid, Gemini CLI, Goose, Junie (JetBrains), Kilo Code, Kimi Code CLI, Kiro, LM Studio, mcphub.nvim (Neovim), Qoder CLI, Qwen Code, Tabnine CLI, VS Code (Copilot), Warp, Windsurf, Windsurf Next and Zed (Visual Studio instead of Zed on Windows).

**Set up by hand:** Amazon Q Developer CLI, Cline (VS Code extension), JetBrains AI Assistant, Crush, Jan, Eclipse (Copilot), OpenCode, Qoder, Lingma, CodeBuddy and Trae IDEs, Raycast, Msty, Cherry Studio, 5ire and Roo Code.

**Without local MCP:** Aider and Plandex use the command line. ChatGPT and Android Studio connect to `graphlume serve --http`.

Any other client that reads an `mcp.json` file:

```json
{ "mcpServers": { "graphlume": { "command": "graphlume", "args": ["serve"] } } }
```

Details for each agent: [coding agents](docs/guides/coding-agents.md).

</details>

<details>
<summary><b>MCP tool profiles: choose how many tools your agent loads</b></summary>

<br>

| Profile | Tools | Best for |
|---|---:|---|
| `minimal` | 8 | The default: search, symbols, callers and task context |
| `standard` | 21 | Adds impact, tests, planning, rename, routes and tables |
| `full` | 55 | Everything, including policy, dependencies, events and tracing |
| `compact` | 1 | One front-door tool of about 1,470 tokens |

Change it with `--profile <name>` or `mcp.profile` in `.graphlume.yml`. Reference: [MCP tools](docs/reference/mcp-tools.md).

</details>

## Supported languages

GraphLume reads 202 languages in four tiers. In these, a compiler can prove the edges:

| Languages | Reaches `exact` with |
|---|---|
| Go | the Go type checker built into GraphLume |
| TypeScript, JavaScript, TSX, JSX, Vue, Svelte | `scip-typescript` |
| Python | `scip-python` |
| Java, Kotlin (Gradle builds only) | `scip-java` |
| C, C++ | `scip-clang` (runs your build; asked first) |
| C# | `scip-dotnet` (runs your build; asked first) |
| Rust | `rust-analyzer` |
| Ruby | `scip-ruby` |

PHP, Scala, Swift and Dart have no compiler indexer, so their edges stay graded.

<details>
<summary><b>The four language tiers</b></summary>

<br>

| Tier | Count | What you get |
|---|---:|---|
| **Typed** | 13 | Definitions, imports and receiver-aware references that reach `high`: C#, C++, Go, Java, JavaScript, Kotlin, PHP, Python, Ruby, Rust, Scala, TSX, TypeScript |
| **Resolved** | 36 | Definitions and references bound across files: Swift, Dart, Elixir, Lua, Bash, Zig, Haskell, Solidity, Vue, Svelte and more |
| **Parsed** | 65 | Definitions and search |
| **Text only** | 88 | Full-text search |

`graphlume languages` prints the full list. `graphlume indexers install` adds the pinned, checksum-verified compiler indexers.

</details>

## Pull request checks

The GitHub Action comments on each pull request with what it can break and the tests to run, and uploads its findings to code scanning.

<details>
<summary><b>Show the workflow</b></summary>

<br>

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

Run it on `pull_request`, never on `pull_request_target` with the pull request's head checked out. All inputs are in [`action.yml`](action.yml).

</details>

Also for [GitLab CI](docs/guides/ci/gitlab.md), [Jenkins](docs/guides/ci/jenkins.md) and [Azure Pipelines](docs/guides/ci/azure.md).

## Accuracy

Checked by hand on 14 open-source projects that GraphLume was not tuned on:

| What was checked | Correct or found |
|---|---|
| `high`-confidence edges that are correct | **405 of 420 (96%)** (judge: human, n=420) |
| Calls found in the sampled files | **450 of 529 (85%)** (judge: human, n=529) |
| Definitions found, 14 languages | **3,081 of 3,106**, 12 spurious (judge: human, n=3,106) |

Measured on 13 Nov 2026 with build `8748b29`. Methods, speed results and weak spots: [benchmarks](BENCHMARKS.md) and [accuracy](docs/accuracy.md). Measure your own code with `graphlume accuracy`.

## When not to use GraphLume

- **A text search is enough.** For a string search or a small one-language project, `rg` is simpler.
- **The first index must be fast.** GraphLume resolves references across files before it answers, so its first index takes longer than simpler tools. Later updates are quick. See the [timings](BENCHMARKS.md).
- **Your code is wired at runtime.** Dependency injection, reflection and dynamic dispatch can be missed. Answers say so.
- **You want general refactoring.** GraphLume only edits through `rename` and Go `move`. Use your IDE for the rest.

## Security and privacy

- **Your code stays on your machine.** A zero-egress gate checks this on every release. The [egress inventory](docs/operations/egress.md) lists every command that can use the network.
- **Downloads need your yes.** Compiler indexers are pinned and checksum-verified. `GRAPHLUME_OFFLINE=1` forbids all downloads.
- **Secrets are redacted** before anything is stored or returned, and the audit log never records call arguments.
- **Safe on code you don't trust.** A cloned repository cannot make GraphLume run its build.
- **Verifiable releases.** Sigstore-signed checksums, SLSA Build L2 provenance and CycloneDX SBOMs. See [verifying a release](docs/operations/verifying-a-release.md).

Report a vulnerability privately through [SECURITY.md](.github/SECURITY.md). Details: [security model](docs/security.md) and [threat model](docs/security/threat-model.md).

## Documentation

| Start here | Reference | Operate |
|---|---|---|
| [User guide](docs/USER_GUIDE.md) | [Command line](docs/CLI.md) | [Team server](docs/guides/team-server.md) |
| [Installation](docs/getting-started/installation.md) | [MCP tools](docs/reference/mcp-tools.md) | [Helm chart](deploy/helm/graphlume/README.md) |
| [Coding agents](docs/guides/coding-agents.md) | [Capabilities](docs/capabilities.md) | [CI gates](docs/operations/ci-cd-gates.md) |
| [FAQ](docs/FAQ.md) | [Architecture](docs/architecture.md) | [Troubleshooting](docs/troubleshooting.md) |

For agents: [`llms.txt`](llms.txt) and [`llms-install.md`](llms-install.md). What's next: [roadmap](docs/ROADMAP.md) and [changelog](CHANGELOG.md).

**Uninstall:** `graphlume uninstall --dry-run` shows what would be removed; run it without `--dry-run` to remove it. Add `--self` to remove the binary too.

## Contributing

Questions are welcome in [Discussions](https://github.com/sutrakam/graphlume/discussions), and bugs and ideas in [Issues](https://github.com/sutrakam/graphlume/issues). Please read the [contributing guide](.github/CONTRIBUTING.md) and the [code of conduct](.github/CODE_OF_CONDUCT.md) first.

## License

[Apache License 2.0](LICENSE). See also [NOTICE](NOTICE), [third-party components](THIRD_PARTY.md), [AUTHORS](AUTHORS) and [TRADEMARKS.md](TRADEMARKS.md).

<div align="center">
<br>
<sub>GraphLume, by <a href="https://github.com/sutrakam"><b>Sutrakam</b></a> · <i>Concise tools. Exact work.</i></sub>

[Back to top](#top)

</div>
