package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

func TestDoctorBaselineWritesTheIndexMeasurements(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	trace := filepath.Join(t.TempDir(), "trace.json")
	if err := os.WriteFile(trace, []byte(`{"traceEvents":[{"name":"index","ph":"X","ts":0,"dur":1500000,"pid":1,"tid":1}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(t.TempDir(), "base.json")
	if out, err := run(t, root, "doctor", "--baseline", "--baseline-out", outPath, "--baseline-label", "test", "--trace-in", trace); err != nil {
		t.Fatalf("doctor --baseline: %v\n%s", err, out)
	}
	b, err := baseline.Load(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != baseline.Version || b.Label != "test" || b.Disk.DatabaseBytes <= 0 || b.Phases["index"] != 1500 {
		t.Fatalf("baseline = %+v", b)
	}
	if _, ok := b.Rows["files"]; !ok {
		t.Fatalf("rows lack files: %v", b.Rows)
	}
}

func TestDoctorBaselineCompareExitsOneOnARegression(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	dir := t.TempDir()
	base := baseline.Baseline{Version: baseline.Version, Phases: map[string]float64{"index": 1000}}
	ok := baseline.Baseline{Version: baseline.Version, Phases: map[string]float64{"index": 1020}}
	slow := baseline.Baseline{Version: baseline.Version, Phases: map[string]float64{"index": 2000}}
	for name, b := range map[string]baseline.Baseline{"base.json": base, "ok.json": ok, "slow.json": slow} {
		if err := baseline.Write(filepath.Join(dir, name), b); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(t, root, "doctor", "--compare-to", filepath.Join(dir, "base.json"), "--current", filepath.Join(dir, "ok.json")); err != nil {
		t.Fatalf("within tolerance: %v\n%s", err, out)
	}
	out, err := run(t, root, "doctor", "--compare-to", filepath.Join(dir, "base.json"), "--current", filepath.Join(dir, "slow.json"))
	var ee *ExitCodeError
	if !errors.As(err, &ee) || ee.Code != 1 {
		t.Fatalf("a regression: err = %v, want exit code 1\n%s", err, out)
	}
	if !strings.Contains(out, "phases.index") {
		t.Fatalf("output does not name the regressed measurement:\n%s", out)
	}
	jout, err := run(t, root, "--json", "doctor", "--compare-to", filepath.Join(dir, "base.json"), "--current", filepath.Join(dir, "slow.json"))
	var regs []baseline.Regression
	if jerr := json.Unmarshal([]byte(jout), &regs); jerr != nil || len(regs) != 1 {
		t.Fatalf("--json output = %q (%v), err %v", jout, jerr, err)
	}
}
