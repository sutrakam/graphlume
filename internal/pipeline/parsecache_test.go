package pipeline

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/parsecache"
)

// countingRegistry counts the files its parsers actually parse.
type countingRegistry struct {
	inner  parse.Registry
	parsed atomic.Int64
}

func (r *countingRegistry) ForFile(path string) parse.Parser {
	return r.wrap(r.inner.ForFile(path))
}

func (r *countingRegistry) ForLanguage(language string) parse.Parser {
	return r.wrap(r.inner.ForLanguage(language))
}

func (r *countingRegistry) Languages() []string { return r.inner.Languages() }

func (r *countingRegistry) wrap(p parse.Parser) parse.Parser {
	if p == nil {
		return nil
	}
	return parseCounter{Parser: p, n: &r.parsed}
}

type parseCounter struct {
	parse.Parser
	n *atomic.Int64
}

func (p parseCounter) Parse(ctx context.Context, path string, src []byte) (*parse.Result, error) {
	p.n.Add(1)
	return p.Parser.Parse(ctx, path, src)
}

func openTestParseCache(t testing.TB) *parsecache.Cache {
	t.Helper()
	c, err := parsecache.OpenIdentity(t.TempDir(), sha256.Sum256([]byte("pipeline test parser")))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// cachedSync is harness.sync with the parse cache and the counting parsers.
func (h *harness) cachedSync(parsers parse.Registry, cache ParseCache) IncrementalStats {
	h.t.Helper()
	ctx := context.Background()
	changes, err := Diff(ctx, h.reg, h.runID, h.walker, harnessBuild)
	if err != nil {
		h.t.Fatal(err)
	}
	stats, err := Incremental(ctx, h.reg, h.runID, h.walker, changes, IncrementalOptions{Parsers: parsers, ParseCache: cache})
	if err != nil {
		h.t.Fatal(err)
	}
	return stats
}

var branchMain = map[string]string{
	"a.go":     "package p\n\ntype Alpha struct{}\n\nfunc (Alpha) Run() {}\n",
	"b.go":     "package p\n\ntype Bravo struct{}\n",
	"lib/c.py": "class Charlie:\n    def go(self):\n        pass\n",
}

// TestBranchSwitchBackIsCacheHits: a branch switch away and back again parses
// nothing on the way back. Every file the switch back restores was parsed
// before, so its result comes from the cache, and the index equals a build
// that parsed everything.
func TestBranchSwitchBackIsCacheHits(t *testing.T) {
	cache := openTestParseCache(t)
	parsers := &countingRegistry{inner: parse.NewRegistry()}
	h := newHarnessWithOptions(t, branchMain, nil, Options{Parsers: parsers, ParseCache: cache})
	if n := parsers.parsed.Load(); n != 3 {
		t.Fatalf("cold build parsed %d files, want 3", n)
	}

	// Switch away: one file edited, one added, one removed.
	parsers.parsed.Store(0)
	h.write("b.go", "package p\n\ntype BravoTopic struct{}\n")
	h.write("d.go", "package p\n\ntype Delta struct{}\n")
	h.remove("lib/c.py")
	if st := h.cachedSync(parsers, cache); st.Modified+st.Added != 2 {
		t.Fatalf("switch away applied %+v, want 2 files", st)
	}
	if n := parsers.parsed.Load(); n != 2 {
		t.Fatalf("switch away parsed %d files, want 2 (both are new content)", n)
	}

	// Switch back.
	parsers.parsed.Store(0)
	h.write("b.go", branchMain["b.go"])
	h.remove("d.go")
	h.write("lib/c.py", branchMain["lib/c.py"])
	st := h.cachedSync(parsers, cache)
	if n := parsers.parsed.Load(); n != 0 {
		t.Fatalf("switch back parsed %d files, want 0", n)
	}
	if st.FilesFromCache != 2 {
		t.Errorf("FilesFromCache = %d, want 2", st.FilesFromCache)
	}

	want := newHarness(t, branchMain).symbolNames()
	if got := h.symbolNames(); !sameNames(got, want) {
		t.Errorf("index after switch back = %v, want a cold build's %v", got, want)
	}

	// A full rebuild of the same tree is all hits too.
	parsers.parsed.Store(0)
	h2 := newHarnessWithOptions(t, branchMain, nil, Options{Parsers: parsers, ParseCache: cache})
	if n := parsers.parsed.Load(); n != 0 {
		t.Fatalf("full build of a seen tree parsed %d files, want 0", n)
	}
	if got := h2.symbolNames(); !sameNames(got, want) {
		t.Errorf("cached full build = %v, want %v", got, want)
	}
}

// TestEditedFileMisses: content the cache has not seen is parsed, and its
// own result is what the index holds, not the one cached for the file's
// earlier content.
func TestEditedFileMisses(t *testing.T) {
	cache := openTestParseCache(t)
	parsers := &countingRegistry{inner: parse.NewRegistry()}
	h := newHarnessWithOptions(t, branchMain, nil, Options{Parsers: parsers, ParseCache: cache})

	parsers.parsed.Store(0)
	h.write("a.go", "package p\n\ntype AlphaEdited struct{}\n")
	st := h.cachedSync(parsers, cache)
	if n := parsers.parsed.Load(); n != 1 {
		t.Fatalf("edit parsed %d files, want 1", n)
	}
	if st.FilesFromCache != 0 {
		t.Errorf("FilesFromCache = %d, want 0", st.FilesFromCache)
	}
	names := h.symbolNames()
	if names["AlphaEdited"] != "a.go" {
		t.Errorf("edited definition missing: %v", names)
	}
	if _, ok := names["Alpha"]; ok {
		t.Errorf("the old content's definition is still indexed: %v", names)
	}
}

// TestSameContentElsewhereIsParsedForItsPath: a result names its file (a
// definition's qualified name is built from the path), so identical bytes at
// another path are not answered with the first path's result.
func TestSameContentElsewhereIsParsedForItsPath(t *testing.T) {
	cache := openTestParseCache(t)
	parsers := &countingRegistry{inner: parse.NewRegistry()}
	body := "class Same:\n    pass\n"
	h := newHarnessWithOptions(t, map[string]string{"x/m.py": body}, nil, Options{Parsers: parsers, ParseCache: cache})

	parsers.parsed.Store(0)
	h.write("y/m.py", body)
	h.cachedSync(parsers, cache)
	if n := parsers.parsed.Load(); n != 1 {
		t.Fatalf("a copy at a new path parsed %d files, want 1", n)
	}
	syms, err := h.reg.Symbols(context.Background(), h.runID)
	if err != nil {
		t.Fatal(err)
	}
	fqns := map[string]bool{}
	for _, s := range syms {
		fqns[s.FQN] = true
	}
	if len(fqns) != 2 {
		t.Errorf("qualified names = %v, want one per path", fqns)
	}
}

func sameNames(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// TestCachedSwitchStaysIncremental: a branch switch back to content the parse
// cache holds is applied in place, not refused as a bulk change. Only the
// files the cache cannot answer count toward the bulk threshold; a switch to
// unseen content of the same size is still a bulk change.
func TestCachedSwitchStaysIncremental(t *testing.T) {
	tree := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		tree[n+".go"] = "package p\n\nfunc " + n + "() {}\n"
	}
	cache := openTestParseCache(t)
	parsers := &countingRegistry{inner: parse.NewRegistry()}
	h := newHarnessWithOptions(t, tree, nil, Options{Parsers: parsers, ParseCache: cache})
	opts := RefreshOptions{RunningAs: harnessBuild, Parsers: parsers, ParseCache: cache, BulkMin: 3}

	// Switch away: four files of content the cache has not seen.
	away := []string{"a", "b", "c", "d"}
	for _, n := range away {
		h.write(n+".go", "package p\n\nfunc "+n+"Away() {}\n")
	}
	_, err := Refresh(context.Background(), h.reg, h.runID, h.walker, opts)
	var bulk *ErrBulkChange
	if !errors.As(err, &bulk) || bulk.Changed != 4 || bulk.Cached != 0 {
		t.Fatalf("switch to unseen content: err = %v, want a bulk change of 4 files, none cached", err)
	}
	// The caller rebuilds; here the change is applied without the check so
	// the cache holds the away branch too.
	noBulk := opts
	noBulk.BulkMin = 0
	if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker, noBulk); err != nil {
		t.Fatal(err)
	}

	// Switch back: the same four files, all in the cache.
	for _, n := range away {
		h.write(n+".go", tree[n+".go"])
	}
	parsers.parsed.Store(0)
	st, err := Refresh(context.Background(), h.reg, h.runID, h.walker, opts)
	if err != nil {
		t.Fatalf("cached switch back: %v, want an in-place update", err)
	}
	if st.Modified != 4 || st.FilesFromCache != 4 {
		t.Errorf("switch back applied %+v, want 4 modified, 4 from the cache", st)
	}
	if n := parsers.parsed.Load(); n != 0 {
		t.Errorf("switch back parsed %d files, want 0", n)
	}
	want := newHarness(t, tree).symbolNames()
	if got := h.symbolNames(); !sameNames(got, want) {
		t.Errorf("index after switch back = %v, want %v", got, want)
	}

	// Without the cache the same switch is a bulk change.
	for _, n := range away {
		h.write(n+".go", "package p\n\nfunc "+n+"Away() {}\n")
	}
	noCache := opts
	noCache.ParseCache = nil
	if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker, noCache); !errors.As(err, &bulk) {
		t.Errorf("uncached switch: err = %v, want a bulk change", err)
	}
}

