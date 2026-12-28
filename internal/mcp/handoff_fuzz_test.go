package mcp

import (
	"strings"
	"testing"
	"time"
)

// FuzzParseUnifiedDiff: whatever git (or a hostile repository's file names)
// puts in the diff, the hunk parser never panics, finishes in time linear in
// its input, keeps only files that have a path, and never reports a negative
// hunk range.
func FuzzParseUnifiedDiff(f *testing.F) {
	f.Add("diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,3 @@ func x()\n-a\n+b\n")
	f.Add("diff --git a/x b/x\ndeleted file mode 100644\n--- a/x\n+++ /dev/null\n@@ -1,9 +0,0 @@\n")
	f.Add("diff --git a/o b/n\nsimilarity index 100%\nrename from o\nrename to n\n")
	f.Add("diff --git \"a/q\\tx\" \"b/q\\tx\"\n--- \"a/q\\tx\"\n+++ \"b/q\\tx\"\n@@ -0,0 +1 @@\n+-- x\n--- y\n")
	f.Add("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -99999999999999999999,1 +1,99999999999999999999 @@\n")
	f.Add("@@ -1 +1 @@\n--- a/orphan\n")
	f.Add("diff --git a/x b/x\n--- c/x\n+++ w/x\n@@ -1 +1 @@\n")
	f.Fuzz(func(t *testing.T, text string) {
		start := time.Now()
		files := parseUnifiedDiff(text)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("parseUnifiedDiff took %s on %d bytes", d, len(text))
		}
		if n := strings.Count(text, "diff --git "); len(files) > n {
			t.Fatalf("%d files from %d diff headers", len(files), n)
		}
		for _, fd := range files {
			if fd.OldPath == "" && fd.NewPath == "" {
				t.Fatalf("a file with no path was kept: %+v", fd)
			}
			for _, h := range fd.Hunks {
				if h.OldStart < 0 || h.NewStart < 0 || h.OldCount < 0 || h.NewCount < 0 {
					t.Fatalf("negative hunk range %+v", h)
				}
			}
		}
	})
}

// The goal is caller text with no length cap, and the header that holds it is
// never trimmed: a 100,000-character --goal pushes every changed definition,
// caller and test out of an 800-token capsule (budget_too_small) while the
// goal itself is emitted whole, 25x over the budget. See the edge findings.
func TestEdgeHandoffLongGoalDoesNotEvictTheCapsule(t *testing.T) {
	parallelTest(t)
	c := HandoffCapsule{
		BaseRef: builtSHA, LineMapping: mappingAligned, Goal: strings.Repeat("g", 100000),
		TruncatedCounts: map[string]int{},
		ChangedSymbols:  []HandoffSymbol{{Name: "Handle", File: "svc/a.go", StartLine: 3, EndLine: 5, Change: "modified", Confidence: "high"}},
	}
	out := formatHandoffCapsule(&c, 800)
	if len(out) > 800*4 {
		t.Errorf("an 800-token capsule is %d bytes; the goal is not counted against the budget", len(out))
	}
	if !strings.Contains(out, "modified Handle") {
		t.Errorf("a long goal evicted the changed definition from the capsule")
	}
}

// When git cannot run, nothing was diffed: the changed files and the changes
// outside definitions are unknown, so they read "unresolved", never "none".
func TestHandoffWithoutGitSaysChangedFilesAreUnresolved(t *testing.T) {
	parallelTest(t)
	srv := newHandoffServer(t)
	g := fakeGit(map[string]string{}, "", nil)
	c, text := runHandoff(t, srv, handoffArgs{}, g)
	if c.LineMapping != mappingUnavailable {
		t.Fatalf("mapping %q, want %q", c.LineMapping, mappingUnavailable)
	}
	for _, title := range []string{"## Changed files (unknown)\n", "## Changes outside indexed definitions (unknown)\n"} {
		i := strings.Index(text, title)
		if i < 0 || !strings.HasPrefix(text[i+len(title):], "- none found (unresolved, not absent)") {
			t.Fatalf("%q must read unresolved when nothing was diffed:\n%s", strings.TrimSpace(title), text)
		}
	}
}
