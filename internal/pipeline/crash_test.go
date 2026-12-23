package pipeline

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/scip"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
	"github.com/sutrakam/graphlume/internal/store"
)

// The crash-recovery harness.
//
// Every write path that commits in more than one step runs in a child process
// (this test binary, TestCrashChild) with GRAPHLUME_CRASHPOINT set. The store's
// measurement connector (store/crashpoint.go) names every write-transaction
// boundary "<site>|<when>", where site is the function that opened the
// transaction or ran the autocommit write and when is pre-commit, post-commit,
// pre-stmt or post-stmt, and ends the process with os.Exit at the n-th
// occurrence of the one it is given: no deferred function runs and the open
// transaction is never committed, as with SIGKILL.
//
// For each scenario the parent:
//  1. runs the child uncrashed and then the recovery command, the result to
//     compare against, and checks that result against a clean build of the
//     same tree (crashClean);
//  2. lists the boundaries the uncrashed child passes;
//  3. for each boundary, at its first and last occurrence: crashes a fresh
//     child there, checks the file (crashInvariants), runs the recovery
//     command in another child (the command a user runs next: index, resolve,
//     scip import), checks the file again with everything settled, and
//     compares the core oracle sections and the registry digest with step 1.
//
// GRAPHLUME_CRASH_TESTS=1 runs it; GRAPHLUME_CRASH_ONLY=<scenario>[,...] limits
// it to some scenarios and GRAPHLUME_CRASH_MATCH=<text> to the boundaries whose
// name contains text. GRAPHLUME_ORACLE_STRICT=1 turns known gaps into failures.

// crashTree is a small two-language repository; crashAfter is it after a
// signature change with its callers.
var (
	crashTree = applyOps(goHistory[0], []equivOp{
		writeOp("java/Base.java", mixTree["java/Base.java"]),
		writeOp("java/I.java", mixTree["java/I.java"]),
		writeOp("java/Impl.java", mixTree["java/Impl.java"]),
	})
	crashAfter = applyOps(crashTree, stepOps(goHistory[0], goHistory[3]))
)

// Environment the parent passes its children.
const (
	envCrashChild = "GRAPHLUME_CRASH_CHILD"
	envCrashDB    = "GRAPHLUME_CRASH_DB"
	envCrashRoot  = "GRAPHLUME_CRASH_ROOT"
	envCrashSCIP  = "GRAPHLUME_CRASH_SCIP" // the .scip file scip-import reads
)

// openAt opens (migrating) the index at dbPath over root as a harness.
func openAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	walker, err := fs.NewWalker(root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, root: root, db: db, reg: registry.New(db, registry.WithProducerVersion(harnessBuild)), walker: walker}
}

// fullIndexAt is `graphlume index` from nothing (it binds before publishing),
// then `graphlume resolve`.
func fullIndexAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	return fullIndexWith(t, dbPath, root, false)
}

