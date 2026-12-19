package cli

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// csvPairs (exact only when asked) is the "source>target" set of an edge list, kind and tier dropped:
// the importer decides both for itself, the pair is what must survive.
func csvPairs(t *testing.T, out string, onlyExact bool) []string {
	t.Helper()
	var pairs []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, ",")
		// stderr is folded into the output: keep only the four-column rows.
		if len(f) != 4 || f[0] == "source" {
			continue
		}
		if onlyExact && f[3] != "exact" {
			continue
		}
		pairs = append(pairs, f[0]+">"+f[1])
	}
	sort.Strings(pairs)
	return pairs
}

// TestSCIPImportRefusesGraphLumesOwnExport: what `export --format scip`
// writes is the index's own edges, heuristic ones included, in a lossy form.
// `scip import` stored them as exact compiler edges (CLI end-to-end CFG-2:
// 267 new exact rows on gitleaks); it now refuses the file and leaves the
// index as it was.
func TestSCIPImportRefusesGraphLumesOwnExport(t *testing.T) {
	parallelTest(t)
	src := indexedProject(t)
	if len(csvPairs(t, mustRun(t, src, "export", "--format", "csv"), false)) == 0 {
		t.Fatal("the fixture index has no edges; the refusal proves nothing")
	}

	scipPath := filepath.Join(t.TempDir(), "out.scip")
	if out, err := run(t, src, "export", "--format", "scip", "--out", scipPath); err != nil {
		t.Fatalf("export scip: %v\n%s", err, out)
	}
	if fi, err := os.Stat(scipPath); err != nil || fi.Size() == 0 {
		t.Fatalf("no scip file written: %v", err)
	}

	fresh := indexedProject(t)
	before := csvPairs(t, mustRun(t, fresh, "export", "--format", "csv"), true)
	out, err := run(t, fresh, "scip", "import", scipPath)
	if err == nil {
		t.Fatalf("scip import accepted GraphLume's own export:\n%s", out)
	}
	if !strings.Contains(err.Error()+out, "graphlume export") {
		t.Errorf("the refusal does not say why: %v\n%s", err, out)
	}
	after := csvPairs(t, mustRun(t, fresh, "export", "--format", "csv"), true)
	if strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("a refused import changed the exact edges\n got: %v\nwant: %v", after, before)
	}
}

// TestSCIPExportHonoursMinConfidence: a floor above every fact's tier leaves a
// SCIP index with no definitions and no occurrences.
func TestSCIPExportHonoursMinConfidence(t *testing.T) {
	parallelTest(t)
	root := indexedProject(t)
	all := filepath.Join(t.TempDir(), "all.scip")
	none := filepath.Join(t.TempDir(), "none.scip")
	if out, err := run(t, root, "export", "--format", "scip", "--out", all); err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	if out, err := run(t, root, "export", "--format", "scip", "--min-confidence", "exact", "--out", none); err != nil {
		t.Fatalf("export exact: %v\n%s", err, out)
	}
	a, _ := os.ReadFile(all)
	n, _ := os.ReadFile(none)
	if !strings.Contains(string(a), "graphlume confidence: ") {
		t.Error("the tier is not in the symbol metadata")
	}
	if strings.Contains(string(n), "graphlume confidence: ") {
		t.Errorf("--min-confidence exact still exported facts below the floor (%d bytes)", len(n))
	}
	if len(n) >= len(a) {
		t.Errorf("a higher floor did not shrink the export: %d >= %d", len(n), len(a))
	}
}
