package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
)

func TestProvenanceMatchingHeadIsNotStale(t *testing.T) {
	parallelTest(t)
	p := ProvenanceFor("abc123", "abc123", 30)
	if !p.HeadMatchesBuild {
		t.Error("identical SHAs must report HeadMatchesBuild")
	}
	if p.Caveat == "" {
		t.Error("even a matching build must carry the uncommitted-changes caveat")
	}
}

func TestProvenanceDifferentHeadIsStale(t *testing.T) {
	parallelTest(t)
	p := ProvenanceFor("abc123", "def456", 30)
	if p.HeadMatchesBuild {
		t.Error("different SHAs must not report HeadMatchesBuild")
	}
	if !strings.Contains(strings.ToLower(p.Caveat), "reindex") {
		t.Errorf("a stale build must tell the agent to reindex, got %q", p.Caveat)
	}
}

// The lesson another code-graph tool learned the hard way: comparing commits says
// NOTHING about staged, unstaged or untracked files, and a field named
// "is_stale: false" implies otherwise. The caveat must always be present.
func TestProvenanceNeverClaimsACleanWorktree(t *testing.T) {
	parallelTest(t)
	p := ProvenanceFor("abc123", "abc123", 0)
	lower := strings.ToLower(p.Caveat)
	if !strings.Contains(lower, "uncommitted") && !strings.Contains(lower, "unstaged") {
		t.Errorf("the caveat must state that uncommitted changes are invisible, got %q", p.Caveat)
	}
}

// An unknown HEAD — not a git repository, or git unavailable — must not be
// rendered as a match.
func TestProvenanceUnknownHeadIsNotAMatch(t *testing.T) {
	parallelTest(t)
	p := ProvenanceFor("abc123", "", 10)
	if p.HeadMatchesBuild {
		t.Error("an unknown HEAD must never report a match")
	}
}

// A run indexed on a non-repository has no BuiltAtSHA. The generic
// mismatch wording ("built from  but HEAD is ...") would render with a
// blank commit; this must be worded as its own case instead.
func TestProvenanceEmptyBuiltAtSHAIsWordedDistinctly(t *testing.T) {
	parallelTest(t)
	p := ProvenanceFor("", "abc123", 10)
	if p.HeadMatchesBuild {
		t.Error("an empty build SHA must never report a match")
	}
	if strings.Contains(p.Caveat, "built from  but") {
		t.Errorf("caveat renders the empty build SHA into the mismatch template, got %q", p.Caveat)
	}
	lower := strings.ToLower(p.Caveat)
	if !strings.Contains(lower, "no commit") {
		t.Errorf("caveat should explain the index recorded no commit, got %q", p.Caveat)
	}
}

func TestProvenanceCarriesAge(t *testing.T) {
	parallelTest(t)
	p := ProvenanceFor("abc123", "abc123", 4242)
	if p.AgeSeconds != 4242 {
		t.Errorf("AgeSeconds = %d, want 4242", p.AgeSeconds)
	}
}

func TestFreshnessStates(t *testing.T) {
	parallelTest(t)
	cases := []struct{ built, head, want string }{
		{"abc123", "abc123", FreshnessCurrent},
		{"abc123", "def456", FreshnessBehind},
		{"", "def456", FreshnessUnknown},
		{"abc123", "", FreshnessUnknown},
	}
	for _, c := range cases {
		if got := ProvenanceFor(c.built, c.head, 0).Freshness; got != c.want {
			t.Errorf("built %q head %q: freshness %q, want %q", c.built, c.head, got, c.want)
		}
	}
	p := ProvenanceFor("a", "a", 0)
	applyRefresh(p, RefreshOutcome{Pending: 2})
	if p.Freshness != FreshnessBehind {
		t.Errorf("pending re-index must read behind, got %q", p.Freshness)
	}
	if got := renderProvenance(ProvenanceFor("a", "a", 0)); !strings.Contains(got, "freshness: current\n") {
		t.Errorf("header lacks freshness line: %q", got)
	}
}

// TestClassifyDivergence drives Server.classifyDivergence against a real
// repository: a build commit that is not an ancestor of HEAD is diverged, an
// ancestor stays behind, and an unreadable build commit falls back to unknown.
func TestClassifyDivergence(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	sig := &object.Signature{Name: "t", Email: "t@example.com", When: time.Unix(1700000000, 0)}
	commit := func(content string) string {
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add("a.txt"); err != nil {
			t.Fatal(err)
		}
		h, err := wt.Commit(content, &gogit.CommitOptions{Author: sig, Committer: sig})
		if err != nil {
			t.Fatal(err)
		}
		return h.String()
	}
	older := commit("1")
	newer := commit("2")

	hr, err := acquiregit.Open(dir)
	if err != nil || hr == nil {
		t.Fatalf("open: %v", err)
	}
	s := &Server{headRepo: hr}
	ctx := context.Background()
	classify := func(built, head string) string {
		p := ProvenanceFor(built, head, 0)
		s.classifyDivergence(ctx, p)
		return p.Freshness
	}
	if got := classify(older, newer); got != FreshnessBehind {
		t.Errorf("ancestor build: %q, want behind", got)
	}
	if got := classify(newer, older); got != FreshnessDiverged {
		t.Errorf("non-ancestor build: %q, want diverged", got)
	}
	if got := classify("0123456789012345678901234567890123456789", newer); got != FreshnessUnknown {
		t.Errorf("unreadable build commit: %q, want unknown", got)
	}
	// A nil repo handle yields an empty HEAD, which is already unknown.
	if got := (&Server{}).headSHA(ctx); got != "" {
		t.Errorf("nil headRepo must give empty HeadSHA, got %q", got)
	}
}
