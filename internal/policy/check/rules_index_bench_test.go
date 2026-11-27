package check

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

var (
	indexOnce  sync.Once
	indexReg   *registry.Registry
	indexRunID int64
)

// syntheticRegistry is captest's 100,000-symbol index (1,000 files in 100
// packages, about half a million edges) in a real SQLite registry, built
// once per test binary: unlike syntheticIndex, the rules here pay for
// reading the index the way `graphlume policy check` does.
func syntheticRegistry(b *testing.B) (*registry.Registry, int64) {
	b.Helper()
	indexOnce.Do(func() {
		deps, runID, _ := captest.BuildSynthetic(b, captest.DefaultSyntheticSpec())
		reg, ok := deps.Registry.(*registry.Registry)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real registry")
		}
		indexReg, indexRunID = reg, runID
	})
	if indexReg == nil {
		b.Fatal("the synthetic fixture failed to build in an earlier benchmark")
	}
	return indexReg, indexRunID
}

// BenchmarkPolicyRules100kSymbols is the cost of each whole-graph policy
// rule, alone and together, on a 100,000-symbol index, the index read
// included. ROADMAP §3.2 sets the gate at 100 ms p95 for all of them.
// no_new_cycles is given a diff of five files, since with no changed file it
// reads nothing.
func BenchmarkPolicyRules100kSymbols(b *testing.B) {
	reg, runID := syntheticRegistry(b)
	changed := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		changed = append(changed, fmt.Sprintf("pkg%d/file%d.go", i*20, i*200))
	}
	diff := func(context.Context, model.Confidence) (impact.DiffReport, error) {
		return impact.DiffReport{ChangedFiles: changed}, nil
	}
	forbid := []policy.ForbidEdge{
		{Name: "low packages never reach high ones", From: "pkg1*/**", To: "pkg9*/**"},
		{From: "pkg2*/**", To: "pkg3*/**", MinConfidence: "high"},
	}
	rules := []struct {
		name string
		p    policy.Policy
	}{
		{"no_new_cycles", policy.Policy{NoNewCycles: &policy.NoNewCycles{Level: policy.LevelPackage}}},
		{"max_out_degree", policy.Policy{MaxOutDegree: &policy.MaxOutDegree{Limit: 40}}},
		{"forbid_edge", policy.Policy{ForbidEdge: forbid}},
		{"acyclic_packages", policy.Policy{Acyclic: &policy.AcyclicPackages{}}},
		{"all", policy.Policy{
			NoNewCycles:  &policy.NoNewCycles{Level: policy.LevelPackage},
			MaxOutDegree: &policy.MaxOutDegree{Limit: 40},
			ForbidEdge:   forbid,
			Acyclic:      &policy.AcyclicPackages{},
		}},
	}
	for _, r := range rules {
		b.Run(r.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				res, err := Evaluate(context.Background(), Env{Policy: r.p, Reg: reg, RunID: runID, Diff: diff})
				if err != nil {
					b.Fatal(err)
				}
				if len(res.Evaluated) == 0 {
					b.Fatal("no rule was evaluated")
				}
			}
		})
	}
}
