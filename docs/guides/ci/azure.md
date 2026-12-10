# Azure Pipelines

This recipe runs GraphLume on each pull request build. It refreshes the index,
checks the change against its base with `verify`, and gates on the
`pr-impact` verdict. A step's exit code fails the job, as listed in
[Exit codes](../../CLI.md#exit-codes). The copyable pipeline is
[`examples/ci/azure-pipelines.yml`](../../../examples/ci/azure-pipelines.yml).

## Commands and what fails the job

| Step | Command | Exit code that fails the job |
|---|---|---|
| Index | `graphlume index` | 3 (no index, corrupt index, I/O) |
| Verify | `graphlume --json verify --base origin/main` | 1 (`fail`: a FACT was found), 3 (`unverified`: nothing to check) |
| Impact | `graphlume pr-impact --base origin/main --verify verify.json` | 1 (`BLOCK`) |

`pr-impact` exits 0 for `REVIEW` and `APPROVE`. Add `--fail-on-leads` to
`verify` to also fail on leads only.

## Setup

- Check out with full history (`fetchDepth: 0`) so `origin/main` resolves.
- Cache the `.graphlume` index directory so `graphlume index` stays
  incremental.
- Publish `pr-impact.md` as a build artifact so the verdict is kept with the
  build.
