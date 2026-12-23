package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func routeGuardFixture(t *testing.T) (*Registry, int64, int64, int64) {
	t.Helper()
	r, _ := newTestRegistry(t)
	run := seedRun(t, r)
	syms := []model.Symbol{
		{ID: -1, Kind: model.KindEndpoint, Name: "GET /me", FQN: "main.go#GET /me",
			Range:      model.Range{Start: model.Position{Line: 8}, End: model.Position{Line: 8}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
		{ID: -2, Kind: model.KindFunction, Name: "Auth", FQN: "main.go:Auth",
			Range:      model.Range{Start: model.Position{Line: 11}, End: model.Position{Line: 11}},
			Confidence: model.ConfidenceHigh, Source: model.SourceSourceCode},
	}
	if err := r.ReplaceFile(context.Background(), run, &model.File{Path: "main.go", Language: "go", ContentHash: "m"}, syms, nil); err != nil {
		t.Fatal(err)
	}
	return r, run, syms[0].ID, syms[1].ID
}

// A guard is read from source text, so the store refuses one marked exact,
// and a replace drops the rows and the edges of the run's earlier pass.
func TestReplaceRouteGuardsRefusesExactAndReplaces(t *testing.T) {
	ctx := context.Background()
	r, run, ep, auth := routeGuardFixture(t)
	g := RouteGuard{EndpointID: ep, Ord: 0, Scope: GuardScopeGlobal, Name: "Auth", Written: "r.Use(Auth)",
		FilePath: "main.go", Line: 7, Confidence: model.ConfidenceExact, GuardID: auth}
	if _, err := r.ReplaceRouteGuards(ctx, run, []RouteGuard{g}); err == nil {
		t.Fatal("an exact guard was stored")
	}
	g.Confidence = model.ConfidenceHigh
	if n, err := r.ReplaceRouteGuards(ctx, run, []RouteGuard{g, {EndpointID: ep, Ord: 1, Scope: GuardScopeRoute,
		Name: "cors", Written: "cors()", FilePath: "main.go", Line: 8, Confidence: model.ConfidenceMedium}}); err != nil || n != 2 {
		t.Fatalf("stored %d, %v", n, err)
	}
	got, err := r.GuardsOfEndpoint(ctx, ep)
	if err != nil || len(got) != 2 || got[0].Name != "Auth" || got[1].Name != "cors" || got[0].GuardID != auth || got[1].GuardID != 0 {
		t.Fatalf("guards = %+v, %v", got, err)
	}
	if s := got[0].String(); s != "r.Use(Auth) (global, main.go:7)" {
		t.Errorf("String() = %q", s)
	}
	countEdges := func() int {
		edges, err := r.Edges(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range edges {
			if strings.HasPrefix(e.Evidence.Detail, GuardDetail) {
				if e.SrcID != ep || e.DstID != auth || e.Confidence != model.ConfidenceHigh {
					t.Errorf("edge = %+v", e)
				}
				n++
			}
		}
		return n
	}
	// Only the bound guard gets an edge.
	if n := countEdges(); n != 1 {
		t.Fatalf("guard edges = %d, want 1", n)
	}
	if _, err := r.ReplaceRouteGuards(ctx, run, nil); err != nil {
		t.Fatal(err)
	}
	if rows, _ := r.RouteGuards(ctx, run); len(rows) != 0 || countEdges() != 0 {
		t.Fatalf("rows %d remain after an empty replace", len(rows))
	}
}
