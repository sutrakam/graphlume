package tests

import (
	"context"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/captest"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// TestDispatchTestsPrunedByGenericArgs (GX11): a test that calls the
// interface member on a `Repo<User>` does not exercise the implementation
// declared `implements Repo<Order>`; one that calls it on a `Repo<Order>`,
// or on a receiver whose arguments are unknown, still does.
func TestDispatchTestsPrunedByGenericArgs(t *testing.T) {
	t.Parallel()
	impl := "repo/OrderRepo.java"
	refs := realisticRefs
	refs.Named = []captest.NamedRef{
		{Name: "Repo", Path: impl, Line: 3, Kind: "reference.implementation", TypeArgs: "Order", Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: "test/AlphaTest.java", Line: 10, TypeArgs: "User", Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: "test/BetaTest.java", Line: 10, TypeArgs: "Order", Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: "test/GammaTest.java", Line: 10, Resolution: registry.ResolutionResolved, Target: 1},
	}
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "save", "repo/Repo.java").WithFQN("repo.Repo#save").WithKind("method").Export(),
			captest.S(2, "save", impl).WithFQN("repo.OrderRepo#save").WithKind("method").Export(),
			captest.S(3, "checkAlpha", "test/AlphaTest.java"),
			captest.S(4, "checkBeta", "test/BetaTest.java"),
			captest.S(5, "checkGamma", "test/GammaTest.java"),
		},
		[]captest.Edge{
			captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 3),
			captest.E(3, 1).At("test/AlphaTest.java", 10),
			captest.E(4, 1).At("test/BetaTest.java", 10),
			captest.E(5, 1).At("test/GammaTest.java", 10),
		},
		refs)

	rep, err := FindTests(context.Background(), deps, runID, "repo.OrderRepo#save")
	if err != nil {
		t.Fatalf("FindTests: %v", err)
	}
	dispatched := map[string]bool{}
	for _, h := range rep.Tests {
		for _, s := range h.Signals {
			if s.Signal == SignalDispatch {
				dispatched[h.Name] = true
			}
		}
	}
	if dispatched["checkAlpha"] {
		t.Errorf("checkAlpha calls save on a Repo<User>; it cannot run OrderRepo.save: %v", dispatched)
	}
	if !dispatched["checkBeta"] || !dispatched["checkGamma"] {
		t.Errorf("checkBeta (Repo<Order>) and checkGamma (unknown) must stay dispatch hits: %v", dispatched)
	}
}

// TestDispatchTestsRuledOutIsReported: the test a generic argument ruled out
// is named in the report's caveats, with the arguments that ruled it out.
func TestDispatchTestsRuledOutIsReported(t *testing.T) {
	t.Parallel()
	impl := "repo/OrderRepo.java"
	refs := realisticRefs
	refs.Named = []captest.NamedRef{
		{Name: "Repo", Path: impl, Line: 3, Kind: "reference.implementation", TypeArgs: "Order", Resolution: registry.ResolutionResolved, Target: 1},
		{Name: "save", Path: "test/AlphaTest.java", Line: 10, TypeArgs: "User", Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
	}
	deps, runID := captest.Build(t,
		[]captest.Sym{
			captest.S(1, "save", "repo/Repo.java").WithFQN("repo.Repo#save").WithKind("method").Export(),
			captest.S(2, "save", impl).WithFQN("repo.OrderRepo#save").WithKind("method").Export(),
			captest.S(3, "checkAlpha", "test/AlphaTest.java"),
		},
		[]captest.Edge{
			captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 3),
			captest.E(3, 1).At("test/AlphaTest.java", 10),
		},
		refs)
	rep, err := FindTests(context.Background(), deps, runID, "repo.OrderRepo#save")
	if err != nil {
		t.Fatalf("FindTests: %v", err)
	}
	for _, c := range rep.Completeness.Caveats {
		if strings.Contains(c, "checkAlpha") && strings.Contains(c, "<Order>") {
			return
		}
	}
	t.Fatalf("no caveat names the ruled-out caller checkAlpha and <Order>: %q", rep.Completeness.Caveats)
}

