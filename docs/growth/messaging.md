# GraphLume messaging

How GraphLume describes itself: voice, comparison wording, search phrases and
words to avoid. Kept out of the public tree. The strings themselves (names,
descriptions, keywords, counts and proof points) are in
[docs/brand/strings.md](../brand/strings.md).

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
