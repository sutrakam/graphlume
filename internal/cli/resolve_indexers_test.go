package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scipimport"
)

// The same "not installed" sentence for every project of a language is printed
// once, with the count, not once per project.
func TestRenderCompilerIndexersGroupsIdenticalSkips(t *testing.T) {
	parallelTest(t)
	skip := "scip-dotnet is not installed"
	o := pipeline.CompilerIndexOutcome{Steps: []pipeline.CompilerIndexStep{
		{Indexer: "scip-dotnet", Language: "csharp", Dir: "a", Skipped: skip},
		{Indexer: "scip-dotnet", Language: "csharp", Dir: "b", Skipped: skip},
		{Indexer: "scip-dotnet", Language: "csharp", Dir: "c", Skipped: skip},
		{Indexer: "scip-typescript", Language: "typescript", Dir: "web", Skipped: "scip-typescript exited 1 for typescript at web"},
	}}
	var b bytes.Buffer
	renderCompilerIndexers(&b, config.AccuracyAuto, o)
	out := b.String()
	if n := strings.Count(out, skip); n != 1 {
		t.Fatalf("the repeated skip was printed %d times:\n%s", n, out)
	}
	if !strings.Contains(out, "the same for 3 projects") {
		t.Errorf("the count is missing:\n%s", out)
	}
	if !strings.Contains(out, "exited 1 for typescript at web") {
		t.Errorf("a distinct skip was dropped:\n%s", out)
	}
}

func TestRenderCompilerIndexersSurfacesPromotionDiagnostics(t *testing.T) {
	parallelTest(t)
	o := pipeline.CompilerIndexOutcome{Steps: []pipeline.CompilerIndexStep{
		{
			Indexer: "scip-typescript", Language: "typescript", Dir: ".", Ran: true,
			Import: scipimport.ImportResult{
				Ingest:           scip.Stats{DocumentsMatched: 5},
				SymbolsMatched:   0,
				SymbolsUnmatched: 12,
				Promote:          scip.PromoteStats{Promoted: 3, Ambiguous: 2, NameMismatch: 1, Receivers: 4},
			},
		},
	}}
	var b bytes.Buffer
	renderCompilerIndexers(&b, config.AccuracyAuto, o)
	out := b.String()
	for _, want := range []string{
		"7 call line(s) stayed REFERENCES (2 ambiguous pairing, 1 name mismatch, 4 receiver targets)",
		"warning: 0 of 12 compiler definition(s) matched the index",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
	j := compilerIndexersJSON(config.AccuracyAuto, o)
	steps := j["steps"].([]map[string]any)
	if steps[0]["calls_ambiguous"] != 2 || steps[0]["symbols_unmatched"] != 12 {
		t.Errorf("unexpected JSON diagnostics: %+v", steps[0])
	}
}
