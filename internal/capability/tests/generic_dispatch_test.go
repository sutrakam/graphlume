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
