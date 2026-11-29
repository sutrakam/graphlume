# Compatibility record

GraphLume run cold, the way a new user would, on 15 public repositories pinned to a tag or commit. Each run is `graphlume init --index --indexers --yes --allow-repo-build` in a fresh shallow clone, with a throwaway home directory and a PATH that holds the language toolchains but none of the compiler indexers, so every indexer is downloaded by GraphLume itself. No agent registration, no hand fixes.

Reproduce with `scripts/compat/run.sh` then `python3 -I scripts/compat/report.py <raw dir>`. The corpus, with the reason each repository is in it, is `scripts/compat/corpus.tsv`; the machine-readable record is `results.json` beside this file.

Recorded 2026-11-29, GraphLume 1.1.0.

**Exact** is the share of the graph's relationships a compiler proved (`graphlume status`). **Files** is the number of files git tracks at the pin. Time is wall clock for the one command, including the first-time download of the indexers it needed; the first repository to need an indexer pays for it. Peak RSS is the largest resident set of any process in the run.

| Repository | Stack | Files | Indexed | Compilers | Exact | Time | Peak RSS |
|---|---|---:|---|---|---:|---:|---:|
| django | Python, Django app | 245 | yes | scip-python: 1 ran | 85.2% | 33s | 288 MB |
| fastapi-fullstack | FastAPI + TypeScript frontend monorepo, uv | 254 | yes | scip-python: 1 ran | 92.8% | 17s | 268 MB |
| poetry | Python, Poetry project | 1023 | yes | scip-python: 1 ran | 97.8% | 32s | 922 MB |
| python-bare | Python, no virtualenv or pip setup | 129 | yes | scip-python: 1 ran | 94.8% | 15s | 362 MB |
| nextjs | Next.js app | 78 | yes | scip-typescript: 1 ran | 96.9% | 2s | 215 MB |
| nuxt | Nuxt app | 124 | yes | none detected | 70.1% | 3s | 222 MB |
| sveltekit | SvelteKit app | 62 | yes | scip-typescript: 1 ran | 8.0% | 2s | 191 MB |
| pnpm-monorepo | pnpm workspaces monorepo | 141 | yes | scip-typescript: 2 ran, nothing to import | 93.5% | 6s | 310 MB |
| ts-large | Large TypeScript frontend (over 10k files) | 9001 | yes | scip-typescript: 45 ran, nothing to import | 88.0% | 207s | 1911 MB |
| go-multimodule | Go, many modules | 1629 | yes | go/types: 1 ran<br>scip-python: 1 not run (no python source files under the repository root in the index, so there is nothing for scip-python to read (the marker file alone, such a...) | 98.4% | 147s | 1046 MB |
| java-maven | Java, Maven | 132 | yes | scip-java: 1 ran | 34.0% | 19s | 347 MB |
| gradle-kotlin | Kotlin, Gradle (Gradle not installed) | 103 | yes | scip-java: 1 not run (scip-java exited 1 for java at repository root FAILURE: Build failed with an exception. * What went wrong: > BUG! exception in phase 'sem...) | 0.0% | 6s | 309 MB |
| rust | Rust | 231 | yes | rust-analyzer: 2 not run (rust-analyzer is not installed; it is user-installed, and GraphLume does not install it (no pinned release of it): rustup component add r...) | 0.0% | 4s | 248 MB |
| csharp | C# | 260 | yes | scip-dotnet: 13 not run (dotnet is not installed: scip-dotnet needs the .NET SDK first (https://dotnet.microsoft.com/download, or on macOS `brew install --cask do...) | 42.2% | 4s | 289 MB |
| rails | Ruby, Rails | 1936 | yes | scip-ruby: 1 not run (scip-ruby@0.5.1 (standalone release) is not installed and has no pinned digest recorded, so it cannot be verified) | 0.0% | 11s | 340 MB |

## Results that are not clean

- sveltekit: only 8.0% of relationships are compiler-proven (2 of 25).
- pnpm-monorepo: scip-typescript ran, nothing to import for 2 project(s): scip import: nothing to import: its 14 definition(s) are all in the 1 file(s) of this repository it covers, and none of them is a symbol GraphLume indexes (and 1 other reason(s))
- ts-large: scip-typescript ran, nothing to import for 45 project(s): scip import: nothing to import: its 14 definition(s) are all in the 3 file(s) of this repository it covers, and none of them is a symbol GraphLume indexes (and 5 other reason(s))
- go-multimodule: scip-python not run for 1 project(s): no python source files under the repository root in the index, so there is nothing for scip-python to read (the marker file alone, such as requirements.txt, does not make a project)
- java-maven: only 34.0% of relationships are compiler-proven (250 of 736).
- gradle-kotlin: scip-java not run for 1 project(s): scip-java exited 1 for java at repository root FAILURE: Build failed with an exception. * What went wrong: > BUG! exception in phase 'semantic analysis' in source unit '_BuildScript_' Unsupported class file major version 69 BUILD FAILED in 2s
- gradle-kotlin: only 0.0% of relationships are compiler-proven (0 of 121).
- rust: rust-analyzer not run for 2 project(s): rust-analyzer is not installed; it is user-installed, and GraphLume does not install it (no pinned release of it): rustup component add rust-analyzer
- rust: only 0.0% of relationships are compiler-proven (0 of 6535).
- csharp: scip-dotnet not run for 13 project(s): dotnet is not installed: scip-dotnet needs the .NET SDK first (https://dotnet.microsoft.com/download, or on macOS `brew install --cask dotnet-sdk`), then `dotnet tool install --global scip-dotnet`
- csharp: only 42.2% of relationships are compiler-proven (184 of 436).
- rails: scip-ruby not run for 1 project(s): scip-ruby@0.5.1 (standalone release) is not installed and has no pinned digest recorded, so it cannot be verified
- rails: only 0.0% of relationships are compiler-proven (0 of 10825).

## Reading the table

- **Compilers** counts projects, not files. `ran` is a compiler run whose index was imported (or reused from an earlier run). `ran, nothing to import` is a compiler that ran on a project whose files define only locals, constants or re-exports, so there was nothing to join to the graph; it is not a failure and it adds no proof. `not run` carries the reason GraphLume printed.
- This run says yes to every offer (`--yes --allow-repo-build`): GraphLume installs each pinned indexer itself and is allowed to run each repository's own build, which Java indexing needs. Without those flags and with no terminal, init installs nothing, and every compiler column reads `not run`.
- The repositories were never built or installed beforehand (no `npm install`, `pip install`, `go mod download`), which is the state a new user's checkout is in. Compilers that resolve imports through installed dependencies therefore prove less than they would after an install. `pnpm-monorepo` and `ts-large` show this as `nothing to import` for packages whose `tsconfig` extends a workspace package that is not installed.
- `java-maven` is proved by scip-java through the repository's Maven build. On macOS that build failed until GraphLume worked around scip-java's javac stand-in, a bash script that breaks on the bash 3.2 macOS ships; see `internal/indexer/bashshim.go`. Its 34% is of all relationships: the Java tests are skipped by the build, and the templates, SQL and properties have no compiler.
- `gradle-kotlin` is not proved: the project's Gradle wrapper is older than the JDK on this machine (JDK 25, "Unsupported class file major version 69"). GraphLume names the fix (a JDK that Gradle supports); it does not choose one for the build itself.
- `rust` needs `rust-analyzer`, which GraphLume does not install (`rustup component add rust-analyzer`); `csharp` needs the .NET SDK, which this machine does not have (its two TypeScript front ends are proved); `rails` has no scip-ruby release with a pinned digest, so GraphLume does not install one.
- `sveltekit` reaches 8% because most of its code is in `.svelte` files, which the TypeScript compiler indexer does not read.
- One machine (macOS 26, Apple M4 Pro, arm64; JDK 25, Maven 3.9, Node 22, Go 1.26; GOMAXPROCS=2, `nice -n 19`), one run per repository; times include network and first-time indexer downloads, so treat them as order of magnitude.
