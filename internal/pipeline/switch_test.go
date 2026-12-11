package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// switchRepo is a harness whose tree is a git repository with two branches:
// main holds the tree it was built from, away the same tree changed.
type switchRepo struct {
	*harness
	main, away string // commits
}

// git runs git in the harness's tree and returns its trimmed output.
func (r *switchRepo) git(args ...string) string {
	r.t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false",
		"-c", "init.defaultBranch=main", "-c", "core.autocrlf=false"}, args...)
	out, err := gitexec.Command(context.Background(), r.root, full...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(trimNL(out))
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// newSwitchRepo builds the index from main (stamped at its commit) and
// commits away beside it: away's files are written over main's, and a nil
// body deletes the file. The tree is left on main.
func newSwitchRepo(t testing.TB, main map[string]string, away map[string]*string, opts Options) *switchRepo {
	t.Helper()
	if gitexec.Path() == "" {
		t.Skip("git not installed")
	}
	r := &switchRepo{harness: newHarnessWithOptions(t, main, nil, opts)}
	r.git("init", "-q")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "main")
	r.main = r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "-b", "away")
	for p, body := range away {
		if body == nil {
			r.remove(p)
			continue
		}
		r.write(p, *body)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "away")
	r.away = r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "main")
	if err := r.reg.StampGitRevision(context.Background(), r.runID, r.main); err != nil {
		t.Fatal(err)
	}
	return r
}

// switchOptions is what index passes for a switch, holding the index lock,
// with steps of two files so that a pass resolving per step would show it.
func switchOptions(from, to string) RefreshOptions {
	return RefreshOptions{
		RunningAs: harnessBuild,
		Engine:    oracleEngine(),
		Batch:     2,
		Atomic:    AtomicPass{Files: 200, Budget: time.Minute, LockHeld: func() bool { return true }},
		Switch:    Switch{From: from, To: to},
	}
}

// checkout switches the tree to rev and refreshes the index as a switch from
// the commit it is stamped at, stamping rev after, as index does.
func (r *switchRepo) checkout(branch, from, to string) IncrementalStats {
	r.t.Helper()
	r.git("checkout", "-q", branch)
	st, err := Refresh(context.Background(), r.reg, r.runID, r.walker, switchOptions(from, to))
	if err != nil {
		r.t.Fatal(err)
	}
	if st.Remaining != 0 {
		r.t.Fatalf("switch left %d files", st.Remaining)
	}
	if err := r.reg.StampGitRevision(context.Background(), r.runID, to); err != nil {
		r.t.Fatal(err)
	}
	return st
}

func strp(s string) *string { return &s }

// countResolves counts the passes that resolve while the test runs.
func countResolves(t *testing.T) *int {
	n := new(int)
	resolvePassForTest = func() { *n++ }
	t.Cleanup(func() { resolvePassForTest = nil })
	return n
}

// TestBranchSwitchSingleResolvePass: a switch writes its files in one write
// pass and resolves once at the end, not once per step of files; the same
// change taken by comparing the tree, in steps of two, resolves per step.
func TestBranchSwitchSingleResolvePass(t *testing.T) {
	main := map[string]string{}
	away := map[string]*string{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		main[n+".go"] = "package p\n\nfunc " + n + "() {}\n"
	}
	for _, n := range []string{"a", "b", "c", "d"} {
		away[n+".go"] = strp("package p\n\nfunc " + n + "Away() { f() }\n")
	}
	r := newSwitchRepo(t, main, away, Options{})
	r.fullResolve(false)

	resolves := countResolves(t)
	st := r.checkout("away", r.main, r.away)
	if *resolves != 1 {
		t.Errorf("switch resolved %d times, want once", *resolves)
	}
	if st.Modified != 4 || st.Added+st.Deleted != 0 {
		t.Errorf("switch applied %+v, want 4 modified", st)
	}
	if st.Examined != 4 {
		t.Errorf("switch examined %d files, want only the 4 git names", st.Examined)
	}

	// Back to main without naming the switch: compared file by file and,
	// past the atomic step, resolved per step.
	*resolves = 0
	r.git("checkout", "-q", "main")
	o := switchOptions("", "")
	o.Atomic = AtomicPass{}
	if _, err := Refresh(context.Background(), r.reg, r.runID, r.walker, o); err != nil {
		t.Fatal(err)
	}
	if *resolves < 2 {
		t.Errorf("stepped refresh resolved %d times; the control should resolve per step", *resolves)
	}
}

