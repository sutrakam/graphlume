# Jenkins

This recipe runs GraphLume from a declarative pipeline on each pull request
build. It refreshes the index, checks the change against its base with
`verify`, and gates on the `pr-impact` verdict. Each step's exit code decides
whether the stage fails, as listed in [Exit codes](../../CLI.md#exit-codes).
The copyable pipeline is
[`examples/ci/Jenkinsfile`](../../../examples/ci/Jenkinsfile).

## Commands and what fails the build

| Step | Command | Exit code that fails the build |
|---|---|---|
| Index | `graphlume index` | 3 (no index, corrupt index, I/O) |
| Verify | `graphlume --json verify --base origin/main` | 1 (`fail`: a FACT was found), 3 (`unverified`: nothing to check) |
| Impact | `graphlume pr-impact --base origin/main --verify verify.json` | 1 (`BLOCK`) |

`pr-impact` exits 0 for `REVIEW` and `APPROVE`. Use `--fail-on-leads` on
`verify` to also fail on leads only.

## Setup

- Fetch the base branch into the workspace (`origin/main`), otherwise
  `--base origin/main` cannot resolve.
- Keep the `.graphlume` index directory in a workspace cache so
  `graphlume index` stays incremental.
- Archive `pr-impact.md` so the verdict is readable after the build.
