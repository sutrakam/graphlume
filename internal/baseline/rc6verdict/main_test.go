package main

import (
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

func TestVerdictFromDir(t *testing.T) {
	dir := t.TempDir()
	put := func(label string, cov float64, busy int) {
		b := baseline.Baseline{Version: baseline.Version, Label: label,
			Coverage: &baseline.Coverage{Coverage: cov}, Enrich: &baseline.EnrichLog{Busy: busy}}
		if err := baseline.Write(filepath.Join(dir, label+".json"), b); err != nil {
			t.Fatal(err)
		}
	}
	for _, rep := range []string{"1", "2", "3"} {
		put("A-"+rep+"-001", 0.5, 0)
		put("A-"+rep+"-002", 0.9, 0)
		put("B-"+rep+"-001", 0.5, 0)
		put("B-"+rep+"-002", 0.8, 2)
		put("C-"+rep+"-001", 0.5, 0)
		put("C-"+rep+"-002", 0.9, 0)
	}
	v, err := verdictFromDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v.H1 != "holds" || v.CovA != 0.9 || v.CovB != 0.8 {
		t.Fatalf("verdict = %+v", v)
	}
}