// TestBranchSwitchKeepsIncomingEdges: an unchanged file's call into a file the
// switch replaces is still there after the switch, and after the switch back.
func TestBranchSwitchKeepsIncomingEdges(t *testing.T) {
	main := map[string]string{
		"caller.go": "package p\n\nfunc Caller() { Target() }\n",
		"target.go": "package p\n\nfunc Target() {}\n",
		"other.go":  "package p\n\nfunc Other() {}\n",
	}
	away := map[string]*string{
		"target.go": strp("package p\n\n// Target moved down.\n\n\nfunc Target() { Other() }\n"),
		"other.go":  strp("package p\n\nfunc Other() {}\n\nfunc More() {}\n"),
	}
	r := newSwitchRepo(t, main, away, Options{})
	r.fullResolve(false)
	if !hasCallFrom(r.edgesInto("Target"), "Caller") {
		t.Fatal("full build has no Caller -> Target edge")
	}
	r.checkout("away", r.main, r.away)
	if !hasCallFrom(r.edgesInto("Target"), "Caller") {
		t.Errorf("after the switch Caller -> Target is gone: %v", r.edgesInto("Target"))
	}
	if !hasCallFrom(r.edgesInto("Other"), "Target") {
		t.Errorf("after the switch Target -> Other is missing: %v", r.edgesInto("Other"))
	}
	r.checkout("main", r.away, r.main)
	if !hasCallFrom(r.edgesInto("Target"), "Caller") {
		t.Errorf("after the switch back Caller -> Target is gone: %v", r.edgesInto("Target"))
	}
}

func hasCallFrom(rows []edgeRow, src string) bool {
	for _, r := range rows {
		if r.src == src {
			return true
		}
	}
	return false
}

// TestBranchSwitchMatchesRebuild: the index a switch leaves answers as a full
// build of the branch does, there and back, with files added, deleted and
// changed, and an untracked file git status names.
func TestBranchSwitchMatchesRebuild(t *testing.T) {
	main := map[string]string{
		"a/a.go":    "package a\n\nimport \"m/b\"\n\nfunc A() { b.B() }\n",
		"b/b.go":    "package b\n\nfunc B() { helper() }\n\nfunc helper() {}\n",
		"b/gone.go": "package b\n\nfunc Gone() { B() }\n",
		"c/c.py":    "def c():\n    return d()\n\ndef d():\n    return 1\n",
		"go.mod":    "module m\n\ngo 1.22\n",
	}
	away := map[string]*string{
		"b/b.go":    strp("package b\n\nfunc B() {}\n\nfunc B2() { B() }\n"),
		"b/gone.go": nil,
		"b/new.go":  strp("package b\n\nfunc New() { B2() }\n"),
		"c/c.py":    strp("def c():\n    return 2\n"),
	}
	r := newSwitchRepo(t, main, away, Options{})
	r.fullResolve(false)
	awayTree := map[string]string{}
	for p, b := range main {
		awayTree[p] = b
	}
	for p, b := range away {
		if b == nil {
			delete(awayTree, p)
		} else {
			awayTree[p] = *b
		}
	}
	opts := registry.OracleOptions{}

	r.checkout("away", r.main, r.away)
	compareOracle(t, "switch/away", r.harness, oracleFull(t, awayTree, false), opts)

	r.checkout("main", r.away, r.main)
	compareOracle(t, "switch/main", r.harness, oracleFull(t, main, false), opts)

	// A file the working tree holds beyond the commit is taken too.
	r.write("b/extra.go", "package b\n\nfunc Extra() { B() }\n")
	r.git("checkout", "-q", "away")
	r.checkout("away", r.main, r.away)
	withExtra := map[string]string{"b/extra.go": "package b\n\nfunc Extra() { B() }\n"}
	for p, b := range awayTree {
		withExtra[p] = b
	}
	compareOracle(t, "switch/untracked", r.harness, oracleFull(t, withExtra, false), opts)

	// An untracked nested repository git names as one entry, "nested/":
	// its files are taken as a full walk takes them, and no row is left
	// for the directory itself.
	r.write("nested/n.go", "package nested\n\nfunc N() {}\n")
	if out, err := gitexec.Command(context.Background(), filepath.Join(r.root, "nested"), "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init nested: %v\n%s", err, out)
	}
	r.git("checkout", "-q", "main")
	r.checkout("main", r.away, r.main)
	withNested := map[string]string{"nested/n.go": "package nested\n\nfunc N() {}\n", "b/extra.go": withExtra["b/extra.go"]}
	for p, b := range main {
		withNested[p] = b
	}
	compareOracle(t, "switch/nested", r.harness, oracleFull(t, withNested, false), opts)
}

