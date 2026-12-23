package gotypes

import (
	"context"
	"fmt"
	"go/build"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// run checks root with the cache in dir (or without it when dir is "").
func run(t *testing.T, root, dir string, mod func(*Options)) *Result {
	t.Helper()
	needGoroot(t)
	opts := Options{Root: root, CacheDir: dir, CollectErrors: true, noCache: dir == ""}
	if mod != nil {
		mod(&opts)
	}
	res, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// same fails unless the two results are identical in everything but what a
// cache is allowed to change: timings, memory and the cache's own counters.
func same(t *testing.T, what string, want, got *Result) {
	t.Helper()
	if !reflect.DeepEqual(want.Files, got.Files) {
		t.Fatalf("%s: facts differ: %s", what, firstDifference(want, got))
	}
	if !reflect.DeepEqual(want.Impls, got.Impls) {
		t.Fatalf("%s: implementations differ\nwant %+v\n got %+v", what, want.Impls, got.Impls)
	}
	if !reflect.DeepEqual(want.TypeErrors, got.TypeErrors) {
		t.Fatalf("%s: type errors differ\nwant %+v\n got %+v", what, want.TypeErrors, got.TypeErrors)
	}
	w, g := want.Stats, got.Stats
	for _, s := range []*Stats{&w, &g} {
		s.Elapsed, s.DepTime, s.PeakHeapMB = 0, 0, 0
		s.CacheHits, s.CacheWrites, s.CacheRejected, s.CacheEvicted = 0, 0, 0, 0
	}
	if !reflect.DeepEqual(w, g) {
		t.Fatalf("%s: stats differ\nwant %+v\n got %+v", what, w, g)
	}
}

var proj = filepath.Join("testdata", "proj")

func TestExportCacheColdWarmAndUncachedAgree(t *testing.T) {
	dir := t.TempDir()
	off := run(t, proj, "", nil)
	cold := run(t, proj, dir, nil)
	warm := run(t, proj, dir, nil)
	if cold.Stats.CacheWrites == 0 {
		t.Fatalf("cold run wrote nothing: %+v", cold.Stats)
	}
	if warm.Stats.CacheHits == 0 || warm.Stats.CacheWrites != 0 {
		t.Fatalf("warm run did not read the cache: hits=%d writes=%d", warm.Stats.CacheHits, warm.Stats.CacheWrites)
	}
	same(t, "cold vs uncached", off, cold)
	same(t, "warm vs uncached", off, warm)
}

// The cache must give the same answer under an overlay, which the capability
// dry run uses, and the overlay's own change must show through.
func TestExportCacheAgreesUnderOverlay(t *testing.T) {
	dir := t.TempDir()
	run(t, proj, dir, nil)
	src, err := os.ReadFile(filepath.Join(proj, "util", "util.go"))
	if err != nil {
		t.Fatal(err)
	}
	patched := []byte(strings.Replace(string(src), "package util", "package util\n\nvar overlayOnly int = \"x\"", 1))
	mod := func(o *Options) { o.Overlay = map[string][]byte{"util/util.go": patched} }
	off := run(t, proj, "", mod)
	warm := run(t, proj, dir, mod)
	if len(off.TypeErrors) == 0 {
		t.Fatal("the overlay's type error was not reported; the test proves nothing")
	}
	same(t, "overlay", off, warm)
}

func TestExportCacheIsKeyedByPlatform(t *testing.T) {
	dir := t.TempDir()
	for _, goos := range []string{"linux", "windows", "linux", "darwin"} {
		mod := func(o *Options) { o.ctxOverride = func(c *build.Context) { c.GOOS = goos } }
		same(t, goos, run(t, proj, "", mod), run(t, proj, dir, mod))
	}
}

// A dependency with a build-tagged declaration: the type error appears only
// under the tag, so a cache that ignored tags would show the wrong one.
func tagTree(t *testing.T) (root, modcache string) {
	t.Helper()
	modcache = t.TempDir()
	writeTree(t, modcache, map[string]string{
		"example.org/dep@v1.0.0/dep.go":     "package dep\n\nfunc F() int { return 0 }\n",
		"example.org/dep@v1.0.0/dep_tag.go": "//go:build gtxtag\n\npackage dep\n\nfunc G() string { return \"\" }\n",
		"example.org/dep@v1.0.0/dep_ntg.go": "//go:build !gtxtag\n\npackage dep\n\nfunc G() int { return 0 }\n",
		"example.org/dep@v2.0.0/dep.go":     "package dep\n\nfunc F() string { return \"\" }\n",
		"example.org/dep@v2.0.0/dep_tag.go": "//go:build gtxtag\n\npackage dep\n\nfunc G() string { return \"\" }\n",
		"example.org/dep@v2.0.0/dep_ntg.go": "//go:build !gtxtag\n\npackage dep\n\nfunc G() int { return 0 }\n",
	})
	root = t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":     "module example.com/app\n\ngo 1.22\n\nrequire example.org/dep v1.0.0\n",
		"app/app.go": "package app\n\nimport \"example.org/dep\"\n\nvar A int = dep.F()\n\nvar B int = dep.G()\n",
	})
	return root, modcache
}

