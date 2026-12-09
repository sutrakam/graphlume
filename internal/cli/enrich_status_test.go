package cli

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
)

func TestGroupSkippedFoldsIdenticalSkips(t *testing.T) {
	parallelTest(t)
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

func TestAndroidSkipIsInformationNotAWarning(t *testing.T) {
	parallelTest(t)
	if got := enrichStatusMark("skipped", "android"); !strings.Contains(got, "ℹ") {
		t.Errorf("android skip mark = %q, want ℹ", got)
	}
	if got := enrichStatusMark("skipped", "toolchain_missing"); !strings.Contains(got, "⚠") {
		t.Errorf("toolchain skip mark = %q, want ⚠", got)
	}
}