// BenchmarkBranchSwitchBack times a switch back to a branch the index has
// seen, 620 of 3000 Go files changed, with the parse cache holding both
// branches: "switch" is the switch path (git names the files, one write pass,
// one resolve), "compare" the same change found by comparing the tree and
// applied as index applies any change, "rebuild" a full build of the branch
// with the parse cache and its resolve, what a bulk change falls back to.
func BenchmarkBranchSwitchBack(b *testing.B) {
	const files, changed, pkgs = 3000, 620, 60
	main := map[string]string{"go.mod": "module m\n\ngo 1.22\n"}
	away := map[string]*string{}
	for i := range files {
		name := fmt.Sprintf("pkg%d/f%d.go", i%pkgs, i)
		main[name] = fmt.Sprintf("package pkg%d\n\ntype T%d struct{}\n\nfunc (T%d) Run() { helper%d(); helper%d() }\n\nfunc helper%d() {}\n",
			i%pkgs, i, i, i, (i+pkgs)%files, i)
		if i*changed/files != (i+1)*changed/files {
			away[name] = strp(fmt.Sprintf("package pkg%d\n\ntype T%d struct{}\n\nfunc (T%d) Run() { helper%d() }\n\nfunc (T%d) Stop() {}\n\nfunc helper%d() {}\n",
				i%pkgs, i, i, i, i, i))
		}
	}
	cfg := config.Defaults()
	cache := openTestParseCache(b)
	r := newSwitchRepo(b, main, away, Options{ParseCache: cache})
	r.fullResolve(false)
	atomic := AtomicPass{Files: cfg.AtomicPassFiles, Budget: cfg.AtomicPassBudgetDuration(), LockHeld: func() bool { return true }}
	refresh := func(from, to string, sw bool) IncrementalStats {
		o := RefreshOptions{RunningAs: harnessBuild, ParseCache: cache, Atomic: atomic, Engine: oracleEngine()}
		if sw {
			o.Switch = Switch{From: from, To: to}
		}
		st, err := Refresh(context.Background(), r.reg, r.runID, r.walker, o)
		if err != nil {
			b.Fatal(err)
		}
		if err := r.reg.StampGitRevision(context.Background(), r.runID, to); err != nil {
			b.Fatal(err)
		}
		return st
	}
	go2 := func(branch, from, to string, sw bool) IncrementalStats {
		r.git("checkout", "-q", branch)
		return refresh(from, to, sw)
	}
	go2("away", r.main, r.away, true) // the cache now holds both branches
	go2("main", r.away, r.main, true)

	for _, sw := range []bool{true, false} {
		name := "compare"
		if sw {
			name = "switch"
		}
		b.Run(name, func(b *testing.B) {
			resolves := 0
			resolvePassForTest = func() { resolves++ }
			defer func() { resolvePassForTest = nil }()
			for range b.N {
				b.StopTimer()
				go2("away", r.main, r.away, true)
				r.git("checkout", "-q", "main")
				b.StartTimer()
				st := refresh(r.away, r.main, sw)
				if st.Modified != changed || st.FilesFromCache != changed {
					b.Fatalf("switch back applied %d, %d from the cache; want %d", st.Modified, st.FilesFromCache, changed)
				}
			}
			// Both legs of each round resolve; the timed one is half.
			b.ReportMetric(float64(resolves)/float64(2*b.N), "resolves/op")
		})
	}
	b.Run("rebuild", func(b *testing.B) {
		ctx := context.Background()
		for range b.N {
			b.StopTimer()
			dir := b.TempDir()
			b.StartTimer()
			db, err := store.Open(ctx, store.Options{Path: filepath.Join(dir, "index.db")})
			if err != nil {
				b.Fatal(err)
			}
			if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
				b.Fatal(err)
			}
			reg := registry.New(db, registry.WithProducerVersion(harnessBuild))
			// As index rebuilds over an index in use: the triggers are set
			// aside during the load and restored after it.
			if _, err := reg.DeferTriggers(ctx); err != nil {
				b.Fatal(err)
			}
			run, err := reg.BeginRun(ctx, "fast", "")
			if err != nil {
				b.Fatal(err)
			}
			w, err := reg.NewWriter(ctx, run.ID)
			if err != nil {
				b.Fatal(err)
			}
			sink := NewRegistrySink(w)
			if _, err := NewRunner(r.walker, Options{ParseCache: cache}).Run(ctx, sink); err != nil {
				b.Fatal(err)
			}
			if err := sink.Flush(ctx); err != nil {
				b.Fatal(err)
			}
			if err := w.Close(); err != nil {
				b.Fatal(err)
			}
			if _, err := reg.RestoreDeferred(ctx); err != nil {
				b.Fatal(err)
			}
			if err := reg.CommitRun(ctx, run.ID); err != nil {
				b.Fatal(err)
			}
			if _, err := Resolve(ctx, reg, run.ID, ResolveOptions{}); err != nil {
				b.Fatal(err)
			}
			if _, err := reg.BindTableAccesses(ctx, run.ID); err != nil {
				b.Fatal(err)
			}
			if _, err := reg.BindConfigUsages(ctx, run.ID); err != nil {
				b.Fatal(err)
			}
			if err := reg.RefreshRunStats(ctx, run.ID); err != nil {
				b.Fatal(err)
			}
			b.StopTimer()
			_ = db.Close()
			_ = os.RemoveAll(dir)
			b.StartTimer()
		}
	})
}

