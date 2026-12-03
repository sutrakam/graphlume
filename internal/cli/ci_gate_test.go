package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

func TestLegacyArchitectureGateCountsOnlyConfidentViolations(t *testing.T) {
	rep := &architecture.Report{Violations: []architecture.Violation{{Confidence: "medium"}, {Confidence: "low"}}}
	defer engine.SwapEdgeCorrectness(true)()
	if n := gatingArchViolations(rep); n != 0 {
		t.Fatalf("%d gating violations, want 0: none is high or exact", n)
	}
	rep.Violations = append(rep.Violations, architecture.Violation{Confidence: "exact"})
	if n := gatingArchViolations(rep); n != 1 {
		t.Fatalf("%d gating violations, want 1", n)
	}
	engine.SetEdgeCorrectness(false)
	if n := gatingArchViolations(rep); n != 3 {
		t.Fatalf("switch off: %d, want every violation (3)", n)
	}
}
