# Glossary

The terms GraphLume's documentation uses, each in a sentence or two. Last updated: 13 December 2026.

## Blast radius

The code a change can reach: the direct and indirect
dependents of the changed symbols, and the tests that reach them.
`graphlume impact` and `graphlume pr-impact` report it, with a risk score and
what the analysis could not see.

## Call graph

Which functions call which. GraphLume records each call as an
edge from the caller to the callee, with the `file:line` of the call site.

## Code graph

The graph GraphLume builds when it indexes a repository: definitions, calls,
references, routes, database tables and events as nodes and edges, each edge
with a confidence level. The codebase index in `.graphlume/` stores it, and the
MCP server answers from it.

## Compiler-proven edge

An edge a compiler established, through the Go type
checker or a SCIP indexer. GraphLume marks it `exact`, and no other source may
use that level. See [confidence levels](confidence.md).

## Confidence-graded edge

An edge labelled with how it was established:
`exact`, `high`, `medium` or `low`. See [confidence levels](confidence.md).

## Edge

One recorded relationship between two things in the index: a call, a
reference, an import, a route served by a handler, a table written by a
function.

## Index

The local database GraphLume builds in `.graphlume/` inside the
project: definitions, references, routes, tables, events, configuration and
tests.

## Lower bound

An answer is a lower bound. Static analysis cannot see reflection,
dependency injection or dynamic dispatch, so an answer says what it could not
see, and an empty answer means "nothing found", never "nothing breaks".

## MCP (Model Context Protocol)

The protocol coding agents use to call tools.
GraphLume serves its answers as MCP tools, over stdio or Streamable HTTP.

## Profile

Which MCP tools GraphLume exposes to an agent: `minimal` (the
default), `standard`, `full` or `compact`. See the
[MCP tools reference](reference/mcp-tools.md).

## SCIP

A file format for compiler-produced code indexes. GraphLume imports
SCIP indexes from indexers such as `scip-typescript`, `scip-python` and
`scip-java` to mark edges `exact`.

## Tier (language)

How deeply a language is analysed: typed, resolved,
parsed or text only. `graphlume languages` lists every language by tier.
