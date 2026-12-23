package calibration

import "sort"

// Policy is the tier rule. It is part of the published method: change it only
// with a release note.
type Policy struct {
	HighFloor   float64 // LB at or above: high
	MediumFloor float64 // LB at or above: medium; below: low
	Margin      float64 // hysteresis: a tier moves only when LB clears a floor by this much
	MinRepos    int
	MinN        int
	MinCoverage float64
	Resamples   int
	Seed        uint64
}

// DefaultPolicy is the published rule (docs/accuracy.md §Method).
func DefaultPolicy() Policy {
	return Policy{HighFloor: 0.90, MediumFloor: 0.50, Margin: 0.02, MinRepos: 5, MinN: 200, MinCoverage: 0.30,
		Resamples: 10000, Seed: 20261202}
}

func rank(t string) int {
	switch t {
	case TierHigh:
		return 0
	case TierMedium:
		return 1
	}
	return 2
}

func (p Policy) floor(t string) float64 {
	switch t {
	case TierHigh:
		return p.HighFloor
	case TierMedium:
		return p.MediumFloor
	}
	return 0
}

// Aggregate is a cell's evidence as a row, without a tier.
func Aggregate(c Cell, p Policy) Row {
	r := Row{Language: c.Language, Reason: c.Reason}
	var correct, all int
	for _, rc := range c.Repos {
		n := rc.Correct + rc.Wrong
		correct += rc.Correct
		r.N += n
		all += n + rc.Unadjudicable
		if n > 0 {
			r.Repos++
		}
	}
	if all > 0 {
		r.Coverage = float64(r.N) / float64(all)
	}
	if r.N > 0 {
		r.Precision = float64(correct) / float64(r.N)
	}
	r.LB = ClusterLB(c.Repos, p.Resamples, p.Seed)
	r.WilsonLB = Wilson(correct, r.N)
	return r
}

// DecideTier is the tier of a row given the tier it has now (the previous
// table's, or the resolver's own when the cell is new).
func DecideTier(r Row, oracle bool, current string, p Policy) (tier, status string) {
	if current == "" || current == "exact" {
		current = TierLow
	}
	if !oracle {
		if rank(current) < rank(TierMedium) {
			return TierMedium, Uncalibrated
		}
		return current, Uncalibrated
	}
	if r.Repos < p.MinRepos || r.N < p.MinN || r.Coverage < p.MinCoverage {
		return current, Held
	}
	// Up: the strongest tier whose floor the bound clears by the margin.
	for _, t := range []string{TierHigh, TierMedium} {
		if rank(t) < rank(current) && r.LB >= p.floor(t)+p.Margin {
			return t, Calibrated
		}
	}
	// Down: only when the bound falls below the current floor by the margin,
	// and then to the strongest tier whose floor it still reaches.
	if r.LB < p.floor(current)-p.Margin {
		for _, t := range []string{TierHigh, TierMedium, TierLow} {
			if r.LB >= p.floor(t) {
				return t, Calibrated
			}
		}
	}
	return current, Calibrated
}

// Build is the table for cells, given the previous table. Rows are sorted by
// (language, reason), so the output depends only on the evidence.
func Build(cells []Cell, prev []Row, p Policy) []Row {
	before := map[[2]string]string{}
	for _, r := range prev {
		before[[2]string{r.Language, r.Reason}] = r.Tier
	}
	out := make([]Row, 0, len(cells))
	for _, c := range cells {
		r := Aggregate(c, p)
		cur, ok := before[[2]string{c.Language, c.Reason}]
		if !ok {
			cur = c.Observed
		}
		r.Tier, r.Status = DecideTier(r, c.Oracle, cur, p)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language != out[j].Language {
			return out[i].Language < out[j].Language
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}
