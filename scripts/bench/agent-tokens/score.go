package main

import "fmt"

// Result is one task's two numbers: the bytes an agent reads with grep and
// whole-file reads, and the bytes one GraphLume answer is.
type Result struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Baseline int     `json:"baseline_bytes"`
	Answer   int     `json:"graphlume_bytes"`
	Ratio    float64 `json:"ratio"`
	Smaller  bool    `json:"smaller"`
}

// score fills Ratio (graphlume bytes over baseline bytes) and Smaller.
func score(id, kind string, baseline, answer int) Result {
	r := Result{ID: id, Kind: kind, Baseline: baseline, Answer: answer, Smaller: answer < baseline}
	if baseline > 0 {
		r.Ratio = float64(answer) / float64(baseline)
	}
	return r
}

// verdict is the bench's gate: the GraphLume answer must be smaller on at
// least minWins of the tasks, and every task must have been measured. It
// returns an error otherwise, so the script exits non-zero and no claim is
// recorded without its numbers.
func verdict(rs []Result, total, minWins int) error {
	if len(rs) != total {
		return fmt.Errorf("measured %d of %d tasks", len(rs), total)
	}
	wins := 0
	for _, r := range rs {
		if r.Smaller {
			wins++
		}
	}
	if wins < minWins {
		return fmt.Errorf("the GraphLume answer is smaller on %d of %d tasks, need at least %d", wins, total, minWins)
	}
	return nil
}
