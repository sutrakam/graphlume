# W2: SQLite upgrade, storage and write-path atomicity

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move GraphLume to a current modernc.org/sqlite, make every index write atomic per file and per publish, give the single writer its own connection, bound the WAL and the longest transactions, and shrink the indexes, without changing any answer the index gives.

**Architecture:** All changes stay inside the one-database, one-writer model (`internal/store`, `internal/registry`, `internal/pipeline`, `internal/cli`). The store gains a dedicated one-connection writer pool (`_txlock=immediate`) next to the reader pool. Write paths that were split over several transactions (`ApplyFile`, staged compiler proof, `RefreshRunStats`, `MarkRuledOut`/`MarkInstalledCopy`) become one transaction each. Publishing becomes a short flip followed by chunked reclaim. One checksummed migration (`0008_storage_indexes.sql`) carries the index changes, the empty-source trigger and the proof staging table; the later FTS slimming takes the next free number. Every behaviour a user can notice is behind a user-config key under `storage:`, off for one release (README M18).

**Tech Stack:** Go 1.26 (toolchain go1.26.11), `modernc.org/sqlite` v1.56.0 → **v1.63.0** with `modernc.org/libc` v1.74.4 → **v1.80.1**, SQLite 3.53.3 → **3.54.1**, `golang.org/x/sys` (already direct), cobra, yaml.v3.

---

## Upstream facts checked (2026-12-02)

Checked with `gh api repos/modernc-org/sqlite/...` on 2026-12-02.

| Fact | Source |
|---|---|
| Tags on the GitHub mirror: v1.57.0 … v1.64.0. **v1.64.1 is in `CHANGELOG.md` (dated 2026-12-02) but not tagged on the mirror yet.** | `gh api repos/modernc-org/sqlite/tags` |
| v1.64.0 was released 2026-12-01, one day ago, and already has a follow-up (v1.64.1). v1.63.0 was released 2026-11-22. | `CHANGELOG.md@master` |
| `go.mod` of v1.62.0, v1.63.0 and v1.64.0 all pin `modernc.org/libc v1.80.1` and `go 1.26.0`. | `gh api repos/modernc-org/sqlite/contents/go.mod?ref=<tag>` |
| **Target chosen: v1.63.0 + libc v1.80.1.** It is the newest release with no follow-up fix series and at least 10 days of exposure, and it carries `OFDLocking` (v1.58.0) and `Fdatasync` (v1.62.0). Bump to v1.64.x in a later one-line task once v1.64.x is ≥ 2 weeks old. | as above |
| `func OFDLocking(on bool) (prev bool, err error)`, `func OFDLockingEnabled() bool`, `ErrOFDLockingTooLate`, `ErrOFDLockingUnavailable`. Linux only. Must be called before the first database lock in the process. Covers the database-file locks only; the `-shm` locks stay POSIX. Env alternative `MODERNC_SQLITE_OFD_LOCK=1`. | `ofd.go@v1.63.0` |
| `func Fdatasync(on bool) (prev bool, err error)`, `func FdatasyncEnabled() bool`, `ErrFdatasyncUnavailable`. Honoured on Linux, FreeBSD, illumos, NetBSD; no-op success on OpenBSD; `ErrFdatasyncUnavailable` on macOS and Windows. May be changed at any time. | `fdatasync.go@v1.63.0` |

**Behaviour changes v1.57.0 → v1.63.0 that this repo can observe, and the test that catches each:**

| Version | Change | Risk here | Caught by |
|---|---|---|---|
| v1.57.0 | `SQLITE-LICENSE` renamed `LICENSE-SQLITE` | `THIRD_PARTY.md` generation | Task 1 step `licenses --check` |
| v1.58.0 | SQLite 3.53.4; OFD opt-in | none until Task 2 | Task 2 tests |
| v1.59.0 | libc v1.75.7 (native memcpy etc. on Linux) | performance only | W0 baseline compare |
| v1.60.0 | Go 1.26 required; `-shm` fault returns `SQLITE_IOERR_IN_PAGE` instead of crashing | none (go 1.26.0 already) | full suite |
| v1.61.0 | **SQLite 3.54.1**; busy waits and `BeginTx`/`PrepareContext` now stop on context cancel | planner changes; cancelled contexts return ctx errors sooner | W0 EQP golden, W0 digest, `TestSQLiteIs3541OrNewer` |
| v1.61.1 | prepared statements no longer re-prepared each run (regression of 1.61.0 fixed); `Tx.Commit`/`Rows.Next`/`Rows.Close` stop waiting on ctx done | statement-reuse cost | W0 baseline (sink time) |
| v1.62.0 | libc v1.80.1; `Fdatasync` | none until Task 2 | Task 2 tests |
| v1.63.0 | connections opened `SQLITE_OPEN_NOMUTEX`; **empty BLOB scans as `[]byte{}`, not nil** | code comparing a scanned BLOB with nil | `TestEmptyBlobScansAsEmptyNotNil`; audit of `internal/registry/depout.go:152-201` (uses `len(b)`, safe) |
| v1.64.0 (not taken) | statements finalized on connection Close; `SQLITE_PREPARE_PERSISTENT` for `Prepare` | only code using driver interfaces directly; GraphLume does not (`grep -rn '"modernc.org/sqlite' internal` finds only the blank import in `internal/store/sqlite.go`) | n/a |

---

## Corrections to the review

1. **Target version.** The assignment named v1.64.1 as too new; v1.64.0 (2026-12-01) is equally new and already has a fix release. This plan pins **v1.63.0**. The "statements finalized on Close" change is v1.64.0 and is not taken; it does not affect GraphLume, which uses only `database/sql`.
2. **`Fdatasync` platforms.** README §2.7 H2 says "Linux/BSD". Upstream: Linux, FreeBSD, illumos, NetBSD (OpenBSD silently fsync). **OFD covers only the database file; `-shm` locks stay POSIX** (upstream `ofd.go` doc), so the `os.Open` lint ban (W1) is still needed on every platform.
3. **A6 "otherwise open `mode=ro` and fail with a clear error" breaks shipped, tested behaviour.** `TestReadOnlyIndexCanBeQueried` (`internal/cli/index_safety_test.go:231`) requires a 0555 directory on a writable volume to stay queryable, and that needs `immutable=1` (SQLite cannot create `-shm` there). Task 10 keeps `immutable=1` for that case but decides it without writing anything: a read-only mount (`statvfs`/volume flags) or a directory this process may not write (`access(2)` with `W_OK`), and never when a `-wal` holds data. The `.rc-write-probe-*` file goes.
4. **A4 "Move `RefreshRunStats` inside its transaction".** `computeBindingFigures` (`internal/registry/answers.go:427`) runs five scans concurrently on pooled connections; a `*sql.Tx` would serialise them on one connection and, on the one-connection in-memory store, deadlock. Task 6 takes the write lock first (`BEGIN IMMEDIATE` on the writer pool), then computes on the reader pool (no other writer can commit while the lock is held, so the figures are those of the committed state the transaction writes against), and computes on the transaction itself only when there is no separate writer pool.
5. **Edge index merge needs no hint rewrite for src/dst.** README §2.8 step 3 says "rewrite the 25 hint sites". If the merged indexes keep the names `idx_edges_src`/`idx_edges_dst` with the new column order `(src_id, kind, index_run_id)`/`(dst_id, kind, index_run_id)`, the 21 static hints and `internal/graph/neighbours.go:162-164` stay textually valid; only `idx_edges_conf` (1 site, `internal/registry/filelinks.go:55`) must change. The 3 `idx_edges_evidence` hints are untouched. One query shape changes plan: `internal/graph/hubprune.go:196-198` (`percentileQuery`, a whole-run scan with no `src_id`/`dst_id` term); Task 15 measures it before the merge is kept.
6. **Line numbers moved.** `incremental.go:444-470` in the review is `internal/pipeline/incremental.go:447-467` in the working tree, which carries uncommitted scaling work (master plan pre-flight D1). Every line number below is against the working tree of 2026-12-02 **with that work present**.
7. **F2 (index swap under live readers) is W1's** ("reader reopen after index swap", master plan W1 row), not this plan's.
8. **Staged proof cannot reuse `CoveredReferences`.** `Proof.Apply` (`internal/resolve/scipimport/proof.go:306-457`) reads `compiler_coverage` after writing it (`CoveredReferences`, `CoveredLanguages`). Staging the coverage means the read side must come from the in-memory coverage set (Task 18 adds `ReferencesInPaths` and `LanguagesOfPaths`).
9. **FTS slimming cannot compress inside a SQL migration.** SQLite has no SQL-level deflate here (`storage.md` §4). Task 20's `file_text` table carries a `codec` column: the migration copies text as-is (codec 0); new writes are flate-compressed (codec 1). It takes the next migration number after 0008, because it is the "later" item and must not hold 0008 back.
10. **`CommitRun` already risks `SQLITE_BUSY_SNAPSHOT`.** It opens a deferred transaction and reads before it writes (`internal/registry/registry.go:242-262`); the writer pool in Task 4 removes that class of failure everywhere in `internal/registry`.

---

## Long write transactions and where each is cut

| Transaction | Today | Cut by |
|---|---|---|
| `CommitRun` deletes the previous run | one tx over every page of the old run (`registry.go:359-363`) | Task 17 (flip + ≤200 ms chunked reclaim) |
| FTS `optimize` after every commit | rewrites ~184 MB through the WAL (`analyze.go:32-33`) | Task 13 |
| Writer batches | 1,000 rows (`DefaultBatchSize`) | already bounded |
| `ResetFileResolutions`, `ResetHeuristicResolutions` | run-wide | **W4** (`resolve_queue`, A5), not here |
| Proof apply | several txs, not atomic | Task 18 (atomic, one short tx) |
| Reader pin (F3) | unconfirmed | Task 19 (after W0 watchdog + maintainer D2) |

---

## File map

| File | Tasks | Responsibility |
|---|---|---|
| `go.mod`, `go.sum`, `THIRD_PARTY.md`, `internal/store/upgrade_regression_test.go` (new) | 1 | dependency pins and their regression tests |
| `internal/config/storage.go` (new), `internal/config/storage_test.go` (new) | 2, 12, 16, 17 | the user-config `storage:` block and its validation |
| `internal/config/config.go` | 2, 16 | `UserConfig.Storage`, `Config.Storage`, `applyUser`, `Validate` |
| `internal/store/process.go` (new), `internal/store/process_test.go` (new), `internal/cli/storage_process.go` (new) | 2 | process-wide OFD / fdatasync / checkpoint_fullfsync |
| `internal/cli/root.go` | 2, 12 | `Execute` applies process settings; `Global.resolveBeforePublish` |
| `internal/store/sqlite.go` | 2, 3, 4, 10, 13, 16 | DSN, writer pool, read-only open, idle recycle, writer autocheckpoint |
| `internal/store/pragma_test.go` | 3 | journal_size_limit test |
| `internal/store/writerpool_test.go` (new) | 4 | writer pool tests |
| `internal/registry/*.go` (every `BeginTx(ctx, nil)` site) | 4 | writes through `BeginWrite` |
| `internal/cli/commands.go`, `scip.go`, `init.go`, `setup.go`, `writer_locks_test.go` (new) | 5, 13 | `reindex.lock` in unlocked writers; vacuum runs FTS optimize |
| `internal/registry/runstats.go`, `answers.go`, `compilerproof.go`, `runstats_tx_test.go` (new), `internal/resolve/scipimport/proof.go` | 6, 18 | stats under the write lock; verdicts in one tx; staged proof |
| `internal/registry/replace.go`, `replace_hash_test.go` (new in 7, deleted in 9) | 7, 8, 9 | hash stop-gap, then `replaceFileTx` |
| `internal/pipeline/incremental.go`, `internal/pipeline/incremental_atomic_test.go` (new) | 7, 9 | per-file write block |
| `internal/registry/applyfile.go` (new), `applyfile_test.go` (new), `dataaccess.go`, `clientcalls.go`, `infra.go`, `resolve_write.go`, `generated.go`, `schemacolumns.go`, `references.go` | 8 | tx-scoped per-file writes, `ApplyFile`, `FileTx` |
| `internal/store/rofs_unix.go`, `rofs_windows.go`, `rofs_other.go`, `rofs_test.go` (all new) | 10 | read-only location without a probe |
| `internal/registry/registry.go`, `commit_deferred_test.go` (new) | 11, 17 | `CommitRun`: deferred-schema assert, prepare/flip split, chunked `ReclaimAbandoned` |
| `internal/cli/index.go`, `internal/cli/watch.go`, `resolve_staging.go` (new), `resolve_before_publish_test.go` (new), `watch_bulk_test.go`, `bulk_checkpoint_test.go` (new) | 12, 16, 17 | full-build order: restore → bind → checkpoint → publish → reclaim |
| `internal/registry/analyze.go`, `analyze_test.go` (new), `internal/store/recycle_test.go` (new), `internal/cli/resolve.go` | 13 | no per-commit optimize; stats on every connection |
| `internal/registry/hierarchy.go`, `valueuse.go`, `subtypedecl.go`, `refshint_test.go` (new) | 14 | hints off `idx_refs_run_name` |
| `internal/store/migrations/0008_storage_indexes.sql` (new), `internal/store/storage_indexes_schema_test.go` (new), `internal/registry/bulkload.go`, `filelinks.go`, `filelinks_test.go`, `callgraph_test.go`, `internal/capability/captest/synthetic.go`, `internal/graph/bench_test.go` | 15 | schema v8 |
| `internal/store/compact.go`, `internal/store/autocheckpoint_test.go` (new) | 16 | exported checkpoint, writer autocheckpoint |
| `internal/registry/reclaim.go` (new), `reclaim_test.go` (new) | 17 | flip + chunked reclaim |
| `internal/registry/stagedproof.go` (new), `stagedproof_test.go` (new), `withdraw.go` | 18 | staged proof |
| `.golangci.yml`, `internal/registry/writer.go`, `writer_age_test.go` (new), `internal/store/walsoak_test.go` (new), files the linters flag | 19 | write-tx age bound, cursor hygiene, WAL soak |
| `internal/store/migrations/0009_file_text.sql` (new), `internal/registry/filetext.go` (new), the eight read sites | 20 | contentless FTS + compressed text |
| `internal/registry/writer.go`, `writer_bench_test.go` (new) | 21 | per-row `WithoutCancel` (conditional) |
| `docs/user-manual.md` | 2, 12, 16, 17 | every new `storage.*` key |

**New user-config keys (all `~/.config/graphlume/config.yml`, none in `.graphlume.yml`, all off by default for one release):**

| Key | Default | Task |
|---|---|---|
| `storage.ofd_locking` (env `GRAPHLUME_SQLITE_OFD_LOCK`) | `false` | 2 |
| `storage.fdatasync` (env `GRAPHLUME_SQLITE_FDATASYNC`) | `false` | 2 |
| `storage.checkpoint_fullfsync` | `false` | 2 |
| `storage.resolve_before_publish` | `false` (`watch` bulk pass always on) | 12 |
| `storage.bulk_checkpoint` | `auto` | 16 |
| `storage.publish` | `atomic` | 17 |

## Dependency order

```
Task 1 (upgrade, alone) ── Depends on: W0 EXPLAIN-plan golden test, W0 extended digest, W0 doctor --baseline
 ├─ Task 2 (OFD / fdatasync / fullfsync)
 ├─ Task 10 (read-only open without a probe)
 ├─ Task 14 (hints off idx_refs_run_name; W0 EQP golden)
 └─ Task 3 (journal_size_limit)
     └─ Task 4 (writer pool)
         ├─ Task 5 (locks in unlocked writers)
         ├─ Task 6 (stats + verdicts in one tx)
         ├─ Task 7 (hash stop-gap) ── Task 8 (ApplyFile, registry) ── Task 9 (ApplyFile, pipeline; W0 equivalence + crashpoint)
         ├─ Task 11 (CommitRun refuses dropped indexes)
         ├─ Task 13 (no per-commit FTS optimize; stats on every connection)
         └─ Task 21 (conditional; maintainer CPU profile)
Task 6 + Task 11 ── Task 12 (bind before publish; W0 equivalence)
Task 12 ── Task 16 (cold-build checkpoint; measured by maintainer)
Task 5 + Task 14 ── Task 15 (migration 0008; W0 EQP golden + doctor --baseline; edge part benchmark-gated)
Task 11 + Task 12 + Task 13 ── Task 17 (flip + chunked reclaim; W0 crashpoint)
Task 6 + Task 15 ── Task 18 (staged proof; W0 equivalence)
Task 4 + W0 reader-age watchdog + maintainer D2 ── Task 19 (write-tx age bound, cursors, WAL soak)
Task 13 + Task 15 + Task 17 ── Task 20 (contentless FTS + file_text; maintainer size check first)
```

Serial order for one implementer: 1, 3, 4, 2, 5, 10, 11, 6, 7, 8, 9, 13, 12, 14, 15, 16, 17, 18, 19, 20, 21. Tasks touching `internal/cli/index.go` (12, 16, 17) must run one after another.

**W4 depends on Task 4** (writer pool). **W3 and W5 depend on Task 9** (`ApplyFile`).

---
## Task 1: Upgrade modernc.org/sqlite to v1.63.0 (SQLite 3.54.1)

**Agent brief**
- Model: sonnet
- Read first: `go.mod:30-40,80-86`; `internal/store/sqlite.go:1-120`; `internal/registry/depout.go:140-205`; `scripts/ci-local.sh:55-70`; this plan's "Upstream facts" table.
- Do not touch: any file outside `go.mod`, `go.sum`, `THIRD_PARTY.md`, `internal/store/upgrade_regression_test.go`.
- Done when: `go build ./... && go test -race ./... && go run ./cmd/graphlume licenses --check && golangci-lint run` all pass, and the W0 EQP golden test and W0 digest tests pass unchanged.
- Depends on: W0 "EXPLAIN-plan golden test", W0 "extended digest", W0 "`doctor --baseline`" (the baseline must be recorded on v1.56.0 **before** this task starts). Lands alone in its own commit (master plan hard gate 3).

**Files:**
- Modify: `go.mod`, `go.sum`, `THIRD_PARTY.md`
- Create: `internal/store/upgrade_regression_test.go`

- [ ] **Step 1: Record the baseline on v1.56.0 (MAINTAINER ACTION if W0 baseline needs a real repository)**

Run the W0 baseline command on its fixtures and keep the JSON as `/tmp/w2-baseline-v1.56.json`. Implementers skip any step that indexes a real repository and report it.

- [ ] **Step 2: Write the failing regression tests**

Create `internal/store/upgrade_regression_test.go`:

```go
package store

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The upgrade to modernc.org/sqlite v1.63.0 brings SQLite 3.54.1. The index
// relies on planner behaviour (INDEXED BY hints, partial indexes) that a
// silent downgrade would change, so the version is pinned by a test.
func TestSQLiteIs3541OrNewer(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var v string
	if err := db.QueryRowContext(ctx, `SELECT sqlite_version()`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(v, ".")
	if len(parts) < 3 {
		t.Fatalf("sqlite_version() = %q, want x.y.z", v)
	}
	n := 0
	for _, p := range parts[:3] {
		x, err := strconv.Atoi(p)
		if err != nil {
			t.Fatalf("sqlite_version() = %q: %v", v, err)
		}
		n = n*1000 + x
	}
	if n < 3_054_001 {
		t.Fatalf("SQLite %s, want 3.54.1 or newer (modernc.org/sqlite >= v1.61.0)", v)
	}
}

// v1.63.0: a zero-length BLOB scans as []byte{}, not nil. Written back, the
// nil of older releases failed a BLOB NOT NULL constraint. Pinned so a
// downgrade, or code that starts comparing a scanned BLOB with nil, is caught.
func TestEmptyBlobScansAsEmptyNotNil(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "blob.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE b (v BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO b (v) VALUES (x'')`); err != nil {
		t.Fatal(err)
	}
	var got []byte
	if err := db.QueryRowContext(ctx, `SELECT v FROM b`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty BLOB scanned as %#v, want []byte{}", got)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO b (v) VALUES (?)`, got); err != nil {
		t.Fatalf("writing the scanned empty BLOB back: %v", err)
	}
}

// The build flags the index depends on survive the upgrade.
func TestCompileOptionsKeepWhatTheIndexNeeds(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `PRAGMA compile_options`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var o string
		if err := rows.Scan(&o); err != nil {
			t.Fatal(err)
		}
		have[o] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ENABLE_FTS5", "ENABLE_DBSTAT_VTAB"} {
		if !have[want] {
			t.Errorf("compile option %s missing after the upgrade", want)
		}
	}
}
```

- [ ] **Step 3: Run them and see two fail**

Run: `go test ./internal/store/ -run 'TestSQLiteIs3541OrNewer|TestEmptyBlobScansAsEmptyNotNil|TestCompileOptionsKeepWhatTheIndexNeeds' -v`
Expected: `TestSQLiteIs3541OrNewer` FAIL (`SQLite 3.53.3, want 3.54.1 or newer`), `TestEmptyBlobScansAsEmptyNotNil` FAIL (`empty BLOB scanned as []byte(nil)` or a NOT NULL error), `TestCompileOptionsKeepWhatTheIndexNeeds` PASS.

- [ ] **Step 4: Upgrade the pins**

```bash
go get modernc.org/sqlite@v1.63.0 modernc.org/libc@v1.80.1
go mod tidy
grep -n 'modernc.org/sqlite \|modernc.org/libc ' go.mod
```
Expected: `modernc.org/sqlite v1.63.0` and `modernc.org/libc v1.80.1 // indirect`. If `go mod tidy` moves libc to another version, set it back with `go get modernc.org/libc@v1.80.1` (upstream requires the exact pin: GitLab issue #177).

- [ ] **Step 5: Regenerate THIRD_PARTY.md**

Run: `go run ./cmd/graphlume licenses && go run ./cmd/graphlume licenses --check`
Expected: the second command exits 0. `git diff THIRD_PARTY.md` shows only modernc/libc (and their transitive) version changes.

- [ ] **Step 6: Run the regression tests and the full suite**

Run: `go test ./internal/store/ -run 'TestSQLiteIs3541OrNewer|TestEmptyBlobScansAsEmptyNotNil|TestCompileOptionsKeepWhatTheIndexNeeds' -v` → all PASS.
Run: `go build ./... && go vet ./... && go test -race ./...` → PASS.
Run the W0 EQP golden test and W0 digest tests by name (see the W0 plan) → PASS with **no golden file updated**. If a golden plan changed, stop and report the diff: a SQLite 3.54 planner change must be reviewed by the maintainer before the upgrade lands.

- [ ] **Step 7: Audit scanned-BLOB nil checks**

Run: `grep -rn '== nil' internal/registry/depout.go internal/registry/depsummary.go internal/registry/embeddings.go internal/deps/*.go | grep -v err`
Expected: every hit compares a decoder slice or pointer, not a freshly scanned `[]byte`. `depout.go:152` uses `len(b) == 0`, which is correct for both nil and `[]byte{}`. Report any hit that compares a scanned BLOB with nil; do not change it in this task.

- [ ] **Step 8: Compare the baseline (MAINTAINER ACTION if it needs a real repository)**

Run the W0 baseline again and diff it against `/tmp/w2-baseline-v1.56.json`. Expected: sizes within 2%, sink time and query p50/p99 within 10%. Paste the comparison into the commit body.

- [ ] **Step 9: Lint and commit**

```bash
golangci-lint run ./internal/store/...
git add go.mod go.sum THIRD_PARTY.md internal/store/upgrade_regression_test.go
git commit -m "store: SQLite 3.54.1 through modernc.org/sqlite v1.63.0, libc v1.80.1"
```

---

## Task 2: Process-wide OFD locking, fdatasync and checkpoint_fullfsync, opt-in

