---
description: GraphLume indexes Java and Kotlin; scip-java proves edges exact after you allow the build, each with file:line evidence.
---

# Java and Kotlin code graph for AI coding agents

GraphLume is a local code knowledge graph and MCP server for AI coding agents.
Java and Kotlin (Gradle builds only) reach `exact` through `scip-java`, which
runs the repository's own Maven, Gradle or Bazel build. The `scip-java` release
GraphLume pins has no sbt support and does not index Scala, so an sbt build is
not run and Scala relationships stay graded.

## Index a Java repository

```bash
cd your-project && graphlume init --all
```

Because `scip-java` runs your build, `graphlume init` asks once per
repository: yes, no, or build it in CI only. A container build
(`accuracy.indexers.containers: [java]`) keeps the build off your machine.
`--allow-repo-build` allows it for one run.

## What reaches `exact`

- An edge `scip-java` proved is `exact`; anything else is graded `high`,
  `medium` or `low`, and an ambiguous name is refused rather than guessed.
- How Java was measured, and what that measurement does and does not say:
  [the FAQ](../FAQ.md) and [accuracy](../accuracy.md).

## Read more

- [Confidence levels](../confidence.md)
- [Indexers in the CLI reference](../CLI.md)
