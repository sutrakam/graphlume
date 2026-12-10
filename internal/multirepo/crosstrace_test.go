package multirepo

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestCrossRepoTraceFollowsCallToRouteToHandlerAndOn(t *testing.T) {
	edges := []CrossRepoEdge{
		{FromMember: "web", FromSymbol: "useOrders", FromFile: "orders.ts", FromLine: 12, ToMember: "api",
			ToEndpoint: "GET /api/orders", ToHandler: "ListOrders", ToHandlerFile: "routes.go", Confidence: model.ConfidenceExact},
		{FromMember: "api", FromSymbol: "ListOrders", FromFile: "routes.go", FromLine: 40, ToMember: "billing",
			ToEndpoint: "GET /bill", ToHandler: "Bill", Confidence: model.ConfidenceMedium},
		{FromMember: "web", FromSymbol: "other", ToMember: "api", ToEndpoint: "GET /x", ToHandler: "X"},
		// A cycle back to the start must not loop.
		{FromMember: "billing", FromSymbol: "Bill", ToMember: "web", ToEndpoint: "POST /cb", ToHandler: "useOrders"},
	}
	hops := CrossRepoTrace(edges, "web", "useOrders", 5)
	if len(hops) != 3 {
		t.Fatalf("hops = %+v", hops)
	}
	if hops[0].ToMember != "api" || hops[0].Handler != "ListOrders" || hops[0].Depth != 1 {
		t.Errorf("first hop = %+v", hops[0])
	}
	if hops[0].Confidence == model.ConfidenceExact {
		t.Error("a repository crossing is exact")
	}
	if hops[1].ToMember != "billing" || hops[1].Depth != 2 {
		t.Errorf("second hop = %+v", hops[1])
	}
	if got := CrossRepoTrace(edges, "web", "useOrders", 1); len(got) != 1 {
		t.Errorf("depth 1 = %+v", got)
	}
}

func TestGroupQueryRRF(t *testing.T) {
	got := FuseRRF([]RankedList{
		{Member: "api", Keys: []string{"a.go:Do", "b.go:Do"}},
		{Member: "web", Keys: []string{"w.go:Do"}},
	}, 60)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	// Rank 1 of each member scores 1e9/61, ties by member name; rank 2 scores 1e9/62.
	if got[0].Member != "api" || got[1].Member != "web" || got[2].Key != "b.go:Do" {
		t.Errorf("order = %+v", got)
	}
	if got[0].Score != 1_000_000_000/61 || got[2].Score != 1_000_000_000/62 {
		t.Errorf("scores = %d, %d", got[0].Score, got[2].Score)
	}
	if again := FuseRRF([]RankedList{{Member: "web", Keys: []string{"w.go:Do"}}, {Member: "api", Keys: []string{"a.go:Do", "b.go:Do"}}}, 0); again[0] != got[0] || again[2] != got[2] {
		t.Error("the order depends on the order of the lists")
	}
}