**Agent brief**
- Model: sonnet
- Read first: `internal/config/config.go:355-440` (UserConfig), `:557-700` (Config), `:837-870` (`UserConfigPath`, `loadUserConfig`), `:1010-1030` (`applyUser`); `internal/cli/root.go:523-560` (`Execute`, `executeRoot`); `internal/store/sqlite.go:180-230` (`buildDSN`); `internal/cli/hook.go:40-50` (hook skips setup).
- Do not touch: `internal/store/migrations/`, `internal/registry/`.
- Done when: `go test -race ./internal/store/ ./internal/config/ ./internal/cli/ -run 'Process|Storage'` passes on macOS; the same command passes on Linux CI.
- Depends on: Task 1.

**Files:**
- Create: `internal/config/storage.go`, `internal/config/storage_test.go`, `internal/store/process.go`, `internal/store/process_test.go`, `internal/cli/storage_process.go`
- Modify: `internal/config/config.go`, `internal/store/sqlite.go`, `internal/cli/root.go`

Why `Execute` and not `setup`: `OFDLocking` must run before the first database lock in the process, and `hook` and `statusline` replace the root `PersistentPreRunE` (`internal/cli/hook.go:46`, `internal/cli/statusline.go:46`), so `setup` does not run for them. `Execute` runs first for every command. Tests call `executeRoot`, so they never switch process-wide modes.

- [ ] **Step 1: Write the failing config test**

Create `internal/config/storage_test.go`:

```go
package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadStorageSettingsReadsUserConfigAndEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	t.Setenv("GRAPHLUME_SQLITE_OFD_LOCK", "")
	t.Setenv("GRAPHLUME_SQLITE_FDATASYNC", "")
	if err := os.WriteFile(filepath.Join(home, "config.yml"),
		[]byte("storage:\n  ofd_locking: true\n  checkpoint_fullfsync: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := LoadStorageSettings()
	if !s.OFDLocking || s.Fdatasync || !s.CheckpointFullFsync {
		t.Fatalf("from config.yml: %+v, want ofd_locking and checkpoint_fullfsync only", s)
	}

	t.Setenv("GRAPHLUME_SQLITE_OFD_LOCK", "0")
	t.Setenv("GRAPHLUME_SQLITE_FDATASYNC", "1")
	s = LoadStorageSettings()
	if s.OFDLocking || !s.Fdatasync {
		t.Fatalf("environment must win over config.yml: %+v", s)
	}
}

func TestLoadStorageSettingsIgnoresABrokenUserConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	t.Setenv("GRAPHLUME_SQLITE_OFD_LOCK", "")
	t.Setenv("GRAPHLUME_SQLITE_FDATASYNC", "")
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("storage: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := LoadStorageSettings(); s != (StorageUserConfig{}) {
		t.Fatalf("a config that does not parse must give the defaults, got %+v", s)
	}
}

func TestStorageBlockReachesConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.yml"),
		[]byte("storage:\n  fdatasync: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Storage.Fdatasync {
		t.Fatalf("cfg.Storage = %+v, want fdatasync from the user config", cfg.Storage)
	}
}
```

- [ ] **Step 2: Run it and see it fail to compile**

Run: `go test ./internal/config/ -run 'Storage' -v`
Expected: FAIL, `undefined: LoadStorageSettings`, `undefined: StorageUserConfig`, `cfg.Storage undefined`.

- [ ] **Step 3: Implement the config block**

Create `internal/config/storage.go`:

```go
package config

import (
	"os"
	"strings"
)

// StorageUserConfig is the user-scoped storage: block.
//
// USER CONFIG ONLY. How this machine's SQLite locks and syncs, and how an
// index is written and published, are properties of the machine and of the
// operator, never of a cloned repository: .graphlume.yml has no such key.
//
// Every field is off by default for one release (docs/rfc-review/README.md
// M18). A later task in the W2 plan adds the publish and checkpoint fields.
type StorageUserConfig struct {
	// OFDLocking switches SQLite's database-file locks to Linux Open File
	// Description locks, which a stray close(2) elsewhere in the process
	// cannot drop. Linux only; elsewhere it is reported and ignored.
	OFDLocking bool `yaml:"ofd_locking,omitempty"`

	// Fdatasync makes commits sync with fdatasync(2) instead of fsync(2).
	// Linux, FreeBSD, illumos and NetBSD; elsewhere reported and ignored.
	Fdatasync bool `yaml:"fdatasync,omitempty"`

	// CheckpointFullFsync turns on PRAGMA checkpoint_fullfsync on macOS, so
	// a WAL checkpoint is a real write barrier (F_FULLFSYNC) there.
	CheckpointFullFsync bool `yaml:"checkpoint_fullfsync,omitempty"`
}

// LoadStorageSettings reads the storage: block of the user config, then
// GRAPHLUME_SQLITE_OFD_LOCK and GRAPHLUME_SQLITE_FDATASYNC, which win.
//
// It never fails. It runs before any command and before the config is
// validated, so a user config that cannot be read gives the defaults here
// and is reported, as before, by the command's own config load.
func LoadStorageSettings() StorageUserConfig {
	var s StorageUserConfig
	if p, err := UserConfigPath(); err == nil {
		if uc, ok, err := loadUserConfig(p); err == nil && ok {
			s = uc.Storage
		}
	}
	if on, ok := envBool("GRAPHLUME_SQLITE_OFD_LOCK"); ok {
		s.OFDLocking = on
	}
	if on, ok := envBool("GRAPHLUME_SQLITE_FDATASYNC"); ok {
		s.Fdatasync = on
	}
	return s
}

// envBool reads a boolean environment variable. ok is false when it is unset,
// empty or not a recognised spelling.
func envBool(name string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}
```

In `internal/config/config.go`:
- In `type UserConfig struct`, after the `Deps DepsUserConfig` field (line ~391), add:
```go
	// Storage is the storage: block. USER CONFIG ONLY; see StorageUserConfig.
	Storage StorageUserConfig `yaml:"storage,omitempty"`
```
- In `type Config struct`, after `DepsMaxMB int` (line ~681), add:
```go
	// Storage is the user config's storage: block. Nothing in the
	// repository config can change it.
	Storage StorageUserConfig
```
- In `func applyUser(cfg *Config, uc UserConfig)` (line 1010), as its first statement add:
```go
	cfg.Storage = uc.Storage
```

If `envBool` already exists in package `config` (`grep -n 'func envBool' internal/config/*.go`), reuse it and delete the copy above.

- [ ] **Step 4: Run the config tests**

Run: `go test ./internal/config/ -run 'Storage' -v` → PASS.

- [ ] **Step 5: Write the failing store test**

Create `internal/store/process_test.go`:

```go
package store

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// OFDLocking must be switched before the process's first database lock, and
// this test binary has opened databases long before any test runs. So the
// check runs in a child process that does nothing else first.
func TestConfigureProcessBeforeFirstOpen(t *testing.T) {
	if os.Getenv("GRAPHLUME_STORE_PROCESS_HELPER") == "1" {
		s := ConfigureProcess(ProcessOptions{OFDLocking: true, Fdatasync: true})
		ctx := context.Background()
		db, err := Open(ctx, Options{Path: filepath.Join(os.Getenv("GRAPHLUME_STORE_PROCESS_DIR"), "p.db")})
		if err != nil {
			fmt.Println("RESULT open:", err)
			os.Exit(0)
		}
		_, err = db.ExecContext(ctx, `CREATE TABLE t (x)`)
		_ = db.Close()
		fmt.Printf("RESULT ofd=%v fdatasync=%v err=%v notes=%d\n", s.OFDLocking, s.Fdatasync, err, len(s.Notes))
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestConfigureProcessBeforeFirstOpen$")
	cmd.Env = append(os.Environ(), "GRAPHLUME_STORE_PROCESS_HELPER=1", "GRAPHLUME_STORE_PROCESS_DIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	want := "RESULT ofd=false fdatasync=false err=<nil> notes=2"
	switch runtime.GOOS {
	case "linux":
		want = "RESULT ofd=true fdatasync=true err=<nil> notes=0"
	case "freebsd", "netbsd", "illumos", "openbsd":
		want = "RESULT ofd=false fdatasync=true err=<nil> notes=1"
	}
	if !strings.Contains(string(out), want) {
		t.Fatalf("got\n%s\nwant a line %q", out, want)
	}
}

func TestCheckpointFullFsyncReachesWritableConnections(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("checkpoint_fullfsync is set on macOS only")
	}
	t.Cleanup(func() { checkpointFullFsync.Store(false) })
	checkpointFullFsync.Store(true)
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "c.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 16; i++ {
		var on int
		if err := db.QueryRowContext(ctx, `PRAGMA checkpoint_fullfsync`).Scan(&on); err != nil {
			t.Fatal(err)
		}
		if on != 1 {
			t.Fatalf("checkpoint_fullfsync = %d on a pooled connection, want 1", on)
		}
	}
}
```

- [ ] **Step 6: Run it and see it fail to compile**

Run: `go test ./internal/store/ -run 'ConfigureProcess|CheckpointFullFsync' -v`
Expected: FAIL, `undefined: ConfigureProcess`, `undefined: checkpointFullFsync`.

- [ ] **Step 7: Implement the process settings**

Create `internal/store/process.go`:

```go
package store

import (
	"runtime"
	"sync/atomic"

	sqlite "modernc.org/sqlite"
)

// ProcessOptions are the SQLite settings that hold for a whole process.
type ProcessOptions struct {
	OFDLocking          bool
	Fdatasync           bool
	CheckpointFullFsync bool
}

// ProcessSettings is what is in effect after ConfigureProcess, and why a
// requested setting is not.
type ProcessSettings struct {
	OFDLocking          bool
	Fdatasync           bool
	CheckpointFullFsync bool
	// Notes name each requested setting this platform refused, one line each.
	Notes []string
}

var (
	// checkpointFullFsync is read by buildDSN for every writable open.
	checkpointFullFsync atomic.Bool
	processSettings     atomic.Pointer[ProcessSettings]
)

// ConfigureProcess applies the process-wide SQLite settings. It must run
// before the first database is opened: OFD locking can no longer be switched
// once SQLite has taken a lock in this process (sqlite.ErrOFDLockingTooLate).
// A setting the platform does not offer is left off and named in Notes; it is
// never an error, because every one of them is an optimisation or a hardening
// of something that already works.
func ConfigureProcess(o ProcessOptions) ProcessSettings {
	var s ProcessSettings
	if o.OFDLocking {
		if _, err := sqlite.OFDLocking(true); err != nil {
			s.Notes = append(s.Notes, "storage.ofd_locking: "+err.Error())
		}
	}
	s.OFDLocking = sqlite.OFDLockingEnabled()
	if o.Fdatasync {
		if _, err := sqlite.Fdatasync(true); err != nil {
			s.Notes = append(s.Notes, "storage.fdatasync: "+err.Error())
		}
	}
	s.Fdatasync = sqlite.FdatasyncEnabled()
	checkpointFullFsync.Store(o.CheckpointFullFsync && runtime.GOOS == "darwin")
	s.CheckpointFullFsync = checkpointFullFsync.Load()
	processSettings.Store(&s)
	return s
}

// CurrentProcessSettings reports the settings in effect.
func CurrentProcessSettings() ProcessSettings {
	if p := processSettings.Load(); p != nil {
		return *p
	}
	return ProcessSettings{OFDLocking: sqlite.OFDLockingEnabled(), Fdatasync: sqlite.FdatasyncEnabled()}
}
```

In `internal/store/sqlite.go` `buildDSN`, inside `if !opts.ReadOnly {`, after the `journal_mode(WAL)` append, add:

```go
		if checkpointFullFsync.Load() {
			// macOS fsync does not flush the drive cache; F_FULLFSYNC at each
			// checkpoint makes the checkpoint a write barrier. Off unless the
			// user config asks (storage.checkpoint_fullfsync).
			params = append(params, "_pragma=checkpoint_fullfsync(1)")
		}
```

- [ ] **Step 8: Wire it into the CLI**

Create `internal/cli/storage_process.go`:

```go
package cli

import (
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// configureStorageProcess applies the user config's process-wide storage
// settings. Execute calls it before any command runs, because OFD locking
// cannot be switched after the first database lock, and hook and statusline
// skip the root's PersistentPreRunE.
func configureStorageProcess() store.ProcessSettings {
	s := config.LoadStorageSettings()
	return store.ConfigureProcess(store.ProcessOptions{
		OFDLocking:          s.OFDLocking,
		Fdatasync:           s.Fdatasync,
		CheckpointFullFsync: s.CheckpointFullFsync,
	})
}
```

In `internal/cli/root.go` `func Execute(ctx context.Context) int` (line 523), make the first statement:

```go
	configureStorageProcess()
```

- [ ] **Step 9: Run the tests**

Run: `go test -race ./internal/store/ ./internal/config/ ./internal/cli/ -run 'Process|Storage|CheckpointFullFsync' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/store/... ./internal/config/... ./internal/cli/...` → PASS.

- [ ] **Step 10: Document the keys**

In `docs/user-manual.md`, in the YAML block under "### `~/.config/graphlume/config.yml` — every key that exists" (line ~1994), add before `workspaces:`:

```yaml
storage:                        # process-wide SQLite settings; all off by default
  ofd_locking: false            # bool. Linux: OFD locks survive a stray close(2). Env GRAPHLUME_SQLITE_OFD_LOCK wins
  fdatasync: false              # bool. Linux/FreeBSD/illumos/NetBSD: commit with fdatasync. Env GRAPHLUME_SQLITE_FDATASYNC wins
  checkpoint_fullfsync: false   # bool. macOS: F_FULLFSYNC at each WAL checkpoint
```

and three rows to the key table after the `deps.max_mb` row:

```
| `storage.ofd_locking` | `false` | Linux only. Database-file locks become Open File Description locks, which a `close(2)` of another descriptor of the file elsewhere in the process cannot drop. The `-shm` locks stay POSIX. Elsewhere it is ignored. |
| `storage.fdatasync` | `false` | Commits sync with `fdatasync(2)` instead of `fsync(2)` on Linux, FreeBSD, illumos and NetBSD: as durable, often faster. A seccomp profile that allows `fsync` but not `fdatasync` would fail every commit. |
| `storage.checkpoint_fullfsync` | `false` | macOS only. Each WAL checkpoint uses `F_FULLFSYNC`, so a power loss cannot reorder it. Costs a few ms per checkpoint. |
```

- [ ] **Step 11: Lint and commit**

```bash
golangci-lint run ./internal/store/... ./internal/config/... ./internal/cli/...
git add internal/config/storage.go internal/config/storage_test.go internal/config/config.go \
  internal/store/process.go internal/store/process_test.go internal/store/sqlite.go \
  internal/cli/storage_process.go internal/cli/root.go docs/user-manual.md
git commit -m "storage: opt-in OFD locks, fdatasync and macOS checkpoint_fullfsync from the user config"
```

---

## Task 3: `journal_size_limit` = 64 MiB on every writable connection

**Agent brief**
- Model: sonnet
- Read first: `internal/store/sqlite.go:150-240`; `internal/store/pragma_test.go:1-80`; `docs/rfc-review/research/storage.md` §6 (F1: the limit truncates only after a WAL reset).
- Do not touch: anything outside the two files below.
- Done when: `go test -race ./internal/store/ -run JournalSizeLimit -v` passes and `go test -race ./internal/store/...` passes.
- Depends on: Task 1.

**Files:**
- Modify: `internal/store/sqlite.go`, `internal/store/pragma_test.go`

- [ ] **Step 1: Write the failing test**

Append to `internal/store/pragma_test.go`:

```go
// No connection set journal_size_limit, so a WAL that grew during a large
// write stayed that size on disk (README M11). It is a per-connection pragma,
// so it is checked across more borrows than the pool holds.
func TestJournalSizeLimitOnEveryWritableConnection(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "j.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const samples = 32
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		bad []int64
	)
	for i := 0; i < samples; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var n int64
			if err := db.QueryRowContext(ctx, `PRAGMA journal_size_limit`).Scan(&n); err != nil {
				return
			}
			if n != JournalSizeLimitBytes {
				mu.Lock()
				bad = append(bad, n)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(bad) > 0 {
		t.Fatalf("journal_size_limit is %v on %d of %d borrows, want %d", bad, len(bad), samples, JournalSizeLimitBytes)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/store/ -run TestJournalSizeLimitOnEveryWritableConnection -v`
Expected: FAIL, `undefined: JournalSizeLimitBytes`.

- [ ] **Step 3: Implement**

In `internal/store/sqlite.go`, after `const newDatabasePragma = ...` at the end of the file, add:

```go
// JournalSizeLimitBytes is PRAGMA journal_size_limit on every writable
// connection: 64 MiB.
//
// It does not cap how large the WAL grows; that is bounded by the largest
// write transaction and by readers that keep a checkpoint from resetting the
// log. It truncates the -wal file to this size (or to the size of the commit
// that follows a reset, if larger) at the first commit after a checkpoint has
// reset the log, so a WAL that grew during a full index does not stay
// hundreds of MB on disk (docs/rfc-review/research/storage.md, F1).
const JournalSizeLimitBytes = 64 << 20
```

In `buildDSN`, inside `if !opts.ReadOnly {`, after the `journal_mode(WAL)` append, add:

