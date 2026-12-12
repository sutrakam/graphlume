package coverage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A floor holds with the margin: 2 points below it passes, more fails, and
// the report lists every package, floored or not.
func TestCheckFloorsAllowsTheMargin(t *testing.T) {
	got := map[string]float64{"internal/a": 78.5, "internal/b": 77.9, "internal/c": 10}
	floors := map[string]float64{"internal/a": 80, "internal/b": 80, "internal/gone": 50}
	report, failures := checkFloors(got, 70, floors, 2)
	if len(failures) != 2 ||
		!strings.Contains(failures[0], "internal/b") || !strings.Contains(failures[1], "internal/gone") {
		t.Fatalf("failures = %q; want internal/b (2.1 below) and internal/gone (no statements)", failures)
	}
	for _, want := range []string{
		"| internal/a | 78.5% | 80.0% | ok |",
		"| internal/b | 77.9% | 80.0% | **below floor** |",
		"| internal/c | 10.0% | | |",
		"| internal/gone | not in this run | 50.0% | **missing** |",
		"Total: 70.0%",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
}

// With no margin a floor is exact, which is how the weekly floors are held.
func TestCheckFloorsWithoutMarginIsExact(t *testing.T) {
	_, failures := checkFloors(map[string]float64{"internal/a": 79.9}, 85, map[string]float64{"internal/a": 80, "TOTAL": 85}, 0)
	if len(failures) != 1 || !strings.Contains(failures[0], "internal/a") {
		t.Fatalf("failures = %q; want internal/a alone", failures)
	}
}

// Every line of the CI floors file parses, and names a package that exists.
func TestCIFloorsFileNamesRealPackages(t *testing.T) {
	floors, err := readFloors("ci-floors.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(floors) == 0 {
		t.Fatal("ci-floors.txt has no floors")
	}
	for name := range floors {
		if name == "TOTAL" {
			t.Error("ci-floors.txt must not hold a TOTAL: the CI profile leaves internal/cli out, so its total is not the module's")
			continue
		}
		if fi, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(name))); err != nil || !fi.IsDir() {
			t.Errorf("ci-floors.txt names %s, which is not a package directory", name)
		}
	}
}
