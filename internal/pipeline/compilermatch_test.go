package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/resolve/scipimport"
)

// expressjs/express: scip-typescript matched 64 of 6,781 definitions, and the
// step was reported done. A tenth matched or more is a normal run.
func TestACompilerStepThatMatchedLittleIsDegraded(t *testing.T) {
	express := CompilerIndexStep{Ran: true, Import: scipimport.ImportResult{SymbolsMatched: 64, SymbolsUnmatched: 6717}}
	if why := express.Degraded(); !strings.Contains(why, "64 of 6781") || !strings.Contains(why, "0.9%") {
		t.Errorf("express step: %q, want degraded with its match rate", why)
	}
	flask := CompilerIndexStep{Ran: true, Import: scipimport.ImportResult{SymbolsMatched: 1793, SymbolsUnmatched: 3234}}
	if why := flask.Degraded(); why != "" {
		t.Errorf("flask step (36%% matched): %q, want not degraded", why)
	}
	if why := (CompilerIndexStep{Skipped: "blocked"}).Degraded(); why != "" {
		t.Errorf("a step that imported nothing: %q, want not degraded (it is skipped)", why)
	}
}