func envOf(modcache string) func(*Options) {
	return func(o *Options) {
		o.Env = func(k string) string {
			if k == "GOMODCACHE" {
				return modcache
			}
			return os.Getenv(k)
		}
	}
}

func TestExportCacheIsKeyedByBuildTags(t *testing.T) {
	root, mc := tagTree(t)
	dir := t.TempDir()
	plain := func(o *Options) { envOf(mc)(o) }
	tagged := func(o *Options) {
		envOf(mc)(o)
		o.ctxOverride = func(c *build.Context) { c.BuildTags = append(append([]string(nil), c.BuildTags...), "gtxtag") }
	}
	offPlain, offTag := run(t, root, "", plain), run(t, root, "", tagged)
	if reflect.DeepEqual(offPlain.TypeErrors, offTag.TypeErrors) {
		t.Fatalf("the tag does not change the errors; the test proves nothing: %+v", offPlain.TypeErrors)
	}
	// Warm the cache under one tag set, then ask under the other, twice.
	for i := 0; i < 2; i++ {
		same(t, "plain", offPlain, run(t, root, dir, plain))
		same(t, "tagged", offTag, run(t, root, dir, tagged))
	}
}

func TestExportCacheIsKeyedByCgo(t *testing.T) {
	root, mc := tagTree(t)
	dir := t.TempDir()
	cgo := func(o *Options) {
		envOf(mc)(o)
		o.ctxOverride = func(c *build.Context) { c.CgoEnabled = true }
	}
	plain := envOf(mc)
	run(t, root, dir, plain)
	same(t, "cgo", run(t, root, "", cgo), run(t, root, dir, cgo))
	// The two settings used different keys: nothing was shared between them.
	if hits := run(t, root, dir, cgo).Stats.CacheHits; hits == 0 {
		t.Fatal("the second run under the same setting read nothing")
	}
}

func TestExportCacheNoticesAChangedDependencyVersion(t *testing.T) {
	root, mc := tagTree(t)
	dir := t.TempDir()
	mod := envOf(mc)
	v1off := run(t, root, "", mod)
	same(t, "v1", v1off, run(t, root, dir, mod))
	same(t, "v1 warm", v1off, run(t, root, dir, mod))

	writeTree(t, root, map[string]string{"go.mod": "module example.com/app\n\ngo 1.22\n\nrequire example.org/dep v2.0.0\n"})
	v2off := run(t, root, "", mod)
	if reflect.DeepEqual(v1off.TypeErrors, v2off.TypeErrors) {
		t.Fatal("the versions give the same errors; the test proves nothing")
	}
	same(t, "v2", v2off, run(t, root, dir, mod))
}

