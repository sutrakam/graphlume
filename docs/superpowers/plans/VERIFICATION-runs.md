# Cross-platform verification runs

Recorded 2026-12-03 on dev (darwin/amd64 host, Go 1.26.11, Docker golang:1.26.11).

## Compile and vet (CGO_ENABLED=0)

`go build ./... && go vet ./...` (vet also compiles every test binary) is clean for
linux/amd64, linux/arm64, windows/amd64, windows/arm64, darwin/amd64. These are the
release targets named in .github/workflows/release.yml (the cgo_parser linux builds
need a C toolchain and are built only in CI).

## Linux (Docker, golang:1.26.11 linux/arm64, read-only source mount, GOCACHE volume)

    docker run --rm -v "$PWD":/src:ro -v gl-gocache:/cache -e GOCACHE=/cache/build \
      -e GOMODCACHE=/cache/mod -e GOFLAGS=-buildvcs=false -w /src golang:1.26.11 \
      sh -c 'CGO_ENABLED=1 go test -race -count=1 ./internal/ticket ./internal/lockfile \
      ./internal/lease ./internal/store ./internal/config ./internal/auditfile \
      ./internal/governor ./internal/sched ./internal/acquire/fs ./internal/hashcache \
      ./internal/security'

The store test TestConfigureProcessBeforeFirstOpen asserts the linux branch
(ofd=true fdatasync=true notes=0) in a child process.

Result: all eleven packages pass under -race (store 69s, others under 4s).

## Windows (needs a Windows runner)

Not runnable on this machine (no Windows, no wine). Reviewed against the Win32 docs:

- internal/lockfile/lock_windows.go: LockFileEx, one byte at offset 0, EXCLUSIVE|FAIL_IMMEDIATELY,
  ERROR_LOCK_VIOLATION maps to ErrLocked: correct. Defect found and fixed: os.OpenFile opens
  without FILE_SHARE_DELETE, so internal/ticket's rename of a held lock file (and a holder's
  own remove) would fail with ERROR_SHARING_VIOLATION. Files are now opened by openShared
  (CreateFile with FILE_SHARE_READ|WRITE|DELETE). Test: lock_windows_test.go.
- internal/security/secretfile_windows.go: GetNamedSecurityInfo (owner + DACL), SDDL judged by
  checkSecretSDDL, which is plain string work and is unit-tested on every OS. The API call
  itself is untested.
- internal/acquire/fs/ctime_windows.go: FileIdBothDirectoryRestartInfo then FileIdBothDirectoryInfo,
  ERROR_NO_MORE_FILES ends the walk; parseDirInfo offsets (ChangeTime 32, FileNameLength 60,
  FileName 104) match FILE_ID_BOTH_DIR_INFO and are unit-tested everywhere.
- internal/hashcache has no Windows stat file (stat_other.go applies).

Commands to run on Windows or a windows-latest GitHub Actions job:

    go test -count=1 ./internal/lockfile ./internal/ticket ./internal/lease
    go test -count=1 -run 'TestDirChangeTimesOnWindows|TestParseDirInfo' ./internal/acquire/fs
    go test -count=1 ./internal/security ./internal/hashcache ./internal/auditfile ./internal/config
    go test -count=1 ./internal/store ./internal/sched ./internal/governor

Expected on Windows: TestHeldLockFileCanBeRenamedAndRemoved and the ticket tests pass;
store's process test expects ofd=false fdatasync=false notes=2 there.

## install.ps1

Parsed with [System.Management.Automation.Language.Parser]::ParseFile in
mcr.microsoft.com/powershell:lts-ubuntu-22.04 (PowerShell 7.4.7, linux/amd64 under emulation):
942 tokens, 0 parse errors. This is a syntax check only; install.ps1 has not been executed on Windows.

## W5 T21: adjacency cache, before and after (2026-12-03)

Only the taint walk reads edges through EdgesFrom and EdgesInto, so the measurement replays that
read pattern: a walk of three levels from a definition, one EdgesInto per frontier with the
EXPOSES and CALLS kinds, as internal/taint/load.go does. A session is 40 walks seeded from 15 of the
400 most-called definitions of the run (an agent re-asking about what it is working on), on a
fresh cache each of 5 repetitions; "before" calls the SQL read directly (the old code path),
"after" calls the public EdgesInto. Both return the same edges (37,487 and 9,282 rows). In-process
timings of the registry call, so they exclude the ~100 ms process start-up the CLI adds; the cache
is per process and gives a one-shot CLI call nothing. Indexes were built with `graphlume init
--index` on a `git archive` of this repository at HEAD (119,636 edges) and on a copy of
modelcontextprotocol/go-sdk v1.9.0 (16,379 edges), under a scratch HOME. Throwaway test, not committed.

| Repo | Session p50 before | Session p50 after | Single walk, before | cold | warm | Cache after a session |
|---|---|---|---|---|---|---|
| graphlume (119,636 edges) | 240.3 ms | 89.6 ms | 19.4 ms | 18.8 ms | 3.0 ms | 3,228 entries, 2.9 MiB |
| go-sdk 1.9.0 (16,379 edges) | 61.7 ms | 20.7 ms | 1.85 ms | 1.70 ms | 0.13 ms | 524 entries, 0.5 MiB |

A walk from a definition with one or two callers (random seeds) went from 15.6 to 8.4 ms and 15.0 to
9.9 ms per 40-walk session: the one-probe sequence check is a large part of what is left. A cold
read costs what it did (within noise); only a repeated read gains. The walk tools other than taint
do not read edges through this path, so their latency is unchanged (see
docs/rfc-review/decisions/read-path.md).