// TestBranchSwitchOverrunSlices: a switch whose write pass runs past twice
// its budget commits what it wrote, resolved, and applies the rest in slices,
// leaving the index a full build of the branch would.
func TestBranchSwitchOverrunSlices(t *testing.T) {
	main := map[string]string{}
	away := map[string]*string{}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		main[n+".go"] = "package p\n\nfunc " + n + "() {}\n"
		away[n+".go"] = strp("package p\n\nfunc " + n + "Away() { e" + "Away() }\n")
	}
	r := newSwitchRepo(t, main, away, Options{})
	r.fullResolve(false)
	awayTree := map[string]string{}
	for p, b := range away {
		awayTree[p] = *b
	}
	r.git("checkout", "-q", "away")
	o := switchOptions(r.main, r.away)
	o.Atomic.Budget = time.Nanosecond
	st, err := Refresh(context.Background(), r.reg, r.runID, r.walker, o)
	if err != nil {
		t.Fatal(err)
	}
	if st.Remaining != 0 || st.Modified != 5 {
		t.Fatalf("overrun switch applied %+v, want all 5 files", st)
	}
	if n, err := r.reg.PendingChangeCount(context.Background(), r.runID); err != nil || n != 0 {
		t.Errorf("pending after the switch = %d, %v; want 0", n, err)
	}
	compareOracle(t, "switch/overrun", r.harness, oracleFull(t, awayTree, false), registry.OracleOptions{})
}

