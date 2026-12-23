# Network egress inventory

Every way GraphLume reaches the network, what starts it, and what forbids it.
Indexing, resolving and answering make no request. Everything below happens
only when you run the command named, and the download restriction
(`GRAPHLUME_OFFLINE=1`, `allow_network_downloads: false` in a user or
repository `restrictions:` block, or the machine policy) forbids every row
marked "yes".

Checked as of 2026-12-02 (v1.1.0). `scripts/verify-zero-egress.sh --strace`
runs init, index, resolve, semantic search, verify, doctor and deps in a
container with no network and fails on any connect() to a non-loopback
address; CI and every release run it.

| Path | Started by | Destination | Forbidden by the restriction | Notes |
|---|---|---|---|---|
| Indexer provisioning, standalone downloads | `graphlume indexers install`, or `resolve` when you consent to install an indexer | the pinned release URL of each indexer (GitHub releases, api.nuget.org) | yes | One download client (`internal/download`), pinned by SHA-256, recorded in `~/.graphlume/network.jsonl` before sending |
| Package managers run for provisioning | the same | npm registry (`npm`), Go module proxy (`go install`), NuGet (`dotnet tool`), container registries (`docker pull`) | yes (GraphLume does not start them) | They make their own requests and honour your `.npmrc`, `GOPROXY` and Docker mirrors; each run is one line in `network.jsonl` (tool and host), written before it starts |
| Builds run by compiler indexers | `resolve` with accuracy `auto`/`exact`, only for a repository you allowed to build | whatever the project's Maven, Gradle, .NET or npm build fetches | yes (the repository-build permission and the download restriction) | The repository's own build runs; Maven and Gradle resolve dependencies as your build always does |
| Semantic search model | `graphlume semantic enable` (you opt in; a repository cannot) | the pinned asset at the model release URL, or a mirror you configure | yes | Verified against a SHA-256 compiled into the binary |
| Pulled CI index | `graphlume index pull` | GitHub API through your `gh` login | yes (since v1.1.0) | Checks the run and, where GitHub supports it, the attestation |
| Pulled compiler indexes | `graphlume scip pull` | the same | yes (since v1.1.0) | `--from DIR` reads a local directory and is allowed |
| Snapshots | `graphlume snapshot pull --from FILE` | none: a local file | n/a | Moving the file is up to you; see [moving snapshots](../how-to/moving-snapshots.md) |
| Upgrade check | `graphlume version --check`, `graphlume upgrade` | the release page of the project's GitHub repository | yes | One request, recorded in `network.jsonl`; nothing runs unless you start it |
| Repository sync | `graphlume serve --all --sync` (or `--repos`), on its interval and on a push webhook | the remotes of each served repository, through the `git` binary | yes (since 1.1.0) | `git fetch --prune` and a fast-forward. Before it runs, `GRAPHLUME_OFFLINE` or a restriction refuses it, and each remote host is recorded in `network.jsonl` (tool `git`, never the path); a remote on this machine (a path or `file://`) is not the network. `verify-zero-egress.sh` does not run it |
| GitHub App | `graphlume serve --all --github-app` | the GitHub API (`https://api.github.com`, or the Enterprise Server root you configure) | yes | Posts a check run with the pr-impact verdict, using the App's credentials; goes through `internal/download` |
| HTTP server (inbound) | `graphlume serve --http ADDR` | listens on ADDR; loopback unless `--allow-remote` or `--allowed-host` | n/a | Token and Host allowlist; see [protocols](../guides/protocols.md) |
| OpenTelemetry (OTLP) | nothing in a release binary | none | n/a | The exporter is compiled only with `-tags otel`, and nothing in the binary calls `observe.Init`; there is no setting that turns it on |
| Audit export | `audit.syslog` (`udp://`, `tcp://`) or `audit.otlp_endpoint` in your user config, while an audit log is kept | the collector you name | yes: a server with an audit log refuses to start under `GRAPHLUME_OFFLINE` | Off by default. Sends audit line fields only, redacted, never source. `unix://` syslog and `audit.export_file` stay on this machine; see [audit fields](../audit-fields.md#sending-the-log-elsewhere) |
| Language servers | `lsp` features you configure | whatever the server does (gopls may download modules) | no | They run with your environment |
| git | history and status | none: `git` is run read-only, never `fetch` | n/a | |
| Installers | `install.sh`, `install.ps1` | github.com releases; Sigstore or GitHub when cosign or `gh` verify | n/a | Outside the binary |
| MCP OAuth (future) | not implemented | the identity provider you configure | n/a | Not implemented; would reach the identity provider you configure |
