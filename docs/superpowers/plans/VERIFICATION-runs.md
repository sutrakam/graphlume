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


## W6 T19: go/types export-data cache (before and after)

Built to the user's instruction despite the T18 measurement (dependency loading 30-31% of the
check, under the plan's 40% rule). No config flag, no environment switch: the cache is always
used and falls back to the uncached check when its directory cannot be read or written.

Method: `scripts/bench/gotypestrace` built from HEAD (before) and from the working tree (after),
one process per run, a fresh HOME so the cache starts empty, CPU time from bash `time`. The
machine was under load (load average 17-22 from other agents), so wall times are noisy; user
CPU is the figure to read. "after" run 1 is the cold run (it also writes); runs 2-4 are warm.

| repo | deps | before user CPU | after cold | after warm | warm peak heap (before) |
|---|---|---|---|---|---|
| testify v1.12.1 (10 pkgs) | 198 | 1.36-1.42 s | 1.66 s | 0.70-0.73 s (-50%) | 15-18 MB (40-52 MB) |
| graphlume @ HEAD (142 pkgs) | 625 | 8.95-9.31 s | 9.31 s | 6.61-6.81 s (-27%) | 220 MB (312-379 MB) |

sys CPU is unchanged (3.0 s on graphlume): a key needs every dependency file read and hashed, so
the directory scan and file reads are the floor the cache cannot remove. Wall time on graphlume
(11.9-15.3 s before, 12.9-14.8 s warm) did not separate from noise under that load. The gain is
real in CPU and memory, small in wall time.

