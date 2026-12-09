package cli

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// The verdict is the line a reader who skips the table acts on, so it must
// not read as proof where nothing was proven, and must name the sizeable
// languages no compiler checked.
func TestQualityVerdict(t *testing.T) {
	parallelTest(t)
	if got := qualityVerdict(statusReport{}); got != "" {
		t.Errorf("an empty index got a verdict: %q", got)
	}

	none := qualityVerdict(statusReport{Edges: 100, Compiler: []registry.CheckedLanguage{
		{Language: "cpp", Files: 1049}, {Language: "c", Files: 334}, {Language: "perl", Files: 10}, {Language: "scss", Files: 81},
	}})
	for _, want := range []string{"no relationship is compiler-proven", "C++ (1049 files), C (334 files)", "graphlume indexers list"} {
		if !strings.Contains(none, want) {
			t.Errorf("verdict missing %q:\n%s", want, none)
		}
	}
	if strings.Contains(none, "Perl") {
		t.Errorf("a language under the file floor was named:\n%s", none)
	}
	if strings.Contains(none, "Scss") {
		t.Errorf("a language no compiler indexer exists for was named:\n%s", none)
	}

	proven := qualityVerdict(statusReport{Edges: 1000,
		GoTypes:  &goTypesStatus{GoFiles: 50, FilesWithProof: 50, ExactEdges: 300},
		Compiler: []registry.CheckedLanguage{{Language: "python", Files: 80, Checked: 80, ExactEdges: 579}},
	})
	if !strings.Contains(proven, "88% of relationships are compiler-proven") || strings.Contains(proven, "Raise it") {
		t.Errorf("fully checked verdict = %q", proven)
	}

	sfcAndRuby := qualityVerdict(statusReport{Edges: 200, Compiler: []registry.CheckedLanguage{
		{Language: "ruby", Files: 40}, {Language: "svelte", Files: 25},
	}})
	if !strings.Contains(sfcAndRuby, "Ruby (40 files)") || !strings.Contains(sfcAndRuby, "Svelte (25 files)") {
		t.Errorf("ruby/svelte missing from qualityVerdict: %q", sfcAndRuby)
	}
}

// A parsed-only language whose indexer ran and failed is raised by reading
// why it failed, not by installing it.
func TestQualityVerdictPointsAtAFailedRun(t *testing.T) {
	parallelTest(t)
	st := statusReport{Edges: 100, Compiler: []registry.CheckedLanguage{{Language: "java", Files: 285}}}
	es := enrich.State{Steps: []enrich.Step{{Project: ".", Indexer: "scip-java", Status: "failed", Code: "compile_error"}}}
	v := qualityVerdictWith(st, es)
	if !strings.Contains(v, "Raise it: 'graphlume enrich status' shows why scip-java failed.") {
		t.Errorf("verdict = %q", v)
	}
	if !strings.Contains(qualityVerdict(st), "graphlume indexers list") {
		t.Errorf("with no failed run the verdict should still point to indexers list: %q", qualityVerdict(st))
	}
}

// C-14: a Go file with nothing to prove, or only SQL edges, is not unproven.
func TestQualityVerdictCountsOnlyGoFilesWithGradedCode(t *testing.T) {
	parallelTest(t)
	all := qualityVerdict(statusReport{Edges: 1000,
		GoTypes: &goTypesStatus{GoFiles: 100, FilesWithProof: 60, ExactEdges: 500}})
	if strings.Contains(all, "Go (") {
		t.Errorf("files with nothing to prove were called unproven:\n%s", all)
	}
	some := qualityVerdict(statusReport{Edges: 1000,
		GoTypes: &goTypesStatus{GoFiles: 100, FilesWithProof: 60, GradedOnlyFiles: 19, ExactEdges: 500}})
	if !strings.Contains(some, "Go (19 files unproven)") {
		t.Errorf("verdict = %q", some)
	}
}
