# GitLab CI

This recipe runs GraphLume on a merge request: it refreshes the index, checks
the change against its base with `verify`, and posts the `pr-impact` verdict.
The job's pass or fail is the exit code of each command, as listed in
[Exit codes](../../CLI.md#exit-codes). The copyable pipeline is
[`examples/ci/gitlab-ci.yml`](../../../examples/ci/gitlab-ci.yml).

## Commands and what fails the job

| Step | Command | Exit code that fails the job |
|---|---|---|
| Index | `graphlume index` | 3 (no index, corrupt index, I/O) |
| Verify | `graphlume --json verify --base origin/main` | 1 (`fail`: a FACT was found), 3 (`unverified`: nothing to check) |
| Impact | `graphlume pr-impact --base origin/main --verify verify.json` | 1 (`BLOCK`) |

`verify` with `--fail-on-leads` also fails on leads only. `pr-impact` exits 0
for `REVIEW` and `APPROVE`, so a `REVIEW` verdict is reported but does not
block the merge request.

## Setup

- Use a clone deep enough to contain the base branch: set
  `GIT_DEPTH: 0` (or fetch `origin/main`) so `--base origin/main` resolves.
- Cache the index directory between runs to keep `graphlume index`
  incremental.
- Store the verdict Markdown as an artifact (`pr-impact.md`), not only in the
  job log.
