package specdrift

import (
	"testing"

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
