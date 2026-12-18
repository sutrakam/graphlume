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

// TestExclusionNotesSayASharedReasonOnce: candidates left out for the same
// reason are one note that states it once and still names each of them, with
// the score of one dropped for the token budget and the file of a name that
// occurs twice. A reason only one candidate has keeps its own note.
func TestExclusionNotesSayASharedReasonOnce(t *testing.T) {
	quota := "the pack already names 3 tests from this file; run the file for the rest"
	budget := func(score float64) string {
		return fmt.Sprintf("relevant (%.2f) but dropped to stay inside the ~1000-token budget", score)
	}
	in := []devctx.Exclusion{
		{Name: "test_a", Path: "tests/test_x.py", Reason: quota},
		{Name: "app", Path: "docs_src/a/main.py", Reason: budget(1.25)},
		{Name: "test_b", Path: "tests/test_x.py", Reason: quota},
		{Name: "Lonely", Reason: "generated code"},
		{Name: "app", Path: "docs_src/b/main.py", Reason: budget(1.37)},
		{Name: "PUT /items/{item_id}", Path: "docs_src/b/main.py", Reason: budget(1.63)},
		{Name: "test_c", Path: "tests/test_x.py", Reason: quota},
	}
	got := exclusionNotes(in)
	want := []string{
		"Excluded 3 candidates, each because " + quota + ": test_a; test_b; test_c",
		"Excluded 3 candidates, each because it is relevant but dropped to stay inside the ~1000-token budget (relevance follows each name): " +
			"app in docs_src/a/main.py 1.25; app in docs_src/b/main.py 1.37; PUT /items/{item_id} 1.63",
		"Excluded Lonely: generated code",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d notes, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("note %d:\n got %q\nwant %q", i, got[i], want[i])
		}
	}
	before, after := 0, 0
	for _, ex := range in {
		before += len("Excluded " + ex.Name + ": " + ex.Reason)
	}
	for _, n := range got {
		after += len(n)
	}
	if after*10 > before*7 {
		t.Errorf("grouping saved too little: %d bytes before, %d after", before, after)
	}
}
