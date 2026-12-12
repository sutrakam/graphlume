# Data flow

What data GraphLume reads, where it writes it, and what leaves the machine, by
activity. The threats and controls for each path are in the
[threat model](threat-model.md); every way to reach the network, and what
forbids it, is in [egress](../operations/egress.md). This page does not repeat
those tables; it follows the data.

Checked against the code of v1.1.0 (branch `dev`).

## Diagram

```mermaid
flowchart TB
  subgraph machine["The machine (or the pod)"]
    repo[(Repository files)]
    idx[(".graphlume/index.db<br/>redacted text, symbols, edges")]
    audit[(".graphlume/audit.jsonl<br/>no arguments, no answers")]
    home[("~/.graphlume<br/>trust key, registry, network.jsonl")]
    cfg[("user config, policy.json")]
    srv["graphlume serve"]
    hook["graphlume hook"]
    repo -->|"index: read, redact, parse"| idx
    idx -->|"read-only"| srv
    cfg -.->|"settings, restrictions"| srv
    srv -->|"one line per call"| audit
    hook -->|"read-only"| idx
    idx --- home
  end
  srv -->|"stdio: the agent's own pipe"| agent["Agent on this machine"]
  srv -->|"HTTP + bearer token, no TLS"| remote["Remote client or proxy"]
  audit -.->|"off by default: syslog, OTLP, file"| coll["Collector you name"]
  gh["GitHub: Actions artifact"] -->|"index pull, scip pull (gh login)"| idx
  idx -->|"CI upload-index, snapshot pack (you move the file)"| gh
  rel["Release host"] -->|"install.sh, upgrade, model, indexers (you start it)"| machine
```

Solid arrows between the machine and the outside are the only data paths. The
dashed arrow is off until you configure it. No arrow carries source text out
except the ones you start: serving to a client you gave a token, and an
artifact you uploaded or moved.

## Table

"Network" says whether the path can leave the machine. "Off by `GRAPHLUME_OFFLINE`"
says whether the download restriction (`GRAPHLUME_OFFLINE=1`, `allow_network_downloads: false`
in user config or `restrictions:`, or the OS policy file) is enforced for it in
code, with the test or file that shows it. A cell that says "no" under network
holds only where the code enforces it.

