package eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The block of BENCHMARKS.md that publishes semantic-search recall. It is
// written from the committed harness results, never typed.
const (
	semanticBegin = "<!-- semantic-eval:begin -->"
	semanticEnd   = "<!-- semantic-eval:end -->"
)

// publishedArms are the arms BENCHMARKS.md reports, in this order.
var publishedArms = []struct{ surface, arm string }{
	{"context", "lexical"}, {"context", "hybrid"}, {"context", "semantic"},
	{"search", "lexical"}, {"search", "hybrid"}, {"search", "semantic"},
}

// publishedTable is the BENCHMARKS.md table for runs: recall@5 and MRR in
// points, overall, per query class (nl, ident) and on the held-out half.
func publishedTable(runs []Run) string {
	sort.Slice(runs, func(i, j int) bool { return runs[i].Corpus < runs[j].Corpus })
	var b strings.Builder
	b.WriteString("| Corpus | Model | Surface | Arm | Queries | R@5 | MRR | nl R@5 | ident R@5 | held-out R@5 |\n")
	b.WriteString("|---|---|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range runs {
		for _, p := range publishedArms {
			for _, a := range r.Arms {
				if a.Surface != p.surface || a.Arm != p.arm {
					continue
				}
				s := Slices(r.Queries, a)
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %.1f | %.1f | %.1f | %.1f | %.1f |\n",
					r.Corpus, r.Model, a.Surface, a.Arm, s.All.N, s.All.RecallAt, s.All.MRR,
					s.NL.RecallAt, s.Ident.RecallAt, s.Held.RecallAt)
			}
		}
	}
	return b.String()
}

func committedRuns(t *testing.T) []Run {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "results", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no committed harness results in testdata/results")
	}
	var runs []Run
	for _, p := range paths {
		data, err := os.ReadFile(p) // #nosec G304 -- this package's own testdata
		if err != nil {
			t.Fatal(err)
		}
		var r Run
		if err := json.Unmarshal(data, &r); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		runs = append(runs, r)
	}
	return runs
}

// TestBenchmarksSemanticTableMatchesTheCommittedRuns: the recall BENCHMARKS.md
// publishes is computed from the committed harness results.
func TestBenchmarksSemanticTableMatchesTheCommittedRuns(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "BENCHMARKS.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	i, j := strings.Index(text, semanticBegin), strings.Index(text, semanticEnd)
	if i < 0 || j < i {
		t.Fatalf("BENCHMARKS.md has no %s ... %s block", semanticBegin, semanticEnd)
	}
	got := strings.TrimSpace(text[i+len(semanticBegin) : j])
	want := strings.TrimSpace(publishedTable(committedRuns(t)))
	if got != want {
		t.Errorf("BENCHMARKS.md's semantic recall table is not the committed runs'; replace the block's contents with:\n\n%s", want)
	}
}
