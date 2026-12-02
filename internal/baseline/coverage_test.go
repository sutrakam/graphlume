package baseline

import (
	"context"
	"math"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func family(lang string) map[string]bool {
	switch lang {
	case "go":
		return map[string]bool{"go": true}
	case "java":
		return map[string]bool{"java": true, "kotlin": true}
	}
	return nil
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestDecomposeAgainstTheInstalledIndexers(t *testing.T) {
	steps := []enrich.Step{
		{Project: ".", Language: "go", Status: "done", SymbolsMatched: 90, SymbolsUnmatched: 10},
		{Project: "svc", Language: "java", Status: "skipped", Code: "missing"},
	}
	files := []FileEdges{
		{Path: "a.go", Language: "go", Edges: 10, Proven: 8},
		{Path: "svc/A.java", Language: "java", Edges: 5},
		{Path: "b.py", Language: "python", Edges: 5},
	}
	c := Decompose(files, steps, family, "missing")
	if c.Edges != 20 || c.LangIndexed != 10 || c.OK != 10 || c.ProvenNow != 8 {
		t.Fatalf("coverage = %+v", c)
	}
	if !near(c.Ceiling, 0.5) || !near(c.Coverage, 0.8) || !near(c.JoinUnmatchedShare, 0.1) {
		t.Fatalf("ratios = %+v", c)
	}
	if c.ByLanguage["go"].Edges != 10 || c.ByLanguage["go"].Proven != 8 {
		t.Fatalf("by language = %+v", c.ByLanguage)
	}
}

func TestFileEdgeCountsRunsAgainstTheSchema(t *testing.T) {
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	files, err := FileEdgeCounts(context.Background(), db.DB, 1)
	if err != nil || len(files) != 0 {
		t.Fatalf("empty index: %v, %v", files, err)
	}
}

func TestSawtoothCycles(t *testing.T) {
	if n := sawtoothCycles([]float64{0.5, 0.6, 0.55, 0.7, 0.6, 0.7}, 0.002); n != 2 {
		t.Fatalf("cycles = %d, want 2", n)
	}
	if n := sawtoothCycles([]float64{0.5, 0.6, 0.7, 0.7, 0.8}, 0.002); n != 0 {
		t.Fatalf("monotone series has %d cycles", n)
	}
}

func run(cov []float64, busy int, unmatched float64) RC6Run {
	return RC6Run{Coverage: cov, Busy: busy, Unmatched: unmatched}
}

func TestDecideRC6(t *testing.T) {
	// Contention: B loses 10 points with busy waits, C recovers.
	v := DecideRC6(
		[]RC6Run{run([]float64{0.9}, 0, 0.05), run([]float64{0.9}, 0, 0.05), run([]float64{0.91}, 0, 0.05)},
		[]RC6Run{run([]float64{0.8}, 3, 0.05), run([]float64{0.79}, 2, 0.05), run([]float64{0.81}, 1, 0.05)},
		[]RC6Run{run([]float64{0.9}, 0, 0.05), run([]float64{0.89}, 0, 0.05), run([]float64{0.9}, 0, 0.05)},
	)
	if v.H1 != "holds" || v.H0b || v.H0c {
		t.Fatalf("verdict = %+v", v)
	}
	// Both at the ceiling: H1 disproven; a high unmatched share: H0b.
	v = DecideRC6(
		[]RC6Run{run([]float64{0.99}, 0, 0.2)},
		[]RC6Run{run([]float64{0.985}, 1, 0.2)},
		[]RC6Run{run([]float64{0.99}, 0, 0.2)},
	)
	if v.H1 != "disproven" || !v.H0b {
		t.Fatalf("verdict = %+v", v)
	}
	// A sawtooth under load.
	v = DecideRC6(
		[]RC6Run{run([]float64{0.7}, 0, 0)},
		[]RC6Run{run([]float64{0.5, 0.6, 0.55, 0.7, 0.6, 0.68}, 0, 0)},
		[]RC6Run{run([]float64{0.7}, 0, 0)},
	)
	if !v.H0c || v.H1 != "inconclusive" {
		t.Fatalf("verdict = %+v", v)
	}
}
