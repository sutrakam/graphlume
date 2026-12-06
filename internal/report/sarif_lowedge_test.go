package report

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/architecture"
	"github.com/satyendrakumarsingh/graphlume/internal/engine"
)

// The invariant: SARIF never reports a finding on a `low` edge at level
// error, whatever engine.edge_correctness says, so a code scanning gate that
// fails on error never fails on one.

func TestSARIFLowEdgeIsANoteWithTheSwitchOff(t *testing.T) {
	defer engine.SwapEdgeCorrectness(false)()
	cases := []struct{ sev, conf, want string }{
		{"high", "low", "note"},
		{"medium", "low", "note"},
		// Only low is capped with the switch off; the rest is unchanged.
		{"high", "medium", "error"},
		{"high", "high", "error"},
		{"high", "exact", "error"},
		{"high", "", "error"},
	}
	for _, c := range cases {
		log := BuildSARIF("test", []Finding{{RuleID: "r", Severity: c.sev, Confidence: c.conf, Path: "a.go", Message: "m"}})
		if got := log.Runs[0].Results[0].Level; got != c.want {
			t.Errorf("severity %s confidence %q: level %s, want %s", c.sev, c.conf, got, c.want)
		}
	}
}

func TestFromDataViolationsCarriesThePathConfidence(t *testing.T) {
	vs := []architecture.DataViolation{{
		RuleID: "pci", Severity: "high", Verdict: "forbidden",
		Path: architecture.DataPath{Endpoint: "GET /x", Table: "cards", Confidence: "low",
			Steps: []architecture.PathStep{{Symbol: "h", FilePath: "a.go", Line: 1}}},
	}}
	fs := FromDataViolations(vs)
	if len(fs) != 1 || fs[0].Confidence != "low" {
		t.Fatalf("findings %+v: want one at the path's confidence, low", fs)
	}
	for _, on := range []bool{true, false} {
		func() {
			defer engine.SwapEdgeCorrectness(on)()
			log := BuildSARIF("test", fs)
			if got := log.Runs[0].Results[0].Level; got != "note" {
				t.Errorf("switch %v: low data path at level %s, want note", on, got)
			}
		}()
	}
}
