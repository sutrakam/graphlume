package verify

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/compile"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

func TestARankingExclusionIsALead(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	c := seededContract(t)
	for i := range c.OutOfScope {
		c.OutOfScope[i].Origin = compile.OriginRanking
	}
	rep := verifyOrFail(t, New(), c, []string{controllerPath, servicePath, testPath, reportPath})
	f, ok := findingOfKind(rep, KindOutOfScopeEdit)
	if !ok {
		t.Fatalf("no finding for an edit the ranker had left out: %+v", rep.Findings)
	}
	if f.Standing != StandingLead || f.Severity == "high" {
		t.Fatalf("standing %s severity %s, want a lead below high", f.Standing, f.Severity)
	}
	if !strings.Contains(f.Summary, "context pack") {
		t.Errorf("summary does not say where the exclusion came from: %q", f.Summary)
	}
	if rep.Disposition == DispositionFail {
		t.Error("a ranking exclusion failed the verification")
	}
}

func TestAnExplicitExclusionIsStillAFact(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	c := seededContract(t)
	for i := range c.OutOfScope {
		c.OutOfScope[i].Origin = ""
	}
	rep := verifyOrFail(t, New(), c, []string{controllerPath, servicePath, testPath, reportPath})
	f, _ := findingOfKind(rep, KindOutOfScopeEdit)
	if f.Standing != StandingFact {
		t.Fatalf("standing %s, want fact for an entry with no origin", f.Standing)
	}
}