func TestExportCacheNoticesAnEditedDependencyFile(t *testing.T) {
	root, mc := tagTree(t)
	dir := t.TempDir()
	mod := envOf(mc)
	run(t, root, dir, mod)
	// Same module, same version, same path: only the bytes change.
	writeTree(t, mc, map[string]string{"example.org/dep@v1.0.0/dep.go": "package dep\n\nfunc F() string { return \"\" }\n"})
	same(t, "edited", run(t, root, "", mod), run(t, root, dir, mod))
}

// A dependency of a dependency changes; the dependency's own files do not.
func TestExportCacheNoticesAChangeBelowADependency(t *testing.T) {
	mc := t.TempDir()
	writeTree(t, mc, map[string]string{
		"example.org/top@v1.0.0/top.go":   "package top\n\nimport \"example.org/low\"\n\ntype T = low.L\n\nfunc Mk() T { return nil }\n",
		"example.org/low@v1.0.0/low.go":   "package low\n\ntype L = *int\n",
		"example.org/low@v1.0.0/other.go": "package low\n",
	})
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":     "module example.com/app\n\ngo 1.22\n\nrequire (\n\texample.org/top v1.0.0\n\texample.org/low v1.0.0\n)\n",
		"app/app.go": "package app\n\nimport \"example.org/top\"\n\nvar A *int = top.Mk()\n",
	})
	dir := t.TempDir()
	mod := envOf(mc)
	same(t, "before", run(t, root, "", mod), run(t, root, dir, mod))
	writeTree(t, mc, map[string]string{"example.org/low@v1.0.0/low.go": "package low\n\ntype L = *string\n"})
	off := run(t, root, "", mod)
	if len(off.TypeErrors) == 0 {
		t.Fatal("the change below gives no error; the test proves nothing")
	}
	same(t, "after", off, run(t, root, dir, mod))
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".gtx") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestExportCacheNeverTrustsADamagedEntry(t *testing.T) {
	damage := map[string]func([]byte) []byte{
		"truncated":      func(b []byte) []byte { return b[:len(b)/2] },
		"empty":          func([]byte) []byte { return nil },
		"garbage":        func([]byte) []byte { return []byte("not an entry at all") },
		"flipped byte":   func(b []byte) []byte { c := append([]byte(nil), b...); c[len(c)-3] ^= 0xff; return c },
		"header only":    func(b []byte) []byte { return b[:strings.IndexByte(string(b), '\n')+1] },
		"payload only":   func(b []byte) []byte { return b[strings.IndexByte(string(b), '\n')+1:] },
		"extra trailing": func(b []byte) []byte { return append(append([]byte(nil), b...), 'x') },
	}
	for name, f := range damage {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			off := run(t, proj, "", nil)
			run(t, proj, dir, nil)
			files := entries(t, dir)
			if len(files) == 0 {
				t.Fatal("nothing was cached")
			}
			for _, p := range files {
				b, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, f(b), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := run(t, proj, dir, nil)
			same(t, "damaged", off, got)
			if got.Stats.CacheRejected == 0 {
				t.Fatalf("damage went unnoticed: %+v", got.Stats)
			}
			if got.Stats.CacheHits != 0 {
				t.Fatalf("a damaged entry was used: %d hits", got.Stats.CacheHits)
			}
			// The rebuild repaired the cache.
			again := run(t, proj, dir, nil)
			same(t, "repaired", off, again)
			if again.Stats.CacheRejected != 0 || again.Stats.CacheHits == 0 {
				t.Fatalf("the cache was not rebuilt: %+v", again.Stats)
			}
		})
	}
}

// An entry copied to the name of another key is refused: names are not trusted.
func TestExportCacheRefusesAnEntryUnderTheWrongKey(t *testing.T) {
	dir := t.TempDir()
	off := run(t, proj, "", nil)
	run(t, proj, dir, nil)
	files := entries(t, dir)
	if len(files) < 2 {
		t.Skip("need two entries")
	}
	a, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[1], a, 0o600); err != nil {
		t.Fatal(err)
	}
	got := run(t, proj, dir, nil)
	same(t, "swapped", off, got)
	if got.Stats.CacheRejected == 0 {
		t.Fatal("a misplaced entry was accepted")
	}
}

