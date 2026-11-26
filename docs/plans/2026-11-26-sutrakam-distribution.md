# Sutrakam distribution: one layout for many tools

Written 2026-11-26. A plan, not yet applied beyond the two shared repositories.

## Rule

One repository per tool for source and releases. One shared place per package
channel. Each tool adds one file or one name there, never a new repository.

| Channel | Shared place | Per tool | User installs with | State |
|---|---|---|---|---|
| Source and binaries | `sutrakam` org | `sutrakam/<tool>` releases | install script | graphlume live |
| Homebrew | `sutrakam/homebrew-tap` | `Formula/<tool>.rb` | `brew install sutrakam/tap/<tool>` | created |
| Scoop | `sutrakam/scoop-bucket` | `bucket/<tool>.json` | `scoop install <tool>` | created |
| winget | `microsoft/winget-pkgs` | `Sutrakam.<Tool>` | `winget install Sutrakam.<Tool>` | not submitted |
| Containers | GHCR | `ghcr.io/sutrakam/<tool>` | `docker pull` | graphlume live |
| MCP Registry (MCP tools only) | registry namespace | `<namespace>/<tool>` | MCP clients | not published |
| npm (only if needed) | `@sutrakam` scope (availability not checked) | `@sutrakam/<tool>` | `npm i -g` | none |

## MCP namespace (decided 2026-11-26)

Every Sutrakam MCP server is `io.github.sutrakam/<tool>`, proved with GitHub
OIDC, so no domain or DNS setup is needed. Published versions cannot be
deleted; moving to a domain name later would leave these listings behind.
`server.json`, the `Dockerfile` label and the release job already use it.

## Credentials

- Today: one fine-grained token per shared repository, stored per tool
  (`HOMEBREW_TAP_TOKEN`, `SCOOP_BUCKET_TOKEN`). Fine for one tool.
- From the second tool: one GitHub App, installed only on `homebrew-tap` and
  `scoop-bucket` (Contents and Pull requests write). Store its ID and key as
  organisation secrets limited to the tool repositories, and mint a short-lived
  token in each job with `actions/create-github-app-token`.
- The org is on the free plan, where organisation secrets do not reach private
  repositories.

## Shared automation

Do not extract anything until a second tool needs it. Then move the `homebrew`,
`scoop` and `mcp-registry` jobs into reusable workflows in one public
repository (`sutrakam/release-actions`), taking the tool name as input. Each
tool's `release.yml` keeps its build jobs and calls them.

To make that move cheap, every tool should:

1. Name archives `<tool>_v<version>_<os>_<arch>.tar.gz` (`.zip` on Windows).
2. Publish `SHA256SUMS` with each release.
3. Keep `render-homebrew-formula.sh` and `update-manifests.sh` under
   `scripts/release/`.

## Checklist for a new tool

1. Public repository `sutrakam/<tool>` with releases following the naming above.
2. Give its release access to the tap and bucket.
3. Add its row to the tap and bucket READMEs.
4. First winget submission by hand.
5. If it is an MCP server: `server.json`, the image label, then publish.

A tool whose repository is private cannot use the public tap or bucket unless
its release files are hosted somewhere public.
