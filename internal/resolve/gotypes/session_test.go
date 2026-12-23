package gotypes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sameIgnoringSession is same with the session's own counter set aside too.
func sameIgnoringSession(t *testing.T, what string, want, got *Result) {
	t.Helper()
	w, g := *want, *got
	w.Stats.SessionHits, g.Stats.SessionHits = 0, 0
	same(t, what, &w, &g)
}

// A long-lived process checks again after every edit. The second check of one
// session takes its dependencies from memory, reads no cache entry, and
// answers exactly what a check with no cache at all answers.
func TestSessionReusesDependenciesAcrossChecks(t *testing.T) {
	dir := t.TempDir()
	off := run(t, proj, "", nil)
	s := NewSession()
	withSession := func(o *Options) { o.Session = s }
	first := run(t, proj, dir, withSession)
	second := run(t, proj, dir, withSession)
	if first.Stats.SessionHits != 0 {
		t.Fatalf("a new session had %d hits", first.Stats.SessionHits)
	}
	if second.Stats.SessionHits == 0 || second.Stats.CacheHits != 0 {
		t.Fatalf("second check: session hits=%d cache hits=%d, want hits from the session only",
			second.Stats.SessionHits, second.Stats.CacheHits)
	}
	sameIgnoringSession(t, "first vs uncached", off, first)
	sameIgnoringSession(t, "second vs uncached", off, second)
}

// An edit between two checks of a session shows through: the repository's
// packages are checked from source every time, and a session never answers
// for them.
func TestSessionSeesAnEditBetweenChecks(t *testing.T) {
	dir := t.TempDir()
	s := NewSession()
	run(t, proj, dir, func(o *Options) { o.Session = s })
	src, err := os.ReadFile(filepath.Join(proj, "util", "util.go"))
	if err != nil {
		t.Fatal(err)
	}
	patched := []byte(strings.Replace(string(src), "package util", "package util\n\nvar sessionOnly int = \"x\"", 1))
	overlay := func(o *Options) { o.Overlay = map[string][]byte{"util/util.go": patched} }
	off := run(t, proj, "", overlay)
	got := run(t, proj, dir, func(o *Options) { overlay(o); o.Session = s })
	if len(off.TypeErrors) == 0 {
		t.Fatal("the overlay's type error was not reported; the test proves nothing")
	}
	if got.Stats.SessionHits == 0 {
		t.Fatal("the session answered nothing after the edit")
	}
	sameIgnoringSession(t, "edited", off, got)
}

// A session's file set only grows. Past its bound the session starts over,
// and the check after that still answers what an uncached check does.
func TestSessionStartsOverPastItsBound(t *testing.T) {
	dir := t.TempDir()
	s := NewSession()
	s.maxBase = 1
	withSession := func(o *Options) { o.Session = s }
	off := run(t, proj, "", nil)
	run(t, proj, dir, withSession)
	second := run(t, proj, dir, withSession)
	if second.Stats.SessionHits != 0 {
		t.Fatalf("a session past its bound answered %d packages", second.Stats.SessionHits)
	}
	if second.Stats.CacheHits == 0 {
		t.Fatal("the check after a reset did not fall back to the cache")
	}
	sameIgnoringSession(t, "after reset", off, second)
}
