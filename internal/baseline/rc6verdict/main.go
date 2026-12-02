// Command rc6verdict applies the root-cause-6 decision rule to a directory of
// baselines written by scripts/bench/rc6-measure.sh. Each file's label is
// <condition>-<repetition>-<sample>, condition A, B or C.
//
//	go run ./internal/baseline/rc6verdict <dir>
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/baseline"
)

func verdictFromDir(dir string) (baseline.RC6Verdict, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return baseline.RC6Verdict{}, err
	}
	type sample struct {
		seq string
		b   baseline.Baseline
	}
	runs := map[string]map[string][]sample{} // condition -> repetition -> samples
	for _, p := range paths {
		b, err := baseline.Load(p)
		if err != nil {
			return baseline.RC6Verdict{}, err
		}
		parts := strings.SplitN(b.Label, "-", 3)
		if len(parts) != 3 || b.Coverage == nil {
			continue
		}
		if runs[parts[0]] == nil {
			runs[parts[0]] = map[string][]sample{}
		}
		runs[parts[0]][parts[1]] = append(runs[parts[0]][parts[1]], sample{parts[2], b})
	}
	collect := func(cond string) []baseline.RC6Run {
		var out []baseline.RC6Run
		reps := make([]string, 0, len(runs[cond]))
		for r := range runs[cond] {
			reps = append(reps, r)
		}
		sort.Strings(reps)
		for _, rep := range reps {
			ss := runs[cond][rep]
			sort.Slice(ss, func(i, j int) bool { return ss[i].seq < ss[j].seq })
			var r baseline.RC6Run
			for _, s := range ss {
				r.Coverage = append(r.Coverage, s.b.Coverage.Coverage)
				r.Unmatched = s.b.Coverage.JoinUnmatchedShare
				if s.b.Enrich != nil {
					r.Busy = max(r.Busy, s.b.Enrich.Busy+s.b.Enrich.GaveUp)
				}
			}
			out = append(out, r)
		}
		return out
	}
	a, b, c := collect("A"), collect("B"), collect("C")
	if len(a) == 0 || len(b) == 0 || len(c) == 0 {
		return baseline.RC6Verdict{}, fmt.Errorf("%s: need samples for A, B and C; have %d, %d, %d repetitions", dir, len(a), len(b), len(c))
	}
	return baseline.DecideRC6(a, b, c), nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: rc6verdict <dir>")
		os.Exit(2)
	}
	v, err := verdictFromDir(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
	fmt.Printf("H1 (lock contention loses proof): %s   cov A %.3f  B %.3f  C %.3f  busy in B %d\n", v.H1, v.CovA, v.CovB, v.CovC, v.BusyB)
	fmt.Printf("H0b (join loses proof): %v   unmatched share %.3f\n", v.H0b, v.Unmatched)
	fmt.Printf("H0c (sawtooth under edits): %v\n", v.H0c)
	for _, n := range v.Notes {
		fmt.Println("note:", n)
	}
}