```go
		params = append(params, "_pragma=journal_size_limit("+itoa(JournalSizeLimitBytes)+")")
```

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/store/ -run 'TestJournalSizeLimitOnEveryWritableConnection|TestForeignKeysOnEveryConnection' -v` → PASS.
Run: `go test -race ./internal/store/...` → PASS.

- [ ] **Step 5: Lint and commit**

```bash
golangci-lint run ./internal/store/...
git add internal/store/sqlite.go internal/store/pragma_test.go
git commit -m "store: every writable connection caps the WAL left on disk at 64 MiB after a checkpoint"
```

---

## Task 4: A dedicated one-connection writer pool with `_txlock=immediate`

**Agent brief**
- Model: sonnet
- Read first: `internal/store/sqlite.go:1-130` (`Options`, `DB`, `Open`, `maxOpenConns`); `internal/registry/replace.go:115-130` (the "write first" comment that this task makes general); `internal/registry/writer.go:278-300` (`ensureTx`); `internal/graph/csr.go:160-170` (a read transaction that must NOT move); README §2.3 A4.
- Do not touch: `internal/graph/`, `internal/deps/`, `internal/multirepo/`, `internal/store/migrate.go`, `internal/store/*_schema.go`, `internal/registry/depsummary.go:54` (a read-only transaction).
- Done when: `go test -race ./internal/store/ -run Writer -v` passes, `go test -race ./internal/registry/... ./internal/pipeline/... ./internal/cli/...` passes with `-timeout 20m` and no test hangs.
- Depends on: Task 3.

**Why a separate pool and not `_txlock=immediate` on the one pool:** the DSN setting applies to every transaction the pool opens, including read transactions such as `LoadCSR` (`internal/graph/csr.go:165`), which would then take the write lock. With a separate pool of one connection, every registry write transaction starts with `BEGIN IMMEDIATE` (it waits for the lock at `BEGIN`, under `busy_timeout`, instead of failing later with `SQLITE_BUSY_SNAPSHOT`), and writes inside one process queue on the pool instead of on SQLite's lock. Reads keep the eight-connection pool.

**Deadlock note for the executor:** with one writer connection, a goroutine that holds a write transaction and opens a second one waits forever. The in-memory test store already has exactly one connection (`maxOpenConns`), so any such nesting would already hang the existing in-memory tests; none do. If a test hangs after this change, find the nested `BeginWrite` with `go test -timeout 60s` and the goroutine dump, and report it; do not raise the pool size.

**Files:**
- Modify: `internal/store/sqlite.go`, every non-test file under `internal/registry/` that calls `r.db.BeginTx(ctx, nil)` or `w.reg.db.BeginTx(ctx, nil)`
- Create: `internal/store/writerpool_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/store/writerpool_test.go`:

```go
package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func openPair(t *testing.T) (a, b *DB) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "w.db")
	a, err := Open(ctx, Options{Path: path, BusyTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	if _, err := a.ExecContext(ctx, `CREATE TABLE t (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	// A second handle stands in for a second process.
	b, err = Open(ctx, Options{Path: path, BusyTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return a, b
}

// BeginWrite takes the write lock at BEGIN, so a second writer is refused at
// its own BEGIN (after busy_timeout) rather than mid-transaction with
// SQLITE_BUSY_SNAPSHOT, which busy_timeout cannot help.
func TestBeginWriteTakesTheLockAtBegin(t *testing.T) {
	ctx := context.Background()
	a, b := openPair(t)
	tx, err := a.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()

	start := time.Now()
	tx2, err := b.BeginWrite(ctx)
	if err == nil {
		_ = tx2.Rollback()
		t.Fatal("a second BeginWrite succeeded while another connection held the write lock")
	}
	if !isBusy(err) {
		t.Fatalf("second BeginWrite: %v, want SQLITE_BUSY", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("second BeginWrite waited %s, want about busy_timeout", time.Since(start))
	}
}

// Reads never queue behind the writer.
func TestReadsDoNotWaitForTheWriter(t *testing.T) {
	ctx := context.Background()
	a, b := openPair(t)
	tx, err := a.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*DB{a, b} {
		rtx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatalf("read transaction while a write is open: %v", err)
		}
		var n int
		if err := rtx.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		_ = rtx.Rollback()
		if n != 0 {
			t.Fatalf("a reader saw %d uncommitted rows", n)
		}
	}
}

// The writer connection carries the same per-connection pragmas as the pool.
func TestWriterConnectionHasForeignKeysAndJournalLimit(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "fk.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if !db.SeparateWriter() {
		t.Fatal("an on-disk writable store has no separate writer pool")
	}
	var fk int
	var limit int64
	if err := db.Writer().QueryRowContext(ctx, `SELECT foreign_keys FROM pragma_foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if err := db.Writer().QueryRowContext(ctx, `PRAGMA journal_size_limit`).Scan(&limit); err != nil {
		t.Fatal(err)
	}
	if fk != 1 || limit != JournalSizeLimitBytes {
		t.Fatalf("writer connection: foreign_keys=%d journal_size_limit=%d", fk, limit)
	}
}

// In-memory, read-only and single-connection stores have no second pool;
// BeginWrite uses the one they have.
func TestBeginWriteWithoutASeparatePool(t *testing.T) {
	ctx := context.Background()
	for name, opts := range map[string]Options{
		"memory": {},
		"single": {Path: filepath.Join(t.TempDir(), "s.db"), SingleConn: true},
	} {
		db, err := Open(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		if db.SeparateWriter() {
			t.Errorf("%s: unexpected separate writer pool", name)
		}
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = tx.Rollback()
		_ = db.Close()
	}
}
```

- [ ] **Step 2: Run them and see them fail to compile**

Run: `go test ./internal/store/ -run 'BeginWrite|ReadsDoNotWait|WriterConnection' -v`
Expected: FAIL, `db.BeginWrite undefined`, `db.SeparateWriter undefined`, `db.Writer undefined`.

- [ ] **Step 3: Implement the writer pool**

In `internal/store/sqlite.go`:

Replace the `DB` struct with:

```go
// DB wraps a *sql.DB with GraphLume's connection policy applied.
//
// An on-disk writable store holds two pools on one file: the embedded reader
// pool (up to 8 connections, deferred transactions) and a writer pool of one
// connection whose transactions begin IMMEDIATE (_txlock=immediate). Every
// write transaction goes through BeginWrite. The DSN setting cannot simply be
// put on the one pool: it applies to every transaction the pool opens, read
// transactions such as graph.LoadCSR included, which would then take the
// write lock.
type DB struct {
	*sql.DB
	writer *sql.DB
	path   string
	// busyMillis is the busy_timeout every pooled connection runs with, so a
	// connection that lowered it for one statement can put it back.
	busyMillis int
}

// BeginWrite opens a write transaction. On an on-disk writable store it runs
// on the one writer connection and begins IMMEDIATE: it waits for the write
// lock at BEGIN, under busy_timeout, instead of failing later with
// SQLITE_BUSY_SNAPSHOT. Elsewhere it is BeginTx on the one pool there is.
//
// A goroutine that holds a write transaction must not open another: with one
// writer connection the second call waits for the first forever.
func (d *DB) BeginWrite(ctx context.Context) (*sql.Tx, error) {
	return d.Writer().BeginTx(ctx, nil)
}

// Writer is the pool write transactions use: the separate writer pool when
// there is one, otherwise the store's only pool.
func (d *DB) Writer() *sql.DB {
	if d.writer != nil {
		return d.writer
	}
	return d.DB
}

// SeparateWriter reports whether writes have their own connection.
func (d *DB) SeparateWriter() bool { return d.writer != nil }

// Close closes both pools.
func (d *DB) Close() error {
	var werr error
	if d.writer != nil {
		werr = d.writer.Close()
	}
	return errors.Join(d.DB.Close(), werr)
}
```

In `Open`, replace the final `return &DB{DB: db, path: path, busyMillis: busyMillis(opts)}, nil` with:

```go
	out := &DB{DB: db, path: path, busyMillis: busyMillis(opts)}
	if path != "" && !opts.ReadOnly && !opts.SingleConn {
		w, err := sql.Open("sqlite", dsn+"&_txlock=immediate")
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("open sqlite writer: %w", err)
		}
		w.SetMaxOpenConns(1)
		w.SetMaxIdleConns(1)
		w.SetConnMaxLifetime(0)
		if err := verifyPragmas(ctx, w, Options{SingleConn: true}); err != nil {
			_ = w.Close()
			_ = db.Close()
			return nil, err
		}
		out.writer = w
	}
	return out, nil
```

`dsn` already contains `?` for every on-disk path (`buildDSN` returns `"file:" + path + "?" + ...`), so `&_txlock=immediate` is a valid suffix. modernc accepts `_txlock` values `deferred|immediate|exclusive` (`modernc.org/sqlite@v1.63.0/sqlite.go`, `_txlock` parsing; it was at `:332-338` in v1.56.0).

- [ ] **Step 4: Run the store tests**

Run: `go test -race ./internal/store/ -v -run 'BeginWrite|ReadsDoNotWait|WriterConnection|ForeignKeys|Cascade'` → PASS.

- [ ] **Step 5: Route every registry write transaction through BeginWrite**

```bash
files=$(grep -rl 'r\.db\.BeginTx(ctx, nil)\|w\.reg\.db\.BeginTx(ctx, nil)' internal/registry --include='*.go' | grep -v '_test\.go$')
perl -pi -e 's/\br\.db\.BeginTx\(ctx, nil\)/r.db.BeginWrite(ctx)/g; s/\bw\.reg\.db\.BeginTx\(ctx, nil\)/w.reg.db.BeginWrite(ctx)/g' $files
grep -rn 'BeginTx(' internal/registry --include='*.go' | grep -v _test.go
```
Expected: the last command prints only `internal/registry/depsummary.go:54` (`&sql.TxOptions{ReadOnly: true}`), which stays on the reader pool.

Then check for code that closes only the reader pool:
```bash
grep -rn '\.DB\.Close()' internal cmd | grep -v _test.go
```
Expected: no hits. If there are any, change them to `.Close()` on the `*store.DB` and report.

- [ ] **Step 6: Run the dependent suites**

Run: `go vet ./... && go test -race -timeout 20m ./internal/registry/... ./internal/pipeline/... ./internal/cli/... ./internal/resolve/...`
Expected: PASS, no hang. A hang means a nested write transaction (see the deadlock note); report it with the goroutine dump.

- [ ] **Step 7: Lint and commit**

```bash
golangci-lint run ./internal/store/... ./internal/registry/...
git add internal/store/sqlite.go internal/store/writerpool_test.go internal/registry
git commit -m "store: index writes take the write lock when they begin, on a connection of their own"
```

---

## Task 5: `reindex.lock` in `migrate`, `doctor --vacuum`, `scip import`, `init` and `setup`

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/indexlock.go:17-80` (`lockIndex`, `indexLockWait`, `withIndexLockHeld`); `internal/cli/index_safety_test.go:17-92` (the lock test pattern); `internal/cli/commands.go:1138-1166` (vacuum) and `:2327-2375` (migrate); `internal/cli/scip.go:100-125`; `internal/cli/init.go:160-185`; `internal/cli/setup.go:78-98`.
- Do not touch: `internal/cli/indexlock.go`, `internal/cli/index.go`, `internal/cli/resolve.go`.
- Done when: `go test -race ./internal/cli/ -run TestUnlockedWritersNowTakeTheIndexLock -v` passes and `go test -race ./internal/cli/...` passes.
- Depends on: Task 4.

**Files:**
- Modify: `internal/cli/commands.go`, `internal/cli/scip.go`, `internal/cli/init.go`, `internal/cli/setup.go`
- Create: `internal/cli/writer_locks_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/cli/writer_locks_test.go`:

```go
package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

// migrate, doctor --vacuum, scip import, init and setup write the index but
// did not take reindex.lock, so each could run under a live index or resolve
// in another process (README A4).
func TestUnlockedWritersNowTakeTheIndexLock(t *testing.T) {
	root, dbPath := builtProject(t)
	old := indexLockWait
	indexLockWait = 200 * time.Millisecond
	t.Cleanup(func() { indexLockWait = old })

	scipFile := filepath.Join(t.TempDir(), "index.scip")
	if err := os.WriteFile(scipFile, []byte("not empty"), 0o600); err != nil {
		t.Fatal(err)
	}

	lock, err := fs.TryLock(filepath.Join(filepath.Dir(dbPath), "reindex.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Unlock() })

	for _, args := range [][]string{
		{"migrate"},
		{"doctor", "--vacuum"},
		{"scip", "import", scipFile},
		{"init"},
	} {
		out, err := run(t, root, args...)
		text := out
		if err != nil {
			text += err.Error()
		}
		if !strings.Contains(text, "another index is running") {
			t.Errorf("%v ran while another process held the write lock:\n%s", args, text)
		}
	}
}
```

`setup` is covered by the same helper in Step 3 (it shares the code path with `init`); if `setup` can be driven without network or agent configs in a test, add `{"setup", "--dry-run=false"}` only after checking its flags in `internal/cli/setup.go:25-52`; otherwise report that it is covered by review.

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/cli/ -run TestUnlockedWritersNowTakeTheIndexLock -v`
Expected: FAIL for all four commands ("ran while another process held the write lock").

- [ ] **Step 3: Take the lock in each writer**

`migrate` (`internal/cli/commands.go`, inside `RunE` after the `os.Stat(dbPath)` check, before `store.Open`):

```go
			unlock, err := lockIndex(ctx, dbPath)
			if err != nil {
				return err
			}
			defer unlock()
```

`doctor --vacuum` (`internal/cli/commands.go`, inside `if vacuum {`, before `rw, err := store.Open(...)`): restructure the block so the vacuum check fails cleanly when the lock is held:

```go
				if vacuum {
					unlock, lerr := lockIndex(ctx, dbPath)
					if lerr != nil {
						checks = append(checks, check{Name: "vacuum", Status: "fail", Detail: lerr.Error()})
					} else {
						rw, err := store.Open(ctx, store.Options{Path: dbPath})
						// ... the existing body of the vacuum branch, unchanged ...
						unlock()
					}
				} else {
```

Keep every existing line of the vacuum branch inside the new `else`, and call `unlock()` after `_ = rw.Close()` on every path (put `defer`-free `unlock()` at the end of the `else` block as shown, because this code runs inside a larger function that continues after the block).

`scip import` (`internal/cli/scip.go`, after the `os.Stat(dbPath)` check at line ~110, before `openWritable`):

```go
			unlock, err := lockIndex(ctx, dbPath)
			if err != nil {
				return err
			}
			defer unlock()
```

`init` (`internal/cli/init.go:164`) and `setup` (`internal/cli/setup.go:83`): wrap only the open/verify/migrate/close block, so the lock is released before anything else runs (init and setup may later start an index, which takes the lock itself). In `init.go`, replace `db, err := store.Open(ctx, store.Options{Path: primary})` with:

```go
			unlockInit, err := lockIndex(ctx, primary)
			if err != nil {
				return err
			}
			db, err := store.Open(ctx, store.Options{Path: primary})
			if err != nil {
				unlockInit()
				return err
			}
```

and call `unlockInit()` immediately after **each** `_ = db.Close()` that follows in that block (there are four: after `VerifyFTS5` failure, after `Migrate` failure, after `SchemaVersion` failure, and the final one at line ~182). Do the same in `setup.go` around lines 83-97 with a variable named `unlockSetup`.

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/cli/ -run 'TestUnlockedWritersNowTakeTheIndexLock|TestIndexAndResolveRefuseWhileAnotherWriterHoldsTheLock|TestInitCreatesIndex' -v` → PASS.
Run: `go test -race ./internal/cli/...` → PASS.

- [ ] **Step 5: Lint and commit**

```bash
golangci-lint run ./internal/cli/...
git add internal/cli/commands.go internal/cli/scip.go internal/cli/init.go internal/cli/setup.go internal/cli/writer_locks_test.go
git commit -m "cli: migrate, doctor --vacuum, scip import, init and setup wait for the index lock like every other writer"
```

---

## Task 6: `RefreshRunStats` computes inside its transaction; compiler verdicts in one transaction

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/runstats.go:20-70,130-155`; `internal/registry/answers.go:405-560` (`computeBindingFigures`); `internal/registry/compilerproof.go:120-210` (`MarkRuledOut`, `MarkInstalledCopy`); `internal/resolve/scipimport/proof.go:440-457`; `internal/registry/registry.go:590-593` (`queryer`); `internal/registry/filerollup.go:26-28` (`execer`).
- Do not touch: the SQL text of any query you move.
- Done when: `go test -race ./internal/registry/ -run 'RunStatsTx|CompilerVerdicts' -v` and `go test -race ./internal/registry/... ./internal/resolve/...` pass.
- Depends on: Task 4.

**Files:**
- Modify: `internal/registry/runstats.go`, `internal/registry/answers.go`, `internal/registry/compilerproof.go`, `internal/resolve/scipimport/proof.go`
- Create: `internal/registry/runstats_tx_test.go`

- [ ] **Step 1: Write the failing tests**

Create `internal/registry/runstats_tx_test.go`:

```go
package registry

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func newDiskRegistry(t *testing.T) (*Registry, *store.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	r := New(db)
	r.now = func() int64 { return 1_700_000_000 }
	return r, db
}

// The figures are computed while the write lock is held, so no other writer
// can commit between the read and the valid=1 that vouches for it. On the
// one-connection in-memory store they are computed on the transaction itself
// (a second borrow there would wait forever); both stores give the same rows.
func TestRunStatsTxSameFiguresOnBothStores(t *testing.T) {
	ctx := context.Background()
	files, edges := sampleContent()
	got := map[string][2]int64{}
	for name, open := range map[string]func(*testing.T) (*Registry, *store.DB){
		"memory": newTestRegistry,
		"disk":   newDiskRegistry,
	} {
		r, db := open(t)
		run, err := r.BeginRun(ctx, "auto", "rev")
		if err != nil {
			t.Fatal(err)
		}
		writeContent(t, r, run.ID, files, edges)
		if err := r.CommitRun(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
		if err := r.RefreshRunStats(ctx, run.ID); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got[name] = [2]int64{
			mustCount(t, db, `SELECT valid FROM run_stats WHERE index_run_id = ?`, run.ID),
			mustCount(t, db, `SELECT COALESCE(SUM(definitions), 0) FROM run_language_stats WHERE index_run_id = ?`, run.ID),
		}
	}
	if got["memory"] != got["disk"] || got["disk"][0] != 1 {
		t.Fatalf("run stats differ or are not valid: %v", got)
	}
}

// Ruled-out and installed-copy marks land together or not at all.
func TestCompilerVerdictsInOneTransaction(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	files, edges := sampleContent()
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	ids := writeContent(t, r, run.ID, files, edges)
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	var fileID int64
	for _, id := range ids {
		if err := db.QueryRowContext(ctx, `SELECT file_id FROM symbols WHERE id = ?`, id).Scan(&fileID); err != nil {
			t.Fatal(err)
		}
		break
	}
	var refIDs []int64
	for i := 0; i < 2; i++ {
		res, err := db.ExecContext(ctx, `
			INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, resolution)
			VALUES (?, ?, ?, 'call', ?, 'unresolved')`, run.ID, fileID, "f", 10+i)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		refIDs = append(refIDs, id)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := r.MarkCompilerVerdicts(cctx, refIDs[:1], refIDs[1:]); err == nil {
		t.Fatal("MarkCompilerVerdicts with a cancelled context succeeded")
	}
	if n := mustCount(t, db, `SELECT count(*) FROM symbol_references WHERE resolution_source <> ''`); n != 0 {
		t.Fatalf("%d references marked by a call that failed", n)
	}

	marked, unbound, installed, err := r.MarkCompilerVerdicts(ctx, refIDs[:1], refIDs[1:])
	if err != nil {
		t.Fatal(err)
	}
	if marked != 1 || unbound != 0 || installed != 1 {
		t.Fatalf("marked=%d unbound=%d installed=%d, want 1 0 1", marked, unbound, installed)
	}
}
```

If the `symbol_references` INSERT fails on a NOT NULL column without a default, add that column with a literal value and report the deviation; do not change the schema. If `MarkInstalledCopy`'s `WHERE` (compilerproof.go, after `MarkRuledOut`) does not match a row with `resolution = 'unresolved'` and `resolution_source = ''`, seed the second row the way that `WHERE` requires and keep the expected counts.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/registry/ -run 'RunStatsTx|CompilerVerdicts' -v`
Expected: FAIL to compile, `r.MarkCompilerVerdicts undefined`.

- [ ] **Step 3: Thread a queryer through the figures**

In `internal/registry/answers.go`:
- Rename `func (r *Registry) computeBindingFigures(ctx context.Context, runID int64, withRunTotals bool)` to `func (r *Registry) computeBindingFiguresOn(ctx context.Context, q queryer, parallel bool, runID int64, withRunTotals bool)`.
- Inside it, replace every `r.db.QueryContext(` with `q.QueryContext(` and every `r.db.QueryRowContext(` with `q.QueryRowContext(`.
- Replace the `run := func(f func() error) {...}` helper with one that runs `f` synchronously when `!parallel`:

```go
	run := func(f func() error) {
		if !parallel {
			if err := f(); err != nil && firstErr == nil {
				firstErr = err
			}
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
```

- Replace `unref, err = r.countUnreferenced(ctx, runID)` with `unref, err = r.countUnreferencedOn(ctx, q, runID)`.
- Add the old name back as a wrapper so other callers keep compiling:

```go
func (r *Registry) computeBindingFigures(ctx context.Context, runID int64, withRunTotals bool) (bindingFigures, error) {
	return r.computeBindingFiguresOn(ctx, r.db, true, runID, withRunTotals)
}
```

In `internal/registry/runstats.go`, rename `countUnreferenced` (line 138) to `countUnreferencedOn(ctx context.Context, q queryer, runID int64)`, replace `r.db.` with `q.` inside it, and add:

```go
func (r *Registry) countUnreferenced(ctx context.Context, runID int64) (int64, error) {
	return r.countUnreferencedOn(ctx, r.db, runID)
}
```

- [ ] **Step 4: Compute inside the transaction**

Replace the first lines of `RefreshRunStats` (from `figs, err := r.computeBindingFigures(ctx, runID, true)` to the `defer func() { _ = tx.Rollback() }()`) with:

```go
	// The write lock first, then the figures: no other writer can commit
	// between the read and the valid = 1 written below, which is what makes
	// valid = 1 true. With a separate writer pool the five scans still run
	// in parallel on reader connections, which see exactly the committed
	// state this transaction writes against; without one (in-memory,
	// single-connection) they run on the transaction itself.
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: run stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var q queryer = tx
	parallel := false
	if r.db.SeparateWriter() {
		q, parallel = r.db, true
	}
	figs, err := r.computeBindingFiguresOn(ctx, q, parallel, runID, true)
	if err != nil {
		return err
	}
	langs, byCompiler, unreferenced := figs.langs, figs.byCompiler, figs.unreferenced
```

Update the doc comment of `RefreshRunStats` to say the lock is held while the figures are computed.

- [ ] **Step 5: One transaction for the two kinds of compiler verdict**

In `internal/registry/compilerproof.go`, move the loop bodies of `MarkRuledOut` and `MarkInstalledCopy` into package functions that take an `execer` (defined in `filerollup.go:26`):

```go
func markRuledOut(ctx context.Context, x execer, ids []int64) (marked, unbound int, err error) {
	// the body of MarkRuledOut, with r.db.ExecContext replaced by x.ExecContext
}

func markInstalledCopy(ctx context.Context, x execer, ids []int64) (int, error) {
	// the body of MarkInstalledCopy, with r.db.ExecContext replaced by x.ExecContext
}
```

(The two comments stand for the existing loop bodies, moved unchanged.) Then replace the two public methods with these wrappers, and add `MarkCompilerVerdicts`:

```go
func (r *Registry) MarkRuledOut(ctx context.Context, ids []int64) (marked, unbound int, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: mark references ruled out: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if marked, unbound, err = markRuledOut(ctx, tx, ids); err != nil {
		return 0, 0, err
	}
	return marked, unbound, tx.Commit()
}

func (r *Registry) MarkInstalledCopy(ctx context.Context, ids []int64) (int, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: mark references seen against an installed copy: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	n, err := markInstalledCopy(ctx, tx, ids)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// MarkCompilerVerdicts writes both kinds of verdict a compiler import makes
// about references in one transaction, so a crash between them cannot leave
// a run with one half of an import's verdicts.
func (r *Registry) MarkCompilerVerdicts(ctx context.Context, ruledOut, installed []int64) (marked, unbound, installedN int, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("registry: compiler verdicts: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if marked, unbound, err = markRuledOut(ctx, tx, ruledOut); err != nil {
		return 0, 0, 0, err
	}
	if installedN, err = markInstalledCopy(ctx, tx, installed); err != nil {
		return 0, 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, fmt.Errorf("registry: compiler verdicts: commit: %w", err)
	}
	return marked, unbound, installedN, nil
}
```

In `internal/resolve/scipimport/proof.go:445-452`, replace the two calls with:

```go
	n, wasBound, inst, err := reg.MarkCompilerVerdicts(ctx, marks, installed)
	st.RuledOut, st.Unbound, st.InstalledCopy = n, wasBound, inst
	if err != nil {
		return st, 0, err
	}
```

- [ ] **Step 6: Run the tests**

Run: `go test -race ./internal/registry/ -run 'RunStatsTx|CompilerVerdicts|RunStats' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/registry/... ./internal/resolve/... ./internal/pipeline/...` → PASS.

- [ ] **Step 7: Lint and commit**

```bash
golangci-lint run ./internal/registry/... ./internal/resolve/...
git add internal/registry/runstats.go internal/registry/answers.go internal/registry/compilerproof.go \
  internal/registry/runstats_tx_test.go internal/resolve/scipimport/proof.go
git commit -m "registry: stored run figures are computed under the write lock; a compiler import's verdicts land together"
```

---
## Task 7: A1 stop-gap — a file's content hash is written only after all its rows

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/incremental.go:425-480` (the per-file write block); `internal/pipeline/incremental.go:180-232` (`Diff`: an empty hash is never trusted); `internal/registry/replace.go:14-35,67-80,175-190`; `internal/pipeline/incremental_test.go:15-130` (harness).
- Do not touch: `internal/registry/` files other than `replace.go`; any `Diff` logic.
- Done when: `go test -race ./internal/pipeline/ -run TestFailedFileWriteIsRetriedNextSync -v` and `go test -race ./internal/pipeline/... ./internal/registry/...` pass.
- Depends on: Task 4. (Task 9 replaces this stop-gap with one transaction; this task ships first because it is small and closes the hole now.)

**The defect (README A1):** `ReplaceFile` commits the new file row, with its new `content_hash`, in its own transaction. Analysis, generated header, schema columns and references follow in five more transactions. If any of them fails (or the process dies), the next `Diff` sees a matching hash, trusts the file, and the missing rows are never written again. `Diff` never trusts an empty hash (`internal/acquire/fs/trust.go:107` via `incremental.go:185-230`), so writing `''` first and the real hash last makes every partial write retried.

**Files:**
- Modify: `internal/registry/replace.go`, `internal/pipeline/incremental.go`
- Create: `internal/registry/replace_hash_test.go`, `internal/pipeline/incremental_atomic_test.go`

- [ ] **Step 1: Write the failing registry test**

Create `internal/registry/replace_hash_test.go`:

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

func TestReplaceFileHashPendingThenSet(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h1"}
	if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithHashPending()); err != nil {
		t.Fatal(err)
	}
	var h string
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE id = ?`, f.ID).Scan(&h); err != nil {
		t.Fatal(err)
	}
	if h != "" {
		t.Fatalf("content_hash = %q after WithHashPending, want empty", h)
	}
	if f.ContentHash != "h1" {
		t.Fatalf("WithHashPending changed the caller's file: %q", f.ContentHash)
	}
	if err := r.SetFileContentHash(ctx, run.ID, f.ID, "h1"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE id = ?`, f.ID).Scan(&h); err != nil {
		t.Fatal(err)
	}
	if h != "h1" {
		t.Fatalf("content_hash = %q after SetFileContentHash, want h1", h)
	}
	if err := r.SetFileContentHash(ctx, run.ID+1, f.ID, "h2"); err == nil {
		t.Fatal("SetFileContentHash on a file of another run succeeded")
	}
}
```

If `model.File` needs other non-zero fields to pass `ReplaceFile` validation, copy them from an existing `ReplaceFile` test in `internal/registry/replace_test.go`.

- [ ] **Step 2: Write the failing pipeline test**

Create `internal/pipeline/incremental_atomic_test.go`:

```go
package pipeline

import (
	"context"
	"errors"
	"testing"
)

// A file whose later rows failed to write must be parsed again by the next
// sync; before, its new content hash was already committed, so Diff trusted
// it and the references and analysis rows were never written (README A1).
func TestFailedFileWriteIsRetriedNextSync(t *testing.T) {
	h := newHarness(t, map[string]string{
		"a.go": "package a\n\nfunc Old() {}\n",
	})
	h.write("a.go", "package a\n\nfunc New() { Old2() }\n\nfunc Old2() {}\n")

	injected := errors.New("injected failure after the file row")
	afterReplaceFileForTest = func(path string) error {
		if path == "a.go" {
			return injected
		}
		return nil
	}
	t.Cleanup(func() { afterReplaceFileForTest = nil })

	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{}); !errors.Is(err, injected) {
		t.Fatalf("Incremental: %v, want the injected failure", err)
	}
	afterReplaceFileForTest = nil

	changes, err = Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ch := range changes {
		if ch.Path == "a.go" {
			found = true
		}
	}
	if !found {
		t.Fatal("after a failed write, Diff trusted a.go and will never rewrite its rows")
	}
	h.sync()
	var refs int
	if err := h.db.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_references sr JOIN files f ON f.id = sr.file_id
		 WHERE f.index_run_id = ? AND f.path = 'a.go'`, h.runID).Scan(&refs); err != nil {
		t.Fatal(err)
	}
	if refs == 0 {
		t.Fatal("a.go has no references after the retry")
	}
}
```

If the `Change` type's field is not named `Path`, use the name `incremental.go` reads as `ch.Path` (line ~447: `ch.Path`).

- [ ] **Step 3: Run both and see them fail**

Run: `go test ./internal/registry/ -run TestReplaceFileHashPendingThenSet -v; go test ./internal/pipeline/ -run TestFailedFileWriteIsRetriedNextSync -v`
Expected: both FAIL to compile (`undefined: WithHashPending`, `undefined: afterReplaceFileForTest`).

- [ ] **Step 4: Implement the option and the setter**

In `internal/registry/replace.go`, add `hashPending bool` to `replaceOpts`, and after `WithContent`:

```go
// WithHashPending writes the file row with an empty content hash. The caller
// writes the real one with SetFileContentHash once every other row of the
// file has been written. Diff never trusts an empty hash, so a file whose
// rows were written only in part is parsed again by the next sync.
func WithHashPending() ReplaceOption {
	return func(o *replaceOpts) { o.hashPending = true }
}

// SetFileContentHash records a file's content hash once all of its rows are
// written (see WithHashPending).
func (r *Registry) SetFileContentHash(ctx context.Context, runID, fileID int64, hash string) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: set content hash: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`UPDATE files SET content_hash = ? WHERE id = ? AND index_run_id = ?`, hash, fileID, runID)
	if err != nil {
		return fmt.Errorf("registry: set content hash: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("registry: set content hash: file %d is not in run %d", fileID, runID)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		return fmt.Errorf("registry: set content hash: bump mutation_seq: %w", err)
	}
	return tx.Commit()
}
```

In `ReplaceFile`, just before `res, err := st.file.ExecContext(ctx, runID, file.Path, file.Language, file.ContentHash,`, add:

```go
	hash := file.ContentHash
	if o.hashPending {
		hash = ""
	}
```

and pass `hash` instead of `file.ContentHash` in that `ExecContext` call.

- [ ] **Step 5: Use it in the incremental path**

In `internal/pipeline/incremental.go`, add near the top-level vars:

```go
// afterReplaceFileForTest, when set, runs after a changed file's row is
// written and before the rest of its rows. Tests use it to fail a write
// half way. Nil outside tests.
var afterReplaceFileForTest func(path string) error
```

In the per-file block (line ~447), change the `ReplaceFile` call to pass `registry.WithHashPending()` as an extra option:

```go
			replaceOpts = append(replaceOpts, registry.WithHashPending())
			if err := reg.ReplaceFile(ctx, runID, &f, symbols, nil, replaceOpts...); err != nil {
				return stats, fmt.Errorf("replace %s: %w", ch.Path, err)
			}
			if afterReplaceFileForTest != nil {
				if err := afterReplaceFileForTest(ch.Path); err != nil {
					return stats, fmt.Errorf("replace %s: %w", ch.Path, err)
				}
			}
```

and after the `writeIncrementalReferences` call succeeds (before `if plan != nil {`), add:

```go
			// Last: the hash that lets the next Diff trust this file.
			if err := reg.SetFileContentHash(ctx, runID, f.ID, f.ContentHash); err != nil {
				return stats, fmt.Errorf("content hash of %s: %w", ch.Path, err)
			}
```

- [ ] **Step 6: Run the tests**

Run: `go test -race ./internal/registry/ -run TestReplaceFileHashPendingThenSet -v && go test -race ./internal/pipeline/ -run 'TestFailedFileWriteIsRetriedNextSync|TestIncremental' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/...` → PASS. Then run the W0 equivalence test (named in the W0 plan) → PASS.

- [ ] **Step 7: Lint and commit**

```bash
golangci-lint run ./internal/registry/... ./internal/pipeline/...
git add internal/registry/replace.go internal/registry/replace_hash_test.go internal/pipeline/incremental.go internal/pipeline/incremental_atomic_test.go
git commit -m "incremental: a file whose rows were written only in part is parsed again on the next sync"
```

---

## Task 8: `ApplyFile` — every row of one file in one transaction (registry side)

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/replace.go:67-265` (`ReplaceFile`); `internal/registry/references.go:105-148`; `internal/registry/generated.go:60-92`; `internal/registry/schemacolumns.go:90-117`; `internal/registry/resolve_write.go:80-170` (`AddResolvedEdges`).
- Do not touch: `internal/pipeline/` (Task 9), SQL text of any statement.
- Done when: `go test -race ./internal/registry/ -run 'ApplyFile' -v` and `go test -race ./internal/registry/...` pass.
- Depends on: Task 7.

**Design.** Each of the seven per-file write methods (`ReplaceFile`, `ReplaceFileAnalysis` dataaccess.go:463, `ReplaceFileCalls` clientcalls.go:722, `ReplaceFileInfra` infra.go:1154, `ReplaceFileReferences` references.go:111, `AddGeneratedFrom` generated.go:70, `AddSchemaColumns` schemacolumns.go:98, `AddResolvedEdges` resolve_write.go:89) is split into (a) a function that does the writes on a given `*sql.Tx` and (b) the existing public method, which now opens a write transaction, calls (a) and commits. Public behaviour does not change. `ApplyFile` opens one transaction, runs `ReplaceFile`'s body, then hands a `*FileTx` to a callback whose methods have the **same signatures** as the public `*Registry` methods, so the pipeline can pass either through one interface (Task 9).

**Files:**
- Modify: `internal/registry/replace.go`, `dataaccess.go`, `clientcalls.go`, `infra.go`, `references.go`, `generated.go`, `schemacolumns.go`, `resolve_write.go`
- Create: `internal/registry/applyfile.go`, `internal/registry/applyfile_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/registry/applyfile_test.go`:

```go
package registry

import (
	"context"
	"errors"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

func TestApplyFileRollsBackEverythingOnFailure(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	old := model.File{Path: "a.go", Language: "go", ContentHash: "old"}
	if err := r.ReplaceFile(ctx, run.ID, &old, nil, nil); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	f := model.File{Path: "a.go", Language: "go", ContentHash: "new"}
	err = r.ApplyFile(ctx, run.ID, &f, nil, nil, func(w *FileTx) error {
		if err := w.ReplaceFileReferences(ctx, run.ID, f.ID, []Reference{{Name: "x", Kind: "call", Line: 1}}, nil); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("ApplyFile: %v, want boom", err)
	}
	var hash string
	if err := db.QueryRowContext(ctx, `SELECT content_hash FROM files WHERE index_run_id = ? AND path = 'a.go'`, run.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "old" {
		t.Fatalf("after a failed ApplyFile the file row has hash %q, want the old row", hash)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM symbol_references WHERE index_run_id = ?`, run.ID); n != 0 {
		t.Fatalf("%d references survived a rolled-back ApplyFile", n)
	}

	err = r.ApplyFile(ctx, run.ID, &f, nil, nil, func(w *FileTx) error {
		return w.ReplaceFileReferences(ctx, run.ID, f.ID, []Reference{{Name: "x", Kind: "call", Line: 1}}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM symbol_references WHERE file_id = ?`, f.ID); n != 1 {
		t.Fatalf("references = %d, want 1", n)
	}
}

func TestFileTxRefusesAnotherFile(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.go", Language: "go", ContentHash: "h"}
	err = r.ApplyFile(ctx, run.ID, &f, nil, nil, func(w *FileTx) error {
		return w.AddGeneratedFrom(ctx, run.ID, f.ID+1, nil)
	})
	if err == nil {
		t.Fatal("a FileTx wrote rows for a file it does not hold")
	}
}
```

(`mustCount` is in `runstats_tx_test.go` from Task 6; if it is not there, `grep -n 'func mustCount' internal/registry/*_test.go` and use the existing helper; if none exists add `func mustCount(t *testing.T, db *store.DB, q string, args ...any) int64` to this test file.)

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/registry/ -run 'ApplyFile|FileTxRefuses' -v`
Expected: FAIL to compile, `r.ApplyFile undefined`, `undefined: FileTx`.

- [ ] **Step 3: Split each method into a tx function and a wrapper**

For each of the seven methods other than `ReplaceFile`, apply this exact pattern (shown for `ReplaceFileReferences`):

```go
func (r *Registry) ReplaceFileReferences(ctx context.Context, runID, fileID int64, refs []Reference, imports []Import) error {
	if len(refs) == 0 && len(imports) == 0 {
		return nil
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: replace file references: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceFileReferencesTx(ctx, tx, runID, fileID, refs, imports); err != nil {
		return err
	}
	return tx.Commit()
}

// replaceFileReferencesTx is ReplaceFileReferences on a caller's transaction.
func replaceFileReferencesTx(ctx context.Context, tx *sql.Tx, runID, fileID int64, refs []Reference, imports []Import) error {
	// the two loops, unchanged, ending in `return nil`
}
```

Rules:
- The tx function holds everything between `defer func() { _ = tx.Rollback() }()` and the final `return tx.Commit()` (or the `if err := tx.Commit()` block), unchanged, with `return nil` (or `return inserted, nil`) at the end.
- Early "nothing to do" returns and validation that ran **before** `BeginTx` move into the tx function too, at its top, so `FileTx` callers get them; the wrapper keeps its own early return as well.
- If the body reads a field of `r` (`r.now`, `r.batchSize`, `r.producerVersion`), make the tx function a method: `func (r *Registry) replaceFileAnalysisTx(...)`.
- Names: `replaceFileAnalysisTx`, `replaceFileCallsTx`, `replaceFileInfraTx`, `replaceFileReferencesTx`, `addGeneratedFromTx`, `addSchemaColumnsTx`, `addResolvedEdgesTx` (returns `(int, error)`).

For `ReplaceFile`, split at the same points:
- `func prepareReplace(file *model.File, symbols []model.Symbol, edges []model.Edge, opts []ReplaceOption) (replaceOpts, map[int64]int, error)` holds the nil check, the option loop, symbol validation, the placeholder map and edge validation.
- `func (r *Registry) replaceFileTx(ctx context.Context, tx *sql.Tx, runID int64, file *model.File, symbols []model.Symbol, edges []model.Edge, o replaceOpts, placeholders map[int64]int) error` holds everything from the `mutation_seq` bump to `noteVectorChange`, ending `return nil`.
- `ReplaceFile` becomes: `prepareReplace` → `BeginWrite` → `defer Rollback` → `replaceFileTx` → `Commit` (keeping the `"registry: ReplaceFile %q: begin: %w"` / `"...commit: %w"` messages).

- [ ] **Step 4: Add ApplyFile and FileTx**

Create `internal/registry/applyfile.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

// FileTx is one file's write transaction inside ApplyFile. Its methods have
// the signatures of the Registry methods of the same name, so a caller can
// write through either; each refuses rows for any run or file but its own.
type FileTx struct {
	tx     *sql.Tx
	r      *Registry
	runID  int64
	fileID int64
}

func (w *FileTx) check(runID, fileID int64) error {
	if runID != w.runID || fileID != w.fileID {
		return fmt.Errorf("registry: FileTx for run %d file %d asked to write run %d file %d",
			w.runID, w.fileID, runID, fileID)
	}
	return nil
}

func (w *FileTx) ReplaceFileAnalysis(ctx context.Context, runID, fileID int64, accesses []TableAccess, usages []ConfigUsage) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return w.r.replaceFileAnalysisTx(ctx, w.tx, runID, fileID, accesses, usages)
}

func (w *FileTx) ReplaceFileCalls(ctx context.Context, runID, fileID int64, calls []ClientCall) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return w.r.replaceFileCallsTx(ctx, w.tx, runID, fileID, calls)
}

func (w *FileTx) ReplaceFileInfra(ctx context.Context, runID, fileID int64, units []InfraUnitRecord, keySets []InfraKeySetRecord, problems []InfraProblem) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return w.r.replaceFileInfraTx(ctx, w.tx, runID, fileID, units, keySets, problems)
}

func (w *FileTx) ReplaceFileReferences(ctx context.Context, runID, fileID int64, refs []Reference, imports []Import) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return replaceFileReferencesTx(ctx, w.tx, runID, fileID, refs, imports)
}

func (w *FileTx) AddGeneratedFrom(ctx context.Context, runID, fileID int64, rows []GeneratedFrom) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return w.r.addGeneratedFromTx(ctx, w.tx, runID, fileID, rows)
}

func (w *FileTx) AddSchemaColumns(ctx context.Context, runID, fileID int64, rows []SchemaColumn) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return w.r.addSchemaColumnsTx(ctx, w.tx, runID, fileID, rows)
}

// AddResolvedEdges adds edges produced while analysing this file. They may
// point anywhere in the run, so only the run is checked.
func (w *FileTx) AddResolvedEdges(ctx context.Context, runID int64, edges []model.Edge) (int, error) {
	if runID != w.runID {
		return 0, fmt.Errorf("registry: FileTx for run %d asked to write run %d", w.runID, runID)
	}
	return w.r.addResolvedEdgesTx(ctx, w.tx, runID, edges)
}

// ApplyFile replaces one file's contribution to a run and writes every
// further row of that file, all in one write transaction. After the file row
// is written (file.ID set, symbols' IDs set), rest is called with a FileTx;
// if rest returns an error nothing of the file's new state lands and the old
// rows, old content hash included, stay as they were.
func (r *Registry) ApplyFile(
	ctx context.Context,
	runID int64,
	file *model.File,
	symbols []model.Symbol,
	edges []model.Edge,
	rest func(*FileTx) error,
	opts ...ReplaceOption,
) error {
	o, placeholders, err := prepareReplace(file, symbols, edges, opts)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: ApplyFile %q: begin: %w", file.Path, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.replaceFileTx(ctx, tx, runID, file, symbols, edges, o, placeholders); err != nil {
		return err
	}
	if rest != nil {
		if err := rest(&FileTx{tx: tx, r: r, runID: runID, fileID: file.ID}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: ApplyFile %q: commit: %w", file.Path, err)
	}
	return nil
}
```

Adjust each `w.r.xxxTx` / package-function call to how you defined it in Step 3 (method or function). If a type name differs (`ClientCall`, `InfraUnitRecord`, `GeneratedFrom`, `SchemaColumn`), use the one in the method you split.

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/registry/ -run 'ApplyFile|FileTxRefuses|ReplaceFile|References|Generated|SchemaColumn|ResolvedEdges' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/... ./internal/resolve/...` → PASS.

- [ ] **Step 6: Lint and commit**

```bash
golangci-lint run ./internal/registry/...
git add internal/registry
git commit -m "registry: ApplyFile writes a changed file and all of its rows in one transaction"
```

---

## Task 9: The incremental path writes each file with `ApplyFile`

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/incremental.go:425-480` and `:946-1150` (`writeIncrementalAnalysis`, `writeIncrementalReferences`); `internal/registry/applyfile.go` (Task 8); `internal/pipeline/incremental_atomic_test.go` (Task 7).
- Do not touch: `internal/registry/` except deleting `WithHashPending`/`SetFileContentHash` and their test.
- Done when: `go test -race ./internal/pipeline/... ./internal/registry/...` passes and the W0 equivalence and crashpoint suites pass.
- Depends on: Task 8; W0 "equivalence and history replay"; W0 "crashpoint harness" (the crash between the file row and its references is one of its crashpoints).

**Files:**
- Modify: `internal/pipeline/incremental.go`, `internal/pipeline/incremental_atomic_test.go`, `internal/registry/replace.go`
- Delete: `internal/registry/replace_hash_test.go`

- [ ] **Step 1: Change the test to the stronger guarantee**

In `TestFailedFileWriteIsRetriedNextSync`, after the failed `Incremental` call, add before the second `Diff`:

```go
	var hash string
	if err := h.db.QueryRowContext(ctx,
		`SELECT content_hash FROM files WHERE index_run_id = ? AND path = 'a.go'`, h.runID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == "" {
		t.Fatal("a failed write left a file row with no hash: ApplyFile must roll the whole file back")
	}
	if names := h.symbolNames(); !containsValue(names, "Old") {
		t.Fatalf("after a failed write the old symbols are gone: %v", names)
	}
```

and at the end of the file:

```go
func containsValue(m map[string]string, v string) bool {
	for k, x := range m {
		if x == v || k == v {
			return true
		}
	}
	return false
}
```

(`symbolNames` returns a map; check its key/value meaning at `incremental_test.go:130` and keep only the comparison that applies.)

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/pipeline/ -run TestFailedFileWriteIsRetriedNextSync -v`
Expected: FAIL, `a failed write left a file row with no hash`.

- [ ] **Step 3: Write through one interface**

In `internal/pipeline/incremental.go`, add:

```go
// fileRowWriter is what writeIncrementalAnalysis and writeIncrementalReferences
// write through: a *registry.FileTx inside ApplyFile.
type fileRowWriter interface {
	AddResolvedEdges(ctx context.Context, runID int64, edges []model.Edge) (int, error)
	ReplaceFileAnalysis(ctx context.Context, runID, fileID int64, accesses []registry.TableAccess, usages []registry.ConfigUsage) error
	ReplaceFileCalls(ctx context.Context, runID, fileID int64, calls []registry.ClientCall) error
	ReplaceFileInfra(ctx context.Context, runID, fileID int64, units []registry.InfraUnitRecord, keySets []registry.InfraKeySetRecord, problems []registry.InfraProblem) error
	ReplaceFileReferences(ctx context.Context, runID, fileID int64, refs []registry.Reference, imports []registry.Import) error
	AddGeneratedFrom(ctx context.Context, runID, fileID int64, rows []registry.GeneratedFrom) error
	AddSchemaColumns(ctx context.Context, runID, fileID int64, rows []registry.SchemaColumn) error
}
```

Change the parameter `reg *registry.Registry` of `writeIncrementalAnalysis` and `writeIncrementalReferences` to `reg fileRowWriter` (keep the name `reg` so the bodies do not change). If either body calls a `reg` method not in the interface, stop and report.

Replace the per-file block from `replaceOpts = append(replaceOpts, registry.WithHashPending())` through the `SetFileContentHash` call (Task 7) with:

```go
			err := reg.ApplyFile(ctx, runID, &f, symbols, nil, func(w *registry.FileTx) error {
				if afterReplaceFileForTest != nil {
					if err := afterReplaceFileForTest(ch.Path); err != nil {
						return err
					}
				}
				// ApplyFile has written real row ids back into symbols and f,
				// so the staged analysis rows can be attributed now.
				if err := writeIncrementalAnalysis(ctx, w, runID, f.ID, facts, symbols); err != nil {
					return fmt.Errorf("analysis for %s: %w", ch.Path, err)
				}
				if err := w.AddGeneratedFrom(ctx, runID, f.ID, generatedRows(facts.Analysis.Generated)); err != nil {
					return fmt.Errorf("generated header of %s: %w", ch.Path, err)
				}
				if err := w.AddSchemaColumns(ctx, runID, f.ID, schemaColumnRows(facts.Analysis.Columns)); err != nil {
					return fmt.Errorf("schema columns of %s: %w", ch.Path, err)
				}
				if err := writeIncrementalReferences(ctx, w, runID, f.ID, facts); err != nil {
					return fmt.Errorf("references for %s: %w", ch.Path, err)
				}
				return nil
			}, replaceOpts...)
			if err != nil {
				return stats, fmt.Errorf("replace %s: %w", ch.Path, err)
			}
```

Keep the explanatory comments that were above each call in the old block, moved inside the callback.

- [ ] **Step 4: Remove the stop-gap**

Delete `WithHashPending`, the `hashPending` field, the `hash` local in `ReplaceFile` (pass `file.ContentHash` again), and `SetFileContentHash` from `internal/registry/replace.go`. `git rm internal/registry/replace_hash_test.go`.

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/pipeline/ -run 'TestFailedFileWriteIsRetriedNextSync|TestIncremental' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/... ./internal/cli/...` → PASS.
Run the W0 equivalence (history replay) and crashpoint suites by the names given in the W0 plan → PASS.

- [ ] **Step 6: Lint and commit**

```bash
golangci-lint run ./internal/pipeline/... ./internal/registry/...
git add internal/pipeline/incremental.go internal/pipeline/incremental_atomic_test.go internal/registry/replace.go
git commit -m "incremental: a changed file's rows land in one transaction or not at all"
```

---

## Task 10: Read-only location detection without a write probe

**Agent brief**
- Model: sonnet
- Read first: `internal/store/sqlite.go:183-218` (`buildDSN`) and `:313-330` (`readOnlyLocation`); `internal/store/netfs_linux.go`, `netfs_darwin.go`, `netfs_other.go` (the build-tag pattern); `internal/cli/index_safety_test.go:231-260` (`TestReadOnlyIndexCanBeQueried`, must keep passing).
- Do not touch: `internal/cli/`.
- Done when: `go test -race ./internal/store/ -run ReadOnlyLocation -v`, `go test -race ./internal/cli/ -run TestReadOnlyIndexCanBeQueried -v` pass; `GOOS=windows go vet ./internal/store/` and `GOOS=freebsd go vet ./internal/store/` pass.
- Depends on: Task 1.

**What changes and why (README A6, with the correction above):** every read-only open created and removed a `.rc-write-probe-*` file in the index directory, a write from a reader that changes the directory's mtime and fails noisily under sandboxing. It is replaced by asking the OS: a read-only mount (`statfs` flags / Windows volume flags), or a directory this process may not write (`access(2)` with `W_OK`). Failing closed (treating "unknown" as writable) is **not** done: on a writable volume with a `chmod 555` directory, SQLite cannot create `-shm`, and `TestReadOnlyIndexCanBeQueried` would break.

**Files:**
- Modify: `internal/store/sqlite.go`
- Create: `internal/store/rofs_unix.go`, `internal/store/rofs_windows.go`, `internal/store/rofs_other.go`, `internal/store/rofs_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/store/rofs_test.go`:

```go
package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Deciding whether an index directory is read-only must not write to it.
// The old probe created and removed a file, which moves the directory's mtime.
func TestReadOnlyLocationDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(dir, past, past); err != nil {
		t.Fatal(err)
	}
	if readOnlyLocation(path) {
		t.Fatal("a writable temp directory reported read-only")
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.ModTime().Equal(past) {
		t.Fatalf("readOnlyLocation wrote to the directory (mtime %s, was %s)", fi.ModTime(), past)
	}
}

func TestReadOnlyLocationSeesAnUnwritableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory modes do not bind here")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "index.db")
	if err := os.WriteFile(path, nil, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if !readOnlyLocation(path) {
		t.Fatal("a chmod 555 directory reported writable")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/store/ -run ReadOnlyLocation -v`
Expected: `TestReadOnlyLocationDoesNotWrite` FAIL (`readOnlyLocation wrote to the directory`); the other PASS.

- [ ] **Step 3: Implement per platform**

`internal/store/rofs_unix.go`:

```go
//go:build unix

package store

import "golang.org/x/sys/unix"

// dirReadOnly reports whether this process cannot create files in dir: a
// read-only mount, or a directory it may not write. It writes nothing.
func dirReadOnly(dir string) bool {
	var st unix.Statvfs_t
	if err := unix.Statvfs(dir, &st); err == nil && st.Flag&unix.ST_RDONLY != 0 {
		return true
	}
	return unix.Access(dir, unix.W_OK) != nil
}
```

Check before committing: `GOOS=darwin go vet ./internal/store/`, `GOOS=linux go vet ./internal/store/`, `GOOS=freebsd go vet ./internal/store/`, `GOOS=openbsd go vet ./internal/store/`. If `unix.Statvfs` or `unix.ST_RDONLY` is missing for one of them in golang.org/x/sys v0.50.0, split the file: on darwin and the BSDs use `var st unix.Statfs_t; unix.Statfs(dir, &st)` and `st.Flags&unix.MNT_RDONLY != 0` (FreeBSD: `st.Flags`, OpenBSD: `st.F_flags`), keeping the `unix.Access` line. Report the split.

`internal/store/rofs_windows.go`:

```go
//go:build windows

package store

import (
	"golang.org/x/sys/windows"
)

// dirReadOnly reports whether dir is on a read-only volume. Directory ACLs
// are not checked: SQLite on Windows does not need to create -shm next to a
// read-only database the way it does on Unix.
func dirReadOnly(dir string) bool {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return false
	}
	vol := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &vol[0], uint32(len(vol))); err != nil {
		return false
	}
	var flags uint32
	if err := windows.GetVolumeInformation(&vol[0], nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return false
	}
	return flags&windows.FILE_READ_ONLY_VOLUME != 0
}
```

`internal/store/rofs_other.go`:

```go
//go:build !unix && !windows

package store

// dirReadOnly is not known on this platform; the reader opens normally.
func dirReadOnly(string) bool { return false }
```

In `internal/store/sqlite.go`, replace the body of `readOnlyLocation` after the `-wal` check with `return dirReadOnly(filepath.Dir(path))`, and update its comment: "It writes nothing: it asks the OS whether the volume is read-only or the directory unwritable." Remove the `os.CreateTemp` probe. If `windows.FILE_READ_ONLY_VOLUME` is not defined in x/sys v0.50.0, define `const fileReadOnlyVolume = 0x00080000` in the windows file and use it.

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/store/ -run ReadOnlyLocation -v` → PASS.
Run: `go test -race ./internal/cli/ -run 'TestReadOnlyIndexCanBeQueried' -v` → PASS.
Run: `for os in linux darwin freebsd openbsd netbsd windows; do GOOS=$os go vet ./internal/store/ || echo "FAIL $os"; done` → no FAIL line.
Run: `go vet ./... && go test -race ./internal/store/...` → PASS.

- [ ] **Step 5: Lint and commit**

```bash
golangci-lint run ./internal/store/...
git add internal/store/sqlite.go internal/store/rofs_unix.go internal/store/rofs_windows.go internal/store/rofs_other.go internal/store/rofs_test.go
git commit -m "store: opening an index read-only no longer creates a probe file next to it"
```

---

## Task 11: `CommitRun` refuses to publish while bulk-load objects are still dropped

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/bulkload.go:20-110,200-250`; `internal/registry/registry.go:236-300` (`CommitRun`); `internal/cli/index.go:540-570` (RestoreDeferred before CommitRun).
- Do not touch: `internal/cli/`.
- Done when: `go test -race ./internal/registry/ -run TestCommitRunRefusesWithDeferredSchema -v` and `go test -race ./internal/registry/... ./internal/cli/...` pass.
- Depends on: Task 4.

**Files:**
- Modify: `internal/registry/registry.go`
- Create: `internal/registry/commit_deferred_test.go`

- [ ] **Step 1: Write the failing test**

```go
package registry

import (
	"context"
	"errors"
	"testing"
)

// Publishing a run while its bulk-load indexes and triggers are dropped would
// serve queries with no index and run stats that no trigger keeps honest.
func TestCommitRunRefusesWithDeferredSchema(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.DeferBulkObjects(ctx); err != nil {
		t.Fatal(err)
	}
	err = r.CommitRun(ctx, run.ID)
	if !errors.Is(err, ErrDeferredSchema) {
		t.Fatalf("CommitRun with deferred objects: %v, want ErrDeferredSchema", err)
	}
	if n := mustCount(t, db, `SELECT committed FROM index_runs WHERE id = ?`, run.ID); n != 0 {
		t.Fatal("the run was published")
	}
	if _, err := r.RestoreDeferred(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.CommitRun(ctx, run.ID); err != nil {
		t.Fatalf("CommitRun after RestoreDeferred: %v", err)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/registry/ -run TestCommitRunRefusesWithDeferredSchema -v`
Expected: FAIL to compile, `undefined: ErrDeferredSchema`.

- [ ] **Step 3: Implement**

In `internal/registry/registry.go`, next to `ErrRunNotFound`:

```go
// ErrDeferredSchema: a run cannot be published while indexes or triggers
// dropped for a bulk load (DeferBulkObjects) have not been restored.
var ErrDeferredSchema = errors.New("registry: bulk-load indexes or triggers are not restored")
```

In `CommitRun`, right after the `defer func() { _ = tx.Rollback() }()`, add:

```go
	var deferred int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM deferred_schema`).Scan(&deferred); err != nil {
		return fmt.Errorf("registry: commit run %d: read deferred schema: %w", runID, err)
	}
	if deferred > 0 {
		return fmt.Errorf("registry: commit run %d: %d object(s): %w", runID, deferred, ErrDeferredSchema)
	}
```

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/registry/ -run 'TestCommitRunRefusesWithDeferredSchema|Commit|Bulk' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/registry/... ./internal/cli/... ./internal/pipeline/...` → PASS. A CLI failure with `ErrDeferredSchema` is a real path that published a run with dropped indexes; report it with the test name, do not weaken the check.

- [ ] **Step 5: Lint and commit**

```bash
golangci-lint run ./internal/registry/...
git add internal/registry/registry.go internal/registry/commit_deferred_test.go
git commit -m "registry: an index run is never published while its bulk-load indexes are dropped"
```

---
## Task 12: A2 — bind references before a full index publishes (opt-in), and always in `watch`'s bulk pass

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/index.go:345-360,540-600,842-851` (`runIndex`, the RestoreDeferred → CommitRun block, `resolveAfterRebuild`); `internal/cli/resolve.go:115-205,336-346` (what `resolve` runs and in which order); `internal/cli/watch.go:220-250` (bulk pass); `internal/config/storage.go` (Task 2); `internal/cli/root.go:36-60` (`Global`).
- Do not touch: `internal/pipeline/`, `internal/registry/`, `internal/cli/resolve.go`.
- Done when: `go test -race ./internal/cli/ -run 'ResolveBeforePublish|WatchBulk' -v` and `go test -race ./internal/cli/...` pass; the W0 equivalence suite passes with the key on.
- Depends on: Task 11 (CommitRun refuses dropped indexes, so binding runs after RestoreDeferred), Task 6; W0 "equivalence".

**What changes.** Today a full `index` publishes a run whose references are all `pending`; agents query it unbound until `graphlume resolve` runs. With `storage.resolve_before_publish: true` (user config, off by default for one release, M18), `index` runs the same binding passes `resolve` runs first (`MarkFileRollupStale`, `pipeline.Resolve`, `BindTableAccesses`, `BindConfigUsages`) on the staging run after `RestoreDeferred` and before `CommitRun`, so the first revision a reader sees is bound. Compiler passes (SCIP import, go/types) stay in `resolve`: they are slow and optional. `watch`'s bulk pass (more than `watchBulkThreshold` files) always binds before publishing, because today it leaves the live index unbound until someone runs `resolve` and `watch` never does (README A2).

**Files:**
- Modify: `internal/config/storage.go`, `internal/cli/index.go`, `internal/cli/watch.go`, `internal/cli/root.go`, `docs/user-manual.md`
- Create: `internal/cli/resolve_staging.go`, `internal/cli/resolve_before_publish_test.go`
- Modify (test): `internal/cli/watch_bulk_test.go`

- [ ] **Step 1: Write the failing test**

Create `internal/cli/resolve_before_publish_test.go`:

```go
package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func refFigures(t *testing.T, dbPath string) (pending, resolved, edges int64) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	q := func(sql string) int64 {
		var n int64
		if err := db.QueryRowContext(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := `(SELECT id FROM index_runs WHERE committed = 1)`
	return q(`SELECT count(*) FROM symbol_references WHERE resolution = 'pending' AND index_run_id = ` + run),
		q(`SELECT count(*) FROM symbol_references WHERE resolution = 'resolved' AND index_run_id = ` + run),
		q(`SELECT count(*) FROM edges WHERE index_run_id = ` + run)
}

func TestResolveBeforePublishGivesTheSameGraphAsIndexThenResolve(t *testing.T) {
	// Reference: index, then resolve without compilers.
	refRoot, refDB := builtProject(t)
	if out, err := run(t, refRoot, "resolve", "--accuracy", "fast", "--no-scip"); err != nil {
		t.Fatalf("resolve: %v\n%s", err, out)
	}
	_, wantResolved, wantEdges := refFigures(t, refDB)

	// Same repository, key on: index alone.
	root := seedMixedRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  resolve_before_publish: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	pending, resolved, edges := refFigures(t, filepath.Join(root, IndexDir, IndexFile))
	if pending != 0 {
		t.Fatalf("%d references still pending in the first published revision", pending)
	}
	if resolved != wantResolved || edges != wantEdges {
		t.Fatalf("resolved=%d edges=%d, want %d %d as from index then resolve", resolved, edges, wantResolved, wantEdges)
	}
}

func TestResolveBeforePublishIsOffByDefault(t *testing.T) {
	_, dbPath := builtProject(t)
	if pending, _, _ := refFigures(t, dbPath); pending == 0 {
		t.Fatal("with the key unset, index bound references; it must not change for one release")
	}
}
```

If `resolve` has no `--accuracy` or `--no-scip` flag (`grep -n 'Flags()' internal/cli/resolve.go`), use the flags that skip go/types and SCIP import, and report. If `seedMixedRepo` produces no references at all, `TestResolveBeforePublishIsOffByDefault` cannot discriminate; then add one Go file with a cross-file call to the repository inside the test before `init`, and report.

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/cli/ -run 'ResolveBeforePublish' -v`
Expected: `TestResolveBeforePublishGivesTheSameGraphAsIndexThenResolve` FAIL (`N references still pending in the first published revision`); `...IsOffByDefault` PASS.

- [ ] **Step 3: Add the key**

In `internal/config/storage.go`, add to `StorageUserConfig`:

```go
	// ResolveBeforePublish makes a full index bind references (the passes
	// `graphlume resolve` runs, without the compiler ones) before it publishes
	// the new revision, so no reader ever sees it unbound.
	ResolveBeforePublish bool `yaml:"resolve_before_publish,omitempty"`
```

In `internal/cli/root.go` `type Global struct`, add:

```go
	// resolveBeforePublish makes runIndex bind references before publishing
	// whatever the user config says. watch's bulk pass sets it.
	resolveBeforePublish bool
```

- [ ] **Step 4: Bind on the staging run**

Create `internal/cli/resolve_staging.go`:

```go
package cli

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// stagedBinding is what binding the staging run did, for the index report.
type stagedBinding struct {
	Resolved   int64
	Tables     int
	ConfigKeys int
}

// bindStaging runs, on a run nobody can read yet, the passes `graphlume
// resolve` runs before its compiler passes, in the same order.
func bindStaging(ctx context.Context, reg *registry.Registry, runID int64) (stagedBinding, error) {
	var out stagedBinding
	if err := reg.MarkFileRollupStale(ctx, runID); err != nil {
		return out, err
	}
	stats, err := pipeline.Resolve(ctx, reg, runID, pipeline.ResolveOptions{BatchSize: resolveBatchSize})
	if err != nil {
		return out, fmt.Errorf("bind references: %w", err)
	}
	out.Resolved = stats.Resolved
	access, err := reg.BindTableAccesses(ctx, runID)
	if err != nil {
		return out, fmt.Errorf("link database queries: %w", err)
	}
	cfgUse, err := reg.BindConfigUsages(ctx, runID)
	if err != nil {
		return out, fmt.Errorf("link configuration keys: %w", err)
	}
	out.Tables, out.ConfigKeys = int(access.Bound), int(cfgUse.Bound)
	return out, nil
}
```

(Adjust the `int(...)` conversions to the real types of `AccessBindStats.Bound` and `ConfigBindStats.Bound`.)

In `internal/cli/index.go` `runIndex`, right after the `if bulk { ... RestoreDeferred ... }` block and before `g.semanticRuntime().embed(ctx, reg, run.ID)`, add:

```go
	// Bind before publishing (storage.resolve_before_publish, or watch's bulk
	// pass), so the first revision a reader sees has its references bound.
	bindFirst := cfg.Storage.ResolveBeforePublish || g.resolveBeforePublish
	var bound stagedBinding
	if bindFirst {
		stopBind := busy(cmd.OutOrStdout(), g, "Binding cross-file references")
		bound, err = bindStaging(ctx, reg, run.ID)
		stopBind()
		if err != nil {
			commitSpin.Finish("Index build failed")
			return fmt.Errorf("before publishing: %w", err)
		}
	}
```

(If `err` is not declared at that point, use `var berr error` and `bound, berr = ...`.) Right after `committed = true`, add:

```go
	if bindFirst {
		// The figures every relationship answer opens with, for the bound
		// revision; resolve writes them the same way.
		if err := reg.RefreshRunStats(ctx, run.ID); err != nil {
			return fmt.Errorf("store run figures: %w", err)
		}
	}
```

In the report section, where the output tells the user references are "bound by `graphlume resolve`", print instead, when `bindFirst`: `Bound %d references before publishing` (with `bound.Resolved`), and leave the "Next: graphlume resolve" hint only for the compiler passes. Add `ReferencesBound int64 \`json:"references_bound,omitempty"\`` to `indexReport` and set it from `bound.Resolved`.

- [ ] **Step 5: Watch's bulk pass always binds**

In `internal/cli/watch.go`, add:

```go
// watchBulkIndex runs index for watch's bulk pass. It always binds references
// before publishing: watch never runs resolve, so a bulk pass that published
// unbound would leave the live index unbound until someone did.
func watchBulkIndex(g *Global, index func() error) error {
	g.resolveBeforePublish = true
	defer func() { g.resolveBeforePublish = false }()
	return index()
}
```

and inside the bulk branch replace `return runIndex(reCmd, g, 0, false, "", nil)` with:

```go
					return watchBulkIndex(g, func() error { return runIndex(reCmd, g, 0, false, "", nil) })
```

Append to `internal/cli/watch_bulk_test.go`:

```go
// The bulk pass binds before publishing; the flag does not outlive it.
func TestWatchBulkIndexBindsBeforePublishing(t *testing.T) {
	g := &Global{}
	saw := false
	if err := watchBulkIndex(g, func() error { saw = g.resolveBeforePublish; return nil }); err != nil {
		t.Fatal(err)
	}
	if !saw {
		t.Fatal("the bulk pass ran index without binding before publishing")
	}
	if g.resolveBeforePublish {
		t.Fatal("bind-before-publish stayed on after the bulk pass")
	}
}
```

That runIndex honours `g.resolveBeforePublish` is covered by `TestResolveBeforePublishGivesTheSameGraphAsIndexThenResolve` (the same `bindFirst` expression).

- [ ] **Step 6: Run the tests**

Run: `go test -race ./internal/cli/ -run 'ResolveBeforePublish|WatchBulk' -v` → PASS (write `TestWatchBulkIndexBindsBeforePublishing` before Step 5's code and see it fail to compile first).
Run: `go vet ./... && go test -race ./internal/cli/... ./internal/config/...` → PASS. Run the W0 equivalence suite once with `storage.resolve_before_publish: true` in its isolated config home → PASS.

- [ ] **Step 7: Document the key**

In `docs/user-manual.md`, under the `storage:` YAML block from Task 2 add `  resolve_before_publish: false # bool. index binds references before publishing (no compiler passes)` and a table row:

```
| `storage.resolve_before_publish` | `false` | `graphlume index` binds references (the passes `graphlume resolve` runs, without SCIP import and go/types) before it publishes the new revision, so no query ever sees it unbound. `index` takes longer by the time `resolve` would have taken. `watch` does this on its bulk pass whatever the key says. |
```

- [ ] **Step 8: Lint and commit**

```bash
golangci-lint run ./internal/cli/... ./internal/config/...
git add internal/config/storage.go internal/cli/index.go internal/cli/watch.go internal/cli/root.go \
  internal/cli/resolve_staging.go internal/cli/resolve_before_publish_test.go internal/cli/watch_bulk_test.go docs/user-manual.md
git commit -m "index: opt-in binding of references before a revision is published; watch's bulk pass always binds"
```

---

## Task 13: No FTS `optimize` on every publish; fresh planner statistics on every connection

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/analyze.go` (all); `internal/registry/registry.go:360-372` (CommitRun ends with Analyze); `internal/cli/commands.go:1138-1170` (doctor --vacuum, as changed by Task 5); `internal/cli/resolve.go:336-346`; `internal/store/sqlite.go:60-120`.
- Do not touch: `internal/store/migrations/`.
- Done when: `go test -race ./internal/registry/ -run 'Analyze|OptimizeFTS' -v`, `go test -race ./internal/store/ -run RecycleIdle -v` and `go test -race ./internal/registry/... ./internal/store/... ./internal/cli/...` pass.
- Depends on: Task 4.

**Why.** `Analyze` runs `INSERT INTO files_fts(files_fts) VALUES('optimize')` and the same on `defs_fts` at every `CommitRun`: it rewrites the whole FTS index into one segment, which on a large index is the largest single write of a publish and inflates the WAL (README M11, storage research §4). FTS5's automerge already bounds segment count. The full optimize moves to `doctor --vacuum`. Second, the comment claims `PRAGMA optimize` makes other pooled connections see new `sqlite_stat1`; it does not — SQLite loads statistics when a connection opens or runs `ANALYZE` itself. Idle reader connections are closed after `ANALYZE` (they reopen with fresh statistics), and reader connections get a 15-minute lifetime so a busy one is replaced too.

**Files:**
- Modify: `internal/registry/analyze.go`, `internal/store/sqlite.go`, `internal/cli/commands.go`, `internal/cli/resolve.go`
- Create: `internal/registry/analyze_test.go`, `internal/store/recycle_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/registry/analyze_test.go`:

```go
package registry

import (
	"context"
	"fmt"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

func ftsDataRows(t *testing.T, r *Registry) int64 {
	t.Helper()
	var n int64
	if err := r.db.QueryRowContext(context.Background(), `SELECT count(*) FROM files_fts_data`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnalyzeLeavesFTSSegmentsAlone(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		f := model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent(fmt.Sprintf("package p\nvar word%d = %d\n", i, i))); err != nil {
			t.Fatal(err)
		}
	}
	before := ftsDataRows(t, r)
	if err := r.Analyze(ctx); err != nil {
		t.Fatal(err)
	}
	if after := ftsDataRows(t, r); after != before {
		t.Fatalf("Analyze rewrote the FTS index (%d rows, was %d)", after, before)
	}
	if err := r.OptimizeFTS(ctx); err != nil {
		t.Fatal(err)
	}
	if after := ftsDataRows(t, r); after >= before {
		t.Fatalf("OptimizeFTS did not merge segments (%d rows, was %d)", after, before)
	}
}
```

`internal/store/recycle_test.go`:

```go
package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRecycleIdleClosesIdleReaders(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "r.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for i := 0; i < 4; i++ {
		var x int
		_ = db.QueryRowContext(ctx, `SELECT 1`).Scan(&x)
	}
	if db.Stats().Idle == 0 {
		t.Skip("no idle connection to recycle")
	}
	db.RecycleIdle()
	if n := db.Stats().Idle; n != 0 {
		t.Fatalf("%d idle connections kept their old statistics", n)
	}
	var x int
	if err := db.QueryRowContext(ctx, `SELECT 1`).Scan(&x); err != nil {
		t.Fatalf("the pool does not work after RecycleIdle: %v", err)
	}
}
```

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/registry/ -run 'TestAnalyzeLeavesFTSSegmentsAlone' -v; go test ./internal/store/ -run RecycleIdle -v`
Expected: FAIL to compile (`r.OptimizeFTS undefined`, `db.RecycleIdle undefined`).

- [ ] **Step 3: Implement**

`internal/store/sqlite.go`, after `SeparateWriter`:

```go
// RecycleIdle closes the reader pool's idle connections. SQLite reads
// sqlite_stat1 when a connection opens or runs ANALYZE itself, so after an
// ANALYZE on one connection the others keep planning with the old
// statistics until they are replaced; a closed idle connection reopens with
// the new ones. Busy connections are replaced by the connection lifetime.
func (d *DB) RecycleIdle() {
	n := d.maxIdle
	d.DB.SetMaxIdleConns(0)
	d.DB.SetMaxIdleConns(n)
}
```

Add `maxIdle int` to `DB`, set it in `Open` to the value passed to `SetMaxIdleConns`. In `Open`, replace `db.SetConnMaxLifetime(0)` for the reader pool with:

```go
	// A reader connection is replaced after 15 minutes so that it picks up
	// statistics written by a later ANALYZE (see RecycleIdle). The writer
	// pool keeps its one connection for good.
	if path == "" {
		db.SetConnMaxLifetime(0)
	} else {
		db.SetConnMaxLifetime(15 * time.Minute)
	}
```

(Leave the writer pool from Task 4 at `SetConnMaxLifetime(0)`. In-memory stores must keep their only connection: closing it drops the database.)

`internal/registry/analyze.go`: delete the two `optimize` lines and their comment from `Analyze`; replace the comment above `PRAGMA optimize` with "PRAGMA optimize lets SQLite re-analyze tables whose statistics it judges stale; it does not refresh other connections (see store.DB.RecycleIdle)"; and after it, before `return nil`, add `r.db.RecycleIdle()`. Add:

```go
// OptimizeFTS merges each full-text index into one segment. It rewrites the
// whole index, so it runs only on request (doctor --vacuum), never on every
// publish; FTS5's automerge keeps the segment count bounded in between.
func (r *Registry) OptimizeFTS(ctx context.Context) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: optimize full-text index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range []string{"files_fts", "defs_fts"} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO `+t+`(`+t+`) VALUES('optimize')`); err != nil {
			return fmt.Errorf("registry: optimize %s: %w", t, err)
		}
	}
	return tx.Commit()
}
```

`internal/cli/commands.go` doctor `--vacuum`: before `_, vErr := rw.ExecContext(ctx, "VACUUM")`, add:

```go
						if err := registry.New(rw).OptimizeFTS(ctx); err != nil {
							checks = append(checks, check{Name: "fts optimize", Status: "warn", Detail: err.Error()})
						}
```

`internal/cli/resolve.go`: right after the `RefreshRunStats` call succeeds (line ~342), add:

```go
			// Resolution changed how references split by resolution and
			// how many edges each symbol has; the planner should know.
			_ = reg.Analyze(ctx)
```

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/registry/ -run 'TestAnalyzeLeavesFTSSegmentsAlone|Analyze' -v && go test -race ./internal/store/ -run RecycleIdle -v` → PASS.
Run: `go vet ./... && go test -race ./internal/registry/... ./internal/store/... ./internal/cli/...` → PASS.

- [ ] **Step 5: Lint and commit**

```bash
golangci-lint run ./internal/registry/... ./internal/store/... ./internal/cli/...
git add internal/registry/analyze.go internal/registry/analyze_test.go internal/store/sqlite.go internal/store/recycle_test.go internal/cli/commands.go internal/cli/resolve.go
git commit -m "index: publishing no longer rewrites the whole search index; every reader plans with current statistics"
```

---

## Task 14: Query hints off `idx_refs_run_name`

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/hierarchy.go:45-60`; `internal/registry/valueuse.go:95-105`; `internal/registry/subtypedecl.go:140-146`; `internal/store/migrations/0001_schema.sql:968,982-983`.
- Do not touch: migrations (Task 15), `filelinks.go` (Task 15).
- Done when: `go test -race ./internal/registry/ -run 'RefsHint' -v` and `go test -race ./internal/registry/...` pass; the W0 EQP golden test passes after its goldens for these three queries are regenerated (show the diff in the commit body).
- Depends on: Task 1; W0 "EXPLAIN-plan golden test".

`idx_refs_name_binding (index_run_id, name, resolution, resolved_symbol_id)` has `idx_refs_run_name (index_run_id, name)` as its prefix, so every query that names the latter can name the former with the same range and fewer table lookups; Task 15 then drops `idx_refs_run_name`.

**Files:**
- Modify: `internal/registry/hierarchy.go`, `valueuse.go`, `subtypedecl.go`, and the comments that name `idx_refs_run_name` in `references.go:810`, `reresolve.go:249`, `structure.go:172`, `answers.go:234,395`, `supplychain.go:71`
- Create: `internal/registry/refshint_test.go`

- [ ] **Step 1: Write the failing test**

```go
package registry

import (
	"os"
	"strings"
	"testing"
)

// idx_refs_run_name is dropped by migration 0008; nothing may name it.
func TestRefsHintNoLongerNamesRunName(t *testing.T) {
	for _, f := range []string{"hierarchy.go", "valueuse.go", "subtypedecl.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "INDEXED BY idx_refs_run_name") {
			t.Errorf("%s still forces idx_refs_run_name", f)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/registry/ -run TestRefsHintNoLongerNamesRunName -v` → FAIL for all three files.

- [ ] **Step 3: Implement**

```bash
perl -pi -e 's/INDEXED BY idx_refs_run_name\b/INDEXED BY idx_refs_name_binding/g' internal/registry/hierarchy.go internal/registry/valueuse.go internal/registry/subtypedecl.go
grep -rn 'idx_refs_run_name' internal --include='*.go'
```

For each remaining hit (comments only), change the index name to `idx_refs_name_binding` and, where the comment gives the columns, write `(index_run_id, name, resolution, resolved_symbol_id)`. Leave `bulkload.go` for Task 15.

- [ ] **Step 4: Run the tests**

Run: `go test -race ./internal/registry/ -run 'TestRefsHintNoLongerNamesRunName|Hierarchy|ValueUse|Subtype' -v` → PASS.
Run the W0 EQP golden test; for the three queries the plan line changes from `USING INDEX idx_refs_run_name (index_run_id=? AND name=?)` to `USING COVERING INDEX idx_refs_name_binding (...)` or `USING INDEX idx_refs_name_binding (...)`. Regenerate only those goldens (the W0 plan names the update flag) and check nothing else changed.
Run: `go vet ./... && go test -race ./internal/registry/...` → PASS.

- [ ] **Step 5: Lint and commit**

```bash
golangci-lint run ./internal/registry/...
git add internal/registry
git commit -m "registry: reference lookups by name use the covering name index"
```

---

## Task 15: Migration 0008 — fewer, better indexes; edges must name their source

**Agent brief**
- Model: sonnet
- Read first: `internal/store/migrations/0001_schema.sql:177-207` (edges), `:938-995` (indexes); `internal/store/migrations/0007_markdown_headings.sql`; `internal/store/markdown_headings_schema_test.go` (migration test pattern); `internal/registry/bulkload.go:30-50`; `internal/registry/filelinks.go:35-60` and `filelinks_test.go:140-183`; `internal/registry/callgraph_test.go:155-170`; `internal/graph/hubprune.go:320-340`.
- Do not touch: shipped migrations 0001-0007 (checksummed).
- Done when: `go test -race ./internal/store/ -run Migration0008 -v`, `go test -race ./...` pass; the decision gate in Step 6 is recorded in the commit body.
- Depends on: Task 14, Task 5 (`migrate` holds the lock); W0 "EXPLAIN-plan golden test"; W0 "`doctor --baseline`".

**What 0008 does:**
- references: drops `idx_refs_run_name` (Task 14 moved its users), `idx_refs_file` (`idx_refs_file_line (file_id, start_line)` has it as a prefix and serves the `files` cascade), `idx_refs_status (index_run_id, resolution)`; adds partial `idx_refs_pending ON symbol_references(index_run_id) WHERE resolution = 'pending'` (every pending read spells `resolution = 'pending'` literally: `references.go:250,369`, `reresolve.go:245`, `filecaller.go:68`).
- edges (**gated**, Step 6): `idx_edges_src`/`idx_edges_dst` become `(src_id, kind, index_run_id)` / `(dst_id, kind, index_run_id)` under the same names, so every `INDEXED BY` hint keeps compiling and the foreign-key cascades use them; `idx_edges_src_fk`, `idx_edges_dst_fk` and `idx_edges_conf` go. Eight edge indexes become five (with the UNIQUE autoindex and `idx_edges_evidence`). `fileLinksSQL` stops forcing `idx_edges_conf` and reads the run's edges with `NOT INDEXED`.
- `edges.source` is `NOT NULL` but `''` passes; two triggers refuse it.
- `deferred_schema` rows for the dropped deferrable indexes are deleted, so a later `RestoreDeferred` cannot recreate them.
- `proof_staging` (used by Task 18).

**Files:**
- Create: `internal/store/migrations/0008_storage_indexes.sql`, `internal/store/storage_indexes_schema_test.go`
- Modify: `internal/registry/bulkload.go`, `internal/registry/filelinks.go`, `internal/registry/filelinks_test.go`, `internal/registry/callgraph_test.go`, `internal/capability/captest/synthetic.go`, `internal/graph/bench_test.go`, docs that state the schema version (Step 8)

- [ ] **Step 1: Write the failing migration test**

`internal/store/storage_indexes_schema_test.go`:

```go
package store

import (
	"context"
	"strings"
	"testing"
)

func indexNames(t *testing.T, db *DB, table string) map[string]string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(),
		`SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND tbl_name = ?`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var n, s string
		if err := rows.Scan(&n, &s); err != nil {
			t.Fatal(err)
		}
		out[n] = s
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigration0008Indexes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 7)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO deferred_schema (name, kind, sql, deferred_unix) VALUES ('idx_refs_run_name', 'index', 'CREATE INDEX idx_refs_run_name ON symbol_references (index_run_id, name)', 0)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 8 {
		t.Fatalf("applied %v, %v; want v8 first", applied, err)
	}

	refs := indexNames(t, db, "symbol_references")
	for _, gone := range []string{"idx_refs_run_name", "idx_refs_file", "idx_refs_status"} {
		if _, ok := refs[gone]; ok {
			t.Errorf("%s survived 0008", gone)
		}
	}
	if s := refs["idx_refs_pending"]; !strings.Contains(s, "WHERE resolution = 'pending'") {
		t.Errorf("idx_refs_pending = %q, want a partial index on pending references", s)
	}

	edges := indexNames(t, db, "edges")
	for _, gone := range []string{"idx_edges_conf", "idx_edges_src_fk", "idx_edges_dst_fk"} {
		if _, ok := edges[gone]; ok {
			t.Errorf("%s survived 0008", gone)
		}
	}
	if !strings.Contains(edges["idx_edges_src"], "(src_id, kind, index_run_id)") ||
		!strings.Contains(edges["idx_edges_dst"], "(dst_id, kind, index_run_id)") {
		t.Errorf("edge indexes: %v", edges)
	}

	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM deferred_schema WHERE name = 'idx_refs_run_name'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("deferred_schema still holds a dropped index; RestoreDeferred would recreate it")
	}

	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(1, 1, 1, 'function', 'a', 'a', 'high', 'source_code')`,
		`INSERT INTO symbols(id, index_run_id, file_id, kind, name, fqn, confidence, source) VALUES(2, 1, 1, 'function', 'b', 'b', 'high', 'source_code')`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %.60q: %v", s, err)
		}
	}
	_, err = db.ExecContext(ctx, `INSERT INTO edges (index_run_id, src_id, dst_id, kind, confidence, source, evidence_file, evidence_line)
		VALUES (1, 1, 2, 'CALLS', 'high', '', 'a.go', 1)`)
	if err == nil || !strings.Contains(err.Error(), "edges.source must not be empty") {
		t.Fatalf("an edge with an empty source: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO edges (index_run_id, src_id, dst_id, kind, confidence, source, evidence_file, evidence_line)
		VALUES (1, 1, 2, 'CALLS', 'high', 'source_code', 'a.go', 1)`); err != nil {
		t.Fatalf("a valid edge: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE edges SET source = '' WHERE src_id = 1`); err == nil {
		t.Fatal("an edge's source was blanked by UPDATE")
	}

	if _, err := db.ExecContext(ctx, `INSERT INTO proof_staging (batch_id, kind, row_id) VALUES (1, 'ruled_out', 10)`); err != nil {
		t.Fatalf("proof_staging: %v", err)
	}
}
```

Copy the exact `edges` column list from `0001_schema.sql:177-207`; if an INSERT above names a column that does not exist or misses a NOT NULL one, fix the test, not the schema.

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/store/ -run TestMigration0008Indexes -v`
Expected: FAIL, `applied [], <nil>; want v8 first`.

- [ ] **Step 3: Write the migration**

`internal/store/migrations/0008_storage_indexes.sql`:

```sql
-- 0008_storage_indexes: fewer indexes on the two largest tables, and an
-- edge must say where it came from.
--
-- symbol_references. idx_refs_run_name (index_run_id, name) is a prefix of
-- idx_refs_name_binding, which every name lookup now names. idx_refs_file
-- (file_id) is a prefix of idx_refs_file_line, which also serves the
-- cascade from files. idx_refs_status served one question, which references
-- are still pending; a partial index holds only those rows and is empty once
-- a run is resolved.
DELETE FROM deferred_schema WHERE name IN ('idx_refs_run_name', 'idx_refs_status', 'idx_refs_file');
DROP INDEX IF EXISTS idx_refs_run_name;
DROP INDEX IF EXISTS idx_refs_file;
DROP INDEX IF EXISTS idx_refs_status;
CREATE INDEX IF NOT EXISTS idx_refs_pending
    ON symbol_references (index_run_id) WHERE resolution = 'pending';

-- edges. The run-first src/dst indexes could not serve a foreign-key
-- cascade, which knows only a symbol id, so each had a twin (src_fk,
-- dst_fk). Symbol-first, the same two serve both: a symbol's rowid belongs
-- to one run, so index_run_id after it costs nothing. idx_edges_conf served
-- only the file-link fold, which reads every edge of a run anyway.
DROP INDEX IF EXISTS idx_edges_src;
DROP INDEX IF EXISTS idx_edges_dst;
DROP INDEX IF EXISTS idx_edges_conf;
DROP INDEX IF EXISTS idx_edges_src_fk;
DROP INDEX IF EXISTS idx_edges_dst_fk;
CREATE INDEX idx_edges_src ON edges (src_id, kind, index_run_id);
CREATE INDEX idx_edges_dst ON edges (dst_id, kind, index_run_id);

-- edges.source is NOT NULL, but an empty string passed it, and an edge that
-- cannot say whether a compiler or a heuristic made it cannot be trusted or
-- withdrawn by either.
CREATE TRIGGER edges_source_nonempty_ins BEFORE INSERT ON edges
WHEN NEW.source = ''
BEGIN
    SELECT RAISE(ABORT, 'edges.source must not be empty');
END;
CREATE TRIGGER edges_source_nonempty_upd BEFORE UPDATE OF source ON edges
WHEN NEW.source = ''
BEGIN
    SELECT RAISE(ABORT, 'edges.source must not be empty');
END;

-- proof_staging holds a compiler import's verdicts while they are computed,
-- so they can be applied to the index in one short transaction
-- (registry.ApplyStagedProof). kind says what to do with row_id: mark a
-- reference ruled out, mark it seen against an installed copy, or withdraw
-- a heuristic edge.
CREATE TABLE proof_staging (
    batch_id INTEGER NOT NULL,
    kind     TEXT    NOT NULL CHECK (kind IN ('ruled_out', 'installed', 'withdraw_edge')),
    row_id   INTEGER NOT NULL,
    PRIMARY KEY (batch_id, kind, row_id)
) WITHOUT ROWID;
```

In `internal/registry/bulkload.go`, remove `"idx_refs_run_name"` and `"idx_refs_status"` from `deferrableIndexes` and add `"idx_refs_pending"`.

- [ ] **Step 4: Follow the renamed edge indexes**

- `internal/registry/filelinks.go`: change `FROM edges e INDEXED BY idx_edges_conf` to `FROM edges e NOT INDEXED`, and rewrite the comment above `fileLinksSQL` that describes `idx_edges_conf`: "It reads every edge of the run once, straight from the table (NOT INDEXED: no index leads with the run since 0008, and an index walk would only add a lookup per row), and reaches each endpoint by one primary-key probe."
- `internal/registry/filelinks_test.go` `TestFileLinksReadsEachEdgeOnce`: replace the `idx_edges_conf` check and the "no SCAN" loop with:

```go
	if len(plan) == 0 || !strings.HasPrefix(plan[0], "SCAN e") {
		t.Errorf("the plan does not start with one pass over the edges:\n%s", joined)
	}
	for _, step := range plan[1:] {
		if strings.HasPrefix(step, "SCAN") {
			t.Errorf("the plan contains a second full scan: %q\n%s", step, joined)
		}
	}
```
  and update the comment above the test to say the same.
- `internal/registry/callgraph_test.go:164`: `"idx_refs_file"` → `"idx_refs_file_line"`.
- `internal/capability/captest/synthetic.go:413-436` and `internal/graph/bench_test.go:143-165`: the drop list becomes `idx_edges_src`, `idx_edges_dst`; the create list becomes exactly the two `CREATE INDEX` lines of 0008.
- `grep -rn 'idx_edges_conf\|idx_edges_src_fk\|idx_edges_dst_fk' internal` → only comments remain; update each to describe 0008's indexes.

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/store/ -run TestMigration0008Indexes -v` → PASS.
Run: `go vet ./... && go test -race ./...` → PASS. An `edges.source must not be empty` failure anywhere is a real writer that stores empty sources: report it with the stack; do not drop the trigger.

- [ ] **Step 6: Decision gate for the edge part (W0 EQP golden + benchmarks)**

Run the graph benchmarks on the commit **before** this task and on the working tree, then compare:

```bash
dir=$(mktemp -d)
git stash push --keep-index -q && go test ./internal/graph/ -run '^$' -bench 'Traverse|Neighbours|HubPercentile' -count 10 > "$dir/before.txt"; git stash pop -q
go test ./internal/graph/ -run '^$' -bench 'Traverse|Neighbours|HubPercentile' -count 10 > "$dir/after.txt"
for f in before after; do
  awk '/^Benchmark/ { n[$1]++; s[$1]+=$3 } END { for (k in n) printf "%s %.0f\n", k, s[k]/n[k] }' "$dir/$f.txt" | sort > "$dir/$f.mean"
done
join "$dir/before.mean" "$dir/after.mean" | awk '{ printf "%-60s %12.0f %12.0f %+6.1f%%\n", $1, $2, $3, ($3-$2)*100/$2 }'
```

(`git stash` here only stashes this task's uncommitted edits and pops them back; it touches nothing committed.) Then run the W0 EQP golden test and look at every changed plan.

- **Keep the edge part** if no benchmark is more than 10% slower and no golden plan gained a `SCAN edges`/`SCAN e` (other than `fileLinksSQL`).
- **Otherwise drop the edge part**: delete the `edges` block (the five `DROP INDEX` and two `CREATE INDEX` lines) from 0008, revert Step 4's edge changes (keep `idx_refs_file_line` in `callgraph_test.go`), drop the edge assertions from the migration test, and say so in the commit body. `hubprune.go`'s percentile query (`hubprune.go:320-340`, a whole-run scan through `idx_edges_src`) is the query most likely to regress.

Paste the comparison table into the commit body. Regenerate the EQP goldens that changed as expected and include the diff.

- [ ] **Step 7: Measure the size (MAINTAINER ACTION if it needs a real repository)**

Run W0 `doctor --baseline` on its fixture before and after; expect the index smaller and `sink` time no worse than +5%.

- [ ] **Step 8: Docs**

`grep -rn 'schema v7\|schema version 7\|v7 schema' docs/*.md README.md` and change each current-state statement to v8 (leave historical plans under `docs/plans/` alone). In `docs/architecture-and-implementation.md`, wherever the index list for `edges`/`symbol_references` appears, update it to 0008's.

- [ ] **Step 9: Lint and commit**

```bash
golangci-lint run ./...
git add internal/store/migrations/0008_storage_indexes.sql internal/store/storage_indexes_schema_test.go \
  internal/registry/bulkload.go internal/registry/filelinks.go internal/registry/filelinks_test.go \
  internal/registry/callgraph_test.go internal/capability/captest/synthetic.go internal/graph/bench_test.go docs
git commit -m "store: schema v8 drops five redundant indexes and refuses edges with no source"
```

---
## Task 16: Cold build with `wal_autocheckpoint=0` and one TRUNCATE checkpoint (opt-in, measured)

**Agent brief**
- Model: sonnet
- Read first: `internal/store/compact.go:185-230` (`checkpointWAL`, `isBusy`); `internal/cli/index.go:420-560` (`bulk` path in `runIndex`); `internal/config/storage.go`; `internal/store/sqlite.go` (`Writer`, Task 4).
- Do not touch: `internal/registry/`.
- Done when: `go test -race ./internal/store/ -run WriterAutocheckpoint -v`, `go test -race ./internal/cli/ -run BulkCheckpoint -v` and `go test -race ./internal/store/... ./internal/cli/...` pass. Step 6 is a MAINTAINER ACTION.
- Depends on: Task 4, Task 12 (same `runIndex` region; land after it to avoid conflicts).

During a bulk (first, empty-index) build, every 1000 WAL pages SQLite checkpoints in the committing thread: each checkpoint copies pages that the next batch rewrites. With `storage.bulk_checkpoint: deferred` the writer connection sets `wal_autocheckpoint=0` for the bulk sink, and one `wal_checkpoint(TRUNCATE)` runs after `RestoreDeferred`. The WAL grows to the size of the build in the meantime, which is why it is opt-in and measured (README H-series, storage research §6). Default `auto` keeps today's behaviour.

**Files:**
- Modify: `internal/store/compact.go`, `internal/store/sqlite.go`, `internal/config/storage.go`, `internal/cli/index.go`, `docs/user-manual.md`
- Create: `internal/store/autocheckpoint_test.go`, `internal/cli/bulk_checkpoint_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/store/autocheckpoint_test.go`:

```go
package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestSetWriterAutocheckpoint(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "a.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	read := func() int {
		var n int
		if err := db.Writer().QueryRowContext(ctx, `PRAGMA wal_autocheckpoint`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := db.SetWriterAutocheckpoint(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if n := read(); n != 0 {
		t.Fatalf("wal_autocheckpoint = %d, want 0", n)
	}
	if err := db.SetWriterAutocheckpoint(ctx, DefaultAutocheckpointPages); err != nil {
		t.Fatal(err)
	}
	if n := read(); n != DefaultAutocheckpointPages {
		t.Fatalf("wal_autocheckpoint = %d, want %d", n, DefaultAutocheckpointPages)
	}
	if _, err := CheckpointWAL(ctx, db); err != nil {
		t.Fatal(err)
	}
}
```

`internal/cli/bulk_checkpoint_test.go`:

```go
package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBulkCheckpointDeferredLeavesNoWAL(t *testing.T) {
	root := seedMixedRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  bulk_checkpoint: deferred\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	fi, err := os.Stat(filepath.Join(root, IndexDir, IndexFile) + "-wal")
	if err == nil && fi.Size() != 0 {
		t.Fatalf("-wal is %d bytes after a deferred-checkpoint build, want truncated", fi.Size())
	}
}

func TestBulkCheckpointRejectsUnknownValue(t *testing.T) {
	root := seedMixedRepo(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"),
		[]byte("storage:\n  bulk_checkpoint: sometimes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, root, "init"); err == nil {
		t.Fatal("an unknown storage.bulk_checkpoint was accepted")
	}
}
```

If `init` alone does not validate the config, use `index` for the second test (`grep -n 'Validate()' internal/cli/root.go internal/config/config.go`).

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/store/ -run WriterAutocheckpoint -v; go test ./internal/cli/ -run BulkCheckpoint -v`
Expected: store FAIL to compile (`SetWriterAutocheckpoint`, `DefaultAutocheckpointPages`, `CheckpointWAL` undefined); cli: `...DeferredLeavesNoWAL` may PASS by accident on a tiny repo (that is fine; it guards the wiring), `...RejectsUnknownValue` FAIL.

- [ ] **Step 3: Store helpers**

`internal/store/compact.go`, after `checkpointWAL`:

```go
// CheckpointWAL checkpoints the WAL into the database and truncates it when
// no reader is in the way, falling back to a passive checkpoint. It returns
// the mode that ran.
func CheckpointWAL(ctx context.Context, db *DB) (string, error) {
	return checkpointWAL(ctx, db)
}
```

`internal/store/sqlite.go`:

```go
// DefaultAutocheckpointPages is SQLite's own wal_autocheckpoint default.
const DefaultAutocheckpointPages = 1000

// SetWriterAutocheckpoint sets wal_autocheckpoint on the writer connection
// (the one connection of the writer pool, so the setting stays with it until
// set again). 0 turns automatic checkpoints off.
func (d *DB) SetWriterAutocheckpoint(ctx context.Context, pages int) error {
	_, err := d.Writer().ExecContext(ctx, "PRAGMA wal_autocheckpoint = "+itoa(pages))
	return err
}
```

- [ ] **Step 4: The key and the wiring**

`internal/config/storage.go`, add to `StorageUserConfig`:

```go
	// BulkCheckpoint is "auto" (default: SQLite checkpoints every 1000 WAL
	// pages) or "deferred": a first build turns automatic checkpoints off
	// and checkpoints once, truncating the WAL, after its indexes are built.
	BulkCheckpoint string `yaml:"bulk_checkpoint,omitempty"`
```

and:

```go
// Validate reports a storage: value that is not one of the documented ones.
func (s StorageUserConfig) Validate() error {
	switch s.BulkCheckpoint {
	case "", "auto", "deferred":
	default:
		return fmt.Errorf("storage.bulk_checkpoint: %q, want auto or deferred", s.BulkCheckpoint)
	}
	return nil
}
```

(add `"fmt"` to the imports). In `internal/config/config.go` `func (c Config) Validate() error` (line ~1148, check the receiver), add as the first check:

```go
	if err := c.Storage.Validate(); err != nil {
		return err
	}
```

`internal/cli/index.go` `runIndex`: right after `DeferBulkObjects` succeeds (inside `if bulk {` before the sink starts), add:

```go
		deferredCheckpoint := cfg.Storage.BulkCheckpoint == "deferred"
		if deferredCheckpoint {
			if err := db.SetWriterAutocheckpoint(ctx, 0); err != nil {
				return fmt.Errorf("defer WAL checkpoints: %w", err)
			}
			defer func() { _ = db.SetWriterAutocheckpoint(context.WithoutCancel(ctx), store.DefaultAutocheckpointPages) }()
		}
```

(Use the variable that holds the `*store.DB` in `runIndex`; if `deferredCheckpoint` is needed outside the `if bulk` block, declare it before.) After `RestoreDeferred` succeeds, add:

```go
		if deferredCheckpoint {
			_ = db.SetWriterAutocheckpoint(ctx, store.DefaultAutocheckpointPages)
			if _, err := store.CheckpointWAL(ctx, db); err != nil {
				commitSpin.Finish("Index build failed")
				return fmt.Errorf("checkpoint the build: %w", err)
			}
		}
```

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/store/ -run WriterAutocheckpoint -v && go test -race ./internal/cli/ -run BulkCheckpoint -v` → PASS.
Run: `go vet ./... && go test -race ./internal/store/... ./internal/config/... ./internal/cli/...` → PASS.

- [ ] **Step 6: Measure (MAINTAINER ACTION)**

On the largest repository the maintainer uses, with a fresh `GRAPHLUME_CONFIG_HOME` each time and the index directory removed between runs:

```bash
for mode in auto deferred; do
  printf 'storage:\n  bulk_checkpoint: %s\n' "$mode" > "$GRAPHLUME_CONFIG_HOME/config.yml"
  rm -rf .graphlume && graphlume init >/dev/null
  ( while sleep 1; do stat -f %z .graphlume/index.db-wal 2>/dev/null || stat -c %s .graphlume/index.db-wal; done ) > /tmp/wal-$mode.txt &
  w=$!; /usr/bin/time -l graphlume index --quiet 2> /tmp/time-$mode.txt; kill $w
  echo "$mode wall=$(grep real /tmp/time-$mode.txt) peak_wal=$(sort -n /tmp/wal-$mode.txt | tail -1)"
done
```

Expected shape: two lines, `auto wall=… peak_wal=…`, `deferred wall=… peak_wal=…`. Make `deferred` the default in a later release only if it is ≥ 10% faster and the peak WAL is under 2× the final database size. Record the numbers in `docs/rfc-review/research/storage.md` §6.

- [ ] **Step 7: Docs, lint, commit**

User manual: add `  bulk_checkpoint: auto          # auto | deferred. First build: checkpoint once at the end` under `storage:` and a table row: "`storage.bulk_checkpoint` | `auto` | `deferred`: a first build does not checkpoint the WAL while it writes, and checkpoints once (truncating the WAL) when its indexes are built. Faster on large repositories; the WAL grows to about the size of the index during the build."

```bash
golangci-lint run ./internal/store/... ./internal/config/... ./internal/cli/...
git add internal/store/compact.go internal/store/sqlite.go internal/store/autocheckpoint_test.go \
  internal/config/storage.go internal/config/config.go internal/cli/index.go internal/cli/bulk_checkpoint_test.go docs/user-manual.md
git commit -m "index: opt-in single WAL checkpoint at the end of a first build"
```

---

## Task 17: Publish by flip, reclaim the old revision in short chunks (opt-in)

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/registry.go:236-372` (`CommitRun`), `:426-500` (`ReclaimAbandoned`, `deleteRunRows`); `internal/registry/defs.go` or wherever `deleteDefinitionRows` is (`grep -n 'func deleteDefinitionRows' internal/registry/*.go`); `internal/cli/index.go:560-580,706-770` (`runIndex` after commit, `refreshIndex`); the W0 crashpoint harness (W0 plan).
- Do not touch: `internal/store/migrations/`.
- Done when: `go test -race ./internal/registry/ -run 'Flip|Reclaim' -v`, `go test -race ./internal/registry/... ./internal/cli/...` and the W0 crashpoint suite with a crashpoint between flip and reclaim all pass.
- Depends on: Task 11, Task 13, Task 12 (same `runIndex` region); W0 "crashpoint harness".

**What changes.** `CommitRun` today does validation, counting, digest, rollup rebuild, the flip **and** the deletion of the whole previous revision in one write transaction; on a large index that holds the write lock for seconds and writes a WAL as large as the old revision. With `storage.publish: flip`:
1. *prepare* (`validateRun`, `countRun`, `digest`, `rebuildFileRollup`) runs in its own write transaction on the still-invisible staging run, recording the run's `mutation_seq`;
2. the *flip* transaction re-reads `mutation_seq` (if it moved, it redoes prepare inside the flip — correctness over speed), un-commits the old run and publishes the new one, deleting nothing;
3. `ReclaimRetired` deletes runs with `committed = 0` that are not being written (`status <> 'indexing'`, plus abandoned `indexing` runs when called from `ReclaimAbandoned`) in chunks of files, each chunk a write transaction targeted at ≤ 200 ms, adapting the chunk size.

A retired run keeps `status = 'ready'|'degraded'` and `committed = 0`; readers only ever read `committed = 1` (invariant 3), so nothing new is visible. `ReclaimAbandoned` always reclaims in chunks (behaviour-neutral: those runs were never visible).

**Files:**
- Modify: `internal/registry/registry.go`, `internal/config/storage.go`, `internal/cli/index.go`, `docs/user-manual.md`
- Create: `internal/registry/reclaim.go`, `internal/registry/reclaim_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/registry/reclaim_test.go`:

```go
package registry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

func publishFiles(t *testing.T, r *Registry, n int, word string, opts ...CommitOption) int64 {
	t.Helper()
	ctx := context.Background()
	run, err := r.BeginRun(ctx, "auto", word)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		f := model.File{Path: fmt.Sprintf("f%03d.go", i), Language: "go", ContentHash: word + fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent("package p // "+word)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.CommitRun(ctx, run.ID, opts...); err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func TestFlipLeavesTheOldRunForReclaim(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	old := publishFiles(t, r, 300, "alpha")
	cur := publishFiles(t, r, 300, "beta", WithPublishFlip())

	if n := mustCount(t, db, `SELECT count(*) FROM files WHERE index_run_id = ?`, old); n != 300 {
		t.Fatalf("flip deleted the old run's rows (%d files left)", n)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM index_runs WHERE committed = 1`); n != 1 {
		t.Fatalf("%d committed runs", n)
	}
	if n := mustCount(t, db, `SELECT id FROM index_runs WHERE committed = 1`); n != cur {
		t.Fatalf("committed run %d, want %d", n, cur)
	}

	done, err := r.ReclaimRetired(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if done {
		t.Fatal("a zero budget reclaimed 300 files in one chunk")
	}
	for !done {
		if done, err = r.ReclaimRetired(ctx, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if n := mustCount(t, db, `SELECT count(*) FROM index_runs WHERE id = ?`, old); n != 0 {
		t.Fatal("the retired run survived reclaim")
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files_fts WHERE files_fts MATCH 'alpha'`); n != 0 {
		t.Fatalf("%d search rows of the retired run survived", n)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files_fts WHERE files_fts MATCH 'beta'`); n != 300 {
		t.Fatalf("search rows of the current run: %d, want 300", n)
	}
}

func TestFlipGivesTheSameDigestAsAtomic(t *testing.T) {
	ra, _ := newTestRegistry(t)
	rb, _ := newTestRegistry(t)
	publishFiles(t, ra, 20, "alpha")
	publishFiles(t, rb, 20, "alpha")
	a := publishFiles(t, ra, 20, "beta")
	b := publishFiles(t, rb, 20, "beta", WithPublishFlip())
	ctx := context.Background()
	da, err := ra.RegistryDigest(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	db, err := rb.RegistryDigest(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if da != db {
		t.Fatalf("digest differs: atomic %s, flip %s", da, db)
	}
}

func TestReclaimAbandonedIsChunked(t *testing.T) {
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "x")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		f := model.File{Path: fmt.Sprintf("f%03d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil, WithContent("package p")); err != nil {
			t.Fatal(err)
		}
	}
	ids, err := r.ReclaimAbandoned(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != run.ID {
		t.Fatalf("reclaimed %v", ids)
	}
	if n := mustCount(t, db, `SELECT count(*) FROM files`); n != 0 {
		t.Fatalf("%d files left", n)
	}
}
```

If `RegistryDigest` has another name, use the one the pipeline test uses (`internal/pipeline/incremental_test.go:316`).

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/registry/ -run 'Flip|Reclaim' -v`
Expected: FAIL to compile (`WithPublishFlip`, `r.ReclaimRetired` undefined).

- [ ] **Step 3: Split CommitRun**

In `internal/registry/registry.go`:
- add `flip bool` to `commitConfig` and

```go
// WithPublishFlip publishes the run without deleting the one it replaces in
// the same transaction; ReclaimRetired deletes that later in short chunks.
func WithPublishFlip() CommitOption { return func(c *commitConfig) { c.flip = true } }
```

- Move the block from `if err := validateRun(ctx, tx, runID)` through `rebuildFileRollup(ctx, tx, runID)` into:

```go
// prepared is what publishing a run needs computed over its rows.
type prepared struct {
	counts Counts
	digest string
	seq    int64
}

func prepareCommit(ctx context.Context, tx *sql.Tx, runID int64) (prepared, error) {
	var p prepared
	if err := validateRun(ctx, tx, runID); err != nil {
		return p, err
	}
	var err error
	if p.counts, err = countRun(ctx, tx, runID); err != nil {
		return p, err
	}
	if p.digest, err = digest(ctx, tx, runID); err != nil {
		return p, err
	}
	if err := rebuildFileRollup(ctx, tx, runID); err != nil {
		return p, fmt.Errorf("registry: commit run %d: %w", runID, err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT mutation_seq FROM index_runs WHERE id = ?`, runID).Scan(&p.seq); err != nil {
		return p, fmt.Errorf("registry: commit run %d: read mutation_seq: %w", runID, err)
	}
	return p, nil
}
```

  (Keep the comments that were on each step. `dg`/`counts` uses below become `p.digest`/`p.counts`. If `digest` returns a type other than `string`, use it.)
- At the top of `CommitRun`, when `cfg.flip`, run prepare in its own transaction first:

```go
	var pre *prepared
	if cfg.flip {
		ptx, err := r.db.BeginWrite(ctx)
		if err != nil {
			return fmt.Errorf("registry: commit run %d: begin prepare: %w", runID, err)
		}
		p, err := prepareCommit(ctx, ptx, runID)
		if err != nil {
			_ = ptx.Rollback()
			return err
		}
		if err := ptx.Commit(); err != nil {
			return fmt.Errorf("registry: commit run %d: prepare: %w", runID, err)
		}
		pre = &p
	}
```

- In the main transaction, after the deferred-schema check (Task 11) and the status checks, replace the moved block with:

```go
	var p prepared
	if pre != nil {
		var seq int64
		if err := tx.QueryRowContext(ctx, `SELECT mutation_seq FROM index_runs WHERE id = ?`, runID).Scan(&seq); err != nil {
			return fmt.Errorf("registry: commit run %d: read mutation_seq: %w", runID, err)
		}
		if seq == pre.seq {
			p = *pre
		}
	}
	if p.digest == "" {
		if p, err = prepareCommit(ctx, tx, runID); err != nil {
			return err
		}
	}
```

- Change the deletion at the end to `if prevID.Valid && !cfg.flip { ... deleteRunRows ... }`.

- [ ] **Step 4: Chunked reclaim**

Create `internal/registry/reclaim.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// reclaimTarget is how long one reclaim transaction aims to hold the write
// lock. The chunk size adapts to stay near it.
const reclaimTarget = 200 * time.Millisecond

// ReclaimRetired deletes runs that are neither published nor being written
// (a run retired by a flip publish), a chunk of files per transaction, until
// none is left or budget has passed. At least one chunk runs whatever the
// budget. done reports that nothing is left to reclaim.
func (r *Registry) ReclaimRetired(ctx context.Context, budget time.Duration) (done bool, err error) {
	return r.reclaim(ctx, budget, `SELECT id FROM index_runs WHERE committed = 0 AND status <> 'indexing' ORDER BY id LIMIT 1`)
}

func (r *Registry) reclaim(ctx context.Context, budget time.Duration, pick string) (bool, error) {
	start := time.Now()
	chunk := 256
	first := true
	for first || time.Since(start) < budget {
		first = false
		var runID int64
		err := r.db.QueryRowContext(ctx, pick).Scan(&runID)
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("registry: reclaim: pick run: %w", err)
		}
		t0 := time.Now()
		finished, err := r.reclaimChunk(ctx, runID, chunk)
		if err != nil {
			return false, err
		}
		switch took := time.Since(t0); {
		case took > reclaimTarget && chunk > 16:
			chunk /= 2
		case took < reclaimTarget/4 && chunk < 8192:
			chunk *= 2
		}
		_ = finished
	}
	var left int
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(`+pick+`)`).Scan(&left); err != nil {
		return false, fmt.Errorf("registry: reclaim: %w", err)
	}
	return left == 0, nil
}

// reclaimChunk deletes up to n files of runID with everything hanging off
// them, in one write transaction; when the run has no files left it deletes
// the run itself. finished reports the latter.
func (r *Registry) reclaimChunk(ctx context.Context, runID int64, n int) (finished bool, err error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return false, fmt.Errorf("registry: reclaim run %d: begin: %w", runID, err)
	}
	defer func() { _ = tx.Rollback() }()
	var committed int
	if err := tx.QueryRowContext(ctx, `SELECT committed FROM index_runs WHERE id = ?`, runID).Scan(&committed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return true, nil
		}
		return false, fmt.Errorf("registry: reclaim run %d: %w", runID, err)
	}
	if committed == 1 {
		return false, fmt.Errorf("registry: reclaim run %d: it is the published run", runID)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, path FROM files WHERE index_run_id = ? ORDER BY id LIMIT ?`, runID, n)
	if err != nil {
		return false, fmt.Errorf("registry: reclaim run %d: list files: %w", runID, err)
	}
	type fileRow struct {
		id   int64
		path string
	}
	var files []fileRow
	for rows.Next() {
		var f fileRow
		if err := rows.Scan(&f.id, &f.path); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("registry: reclaim run %d: %w", runID, err)
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	_ = rows.Close()

	if len(files) == 0 {
		if err := deleteRunRows(ctx, tx, runID); err != nil {
			return false, fmt.Errorf("registry: reclaim run %d: %w", runID, err)
		}
		return true, tx.Commit()
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM files_fts WHERE rowid IN (SELECT fts_rowid FROM files_fts_map WHERE file_id = ?)`, f.id); err != nil {
			return false, fmt.Errorf("registry: reclaim %s: fts: %w", f.path, err)
		}
		if err := deleteDefinitionRows(ctx, tx, runID, f.path); err != nil {
			return false, fmt.Errorf("registry: reclaim %s: %w", f.path, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, f.id); err != nil {
			return false, fmt.Errorf("registry: reclaim %s: %w", f.path, err)
		}
	}
	return false, tx.Commit()
}
```

Check `deleteDefinitionRows(ctx, tx, runID, path)`: `deleteRunRows` passes `""` for "all files"; confirm that a non-empty path deletes only that file's `defs_fts` rows (read its body). If its signature differs, adapt and report. Remove the unused `finished` assignment if lint flags it (keep the return value for `reclaimChunk` callers).

Rewrite `ReclaimAbandoned` to:

```go
func (r *Registry) ReclaimAbandoned(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM index_runs WHERE committed = 0 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("registry: reclaim: list runs: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("registry: reclaim: scan: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("registry: reclaim: scan: %w", err)
	}
	_ = rows.Close()
	for _, id := range ids {
		for {
			finished, err := r.reclaimChunk(ctx, id, 512)
			if err != nil {
				return nil, fmt.Errorf("registry: reclaim run %d: %w", id, err)
			}
			if finished {
				break
			}
		}
	}
	// (keep the existing RestoreDeferred block and its comment here)
	return ids, nil
}
```

`ReclaimAbandoned` runs only under `reindex.lock` before a new run begins, so every `committed = 0` run there is either abandoned or retired; that is why it may reclaim `indexing` runs and `ReclaimRetired` may not.

- [ ] **Step 5: The key and the CLI**

`internal/config/storage.go`: add

```go
	// Publish is "atomic" (default: the old revision is deleted in the
	// publishing transaction) or "flip": publishing only flips which
	// revision is current, and the old one is deleted afterwards in short
	// transactions.
	Publish string `yaml:"publish,omitempty"`
```

and in `Validate()`:

```go
	switch s.Publish {
	case "", "atomic", "flip":
	default:
		return fmt.Errorf("storage.publish: %q, want atomic or flip", s.Publish)
	}
```

`internal/cli/index.go` `runIndex`: build the commit options as

```go
	commitOpts := []registry.CommitOption{registry.WithRecoveredPanics(parse.RecoveredPanics.Load())}
	if cfg.Storage.Publish == "flip" {
		commitOpts = append(commitOpts, registry.WithPublishFlip())
	}
	if err := reg.CommitRun(ctx, run.ID, commitOpts...); err != nil {
```

and, after `commitSpin.Finish(...)` and before `g.compactPolicy().after(ctx, reg)`:

```go
	if cfg.Storage.Publish == "flip" {
		stopReclaim := busy(cmd.OutOrStdout(), g, "Removing the previous revision")
		for {
			done, err := reg.ReclaimRetired(ctx, time.Second)
			if err != nil {
				stopReclaim()
				return fmt.Errorf("remove the previous revision: %w", err)
			}
			if done {
				break
			}
		}
		stopReclaim()
	}
```

`refreshIndex` (line ~706): before its `compact.after(ctx, reg)` call, add `_, _ = reg.ReclaimRetired(ctx, 2*time.Second)` so leftovers of an interrupted reclaim drain during incremental updates without stalling them.

- [ ] **Step 6: Run the tests**

Run: `go test -race ./internal/registry/ -run 'Flip|Reclaim|Commit' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/registry/... ./internal/cli/... ./internal/pipeline/...` → PASS.
Add a crashpoint "after flip, before reclaim" to the W0 crashpoint harness as its plan describes, run it with `storage.publish: flip`, and check that the next `index` or `refresh` leaves exactly one run and the digest equals the uninterrupted one.

- [ ] **Step 7: Docs, lint, commit**

User manual: `  publish: atomic                # atomic | flip. flip: old revision removed after publishing, in short steps` and a row "`storage.publish` | `atomic` | `flip`: publishing a new revision only switches which one is current; the previous revision is removed afterwards in transactions of about 200 ms, so readers and other writers never wait seconds on a publish. Until removal finishes the index holds both revisions on disk."

```bash
golangci-lint run ./internal/registry/... ./internal/config/... ./internal/cli/...
git add internal/registry/registry.go internal/registry/reclaim.go internal/registry/reclaim_test.go \
  internal/config/storage.go internal/cli/index.go docs/user-manual.md
git commit -m "index: opt-in publish by flip, with the old revision removed in short steps"
```

---

## Task 18: Compiler proof computed outside the write lock, applied in one transaction

**Agent brief**
- Model: sonnet
- Read first: `internal/resolve/scipimport/proof.go:290-470`; `internal/registry/compilerproof.go:1-330` (`ClearCompilerProof`, `RecordCompilerCoverage`, `CoveredReferences`, `markRuledOut`/`markInstalledCopy` from Task 6, `CoveredLanguages`); `internal/registry/withdraw.go` (`HeuristicCalls`, `DeleteEdges`); `internal/store/migrations/0008_storage_indexes.sql` (`proof_staging`).
- Do not touch: the verdict logic in `proof.go` (`decide`, `flush`, `holds`, `ruledOut`, `withdraw`'s matching rule).
- Done when: `go test -race ./internal/registry/ -run StagedProof -v`, `go test -race ./internal/resolve/...` and the W0 equivalence suite (with a SCIP fixture) pass.
- Depends on: Task 6, Task 15.

**What changes.** `Proof.Apply` now writes coverage first and then reads `CoveredReferences`, which joins on the coverage just written, then marks in three more transactions. Reading does not need the writes: `CoveredReferences` restricted to the run's files at the covered paths reads the same rows, and `ClearCompilerProof` only resets `resolution_source`, which no read here uses except through `ByCompiler` (`= 'compiler'`, which Clear never touches). So: read and decide with no write lock; stage the verdicts in `proof_staging` in short chunks; apply everything (clear, coverage, marks, withdrawals) in one write transaction with set-based SQL; delete the staged batch in the same transaction.

**Files:**
- Modify: `internal/registry/compilerproof.go`, `internal/registry/withdraw.go`, `internal/resolve/scipimport/proof.go`
- Create: `internal/registry/stagedproof.go`, `internal/registry/stagedproof_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/registry/stagedproof_test.go`:

```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

func seedProofRun(t *testing.T) (*Registry, int64, []int64) {
	t.Helper()
	ctx := context.Background()
	r, db := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	f := model.File{Path: "a.ts", Language: "typescript", ContentHash: "h"}
	if err := r.ReplaceFile(ctx, run.ID, &f, nil, nil); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; i < 3; i++ {
		res, err := db.ExecContext(ctx, `
			INSERT INTO symbol_references (index_run_id, file_id, name, kind, start_line, resolution)
			VALUES (?, ?, 'x', 'call', ?, 'unresolved')`, run.ID, f.ID, 1+i)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		ids = append(ids, id)
	}
	return r, run.ID, ids
}

func TestStagedProofAppliesInOneTransaction(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := seedProofRun(t)
	batch, err := r.StageProof(ctx, ProofBatch{RuledOut: ids[:1], Installed: ids[1:2]})
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.ApplyStagedProof(ctx, runID, batch, map[string][]string{"scip-typescript": {"a.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Files != 1 || res.RuledOut != 1 || res.InstalledCopy != 1 {
		t.Fatalf("applied %+v", res)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM proof_staging`); n != 0 {
		t.Fatalf("%d staged rows left after apply", n)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM compiler_coverage WHERE index_run_id = ?`, runID); n != 1 {
		t.Fatalf("coverage rows = %d", n)
	}
}

func TestStagedProofFailureChangesNothing(t *testing.T) {
	ctx := context.Background()
	r, runID, ids := seedProofRun(t)
	batch, err := r.StageProof(ctx, ProofBatch{RuledOut: ids})
	if err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.ApplyStagedProof(cctx, runID, batch, map[string][]string{"t": {"a.ts"}}); err == nil {
		t.Fatal("apply with a cancelled context succeeded")
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM symbol_references WHERE resolution_source <> ''`); n != 0 {
		t.Fatalf("%d references changed by a failed apply", n)
	}
	if err := r.DiscardStagedProof(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if n := mustCount(t, r.db, `SELECT count(*) FROM proof_staging`); n != 0 {
		t.Fatal("discard left staged rows")
	}
}

func TestReferencesInPathsMatchesCoveredReferences(t *testing.T) {
	ctx := context.Background()
	r, runID, _ := seedProofRun(t)
	var a, b []RefSite
	if err := r.ReferencesInPaths(ctx, runID, []string{"a.ts"}, func(s RefSite) error { a = append(a, s); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RecordCompilerCoverage(ctx, runID, "t", []string{"a.ts"}); err != nil {
		t.Fatal(err)
	}
	if err := r.CoveredReferences(ctx, runID, func(s RefSite) error { b = append(b, s); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(a) != 3 || len(a) != len(b) {
		t.Fatalf("ReferencesInPaths %d rows, CoveredReferences %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("row %d: %+v vs %+v", i, a[i], b[i])
		}
	}
}
```

(Use the seeding adjustments of Task 6 if a NOT NULL column is missing.)

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/registry/ -run 'StagedProof|ReferencesInPaths' -v`
Expected: FAIL to compile (`StageProof`, `ProofBatch`, `ApplyStagedProof`, `DiscardStagedProof`, `ReferencesInPaths` undefined).

- [ ] **Step 3: Implement the registry side**

Create `internal/registry/stagedproof.go`:

```go
package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
)

// ProofBatch is a compiler import's verdicts, computed before anything is
// written.
type ProofBatch struct {
	RuledOut  []int64 // references the compilers resolved to something else
	Installed []int64 // references seen against an installed copy
	Withdraw  []int64 // heuristic edges the compilers proved false
}

// StagedProofResult is what ApplyStagedProof changed.
type StagedProofResult struct {
	Files, RuledOut, Unbound, InstalledCopy, Withdrawn int
}

const proofStageChunk = 2000

// StageProof stores a batch in proof_staging, proofStageChunk rows per short
// write transaction, and returns its id. Nothing a reader sees changes.
func (r *Registry) StageProof(ctx context.Context, b ProofBatch) (int64, error) {
	var batch int64
	if err := r.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(batch_id), 0) + 1 FROM proof_staging`).Scan(&batch); err != nil {
		return 0, fmt.Errorf("registry: stage proof: %w", err)
	}
	type row struct {
		kind string
		id   int64
	}
	var all []row
	for _, id := range b.RuledOut {
		all = append(all, row{"ruled_out", id})
	}
	for _, id := range b.Installed {
		all = append(all, row{"installed", id})
	}
	for _, id := range b.Withdraw {
		all = append(all, row{"withdraw_edge", id})
	}
	for len(all) > 0 {
		n := min(proofStageChunk, len(all))
		tx, err := r.db.BeginWrite(ctx)
		if err != nil {
			return 0, fmt.Errorf("registry: stage proof: begin: %w", err)
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO proof_staging (batch_id, kind, row_id) VALUES (?,?,?)`)
		if err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("registry: stage proof: %w", err)
		}
		for _, x := range all[:n] {
			if _, err := stmt.ExecContext(ctx, batch, x.kind, x.id); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return 0, fmt.Errorf("registry: stage proof: %w", err)
			}
		}
		_ = stmt.Close()
		if err := tx.Commit(); err != nil {
			return 0, fmt.Errorf("registry: stage proof: commit: %w", err)
		}
		all = all[n:]
	}
	return batch, nil
}

// DiscardStagedProof drops a staged batch that will not be applied.
func (r *Registry) DiscardStagedProof(ctx context.Context, batch int64) error {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM proof_staging WHERE batch_id = ?`, batch); err != nil {
		return err
	}
	return tx.Commit()
}

// ApplyStagedProof replaces the run's compiler proof with the staged batch in
// one write transaction: the earlier proof is cleared, coverage is recorded
// per tool, references are marked, heuristic edges withdrawn, and the batch
// deleted. byTool maps each compiler indexer to the paths it covered.
func (r *Registry) ApplyStagedProof(ctx context.Context, runID, batch int64, byTool map[string][]string) (StagedProofResult, error) {
	var res StagedProofResult
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return res, fmt.Errorf("registry: apply proof: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := clearCompilerProofTx(ctx, tx, runID); err != nil {
		return res, err
	}
	tools := make([]string, 0, len(byTool))
	for t := range byTool {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	for _, t := range tools {
		n, err := recordCompilerCoverageTx(ctx, tx, runID, t, byTool[t])
		if err != nil {
			return res, err
		}
		res.Files += n
	}

	staged := func(kind string) string {
		return `id IN (SELECT row_id FROM proof_staging WHERE batch_id = ` + fmt.Sprint(batch) + ` AND kind = '` + kind + `')`
	}
	exec := func(q string, args ...any) (int, error) {
		out, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return 0, err
		}
		n, _ := out.RowsAffected()
		return int(n), nil
	}
	n, err := exec(`
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution         = 'unresolved',
		       resolved_symbol_id = NULL,
		       resolution_source  = ?
		 WHERE resolution = 'resolved' AND resolution_source <> 'compiler' AND `+staged("ruled_out"), ResolutionSourceRuledOut)
	if err != nil {
		return res, fmt.Errorf("registry: apply proof: unbind ruled-out references: %w", err)
	}
	res.RuledOut, res.Unbound = n, n
	if n, err = exec(`
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution         = 'unresolved',
		       resolution_source  = ?
		 WHERE resolution <> 'resolved' AND resolution_source = '' AND `+staged("ruled_out"), ResolutionSourceRuledOut); err != nil {
		return res, fmt.Errorf("registry: apply proof: mark ruled-out references: %w", err)
	}
	res.RuledOut += n
	if n, err = exec(`
		UPDATE symbol_references
		   SET prior_resolution   = CASE WHEN prior_resolution = '' THEN resolution ELSE prior_resolution END,
		       resolution         = 'unresolved',
		       resolution_source  = ?
		 WHERE resolution <> 'resolved' AND resolution_source = '' AND `+staged("installed"), ResolutionSourceInstalled); err != nil {
		return res, fmt.Errorf("registry: apply proof: mark installed-copy references: %w", err)
	}
	res.InstalledCopy = n
	if res.Withdrawn, err = exec(`DELETE FROM edges WHERE ` + staged("withdraw_edge")); err != nil {
		return res, fmt.Errorf("registry: apply proof: withdraw edges: %w", err)
	}
	if _, err := exec(`DELETE FROM proof_staging WHERE batch_id = ?`, batch); err != nil {
		return res, fmt.Errorf("registry: apply proof: drop staged batch: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return res, fmt.Errorf("registry: apply proof: commit: %w", err)
	}
	return res, nil
}

// ReferencesInPaths streams the references of the run's files at paths, in
// the order and shape of CoveredReferences, without needing the coverage to
// be recorded first.
func (r *Registry) ReferencesInPaths(ctx context.Context, runID int64, paths []string, fn func(RefSite) error) error {
	js, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.id, f.path, sr.start_line, sr.start_col, sr.receiver_kind, sr.name, sr.resolution = 'resolved', sr.resolution_source = 'compiler'
		  FROM files f
		  JOIN symbol_references sr ON sr.file_id = f.id
		 WHERE f.index_run_id = ? AND f.path IN (SELECT value FROM json_each(?))
		   AND sr.index_run_id = ? AND sr.start_line > 0
		 ORDER BY f.path, sr.start_line, sr.id`, runID, string(js), runID)
	if err != nil {
		return fmt.Errorf("registry: references in paths: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s RefSite
		if err := rows.Scan(&s.ID, &s.Path, &s.Line, &s.Col, &s.ReceiverKind, &s.Name, &s.Resolved, &s.ByCompiler); err != nil {
			return fmt.Errorf("registry: references in paths: scan: %w", err)
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	return rows.Err()
}

// LanguagesOfPaths lists the languages of the run's files at paths, as
// CoveredLanguages does for recorded coverage.
func (r *Registry) LanguagesOfPaths(ctx context.Context, runID int64, paths []string) ([]string, error) {
	js, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT language FROM files
		 WHERE index_run_id = ? AND language <> '' AND path IN (SELECT value FROM json_each(?))
		 ORDER BY language`, runID, string(js))
	if err != nil {
		return nil, fmt.Errorf("registry: languages of paths: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
```

In `internal/registry/compilerproof.go`, split `ClearCompilerProof` and `RecordCompilerCoverage` into `clearCompilerProofTx(ctx, tx *sql.Tx, runID int64) error` and `recordCompilerCoverageTx(ctx, tx *sql.Tx, runID int64, tool string, paths []string) (int, error)` holding their bodies, with the public methods as `BeginWrite` + call + `Commit` wrappers (the pattern of Task 8). The SQL of the three `UPDATE`s above is copied from `markRuledOut`/`markInstalledCopy`; if those differ from what is shown, copy theirs and keep only the `id IN (...)` change.

- [ ] **Step 4: Rewrite Proof.Apply**

In `internal/resolve/scipimport/proof.go` `Apply`:
- Remove the `ClearCompilerProof` call and the `RecordCompilerCoverage` loop at the top. Keep building `byTool`. Replace `if st.Files == 0 { return st, 0, nil }` with a check that any covered path is in the run:

```go
	paths := make([]string, 0, len(p.covered))
	for path := range p.covered {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	langs, err := reg.LanguagesOfPaths(ctx, runID, paths)
	if err != nil {
		return st, 0, err
	}
```

  (an empty run match still needs Clear to run, so do not return early here; the apply below clears and records 0 files.)
- Replace `reg.CoveredReferences(ctx, runID, func(r registry.RefSite) error {` with `reg.ReferencesInPaths(ctx, runID, paths, func(r registry.RefSite) error {`.
- Change `withdraw` to return the edge ids instead of deleting them: rename it `withdrawals(ctx, reg, runID, ruled, langs) ([]int64, error)`, take `langs` as a parameter instead of calling `CoveredLanguages`, and `return drop, nil` instead of `reg.DeleteEdges(ctx, drop)`.
- Replace everything from `n, wasBound, err := reg.MarkRuledOut(ctx, marks)` (or `MarkCompilerVerdicts` after Task 6) to the end of `Apply` with:

```go
	drop, err := p.withdrawals(ctx, reg, runID, ruled, langs)
	if err != nil {
		return st, 0, err
	}
	batch, err := reg.StageProof(ctx, registry.ProofBatch{RuledOut: marks, Installed: installed, Withdraw: drop})
	if err != nil {
		return st, 0, err
	}
	res, err := reg.ApplyStagedProof(ctx, runID, batch, byTool)
	if err != nil {
		_ = reg.DiscardStagedProof(context.WithoutCancel(ctx), batch)
		return st, 0, err
	}
	st.Files, st.RuledOut, st.Unbound, st.InstalledCopy = res.Files, res.RuledOut, res.Unbound, res.InstalledCopy
	return st, res.Withdrawn, nil
```

`holds` calls `reg.SymbolsNamed` while the stream is open only through `candidates`, which is unchanged. No write transaction is open at any point before `ApplyStagedProof`.

- [ ] **Step 5: Run the tests**

Run: `go test -race ./internal/registry/ -run 'StagedProof|ReferencesInPaths|Compiler' -v` → PASS.
Run: `go vet ./... && go test -race ./internal/registry/... ./internal/resolve/... ./internal/cli/...` → PASS. Every existing `scipimport` test must pass unchanged; a changed count is a behaviour change — stop and report.
Run the W0 equivalence suite with its SCIP fixture → PASS.

- [ ] **Step 6: Lint and commit**

```bash
golangci-lint run ./internal/registry/... ./internal/resolve/...
git add internal/registry/compilerproof.go internal/registry/withdraw.go internal/registry/stagedproof.go \
  internal/registry/stagedproof_test.go internal/resolve/scipimport/proof.go
git commit -m "resolve: a compiler import's proof is worked out without the write lock and lands in one transaction"
```

(`withdraw.go` is listed in case `DeleteEdges` becomes unused and lint asks for its removal; if nothing changes there, leave it out of `git add`.)

---

## Task 19: Bound write transactions by time; close every cursor; WAL soak test

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/writer.go:20-110,240-340` (`Writer`, `rotate`, `commitTx`); `.golangci.yml`; `internal/store/compact.go:185-230`; the W0 reader-age watchdog (W0 plan) and its findings; maintainer decision D2 in the master plan.
- Do not touch: anything the W0 watchdog task owns.
- Done when: `go test -race ./internal/registry/ -run WriterRotatesByAge -v`, `go test -race ./internal/store/ -run TestWALStaysBoundedUnderReaders -v -timeout 5m`, `golangci-lint run` all pass.
- Depends on: Task 4; W0 "reader-age watchdog"; maintainer decision **D2** (one passive `wal_checkpoint` on a real index confirms the reader pin). If the watchdog reports no reader older than 1 s in its runs and D2 shows no pin, do Steps 1-4 only and report.

**Files:**
- Modify: `internal/registry/writer.go`, `.golangci.yml`, every file the two new linters flag
- Create: `internal/registry/writer_age_test.go`, `internal/store/walsoak_test.go`

- [ ] **Step 1: Write the failing writer test**

```go
package registry

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/model"
)

// A batch transaction is committed when it is old, not only when it is full,
// so a slow producer cannot hold the write lock (and grow the WAL) for as
// long as it takes to fill a batch.
func TestWriterRotatesByAge(t *testing.T) {
	ctx := context.Background()
	r, _ := newTestRegistry(t)
	run, err := r.BeginRun(ctx, "auto", "rev")
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	w.maxAge = time.Nanosecond
	for i := 0; i < 5; i++ {
		f := &model.File{Path: fmt.Sprintf("f%d.go", i), Language: "go", ContentHash: fmt.Sprint(i)}
		if _, err := w.AddFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
		if w.tx != nil && w.n > 1 {
			t.Fatalf("%d rows in one open transaction with maxAge 1ns", w.n)
		}
	}
}
```

`NewWriter` (writer.go:78) and `AddFile(ctx, *model.File)` (writer.go:98) are the real names; if `AddFile` opens a per-file savepoint (`inFile`) that defers rotation, use the method that writes a file row outside one and report.

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/registry/ -run TestWriterRotatesByAge -v` → FAIL to compile (`w.maxAge undefined`).

- [ ] **Step 3: Implement the age bound**

In `Writer`, add fields `maxAge time.Duration` and `txStart time.Time`. In the constructor set `maxAge: 250 * time.Millisecond`. In `ensureTx`, after a transaction opens, set `w.txStart = time.Now()`. In `rotate`, change the first check to:

```go
	w.n++
	if w.n < w.max && time.Since(w.txStart) < w.maxAge {
		return nil
	}
```

Keep the `inFile` deferral exactly as it is (a file's savepoint is never split).

- [ ] **Step 4: Linters**

In `.golangci.yml` `linters.enable`, add:

```yaml
    - sqlclosecheck   # a *sql.Rows or *sql.Stmt left open pins a WAL snapshot
    - rowserrcheck    # rows.Err() unchecked hides a read cut short
```

Run `golangci-lint run ./...`, fix each finding by adding the missing `defer rows.Close()` / `rows.Err()` check (no `//nolint` unless the cursor is closed on every path in a way the linter cannot see; then say why in the comment).

- [ ] **Step 5: WAL soak test**

`internal/store/walsoak_test.go`:

```go
package store

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Short readers running all the time must not keep the WAL from being reset:
// after the writes stop, one TRUNCATE checkpoint brings it back to zero and
// the -wal file stayed under a bound while they ran.
func TestWALStaysBoundedUnderReaders(t *testing.T) {
	if testing.Short() {
		t.Skip("soak")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "soak.db")
	db, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `CREATE TABLE t (k INTEGER PRIMARY KEY, v BLOB)`); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var n int
				_ = db.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n)
			}
		}()
	}
	var peak int64
	blob := make([]byte, 4096)
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 50; j++ {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO t (k, v) VALUES (?, ?)`, (i*50+j)%20000, blob); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > peak {
			peak = fi.Size()
		}
	}
	close(stop)
	wg.Wait()
	if mode, err := CheckpointWAL(ctx, db); err != nil || mode != "TRUNCATE" {
		t.Fatalf("final checkpoint: %s, %v", mode, err)
	}
	if peak > 2*JournalSizeLimitBytes {
		t.Fatalf("-wal peaked at %d bytes under short readers, want <= %d", peak, 2*JournalSizeLimitBytes)
	}
}
```

(`CheckpointWAL` comes from Task 16; if Task 16 has not landed, call `checkpointWAL`. Use the exact mode string `checkpointWAL` returns.)

Run: `go test -race ./internal/store/ -run TestWALStaysBoundedUnderReaders -v -timeout 5m` → PASS. If it fails, the readers pin the WAL: report the peak and do not tune the bound to pass.

- [ ] **Step 6: Run everything**

Run: `go vet ./... && go test -race ./internal/registry/... ./internal/store/... && golangci-lint run` → PASS.

- [ ] **Step 7: Commit**

```bash
git add .golangci.yml internal/registry/writer.go internal/registry/writer_age_test.go internal/store/walsoak_test.go
git add -u
git commit -m "store: write batches commit after 250 ms and every query cursor is closed, so the WAL can reset"
```

---

## Task 20: Contentless-delete `files_fts` with file text stored compressed (large; partly specified)

**Agent brief**
- Model: sonnet (dispatch only after the maintainer confirms the size win from Step 1)
- Read first: `internal/store/migrations/0001_schema.sql` (the `files_fts` and `files_fts_map` definitions; `grep -n 'files_fts' internal/store/migrations/0001_schema.sql`); `internal/registry/writer.go:225-240,450-460`; `internal/registry/replace.go:265-280`; the eight read sites: `internal/registry/filedefs.go:54` (`FileText`), `gomodules.go:30,243,386`, `valueuse.go:245`, `structure.go:715`, `query.go:403` (`FileContent`), `query.go:426` (`FileExcerpt`); `internal/registry/read.go:530-560` (`SearchFiles`).
- Do not touch: `defs_fts`.
- Done when: `go test -race ./...` passes; a migration test proves search results and every read site's output are unchanged on a fixture; the maintainer's size measurement is in the commit body.
- Depends on: Task 15, Task 17 (reclaim deletes through `files_fts_map`), Task 13.

**Why only partly specified.** `files_fts` stores each file's (redacted) text twice: in the FTS index and in its content table. SQLite 3.43+ supports `contentless_delete=1`, which keeps only the index and still allows `DELETE`. The text is still needed by eight read sites. It moves to a new table `file_text(file_id INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE, codec INTEGER NOT NULL, z BLOB NOT NULL)` with `codec 0 = raw, 1 = flate`. A SQL migration cannot compress (no deflate in SQLite), so migration 0009 copies text raw (`codec 0`) and new writes use flate; existing indexes shrink as files are re-indexed. Each read site's query shape differs (some join `files_fts` with `snippet()`, which needs content and cannot work on a contentless table: `FileExcerpt` must cut excerpts in Go instead). That rewrite has to be checked site by site against fixture output, and the size gain must be measured on a real index first, which a planner without index access cannot do.

**Files:**
- Create: `internal/store/migrations/0009_file_text.sql`, `internal/registry/filetext.go`, `internal/registry/filetext_test.go`, `internal/store/file_text_schema_test.go`
- Modify: `internal/registry/writer.go`, `replace.go`, `reclaim.go`, `registry.go` (`deleteRunRows`), and the eight read-site files

- [ ] **Step 1: Measure the win (MAINTAINER ACTION)**

```bash
sqlite3 -readonly .graphlume/index.db "SELECT name, SUM(pgsize)/1048576.0 AS mib FROM dbstat WHERE name LIKE 'files_fts%' GROUP BY name ORDER BY mib DESC;"
```

Expected shape: rows `files_fts_content`, `files_fts_data`, `files_fts_idx`, ... with MiB. Proceed only if `files_fts_content` is ≥ 15% of the file size.

- [ ] **Step 2: Codec and its test**

`internal/registry/filetext.go`:

```go
package registry

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"
)

const (
	codecRaw   = 0
	codecFlate = 1
)

func encodeFileText(s string) (codec int, z []byte, err error) {
	var b bytes.Buffer
	w, err := flate.NewWriter(&b, flate.BestSpeed)
	if err != nil {
		return 0, nil, err
	}
	if _, err := io.WriteString(w, s); err != nil {
		return 0, nil, err
	}
	if err := w.Close(); err != nil {
		return 0, nil, err
	}
	if b.Len() >= len(s) {
		return codecRaw, []byte(s), nil
	}
	return codecFlate, b.Bytes(), nil
}

func decodeFileText(codec int, z []byte) (string, error) {
	switch codec {
	case codecRaw:
		return string(z), nil
	case codecFlate:
		out, err := io.ReadAll(flate.NewReader(bytes.NewReader(z)))
		if err != nil {
			return "", fmt.Errorf("registry: file text: %w", err)
		}
		return string(out), nil
	}
	return "", fmt.Errorf("registry: file text: unknown codec %d", codec)
}
```

`internal/registry/filetext_test.go`:

```go
package registry

import (
	"strings"
	"testing"
)

func TestFileTextRoundTrip(t *testing.T) {
	for _, s := range []string{"", "x", strings.Repeat("package p\nfunc F() {}\n", 500), "token=[REDACTED]\n"} {
		c, z, err := encodeFileText(s)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeFileText(c, z)
		if err != nil || got != s {
			t.Fatalf("round trip of %d bytes: %v", len(s), err)
		}
	}
}
```

Run: `go test ./internal/registry/ -run TestFileTextRoundTrip -v` → PASS (write it first and see `undefined: encodeFileText`).

- [ ] **Step 3: Migration 0009 and its test**

`internal/store/migrations/0009_file_text.sql`:

```sql
-- 0009_file_text: a file's searchable text is kept once, compressed, instead
-- of twice (FTS content table and index). files_fts becomes
-- contentless_delete: it holds only the index and still supports DELETE.
CREATE TABLE file_text (
    file_id INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    codec   INTEGER NOT NULL,
    z       BLOB    NOT NULL
);
INSERT INTO file_text (file_id, codec, z)
SELECT m.file_id, 0, CAST(ft.content AS BLOB)
  FROM files_fts_map m JOIN files_fts ft ON ft.rowid = m.fts_rowid;

CREATE VIRTUAL TABLE files_fts_new USING fts5(
    -- copy the column list and tokenizer options of files_fts from 0001 exactly
    content, content='', contentless_delete=1
);
INSERT INTO files_fts_new (rowid, content) SELECT rowid, content FROM files_fts;
DROP TABLE files_fts;
ALTER TABLE files_fts_new RENAME TO files_fts;
```

Copy the real `files_fts` column list and `tokenize=` option from 0001 (`grep -n -A6 'VIRTUAL TABLE files_fts' internal/store/migrations/0001_schema.sql`); the column named `content` above stands for it. Write `TestMigration0009KeepsSearchAndText` in the pattern of `TestMigration0008Indexes`: migrate with `onlyMigrations(t, 8)`, insert a file with FTS text through SQL, migrate to 9, assert `files_fts MATCH` still finds it and `file_text` holds the same bytes.

- [ ] **Step 4: Writes**

In `writer.go` (FTS insert, line ~232 and ~454) and `replace.go` (~273): after inserting into `files_fts`, also `INSERT INTO file_text (file_id, codec, z) VALUES (?,?,?)` with `encodeFileText(text)`. The `files_fts` insert keeps writing the text (the index needs it); with `content=''` nothing is stored but the index.

- [ ] **Step 5: Reads, one site at a time**

For each of the eight read sites, replace the read of `files_fts.<content column>` with a read of `file_text` joined on `file_id` and `decodeFileText`. For `FileExcerpt` (`query.go:426`), which uses `snippet()`, compute the excerpt in Go from the decoded text around the first match of the query terms; keep its output format byte-identical on the existing tests. `SearchFiles` (`read.go:540`) keeps `MATCH` and `bm25()` (both work on a contentless table) and must not select the content column. After each site, run its package's tests; stop at the first output change and report it.

- [ ] **Step 6: Run, measure, commit**

Run: `go vet ./... && go test -race ./...` → PASS. Repeat Step 1's measurement after `graphlume migrate` (MAINTAINER ACTION) and put both numbers in the commit body.

```bash
golangci-lint run ./...
git add internal/store/migrations/0009_file_text.sql internal/store/file_text_schema_test.go internal/registry
git commit -m "store: schema v9 keeps each file's searchable text once, compressed"
```

---

## Task 21 (conditional): Per-row inserts without per-call context overhead

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/writer.go` (all `st.*.ExecContext(ctx, ...)` calls); a CPU profile of `graphlume index` from the maintainer.
- Do not touch: anything outside `internal/registry/writer.go`.
- Done when: the profile condition below holds, `go test -race ./internal/registry/...` passes and the sink benchmark improves.
- Depends on: Task 4; **MAINTAINER ACTION**: a CPU profile (`graphlume index --pprof cpu --pprof-out /tmp/index.pprof` on a large repository) showing `database/sql.(*Stmt).ExecContext` context handling (`ctxDriverStmtExec`, `(*DB).conn` with a cancellable context, `context.(*cancelCtx).Done`) at ≥ 5% of sink CPU. **If the profile does not show this, do not start the task; mark it skipped.** Multi-row `INSERT` is deliberately not planned (master plan, "Explicitly deferred").

**Files:**
- Modify: `internal/registry/writer.go`
- Create: `internal/registry/writer_bench_test.go`

- [ ] **Step 1: A benchmark of the sink**

```go
package registry

import (
	"context"
	"testing"
)

func BenchmarkWriterSink(b *testing.B) {
	ctx := context.Background()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		r, _ := newTestRegistry(b)
		run, err := r.BeginRun(ctx, "auto", "rev")
		if err != nil {
			b.Fatal(err)
		}
		files, edges := sampleContent()
		b.StartTimer()
		writeContent(b, r, run.ID, files, edges)
	}
}
```

If `newTestRegistry`/`writeContent` take `*testing.T`, change their parameter to `testing.TB` (a test-only change in the same package). Run: `go test ./internal/registry/ -run '^$' -bench WriterSink -count 10 > /tmp/sink-before.txt`.

- [ ] **Step 2: Use a context that cannot be cancelled per row**

Inside the Writer's per-row insert methods, where each row calls `st.<x>.ExecContext(ctx, ...)`, check `ctx.Err()` once per call to `rotate` (it already does) and pass `context.WithoutCancel(ctx)` computed once per transaction (store it as `w.rowCtx` in `ensureTx`). `database/sql` then skips arming a cancellation watcher per statement. A cancelled index still stops at the next `rotate`.

- [ ] **Step 3: Measure and decide**

Run: `go test ./internal/registry/ -run '^$' -bench WriterSink -count 10 > /tmp/sink-after.txt` and compare the means as in Task 15 Step 6. Keep the change only if it is ≥ 5% faster; otherwise `git checkout internal/registry/writer.go`, keep only the benchmark, and report.

- [ ] **Step 4: Test and commit**

Run: `go vet ./... && go test -race ./internal/registry/...` → PASS.

```bash
golangci-lint run ./internal/registry/...
git add internal/registry/writer.go internal/registry/writer_bench_test.go
git commit -m "registry: index rows are written without arming a cancellation per row"
```
