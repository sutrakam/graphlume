# GraphLume messaging

The one source for how GraphLume describes itself: names, descriptions,
keywords, proof points and comparison wording. Every README line, manifest
description and listing text copies a string from this page verbatim, and
`go test ./internal/cli/ -run PublicFacts` fails when a copy drifts.

Updated: 2026-12-14, for v1.1.0.

## Voice

- Lead with proof, not savings. Every figure carries its denominator, the date
  it was measured and a link to [BENCHMARKS.md](../../BENCHMARKS.md)
  ("405 of 420", never "96%" alone).
- No token, cost or speed-up claims, and no multipliers, until a paired,
  billed benchmark is published. Schema sizes per profile are sizes, not
  savings.
- No superlatives ("most accurate", "fastest"), no "complete", no "finds
  everything". An answer is a lower bound and says so.
- Keep the confidence words as they are: `exact`, `high`, `medium`, `low`.
- State the limit in the same sentence as the claim: "exact where a compiler
  indexer runs; graded elsewhere."
- Name classes of tools, never rival products: grep, language servers, vector
  search, name-matching code graphs.
- Respect the [design non-goals](../NON-GOALS.md): GraphLume is not a
  code-search engine, does not use a model to resolve code, does not claim to
  measure task completion and does not treat a bounded answer as a complete
  one.

## Strings

Copy these exactly. The limit column is the tightest place each one goes.

| Key | Limit and where it goes | Text |
|---|---|---|
| `name` | Everywhere | GraphLume |
| `tagline` | README hero, social preview, bios | Exact when a compiler proved it. Honest when it didn't. |
| `category` | No full stop, 80 characters: Homebrew `desc`, Nix `description`, README sub-line | Compiler-proven code intelligence for AI coding agents |
| `one-line` | 100 characters: MCP Registry `description`, aqua | Compiler-proven code intelligence for AI coding agents, served locally over MCP. |
| `short` | About 170 characters: npm, PyPI summary, `.mcpb` description, Scoop, winget short description, AUR, nfpm, Docker MCP catalog, GitHub description fallback | Compiler-proven code intelligence for AI coding agents: callers, blast radius and tests over MCP, each with file:line evidence and a confidence level. Local, one Go binary. |
| `long` | 350 characters: GitHub description, winget description, `.mcpb` long description (first paragraph), directory forms | Compiler-proven code intelligence for AI coding agents. A local MCP server and CLI: callers, blast radius, tests, routes and tables, each with file:line evidence and a confidence level. Exact edges from SCIP and the Go type checker; graded tree-sitter edges elsewhere. One Go binary, no network requests while indexing or answering. |
| `definition` | README hero definition line, llms.txt first paragraph; not a manifest string | GraphLume is a local code knowledge graph and MCP server for AI coding agents. GraphLume answers who calls this, what breaks and which tests cover it, with `file:line` evidence and a confidence level on every edge. |
| `site-title` | 60 characters: the docs site home page `<title>` | GraphLume: local code knowledge graph and MCP server |
| `site-description` | 160 characters: the docs site meta description and WebSite JSON-LD; not a manifest string | GraphLume is a local code knowledge graph and MCP server for AI coding agents: who calls this, what breaks and which tests cover it, with file:line evidence. |
| `action` | 125 characters: GitHub Action `description` | Blast radius for pull requests from a local code graph: callers by confidence, tests to run, policy checks and SARIF. |
| `claude-plugin` | Claude Code plugin and marketplace entry | Compiler-proven code intelligence in Claude Code: the GraphLume MCP server, five skills (explore, impact, refactor, debug, pr-review) and a read-only explorer subagent. |
| `vscode` | VS Code extension: it describes the extension, not the product | Callers, impact, tests and implementations for the symbol under the cursor, read from the local GraphLume index. Every row carries its confidence tier. |
| `jetbrains` | JetBrains plugin: it describes the plugin, not the product | Registers the GraphLume MCP server with Junie through graphlume setup. |
| `citation` | CITATION.cff `abstract`: how the software is described when cited; not a manifest string | A local-first code knowledge graph and MCP server for AI coding agents, with file:line evidence and a confidence level on every relationship. |

Alternate lines, for social bios and section headers: "Know which answers to
trust." "Proven, graded, or unknown. Never guessed." "Every edge has a
receipt." The category sentence for longer copy: "The change-safety layer for
AI coding agents."

### Keywords

Twenty, used as the GitHub topics and as the keywords of every manifest that
takes them (npm, VS Code, `.mcpb`). `code-search` is left out on purpose: the
first design non-goal is that GraphLume is not a code-search engine.

```text
code-intelligence, scip, mcp-server, mcp, model-context-protocol, claude-code, codex, cursor, coding-agents, ai-coding, knowledge-graph, code-graph, call-graph, impact-analysis, static-analysis, tree-sitter, context-engineering, local-first, developer-tools, gemini-cli-extension
```

Category tags, for catalogs that take a category (Docker MCP `category`,
directories): `developer-tools`, `code-intelligence`, `mcp`.

### Counts

