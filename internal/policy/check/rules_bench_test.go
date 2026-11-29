package check

import (
	"context"
	"fmt"
	"math/rand"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// syntheticIndex is 100,000 definitions in 2,000 files across 200 packages,
// with 300,000 dependency edges, seeded so every run is the same index.
func syntheticIndex() fakeFanoutReg {
	r := rand.New(rand.NewSource(1))
	var reg fakeFanoutReg
	for f := 0; f < 2000; f++ {
		reg.files = append(reg.files, model.File{ID: int64(f + 1), Path: fmt.Sprintf("internal/p%03d/f%04d.go", f%200, f)})
	}
	for s := 0; s < 100000; s++ {
		reg.symbols = append(reg.symbols, model.Symbol{ID: int64(s + 1), FileID: int64(s%2000 + 1), Name: fmt.Sprintf("S%d", s),
			Range: model.Range{Start: model.Position{Line: s%500 + 1}}})
	}
	confs := []model.Confidence{model.ConfidenceExact, model.ConfidenceHigh, model.ConfidenceMedium, model.ConfidenceLow}
	for e := 0; e < 300000; e++ {
		src := int64(r.Intn(100000) + 1)
		reg.edges = append(reg.edges, model.Edge{SrcID: src, DstID: int64(r.Intn(100000) + 1), Kind: model.EdgeCalls,
			Confidence: confs[r.Intn(4)],
			Evidence:   model.Evidence{FilePath: reg.files[(src-1)%2000].Path, Range: model.Range{Start: model.Position{Line: r.Intn(500) + 1}}}})
	}
	return reg
}

// BenchmarkPolicyGraphRules measures forbid_edge (two entries),
// acyclic_packages and max_out_degree together over syntheticIndex, the
// index read included.
func BenchmarkPolicyGraphRules(b *testing.B) {
	reg := syntheticIndex()
	p := policy.Policy{
		ForbidEdge: []policy.ForbidEdge{
			{From: "internal/p00*/**", To: "internal/p19*/**"},
			{From: "internal/p1*/**", To: "internal/p0*/**", MinConfidence: "high"},
		},
		Acyclic:      &policy.AcyclicPackages{},
		MaxOutDegree: &policy.MaxOutDegree{Scope: "internal", Limit: 10},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Evaluate(context.Background(), Env{Policy: p, Reg: reg, RunID: 1}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPolicyGraphRulesOnly is the same rules over a graph already read,
// so the index read and the rules can be told apart.
func BenchmarkPolicyGraphRulesOnly(b *testing.B) {
	g, err := loadDepGraph(context.Background(), syntheticIndex(), 1)
	if err != nil {
		b.Fatal(err)
	}
	fe := []policy.ForbidEdge{
		{From: "internal/p00*/**", To: "internal/p19*/**"},
		{From: "internal/p1*/**", To: "internal/p0*/**", MinConfidence: "high"},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := forbidEdges(g, fe); err != nil {
			b.Fatal(err)
		}
		if _, _, err := acyclicPackages(context.Background(), g, policy.AcyclicPackages{}); err != nil {
			b.Fatal(err)
		}
		if _, err := maxOutDegree(g, policy.MaxOutDegree{Scope: "internal", Limit: 10}); err != nil {
			b.Fatal(err)
		}
	}
}
