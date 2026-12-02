# Hardening W4: durable progress, freshness off the request path, process model, fair scheduling, hook latency

> **For agentic workers:** REQUIRED SUB-SKILL: use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task by task. Steps use checkbox (`- [ ]`) syntax for tracking. One task = one subagent = one commit.

**Goal:** An update that is interrupted keeps its progress and finishes later; an agent's tool call never waits on a lock, a re-index or an embed; one process per repository writes; writers take turns fairly across processes; and the Claude Code hook starts faster and can run inside the already-running `serve`.

**Architecture:**
- *Durable progress* (README §5 step 4, A5, M4, M10): the uncommitted `resolve.backlog` file becomes two tables, `resolve_queue` and `resolve_owed`, written in the same transaction as the resets that create the debt; `Resolve` takes a file allowlist so the cap bounds work, not just resets; every file records the version of the extractor that parsed it, so an upgrade re-parses only languages whose extractor changed and never livelocks a sliced pass; run-wide binders run once per pass.
- *Freshness off the request path* (step 5, E1): the edit refresher gets backoff instead of permanent disable, stops deleting `reindex.pending`, queues embeddings, and (behind `freshness.async_refresh`) runs as a single-flight background worker built on the existing sliced `pipeline.Refresh`. A writer-role lease (`.graphlume/writer.lease`, behind `freshness.writer_lease`) elects one `serve` per repository to write; followers leave hints and wait on a stamp. Locks name their holder; user `config.yml` writes are locked; auto-index is listed by `graphlume ps`.
- *Fair scheduling* (step 9, D3, E4): an in-process priority queue with aging inside the lease holder; ticket files with flock-held liveness for cross-process writers (behind `freshness.fair_lock`); enrichment import yields to a waiting writer between projects; a machine-wide slot-file governor under `os.UserCacheDir()/graphlume/slots/` (behind `freshness.governor_slots`); Windows change times from one directory listing.
- *Audit and hooks* (F7, F8): the audit `Dropped` count is persisted and shown; a batcher is added only if the measurement says so; package `init` is made lazy (measured with `GODEBUG=inittrace=1`); after a spike, an opt-in `mcp_tool` PreToolUse hook (`init --claude --hook=mcp`) is served by `serve` with a racy-clean, stat-keyed hash cache.

**Tech Stack:** Go 1.26 (toolchain go1.26.11), pure Go, `CGO_ENABLED=0`; `modernc.org/sqlite` v1.56.0 (go.mod:36); `golang.org/x/sys` v0.50.0; `github.com/modelcontextprotocol/go-sdk` v1.8.0; stdlib and `x/` only (README M19).

**Repo commands:** `go build ./... && go test -race ./...`, `golangci-lint run`, `scripts/ci-local.sh --quick` (docs/development.md). Commit with `git commit -m "<area>: <what changed for the user>"`, author is the repo default, **no** `Co-Authored-By`, no AI attribution, never push, tag or release.

---

## Corrections to the review

Each was checked in code on branch `dev` with the uncommitted scaling work present (`git status`: `internal/cli/{autoindex,index,root,watch}.go`, `internal/pipeline/{incremental,reresolve}.go` modified; `internal/pipeline/{incremental_slices.go,incremental_slices_test.go,resolvebacklog.go}` new).

1. **The backlog is not taken first.** `internal/pipeline/reresolve.go:263` says "Files an earlier step selected and did not reach come first of all", but `:399` is `ids := sel.sorted()`, which orders by file id, and the cap keeps `ids[:lim.cap]`. Queued files are taken first only when their ids happen to be lowest. Task 6 orders the selection: queued, then changed files, then pending, then the rest (`orderFirst`).
2. **The cap bounds resets, not work** (confirms README A5). `Resolve` (`internal/pipeline/resolve.go:107`) walks `EachFilePageWithRefs` (`internal/registry/references.go:198`), which visits every file holding a `pending` reference in the run, including the deferred files and every caller that `deleteFileRows` (`internal/registry/replace.go:309-320`) made pending. Task 5 adds the allowlist.
3. **Sliced passes livelock after an upgrade.** `Refresh` returns early when `stats.Remaining > 0` (`internal/pipeline/incremental.go`, the `if stats.Remaining > 0 { ... return stats, nil }` block) and reaches `reg.StampProducer` only when everything is done. `diffAgainst` (`incremental.go:171`) marks every file Modified while `indexedBy != runningAs`. So every slice after an upgrade re-diffs the whole tree as changed and starts again from the first file. In `index` and auto-index the bulk check hides this by rebuilding instead (next point). Tasks 9-11 replace the run-wide build stamp with a per-file extractor version, and a build change queues re-resolution in slices instead of re-parsing.
4. **The bulk threshold sends pulse to a background full rebuild under the 10-minute cap.** `bulkThreshold` is `max(BulkMin, files/BulkShare)` = `max(300, 33,428/50)` = 668 for pulse (33,428 files, `docs/scaling-challenges-for-architect-review.md` §2). Its 1,563 pending changes (1,554 added, 8 modified, 1 deleted) exceed it, so `index` (and auto-index, which runs `newIndexCmd` and so sets `g.bulkRebuild = true` at `internal/cli/index.go:99`) runs `runIndex` + `resolveAfterRebuild` inside `passCtx`, which is `context.WithTimeout(baseCtx, autoIndexPassTimeout)` = 10 min whenever a run exists (`internal/cli/autoindex.go`, `if hadRun {`). The rebuild holds `reindex.lock` unsliced for its whole length and, if it overruns, fails on every trigger exactly as the 12 failed passes in the scaling doc did. With durable slicing (Tasks 2-11) the in-place update no longer loses progress, so Task 12 turns background bulk rebuild off by default (`freshness.background_bulk_rebuild`) and runs it outside the cap when it is on. Interactive `index` keeps the rebuild: a person is waiting and a 33k-file build is about 2 minutes at 300 files/s.
5. **"Total init < 6 ms" is not reachable on macOS from our code.** `modernc.org/libc/honnef.co/go/netdb`'s `init` reads and parses `/etc/protocols` and `/etc/services` (`modernc.org/libc@v1.74.4/honnef.co/go/netdb/netdb.go:693`). It is imported only by `libc_darwin.go` and the BSD/illumos files, not on Linux. Measured on this machine (`GODEBUG=inittrace=1 graphlume --version`, darwin/arm64, 3 runs): 367 inits, 29.7-34.0 ms total; netdb 7.3 ms; `internal/parse` 5.9 ms; `internal/analyze/api` 3.7 ms; `analyze/events` 1.8 ms; `analyze/licenses` 1.6 ms; `arch/adr` 0.46 ms; `compress` 0.32 ms. Target used here (Tasks 31-32): this module's own package inits ≤ 3 ms (median, `scripts/bench/inittrace.sh`) on every OS; the total is reported, not gated.
6. **The file backlog is crash-safe only for the part past the cap.** `resolvebacklog.go` is written before resets, but the *selection* is computed from in-memory before/after facts (`reresolvePlan`). If the process dies after `ReplaceFile` commits and before `reresolveIncremental` runs, the next diff sees the file's new hash as current and selects nothing: callers of a renamed function stay bound to nothing until a full index. Task 4 records a `changed` row with the file's previous names in `ReplaceFile`'s own transaction, and Task 7 re-resolves from it.
7. **The lock sidecar misses the background holders.** Only `lockIndex` writes `reindex.lock.pid` (`internal/cli/indexlock.go:72-76`). `lockWithin` (`internal/cli/editrefresh.go:415`) is also used by the edit refresher (`:141`), auto-index (`autoindex.go:176`) and watch (`watch.go:300`, `:316`), so `lockHolder` reports "holder unknown" for exactly the processes that hold the lock longest. Task 14.
8. **`Dropped` is not observable from `status`.** `auditfile.Writer.Dropped` (`internal/auditfile/auditfile.go`) is an in-memory counter, read only when `serve` closes (`internal/cli/agentserver.go:161-166`). Task 28 persists it, and its contention test is the measurement that decides the batcher (Task 30).
9. **x/sys has the class constant but not the struct.** `golang.org/x/sys@v0.50.0/windows/types_windows.go:2768-2769` defines `FileIdBothDirectoryInfo = 10` and `FileIdBothDirectoryRestartInfo = 11`, and `zsyscall_windows.go:2432` has `GetFileInformationByHandleEx`, but there is no `FILE_ID_BOTH_DIR_INFO` type. Task 27 parses the records by byte offset.
10. **`mcp_tool` hook facts (code.claude.com/docs/en/hooks, fetched 2026-12-02):** fields `server`, `tool`, `input` (string values take `${path}` substitution from the hook input, e.g. `${tool_input.file_path}`), `onFailure` (`continue`|`block`), plus common `type`, `if`, `timeout`, `statusMessage`, `once`; default timeout 600 s; text output is parsed like command-hook stdout; `isError` is a non-blocking error; `SessionStart` at launch and `Setup` skip `mcp_tool` hooks. The per-event support table was not in the part read, so PreToolUse support and the behaviour of an unmatched substitution stay unverified until the Task 33 spike, which gates Tasks 35-36.
11. **Enrichment import cannot be cut into 2,000-edge chunks inside one project yet.** `scipimport.MarkScope` "must not be shared by imports ... with other writes to the run between them" (`internal/resolve/scipimport/import.go:270-271`), and `Proof` keeps symbol ids (`internal/resolve/scipimport/proof.go:92`, `matchedIDs`) that a writer replacing files invalidates. Yielding mid-project would settle references against a scope that no longer describes the run. Task 25 yields between projects and restarts the import (fresh proof and scopes, same project order) when `mutation_seq` moved, at most 3 times. Chunks within a project wait for stable identities (README §5 step 6).
12. **The edit check deletes the hook's trigger before it has done the work.** `internal/cli/editrefresh.go:153` removes `reindex.pending` as soon as the lock is taken; an open failure right after (`:162`) then also sets `r.disabled`, which `:126` returns on every later call until `serve` restarts. A git hook's folded trigger is lost and checking stays off. Task 17.

---

## Configuration added by this plan (README M18)

One user-config block, **user config only** (a repository must not decide how this machine's processes share a write lock). Every key is off by default for one release.

```yaml
freshness:
  async_refresh: false            # Task 20: the edit check runs behind the call
  writer_lease: false             # Task 22: one writing serve per repository
  fair_lock: false                # Task 24: ticket files for reindex.lock
  governor_slots: 0               # Task 26: machine-wide background slots; 0 = off
  background_bulk_rebuild: false  # Task 12: a background pass may rebuild instead of slicing
```

Not behind a key, because they fix defects without changing what a user sees except in the defect: the queue in the index (Tasks 2-8), per-file extractor versions (Tasks 9-11), lock holder names (14), the user-config lock (15), auto-index in `ps` (16), refresher backoff and the pending fix (17), queued embeddings (18), Windows change times (27), persisted audit drops (28), status data (29), lazy regexps (31-32). Tasks 35-36 are opt-in through `init --claude --hook=mcp`.

## Cross-workstream coordination

- **Status states (W3).** W3 owns the `status`/`index_health` states (ready, draining, rebuilding, stuck) and their wording. This plan only adds the data: `registry.ResolveQueueStats`, the `backlog` object in `status --json` and one text line (Task 29). W3 reads `statusReport.Backlog` to decide "draining".
- **Migrations.** This plan adds `0008_resolve_queue.sql` (Task 2) and `0009_extractor_version.sql` (Task 10). If another workstream has landed 0008 or 0009 first, use the next free numbers and change that task's test (`onlyMigrations(t, N)`, `applied[0] != N`) to match. Never edit a committed migration.
- **Single-transaction `ApplyFile` (README A1, step 2).** If it lands first, Task 4's `INSERT INTO resolve_queue ... 'changed'` moves into `ApplyFile`'s transaction unchanged.
- **`mutation_seq`.** Tasks 3 and 11 bump it in their write transactions (write-first, as `ReplaceFile` does); Task 25 compares it across a yield. Any workstream that writes the run in place must keep bumping it.
- **Stable symbol identity (README §5 step 6).** Task 25's restart-on-move becomes unnecessary, and chunking within a project possible, once ids survive file replacement.

## File map

| File | Status | Task | Responsibility |
|---|---|---|---|
| `internal/config/freshness.go`, `freshness_test.go` | new | 1 | `FreshnessUserConfig`, bounds |
| `internal/config/config.go` | modify | 1 | `UserConfig.Freshness`, `Config.Freshness`, `applyUser`, `Validate` |
| `internal/store/migrations/0008_resolve_queue.sql`, `internal/store/resolve_queue_schema_test.go` | new | 2 | `resolve_queue`, `resolve_owed` |
| `internal/registry/resolvequeue.go`, `resolvequeue_test.go` | new | 3, 4, 11 | queue API, `ResetAndQueue`, `RestampAndQueueAll` |
| `internal/registry/reresolve.go` | modify | 3 | `resetFilesTx` |
| `internal/registry/replace.go` | modify | 4 | `changed` row in `deleteFileRows` |
| `internal/registry/references.go` | modify | 5 | `EachFilePageWithRefsAmong` |
| `internal/pipeline/resolve.go` | modify | 5, 8 | `ResolveOptions.Files`, `SkipRunWide`, `RunWideBinders` |
| `internal/pipeline/resolvebacklog.go` | rewrite | 6 | queue-backed backlog, legacy file import |
| `internal/pipeline/reresolve.go` | modify | 5, 6, 7, 8 | allowlist, `orderFirst`, `ResetAndQueue`, recovery of `changed` rows, binders once |
| `internal/pipeline/incremental_slices.go` | modify | 6, 8, 24 | drain over the queue, `settleOwed`, `ShouldYield` |
| `internal/pipeline/incremental.go` | modify | 6, 8, 11, 24 | queue options, per-file version diff, restamp, `ShouldYield` |
| `internal/pipeline/resolvequeue_test.go` | new | 5, 6, 7, 8 | |
| `internal/pipeline/incremental_slices_test.go`, `incremental_test.go` | modify | 6, 11, 24 | |
| `internal/extractver/extractver.go`, `extractver_test.go`, `testdata/sources.golden` | new | 9 | per-language extractor version, source-hash guard |
| `internal/store/migrations/0009_extractor_version.sql`, `internal/store/extractor_version_schema_test.go` | new | 10 | `files.extractor_version` |
| `pkg/model/model.go` | modify | 10 | `File.ExtractorVersion` |
| `internal/registry/writer.go`, `read.go`, `extractver_test.go` | modify/new | 10 | write and read the version |
| `internal/cli/index.go`, `root.go`, `bulk_test.go` | modify/new | 6, 12, 24 | bulk only in foreground or when allowed; `bulkCtx`; `ShouldYield` |
| `internal/lockfile/lockfile.go`, `lock_unix.go`, `lock_windows.go`, `lockfile_test.go` | new | 13 | leaf lock package |
| `internal/acquire/fs/flock.go` | modify | 13 | aliases to `lockfile` |
| `internal/acquire/fs/flock_unix.go`, `flock_windows.go` | moved | 13 | to `internal/lockfile` |
| `internal/cli/indexlock.go`, `indexlock_holder_test.go`, `watch.go` | modify/new | 14, 24 | `heldLock` with PID sidecar; priorities |
| `internal/config/userlock.go`, `userlock_test.go`, `declined.go`, `semantic.go` | new/modify | 15 | lock around user config writes |
| `internal/cli/autoindex.go`, `autoindex_ps_test.go` | modify/new | 12, 16, 17, 24, 26 | outside cap, `ps`, stamp, priority, slot |
| `internal/cli/editrefresh.go` | modify | 13, 14, 17, 18, 20, 22, 24 | backoff, pending, stamp, embed queue, async, follower, priority |
| `internal/cli/refreshstamp.go`, `editrefresh_backoff_test.go`, `editrefresh_embed_test.go`, `editrefresh_async_test.go` | new | 17, 18, 20 | |
| `internal/sched/sched.go`, `sched_test.go`, `internal/cli/priority.go`, `priority_test.go` | new | 19 | priority queue with aging; priority constants |
| `internal/lease/lease.go`, `lease_test.go` | new | 21 | writer lease |
| `internal/cli/writerlease.go`, `writerlease_test.go`, `agentserver.go` | new/modify | 22, 28, 35, 36 | lease wiring; audit flush; hook tool wiring |
| `internal/ticket/ticket.go`, `ticket_test.go` | new | 23 | ticket files |
| `internal/cli/fairlock.go`, `fairlock_test.go` | new | 24 | `acquireIndexLock`, `indexLockWaiters` |
| `internal/pipeline/compilerindex.go`, `compilerindex_yield_test.go`, `internal/cli/enrich.go` | modify/new | 25, 26 | yield between projects; slot for detached enrich |
| `internal/governor/governor.go`, `governor_test.go` | new | 26 | slot files |
| `internal/acquire/fs/dirinfo.go`, `dirinfo_test.go`, `ctime_windows.go`, `ctime_windows_test.go`, `dirtimes_other.go`, `ctime_other.go`, `walk.go` | new/modify | 27 | Windows change times |
| `internal/auditfile/auditfile.go`, `contention_test.go` | modify/new | 28 | persisted drops, `Flush`, measurement |
| `internal/cli/commands.go`, `status_backlog_test.go` | modify/new | 29 | `backlog` in status |
| `internal/auditfile/batch.go`, `batch_test.go` | new (conditional) | 30 | batcher |
| `internal/relazy/relazy.go`, `relazy_test.go`, `scripts/bench/inittrace.sh` | new | 31 | lazy regexps; init measurement |
| `internal/{parse,analyze/api,analyze/events,analyze/licenses,arch/adr,compress}/*.go`, `relazy_test.go` each | modify/new | 32 | lazy regexps + guard |
| `docs/rfc-review/research/invalidation-readpath.md` | modify | 33 | spike result |
| `internal/hashcache/hashcache.go`, `stat_linux.go`, `stat_darwin.go`, `stat_other.go`, `hashcache_test.go` | new | 34 | racy-clean hash cache |
| `internal/hookindex/index.go` | modify | 34 | use the cache |
| `internal/mcp/hooktool.go`, `hooktool_test.go`, `server.go`, `refresh.go` | new/modify | 35 | `hook_pre_tool` |
| `internal/cli/hook.go`, `hook_decide.go`, `hook_decide_test.go` | modify/new | 35 | shared decision |
| `internal/claudeconfig/hooks.go`, `hooks_test.go`, `internal/cli/hook_setup.go`, `init.go` | modify | 36 | `--hook=mcp` |

## Dependency order

```
Phase A  1 ───────────────────────────────────────────────┐
         2 → 3 → 4 ─────────┐                              │
                 3 → 5 → 6 ─┴→ 7                           │
                         6 → 8                             │
         9 ─→ 10 (needs 2) → 11 (needs 6)                  │
         12 (needs 1) ◄────────────────────────────────────┘
Phase B  13 → 14 → 17 → 18
         13 → 15
         16
Phase C  19 ─┐
         1, 17, 18, 19 → 20
         13 → 21 → 22 (needs 6, 17, 20)
         13 → 23 → 24 (needs 14, 19) → 25
         1, 13 → 26
Phase D  27
         28 → 29 (needs 3, 21) ;  28 → 30 (only if 28 measured drops)
Phase E  31 → 32
         33 (spike, gate) → 35 (needs 34) → 36
         34
```

Run order for one executor: 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30 (conditional), 31, 32, 33, 34, 35, 36.

Tasks that can run in parallel worktrees: Phase A's chain is sequential; 13-16 are independent of Phase A except 12; 27, 28, 31-32 and 34 touch disjoint packages and can run beside anything.

---

## Phase A: durable, honest progress (README §5 step 4)

### Task 1: config: the user-only `freshness:` block

**Agent brief**
- Model: sonnet
- Read first: `internal/config/config.go:313-420` (UserConfig, AuditUserConfig), `:1010-1030` (applyUser), `:1148-1230` (Validate); `internal/config/audit_test.go` (test pattern).
- Do not touch: anything outside `internal/config/`.
- Done when: `go test -race ./internal/config/ -run Freshness` passes and `go vet ./... && go test -race ./internal/config/...` passes.

**Files:**
- Create: `internal/config/freshness.go`, `internal/config/freshness_test.go`
- Modify: `internal/config/config.go`

- [ ] **Step 1: Write the failing test** `internal/config/freshness_test.go`:

```go
package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestFreshnessDefaultsOff: every freshness key is off until the user turns
// it on (README M18: each phase behind a key, off for one release).
func TestFreshnessDefaultsOff(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Freshness != (FreshnessUserConfig{}) {
		t.Errorf("freshness = %+v by default, want every key off", cfg.Freshness)
	}
}

// TestFreshnessIsUserConfigOnly: the block decides how this machine's
// processes share an index's write lock; a repository cannot set it.
func TestFreshnessIsUserConfigOnly(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	writeFile(t, filepath.Join(home, "config.yml"), "freshness:\n  async_refresh: true\n  writer_lease: true\n"+
		"  fair_lock: true\n  governor_slots: 3\n  background_bulk_rebuild: true\n")
	cfg, err := Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	want := FreshnessUserConfig{AsyncRefresh: true, WriterLease: true, FairLock: true, GovernorSlots: 3, BackgroundBulkRebuild: true}
	if cfg.Freshness != want {
		t.Errorf("freshness = %+v, want %+v", cfg.Freshness, want)
	}
	writeFile(t, filepath.Join(repo, RepoConfigName), "freshness:\n  writer_lease: false\n")
	if _, err := Load(repo); err == nil || !strings.Contains(err.Error(), "freshness") {
		t.Fatalf(".graphlume.yml set freshness (err %v); a repository must not", err)
	}
}

func TestFreshnessGovernorSlotsAreBounded(t *testing.T) {
	for _, y := range []string{"freshness:\n  governor_slots: -1\n", "freshness:\n  governor_slots: 65\n"} {
		home := t.TempDir()
		t.Setenv("GRAPHLUME_CONFIG_HOME", home)
		writeFile(t, filepath.Join(home, "config.yml"), y)
		if _, err := Load(t.TempDir()); err == nil || !strings.Contains(err.Error(), "freshness.governor_slots") {
			t.Errorf("%q: err %v, want a freshness.governor_slots error", y, err)
		}
	}
}
```

- [ ] **Step 2: Run it, expect FAIL**

Run: `go test ./internal/config/ -run Freshness`
Expected: `FAIL` with `undefined: FreshnessUserConfig` and `cfg.Freshness undefined`.

- [ ] **Step 3: Implement.** Create `internal/config/freshness.go`:

```go
package config

// FreshnessUserConfig is the user-scoped freshness: block.
//
// USER CONFIG ONLY. It decides how this machine's GraphLume processes share
// one index's write lock and the machine's CPU, which a repository has no say
// in: .graphlume.yml has no such key, and KnownFields refuses one.
//
// Every key is off by default for one release (README M18), so each new
// behaviour is opt-in until the equivalence and soak gates have run on it.
type FreshnessUserConfig struct {
	// AsyncRefresh answers a tool call without waiting for the edit check:
	// one check runs at a time in the background, and a call waits for it
	// only briefly after the agent's own edit.
	AsyncRefresh bool `yaml:"async_refresh,omitempty"`
	// WriterLease lets one serve per repository write the index; the others
	// leave hints for it and read.
	WriterLease bool `yaml:"writer_lease,omitempty"`
	// FairLock makes writers that wait for reindex.lock take it in priority
	// order instead of whoever polls first.
	FairLock bool `yaml:"fair_lock,omitempty"`
	// GovernorSlots bounds how many background passes run at once on this
	// machine, across every repository. Zero is no bound.
	GovernorSlots int `yaml:"governor_slots,omitempty"`
	// BackgroundBulkRebuild lets a background update rebuild the index when
	// the change is large, instead of applying it in slices.
	BackgroundBulkRebuild bool `yaml:"background_bulk_rebuild,omitempty"`
}

// MaxGovernorSlots bounds freshness.governor_slots: more slots than this is a
// typo, not a machine.
const MaxGovernorSlots = 64
```

In `internal/config/config.go`:
1. In `type UserConfig struct`, after the `Deps DepsUserConfig` field, add:
```go
	// Freshness opts in to the process-model changes; see FreshnessUserConfig.
	Freshness FreshnessUserConfig `yaml:"freshness,omitempty"`
```
2. In `type Config struct`, after the `AuditRetentionDays int` field, add:
```go
	// Freshness is the user's freshness: block, as written.
	Freshness FreshnessUserConfig
```
3. In `func applyUser(cfg *Config, uc UserConfig)`, as its first statement add `cfg.Freshness = uc.Freshness`.
4. In `func (c Config) Validate() error`, next to the `c.AuditMaxMB` bound check, add:
```go
	if c.Freshness.GovernorSlots < 0 || c.Freshness.GovernorSlots > MaxGovernorSlots {
		return fmt.Errorf("freshness.governor_slots %d: want 0..%d", c.Freshness.GovernorSlots, MaxGovernorSlots)
	}
```
The repo-config refusal needs no code: `RepoConfig` has no `Freshness` field and is decoded with KnownFields, so the error names the key.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/config/ -run Freshness -v`
Expected: `--- PASS` for all three tests. If `TestFreshnessIsUserConfigOnly` fails because the repo error text does not contain `freshness`, print `err` and adjust only the asserted substring to the field name the decoder reports.

- [ ] **Step 5: Full package and vet**

Run: `go vet ./... && go test -race ./internal/config/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/config/freshness.go internal/config/freshness_test.go internal/config/config.go
git commit -m "config: a user-only freshness: block opts in to the new process model, every key off by default"
```

---

### Task 2: store: migration 0008 adds `resolve_queue` and `resolve_owed`

**Agent brief**
- Model: sonnet
- Read first: `internal/store/migrations/0007_markdown_headings.sql`, `internal/store/markdown_headings_schema_test.go` (the `onlyMigrations`/`fixedClock` pattern), `internal/store/migrate.go:23-70`.
- Do not touch: `internal/registry/`, `internal/pipeline/`. Never edit 0001-0007.
- Done when: `go test -race ./internal/store/...` passes.

**Files:**
- Create: `internal/store/migrations/0008_resolve_queue.sql`, `internal/store/resolve_queue_schema_test.go`

- [ ] **Step 1: Write the failing test** `internal/store/resolve_queue_schema_test.go`:

```go
package store

import (
	"context"
	"testing"
)

// Migration 0008: the re-resolution debt lives in the index, beside the rows
// that create it, and goes when its run goes.
func TestMigration0008ResolveQueue(t *testing.T) {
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
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 8 {
		t.Fatalf("applied %v, %v; want v8 first", applied, err)
	}
	for _, s := range []string{
		`INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'indexing', 0)`,
		`INSERT INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix) VALUES(1, 'a.go', 'selected', '', 5)`,
		`INSERT INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix) VALUES(1, 'a.go', 'changed', 'A', 5)`,
		`INSERT INTO resolve_owed(index_run_id, go_types, binders, go_mounts, route_mounts) VALUES(1, 1, 0, 0, 0)`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("seed %.60q: %v", s, err)
		}
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO resolve_queue(index_run_id, path, reason) VALUES(1, 'b.go', 'whatever')`); err == nil {
		t.Error("an unknown reason was accepted")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM index_runs WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var q, o int
	if err := db.QueryRowContext(ctx,
		`SELECT (SELECT count(*) FROM resolve_queue), (SELECT count(*) FROM resolve_owed)`).Scan(&q, &o); err != nil {
		t.Fatal(err)
	}
	if q != 0 || o != 0 {
		t.Errorf("after the run was deleted: %d queue rows, %d owed rows; want 0, 0", q, o)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/store/ -run Migration0008`
Expected: `FAIL ... applied [] ...; want v8 first` (no migration 8 exists).

- [ ] **Step 3: Implement** `internal/store/migrations/0008_resolve_queue.sql`:

```sql
-- 0008_resolve_queue: the re-resolution debt of an in-place update, kept in
-- the index.
--
-- An incremental pass replaces the changed files, then re-resolves the files
-- whose references the change can rebind. A pass that stops part way (a time
-- budget, a crash, a cap on how many files one step takes) must leave behind
-- what it still owes, in the same transaction as the writes that created the
-- debt, or the next pass cannot know. It was a file beside the index
-- (resolve.backlog), which a crash between the database commit and the file
-- write could lose, and which a restore of the database did not carry.
--
-- reason 'selected': a file chosen for re-resolution that a step did not
--   reach. Written in the same transaction as the step's resets.
-- reason 'changed':  a file replaced in place whose re-resolution has not run
--   yet. Written in ReplaceFile/DeleteFile's own transaction. names holds the
--   names the file defined before the replacement, one per line, which are
--   otherwise gone once the old rows are deleted.
CREATE TABLE resolve_queue (
    index_run_id  INTEGER NOT NULL REFERENCES index_runs(id) ON DELETE CASCADE,
    path          TEXT    NOT NULL,
    reason        TEXT    NOT NULL CHECK (reason IN ('selected', 'changed')),
    names         TEXT    NOT NULL DEFAULT '',
    enqueued_unix INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (index_run_id, reason, path)
) WITHOUT ROWID;

-- The run-wide passes a pass deferred until its queue is empty. One row per
-- run that owes something; no row owes nothing.
CREATE TABLE resolve_owed (
    index_run_id INTEGER PRIMARY KEY REFERENCES index_runs(id) ON DELETE CASCADE,
    go_types     INTEGER NOT NULL DEFAULT 0,
    binders      INTEGER NOT NULL DEFAULT 0,
    go_mounts    INTEGER NOT NULL DEFAULT 0,
    route_mounts INTEGER NOT NULL DEFAULT 0
);
```

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/store/ -run Migration0008 -v`
Expected: `--- PASS: TestMigration0008ResolveQueue`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/store/... ./internal/registry/...`
Expected: `ok`. If a test asserts the latest schema version is 7 (grep `LatestVersion\|want v7\|SchemaVersion = ` in `internal/`), update it to 8 in the same commit.

- [ ] **Step 6: Commit**

```bash
git add internal/store/migrations/0008_resolve_queue.sql internal/store/resolve_queue_schema_test.go
git commit -m "store: schema v8 keeps an update's re-resolution debt in the index"
```

---

### Task 3: registry: queue API, and resets that write the queue in the same transaction

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/reresolve.go:400-500` (`ResetFileResolutions`, `resetResolutions`), `internal/registry/registry_test.go:24-36` (`newTestRegistry`), `internal/registry/structure.go:156` (`placeholders`).
- Do not touch: `internal/pipeline/`, `replace.go`.
- Depends on: Task 2.
- Done when: `go test -race ./internal/registry/ -run 'ResolveQueue|ResetAndQueue'` passes, and `go test -race ./internal/registry/...` passes.

**Files:**
- Create: `internal/registry/resolvequeue.go`, `internal/registry/resolvequeue_test.go`
- Modify: `internal/registry/reresolve.go` (`ResetFileResolutions` delegates to a tx helper)

- [ ] **Step 1: Write the failing test** `internal/registry/resolvequeue_test.go`:

```go
package registry

import (
	"context"
	"reflect"
	"testing"
)

func seedRun(t *testing.T, r *Registry) int64 {
	t.Helper()
	ctx := context.Background()
	run, err := r.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func TestResolveQueueReplaceKeepsOrderAndOwed(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)

	if err := r.ReplaceResolveQueue(ctx, run, []string{"b.go", "a.go", "a.go"}, ResolveOwed{GoTypes: true}); err != nil {
		t.Fatal(err)
	}
	r.now = func() int64 { return 1_700_000_100 }
	if err := r.ReplaceResolveQueue(ctx, run, []string{"c.go", "a.go"}, ResolveOwed{GoTypes: true, Binders: true}); err != nil {
		t.Fatal(err)
	}
	paths, owed, err := r.ResolveQueue(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	// a.go kept its first enqueue time, so it stays ahead of c.go; b.go went.
	if want := []string{"a.go", "c.go"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("queue = %v, want %v", paths, want)
	}
	if owed != (ResolveOwed{GoTypes: true, Binders: true}) {
		t.Errorf("owed = %+v", owed)
	}
	if err := r.ReplaceResolveQueue(ctx, run, nil, ResolveOwed{}); err != nil {
		t.Fatal(err)
	}
	sel, changed, owed, err := r.ResolveQueueStats(ctx, run)
	if err != nil || sel != 0 || changed != 0 || owed.Any() {
		t.Errorf("after emptying: %d selected, %d changed, owed %+v, err %v", sel, changed, owed, err)
	}
}

// TestResetAndQueueIsOneTransaction: the files a step leaves are recorded by
// the same commit that resets the files it takes, and the changed rows whose
// names the step used are consumed by it.
func TestResetAndQueueIsOneTransaction(t *testing.T) {
	r, db := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	if _, err := db.ExecContext(ctx, `INSERT INTO resolve_queue(index_run_id, path, reason, names) VALUES(?, 'x.go', 'changed', 'X')`, run); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.ResetAndQueue(ctx, run, nil, []string{"d.go"}, ResolveOwed{GoTypes: true}, []string{"x.go"}); err != nil {
		t.Fatal(err)
	}
	paths, owed, err := r.ResolveQueue(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, []string{"d.go"}) || !owed.GoTypes {
		t.Errorf("queue %v owed %+v; want [d.go] with go types owed", paths, owed)
	}
	ch, err := r.QueuedChanges(ctx, run)
	if err != nil || len(ch) != 0 {
		t.Errorf("changed rows left: %+v (%v)", ch, err)
	}
}

func TestQueuedChangesSplitNames(t *testing.T) {
	r, db := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	if _, err := db.ExecContext(ctx, `INSERT INTO resolve_queue(index_run_id, path, reason, names) VALUES(?, 'a.go', 'changed', 'A'||char(10)||'B')`, run); err != nil {
		t.Fatal(err)
	}
	ch, err := r.QueuedChanges(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0].Path != "a.go" || !reflect.DeepEqual(ch[0].NamesBefore, []string{"A", "B"}) {
		t.Errorf("changes = %+v", ch)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/registry/ -run 'ResolveQueue|ResetAndQueue|QueuedChanges'`
Expected: `FAIL` with `r.ReplaceResolveQueue undefined`.

- [ ] **Step 3: Implement** `internal/registry/resolvequeue.go`:

```go
package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ResolveOwed is what a pass deferred until its queue is empty: the run-wide
// passes that would otherwise run once per step.
type ResolveOwed struct {
	GoTypes     bool // the Go type check
	Binders     bool // route mounts, handlers, client calls, deployment units, event merge
	GoMounts    bool // the Go router mounts, when a Go file or go.mod changed
	RouteMounts bool // the Python/Express router mounts, when a route changed
}

// Any reports whether anything is owed.
func (o ResolveOwed) Any() bool { return o.GoTypes || o.Binders || o.GoMounts || o.RouteMounts }

// Or is what either owes.
func (o ResolveOwed) Or(p ResolveOwed) ResolveOwed {
	return ResolveOwed{
		GoTypes: o.GoTypes || p.GoTypes, Binders: o.Binders || p.Binders,
		GoMounts: o.GoMounts || p.GoMounts, RouteMounts: o.RouteMounts || p.RouteMounts,
	}
}

// QueuedChange is a file replaced in place whose re-resolution has not run.
type QueuedChange struct {
	Path        string
	NamesBefore []string // what the file defined before it was replaced
}

// ResolveQueue is the files a step selected and did not reach, oldest first,
// and what the run owes.
func (r *Registry) ResolveQueue(ctx context.Context, runID int64) ([]string, ResolveOwed, error) {
	paths, err := r.strings(ctx, `
		SELECT path FROM resolve_queue
		 WHERE index_run_id = ? AND reason = 'selected'
		 ORDER BY enqueued_unix, path`, runID)
	if err != nil {
		return nil, ResolveOwed{}, fmt.Errorf("registry: resolve queue: %w", err)
	}
	owed, err := readOwed(ctx, r.db, runID)
	return paths, owed, err
}

// QueuedChanges is the files replaced in place whose re-resolution has not
// run yet, by path.
func (r *Registry) QueuedChanges(ctx context.Context, runID int64) ([]QueuedChange, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT path, names FROM resolve_queue
		 WHERE index_run_id = ? AND reason = 'changed' ORDER BY path`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: queued changes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []QueuedChange
	for rows.Next() {
		var c QueuedChange
		var names string
		if err := rows.Scan(&c.Path, &names); err != nil {
			return nil, fmt.Errorf("registry: queued changes: %w", err)
		}
		for _, n := range strings.Split(names, "\n") {
			if n = strings.TrimSpace(n); n != "" {
				c.NamesBefore = append(c.NamesBefore, n)
			}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ResolveQueueStats counts the queue for status.
func (r *Registry) ResolveQueueStats(ctx context.Context, runID int64) (selected, changed int, owed ResolveOwed, err error) {
	if err = r.db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM resolve_queue WHERE index_run_id = ? AND reason = 'selected'),
		       (SELECT count(*) FROM resolve_queue WHERE index_run_id = ? AND reason = 'changed')`,
		runID, runID).Scan(&selected, &changed); err != nil {
		return 0, 0, owed, fmt.Errorf("registry: resolve queue stats: %w", err)
	}
	owed, err = readOwed(ctx, r.db, runID)
	return selected, changed, owed, err
}

// ReplaceResolveQueue makes paths the run's selected queue and owed what it
// owes. A path already queued keeps its enqueue time, so it stays ahead of
// newer ones.
func (r *Registry) ReplaceResolveQueue(ctx context.Context, runID int64, paths []string, owed ResolveOwed) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("registry: replace resolve queue: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := writeQueueTx(ctx, tx, runID, paths, owed, nil, r.now()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: replace resolve queue: commit: %w", err)
	}
	return nil
}

// ResetAndQueue resets the references of the files in reset (as
// ResetFileResolutions does), makes queue the run's selected queue, records
// owed, and removes the changed rows of the paths in consumed, all in one
// transaction. The debt a step leaves and the resets that start the step are
// committed together, so stopping anywhere loses nothing.
func (r *Registry) ResetAndQueue(
	ctx context.Context, runID int64, reset []int64, queue []string, owed ResolveOwed, consumed []string,
) (refs, edges int, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: reset and queue: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// The first statement writes, so the transaction holds the write lock
	// before it reads; see ReplaceFile.
	if _, err := tx.ExecContext(ctx, `UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		return 0, 0, fmt.Errorf("registry: reset and queue: %w", err)
	}
	refs, edges, err = resetFilesTx(ctx, tx, runID, reset)
	if err != nil {
		return 0, 0, err
	}
	if err := writeQueueTx(ctx, tx, runID, queue, owed, consumed, r.now()); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("registry: reset and queue: commit: %w", err)
	}
	return refs, edges, nil
}

// writeQueueTx replaces the selected queue, removes the consumed changed rows
// and writes owed.
func writeQueueTx(ctx context.Context, tx *sql.Tx, runID int64, paths []string, owed ResolveOwed, consumed []string, now int64) error {
	want := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		want[p] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT path FROM resolve_queue WHERE index_run_id = ? AND reason = 'selected'`, runID)
	if err != nil {
		return fmt.Errorf("registry: read resolve queue: %w", err)
	}
	have := map[string]struct{}{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			_ = rows.Close()
			return fmt.Errorf("registry: read resolve queue: %w", err)
		}
		have[p] = struct{}{}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	del, err := tx.PrepareContext(ctx, `DELETE FROM resolve_queue WHERE index_run_id = ? AND reason = ? AND path = ?`)
	if err != nil {
		return fmt.Errorf("registry: resolve queue: %w", err)
	}
	defer func() { _ = del.Close() }()
	for p := range have {
		if _, keep := want[p]; !keep {
			if _, err := del.ExecContext(ctx, runID, "selected", p); err != nil {
				return fmt.Errorf("registry: resolve queue: delete: %w", err)
			}
		}
	}
	for _, p := range consumed {
		if _, err := del.ExecContext(ctx, runID, "changed", p); err != nil {
			return fmt.Errorf("registry: resolve queue: consume: %w", err)
		}
	}
	ins, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix)
		VALUES (?, ?, 'selected', '', ?)`)
	if err != nil {
		return fmt.Errorf("registry: resolve queue: %w", err)
	}
	defer func() { _ = ins.Close() }()
	sorted := make([]string, 0, len(want))
	for p := range want {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		if _, err := ins.ExecContext(ctx, runID, p, now); err != nil {
			return fmt.Errorf("registry: resolve queue: insert: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM resolve_owed WHERE index_run_id = ?`, runID); err != nil {
		return fmt.Errorf("registry: resolve owed: %w", err)
	}
	if owed.Any() {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO resolve_owed(index_run_id, go_types, binders, go_mounts, route_mounts)
			VALUES (?, ?, ?, ?, ?)`, runID, boolToInt(owed.GoTypes), boolToInt(owed.Binders),
			boolToInt(owed.GoMounts), boolToInt(owed.RouteMounts)); err != nil {
			return fmt.Errorf("registry: resolve owed: %w", err)
		}
	}
	return nil
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readOwed(ctx context.Context, q queryRower, runID int64) (ResolveOwed, error) {
	var g, b, gm, rm int
	err := q.QueryRowContext(ctx, `
		SELECT go_types, binders, go_mounts, route_mounts FROM resolve_owed WHERE index_run_id = ?`, runID).
		Scan(&g, &b, &gm, &rm)
	if errors.Is(err, sql.ErrNoRows) {
		return ResolveOwed{}, nil
	}
	if err != nil {
		return ResolveOwed{}, fmt.Errorf("registry: resolve owed: %w", err)
	}
	return ResolveOwed{GoTypes: g == 1, Binders: b == 1, GoMounts: gm == 1, RouteMounts: rm == 1}, nil
}
```

`boolToInt` already exists in the package (used by `replace.go:194`); `r.strings` exists (`reresolve.go`, used by `SymbolNamesUnder`). If `r.db` does not satisfy `queryRower` directly, pass `r.db.DB`.

In `internal/registry/reresolve.go`, split `ResetFileResolutions` so its body is reusable inside another transaction. Replace the function (from `func (r *Registry) ResetFileResolutions` through its closing brace) with:

```go
func (r *Registry) ResetFileResolutions(ctx context.Context, runID int64, fileIDs []int64) (refs, edges int, err error) {
	if len(fileIDs) == 0 {
		return 0, 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: reset file resolutions: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	refs, edges, err = resetFilesTx(ctx, tx, runID, fileIDs)
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, fmt.Errorf("registry: reset file resolutions: commit: %w", err)
	}
	return refs, edges, nil
}

// resetFilesTx is ResetFileResolutions inside the caller's transaction.
func resetFilesTx(ctx context.Context, tx *sql.Tx, runID int64, fileIDs []int64) (refs, edges int, err error) {
	if len(fileIDs) == 0 {
		return 0, 0, nil
	}
	ids := append([]int64(nil), fileIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for start := 0; start < len(ids); start += idChunk {
		n, err := resetResolutions(ctx, tx, runID, ids[start:min(start+idChunk, len(ids))])
		if err != nil {
			return 0, 0, err
		}
		edges += n
	}
	stmt, err := tx.PrepareContext(ctx, `
		UPDATE symbol_references
		   SET resolution = 'pending', resolved_symbol_id = NULL,
		       resolution_source = '', prior_resolution = '', external = 0
		 WHERE file_id = ? AND resolution <> 'pending' AND resolution_source <> 'compiler'`)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: reset file resolutions: prepare: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, id := range ids {
		res, err := stmt.ExecContext(ctx, id)
		if err != nil {
			return 0, 0, fmt.Errorf("registry: reset file resolutions: references: %w", err)
		}
		m, _ := res.RowsAffected()
		refs += int(m)
	}
	return refs, edges, nil
}
```
Keep the existing doc comment above `ResetFileResolutions`.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/registry/ -run 'ResolveQueue|ResetAndQueue|QueuedChanges|Reset' -v`
Expected: all `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/registry/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/resolvequeue.go internal/registry/resolvequeue_test.go internal/registry/reresolve.go
git commit -m "registry: the re-resolution queue is read and written with the resets that create it, in one transaction"
```

---

### Task 4: registry: replacing or deleting a file records a `changed` row in its own transaction

**Agent brief**
- Model: sonnet
- Read first: `internal/registry/replace.go:262-330` (`deleteFileRows`), `internal/registry/delete.go:60-90`, `internal/registry/resolvequeue.go` (Task 3).
- Do not touch: `internal/pipeline/` (Task 7 consumes the rows).
- Depends on: Task 3.
- Done when: `go test -race ./internal/registry/...` passes.

**Files:**
- Modify: `internal/registry/replace.go`
- Modify: `internal/registry/resolvequeue_test.go` (add a test)

- [ ] **Step 1: Write the failing test** (append to `internal/registry/resolvequeue_test.go`):

```go
// TestReplaceFileQueuesTheChangeWithItsOldNames: the names a file defined
// before it was replaced are kept with the change, in the replacing
// transaction, so a pass that dies before re-resolving still knows which
// callers the change can rebind.
func TestReplaceFileQueuesTheChangeWithItsOldNames(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	sym := func(name string) []model.Symbol {
		return []model.Symbol{{Kind: model.KindFunction, Name: name, FQN: "p." + name,
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode}}
	}
	// First write of a.go: a change with no earlier names.
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h1"}, sym("Old"), nil); err != nil {
		t.Fatal(err)
	}
	if ch, _ := r.QueuedChanges(ctx, run); len(ch) != 1 || len(ch[0].NamesBefore) != 0 {
		t.Fatalf("after the first write: %+v, want a.go with no names", ch)
	}
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h2"}, sym("New"), nil); err != nil {
		t.Fatal(err)
	}
	ch, err := r.QueuedChanges(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 1 || ch[0].Path != "a.go" || !reflect.DeepEqual(ch[0].NamesBefore, []string{"Old"}) {
		t.Fatalf("changes = %+v, want a.go with [Old]", ch)
	}
	// Replaced again before any re-resolution: the names accumulate.
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h3"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	ch, _ = r.QueuedChanges(ctx, run)
	if len(ch) != 1 || !reflect.DeepEqual(ch[0].NamesBefore, []string{"Old", "New"}) {
		t.Fatalf("after a second replace: %+v, want [Old New]", ch)
	}
	if err := r.DeleteFile(ctx, run, "a.go"); err != nil {
		t.Fatal(err)
	}
	if ch, _ = r.QueuedChanges(ctx, run); len(ch) != 1 {
		t.Fatalf("after delete: %+v, want one row for a.go", ch)
	}
}
```

Add `"github.com/satyendrakumarsingh/graphlume/pkg/model"` to the imports. The run is never committed, so `ReplaceFile`/`DeleteFile` need no `AllowCommittedRun()`; if either refuses an uncommitted run, pass `AllowCommittedRun()` (`replace.go`).

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/registry/ -run TestReplaceFileQueuesTheChange`
Expected: `FAIL ... after the first write: [], want a.go with no names`.

- [ ] **Step 3: Implement.** In `internal/registry/replace.go`, in `deleteFileRows`, insert this block immediately **before** the `UPDATE symbol_references SET resolution = 'pending'...` statement (the symbols still exist at that point):

```go
	// The change, with the names the file defined until now, recorded in
	// this transaction: re-resolution decides which other files a change can
	// rebind from these names, and once the rows below are gone nothing else
	// remembers them. Consumed by the pass that re-resolves (ResetAndQueue);
	// left behind only when that pass never ran. See migration 0008.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO resolve_queue (index_run_id, path, reason, names, enqueued_unix)
		SELECT ?, ?, 'changed',
		       COALESCE((SELECT group_concat(name, char(10)) FROM (
		                   SELECT DISTINCT s.name AS name FROM symbols s JOIN files f ON f.id = s.file_id
		                    WHERE f.index_run_id = ? AND f.path = ?
		                      AND s.kind NOT IN ('file', 'configuration')
		                    ORDER BY s.name)), ''),
		       CAST(strftime('%s', 'now') AS INTEGER)
		ON CONFLICT (index_run_id, reason, path) DO UPDATE SET
		       names = CASE
		                 WHEN excluded.names = '' THEN resolve_queue.names
		                 WHEN resolve_queue.names = '' THEN excluded.names
		                 ELSE resolve_queue.names || char(10) || excluded.names
		               END`, runID, path, runID, path); err != nil {
		return 0, fmt.Errorf("queue the change: %w", err)
	}
