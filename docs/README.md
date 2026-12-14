# GraphLume documentation

Start with the user guide: it covers installation, setting up a
project, connecting an agent, every command by task and every configuration
key. This page lists every page once, in six groups.

## Getting started

| Page | What it covers |
|---|---|
| [Site home](index.md) | The docs site's front page: what GraphLume is, the quickstart and where to go next |
| [User guide](USER_GUIDE.md) | Install, set up, connect agents and use every command by task, with real output; the configuration reference and four worked paths |
| [Installation](getting-started/installation.md) | Install script, Go toolchain, release archives, container image, offline installs and Windows package managers |
| [Agent integration](agent-integration.md) | The MCP registration and the guidance block an agent needs, and how to check both |
| [Coding agents](guides/coding-agents.md) | Every supported agent: which are configured automatically, which by hand, and which over HTTP |

## Agents and languages

| Page | What it covers |
|---|---|
| [Claude Code](agents/claude-code.md) | Setting up GraphLume in Claude Code, its hooks, and checking it is used |
| [Cursor](agents/cursor.md) | Setting up GraphLume in Cursor and checking it is used |
| [Codex CLI](agents/codex-cli.md) | Setting up GraphLume in Codex CLI and checking it is used |
| [Gemini CLI](agents/gemini-cli.md) | Setting up GraphLume in Gemini CLI and checking it is used |
| [VS Code (Copilot)](agents/vscode-copilot.md) | Setting up GraphLume for Copilot agent mode in VS Code |
| [Windsurf](agents/windsurf.md) | Setting up GraphLume in Windsurf and Windsurf Next |
| [Zed](agents/zed.md) | Setting up GraphLume in Zed |
| [Cline](agents/cline.md) | Setting up GraphLume in Cline CLI and the Cline VS Code extension |
| [Go](languages/go.md) | Go: the built-in type checker and what reaches `exact` |
| [TypeScript and JavaScript](languages/typescript.md) | `scip-typescript` and what reaches `exact` |
| [Python](languages/python.md) | `scip-python` and what reaches `exact` |
| [Java, Scala and Kotlin](languages/java.md) | `scip-java`, the build it runs and what reaches `exact` |
| [Rust](languages/rust.md) | `rust-analyzer` and what reaches `exact` |

## Guides

| Page | What it covers |
|---|---|
| [Capabilities by task](capabilities.md) | Every command grouped by the job it does, with the MCP tool that serves the same answer |
| [Reading the output](guides/cli-output-guide.md) | What each command prints and how to read it |
| [The web portal](guides/portal-guide.md) | Every page of `graphlume ui` and how to read it |
| [Editor extension](guides/editor-extension.md) | Callers, impact, tests and implementations in VS Code |
| [Protocols](guides/protocols.md) | The same tools over MCP, HTTP with OpenAPI, and the shell; team servers and tokens |
| [Worktrees, many agents and many repositories](guides/many-agents.md) | Several checkouts, agents and repositories on one machine |
| [Remote development](guides/remote-development.md) | Running GraphLume where the code lives |
| [Team server](guides/team-server.md) | Running `serve --http --tokens-file` as a service: probes, Kubernetes, systemd, TLS |
| [Azure Pipelines](guides/ci/azure.md) | A pull-request gate recipe |
| [GitLab CI](guides/ci/gitlab.md) | A merge-request gate recipe |
| [Jenkins](guides/ci/jenkins.md) | A pull-request gate recipe |
| [Moving snapshots](how-to/moving-snapshots.md) | Carry an index between machines with S3, ORAS or GitLab artifacts |
| [Comparing tools](how-to/compare-tools.md) | A fair, repeatable comparison with another code-intelligence tool |
| [Alternatives by class of tool](alternatives.md) | Where grep, language servers, vector search, name-matching code graphs, whole-file context and hosted code graphs win, and where GraphLume differs |
| [FAQ](FAQ.md) | Common questions |
| [Troubleshooting](troubleshooting.md) | Error messages, keyed to their exact text, with the fix |

## Reference

| Page | What it covers |
|---|---|
| [CLI reference](CLI.md) | Every command and flag, with exit codes |
| [CLI reference, copy](reference/cli.md) | A generated copy of the canonical CLI reference above, with links relative to `reference/`, rebuilt by `scripts/sync-cli-reference.sh` |
| [MCP tools](reference/mcp-tools.md) | The agent tools: arguments, profiles and how to read an answer |
| [Query language](reference/query-language.md) | The index tables and the read-only SQL over them |
| [Naming conventions](reference/naming-conventions.md) | How tools, commands, flags and routes are named |
| [Confidence](confidence.md) | What `exact`, `high`, `medium` and `low` mean |
| [Glossary](glossary.md) | The terms the documentation uses |
| [Compatibility](compatibility.md) | Binary version and schema version |
| [Audit log fields](audit-fields.md) | The fields of `.graphlume/audit.jsonl` and their ECS and OCSF mapping |
| [Policy rule library](policy-library.md) | Ready-made rules for the `policy:` block |
| [Accuracy](accuracy.md) | How resolution is measured against compiler indexes, and the results |
| [Accuracy fixtures](accuracy-fixtures.md) | The ground-truth corpora behind the accuracy figures |
| [Benchmarking](BENCHMARKING.md) | How to reproduce every published number |
| [Benchmarks](../BENCHMARKS.md) | The published numbers, each with its source |

## Operations

| Page | What it covers |
|---|---|
| [CI/CD change-safety gates](operations/ci-cd-gates.md) | The GitHub Action, SARIF and pull-request comments |
| [Performance](performance.md) | Indexing speed, memory, and the settings that change them |
| [Scale testing](operations/scale-testing.md) | The size suite and its measurements at 250,000 symbols |
| [Distribution channels](operations/distribution.md) | Where each release archive is published |
| [Verifying a release](operations/verifying-a-release.md) | Checking a download's signature, provenance and SBOM |
| [Release checklist](operations/release-checklist.md) | Every user journey a release must pass, and the test that holds it |
| [Network egress](operations/egress.md) | Every way GraphLume reaches the network, and what forbids it |
| [Security](security.md) | Path containment, secret redaction and what a repository can never make GraphLume run |
| [Threat model](security/threat-model.md) | Assets, actors, trust boundaries, and each threat with its control |
| [Data flow](security/data-flow.md) | What data goes where, by activity, and what forbids the network paths |
| [Helm chart](../deploy/helm/graphlume/README.md) | Running the team server on Kubernetes |
| [Development](development.md) | Setting up, the test tiers, the correctness gates and the engineering rules |
| [Package map](development/package-map.md) | Every Go package by layer, with what it owns (generated) |
| [Git workflow](git-workflow.md) | Branches, commits, releases and migrations |
| [Contributing](../.github/CONTRIBUTING.md) | How to propose a change |
| [Brand kit](brand/README.md) | The logo and card artwork |

## Concepts

| Page | What it covers |
|---|---|
| [Architecture](architecture.md) | The layers, their boundaries, the invariants, the atomic swap, code conventions and design patterns |
| [Portal architecture](portal-architecture.md) | How the portal gets its data, for contributors changing `graphlume ui` |
| [Why not vector RAG](WHY_NOT_VECTOR_RAG.md) | Why a graph of proven relationships rather than similarity search |
| [Non-goals](NON-GOALS.md) | What GraphLume deliberately does not do, and why |
| [Roadmap](ROADMAP.md) | What is planned and what is known to be open |
| [About](about.md) | Maintainer, licence, support, security reports and citation |
