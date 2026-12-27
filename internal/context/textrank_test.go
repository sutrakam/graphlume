package context

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// proseRepo is a repository where a task's common words name dozens of
// functions and its subject is described in one file's comments.
func proseRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 30 {
		write(fmt.Sprintf("names/n%02d.go", i), fmt.Sprintf(
			"package names\n\nfunc KeepBuild%02d() int { return BuildWork%02d() }\n\nfunc BuildWork%02d() int { return %d }\n", i, i, i, i))
	}
	write("stamp/stamp.go", `// Package stamp decides whose rows stay. When two builds share an index, the
// later build's work is kept, and the earlier build leaves the shared index
// alone.
package stamp

func Newer(a, b int64) bool { return a > b }
`)
	return root
}

func TestTextRankLiftsTheFileATaskDescribes(t *testing.T) {
	reg, g, runID := indexFixture(t, proseRepo(t))
	const task = "keep the later build's work when builds share an index"
	place := func(tu Tuning) int {
		p, err := NewAssembler().Assemble(context.Background(), reg, g, runID, Request{Task: task, Tuning: &tu})
		if err != nil {
			t.Fatal(err)
		}
		for i, it := range p.Items {
			if it.Path == "stamp/stamp.go" {
				return i
			}
		}
		return len(p.Items)
	}
	off := DefaultTuning()
	off.FileTextRank, off.DefinitionTextRank = 0, 0
	if got := place(off); got == 0 {
		t.Fatal("the described file is first without text ranks; the test proves nothing")
	}
	if got := place(DefaultTuning()); got != 0 {
		t.Errorf("the file the task describes is item %d, want first", got)
	}
}

// TestTextRankOrdersAndCutsNothing holds the rule that a place in a text
// ranking never raises the cut-off: with it in score, the golden task lost
// every item but two.
func TestTextRankOrdersAndCutsNothing(t *testing.T) {
	reg, g, runID := paymentFixture(t)
	names := func(tu Tuning) map[string]bool {
		p, err := NewAssembler().Assemble(context.Background(), reg, g, runID,
			Request{Task: "Add idempotency to payment callback processing", Tuning: &tu})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, it := range p.Items {
			out[it.Name] = true
		}
		return out
	}
	off := DefaultTuning()
	off.FileTextRank, off.DefinitionTextRank = 0, 0
	with := names(DefaultTuning())
	for n := range names(off) {
		if !with[n] {
			t.Errorf("%s is in the pack without text ranks and cut with them", n)
		}
	}
}

// A tie takes the middle of its places, so a crowd of look-alikes earns little.
func TestPlacesShareATie(t *testing.T) {
	got := places(map[int64]float64{1: 0.5, 2: 0.9, 3: 0.5, 4: 0.1})
	for id, want := range map[int64]float64{2: 0, 1: 1.5, 3: 1.5, 4: 3} {
		if got[id] != want {
			t.Errorf("place of %d = %v, want %v", id, got[id], want)
		}
	}
}