// TestDispatchTestsEveryImplementsEdgeCounts (GX11): an implementation that
// states the interface twice with different arguments (C#, two clauses on
// two lines) is two edges to the same member; a test is ruled out only when
// the arguments of both rule it out, whichever edge comes first.
func TestDispatchTestsEveryImplementsEdgeCounts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                string
		first, second, site string
		wantHit             bool
	}{
		{"matching clause second", "long", "int", "int", true},
		{"matching clause first", "int", "long", "int", true},
		{"no clause matches", "long", "short", "int", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			impl := "repo/OrderRepo.cs"
			refs := realisticRefs
			refs.Named = []captest.NamedRef{
				{Name: "Repo", Path: impl, Line: 3, Kind: "reference.implementation", TypeArgs: tc.first, Resolution: registry.ResolutionResolved, Target: 1},
				{Name: "Repo", Path: impl, Line: 4, Kind: "reference.implementation", TypeArgs: tc.second, Resolution: registry.ResolutionResolved, Target: 1},
				{Name: "Save", Path: "test/AlphaTest.cs", Line: 10, TypeArgs: tc.site, Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
			}
			deps, runID := captest.Build(t,
				[]captest.Sym{
					captest.S(1, "Save", "repo/Repo.cs").WithFQN("repo.Repo#Save").WithKind("method").Export(),
					captest.S(2, "Save", impl).WithFQN("repo.OrderRepo#Save").WithKind("method").Export(),
					captest.S(3, "CheckAlpha", "test/AlphaTest.cs"),
				},
				[]captest.Edge{
					captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 3),
					captest.E(2, 1).WithKind(model.EdgeImplements).At(impl, 4),
					captest.E(3, 1).At("test/AlphaTest.cs", 10),
				},
				refs)
			rep, err := FindTests(context.Background(), deps, runID, "repo.OrderRepo#Save")
			if err != nil {
				t.Fatalf("FindTests: %v", err)
			}
			hit := false
			for _, h := range rep.Tests {
				for _, s := range h.Signals {
					if s.Signal == SignalDispatch && h.Name == "CheckAlpha" {
						hit = true
					}
				}
			}
			if hit != tc.wantHit {
				t.Fatalf("CheckAlpha dispatch hit = %v, want %v (clauses Repo<%s> and Repo<%s>, test on Repo<%s>); caveats %q",
					hit, tc.wantHit, tc.first, tc.second, tc.site, rep.Completeness.Caveats)
			}
		})
	}
}

// TestDispatchTestsEveryTypeLevelEdgeCounts: the same rule when the
// interface is stated on the type (`class OrderRepo :\n  IRepo<long>,\n
// IRepo<int>`) and its member is found through the type's supertypes.
func TestDispatchTestsEveryTypeLevelEdgeCounts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                string
		first, second, site string
		wantHit             bool
	}{
		{"matching clause second", "long", "int", "int", true},
		{"matching clause first", "int", "long", "int", true},
		{"no clause matches", "long", "short", "int", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			impl := "repo/OrderRepo.cs"
			refs := realisticRefs
			refs.Named = []captest.NamedRef{
				{Name: "Repo", Path: impl, Line: 3, Kind: "reference.implementation", TypeArgs: tc.first, Resolution: registry.ResolutionResolved, Target: 10},
				{Name: "Repo", Path: impl, Line: 4, Kind: "reference.implementation", TypeArgs: tc.second, Resolution: registry.ResolutionResolved, Target: 10},
				{Name: "Save", Path: "test/AlphaTest.cs", Line: 10, TypeArgs: tc.site, Receiver: "Repo", Resolution: registry.ResolutionResolved, Target: 1},
			}
			deps, runID := captest.Build(t,
				[]captest.Sym{
					captest.S(10, "Repo", "repo/Repo.cs").WithFQN("repo/Repo.cs:Repo").WithKind("interface").Export(),
					captest.S(1, "Save", "repo/Repo.cs").WithFQN("repo/Repo.cs:Repo.Save").WithKind("method").Export(),
					captest.S(20, "OrderRepo", impl).WithFQN(impl + ":OrderRepo").WithKind("class").Export(),
					captest.S(2, "Save", impl).WithFQN(impl + ":OrderRepo.Save").WithKind("method").Export(),
					captest.S(3, "CheckAlpha", "test/AlphaTest.cs"),
				},
				[]captest.Edge{
					captest.E(20, 10).WithKind(model.EdgeImplements).At(impl, 3),
					captest.E(20, 10).WithKind(model.EdgeImplements).At(impl, 4),
					captest.E(3, 1).At("test/AlphaTest.cs", 10),
				},
				refs)
			rep, err := FindTests(context.Background(), deps, runID, impl+":OrderRepo.Save")
			if err != nil {
				t.Fatalf("FindTests: %v", err)
			}
			hit := false
			for _, h := range rep.Tests {
				for _, s := range h.Signals {
					if s.Signal == SignalDispatch && h.Name == "CheckAlpha" {
						hit = true
					}
				}
			}
			if hit != tc.wantHit {
				t.Fatalf("CheckAlpha dispatch hit = %v, want %v (clauses Repo<%s> and Repo<%s>, test on Repo<%s>); caveats %q",
					hit, tc.wantHit, tc.first, tc.second, tc.site, rep.Completeness.Caveats)
			}
		})
	}
}
