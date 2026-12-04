package pipeline

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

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

// refreshAt is `graphlume index` over an existing index.
func refreshAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	ctx := context.Background()
	h := openAt(t, dbPath, root)
	if _, err := h.reg.ReclaimAbandoned(ctx); err != nil {
		t.Fatal(err)
	}
	run, err := h.reg.CurrentRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.runID = run.ID
	if _, err := Refresh(ctx, h.reg, h.runID, h.walker, RefreshOptions{RunningAs: harnessBuild, Rehash: true}); err != nil {
		t.Fatal(err)
	}
	return h
}

// recoverAt is what a user runs after a crash: `graphlume index` again, which
// refreshes a committed run or builds one when there is none.
func recoverAt(t testing.TB, dbPath, root string) *harness {
	t.Helper()
	h := openAt(t, dbPath, root)
	run, err := h.reg.CurrentRun(context.Background())
	if err != nil || run == nil {
		return fullIndexAt(t, dbPath, root)
	}
	return refreshAt(t, dbPath, root)
}

// TestCrashChild is the crashing process. It does nothing unless the parent
// set GRAPHLUME_CRASH_CHILD.
func TestCrashChild(t *testing.T) {
	scenario := os.Getenv("GRAPHLUME_CRASH_CHILD")
	if scenario == "" {
		t.Skip("run by TestCrashRecovery")
	}
	dbPath, root := os.Getenv("GRAPHLUME_CRASH_DB"), os.Getenv("GRAPHLUME_CRASH_ROOT")
	switch scenario {
	case "full-index":
		fullIndexAt(t, dbPath, root)
	case "reindex-flip":
		fullIndexWith(t, dbPath, root, true)
	case "refresh":
		refreshAt(t, dbPath, root)
	case "recover":
		recoverAt(t, dbPath, root)
	default:
		t.Fatalf("unknown scenario %q", scenario)
	}
}

// child runs one scenario in a fresh process and returns its exit code.
func child(t *testing.T, scenario, dbPath, root, crashpoint string) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashChild$", "-test.count=1") //nolint:gosec // G204: this test binary
	cmd.Env = append(os.Environ(),
		"GRAPHLUME_CRASH_CHILD="+scenario, "GRAPHLUME_CRASH_DB="+dbPath, "GRAPHLUME_CRASH_ROOT="+root,
		store.EnvCrashpoint+"="+crashpoint)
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
	name    string
	prepare func(t *testing.T) (dbPath, root string) // a fresh database and tree, ready for the scenario
}

var crashScenarios = []crashScenario{
	{"full-index", func(t *testing.T) (string, string) {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		return filepath.Join(t.TempDir(), "index.db"), root
	}},
	// A second full index published by flip over an existing revision: the
	// crash points include the one between the flip and the reclaim.
	{"reindex-flip", func(t *testing.T) (string, string) {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		dbPath := filepath.Join(t.TempDir(), "index.db")
		h := fullIndexAt(t, dbPath, root)
		_ = h.db.Close()
		return dbPath, root
	}},
	{"refresh", func(t *testing.T) (string, string) {
		root := t.TempDir()
		writeTree(t, root, crashTree)
		dbPath := filepath.Join(t.TempDir(), "index.db")
		h := fullIndexAt(t, dbPath, root)
		_ = h.db.Close()
		for p := range crashTree {
			if _, ok := crashAfter[p]; !ok {
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); err != nil {
					t.Fatal(err)
				}
			}
		}
		writeTree(t, root, crashAfter)
		return dbPath, root
	}},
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

// checkFile is what must hold of the file whatever the crash: SQLite's own
// consistency, the schema's foreign keys, and one committed run at most.
func checkFile(t *testing.T, key, dbPath string) {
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
	}
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		n++
	}
	_ = rows.Close()
	if n > 0 {
		oracleFail(t, key+"/foreign-keys", "%d foreign key violations", n)
	}
	var committed int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM index_runs WHERE committed = 1`).Scan(&committed); err == nil && committed > 1 {
		oracleFail(t, key+"/runs", "%d committed runs", committed)
	}
}

func TestCrashRecovery(t *testing.T) {
	if os.Getenv("GRAPHLUME_CRASH_TESTS") != "1" {
		t.Skip("set GRAPHLUME_CRASH_TESTS=1: crashes a child process at every write-transaction boundary")
	}
	_, derived := registry.OracleSectionNames()
	skip := map[string]bool{}
	for _, s := range derived {
		skip[s] = true
	}
	opts := registry.OracleOptions{SkipSections: skip}

	for _, sc := range crashScenarios {
		t.Run(sc.name, func(t *testing.T) {
			// The run that never crashed.
			dbPath, root := sc.prepare(t)
			if code := child(t, sc.name, dbPath, root, ""); code != 0 {
				t.Fatalf("the uncrashed %s exited %d", sc.name, code)
			}
			want := recoverAt(t, dbPath, root).oracle(opts)

			// Its boundaries.
			dbPath, root = sc.prepare(t)
			list := filepath.Join(t.TempDir(), "boundaries.txt")
			if code := child(t, sc.name, dbPath, root, "list:"+list); code != 0 {
				t.Fatalf("listing boundaries: exit %d", code)
			}
			order, count := readBoundaries(t, list)
			if len(order) == 0 {
				t.Fatal("no write-transaction boundary was passed: the connector is not installed")
			}
			t.Logf("%s passes %d distinct boundaries", sc.name, len(order))

			for _, b := range order {
				occurrences := []int{1}
				if count[b] > 1 {
					occurrences = append(occurrences, count[b])
				}
				for _, n := range occurrences {
					key := fmt.Sprintf("crash/%s/%s|%d", sc.name, b, n)
					dbPath, root := sc.prepare(t)
					if code := child(t, sc.name, dbPath, root, fmt.Sprintf("%s|%d", b, n)); code != store.CrashExitCode {
						t.Errorf("%s: child exited %d, want the crash point's %d", key, code, store.CrashExitCode)
						continue
					}
					checkFile(t, key, dbPath)
					if code := child(t, "recover", dbPath, root, ""); code != 0 {
						oracleFail(t, key+"/recover", "recovery exited %d", code)
						continue
					}
					got := openAt(t, dbPath, root)
					run, err := got.reg.CurrentRun(context.Background())
					if err != nil {
						oracleFail(t, key+"/recover", "no committed run after recovery: %v", err)
						continue
					}
					got.runID = run.ID
					if d := got.oracle(opts).Diff(want); len(d) > 0 {
						oracleFail(t, key, "after recovery, core sections differ from the uncrashed run: %v", d)
					} else {
						oraclePass(t, key)
					}
				}
			}
		})
	}
}