```

`QueuedChanges` returns the names in stored order; the second replace in the test appends `New` after `Old`, so no sort is needed. (`'file'` is `FileCallerKind`; `'configuration'` is `model.KindConfiguration`, excluded for the reason given in commit 47d53ce.)

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/registry/ -run TestReplaceFileQueuesTheChange -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/registry/... ./internal/pipeline/...`
Expected: `ok`. Pipeline tests still pass: nothing reads the rows yet.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/replace.go internal/registry/resolvequeue_test.go
git commit -m "registry: replacing a file remembers what it defined until the change is re-resolved"
```

---

### Task 5: pipeline: `Resolve` takes a file allowlist, so the cap bounds work and not just resets

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/resolve.go:13-80` (`ResolveOptions`), `:107-260` (`Resolve`); `internal/registry/references.go:190-330` (`EachFilePageWithRefs`, `loadFilePage`, `filePageSize`); `internal/pipeline/reresolve.go:378-430`; `internal/pipeline/incremental_slices_test.go`.
- Do not touch: `resolvebacklog.go` (Task 6).
- Done when: `go test -race ./internal/pipeline/ -run 'CapBoundsWork|Sliced|Budget'` and `go test -race ./internal/registry/...` pass.

**Files:**
- Modify: `internal/registry/references.go`, `internal/pipeline/resolve.go`, `internal/pipeline/reresolve.go`
- Create: `internal/pipeline/resolvequeue_test.go`

- [ ] **Step 1: Write the failing test** `internal/pipeline/resolvequeue_test.go`:

```go
package pipeline

import (
	"context"
	"testing"
	"time"
)

func (h *harness) filesWithPendingRefs() int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(context.Background(), `
		SELECT count(DISTINCT sr.file_id) FROM symbol_references sr JOIN files f ON f.id = sr.file_id
		 WHERE f.index_run_id = ? AND sr.resolution = 'pending'`, h.runID).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// TestCapBoundsWork: with a cap of one file per step, one step resolves one
// file. Before the allowlist, Resolve bound every pending reference in the
// run, so the cap limited the resets and nothing else.
func TestCapBoundsWork(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"d.go": "package p\n\nfunc D() {}\n",
		"a.go": "package p\n\nfunc A() { D() }\n",
		"b.go": "package p\n\nfunc B() { D() }\n",
		"c.go": "package p\n\nfunc C() { D() }\n",
	})
	h.resolveAll()
	// Deleting d.go makes the three callers' references pending.
	h.remove("d.go")
	dir := t.TempDir()
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir, Budget: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	// One step in Incremental and one in the drain (a drain always runs one
	// step), one file each: one of the three callers is still pending.
	if got := h.filesWithPendingRefs(); got != 1 {
		t.Fatalf("%d files still hold pending references, want 1 (stats %+v)", got, stats)
	}
	if stats.Remaining != 1 {
		t.Errorf("Remaining = %d, want 1", stats.Remaining)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir,
	}); err != nil {
		t.Fatal(err)
	}
	if got := h.filesWithPendingRefs(); got != 0 {
		t.Fatalf("after the second pass %d files are pending", got)
	}
	full := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { D() }\n",
		"b.go": "package p\n\nfunc B() { D() }\n",
		"c.go": "package p\n\nfunc C() { D() }\n",
	})
	full.resolveAll()
	diffEdges(t, "capped passes", h.edgeSet(), full.edgeSet())
}
```

