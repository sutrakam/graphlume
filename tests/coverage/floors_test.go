// Package coverage holds GraphLume's per-package coverage floors (audit plan
// 6). The numbers are cross-package: a function counts as covered when any
// test in the module ran it, which is what go test -coverpkg=./... measures.
// A per-package profile credits a function only to its own package's tests,
// and on 2026-11-30 that made internal/policy look 36% covered when it was 91%.
package coverage

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/sutrakam/graphlume/"

// packageCoverage reads a profile and returns each package's statement
// coverage and the total. A -coverpkg=./... profile lists one block once per
// test binary that compiled it; a block is covered when any of them hit it.
func packageCoverage(profile string) (map[string]float64, float64, error) {
	f, err := os.Open(profile) //nolint:gosec // G304: a path the caller names
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	type block struct {
		stmts int
		hit   bool
	}
	blocks := map[string]block{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		// github.com/x/y/file.go:12.3,14.5 2 1
		cut := strings.LastIndexByte(line, ' ')
		cut2 := -1
		if cut > 0 {
			cut2 = strings.LastIndexByte(line[:cut], ' ')
		}
		if cut2 < 0 || !strings.Contains(line[:cut2], ":") {
			return nil, 0, fmt.Errorf("%s: not a coverage line: %q", profile, line)
		}
		count, err1 := strconv.Atoi(line[cut+1:])
		stmts, err2 := strconv.Atoi(line[cut2+1 : cut])
		if err1 != nil || err2 != nil {
			return nil, 0, fmt.Errorf("%s: not a coverage line: %q", profile, line)
		}
		key := line[:cut2]
		b := blocks[key]
		b.stmts, b.hit = stmts, b.hit || count > 0
		blocks[key] = b
	}
	if err := sc.Err(); err != nil {
		return nil, 0, err
	}
	per := map[string][2]int{}
	var all, hit int
	for key, b := range blocks {
		file := key[:strings.IndexByte(key, ':')]
		pkg := strings.TrimPrefix(path.Dir(file), module)
		p := per[pkg]
		p[0] += b.stmts
		all += b.stmts
		if b.hit {
			p[1] += b.stmts
			hit += b.stmts
		}
		per[pkg] = p
	}
	out := map[string]float64{}
	for pkg, p := range per {
		if p[0] > 0 {
			out[pkg] = 100 * float64(p[1]) / float64(p[0])
		}
	}
	return out, 100 * float64(hit) / float64(max(all, 1)), nil
}

