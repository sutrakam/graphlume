# Release checklist: the user journey

Unit and race tests prove the code. They do not prove what a person sees when
they install GraphLume and run it. Every case below is a journey a user takes;
each has the behaviour a release must show and the test that holds it there.

- **Unit**: a Go test in the package, run by CI on every run.
- **Journey**: a scenario in [`scripts/first-run.py`](../../scripts/first-run.py),
  run against the release binary with `HOME` pointed at a throwaway directory.

A release is tagged only when CI is green **and** `python3 scripts/first-run.py` passes
on the build being released.

## A. Where it is run

| ID | Case | Expected | Test |
|---|---|---|---|
| A1 | `init --all` in the home directory | Refused before anything is read or written, with what to do instead | Unit, Journey |
| A2 | A filesystem root, or the folder that holds home directories | Refused the same way | Unit, Journey |
| A3 | A subfolder of a git repository | Indexes that folder, and says which repository it is part of and how to index all of it | Journey |
| A4 | A folder that is not a git repository | Works; says which answers need git history (owners, hotspots, bus factor, impact over commits) | Journey |
| A5 | An empty folder | Works; says no source files were found | Journey |
| A6 | A monorepo of services in several languages | One question per language or tool for the whole folder; each phase shows progress | Journey |
| A7 | A folder the user cannot write to | A clear error naming the path; nothing half-written | Journey |
| A8 | A path with spaces or non-ASCII characters | Works | Journey |

## B. Running it again

| ID | Case | Expected | Test |
|---|---|---|---|
| B1 | `init --all` on a project that already has an index | Reuses the index, updates it incrementally, refreshes registrations; exit 0 | Journey |
| B2 | `init` on a project that already has an index | Says it is already set up and what to run next; exit 0 | Unit, Journey |
| B3 | A run stopped with Ctrl-C while indexing | The next run recovers; the previous index stays readable | Unit (atomic swap), Journey |
| B4 | A run after `clean` | Behaves like a first run | Journey |

## C. Questions

| ID | Case | Expected | Test |
|---|---|---|---|
| C1 | The same tool is needed by several projects in the folder | Asked once; the answer applies to every project | Unit, Journey |
| C2 | A second run after the user answered | Not asked again; declined offers stay declined, accepted ones are already present | Unit, Journey |
| C6 | Answering yes to every offer (the default) | The indexers install and run, with a progress line at least every 15 seconds | Journey |
| C3 | No terminal and no `--yes` | Never waits for input; takes the safe default and says so | Journey |
| C4 | `--yes` | Installs only the small pinned, checksum-verified indexers; never a toolchain or a build | Unit |
| C5 | Ctrl-C at a question | Exits cleanly, nothing half-installed | Journey |

## D. Output

| ID | Case | Expected | Test |
|---|---|---|---|
| D1 | Every phase | Announced when it starts; no silence longer than 20 seconds | Journey |
| D2 | Work repeated over many items | One progress line naming the current item, never the same line again and again | Unit, Journey |
| D3 | The end of a run | One summary: what was done, how to see every file written outside the project (`graphlume install --list`), what stays graded, the next command | Journey |
| D4 | `--quiet`, `--json`, `NO_COLOR`, no terminal | Respected; no escape codes in a log | Journey |
| D5 | The same information | Shown once per run, not in two places | Journey |
| D6 | Internal logs | Never mixed into normal output; `--verbose` shows them | Journey |
| D7 | Files GraphLume writes itself (`AGENTS.md`, `.mcp.json`) | Never reported back to the user as their uncommitted changes | Journey |
| D8 | Progress and failures | Each progress mark and each failure is reported once | Journey |
| D9 | Compiler indexers running in parallel for minutes | A live line names what is still running and for how long; each finished run is counted "k of N done" in the order runs finish; importing their results is shown too | Unit (`TestCompilerProgress*`) |
| D10 | The index summary | One symbol count; durations a person reads (`4m8s`, not `247537ms`) | Unit |
| D11 | Files over the size limit that are data (SQL, CSV exports) | Advice to exclude their folder, not to raise the limit; an oversized spreadsheet or archive is reported as binary | Unit |

## E. Downloads and network

