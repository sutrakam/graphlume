# Submissions checklist

Every external listing for GraphLume v1.1.0, in the marketplace plan's phase
order: what is ready in the repository, the account it needs, and the text to
paste. Every paste text is a string from [messaging.md](messaging.md), named
by its key; copy it from there, never retype it. Nothing on this page has been
submitted: every row is the owner's to do.

Updated: 2026-12-12.

Phases: **R** release readiness, **W1** week-1 self-serve, **C** curated
(slow queues), **L** launch wave, **T** traction-gated, **A** automatic once
the MCP Registry entry exists, **S** skip.

Status values: **ready** (the repository side is done), **BLOCKED: public
v1.1.0** (installs or points at a v1.1.0 artifact, so it waits for the
release), **BLOCKED: business model** (owner decision 10), **later** (a gate
outside our control), **skip**.

## Before anything: the strings

| Key | Use it for |
|---|---|
| `one-line` | MCP Registry, aqua, any 100-character field |
| `short` | npm, PyPI, `.mcpb`, Scoop, winget short description, AUR, Docker catalog, most directory "summary" fields |
| `long` | GitHub description, winget description, directory "description" fields |
| `tagline` | Social bios, Product Hunt tagline, social preview |
| `category` | Homebrew, Nix, any field that refuses a full stop |
| `action` | GitHub Actions Marketplace |
| `claude-plugin` | Claude Code marketplace and Claude directory |
| Keywords | GitHub topics, any "tags" field (pick from the start of the list when a form takes fewer) |

## GitHub repository settings

Applied by the owner in the repository's About panel and settings.

| Field | Value |
|---|---|
| Description | messaging.md `long` (332 characters). GitHub's limit was given as 350 in the brand plan and is unverified; if GitHub truncates or refuses it, use `short` (172 characters) |
| Topics (20) | `code-intelligence`, `scip`, `mcp-server`, `mcp`, `model-context-protocol`, `claude-code`, `codex`, `cursor`, `coding-agents`, `ai-coding`, `knowledge-graph`, `code-graph`, `call-graph`, `impact-analysis`, `static-analysis`, `tree-sitter`, `context-engineering`, `local-first`, `developer-tools`, `gemini-cli-extension` |
| Topics removed | `code-search` (design non-goal), `ast`, `code-analysis`, `golang`, `gemini-cli`, `antigravity` (the 20th slot went to `gemini-cli-extension` for the Gemini extensions gallery, owner decision C4) |
| Homepage | Leave empty, or `https://github.com/sutrakam/graphlume#readme`: there is no docs site (owner decision 5). Not pkg.go.dev |
| Social preview | Needs a new 1280x640 PNG: `docs/brand/graphlume-card-*.svg` are 1200x480 and still say "a local code knowledge graph". Wordmark, the `tagline`, one `exact (compiler)` caller line, solid background |
| Discussions | Already linked from the README; pin "Which agent are you using?" and "Share your accuracy run" |

## Release steps that belong to the owner

