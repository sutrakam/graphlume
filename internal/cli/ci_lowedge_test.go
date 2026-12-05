package cli

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

// The legacy `ci check --fail-on-violations` gate never fails on a violation
// resting on a `low` edge, even with engine.edge_correctness off (its
// default): such a violation is reported, but does not exit 2.
func TestLegacyArchitectureGateIgnoresLowEdgesWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	rep := &architecture.Report{Violations: []architecture.Violation{{Confidence: "low"}}}
	if n := gatingArchViolations(rep); n != 0 {
		t.Fatalf("%d gating violations, want 0: a low edge never fails the gate", n)
	}
	rep.Violations = append(rep.Violations, architecture.Violation{Confidence: "medium"}, architecture.Violation{Confidence: "exact"})
	if n := gatingArchViolations(rep); n != 2 {
		t.Fatalf("%d gating violations, want 2: medium and exact still gate with the switch off", n)
	}
}
