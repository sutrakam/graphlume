package impact

import (
	"context"
	"slices"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Two seeds reach the same symbol: the claim kept is the one the traversal
// ranked better (lower cost), then the shallower, then the stronger path, and
// a confidence is never made up.
func TestMergeImpactedKeepsTheBetterEvidencedClaim(t *testing.T) {
	at := func(name string, cost, depth int, c model.Confidence) Impacted {
		return Impacted{Symbol: capability.Symbol{Name: name}, cost: cost, Depth: depth, Confidence: c}
	}
	for _, tc := range []struct {
		name string
		a, b Impacted
		want string
	}{
		{"cheaper wins", at("a", 4, 1, model.ConfidenceHigh), at("b", 2, 3, model.ConfidenceLow), "b"},
		{"cheaper wins from either side", at("a", 2, 3, model.ConfidenceLow), at("b", 4, 1, model.ConfidenceHigh), "a"},
		{"equal cost: shallower wins", at("a", 0, 3, model.ConfidenceExact), at("b", 0, 1, model.ConfidenceLow), "b"},
		{"equal cost: deeper loses", at("a", 0, 1, model.ConfidenceLow), at("b", 0, 2, model.ConfidenceExact), "a"},
		{"equal depth: stronger wins", at("a", 0, 2, model.ConfidenceMedium), at("b", 0, 2, model.ConfidenceHigh), "b"},
		{"a tie keeps the first", at("a", 0, 2, model.ConfidenceHigh), at("b", 0, 2, model.ConfidenceHigh), "a"},
	} {
		if got := mergeImpacted(tc.a, tc.b); got.Name != tc.want {
			t.Errorf("%s: kept %s, want %s", tc.name, got.Name, tc.want)
		}
	}
}

// Indexing a subdirectory puts the index's paths and git's in different
// spaces. A changed file inside the indexed subtree that defines nothing is
// reported unindexed under its repository path, the space every other path
// in the report uses.
func TestAnalyzeDiffReportsAnUnindexedFileInsideTheIndexedSubtreeInRepositorySpace(t *testing.T) {
	t.Parallel()
	deps, runID := captest.Build(t,
		[]captest.Sym{captest.S(1, "changed", "svc/changed.go"), captest.S(2, "caller", "svc/caller.go")},
		[]captest.Edge{captest.E(2, 1)}, realisticRefs)
	src := &fakeRepo{root: "/repo"}
	src.changes = modified("sub/svc/changed.go", "sub/svc/README.md")

	rep, err := AnalyzeDiff(context.Background(), deps, runID, DiffRequest{
		Changes: src, IndexRoot: "/repo/sub", Runs: &fakeRuns{rev: "HEAD"}, BaseRev: "HEAD~1", HeadRev: "HEAD",
	})
	if err != nil {
		t.Fatalf("AnalyzeDiff: %v", err)
	}
	if !slices.Equal(rep.UnindexedFiles, []string{"sub/svc/README.md"}) {
		t.Errorf("UnindexedFiles = %v; want the repository path sub/svc/README.md", rep.UnindexedFiles)
	}
	if rep.SeedsFound != 1 {
		t.Errorf("SeedsFound = %d; the Go file in the subtree is a seed", rep.SeedsFound)
	}
}
