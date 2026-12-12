# GitLab CI

This recipe runs GraphLume on a merge request. It installs a pinned release, refreshes
the index, checks the change against its base with `verify`, and gates on the
`pr-impact` verdict. Each exit code is listed in
[Exit codes](../../CLI.md#exit-codes). The copyable pipeline is
[`examples/ci/gitlab-ci.yml`](../../../examples/ci/gitlab-ci.yml).

## Commands and what fails the job

| Step | Command | Exit code |
|---|---|---|
| Index | `graphlume index` | 3 (no index, corrupt index, I/O) fails the job |
| Verify | `graphlume --json verify --base origin/main` | 1 (`fail`: a FACT was found), 3 (`unverified`: nothing to check) |
| Impact | `graphlume pr-impact --base origin/main --verify graphlume-out/verify.json` | 1 (`BLOCK`) |

`verify`'s exit code is caught, not left to end the job: its report is
written either way, so `pr-impact` always runs, reads it and writes
`graphlume-out/pr-impact.md`. The step then fails with `pr-impact`'s exit code
when the verdict is `BLOCK`, and otherwise with `verify`'s, so a fact or an
unverified change still fails the job after the verdict is kept. A
`verify.json` that holds no report (an error, not a disposition) is dropped and
`pr-impact` runs without it, as the GitHub Action does. `pr-impact` exits 0
for `REVIEW` and `APPROVE`; `--fail-on-leads` on `verify` also fails on leads
only.

## Setup

- Install GraphLume first: stock images do not ship it, and a missing binary
  fails with 127, not with a code in the table above. The example pipes the
  release's install script, pinned to a tag (`GRAPHLUME_VERSION`), to `sh`;
  the script always checks the release's SHA-256 before installing. Where the
  runner has no network, unpack the release archive you carried over instead
  ([verifying a release](../../operations/verifying-a-release.md)).
- Run `graphlume init` before `graphlume index`: a fresh clone has no index,
  and `init` leaves an existing (cached) one alone.
- Reports go to `graphlume-out/`, listed in `.git/info/exclude` so `verify`
  does not count them as part of the change.
- Use a clone deep enough to contain the base branch: `GIT_DEPTH: 0` and a
  fetch of `origin/main`, so `--base origin/main` resolves.
- Cache the `.graphlume/` index directory between runs (`cache:` in the
  example) to keep `graphlume index` incremental.
- Keep `graphlume-out/` (the verdict Markdown and the verify report) as an
  artifact with `when: always`, so it is there when the job fails.