// readFloors reads "package percent" lines; # starts a comment; TOTAL is the
// whole module.
func readFloors(name string) (map[string]float64, error) {
	b, err := os.ReadFile(name) //nolint:gosec // G304: a file next to this test
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for i, line := range strings.Split(string(b), "\n") {
		if j := strings.IndexByte(line, '#'); j >= 0 {
			line = line[:j]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(f[len(f)-1], 64)
		if len(f) != 2 || err != nil {
			return nil, fmt.Errorf("%s:%d: want \"<package> <percent>\", got %q", name, i+1, line)
		}
		out[f[0]] = v
	}
	return out, nil
}

func TestPackageCoverageMergesBlocksAcrossTestBinaries(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.out")
	if err := os.WriteFile(p, []byte("mode: set\n"+
		module+"internal/a/a.go:1.1,2.1 3 0\n"+
		module+"internal/a/a.go:1.1,2.1 3 1\n"+ // the same block, hit by another binary
		module+"internal/a/a.go:3.1,4.1 1 0\n"+
		module+"internal/b/b.go:1.1,9.1 4 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, total, err := packageCoverage(p)
	if err != nil {
		t.Fatal(err)
	}
	if got["internal/a"] != 75 || got["internal/b"] != 100 {
		t.Errorf("per package = %v; want internal/a 75 (3 of 4 statements), internal/b 100", got)
	}
	if total != 87.5 {
		t.Errorf("total = %.1f; want 87.5 (7 of 8 statements)", total)
	}
}

func TestPackageCoverageRefusesALineThatIsNotCoverage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.out")
	if err := os.WriteFile(p, []byte("mode: set\nnot-a-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := packageCoverage(p); err == nil || !strings.Contains(err.Error(), "not a coverage line") {
		t.Errorf("err = %v; want a refusal naming the line", err)
	}
}

// TestCoverageMeetsTheFloors needs a whole-suite profile, which takes about
// twelve minutes to make, so it skips unless GRAPHLUME_COVER_PROFILE names one.
// The weekly workflow sets it.
func TestCoverageMeetsTheFloors(t *testing.T) {
	profile := os.Getenv("GRAPHLUME_COVER_PROFILE")
	if profile == "" {
		t.Skip("set GRAPHLUME_COVER_PROFILE to a go test -coverpkg=./... profile to check the floors")
	}
	got, total, err := packageCoverage(profile)
	if err != nil {
		t.Fatal(err)
	}
	floors, err := readFloors("floors.txt")
	if err != nil {
		t.Fatal(err)
	}
	report, failures := checkFloors(got, total, floors, 0)
	t.Log("\n" + report)
	for _, f := range failures {
		t.Error(f)
	}
}

// TestCoverageHoldsTheCIFloors checks the profile the CI test job makes
// (go test -coverprofile, each package credited only with its own tests, and
// internal/cli left out because it runs sharded) against ci-floors.txt, with a
// margin of two points: a run fails on a real drop, not on noise. It skips
// unless GRAPHLUME_CI_COVER_PROFILE names the profile, and appends its report
// to the file GRAPHLUME_COVER_SUMMARY names (the job summary in CI).
func TestCoverageHoldsTheCIFloors(t *testing.T) {
	profile := os.Getenv("GRAPHLUME_CI_COVER_PROFILE")
	if profile == "" {
		t.Skip("set GRAPHLUME_CI_COVER_PROFILE to the CI test job's go test -coverprofile profile")
	}
	got, total, err := packageCoverage(profile)
	if err != nil {
		t.Fatal(err)
	}
	floors, err := readFloors("ci-floors.txt")
	if err != nil {
		t.Fatal(err)
	}
	report, failures := checkFloors(got, total, floors, ciMargin)
	if out := os.Getenv("GRAPHLUME_COVER_SUMMARY"); out != "" {
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: a path the caller names
		if err != nil {
			t.Fatal(err)
		}
		_, werr := f.WriteString(report)
		if cerr := f.Close(); werr != nil || cerr != nil {
			t.Fatal(werr, cerr)
		}
	}
	t.Log("\n" + report)
	for _, f := range failures {
		t.Error(f)
	}
}

// ciMargin is how far below its CI floor a package may fall before the run
// fails.
const ciMargin = 2

// checkFloors holds each floored package (TOTAL is the whole profile) to its
// floor less margin. It returns a Markdown report listing every package in
// the profile, and one failure per package below its floor or missing from the
// profile.
func checkFloors(got map[string]float64, total float64, floors map[string]float64, margin float64) (string, []string) {
	var b strings.Builder
	var failures []string
	fmt.Fprintf(&b, "### Coverage by package\n\nTotal: %.1f%% of statements. ", total)
	fmt.Fprintf(&b, "A floored package fails the run when it is more than %g points below its floor.\n\n", margin)
	b.WriteString("| Package | Coverage | Floor | |\n|---|---:|---:|---|\n")
	if floor, ok := floors["TOTAL"]; ok {
		mark := "ok"
		if total < floor-margin {
			mark = "**below floor**"
			failures = append(failures, fmt.Sprintf("TOTAL: %.1f%% of statements covered, below its floor of %.1f%%", total, floor))
		}
		fmt.Fprintf(&b, "| TOTAL | %.1f%% | %.1f%% | %s |\n", total, floor, mark)
	}
	names := make([]string, 0, len(got)+len(floors))
	for name := range got {
		names = append(names, name)
	}
	for name := range floors {
		if _, ok := got[name]; !ok && name != "TOTAL" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		have, measured := got[name]
		floor, floored := floors[name]
		switch {
		case !measured:
			fmt.Fprintf(&b, "| %s | not in this run | %.1f%% | **missing** |\n", name, floor)
			failures = append(failures, fmt.Sprintf("%s has a floor and no statements in the profile; fix its path or remove the line", name))
		case !floored:
			fmt.Fprintf(&b, "| %s | %.1f%% | | |\n", name, have)
		case have < floor-margin:
			fmt.Fprintf(&b, "| %s | %.1f%% | %.1f%% | **below floor** |\n", name, have, floor)
			failures = append(failures, fmt.Sprintf("%s: %.1f%% of statements covered, below its floor of %.1f%%", name, have, floor))
		default:
			fmt.Fprintf(&b, "| %s | %.1f%% | %.1f%% | ok |\n", name, have, floor)
		}
	}
	return b.String(), failures
}