// fullIndexWith is fullIndexAt; with flip it publishes under storage.publish:
// flip (the previous revision is removed by ReclaimRetired afterwards, as
// `graphlume index` does), so a crash can land between the flip and the
// reclaim.
//
// It takes the steps cli.runIndex takes, in its order: reclaim what a dead
// run left, set the secondary indexes aside for a first index, load, put them
// back, bind, publish, store the run's figures.
func fullIndexWith(t testing.TB, dbPath, root string, flip bool) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	if _, err := h.reg.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := h.reg.BeginRun(ctx, "fast", "")
	if err != nil {
		t.Fatal(err)
	}
	// As `graphlume index` does: a first index sets indexes and triggers
	// aside, a reindex the triggers only.
	ok, err := h.reg.BulkLoadEligible(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deferObjects := h.reg.DeferTriggers
	if ok {
		deferObjects = h.reg.DeferBulkObjects
	}
	n, err := deferObjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bulk := n > 0
	w, err := h.reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	sink := NewRegistrySink(w)
	if _, err := NewRunner(h.walker, Options{}).Run(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if bulk {
		if _, err := h.reg.RestoreDeferred(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// `graphlume index` binds references on the run nobody can read yet, then
	// publishes it (cli.bindStaging), so a crash while binding leaves the
	// previous revision, or none, current, never a published unbound one.
	if err := h.reg.MarkFileRollupStale(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(ctx, h.reg, run.ID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.reg.BindTableAccesses(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.reg.BindConfigUsages(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	var commitOpts []registry.CommitOption
	if flip {
		commitOpts = append(commitOpts, registry.WithPublishFlip())
	}
	if err := h.reg.CommitRun(ctx, run.ID, commitOpts...); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshRunStats(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if flip {
		for done := false; !done; {
			var err error
			if done, err = h.reg.ReclaimRetired(ctx, time.Second); err != nil {
				t.Fatal(err)
			}
		}
	}
	h.runID = run.ID
	h.fullResolve(false)
	return h
}

// resolveAt is `graphlume resolve --no-scip` at accuracy fast on the committed
// run (cli/resolve.go), with --re-resolve when reset is true: the steps that
// write, in the command's order. BatchSize 1 writes each edge on its own, so a
// crash can land between any two writes of the bind.
func resolveAt(t testing.TB, dbPath, root string, reset bool) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(ctx)
	if err != nil || run == nil {
		t.Fatalf("resolve needs a committed run: %v", err)
	}
	h.runID = run.ID
	defer h.reg.MarkMutated(ctx, run.ID)
	if err := h.reg.MarkFileRollupStale(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if reset {
		if _, _, err := h.reg.ResetHeuristicResolutions(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Resolve(ctx, h.reg, run.ID, ResolveOptions{BatchSize: 1, RepoRoot: root}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.reg.BindTableAccesses(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.reg.BindConfigUsages(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := BindDeclared(ctx, h.reg, run.ID, root); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshRunStats(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return h
}

// refreshAt is `graphlume index` over an existing index (cli.refreshIndex).
func refreshAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	return refreshWith(t, dbPath, root, RefreshOptions{})
}

// refreshWith is refreshAt with the slicing options set: it runs passes until
// one reports nothing remaining, as `watch` and the background refresher do.
func refreshWith(t testing.TB, dbPath, root string, slicing RefreshOptions) *harness {
	t.Helper()
	ctx := context.Background()
	// cli.tryIncremental reclaims a dead run first, as the full path does.
	h := openAt(t, dbPath, root)
	if _, err := h.reg.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := h.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	opts := slicing
	opts.RunningAs, opts.Rehash = harnessBuild, true
	for pass := 0; ; pass++ {
		if pass > 200 {
			t.Fatal("refresh still reports work remaining after 200 passes")
		}
		stats, err := Refresh(ctx, h.reg, h.runID, h.walker, opts)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Remaining == 0 {
			break
		}
	}
	// cli.refreshIndex: what an interrupted flip publish left drains here.
	if _, err := h.reg.ReclaimRetired(ctx, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	return h
}

// slicedRefresh is the refresh the background refresher runs: one file per
// step, one file re-resolved per step, and a budget that ends every pass after
// its first step, so the run's pending set and resolve queue carry the work
// from one pass to the next.
func slicedRefresh(dbPath string) RefreshOptions {
	return RefreshOptions{Batch: 1, ResolveCap: 1, Budget: time.Nanosecond, BacklogDir: filepath.Dir(dbPath)}
}

// recoverAt is what a user runs after a crash: `graphlume index` again, which
// refreshes a committed run or builds one when there is none.
func recoverAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(context.Background())
	if err != nil || run == nil {
		_ = h.db.Close()
		return fullIndexAt(t, dbPath, root)
	}
	_ = h.db.Close()
	return refreshAt(t, dbPath, root)
}

// scipImportAt is `graphlume scip import <file>` (cli/scip.go).
func scipImportAt(t testing.TB, dbPath, root, scipFile string) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	defer h.reg.MarkMutated(ctx, run.ID)
	if err := h.reg.MarkFileRollupStale(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := scipimport.NewImporter(h.reg, run.ID, scip.Options{RepoRoot: root}).Import(ctx, scipFile); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshRunStats(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return h
}

// compilerPassAt is the compiler step of `graphlume resolve`: the indexers run
// (the stand-in on PATH) and their output is streamed into the committed run.
func compilerPassAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	probes := standInRunner{banners: map[string]string{"rust-analyzer": rustAnalyzerBanner, "cargo": cargoBanner}}
	out := RunCompilerIndexers(ctx, h.reg, run.ID, CompilerIndexOptions{Root: root, Config: allowAll(), AllowRepoBuild: true, Runner: probes})
	if out.Err != nil || out.Imported() != 1 {
		t.Fatalf("compiler pass: imported %d, err %v", out.Imported(), out.Err)
	}
	if err := h.reg.RefreshRunStats(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.reg.RefreshFileRollup(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return h
}

// TestCrashChild is the crashing process. It does nothing unless the parent
// set GRAPHLUME_CRASH_CHILD.
func TestCrashChild(t *testing.T) {
	scenario := os.Getenv(envCrashChild)
	if scenario == "" {
		t.Skip("run by TestCrashRecovery")
	}
	dbPath, root := os.Getenv(envCrashDB), os.Getenv(envCrashRoot)
	switch scenario {
	case "full-index":
		fullIndexAt(t, dbPath, root)
	case "reindex-flip":
		fullIndexWith(t, dbPath, root, true)
	case "refresh":
		refreshAt(t, dbPath, root)
	case "refresh-sliced":
		refreshWith(t, dbPath, root, slicedRefresh(dbPath))
	case "resolve":
		resolveAt(t, dbPath, root, false)
	case "re-resolve":
		resolveAt(t, dbPath, root, true)
	case "recover":
		recoverAt(t, dbPath, root)
	case "migrate":
		db, err := store.Open(context.Background(), store.Options{Path: dbPath})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := store.Migrate(context.Background(), db.DB, func() int64 { return 0 }); err != nil {
			t.Fatal(err)
		}
	case "scip-import":
		scipImportAt(t, dbPath, root, os.Getenv(envCrashSCIP))
	case "recover-scip-import":
		_ = recoverAt(t, dbPath, root).db.Close()
		scipImportAt(t, dbPath, root, os.Getenv(envCrashSCIP))
	case "compiler-pass":
		compilerPassAt(t, dbPath, root)
	case "recover-compiler-pass":
		_ = recoverAt(t, dbPath, root).db.Close()
		compilerPassAt(t, dbPath, root)
	default:
		t.Fatalf("unknown scenario %q", scenario)
	}
}

// crashCase is one prepared database and tree, and the environment the
// children run with.
type crashCase struct {
	dbPath, root string
	env          []string
}

// child runs one scenario in a fresh process and returns its exit code.
func child(t *testing.T, scenario string, c crashCase, crashpoint string) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashChild$", "-test.count=1") //nolint:gosec // G204: this test binary
	cmd.Env = append(os.Environ(),
		envCrashChild+"="+scenario, envCrashDB+"="+c.dbPath, envCrashRoot+"="+c.root,
		store.EnvCrashpoint+"="+crashpoint)
	cmd.Env = append(cmd.Env, c.env...)
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ee.ExitCode() != store.CrashExitCode {
			t.Logf("child %s (%s) exited %d:\n%s", scenario, crashpoint, ee.ExitCode(), out)
		}
		return ee.ExitCode()
	default:
		t.Fatalf("child %s: %v\n%s", scenario, err, out)
		return -1
	}
}

type crashScenario struct {
	name string
	// command is the child scenario that crashes; the name when empty.
	command string
	// recovery is the child scenario a user's next command amounts to;
	// "recover" (`graphlume index`) when empty.
	recovery string
	// final is the tree the recovered index must describe.
	final   map[string]string
	prepare func(t *testing.T) crashCase // a fresh database and tree, ready for the scenario
	// clean are the child scenarios that build final from nothing the way
	// the scenario's commands do, for the check that the uncrashed run
	// equals a clean build; nil is a full index.
	clean []string
	// every crashes at every occurrence of a boundary, not only the first and
	// the last (GRAPHLUME_CRASH_EVERY=1 does it for every scenario).
	every bool
}

// indexed is a database holding a full index of tree, and tree on disk.
func indexed(t *testing.T, tree map[string]string) crashCase {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, tree)
	dbPath := filepath.Join(t.TempDir(), "index.db")
	_ = fullIndexAt(t, dbPath, root).db.Close()
	return crashCase{dbPath: dbPath, root: root}
}

// edited is indexed(crashTree) with the tree on disk turned into crashAfter.
func edited(t *testing.T) crashCase {
	t.Helper()
	c := indexed(t, crashTree)
	for p := range crashTree {
		if _, ok := crashAfter[p]; !ok {
			if err := os.Remove(filepath.Join(c.root, filepath.FromSlash(p))); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeTree(t, c.root, crashAfter)
	return c
}

// withCompiler is indexed(restoreFiles) with the stand-in rust-analyzer on
// PATH and its .scip output next to it.
func withCompiler(t *testing.T) crashCase {
	t.Helper()
	c := indexed(t, restoreFiles)
	bins, scratch := t.TempDir(), t.TempDir()
	fixture, logFile := filepath.Join(scratch, "rust.scip"), filepath.Join(scratch, "runs.log")
	writeScip(t, fixture, "rust-analyzer", restoreIndex()...)
	standIn(t, bins, "rust-analyzer", rustAnalyzerBanner, " --output", fixture, logFile)
	if err := os.WriteFile(filepath.Join(bins, "cargo"), []byte("#!/bin/sh\necho "+cargoBanner+"\n"), 0o755); err != nil { //nolint:gosec // G306: a test executable
		t.Fatal(err)
	}
	c.env = []string{"PATH=" + bins, envCrashSCIP + "=" + fixture}
	return c
}

var crashScenarios = []crashScenario{
	{name: "full-index", final: crashTree, prepare: func(t *testing.T) crashCase {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		return crashCase{dbPath: filepath.Join(t.TempDir(), "index.db"), root: root}
	}},
	// A second full index published by flip over an existing revision: the
	// crash points include the one between the flip and the reclaim.
	{name: "reindex-flip", final: crashTree, prepare: func(t *testing.T) crashCase { return indexed(t, crashTree) }},
	{name: "refresh", final: crashAfter, prepare: edited},
	// The sliced refresh: the pending set and the resolve queue carry the
	// work between passes, so a crash lands between slices too.
	{name: "refresh-sliced", final: crashAfter, every: true, prepare: edited},
	// `graphlume resolve` over a committed index: nothing is pending, so only
	// the run-wide passes and the figures write. What a user runs after a
	// crash is the same command again.
	{name: "resolve", recovery: "resolve", final: crashTree,
		prepare: func(t *testing.T) crashCase { return indexed(t, crashTree) }},
	// `graphlume resolve --re-resolve`: every heuristic resolution reset, then
	// bound again one edge per write. After a crash the user runs plain
	// `graphlume resolve`, which must finish what the reset left pending.
	{name: "re-resolve", recovery: "resolve", final: crashTree,
		prepare: func(t *testing.T) crashCase { return indexed(t, crashTree) }},
	// A new index file: every migration is one transaction.
	{name: "migrate", final: crashTree, every: true, prepare: func(t *testing.T) crashCase {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		return crashCase{dbPath: filepath.Join(t.TempDir(), "index.db"), root: root}
	}},
	// An index written at schema v7 (testdata/golden/v7) migrated to the
	// current schema, a migration with data in it, then brought up to date.
	{name: "migrate-v7", command: "migrate", final: goldenV7Tree, every: true, prepare: func(t *testing.T) crashCase {
		root := t.TempDir()
		writeTree(t, root, goldenV7Tree)
		dbPath := filepath.Join(t.TempDir(), "index.db")
		copyGoldenFile(t, filepath.Join(goldenV7Dir, "mixed.db"), dbPath)
		return crashCase{dbPath: dbPath, root: root}
	}},
	// `graphlume scip import`: compiler proof read from a file.
	{name: "scip-import", recovery: "recover-scip-import", final: restoreFiles, prepare: withCompiler,
		clean: []string{"full-index", "scip-import"}},
	// The compiler step of `graphlume resolve`: an indexer run and its output
	// streamed into the run.
	{name: "compiler-pass", recovery: "recover-compiler-pass", final: restoreFiles, prepare: withCompiler,
		clean: []string{"full-index", "compiler-pass"}},
}

func readBoundaries(t *testing.T, path string) (order []string, count map[string]int) {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // G304: a test temp file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	count = map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		b := sc.Text()
		if count[b] == 0 {
			order = append(order, b)
		}
		count[b]++
	}
	return order, count
}

// crashOrphanChecks count rows that must not exist whatever the crash: each
// names what the rows are. The foreign keys catch rows whose parent is gone;
// these also catch rows whose parent is in another run, and the full-text
// tables, which have no foreign keys.
var crashOrphanChecks = []struct{ name, query string }{
	{"edges to a missing symbol or one in another run", `
		SELECT count(*) FROM edges_v e
		 WHERE NOT EXISTS (SELECT 1 FROM symbols s WHERE s.id = e.src_id AND s.index_run_id = e.index_run_id)
		    OR NOT EXISTS (SELECT 1 FROM symbols s WHERE s.id = e.dst_id AND s.index_run_id = e.index_run_id)`},
	{"symbols without a file in their run", `
		SELECT count(*) FROM symbols s
		 WHERE NOT EXISTS (SELECT 1 FROM files f WHERE f.id = s.file_id AND f.index_run_id = s.index_run_id)`},
	{"references without a file in their run", `
		SELECT count(*) FROM symbol_references r
		 WHERE NOT EXISTS (SELECT 1 FROM files f WHERE f.id = r.file_id AND f.index_run_id = r.index_run_id)`},
	{"files_fts rows without files_fts_map", `
		SELECT count(*) FROM files_fts x WHERE NOT EXISTS (SELECT 1 FROM files_fts_map m WHERE m.fts_rowid = x.rowid)`},
	{"files_fts_map rows without files_fts", `
		SELECT count(*) FROM files_fts_map m WHERE NOT EXISTS (SELECT 1 FROM files_fts x WHERE x.rowid = m.fts_rowid)`},
	{"defs_fts rows without a symbol", `
		SELECT count(*) FROM defs_fts d WHERE NOT EXISTS (SELECT 1 FROM symbols s WHERE s.id = d.rowid)`},
	{"file_blobs rows without a file", `
		SELECT count(*) FROM file_blobs x WHERE NOT EXISTS (SELECT 1 FROM files f WHERE f.id = x.file_id)`},
	{"files_fts_map rows without file_blobs", `
		SELECT count(*) FROM files_fts_map m WHERE NOT EXISTS (SELECT 1 FROM file_blobs b WHERE b.file_id = m.file_id)`},
	{"committed runs beyond one", `
		SELECT max(0, count(*) - 1) FROM index_runs WHERE committed = 1`},
}

// crashSettledChecks count rows that must not exist once the next command
// has run to the end: work a pass records for a later one is done, and what a
// dead run left is gone.
var crashSettledChecks = []struct{ name, query string }{
	{"uncommitted runs", `SELECT count(*) FROM index_runs WHERE committed = 0`},
	{"pending changes", `SELECT count(*) FROM pending_changes`},
	{"queued files to re-resolve", `SELECT count(*) FROM resolve_queue`},
	{"owed run-wide passes", `SELECT count(*) FROM resolve_owed WHERE go_types + binders + go_mounts + route_mounts > 0`},
	{"schema objects set aside", `SELECT count(*) FROM deferred_schema`},
	{"staged compiler proof", `SELECT count(*) FROM proof_staging`},
	{"references still pending", `
		SELECT count(*) FROM symbol_references
		 WHERE resolution = 'pending' AND index_run_id IN (SELECT id FROM index_runs WHERE committed = 1)`},
}

// crashCheckGap is the known gap recorded for a check of crashInvariants in
// every crash of a scenario: knownGaps["crash/<scenario>/*/<check>"].
func crashCheckGap(scenario, check string) (string, bool) {
	reason, ok := knownGaps["crash/"+scenario+"/*/"+check]
	return reason, ok && !oracleStrict()
}

// crashInvariants checks the file at dbPath: SQLite's own consistency, the
// foreign keys, the orphan checks, and that stored run figures marked valid
// are the figures the rows give. settled adds crashSettledChecks.
func crashInvariants(t *testing.T, scenario, key, dbPath string, settled bool) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		oracleFail(t, key+"/open", "%v", err)
		return
	}
	defer func() { _ = db.Close() }()
	var ic string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
		oracleFail(t, key+"/integrity", "integrity_check = %q, %v", ic, err)
		return
	}
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'index_runs'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables == 0 {
		return // the crash came before the schema; nothing else to check
	}
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	var fk []string
	for rows.Next() {
		var table, parent string
		var rowid, fkid any
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			t.Fatal(err)
		}
		fk = append(fk, table+"->"+parent)
	}
	_ = rows.Close()
	if len(fk) > 0 {
		oracleFail(t, key+"/foreign-keys", "%d foreign key violations: %v", len(fk), compactList(fk))
	}
	checks := crashOrphanChecks
	if settled {
		checks = append(slices.Clip(checks), crashSettledChecks...)
	}
	for _, c := range checks {
		var n int
		if err := db.QueryRowContext(ctx, c.query).Scan(&n); err != nil {
			if strings.Contains(err.Error(), "no such table") {
				continue // a crash during the migrations: the table comes later
			}
			t.Fatalf("%s: %s: %v", key, c.name, err)
		}
		if n > 0 {
			if reason, ok := crashCheckGap(scenario, c.name); ok {
				t.Logf("KNOWN GAP %s/%s (%s): %d rows", key, c.name, reason, n)
				continue
			}
			oracleFail(t, key+"/"+c.name, "%d rows", n)
		}
	}
	checkRunStats(t, key, db)
}

// compactList counts repeated entries: "edges->symbols x3".
func compactList(xs []string) []string {
	n := map[string]int{}
	var order []string
	for _, x := range xs {
		if n[x] == 0 {
			order = append(order, x)
		}
		n[x]++
	}
	out := make([]string, len(order))
	for i, x := range order {
		out[i] = fmt.Sprintf("%s x%d", x, n[x])
	}
	return out
}

// checkRunStats: a run whose stored figures are marked valid holds the
// figures its rows give now. Computed on a copy (VACUUM INTO), so the check
// never changes the file recovery then runs on.
func checkRunStats(t *testing.T, key string, db *store.DB) {
	t.Helper()
	ctx := context.Background()
	// A crash inside an upgrade leaves an older schema, which this build's
	// queries cannot count on. Recovery finishes the upgrade, and the figures
	// are checked then.
	at, err := store.SchemaVersion(ctx, db.DB)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := store.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	if at < latest {
		return
	}
	var runs []int64
	rows, err := db.QueryContext(ctx, `SELECT index_run_id FROM run_stats WHERE valid = 1 ORDER BY 1`)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return
		}
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, id)
	}
	_ = rows.Close()
	if len(runs) == 0 {
		return
	}
	copyPath := filepath.Join(t.TempDir(), "copy.db")
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, copyPath); err != nil {
		t.Fatal(err)
	}
	cp, err := store.Open(ctx, store.Options{Path: copyPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cp.Close() }()
	reg := registry.New(cp)
	for _, id := range runs {
		stored, counted := runStatRows(t, cp, id)
		// Without its row the run is computed from its rows and not from the
		// per-file shares under test, which a refresh would only sum again.
		if _, err := cp.ExecContext(ctx, `DELETE FROM run_stats WHERE index_run_id = ?`, id); err != nil {
			t.Fatal(err)
		}
		if err := reg.RefreshRunStats(ctx, id); err != nil {
			t.Fatal(err)
		}
		fresh, _ := runStatRows(t, cp, id)
		if !counted {
			// Stored as not counted: no figure to hold against the rows.
			fresh[0] = fresh[0][:strings.LastIndex(fresh[0], "=")+1] + "-1"
		}
		if !slices.Equal(stored, fresh) {
			oracleFail(t, key+"/run-stats", "run %d's stored figures are marked valid and differ from its rows:\n%s",
				id, rowDiff("run_stats", stored, fresh))
		}
	}
}

// runStatRows is the run's stored figures as lines, and whether the count of
// unreferenced definitions is one of them: a refresh from per-file shares
// stores -1 there, and the dead-code scan counts it live.
func runStatRows(t *testing.T, db *store.DB, runID int64) (lines []string, counted bool) {
	t.Helper()
	ctx := context.Background()
	var out []string
	var byCompiler, unreferenced int64
	if err := db.QueryRowContext(ctx, `SELECT by_compiler, unreferenced FROM run_stats WHERE index_run_id = ?`, runID).
		Scan(&byCompiler, &unreferenced); err != nil {
		t.Fatal(err)
	}
	out = append(out, fmt.Sprintf("run by_compiler=%d unreferenced=%d", byCompiler, unreferenced))
	rows, err := db.QueryContext(ctx, `
		SELECT language, files, definitions, relationships, hierarchy, total, resolved, ambiguous, unresolved, ignored, pending
		  FROM run_language_stats WHERE index_run_id = ? ORDER BY language`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var lang string
		var v [10]int64
		if err := rows.Scan(&lang, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9]); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %v", lang, v))
	}
	return out, unreferenced >= 0
}

// crashResult is what a finished index holds, for comparison.
type crashResult struct {
	oracle registry.OracleResult
	digest string
	h      *harness
}

func crashResultAt(t *testing.T, dbPath, root string, opts registry.OracleOptions) (crashResult, bool) {
	t.Helper()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(context.Background())
	if err != nil {
		return crashResult{}, false
	}
	h.runID = run.ID
	digest, err := h.reg.RegistryDigest(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return crashResult{oracle: h.oracle(opts), digest: digest, h: h}, true
}

// crashCompare reports a difference between got and want in the core oracle
// sections, with the rows, or in the registry digest.
func crashCompare(t *testing.T, key, what string, got, want crashResult, opts registry.OracleOptions) {
	t.Helper()
	d := got.oracle.Diff(want.oracle)
	if len(d) == 0 && got.digest == want.digest {
		oraclePass(t, key)
		return
	}
	var b strings.Builder
	for _, s := range d {
		b.WriteString(rowDiff(s, got.h.oracleRows(s, opts), want.h.oracleRows(s, opts)))
	}
	if got.digest != want.digest {
		fmt.Fprintf(&b, "registry digest %s, want %s\n", got.digest, want.digest)
	}
	oracleFail(t, key, "%s: core sections differ %v\n%s", what, d, b.String())
}

func crashOnly() map[string]bool {
	v := os.Getenv("GRAPHLUME_CRASH_ONLY")
	if v == "" {
		return nil
	}
	m := map[string]bool{}
	for _, s := range strings.Split(v, ",") {
		m[strings.TrimSpace(s)] = true
	}
	return m
}

// crashOracleOptions compares the core oracle sections: the derived ones
// (rollups, summaries) are rebuilt by later passes and logged by the oracle
// tests, not here.
func crashOracleOptions() registry.OracleOptions {
	_, derived := registry.OracleSectionNames()
	skip := map[string]bool{}
	for _, s := range derived {
		skip[s] = true
	}
	return registry.OracleOptions{SkipSections: skip}
}

func (sc crashScenario) crashCommand() string {
	if sc.command == "" {
		return sc.name
	}
	return sc.command
}

func (sc crashScenario) recoveryCommand() string {
	if sc.recovery == "" {
		return "recover"
	}
	return sc.recovery
}

// crashWant runs the scenario uncrashed and then its recovery command, checks
// the result, and checks it against a clean build of the same tree. It
// returns the result every crash must recover to.
func crashWant(t *testing.T, sc crashScenario, opts registry.OracleOptions) crashResult {
	t.Helper()
	if sc.name == "scip-import" || sc.name == "compiler-pass" {
		skipWithoutShell(t)
	}
	c := sc.prepare(t)
	if code := child(t, sc.crashCommand(), c, ""); code != 0 {
		t.Fatalf("the uncrashed %s exited %d", sc.name, code)
	}
	if code := child(t, sc.recoveryCommand(), c, ""); code != 0 {
		t.Fatalf("%s after the uncrashed %s exited %d", sc.recoveryCommand(), sc.name, code)
	}
	want, ok := crashResultAt(t, c.dbPath, c.root, opts)
	if !ok {
		t.Fatal("no committed run after the uncrashed run")
	}
	crashInvariants(t, sc.name, "crash/"+sc.name+"/uncrashed", c.dbPath, true)

	// The same tree built from nothing.
	cleanCase := crashCase{dbPath: filepath.Join(t.TempDir(), "clean.db"), root: t.TempDir(), env: c.env}
	writeTree(t, cleanCase.root, sc.final)
	steps := sc.clean
	if steps == nil {
		steps = []string{"full-index"}
	}
	for _, s := range steps {
		if code := child(t, s, cleanCase, ""); code != 0 {
			t.Fatalf("clean build: %s exited %d", s, code)
		}
	}
	clean, ok := crashResultAt(t, cleanCase.dbPath, cleanCase.root, opts)
	if !ok {
		t.Fatal("no committed run after the clean build")
	}
	crashCompare(t, "crash/"+sc.name+"/uncrashed-vs-clean", "the uncrashed run against a clean build", want, clean, opts)
	return want
}

// crashOnce crashes a fresh child of the scenario at the n-th occurrence of
// boundary, checks the file, recovers, checks it again and compares the
// result with want.
func crashOnce(t *testing.T, sc crashScenario, boundary string, n int, want crashResult, opts registry.OracleOptions) {
	t.Helper()
	key := fmt.Sprintf("crash/%s/%s|%d", sc.name, boundary, n)
	c := sc.prepare(t)
	if code := child(t, sc.crashCommand(), c, fmt.Sprintf("%s|%d", boundary, n)); code != store.CrashExitCode {
		t.Errorf("%s: child exited %d, want the crash point's %d", key, code, store.CrashExitCode)
		return
	}
	crashInvariants(t, sc.name, key+"/crashed", c.dbPath, false)
	if code := child(t, sc.recoveryCommand(), c, ""); code != 0 {
		oracleFail(t, key+"/recover", "%s exited %d", sc.recoveryCommand(), code)
		return
	}
	crashInvariants(t, sc.name, key+"/recovered", c.dbPath, true)
	got, ok := crashResultAt(t, c.dbPath, c.root, opts)
	if !ok {
		oracleFail(t, key+"/recover", "no committed run after recovery")
		return
	}
	crashCompare(t, key, "after recovery against the uncrashed run", got, want, opts)
}

func crashScenarioNamed(t *testing.T, name string) crashScenario {
	t.Helper()
	for _, sc := range crashScenarios {
		if sc.name == name {
			return sc
		}
	}
	t.Fatalf("no crash scenario %q", name)
	return crashScenario{}
}

// TestCrashRecoveryKeyBoundaries kills a real process at a few boundaries on
// every run, without GRAPHLUME_CRASH_TESTS: the ones a fix was made for and
// the ones between the steps of a publish.
func TestCrashRecoveryKeyBoundaries(t *testing.T) {
	if testing.Short() {
		t.Skip("crashes child processes")
	}
	opts := crashOracleOptions()
	for _, k := range []struct {
		scenario, boundary string
		n                  int
	}{
		// The files a re-resolution step resets are queued in the same
		// commit; before, a crash here left their references pending.
		{"refresh", "registry.(*Registry).ResetAndQueue|post-commit", 1},
		// `resolve --re-resolve`: after the reset committed, and after the
		// first batch of rebound edges; plain `resolve` finishes both.
		{"re-resolve", "registry.(*Registry).ResetHeuristicResolutions|post-commit", 1},
		{"re-resolve", "registry.(*Registry).AddResolvedEdges|post-commit", 1},
		{"refresh", "registry.(*Registry).AddResolvedEdges|pre-commit", 1},
		// A first index with its secondary indexes set aside.
		{"full-index", "registry.(*Registry).deferObjects|post-commit", 1},
		// A reindex with the statistics triggers set aside: the published
		// revision must come back with its triggers and its figures stale.
		{"reindex-flip", "registry.(*Registry).deferObjects|post-commit", 1},
		{"full-index", "registry.(*Registry).CommitRun|post-commit", 1},
	} {
		t.Run(k.scenario+"/"+k.boundary, func(t *testing.T) {
			t.Parallel()
			sc := crashScenarioNamed(t, k.scenario)
			crashOnce(t, sc, k.boundary, k.n, crashWant(t, sc, opts), opts)
		})
	}
}

func TestCrashRecovery(t *testing.T) {
	if os.Getenv("GRAPHLUME_CRASH_TESTS") != "1" {
		t.Skip("set GRAPHLUME_CRASH_TESTS=1: crashes a child process at every write-transaction boundary")
	}
	opts := crashOracleOptions()
	only := crashOnly()

	for _, sc := range crashScenarios {
		if only != nil && !only[sc.name] {
			continue
		}
		t.Run(sc.name, func(t *testing.T) {
			want := crashWant(t, sc, opts)

			// Its boundaries.
			c := sc.prepare(t)
			list := filepath.Join(t.TempDir(), "boundaries.txt")
			if code := child(t, sc.crashCommand(), c, "list:"+list); code != 0 {
				t.Fatalf("listing boundaries: exit %d", code)
			}
			order, count := readBoundaries(t, list)
			if len(order) == 0 {
				t.Fatal("no write-transaction boundary was passed: the connector is not installed")
			}
			t.Logf("%s passes %d distinct boundaries", sc.name, len(order))
			for _, b := range order {
				t.Logf("  %s x%d", b, count[b])
			}

			match := os.Getenv("GRAPHLUME_CRASH_MATCH")
			for _, b := range order {
				if match != "" && !strings.Contains(b, match) {
					continue
				}
				occurrences := []int{1}
				switch {
				case sc.every || os.Getenv("GRAPHLUME_CRASH_EVERY") == "1":
					for n := 2; n <= count[b]; n++ {
						occurrences = append(occurrences, n)
					}
				case count[b] > 1:
					occurrences = append(occurrences, count[b])
				}
				for _, n := range occurrences {
					t.Run(fmt.Sprintf("%s|%d", b, n), func(t *testing.T) {
						t.Parallel()
						crashOnce(t, sc, b, n, want, opts)
					})
				}
			}
		})
	}
}
