# GraphLume

**GraphLume is a local code knowledge graph and MCP server for AI coding agents. GraphLume answers who calls this, what breaks and which tests cover it, with `file:line` evidence and a confidence level on every edge.**

*Exact when a compiler proved it. Honest when it didn't.*

Compiler-proven code intelligence for AI coding agents: callers, blast radius and tests over MCP, each with file:line evidence and a confidence level. Local, one Go binary.

## Quickstart

```bash
curl -fsSL https://raw.githubusercontent.com/sutrakam/graphlume/main/install.sh | sh
cd your-project && graphlume init --all
```

`graphlume init --all` asks before any download, builds the index in `.graphlume/`, registers the MCP server with every detected agent and adds guidance to the agent instruction files that already exist. Every other install method (Homebrew, npm, pipx, Go, release archives, Windows) is in [Installation](getting-started/installation.md); the first index and first questions are in the [user guide](USER_GUIDE.md).

## What every answer carries

- **A confidence level on every edge.** `exact` means a compiler proved it (the Go type checker, or a SCIP indexer) and nothing else may claim it; `high`, `medium` and `low` are graded. Act on exact and high, verify medium, treat low as a lead. See [confidence levels](confidence.md).
- **Its limits.** An answer is a lower bound: an empty result means "nothing found", never "nothing breaks". Ambiguous names are refused rather than guessed.
- **No network requests while indexing or answering.** Indexer downloads happen only after you say yes, and a zero-egress gate checks every release. See [network egress](operations/egress.md). No telemetry: it is [off unless explicitly turned on](../internal/observe/telemetry.go).

## Measured accuracy

405 of 420 `high`-confidence edges correct and 450 of 529 calls found, checked by hand on 14 projects the work was not tuned on, 13 Nov 2026 (judge: human, n=420 and n=529). Method and every other figure: [BENCHMARKS.md](../BENCHMARKS.md#at-a-glance) and [accuracy](accuracy.md).

## Set it up for your agent

[Claude Code](agents/claude-code.md) · [Cursor](agents/cursor.md) · [Codex CLI](agents/codex-cli.md) · [Gemini CLI](agents/gemini-cli.md) · [VS Code (Copilot)](agents/vscode-copilot.md) · [Windsurf](agents/windsurf.md) · [Zed](agents/zed.md) · [Cline](agents/cline.md) · [every supported agent](guides/coding-agents.md)

## Languages where a compiler proves the edges

[Go](languages/go.md) · [TypeScript and JavaScript](languages/typescript.md) · [Python](languages/python.md) · [Java, Scala and Kotlin](languages/java.md) · [Rust](languages/rust.md). `graphlume languages` prints all of them and the tier each is in.

## When not to use GraphLume

String searches on small projects (grep is simpler), general refactoring (only `rename` and Go `move` edit code), or a cold index that must be fast. The [non-goals](NON-GOALS.md) say what GraphLume deliberately does not do, and the [FAQ](FAQ.md) answers the questions an evaluator asks.