func TestExportCacheFallsBackWhenTheDirectoryIsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced here")
	}
	off := run(t, proj, "", nil)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	got := run(t, proj, dir, nil)
	same(t, "read-only", off, got)
	if got.Stats.CacheWrites != 0 || got.Stats.CacheHits != 0 {
		t.Fatalf("a read-only cache was used: %+v", got.Stats)
	}
}

func TestExportCacheFallsBackWhenTheDirectoryIsAFile(t *testing.T) {
	off := run(t, proj, "", nil)
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	same(t, "not a directory", off, run(t, proj, f, nil))
	same(t, "below a file", off, run(t, proj, filepath.Join(f, "sub"), nil))
}

// Entries a reader can still open after a read-only directory was once
// written: the read side works without the write side.
func TestExportCacheReadsFromAReadOnlyWarmDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced here")
	}
	dir := t.TempDir()
	off := run(t, proj, "", nil)
	run(t, proj, dir, nil)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o500)
		}
		return nil
	})
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
	got := run(t, proj, dir, nil)
	same(t, "warm read-only", off, got)
	if got.Stats.CacheHits == 0 {
		t.Fatal("a readable cache was not used")
	}
}

func TestExportCacheConcurrentWritersInOneProcess(t *testing.T) {
	needGoroot(t)
	dir := t.TempDir()
	off := run(t, proj, "", nil)
	const n = 6
	res := make([]*Result, n)
	var wg sync.WaitGroup
	for i := range res {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := Check(context.Background(), Options{Root: proj, CacheDir: dir, CollectErrors: true})
			if err != nil {
				t.Error(err)
				return
			}
			res[i] = r
		}()
	}
	wg.Wait()
	for i, r := range res {
		if r == nil {
			t.Fatalf("run %d failed", i)
		}
		same(t, fmt.Sprintf("writer %d", i), off, r)
		if r.Stats.CacheRejected != 0 {
			t.Fatalf("writer %d saw a torn entry", i)
		}
	}
	warm := run(t, proj, dir, nil)
	same(t, "after the writers", off, warm)
	if warm.Stats.CacheRejected != 0 || warm.Stats.CacheHits == 0 {
		t.Fatalf("the cache the writers left is not whole: %+v", warm.Stats)
	}
	assertNoTemp(t, dir)
}

func assertNoTemp(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), ".gtx-") {
			t.Errorf("a temporary file was left behind: %s", p)
		}
		return nil
	})
}

// Separate processes, each writing the same keys at once.
func TestExportCacheConcurrentWritersAcrossProcesses(t *testing.T) {
	needGoroot(t)
	if os.Getenv("GTX_TEST_CHILD_DIR") != "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	abs, _ := filepath.Abs(proj)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(exe, "-test.run=^TestExportCacheChildProcess$", "-test.count=1")
			cmd.Env = append(os.Environ(), "GTX_TEST_CHILD_DIR="+dir, "GTX_TEST_CHILD_ROOT="+abs)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("child: %v\n%s", err, out)
			}
		}()
	}
	wg.Wait()
	off := run(t, proj, "", nil)
	warm := run(t, proj, dir, nil)
	same(t, "after the processes", off, warm)
	if warm.Stats.CacheRejected != 0 || warm.Stats.CacheHits == 0 {
		t.Fatalf("the cache the processes left is not whole: %+v", warm.Stats)
	}
	assertNoTemp(t, dir)
}

