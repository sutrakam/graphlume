package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/pipeline"
	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
)

// expressjs/express, planned as TypeScript: scip-typescript ran and matched 64
// of 6,781 definitions, and resolve reported the step like any other. Both
// forms now say it is degraded and give the share.
func TestResolveReportsACompilerStepThatMatchedLittleAsDegraded(t *testing.T) {
	o := pipeline.CompilerIndexOutcome{Steps: []pipeline.CompilerIndexStep{{
		Language: "typescript", Dir: ".", Indexer: "scip-typescript", Ran: true,
		Import: scipimport.ImportResult{SymbolsMatched: 64, SymbolsUnmatched: 6717},
	}}}
	steps := compilerIndexersJSON(config.AccuracyAuto, o)["steps"].([]map[string]any)
	if steps[0]["status"] != "degraded" || !strings.Contains(steps[0]["degraded"].(string), "64 of 6781") {
		t.Errorf("JSON step %v, want status degraded with the match count", steps[0])
	}
	var b bytes.Buffer
	renderCompilerIndexers(&b, config.AccuracyAuto, o)
	if !strings.Contains(b.String(), "degraded: 64 of 6781 compiler definitions (0.9%) matched the index") {
		t.Errorf("summary does not say the step is degraded:\n%s", b.String())
	}
	if enrichStatusMark("degraded", "low_match") == enrichStatusMark("done", "") {
		t.Error("a degraded enrich step carries the mark of a successful one")
	}
}
