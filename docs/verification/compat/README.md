# Compatibility record

GraphLume run cold, the way a new user would, on 15 public repositories pinned to a tag or commit. Each run is `graphlume init --index --indexers` in a fresh shallow clone, with a throwaway home directory and a PATH that holds the language toolchains but none of the compiler indexers, so every indexer is downloaded by GraphLume itself. No agent registration, no hand fixes.

Reproduce with `scripts/compat/run.sh` then `python3 -I scripts/compat/report.py <raw dir>`. The corpus, with the reason each repository is in it, is `scripts/compat/corpus.tsv`; the machine-readable record is `results.json` beside this file.

Recorded 2026-11-22, GraphLume graphlume version dev.

**Exact** is the share of the graph's relationships a compiler proved (`graphlume status`). **Files** is the number of files git tracks at the pin. Time is wall clock for the one command, including the first-time download of the indexers it needed; the first repository to need an indexer pays for it. Peak RSS is the largest resident set of any process in the run.

| Repository | Stack | Files | Indexed | Compilers | Exact | Time | Peak RSS |
|---|---|---:|---|---|---:|---:|---:|
| django | Python, Django app | 245 | yes | scip-python: 1 ran<br>scip-typescript: 1 ran | 86.2% | 41s | 339 MB |
| fastapi-fullstack | FastAPI + TypeScript frontend monorepo, uv | 254 | yes | scip-python: 1 ran<br>scip-typescript: 3 ran | 93.0% | 13s | 308 MB |
| poetry | Python, Poetry project | 1023 | yes | scip-python: 1 ran | 97.8% | 30s | 924 MB |
| python-bare | Python, no virtualenv or pip setup | 129 | yes | scip-python: 1 ran | 94.8% | 14s | 351 MB |
| nextjs | Next.js app | 78 | yes | scip-typescript: 1 ran | 96.9% | 2s | 212 MB |
| nuxt | Nuxt app | 124 | yes | scip-typescript: 2 ran | 70.1% | 4s | 227 MB |
| sveltekit | SvelteKit app | 62 | yes | scip-typescript: 1 ran | 26.1% | 2s | 192 MB |
| pnpm-monorepo | pnpm workspaces monorepo | 141 | yes | scip-typescript: 10 ran, 2 ran, nothing to import | 70.9% | 12s | 328 MB |
| ts-large | Large TypeScript frontend (over 10k files) | 9001 | yes | scip-typescript: 99 ran, 45 ran, nothing to import | 64.9% | 269s | 1996 MB |
| go-multimodule | Go, many modules | 1629 | yes | go/types: 1 ran<br>scip-python: 1 not run (no python source files under the repository root in the index, so there is nothing for scip-python to read (the marker file alone, such a...) | 98.4% | 83s | 969 MB |
| java-maven | Java, Maven | 132 | yes | scip-java: 1 not run (indexing Java runs the repository's own Maven or Gradle build, which executes arbitrary code from the repository; re-run with the explici...) | 0.0% | 3s | 336 MB |
| gradle-kotlin | Kotlin, Gradle (Gradle not installed) | 103 | yes | scip-java: 1 not run (gradle is not installed: install it and run resolve again, or set accuracy.indexers.runner to docker, which builds in a container and nee...) | 0.0% | 1s | 279 MB |
| rust | Rust | 231 | yes | rust-analyzer: 1 not run (this is a Cargo workspace, and GraphLume indexes a single Cargo package only: its crates are not mapped to their paths here, so its membe...) | 0.0% | 4s | 266 MB |
| csharp | C# | 260 | yes | scip-dotnet: 13 not run (scip-dotnet is not installed; it is user-installed, and GraphLume does not install it (no pinned release of it): dotnet tool install --gl...)<br>scip-typescript: 2 ran | 42.2% | 4s | 299 MB |
| rails | Ruby, Rails | 1936 | yes | none detected | 0.0% | 9s | 353 MB |

## Results that are not clean

- sveltekit: only 26.1% of relationships are compiler-proven (6 of 23).
- pnpm-monorepo: scip-typescript ran, nothing to import for 2 project(s): scip import: nothing to import: its 14 definition(s) are all in the 1 file(s) of this repository it covers, and none of them is a symbol GraphLume indexes (and 1 other reason(s))
- ts-large: scip-typescript ran, nothing to import for 45 project(s): scip import: nothing to import: its 14 definition(s) are all in the 3 file(s) of this repository it covers, and none of them is a symbol GraphLume indexes (and 5 other reason(s))
- go-multimodule: scip-python not run for 1 project(s): no python source files under the repository root in the index, so there is nothing for scip-python to read (the marker file alone, such as requirements.txt, does not make a project)
- java-maven: scip-java not run for 1 project(s): indexing Java runs the repository's own Maven or Gradle build, which executes arbitrary code from the repository; re-run with the explicit build opt-in, or set accuracy.indexers.runner to docker to run it in a container
- java-maven: only 0.0% of relationships are compiler-proven (0 of 638).
- gradle-kotlin: scip-java not run for 1 project(s): gradle is not installed: install it and run resolve again, or set accuracy.indexers.runner to docker, which builds in a container and needs none of them on this machine
- gradle-kotlin: only 0.0% of relationships are compiler-proven (0 of 121).
- rust: rust-analyzer not run for 1 project(s): this is a Cargo workspace, and GraphLume indexes a single Cargo package only: its crates are not mapped to their paths here, so its member crates are not indexed either. To index it anyway, run `rust-analyzer scip . --output index.scip` yourself in the repository root and import it with `graphlume s
- rust: only 0.0% of relationships are compiler-proven (0 of 6535).
- csharp: scip-dotnet not run for 13 project(s): scip-dotnet is not installed; it is user-installed, and GraphLume does not install it (no pinned release of it): dotnet tool install --global scip-dotnet
- csharp: only 42.2% of relationships are compiler-proven (184 of 436).
- rails: only 0.0% of relationships are compiler-proven (0 of 10825).

## Reading the table

- **Compilers** counts projects, not files. `ran` is a compiler run whose index was imported (or reused from an earlier run). `ran, nothing to import` is a compiler that ran on a project whose files define only locals, constants or re-exports, so there was nothing to join to the graph; it is not a failure and it adds no proof. `not run` carries the reason GraphLume printed.
- The repositories were never built or installed (no `npm install`, `pip install`, `go mod download`), which is the state a new user's checkout is in. Compilers that resolve imports through installed dependencies therefore prove less than they would after an install. The clearest case is `pnpm-monorepo`: each package's `tsconfig` extends a workspace package that is not installed, so each package is indexed through GraphLume's stand-in `tsconfig`, which finds the package's own code but cannot follow imports of its siblings.
- `go-multimodule`: Go is proved by the type checker built into GraphLume. Because the module cache was empty, 19 packages were checked with stubbed imports (23 imports not found), which the run reports.
- Java is held back by design: indexing it runs the repository's own build, so it needs `--allow-repo-build` or the Docker runner. `java-maven` and `gradle-kotlin` therefore have no compiler proof here, and `gradle-kotlin` also lacks Gradle on this machine. Rust workspaces are refused for the same reason plus a single-package limit; there is no compiler indexer for C# that GraphLume installs (`scip-dotnet` is installed by the user), and none for Ruby, so `csharp` (its two TypeScript front ends excepted) and `rails` rest on the tree-sitter pass alone.
- `sveltekit` reaches 26.1% because most of its code is in `.svelte` files, which the TypeScript compiler indexer does not read.
- One machine (macOS, x86_64, GOMAXPROCS=2, `nice -n 19`), one run per repository; times include network and first-time indexer downloads, so treat them as order of magnitude.