Differential proof (`TestExportCacheMatchesTheUncachedCheckOnThisRepository`, a frozen copy of
this repository's sources, 625 dependencies, 622 cached packages): facts, implementations, type
errors and every stat except timings and cache counters are DeepEqual between uncached, cold
and warm. The same comparison runs on the fixture, under an overlay, per GOOS, per build tag,
with cgo on, after a dependency version change, after an in-place file edit, and after a change
two packages below.

## W2 T21: per-row inserts without per-call context overhead (2026-12-04)

The earlier measurement ("under the 5% rule, skip") ran the benchmark under
context.Background(), whose Done() is nil, so database/sql had nothing to arm and
the change could not show. A real index run passes a context that can be cancelled.
bench_test.go's writeBenchRun now uses one, and writer_bench_test.go adds
BenchmarkWriterSink (row inserts only, on-disk WAL store).

Change: Writer keeps rowCtx = context.WithoutCancel(ctx), set when a batch
transaction opens, and runs every per-row insert (files, symbols, edges, text,
references, imports) through Writer.exec under it. No flag or setting. A cancelled
run still stops: the transaction began under the caller's context, so database/sql
rolls it back on cancel, the next insert fails with an error wrapping the context's
error, and rotate/Flush still check the context at each batch boundary.

Method: test binaries built from the same tree with and without the change, run
interleaved on a loaded machine (load average about 18, so wall times are noisy and
only paired runs are compared). Benchmark shape: 500 files, 50,000 symbols,
100,000 edges.

    go test -c -o old.test ./internal/registry   # writer.go, references.go stashed
    go test -c -o new.test ./internal/registry
    for i in 1..6: old.test then new.test -test.bench IndexRunMemory -test.benchtime 2x -test.benchmem

IndexRunMemory (cancellable context), six interleaved pairs:

| | ns/op (mean) | rows/s (mean) | B/op | allocs/op |
|---|---|---|---|---|
| before | 7.37 s | 20,400 | 463.9 MB | 13,071,800 |
| after | 6.45 s | 23,300 | 426.0 MB | 12,465,300 |

About 12.5% less time, 4.6% fewer allocations, 8% fewer bytes. Every pair favoured
the new code (7.37/6.53, 7.46/6.63, 7.56/6.08, 7.34/6.34, 7.03/6.47, 7.49/6.65 s).

BenchmarkWriterSink on disk, five interleaved pairs, sink-ms/op old then new:
6088/5545, 5644/5004, 4471/4224, 7052/4742, 4959/5200. Median 5644 to 5004 (about
11% less); four of five pairs favour the change, the last is within the noise.

Tests (internal/registry/writer_rowctx_test.go): content digest (OracleDigest) is
identical for batch sizes 1, 7 and one transaction; replay after an abandoned,
reclaimed run equals a clean run; cancel mid-batch stops at the next row with an
error wrapping context.Canceled and keeps only committed batches; an already
cancelled context writes nothing; empty writer flushes and closes; a constraint
error inside a file savepoint rolls back that file only; without a savepoint it
dooms the batch and nothing of it is committed.

## Incremental engine verification (2026-12-04)

Closes the "run the whole suite under each engine" and master-plan hard gate 1 (history
replay on at least three real repositories) gaps. Everything below ran on `dev` with the
fixes of the commits named at the end. Read-only on the real repositories: each was cloned
(`git clone --no-hardlinks`) into a scratch directory and replayed from the clone, with
`HOME` pointed at an empty scratch directory (nothing under `~/.graphlume` was read or
written). Machine load average was 15 to 20 on 14 cores for most runs, so times are noisy.

### Whole suites under each engine

    GRAPHLUME_TEST_ENGINE=v1 go test -race -timeout 60m ./internal/pipeline    ok 1310 s
    GRAPHLUME_TEST_ENGINE=v2 go test -race -timeout 60m ./internal/pipeline    ok 1358 s
    GRAPHLUME_TEST_ENGINE=v2 go test -race ./internal/registry ./internal/store ./internal/resolve/...
                                                                               ok (7 packages)

The first pass over the same packages, before the fixes below, was also green under both
engines (v1 pipeline 1116 s, v2 pipeline 839 s): the suite does not exercise any of the three
divergences that real histories found.

### History replay (scripts/oracle-replay.sh, TestOracleGitReplay: typed and plain tier per step)

First-parent commits, oldest first; "steps" is commits minus one; every step is compared with
full indexes of that commit and shrunk on divergence.

| Repository (language) | Commits | Steps | Engine | Result |
|---|---|---|---|---|
| tcp-server (Java, Maven) | a73fadfb12..4c3412f2e4 | 38 | v1 | PASS, 126 s |
| tcp-server | same | 38 | v2 | PASS, 138 s |
| aegisdb (Rust workspace) | eb71c7c0ce..c87ca88b14 | 43 | v1 | PASS, 984 s |
| aegisdb | same | 43 | v2 | PASS, 966 s |
| portofolio (Astro, TypeScript, SQL seeds) | 41ee3e7841..c2b41b84c0 | 79 | v1 | PASS, 762 s |
| portofolio | same | 79 | v2 | PASS, 690 s |
| graphlume (Go, this repository) | 6a81ac49c4..fee08afaca | 12 | v1 | PASS, 4271 s |
| graphlume | same | 12 | v2 | PASS, 4219 s |
| graphlume, wider window | 336f20d8cc..fee08afaca | 29 | v1, v2 | 24 steps read before the 120 m timeout stopped the run; step 4 (typed) is the known gap below, step 18 was fixed |

### Divergences found, and what became of each

All three were found on the first replay of a real history, were present under both engines,
and were shrunk to a single changed path (the replay's own ddmin), then to a few lines.

1. tcp-server step 8 (and four more): adding or editing a README lost the file's backticked
   mentions. The incremental path wrote a file's own references and never its doc mentions
   (`documents` references, which the full path writes in `WriteFile`). Fixed in
   `writeIncrementalReferences`. Test: `TestIncrementalWritesDocMentionReferences`.
2. aegisdb step 16 and portofolio steps 47 and 48: a file added through the incremental path
   was recorded differently from the full walk. A binary file (screenshots) was read, hashed and
   called "no grammar" instead of "skipped, binary, no hash"; an oversized file (a 6 MB seed)
   lost its detection method. Fixed in `reindexOne` (`fs.IsBinaryHead` is the walk's own NUL
   sniff). Tests: `TestIncrementalRecordsABinaryFileAsTheFullWalkDoes`,
   `TestIncrementalRecordsAnOversizedFileAsTheFullWalkDoes`.
3. graphlume step 18 (both tiers): a DOCUMENTS edge outlived the mention becoming ambiguous.
   `resolverEdgeKinds` omitted DOCUMENTS, so resetting a re-resolved file kept the doc's old
   edge (and its file-level pseudo symbol) when a second heading of the same name appeared in
   another file. Fixed by adding it. Test:
   `TestIncrementalRebindsADocMentionWhenAHeadingNameStopsBeingUnique`.

Not fixed, recorded as a known gap (owner W5, `oracle_gaps_test.go`): graphlume step 4, typed
tier only. That commit left `internal/pipeline/incremental.go` unparseable. The full type check
skips a package with an unparseable file, so calls into it stay as the resolver bound them;
the incremental pass keeps the compiler's proof of such a call in an unchanged file of another
package (about 1,000 rows, all of them upgrades the full index lacks, none a loss). Reproducer:
the `go-types-syntax-error` history in `TestOracleHistories` (`GRAPHLUME_ORACLE_STRICT=1` fails
it until the gap is closed). Whether the right answer is to demote those edges or to keep the
last good proof is a decision, not a one-line fix, and is left to W5.

The regression tests fail without their fix and pass under v1 and v2 (checked by reverting each
change alone).

### W5 T2 follow-up: the reflection test does fail

`SignatureOf` in `internal/registry/reresolve.go` was changed locally to drop
`RefImpl: s.RefImpl`; `go test ./internal/registry -run 'TestSignatureOfCopiesEveryFlag|TestSymbolSignature'`
then reported `FAIL TestSignatureOfCopiesEveryFlag` (SignatureOf and the stored row disagree on
RefImpl). The change was reverted (`git diff` empty) and the three tests pass again.

## Resolve-before-publish: write-lock hold and publish latency, before and after (2026-12-04)

Binary before: dev at 1c2be00 (index publishes, then `resolve` binds). Binary after: the same plus the deletion of
the publish-then-bind path. Each run: `git archive HEAD` of the repository into a scratch directory, scratch
`GRAPHLUME_CONFIG_HOME`, `GRAPHLUME_OFFLINE=1`; `init`, a first `index`, then the measured `index --full`
(publishes over an existing revision) followed by `resolve --accuracy fast --no-scip`. A probe thread in
another process polls every 5 ms: `BEGIN IMMEDIATE` with a zero busy timeout (a failure means another writer holds
the write lock; the longest unbroken streak is the write-lock hold another writer would wait out), the newest
committed run id and its count of pending references. Three repetitions each; one machine, not idle-controlled.
The throwaway script is not committed. (`GRAPHLUME_TXSTATS` was tried first and records only 3-8 transactions per
run here, too few to say anything.)

| Repository (files) | Variant | `index --full` wall | `resolve` wall | Longest write-lock hold during `index` | Revision visible at | Time a reader could see it unbound |
|---|---|---|---|---|---|---|
| portofolio (724) | before | 6.1-6.7 s | 1.75 s | 1.60-1.74 s | at the end of `index` (6.0-6.6 s) | 0.67-0.69 s sampled, until `resolve` finished (about 2 s) |
| portofolio (724) | after | 7.7-7.9 s | 1.2 s | 1.53-1.57 s | at the end of `index` (7.6-7.8 s) | 0 |
| graphlume (4,098) | before | 53.3-54.9 s | 8.4-9.0 s | 4.6-7.5 s | at the end of `index` (52.6-54.2 s) | 5.9-6.1 s sampled |
| graphlume (4,098) | after | 62.5-64.7 s | 2.2-2.3 s | 6.2-6.6 s | at the end of `index` (61.6-63.8 s) | 0 |

Reading: binding moves from after the publish to before it. `index` takes 1.3-1.6 s (portofolio, 20%) and 9-10 s
(graphlume, 17%) longer; the `resolve` that follows is about 0.55 s and 6.3 s shorter, so index plus resolve
is 9.0 s against 8.3 s (portofolio, +9%) and 66.4 s against 62.5 s (graphlume, +6%). The cost of the user running
a redundant `resolve` after `index` is left in the "after" figures. The longest write-lock hold during `index` is
inside the before range for graphlume (the before runs varied 4.6 to 7.5 s) and 0.1 s lower for portofolio: the
binding passes write in short transactions and the publish transaction is unchanged, so the hold does not grow.
What changes for a reader is that the unbound window (a published revision that answers `callers` with nothing) is
gone. Readers see the new revision a little later (end of a longer `index`), never half-bound.

## Calibration, Java part (2026-12-04)

Binary: dev build (`go build -o /tmp/graphlume-cal ./cmd/graphlume`). The Java repositories of `scripts/bench/calibrate/corpus.json` were
re-resolved with `resolve --accuracy exact --allow-repo-build` (the flag was passed for these five only, on disposable clones in a scratch
work directory; scip-java copies the tree again before it runs Maven). HOME and GRAPHLUME_CONFIG_HOME pointed into the scratch directory;
scip-java 0.14.1 was installed there by `graphlume indexers install --yes --allow-repo-build` (pinned digest). The other 15 repositories
were not re-run: their evidence files from the 2026-12-03 run were reused, and `table` regenerated `table_gen.go` from all 20. The host
JDK is Temurin 25; gson was run again under the installed JDK 17 (`JAVA_HOME`) because it gave no truth under 25.

| Repository | Outcome | Heuristic edges | Correct | Wrong | Unadjudicable |
|---|---|---|---|---|---|
| spring-petclinic | compiler truth (scip-java, 12 s) | 389 | 42 | 2 | 345 |
| gson | compiler truth under JDK 17 (partial: modules `test-jpms` and `test-shrinker` could not resolve the unbuilt `gson:2.15.1-SNAPSHOT` artifact offline; under JDK 25 no truth at all) | 11,130 | 1,096 | 110 | 9,924 |
| junit4 | compiler truth (scip-java, 91 s) | 6,538 | 813 | 54 | 5,671 |
| javapoet | no truth: Maven compile fails with `bad class file: /modules/java.base/java/io/IOException.class` under JDK 25, 21 and 17 (JDK 8 cannot run scip-java: class file 61) | 2,851 | 0 | 0 | 2,851 |
| commons-lang | no truth: scip-java reports "No SCIP shards found" (JDK 25 and 17) | 42,131 | 0 | 0 | 42,131 |

A Docker run (`accuracy.indexers.containers: [java]`) was tried for the three failing repositories; the pinned `sourcegraph/scip-java`
image pull had not finished after 38 minutes and was stopped, so no container result exists.

Table result (corpus hash `b087bd2c6b04`, the corpus notes were rewritten): 66 cells, 10 calibrated, 36 held, 20 uncalibrated, 0 tier changes.
Only the Java rows changed; every non-Java cell is identical. Java stays held in all 9 cells because 3 repositories is below the
5-repository floor (and most cells are under the 30% coverage floor):

| Java rule | Claimed tier | n | Repositories | Coverage | Precision | Cluster LB |
|---|---|---|---|---|---|---|
| enclosing_type | high | 1,097 | 3 | 0.116 | 1.000 | 1.000 |
| stated_type | high | 728 | 3 | 0.043 | 1.000 | 1.000 |
| unknown | high | 48 | 3 | 0.035 | 1.000 | 1.000 |
| named_type | high | 41 | 2 | 0.002 | 1.000 | 1.000 |
| only_member | low | 16 | 3 | 0.011 | 1.000 | 1.000 |
| named_after_type | high | 5 | 2 | 0.088 | 1.000 | 1.000 |
| static_import | high | 4 | 1 | 0.002 | 1.000 | 1.000 |
| constructs | high | 178 | 3 | 0.022 | 0.067 | 0.009 |

(`constructs` is the one Java rule whose high claim the compiler contradicts.)
To calibrate Java the two non-building repositories need to build under scip-java (a working container image or a different pinned
repository), or the repository floor has to change.

### Java part, second pass: javapoet and commons-lang replaced (2026-12-04)

The 5-repository floor was kept. javapoet and commons-lang never produced compiler truth, so they were replaced with public Java
repositories that do build under scip-java here. Method: shallow clone at a release tag, record the full SHA from `git rev-parse HEAD`,
`resolve --accuracy exact --allow-repo-build` on that disposable copy (the flag for these Java repositories only; the heuristic side is a
second untouched copy resolved with `--accuracy fast --no-scip`), JDK 17 as `JAVA_HOME`, same scratch HOME and scip-java 0.14.1.
Budget was 8 candidates; the search stopped when two built.

| Candidate | Pin | Outcome |
|---|---|---|
| apache/commons-collections | `rel/commons-collections-4.5.0` (7f7fb024) | no truth: scip-java "No SCIP shards found", same as commons-lang (the Apache commons build is not indexable by scip-java here) |
| jhy/jsoup | `jsoup-1.24.1` (5e3c2843106967cba8ac1b12e6f821518fb2f5d2, MIT) | KEPT: compiler truth, 105 files, 5,716 calls proven, 184 s |
| qos-ch/slf4j | `v_2.0.20` (58d80a4fe8f2e811707fcfba4d292b5d62fc2fe9, MIT) | KEPT, partial: 12 modules indexed (154 files, 975 calls proven); the `integration` module fails in an Ant step and is skipped |
| mybatis/mybatis-3 | `mybatis-3.5.19` (ee0d4f48) | started, then stopped (still running after the other two had built); no result |

commons-io, commons-codec and jackson-core were considered and not run once two candidates had built (4 of the 8-candidate budget was used).

| Repository | Heuristic edges | Correct | Wrong | Unadjudicable |
|---|---|---|---|---|
| jsoup | 17,934 | 2,362 | 75 | 15,497 |
| slf4j | 2,404 | 277 | 76 | 2,051 |

Final Java corpus: spring-petclinic, gson, junit4, jsoup, slf4j. Table result (corpus hash `a2f7b9dd718a`): 66 cells, 11 calibrated,
35 held, 20 uncalibrated, 0 tier changes. Only Java rows changed:

| Java rule | Claimed tier | Status | n | Repos | Coverage | Precision | Cluster LB |
|---|---|---|---|---|---|---|---|
| enclosing_type | high | calibrated (was held) | 2,070 | 5 | 0.348 | 0.981 | 0.938 |
| stated_type | high | held (coverage) | 2,171 | 5 | 0.133 | 0.999 | 0.998 |
| unknown | high | held (coverage) | 207 | 5 | 0.120 | 0.990 | 0.897 |
| named_after_type | high | held | 33 | 3 | 0.180 | 0.939 | 0.931 |
| named_type | high | held | 56 | 4 | 0.010 | 1.000 | 1.000 |
| static_import | high | held | 43 | 2 | 0.025 | 1.000 | 1.000 |
| enclosing_scope | high | held | 2 | 1 | 0.200 | 1.000 | 1.000 |
| only_member | low | held | 28 | 5 | 0.026 | 1.000 | 1.000 |
| only_type | low | held | 11 | 1 | 0.026 | 1.000 | 0.803 (Wilson) |
| constructs | high | held | 286 | 5 | 0.052 | 0.052 | 0.007 |

`constructs` is a real finding: the resolver tags it high and the compiler agrees on about 5% (15 of 286), over 5 repositories. It is
held only because coverage (0.05) is under the 30% floor, not because the evidence is thin on precision; it is the rule to demote or fix
in the resolver. The remaining holds are coverage (compiler truth adjudicates only part of the resolver's edges) and repository counts for rules rare in Java.
`scripts/bench/calibrate/run.sh` now passes `--allow-repo-build` for corpus repositories whose language is java, and says so in its header.

### Corrected: INSTANTIATES adjudication (2026-12-04)

The Java `constructs` finding above (0.052 precision) and the low Python tiers were a measurement artefact in
`scripts/bench/calibrate/adjudicate.go`, not resolver faults (decision record `docs/rfc-review/decisions/java-constructs.md`). The
INSTANTIATES branch demanded the compiler's callee be `<class>.<name>`, but the compiler import records the class symbol itself, so
identical answers were scored Wrong. The rule is now: Correct when a truth callee on the line has the edge's class name and is the class
or its same-named constructor symbol; Wrong when a same-named callee has a different FQN; otherwise unadjudicable (a method of the class,
or an unrelated call, on the same line says nothing about the construction). Language-blind.

Method: `adjudicate` re-run offline for all 20 corpus repositories from the existing `h/` and `c/` indexes (no builds, no network), then
`calibrate table`. The pre-fix evidence reproduced the committed table byte for byte, and the edge lists are identical before and after;
only INSTANTIATES verdicts moved: Wrong to Correct for Python 1,551, Go 66, TypeScript 192 and Java 266; Wrong to unadjudicable for
TypeScript 12 and Java 5; Correct to unadjudicable for Java 15.

Table result: 66 cells, 11 calibrated, 35 held, 20 uncalibrated, 2 tier changes.

| Cell | Before (n, repos, precision, LB, tier, status) | After |
|---|---|---|
| python imported_by_name | 866, 5, 0.476, 0.404, low, calibrated | 866, 5, 1.000, 1.000, high, calibrated |
| python same_file | 1,110, 5, 0.706, 0.604, medium, calibrated | 1,110, 5, 0.985, 0.981, high, calibrated |
| python qualified_package | 1,310, 3, 0.437, 0.282, high, held | 1,310, 3, 1.000, 1.000, high, held (repo floor) |
| python re_exported | 65, 2, 0.369, 0.317, high, held | 65, 2, 1.000, 1.000, high, held (repo floor) |
| python unknown | 1,359, 5, 0.994, 0.988, high, calibrated | 1,359, 5, 0.999, 0.998, high, calibrated |
| typescript same_file | 3,037, 5, 0.964, 0.956, high, calibrated | 3,025, 5, 1.000, 1.000, high, calibrated |
| typescript imported_by_name | 3,028, 5, 0.971, 0.956, high, calibrated | 3,028, 5, 1.000, 1.000, high, calibrated |
| go same_file | 1,532, 5, 0.985, 0.964, high, calibrated | 1,532, 5, 1.000, 1.000, high, calibrated |
| go same_package | 1,302, 5, 0.985, 0.954, high, calibrated | 1,302, 5, 0.992, 0.972, high, calibrated |
| java constructs | 286, 5, 0.052, 0.007, high, held | 266, 5, 1.000, 1.000, high, held (coverage 0.048 under the 30% floor) |

Other rows changed only marginally or not at all (see `git diff` of `internal/calibration/table_gen.go`). No resolver, edge or extractver
change; users' indexes are unaffected.

