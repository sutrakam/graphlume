package calibration

import (
	"math"
	"math/rand/v2"
	"sort"
)

// zOneSided95 is the standard normal quantile for a one-sided 95% bound.
const zOneSided95 = 1.6448536269514722

// ClusterLB is the one-sided 95% lower bound of pooled precision, from b
// resamples of the repositories with replacement. Edges of one repository are
// not independent (one name produced 144 wrong edges on one project), so the
// repository is the unit resampled. Deterministic for a seed: repositories are
// sorted by name first, so input order does not matter.
func ClusterLB(repos []RepoCount, b int, seed uint64) float64 {
	rs := make([]RepoCount, 0, len(repos))
	for _, r := range repos {
		if r.Correct+r.Wrong > 0 {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 || b <= 0 {
		return 0
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Repo < rs[j].Repo })
	rng := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)) //nolint:gosec // G404: a seeded PCG on purpose, so the bootstrap interval is reproducible for one corpus; not a security use
	ps := make([]float64, b)
	for i := range ps {
		var c, n int
		for range rs {
			k := rs[rng.IntN(len(rs))]
			c += k.Correct
			n += k.Correct + k.Wrong
		}
		ps[i] = float64(c) / float64(n)
	}
	sort.Float64s(ps)
	return ps[int(0.05*float64(b))]
}

// Wilson is the one-sided 95% Wilson score lower bound for correct of n.
func Wilson(correct, n int) float64 {
	if n <= 0 {
		return 0
	}
	p, z, fn := float64(correct)/float64(n), zOneSided95, float64(n)
	num := p + z*z/(2*fn) - z*math.Sqrt(p*(1-p)/fn+z*z/(4*fn*fn))
	return num / (1 + z*z/fn)
}