1. **Run the release.** `release.yml` on tag `v1.1.0` (owner-only trigger). It
   fills the `fileSha256` values in `server.json`, stamps the manifests
   (`update-manifests.sh` now also stamps the Claude plugin's `plugin.json`),
   and drops the npm and PyPI entries from the registry listing if either
   package was not published.
2. **Move the `v1` tag** to the v1.1.0 commit, so `uses: sutrakam/graphlume@v1`
   runs 1.1.0.
3. **Request v1.1.0 on pkg.go.dev** (the module path is now
   `github.com/sutrakam/graphlume`, matching `origin/main`).
4. **Publishing credentials (owner decision 7). Check upstream first.** The
   workflow publishes with tokens today (`NPM_TOKEN`, `PYPI_TOKEN`,
   `VSCE_PAT`, `OVSX_PAT`), and that path is left in place. Before release:
   - VS Code Marketplace: the marketplace plan says global Azure DevOps PATs
     were retired on 1 Dec 2026. Read the current
     [publishing docs](https://code.visualstudio.com/api/working-with-extensions/publishing-extension);
     if PATs no longer work, switch the `vscode` job's publish step to
     `npx @vscode/vsce publish --oidc` with `id-token: write`, after setting up
     Trusted Publishing for publisher `graphlume`. Not changed here: it cannot
     be verified offline.
   - npm: trusted publishing needs npm CLI 11.5.1+, Node 22.14.0+,
     `id-token: write` and a trusted-publisher entry on npmjs.com that expires
     if unused for 2 days. Create it on release day, then drop `NPM_TOKEN`.
   - PyPI: add a trusted publisher for `release.yml` on pypi.org and replace
     the `twine` step with `pypa/gh-action-pypi-publish`. Until then
     `PYPI_TOKEN` works.
5. **VirusTotal** the Windows zips before the winget PR.
6. **Regenerate the README answer output** (`graphlume callers RegisterProject`
   and the blast radius) on the release commit, and re-run
   `graphlume accuracy` or say the figures were measured on an earlier build
   (the README already says so).
7. **Docker catalog tools.json**: after any tool change, regenerate with
   `graphlume tool list --profile minimal --json | jq '[.tools[] | {name, description, arguments: [(.input_schema.properties // {}) | to_entries[] | {name: .key, type: (.value.type // "string"), desc: (.value.description // "")}]}]' > packaging/docker-mcp/tools.json`
   (`TestPublicFactsDockerCatalogTools` fails when the names drift).

## Install commands to verify after release

Each needs a published v1.1.0 artifact or the network, so none could run
before release. What was checked locally is in the second column.

| README command | Checked before release | After release |
|---|---|---|
| `curl -fsSL .../install.sh \| sh` | `sh -n install.sh`, `install.sh --help` | Run on a clean macOS and Linux machine; `scripts/release/verify-published.sh` |
| `irm .../install.ps1 \| iex` | Not run (no PowerShell here) | Run on Windows x64 and ARM64 |
| `brew install sutrakam/tap/graphlume` | Formula rendered from local checksums, `ruby -c` | Install from the tap |
| `npm install -g @sutrakam/graphlume`, `npx -y @sutrakam/graphlume serve` | `build-npm.sh` + `smoke-npm.sh` on locally built archives | Install from the registry |
| `pipx install graphlume`, `uv tool install graphlume` | `build-pypi.py` + `pip install --no-index` of the local wheel | Install from PyPI |
| `go install github.com/sutrakam/graphlume/cmd/graphlume@latest` | `go install ./cmd/graphlume` from the checkout | Needs v1.1.0 on the proxy under the new module path |
| `nix run github:sutrakam/graphlume -- version` | Not run (no Nix here) | Needs v1.1.0 sources on `main` |
| `yay -S graphlume-bin` | PKGBUILD rendered from local checksums | Install from the AUR |
| `docker run ... ghcr.io/sutrakam/graphlume init --index` | Not run (the build pulls base images) | Pull from GHCR |
| `.deb` / `.rpm`, `.mcpb` | `.mcpb` built from local archives; `update-manifests.sh` filled `server.json` with their hashes in a scratch copy | Download from the release |
| `uses: sutrakam/graphlume@v1` | Not run | After the `v1` tag moves |
| `graphlume init --all` | Run in a scratch repository with a scratch `HOME` | Re-run on a clean machine |
| `/plugin marketplace add sutrakam/graphlume` | `claude plugin validate --strict` not run here | Owner runs the validator, then installs |

## Listings

| # | Listing | Phase | Ready in the repo | Account and permission | Paste | Status |
|---:|---|---|---|---|---|---|
| 0 | GitHub release v1.1.0 + Go proxy | R | `release.yml`, `server.json` template, `action.yml` default `v1.1.0`, module path `github.com/sutrakam/graphlume` | GitHub org Owner (tag, release secrets) | Release notes from `CHANGELOG.md` [1.1.0] | BLOCKED: public v1.1.0 (it is the release) |
| 1 | Official MCP Registry | W1 | `server.json` (oci, npm, pypi, 5 mcpb); `mcp-registry` job uses OIDC with a pinned, verified `mcp-publisher`; README carries `mcp-name: io.github.sutrakam/graphlume` | sutrakam org Owner runs the release (no secret) | `one-line` | BLOCKED: public v1.1.0 |
| 2 | npm `@sutrakam/graphlume` | W1 | `packaging/npm/graphlume/package.json` (`mcpName` set), `build-npm.sh`, `npm` job | npm org `@sutrakam` with publish rights; `NPM_TOKEN` or a trusted publisher | `short`; keywords | BLOCKED: public v1.1.0 |
| 3 | Own Claude Code marketplace | W1 | `.claude-plugin/marketplace.json` → `packaging/claude-plugin` (launcher `scripts/graphlume-mcp`) | None; owner runs `claude plugin validate --strict` | `claude-plugin` | BLOCKED: public v1.1.0 (the plugin needs the 1.1.0 binary on PATH) |
| 4 | Claude directory (claude.ai/directory) | C | Plugin bundle at `packaging/claude-plugin`, server started from a file in the plugin (owner decision 8) | Paid Claude plan; GitHub connected to claude.ai | `claude-plugin`; `long` for the long field | BLOCKED: public v1.1.0. Submit early: the first organization to submit a folder owns the listing |
| 5 | PyPI `graphlume` | W1 | `build-pypi.py` (summary `short`, keywords), README `mcp-name:` token, `pypi` job | PyPI project `graphlume`; `PYPI_TOKEN` or a trusted publisher | `short` | BLOCKED: public v1.1.0 |
| 6 | GitHub MCP Registry / VS Code `@mcp` gallery | C | Needs row 1 live | GitHub account; post in github/github-mcp-server discussion #1257 and email partnerships@github.com the day row 1 lands | `long` | BLOCKED: public v1.1.0 |
| 7 | Glama | W1 | `glama.json` (maintainer `sutrakam`; Glama signs in with a GitHub user, so if it refuses an organization, add your personal account at claim time) | GitHub sign-in on glama.ai | `short` | BLOCKED: public v1.1.0 (claim after the release so the listing shows it); add the Glama badge to README after claiming |
| 8 | punkpeye/awesome-mcp-servers | C | Needs row 7 (Glama backlink is checked) | GitHub account, PR | One line: `[sutrakam/graphlume](https://github.com/sutrakam/graphlume)` + `one-line` | BLOCKED: public v1.1.0 |
| 9 | Docker MCP Catalog | C | `packaging/docker-mcp/server.yaml` (description `short`, `--user` and `/workspace` mount), `tools.json` | GitHub account, PR to docker/mcp-registry (`task wizard`, `task build`, `task catalog`) | `short` | BLOCKED: public v1.1.0 (points at the image) |
| 10 | Grok Build (formerly Cursor) Marketplace | C | `.cursor-plugin/plugin.json` + `.cursor-plugin/mcp.json`, rules in `packaging/cursor/rules/`, no binaries. Check the field names against the current plugin reference before submitting | Grok Build / Cursor account | `short` | BLOCKED: public v1.1.0 |
| 11 | winget | W1 | `packaging/winget/*.yaml` (template, rendered at release); `winget` job updates after the first version | GitHub account; `WINGET_TOKEN` (classic PAT, `public_repo`); first version by hand | ShortDescription `short`, Description `long` | BLOCKED: public v1.1.0 |
| 12 | VS Code Marketplace + Open VSX | W1 | `editors/vscode` (description `vscode`, keywords), `vscode` job attaches the `.vsix` always | Marketplace publisher `graphlume` (see release step 4); Eclipse account, Open VSX namespace, `OVSX_PAT` | `vscode` | BLOCKED: public v1.1.0 |
| 13 | Kilo Code marketplace | C | Nothing in repo; the entry is `mcps/graphlume/MCP.yaml` in Kilo-Org/kilo-marketplace | GitHub account, PR | `short`; command `graphlume serve` | BLOCKED: public v1.1.0 |
| 14 | Homebrew tap | W1 | `packaging/homebrew/graphlume.rb` (desc `category`), `homebrew` job | `sutrakam/homebrew-tap`; `HOMEBREW_TAP_TOKEN` | `category` | BLOCKED: public v1.1.0 |
| 15 | Gemini CLI extensions gallery | W1 | `gemini-extension.json` | Needs the `gemini-cli-extension` topic: it is the 20th topic (owner decision C4) | `short` | BLOCKED: public v1.1.0 |
| 16 | hesreallyhim/awesome-claude-code | C | Needs a fresh push after the release | Human-filed issue form (no PRs) | `claude-plugin` | BLOCKED: public v1.1.0 |
| 17 | GitHub Actions Marketplace | W1 | `action.yml` (description `action`, branding, default `v1.1.0`) | Org Owner with 2FA; accept the Marketplace Developer Agreement; tick "Publish this Action" on the release | `action` | BLOCKED: public v1.1.0 |
| 18 | Context7 | W1 | `context7.json` (folders, excludes, agent rules) | context7.com account; add via context7.com/add-library | `short` | BLOCKED: public v1.1.0 (index the released docs) |
| 19 | grok-build.directory | W1 | Repo with `.cursor-plugin/` and `.mcp`-style config | Sign in; paste the repo URL at /plugins/new | `short` | BLOCKED: public v1.1.0 |
| 20 | AUR `graphlume-bin` | W1 | `packaging/aur/PKGBUILD.in`, `render-aur.sh`, `aur-nix` job | AUR account; `AUR_SSH_KEY` | `short` (pkgdesc) | BLOCKED: public v1.1.0 |
| 21 | aqua registry → mise | W1 | `packaging/aqua/registry.yaml` (description `one-line`) | GitHub account, PR to aquaproj/aqua-registry; document `mise use -g aqua:sutrakam/graphlume` after merge | `one-line` | BLOCKED: public v1.1.0 |
| 22 | Own Scoop bucket | W1 | `packaging/scoop/graphlume.json` (template), `scoop` job | Create `sutrakam/scoop-bucket`; `SCOOP_BUCKET_TOKEN` | `short` | BLOCKED: public v1.1.0 |
| 23 | Nix flake | W1 | `flake.nix` (description `category`); release opens a sources PR | Merge the sources PR to `main` | `category` | BLOCKED: public v1.1.0 |
| 24 | deb/rpm on the release | W1 | `linux-packages` job, `nfpm.yaml` (description `short`) | `RPM_GPG_PRIVATE_KEY` (optional, signs the rpm) | `short` | BLOCKED: public v1.1.0 |
| 25 | Kiro registry | C | `llms-install.md`; repo URL | Kiro account; accepting the Registry Publisher Terms is the owner's decision | `long`; use case: "Callers, blast radius and tests with a confidence level before an agent edits code" | BLOCKED: public v1.1.0 |
| 26 | Goose directory | C | Docker command from row 9 (one-click install takes `docker`, not a bare binary) | GitHub account; issue first, PR to `servers.json` after "Ready" | `short` | BLOCKED: public v1.1.0 |
| 27 | Cline MCP Marketplace | C | `docs/brand/graphlume-icon-400.png` (400x400), `llms-install.md` | GitHub account; issue template | `short` | BLOCKED: public v1.1.0 |
| 28 | Zoo Code | C | Entry for `src/assets/marketplace/mcps.yml` | GitHub account, PR | `short` | BLOCKED: public v1.1.0 |
| 29 | OpenCode ecosystem page | C | One line | GitHub account, PR | `one-line` | BLOCKED: public v1.1.0 |
| 30 | Antigravity Marketplace | C | `antigravity` client support in `install`; would need its own `plugin.json` + `mcp_config.json` (not written: format not verified offline) | Partner intake form | `long` | BLOCKED: public v1.1.0; low odds |
| 31 | Product Hunt | L | Needs a website (owner decision 5: none yet) | Personal account; schedule 1-30 days ahead | `tagline`, `long` | later (needs a site); launch timing BLOCKED: business model |
| 32 | DevHunt | L | Repo URL | GitHub login | `tagline`, `short` | BLOCKED: public v1.1.0; launch timing BLOCKED: business model |
| — | Show HN | L | Title drafts in the brand plan; first-comment figures must come from BENCHMARKS.md and be regenerated at release | HN account | No savings figures | BLOCKED: business model (owner decision 10) |
| 33 | AlternativeTo | C | `docs/brand/graphlume-icon-400.png` (icon ≥280 px) | Verified account | `short`; alternatives named by category only | BLOCKED: public v1.1.0 |
| 34 | SaaSHub (+ LibHunt) | C | Repo URL | Account; verify product | `short`, `long` | BLOCKED: public v1.1.0 |
| 35 | OpenAlternative | C | Repo URL | Form (free tier) | `short` | BLOCKED: public v1.1.0 |
| 36 | mcpservers.org | C | Repo URL, registry name `io.github.sutrakam/graphlume` | Name, link, email | `one-line` | BLOCKED: public v1.1.0 |
| 37 | Docker Hub mirror + DSOS | C | Image built by the release | Docker Hub org; DSOS requires "no pathway to commercialization" | `short` | BLOCKED: business model (owner decision 10) |
| 38 | Smithery | C | `smithery.yaml`, `.mcpb` from the release | Smithery account | `short` | BLOCKED: public v1.1.0; optional |
| 39 | AI Agents Directory | T | Needs a website | Form | `short` | later (no site) |
| 40 | G2 profile | T | Needs a website | Claim profile | `long` | later (no site) |
| 41 | mcp.so | T | Repo URL | Paid instant listing ($69) or free tier | `one-line` | later (optional, paid) |
| 42 | Chocolatey | T | `packaging/choco/` (summary `short`), not wired into the release | Chocolatey account | `short` | skip for v1.1.0 (owner decision 12) |
| 43 | homebrew-core | T | From-source formula needed | An independent submitter at 75 stars / 30 forks / 30 watchers (225 / 90 / 90 self) | `category` | later (star gate) |
| 44 | Scoop main | T | — | 500 stars and 150 forks | `short` | later (star gate) |
| 45 | mise shorthand | T | aqua (row 21) covers mise meanwhile | "Thousands" of stars | — | later |
| 46 | nixpkgs | T | `flake.nix` | Visible users and a named maintainer | `category` | later |
| 47 | avelino/awesome-go | T | Needs ≥80% test coverage (not measured) and 5 months of history (~24 Apr 2027) | GitHub account, PR | `one-line` | later; measure coverage first |
| 48 | `claude-plugins-official` | T | Plugin as row 3 | Anthropic's discretion; no application path | `claude-plugin` | later |
| 49 | VS Code verified publisher | T | Extension 6 months old + a domain DNS record | Marketplace publisher | — | later (~June 2027; needs a domain) |
| 50 | OpenAI plugin directory (ChatGPT + Codex) | T | — | Local MCP limited to approved partners | `long` | later |
| 51 | PulseMCP, Raycast, Junie, Devin Desktop, Zed | A | Fed by row 1 | None | — | BLOCKED: public v1.1.0 (automatic after row 1) |
| 52 | Closed surfaces: `claude-community`, MCPB in the Claude directory, Roo Code, Continue Hub, Zed MCP extensions | S | — | — | — | skip |
| 53 | Wrong-fit packaging: Flathub, Snap, hosted apt/yum, NuGet, asdf, cargo-binstall | S | `build-apt-repo.sh`, `build-yum-repo.sh` stay unwired (owner decision 12) | — | — | skip |
| 54 | Wrong-fit directories: Console.dev, BetaList, paid AI-tool directories, cloud marketplaces, JetBrains Marketplace (the Junie plugin is not listed there) | S | — | — | — | skip |

## README additions after release

- Glama badge (after row 7).
- Install deeplink badges for VS Code (`vscode:mcp/install`), Cursor, Kiro and
  LM Studio (`graphlume install --links` prints the links), and
  `mise use -g aqua:sutrakam/graphlume` once row 21 merges.
- A Go Reference badge once pkg.go.dev shows v1.1.0 under the new module path.