| Flow | Reads | Writes | Network | Off by `GRAPHLUME_OFFLINE` | Evidence |
|---|---|---|---|---|---|
| Indexing (`init`, `index`, `watch`, hook-run indexer) | repository files (not symlinks, not over `index.max_file_bytes`), `.gitignore`, `.graphlume.yml`, read-only `git` history | `.graphlume/index.db` (0600) with `-wal`/`-shm`, the index lock and pid notes; file text is redacted before it is stored | none | n/a | `internal/acquire/fs`, `pipeline.RegistrySink`, `internal/archtest/network_test.go` (`TestOutboundRequestsGoThroughDownload`); `scripts/verify-zero-egress.sh` runs init, index, resolve, search, verify, doctor and deps with no network |
| Compiler-backed indexing (`resolve`, accuracy `auto`/`exact`) | the repository, the indexer's output | `.graphlume/scip`, the user cache | the build the repository runs (Maven, Gradle, .NET, npm), and indexer downloads when you consent | yes, plus `allow_repo_build: false` forbids the build | [egress](../operations/egress.md), [security.md](../security.md#the-os-policy-lock) |
| Serving over stdio (`serve`) | the index (read-only); the working tree for `check-edits` | an index refresh of changed files (own handle, under the index lock); the audit log if asked | none: the agent talks over the pipe it launched the server with | n/a | `serve --help`; `TestReadOnlyServeHasNoWriteTools` |
| Serving over HTTP (`serve --http`) | the index; the tokens file | the audit log if asked; `.graphlume/mcp-token` (single-token mode) | inbound only, to whoever holds a token; plain HTTP. Answers are bounded excerpts of redacted source, labelled as evidence | n/a (inbound) | `TestHTTPRejectsMissingOrWrongTokens`, `TestServeHTTPRefusesARemoteAddressWithoutTheFlag`; [threat model B3](threat-model.md#b3-serve---http) |
| Shared server (`serve --shared`) | the index | the socket `~/.graphlume/run/serve.sock` | none | n/a | `TestSharedSocketOwnerOnly` |
| Audit export | the audit line | a file (`audit.export_file`, 0600), a syslog socket (`unix://`), or a collector (`udp://`, `tcp://`, `audit.otlp_endpoint`) | file and `unix://` stay local; the others leave. Every string is redacted first; no arguments or answers are in a line | yes: a network output stops the server from starting | `internal/cli/auditopen.go` (`download.Offline()` check), `TestSyslogSinkRedacts`, `TestFileSinkWritesSchemaAndRedacts`; [audit fields](../audit-fields.md#sending-the-log-elsewhere). Off unless `audit.syslog`, `audit.otlp_endpoint` or `audit.export_file` is in the user config (a repository cannot set them: `TestAuditExportKeysAreUserConfigOnly`) |
| Index pull (`index pull`, `scip pull`) | GitHub's API through your `gh` login | the installed index, `~/.graphlume/network.jsonl` | to GitHub only | yes (since 1.1.0) | `internal/cli/index_artifact.go`, `TestArtifactFloor`; [egress](../operations/egress.md) |
| Index push | n/a | n/a | There is no `index push` command. CI uploads the index with the GitHub Action's `upload-index: true` (Actions artifact, kept for `index-retention-days`); you can also move a file made by `snapshot pack` or `index export` yourself | n/a | `action.yml`; `snapshot pull --from FILE` and `index import` read a local file |
| Snapshots (`snapshot pack`, `snapshot pull --from`) | the index; a local file | a file; the installed index | none: moving the file is yours | n/a | `TestSnapshotPullInstallsAVerifiedSnapshot`; [moving snapshots](../how-to/moving-snapshots.md) |
| Hooks (`hook ...`, `prompt --hook`) | the agent's JSON on stdin; the index (read-only); read-only `git` | a decision on stdout; a hooks ledger (a local SQLite file); command output under `.graphlume/tee` (redacted) | none: the hook answers from the local index | n/a | `internal/hookrouter`, `internal/hookledger`; `TestReadGuardDeniesTeeDir` |
| `--sync` and webhooks (`serve --all`/`--repos`) | the repository's remotes; a push webhook | the checkout (fast-forward) and a staged index swapped in | `git fetch` to the repository's remotes | yes: `fetchFastForward` refuses under `GRAPHLUME_OFFLINE` or a restriction and records each remote host in the ledger before `git` runs; a remote on this machine is not the network | `internal/cli/serve_sync.go` (`allowRemoteFetch`), `TestSyncFetchRefusedUnderOffline`, `TestSyncFetchIsRecordedInTheLedgerBeforeItRuns`; [egress](../operations/egress.md) |
| GitHub App (`serve --github-app`) | a pull-request webhook; the index | a check run on GitHub | to the GitHub API with the App's credentials | yes: requests go through `internal/download` | `internal/githubapp/client.go`, `TestGitHubAppWebhookSignature` |
| Semantic search (`semantic enable`) | one pinned model file | `~/.graphlume/models`; vectors in `index.db` | one download, only if you opt in and your build does not embed the model; release binaries embed it | yes | `TestPolicyForbidsSemanticDownloadEvenWithYes`; [security.md](../security.md#the-semantic-search-model) |
| Indexer provisioning (`indexers install`) | pinned release metadata | `~/.graphlume/indexers`, the ledger | to the pinned URL, or a package manager you let run | yes | `TestPolicyForbidsIndexerProvisioning`; [egress](../operations/egress.md) |
| Upgrade check (`version --check`, `upgrade`) | the latest release page | the replaced binary (`upgrade`) | one request to the release host, recorded in the ledger, only when you run it | yes | `TestVersionCheckOffline` |
| Telemetry | none | none | **none.** No analytics, no update check on a timer, no crash reporting. OpenTelemetry code exists in `internal/observe`, but the shipped binary never calls `observe.Init`, and the OTLP exporter is compiled only with `-tags otel`. `/metrics` is a Prometheus endpoint you scrape from inside, behind a token | n/a | `grep -rn 'observe.Init' --include='*.go'` finds no call outside `internal/observe`'s tests (`internal/observe/exporter_otlp.go` says so); `scripts/verify-zero-egress.sh --strace` |

## Where each kind of data rests

| Data | Location | Mode | Leaves the machine when |
|---|---|---|---|
| Source text, redacted, and symbols | `.graphlume/index.db` | 0600 | you serve it to a client, upload it with CI `upload-index`, or move a snapshot |
| Tokens | tokens file (hashes only); `.graphlume/mcp-token` (single token) | operator's mode; 0600 | never by GraphLume |
| Audit lines | `.graphlume/audit.jsonl`, `audit.salt` beside user config | 0600 | an export you configured |
| Network ledger | `~/.graphlume/network.jsonl` | under a 0700 directory | never |
| Index-trust key | `~/.graphlume/index-trust.key` | 0600 | never; a snapshot carries no stamp |
| Hook ledger, registry, hub token | `~/.graphlume`, the registry directory | 0700 directory | never |

Redaction runs before text is stored and again before any audit export, and
it is pattern-based: see
[what is not protected](../security.md#what-is-not-protected).

## What this page does not claim

- That serving is private. A token holder reads what its scope allows.
- That `GRAPHLUME_OFFLINE` stops everything. It governs the paths that go through
  `internal/download`, which an architecture test holds every in-process client
  to, and the `git fetch` of `--sync`, which checks it itself. It does not stop a
  package manager or build the repository runs, or an agent client that has its own network access.
- That the index is encrypted at rest. It is not.
