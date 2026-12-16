package mcp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	devctx "github.com/sutrakam/graphlume/internal/context"
)

// TestEditsCheckedCaveatStaysWithinItsBudget: the caveat rides on every answer
// of a session, so its size is a cost paid per call. It must still say when
// the working tree was checked, and that unsaved buffers are never covered.
func TestEditsCheckedCaveatStaysWithinItsBudget(t *testing.T) {
	at := time.Date(2026, 12, 16, 18, 12, 21, 0, time.UTC)
	got := editsCheckedCaveat(&Provenance{}, at)
	const budget = 140
	if len(got) > budget {
		t.Fatalf("caveat is %d bytes, over the %d it is allowed on every answer: %q", len(got), budget, got)
	}
	for _, want := range []string{"2026-12-16T18:12:21Z", "unsaved editor buffers", "staged or not", "later saves"} {
		if !strings.Contains(got, want) {
			t.Errorf("caveat no longer says %q: %q", want, got)
		}
	}
	refreshed := editsCheckedCaveat(&Provenance{RefreshedFiles: []string{"a.go"}}, at)
	if !strings.Contains(refreshed, "1 file changed since the previous check was re-indexed first") {
		t.Errorf("caveat lost the refreshed-file count: %q", refreshed)
	}
}

// TestExclusionNotesSayOneCutOffOnce: candidates left out for relevance alone
// share a cut-off, so they are one note, and every name, score and route in
// the separate notes is still in it.
func TestExclusionNotesSayOneCutOffOnce(t *testing.T) {
	reason := func(score float64, via string) string {
		return fmt.Sprintf("relevance %.2f is below this task's cut-off of 0.76 (%s), so it would cost more context than it explains", score, via)
	}
	low := func(name string, score float64, via string) devctx.Exclusion {
		return devctx.Exclusion{Name: name, Reason: reason(score, via), BelowFloor: true, Score: score, Floor: 0.76, Via: via}
	}
	own := devctx.Exclusion{Name: "TestMany", Reason: "the pack already includes 8 tests for regression coverage; run the test suite for the rest"}

	one := exclusionNotes([]devctx.Exclusion{low("README.md", 0.19, "text match")})
	if len(one) != 1 || one[0] != "Excluded README.md: "+reason(0.19, "text match") {
		t.Fatalf("a single exclusion changed: %q", one)
	}

	in := []devctx.Exclusion{low("idx_a", 0.71, "on a dependency path"), own, low("idx_b", 0.71, "on a dependency path"), low("README.md", 0.19, "text match")}
	got := exclusionNotes(in)
	if len(got) != 2 || got[0] != "Excluded TestMany: "+own.Reason {
		t.Fatalf("want the test exclusion alone and one grouped note, got %q", got)
	}
	for _, want := range []string{"3 candidates", "cut-off of 0.76", "idx_a 0.71 (on a dependency path)", "idx_b 0.71", "README.md 0.19 (text match)"} {
		if !strings.Contains(got[1], want) {
			t.Errorf("grouped note lost %q: %q", want, got[1])
		}
	}
	before := 0
	for _, ex := range in {
		before += len("Excluded " + ex.Name + ": " + ex.Reason)
	}
	after := len(got[0]) + len(got[1])
	if after*10 > before*7 {
		t.Errorf("grouping saved too little: %d bytes before, %d after", before, after)
	}
}
