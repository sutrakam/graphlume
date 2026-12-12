package estate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestPRImpactListsDownstreamRepos(t *testing.T) {
	web := t.TempDir()
	if err := os.MkdirAll(filepath.Join(web, ".github"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, ".github", "CODEOWNERS"), []byte("/src/ @web-team\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := &multirepo.Report{
		Edges: []multirepo.CrossRepoEdge{
			{FromMember: "web", FromFile: "src/cart.ts", FromLine: 9, Method: "GET", Path: "/orders/1",
				ToMember: "orders", ToEndpoint: "GET /orders/{id}", ToEndpointFile: "api/routes.go", ToHandlerFile: "api/orders.go",
				Confidence: model.ConfidenceHigh},
			{FromMember: "web", FromFile: "src/x.ts", FromLine: 1, Path: "/health",
				ToMember: "orders", ToEndpoint: "GET /health", ToEndpointFile: "api/health.go", Confidence: model.ConfidenceHigh},
			{FromMember: "orders", FromFile: "o.go", Path: "/pay", ToMember: "billing", ToEndpoint: "POST /pay", ToEndpointFile: "api/routes.go"},
		},
		SharedTables: []multirepo.SharedTable{{
			Table: "orders",
			Participants: []multirepo.TableParticipant{
				{Member: "orders", Declared: true},
				{Member: "reports", Reads: 2, Accesses: 2},
			},
			Owners: []string{"orders"},
		}},
	}
	got := DownstreamRepos(rep, "orders", []string{"api/orders.go", "db/migrations/001_orders.sql"},
		map[string]string{"web": web})
	if len(got) != 2 {
		t.Fatalf("want web and reports, got %+v", got)
	}
	if got[0].Repo != "reports" || got[1].Repo != "web" {
		t.Fatalf("order/names: %+v", got)
	}
	w := got[1]
	if len(w.Contracts) != 1 || w.Contracts[0].Kind != "route" || w.Contracts[0].Name != "GET /orders/{id}" {
		t.Fatalf("web contracts: %+v", w.Contracts)
	}
	if len(w.Owners) != 1 || w.Owners[0] != "@web-team" {
		t.Fatalf("web owners: %+v", w.Owners)
	}
	r := got[0]
	if len(r.Contracts) != 1 || r.Contracts[0].Kind != "table" || r.Contracts[0].Name != "orders" {
		t.Fatalf("reports contracts: %+v", r.Contracts)
	}
	if len(r.Owners) != 0 {
		t.Fatalf("no checkout for reports, owners must be empty: %+v", r.Owners)
	}
	if none := DownstreamRepos(rep, "orders", []string{"README.md"}, nil); len(none) != 0 {
		t.Fatalf("untouched contracts must list nothing: %+v", none)
	}
}
