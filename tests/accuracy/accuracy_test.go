package accuracy

import (
	"context"
	"testing"
)

func TestAccuracyGroundTruthIndependent(t *testing.T) {
	for _, bad := range []string{"", "graphlume", "scip", "compiler:graphlume@1", "compiler:scip-go", "auto"} {
		if ValidProvenance(bad) == nil {
			t.Errorf("provenance %q accepted, want rejected", bad)
		}
	}
	for _, ok := range []string{"hand", "compiler:go-types@1.26.0", "compiler:tsc@5.6.2"} {
		if err := ValidProvenance(ok); err != nil {
			t.Errorf("provenance %q rejected: %v", ok, err)
		}
	}
	dirs, err := Corpora("corpora")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no corpora: %v", err)
	}
	for _, d := range dirs {
		if _, err := LoadTruth(d); err != nil {
			t.Errorf("%s: %v", d, err)
		}
	}
}

func TestAccuracyScoreArithmetic(t *testing.T) {
	truth := Truth{Language: "x", Provenance: "hand", Edges: []TruthEdge{
		{"CALLS", "a:f", "b:g"}, {"CALLS", "a:f", "b:h"},
	}}
	got := []Edge{
		{"CALLS", "a:f", "b:g", "high"},
		{"CALLS", "a:f", "b:z", "high"},
		{"CALLS", "a:f", "b:h", "low"},
		{"EXTENDS", "a:f", "b:g", "high"},
	}
	r := Score(truth, got)
	if p, _ := r.Cells["CALLS"]["high"].Precision(); p != 0.5 {
		t.Errorf("high precision = %v, want 0.5", p)
	}
	if rc, _ := r.Recall("CALLS"); rc != 1 {
		t.Errorf("recall = %v, want 1", rc)
	}
	if _, ok := r.Recall("IMPORTS"); ok {
		t.Error("IMPORTS recall defined with no truth")
	}
	if r.Cells["INHERITS"]["high"].Predicted != 1 {
		t.Error("EXTENDS not scored as INHERITS")
	}
}

// Floors from the plan: exact-tier precision >= 0.99, high >= 0.95. A tier
// with nothing predicted has no precision and is not held to a floor.
func TestAccuracyFloors(t *testing.T) {
	floors := map[string]float64{"exact": 0.99, "high": 0.95}
	dirs, _ := Corpora("corpora")
	for _, d := range dirs {
		r, err := ScoreCorpus(context.Background(), d)
		if err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		for _, k := range Kinds {
			for tier, floor := range floors {
				if p, ok := r.Cells[k][tier].Precision(); ok && p < floor {
					t.Errorf("%s %s %s precision %.3f < %.2f", r.Language, k, tier, p, floor)
				}
			}
		}
	}
}
