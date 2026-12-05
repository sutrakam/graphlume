package report

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

func TestSARIFLevelIsCappedByConfidence(t *testing.T) {
	defer engine.SwapEdgeCorrectness(true)()
	cases := []struct{ sev, conf, want string }{
		{"high", "exact", "error"},
		{"high", "high", "error"},
		{"high", "medium", "warning"},
		{"high", "low", "note"},
		{"medium", "low", "note"},
		{"high", "", "error"},
	}
	for _, c := range cases {
		log := BuildSARIF("test", []Finding{{RuleID: "r", Severity: c.sev, Confidence: c.conf, Path: "a.go", Message: "m"}})
		if got := log.Runs[0].Results[0].Level; got != c.want {
			t.Errorf("severity %s confidence %q: level %s, want %s", c.sev, c.conf, got, c.want)
		}
	}
}

// With the switch off, the medium cap does not apply. The low cap does: SARIF
// never reports a `low` edge at level error, whatever the switch says (see
// TestSARIFLowEdgeIsANoteWithTheSwitchOff), so this case uses a medium edge.
func TestSARIFLevelUncappedWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	log := BuildSARIF("test", []Finding{{RuleID: "r", Severity: "high", Confidence: "medium", Path: "a.go", Message: "m"}})
	if got := log.Runs[0].Results[0].Level; got != "error" {
		t.Fatalf("level %s, want error with the switch off", got)
	}
}
