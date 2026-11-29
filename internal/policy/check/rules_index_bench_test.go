package check

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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

var (
	diskOnce  sync.Once
	diskReg   *registry.Registry
	diskRunID int64
	diskDir   string
)

// syntheticDiskRegistry is the same 100k-symbol index written to a file, as
// every real index is. Its directory outlives the benchmark that built it
// (shared through sync.Once) and is removed by TestMain when the test binary
// is done.
func syntheticDiskRegistry(b *testing.B) (*registry.Registry, int64) {
	b.Helper()
	diskOnce.Do(func() {
		dir, err := os.MkdirTemp("", "graphlume-policy-bench-")
		if err != nil {
			b.Fatal(err)
		}
		diskDir = dir
		spec := captest.DefaultSyntheticSpec()
		spec.Path = filepath.Join(dir, "index.db")
		deps, runID, _ := captest.BuildSynthetic(b, spec)
		reg, ok := deps.Registry.(*registry.Registry)
		if !ok {
			b.Fatal("the synthetic fixture did not return the real registry")
		}
		diskReg, diskRunID = reg, runID
	})
	if diskReg == nil {
		b.Fatal("the on-disk synthetic fixture failed to build in an earlier benchmark")
	}
	return diskReg, diskRunID
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, dir := range []string{diskDir, writeDir} {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}
	os.Exit(code)
}

// BenchmarkPolicyRules100kSymbols is the cost of each whole-graph policy
// rule, alone and together, on a 100,000-symbol index held in memory, the
// index read included. It is reported, not gated: the gate is the on-disk
// variant below, which is what users run.
func BenchmarkPolicyRules100kSymbols(b *testing.B) {
	reg, runID := syntheticRegistry(b)
	benchPolicyRules(b, reg, runID)
}

// BenchmarkPolicyRules100kSymbolsOnDisk is the gate: each rule under 100 ms
// (ROADMAP §3.2 sets 100 ms p95 for all of them).
func BenchmarkPolicyRules100kSymbolsOnDisk(b *testing.B) {
	reg, runID := syntheticDiskRegistry(b)
	benchPolicyRules(b, reg, runID)
}

// benchPolicyRules runs each whole-graph rule, alone and together, against
// the given index. no_new_cycles is given a diff of five files, since with
// no changed file it reads nothing.
func benchPolicyRules(b *testing.B, reg *registry.Registry, runID int64) {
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