func TestExportCacheChildProcess(t *testing.T) {
	dir, root := os.Getenv("GTX_TEST_CHILD_DIR"), os.Getenv("GTX_TEST_CHILD_ROOT")
	if dir == "" {
		t.Skip("run by the test above")
	}
	for i := 0; i < 3; i++ {
		res, err := Check(context.Background(), Options{Root: root, CacheDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if res.Stats.CacheRejected != 0 {
			t.Fatalf("a torn entry was read: %+v", res.Stats)
		}
	}
}

func dirSize(t *testing.T, dir string) (n int64) {
	t.Helper()
	for _, p := range entries(t, dir) {
		if fi, err := os.Stat(p); err == nil {
			n += fi.Size()
		}
	}
	return n
}

func TestExportCacheIsBoundedAndEvictsOldestFirst(t *testing.T) {
	dir := t.TempDir()
	off := run(t, proj, "", nil)
	run(t, proj, dir, nil)
	full := dirSize(t, dir)
	if full < 1000 {
		t.Fatalf("the cache is implausibly small: %d", full)
	}
	// A fresh directory with a bound far below what one run writes.
	small := t.TempDir()
	limit := full / 4
	got := run(t, proj, small, func(o *Options) { o.cacheLimit = limit })
	same(t, "bounded", off, got)
	if got.Stats.CacheEvicted == 0 {
		t.Fatalf("nothing was evicted at a quarter of the size: %+v", got.Stats)
	}
	if left := dirSize(t, small); left > limit {
		t.Fatalf("cache is %d bytes, bound is %d", left, limit)
	}
	same(t, "after eviction", off, run(t, proj, small, func(o *Options) { o.cacheLimit = limit }))
}

func TestExportCacheEvictsTheLeastRecentlyUsedFirst(t *testing.T) {
	dir := t.TempDir()
	run(t, proj, dir, nil)
	files := entries(t, dir)
	if len(files) < 3 {
		t.Skip("need three entries")
	}
	old := files[0]
	if err := os.Chtimes(old, fileTime(-48), fileTime(-48)); err != nil {
		t.Fatal(err)
	}
	// Remove everything but the old entry's neighbours from the budget: the
	// bound is the total minus one byte, so exactly the oldest must go first.
	c := &exportCache{l: &loader{}, base: dir, dir: dir, limit: dirSize(t, dir) - 1}
	c.l.stats.CacheWrites = 1
	c.trim()
	if _, err := os.Stat(old); err == nil {
		t.Fatal("the oldest entry survived")
	}
	if c.l.stats.CacheEvicted == 0 {
		t.Fatal("nothing evicted")
	}
}

func TestExportCacheRemovesAbandonedTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	run(t, proj, dir, nil)
	files := entries(t, dir)
	stale := filepath.Join(filepath.Dir(files[0]), ".gtx-dead")
	fresh := filepath.Join(filepath.Dir(files[0]), ".gtx-live")
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(stale, fileTime(-48), fileTime(-48)); err != nil {
		t.Fatal(err)
	}
	c := &exportCache{l: &loader{}, base: dir, dir: dir, limit: maxCacheBytes}
	c.l.stats.CacheWrites = 1
	c.trim()
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("a dead writer's file was kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a live writer's file was removed")
	}
}

// fileTime is hours from now (negative for the past).
func fileTime(hours int) time.Time { return time.Now().Add(time.Duration(hours) * time.Hour) }

// firstDifference names where two results first disagree, briefly.
func firstDifference(want, got *Result) string {
	if len(want.Files) != len(got.Files) {
		return fmt.Sprintf("%d files against %d", len(want.Files), len(got.Files))
	}
	for i := range want.Files {
		w, g := want.Files[i], got.Files[i]
		if reflect.DeepEqual(w, g) {
			continue
		}
		for j := 0; j < len(w.Uses) && j < len(g.Uses); j++ {
			if w.Uses[j] != g.Uses[j] {
				return fmt.Sprintf("%s use %d\n want %+v\n  got %+v", w.Path, j, w.Uses[j], g.Uses[j])
			}
		}
		return fmt.Sprintf("%s: defs %d/%d uses %d/%d callees %d/%d", w.Path, len(w.Defs), len(g.Defs), len(w.Uses), len(g.Uses), len(w.Callees), len(g.Callees))
	}
	return "files equal"
}