These come from the binary. Re-derive them with the command shown; the
consistency tests compare every copy with the code.

| Fact | Line to use | Command |
|---|---|---|
| Profiles | 8 tools by default (`minimal`), 21 (`standard`), 55 (`full`, 56 with an estate), or one front-door tool (`compact`). | `graphlume tool list --profile <p>` |
| Agents | Registers itself with 30 agents and editors, and prints the steps for 16 more. | `graphlume install --list` |
| Languages | 206 languages in four tiers: 13 typed, 37 resolved, 66 parsed and 90 text only. | `graphlume languages` |
| Compiler proof | `exact` for Go (built-in type checker), TypeScript, JavaScript, Python, Java, Scala, Kotlin (Gradle builds only), C, C++, C#, Rust and Ruby, through their SCIP indexers. PHP, Swift and Dart have no compiler indexer and stay heuristic. | `graphlume languages`, `graphlume indexers pins` |

## Proof points

Each claim with the code, test or published measurement behind it. Use no
other figures.

| # | Claim | Evidence |
|---|---|---|
| 1 | `exact` means a compiler proved the edge, and nothing else can claim it: the rule is checked in Go, in the database schema and before a run is published. | [`0001_schema.sql`](../../internal/store/migrations/0001_schema.sql) (`CHECK (confidence <> 'exact' OR source = 'compiler')`); `registry.validateRun` in [`registry.go`](../../internal/registry/registry.go); [NON-GOALS.md](../NON-GOALS.md#it-does-not-use-a-model-as-a-resolver) |
| 2 | 405 of 420 `high`-confidence edges correct and 450 of 529 calls found, checked by hand on 14 projects the work was not tuned on, 13 Nov 2026 (judge: human, n=420 and n=529). | [BENCHMARKS.md, At a glance](../../BENCHMARKS.md#at-a-glance) |
| 3 | Answers say what they could not see. A blast radius ends "This is a LOWER BOUND. Do not treat an empty result as proof that nothing breaks", and an empty answer means "nothing found". | `internal/mcp/capabilities.go` (the LOWER BOUND note); [README, What an answer looks like](../../README.md#what-an-answer-looks-like) |
| 4 | No network requests while indexing or answering, checked on every release by a zero-egress gate that must also catch a planted connection (negative control). Indexer downloads happen only after you say yes. | [`release.yml`](../../.github/workflows/release.yml) (the `verify` job); [`scripts/verify-zero-egress.sh`](../../scripts/verify-zero-egress.sh); [egress inventory](../operations/egress.md) |
| 5 | Signed releases: SHA-256 checksums signed with Sigstore, build provenance (SLSA Build L2) and CycloneDX SBOMs. | [`release.yml`](../../.github/workflows/release.yml) (the `provenance` job); [verifying a release](../operations/verifying-a-release.md) |

Telemetry is off unless explicitly turned on
([`internal/observe/telemetry.go`](../../internal/observe/telemetry.go)). Say
"no telemetry", never "privacy-first" without that link.

## How it compares

Use classes, never product names. The classes: grep and ripgrep, language servers, vector search over code, name-matching code graphs, whole-file context and hosted code graphs.

> Grep finds text. A language server answers in one editor and one
> repository. Name-matching code graphs link by name. GraphLume marks which
> links a compiler proved, grades the rest, and refuses names it cannot
> resolve.

Say where each class wins:

| Class | Where it wins | Where GraphLume differs |
|---|---|---|
| grep and ripgrep | A one-off string search on a small project; nothing to index | Callers through interfaces and methods, with a confidence per edge |
| Language servers | Zero setup inside one editor and one repository | Routes, tables, events and tests in the same graph, across repositories, with `exact` marked |
| Vector search over code | Finding code by meaning when no name says so | Returns relationships that exist, not text that looks similar |
| Name-matching code graphs | Fast to build across many languages | Refuses ambiguous names instead of guessing, and says which edges a compiler proved |
| Whole-file context | No setup; fine for one small file | Returns bounded, paged answers with evidence instead of whole files |
| Hosted code graphs | A shared index with no local install | Runs on your machine and makes no network requests while indexing or answering |

## Search phrases

Phrases developers and answer engines use for this category. Use them in
headings and first sentences where they are true; they are not claims.
"Knowledge graph" is accurate: GraphLume stores definitions, calls, routes,
tables and events in one local graph.

- Primary: codebase knowledge graph MCP server; MCP server for Claude Code code graph; what breaks if I change this function; blast radius for pull requests; SCIP code intelligence.
- Secondary: call graph MCP; code graph MCP server; codebase index; accurate code graph for coding agents; tree-sitter call graph CLI; impact analysis for AI refactoring; local-first code indexing for agents.

## Never say

- Any percentage or multiple of tokens, cost or time saved.
- "Agents finish more tasks" or any success-rate claim.
- "Complete call graph", "finds everything", "never misses".
- "AI-powered resolution" or anything that implies a model finds relationships.
- "Offline" on its own: say "no network requests while indexing or answering".
- Rival product names, in any file in this repository.
