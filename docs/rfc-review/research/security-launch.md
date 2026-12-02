# Research: security, supply chain, licensing, launch

Track: the review items in `final-review.md` §3.2 (1, 4, 7, 8, 9, 10, 16, 17), §3.3 (OAuth, GoReleaser, S3) and §6, plus `bp-advocate-r2.md` A1, A4, A5 and B.

Method:
- The repo was read-only (`dev`, 2026-12-02).
- GitHub was queried with `gh api` GET only.
- One release asset was downloaded to a scratch directory to test verification for real.
- Sources are primary (GitHub docs, the MCP spec, slsa.dev, upstream repos, FSF).
- Anything not checked against a primary source is marked **[unverified]**.

---

## 0. Facts found here that change an earlier ruling

| # | Fact | Evidence | Ruling it changes |
|---|---|---|---|
| F1 | On Free, Pro and Team plans, artifact attestations work **only in public repositories**. Private and internal repos need GitHub Enterprise Cloud. | `actions/attest-build-provenance` README: "To use artifact attestations in private or internal repositories, you must be on a GitHub Enterprise Cloud plan." | §3.2-1 step 3 said "`--require-attestation` now, default later". It **cannot become the default.** Most users of `upload-index` run private repos without GHEC. Run-metadata checks must be the main trust layer, and attestation an extra where it is available. |
| F2 | Each entry in the artifact listing already carries `workflow_run.{id, repository_id, head_repository_id, head_branch, head_sha}` and a top-level `digest`. | REST "List artifacts" schema. | A fork's run can be rejected (`head_repository_id != repository_id`), and the download checked against `digest`, **without an extra API call**. Only `event`, `path` and `conclusion` need `GET /runs/{id}`. |
| F3 | The documented use of `/mcp/<token>` is ChatGPT through an HTTPS tunnel, with the server bound to **127.0.0.1**. | `docs/guides/coding-agents.md:103`: "the connector URL is `https://<tunnel host>/mcp/<token>`" | The A4 fix ("refuse the path form off loopback / with `AllowRemote`") **misses the one documented risky case**. The bind is loopback; the traffic is not. Gate on the request's `Host` instead (item 2). |
| F4 | SLSA Build L3 is reachable on GitHub by moving the build into a **reusable workflow** that attests. `slsa-github-generator` is "no longer actively maintained". | GitHub docs, "Using artifact attestations and reusable workflows to achieve SLSA v1 Build Level 3"; slsa-github-generator README. | §3.2-4 ("Disagree with any SLSA L3 wording") stands **for today's pipeline**. But L3 is an M-sized change, not out of reach (item 4). |
| F5 | **None of the 31 "unknown" rows is linked** into the `CGO_ENABLED=0` binary. The binary links 67 modules; THIRD_PARTY.md lists 176 (109 are not linked). **No MPL-2.0 code is linked**: of filepath-securejoin only `join.go`, `vfs.go`, `doc.go` and `internal/consts` link, all `SPDX: BSD-3-Clause`; golang-lru is not linked. | `go build` + `go version -m`, `go list -deps` on linux/darwin/windows, SPDX headers in the module cache. | A5 and §6-2 tie the unknowns to `internal/observe`. **Wrong.** The unknowns come from listing `go list -m all` (the whole module graph) where the licence is read from a cache that lacks unbuilt modules. Deleting observe is **not needed** to fix THIRD_PARTY. The MPL notice duty applies to nothing in today's binary. |
| F6 | `internal/observe` **is** wired. `internal/cli/root.go:326` calls `observe.New`, and `internal/verify/prewrite.go:14` imports it. It pulls in `google.golang.org/grpc` through the OTLP HTTP exporter (`internal/observe/exporter_otlp.go` comment: ~13 MB; a `graphlume_nootlp` tag exists). | grep; `go mod why -m google.golang.org/grpc`. | bp-advocate-r2 A5 said "no `observe.Init` callers exist". The `New` caller exists. §6-2 is now about binary size and egress surface, not licences. |
| F7 | The repo's own verification command is broken. `.github/SECURITY.md` says `gh attestation verify … --repo github.com/satyendrakumarsingh/graphlume`, which publish.sh rewrites to `github.com/sutrakam/graphlume`. gh rejects that: `invalid value provided for repo: github.com/sutrakam/graphlume` (gh 2.97.0). | Run locally. | A launch blocker in SECURITY.md (item 11). |
| F8 | SECURITY.md's egress paragraph is false. It says "The one command that reaches the network is `graphlume indexers install`". But `index pull`, `scip pull` (via gh), the semantic model fetch (`internal/semantic/fetch`), the OTLP exporter when configured, and `serve --http --allow-remote` all reach the network too. | `internal/cli/index_artifact.go`, `scip_pull.go`, `internal/semantic/fetch/fetch.go`, `internal/observe/exporter_otlp.go`. | Item 9 egress inventory: the claim must be rewritten before launch. |
| F9 | Release provenance verifies end to end today. `gh attestation verify graphlume_v1.0.0_linux_amd64.tar.gz --repo sutrakam/graphlume --signer-workflow sutrakam/graphlume/.github/workflows/release.yml --source-ref refs/tags/v1.0.0 --deny-self-hosted-runners` exits 0. The same command with `--signer-workflow …/ci.yml` exits 1. | Run locally against the public v1.0.0 release. | Confirms §3.2-4 "already ships". The installer design (item 4) can rely on exactly these flags. |
| F10 | `Sutrakam.GraphLume` is **not in `microsoft/winget-pkgs`** (404). | `gh api repos/microsoft/winget-pkgs/contents/manifests/s/Sutrakam`. | §3.2-10 "Add `wingetcreate update`" cannot work until a first, manually reviewed new-package PR is merged (item 8). |
| F11 | The public mirror's history is a single squashed commit, "GraphLume v1.0.0", and publish.sh rewrites `satyendrakumarsingh/graphlume` to `sutrakam/graphlume` in every file (`scripts/publish.sh:45-67`). | `gh api repos/sutrakam/graphlume/commits`. | Plain `git am` of a public PR into private **fails on any hunk that touches an import path**. The inbound path needs the reverse rewrite (item 6). |
| F12 | Private vulnerability reporting is **enabled** on `sutrakam/graphlume`. | `gh api repos/sutrakam/graphlume/private-vulnerability-reporting` gave `{"enabled":true}`. | B-M12 is half done. What remains is the SLA wording and the broken commands (item 11). |

---

## 1. Authenticating pulled CI proof

**(a) Why we differed / what was missing.**
- Both reviews agreed on the fix list.
- Neither knew the plan limit on attestations (F1) or that the artifact listing already carries fork and digest data (F2).
- So "make attestation the default" was not achievable, and the run checks were costed too high.

**(b) Research**