| ID | Case | Expected | Test |
|---|---|---|---|
| E1 | Any download | Announced first: what it is, where from, how large; asked unless `--yes` covers it | Unit, Journey |
| E2 | A Go module that asks for a newer Go | No Go release is downloaded unannounced: the offer for those modules names the Go and its size, and only a yes runs it with that Go; `GOTOOLCHAIN=local` turns the offer into advice | Unit, Journey |
| E5 | Java with a JDK and Maven/Gradle / only Docker / neither | Offered scip-java on the host JDK, asked once per repository; else a container for Java alone; else told exactly what is missing. Never a download of what is installed | Unit |
| E6 | A JDK, Maven or Gradle installed but not on PATH | Found (JAVA_HOME, SDKMAN, Homebrew, IDE JDKs) and used; never offered for download | Unit |
| E7 | Android Gradle projects | Recognised before any tool check; nothing is offered or suggested for them | Unit |
| E4 | Go read by the built-in type checker | No Go download is announced, because none happens | Journey |
| E3 | No network | Indexing completes without the compiler indexers, and says which ones were skipped | Journey |

## F. Files and privacy

| ID | Case | Expected | Test |
|---|---|---|---|
| F1 | Files outside the project | Never read; symbolic links are not followed out of it | Unit |
| F2 | Writes outside the project | Only agent configs and GraphLume's own settings, each listed in the summary | Journey |
| F3 | macOS privacy prompts (Music, Photos, Documents) | Never triggered by a run in a project | Journey (A1, A2) |

## G. Agent registration

| ID | Case | Expected | Test |
|---|---|---|---|
| G1 | Two projects set up one after the other | Each agent session uses the index of the project it is working in; setting up the second does not redirect the first | Unit, Journey |
| G2 | Running setup twice | No duplicate entries; other servers in the same config untouched | Unit |
| G3 | `clean --agents` | Removes GraphLume's entries only | Journey |

## H. Claude Code hook

| ID | Case | Expected | Test |
|---|---|---|---|
| H1 | `init --all --yes --claude`, run twice, in a project with a hook of the user's own | One GraphLume PreToolUse entry; the user's hook kept | Journey |
| H2 | Grep for an indexed identifier; whole-file Read of a long file, then again; a ranged Read | The Grep and the first Read are answered from the index (outline); the repeat and the ranged Read go through | Unit, Journey |
| H3 | `git status`, an excluded `rm`, an unlisted command | `git status` is wrapped; the other two go through untouched | Unit, Journey |
| H4 | Garbage or empty input, an unknown tool, a path outside the project, no index, a deleted index | Passes through: exit 0, no output, well inside Claude Code's 5 s hook timeout | Unit, Journey |

## R. Index health and repair

| ID | Case | Expected | Test |
|---|---|---|---|
| R1 | Files changed since the last index | `init --all`, `status` and the agent all say so; the next index is incremental | Journey |
| R2 | Nothing keeps the index current (no hooks, no watch) | `status` and `doctor` say how the index is kept current and what to run | Journey |
| R3 | A corrupted index file | `doctor` names it; one command rebuilds it, keeping the damaged file as a backup | Unit, Journey |
| R4 | An index from an older schema | Upgraded in place, or a clear instruction | Unit |
| R5 | An index left locked by a killed run | The next run recovers without manual steps | Unit, Journey |
| R6 | A dogfood repository with uncommitted edits, indexed incrementally | `graphlume doctor --drift` reports no missing or stale edges against a clean build of the working tree; run it on each dogfood repository before tagging | Unit, owner-run |

## S. Semantic search (opt-in)

These journeys download the model from a local server through `GRAPHLUME_MODEL_MIRROR`, so they need no internet, but they do need the pinned asset: set `SEMANTIC_ASSETS` to a directory holding `blink-code-16m-int8.glsm` (rebuilt with `go run ./scripts/release/semanticmodel`). Without it they are skipped.

| ID | Case | Expected | Test |
|---|---|---|---|
| S1 | `init --all` with no terminal and no `--yes` | No request is made; one line says how to enable it; `semantic status` says off | Unit, Journey |
| S2 | `semantic enable` on an index that already exists | One download, the index run unchanged, every eligible symbol embedded, a by-meaning search answers and is tagged `semantic_seed` | Unit, Journey |
| S3 | `semantic enable` again, then `semantic disable --purge-model` | No second download; vectors, consent and the cached model are gone | Unit, Journey |
| S4 | `init --all --yes` with no terminal | Downloads, verifies and embeds, once | Unit, Journey |
| S5 | `init --all` at a terminal | The question names the model, its size, its source and its SHA-256; yes enables | Unit, Journey |
| S6 | A download that fails its checksum | `init --semantic` exits non-zero, `init --all --yes` carries on; no consent and no file are kept | Unit, Journey |
| S7 | `GRAPHLUME_OFFLINE=1`, then `--model-dir` | The download fails naming the variable; the pre-seeded file installs with no request | Unit, Journey |

