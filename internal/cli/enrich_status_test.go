package cli

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

func TestGroupSkippedFoldsIdenticalSkips(t *testing.T) {
	var steps []enrich.Step
	for _, p := range []string{"a", "b", "c", "d"} {
		steps = append(steps, enrich.Step{Project: p, Indexer: "scip-python", Status: "skipped", Code: "toolchain_missing", Detail: "node is not installed"})
	}
	steps = append(steps, enrich.Step{Project: "x", Indexer: "scip-java", Status: "skipped", Code: "android"})
	got := groupSkipped(steps)
	if len(got) != 2 {
		t.Fatalf("got %d steps, want 2: %+v", len(got), got)
	}
	if !strings.Contains(got[0].Project, "a, b and 2 more (4 projects)") {
		t.Fatalf("group = %q", got[0].Project)
	}
}
