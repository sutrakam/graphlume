# CI/CD change-safety gates

GraphLume checks a pull request in CI: what the change reaches, whether it breaks
the architecture and policy declared in `.graphlume.yml`, and where the index is
blind. It reports the result as a pull-request comment and as SARIF for code
scanning, and can fail the check.

---

## 1. GitHub Actions Workflow (`graphlume-gate.yml`)

Add `.github/workflows/graphlume-gate.yml` to your repository (the same file is in [docs/examples/graphlume-gate.yml](../examples/graphlume-gate.yml)):

```yaml
name: GraphLume

on:
  pull_request:
    branches: [main]

permissions:
  contents: read
  pull-requests: write
  security-events: write

concurrency:
  group: graphlume-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  change-safety:
    runs-on: ubuntu-latest
    timeout-minutes: 20
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: sutrakam/graphlume@v1
        with:
          fail-on: high
      - uses: github/codeql-action/upload-sarif@v4
        if: always() && github.event.pull_request.head.repo.full_name == github.repository
        with:
          sarif_file: graphlume-out/graphlume.sarif
          category: graphlume
```

---

The action indexes the pull request, imports compiler facts where it can,
runs `verify` and `hotspots` over the change, posts one sticky comment with the
blast radius and the change checks, and writes
`graphlume-out/graphlume.sarif`. `fetch-depth: 0` is required: the gate compares
against the base branch and reads history. Its inputs (`fail-on`, `version`,
`accuracy`, `comment-pr`, `sarif-out`, `pr-report-out`, `upload-index`, `upload-scip`,
`upload-evidence`, `cross-pr`) are listed
in the [user guide](../USER_GUIDE.md#13-gate-pull-requests-in-ci) and in
[`action.yml`](../../action.yml).

---

## 2. SARIF and the pull-request comment

`graphlume report` turns other commands' `--json` output into the two artefacts
CI needs:

```bash
graphlume --json blindspots > blindspots.json
graphlume --json arch > arch.json
graphlume report sarif --blindspots blindspots.json --arch arch.json --out graphlume.sarif

graphlume --json impact --base origin/main --head HEAD > impact.json
graphlume --json verify --base origin/main > verify.json
graphlume --json hotspots > hotspots.json
graphlume report pr --impact impact.json --verify verify.json --hotspots hotspots.json \
  --blindspots blindspots.json --arch arch.json --out comment.md
```

The SARIF run holds blind spots and architecture violations, each at its file
and line, so code scanning annotates them on the pull request. The comment
carries a sticky marker, so a later run updates it rather than adding another.

With `--verify`, the comment states what the change does, as raw factors and
never as a score:

- **broken callers**, counted by the confidence of the call (`exact`,
  `high`, `medium`), each with FACT or LEAD and its call site;
- **new database writes** and **new configuration key names** (names only:
  no value is read);
- **untested changed symbols**, with the file's commit count when it is a
  hotspot, and the **changed hotspots** (commits, size, symbols, inbound
  relationships) when `--hotspots` is given;
- **policy violations** and **credential files** in the change;
- **tests to run**: the smallest commands for the tests the index found
  reaching the changed definitions, each labelled with the signal that found
  them;
- what was **not checked**, and why.

`verify` exits 1 on a fact and 2 when nothing could be verified; the action
records its report either way and leaves the gate to `fail-on`. The comment is
rendered from the JSON files alone, deterministically: the same inputs give
the same bytes. Every table is bounded and the whole comment is capped below
GitHub's limit, and nothing in it comes from a network, a service or a model.

### Overlapping pull requests (`cross-pr`, off by default)

With `cross-pr: true`, the comment also names the other open pull requests
that change the same symbols as this one, or their direct callers and callees
(exact and high edges only), in one short section:

```
#### Overlapping pull requests

- Overlaps with #123 (alice): ChargeCard changed in both
- Overlaps with #130 (bob): changes Checkout, a caller of Refund
```

Each run writes and uploads its own `pr-impact` evidence; the action then
lists the newest 20 other open pull requests, downloads the
`graphlume-evidence-<sha>` artifact of each one's newest run, and compares the
files with [`graphlume overlap`](../CLI.md#overlap). Pull requests without
evidence are skipped, the search stops after 2 minutes, and only the JSON is
read: nothing from another pull request is run. Any failure prints one notice
and skips the section; the job does not fail. The step reads the token, so it
is skipped for a fork's pull request, and it needs one more read permission:

```yaml
name: GraphLume
on:
  pull_request:
    branches: [main]

permissions:
  contents: read
  pull-requests: write
  security-events: write
  actions: read # cross-pr reads other runs' evidence artifacts

jobs:
  change-safety:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: sutrakam/graphlume@v1
        with:
          cross-pr: true
```

Overlaps are found between pull requests whose runs both had `cross-pr` (or
`upload-evidence`) on, so turn it on for the whole repository.

---

## 3. Security of the workflow

- **Trigger on `pull_request`.** Never run GraphLume from a
  `pull_request_target` workflow that checks out the pull request's head:
  that trigger runs with the base repository's write token and secrets, and
  GraphLume indexes (and with `accuracy: auto` runs indexers over) whatever is
  checked out. On `pull_request`, a fork's pull request gets a read-only token
  and no secrets.
- **Least privilege.** Grant `contents: read`, `pull-requests: write` (the
  comment) and `security-events: write` (SARIF), and nothing else; add
  `actions: read` only when `cross-pr` is on.
- **The token is used for the comment only.** The action reads `github-token`
  in one step, the one that posts or updates the sticky comment, and skips
  that step for a fork's pull request. With `cross-pr: true` a second step
  reads it, read-only, to list open pull requests and download their evidence;
  it is skipped for a fork's pull request too. Every other step works on the
  checkout and `graphlume-out/`.

A test in the GraphLume repository
(`TestActionNeverUsesPullRequestTargetWithPRCheckout`) holds `action.yml`, its
workflows, `docs/examples` and every workflow in the docs to these rules, and
the workflows are checked with `actionlint`.

---

## 4. Any other CI system

The same check is one command, with no GitHub-specific parts:

```bash
graphlume init && graphlume index && graphlume resolve
graphlume ci check --base origin/main --format sarif --out graphlume.sarif --fail-on-violations
```

`ci check` writes `markdown`, `sarif` or `json`. With `--fail-on-violations` it
exits 2 when an architecture rule or an error-severity rule of the `policy:`
block is broken (see `graphlume policy explain`). `arch --fail-on <severity>`
and `blindspots --fail-on <severity>` gate on one check each.

---

## 5. Share the index the gate builds

On `push` runs, set `upload-index: true`. The action uploads the verified index
as the artifact `graphlume-index-<commit sha>`, and developers and agents fetch
it with `graphlume index pull` instead of indexing locally.

A workflow that uploads should also attest, so `graphlume index pull` can
verify where the download came from (`gh attestation verify`, on public
repositories and GitHub Enterprise Cloud). Run it on `push` only, never on a
pull request, and grant the two attestation permissions:

```yaml
name: GraphLume index

on:
  push:
    branches: [main]

permissions:
  contents: read
  id-token: write
  attestations: write

jobs:
  index:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: sutrakam/graphlume@v1
        with:
          fail-on: none
          upload-index: true
          upload-scip: true
```

On a private repository without GitHub Enterprise Cloud the attest steps warn
and the upload still works; `index pull` then checks the run instead (event,
branch, workflow, digest) and records the index as "not attested".

Set `upload-scip: true` as well to share the compiler indexes: the action uploads
`.graphlume/scip` as `graphlume-scip-<commit sha>`, and `graphlume scip pull`
imports them on a laptop for every file that is unchanged since CI built them,
by content hash. A file edited since is left out, never described by CI's
positions; an index none of whose files is unchanged reports `stale_artifact`.
When a project's files all match and the indexer version is the same, the next
`resolve` uses CI's index instead of running the indexer.