// BenchmarkCachedSwitchBack times a 620-file branch switch back to content
// the parse cache holds, under the bulk threshold index uses (300 files, one
// in 20): the cache check plus the in-place update. "rebuild" times the full
// build the same switch fell back to without the cache check.
func BenchmarkCachedSwitchBack(b *testing.B) {
	const files = 620
	tree := map[string]string{}
	away := map[string]string{}
	for i := range files {
		name := fmt.Sprintf("pkg%d/f%d.go", i%20, i)
		tree[name] = fmt.Sprintf("package pkg%d\n\ntype T%d struct{}\n\nfunc (T%d) Run() { helper%d() }\n\nfunc helper%d() {}\n", i%20, i, i, i, i)
		away[name] = fmt.Sprintf("package pkg%d\n\ntype T%dAway struct{}\n", i%20, i)
	}
	cache := openTestParseCache(b)
	h := newHarnessWithOptions(b, tree, nil, Options{ParseCache: cache})
	opts := RefreshOptions{RunningAs: harnessBuild, ParseCache: cache, BulkMin: 300, BulkShare: 20}
	sw := func(to map[string]string, o RefreshOptions) {
		writeTree(b, h.root, to)
		if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker, o); err != nil {
			b.Fatal(err)
		}
	}
	unchecked := opts
	unchecked.BulkMin = 0
	sw(away, unchecked) // the cache now holds both branches

	b.Run("incremental", func(b *testing.B) {
		for range b.N {
			b.StopTimer()
			sw(away, unchecked)
			writeTree(b, h.root, tree)
			b.StartTimer()
			if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker, opts); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("check", func(b *testing.B) {
		writeTree(b, h.root, away)
		changes, err := Diff(context.Background(), h.reg, h.runID, h.walker, harnessBuild)
		if err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for range b.N {
			if n := cachedChanges(context.Background(), h.walker, nil, cache, changes, 300); n != files {
				b.Fatalf("cached %d of %d", n, files)
			}
		}
	})
	b.Run("rebuild", func(b *testing.B) {
		for range b.N {
			newHarnessWithOptions(b, tree, nil, Options{ParseCache: cache})
		}
	})
}
