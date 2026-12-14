# Alternatives to GraphLume, by class of tool

Last updated: 13 December 2026.

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
A coding agent can also use grep, a language server, vector search over code, a
name-matching code graph, whole files read into context, or a hosted code
graph. This page compares GraphLume with each class, not with named products.
Each section says where the class wins and where GraphLume differs. To measure
a particular tool on your own code, follow [Comparing tools](../how-to/compare-tools.md).

| Class | Where it wins | Where GraphLume differs |
|---|---|---|
| grep and ripgrep | A one-off string search on a small project; nothing to index | Callers through interfaces and methods, with a confidence per edge |
| Language servers | Zero setup inside one editor and one repository | Routes, tables, events and tests in the same graph, across repositories, with `exact` marked |
| Vector search over code | Finding code by meaning when no name says so | Returns relationships that exist, not text that looks similar |
| Name-matching code graphs | Fast to build across many languages | Refuses ambiguous names instead of guessing, and says which edges a compiler proved |
| Whole-file context | No setup; fine for one small file | Returns bounded, paged answers with evidence instead of whole files |
| Hosted code graphs | A shared index with no local install | Runs on your machine and makes no network requests while indexing or answering |

## grep and ripgrep

**Where grep wins.** A string search on a small, single-language project, or a
one-file edit. There is no index to build or keep fresh.

**Where GraphLume differs.** Grep finds text. GraphLume finds the callers of a
symbol through interfaces and methods, and marks each edge `exact`, `high`,
`medium` or `low`. A blast radius from `graphlume impact` adds the tests that
reach the change. See [When not to use GraphLume](../../README.md#when-not-to-use-graphlume).

## Language servers

**Where a language server wins.** Zero setup inside one editor and one
repository, and general refactoring. GraphLume edits code only through
`rename` and Go `move`, at sites it can defend.

**Where GraphLume differs.** GraphLume puts HTTP routes, database tables,
events and tests in the same graph as the calls, and links repositories. Where
a compiler indexer runs (the Go type checker, or a SCIP indexer), GraphLume
marks the edge `exact`; everywhere else the edge is graded and says so.

## Vector search over code

**Where vector search wins.** Finding code by meaning when no name says so, for
example "where do we calculate sales tax?".

**Where GraphLume differs.** Vector search returns text that looks similar.
GraphLume returns relationships that exist. GraphLume's own full-text search
(`graphlume search`) only finds candidate entry points; the graph decides which
candidates are connected to the task. GraphLume is not a code-search engine by
design: see [Non-goals](../NON-GOALS.md#it-is-not-a-code-search-engine-competing-on-retrieval)
and [Why a code graph instead of embeddings](../WHY_NOT_VECTOR_RAG.md).

## Name-matching code graphs

**Where a name-matching graph wins.** Fast to build across many languages.
GraphLume's first index is 2 to 6 times slower than the fastest tool in the
published comparison, because GraphLume resolves references across files
before it answers. Figures, versions and hardware: [BENCHMARKS.md](../../BENCHMARKS.md).

**Where GraphLume differs.** When a name could mean several definitions,
GraphLume refuses to guess and says so. `exact` is reserved for edges a
compiler proved. Every answer is a lower bound and states what it could not
see: see [Non-goals](../NON-GOALS.md#it-does-not-treat-a-bounded-answer-as-a-complete-one).

## Whole-file context

**Where whole files win.** No setup, and fine for one small file.

**Where GraphLume differs.** GraphLume returns bounded, paged answers with
`file:line` evidence, and `graphlume context` builds a context pack within a
budget you set. GraphLume publishes no savings figure until a paired, billed
benchmark exists.

## Hosted code graphs

**Where a hosted graph wins.** A shared index with no local install.

**Where GraphLume differs.** GraphLume runs on your machine and makes no
network requests while indexing or answering. A team can still share one
index: see the [team server guide](../guides/team-server.md).