// TestCachedSwitchStaysIncremental: a switch the bulk check would send to a
// rebuild is applied in place when the parse cache holds its files and it is
// under the switch threshold (one in switchBulkShare files); a switch to
// unseen content, or with no cache, is still a bulk change.
func TestCachedSwitchStaysIncremental(t *testing.T) {
	main := map[string]string{}
	away := map[string]*string{}
	for i := range 40 {
		name := fmt.Sprintf("f%d.go", i)
		main[name] = fmt.Sprintf("package p\n\nfunc F%d() {}\n", i)
		if i < 4 {
			away[name] = strp(fmt.Sprintf("package p\n\nfunc F%dAway() {}\n", i))
		}
	}
	cache := openTestParseCache(t)
	r := newSwitchRepo(t, main, away, Options{ParseCache: cache})
	r.fullResolve(false)
	opts := func(from, to string, c ParseCache) RefreshOptions {
		o := switchOptions(from, to)
		o.ParseCache, o.BulkMin = c, 3
		return o
	}
	ctx := context.Background()

	// Away is content the cache has not seen: a bulk change.
	r.git("checkout", "-q", "away")
	var bulk *ErrBulkChange
	if _, err := Refresh(ctx, r.reg, r.runID, r.walker, opts(r.main, r.away, cache)); !errors.As(err, &bulk) {
		t.Fatalf("switch to unseen content: err = %v, want a bulk change", err)
	}
	// Applied without the check (the caller would rebuild), so the cache
	// holds both branches.
	o := opts(r.main, r.away, cache)
	o.BulkMin = 0
	if _, err := Refresh(ctx, r.reg, r.runID, r.walker, o); err != nil {
		t.Fatal(err)
	}
	if err := r.reg.StampGitRevision(ctx, r.runID, r.away); err != nil {
		t.Fatal(err)
	}

	// Back to main, every file cached: in place.
	r.git("checkout", "-q", "main")
	st, err := Refresh(ctx, r.reg, r.runID, r.walker, opts(r.away, r.main, cache))
	if err != nil {
		t.Fatalf("cached switch back: %v, want an in-place update", err)
	}
	if st.Modified != 4 || st.FilesFromCache != 4 {
		t.Errorf("switch back applied %+v, want 4 modified, 4 from the cache", st)
	}
	if err := r.reg.StampGitRevision(ctx, r.runID, r.main); err != nil {
		t.Fatal(err)
	}

	// The same switch without the cache: a bulk change.
	r.git("checkout", "-q", "away")
	if _, err := Refresh(ctx, r.reg, r.runID, r.walker, opts(r.main, r.away, nil)); !errors.As(err, &bulk) {
		t.Errorf("uncached switch: err = %v, want a bulk change", err)
	}

	// The raised threshold is one in switchBulkShare of the run's files,
	// never below the ordinary one.
	o = RefreshOptions{BulkMin: 3, BulkShare: 20}
	if got := o.switchThreshold(16); got != 4 {
		t.Errorf("switchThreshold(16) = %d, want 4", got)
	}
	if got := o.switchThreshold(8); got != 3 {
		t.Errorf("switchThreshold(8) = %d, want 3 (the ordinary threshold)", got)
	}
	if got := (RefreshOptions{}).switchThreshold(3000); got != 0 {
		t.Errorf("switchThreshold with the check off = %d, want 0", got)
	}
}

// TestBranchSwitchNestedRepository: a directory git names as one entry (an
// untracked nested repository, "nested/") is not taken as a file change: the
// switch falls back to comparing the tree, which takes the files inside it.
func TestBranchSwitchNestedRepository(t *testing.T) {
	main := map[string]string{
		"a.go":   "package p\n\nfunc A() { B() }\n",
		"b.go":   "package p\n\nfunc B() {}\n",
		"go.mod": "module m\n\ngo 1.22\n",
	}
	away := map[string]*string{"b.go": strp("package p\n\nfunc B() { C() }\n\nfunc C() {}\n")}
	r := newSwitchRepo(t, main, away, Options{})
	r.fullResolve(false)

	r.write("nested/n.go", "package nested\n\nfunc N() {}\n")
	if out, err := gitexec.Command(context.Background(), filepath.Join(r.root, "nested"), "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init nested: %v\n%s", err, out)
	}
	changes, _, ok, err := switchChanges(context.Background(), r.reg, r.runID, r.walker, Switch{From: r.main, To: r.away})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Path == "nested" || c.Path == "nested/" {
			t.Errorf("switch listed the directory %q as a file change (ok=%v)", c.Path, ok)
		}
	}
	if ok {
		t.Error("switch taken from git with a directory among the names; the tree must be compared")
	}
}

// TestBranchSwitchRevisionNotOption: a stamped revision that reads as an
// option is never handed to git as one; the switch falls back.
func TestBranchSwitchRevisionNotOption(t *testing.T) {
	r := newSwitchRepo(t, map[string]string{"a.go": "package p\n\nfunc A() {}\n"},
		map[string]*string{"a.go": strp("package p\n\nfunc A2() {}\n")}, Options{})
	out := filepath.Join(t.TempDir(), "written")
	from := "--output=" + out
	if err := r.reg.StampGitRevision(context.Background(), r.runID, from); err != nil {
		t.Fatal(err)
	}
	_, _, ok, err := switchChanges(context.Background(), r.reg, r.runID, r.walker, Switch{From: from, To: r.away})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("switch taken from git with an option for a revision")
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("git read the revision as an option and wrote %s (stat: %v)", out, err)
	}
}

// changeFor is the change switchChanges lists for p, and whether it lists one.
func changeFor(changes []FileChange, p string) (FileChange, bool) {
	for _, c := range changes {
		if c.Path == p {
			return c, true
		}
	}
	return FileChange{}, false
}

