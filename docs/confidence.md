# What exact, high, medium and low mean

Every relationship GraphLume returns carries one of four confidence levels,
which say how the link was established and how far an agent should trust it.

Updated: 2026-12-12, for v1.1.0.

## The four levels

| Level | Where it comes from | What an agent should do |
|---|---|---|
| `exact` | A compiler proved the edge: the Go type checker built into GraphLume, or a language's SCIP indexer (`graphlume indexers install`) | Act on it |
| `high` | A strong resolver rule: a stated type, an import, a receiver whose class is known | Act on it |
| `medium` | Scope and package boundaries | Verify it before acting |
| `low` | A name exists that might match | Treat it as a lead, not an answer |

Agents are told to act on `exact` and `high`, verify `medium` and ignore
`low`. `--min-confidence` on `callers`, `callees`, `references` and `impact`
sets the floor for a single question.

## Only a compiler can say exact

`exact` is reserved for facts a compiler established, and nothing else may
claim it. The rule is enforced in three independent places:

1. In Go, when an edge is built (`model.Edge.Validate`).
2. In the database schema: `CHECK (confidence <> 'exact' OR source = 'compiler')`
   in [migration 0001](../internal/store/migrations/0001_schema.sql).
3. Before a run is published (`registry.validateRun` in
   [registry.go](../internal/registry/registry.go)).

`graphlume doctor --verify-index` checks the whole graph for violations
afterwards. The reasoning is in [NON-GOALS.md](NON-GOALS.md#it-does-not-use-a-model-as-a-resolver):
a guess stamped `exact` is the lie the levels exist to prevent, so heuristic
resolution tops out at `high`.

## Which languages can reach exact

`exact` needs a compiler indexer for the language. Go is always checked by
the built-in type checker. TypeScript, JavaScript, Python, Java, Scala, Kotlin
(Gradle builds only), C, C++, C#, Rust and Ruby reach it through their SCIP
indexers; for Java, C# and C/C++ the indexer runs your build, which GraphLume
asks about first. PHP, Swift and Dart have no compiler indexer and stay
heuristic. The [README](../README.md#languages) lists the indexer for each
language, and `graphlume indexers list` shows what this machine has.

## What the levels do not promise

- **A compiler index is not ground truth.** `exact` is as good as the indexer
  that produced it.
- **An answer is a lower bound.** Reflection, dependency injection and dynamic
  dispatch are not seen. Answers name what they could not see, and an empty
  answer means "nothing found", never "nothing breaks".
- **Ambiguous names are refused.** When a name could mean too many things,
  GraphLume says so instead of picking one.

## How the levels were measured

`high` edges were checked by hand on 14 projects the work was not tuned on:
405 of 420 were correct (judge: human, n=420, 13 Nov 2026). The method,
the other levels and the raw results are in [BENCHMARKS.md](../BENCHMARKS.md#accuracy)
and [accuracy.md](accuracy.md). Measured, per-language levels are opt-in in
1.1.0 (`accuracy.calibrated_tiers: true`); see [accuracy.md](accuracy.md).
