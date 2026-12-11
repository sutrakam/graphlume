package pipeline

import (
	"context"
	"crypto/sha256"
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