Code today:
- `internal/cli/index_artifact.go:384-393`: `ghArtifact` decodes only `id, name, expired, size_in_bytes, created_at, workflow_run.head_sha`.
- `:664`: an empty `head_sha` passes.
- `:671`: the newest `CreatedAt` wins.
- `:560-577`: `findArtifact` walks `--lookback` earlier commits.
- `scip_pull.go:96-131` uses the same `findArtifact`/`lookup`/`download`, so one fix covers both commands.
- `snapshot.go:165-172` checks only a user-supplied SHA-256 (no network).
- `action.yml:136-160` uploads `graphlume-index-${{ github.sha }}` and `graphlume-scip-${{ github.sha }}` with `actions/upload-artifact@v7`, and does not attest.

GitHub REST:
- "List artifacts for a repository" returns, per artifact:
  - `workflow_run.{id, repository_id, head_repository_id, head_branch, head_sha}` (nullable object);
  - `digest`.
  - `name=` filters by exact name. Anyone with read access can list.
- "Get a workflow run" returns `event, head_branch, head_sha, path, conclusion, status, workflow_id, head_repository, repository, run_attempt, referenced_workflows`.

`actions/upload-artifact`:
- outputs `artifact-digest` ("SHA-256 digest of an Artifact");
- v4+ artifacts are immutable;
- `overwrite: true` deletes and re-creates the artifact with a new ID;
- retention is 1-90 days ("Maximum 90 days unless changed from the repository settings page"), default 90. The Action uses 30 (`action.yml:66`). [unverified] Private repos can raise the setting to 400 days.

Fork PRs:
- A `pull_request` run from a fork runs in the base repo and can upload artifacts there.
- GitHub Security Lab's "pwn requests" guidance: "Artifacts resulting from untrusted PR data are themselves untrusted."
- Such a run is identifiable because `head_repository_id != repository_id`.
- A same-repo branch PR has equal ids, so the `event` check is what excludes it.

Attestations:
- Public repos sign with Sigstore Public Good. Private repos use GitHub's own Sigstore instance, which "does not have a transparency log".
- Private and internal repos need GHEC (F1).
- `actions/attest-build-provenance` v4 is "simply a wrapper on top of `actions/attest`", and "new implementations should use `actions/attest`".
- Permissions: `id-token: write`, `attestations: write`, `contents: read`.
- It can attest any file by `subject-path`, or a `subject-name` plus `subject-digest`. [unverified] Exact input names should be checked against `actions/attest` docs at implementation time.

`gh attestation verify` (gh 2.97.0 `--help`; run in F9):
- `-R/--repo <owner>/<repo>` (no host prefix; F7), `--owner`
- `--signer-workflow [host/]<owner>/<repo>/<path>`, `--signer-repo`, `--signer-digest`
- `--cert-identity`, `--cert-identity-regex`, `--cert-oidc-issuer` (default `https://token.actions.githubusercontent.com`)
- `--source-ref`, `--source-digest`
- `--deny-self-hosted-runners`
- `--predicate-type` (default `https://slsa.dev/provenance/v1`)
- `--bundle` (offline bundle), `--custom-trusted-root`, `--no-public-good`
- The command arrived in **gh 2.49.0**. CVE-2025-25204 affects 2.49.0 up to (not including) **2.67.0**, so require **≥ 2.67.0**.

sigstore-go as a library (no gh):
- `sigstore/sigstore-go` v1.4.1 (2026-11-22), Apache-2.0.
- Its direct requires include rekor, rekor-tiles, timestamp-authority, go-tuf/v2, in-toto, go-openapi/{runtime,strfmt}, protobuf, transparency-dev; the indirect list brings go-jose, go-oidc, circl, ProtonMail/go-crypto and more.
- None is in GraphLume's graph today (`grep sigstore go.mod` is empty).
- It needs a trusted root, either fetched by TUF (network) or embedded, and that root goes stale.
- Cost: roughly 40+ new modules and a refresh story for the trusted root, to replace a subprocess GraphLume already depends on (pull already needs gh).

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Run-metadata checks only (fork, event, branch, path, conclusion, digest) | Works on every plan and every repo; no new tool | Trusts everyone with write access to the default branch and the workflow file. That is the same trust as the code itself, which is acceptable. |
| B. A + `gh attestation verify` when available | Adds an unforgeable link (artifact digest ↔ workflow identity ↔ commit) on public and GHEC repos | Not available on private non-GHEC repos; needs gh ≥ 2.67 |
| C. A + embedded sigstore-go | No gh dependency for verification | ~40 modules, a TUF trust-root lifecycle, licence-table growth; gh is required for the download anyway |

**(d) Recommendation: B, with A as the floor.**
- **Effort:** M (about 300 lines plus tests).
- **Risk:** low. Today's behaviour only gets stricter, and a rejected artifact falls back to "build locally" with a reason.

Verification algorithm (shared by `index pull` and `scip pull`):

1. **Candidates.** `GET repos/{r}/actions/artifacts?name={prefix}{sha}`. Keep an artifact only if:
   - `name` matches exactly, `!expired`;
   - `workflow_run != null`;
   - `workflow_run.head_sha` equals `sha` (non-empty, fail closed: fixes `:664`);
   - `workflow_run.head_repository_id == workflow_run.repository_id` (no fork run).

   Decode the new fields into `ghArtifact` (`:391`).
2. **Run.** For each candidate, newest first: `GET repos/{r}/actions/runs/{workflow_run.id}` and require:
   - `status == "completed"` and `conclusion == "success"`;
   - `event` ∈ `pull.events` (default `push, schedule, workflow_dispatch`), never `pull_request`, `pull_request_target` or `workflow_run`;
   - `head_branch == default branch` (one `GET repos/{r}` for `default_branch`, cached), or ∈ `pull.branches`;
   - `path == pull.workflow` when configured. When not configured, accept any path but **print it and record it**: "from .github/workflows/x.yml run 123".

   The first candidate that passes wins. Every rejection is collected and printed if none passes ("artifact 456 rejected: event pull_request").
3. **Download** (`:681`). Compute SHA-256 of the zip while streaming:
   - if `artifact.digest` is non-null, it must equal `sha256:<hex>`;
   - if it is null (an artifact from before v4), record `digest: unavailable`.
4. **Attestation**, by `pull.attestation: auto|required|off` (default `auto`; flag `--require-attestation` sets `required`):
   - **gh probe:** `gh --version` ≥ 2.67.0 and `gh attestation verify --help` exits 0.
   - **Verify:**

     ```
     gh attestation verify <zip> -R <r> --signer-workflow <r>/<run.path> \
         --source-digest <sha> --source-ref refs/heads/<default> \
         --deny-self-hosted-runners --format json
     ```

     `--signer-workflow` uses the run's own path, or the pinned one. [unverified] `--source-digest` is matched against the commit SHA in the certificate; test it.
   - **Outcomes:**
     - Pass: provenance is `compiler-pulled+attested`.
     - Fails or none found: `required` refuses. `auto` warns and continues if steps 1-3 passed, with provenance `compiler-pulled`.
     - gh too old or lacking the subcommand: `required` refuses with "gh ≥ 2.67 needed for attestations (`gh upgrade`)". `auto` notes it once.
     - The attestations API returns 404 or "feature not available" (a private non-GHEC repo): `auto` is silent apart from the recorded provenance.
