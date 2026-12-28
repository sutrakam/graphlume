package specdrift

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/registry"
)

func TestLiveRoutesLeavesOutTestsAndRepeats(t *testing.T) {
	got := LiveRoutes([]registry.Endpoint{
		{SymbolID: 1, Signature: "GET /users/{id}", FilePath: "server/users.go"},
		{SymbolID: 1, Signature: "GET /users/{id}", FilePath: "server/users.go"},
		{SymbolID: 2, Signature: "GET /fixture", FilePath: "server/users_test.go"},
		{SymbolID: 3, Signature: "malformed", FilePath: "server/x.go"},
	})
	if len(got) != 1 || got[0].ID != 1 || got[0].Method != "GET" || got[0].Path != "/users/{id}" {
		t.Errorf("routes = %+v", got)
	}
}

func TestOperationOfReadsTheNodeBack(t *testing.T) {
	op := OperationOf(registry.SymbolHit{Name: "POST /orders", Signature: "createOrder", StartLine: 4, EndLine: 9,
		Doc: "base /v1\nrequest Order"})
	if op.Method != "POST" || op.Path != "/orders" || op.OperationID != "createOrder" || op.Base != "/v1" ||
		len(op.Schemas) != 1 || op.Schemas[0].Name != "Order" || op.Line != 4 || op.EndLine != 9 {
		t.Errorf("operation = %+v", op)
	}
}

func TestServiceDirIsTheNearestDirectoryWithRoutes(t *testing.T) {
	routes := []string{"services/users/server.go", "services/orders/app.py", "main.go"}
	for spec, want := range map[string]string{
		"services/users/openapi.yaml":     "services/users",
		"services/orders/api/openapi.yml": "services/orders",
		"api/openapi.yaml":                "",
		"openapi.json":                    "",
	} {
		if got := ServiceDir(spec, routes); got != want {
			t.Errorf("ServiceDir(%q) = %q, want %q", spec, got, want)
		}
	}
}

// A spec with a base path judges the routes under it, wherever they are
// declared, and no other.
func TestABasePathScopesTheSpec(t *testing.T) {
	ops := []registry.SymbolHit{
		{ID: 10, Name: "GET /users/{id}", FilePath: "docs/v2.yaml", Doc: "base /v2"},
		{ID: 11, Name: "GET /ping", FilePath: "docs/v2.yaml", Doc: "base /v2"},
	}
	endpoints := []registry.Endpoint{
		{SymbolID: 1, Signature: "GET /v2/users/:id", FilePath: "a/server.go"},
		{SymbolID: 2, Signature: "GET /v2/extra", FilePath: "b/server.go"},
		{SymbolID: 3, Signature: "GET /ping", FilePath: "docs/handlers.go"},
	}
	matches, d := Analyse(ops, endpoints)
	if len(matches[10]) != 1 || matches[10][0].Route.ID != 1 {
		t.Errorf("matches of the users op = %+v", matches[10])
	}
	if len(d.SpecOnly) != 1 || d.SpecOnly[0].ID != 11 {
		t.Errorf("a route outside the base path serves the op: %+v", d.SpecOnly)
	}
	if !d.Undocumented[2] || d.Undocumented[1] || d.Undocumented[3] {
		t.Errorf("undocumented = %v, want route 2 only (3 is outside the spec's scope)", d.Undocumented)
	}
}

// A route whose path was not fully read cannot be missing from a spec: the
// path it is really served at may well be there.
func TestARouteNotFullyReadIsNotCalledUndocumented(t *testing.T) {
	_, d := Analyse([]registry.SymbolHit{{ID: 10, Name: "GET /api/users", FilePath: "openapi.yaml"}}, []registry.Endpoint{
		{SymbolID: 1, Signature: "GET /…/users", FilePath: "a.js", Note: "route not fully read: x"},
		{SymbolID: 2, Signature: "GET /extra", FilePath: "a.js"},
	})
	if d.Undocumented[1] || !d.Undocumented[2] {
		t.Errorf("undocumented = %v", d.Undocumented)
	}
}

// A route whose router no code was found to mount is undocumented unless an
// operation is its path under some prefix.
func TestARouteOfAnUnmountedRouterIsComparedByItsOwnPath(t *testing.T) {
	ops := []registry.SymbolHit{{ID: 1, Name: "GET /v1/users/{id}", FilePath: "openapi.yaml"}}
	_, d := Analyse(ops, []registry.Endpoint{
		{SymbolID: 1, Signature: "GET /users/:id", FilePath: "a.go", Note: api.UnfoundMountDoc},
		{SymbolID: 2, Signature: "GET /all", FilePath: "a.go", Note: api.UnfoundMountDoc},
		{SymbolID: 3, Signature: "POST /users/:id", FilePath: "a.go", Note: api.UnfoundMountDoc},
		{SymbolID: 4, Signature: "GET /sers/:id", FilePath: "a.go", Note: api.UnfoundMountDoc},
		{SymbolID: 5, Signature: "GET /", FilePath: "a.go", Note: api.UnfoundMountDoc},
	})
	for id, want := range map[int64]bool{1: false, 2: true, 3: true, 4: true, 5: false} {
		if d.Undocumented[id] != want {
			t.Errorf("route %d undocumented = %v, want %v", id, d.Undocumented[id], want)
		}
	}
}