Both passes share `dir`: until Task 6 the queue is the `resolve.backlog` file in it.

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run TestCapBoundsWork`
Expected: `FAIL ... 0 files still hold pending references, want 1`.

- [ ] **Step 3: Implement.**

(a) `internal/registry/references.go`, after `EachFilePageWithRefs`, add:

```go
// EachFilePageWithRefsAmong is EachFilePageWithRefs over the given files
// only. It is how an incremental step re-resolves the files it took and no
// others: the pending references of a file a step left for later stay
// pending, so the step's cost is bounded by the files it took. It does not
// run EachFilePageWithRefs's repair of orphaned references; the full pass
// does.
func (r *Registry) EachFilePageWithRefsAmong(ctx context.Context, runID int64, ids []int64, fn func([]FileRefs) error) error {
	if len(ids) == 0 {
		return nil
	}
	sorted := append([]int64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	uniq := sorted[:0]
	for i, id := range sorted {
		if i == 0 || id != sorted[i-1] {
			uniq = append(uniq, id)
		}
	}
	for start := 0; start < len(uniq); start += filePageSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := uniq[start:min(start+filePageSize, len(uniq))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := r.db.QueryContext(ctx, `
			SELECT f.id, f.path, f.language
			  FROM files f
			 WHERE f.index_run_id = ?
			   AND f.id IN (`+placeholders(len(chunk))+`)
			   AND EXISTS (SELECT 1 FROM symbol_references sr
			                WHERE sr.file_id = f.id AND sr.resolution = 'pending')
			 ORDER BY f.path`, args...)
		if err != nil {
			return fmt.Errorf("registry: list files with references: %w", err)
		}
		files := make([]fileRow, 0, len(chunk))
		for rows.Next() {
			var fr fileRow
			if err := rows.Scan(&fr.id, &fr.path, &fr.language); err != nil {
				_ = rows.Close()
				return err
			}
			files = append(files, fr)
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(files) == 0 {
			continue
		}
		page, err := r.loadFilePage(ctx, files)
		if err != nil {
			return err
		}
		if err := fn(page); err != nil {
			return err
		}
	}
	return nil
}
```
Add `"sort"` to the imports if missing.

(b) `internal/pipeline/resolve.go`: add to `ResolveOptions` (after `SkipRouteMounts`):

```go
	// Files, when non-nil, limits the reference loop to these files: only
	// their pending references are bound. An incremental step that took some
	// of the selected files sets it, so the files it left (and their pending
	// references) wait for the step that takes them. Nil is every file
	// holding a pending reference, which is what a full resolve does.
	Files []int64
```

In `Resolve`, replace `err = reg.EachFilePageWithRefs(ctx, runID, func(page []registry.FileRefs) error {` with:

```go
	each := reg.EachFilePageWithRefs
	if opts.Files != nil {
		only := opts.Files
		each = func(ctx context.Context, runID int64, fn func([]registry.FileRefs) error) error {
			return reg.EachFilePageWithRefsAmong(ctx, runID, only, fn)
		}
	}
	err = each(ctx, runID, func(page []registry.FileRefs) error {
```

(c) `internal/pipeline/reresolve.go`, in `reresolveIncremental`, change the `Resolve` call inside the rounds loop to:

```go
		ropts := ResolveOptions{SkipGoMounts: !goChanged, SkipRouteMounts: !routesTouched}
		if lim.cap > 0 {
			// Only what this step took. Without it Resolve would bind every
			// pending reference in the run, including those of the files just
			// left for the next step, and the cap would bound the resets only.
			ropts.Files = append([]int64(nil), ids...)
		}
		if _, err := Resolve(ctx, reg, runID, ropts); err != nil {
			return nil, err
		}
```

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'CapBoundsWork|Sliced|Budget|Equivalence' -v`
Expected: `--- PASS` for `TestCapBoundsWork`, `TestSlicedIncrementalEquivalence/*`, `TestBudgetStopsBetweenStepsAndKeepsProgress`, and the existing equivalence tests.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/registry/references.go internal/pipeline/resolve.go internal/pipeline/reresolve.go internal/pipeline/resolvequeue_test.go
git commit -m "incremental: a capped step binds only the files it took, so the cap bounds the time a step holds the lock"
```

---

### Task 6: pipeline: the backlog lives in the index, queued files come first, and an uncapped pass leaves it alone

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/resolvebacklog.go` (whole), `internal/pipeline/incremental_slices.go` (`drainResolveBacklog`), `internal/pipeline/reresolve.go:229-470` and `:865-885` (`resolveLimit`, `goPath`), `internal/pipeline/incremental.go` (the `if opts.Resolve && (...)` block that starts with `backlog := newResolveBacklog(opts.BacklogDir)`), `internal/registry/resolvequeue.go`.
- Do not touch: `internal/registry/` (Tasks 3-4 own it), `internal/cli/`.
- Depends on: Tasks 3, 5.
- Done when: `go test -race ./internal/pipeline/...` passes.

**Files:**
- Rewrite: `internal/pipeline/resolvebacklog.go`
- Modify: `internal/pipeline/reresolve.go`, `internal/pipeline/incremental.go`, `internal/pipeline/incremental_slices.go`, `internal/pipeline/incremental_slices_test.go`, `internal/pipeline/resolvequeue_test.go`

- [ ] **Step 1: Write the failing tests** (append to `internal/pipeline/resolvequeue_test.go`; add imports `os`, `path/filepath`, `reflect`, `registry`):

```go
func TestOrderFirst(t *testing.T) {
	got := orderFirst([]int64{1, 2, 3, 4, 5, 6}, []int64{5, 9}, []int64{3, 5}, []int64{6})
	if want := []int64{5, 3, 6, 1, 2, 4}; !reflect.DeepEqual(got, want) {
		t.Errorf("orderFirst = %v, want %v", got, want)
	}
}

// TestQueueIsInTheIndex: what a capped step leaves is in the index, not in a
// file beside it, and the next pass finishes it.
func TestQueueIsInTheIndex(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"d.go": "package p\n\nfunc D() {}\n",
		"a.go": "package p\n\nfunc A() { D() }\n",
		"b.go": "package p\n\nfunc B() { D() }\n",
		"c.go": "package p\n\nfunc C() { D() }\n",
	})
	h.resolveAll()
	h.remove("d.go")
	dir := t.TempDir()
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1, BacklogDir: dir, Budget: time.Nanosecond,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, backlogFile)); err == nil {
		t.Error("a resolve.backlog file was written; the queue belongs in the index")
	}
	queued, _, err := h.reg.ResolveQueue(ctx, h.runID)
	if err != nil || len(queued) != 1 {
		t.Fatalf("queue = %v (%v), want one file", queued, err)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if queued, _, _ = h.reg.ResolveQueue(ctx, h.runID); len(queued) != 0 {
		t.Errorf("queue after the second pass = %v", queued)
	}
}

// TestLegacyBacklogFileIsImported: a resolve.backlog written by the file
// version is taken into the queue once and removed.
func TestLegacyBacklogFileIsImported(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, backlogFile), []byte("!gotypes\na.go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newResolveBacklog(h.reg, h.runID, dir)
	paths, owed, err := b.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, []string{"a.go"}) || !owed.GoTypes {
		t.Errorf("load = %v %+v, want [a.go] with go types owed", paths, owed)
	}
	if _, err := os.Stat(filepath.Join(dir, backlogFile)); err == nil {
		t.Error("the legacy file is still there")
	}
}

// TestUncappedPassLeavesTheQueue: a pass with no cap (the edit refresher's
// synchronous check) does not take a queue another writer left, which could
// be thousands of files inside one tool call.
func TestUncappedPassLeavesTheQueue(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() {}\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	h.resolveAll()
	if err := h.reg.ReplaceResolveQueue(ctx, h.runID, []string{"b.go"}, registry.ResolveOwed{}); err != nil {
		t.Fatal(err)
	}
	h.write("a.go", "package p\n\nfunc A() { B() }\n")
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild}); err != nil {
		t.Fatal(err)
	}
	queued, _, err := h.reg.ResolveQueue(ctx, h.runID)
	if err != nil || !reflect.DeepEqual(queued, []string{"b.go"}) {
		t.Errorf("queue = %v (%v), want [b.go] untouched", queued, err)
	}
}
```

In `internal/pipeline/incremental_slices_test.go`: delete `TestBacklogRoundTrip` (the file round trip is gone; `TestLegacyBacklogFileIsImported` and the registry tests replace it). In `TestSlicedIncrementalEquivalence`, after the existing `os.Stat(... backlogFile)` check, add:

```go
			if q, owed, _ := inc.reg.ResolveQueue(context.Background(), inc.runID); len(q) != 0 || owed.Any() {
				t.Errorf("queue %v owed %+v after the pass finished", q, owed)
			}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run 'OrderFirst|QueueIsInTheIndex|LegacyBacklog|UncappedPass'`
Expected: build failure `undefined: orderFirst` and `too many arguments in call to newResolveBacklog`.

- [ ] **Step 3: Implement.**

(a) Replace `internal/pipeline/resolvebacklog.go` entirely:

```go
package pipeline

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// backlogFile is the file the backlog was kept in before it moved into the
// index (migration 0008). A file left by that version is imported once.
const backlogFile = "resolve.backlog"

// goTypesOwed was that file's first line when the Go type check was owed.
const goTypesOwed = "!gotypes"

// resolveBacklog is the run's re-resolution queue: files a step selected and
// did not reach, and the run-wide passes deferred until there are none. It is
// registry.ResolveQueue; this type adds the one-time import of the legacy
// file and keeps the pipeline's call sites short.
type resolveBacklog struct {
	reg    *registry.Registry
	runID  int64
	legacy string // the legacy file's path, or "" when there is no index directory
}

func newResolveBacklog(reg *registry.Registry, runID int64, dir string) *resolveBacklog {
	b := &resolveBacklog{reg: reg, runID: runID}
	if dir != "" {
		b.legacy = filepath.Join(dir, backlogFile)
	}
	return b
}

// load returns the queued files, oldest first, and what is owed.
func (b *resolveBacklog) load(ctx context.Context) ([]string, registry.ResolveOwed, error) {
	if b == nil {
		return nil, registry.ResolveOwed{}, nil
	}
	if err := b.importLegacy(ctx); err != nil {
		return nil, registry.ResolveOwed{}, err
	}
	return b.reg.ResolveQueue(ctx, b.runID)
}

// save replaces the queue and what is owed.
func (b *resolveBacklog) save(ctx context.Context, paths []string, owed registry.ResolveOwed) error {
	if b == nil {
		return nil
	}
	return b.reg.ReplaceResolveQueue(ctx, b.runID, paths, owed)
}

// size is how many files the queue holds.
func (b *resolveBacklog) size(ctx context.Context) int {
	p, _, _ := b.load(ctx)
	return len(p)
}

// importLegacy moves a resolve.backlog file into the queue and removes it.
func (b *resolveBacklog) importLegacy(ctx context.Context) error {
	if b.legacy == "" {
		return nil
	}
	f, err := os.Open(b.legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var paths []string
	owed := registry.ResolveOwed{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		switch line := strings.TrimSpace(sc.Text()); {
		case line == "":
		case line == goTypesOwed:
			owed.GoTypes = true
		default:
			paths = append(paths, line)
		}
	}
	_ = f.Close()
	if err := sc.Err(); err != nil {
		return err
	}
	have, had, err := b.reg.ResolveQueue(ctx, b.runID)
	if err != nil {
		return err
	}
	if err := b.reg.ReplaceResolveQueue(ctx, b.runID, append(have, paths...), had.Or(owed)); err != nil {
		return err
	}
	return os.Remove(b.legacy)
}
```

(b) `internal/pipeline/reresolve.go`: replace `type resolveLimit struct { ... }` with:

```go
// resolveLimit bounds one re-resolution step. The zero value is no bound and
// no queue.
type resolveLimit struct {
	// cap is the most files one step re-resolves; the rest are queued.
	cap int
	// take is whether the step takes the queue into its selection. A pass
	// with a cap takes it; an uncapped pass (the edit refresher's check)
	// leaves it to the writer that drains it.
	take    bool
	backlog *resolveBacklog
	// owed is what the run already owed before this step.
	owed registry.ResolveOwed
}
```

Add after `goPath`:

```go
// orderFirst returns ids (a sorted selection) with the members of each group,
// in group order, first, and the rest after them in ascending order. A step
// with a cap takes the head, so this is the order debt is paid in.
func orderFirst(ids []int64, groups ...[]int64) []int64 {
	in := make(map[int64]bool, len(ids))
	for _, id := range ids {
		in[id] = true
	}
	out := make([]int64, 0, len(ids))
	placed := make(map[int64]bool, len(ids))
	for _, g := range groups {
		for _, id := range g {
			if in[id] && !placed[id] {
				placed[id] = true
				out = append(out, id)
			}
		}
	}
	for _, id := range ids {
		if !placed[id] {
			out = append(out, id)
		}
	}
	return out
}

// owedFor is what deferring these paths owes.
func owedFor(paths []string) registry.ResolveOwed {
	return registry.ResolveOwed{GoTypes: goPath(paths)}
}
```

In `reresolveIncremental`:
1. Replace the block

```go
	// Files an earlier step selected and did not reach come first of all.
	queued, _ := lim.backlog.load()
	for _, path := range queued {
		if f, ok := byPath[path]; ok {
			sel.add(f.ID)
		}
	}
```
with
```go
	// Files an earlier step selected and did not reach. Taken first (see
	// orderFirst below) when this step takes the queue at all.
	var queued []string
	var queuedIDs []int64
	if lim.backlog != nil {
		var err error
		if queued, _, err = lim.backlog.load(ctx); err != nil {
			return nil, fmt.Errorf("read the resolve queue: %w", err)
		}
	}
	if lim.take {
		for _, path := range queued {
			if f, ok := byPath[path]; ok {
				sel.add(f.ID)
				queuedIDs = append(queuedIDs, f.ID)
			}
		}
	}
	var changedIDs []int64
	for path := range p.after {
		if f, ok := byPath[path]; ok {
			changedIDs = append(changedIDs, f.ID)
		}
	}
	sort.Slice(changedIDs, func(i, j int) bool { return changedIDs[i] < changedIDs[j] })
```
2. Replace the round body from `ids := sel.sorted()` through the end of the `if round == 0 && lim.cap > 0 && len(ids) > lim.cap { ... }` block **and** the following `ResetFileResolutions` call with:

```go
		ids := sel.sorted()
		if round == 0 {
			ids = orderFirst(ids, queuedIDs, changedIDs, pending)
		}
		if round == 0 && lim.cap > 0 && len(ids) > lim.cap {
			for _, id := range ids[lim.cap:] {
				deferred = append(deferred, byID[id].Path)
			}
			ids = ids[:lim.cap]
		}
		paths := make([]string, 0, len(ids)+len(extraPaths))
		for _, id := range ids {
			paths = append(paths, byID[id].Path)
		}
		paths = append(paths, extraPaths...)

		old, err := reg.HeuristicInheritance(ctx, runID, paths)
		if err != nil {
			return nil, err
		}
		old = append(old, inheritanceBefore...)
		if round == 0 && lim.backlog != nil {
			// What this step leaves (and everything still owed from before)
			// is committed with the resets that start it: stopping anywhere
			// from here loses no file. The changed rows whose names chose this
			// selection are consumed by the same commit.
			owe := append(append([]string(nil), queued...), deferred...)
			if _, _, err := reg.ResetAndQueue(ctx, runID, ids, owe, lim.owed.Or(owedFor(deferred)), consumedPaths); err != nil {
				return nil, fmt.Errorf("reset and queue: %w", err)
			}
		} else if _, _, err := reg.ResetFileResolutions(ctx, runID, ids); err != nil {
			return nil, err
		}
```
   Before the rounds loop (next to `var deferred []string`), add `consumedPaths := changed` (Task 7 appends recovered paths to it). Keep the `HeuristicInheritance`/`old` lines only once: the replacement above already contains them, so delete the originals that followed.
3. Replace the final save block

```go
	if lim.backlog != nil {
		if err := lim.backlog.save(deferred, lim.owesTypes || goPath(deferred)); err != nil {
```
with
```go
	if lim.backlog != nil {
		left := deferred
		if !lim.take {
			// Not this step's queue to settle: keep it as it was.
			left = append(append([]string(nil), queued...), deferred...)
		}
		if err := lim.backlog.save(ctx, left, lim.owed.Or(owedFor(deferred))); err != nil {
```
(keep the `return nil, fmt.Errorf("record the files left for the next step: %w", err)` and braces).

(c) `internal/pipeline/incremental.go`: replace

```go
		backlog := newResolveBacklog(opts.BacklogDir)
		_, owesTypes := backlog.load()
		lim := resolveLimit{backlog: backlog, owesTypes: owesTypes}
		if backlog != nil {
			lim.cap = opts.ResolveCap
		}
```
with
```go
		backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
		_, owed, err := backlog.load(ctx)
		if err != nil {
			return stats, fmt.Errorf("read the resolve queue: %w", err)
		}
		lim := resolveLimit{backlog: backlog, owed: owed, cap: opts.ResolveCap, take: opts.ResolveCap > 0}
```
and replace the whole `if goTouched || owesTypes { ... }` block with:

```go
		if goTouched || owed.GoTypes {
			left, owedNow, err := backlog.load(ctx)
			if err != nil {
				return stats, fmt.Errorf("read the resolve queue: %w", err)
			}
			if lim.take && len(left) > 0 {
				// More files still to re-resolve: the type check runs once
				// they are done, not after every step, and is recorded as
				// owed so stopping here does not forget it.
				owedNow.GoTypes = true
				if err := backlog.save(ctx, left, owedNow); err != nil {
					return stats, fmt.Errorf("record the type check owed: %w", err)
				}
			} else {
				if opts.Root != "" {
					_ = CheckGoTypes(ctx, reg, runID, GoTypesOptions{Root: opts.Root})
				}
				_, _ = MountGoRouters(ctx, reg, runID)
				// Settled for the files resolved so far; still owed if a
				// queue this pass did not take holds more.
				owedNow.GoTypes = len(left) > 0
				if err := backlog.save(ctx, left, owedNow); err != nil {
					return stats, fmt.Errorf("record the type check: %w", err)
				}
			}
		}
```
Update the `ResolveCap` doc comment on `IncrementalOptions`: the cap no longer needs `BacklogDir`; `BacklogDir` is now "the index's directory, read once for a legacy resolve.backlog file".

(d) `internal/pipeline/incremental_slices.go`: replace `drainResolveBacklog` with:

```go
// drainResolveBacklog re-resolves the files earlier steps left, a step at a
// time, until none are left or the budget (counted from began) has passed. It
// returns how many are left. At least one step runs when there is a queue.
func drainResolveBacklog(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	opts IncrementalOptions,
	budget time.Duration,
	began time.Time,
) (int, error) {
	backlog := newResolveBacklog(reg, runID, opts.BacklogDir)
	first := true
	for {
		paths, owed, err := backlog.load(ctx)
		if err != nil {
			return 0, fmt.Errorf("read the resolve queue: %w", err)
		}
		if len(paths) == 0 && !owed.Any() {
			return 0, nil
		}
		if !first && budget > 0 && time.Since(began) >= budget {
			return len(paths), nil
		}
		first = false
		if len(paths) > 0 {
			plan, err := planReresolve(ctx, reg, runID, nil)
			if err != nil {
				return len(paths), fmt.Errorf("plan re-resolution: %w", err)
			}
			lim := resolveLimit{cap: opts.ResolveCap, take: true, backlog: backlog, owed: owed}
			resolved, err := reresolveIncremental(ctx, reg, runID, plan, false, lim)
			if err != nil {
				return len(paths), fmt.Errorf("incremental resolve: %w", err)
			}
			left, owedNow, err := backlog.load(ctx)
			if err != nil {
				return len(paths), err
			}
			if len(left) > 0 {
				if len(resolved) == 0 {
					// Nothing moved: the files named are gone. Do not spin.
					return len(left), nil
				}
				continue
			}
			owed = owedNow.Or(owedFor(resolved))
		}
		if err := settleOwed(ctx, reg, runID, opts.Root, owed); err != nil {
			return 0, err
		}
		return 0, backlog.save(ctx, nil, registry.ResolveOwed{})
	}
}

// settleOwed runs the run-wide passes a queue deferred, once, when it is
// empty.
func settleOwed(ctx context.Context, reg *registry.Registry, runID int64, root string, owed registry.ResolveOwed) error {
	if owed.GoTypes {
		if root != "" {
			_ = CheckGoTypes(ctx, reg, runID, GoTypesOptions{Root: root})
		}
		_, _ = MountGoRouters(ctx, reg, runID)
	}
	return nil
}
```

(e) In `internal/cli/index.go` `refreshIndex`, the cap no longer needs a directory; change

```go
	if g.refreshBatch > 0 && g.refreshResolveCap > 0 {
		ropts.ResolveCap = g.refreshResolveCap
		ropts.BacklogDir = filepath.Dir(g.DBPath())
	}
```
to
```go
	if g.refreshBatch > 0 && g.refreshResolveCap > 0 {
		ropts.ResolveCap = g.refreshResolveCap
	}
	// Read once for a resolve.backlog an earlier build left beside the index.
	ropts.BacklogDir = filepath.Dir(g.DBPath())
```
This is the only `internal/cli` edit in this task.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'OrderFirst|QueueIsInTheIndex|LegacyBacklog|UncappedPass|CapBoundsWork|Sliced|Budget|Bulk' -v`
Expected: all `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go build ./... && go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/... ./internal/cli/ -run 'Index|Refresh|AutoIndex|Watch'`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/ internal/cli/index.go
git commit -m "incremental: files a step leaves are queued in the index with its resets and are taken first by the next step"
```

---

### Task 7: pipeline: a pass that died after replacing files still re-resolves their callers

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/reresolve.go:229-330` (selection rules 1-4), `:514-560` (`referenceableNames`, `importKeysOf`), `internal/registry/resolve_write.go:50` (`FileSymbols`), `internal/registry/resolvequeue.go` (`QueuedChanges`).
- Do not touch: `internal/registry/`.
- Depends on: Tasks 4, 6.
- Done when: `go test -race ./internal/pipeline/...` passes.

**Files:**
- Modify: `internal/pipeline/reresolve.go`, `internal/pipeline/resolvequeue_test.go`

- [ ] **Step 1: Write the failing test** (append to `internal/pipeline/resolvequeue_test.go`):

```go
// TestAChangeReplacedButNeverReResolvedIsRecovered: b.go calls C, which no
// file defines. a.go gains C. The pass that replaced a.go dies before
// re-resolving (Resolve: false stands in for the crash). The next pass sees no
// changed file on disk, so only the recorded change can select b.go.
func TestAChangeReplacedButNeverReResolvedIsRecovered(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() {}\n",
		"b.go": "package p\n\nfunc B() { C() }\n",
	})
	h.resolveAll()
	h.write("a.go", "package p\n\nfunc A() {}\n\nfunc C() {}\n")
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild}); err != nil {
		t.Fatal(err)
	}
	full := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() {}\n\nfunc C() {}\n",
		"b.go": "package p\n\nfunc B() { C() }\n",
	})
	full.resolveAll()
	diffEdges(t, "recovered pass", h.edgeSet(), full.edgeSet())
	if ch, _ := h.reg.QueuedChanges(ctx, h.runID); len(ch) != 0 {
		t.Errorf("changed rows left after recovery: %+v", ch)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run TestAChangeReplacedButNeverReResolvedIsRecovered`
Expected: `FAIL` from `diffEdges` naming the missing `calls B@b.go -> C@a.go` edge.

- [ ] **Step 3: Implement.** In `reresolveIncremental`, immediately after the line `sort.Strings(changed)` (where `changed` lists `p.kinds`), add:

```go
	// Changes replaced by a pass that never re-resolved them (it died, or
	// ran without resolving): their rows are still queued. Their callers are
	// chosen as rule 3 chooses them, from the names the file defined before
	// (kept with the row) and the names it defines now; the import rule is
	// applied as for an added file, since what changed is not known.
	leftovers, err := reg.QueuedChanges(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read queued changes: %w", err)
	}
	var recovered []string
	for _, c := range leftovers {
		if _, inPlan := p.kinds[c.Path]; inPlan {
			continue
		}
		recovered = append(recovered, c.Path)
		for _, n := range c.NamesBefore {
			names[n] = struct{}{}
		}
		for _, k := range importKeysOf(c.Path) {
			importKeys[k] = struct{}{}
		}
		if f, ok := byPath[c.Path]; ok {
			sel.add(f.ID)
			syms, err := reg.FileSymbols(ctx, f.ID)
			if err != nil {
				return nil, err
			}
			for _, s := range syms {
				if string(s.Kind) != registry.FileCallerKind && string(s.Kind) != string(model.KindConfiguration) {
					names[s.Name] = struct{}{}
				}
			}
		}
	}
```

This block must come after the `names`, `importKeys` maps are declared; move the `names := ...`/`importKeys := ...` declarations above it if they are declared later. Then:
- set `consumedPaths := append(append([]string(nil), changed...), recovered...)` (replacing Task 6's `consumedPaths := changed`);
- in the `goChanged` loop, also range over `recovered`.

Check the field and constant names (`EnclosingSymbol.Kind`'s type, `registry.FileCallerKind`) in `internal/registry/resolve_write.go` and `filecaller.go`; adapt the comparison to their types. `model` is already imported by `reresolve.go` (`model.KindConfiguration` is used in `referenceableNames`).

When `lim.backlog == nil` (direct unit uses), `ResetAndQueue` is not called and recovered rows stay: that is correct, they are consumed by the next pass that has a backlog. Every production caller has one since Task 6.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'Recovered|Equivalence|Sliced' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/pipeline/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/reresolve.go internal/pipeline/resolvequeue_test.go
git commit -m "incremental: a pass that died after replacing files still rebinds their callers on the next pass"
```

---

### Task 8: pipeline: run-wide binders run once per pass, not once per step and round (M10)

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/resolve.go:260-380` (everything after `ResolveDeferred`: `PruneFileCallers`, `PruneImpossibleEdges`, `LinkExplicitImplementations`, route mounts, Go mounts, `BindEndpointHandlers`, `BindClientCalls`, deployment units, `UnifyEventSymbols`); `internal/pipeline/reresolve.go` rounds loop; `incremental_slices.go` `settleOwed`.
- Do not touch: `internal/registry/`.
- Depends on: Task 6.
- Done when: `go test -race ./internal/pipeline/...` passes, including every equivalence test.

**Files:**
- Modify: `internal/pipeline/resolve.go`, `internal/pipeline/reresolve.go`, `internal/pipeline/incremental_slices.go`, `internal/pipeline/resolvequeue_test.go`

**Scope note.** README M10 asks for two things: run the binders once per pass, and scope them to changed rows. This task does the first. Scoping each binder (`BindClientCalls`, `BindEndpointHandlers`, the mounts) to changed rows needs per-row change tracking that the stable-identity workstream (README §5 step 6) provides; it is not specified here.

- [ ] **Step 1: Write the failing test** (append to `internal/pipeline/resolvequeue_test.go`; add import `"sync/atomic"`):

```go
// TestBindersRunOncePerPass: a pass of four capped steps binds client calls
// once, at the end, not once per step.
func TestBindersRunOncePerPass(t *testing.T) {
	ctx := context.Background()
	tree := map[string]string{"d.go": "package p\n\nfunc D() {}\n"}
	for _, n := range []string{"a", "b", "c", "e"} {
		tree[n+".go"] = "package p\n\nfunc " + strings.ToUpper(n) + "() { D() }\n"
	}
	h := newHarness(t, tree)
	h.resolveAll()
	h.remove("d.go")
	var runs atomic.Int32
	runWideHook = func() { runs.Add(1) }
	t.Cleanup(func() { runWideHook = nil })
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 1, ResolveCap: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("run-wide binders ran %d times in one pass, want 1", got)
	}
}
```
(add `"strings"` to imports.)

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run TestBindersRunOncePerPass`
Expected: build failure `undefined: runWideHook`.

- [ ] **Step 3: Implement.**

(a) `internal/pipeline/resolve.go`: add to `ResolveOptions`:

```go
	// SkipRunWide leaves out the passes that read the whole run (route and
	// Go mounts, endpoint handlers, client calls, deployment units, the event
	// merge). An incremental pass sets it on every step and round and runs
	// RunWideBinders once when its queue is empty: their cost is O(rows in
	// the run), and a pass of many steps paid it once per step and round.
	SkipRunWide bool
```

Move every statement in `Resolve` from the `if !opts.SkipRouteMounts {` block through the `UnifyEventSymbols` block (inclusive, i.e. route mounts, Go mounts, handlers, client calls, deployment units, event merge, with their callbacks into `opts.On*`) into a new exported function, unchanged except for `return` statements, and call it from `Resolve`:

```go
	if !opts.SkipRunWide {
		if err := RunWideBinders(ctx, reg, runID, opts); err != nil {
			return stats, err
		}
	}
```

```go
// runWideHook, when set by a test, is called each time RunWideBinders runs.
var runWideHook func()

// RunWideBinders is the part of Resolve that reads the whole run: the router
// mounts (each unless opts skips it), endpoint handlers, client calls,
// deployment units and the event merge. Resolve runs it unless
// opts.SkipRunWide; an incremental pass runs it once, after its last step.
func RunWideBinders(ctx context.Context, reg *registry.Registry, runID int64, opts ResolveOptions) error {
	if runWideHook != nil {
		runWideHook()
	}
	// ... the moved statements, with `return stats, err` changed to `return err` ...
	return nil
}
```
If any moved statement wrote into `stats` (for example `stats.EventsMerged`), keep that statement in `Resolve` after the call, or pass the needed value back through the existing `opts.On*` callback; do not change what `Resolve` reports when `SkipRunWide` is false. `PruneFileCallers`, `PruneImpossibleEdges` and `LinkExplicitImplementations` stay in `Resolve`: they depend on the edges the step just wrote.

(b) `internal/pipeline/reresolve.go`: in the rounds loop set `ropts.SkipRunWide = true` on every `Resolve` call. After the loop, before the final queue save, compute what the step owes:

```go
	stepOwed := registry.ResolveOwed{Binders: true, GoMounts: goChanged, RouteMounts: routesTouched}
```
and change the final save to `lim.backlog.save(ctx, left, lim.owed.Or(owedFor(deferred)).Or(stepOwed))`. When `lim.backlog == nil` (no queue: direct unit uses), run the binders now instead:

```go
	if lim.backlog == nil {
		if err := RunWideBinders(ctx, reg, runID, ResolveOptions{SkipGoMounts: !goChanged, SkipRouteMounts: !routesTouched}); err != nil {
			return nil, err
		}
	}
```

(c) Settle the binders where the queue is found empty:
- `incremental_slices.go` `settleOwed`: before the Go block, add
```go
	if owed.Binders || owed.GoMounts || owed.RouteMounts {
		if err := RunWideBinders(ctx, reg, runID, ResolveOptions{SkipGoMounts: !owed.GoMounts, SkipRouteMounts: !owed.RouteMounts}); err != nil {
			return fmt.Errorf("run-wide binders: %w", err)
		}
	}
```
- `incremental.go`, in the block after `reresolveIncremental` (the `goTouched || owed.GoTypes` block from Task 6): restructure so that after re-resolution it loads `left, owedNow` once and, when `!lim.take || len(left) == 0`, calls `settleOwed(ctx, reg, runID, opts.Root, owedNow.Or(registry.ResolveOwed{GoTypes: goTouched}))` and saves `left` with `ResolveOwed{GoTypes: len(left) > 0 && goTouched}` cleared of `Binders/GoMounts/RouteMounts`; otherwise (capped, queue not empty) saves `left` with `owedNow` plus `GoTypes: goTouched`. Remove the old direct `CheckGoTypes`/`MountGoRouters` calls there (`settleOwed` does both).

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'BindersRunOnce|Equivalence|Sliced|Recovered|CapBoundsWork|Route|Mount|Client|Handler' -v`
Expected: `--- PASS`. If an existing route/mount/client-call incremental test fails, the binder ran with the wrong `Skip*` flags: the flags must be the OR over every step of the pass.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/cli/ -run 'Index|Refresh|Watch'`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/
git commit -m "incremental: route mounts, handlers, client calls and deployment units bind once per pass instead of once per step"
```

---
### Task 9: extractver: a per-language extractor version, guarded by a source-hash test

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/incremental.go:139-215` (`diffAgainst`, the doc comment explaining why a build change re-parses everything); `go.mod:12` (gotreesitter); the package list `internal/parse`, `internal/analyze`, `internal/analyze/api`, `internal/analyze/infra`, `internal/security`.
- Do not touch: anything outside the new package.
- Done when: `go test -race ./internal/extractver/...` passes.

**Files:**
- Create: `internal/extractver/extractver.go`, `internal/extractver/extractver_test.go`, `internal/extractver/testdata/sources.golden`

Why: today any build change makes every file dirty (`incremental.go:171`, `sameProducer`). On pulse (33,428 files) that is a full re-parse on each upgrade even when no extractor changed. A version per language lets a new build re-parse only what its extractors would read differently. The guard test is what keeps the version honest: when extractor source changes, the test fails until someone bumps the version or records that the change does not alter output.

- [ ] **Step 1: Write the failing test** `internal/extractver/extractver_test.go`:

```go
package extractver

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func TestOfIsSharedPlusLanguage(t *testing.T) {
	if got := Of("go"); !strings.HasPrefix(got, Shared+".") {
		t.Errorf("Of(go) = %q, want it to start with %q", got, Shared+".")
	}
	if Of("go") == Of("python") && perLanguage["go"] != perLanguage["python"] {
		t.Error("two languages with different versions share one")
	}
	if got := Of("no-such-language"); got != Shared+".0" {
		t.Errorf("Of(unknown) = %q, want %q", got, Shared+".0")
	}
}

// extractorDirs are the packages whose code decides what a file's rows are.
var extractorDirs = []string{
	"internal/parse", "internal/analyze", "internal/security",
}

func repoRoot(t *testing.T) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// sourcesHash hashes every non-test .go file under the extractor packages,
// and the go.mod line that pins the grammars.
func sourcesHash(t *testing.T) string {
	root := repoRoot(t)
	var files []string
	for _, d := range extractorDirs {
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !e.IsDir() && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(files)
	h := sha256.New()
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, f)
		h.Write([]byte(filepath.ToSlash(rel) + "\x00"))
		h.Write(b)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(mod), "\n") {
		if strings.Contains(line, "gotreesitter") {
			h.Write([]byte(strings.TrimSpace(line)))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestVersionsMoveWithTheExtractors fails when extractor source changed and
// the golden was not updated. Updating it is a decision: if the change can
// alter any file's rows, bump Shared or that language's perLanguage entry in
// the same commit. Then regenerate the golden with
// GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/.
func TestVersionsMoveWithTheExtractors(t *testing.T) {
	got := sourcesHash(t) + "\n" + Describe() + "\n"
	golden := filepath.Join("testdata", "sources.golden")
	if os.Getenv("GRAPHLUME_UPDATE_EXTRACTVER") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (generate it: GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/)", err)
	}
	if string(want) != got {
		t.Fatalf("extractor sources or versions changed.\n"+
			"If the change can alter what any file extracts, bump extractver.Shared or the language's entry.\n"+
			"Then: GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/\nwant:\n%s\ngot:\n%s", want, got)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/extractver/`
Expected: build failure, `no non-test Go files` / `undefined: Of`.

- [ ] **Step 3: Implement** `internal/extractver/extractver.go`:

```go
// Package extractver names the version of the code that turns one file into
// rows, per language.
//
// A content hash proves a file's source did not change; it cannot prove that
// this build extracts the same rows from it. Until this package, any build
// change re-parsed every file (pipeline.diffAgainst). With it, a file is
// trusted when the version recorded with it equals Of(its language) now.
//
// Bump Shared when a change can alter rows for every language (the walker,
// the registry's row shape, the analyze core). Bump one entry of perLanguage
// when the change is confined to that language's extractor or grammar.
// TestVersionsMoveWithTheExtractors fails until one of them is decided.
package extractver

import (
	"fmt"
	"sort"
	"strings"
)

// Shared is the version every language's extraction shares.
const Shared = "1"

// perLanguage is each language's own version; a language not listed is 0.
// Keys are the language names files are stored with (model.File.Language).
var perLanguage = map[string]int{}

// Of is the extractor version for a language: Shared, a dot, its own number.
func Of(language string) string {
	return fmt.Sprintf("%s.%d", Shared, perLanguage[language])
}

// Describe lists the versions, one per line, for the guard test's golden.
func Describe() string {
	keys := make([]string, 0, len(perLanguage))
	for k := range perLanguage {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("shared " + Shared)
	for _, k := range keys {
		fmt.Fprintf(&b, "\n%s %d", k, perLanguage[k])
	}
	return b.String()
}
```

- [ ] **Step 4: Generate the golden, then run, expect PASS**

Run: `mkdir -p internal/extractver/testdata && GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/ && go test -race ./internal/extractver/ -v`
Expected: `--- PASS: TestOfIsSharedPlusLanguage`, `--- PASS: TestVersionsMoveWithTheExtractors`. `testdata/sources.golden` has a 64-hex line then `shared 1`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/extractver/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/extractver/
git commit -m "extractver: each language's extractor has a version, and a test fails when its code changes without a decision"
```

---

### Task 10: store/registry: each file records the extractor version that read it (migration 0009)

**Agent brief**
- Model: sonnet
- Read first: `pkg/model/model.go:160-180` (`File`), `internal/registry/writer.go:105-118` and `:434-438`, `internal/registry/replace.go:174-180`, `internal/registry/read.go:110-150` (`Files`, `FileByPath`), `internal/store/resolve_queue_schema_test.go` (Task 2's test pattern).
- Do not touch: `internal/pipeline/` (Task 11).
- Depends on: Tasks 2, 9.
- Done when: `go test -race ./internal/store/... ./internal/registry/...` passes.

**Files:**
- Create: `internal/store/migrations/0009_extractor_version.sql`, `internal/store/extractor_version_schema_test.go`, `internal/registry/extractver_test.go`
- Modify: `pkg/model/model.go`, `internal/registry/writer.go`, `internal/registry/replace.go`, `internal/registry/read.go`

- [ ] **Step 1: Write the failing tests.**

`internal/store/extractor_version_schema_test.go`:
```go
package store

import (
	"context"
	"testing"
)

func TestMigration0009ExtractorVersion(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	onlyMigrations(t, 8)
	if _, err := Migrate(ctx, db.DB, fixedClock()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO index_runs(id, status, started_unix) VALUES(1, 'ready', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO files(id, index_run_id, path, language, content_hash) VALUES(1, 1, 'a.go', 'go', 'h')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(WithMigrationsForTesting(EmbeddedMigrations()))
	applied, err := Migrate(ctx, db.DB, fixedClock())
	if err != nil || len(applied) == 0 || applied[0] != 9 {
		t.Fatalf("applied %v, %v; want v9 first", applied, err)
	}
	var v string
	if err := db.QueryRowContext(ctx, `SELECT extractor_version FROM files WHERE path = 'a.go'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Errorf("a file indexed before v9 has version %q, want empty (unknown: re-parse once)", v)
	}
}
```
(The seed rows follow `markdown_headings_schema_test.go`, which inserts the same columns.)

`internal/registry/extractver_test.go`:
```go
package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/extractver"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestFilesCarryTheirExtractorVersion(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	f, err := r.FileByPath(ctx, run, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	if f.ExtractorVersion != extractver.Of("go") {
		t.Errorf("FileByPath version = %q, want %q", f.ExtractorVersion, extractver.Of("go"))
	}
	all, err := r.Files(ctx, run)
	if err != nil || len(all) != 1 || all[0].ExtractorVersion != extractver.Of("go") {
		t.Errorf("Files = %+v (%v)", all, err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/store/ -run Migration0009; go test ./internal/registry/ -run TestFilesCarryTheirExtractorVersion`
Expected: store `FAIL ... want v9 first`; registry build failure `f.ExtractorVersion undefined`.

- [ ] **Step 3: Implement.**

`internal/store/migrations/0009_extractor_version.sql`:
```sql
-- 0009_extractor_version: which extractor read each file.
--
-- A file is reused across builds when the version recorded here equals the
-- running build's version for its language (internal/extractver). Empty is a
-- file indexed before this column existed: unknown, so it is re-parsed once.
ALTER TABLE files ADD COLUMN extractor_version TEXT NOT NULL DEFAULT '';
```

`pkg/model/model.go`, in `type File struct`, after `DetectedBy`:
```go
	// ExtractorVersion is extractver.Of(Language) for the build that read
	// the file; empty when unknown.
	ExtractorVersion string `json:"extractor_version,omitempty"`
```

`internal/registry/writer.go:434`: change the INSERT to
```go
	if err := prep(&st.file, `
		INSERT INTO files (index_run_id, path, language, content_hash, size_bytes,
		                   mod_time_unix, parse_status, parse_error, detected_by, extractor_version)
		VALUES (?,?,?,?,?,?,?,?,?,?)`); err != nil {
```
`writer.go:111`: append `extractver.Of(f.Language)` as the last argument:
```go
	res, err := w.st.file.ExecContext(ctx,
		w.runID, f.Path, f.Language, f.ContentHash, f.SizeBytes, f.ModTimeUnix,
		f.ParseStatus, nullString(f.ParseError), f.DetectedBy, extractver.Of(f.Language))
```
`replace.go:176`: likewise append `extractver.Of(file.Language)` after `file.DetectedBy`. Add the import `"github.com/satyendrakumarsingh/graphlume/internal/extractver"` to both files (`extractver` imports nothing from the repo, so no cycle).

Also set `f.ExtractorVersion = extractver.Of(f.Language)` / `file.ExtractorVersion = ...` just before each exec, so callers holding the struct see what was written.

`internal/registry/read.go` `Files` and `FileByPath`: add `, extractor_version` after `detected_by` in both SELECTs and `, &f.ExtractorVersion` after `&f.DetectedBy` in both Scans. Grep for other `FROM files` readers that scan into `model.File` with the same column list (`grep -n "detected_by" internal/registry/*.go`) and add the column where the struct is filled; readers that select fewer columns need nothing.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/store/ -run Migration0009 -v && go test -race ./internal/registry/ -run TestFilesCarryTheirExtractorVersion -v`
Expected: `--- PASS` for both.

- [ ] **Step 5: Full checks**

Run: `go build ./... && go vet ./... && go test -race ./internal/store/... ./internal/registry/... ./internal/pipeline/...`
Expected: `ok`. If a test compares whole `model.File` values (`reflect.DeepEqual`), set the expected `ExtractorVersion` there.

- [ ] **Step 6: Commit**

```bash
git add internal/store/migrations/0009_extractor_version.sql internal/store/extractor_version_schema_test.go pkg/model/model.go internal/registry/
git commit -m "registry: schema v9 records which extractor version read each file"
```

---

### Task 11: incremental: a new build re-parses only the languages whose extractor changed

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/incremental.go:79-215` (`DiffOptions`, `Diff`, `DiffWith`, `diffAgainst`), `:780-810` (`Refresh`'s `StampProducer`), `internal/pipeline/incremental_test.go:421-488` (`TestADifferentBuildMakesEveryFileDirty`), `internal/registry/resolvequeue.go`.
- Do not touch: `internal/registry/` except the one function below; `internal/cli/`.
- Depends on: Tasks 6, 10.
- Done when: `go test -race ./internal/pipeline/... ./internal/registry/...` passes.

**Files:**
- Modify: `internal/pipeline/incremental.go`, `internal/pipeline/incremental_test.go`, `internal/registry/resolvequeue.go`, `internal/registry/resolvequeue_test.go`

Rule after this task: a file is reused when its hash matches **and** its recorded `ExtractorVersion` equals `extractver.Of(language)`. A different producer no longer makes every file dirty by itself. Because the resolver (not just the extractors) may have changed, a producer change queues every file for re-resolution (reason `selected`), which a capped writer drains in slices; the stamp moves in the same transaction, so the queue is the record that the new resolver has not run yet.

- [ ] **Step 1: Write the failing tests.**

Replace `TestADifferentBuildMakesEveryFileDirty` in `internal/pipeline/incremental_test.go` with:

```go
// TestABuildChangeReparsesOnlyStaleExtractors pins the rule that replaced
// "a different build makes every file dirty": a content hash proves the source
// is unchanged, and the recorded extractor version proves this build reads it
// the same way. A file missing either is re-parsed.
func TestABuildChangeReparsesOnlyStaleExtractors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name             string
		indexedBy, using string
		stale            string // a file whose recorded extractor version is made stale
		wantDirty        []string
	}{
		{"same build reuses unchanged files", "1.4.2", "1.4.2", "", nil},
		{"new build, same extractors, reuses files", "1.4.2", "1.5.0", "", nil},
		{"unstamped run, same extractors, reuses files", "", "1.4.2", "", nil},
		{"a stale extractor re-parses its file only", "1.4.2", "1.5.0", "a.go", []string{"a.go"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, map[string]string{
				"a.go": "package p\n\ntype A struct{}\n",
				"b.go": "package p\n\ntype B struct{}\n",
			})
			if tc.stale != "" {
				if _, err := h.db.ExecContext(ctx, `UPDATE files SET extractor_version = '0.0' WHERE path = ?`, tc.stale); err != nil {
					t.Fatal(err)
				}
			}
			changes, err := diffAgainst(ctx, h.reg, h.runID, h.walker, tc.indexedBy, tc.using, 0)
			if err != nil {
				t.Fatal(err)
			}
			var dirty []string
			for _, c := range changes {
				switch c.Kind {
				case ChangeModified:
					dirty = append(dirty, c.Path)
				case ChangeAdded, ChangeDeleted:
					t.Fatalf("%s reported %s; only the build changed", c.Path, c.Kind)
				}
			}
			if !reflect.DeepEqual(dirty, tc.wantDirty) {
				t.Errorf("dirty = %v, want %v", dirty, tc.wantDirty)
			}
		})
	}
}

// TestABuildChangeQueuesReResolution: what a new resolver would bind
// differently is not visible in any file's hash, so a build change queues
// every file for re-resolution and stamps the build in the same commit.
func TestABuildChangeQueuesReResolution(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	h.resolveAll()
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: "next-build", Batch: 1, ResolveCap: 1, Budget: time.Nanosecond}); err != nil {
		t.Fatal(err)
	}
	run, err := h.reg.Run(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.ProducerVersion != "next-build" {
		t.Errorf("producer = %q, want next-build", run.ProducerVersion)
	}
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: "next-build", Batch: 1, ResolveCap: 1}); err != nil {
		t.Fatal(err)
	}
	if q, _, _ := h.reg.ResolveQueue(ctx, h.runID); len(q) != 0 {
		t.Errorf("queue %v after the pass finished", q)
	}
	full := newHarness(t, map[string]string{
		"a.go": "package p\n\nfunc A() { B() }\n",
		"b.go": "package p\n\nfunc B() {}\n",
	})
	full.resolveAll()
	diffEdges(t, "after a build change", h.edgeSet(), full.edgeSet())
}
```
Add `"reflect"` and `"time"` to the test file's imports if missing.

Append to `internal/registry/resolvequeue_test.go`:
```go
func TestRestampQueuesEveryFile(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	for _, p := range []string{"a.go", "b.go"} {
		if err := r.ReplaceFile(ctx, run, &model.File{Path: p, Language: "go", ContentHash: p}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.RestampAndQueueAll(ctx, run, "2.0.0"); err != nil {
		t.Fatal(err)
	}
	q, owed, err := r.ResolveQueue(ctx, run)
	if err != nil || !reflect.DeepEqual(q, []string{"a.go", "b.go"}) || !owed.GoTypes || !owed.Binders {
		t.Errorf("queue %v owed %+v (%v)", q, owed, err)
	}
	got, _ := r.Run(ctx, run)
	if got.ProducerVersion != "2.0.0" {
		t.Errorf("producer %q", got.ProducerVersion)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run 'ABuildChange'; go test ./internal/registry/ -run TestRestampQueuesEveryFile`
Expected: pipeline `FAIL ... dirty = [a.go b.go], want []`; registry build failure `r.RestampAndQueueAll undefined`.

- [ ] **Step 3: Implement.**

(a) `internal/registry/resolvequeue.go`, add:
```go
// RestampAndQueueAll records that version now produces the run and queues
// every file for re-resolution under it, in one transaction: the stamp says
// which resolver the run answers to, and the queue says it has not finished
// binding under that resolver yet. Run-wide passes are owed too.
func (r *Registry) RestampAndQueueAll(ctx context.Context, runID int64, version string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("registry: restamp: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`UPDATE index_runs SET producer_version = ?, mutation_seq = mutation_seq + 1 WHERE id = ?`, version, runID); err != nil {
		return fmt.Errorf("registry: restamp: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO resolve_queue(index_run_id, path, reason, names, enqueued_unix)
		SELECT ?, path, 'selected', '', ? FROM files WHERE index_run_id = ?`, runID, r.now(), runID); err != nil {
		return fmt.Errorf("registry: restamp: queue: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO resolve_owed(index_run_id, go_types, binders, go_mounts, route_mounts) VALUES (?, 1, 1, 1, 1)
		ON CONFLICT(index_run_id) DO UPDATE SET go_types = 1, binders = 1, go_mounts = 1, route_mounts = 1`, runID); err != nil {
		return fmt.Errorf("registry: restamp: owed: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: restamp: commit: %w", err)
	}
	return nil
}
```

(b) `internal/pipeline/incremental.go` `diffAgainst`: replace `sameProducer := indexedBy != "" && indexedBy == runningAs` and the `if !sameProducer { prior[f.Path] = ""; continue }` branch so that the per-file version decides:

```go
	indexed, err := reg.Files(ctx, runID)
	...
	var trust *fs.Trust
	if verifiedUnix > 0 {
		trust = &fs.Trust{Files: make(map[string]fs.Known, len(indexed)), VerifiedUnix: verifiedUnix}
	}
	stat := make(map[string]registry.FileStat, len(indexed))
	for _, f := range indexed {
		if f.Language != "" && f.ExtractorVersion != extractver.Of(f.Language) {
			// Present, so neither added nor deleted, but never equal: this
			// build's extractor for the language may read it differently.
			prior[f.Path] = ""
			continue
		}
		prior[f.Path] = f.ContentHash
		... (the existing stat/trust lines unchanged)
	}
```
Keep the `indexedBy, runningAs string` parameters (the test passes them) but they no longer decide dirtiness; rename `indexedBy` to `_` only if `go vet` reports it unused (it will not: parameters are exempt). Rewrite the function's doc comment's last three paragraphs to state the new rule: the hash answers "did the source change", the recorded extractor version answers "would this build extract the same rows", and a build change additionally queues every file for re-resolution (see `Refresh`). Files with `Language == ""` are not parsed, so their version does not matter. Import `internal/extractver`.

(c) `Refresh` in `incremental.go`: right after `run` is read (before `DiffWith`), add:

```go
	if opts.RunningAs != "" && run.ProducerVersion != opts.RunningAs {
		// The resolver may bind differently under this build; no hash shows
		// that. Queue every file for re-resolution and stamp now, in one
		// commit, so the queue (drained in slices below and by later passes)
		// is the record of what the new build has not bound yet.
		if err := reg.RestampAndQueueAll(ctx, runID, opts.RunningAs); err != nil {
			return stats, err
		}
	}
```
If `Refresh` does not already read the run, read it with `run, err := reg.Run(ctx, runID)`. The existing `StampProducer` at the end of `Refresh` stays (it is a no-op now when stamped already).

Declare `restamped := false` before that `if` and set `restamped = true` inside it. The drain still takes the queue only when the pass has a cap (`lim.take`), so an uncapped edit-refresher pass (which runs as the run's own producer and never restamps) leaves the queue alone, as `TestUncappedPassLeavesTheQueue` requires. The one exception is a pass that just restamped without a cap (a foreground `graphlume index` with no slicing): it owns the debt it just created, so after the incremental apply add

```go
	if restamped && opts.ResolveCap == 0 {
		// One uncapped step over the whole queue: resolveLimit{cap: 0, take: true}.
		if _, err := drainResolveBacklog(ctx, reg, runID,
			IncrementalOptions{Root: opts.Root, BacklogDir: opts.BacklogDir}, 0, time.Now()); err != nil {
			return stats, err
		}
	}
```
`drainResolveBacklog` (Task 6) builds `resolveLimit{cap: opts.ResolveCap, take: true}`, so `ResolveCap: 0` takes every queued file in one step.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'ABuildChange|Producer|Stamp|Equivalence|Sliced' -v && go test -race ./internal/registry/ -run TestRestampQueuesEveryFile -v`
Expected: all `--- PASS`. `refresh_test.go`'s producer-stamp test (around line 218) still passes.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/registry/... ./internal/cli/ -run 'Index|Upgrade|Producer'`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/incremental.go internal/pipeline/incremental_test.go internal/registry/resolvequeue.go internal/registry/resolvequeue_test.go
git commit -m "incremental: a new build re-parses only files whose extractor changed and re-binds the rest in slices"
```

---

### Task 12: index: a bulk rebuild runs in the foreground, or in the background only when allowed, and never under the 10-minute pass cap

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/index.go:85-140` (`g.bulkRebuild = true`, `tryIncremental`, the `ErrBulkChange` branch), `:refreshIndex` (BulkMin/BulkShare), `internal/cli/autoindex.go:120-200` (`passCtx`, `autoIndexPassTimeout`), `internal/cli/root.go` (`Global`, `cloneForBackground`), `internal/pipeline/incremental_slices.go` (`ErrBulkChange`).
- Do not touch: `internal/pipeline/`.
- Depends on: Task 1.
- Done when: `go test -race ./internal/cli/ -run 'Bulk|AutoIndex'` passes.

**Files:**
- Modify: `internal/cli/index.go`, `internal/cli/autoindex.go`, `internal/cli/root.go`
- Create: `internal/cli/bulk_test.go`

Correction this implements: on pulse, 1,563 changes exceed `max(300, 33428/50) = 668`, so the background auto-index turned the pass into a full rebuild of 33,428 files (about 110 s at ~300 files/s) inside a pass whose context `autoIndexPassTimeout` (10 min) cancels on a slower machine, losing the whole rebuild; and a background pass rebuilding silently is the worst place to spend that time. After this task: a foreground `graphlume index` keeps the bulk rebuild; a background pass (auto-index, watch, refresher) applies the change in slices unless `freshness.background_bulk_rebuild` is on, and when it rebuilds, it does so under a context without the pass timeout.

- [ ] **Step 1: Write the failing test** `internal/cli/bulk_test.go`:

```go
package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestBulkRebuildIsForegroundUnlessAllowed(t *testing.T) {
	cases := []struct {
		name       string
		background bool
		allow      bool
		want       bool
	}{
		{"foreground index rebuilds", false, false, true},
		{"background pass applies in slices", true, false, false},
		{"background pass rebuilds when allowed", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := &Global{background: tc.background}
			cfg := config.Config{Freshness: config.FreshnessUserConfig{BackgroundBulkRebuild: tc.allow}}
			if got := g.mayBulkRebuild(cfg); got != tc.want {
				t.Errorf("mayBulkRebuild = %v, want %v", got, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestBulkRebuildIsForegroundUnlessAllowed`
Expected: build failure `unknown field background` / `g.mayBulkRebuild undefined`.

- [ ] **Step 3: Implement.**

(a) `internal/cli/root.go`, in `type Global struct` next to `bulkRebuild`, add:
```go
	// background is set on the Global a background pass (auto-index, watch,
	// the edit refresher's drain) runs with. It decides whether a large
	// change may become a full rebuild; see mayBulkRebuild.
	background bool
	// bulkCtx, when set, is the context a full rebuild runs under instead of
	// the pass's own, so a pass timeout cannot cancel a rebuild part way.
	bulkCtx context.Context
```
In `cloneForBackground`, set `c.background = true` on the clone. (Grep `func (g \*Global) cloneForBackground`; add the line before its `return`.)

Add to `internal/cli/index.go`:
```go
// mayBulkRebuild is whether a change too large to apply in slices may become
// a full rebuild. A foreground index may; a background pass may only when the
// user turned on freshness.background_bulk_rebuild, since a rebuild of a
// large repository is minutes of CPU nobody asked for.
func (g *Global) mayBulkRebuild(cfg config.Config) bool {
	return !g.background || cfg.Freshness.BackgroundBulkRebuild
}
```

(b) In `newIndexCmd`'s RunE, replace `g.bulkRebuild = true` (`index.go:99`) with `g.bulkRebuild = g.mayBulkRebuild(g.Config())` (`Global.Config()` is `root.go:136`). When `bulkRebuild` is false, `refreshIndex` leaves `BulkMin/BulkShare` zero and `Refresh` never returns `ErrBulkChange`, so the change is applied in slices.

In the `ErrBulkChange` branch, run the rebuild under the bulk context:
```go
		rctx := ctx
		if g.bulkCtx != nil {
			rctx = g.bulkCtx
		}
```
and pass `rctx` to `runIndex` and `resolveAfterRebuild` in that branch only.

(c) `internal/cli/autoindex.go:130`: after `passCtx = withIndexLockHeld(passCtx)`, add
```go
				// A rebuild, if one is allowed, is not cut off by the pass cap:
				// cancelling it part way would lose all of it.
				autoG.bulkCtx = withIndexLockHeld(baseCtx)
				autoG.background = true
```
Leave the timeout on everything else.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'TestBulkRebuildIsForegroundUnlessAllowed|AutoIndex|Bulk' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go build ./... && go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/index.go internal/cli/autoindex.go internal/cli/root.go internal/cli/bulk_test.go
git commit -m "index: a background pass applies a large change in slices instead of rebuilding, unless freshness.background_bulk_rebuild is on"
```

---
## Phase B: process model (E1) and the edit refresher

### Task 13: lockfile: the advisory lock moves to a leaf package that `config` can import

**Agent brief**
- Model: sonnet
- Read first: `internal/acquire/fs/flock.go`, `flock_unix.go`, `flock_windows.go`, `flock_test.go`; `internal/acquire/fs/walk.go:39` (fs imports `internal/config`, so config cannot import fs).
- Do not touch: any caller of `fs.TryLock` (they keep compiling through the aliases).
- Done when: `go build ./... && GOOS=windows go build ./... && go test -race ./internal/lockfile/... ./internal/acquire/fs/...` passes.

**Files:**
- Create: `internal/lockfile/lockfile.go`, `internal/lockfile/lock_unix.go`, `internal/lockfile/lock_windows.go`, `internal/lockfile/lockfile_test.go`
- Modify: `internal/acquire/fs/flock.go`; delete `internal/acquire/fs/flock_unix.go`, `internal/acquire/fs/flock_windows.go`

- [ ] **Step 1: Write the failing test** `internal/lockfile/lockfile_test.go`:

```go
package lockfile

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestTryLockExcludesAndReleases(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	a, err := TryLock(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLock(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("second TryLock: %v, want ErrLocked", err)
	}
	if err := a.Unlock(); err != nil {
		t.Fatal(err)
	}
	b, err := TryLock(p)
	if err != nil {
		t.Fatalf("after Unlock: %v", err)
	}
	_ = b.Unlock()
}

func TestLockWithinWaitsThenGivesUp(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	a, err := TryLock(p)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := Within(context.Background(), p, 100*time.Millisecond); !errors.Is(err, ErrLocked) {
		t.Fatalf("Within: %v, want ErrLocked", err)
	}
	if d := time.Since(start); d < 90*time.Millisecond {
		t.Errorf("gave up after %v, want about 100ms", d)
	}
	go func() { time.Sleep(50 * time.Millisecond); _ = a.Unlock() }()
	b, err := Within(context.Background(), p, 2*time.Second)
	if err != nil {
		t.Fatalf("Within after release: %v", err)
	}
	_ = b.Unlock()
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/lockfile/`
Expected: `no Go files` / build failure.

- [ ] **Step 3: Implement.**

`internal/lockfile/lockfile.go`:
```go
// Package lockfile is the cross-process advisory file lock (flock on Unix,
// LockFileEx on Windows). It imports nothing from this repository, so any
// package can take a lock; internal/acquire/fs re-exports it under its old
// names.
//
// The lock is tied to the open file, so the OS releases it when the holder
// exits however it exits: a crashed holder never leaves it stuck.
package lockfile

import (
	"context"
	"errors"
	"time"
)

// ErrLocked is returned when another process holds the lock.
var ErrLocked = errors.New("file is locked by another process")

// pollEvery is how often Within retries.
const pollEvery = 25 * time.Millisecond

// Within takes the lock at path, retrying until d has passed. It returns
// ErrLocked when d passes first, and ctx's error when ctx ends first.
func Within(ctx context.Context, path string, d time.Duration) (*Lock, error) {
	deadline := time.Now().Add(d)
	for {
		l, err := TryLock(path)
		if err == nil || !errors.Is(err, ErrLocked) {
			return l, err
		}
		if !time.Now().Before(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}
```

`internal/lockfile/lock_unix.go`: the contents of `internal/acquire/fs/flock_unix.go` with `package lockfile`, the type renamed `FileLock` → `Lock` (struct literal and receiver), doc comment unchanged. `internal/lockfile/lock_windows.go`: likewise from `flock_windows.go`. Use `git mv internal/acquire/fs/flock_unix.go internal/lockfile/lock_unix.go` (and the Windows file) so history follows, then edit.

Replace `internal/acquire/fs/flock.go` with:
```go
package fs

import "github.com/satyendrakumarsingh/graphlume/internal/lockfile"

// ErrLocked is returned by TryLock when the file lock is held by another process.
var ErrLocked = lockfile.ErrLocked

// FileLock is an exclusive cross-process advisory lock; see internal/lockfile.
type FileLock = lockfile.Lock

// TryLock takes the lock at path without waiting; see lockfile.TryLock.
func TryLock(path string) (*FileLock, error) { return lockfile.TryLock(path) }
```
Leave `flock_test.go` in place: it must still pass through the aliases.

In `internal/cli/editrefresh.go`, make `lockWithin` a thin wrapper (Task 14 extends it):
```go
func lockWithin(ctx stdctx.Context, path string, d time.Duration) (*fs.FileLock, error) {
	return lockfile.Within(ctx, path, d)
}
```
importing `internal/lockfile`.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/lockfile/ -v && go test -race ./internal/acquire/fs/ -run Lock`
Expected: `--- PASS` (2 lockfile tests; fs lock tests unchanged).

- [ ] **Step 5: Full checks**

Run: `go build ./... && GOOS=windows GOARCH=amd64 go build ./... && go vet ./... && go test -race ./internal/lockfile/... ./internal/acquire/fs/... ./internal/cli/ -run Lock`
Expected: `ok`; the Windows cross-build succeeds.

- [ ] **Step 6: Commit**

```bash
git add -A internal/lockfile internal/acquire/fs internal/cli/editrefresh.go
git commit -m "lockfile: the cross-process lock is a leaf package any package can take"
```

---

### Task 14: cli: every holder of reindex.lock names itself, not only `graphlume index`

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/indexlock.go:45-125` (`lockIndex` writes `.pid`, `lockHolder` reads it), `internal/cli/editrefresh.go:141` and `:240-330` (`refreshInBackground`, `drain` take `lock *fs.FileLock`), `internal/cli/autoindex.go:176`, `internal/cli/watch.go:299-330`.
- Do not touch: `internal/lockfile/`.
- Depends on: Task 13.
- Done when: `go test -race ./internal/cli/ -run 'Lock|EditRefresh|Watch|AutoIndex'` passes.

**Files:**
- Modify: `internal/cli/editrefresh.go` (`lockWithin`), `internal/cli/indexlock.go`, and the signatures of `refreshInBackground`/`drain` (`editrefresh.go`), `bulkReindex`/`lockedRefresh` (`watch.go`) if they hold the lock type.
- Create: `internal/cli/indexlock_holder_test.go`

Correction this implements: only `lockIndex` writes `reindex.lock.pid` (`indexlock.go:72-76`). The edit refresher, auto-index and watch take the same lock through `lockWithin` and write nothing, so a waiting `graphlume index` prints "holder unknown" exactly when the holder is a background process, the case a person most needs named.

- [ ] **Step 1: Write the failing test** `internal/cli/indexlock_holder_test.go`:

```go
package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryLockHolderNamesItself(t *testing.T) {
	p := filepath.Join(t.TempDir(), "reindex.lock")
	l, err := lockWithin(context.Background(), p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := lockHolder(p); !strings.HasPrefix(got, "pid ") || !strings.Contains(got, ", ") {
		t.Errorf("holder = %q, want pid and command", got)
	}
	if err := l.Unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".pid"); !os.IsNotExist(err) {
		t.Errorf("sidecar left after Unlock: %v", err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestEveryLockHolderNamesItself`
Expected: `FAIL ... holder = "holder unknown"`.

- [ ] **Step 3: Implement.** In `internal/cli/indexlock.go` add:

```go
// heldLock is reindex.lock held by this process, with the sidecar that names
// the holder. Unlock removes the sidecar first, then releases the lock, so a
// sidecar never names a process that no longer holds the lock for longer than
// the gap between the two.
type heldLock struct {
	*fs.FileLock
	pidPath string
}

func (h *heldLock) Unlock() error {
	if h == nil {
		return nil
	}
	_ = os.Remove(h.pidPath)
	return h.FileLock.Unlock()
}

// nameHolder writes the sidecar a waiting command reads: pid, command, start.
func nameHolder(lockPath string) string {
	pidPath := lockPath + ".pid"
	_ = os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"+lockCommand()+"\n"+
		strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o600)
	return pidPath
}
```

Change `lockWithin` (in `editrefresh.go`) to:
```go
// lockWithin takes the index's write lock, waiting up to d for whoever holds
// it, and names this process in the sidecar. It returns fs.ErrLocked when d
// passes first.
func lockWithin(ctx stdctx.Context, path string, d time.Duration) (*heldLock, error) {
	l, err := lockfile.Within(ctx, path, d)
	if err != nil {
		return nil, err
	}
	return &heldLock{FileLock: l, pidPath: nameHolder(path)}, nil
}
```

In `lockIndex`, delete the sidecar block (`pidPath := lockPath + ".pid"` through the `os.WriteFile`) and make the returned func `func() { _ = lock.Unlock() }` (the `heldLock` removes the sidecar).

Then change every parameter and field typed `*fs.FileLock` that receives a `lockWithin` result to `*heldLock`: `refreshInBackground(..., lock *heldLock)`, `drain(..., lock *heldLock, ...)` in `editrefresh.go`, and in `watch.go` whatever `bulkReindex`/`lockedRefresh` hold. Run `go build ./internal/cli/` and fix each reported mismatch the same way. Test files that call `lockWithin` and pass the result on compile unchanged if they only call `Unlock`.

`lockfile` is not used by name in `indexlock.go`; `fs` stays imported for `fs.ErrLocked`.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'TestEveryLockHolderNamesItself|Lock' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/
git commit -m "index: a command waiting on the index names the background holder too, not only another index"
```

---

### Task 15: config: concurrent writes to the user config.yml no longer lose each other

**Agent brief**
- Model: sonnet
- Read first: `internal/config/declined.go:20-160` (`readUserDoc`, `writeUserDoc` and the functions that call them at :25, :46, :73, :213, :236), `internal/config/semantic.go:130-195`, `internal/config/config.go:837-860` (`UserConfigPath`).
- Do not touch: anything outside `internal/config/`.
- Depends on: Task 13.
- Done when: `go test -race ./internal/config/...` passes.

**Files:**
- Create: `internal/config/userlock.go`, `internal/config/userlock_test.go`
- Modify: `internal/config/declined.go`, `internal/config/semantic.go`

Why: eight functions read config.yml, change one key and write it back (temp file + rename). Two processes doing it at once (a `serve` recording a declined prompt while `init` records consent) each write their own copy, and the second rename drops the first change.

- [ ] **Step 1: Write the failing test** `internal/config/userlock_test.go`:

```go
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestConcurrentUserConfigWritesAllLand: 20 goroutines each record a
// different declined key; every key is in the file afterwards. Goroutines
// stand in for processes: the lock is a file lock, which also excludes
// within one process because each TryLock opens its own descriptor.
func TestConcurrentUserConfigWritesAllLand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := RememberDeclined(fmt.Sprintf("key%02d", i)); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	b, err := os.ReadFile(filepath.Join(home, "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if k := fmt.Sprintf("key%02d", i); !strings.Contains(string(b), k) {
			t.Errorf("%s lost; file:\n%s", k, b)
		}
	}
}
```
Check `RememberDeclined`'s real signature in `declined.go:20` first; if it takes more than a key, pass the extra arguments the existing tests in `declined_test.go` pass.

Note on flock semantics: on Linux and macOS, `flock` locks belong to the open file description, so two `TryLock` calls in one process on separately opened descriptors do exclude each other; on Windows `LockFileEx` locks belong to the handle and behave the same. The test relies on that.

- [ ] **Step 2: Run, expect FAIL**

Run: `go test -race ./internal/config/ -run TestConcurrentUserConfigWritesAllLand -count=3`
Expected: `FAIL ... keyNN lost` in at least one run (the race is wide: each write re-encodes the whole file). If it passes three times, raise the goroutine count to 50 and rerun; record the count that fails.

- [ ] **Step 3: Implement** `internal/config/userlock.go`:

```go
package config

import (
	"context"
	"fmt"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// userConfigLockWait bounds how long a write to config.yml waits for another
// process's write. Writes take milliseconds; this is for a stuck disk.
const userConfigLockWait = 5 * time.Second

// lockUserConfig serialises read-modify-write of the user config across
// processes. Every function that calls readUserDoc and then writeUserDoc
// holds it from before the read to after the write.
func lockUserConfig(path string) (func(), error) {
	l, err := lockfile.Within(context.Background(), path+".lock", userConfigLockWait)
	if err != nil {
		return nil, fmt.Errorf("lock user config %s: %w", path, err)
	}
	return func() { _ = l.Unlock() }, nil
}
```
The lock file's directory must exist: `lockfile.TryLock` opens with `O_CREATE` but not the directory. In `lockUserConfig`, before `Within`, add `if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { return nil, fmt.Errorf("create %s: %w", filepath.Dir(path), err) }` (imports `os`, `path/filepath`).

In each of the eight functions that call `readUserDoc(path)` (`declined.go` at the calls on lines 25, 46, 73, 213, 236; `semantic.go` at 137, 163, 179), insert immediately before the `readUserDoc` call:
```go
	unlock, err := lockUserConfig(path)
	if err != nil {
		return err
	}
	defer unlock()
```
adjusting the `return` to the function's result list (for example `return 0, err` where the function returns `(int, error)`), and use `=` instead of `:=` on the following `doc, err := readUserDoc(path)` line if `err` is now already declared in that scope.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/config/ -run TestConcurrentUserConfigWritesAllLand -count=5 -v`
Expected: `--- PASS` five times.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/config/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/config/
git commit -m "config: two processes writing your config.yml at once no longer drop one of the changes"
```

---

### Task 16: auto-index appears in `graphlume ps`

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/ps.go:16-24` (`registerProcess`), `internal/procreg/procreg.go` (`Entry`, `Register`, `List` filtering through `enrich.OwnedCommand`), `internal/cli/autoindex.go:63-100`.
- Do not touch: `internal/procreg/`.
- Done when: `go test -race ./internal/cli/ -run 'AutoIndexIsListed|Ps'` passes.

**Files:**
- Modify: `internal/cli/autoindex.go`
- Create: `internal/cli/autoindex_ps_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/autoindex_ps_test.go`:

```go
package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// TestAutoIndexIsListed: a background auto-index pass registers itself, so
// `graphlume ps` shows the process that is holding the index.
func TestAutoIndexIsListed(t *testing.T) {
	isolate(t)
	var seen []procreg.Entry
	autoIndexRegistered = func(e procreg.Entry) { seen = append(seen, e) }
	t.Cleanup(func() { autoIndexRegistered = nil })
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package p\n"})
	run(t, root, "init")
	run(t, root, "auto-index")
	if len(seen) != 1 || seen[0].Command != "auto-index" {
		t.Errorf("registered %+v, want one auto-index entry", seen)
	}
}
```
(`isolate`, `writeFiles` and `run` are the helpers `editrefresh_test.go` uses; check their exact signatures there.)

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestAutoIndexIsListed`
Expected: build failure `undefined: autoIndexRegistered`.

- [ ] **Step 3: Implement.** In `internal/cli/autoindex.go`, add at package level:
```go
// autoIndexRegistered, when set by a test, sees the entry auto-index records.
var autoIndexRegistered func(procreg.Entry)
```
In the RunE, after `rotateLogIfNeeded(logPath)`, add:
```go
			// Listed in `graphlume ps` while it runs: it holds reindex.lock
			// for minutes on a large change, and a person looking for what
			// holds the index must be able to see it.
			if autoIndexRegistered != nil {
				autoIndexRegistered(procreg.Entry{Command: "auto-index", Project: root})
			}
			defer registerProcess(g, "auto-index", "", "")()
```
`procreg.List` keeps an entry only when the pid's argv contains the command word (`enrich.OwnedCommand`); the hidden subcommand runs as `graphlume auto-index`, so it matches.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'TestAutoIndexIsListed|Ps' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/ -run 'AutoIndex|Ps|Hook'`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/autoindex.go internal/cli/autoindex_ps_test.go
git commit -m "ps: a background auto-index pass is listed while it runs"
```

---

### Task 17: serve: the edit check retries after a failure instead of stopping for good, and leaves the pending signal for its owner

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/editrefresh.go:43-240` (fields, consts, `Refresh`), `internal/cli/editrefresh_test.go` (`editSession`, `ask`), `internal/cli/editrefresh_bg_test.go` (constructing a refresher directly), `internal/cli/autoindex.go:170-200` (who writes and consumes `reindex.pending`).
- Do not touch: `internal/mcp/`.
- Depends on: Task 14.
- Done when: `go test -race ./internal/cli/ -run 'EditRefresh|Refresher|TheNextAnswer|Busy|Backoff|Pending|Stamp'` passes.

**Files:**
- Modify: `internal/cli/editrefresh.go`
- Create: `internal/cli/refreshstamp.go`, `internal/cli/editrefresh_backoff_test.go`

Two defects, both at `editrefresh.go`:
1. `:162` sets `r.disabled = err` when opening the writable handle fails, and `:126` returns that error on every later call: one transient failure (the index briefly replaced by a rebuild's rename, a full disk) turns edit checking off until `serve` restarts.
2. `:153` removes `reindex.pending` as soon as the lock is taken, before the check has run. If the check then fails (open fails, diff fails, the context ends) the trigger a git hook folded into that file is gone and nothing re-runs it.

Also added: `.graphlume/refresh.stamp`, written after every successful check or pass, which Task 22's followers wait on.

- [ ] **Step 1: Write the failing tests** `internal/cli/editrefresh_backoff_test.go`:

```go
package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestRefresher(t *testing.T) (*editRefresher, string) {
	t.Helper()
	root := t.TempDir()
	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "version"})
	g.setup(cmd)
	dbPath := filepath.Join(root, ".graphlume", "index.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o750); err != nil {
		t.Fatal(err)
	}
	return newEditRefresher(g, dbPath), root
}

// TestOpenFailureBacksOffAndRetries: a failed open is retried after a delay
// that doubles, up to a ceiling, and a success clears it.
func TestOpenFailureBacksOffAndRetries(t *testing.T) {
	r, _ := newTestRefresher(t)
	now := time.Unix(1_000_000, 0)
	r.now = func() time.Time { return now }
	fails := 2
	r.openHook = func() error {
		if fails > 0 {
			fails--
			return errors.New("index replaced")
		}
		return errStopAfterOpen
	}
	ctx := context.Background()
	if out := r.Refresh(ctx); out.Err == nil {
		t.Fatal("first open failure not reported")
	}
	// Within the backoff: no new attempt.
	now = now.Add(time.Second)
	r.dirty.Store(true)
	if out := r.Refresh(ctx); out.Err == nil || fails != 1 {
		t.Fatalf("retried inside the backoff (fails left %d, err %v)", fails, out.Err)
	}
	now = now.Add(openRetryFloor)
	r.dirty.Store(true)
	_ = r.Refresh(ctx)
	if fails != 0 {
		t.Fatalf("not retried after the backoff (fails left %d)", fails)
	}
	if r.openRetryAt.Sub(now) != 2*openRetryFloor {
		t.Errorf("second backoff %v, want %v", r.openRetryAt.Sub(now), 2*openRetryFloor)
	}
	now = now.Add(2 * openRetryFloor)
	r.dirty.Store(true)
	_ = r.Refresh(ctx)
	if r.openFailures != 0 {
		t.Errorf("failures %d after a good open, want 0", r.openFailures)
	}
}

// TestPendingSurvivesAFailedCheck: the trigger in reindex.pending is removed
// only after a check that succeeded, and only if no newer trigger arrived.
func TestPendingSurvivesAFailedCheck(t *testing.T) {
	r, root := newTestRefresher(t)
	pending := filepath.Join(root, ".graphlume", "reindex.pending")
	if err := os.WriteFile(pending, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.openHook = func() error { return errors.New("cannot open") }
	_ = r.Refresh(context.Background())
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("reindex.pending removed by a check that failed: %v", err)
	}
}
```

Add a test to `internal/cli/editrefresh_test.go` (it builds a real index):
```go
func TestACheckWritesTheRefreshStamp(t *testing.T) {
	ctx, root, ask := editSession(t, true)
	_ = ctx
	ask("graphlume", map[string]any{"action": "search", "query": "x"})
	if _, err := readRefreshStamp(filepath.Join(root, ".graphlume")); err != nil {
		t.Fatalf("no refresh stamp after a check: %v", err)
	}
}
```
Read `editSession`'s real return values in `editrefresh_test.go` and adapt the first line to them; the call that triggers a check is whatever the existing tests use (`ask(...)`).

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run 'OpenFailureBacksOff|PendingSurvives|RefreshStamp'`
Expected: build failure `r.now undefined`, `undefined: errStopAfterOpen`, `undefined: readRefreshStamp`.

- [ ] **Step 3: Implement.**

`internal/cli/refreshstamp.go`:
```go
package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// refreshStampName is the file a writer touches after it brought the index
// up to date with the working tree: the edit check, the auto-index pass and
// the writer-lease leader write it. A reader that left a hint waits for a
// stamp newer than its hint (Task 22).
const refreshStampName = "refresh.stamp"

// writeRefreshStamp records that the index matched the tree as of at.
func writeRefreshStamp(metaDir string, at time.Time) error {
	tmp := filepath.Join(metaDir, refreshStampName+".tmp")
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(at.UnixNano(), 10)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(metaDir, refreshStampName))
}

// readRefreshStamp is the time the last writer recorded.
func readRefreshStamp(metaDir string) (time.Time, error) {
	b, err := os.ReadFile(filepath.Join(metaDir, refreshStampName))
	if err != nil {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return time.Time{}, errors.New("refresh stamp unreadable")
	}
	return time.Unix(0, n), nil
}
```

`internal/cli/editrefresh.go`:
1. Fields, after `disabled error`:
```go
	// openFailures counts consecutive failures to open the writable handle;
	// openRetryAt is when the next attempt may run. A failure is retried
	// with a delay that doubles from openRetryFloor up to openRetryCeiling.
	openFailures int
	openRetryAt  time.Time
	openErr      error
	// now and openHook are test seams. openHook, when set, runs in place of
	// opening the handle; errStopAfterOpen from it ends the check cleanly.
	now      func() time.Time
	openHook func() error
```
2. Consts:
```go
	openRetryFloor   = 2 * time.Second
	openRetryCeiling = 5 * time.Minute
```
and package level `var errStopAfterOpen = errors.New("stop after open (test)")`.
3. In `newEditRefresher`, set `now: time.Now`.
4. In `Refresh`, replace `if err := r.open(ctx); err != nil { r.disabled = err; ...; return devmcp.RefreshOutcome{Err: err} }` with:
```go
	if r.openFailures > 0 && r.now().Before(r.openRetryAt) {
		return devmcp.RefreshOutcome{LastCheck: r.last, Err: r.openErr}
	}
	openErr := r.open(ctx)
	if r.openHook != nil {
		openErr = r.openHook()
	}
	if errors.Is(openErr, errStopAfterOpen) {
		r.openFailures, r.openErr = 0, nil
		return devmcp.RefreshOutcome{LastCheck: r.last}
	}
	if openErr != nil {
		r.openFailures++
		delay := openRetryFloor << min(r.openFailures-1, 20)
		if delay > openRetryCeiling || delay <= 0 {
			delay = openRetryCeiling
		}
		r.openRetryAt, r.openErr = r.now().Add(delay), openErr
		r.g.Log().Warn("not checking edits before answering; will retry", "error", openErr, "retry_in", delay)
		return devmcp.RefreshOutcome{LastCheck: r.last, Err: openErr}
	}
	r.openFailures, r.openErr = 0, nil
```
   The open-failure backoff check must come **before** `lockWithin` so a call inside the backoff does not wait for the lock: move the first `if r.openFailures > 0 ...` block to just after the `r.disabled` check. `r.disabled` stays for the schema case it was meant for: set it only when `open` returns an error wrapping the store's schema-behind error (grep `ErrSchemaBehind\|schema is behind` in `internal/store`; if there is no typed error, keep `disabled` unset everywhere and rely on the backoff).
   `r.open` returns early when `r.reg != nil`; with `openHook` set in tests, `r.reg` stays nil, which is fine because the hook decides the outcome.
5. Replace `_ = os.Remove(pendingPath)` (`:153`) with recording the trigger seen:
```go
	var pendingSeen time.Time
	if fi, err := os.Stat(pendingPath); err == nil {
		pendingSeen = fi.ModTime()
	}
```
and, on each successful return after a completed check (the `len(paths) == 0 && !touched` return, the synchronous `pipeline.Refresh` success return, and in `drain` after `MarkUpdated` succeeds), call:
```go
	r.settled(pendingPath, pendingSeen, began)
```
with
```go
// settled records a successful check: the stamp for followers, and the
// pending trigger removed if no newer one arrived while the check ran.
func (r *editRefresher) settled(pendingPath string, seen, began time.Time) {
	if !seen.IsZero() {
		if fi, err := os.Stat(pendingPath); err == nil && !fi.ModTime().After(seen) {
			_ = os.Remove(pendingPath)
		}
	}
	_ = writeRefreshStamp(filepath.Dir(r.lockPath), began)
}
```
   `drain` does not have `pendingPath`/`pendingSeen`: add `pendingSeen time.Time` as a parameter to `refreshInBackground` and `drain`, and compute `pendingPath` inside `drain` from `r.lockPath`.
6. `internal/cli/autoindex.go`: after a pass that completed (`default:` branch of the switch after `took`), call `_ = writeRefreshStamp(metaDir, start)`.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'OpenFailureBacksOff|PendingSurvives|RefreshStamp|TheNextAnswer|Busy|Unchanged|WithoutCheckEdits' -v`
Expected: all `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/
git commit -m "serve: a failed edit check is retried with backoff instead of turning checking off until restart"
```

---

### Task 18: serve: embeddings after an edit check are queued, not run inside the tool call

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/editrefresh.go:205-220` (the synchronous `embed` call after `pipeline.Refresh`), `:350-365` (`drain`'s embed), `internal/cli/semantic_runtime.go` (`semanticRuntime`, `embed`).
- Do not touch: `internal/semantic/`.
- Depends on: Task 17.
- Done when: `go test -race ./internal/cli/ -run 'Embed|EditRefresh|TheNextAnswer'` passes.

**Files:**
- Modify: `internal/cli/editrefresh.go`
- Create: `internal/cli/editrefresh_embed_test.go`

Why: `editrefresh.go:217` runs `embed` inside `Refresh`, which runs inside a tool call while `r.mu` is held. With semantic search on, a call after an edit waits for the embedding of every changed definition. The answer does not need the vectors (semantic results are a ranking signal), so the work is handed to one coalescing goroutine that takes `reindex.lock` with `lockWithin(..., 0)` and gives up if it is busy (the next check queues it again).

- [ ] **Step 1: Write the failing test** `internal/cli/editrefresh_embed_test.go`:

```go
package cli

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// TestEmbedIsQueuedNotWaitedFor: requests coalesce into one pending run, and
// requestEmbed returns before the embedding work starts.
func TestEmbedIsQueuedNotWaitedFor(t *testing.T) {
	r, _ := newTestRefresher(t)
	var runs atomic.Int32
	release := make(chan struct{})
	r.embedHook = func(context.Context, int64) { runs.Add(1); <-release }
	start := time.Now()
	for i := 0; i < 5; i++ {
		r.requestEmbed(7)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("requestEmbed blocked for %v", d)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for runs.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.Close()
	if got := runs.Load(); got < 1 || got > 2 {
		t.Errorf("embedding ran %d times for 5 requests, want 1 or 2", got)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestEmbedIsQueuedNotWaitedFor`
Expected: build failure `r.embedHook undefined`, `r.requestEmbed undefined`.

- [ ] **Step 3: Implement** in `internal/cli/editrefresh.go`:

Fields:
```go
	// Embedding is queued after a check, never run inside a call. embedWant
	// holds the run to embed (0 none); embedKick wakes the worker; embedStop
	// ends it on Close. embedHook is a test seam.
	embedOnce sync.Once
	embedWant atomic.Int64
	embedKick chan struct{}
	embedStop chan struct{}
	embedDone chan struct{}
	embedHook func(ctx stdctx.Context, runID int64)
```

Methods:
```go
// requestEmbed asks for the run's new definitions to be embedded soon. It
// never blocks: requests made while one is pending fold into it.
func (r *editRefresher) requestEmbed(runID int64) {
	r.embedOnce.Do(r.startEmbedder)
	r.embedWant.Store(runID)
	select {
	case r.embedKick <- struct{}{}:
	default:
	}
}

func (r *editRefresher) startEmbedder() {
	r.embedKick = make(chan struct{}, 1)
	r.embedStop = make(chan struct{})
	r.embedDone = make(chan struct{})
	go func() {
		defer close(r.embedDone)
		ctx, cancel := stdctx.WithCancel(stdctx.Background())
		defer cancel()
		go func() { <-r.embedStop; cancel() }()
		for {
			select {
			case <-r.embedStop:
				return
			case <-r.embedKick:
			}
			runID := r.embedWant.Swap(0)
			if runID == 0 {
				continue
			}
			if r.embedHook != nil {
				r.embedHook(ctx, runID)
				continue
			}
			lock, err := lockWithin(ctx, r.lockPath, 0)
			if err != nil {
				// Busy: whoever holds the lock is writing, and the next
				// check after it asks again.
				continue
			}
			if r.reg != nil {
				r.g.semanticRuntime().embed(ctx, r.reg, runID)
			}
			_ = lock.Unlock()
		}
	}()
}
```
`r.reg` is read without `r.mu`: the worker only reads the pointer, which is set once by `open` before any `requestEmbed` and cleared in `Close` after the worker is stopped (below), so the race detector sees a happens-before through the channel. If `go test -race` reports a race on `r.reg`, capture the registry in `requestEmbed` (store it in an `atomic.Pointer[registry.Registry]` field) instead.

In `Refresh`, replace `r.g.semanticRuntime().embed(ctx, r.reg, run.ID)` with `r.requestEmbed(run.ID)`. In `drain`, replace its `r.g.semanticRuntime().embed(ctx, r.reg, run.ID)` with the same (`drain` holds the lock until it returns, so the worker's `lockWithin(…, 0)` fails while drain runs; the drain finishing does not re-kick it, so after `lock.Unlock()` in drain's deferred release add a kick: change drain's `defer func() { _ = lock.Unlock() }()` to `defer func() { _ = lock.Unlock(); r.requestEmbed(run.ID) }()` and delete the in-body call).

In `Close`, before the `r.db.Close()` block, stop the worker:
```go
	if r.embedStop != nil {
		close(r.embedStop)
		<-r.embedDone
		r.embedStop = nil
	}
```

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'TestEmbedIsQueuedNotWaitedFor|TheNextAnswer|Semantic' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/editrefresh.go internal/cli/editrefresh_embed_test.go
git commit -m "serve: an answer after an edit no longer waits for semantic embeddings; they are queued behind it"
```

---
## Phase C: freshness off the request path, one writer, fair scheduling

Priorities used from here on (defined in Task 19, `internal/cli/priority.go`):

| Priority | Constant | Who |
|---|---|---|
| P0 | `prioAgent` | the edit check a tool call is waiting on |
| P1 | `prioImport` | enrichment import, an interactive `graphlume index` |
| P2 | `prioBackground` | auto-index, watch, the lease leader's drain |
| P3 | `prioIdle` | embeddings, anything nobody is waiting for |

Effective priority = priority − ⌊waited / aging⌋ (aging 30 s in production), so anything waiting long enough overtakes newer, higher-priority work.

### Task 19: sched: an in-process priority queue with aging and coalescing

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/editrefresh.go:43-110` (the refresher's single-mutex design this replaces in Task 20).
- Do not touch: anything outside the new files.
- Done when: `go test -race ./internal/sched/... && go test ./internal/cli/ -run Priority` passes.

**Files:**
- Create: `internal/sched/sched.go`, `internal/sched/sched_test.go`, `internal/cli/priority.go`

- [ ] **Step 1: Write the failing test** `internal/sched/sched_test.go`:

```go
package sched

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestRunsByPriorityThenAge(t *testing.T) {
	q := New(time.Hour)
	var mu sync.Mutex
	var order []string
	gate := make(chan struct{})
	// The first job holds the worker so the next three queue up behind it.
	q.Submit("hold", 0, func(context.Context) { <-gate })
	time.Sleep(10 * time.Millisecond)
	for _, j := range []struct {
		key  string
		prio int
	}{{"idle", 3}, {"bg", 2}, {"agent", 0}} {
		key := j.key
		q.Submit(key, j.prio, func(context.Context) { mu.Lock(); order = append(order, key); mu.Unlock() })
	}
	close(gate)
	q.Close()
	if want := []string{"agent", "bg", "idle"}; len(order) != 3 || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Errorf("order = %v, want %v", order, want)
	}
}

func TestAgingLetsOldWorkOvertake(t *testing.T) {
	q := New(20 * time.Millisecond)
	var order []string
	var mu sync.Mutex
	gate := make(chan struct{})
	q.Submit("hold", 0, func(context.Context) { <-gate })
	q.Submit("old-idle", 3, func(context.Context) { mu.Lock(); order = append(order, "old-idle"); mu.Unlock() })
	time.Sleep(100 * time.Millisecond) // waited 5 aging periods: effective 3-5 = -2
	q.Submit("new-agent", 0, func(context.Context) { mu.Lock(); order = append(order, "new-agent"); mu.Unlock() })
	close(gate)
	q.Close()
	if len(order) != 2 || order[0] != "old-idle" {
		t.Errorf("order = %v, want old-idle first", order)
	}
}

func TestSameKeyCoalescesWhileQueued(t *testing.T) {
	q := New(time.Hour)
	gate := make(chan struct{})
	q.Submit("hold", 0, func(context.Context) { <-gate })
	runs := 0
	var dones []<-chan struct{}
	for i := 0; i < 5; i++ {
		dones = append(dones, q.Submit("check", 1, func(context.Context) { runs++ }))
	}
	close(gate)
	for _, d := range dones {
		<-d
	}
	q.Close()
	if runs != 1 {
		t.Errorf("five submissions of one queued key ran %d times, want 1", runs)
	}
}

func TestCloseCancelsTheRunningJob(t *testing.T) {
	q := New(time.Hour)
	started := make(chan struct{})
	q.Submit("long", 0, func(ctx context.Context) { close(started); <-ctx.Done() })
	<-started
	done := make(chan struct{})
	go func() { q.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel the running job")
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/sched/`
Expected: build failure (package has no non-test files).

- [ ] **Step 3: Implement** `internal/sched/sched.go`:

```go
// Package sched runs one process's background work one job at a time, in
// priority order with aging, and folds repeated requests for the same work
// into one.
//
// Lower priority numbers run first. A job's effective priority falls by one
// for every aging period it has waited, so low-priority work cannot starve
// behind a steady stream of high-priority work. A job submitted under a key
// that is already queued (not yet running) is not queued again: the caller
// gets the queued job's done channel.
package sched

import (
	"context"
	"sync"
	"time"
)

type job struct {
	key    string
	prio   int
	queued time.Time
	run    func(context.Context)
	done   chan struct{}
}

// Queue is a single-worker priority queue. The zero value is not usable; use New.
type Queue struct {
	aging time.Duration

	mu      sync.Mutex
	jobs    []*job
	byKey   map[string]*job
	wake    chan struct{}
	closed  bool
	ctx     context.Context
	cancel  context.CancelFunc
	stopped chan struct{}
}

// New starts a queue whose jobs gain one priority level per aging period
// waited. aging <= 0 disables aging.
func New(aging time.Duration) *Queue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &Queue{
		aging: aging, byKey: map[string]*job{}, wake: make(chan struct{}, 1),
		ctx: ctx, cancel: cancel, stopped: make(chan struct{}),
	}
	go q.loop()
	return q
}

// Submit queues run under key at prio and returns a channel closed when the
// job (or the queued job it was folded into) has finished or was dropped by
// Close.
func (q *Queue) Submit(key string, prio int, run func(context.Context)) <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		c := make(chan struct{})
		close(c)
		return c
	}
	if j, ok := q.byKey[key]; ok {
		if prio < j.prio {
			j.prio = prio
		}
		return j.done
	}
	j := &job{key: key, prio: prio, queued: time.Now(), run: run, done: make(chan struct{})}
	q.jobs = append(q.jobs, j)
	q.byKey[key] = j
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return j.done
}

// Len is how many jobs are queued, not counting one that is running.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

// effective is a job's priority after aging.
func (q *Queue) effective(j *job, now time.Time) int {
	if q.aging <= 0 {
		return j.prio
	}
	return j.prio - int(now.Sub(j.queued)/q.aging)
}

// next removes and returns the job to run now, or nil.
func (q *Queue) next() *job {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		return nil
	}
	now := time.Now()
	best := 0
	for i := 1; i < len(q.jobs); i++ {
		a, b := q.jobs[i], q.jobs[best]
		ea, eb := q.effective(a, now), q.effective(b, now)
		if ea < eb || (ea == eb && a.queued.Before(b.queued)) {
			best = i
		}
	}
	j := q.jobs[best]
	q.jobs = append(q.jobs[:best], q.jobs[best+1:]...)
	delete(q.byKey, j.key)
	return j
}

func (q *Queue) loop() {
	defer close(q.stopped)
	for {
		for j := q.next(); j != nil; j = q.next() {
			if q.ctx.Err() == nil {
				j.run(q.ctx)
			}
			close(j.done)
		}
		q.mu.Lock()
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return
		}
		select {
		case <-q.wake:
		case <-q.ctx.Done():
		}
	}
}

// Close lets the queued jobs run, then stops. A job still running when the
// queue drains is not cancelled; Abort cancels it.
func (q *Queue) Close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		<-q.stopped
		return
	}
	q.closed = true
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	// Give queued work a bounded chance, then cancel whatever still runs.
	select {
	case <-q.stopped:
	case <-time.After(time.Second):
		q.cancel()
		<-q.stopped
	}
	q.cancel()
}
```

Note: `Close` waits up to one second for queued jobs, then cancels the context the running job received; `TestCloseCancelsTheRunningJob` relies on that. Remove the `Abort` mention from the doc comment if no `Abort` is added.

`internal/cli/priority.go`:
```go
package cli

import "time"

// Priorities of the work that writes the index; lower runs first. See the
// table in docs/superpowers/plans/2026-12-02-hardening-w4-freshness-process.md.
const (
	prioAgent      = 0 // the edit check a tool call waits on
	prioImport     = 1 // enrichment import, an interactive index
	prioBackground = 2 // auto-index, watch, the lease leader's drain
	prioIdle       = 3 // embeddings
)

// priorityAging is how long a waiting writer waits to gain one level.
const priorityAging = 30 * time.Second
```
and `internal/cli/priority_test.go`:
```go
package cli

import "testing"

func TestPriorityOrder(t *testing.T) {
	if !(prioAgent < prioImport && prioImport < prioBackground && prioBackground < prioIdle) {
		t.Fatal("priorities out of order")
	}
}
```

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/sched/ -v -count=3 && go test ./internal/cli/ -run TestPriorityOrder`
Expected: four `--- PASS` per run, `ok`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/sched/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/sched/ internal/cli/priority.go internal/cli/priority_test.go
git commit -m "sched: background work in one process runs by priority with aging, and repeated requests fold into one"
```

---

### Task 20: serve: with `freshness.async_refresh`, a tool call does not wait for the edit check

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/editrefresh.go` (whole: `Refresh`, `refreshInBackground`, `drain`, `Close`), `internal/mcp/refresh.go` (`RefreshOutcome`, how `Busy`/`Pending`/`Refreshed` become caveats), `internal/sched/sched.go` (Task 19), `internal/cli/editrefresh_test.go`.
- Do not touch: `internal/mcp/`, `internal/sched/`.
- Depends on: Tasks 1, 17, 18, 19.
- Done when: `go test -race ./internal/cli/ -run 'EditRefresh|TheNextAnswer|Async|Busy|Unchanged'` passes.

**Files:**
- Modify: `internal/cli/editrefresh.go`
- Create: `internal/cli/editrefresh_async_test.go`

Behaviour with `freshness.async_refresh: true`:
- `Refresh` submits the check to a `sched.Queue` under key `"check"` at `prioAgent` and returns at once with the last finished outcome (its `Refreshed` list handed out once, as today).
- After the agent's own edit (`Invalidate` set `dirty`), the call waits for that check up to `asyncEditWait` (1.5 s), so the answer to "I just edited X, now look" includes the edit when it is quick; if not, it answers with `Pending` set.
- The check itself is today's `Refresh` body, renamed `checkNow`, so `maxFiles`, `syncBudget`, the hand-over to `drain` and the throttle all keep working. Off (the default), `Refresh` is `checkNow`, unchanged.

- [ ] **Step 1: Write the failing test** `internal/cli/editrefresh_async_test.go`:

```go
package cli

import (
	"context"
	"testing"
	"time"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// TestAsyncRefreshDoesNotBlockTheCall: a slow check does not hold the call.
func TestAsyncRefreshDoesNotBlockTheCall(t *testing.T) {
	r, _ := newTestRefresher(t)
	r.async = true
	release := make(chan struct{})
	r.checkHook = func(context.Context) devmcp.RefreshOutcome { <-release; return devmcp.RefreshOutcome{Refreshed: []string{"a.go"}} }
	start := time.Now()
	out := r.Refresh(context.Background())
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("call waited %v for the check", d)
	}
	if out.Pending == 0 {
		t.Errorf("outcome %+v, want Pending while the check runs", out)
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if out = r.Refresh(context.Background()); len(out.Refreshed) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Each poll queues another check, which may land before the read: the
	// file can appear more than once, never zero times.
	if len(out.Refreshed) == 0 || out.Refreshed[0] != "a.go" {
		t.Errorf("finished check's files not handed out: %+v", out)
	}
	r.Close()
}

// TestAsyncRefreshWaitsBrieflyAfterOwnEdit: after Invalidate, a quick check
// is waited for, so the answer includes the agent's own edit.
func TestAsyncRefreshWaitsBrieflyAfterOwnEdit(t *testing.T) {
	r, _ := newTestRefresher(t)
	r.async = true
	r.checkHook = func(context.Context) devmcp.RefreshOutcome {
		time.Sleep(50 * time.Millisecond)
		return devmcp.RefreshOutcome{Refreshed: []string{"edited.go"}}
	}
	r.Invalidate()
	out := r.Refresh(context.Background())
	if len(out.Refreshed) != 1 || out.Refreshed[0] != "edited.go" {
		t.Errorf("outcome %+v, want the edited file", out)
	}
	r.Close()
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run 'AsyncRefresh'`
Expected: build failure `r.async undefined`, `r.checkHook undefined`.

- [ ] **Step 3: Implement** in `internal/cli/editrefresh.go`:

1. Rename the method `Refresh` to `checkNow` (body unchanged except: it no longer locks `r.mu` itself if the new `Refresh` holds it; keep `r.mu.Lock()` inside `checkNow` and do not take `r.mu` in the new `Refresh`).
2. Fields:
```go
	// async is freshness.async_refresh: checks run on queue, off the call.
	async     bool
	queue     *sched.Queue
	asyncMu   sync.Mutex
	asyncOut  devmcp.RefreshOutcome // the last finished check, Refreshed not yet handed out
	asyncBusy bool                  // a check is queued or running
	checkHook func(stdctx.Context) devmcp.RefreshOutcome // test seam replacing checkNow
```
3. Const `asyncEditWait = 1500 * time.Millisecond`.
4. In `newEditRefresher`, set `async: g.Config().Freshness.AsyncRefresh` and, when true, `queue: sched.New(priorityAging)`.
5. New `Refresh`:
```go
// Refresh implements mcp.Refresher. Without freshness.async_refresh it checks
// before answering (checkNow). With it, the check runs on the refresher's
// queue and the call answers from the last finished check, waiting up to
// asyncEditWait only after the agent's own edit.
func (r *editRefresher) Refresh(ctx stdctx.Context) devmcp.RefreshOutcome {
	if !r.async {
		return r.run(ctx)
	}
	if r.queue == nil {
		r.queue = sched.New(priorityAging)
	}
	ownEdit := r.dirty.Load()
	r.asyncMu.Lock()
	r.asyncBusy = true
	r.asyncMu.Unlock()
	done := r.queue.Submit("check", prioAgent, func(jctx stdctx.Context) {
		out := r.run(jctx)
		r.asyncMu.Lock()
		defer r.asyncMu.Unlock()
		r.asyncBusy = false
		out.Refreshed = append(r.asyncOut.Refreshed, out.Refreshed...)
		r.asyncOut = out
	})
	if ownEdit {
		select {
		case <-done:
		case <-time.After(asyncEditWait):
		case <-ctx.Done():
		}
	}
	r.asyncMu.Lock()
	defer r.asyncMu.Unlock()
	out := r.asyncOut
	r.asyncOut.Refreshed = nil
	if r.asyncBusy && out.Pending == 0 {
		// Unknown how many yet: one says "a check is under way".
		out.Pending = 1
	}
	return out
}

// run is one check: checkNow, or the test seam.
func (r *editRefresher) run(ctx stdctx.Context) devmcp.RefreshOutcome {
	if r.checkHook != nil {
		return r.checkHook(ctx)
	}
	return r.checkNow(ctx)
}
```
6. `Close`: before taking `r.mu`, `if r.queue != nil { r.queue.Close() }`.

`TestAsyncRefreshWaitsBrieflyAfterOwnEdit` relies on `ownEdit` read before `checkNow` clears `dirty` (`checkNow` does `r.dirty.Swap(false)`); `run` via the hook does not clear it, which is fine for the test. Keep `Invalidate` as is.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'AsyncRefresh|TheNextAnswer|Busy|Unchanged|WithoutCheckEdits' -v`
Expected: all `--- PASS`; the existing synchronous tests are unchanged because `async` defaults to false.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/editrefresh.go internal/cli/editrefresh_async_test.go
git commit -m "serve: with freshness.async_refresh a tool call answers at once and the edit check runs behind it"
```

---

### Task 21: lease: one writer per repository among the serve processes

**Agent brief**
- Model: sonnet
- Read first: `internal/lockfile/lockfile.go` (Task 13), `internal/store/netfs.go` (why a lease cannot be trusted on a network file system).
- Do not touch: anything outside the new package.
- Depends on: Task 13.
- Done when: `go test -race ./internal/lease/...` passes, including the subprocess kill test.

**Files:**
- Create: `internal/lease/lease.go`, `internal/lease/lease_test.go`

Facts: on pulse six `serve` processes each ran their own edit check against one index; each took `reindex.lock` in turn and repeated the others' diff. A lease makes one of them the writer (leader); the others (followers) leave a hint and read. The lease is a lock on `.graphlume/writer.lease`, held for the leader's lifetime and released by the OS when it exits, so a dead leader is replaced within one poll period (5 s).

- [ ] **Step 1: Write the failing test** `internal/lease/lease_test.go`:

```go
package lease

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOneLeaderAtATime(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, b := New(dir, 20*time.Millisecond), New(dir, 20*time.Millisecond)
	go a.Run(ctx)
	waitFor(t, a.IsLeader)
	go b.Run(ctx)
	time.Sleep(100 * time.Millisecond)
	if b.IsLeader() {
		t.Fatal("two leaders")
	}
	if pid, ok := Holder(dir); !ok || pid != os.Getpid() {
		t.Errorf("Holder = %d %v", pid, ok)
	}
	a.Release()
	waitFor(t, b.IsLeader)
}

// TestADeadLeaderIsReplaced: the leader is another process, killed with
// SIGKILL; this process takes over within a poll period.
func TestADeadLeaderIsReplaced(t *testing.T) {
	if os.Getenv("GRAPHLUME_LEASE_HELPER") != "" {
		l := New(os.Getenv("GRAPHLUME_LEASE_HELPER"), 10*time.Millisecond)
		go l.Run(context.Background())
		for !l.IsLeader() {
			time.Sleep(5 * time.Millisecond)
		}
		_ = os.WriteFile(filepath.Join(os.Getenv("GRAPHLUME_LEASE_HELPER"), "ready"), nil, 0o600)
		time.Sleep(time.Minute)
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=TestADeadLeaderIsReplaced$")
	cmd.Env = append(os.Environ(), "GRAPHLUME_LEASE_HELPER="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, err := os.Stat(filepath.Join(dir, "ready")); return err == nil })
	if pid, ok := Holder(dir); !ok || pid != cmd.Process.Pid {
		t.Fatalf("Holder = %d %v, want the helper %d", pid, ok, cmd.Process.Pid)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	me := New(dir, 20*time.Millisecond)
	go me.Run(ctx)
	time.Sleep(60 * time.Millisecond)
	if me.IsLeader() {
		t.Fatal("took the lease from a live leader")
	}
	_ = cmd.Process.Kill()
	_, _ = cmd.Process.Wait()
	waitFor(t, me.IsLeader)
	if b, _ := os.ReadFile(filepath.Join(dir, leaseFile+".pid")); strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		t.Errorf("pid file %q after takeover", b)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/lease/`
Expected: build failure.

- [ ] **Step 3: Implement** `internal/lease/lease.go`:

```go
// Package lease elects one writer among the processes serving one index.
//
// The leader holds an advisory lock on <dir>/writer.lease for as long as it
// lives; the OS releases it when the process exits, however it exits. Every
// other process polls the lock and takes it over when it comes free, so a
// dead leader is replaced within one poll period. The lease does not replace
// reindex.lock: it decides who tries to write, reindex.lock still serialises
// the writes themselves (a git hook or `graphlume index` may write too).
//
// Callers must not use a lease on a network file system: its advisory locks
// are not reliable there (see store.NetworkFileSystem).
package lease

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

const leaseFile = "writer.lease"

// DefaultPoll is how often a follower tries to take the lease.
const DefaultPoll = 5 * time.Second

// Lease is one process's claim on the writer role.
type Lease struct {
	dir  string
	poll time.Duration

	mu   sync.Mutex
	held *lockfile.Lock
}

// New prepares a lease on dir (the index's metadata directory).
func New(dir string, poll time.Duration) *Lease {
	if poll <= 0 {
		poll = DefaultPoll
	}
	return &Lease{dir: dir, poll: poll}
}

// Run tries to take the lease now and then every poll period until ctx ends,
// keeping it once taken. It releases the lease when ctx ends.
func (l *Lease) Run(ctx context.Context) {
	t := time.NewTicker(l.poll)
	defer t.Stop()
	for {
		l.try()
		select {
		case <-ctx.Done():
			l.Release()
			return
		case <-t.C:
		}
	}
}

func (l *Lease) try() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held != nil {
		return
	}
	lk, err := lockfile.TryLock(filepath.Join(l.dir, leaseFile))
	if err != nil {
		return
	}
	l.held = lk
	_ = os.WriteFile(filepath.Join(l.dir, leaseFile+".pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
}

// IsLeader reports whether this process holds the lease.
func (l *Lease) IsLeader() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held != nil
}

// Release gives the lease up; Run takes it again on its next poll unless ctx
// has ended.
func (l *Lease) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held != nil {
		_ = l.held.Unlock()
		l.held = nil
	}
}

// Holder is the pid the current leader recorded, when there is a leader.
func Holder(dir string) (int, bool) {
	lk, err := lockfile.TryLock(filepath.Join(dir, leaseFile))
	if err == nil {
		_ = lk.Unlock()
		return 0, false // nobody holds it
	}
	b, err := os.ReadFile(filepath.Join(dir, leaseFile+".pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid, err == nil
}
```

`TestOneLeaderAtATime` calls `a.Release()` while `a.Run` keeps polling; `a` may retake the lease before `b`. To make the test deterministic, `Release` must also stop the owner from retaking: add a `stopped bool` field set by `Release` and checked at the top of `try` (`if l.stopped { return }`), and have `Run` clear nothing (a released lease stays released). Update the doc comment of `Release` to "gives the lease up for good".

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/lease/ -v -count=3`
Expected: `--- PASS` for both tests each run.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/lease/... && GOOS=windows GOARCH=amd64 go vet ./internal/lease/`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/lease/
git commit -m "lease: one process per index can hold the writer role, and a dead holder is replaced within seconds"
```

---

### Task 22: serve: with `freshness.writer_lease`, one serve writes and the others hint and read

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/agentserver.go:120-127` (refresher creation), `internal/cli/editrefresh.go` (after Tasks 17, 20), `internal/cli/refreshstamp.go` (Task 17), `internal/lease/lease.go` (Task 21), `internal/store/netfs.go`.
- Do not touch: `internal/lease/`, `internal/mcp/`.
- Depends on: Tasks 6, 17, 20, 21.
- Done when: `go test -race ./internal/cli/ -run 'Lease|Follower|Leader|EditRefresh'` passes.

**Files:**
- Modify: `internal/cli/editrefresh.go`, `internal/cli/agentserver.go`
- Create: `internal/cli/writerlease.go`, `internal/cli/writerlease_test.go`

Behaviour with `freshness.writer_lease: true` and the index not on a network file system (and not a UNC path on Windows):
- Every serve with `CheckEdits` runs a `lease.Lease` on the metadata directory.
- **Leader**: checks edits as today. It also polls `reindex.pending` every 250 ms; when its mtime is newer than the last it handled, it queues (on the refresher's `sched.Queue`, key `"drain"`, `prioBackground`) one capped pass: `pipeline.Refresh` with `Batch: autoIndexBatch, Budget: autoIndexBudget, ResolveCap: autoIndexResolveCap` under `reindex.lock`, which also drains the resolve queue left by other writers, then writes `refresh.stamp`.
- **Follower**: never takes `reindex.lock` for an edit check. On a call that would check (throttle elapsed or own edit), it writes `reindex.pending` with the current time (the hint), and waits up to `asyncEditWait` for `refresh.stamp` to be at or after the hint. It answers `Pending: 1` if the stamp did not move in time.

- [ ] **Step 1: Write the failing test** `internal/cli/writerlease_test.go`:

```go
package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lease"
)

// TestFollowerHintsAndWaitsForTheStamp: a follower writes the hint and
// returns as soon as a stamp at or after it appears.
func TestFollowerHintsAndWaitsForTheStamp(t *testing.T) {
	r, root := newTestRefresher(t)
	meta := filepath.Join(root, ".graphlume")
	r.lease = lease.New(meta, time.Hour) // never polled: stays a follower
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if fi, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil {
				_ = writeRefreshStamp(meta, fi.ModTime().Add(time.Millisecond))
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	r.Invalidate()
	start := time.Now()
	out := r.Refresh(context.Background())
	if out.Busy || out.Err != nil {
		t.Errorf("follower outcome %+v", out)
	}
	if d := time.Since(start); d > asyncEditWait {
		t.Errorf("follower waited %v", d)
	}
	if _, err := os.Stat(filepath.Join(meta, "reindex.lock")); err == nil {
		t.Error("a follower took reindex.lock")
	}
}

func TestLeaseIsOffOnNetworkFileSystems(t *testing.T) {
	if useWriterLease(`\\server\share\repo\.graphlume`, true) {
		t.Error("lease used on a UNC path")
	}
	if useWriterLease(t.TempDir(), false) {
		t.Error("lease used with the key off")
	}
	if !useWriterLease(t.TempDir(), true) {
		t.Error("lease not used on a local directory with the key on")
	}
}
```
(If `TempDir` is on a network file system in some CI, the last assertion fails; skip it when `store.NetworkFileSystem(dir)` reports true.)

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run 'FollowerHints|LeaseIsOff'`
Expected: build failure `r.lease undefined`, `undefined: useWriterLease`.

- [ ] **Step 3: Implement.**

`internal/cli/writerlease.go`:
```go
package cli

import (
	stdctx "context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lease"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// leaderPoll is how often the leader looks for a hint.
const leaderPoll = 250 * time.Millisecond

// useWriterLease reports whether serve processes of this index elect one
// writer: the key is on and the directory's locks can be trusted.
func useWriterLease(metaDir string, enabled bool) bool {
	if !enabled {
		return false
	}
	if strings.HasPrefix(metaDir, `\\`) {
		return false // a UNC path: an SMB share
	}
	if _, network := store.NetworkFileSystem(metaDir); network {
		return false
	}
	return true
}

// startLease runs the lease and, while this process leads, the hint poll.
// It returns a stop function.
func (r *editRefresher) startLease() func() {
	meta := filepath.Dir(r.lockPath)
	r.lease = lease.New(meta, lease.DefaultPoll)
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	go r.lease.Run(ctx)
	go func() {
		t := time.NewTicker(leaderPoll)
		defer t.Stop()
		var handled time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if !r.lease.IsLeader() {
				continue
			}
			fi, err := os.Stat(filepath.Join(meta, "reindex.pending"))
			if err != nil || !fi.ModTime().After(handled) {
				continue
			}
			handled = fi.ModTime()
			r.ensureQueue().Submit("drain", prioBackground, r.leaderPass)
		}
	}()
	return cancel
}

// leaderPass is the leader's capped pass for a hint: the changed files, and
// the resolve queue other writers left, in slices.
func (r *editRefresher) leaderPass(ctx stdctx.Context) {
	lock, err := lockWithin(ctx, r.lockPath, lockWait)
	if err != nil {
		return // another writer is on it; the hint stays for the next poll
	}
	defer func() { _ = lock.Unlock() }()
	if err := r.open(ctx); err != nil {
		return
	}
	run, err := r.reg.CurrentRun(ctx)
	if err != nil {
		return
	}
	began := time.Now()
	stats, err := pipeline.Refresh(ctx, r.reg, run.ID, r.walker, pipeline.RefreshOptions{
		RunningAs: run.ProducerVersion, Root: r.g.Config().RepoRoot,
		Vectors: r.g.semanticRuntime().vectors(),
		Batch: autoIndexBatch, Budget: autoIndexBudget, ResolveCap: autoIndexResolveCap,
		BacklogDir: filepath.Dir(r.lockPath),
	})
	if err != nil {
		return
	}
	if stats.Remaining > 0 {
		// More to do: touch the hint so the next poll continues.
		_ = os.WriteFile(filepath.Join(filepath.Dir(r.lockPath), "reindex.pending"), []byte("continue\n"), 0o600)
		return
	}
	_ = writeRefreshStamp(filepath.Dir(r.lockPath), began)
	r.requestEmbed(run.ID)
}

// followerCheck is a follower's edit check: hint the leader and wait briefly
// for it to answer.
func (r *editRefresher) followerCheck(ctx stdctx.Context) devmcp.RefreshOutcome {
	meta := filepath.Dir(r.lockPath)
	hint := time.Now()
	_ = os.WriteFile(filepath.Join(meta, "reindex.pending"), []byte(hint.Format(time.RFC3339Nano)+"\n"), 0o600)
	if fi, err := os.Stat(filepath.Join(meta, "reindex.pending")); err == nil {
		hint = fi.ModTime() // the file system's clock, which the leader compares
	}
	deadline := time.Now().Add(asyncEditWait)
	for time.Now().Before(deadline) {
		if st, err := readRefreshStamp(meta); err == nil && !st.Before(hint) {
			return devmcp.RefreshOutcome{LastCheck: st}
		}
		select {
		case <-ctx.Done():
			return devmcp.RefreshOutcome{Pending: 1}
		case <-time.After(20 * time.Millisecond):
		}
	}
	return devmcp.RefreshOutcome{Pending: 1}
}
```
In `editrefresh.go`:
- field `lease *lease.Lease` and `stopLease func()`;
- `ensureQueue()` returns `r.queue`, creating it with `sched.New(priorityAging)` under `r.asyncMu` if nil (use it in Task 20's `Refresh` too, replacing the `if r.queue == nil` block);
- at the top of `run(ctx)` (Task 20), before calling `checkNow`: 
```go
	if r.lease != nil && !r.lease.IsLeader() {
		if !r.dirty.Swap(false) && !r.last.IsZero() && time.Since(r.last) < r.interval {
			return devmcp.RefreshOutcome{LastCheck: r.last}
		}
		r.last = time.Now()
		return r.followerCheck(ctx)
	}
```
- `Close`: `if r.stopLease != nil { r.stopLease() }` first.

`internal/cli/agentserver.go:123`, after `r := newEditRefresher(g, dbPath)`:
```go
		if useWriterLease(filepath.Dir(dbPath), cfg.Freshness.WriterLease) {
			r.stopLease = r.startLease()
		}
```

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'FollowerHints|LeaseIsOff|AsyncRefresh|TheNextAnswer' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/
git commit -m "serve: with freshness.writer_lease one server per index writes and the others ask it, instead of six checking in turn"
```

---

### Task 23: ticket: waiters for reindex.lock queue in priority order, and a dead waiter never blocks

**Agent brief**
- Model: sonnet
- Read first: `internal/lockfile/lockfile.go` (Task 13), `internal/cli/priority.go` (Task 19).
- Do not touch: anything outside the new package.
- Depends on: Task 13.
- Done when: `go test -race ./internal/ticket/... -count=2` passes.

**Files:**
- Create: `internal/ticket/ticket.go`, `internal/ticket/ticket_test.go`

Design. Waiting for `reindex.lock` today is everyone polling `TryLock` every 25 ms: the first poll after a release wins, and a holder that releases and re-takes between steps (auto-index's slices) usually wins its own race. Tickets make the order explicit:
- A waiter creates `<lock>.waiters/<prio>-<unixnano>-<pid>-<seq>.ticket` and holds a `lockfile` lock on it for as long as it waits. The lock is the liveness proof: a ticket whose lock can be taken belongs to a dead process and is removed.
- The head is the live ticket with the lowest effective priority (`prio − ⌊waited/aging⌋`), then the oldest. Only the head tries the real lock.
- A holder asks `ShouldYield` between steps: true when any live ticket exists. It then releases and queues again behind them (it does not re-grab).

- [ ] **Step 1: Write the failing test** `internal/ticket/ticket_test.go`:

```go
package ticket

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHeadIsHighestPriorityThenOldest(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	a, err := q.Enter(2)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Leave()
	time.Sleep(2 * time.Millisecond)
	b, _ := q.Enter(0)
	defer b.Leave()
	time.Sleep(2 * time.Millisecond)
	c, _ := q.Enter(0)
	defer c.Leave()
	head, err := q.Head()
	if err != nil || head != b.Name() {
		t.Errorf("head = %q (%v), want %q", head, err, b.Name())
	}
}

func TestADeadTicketIsRemoved(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	if err := os.MkdirAll(q.dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	dead := filepath.Join(q.dir(), "0-1-999999-0.ticket") // nobody holds its lock
	if err := os.WriteFile(dead, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := q.Acquire(context.Background(), 3)
	if err != nil {
		t.Fatalf("a dead ticket blocked the queue: %v", err)
	}
	_ = l.Unlock()
	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Errorf("dead ticket still there: %v", err)
	}
}

func TestAgingLetsALongWaiterOvertake(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: 10 * time.Millisecond}
	old, _ := q.Enter(3)
	defer old.Leave()
	time.Sleep(60 * time.Millisecond) // effective 3-6 = -3
	fresh, _ := q.Enter(0)
	defer fresh.Leave()
	if head, _ := q.Head(); head != old.Name() {
		t.Errorf("head = %q, want the aged waiter %q", head, old.Name())
	}
}

// TestTwoWritersBothFinish: two writers each take the lock 100 times, hold it
// 2ms, and yield when someone waits. Neither starves: both finish, and
// their turns interleave.
func TestTwoWritersBothFinish(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Second}
	var wg sync.WaitGroup
	var turns [2]atomic.Int32
	var last atomic.Int32
	var switches atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				l, err := q.Acquire(ctx, 2)
				if err != nil {
					t.Error(err)
					return
				}
				if prev := last.Swap(int32(w)); prev != int32(w) {
					switches.Add(1)
				}
				turns[w].Add(1)
				time.Sleep(2 * time.Millisecond)
				_ = l.Unlock()
			}
		}(w)
	}
	wg.Wait()
	if turns[0].Load() != 100 || turns[1].Load() != 100 {
		t.Fatalf("turns %d/%d, want 100/100", turns[0].Load(), turns[1].Load())
	}
	if switches.Load() < 50 {
		t.Errorf("only %d hand-overs in 200 turns: one writer kept re-taking the lock", switches.Load())
	}
}

func TestShouldYieldSeesALiveWaiter(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	q := Queue{Lock: lock, Aging: time.Hour}
	if q.ShouldYield() {
		t.Fatal("yield with nobody waiting")
	}
	w, _ := q.Enter(1)
	if !q.ShouldYield() {
		t.Error("no yield with a waiter")
	}
	w.Leave()
	if q.ShouldYield() {
		t.Error("yield after the waiter left")
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/ticket/`
Expected: build failure.

- [ ] **Step 3: Implement** `internal/ticket/ticket.go`:

```go
// Package ticket orders the processes waiting for one lock file.
//
// Each waiter holds a ticket: a file in <lock>.waiters whose name carries its
// priority, when it started waiting, and its pid, and which it holds a lock
// on while it waits. The lock on the ticket is how others know the waiter is
// alive: if a ticket's lock can be taken, its owner died and the ticket is
// removed. Only the head ticket tries the real lock, so the lock goes to the
// waiters in priority order with aging instead of to whoever polls first.
package ticket

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// Queue is the waiters of one lock file.
type Queue struct {
	Lock  string        // the lock file the tickets queue for
	Aging time.Duration // a waiter gains one priority level per Aging waited
}

func (q Queue) dir() string { return q.Lock + ".waiters" }

var seq atomic.Int64

// Ticket is one waiter's place.
type Ticket struct {
	path string
	hold *lockfile.Lock
}

// Name is the ticket's file name.
func (t *Ticket) Name() string { return filepath.Base(t.path) }

// Leave gives the place up.
func (t *Ticket) Leave() {
	if t == nil || t.hold == nil {
		return
	}
	_ = os.Remove(t.path)
	_ = t.hold.Unlock()
	t.hold = nil
}

// Enter takes a place at prio.
func (q Queue) Enter(prio int) (*Ticket, error) {
	if err := os.MkdirAll(q.dir(), 0o700); err != nil {
		return nil, fmt.Errorf("ticket: %w", err)
	}
	name := fmt.Sprintf("%d-%d-%d-%d.ticket", prio, time.Now().UnixNano(), os.Getpid(), seq.Add(1))
	p := filepath.Join(q.dir(), name)
	hold, err := lockfile.TryLock(p)
	if err != nil {
		return nil, fmt.Errorf("ticket: %w", err)
	}
	return &Ticket{path: p, hold: hold}, nil
}

type entry struct {
	name string
	prio int
	at   time.Time
}

func parse(name string) (entry, bool) {
	if !strings.HasSuffix(name, ".ticket") {
		return entry{}, false
	}
	f := strings.Split(strings.TrimSuffix(name, ".ticket"), "-")
	if len(f) != 4 {
		return entry{}, false
	}
	prio, err1 := strconv.Atoi(f[0])
	ns, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		return entry{}, false
	}
	return entry{name: name, prio: prio, at: time.Unix(0, ns)}, true
}

// live lists the live tickets, removing dead ones. own, when set, is a ticket
// this caller holds and need not probe.
func (q Queue) live(own *Ticket) ([]entry, error) {
	des, err := os.ReadDir(q.dir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []entry
	for _, de := range des {
		e, ok := parse(de.Name())
		if !ok {
			continue
		}
		if own == nil || e.name != own.Name() {
			p := filepath.Join(q.dir(), e.name)
			if probe, err := lockfile.TryLock(p); err == nil {
				// Nobody holds it: its waiter is gone.
				_ = os.Remove(p)
				_ = probe.Unlock()
				continue
			}
		}
		out = append(out, e)
	}
	now := time.Now()
	sort.Slice(out, func(i, j int) bool {
		ei, ej := q.effective(out[i], now), q.effective(out[j], now)
		if ei != ej {
			return ei < ej
		}
		return out[i].at.Before(out[j].at)
	})
	return out, nil
}

func (q Queue) effective(e entry, now time.Time) int {
	if q.Aging <= 0 {
		return e.prio
	}
	return e.prio - int(now.Sub(e.at)/q.Aging)
}

// Head is the name of the ticket that goes next, "" when none waits.
func (q Queue) Head() (string, error) {
	l, err := q.live(nil)
	if err != nil || len(l) == 0 {
		return "", err
	}
	return l[0].name, nil
}

// ShouldYield reports whether anyone waits; a holder checks it between steps
// and, when true, releases the lock and calls Acquire again.
func (q Queue) ShouldYield() bool {
	l, err := q.live(nil)
	return err == nil && len(l) > 0
}

// pollEvery is how often a waiter looks again.
const pollEvery = 10 * time.Millisecond

// Acquire waits its turn at prio, then takes the lock.
func (q Queue) Acquire(ctx context.Context, prio int) (*lockfile.Lock, error) {
	t, err := q.Enter(prio)
	if err != nil {
		return nil, err
	}
	defer t.Leave()
	for {
		l, err := q.live(t)
		if err != nil {
			return nil, err
		}
		if len(l) > 0 && l[0].name == t.Name() {
			if lk, err := lockfile.TryLock(q.Lock); err == nil {
				return lk, nil
			} else if !errors.Is(err, lockfile.ErrLocked) {
				return nil, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}
```

`Acquire` leaves its ticket (deferred) once it holds the lock, so a holder that calls `Acquire` again after `Unlock` enters behind everyone already waiting at the same priority: that is the no-re-grab rule `TestTwoWritersBothFinish` checks.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/ticket/ -v -count=2`
Expected: five `--- PASS` per run. If `TestTwoWritersBothFinish` reports fewer than 50 hand-overs, the holder is re-taking the lock before the other waiter's ticket exists: that is the behaviour being fixed, so check that `Acquire` only takes the lock when its own ticket is the head.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/ticket/... && GOOS=windows GOARCH=amd64 go vet ./internal/ticket/`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/ticket/
git commit -m "ticket: processes waiting for the index lock take it in priority order, and a crashed waiter is skipped"
```

---

### Task 24: index: with `freshness.fair_lock`, every writer waits its turn and a slicing writer yields to waiters

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/indexlock.go` (`lockIndex`), `internal/cli/editrefresh.go` (`lockWithin` and its call in `checkNow`), `internal/cli/autoindex.go:170-180`, `internal/cli/watch.go:299-330`, `internal/pipeline/incremental_slices.go:40-60` (the step loop's budget check), `internal/pipeline/incremental.go:680-700` (`RefreshOptions`), `internal/ticket/ticket.go` (Task 23).
- Do not touch: `internal/ticket/`.
- Depends on: Tasks 14, 19, 23.
- Done when: `go test -race ./internal/cli/... ./internal/pipeline/ -run 'Fair|Yield|Sliced|Budget|Lock'` passes.

**Files:**
- Create: `internal/cli/fairlock.go`, `internal/cli/fairlock_test.go`
- Modify: `internal/cli/indexlock.go`, `internal/cli/editrefresh.go`, `internal/cli/autoindex.go`, `internal/cli/watch.go`, `internal/cli/index.go` (`refreshIndex`), `internal/pipeline/incremental.go`, `internal/pipeline/incremental_slices.go`, `internal/pipeline/incremental_slices_test.go`

- [ ] **Step 1: Write the failing tests.**

`internal/pipeline/incremental_slices_test.go`, append:
```go
// TestShouldYieldStopsBetweenSteps: a waiter makes a slicing pass stop after
// the step it is in, keeping its progress, as a spent budget does.
func TestShouldYieldStopsBetweenSteps(t *testing.T) {
	ctx := context.Background()
	files := map[string]string{}
	for i := 0; i < 6; i++ {
		files[fmt.Sprintf("f%d.go", i)] = fmt.Sprintf("package p\n\nfunc F%d() {}\n", i)
	}
	h := newHarness(t, nil)
	for p, src := range files {
		h.write(p, src)
	}
	asked := 0
	stats, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Batch: 2,
		ShouldYield: func() bool { asked++; return asked >= 1 },
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Remaining != 4 {
		t.Errorf("Remaining = %d after one step of 2 of 6, want 4", stats.Remaining)
	}
}
```
(Use the harness constructor the existing tests in this file use for an initially empty tree; if `newHarness(t, nil)` is not valid, start with one file and add six.)

`internal/cli/fairlock_test.go`:
```go
package cli

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFairLockOffIsPlainLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "reindex.lock")
	l, err := acquireIndexLock(context.Background(), p, prioAgent, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if indexLockWaiters(p, false) {
		t.Error("waiters reported with fair_lock off")
	}
	_ = l.Unlock()
}

func TestFairLockOnQueuesAndYields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "reindex.lock")
	holder, err := acquireIndexLock(context.Background(), p, prioBackground, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		l, err := acquireIndexLock(context.Background(), p, prioAgent, 5*time.Second, true)
		if err == nil {
			_ = l.Unlock()
		}
		got <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !indexLockWaiters(p, true) {
		if time.Now().After(deadline) {
			t.Fatal("the waiter never appeared")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = holder.Unlock()
	if err := <-got; err != nil {
		t.Fatalf("waiter: %v", err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run TestShouldYieldStopsBetweenSteps; go test ./internal/cli/ -run FairLock`
Expected: build failures `unknown field ShouldYield`, `undefined: acquireIndexLock`.

- [ ] **Step 3: Implement.**

(a) `internal/pipeline/incremental.go`: add to `IncrementalOptions` and `RefreshOptions`:
```go
	// ShouldYield, when set, is asked between steps; true stops the pass
	// after the current step, as a spent Budget does: another writer is
	// waiting for the lock.
	ShouldYield func() bool
```
In `Refresh`, copy it into the `IncrementalOptions` it builds (`incOpts.ShouldYield = opts.ShouldYield`).
`internal/pipeline/incremental_slices.go:51`: change the loop's stop condition to
```go
		if done > 0 && ((budget > 0 && time.Since(began) >= budget) || (opts.ShouldYield != nil && opts.ShouldYield())) {
			break
		}
```
and in `drainResolveBacklog`'s loop (`:229`), likewise `if !first && ((budget > 0 && time.Since(began) >= budget) || (opts.ShouldYield != nil && opts.ShouldYield())) {`.

(b) `internal/cli/fairlock.go`:
```go
package cli

import (
	stdctx "context"
	"errors"

	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/ticket"
)

// acquireIndexLock takes reindex.lock at prio, waiting up to wait. With
// fair (freshness.fair_lock) the wait is a ticket in priority order with
// aging; without it, today's polling. Either way the holder is named in the
// sidecar.
func acquireIndexLock(ctx stdctx.Context, lockPath string, prio int, wait time.Duration, fair bool) (*heldLock, error) {
	if !fair {
		return lockWithin(ctx, lockPath, wait)
	}
	if l, err := lockfile.TryLock(lockPath); err == nil {
		// Free and nobody queued ahead: take it at once, as polling does.
		if !(ticket.Queue{Lock: lockPath, Aging: priorityAging}).ShouldYield() {
			return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
		}
		_ = l.Unlock()
	} else if !errors.Is(err, lockfile.ErrLocked) {
		return nil, err
	}
	if wait <= 0 {
		return nil, lockfile.ErrLocked
	}
	wctx, cancel := stdctx.WithTimeout(ctx, wait)
	defer cancel()
	l, err := ticket.Queue{Lock: lockPath, Aging: priorityAging}.Acquire(wctx, prio)
	if errors.Is(err, stdctx.DeadlineExceeded) && ctx.Err() == nil {
		return nil, lockfile.ErrLocked
	}
	if err != nil {
		return nil, err
	}
	return &heldLock{FileLock: l, pidPath: nameHolder(lockPath)}, nil
}

// indexLockWaiters reports whether a writer waits for lockPath. Always false
// without fair: without tickets nobody is visible.
func indexLockWaiters(lockPath string, fair bool) bool {
	return fair && (ticket.Queue{Lock: lockPath, Aging: priorityAging}).ShouldYield()
}
```
`fs.ErrLocked` is `lockfile.ErrLocked` (Task 13), so callers' `errors.Is(err, fs.ErrLocked)` checks keep working.

(c) Call sites, each passing `g.Config().Freshness.FairLock` (or `r.g.Config()...`):
- `editrefresh.go` `checkNow`: `lockWithin(ctx, r.lockPath, lockWait)` → `acquireIndexLock(ctx, r.lockPath, prioAgent, lockWait, r.g.Config().Freshness.FairLock)`.
- `indexlock.go` `lockIndex`: both `lockWithin` calls → `acquireIndexLock(ctx, lockPath, prioImport, 0|indexLockWait, fair)` where `fair` comes from a new parameter: change the signature to `lockIndex(ctx, dbPath string, fair bool)` and update its callers (`go build ./...` lists them; pass `g.Config().Freshness.FairLock`).
- `autoindex.go:176`: `acquireIndexLock(ctx, lockPath, prioBackground, 5*time.Second, g.Config().Freshness.FairLock)`.
- `watch.go:300`: `prioBackground`, same pattern; `lockedRefresh` gets the same treatment where it takes the lock.

(d) Yielding: in `internal/cli/index.go` `refreshIndex`, when `g.refreshBatch > 0` (a slicing pass) set
```go
	lockPath := filepath.Join(filepath.Dir(g.DBPath()), "reindex.lock")
	fair := g.Config().Freshness.FairLock
	ropts.ShouldYield = func() bool { return indexLockWaiters(lockPath, fair) }
```
Auto-index already re-takes the lock after a yield (`autoindex.go`, the `yielded` path sleeps 300 ms and loops): with tickets it re-enters behind the waiter.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'ShouldYield|Sliced|Budget' -v && go test -race ./internal/cli/ -run 'FairLock|Lock' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go build ./... && go vet ./... && go test -race ./internal/pipeline/... ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/ internal/pipeline/
git commit -m "index: with freshness.fair_lock writers take the index in priority order and a long update steps aside for a waiting one"
```

---

### Task 25: enrich: the compiler import lets other writers in between projects

**Agent brief**
- Model: sonnet
- Read first: `internal/pipeline/compilerindex.go:73-80` (`BeforeImport`), `:476-560` (the import loop, the deferred `MarkMutated`/`release`, `proof`, `shared`, `marks`), `internal/resolve/scipimport/import.go:259-275` (`MarkScope`: must not be shared across other writes), `internal/resolve/scipimport/proof.go:84-95` (`Proof` holds symbol ids), `internal/cli/enrich.go:280-295` (`BeforeImport` in enrich), `internal/registry/read.go:26` (`MutationSeq`).
- Do not touch: `internal/resolve/scipimport/`.
- Depends on: Task 24.
- Done when: `go test -race ./internal/pipeline/ -run 'CompilerIndex|Yield'` and `go test -race ./internal/cli/ -run Enrich` pass.

**Files:**
- Modify: `internal/pipeline/compilerindex.go`, `internal/cli/enrich.go`
- Create: `internal/pipeline/compilerindex_yield_test.go`

Scope and correction. The review asks for the import in P1 chunks of ≤2,000 edges. Inside one project's import that is not safe today: `MarkScope` must not see other writes between imports of a pass (`import.go:270`), and `Proof` keeps symbol ids (`proof.go:92`) that a writer replacing files invalidates. What is safe is yielding **between projects** and, when anything wrote while the lock was released, starting the import over with fresh `proof`, `shared` and `marks`, at most `maxImportRestarts` (3) times; after that it holds the lock to the end. Chunks inside a project need ids that survive replacement (README §5 step 6, stable identities) and are not specified here.

- [ ] **Step 1: Write the failing test** `internal/pipeline/compilerindex_yield_test.go`:

```go
package pipeline

import (
	"testing"
)

// TestImportYieldRestartsWhenSomeoneWrote: decideAfterYield keeps going when
// nothing moved, restarts when the run moved, and stops restarting after the
// limit.
func TestImportYieldRestartsWhenSomeoneWrote(t *testing.T) {
	cases := []struct {
		name              string
		sameRun           bool
		seqBefore, seqNow int64
		restarts          int
		want              importResume
	}{
		{"nothing wrote", true, 5, 5, 0, resumeContinue},
		{"someone wrote", true, 5, 6, 0, resumeRestart},
		{"run replaced", false, 5, 5, 0, resumeRestart},
		{"restart limit reached", true, 5, 9, maxImportRestarts, resumeContinueHolding},
	}
	for _, tc := range cases {
		if got := decideAfterYield(tc.sameRun, tc.seqBefore, tc.seqNow, tc.restarts); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/pipeline/ -run TestImportYieldRestartsWhenSomeoneWrote`
Expected: build failure `undefined: decideAfterYield`.

- [ ] **Step 3: Implement.**

(a) `internal/pipeline/compilerindex.go`, add to `CompilerIndexOptions` after `BeforeImport`:
```go
	// ShouldYield, when set with BeforeImport, is asked after each project's
	// import; true releases the write lock and takes it again through
	// BeforeImport, so a waiting writer goes first. If anything wrote the run
	// meanwhile the import starts over (fresh proof and scopes), at most
	// maxImportRestarts times; after that it keeps the lock to the end.
	ShouldYield func() bool
```
Add:
```go
// maxImportRestarts bounds how often an import starts over after yielding.
const maxImportRestarts = 3

type importResume int

const (
	resumeContinue        importResume = iota // nothing wrote: carry on
	resumeRestart                             // something wrote: start the imports over
	resumeContinueHolding                     // restarted enough: carry on, never yield again
)

func decideAfterYield(sameRun bool, seqBefore, seqNow int64, restarts int) importResume {
	if sameRun && seqBefore == seqNow {
		return resumeContinue
	}
	if restarts >= maxImportRestarts {
		return resumeContinueHolding
	}
	return resumeRestart
}
```
Restructure the import section:
- Replace the deferred `release()` with a variable: `release := func() {}` declared before `if opts.BeforeImport != nil {`; inside, assign `release = rel` (rename the returned value) and keep `defer func() { reg.MarkMutated(ctx, runID); release() }()` reading the variable (it is a closure over `release` and `runID`, so later reassignments are honoured).
- Wrap the creation of `proof`, `shared`, `marks` and the `for i := range out.Steps` import loop in a labelled loop:
```go
	restarts, mayYield := 0, opts.ShouldYield != nil && opts.BeforeImport != nil
imports:
	for {
		proof = scipimport.NewProof()
		shared = &scipimport.SharedTables{}
		marks = &scipimport.MarkScope{}
		for _, own := range ownPackages(opts.Root, files) {
			proof.AddOwn(own[0], own[1])
		}
		imported = 0
		for i := range out.Steps {
			// ... the existing body, unchanged, through the cs.Err assignment ...
			if mayYield && opts.ShouldYield() {
				reg.MarkMutated(ctx, runID)
				seqBefore, _ := reg.MutationSeq(ctx, runID)
				release()
				target, rel, err := opts.BeforeImport(ctx)
				if err != nil {
					release = func() {}
					out.Err = err
					break imports
				}
				release = rel
				seqNow, _ := reg.MutationSeq(ctx, target)
				switch decideAfterYield(target == runID, seqBefore, seqNow, restarts) {
				case resumeRestart:
					restarts++
					runID = target
					if current, err := reg.Files(ctx, target); err == nil {
						changed := changedFiles(files, current)
						skip = func(p string) bool { return changed[p] }
					}
					continue imports
				case resumeContinueHolding:
					mayYield = false
				}
			}
		}
		break
	}
```
  Declare `var proof *scipimport.Proof; var shared *scipimport.SharedTables; var marks *scipimport.MarkScope` before the loop (they are used after it by `proof.Apply`). On restart, the `out.Steps[i]` results of the earlier attempt are overwritten by the new attempt; `stream.await(i)` returns at once for indexes already landed. `out.Changed` keeps the first attempt's list; append newly changed paths if `changedFiles` returns more (dedupe and sort as at the first computation).
  Imports re-run in the same `out.Steps` order, which `compilerindex.go:525-532` requires.

(b) `internal/cli/enrich.go`, in the `CompilerIndexOptions` literal next to `BeforeImport`:
```go
			ShouldYield: func() bool {
				return indexLockWaiters(filepath.Join(filepath.Dir(dbPath), "reindex.lock"), g.Config().Freshness.FairLock)
			},
```
and make `lockIndexRetrying` take the lock at `prioImport` (it goes through `lockIndex`, which Task 24 gave the priority).

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/pipeline/ -run 'TestImportYieldRestartsWhenSomeoneWrote|CompilerIndex' -v`
Expected: `--- PASS`; the existing compiler-index tests pass unchanged (they set no `ShouldYield`).

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/pipeline/... ./internal/cli/ -run 'Enrich|Compiler'`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/compilerindex.go internal/pipeline/compilerindex_yield_test.go internal/cli/enrich.go
git commit -m "enrich: importing compiler results steps aside between projects for a waiting edit check"
```

---

### Task 26: governor: at most N background passes at once on this machine

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/autoindex.go:63-120`, `internal/cli/enrich.go` (where a detached enrichment starts its indexers; grep `detach`), `internal/lockfile/lockfile.go`.
- Do not touch: `internal/lockfile/`.
- Depends on: Tasks 1, 13.
- Done when: `go test -race ./internal/governor/... && go test -race ./internal/cli/ -run 'Governor|AutoIndex'` passes.

**Files:**
- Create: `internal/governor/governor.go`, `internal/governor/governor_test.go`
- Modify: `internal/cli/autoindex.go`, `internal/cli/enrich.go`

Why: each repository's background work is serialised by its own `reindex.lock`, but nothing bounds the machine: a `git pull` across six worktrees starts six auto-index passes and six enrichment runs together. Slots are lock files under `os.UserCacheDir()/graphlume/slots/slot-N`; holding one is the right to run a background pass. A crashed holder's slot is freed by the OS.

- [ ] **Step 1: Write the failing test** `internal/governor/governor_test.go`:

```go
package governor

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSlotsBoundConcurrency(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	a, err := Acquire(ctx, dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Acquire(ctx, dir, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(ctx, dir, 2, 50*time.Millisecond); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("third acquire: %v, want ErrNoSlot", err)
	}
	a.Release()
	c, err := Acquire(ctx, dir, 2, time.Second)
	if err != nil {
		t.Fatalf("after a release: %v", err)
	}
	b.Release()
	c.Release()
}

func TestZeroSlotsIsUnbounded(t *testing.T) {
	s, err := Acquire(context.Background(), t.TempDir(), 0, 0)
	if err != nil || s == nil {
		t.Fatalf("%v %v", s, err)
	}
	s.Release()
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/governor/`
Expected: build failure.

- [ ] **Step 3: Implement** `internal/governor/governor.go`:

```go
// Package governor bounds how many background passes run at once on this
// machine, across every repository: a pass holds one of N slot locks for as
// long as it runs. The OS frees a crashed holder's slot.
package governor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// ErrNoSlot is returned when every slot stayed taken for the whole wait.
var ErrNoSlot = errors.New("every background slot is taken")

// Slot is a held slot; Release frees it. A nil *Slot is valid and does nothing.
type Slot struct{ l *lockfile.Lock }

// Release frees the slot.
func (s *Slot) Release() {
	if s != nil && s.l != nil {
		_ = s.l.Unlock()
		s.l = nil
	}
}

// DefaultDir is where the slots live: the user cache directory.
func DefaultDir() (string, error) {
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(c, "graphlume", "slots"), nil
}

// Acquire takes one of slots slots in dir, waiting up to wait. slots <= 0 is
// no bound: it returns an empty slot at once.
func Acquire(ctx context.Context, dir string, slots int, wait time.Duration) (*Slot, error) {
	if slots <= 0 {
		return &Slot{}, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("governor: %w", err)
	}
	deadline := time.Now().Add(wait)
	for {
		for i := 0; i < slots; i++ {
			l, err := lockfile.TryLock(filepath.Join(dir, fmt.Sprintf("slot-%d", i)))
			if err == nil {
				return &Slot{l: l}, nil
			}
			if !errors.Is(err, lockfile.ErrLocked) {
				return nil, fmt.Errorf("governor: %w", err)
			}
		}
		if !time.Now().Before(deadline) {
			return nil, ErrNoSlot
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
```

`internal/cli/autoindex.go`, in the RunE after the log is opened and before the pass loop:
```go
			if n := g.Config().Freshness.GovernorSlots; n > 0 {
				dir, err := governor.DefaultDir()
				if err == nil {
					slot, err := governor.Acquire(ctx, dir, n, 10*time.Minute)
					if errors.Is(err, governor.ErrNoSlot) {
						// Busy machine: leave the trigger for the next pass.
						logMsg("all %d background slots busy for 10m; leaving reindex.pending", n)
						_ = os.WriteFile(pendingPath, []byte(fmt.Sprintf("%d\n", time.Now().Unix())), 0o600)
						return nil
					}
					if err != nil {
						return err
					}
					defer slot.Release()
				}
			}
```
`internal/cli/enrich.go`: in the detached (background) enrichment path, before the indexers start, take a slot the same way (wait up to 30 minutes; on `ErrNoSlot`, record the enrichment state as skipped with the reason "all background slots busy" using the state recorder the surrounding code uses, and return nil). A foreground `graphlume enrich` does not take a slot: a person is waiting for it.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/governor/ -v && go test -race ./internal/cli/ -run 'AutoIndex|Enrich'`
Expected: `--- PASS`, `ok`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/governor/... ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/governor/ internal/cli/autoindex.go internal/cli/enrich.go
git commit -m "governor: freshness.governor_slots bounds the background passes running at once across all your repositories"
```

---
## Phase D: Windows trust, audit, status

### Task 27: fs: Windows files are trusted by change time too, read once per directory

**Agent brief**
- Model: sonnet
- Read first: `internal/acquire/fs/ctime_other.go`, `ctime_linux.go`, `ctime_darwin.go`; `internal/acquire/fs/walk.go:455-560` (`walkDir`, the entry loop, the call `st.w.inspect(childPath, childRel, entry, siblings, st.trust)`) and `:635-705` (`inspect`, its two `changeTimeUnix(info)` calls); `internal/acquire/fs/trust.go` (what an unavailable change time leaves uncovered).
- Do not touch: `trust.go`'s rule.
- Done when: `go test -race ./internal/acquire/fs/...` and `GOOS=windows GOARCH=amd64 go vet ./internal/acquire/fs/` pass. The Windows-only test runs in the CI `windows` job.

**Files:**
- Create: `internal/acquire/fs/dirinfo.go`, `internal/acquire/fs/dirinfo_test.go`, `internal/acquire/fs/ctime_windows.go`, `internal/acquire/fs/ctime_windows_test.go`, `internal/acquire/fs/dirtimes_other.go`
- Modify: `internal/acquire/fs/ctime_other.go` (build tag), `internal/acquire/fs/walk.go`

Facts checked (golang.org/x/sys v0.50.0): `windows.FileIdBothDirectoryInfo = 10`, `windows.FileIdBothDirectoryRestartInfo = 11` (`types_windows.go:2768`), `windows.GetFileInformationByHandleEx` exists (`zsyscall_windows.go:2432`), and there is **no** `FILE_ID_BOTH_DIR_INFO` struct, so the record is parsed by offset: NextEntryOffset 0 (u32), ChangeTime 32 (i64, FILETIME), FileNameLength 60 (u32, bytes), FileName 104 (UTF-16). One `GetFileInformationByHandleEx` call per 64 KiB of directory listing returns every entry's change time without opening each file.

- [ ] **Step 1: Write the failing tests.**

`internal/acquire/fs/dirinfo_test.go` (all platforms):
```go
package fs

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// record builds one FILE_ID_BOTH_DIR_INFO entry.
func record(name string, changeFiletime int64, last bool) []byte {
	u := utf16.Encode([]rune(name))
	n := 104 + 2*len(u)
	size := (n + 7) &^ 7
	b := make([]byte, size)
	if !last {
		binary.LittleEndian.PutUint32(b[0:], uint32(size))
	}
	binary.LittleEndian.PutUint64(b[32:], uint64(changeFiletime))
	binary.LittleEndian.PutUint32(b[60:], uint32(2*len(u)))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[104+2*i:], c)
	}
	return b
}

func TestParseDirInfo(t *testing.T) {
	// 2020-01-01T00:00:00Z as a FILETIME.
	const ft = 116444736000000000 + 1577836800*10_000_000
	buf := append(record("a.go", ft, false), record("é.txt", ft+10_000_000, true)...)
	got := map[string]int64{}
	parseDirInfo(buf, got)
	if got["a.go"] != 1577836800 || got["é.txt"] != 1577836801 {
		t.Errorf("parsed %v", got)
	}
}

func TestParseDirInfoStopsOnShortBuffer(t *testing.T) {
	got := map[string]int64{}
	parseDirInfo(make([]byte, 50), got) // shorter than one header: no panic, nothing parsed
	if len(got) != 0 {
		t.Errorf("parsed %v from garbage", got)
	}
}
```

`internal/acquire/fs/ctime_windows_test.go`:
```go
//go:build windows

package fs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirChangeTimesOnWindows(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := dirChangeTimes(dir)
	got, ok := m["a.go"]
	if !ok {
		t.Fatalf("no change time for a.go in %v", m)
	}
	if d := time.Since(time.Unix(got, 0)); d < -time.Minute || d > time.Minute {
		t.Errorf("change time %v is not now", time.Unix(got, 0))
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/acquire/fs/ -run ParseDirInfo`
Expected: build failure `undefined: parseDirInfo`.

- [ ] **Step 3: Implement.**

`internal/acquire/fs/dirinfo.go`:
```go
package fs

import (
	"encoding/binary"
	"unicode/utf16"
)

// filetimeUnixOffset is 1970-01-01 in FILETIME units (100ns since 1601).
const filetimeUnixOffset = 116444736000000000

// parseDirInfo reads a buffer of FILE_ID_BOTH_DIR_INFO records (as
// GetFileInformationByHandleEx returns them) into name -> change time in Unix
// seconds. Portable so it is tested everywhere; only Windows calls it.
func parseDirInfo(buf []byte, out map[string]int64) {
	for off := 0; off+104 <= len(buf); {
		rec := buf[off:]
		next := binary.LittleEndian.Uint32(rec[0:])
		change := int64(binary.LittleEndian.Uint64(rec[32:]))
		nameLen := int(binary.LittleEndian.Uint32(rec[60:]))
		if 104+nameLen > len(rec) || nameLen%2 != 0 {
			return
		}
		u := make([]uint16, nameLen/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(rec[104+2*i:])
		}
		if name := string(utf16.Decode(u)); name != "." && name != ".." {
			out[name] = (change - filetimeUnixOffset) / 10_000_000
		}
		if next == 0 {
			return
		}
		off += int(next)
	}
}
```

`internal/acquire/fs/ctime_windows.go`:
```go
//go:build windows

package fs

import (
	iofs "io/fs"

	"golang.org/x/sys/windows"
)

// changeTimeUnix: a FileInfo from a directory listing carries no change time
// on Windows; dirChangeTimes reads them for a whole directory instead.
func changeTimeUnix(iofs.FileInfo) (int64, bool) { return 0, false }

// dirChangeTimes reads every entry's change time in dir with one handle and
// one call per 64 KiB of listing, instead of opening each file. A failure
// returns nil and the walk falls back to size and modification time.
//
// NTFS lets a program with write access set ChangeTime
// (SetFileInformationByHandle, FileBasicInfo), unlike a Unix ctime; trust.go
// states the consequence.
func dirChangeTimes(dir string) map[string]int64 {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(h) }()
	out := map[string]int64{}
	buf := make([]byte, 64*1024)
	class := uint32(windows.FileIdBothDirectoryRestartInfo)
	for {
		err := windows.GetFileInformationByHandleEx(h, class, &buf[0], uint32(len(buf)))
		if err == windows.ERROR_NO_MORE_FILES {
			return out
		}
		if err != nil {
			return nil
		}
		parseDirInfo(buf, out)
		class = windows.FileIdBothDirectoryInfo
	}
}
```
`&buf[0]` is a `*byte`, the buffer parameter type of `GetFileInformationByHandleEx` in x/sys v0.50.0 (check its signature in `$(go env GOMODCACHE)/golang.org/x/sys@v0.50.0/windows/zsyscall_windows.go` near line 2432 and adapt the call if the parameter types differ).

`internal/acquire/fs/dirtimes_other.go`:
```go
//go:build !windows

package fs

// dirChangeTimes is Windows-only; elsewhere the FileInfo carries the change
// time (or the platform has none worth reading).
func dirChangeTimes(string) map[string]int64 { return nil }
```
`internal/acquire/fs/ctime_other.go`: change the build line to `//go:build !linux && !darwin && !windows` and the comment's Windows sentence to "Windows reads change times per directory (ctime_windows.go)."

`internal/acquire/fs/walk.go`:
1. In `walkDir`, next to the `siblings` memo, add:
```go
	// Change times, when the FileInfo has none (Windows): read for the whole
	// directory at once, only if a file in it is checked against trust.
	var (
		dirTimes     map[string]int64
		haveDirTimes bool
	)
	ctimeOf := func(info iofs.FileInfo) (int64, bool) {
		if t, ok := changeTimeUnix(info); ok {
			return t, true
		}
		if !haveDirTimes {
			dirTimes, haveDirTimes = dirChangeTimes(dir), true
		}
		t, ok := dirTimes[info.Name()]
		return t, ok
	}
```
2. Change the call to `st.w.inspect(childPath, childRel, entry, siblings, st.trust, ctimeOf)`.
3. Change `inspect`'s signature to add `ctimeOf func(iofs.FileInfo) (int64, bool)` as the last parameter, and both `changed, hasChange := changeTimeUnix(info)` lines inside it to `changed, hasChange := ctimeOf(info)`. Grep for other callers of `inspect(` (tests) and pass `changeTimeUnix` there.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/acquire/fs/ -run 'ParseDirInfo|Trust|Walk' -v && GOOS=windows GOARCH=amd64 go vet ./internal/acquire/fs/ && GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/acquire/fs/`
Expected: `--- PASS` for the parser tests; the Windows vet and test compile succeed.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/acquire/fs/... ./internal/pipeline/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/acquire/fs/
git commit -m "fs: on Windows an unchanged file is trusted by its change time too, read once per directory"
```

---

### Task 28: auditfile: dropped lines are recorded where status and the next writer can see them

**Agent brief**
- Model: sonnet
- Read first: `internal/auditfile/auditfile.go` (whole; `Write` at :135, `Dropped` at :149, `lock` at :153), `internal/auditfile/auditfile_test.go`, `internal/cli/agentserver.go:159-170` (drops only logged at close).
- Do not touch: `internal/mcp/`.
- Done when: `go test -race ./internal/auditfile/...` passes.

**Files:**
- Modify: `internal/auditfile/auditfile.go`, `internal/cli/agentserver.go`
- Create: `internal/auditfile/contention_test.go`

Correction this implements: the review asks for a batcher "only if Dropped > 0", but `Dropped()` is visible only to the process that dropped, and only in its log at close (`agentserver.go:162`). Nobody can measure it. This task makes drops durable (`<stem>.dropped`, a count added under the lock the next time a write gets it, and at `Flush`), and the contention test measures whether drops happen at all under load. Task 30 is decided by that number.

- [ ] **Step 1: Write the failing tests** `internal/auditfile/contention_test.go`:

```go
package auditfile

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func countLines(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	des, _ := os.ReadDir(dir)
	for _, de := range des {
		if !strings.HasPrefix(de.Name(), "audit") || !strings.Contains(de.Name(), ".jsonl") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, de.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			n++
		}
		_ = f.Close()
	}
	return n
}

// TestEveryLineIsWrittenOrCounted: 8 writers (separate Writers, as separate
// processes would be) write 1,000 lines each into a log that rotates at
// 64 KiB. Every line is either in a log file or counted in the dropped file.
// The test logs how many were dropped: that number decides Task 30.
func TestEveryLineIsWrittenOrCounted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	var wg sync.WaitGroup
	writers := make([]*Writer, 8)
	for i := range writers {
		w, err := Open(path, Options{MaxBytes: 64 << 10, MaxFiles: 1000, LockWait: 5 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		writers[i] = w
	}
	for i, w := range writers {
		wg.Add(1)
		go func(i int, w *Writer) {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_, _ = w.Write([]byte(fmt.Sprintf(`{"w":%d,"n":%d,"pad":"%s"}`+"\n", i, j, strings.Repeat("x", 40))))
			}
		}(i, w)
	}
	wg.Wait()
	for _, w := range writers {
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	dropped, err := ReadDropped(path)
	if err != nil {
		t.Fatal(err)
	}
	written := countLines(t, dir)
	t.Logf("written %d, dropped %d of 8000", written, dropped)
	if written+int(dropped) != 8000 {
		t.Errorf("written %d + dropped %d = %d, want 8000", written, dropped, written+int(dropped))
	}
}
```
Check `Options`' real field names for size limit, file count and wait in `auditfile.go:40-70` and use them.

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/auditfile/ -run TestEveryLineIsWrittenOrCounted`
Expected: build failure `w.Flush undefined`, `undefined: ReadDropped`.

- [ ] **Step 3: Implement** in `internal/auditfile/auditfile.go`:

```go
// DroppedPath is the file that counts lines dropped by every writer of the
// log at path: <stem>.dropped beside it.
func DroppedPath(path string) string {
	stem, _ := splitName(path)
	return filepath.Join(filepath.Dir(path), stem+".dropped")
}

// ReadDropped is the count in DroppedPath(path); zero when there is none.
func ReadDropped(path string) (uint64, error) {
	b, err := os.ReadFile(DroppedPath(path))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
}

// recordDropped adds this writer's unrecorded drops to the shared count. The
// caller holds the log's lock.
func (w *Writer) recordDropped() {
	n := w.dropped.Load() - w.recorded
	if n == 0 {
		return
	}
	have, _ := ReadDropped(w.path)
	tmp := DroppedPath(w.path) + ".tmp"
	if os.WriteFile(tmp, []byte(strconv.FormatUint(have+n, 10)+"\n"), 0o600) == nil &&
		os.Rename(tmp, DroppedPath(w.path)) == nil {
		w.recorded += n
	}
}

// Flush records any drops not yet counted, waiting for the lock as Write
// does. Call it before closing.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dropped.Load() == w.recorded {
		return nil
	}
	lock, err := w.lock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }()
	w.recordDropped()
	return nil
}
```
Add field `recorded uint64 // drops already added to the .dropped file; guarded by mu` to `Writer`; in `Write`, right after a successful `w.lock()`, call `w.recordDropped()` before writing the line. Imports: `strconv`, `strings`.

`internal/cli/agentserver.go`, in the audit closer: call `_ = w.Flush()` before the `Dropped()` warning.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/auditfile/ -run TestEveryLineIsWrittenOrCounted -v -count=3`
Expected: `--- PASS` three times, each logging `written N, dropped M of 8000`. **Record the three M values in the commit message body**: Task 30 runs only if any is greater than zero at the production `LockWait` (repeat once with `LockWait: DefaultLockWait` and record that too).

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/auditfile/... ./internal/cli/ -run Audit`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/auditfile/ internal/cli/agentserver.go
git commit -m "audit: lines dropped under lock contention are counted in audit.dropped, where status can show them"
```
(Add a second paragraph with the measured drops: `-m "measured: 8x1000 lines, 64KiB rotation: dropped A/B/C at 5ms wait, D at 500ms"`.)

---

### Task 29: status: report the update debt (queue, owed passes, pending hint, writer, audit drops)

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/commands.go:240-300` (where `statusReport` is filled, `st.LastAutoIndex = autorun.Read(...)` at :258), `:280-360` (`statusReport`), `:404-560` (`renderStatus`, the `LastAutoIndex` line at :543); `internal/registry/resolvequeue.go` (`ResolveQueueStats`); `internal/lease/lease.go` (`Holder`); `internal/auditfile` (`ReadDropped`).
- Do not touch: the status *states* (W3 owns the wording of partial/stale/remaining states; this task adds the data).
- Depends on: Tasks 3, 21, 28. Coordinates with W3 (status states).
- Done when: `go test -race ./internal/cli/ -run Status` passes.

**Files:**
- Modify: `internal/cli/commands.go`
- Create: `internal/cli/status_backlog_test.go`

- [ ] **Step 1: Write the failing test** `internal/cli/status_backlog_test.go`:

```go
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func TestStatusReportsTheResolveQueue(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	run(t, root, "init")
	run(t, root, "index")
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPathOf(root)})
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	cur, err := reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.ReplaceResolveQueue(ctx, cur.ID, []string{"a.go"}, registry.ResolveOwed{GoTypes: true}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	out := run(t, root, "status", "--json")
	var st struct {
		Backlog *backlogStatus `json:"backlog"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if st.Backlog == nil || st.Backlog.QueuedFiles != 1 || !st.Backlog.OwesGoTypes {
		t.Errorf("backlog = %+v", st.Backlog)
	}
	text := run(t, root, "status")
	if !bytes.Contains([]byte(text), []byte("1 file still to re-resolve")) {
		t.Errorf("status text lacks the queue line:\n%s", text)
	}
}
```
`run(t, root, args...)` returns stdout in `editrefresh_test.go`'s helpers; check its real signature and the DB path helper (`dbPathOf` stands for however tests compute `.graphlume/index.db`; grep `index.db` in `internal/cli/*_test.go`). Use `store.Open`'s real options for a path (check `internal/store/store.go`).

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/cli/ -run TestStatusReportsTheResolveQueue`
Expected: build failure `undefined: backlogStatus`.

- [ ] **Step 3: Implement** in `internal/cli/commands.go`:

```go
// backlogStatus is the update work still owed: what an interrupted or sliced
// pass left, read from the index and the metadata directory. Zero values are
// omitted; a nil backlog owes nothing.
type backlogStatus struct {
	QueuedFiles       int    `json:"queued_files,omitempty"`        // selected, not yet re-resolved
	ChangedUnplanned  int    `json:"changed_unplanned,omitempty"`   // replaced, re-resolution never ran
	OwesGoTypes       bool   `json:"owes_go_types,omitempty"`
	OwesBinders       bool   `json:"owes_binders,omitempty"`
	HintPending       bool   `json:"hint_pending,omitempty"`        // reindex.pending exists
	WriterLeaseHolder int    `json:"writer_lease_holder,omitempty"` // pid of the serve that writes
	AuditDropped      uint64 `json:"audit_dropped,omitempty"`
}

func (b *backlogStatus) empty() bool { return b == nil || *b == (backlogStatus{}) }

// readBacklog fills backlogStatus; any part that cannot be read is left zero.
func readBacklog(ctx context.Context, reg *registry.Registry, runID int64, metaDir, auditPath string) *backlogStatus {
	b := &backlogStatus{}
	if sel, ch, owed, err := reg.ResolveQueueStats(ctx, runID); err == nil {
		b.QueuedFiles, b.ChangedUnplanned = sel, ch
		b.OwesGoTypes, b.OwesBinders = owed.GoTypes, owed.Binders || owed.GoMounts || owed.RouteMounts
	}
	if _, err := os.Stat(filepath.Join(metaDir, "reindex.pending")); err == nil {
		b.HintPending = true
	}
	if pid, ok := lease.Holder(metaDir); ok {
		b.WriterLeaseHolder = pid
	}
	if auditPath != "" {
		if n, err := auditfile.ReadDropped(auditPath); err == nil {
			b.AuditDropped = n
		}
	}
	if b.empty() {
		return nil
	}
	return b
}
```
Add `Backlog *backlogStatus \`json:"backlog,omitempty"\`` to `statusReport` after `LastAutoIndex`. Where `st.LastAutoIndex` is set (`:258`), add `st.Backlog = readBacklog(ctx, reg, run.ID, filepath.Dir(g.DBPath()), filepath.Join(filepath.Dir(g.DBPath()), "audit.jsonl"))`, using the registry and run variables in scope there (read the surrounding lines for their names). In `renderStatus`, after the `LastAutoIndex` block, add one line:

```go
		if b := st.Backlog; b != nil && (b.QueuedFiles > 0 || b.ChangedUnplanned > 0) {
			n := b.QueuedFiles + b.ChangedUnplanned
			fmt.Fprintf(w, "  Update:    %d file%s still to re-resolve; the next update continues\n", n, plural(n))
		}
```
using the writer variable and plural helper the function already uses (grep `func plural` in `internal/cli`; if none exists, write `map[bool]string{true: "", false: "s"}[n == 1]`). The other fields are JSON only; W3 decides their wording in text.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/cli/ -run 'TestStatusReportsTheResolveQueue|Status' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/cli/commands.go internal/cli/status_backlog_test.go
git commit -m "status: shows how many files an interrupted update still has to re-resolve"
```

---

### Task 30 (conditional): auditfile: batch lines under one lock when Task 28 measured drops

**Agent brief**
- Model: sonnet
- Read first: Task 28's commit message (`git log -1 --format=%B -- internal/auditfile/`): the measured drops. `internal/auditfile/auditfile.go`.
- Do not touch: `internal/mcp/`.
- Depends on: Task 28.
- **Run only if** Task 28 recorded drops > 0 at `DefaultLockWait`. Otherwise mark this task skipped in the plan's checklist with the measured numbers and stop.
- Done when: `go test -race ./internal/auditfile/...` passes and the contention test logs `dropped 0` at `DefaultLockWait`.

**Files:**
- Create: `internal/auditfile/batch.go`, `internal/auditfile/batch_test.go`
- Modify: `internal/cli/agentserver.go` (wrap the writer)

- [ ] **Step 1: Write the failing test** `internal/auditfile/batch_test.go`:

```go
package auditfile

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestBatcherKeepsEveryLineInOrderPerWriter(t *testing.T) {
	dir := t.TempDir()
	w, err := Open(filepath.Join(dir, "audit.jsonl"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := NewBatcher(w)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				_, _ = b.Write([]byte(fmt.Sprintf("{\"w\":%d,\"n\":%d}\n", i, j)))
			}
		}(i)
	}
	wg.Wait()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if got := countLines(t, dir); got != 2000 {
		t.Errorf("%d lines, want 2000", got)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/auditfile/ -run TestBatcher`
Expected: build failure `undefined: NewBatcher`.

- [ ] **Step 3: Implement** `internal/auditfile/batch.go`:

```go
package auditfile

import (
	"bytes"
	"sync"
)

// batchQueue bounds the lines waiting for the writer goroutine; a Write past
// it is dropped and counted, as a lock timeout is.
const batchQueue = 4096

// Batcher writes lines on one goroutine, as many as are waiting under one
// lock acquisition, so a burst of tool calls costs one lock, not one each.
type Batcher struct {
	w    *Writer
	ch   chan []byte
	done chan struct{}
	once sync.Once
}

// NewBatcher starts a batcher over w.
func NewBatcher(w *Writer) *Batcher {
	b := &Batcher{w: w, ch: make(chan []byte, batchQueue), done: make(chan struct{})}
	go b.loop()
	return b
}

// Write queues one whole line. It never blocks.
func (b *Batcher) Write(p []byte) (int, error) {
	line := append([]byte(nil), p...)
	select {
	case b.ch <- line:
	default:
		b.w.dropped.Add(1)
	}
	return len(p), nil
}

func (b *Batcher) loop() {
	defer close(b.done)
	var buf bytes.Buffer
	for line := range b.ch {
		buf.Reset()
		buf.Write(line)
	more:
		for buf.Len() < 256<<10 {
			select {
			case l, ok := <-b.ch:
				if !ok {
					break more
				}
				buf.Write(l)
			default:
				break more
			}
		}
		_, _ = b.w.WriteBatch(buf.Bytes())
	}
}

// Close writes what is queued, records drops and stops.
func (b *Batcher) Close() error {
	b.once.Do(func() { close(b.ch) })
	<-b.done
	return b.w.Flush()
}
```
In `auditfile.go`, add `WriteBatch`: like `Write` but `p` may hold several whole lines; on lock timeout it adds the number of lines (`bytes.Count(p, []byte("\n"))`) to `dropped`. Rotation is checked once before the batch is written (the batch may exceed the size limit by up to 256 KiB; document that next to the limit). In `agentserver.go`, when Task 28 measured drops, wrap: `bw := auditfile.NewBatcher(w)` and give `devmcp.NewAuditLog(bw)` (check `NewAuditLog`'s parameter type accepts an `io.Writer`; if it takes `*auditfile.Writer`, change it to an interface with `Write`), closing `bw` in the closer.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/auditfile/ -v`
Expected: `--- PASS: TestBatcherKeepsEveryLineInOrderPerWriter` and the contention test passes.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/auditfile/... ./internal/mcp/ -run Audit ./internal/cli/ -run Audit`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/auditfile/ internal/cli/agentserver.go internal/mcp/
git commit -m "audit: a burst of tool calls is logged under one lock instead of dropping lines"
```

---

## Phase E: hook latency

### Task 31: relazy: regular expressions compiled on first use, and an init-time budget script

**Agent brief**
- Model: sonnet
- Read first: `scripts/bench/cold-index.sh` (script style), `docs/development.md` (how scripts are documented).
- Do not touch: the packages Task 32 migrates.
- Done when: `go test -race ./internal/relazy/...` passes and `scripts/bench/inittrace.sh` runs and prints the per-package table (it is expected to FAIL its budget until Task 32).

**Files:**
- Create: `internal/relazy/relazy.go`, `internal/relazy/relazy_test.go`, `scripts/bench/inittrace.sh`

Measured (darwin/arm64, go1.26.11, `GODEBUG=inittrace=1 graphlume version`): 367 package inits, 29.7-34.0 ms. The largest: `modernc.org/libc`'s netdb init 7.3 ms (reads `/etc/protocols` and `/etc/services`; linked on darwin/BSD/illumos only, not Linux), `internal/parse` 5.9 ms, `internal/analyze/api` 3.7 ms, `internal/analyze/events` 1.8 ms, `internal/analyze/licenses` 1.6 ms. Package-level `regexp.MustCompile` counts: parse 76, analyze/api 154, events 64, licenses 13, arch/adr 10, compress 25. Correction: the review's "< 6 ms" target is not reachable on macOS while modernc's netdb init runs at startup; the script budgets GraphLume's **own** packages (default 3 ms) and reports the rest.

- [ ] **Step 1: Write the failing test** `internal/relazy/relazy_test.go`:

```go
package relazy

import (
	"regexp"
	"testing"
)

func TestCompiledOnFirstUseOnly(t *testing.T) {
	r := New(`a(b+)c`)
	if r.compiled() {
		t.Fatal("compiled at New")
	}
	if m := r.FindStringSubmatch("xabbbc"); len(m) != 2 || m[1] != "bbb" {
		t.Errorf("match %v", m)
	}
	if !r.compiled() {
		t.Error("not compiled after use")
	}
	if r.String() != `a(b+)c` {
		t.Errorf("String = %q", r.String())
	}
	var _ *regexp.Regexp = r.Re()
}

// TestEveryRegisteredPatternCompiles keeps the panic MustCompile gave at init:
// a bad pattern fails this test instead of the first call that uses it.
func TestEveryRegisteredPatternCompiles(t *testing.T) {
	_ = New(`ok`)
	if err := CompileAll(); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/relazy/`
Expected: build failure.

- [ ] **Step 3: Implement** `internal/relazy/relazy.go`:

```go
// Package relazy is a regexp.Regexp compiled on first use.
//
// A package-level regexp.MustCompile runs at program start, in every
// process, including `graphlume hook pre-tool`, which Claude Code starts on
// every tool call and which uses none of them. relazy.New records the
// pattern; the first method call compiles it. CompileAll compiles every
// pattern registered so far, which tests call to keep MustCompile's guarantee
// that a bad pattern cannot ship.
package relazy

import (
	"fmt"
	"regexp"
	"sync"
)

// Regexp is a lazily compiled regular expression.
type Regexp struct {
	expr string
	once sync.Once
	re   *regexp.Regexp
}

var (
	allMu sync.Mutex
	all   []*Regexp
)

// New records expr; it is compiled on first use and panics then if invalid.
func New(expr string) *Regexp {
	r := &Regexp{expr: expr}
	allMu.Lock()
	all = append(all, r)
	allMu.Unlock()
	return r
}

// CompileAll compiles every Regexp made so far and reports the first invalid one.
func CompileAll() error {
	allMu.Lock()
	list := append([]*Regexp(nil), all...)
	allMu.Unlock()
	for _, r := range list {
		if _, err := regexp.Compile(r.expr); err != nil {
			return fmt.Errorf("relazy: %q: %w", r.expr, err)
		}
	}
	return nil
}

// Re is the compiled regexp, for code that needs a *regexp.Regexp.
func (r *Regexp) Re() *regexp.Regexp {
	r.once.Do(func() { r.re = regexp.MustCompile(r.expr) })
	return r.re
}

func (r *Regexp) compiled() bool { return r.re != nil }

func (r *Regexp) String() string                          { return r.expr }
func (r *Regexp) Match(b []byte) bool                      { return r.Re().Match(b) }
func (r *Regexp) MatchString(s string) bool                { return r.Re().MatchString(s) }
func (r *Regexp) Find(b []byte) []byte                     { return r.Re().Find(b) }
func (r *Regexp) FindIndex(b []byte) []int                 { return r.Re().FindIndex(b) }
func (r *Regexp) FindString(s string) string               { return r.Re().FindString(s) }
func (r *Regexp) FindStringIndex(s string) []int           { return r.Re().FindStringIndex(s) }
func (r *Regexp) FindSubmatch(b []byte) [][]byte           { return r.Re().FindSubmatch(b) }
func (r *Regexp) FindSubmatchIndex(b []byte) []int         { return r.Re().FindSubmatchIndex(b) }
func (r *Regexp) FindStringSubmatch(s string) []string     { return r.Re().FindStringSubmatch(s) }
func (r *Regexp) FindStringSubmatchIndex(s string) []int   { return r.Re().FindStringSubmatchIndex(s) }
func (r *Regexp) FindAll(b []byte, n int) [][]byte         { return r.Re().FindAll(b, n) }
func (r *Regexp) FindAllIndex(b []byte, n int) [][]int     { return r.Re().FindAllIndex(b, n) }
func (r *Regexp) FindAllString(s string, n int) []string   { return r.Re().FindAllString(s, n) }
func (r *Regexp) FindAllStringIndex(s string, n int) [][]int {
	return r.Re().FindAllStringIndex(s, n)
}
func (r *Regexp) FindAllSubmatch(b []byte, n int) [][][]byte { return r.Re().FindAllSubmatch(b, n) }
func (r *Regexp) FindAllSubmatchIndex(b []byte, n int) [][]int {
	return r.Re().FindAllSubmatchIndex(b, n)
}
func (r *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	return r.Re().FindAllStringSubmatch(s, n)
}
func (r *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	return r.Re().FindAllStringSubmatchIndex(s, n)
}
func (r *Regexp) ReplaceAll(src, repl []byte) []byte { return r.Re().ReplaceAll(src, repl) }
func (r *Regexp) ReplaceAllString(src, repl string) string {
	return r.Re().ReplaceAllString(src, repl)
}
func (r *Regexp) ReplaceAllLiteralString(src, repl string) string {
	return r.Re().ReplaceAllLiteralString(src, repl)
}
func (r *Regexp) ReplaceAllStringFunc(src string, f func(string) string) string {
	return r.Re().ReplaceAllStringFunc(src, f)
}
func (r *Regexp) Split(s string, n int) []string { return r.Re().Split(s, n) }
func (r *Regexp) SubexpNames() []string          { return r.Re().SubexpNames() }
func (r *Regexp) SubexpIndex(name string) int    { return r.Re().SubexpIndex(name) }
func (r *Regexp) NumSubexp() int                 { return r.Re().NumSubexp() }
```
`compiled()` reads `r.re` without the `Once`; it is test-only and runs single-threaded.

`scripts/bench/inittrace.sh`:
```bash
#!/usr/bin/env bash
# inittrace.sh: how long GraphLume's own package initialisation takes at
# process start, which every `graphlume hook pre-tool` pays on every tool call.
#
# Builds the binary, runs `graphlume version` RUNS times with
# GODEBUG=inittrace=1, and sums the "ms clock" of init lines for packages in
# this module. Prints the median per package and in total, the total for all
# packages, and fails when this module's median total exceeds OWN_INIT_MAX_MS.
#
#   scripts/bench/inittrace.sh             # RUNS=7 OWN_INIT_MAX_MS=3.0
#   RUNS=15 OWN_INIT_MAX_MS=2 scripts/bench/inittrace.sh
set -euo pipefail
RUNS="${RUNS:-7}"
OWN_INIT_MAX_MS="${OWN_INIT_MAX_MS:-3.0}"
MODULE="github.com/satyendrakumarsingh/graphlume"
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 go build -trimpath -o "$tmp/graphlume" ./cmd/graphlume
for i in $(seq 1 "$RUNS"); do
  GODEBUG=inittrace=1 "$tmp/graphlume" version 2>"$tmp/run$i.txt" >/dev/null
done
# Line shape: "init <pkg> @<start> ms, <clock> ms clock, <bytes> bytes, <allocs> allocs"
awk -v module="$MODULE" -v runs="$RUNS" -v max="$OWN_INIT_MAX_MS" '
  FNR == 1 { file++ }
  $1 == "init" {
    pkg = $2; clock = $5 + 0
    per[pkg, file] += clock; pkgs[pkg] = 1
    total[file] += clock
    if (index(pkg, module) == 1) own[file] += clock
  }
  function median(arr, n,   i, j, t, v) {
    for (i = 1; i <= n; i++) v[i] = arr[i] + 0
    for (i = 1; i <= n; i++) for (j = i + 1; j <= n; j++) if (v[j] < v[i]) { t = v[i]; v[i] = v[j]; v[j] = t }
    return v[int((n + 1) / 2)]
  }
  END {
    for (p in pkgs) {
      for (f = 1; f <= runs; f++) col[f] = per[p, f]
      m = median(col, runs)
      if (m >= 0.2) printf "%8.2f ms  %s\n", m, p | "sort -rn"
    }
    close("sort -rn")
    mt = median(total, runs); mo = median(own, runs)
    printf "\nall packages: %.2f ms (median of %d)\n", mt, runs
    printf "this module:  %.2f ms (budget %.2f ms)\n", mo, max
    if (mo > max) { print "FAIL: this module'"'"'s init exceeds the budget"; exit 1 }
    print "PASS"
  }' "$tmp"/run*.txt
```
Check the main package path (`ls cmd/`) and adjust `./cmd/graphlume` if it differs. `chmod +x scripts/bench/inittrace.sh`.

- [ ] **Step 4: Run, expect PASS (tests) and a FAIL report (script)**

Run: `go test -race ./internal/relazy/ -v && scripts/bench/inittrace.sh; echo "exit $?"`
Expected: two `--- PASS`; the script prints a table led by `internal/parse` and `internal/analyze/api`, `this module: ~14 ms (budget 3.00 ms)`, `FAIL`, `exit 1`. Record the numbers in the commit body.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/relazy/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/relazy/ scripts/bench/inittrace.sh
git commit -m "bench: inittrace.sh measures the start-up cost every hook call pays, and relazy compiles patterns on first use"
```

---

### Task 32: hooks: package-level regular expressions compile on first use, so every hook call starts faster

**Agent brief**
- Model: sonnet
- Read first: `internal/relazy/relazy.go` (Task 31), `scripts/bench/inittrace.sh`; then, per package, `grep -n "regexp.MustCompile" <pkg>/*.go`.
- Do not touch: test files' own regexps (leave `_test.go` alone), any `regexp.MustCompile` inside a function body (those already run on use).
- Depends on: Task 31.
- Done when: `go build ./... && go test -race ./internal/analyze/... ./internal/parse/... ./internal/compress/... ./internal/arch/...` pass and `scripts/bench/inittrace.sh` prints `PASS` (or the measured own-module total is reported in the commit if 3 ms is not reached).

**Files:**
- Modify: every non-test `.go` file in `internal/analyze/api`, `internal/parse`, `internal/analyze/events`, `internal/analyze/licenses`, `internal/arch/adr`, `internal/compress` that declares a package-level `regexp.MustCompile`.
- Create: `internal/analyze/api/relazy_test.go`, `internal/parse/relazy_test.go`, `internal/analyze/events/relazy_test.go`, `internal/analyze/licenses/relazy_test.go`, `internal/arch/adr/relazy_test.go`, `internal/compress/relazy_test.go`

- [ ] **Step 1: Write the failing guard test**, one per package (shown for `internal/parse`; the others differ only in the package clause and directory):

```go
package parse

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
)

// TestNoEagerRegexps: a package-level regexp.MustCompile runs in every
// process at start, including each hook call. Use relazy.New.
func TestNoEagerRegexps(t *testing.T) {
	des, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, de := range des {
		n := de.Name()
		if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, n, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.VAR {
				continue
			}
			ast.Inspect(g, func(x ast.Node) bool {
				if _, isFunc := x.(*ast.FuncLit); isFunc {
					return false // compiled when the function runs
				}
				if c, ok := x.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok {
						if id, ok := s.X.(*ast.Ident); ok && id.Name == "regexp" && (s.Sel.Name == "MustCompile" || s.Sel.Name == "MustCompilePOSIX") {
							t.Errorf("%s: package-level regexp.%s; use relazy.New", fset.Position(c.Pos()), s.Sel.Name)
						}
					}
				}
				return true
			})
		}
	}
	if err := relazy.CompileAll(); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/parse/ ./internal/analyze/api/ ./internal/analyze/events/ ./internal/analyze/licenses/ ./internal/arch/adr/ ./internal/compress/ -run TestNoEagerRegexps`
Expected: `FAIL` in each, listing every package-level `regexp.MustCompile` (about 340 in total).

- [ ] **Step 3: Migrate**, one package at a time:
1. Replace each package-level `regexp.MustCompile(` with `relazy.New(` (a `sed -i '' 's/regexp\.MustCompile(/relazy.New(/'` restricted to lines the test reported is fine; do not touch calls inside function bodies).
2. Fix the type errors `go build ./<pkg>/` reports: a field, parameter, slice or map element typed `*regexp.Regexp` that now receives a `*relazy.Regexp` becomes `*relazy.Regexp`; where a `*regexp.Regexp` is genuinely required (passed to another package's API), call `.Re()` at that point.
3. Fix imports: add `internal/relazy`, remove `regexp` where unused (`goimports -w <files>` or by hand).
4. Run that package's tests before moving on: `go test -race ./<pkg>/...`.

The behaviour is identical: the same pattern compiled once, at first use instead of at start.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/parse/... ./internal/analyze/... ./internal/arch/... ./internal/compress/... && scripts/bench/inittrace.sh`
Expected: `ok` for all; the script prints `this module: X ms` with X ≤ 3.0 and `PASS`. If X is above 3.0, the table names the remaining packages: report them in the commit body; do not chase them in this task.

- [ ] **Step 5: Full checks**

Run: `go build ./... && go vet ./... && go test -race ./...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/
git commit -m "hooks: every hook call starts about 10ms faster; extractor patterns compile on first use instead of at start"
```
(Body: before/after medians from `inittrace.sh`.)

---

### Task 33: spike: does Claude Code run an `mcp_tool` PreToolUse hook against a running graphlume server?

**Agent brief**
- Model: sonnet
- Read first: `docs/rfc-review/research/invalidation-readpath.md` (item 5), `internal/claudeconfig/hooks.go:13-20` (`HookCommand`, `HookMatcher`, `HookTimeout`), `internal/cli/agentsetup.go:107` (`agentMCPName = "graphlume"`).
- Do not touch: any code. This task writes one research note.
- Needs: the `claude` CLI on PATH, a scratch repository, and a person to run the interactive session if the CLI cannot run headless with hooks. If `claude` is not available, write the note with "not run: claude CLI unavailable" and stop; Task 36 then stays blocked.
- Done when: `docs/rfc-review/research/invalidation-readpath.md` item 5 records the observed behaviour for the four questions below, with the Claude Code version.

**Files:**
- Modify: `docs/rfc-review/research/invalidation-readpath.md`

Facts from the Claude Code hooks documentation (fetched 2026-12-02): an `mcp_tool` hook has `server`, `tool`, `input` (with `${path}` substitution from the hook input, for example `${tool_input.file_path}`), and `onFailure` (`continue`|`block`), plus the common `type`, `if`, `timeout` (default 600 s), `statusMessage`, `once`. Its output is parsed like a command hook's stdout; an `isError` result is non-blocking. `SessionStart` at launch and `Setup` skip `mcp_tool` hooks. The page does not say whether `PreToolUse` runs them, or what a substitution of a missing path yields. Those are the questions.

- [ ] **Step 1: Prepare a scratch repository** (never the user's real repository):
```bash
mkdir -p /tmp/glspike && cd /tmp/glspike && git init -q && printf 'package p\n\nfunc A() {}\n' > a.go
graphlume init --claude
```
- [ ] **Step 2: Add the spike hook.** In `/tmp/glspike/.claude/settings.json`, replace GraphLume's command hook with an `mcp_tool` hook calling an existing tool (no new server code needed for the spike):
```json
{"hooks": {"PreToolUse": [{"matcher": "Read", "hooks": [{"type": "mcp_tool", "server": "graphlume", "tool": "graphlume",
  "input": {"action": "outline", "path": "${tool_input.file_path}", "missing": "${tool_input.no_such_field}"},
  "timeout": 5, "onFailure": "continue"}]}]}}
```
- [ ] **Step 3: Run** `claude --version` (record it) and start `claude` in `/tmp/glspike` (with `--debug` if available). Ask it to read `a.go`. Then ask it to run `ls` (a Bash call, not matched).
- [ ] **Step 4: Record**, in item 5 of the research note, with the version:
  1. Does the hook run for `PreToolUse` on Read? (debug log line, or the audit log `.graphlume/audit.jsonl` if `serve` was started with `--audit`).
  2. What does `${tool_input.no_such_field}` become: empty string, the literal `${...}`, or is the hook skipped?
  3. Wall time of the hook (debug log) versus the command hook (`graphlume hook pre-tool`, time it with `time printf '%s' '{"tool_name":"Read","tool_input":{"file_path":"a.go"},"cwd":"/tmp/glspike"}' | graphlume hook pre-tool`).
  4. Does the `tools/list` the client keeps include the new tool's schema in the model's context (check `/mcp` in the session)? A `hook_pre_tool` tool visible to the model costs context on every turn.
- [ ] **Step 5: Commit**
```bash
git add docs/rfc-review/research/invalidation-readpath.md
git commit -m "research: record how Claude Code runs an mcp_tool PreToolUse hook against graphlume"
```

**Gate for Tasks 35-36:** proceed only if (1) is yes. If (2) is "literal `${...}`", Task 35's input filter (drop values starting `${`) is required as written. If (4) shows the tool in the model's context, Task 35 must register it under the `hidden` profile only (see its Step 3 note).

---

### Task 34: hashcache: a file's hash is reused while its size, times and inode are unchanged and old enough to believe

**Agent brief**
- Model: sonnet
- Read first: `internal/acquire/fs/trust.go` (the racy-clean rule and `RacyWindowSeconds = 2`), `internal/hookindex/index.go:112-165` (`current`, `FileWithContent`: size + `fs.HashBytes` compare).
- Do not touch: `internal/acquire/fs/`.
- Done when: `go test -race ./internal/hashcache/... ./internal/hookindex/...` passes.

**Files:**
- Create: `internal/hashcache/hashcache.go`, `internal/hashcache/stat_linux.go`, `internal/hashcache/stat_darwin.go`, `internal/hashcache/stat_other.go`, `internal/hashcache/hashcache_test.go`
- Modify: `internal/hookindex/index.go`

Rule (git's racy-clean rule, as `trust.go` applies it to the walk): a cached hash for a path is used only when the file's (device, inode, size, mtime ns, ctime ns) equal the cached key **and** both mtime and ctime are at least 2 s older than when the hash was taken. A write within the same timestamp granule as the hash can otherwise leave the key unchanged with new content.

- [ ] **Step 1: Write the failing test** `internal/hashcache/hashcache_test.go`:

```go
package hashcache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHitOnlyWhenOldEnoughAndUnchanged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(p, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(16)
	now := time.Now()
	c.now = func() time.Time { return now }
	calls := 0
	hash := func([]byte) string { calls++; return "h" }
	read := func() ([]byte, error) { return os.ReadFile(p) }

	if _, err := c.Hash(p, read, hash); err != nil {
		t.Fatal(err)
	}
	// The file is younger than the racy window: no reuse.
	if _, _ = c.Hash(p, read, hash); calls != 2 {
		t.Fatalf("reused a hash taken within the racy window (calls %d)", calls)
	}
	// Taken well after the file's last change: reused.
	now = now.Add(5 * time.Second)
	_, _ = c.Hash(p, read, hash)
	_, _ = c.Hash(p, read, hash)
	if calls != 3 {
		t.Fatalf("calls %d, want 3 (one fresh, then a hit)", calls)
	}
	// Changed: miss.
	if err := os.WriteFile(p, []byte("two!"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = c.Hash(p, read, hash)
	if calls != 4 {
		t.Fatalf("calls %d after a change, want 4", calls)
	}
}

func TestBoundedSize(t *testing.T) {
	c := New(2)
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		p := filepath.Join(dir, n)
		_ = os.WriteFile(p, []byte(n), 0o600)
		_, _ = c.Hash(p, func() ([]byte, error) { return os.ReadFile(p) }, func(b []byte) string { return string(b) })
	}
	if c.Len() > 2 {
		t.Errorf("len %d, want <= 2", c.Len())
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/hashcache/`
Expected: build failure.

- [ ] **Step 3: Implement.**

`internal/hashcache/hashcache.go`:
```go
// Package hashcache remembers content hashes by file identity, for a
// long-running process (serve) that answers hook calls about the same files
// again and again. See Cache.Hash for the rule that makes a hit safe.
package hashcache

import (
	"os"
	"sync"
	"time"
)

// racyWindow is how much older than the hash a file's times must be before
// its key is trusted: the same 2 s the walk's trust rule uses.
const racyWindow = 2 * time.Second

type key struct {
	dev, ino       uint64
	size           int64
	mtimeNS, ctime int64
}

type entry struct {
	k     key
	hash  string
	taken time.Time
}

// Cache maps paths to hashes. Safe for concurrent use.
type Cache struct {
	mu    sync.Mutex
	max   int
	m     map[string]entry
	order []string
	now   func() time.Time
}

// New makes a cache of at most max paths.
func New(max int) *Cache {
	return &Cache{max: max, m: map[string]entry{}, now: time.Now}
}

// Len is the number of cached paths.
func (c *Cache) Len() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.m) }

// Hash returns path's content hash: the cached one when the file's identity
// (device, inode, size, mtime, ctime) is unchanged and both times were at
// least racyWindow older than when that hash was taken; otherwise
// hash(read()), cached. Only regular files are cached (Lstat).
func (c *Cache) Hash(path string, read func() ([]byte, error), hash func([]byte) string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		b, rerr := read()
		if rerr != nil {
			return "", rerr
		}
		return hash(b), nil
	}
	k := keyOf(fi)
	c.mu.Lock()
	e, ok := c.m[path]
	c.mu.Unlock()
	if ok && e.k == k && trusted(k, e.taken) {
		return e.hash, nil
	}
	b, err := read()
	if err != nil {
		return "", err
	}
	h := hash(b)
	c.put(path, entry{k: k, hash: h, taken: c.now()})
	return h, nil
}

func trusted(k key, taken time.Time) bool {
	limit := taken.Add(-racyWindow).UnixNano()
	return k.mtimeNS < limit && (k.ctime == 0 || k.ctime < limit)
}

func (c *Cache) put(path string, e entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[path]; !ok {
		c.order = append(c.order, path)
		for len(c.order) > c.max {
			delete(c.m, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.m[path] = e
}
```
Note on `TestHitOnlyWhenOldEnoughAndUnchanged`: the second call at the same `now` misses because the file's mtime is within 2 s of `taken`; the third call (now + 5 s) misses too (its cached `taken` is still the old one) and records `taken = now+5s`; the fourth hits. Adjust the expected counts in the test if the sequence differs by one, keeping the two assertions that matter: no hit inside the window, a hit after it, a miss after a change.

`internal/hashcache/stat_linux.go`:
```go
//go:build linux

package hashcache

import (
	"os"
	"syscall"
)

func keyOf(fi os.FileInfo) key {
	k := key{size: fi.Size(), mtimeNS: fi.ModTime().UnixNano()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		k.dev, k.ino = uint64(st.Dev), uint64(st.Ino) //nolint:unconvert // differs by GOARCH
		k.ctime = int64(st.Ctim.Sec)*1e9 + int64(st.Ctim.Nsec) //nolint:unconvert // differs by GOARCH
	}
	return k
}
```
`internal/hashcache/stat_darwin.go`: the same with `st.Ctimespec` in place of `st.Ctim`.
`internal/hashcache/stat_other.go` (`//go:build !linux && !darwin`):
```go
package hashcache

import "os"

// keyOf has no device, inode or change time here; size and mtime only, and
// trusted() treats a zero ctime as absent.
func keyOf(fi os.FileInfo) key { return key{size: fi.Size(), mtimeNS: fi.ModTime().UnixNano()} }
```

`internal/hookindex/index.go`: add a field `Hashes *hashcache.Cache` to `Index` (nil keeps today's behaviour). In `current` (`:127`) and `FileWithContent` (`:161`), replace `fs.HashBytes(src) != f.ContentHash` with a call through a helper:
```go
func (x *Index) hashOf(rel string, src []byte) string {
	if x.Hashes == nil {
		return fs.HashBytes(src)
	}
	h, err := x.Hashes.Hash(filepath.Join(x.root, filepath.FromSlash(rel)),
		func() ([]byte, error) { return src, nil }, fs.HashBytes)
	if err != nil {
		return fs.HashBytes(src)
	}
	return h
}
```
(`src` is already read, so `read` returns it; the saving is the hash, and Task 35's resident hook can later skip the read for outline-only answers.)

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/hashcache/ -v && go test -race ./internal/hookindex/...`
Expected: `--- PASS`, `ok`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && GOOS=windows GOARCH=amd64 go vet ./internal/hashcache/ && go test -race ./internal/hashcache/... ./internal/hookindex/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/hashcache/ internal/hookindex/index.go
git commit -m "hookindex: a resident hook reuses a file's hash while the file is unchanged and old enough to trust"
```

---

### Task 35: serve: a `hook_pre_tool` tool answers PreToolUse from the running server

**Agent brief**
- Model: sonnet
- Read first: `internal/cli/hook.go:87-195` (`preTool`: the decision goroutine with `hookrouter.Router{...}` and `Dispatch`), `internal/hookrouter/types.go:20-45` (`Input`, `Output`, `Encode`), `internal/mcp/server.go:43-110` (`Deps`), `:615-645` (`addTool`; the `Refresher` wrap), `internal/mcp/refresh.go:34-48` (`answersBeforeRefresh`), the research note from Task 33.
- Do not touch: `internal/hookrouter/`.
- Depends on: Tasks 33 (gate), 34.
- Done when: `go test -race ./internal/mcp/ -run HookPreTool && go test -race ./internal/cli/ -run 'HookPreTool|Hook'` pass.

**Files:**
- Create: `internal/mcp/hooktool.go`, `internal/mcp/hooktool_test.go`, `internal/cli/hook_decide.go`, `internal/cli/hook_decide_test.go`
- Modify: `internal/mcp/server.go`, `internal/mcp/refresh.go`, `internal/cli/hook.go`, `internal/cli/agentserver.go`

- [ ] **Step 1: Write the failing tests.**

`internal/mcp/hooktool_test.go`:
```go
package mcp

import (
	"context"
	"testing"
)

func TestHookInputDropsUnsubstitutedValues(t *testing.T) {
	in := hookInputFrom(map[string]any{
		"tool_name": "Read", "cwd": "/r", "session_id": "s",
		"file_path": "a.go", "pattern": "${tool_input.pattern}", "offset": "10", "limit": "",
	})
	if in.ToolName != "Read" || in.CWD != "/r" || in.SessionID != "s" {
		t.Errorf("header %+v", in)
	}
	if in.ToolInput["file_path"] != "a.go" {
		t.Errorf("file_path %v", in.ToolInput["file_path"])
	}
	if _, ok := in.ToolInput["pattern"]; ok {
		t.Error("an unsubstituted ${...} value was kept")
	}
	if _, ok := in.ToolInput["limit"]; ok {
		t.Error("an empty value was kept")
	}
	if in.ToolInput["offset"] != float64(10) {
		t.Errorf("offset %v (%T), want float64 10 as JSON decoding gives", in.ToolInput["offset"], in.ToolInput["offset"])
	}
}

func TestHookToolAnswersWithTheDecision(t *testing.T) {
	h := hookToolHandler(func(_ context.Context, in HookInput) []byte {
		if in.ToolName == "Read" {
			return []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse"}}`)
		}
		return nil
	})
	res, err := h(context.Background(), map[string]any{"tool_name": "Read"})
	if err != nil || res != `{"hookSpecificOutput":{"hookEventName":"PreToolUse"}}` {
		t.Errorf("%q %v", res, err)
	}
	if res, _ := h(context.Background(), map[string]any{"tool_name": "Bash"}); res != "" {
		t.Errorf("pass-through answered %q, want empty", res)
	}
}

func TestHookToolSkipsTheEditCheck(t *testing.T) {
	if !answersBeforeRefresh(hookToolName) {
		t.Error("hook_pre_tool would wait for the edit check")
	}
}
```

`internal/cli/hook_decide_test.go`:
```go
package cli

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// TestDecideMatchesTheCommandHook: the resident decision and the command
// hook's give the same answer for the same input.
func TestDecideMatchesTheCommandHook(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"a.go": "package p\n\nfunc A() {}\n"})
	run(t, root, "init")
	run(t, root, "index")
	g := &Global{Project: root, Quiet: true}
	in := hookrouter.Input{ToolName: "Read", CWD: root, ToolInput: map[string]any{"file_path": "a.go"}}
	resident := decidePreTool(context.Background(), g, in, nil)
	command, _ := preToolFromInput(context.Background(), g, in)
	if string(resident) != string(command) {
		t.Errorf("resident %s\ncommand %s", resident, command)
	}
}
```

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/mcp/ -run HookTool; go test ./internal/cli/ -run TestDecideMatchesTheCommandHook`
Expected: build failures (`undefined: hookInputFrom`, `undefined: decidePreTool`).

- [ ] **Step 3: Implement.**

(a) `internal/cli/hook_decide.go`: move the body of the decision goroutine in `preTool` (from `root := hookRoot(g, in.CWD)` through `d.root, d.row, d.record = root, row, record`) into
```go
// decidePreTool is the PreToolUse decision for one call: the answer to give
// (nil to let the call through), and the ledger row to record. The command
// hook and the resident hook_pre_tool tool share it. hashes, when set, is the
// resident server's hash cache.
func decidePreTool(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache) []byte {
	ans, _, _, _ := decidePreToolRecord(ctx, g, in, hashes)
	return ans
}

func decidePreToolRecord(ctx context.Context, g *Global, in hookrouter.Input, hashes *hashcache.Cache) (answer []byte, root string, row hookledger.Row, record bool) {
	// the moved body, with `return` for each early exit, and the index
	// opened by openHookIndex given ix.Hashes = hashes before use
}
```
and make the goroutine in `preTool` call `decidePreToolRecord(decideCtx, g, in, nil)`. Add `preToolFromInput(ctx, g, in) ([]byte, func())` that is `preTool` minus the stdin read (`preTool` becomes `readPreTool` then `preToolFromInput`), for the test. `openHookIndex` returns `*hookindex.Index`; set `ix.Hashes = hashes` after it is opened.

(b) `internal/mcp/hooktool.go`:
```go
package mcp

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/hookrouter"
)

// hookToolName is the tool an mcp_tool PreToolUse hook calls.
const hookToolName = "hook_pre_tool"

// HookInput is what the hook passes; the same shape the command hook reads
// from stdin.
type HookInput = hookrouter.Input

// hookInputFrom maps the hook's flat input (each value a ${...} substitution)
// to the command hook's input. A value still reading ${...} (the field was
// absent) or empty is dropped; offset and limit become numbers, as JSON
// decoding of the command hook's stdin gives.
func hookInputFrom(args map[string]any) HookInput {
	str := func(k string) string {
		s, _ := args[k].(string)
		if strings.HasPrefix(s, "${") {
			return ""
		}
		return s
	}
	in := HookInput{ToolName: str("tool_name"), CWD: str("cwd"), SessionID: str("session_id"), ToolInput: map[string]any{}}
	for _, k := range []string{"file_path", "pattern", "path", "command"} {
		if v := str(k); v != "" {
			in.ToolInput[k] = v
		}
	}
	for _, k := range []string{"offset", "limit"} {
		if v := str(k); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				in.ToolInput[k] = f
			}
		}
	}
	return in
}

// hookToolHandler turns a decision function into the tool's logic: the
// decision's JSON as text, or "" to let the call through.
func hookToolHandler(decide func(context.Context, HookInput) []byte) func(context.Context, map[string]any) (string, error) {
	return func(ctx context.Context, args map[string]any) (string, error) {
		return string(decide(ctx, hookInputFrom(args))), nil
	}
}

// registerHookTool adds hook_pre_tool when deps.HookPreTool is set. It is
// registered raw: no output schema, no edit check, no run bookkeeping.
func (s *Server) registerHookTool() {
	if s.deps.HookPreTool == nil {
		return
	}
	logic := hookToolHandler(s.deps.HookPreTool)
	props := map[string]any{}
	for _, k := range []string{"tool_name", "cwd", "session_id", "file_path", "pattern", "path", "command", "offset", "limit"} {
		props[k] = map[string]any{"type": "string"}
	}
	t := &sdk.Tool{
		Name:        hookToolName,
		Description: "Internal: answers Claude Code's PreToolUse hook. Not for direct use.",
		InputSchema: map[string]any{"type": "object", "properties": props},
	}
	s.sdk.AddTool(t, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		var args map[string]any
		if req.Params != nil && len(req.Params.Arguments) > 0 {
			_ = json.Unmarshal(req.Params.Arguments, &args)
		}
		text, err := logic(ctx, args)
		if err != nil {
			return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: err.Error()}}}, nil
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil
	})
	s.tools = append(s.tools, t.Name)
}
```
Check, in `$(go env GOMODCACHE)/github.com/modelcontextprotocol/go-sdk@v1.8.0/mcp/`, the exact types of `Tool.InputSchema` (it may be `any` or `*jsonschema.Schema`) and `CallToolParamsRaw.Arguments` (`json.RawMessage`); adapt the two lines that use them.

(c) `internal/mcp/server.go`: add to `Deps`
```go
	// HookPreTool, when set, answers the hook_pre_tool tool: the PreToolUse
	// decision computed in this process, so an mcp_tool hook avoids a
	// process start per tool call. Set by serve when the user chose
	// `init --claude --hook=mcp`.
	HookPreTool func(ctx context.Context, in hookrouter.Input) []byte
```
and call `s.registerHookTool()` once where the other tools are registered (after the last `addTool(` call in the constructor; grep `addTool(s, allowed` to find the block). If Task 33 found the tool visible in the model's context, register it only when the active profile is the hidden hook profile (`config.MCPHook`, add it next to `config.MCPFull` if it does not exist) and say so in the commit.
`internal/mcp/refresh.go:48`: `return tool == "handoff" || tool == "prompt" || tool == hookToolName`.

(d) `internal/cli/agentserver.go`, after `deps.Refresher` is set:
```go
	if cfg.HookMode == "mcp" {
		hashes := hashcache.New(4096)
		deps.HookPreTool = func(ctx stdctx.Context, in hookrouter.Input) []byte {
			return decidePreTool(ctx, g, in, hashes)
		}
	}
```
`cfg.HookMode` does not exist: instead, read whether `.claude/settings.json` in `cfg.RepoRoot` holds the mcp hook (`claudeconfig.PreToolHooks` after Task 36 reports `MCP` hooks). Until Task 36 lands, register `HookPreTool` unconditionally when `opts.CheckEdits` is set; Task 36 narrows it.

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/mcp/ -run 'HookTool|HookInput' -v && go test -race ./internal/cli/ -run 'TestDecideMatchesTheCommandHook|Hook' -v`
Expected: `--- PASS`.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/mcp/... ./internal/cli/...`
Expected: `ok`. A test that counts the registered tools (grep `len(s.tools)` or a golden tools list in `internal/mcp`) needs `hook_pre_tool` added, or the registration made conditional as above.

- [ ] **Step 6: Commit**

```bash
git add internal/mcp/ internal/cli/
git commit -m "serve: answers Claude Code's PreToolUse hook from the running server through a hook_pre_tool tool"
```

---

### Task 36: init: `--claude --hook=mcp` installs the hook as an mcp_tool call to the running server

**Agent brief**
- Model: sonnet
- Read first: `internal/claudeconfig/hooks.go` (whole: `Hook`, `Ours`, `PreToolHooks`, `SetHook`, `RemoveHook`, `removeOneHook`), `internal/claudeconfig/hooks_test.go`, `internal/cli/hook_setup.go` (`setupClaudeHook`), `internal/cli/init.go:200-210` and `:395-400` (`--claude` flag).
- Do not touch: `internal/mcp/`.
- Depends on: Tasks 33 (gate), 35.
- Done when: `go test -race ./internal/claudeconfig/... ./internal/cli/ -run 'Init|Hook'` passes.

**Files:**
- Modify: `internal/claudeconfig/hooks.go`, `internal/claudeconfig/hooks_test.go`, `internal/cli/hook_setup.go`, `internal/cli/init.go`, `internal/cli/agentserver.go`

- [ ] **Step 1: Write the failing tests** (append to `internal/claudeconfig/hooks_test.go`):

```go
func TestSetHookMCPReplacesTheCommandHook(t *testing.T) {
	withCommand, err := SetHook([]byte(`{"permissions": {}}`))
	if err != nil {
		t.Fatal(err)
	}
	out, err := SetHookMCP(withCommand)
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := PreToolHooks(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(hooks) != 1 || !hooks[0].MCP || !hooks[0].Ours() || hooks[0].Matcher != HookMatcher {
		t.Fatalf("hooks = %+v, want only the mcp hook", hooks)
	}
	if !bytes.Contains(out, []byte(`"${tool_input.file_path}"`)) || !bytes.Contains(out, []byte(`"server": "graphlume"`)) {
		t.Errorf("entry missing fields:\n%s", out)
	}
	again, _ := SetHookMCP(out)
	if !bytes.Equal(again, out) {
		t.Error("SetHookMCP is not idempotent")
	}
	back, err := SetHook(out)
	if err != nil {
		t.Fatal(err)
	}
	if hooks, _ = PreToolHooks(back); len(hooks) != 1 || hooks[0].MCP {
		t.Errorf("switching back left %+v, want only the command hook", hooks)
	}
	none, err := RemoveHook(out)
	if err != nil {
		t.Fatal(err)
	}
	if hooks, _ = PreToolHooks(none); len(hooks) != 0 {
		t.Errorf("RemoveHook left %+v", hooks)
	}
}
```
(Add `"bytes"` to the test imports if missing.)

- [ ] **Step 2: Run, expect FAIL**

Run: `go test ./internal/claudeconfig/ -run TestSetHookMCPReplacesTheCommandHook`
Expected: build failure `undefined: SetHookMCP`, `hooks[0].MCP undefined`.

- [ ] **Step 3: Implement** in `internal/claudeconfig/hooks.go`:

1. Constants:
```go
	// HookMCPServer and HookMCPTool are what the mcp_tool form of the hook
	// calls: the server init registers, and the tool serve adds for it.
	HookMCPServer = "graphlume"
	HookMCPTool   = "hook_pre_tool"
```
2. `Hook` gains `MCP bool // an mcp_tool hook calling graphlume's hook_pre_tool`; `Ours()` begins with `if h.MCP { return true }`.
3. `PreToolHooks`: decode each inner hook as `struct{ Type, Command, Server, Tool string }` (json tags `type`, `command`, `server`, `tool`) and append `Hook{Matcher: g.Matcher, MCP: true}` when `Type == "mcp_tool" && Server == HookMCPServer && Tool == HookMCPTool`, else the command hook as today.
4. Split `SetHook`'s insertion into `addEntry(data []byte, entry string) ([]byte, error)` (everything after `entry := ...`), and write:
```go
// hookMCPEntry is the mcp_tool form: each field the router reads, by ${path}
// substitution from the hook input.
func hookMCPEntry() string {
	return fmt.Sprintf(`{"matcher": %q, "hooks": [{"type": "mcp_tool", "server": %q, "tool": %q, "input": {`+
		`"tool_name": "${tool_name}", "cwd": "${cwd}", "session_id": "${session_id}", `+
		`"file_path": "${tool_input.file_path}", "pattern": "${tool_input.pattern}", "path": "${tool_input.path}", `+
		`"command": "${tool_input.command}", "offset": "${tool_input.offset}", "limit": "${tool_input.limit}"}, `+
		`"timeout": %d}]}`, HookMatcher, HookMCPServer, HookMCPTool, HookTimeout)
}

// SetHookMCP returns data with GraphLume's hook in its mcp_tool form and
// without the command form: never both, or every call would be answered twice.
func SetHookMCP(data []byte) ([]byte, error) {
	have, err := PreToolHooks(data)
	if err != nil {
		return nil, err
	}
	for _, h := range have {
		if h.MCP {
			return data, nil
		}
	}
	data, err = RemoveHook(data)
	if err != nil {
		return nil, err
	}
	return addEntry(data, hookMCPEntry())
}
```
   and make `SetHook` remove an mcp form first the same way (if any `have` is `MCP`, `data, err = RemoveHook(data)` before checking for an existing command hook).
5. `removeOneHook`: decode each inner element as the four-field struct and treat it as ours when `(Hook{Command: h.Command}).Ours() || (h.Type == "mcp_tool" && h.Server == HookMCPServer && h.Tool == HookMCPTool)`.
6. `addEntry` with an empty file must produce the same skeleton `SetHook` produces today; the `"server": "graphlume"` spacing in the test matches `fmt`'s `%q` after `"server": `.

`internal/cli/init.go`: add a `--hook` string flag next to `--claude` (`:397`), values `command` (default) and `mcp`, documented as: "with --claude: how the PreToolUse hook runs; mcp asks the running graphlume server instead of starting a process per tool call (needs Claude Code with mcp_tool hooks)". Validate the value. `hook_setup.go` `setupClaudeHook` takes the mode and uses `claudeconfig.SetHookMCP` for `mcp`, `claudeconfig.SetHook` otherwise.

`internal/cli/agentserver.go`: replace Task 35's unconditional `HookPreTool` registration with one conditioned on the project's `.claude/settings.json` holding the mcp hook:
```go
	if b, err := claudeconfig.ReadFile(filepath.Join(cfg.RepoRoot, ".claude", "settings.json")); err == nil {
		if hooks, err := claudeconfig.PreToolHooks(b); err == nil {
			for _, h := range hooks {
				if h.MCP {
					hashes := hashcache.New(4096)
					deps.HookPreTool = func(ctx stdctx.Context, in hookrouter.Input) []byte {
						return decidePreTool(ctx, g, in, hashes)
					}
					break
				}
			}
		}
	}
```
(also check `.claude/settings.local.json` the same way if `setupClaudeHook` can write there; read `hook_setup.go` to see which file it edits.)

- [ ] **Step 4: Run, expect PASS**

Run: `go test -race ./internal/claudeconfig/ -v && go test -race ./internal/cli/ -run 'Init|Hook' -v`
Expected: `--- PASS`, including the existing `SetHook`/`RemoveHook` tests unchanged.

- [ ] **Step 5: Full checks**

Run: `go vet ./... && go test -race ./internal/claudeconfig/... ./internal/cli/...`
Expected: `ok`.

- [ ] **Step 6: Commit**

```bash
git add internal/claudeconfig/ internal/cli/
git commit -m "init: --claude --hook=mcp answers the PreToolUse hook from the running server instead of a process per call"
```

---

## After the last task

- [ ] `go build ./... && go test -race ./...` and `golangci-lint run` pass; `scripts/ci-local.sh --quick` passes.
- [ ] `GOOS=windows GOARCH=amd64 go build ./... && GOOS=windows GOARCH=amd64 go vet ./internal/lockfile/ ./internal/lease/ ./internal/ticket/ ./internal/governor/ ./internal/acquire/fs/ ./internal/hashcache/`.
- [ ] `scripts/bench/inittrace.sh` prints `PASS`.
- [ ] Ask before running the CI `windows` job (`inputs.windows` in `.github/workflows/ci.yml`): it runs on origin, and nothing in this plan pushes.