5. **Lookback.** Apply 1-4 per commit. Never skip an older commit's *rejected* artifact silently; the report lists them.
6. **Record** in the index meta, and per edge (B-M2) as `source`:
   - `{artifact_id, run_id, run_path, event, branch, attested: bool, gh_version}`.
   - `status` and MCP answers can then say "exact (pulled, run N, attested)".
7. **`action.yml`.** Add an `attest` input (`auto` default) after each upload:

   ```yaml
   uses: actions/attest@v4
   with:
     subject-name: graphlume-index-${{ github.sha }}.zip
     subject-digest: ${{ steps.up.outputs.artifact-digest }}
   ```

   Use `continue-on-error: true` when `attest: auto`. Document the two permissions the caller must grant. On a private non-GHEC repo the step warns and the upload still works. [unverified] Whether the zip GitHub serves on download is byte-identical to the digested blob. The `digest` field suggests it is; the test below proves it.
8. **`snapshot pull --from`.** Unchanged (user's own file), provenance `pulled-unverified`.

Verification tests:
- Unit tests with a fake gh covering each rejection:
  - empty `head_sha`;
  - fork id;
  - `event=pull_request`;
  - non-default branch;
  - `conclusion=failure`;
  - wrong path when pinned;
  - digest mismatch;
  - gh 2.60 with `required`.
- Integration, on the public repo:
  - a `push` run with `upload-index` and attest, then `graphlume index pull --require-attestation` passes;
  - a PR-from-fork run, then pull reports "rejected: fork".
- Download the artifact zip and compare `sha256sum` with `artifact.digest`. This closes the byte-identity [unverified].

(e) URLs:
- https://docs.github.com/en/rest/actions/artifacts
- https://docs.github.com/en/rest/actions/workflow-runs#get-a-workflow-run
- https://github.com/actions/upload-artifact
- https://github.com/actions/attest-build-provenance
- https://github.com/actions/attest
- https://docs.github.com/en/actions/concepts/security/artifact-attestations
- https://cli.github.com/manual/gh_attestation_verify
- https://github.com/cli/cli/releases/tag/v2.49.0
- https://www.tenable.com/cve/CVE-2025-25204
- https://github.com/sigstore/sigstore-go
- https://securitylab.github.com/resources/github-actions-preventing-pwn-requests/

---

## 2. Token in the URL path (`serve --http`)

**(a) Why we differed.** We agreed to close it "off loopback". F3 shows the documented risky case (ChatGPT via a tunnel) binds to loopback, so that guard would not fire.

**(b) Research**

Code:
- `serve_http.go:28-30`: `mcpPath`; a client "that cannot send an Authorization header uses mcpPath + "/" + token".
- `:252-253`: the path form is accepted in single-user mode.
- `:238-241`: refused in team mode.
- `:311`: the endpoint hint prints `…/mcp/<token>`.
- `:118-127`: there is a Host allowlist; `--allowed-host` adds tunnel names.
- `serve_team.go:38-41` gives the reason it is off for teams: "a token in a path is a token in that proxy's access log".

Docs:
- `docs/guides/coding-agents.md:103`: ChatGPT gets `https://<tunnel host>/mcp/<token>`.
- `:104`: Android Studio uses the header.

MCP spec (draft and 2025-11-25):
- Authorization is OPTIONAL, and STDIO implementations "SHOULD NOT follow this specification".
- When used, the client "MUST use the Authorization request header field", and "Access tokens MUST NOT be included in the URI query string".
- The transport section requires validating `Origin`, says servers "SHOULD bind only to localhost", and "SHOULD implement proper authentication".
- A path segment is not a query string, so it is not literally forbidden. But it defeats the reason for the rule: URLs are logged.

ChatGPT developer mode offers "OAuth, No Authentication, and Mixed". [unverified] No custom header field is documented. So the path token is the **only** non-OAuth protection available for ChatGPT, and that is exactly the case where the URL passes through:
- a tunnel provider;
- OpenAI's connector configuration;
- possibly their logs.

Clients that run on the same machine and launch processes can use stdio (`graphlume serve`) and need neither.

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Refuse the path form when `AllowRemote` or the bind is not loopback (A4) | One guard | Misses the tunnel case (F3) |
| B. Refuse the path form when the request's `Host` is not a loopback name (it came through an `--allowed-host`), or when `AllowRemote` | Catches tunnels and proxies; keeps loopback-only URL-only clients working | Breaks the documented ChatGPT recipe, so ChatGPT needs either OAuth (item 3) or an explicit opt-in |
| C. B + an explicit `--allow-path-token-remote` opt-in that prints a warning, plus a per-run random path token (rotated on every start, never `GRAPHLUME_MCP_TOKEN`) | Keeps ChatGPT usable today while making the risk explicit and bounding its lifetime | One more flag |

**(d) Recommendation: C.**
- **Effort:** S.
- **Risk:** low (behaviour change only for tunnel users, with a named flag).

Changes:
- In `newHTTPHandler`, treat `/mcp/<token>` as unauthorized when `!isLoopbackHost(r.Host) && !opts.AllowPathTokenRemote`. Answer 401 with a body that names the flag and the header form.
- With the opt-in:
  - use a separate random token for the path, not the bearer token;
  - log a warning at start;
  - never print the path form in the endpoint line (`:311`) unless the opt-in is set.
- Never log `r.URL.Path` for `/mcp/…` (today it is not logged; keep it that way with a test).
- Update `coding-agents.md:103` to the opt-in.
- Trigger for removing the path form entirely: ChatGPT (or another URL-only client) works with item 3's OAuth.

Verification test: table test over (Host = `127.0.0.1:7788`, `localhost`, `tunnel.example`) × (path token, bearer) × (opt-in on/off). Assert 200/401, and that the warning appears only with the opt-in.

(e) URLs:
- https://modelcontextprotocol.io/specification/draft/basic/authorization
- https://modelcontextprotocol.io/specification/2025-11-25/basic/transports
- https://developers.openai.com/api/docs/guides/developer-mode
- https://datatracker.ietf.org/doc/html/rfc6750#section-5.3

---

## 3. MCP OAuth 2.1 (deferred): minimal future design and trigger

**(a) Why deferred.** It is a large surface for a local-first tool. Item 2 now names a concrete trigger: header-less remote clients.

**(b) Research**

MCP authorization (draft; the `2026-07-28` example header):
- A protected MCP server "acts as an OAuth 2.1 resource server".
- MCP servers "MUST implement OAuth 2.0 Protected Resource Metadata (RFC9728)".
- 401 carries `WWW-Authenticate: Bearer resource_metadata="…/.well-known/oauth-protected-resource", scope="…"`.
- Servers "MUST validate that access tokens were issued specifically for them as the intended audience, according to RFC 8707 Section 2".
- Servers "MUST NOT accept or transit any other tokens" (no passthrough).
- 403 `insufficient_scope` for scope step-up.
- Dynamic Client Registration is now "deprecated", in favour of Client ID Metadata Documents. That is the authorization server's problem, not the resource server's.

Go libraries: `github.com/modelcontextprotocol/go-sdk v1.8.0` is **already a dependency** (`go.mod:11`) and ships:
- `auth.RequireBearerToken(verifier, &RequireBearerTokenOptions{ResourceMetadataURL, Scopes, ClockSkew})`;
- `auth.ProtectedResourceMetadataHandler(*oauthex.ProtectedResourceMetadata)`;
- `oauthex/audience.go`.

`github.com/golang-jwt/jwt/v5` is already in `go.sum`. JWKS fetching and caching would need either a small in-house fetcher or `coreos/go-oidc`. go-oidc is not in the graph. [unverified] Its transitive size was not measured.

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Resource server only, JWT access tokens validated locally against the IdP's JWKS (`iss`, `aud` = canonical server URI, `exp`, `scope`) | Smallest; the IdP does users, MFA and revocation; the go-sdk middleware does the 401/403 shape | JWT-only (opaque tokens need introspection) |
| B. A + RFC 7662 introspection for opaque tokens | Works with every IdP | One network call per request (cache by token hash and TTL); egress |
| C. GraphLume as its own authorization server | Works with no IdP | Large attack surface (login UI, PKCE, CIMD fetches, refresh tokens). **Reject.** |

**(d) Recommendation: A, then B when asked.**
- **Effort:** M.
- **Risk:** medium; needs a security review before shipping.

Trigger, any one of:
1. a supported team-server deployment;
2. a header-less remote client (ChatGPT) that users ask to use without the item-2 opt-in;
3. an enterprise asks for SSO-bound access.

Minimal design:
- **Flags:** `serve --http … --oauth-issuer https://idp.example.com --oauth-audience https://graphlume.example.com/mcp`.
  - `--oauth-scopes read` (default `graphlume:read`; `graphlume:write` reserved for B-M14).
  - Mutually exclusive with `--tokens-file`.
  - Refused on a non-HTTPS public base URL unless the Host is loopback.
- **Discovery:** serve `/.well-known/oauth-protected-resource` (and the path-suffixed variant RFC 9728 §3.1 defines for `/mcp`) with `{resource, authorization_servers:[issuer], scopes_supported, bearer_methods_supported:["header"]}`.
- **Verification:**
  - Fetch the IdP metadata once (RFC 8414 or OIDC discovery) and the JWKS, with a TTL and a refresh on unknown `kid`.
  - Validate signature, `iss`, `aud` (contains the canonical URI; strict string compare), `exp`/`nbf` (±60 s), and the scope.
  - Map `sub` to a principal, and the scope to the existing team scope server (`internal/mcp/scope.go`), so authorization reuses team mode.
- **Never** forward the token anywhere (no passthrough), never accept it in a path or query, and log only `sub` plus a token hash.
- **Egress:** this mode reaches the IdP. Add it to the item-9 inventory as opt-in.

Verification tests:
- Use a local test IdP (a Go test that signs JWTs with a generated key and serves JWKS on loopback).
- Cases:
  - wrong `aud` → 401;
  - expired → 401;
  - missing scope → 403 `insufficient_scope` with `resource_metadata`;
  - token in path → 401;
  - PRM document shape matches RFC 9728.
- Then a manual interop run with one real client (Claude or ChatGPT custom connector) against a dev IdP tenant.

(e) URLs:
- https://modelcontextprotocol.io/specification/draft/basic/authorization
- https://datatracker.ietf.org/doc/html/rfc9728
- https://www.rfc-editor.org/rfc/rfc8707.html
- https://datatracker.ietf.org/doc/html/rfc7662
- https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk/auth

---

## 4. SLSA L2 vs L3, and installer signature verification

**(a) Why we differed.** The review banned "L3" wording, which is correct for today. It did not price what L3 would take. The installer gap was agreed, but no design existed.

**(b) Research**

The release pipeline (`.github/workflows/release.yml`):
- `release` job (`:59-…`) builds with `contents: write` only (no `id-token`, so build steps cannot sign).
- `provenance` job (`:230-313`):
  - downloads the build artifact;
  - re-checks SHA256SUMS;
  - signs `SHA256SUMS` with keyless cosign (`--bundle dist/SHA256SUMS.sigstore.json`, `:291-297`);
  - attests archives and SBOMs with `actions/attest-build-provenance@v4` (`:300-313`).
- The provenance names `builder.id = https://github.com/sutrakam/graphlume/.github/workflows/release.yml@refs/tags/v1.0.0`; read back from the attestations API for v1.0.0.

SLSA v1.0:
- **L2** = hosted build + "Provenance is Authentic" (signed).
- **L3** adds:
  - "Provenance is Unforgeable" (the signing key is out of reach of user-defined build steps, and every field is generated or verified by the platform's control plane);
  - "Isolated" (builds cannot reach the signing secrets, no cross-build influence, an ephemeral environment, no cache poisoning).

GitHub:
- "Artifact attestations by itself provides SLSA v1.0 Build Level 2."
- "Reusable workflows can provide isolation between the build process and the calling workflow."
- The how-to: move the build into a reusable workflow that also attests, and verify with `--signer-workflow` (or `--signer-repo` when the reusable workflow lives in another repo).

slsa-github-generator:
- "This project is no longer actively maintained… we suggest GitHub artifact attestations".
- Its last release is v2.1.0 (2025-02).

The `actions/cache` angle:
- `setup-go` in `release` uses `cache: false` only in `provenance`.
- [unverified] Whether the `release` job restores a Go build cache, which SLSA L3 forbids unless it cannot change output. Check before claiming L3.

Installers:
- `install.sh:104-118` and `install.ps1:56-71` check only SHA256SUMS.
- The release ships `SHA256SUMS.sigstore.json` (present in the v1.0.0 assets).

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Stay L2, say "signed build provenance (SLSA Build L2)" | Zero work | Weaker claim |
| B. L3 via a reusable `build-release.yml` (`on: workflow_call`) that builds, checksums and attests in one job; `release.yml` calls it | GitHub-documented, maintained path; verifiers just change `--signer-workflow` | Restructure plus a careful cache audit; M effort |
| C. slsa-github-generator Go builder | Historic "L3 badge" | Unmaintained; consumers need slsa-verifier; **reject** |

**(d) Recommendation: A for launch, B as a post-launch item (M, low-medium risk).**

The B-move:
- Put the build steps from `release` plus `actions/attest` in `.github/workflows/build-release.yml`.
- Grant `id-token: write` / `attestations: write` there.
- Keep publication (`gh release upload`) in the caller.
- No `actions/cache` in the reusable workflow.
- Claim L3 only after an external reviewer agrees. The caveat is GitHub's own phrasing ("can provide isolation").

Installer design ("verify what you can, say what you didn't"):
1. After the SHA256SUMS match, as today, fetch `SHA256SUMS.sigstore.json`.
2. If `cosign` is on PATH:

   ```
   cosign verify-blob --bundle SHA256SUMS.sigstore.json \
     --certificate-identity "https://github.com/sutrakam/graphlume/.github/workflows/release.yml@refs/tags/${TAG}" \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com SHA256SUMS
   ```

   - `TAG` is the resolved tag. For `latest`, resolve the tag first from the redirect of `/releases/latest`.
   - This proves the checksum file came from the tagged release workflow, and the archive is bound to it by step 1.
   - This is exactly the pattern `release.yml:797-801` already uses for mcp-publisher.
3. Else, if `gh` ≥ 2.67 is installed **and** authenticated:

   ```
   gh attestation verify <archive> -R sutrakam/graphlume \
     --signer-workflow sutrakam/graphlume/.github/workflows/release.yml \
     --source-ref refs/tags/${TAG} --deny-self-hosted-runners
   ```

   F9 shows this passes.
4. Else print one line: `provenance not checked (install cosign or gh to check it); checksum OK`.
5. `GRAPHLUME_REQUIRE_PROVENANCE=1` (or `--require-provenance`) turns step 4 into an error. On a verification *failure* in step 2 or 3, always abort and delete the temp files.
6. `install.ps1`: the same logic (`Get-Command cosign` / `gh`).
7. The Action calls `install.sh`. Inside Actions, `gh` is present but unauthenticated in that step, so steps 2-3 skip unless the user sets `GH_TOKEN`. Offer an `install-verify` input that installs cosign through `sigstore/cosign-installer` (pinned by SHA, as release.yml does).

Verification tests:
- A shell test (bats or the existing `TestInstallersMatchTheReleaseWorkflow` style) with stub `cosign`/`gh` binaries:
  - pass → install;
  - fail → abort;
  - absent → warning line;
  - absent + require → exit 1.
- One real run in `weekly.yml` against the latest public release with real cosign.
- [unverified] Whether bundles from cosign-installer v4.1.4 (cosign v3) verify with cosign 2.x. Test both.

(e) URLs:
- https://slsa.dev/spec/v1.0/requirements
- https://docs.github.com/en/actions/concepts/security/artifact-attestations
- https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-and-reusable-workflows-to-achieve-slsa-v1-build-level-3
- https://github.com/slsa-framework/slsa-github-generator
- https://docs.sigstore.dev/cosign/verifying/verify/

---

## 5. THIRD_PARTY licence generation

**(a) Why we differed.** We agreed to generate from the binaries. The cause of the "unknown" rows and the MPL exposure were misattributed (F5, F6).

**(b) Research**

Generator:
- `internal/cli/thirdparty.go:41-44` runs `go list -m -json all`, the **whole module graph**, including test-only and unbuilt modules.
- `:128-144` resolves licences from the local module cache only, so a module never downloaded (because nothing builds it) comes out "unknown".
- CI (`ci.yml:52`, `licenses --check`) compares module rows only, not licences (`:146-150`), so the unknowns never fail anything.

Measured (CGO_ENABLED=0, darwin build):
- 67 linked modules versus 176 listed.
- 0 of the 31 unknowns are linked.
- Linked MPL: only the `filepath-securejoin` module, whose linked files are BSD-3-Clause (F5).
- `pgregory.net/rapid` (MPL-2.0) and `hashicorp/golang-lru/v2` (MPL-2.0) are not linked.
- The cgo variant (`*_cgo.tar.gz`, release assets) links tree-sitter grammars and must be measured separately.

go-licenses (`google/go-licenses`, Apache-2.0):
- Walks the packages of a build (`go-licenses report ./cmd/graphlume`), honouring `GOOS`/`GOARCH`/tags.
- Classifies with `google/licenseclassifier`.
- `check --allowed_licenses=…` / `--disallowed_types=…` fails on unknown or forbidden.
- `save` copies licence texts. For reciprocal licences (MPL) it copies the source as well.
- [unverified] It works at module granularity, so it would still flag securejoin as MPL, a conservative false positive. Its release cadence and Go 1.26 compatibility should be checked.

`go version -m <binary>`:
- Lists exactly the linked modules with versions and `h1:` sums.
- Works on cross-compiled binaries, needs no toolchain match, and is what the SBOM is based on.

CycloneDX:
- `scripts/release/sbom.sh` writes per-platform `.cdx.json`.
- [unverified] Whether it fills `components[].licenses`. If it does, THIRD_PARTY could be rendered from the SBOM, giving one source of truth.

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Keep `graphlume licenses`, but feed it `go version -m` of each release binary (union across targets, plus a separate cgo section), and `go mod download` those modules before resolving | Reuses the in-repo classifier and the existing `--check`; exact linked set; no new tool | A classifier you maintain yourself |
| B. go-licenses `report` + `check` per GOOS/GOARCH in the release job | Maintained classifier; `check` is the gate; `save` builds a notices bundle | A new tool in CI; module-granular MPL false positive; another pin to bump |
| C. Render from the CycloneDX SBOM | One source for SBOM and notices | Depends on the SBOM generator's licence detection |

**(d) Recommendation: A, with go-licenses `check` as a second opinion in the release job** (B as a gate, not the generator).
- **Effort:** S-M.
- **Risk:** low.

Steps:
- `graphlume licenses --from-binaries dist/graphlume_*` reads `debug/buildinfo` (stdlib `debug/buildinfo.ReadFile`; no exec needed).
- Rows carry a "targets" column (`all`, or `linux,darwin`) and a "cgo build only" section.
- Licence resolution: run `go mod download <mod>@<ver>` for each linked module first, in the release job (network is fine there), so nothing is "unknown" for lack of cache.
- **Gate:** the release fails on `unknown` or on a licence outside an allowlist:
  - `Apache-2.0, MIT, BSD-2-Clause, BSD-3-Clause, ISC, MPL-2.0 (notice), Unicode-3.0`;
  - each requiring an explicit decision.
- **MPL handling:** for any MPL module that is linked:
  - write a notice line ("Source: <module>@<version>, available at https://proxy.golang.org/…");
  - optionally file-level precision via SPDX headers of the linked packages' files (`go list -deps -f '{{.Dir}} {{.GoFiles}}'`), which would mark securejoin "BSD-3-Clause (linked files)".
- Ship `THIRD_PARTY.md` (or `THIRD_PARTY_NOTICES.txt` with full texts) inside every archive, plus a separate `NOTICE` for the container image (JDK GPLv2+CE, per §3.2-7).
- Fix the header claim at THIRD_PARTY.md:6.

Verification tests:
- A unit test: buildinfo of a test binary → expected rows.
- The CI gate: inject a fake module with `LicenseRef-unknown` and expect a failure.
- The release dry run (`workflow_dispatch` on a pre-release tag) produces a THIRD_PARTY with 0 unknowns.
- Diff it against `go-licenses report`.

(e) URLs:
- https://github.com/google/go-licenses
- https://pkg.go.dev/debug/buildinfo
- https://github.com/google/licenseclassifier
- https://www.mozilla.org/en-US/MPL/2.0/FAQ/
- https://cyclonedx.org/docs/1.6/json/#components_items_licenses

---

## 6. DCO with a private → public generated mirror

**(a) Why we differed.** We agreed on DCO, and the review proposed `git am` into private. F11 shows plain `git am` cannot apply import-path hunks, and the public history is one squashed commit.

**(b) Research**

- `scripts/publish.sh:45-67` rewrites `github.com/satyendrakumarsingh/graphlume` to `github.com/sutrakam/graphlume` in every text file.
- `:50-63` drops `publish-exclude.txt` paths (Studio, internal docs).
- Public `sutrakam/graphlume` has one commit (F11) and no DCO text yet (`.github/CONTRIBUTING.md` has no "Signed-off-by").

Copybara (`google/copybara`, Apache-2.0, active, latest `v20261123`) is built for exactly this:
- `git.github_pr_origin`;
- reversible `core.replace` with `core.reverse` (and `reversible_check` defaults to on for `CHANGE_REQUEST` mode);
- `authoring.pass_thru` ("Use the origin author as the author in the destination");
- `metadata.save_author` / `metadata.restore_author` (an `ORIGINAL_AUTHOR` label).
- Cost: Java/Bazel (or a container), plus learning its config language.
- It would also replace publish.sh's export with a declared, reversible transformation.

DCO enforcement:
- The `dcoapp/app` GitHub App (ISC, active, 351★) checks every PR commit for `Signed-off-by` matching the author.
- Lighter: a workflow step, `christophebedard/dco-check` (Apache-2.0, active) or a 10-line `git log --format=%(trailers)` check.
- `git am` keeps the patch's author and message (so the trailers too); the committer becomes the maintainer. `git am -s` appends the maintainer's own `Signed-off-by`, which is the Linux-kernel chain of custody.

Precedents (summary, [unverified] in detail):
- Abseil and TensorFlow accept GitHub PRs and import them through Copybara into Google's monorepo.
- Go accepts GitHub PRs through GerritBot into Gerrit.

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Accept the PR on public. A script `scripts/import-pr.sh <n>` runs `gh pr diff --patch` (or `format-patch`), sed-reverses the module path in the patch, then `git am -3 -s` into private. Next publish, check `publish.sh --compare` shows no drift. | Small, fits the existing tooling; keeps author and Signed-off-by | Hand-maintained reverse of a forward sed; fails on PRs touching excluded paths (these do not exist in public, so they cannot be touched) |
| B. Copybara: one config with an export workflow (private → public, SQUASH) and an import workflow (public PR → private, CHANGE_REQUEST, `authoring.pass_thru`, `core.reverse` of the path replace) | Reversibility is checked by the tool; industry precedent | Heavy runtime; rewrites how publishing works; big change before launch |
| C. Make public the source of truth for everything except the excluded paths (move Studio to a separate private module) | No mirror problem at all | Large restructure; the module-path difference must go first |

**(d) Recommendation: A for launch, B only if inbound volume grows.** Trigger for B: about 5 or more external PRs a month, or a second maintainer.
- **Effort:** S.
- **Risk:** low.

Specifics:
1. Add DCO text to CONTRIBUTING plus `dcoapp/app` on **public only**. A required check is a repo setting (an explicit maintainer action).
2. `import-pr.sh`:
   - fetch the patch;
   - `sed 's#sutrakam/graphlume#satyendrakumarsingh/graphlume#g'` on the patch;
   - refuse if the patch touches any `publish-exclude.txt` path;
   - `git am -3 -s`;
   - run `scripts/ci-local.sh`.
3. Public side: merge the PR there with "Rebase and merge" or a merge commit, so GitHub shows it merged and keeps the author. On the next export, `publish.sh --compare` should show no diff for those files; any diff is a reverse-rewrite bug.
4. The memory rule "only Satyendra Singh as commit author" is about the maintainer's own commits. Contributor commits keep their author. This is a written decision for §6-1.

Verification test: a fixture PR that edits a Go file with an import of `github.com/sutrakam/graphlume/internal/...`:
- `import-pr.sh` applies it cleanly to private, the author is preserved, two Signed-off-by lines are present;
- re-export, and `--compare` is empty.

(e) URLs:
- https://github.com/google/copybara/blob/master/docs/reference.md (sections `git.github_pr_origin`, `core.reverse`, `authoring.pass_thru`, `metadata.restore_author`)
- https://github.com/dcoapp/app
- https://developercertificate.org/
- https://git-scm.com/docs/git-am
- https://github.com/christophebedard/dco-check

---

## 7. GoReleaser migration and built-in S3 push (both rejected): confirm

**(a) Why rejected.** Churn, and new egress without signing.

**(b) Research**

- release.yml already does everything that matters:
  - build;
  - SHA256SUMS;
  - cosign bundle;
  - attestations;
  - CycloneDX SBOMs;
  - Homebrew, Scoop, npm, PyPI, VS Code, nfpm, AUR/Nix, OCI and the MCP registry jobs (`release.yml:360-806`).
- GoReleaser OSS (MIT) does include a `winget` publisher; only some installer types are Pro.
  - That is the one place it would save work (item 8). It does not outweigh re-validating 12 channels.
- [unverified] GoReleaser's attestation support goes through the same `actions/attest`, so there is no provenance gain.
- S3/OCI: `snapshot pack` already writes a tarball plus `.sha256` (`snapshot.go:32-62`), and `pull --from` verifies it.
  - Users can `aws s3 cp` or `oras push/pull` (ORAS, Apache-2.0, OCI artifacts, works with any OCI registry and with `cosign sign` on the digest).
  - A built-in pusher would need cloud SDKs (the AWS SDK is about 30+ modules) and credentials handling, and would add an egress path to the item-9 inventory.

**(c) Alternatives**
- A: keep both rejected (documented recipes).
- B: add `snapshot pack --oci-layout DIR`, writing an OCI image-layout directory (stdlib only) so `oras cp --from-oci-layout` pushes it. No network in GraphLume.
- C: migrate.

**(d) Recommendation: A, plus a docs page "moving snapshots" with tested `aws s3 cp` and `oras push` recipes. B only if users ask.**
- **Effort:** S (docs).
- **Risk:** none.

Verification: run the docs recipe in `weekly.yml` against a local `registry:2` container with `oras push`/`pull`, then `snapshot pull --from`.

(e) URLs:
- https://goreleaser.com/customization/winget/
- https://oras.land/docs/
- https://github.com/oras-project/oras

---

## 8. Winget release job

**(a) What was missing.** The review assumed `wingetcreate update` works. The package has never been submitted (F10).

**(b) Research**

- Manifests at `packaging/winget/*.yaml` (schema 1.28.0, zip + portable `graphlume.exe`).
- Updated by `scripts/release/update-manifests.sh:139-149`.
- The `InstallerUrl` still names the private owner (`satyendrakumarsingh`). publish.sh rewrites it on export, so check it on the public copy.

Tools:
- `wingetcreate` (microsoft/winget-create, MIT, v1.28.1.0 on 2026-11-11): `wingetcreate update <Id> -u <url> -v <ver> -t <PAT> --submit`. Windows only. A classic PAT, per its token doc.
- `Komac` (GPL-3.0; v2.17.2 on 2026-11-03): `komac update <Id> --version --urls --submit`, with `GITHUB_TOKEN` as a **classic PAT with `public_repo`**. The README says fine-grained tokens "fail to create the pull request". Runs on Linux.
- `vedantmgoyal9/winget-releaser` (AGPL-3.0, a wrapper on Komac, last release v2 in 2025-01).
- Using a GPL or AGPL tool in CI does not affect GraphLume's licence; it is not distributed.

All three only **update** an existing package. A first submission is a new-package PR reviewed by the winget-pkgs moderators.

**(c) Alternatives**

| Option | Strength | Weakness |
|---|---|---|
| A. Komac on `ubuntu-latest`, pinned by version and SHA-256 | Linux runner like the other jobs; active | A classic PAT secret (`WINGET_TOKEN`) with `public_repo` on a fork of winget-pkgs |
| B. wingetcreate on `windows-latest` | Microsoft-maintained | Windows runner; also a PAT |
| C. winget-releaser action | Least YAML | Third-party wrapper; release cadence slower than Komac |

**(d) Recommendation**
1. Submit the first version manually: `wingetcreate submit packaging/winget` or `komac new` from the maintainer's machine, after the 1.1.0 release.
2. Then add the job with option A:
   - `needs: release`;
   - skip with a notice if `WINGET_TOKEN` is unset (the pattern release.yml already uses for channels);
   - `komac update Sutrakam.GraphLume --version $V --urls <public zip url> --submit`.
- **Effort:** S.
- **Risk:** low.

Verification:
- First, `komac update … --dry-run` [unverified flag name] or run without `--submit` and inspect the generated manifest.
- `winget validate packaging/winget` in a `windows-latest` step.
- After the merge, `winget install Sutrakam.GraphLume` in `weekly.yml`'s Windows job (B-M11).

(e) URLs:
- https://github.com/microsoft/winget-create
- https://github.com/russellbanks/Komac
- https://github.com/vedantmgoyal9/winget-releaser
- https://github.com/microsoft/winget-pkgs

---

## 9. Zero-egress release gate

**(a) What was missing.** The script exists but is not a gate. Its detection is "a command printed a network error", so an attempt that fails silently and is swallowed passes.

**(b) Research**

`scripts/verify-zero-egress.sh` (150 lines):
- builds a linux binary and runs in Docker `--network none`;
- inside, refuses if any non-loopback interface is up (`:41-48`);
- sets `GOPROXY=off`;
- runs init / index / resolve / semantic / search / skeleton / verify / doctor / statusline / deps;
- greps the log for `dial tcp|no such host|…` (`:92-95`).
- It needs `--model-asset` (the semantic model) and Docker.
- No workflow calls it (grep of `.github/` is empty).

`GRAPHLUME_OFFLINE=1` already forbids downloads (`internal/security/restrict.go:16`, `internal/config/restrictions.go:19`).

Ways to observe attempts, not just failures:
- **`strace -f -e trace=connect,sendto,sendmsg`** inside the container: logs every socket connect, including ones the program swallows, and those of subprocesses (git, gh, npm). It needs `--cap-add SYS_PTRACE` [unverified on the current Docker default seccomp profile].
- **`unshare -rn`** (a user plus network namespace, no Docker): only `lo`. [unverified] Ubuntu 24.04 runners restrict unprivileged user namespaces through AppArmor, so Docker is the safer choice on GitHub runners.
- **A failing proxy** (`HTTPS_PROXY=http://127.0.0.1:9`): catches only clients that honour proxy env. Weak alone.
- **An in-process hook** (a test build tag that replaces `net.Dialer.Control` / `http.DefaultTransport`): misses subprocesses and direct `net.Dial`.

**(c) Alternatives**
- A: wire the existing script into a gate as is.
- B: A + strace connect logging, failing on any `connect(` whose family is `AF_INET`/`AF_INET6`. Loopback is allowed only for steps that start `serve`.
- C: in-process hooks.

**(d) Recommendation: B.**
- **Effort:** S-M.
- **Risk:** low. It might flake if a tool probes DNS at start; that is a real finding, not a flake.

Steps:
- Add a `zero-egress` job to `ci.yml` on `push` to main and to the release `verify` job:
  - build the model asset (`go run ./scripts/release/semanticmodel`), or cache it by digest;
  - `docker run --network none --cap-add SYS_PTRACE`;
  - wrap each `step` in `strace -f -qq -e trace=connect -o /out/strace.$n`;
  - fail if any trace line has `sa_family=AF_INET` / `AF_INET6` and is not `127.0.0.1`/`::1`.
- Publish the **egress inventory** (F8) beside it. Each row: path → trigger → opt-in → gated by `GRAPHLUME_OFFLINE`?
  - `indexers install` (download, npm, go, docker);
  - semantic model fetch;
  - `index pull` / `scip pull` (gh);
  - the OTLP exporter (`OTEL_EXPORTER_OTLP_*` env);
  - `serve --http` (inbound, `--allow-remote`);
  - item 3's IdP (future).
- Assert in a unit test that every inventory row's command honours `GRAPHLUME_OFFLINE=1` with a clear error.

Verification: a negative control. Add a temporary test step that runs `graphlume index pull` inside the container. The gate must fail on the strace line even though gh fails "quietly".

(e) URLs:
- https://man7.org/linux/man-pages/man1/strace.1.html
- https://man7.org/linux/man-pages/man1/unshare.1.html
- https://docs.docker.com/engine/network/drivers/none/
- https://docs.docker.com/engine/security/seccomp/

---

## 10. Competitor matrix and launch positioning

**(a) Why we differed.** The facts were right. The claims built on them were not: "GPL/AGPL block enterprise" and the unsourced weakness column.

**(b) Research (licence facts)**

GPL and AGPL:
- FSF GPL FAQ (InternalDistribution): copies made inside one organisation are not distribution; "the organization is just making the copies for itself".
- GPL does not require releasing modified versions.
- AGPL-3.0 §13 adds one duty: a **modified** version offered to users over a network must offer them its source.
- So **unmodified internal use of GPL or AGPL tools is unrestricted**. The real friction is corporate policy (many legal teams blanket-ban AGPL), not the licence text. That is a fair thing to say only as "many companies' policies restrict AGPL", with no implication about the law.

PolyForm Noncommercial 1.0.0 (GitNexus LICENSE):
- "Any noncommercial purpose is a permitted purpose".
- Personal uses are permitted "without any anticipated commercial application".
- Named noncommercial organisations (charities, education, government…) are permitted.
- **Internal use at a for-profit company is not a permitted purpose.** This is a genuine block, and the licence is not OSI-approved.

Precedents for responsible comparisons:
- ripgrep's README has both "Why should I use ripgrep?" and "**Why shouldn't I use ripgrep?**", and benchmarks link to full methodology.
- uv's BENCHMARKS.md opens with caveats (OS, filesystem, package set) and ships scripts to reproduce.
- Both name versions and hardware, and publish losing cases.

**(c) Alternatives**
- A: publish the matrix as marketing (reject).
- B: publish an anonymised, reproducible benchmark (`graphlume-bench`, §3.2-15), plus a factual "licence and deployment" table that names tools only on verifiable facts (licence SPDX, OSI-approved yes/no, date, link to LICENSE). No "weakness" column.
- C: no comparison at all, only GraphLume's own properties.

**(d) Recommendation: C for launch copy, B later.**
- **Effort:** S.
- **Risk:** reputational if done otherwise.

Launch copy states only what is checkable:
- compiler-proven edges marked separately;
- confidence-gated CI;
- signed releases with build provenance (SLSA Build L2) and SBOMs;
- local-only by default, with an egress inventory;
- Apache-2.0.

Add a "When not to use GraphLume" section (cold index 3-6× slower than tool A; BENCHMARKS.md).

Any licence row must read like this: "AGPL-3.0: unmodified internal use is permitted; a modified network service must offer source (AGPL §13)". Never "blocks enterprise". PolyForm-NC may be stated as "not licensed for commercial use".

Verification: a docs lint (a grep in CI) for banned phrases ("L3", "blocks enterprise", "< 1 ms", "sub-ms") outside `docs/rfc-review/`.

(e) URLs:
- https://www.gnu.org/licenses/gpl-faq.html#InternalDistribution
- https://www.gnu.org/licenses/agpl-3.0.html (§13)
- https://polyformproject.org/licenses/noncommercial/1.0.0
- https://opensource.org/licenses
- https://github.com/BurntSushi/ripgrep#why-shouldnt-i-use-ripgrep
- https://github.com/astral-sh/uv/blob/main/BENCHMARKS.md

---

## 11. Security disclosure

**(a) What was missing.** We had not checked the live setting or whether SECURITY.md's commands work.

**(b) Research**

- `.github/SECURITY.md`:
  - points at `/security/advisories/new` (correct; publish.sh rewrites the owner);
  - promises acknowledgement in 3 working days and assessment in 10.
- Private vulnerability reporting is enabled on the public repo (F12).

Defects:
1. The `gh attestation verify … --repo github.com/…` example fails (F7). The correct form is in F9.
2. The egress paragraph is false (F8). It also says `serve` is "loopback-only", but `--allow-remote` exists.
3. It does not mention the cosign bundle or `cosign verify-blob`.
4. There is no fix-time target and no CVE statement (GitHub can issue CVEs for advisories in public repos).
5. It does not say which versions are supported after 1.1.0 ("latest release" is fine; keep it).

**(c) Alternatives**
- A: patch SECURITY.md.
- B: A + `docs/operations/verifying-a-release.md` as the single source, linked from SECURITY.md and README.
- C: add `security.txt`. N/A: there is no website.

**(d) Recommendation: B.**
- **Effort:** S.
- **Risk:** none.

Text changes:
- Replace the verify block with the F9 command and the cosign `verify-blob` command (identity `https://github.com/sutrakam/graphlume/.github/workflows/release.yml@refs/tags/vX.Y.Z`).
- Replace the egress paragraph with a link to the item-9 inventory.
- Add "We aim to release a fix for high/critical issues within 30 days of confirmation and request a CVE through GitHub's advisory". The number is the maintainer's choice (§6).

Verification test: a CI test that extracts every fenced `gh attestation verify` / `cosign verify-blob` command from SECURITY.md and the verifying guide, and runs it against the latest public release in `weekly.yml`. It would have caught F7.

(e) URLs:
- https://docs.github.com/en/code-security/security-advisories/working-with-repository-security-advisories/configuring-private-vulnerability-reporting-for-a-repository
- https://docs.github.com/en/code-security/security-advisories/working-with-repository-security-advisories/publishing-a-repository-security-advisory

---

## Summary table

| # | Item | Recommendation | Effort | Risk |
|---|---|---|---|---|
| 1 | Pulled proof | Run-metadata floor (fork, event, branch, path, success, digest) + `gh attestation verify` in `auto`; `required` opt-in only (F1) | M | Low |
| 2 | Token in path | Refuse when `Host` is non-loopback (catches tunnels), explicit opt-in with a separate rotating path token | S | Low |
| 3 | OAuth | Resource-server-only with go-sdk `auth` + JWKS; trigger = team server or header-less remote client | M | Medium |
| 4 | SLSA / installers | Say L2; L3 later via a reusable build workflow (not slsa-github-generator); installers verify cosign → gh → warn | S (installer), M (L3) | Low |
| 5 | THIRD_PARTY | Generate from buildinfo of release binaries, `go mod download` first, allowlist gate, go-licenses as cross-check | S-M | Low |
| 6 | DCO / mirror | DCO app on public + `import-pr.sh` (reverse path sed, `git am -3 -s`); Copybara only at volume | S | Low |
| 7 | GoReleaser / S3 | Keep rejected; docs recipes for `aws s3 cp` / `oras` | S | None |
| 8 | Winget | Manual first submission, then Komac on Linux with a classic PAT | S | Low |
| 9 | Zero-egress | Gate the existing script in CI and release, add strace connect logging, publish the inventory | S-M | Low |
| 10 | Positioning | No competitor matrix at launch; factual licence statements; "when not to use" | S | — |
| 11 | Disclosure | Fix the broken verify command and the false egress claim; add a fix-time target | S | None |