## P. Platforms

| ID | Case | Expected | Test |
|---|---|---|---|
| P1 | macOS on Apple silicon | The installer fetches the arm64 binary | Journey |
| P2 | Linux x86-64 and ARM64 | CI and the release container | CI |
| P4 | The container image | `init --index`, `status` and `serve` work as the installation guide runs them | Journey (`GRAPHLUME_IMAGE=<image>`) |
| P3 | Windows | Paths, the PowerShell installer, no shell-only steps | CI (Windows job) |

## What the release builds

- One edition. `build-release.yml` runs `scripts/release/build-model.sh`, which rebuilds the semantic model from the pinned upstream weights and fails unless it matches the pin, then builds every binary with `-tags embedmodel`. The container images do the same (`GO_TAGS=embedmodel`). No model release (`models-v1`) is published or needed.
- No copyleft grammar. Every binary and both container images are built with the tags `scripts/grammar-tags.sh` prints, which compile in the grammars `internal/grammarset/grammars.tsv` lists and none of caddy, disassembly, jq (GPL-3.0) or nim (MPL-2.0). `build-release.yml` tests the grammar set under those tags before it builds, and after the last build runs `scripts/release/checkgrammars` on every binary; a binary holding one of the four fails the release.
- `graphlume_<tag>_<os>_<arch>.tar.xz` for macOS and Linux (and the `_cgo` Linux variants), `graphlume_<tag>_windows_<arch>.zip`, `graphlume-mac.zip` and `graphlume.exe`.
- `graphlume-toolchains_<tag>_<platform>.tar.gz`, the offline toolchain pack for each platform. `install.sh --full` installs it after the binary; there is no full-edition archive, formula or manifest.
- `SHA256SUMS` over all of them, signed with cosign, and a build-provenance attestation for each.

## What the release publishes to package managers

| Channel | Release job | Needed once |
|---|---|---|
| Homebrew (`sutrakam/homebrew-tap`) | `homebrew` opens a pull request; merge it | Secret `HOMEBREW_TAP_TOKEN`: a fine-grained token on the tap, Contents and Pull requests read and write |
| Scoop (`sutrakam/scoop-bucket`) | `scoop` opens a pull request; merge it | The public bucket repository, and secret `SCOOP_BUCKET_TOKEN` with the same permissions on it |
| npm (`@sutrakam/graphlume` and five `@sutrakam/graphlume-<os>-<cpu>` packages) | `npm` builds the packages with `scripts/release/build-npm.sh`, installs them offline with `scripts/release/smoke-npm.sh`, then publishes each version not already on the registry, with provenance | The `@sutrakam` organization on npm, and secret `NPM_TOKEN`: a granular access token with read and write on its packages |
| MCP Registry | `mcp-registry` publishes `io.github.sutrakam/graphlume` | Nothing: it authenticates with the workflow's OIDC token. A published version cannot be changed or deleted |
| winget | the `winget` job runs Komac and opens the pull request on `microsoft/winget-pkgs` | The first version by hand (see Winget in `docs/operations/distribution.md`), then secret `WINGET_TOKEN`: a classic personal access token with `public_repo`. Until both exist the job only prints a notice |

A job whose secret is not set renders its file, says so in a notice and succeeds.

Before tagging, the npm packages can be checked on a laptop against a local build of the release archives: `scripts/release/build-npm.sh v1.2.3 dist npm && scripts/release/smoke-npm.sh v1.2.3 npm` packs every tarball and runs the installed `graphlume` from them, offline.

## After a release is published

- Run `RELEASE_DATE=<the date in CHANGELOG's release heading> scripts/release/update-manifests.sh <tag>` so the package manifests carry the new checksums, and CITATION.cff and the VS Code manifest the new version and date. `TestPublicFactsCitationMatchesTheChangelog` holds CITATION.cff to the CHANGELOG.
- In `docs/getting-started/installation.md`, change the archive names (`.tar.xz` from v1.1.0) and the `--version` examples to the new tag. `TestInstallationPageMatchesTheToolchainAndRelease` holds that page to the version the manifests point at, so the two move together.