// TestBranchSwitchIgnoreFileFallsBack: a switch that changes an ignore,
// attributes or configuration file changes which files the walk takes or how
// it classes them, and git does not name those files: the tree is compared.
func TestBranchSwitchIgnoreFileFallsBack(t *testing.T) {
	for _, name := range []string{".graphlumeignore", ".gitignore", "sub/.gitignore", ".gitattributes", ".graphlume.yml"} {
		t.Run(name, func(t *testing.T) {
			main := map[string]string{
				"a.go":     "package p\n\nfunc A() {}\n",
				"gen/g.go": "package gen\n\nfunc G() {}\n",
			}
			r := newSwitchRepo(t, main, map[string]*string{name: strp("gen/\n")}, Options{})
			_, _, ok, err := switchChanges(context.Background(), r.reg, r.runID, r.walker, Switch{From: r.main, To: r.away})
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				t.Errorf("switch taken from git though it changes %s; the tree must be compared", name)
			}
		})
	}
}

// TestBranchSwitchDeeperIgnore: a file git names that an ignore file below
// the first level leaves out is not taken by the switch, as the walk would
// not take it.
func TestBranchSwitchDeeperIgnore(t *testing.T) {
	main := map[string]string{
		"a.go":                 "package p\n\nfunc A() {}\n",
		"a/b/.graphlumeignore": "x.go\n",
		"a/b/x.go":             "package b\n\nfunc X() {}\n",
	}
	r := newSwitchRepo(t, main, map[string]*string{"a/b/x.go": strp("package b\n\nfunc X2() {}\n")}, Options{})
	changes, _, ok, err := switchChanges(context.Background(), r.reg, r.runID, r.walker, Switch{From: r.main, To: r.away})
	if err != nil {
		t.Fatal(err)
	}
	if c, listed := changeFor(changes, "a/b/x.go"); ok && listed {
		t.Errorf("switch took %s (%s), which a deeper ignore file leaves out", c.Path, c.Kind)
	}
}

// TestBranchSwitchCommitOfIndexedEdits: a commit of edits the index already
// took in changes nothing; the switch lists no file.
func TestBranchSwitchCommitOfIndexedEdits(t *testing.T) {
	main := map[string]string{"a.go": "package p\n\nfunc A() {}\n", "b.go": "package p\n\nfunc B() {}\n"}
	r := newSwitchRepo(t, main, map[string]*string{"b.go": strp("package p\n\nfunc B2() {}\n")}, Options{})
	r.write("a.go", "package p\n\nfunc A() { B() }\n")
	if _, err := Refresh(context.Background(), r.reg, r.runID, r.walker, switchOptions("", "")); err != nil {
		t.Fatal(err)
	}
	r.git("commit", "-q", "-am", "edit")
	head := r.git("rev-parse", "HEAD")
	changes, _, ok, err := switchChanges(context.Background(), r.reg, r.runID, r.walker, Switch{From: r.main, To: head})
	if err != nil {
		t.Fatal(err)
	}
	if !ok || len(changes) != 0 {
		t.Errorf("commit of indexed edits: ok=%v changes=%v, want ok and none", ok, changes)
	}
}

// TestBranchSwitchDiscardedEdit: an edit the index took in and that was then
// discarded, on a file neither commit changes, is found by the switch, so
// back-to-back switches never keep it.
func TestBranchSwitchDiscardedEdit(t *testing.T) {
	main := map[string]string{"a.go": "package p\n\nfunc A() {}\n", "c.go": "package p\n\nfunc C() {}\n"}
	r := newSwitchRepo(t, main, map[string]*string{"a.go": strp("package p\n\nfunc A2() {}\n")}, Options{})
	r.write("c.go", "package p\n\nfunc CEdited() {}\n")
	if _, err := Refresh(context.Background(), r.reg, r.runID, r.walker, switchOptions("", "")); err != nil {
		t.Fatal(err)
	}
	r.git("checkout", "-q", "--", "c.go")
	r.git("checkout", "-q", "away")
	changes, _, ok, err := switchChanges(context.Background(), r.reg, r.runID, r.walker, Switch{From: r.main, To: r.away})
	if err != nil {
		t.Fatal(err)
	}
	if c, listed := changeFor(changes, "c.go"); ok && (!listed || c.Kind != ChangeModified) {
		t.Errorf("switch did not list the discarded edit to c.go: %v", changes)
	}
}
