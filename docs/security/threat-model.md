# Threat model

This is the threat model of a self-hosted GraphLume: assets, actors, trust
boundaries, and for each boundary what can go wrong and what in the code stops
it. Every control names the file or test that holds it. A threat with no
control is in [Open risks](#open-risks), not left out.

What each control does, and the attacks it was written against, is in
[security.md](../security.md); this page does not repeat it, it indexes it.
Network paths and what forbids each are in [egress](../operations/egress.md),
and what data moves where is in [data flow](data-flow.md). To run a team
server, see [the team server guide](../guides/team-server.md) and the
[Helm chart](../../deploy/helm/graphlume/README.md).

Checked against the code of v1.1.0 (branch `dev`). A control that is only
policy, a convention or a deployment choice is labelled so.

## Assets

| Asset | Where it lives | Why it matters |
|---|---|---|
| Source code | the repository checkout; a redacted copy in `.graphlume/index.db` (`file_blobs`) | The index is a structural map of the code and holds a copy of its text |
| The index | `<repo>/.graphlume/index.db` (mode 0600) | What an agent is answered from; a forged one misleads every answer |
| The index-trust key | `~/.graphlume/index-trust.key` (0600) | Proves an index was built on this machine |
| Tokens | the tokens file (SHA-256 hashes only), `.graphlume/mcp-token` (single-token mode), the hub token | Whoever holds one reads the index within its scope |
| The audit log | `.graphlume/audit.jsonl`, and an export if configured | The record of who asked what, by tool and shape; it holds no arguments or answers |
| The user's configuration | `~/.config/graphlume/config.yml`, `/etc/graphlume/policy.json` | The only place execution and network settings can be set |
| Release artifacts | archives, `SHA256SUMS`, SBOMs, the container image | What operators run |

## Actors

| Actor | Trusted? | Can do |
|---|---|---|
| The operator or user | yes | Owns the machine, the user config, the policy file |
| A hostile repository | no | Writes every file in a checkout: source, `.gitignore`, `.graphlume.yml`, symlinks, a committed `.graphlume/`, hooks config |
| An agent (LLM) | partly | Calls tools; may be steered by text in the repository |
| A token holder | partly | Reads the index within the token's scope, role and expiry |
| A network observer or attacker | no | Reaches the listener, sees traffic, replays what it sees |
| A local user or process of another account | no | Reaches loopback ports and world-readable files |
| A process of the same account | no | Reads everything GraphLume writes; **out of scope**, see [open risks](#open-risks) |
| A pull-request author, including from a fork | no | Controls the code a CI run checks out |
| A supply-chain attacker | no | Targets a dependency, a workflow action, a release artifact |

## Trust boundaries

```mermaid
flowchart LR
  repo[(Repository checkout)] -->|B2 index| idx[(.graphlume/index.db)]
  idx -->|B1 stdio or B3 HTTP| srv[graphlume serve]
  srv --> agent[Agent / MCP client]
  tok[(Tokens file)] --> srv
  srv -.->|B4 unix socket| relay[stdio relay]
  hook[Agent hooks] -->|B5| cli[graphlume hook]
  cli --> idx
  ci[GitHub Action] -->|B6 artifact| pull[index pull]
  pull --> idx
  rel[Release pipeline] -->|B7 archives, signatures| user[Operator]
```

| Id | Boundary | Crossing it means |
|---|---|---|
| B1 | Agent and MCP server over stdio | An LLM, steered by repository text, calls tools and reads answers |
| B2 | CLI and the index, and repository to index | Untrusted files become rows; rows become answers |
| B3 | `serve --http`, one or many tokens | Another machine or browser reaches the index |
| B4 | The shared server (`serve --shared`) | Several clients of one user share one server over a socket |
| B5 | Agent hooks | GraphLume runs inside the agent's tool loop and may rewrite a command |
| B6 | The GitHub Action on pull requests | Code from a pull request is indexed in CI |
| B7 | The release pipeline | A binary is built, signed and downloaded |
| B8 | Index transport: `index pull`, `snapshot pull`, `scip pull` | An index or compiler output built elsewhere is installed |

## Threats and controls

STRIDE letters: **S**poofing, **T**ampering, **R**epudiation, **I**nformation
disclosure, **D**enial of service, **E**levation of privilege.

### B1 Agent and MCP server (stdio)

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| T, E | Repository text tells the agent to do something (prompt injection) | Answers label repository content `SOURCE EVIDENCE` with a preamble; section banners, role headings and chat-template tokens in it are defused; every one-line field is stripped of control characters. This is mitigation, not prevention | `internal/mcp/textsafe.go`, `internal/untrusted`, `TestRenderTextKeepsEveryFieldOnItsLine`; [security.md](../security.md#prompt-injection) |
| T | An agent changes the code through GraphLume | The edit tool is not listed unless `--allow-edits`; `--read-only` removes it and marks every tool read-only; the index is opened read-only | `TestReadOnlyServeHasNoWriteTools`, `TestEditActionsNotInReadOnlyFrontDoor`, `TestFrontdoorEditActionsRefusedWhenEditsOff` (`internal/mcp`) |
| I | A tool call reads a file it should not (`../`, absolute path, a symlink, `.env`, `.graphlume/`) | Path-taking tools hold every path to the repository and refuse secrets, `.graphlume/` and `.git/` | `TestGetFileOutlineRejectsEscapes`, `TestSkeletonRefusesPathsOutsideTheRepository`; [security.md](../security.md#what-the-tools-that-take-a-path-can-read) |
| I | A secret in source reaches the agent | Redaction runs before a file's text is stored, unconditionally and not configurable. Pattern-based, so an unrecognised shape is not caught | `pipeline.RegistrySink`, `TestRepoCannotDisableRedaction`; limit in [security.md](../security.md#what-is-not-protected) |
| E | A tool outside the caller's scope is called | A tool is registered only through the scope allow-list; a direct SDK registration anywhere in the module fails the architecture test | `internal/archtest/mcpscope_test.go` |
| D | One call exhausts memory or time | Bounded answers, `query` connection limits, per-call caps | [security.md](../security.md#resource-exhaustion-controls) |
| R | A call leaves no record | `--audit-log` writes one line per call (tool, outcome, sizes, argument shape and salted hash). Off unless asked for | `internal/mcp/audit.go`; see B3 for tamper-evidence |

### B2 CLI, repository and index

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| E | A cloned repository makes `index` run code (indexer choice, a build, an indexer URL) | Execution settings exist only on the user config type, not on the repository one; unknown keys in `.graphlume.yml` are a parse error. A repository build needs a recorded per-repository consent that names its identity, and the policy file can forbid it outright | `TestRepoCannotSetExecutionSettings`, `TestRepoCannotDisableRedaction` (`internal/config`); [security.md](../security.md#repository-config-cannot-grant-execution) |
| I | A symlink in the repository points at `/etc/passwd` or a key | The walk never follows a symlink and records why it skipped it. Files GraphLume writes into the repository are refused when they resolve outside it | `internal/acquire/fs` (`withinRoot`), `writeFileAtomicMode`; [security.md](../security.md#symlinks-are-never-followed) |
| I | A repository's estate or config makes the server read another repository on the machine | A repository's estate file and every member must resolve inside it; the server does not start otherwise | `TestRepoEstateRefusesMembersOutsideTheRepository` |
| S, T | A repository commits its own `index.db` with forged rows | Every index GraphLume creates carries a stamp (HMAC under a key that never leaves `~/.graphlume`); every door checks it, and a foreign index is moved aside, never served | `store/stamp.go`, `internal/cli/opendb.go`; [security.md](../security.md#an-index-this-machine-did-not-build-is-not-read) |
| T | A path with a newline or escape forges a `SYSTEM METADATA` line, or a terminal escape | The walk refuses control characters in a path (`control_char_in_path`); CLI output replaces control characters | `internal/acquire/fs/controlpath.go`, `internal/cli/termsafe.go` |
| D | A huge, deeply nested or pathological file | File size cap, in-flight byte budget, parser work limits and a 60 s ceiling, panic recovery per file, fuzz targets | [security.md](../security.md#resource-exhaustion-controls), [parser hardening](../security.md#parser-hardening) |
| I | A hostile `.git` config or hook runs when GraphLume reads history | History is read in-process; the `git` binary runs only read-only with fsmonitor, external-diff, textconv and signature hooks off | `internal/gitexec`, `internal/archtest/gitexec_test.go` |
| E | Child processes inherit the operator's environment | No `os.Environ()` goes to a subprocess | `TestArchNoOsEnvironToSubprocess` |
| I | The index file is read by another local account | Mode 0600 in a 0750 directory; `~/.graphlume` 0700. On a shared machine file permissions are the only control | [security.md](../security.md#file-and-directory-permissions) |

### B3 `serve --http`

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| S | Anyone who reaches the port reads the index | Every request except `/healthz` and `/readyz` needs a bearer token, compared in constant time. With no token configured a 256-bit one is generated per run into `.graphlume/mcp-token` (0600) and never printed or logged | `TestHTTPRejectsMissingOrWrongTokens`, `TestWriteTokenFileIsPrivate` |
| S | A token in a URL ends up in a proxy log | With `--tokens-file`, `--all` or `--repos` a token is accepted only in the `Authorization` header. A path token is local-only unless `--allow-path-token-remote` | `TestTeamAcceptsATokenOnlyAsABearerHeader`, `TestPathTokenIsLocalOnlyByDefault` |
| I | A mistyped `:7788` publishes the index to the network | Listening beyond loopback needs `--allow-remote` | `TestServeHTTPRefusesARemoteAddressWithoutTheFlag`, `TestCheckListenAddrKeepsTheServerLocalByDefault` |
| S, I | A web page in the user's browser drives the server (DNS rebinding, cross-origin) | `Host` and `Origin` must be loopback or in `--allowed-host`, checked before anything else, `/healthz` included | `TestHTTPChecksHostAndOrigin`, `TestTeamKeepsTheHostAndOriginChecks` |
| I | A stolen tokens file yields tokens | Only SHA-256 hashes are stored; the secret is printed once at creation; the server warns when the file is readable or writable by others | `TestCreateTokenPrintsTheSecretOnceAndStoresOnlyItsHash`, `TestTokensFileWarnsWhenOthersCanReadOrWriteIt` |
| E | A token reads more than it should | Each token has a profile or tool list, a role (`viewer` never writes, even with `--allow-edits`), optional repository and path scope, optional expiry. A tool outside scope is never registered for it; an out-of-scope repository is a 404 | `TestTokenRoles`, `TestTeamScopeCannotBeEscaped`, `TestTokenRepoScope404`, `TestTokenPathScopeLeaksNoOtherFile` |
| S | A session is continued by another token, or after expiry | A session is bound to the token that opened it; expiry is checked on every request | `TestTeamSessionCannotBeContinuedByAnotherToken`, `TestTeamTokenStopsWorkingWhenItExpiresMidSession` |
| I | Probing tells valid tokens from expired or unknown ones | Expired and unknown tokens get the same answer | `TestTeamExpiredAndUnknownTokensGetTheSameAnswer` |
| T | A revoked token keeps working | The file is re-read on `SIGHUP` and on a modification-time change (checked every 5 s); a file that no longer parses leaves the loaded tokens in place | `TestRevokeToken`, `TestMalformedTokensFilesAreRefused`; `serve --help` |
| D | One client starves the others, or opens unbounded connections | Per-token (or per-address) rate limit answering 429 with `Retry-After`; a concurrency cap that does not count streams; read, write and header deadlines | `TestOneTokenCannotStarveAnother`, `TestRateLimit429RetryAfter`, `TestConcurrencyCapRejectsTheOverflowButNotStreams`, `TestHTTPServerLimits` |
| R | A caller denies a call | The audit line names the token, never holds it. Lines are hash-chained, so an edit or deletion is detected by `graphlume audit verify`. With `audit.compliance` the server answers 503 rather than answer without a record | `TestTeamAuditLogNamesTheTokenAndNeverHoldsIt`, `TestAuditEditedLineDetected`, `TestAuditDeletedLineDetected`, `TestFailClosedOnAuditHandler` |
| I | `/metrics` leaks token names and repository ids | Needs an admin token with no repository or path scope | `TestServeAllMetricsNeedAnUnscopedAdmin` |
| I | Audit export sends data somewhere unintended | Off by default, user config only; a network output is refused under `GRAPHLUME_OFFLINE`; every string is redacted first; an export that is down drops lines, never delays a call | `internal/cli/auditopen.go`, `TestAuditExportKeysAreUserConfigOnly`, `TestSyslogSinkRedacts`, `TestFileSinkStalledDiskDropsWithoutBlocking` |
| T | A forged push webhook makes the server fetch and re-index (`--sync`) | The webhook needs a valid HMAC-SHA256 signature under `GRAPHLUME_SYNC_SECRET`; without the secret there is no webhook route | `TestWebhookHMACRequired` (`internal/sync`) |
| T | A forged GitHub App webhook (`--github-app`) | Signature check with the app's webhook secret | `TestGitHubAppWebhookSignature` (`internal/githubapp`) |
| I | `--sync` makes the server fetch where it should not | The fetch is refused under `GRAPHLUME_OFFLINE` or a download restriction, and each remote host is written to the network ledger before git starts | `TestSyncFetchRefusedUnderOffline`, `TestSyncFetchRefusedByARestriction`, `TestSyncFetchIsRecordedInTheLedgerBeforeItRuns` |
| I | Traffic is read or altered in transit | **No control in the binary.** The server speaks plain HTTP | [Open risks](#open-risks) |

### B4 Shared server (`serve --shared`)

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| S, E | Another local account connects to the per-user server | The socket `~/.graphlume/run/serve.sock` is readable and writable by its owner alone, in a 0700 directory | `TestSharedSocketOwnerOnly` |
| E | A client widens what the server allows | The relay refuses other flags; the server keeps the profile, read-only and edit settings of the relay that started it | `TestRelayRefusesOtherFlags`, `TestSharedRelayFlagsRefuseUnknownToolProfile` |
| R | Calls through the relay are unaudited | The audit log is per repository, as without the relay | `TestSharedServerAuditPerRepository` |
| D | The server lingers | It exits after 30 minutes with no client | `serve --help` |
| I | A process of the same account reads or drives it | **No control**: the socket cannot tell two processes of one account apart | [Open risks](#open-risks) |

### B5 Hooks

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| E | A repository's hook configuration makes `hook wrap` wrap a program the agent's permission system checks by name (`rm`, `sudo`, `sh`, `curl`, `git`) | The never-wrapped list is fixed in code; configuration cannot extend it. A `cd` or an assignment that steers the wrapper (`PATH`, `BASH_ENV`, `LD_PRELOAD`...) passes the command through unchanged | `TestConfigurationCannotWrapWhatIsNeverWrapped`, `TestGitKeepsItsChecks`, `TestAssignmentsThatSteerTheWrapperPass` (`internal/hookrouter`) |
| I | A Read hook returns a raw command log with a credential in it | A Read under `.graphlume/tee` is denied unless the log is one `tee` wrote with nothing left for the redactor | `TestReadGuardDeniesTeeDir` |
| T | Repository text in a hook answer forges instructions | The same defusing as MCP answers (`internal/untrusted`), including the failing-code slice `hook wrap` adds | [security.md](../security.md#repository-text-cannot-forge-graphlumes-own-lines) |
| E | Setup writes through a symlink the repository planted (`.claudeignore -> ~/.zshrc`) | Every setup write finds its repository and refuses a target that resolves outside it | `TestInitClaudeWritesNothingOutsideTheProject`, `TestInitClaudeRefusesSettingsItCannotRead` |
| E | The hook runs as root and makes `~/.graphlume` root-owned | The root guard refuses, unless `--allow-root` | `TestHookWritesNothingAsRoot` |
| T | A hook indexes a project whose index was committed | Same stamp check as every door | [security.md](../security.md#an-index-this-machine-did-not-build-is-not-read) |

### B6 The GitHub Action on pull requests

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| E | A pull request's code runs with the base repository's token and secrets | The action is documented and tested for `pull_request`, never `pull_request_target` with the head checked out; every shipped workflow and every workflow in the docs is held to it | `TestActionNeverUsesPullRequestTargetWithPRCheckout` (`internal/cli/action_test.go`) |
| E | The token does more than comment | Least privilege (`contents: read`, `pull-requests: write`, `security-events: write`); the token is read by the comment step only, skipped for a fork's pull request | [ci-cd-gates](../operations/ci-cd-gates.md#3-security-of-the-workflow), `action.yml` |
| T | A pull request poisons the index others pull | The index is uploaded on push events, not pull requests; `index pull` checks the run, the artifact's digest and, where GitHub supports it, the attestation | `TestActionAttestsWhatItUploads`, `TestArtifactFloor`, `TestRunFloor`, `TestZipDigest` |
| T | Another pull request's evidence misleads the overlap note | `cross-pr` is off by default, reads only evidence JSON, never runs anything from another pull request, skipped for forks | `TestActionCrossPRIsOffByDefault`, `TestActionCrossPRScriptReadsOnlyEvidence` |
| I | The comment leaks source | The comment is rendered from GraphLume's own JSON, with no network, model or service call | `action.yml` header |
| E | The action installs a tampered GraphLume | The installer verifies the release signature when cosign or a signed-in `gh` is present; `verify-provenance: require` fails closed | `TestActionInstallsRequestedVersionAndSupportsWindows`; but see [open risks](#open-risks) |
| E | A third-party action in the workflow is replaced | Partly: some actions are pinned by commit, many by tag | [Open risks](#open-risks) |

### B7 Release pipeline

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| T | A downloaded archive is not what the pipeline built | `SHA256SUMS`, a keyless Sigstore signature over it naming the workflow and tag, and build-provenance attestations for archives, SBOMs, bundles and the image | `.github/workflows/release.yml`, `build-release.yml`; [verifying a release](../operations/verifying-a-release.md) |
| T | A binary differs between builds of one tag | Reusable build workflow, commit time as build time; release scripts read the archives they ship | `TestBuildReleaseIsAReusableWorkflowWithoutCache`, `TestReleaseWorkflowCallsTheReusableBuild` |
| I | A dependency has a known vulnerability or an unsuitable licence | `govulncheck` in CI; `go-licenses` check in the build; an SBOM per binary | `.github/workflows/ci.yml`, `build-release.yml` |
| T | The model or an indexer is swapped | Pinned SHA-256 compiled into the binary (model) and per indexer, checked before use; every download goes through `internal/download` | `TestOutboundRequestsGoThroughDownload`; [security.md](../security.md#the-semantic-search-model) |
| T | The container image is tampered | Attested like the archives; the image is built `FROM scratch` with one binary, a non-root user and no shell | `Dockerfile`; [verifying a release](../operations/verifying-a-release.md#the-container-image) |
| S | A release is published without a signature and nobody notices | **Not prevented.** A release is published even if signing fails, by design | [Open risks](#open-risks) |

### B8 Index and compiler-output transport

| STRIDE | Threat | Control in code | Evidence |
|---|---|---|---|
| T | A tampered snapshot or CI index is installed | SHA-256 required, size caps on decompressed bytes, schema and object allow-list, `integrity_check`, graph invariants, clean relative paths, secrets redacted again, installed under the index lock | `TestSnapshotPullInstallsAVerifiedSnapshot`, `TestSnapshotPullRefusesStoredPathsOutsideTheRepository`, `TestIndexPullRedactsStoredSymbolText` |
| T | A cached compiler index is swapped | Each index's SHA-256 is checked before every import; a mismatch removes it. Detects an index changed alone, not one whose sidecar was rewritten too | [security.md](../security.md#cached-compiler-indexes-are-checked-before-every-import) |
| I | Pulling reaches the network when it should not | `index pull` and `scip pull` are forbidden by `GRAPHLUME_OFFLINE`; `snapshot pull --from FILE` reads a local file only | [egress](../operations/egress.md) |

## Deployment controls (not in the binary)

These are choices the operator makes; the chart in
[deploy/helm/graphlume](../../deploy/helm/graphlume/README.md) makes them by
default and `tests/deploy` fails if it stops.

| Control | Where |
|---|---|
| Runs as the image's non-root user (65532), no privilege escalation, all capabilities dropped, read-only root filesystem, seccomp `RuntimeDefault`, no service-account token | `deploy/helm/graphlume/templates/deployment.yaml`, `TestPodIsHardened` |
| The server's writable paths are volumes: `/workspace` (repository and index), `/home/graphlume` (trust key, registry), `/tmp` | same, `TestPodIsHardened` |
| `GRAPHLUME_OFFLINE=1` by default, so a download or a network audit export is refused | `values.yaml` (`offline`) |
| Tokens come from a Secret mounted read-only, mode 0440 | `TestPodIsHardened` |
| Optional NetworkPolicy: ingress on the service port from named peers, no egress | `templates/networkpolicy.yaml` |
| TLS terminates in an ingress or proxy; `allowedHosts` names the public host | [team server guide](../guides/team-server.md#tls-through-a-reverse-proxy) |
| One replica: one process owns the store | `values.schema.json` (`replicaCount` at most 1) |

## Open risks

Threats with no control in code, or a control with a stated gap. Each is
accepted today and listed so nobody has to find it.

| Risk | Boundary | Why it is open | What reduces it |
|---|---|---|---|
| No TLS in the binary | B3 | `serve --http` speaks plain HTTP; a token and every answer cross the network readable | Terminate TLS in a proxy and keep the port closed to the network; do not use `--allow-remote` outside a cluster network |
| A token is a bearer secret | B3 | Whoever holds one, and reaches the port, reads its scope until it expires or is revoked. No SSO, no user directory, no per-repository permission beyond token scope, no token binding | Short expiries, narrow scopes, `viewer` role, NetworkPolicy |
| A revoked token works until the file is re-read | B3 | The reload is on `SIGHUP` or the next 5-second modification-time check | `graphlume reload` after a revocation |
| Rate limit is per process and in memory | B3 | It does not span replicas or restarts | One replica; a rate limit at the proxy |
| The audit chain detects, it does not prevent | B3 | A process that can write the log can rewrite the whole chain; the log sits on the volume the server writes | Ship it off the machine with `audit.export_file` or `audit.syslog` (user config), set `audit.compliance` (refuses a retention under 365 days) |
| `/healthz` and `/readyz` are unauthenticated | B3 | They need a loopback or allowed `Host`, and answer only liveness, `indexed_at` and `age_seconds` | Keep them off the public host name |
| `serve --sync` fetches by the `git` binary | B3 | `GRAPHLUME_OFFLINE` and restrictions refuse it and each remote host is recorded (`TestSyncFetchRefusedUnderOffline`), but git's own transport (ssh, credential helpers, a remote helper) is not governed beyond that, and `verify-zero-egress.sh` does not run it | Leave `--sync` off where egress must be zero; restrict egress with a NetworkPolicy |
| Same-account processes are trusted | B2, B4 | They can read the index, the trust key, the hub token and the socket | Run the server as its own account (the chart does) |
| The index is not encrypted | B2 | It holds symbol names, signatures, doc comments and a redacted copy of source | Encrypt the volume; filesystem permissions |
| Secret redaction is pattern-based | B1, B2 | A credential with no recognisable shape is not found | Exclude secret-bearing files |
| Prompt-injection framing is mitigation | B1 | A capable model can still be steered by evidence text | Do not let an agent act on tool output without judgement |
| A repository can commit agent hook settings | B5 | `.claude/settings.json` in a clone can register any hook; that is the agent client's trust prompt, not GraphLume's | Review a repository's agent settings before trusting it in your client |
| Third-party actions pinned by tag | B6, B7 | In `.github/workflows/*.yml` and `action.yml`, 17 `uses:` lines are pinned by commit and about 84 by tag (count with `grep -rn 'uses:' .github action.yml`); no test enforces pinning | Pin by commit in your own workflows; `Dependabot` for actions is a repository setting, not code |
| A release can ship without a signature | B7 | By design, so an outage at the signing service cannot hold back a fix. The installer's default `verify-provenance: auto` warns when neither cosign nor `gh` is available | Verify every download; use `verify-provenance: require` |
| Dependency review is a checksum, not a review | B7 | `go.sum` and the checksum database, plus `govulncheck` | Read the SBOM; pin the version |

## Keeping this current

`tests/deploy` and `internal/doccheck` fail on a chart, manifest or document that
disagrees with the binary. A new control belongs in the row of the boundary it
guards, with its test; a new way to reach the network belongs in
[egress](../operations/egress.md) first.

To report a vulnerability, see [security.md](../security.md#reporting).
