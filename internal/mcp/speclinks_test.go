package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// specLinksRepo is a service in Go and Python with an OpenAPI spec and two
// ADRs. The spec declares GET /health, which nothing serves, and the Go
// router serves GET /all, which the spec does not declare.
var specLinksRepo = map[string]string{
	"go.mod": "module example.com/shop\n\ngo 1.22\n",
	"api/openapi.yaml": `openapi: 3.0.0
info: {title: shop, version: "1"}
paths:
  /users/{id}:
    get:
      operationId: getUser
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/User'
  /orders:
    post:
      operationId: createOrder
  /health:
    get:
      operationId: health
components:
  schemas:
    User: {type: object}
`,
	"server/users.go": `package server

import "net/http"

type User struct{ ID string }

func GetUser(w http.ResponseWriter, r *http.Request) {}

func ListAll(w http.ResponseWriter, r *http.Request) {}

func save_all() {}

func Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /users/{id}", GetUser)
	mux.HandleFunc("GET /all", ListAll)
}
`,
	"py/app.py": `from flask import Flask
app = Flask(__name__)


def save_all():
    pass


@app.route("/orders", methods=["POST"])
def create_order():
    return ""
`,
	"docs/adr/0001-users-in-go.md": "# 1. Serve users from Go\n\nDate: 2024-01-02\n\n## Status\n\nAccepted\n\n## Decision\n\n" +
		"`GetUser` in `server/users.go` serves users. Both services call `save_all`.\n",
	"docs/adr/0002-orders-in-flask.md": "# 2. Orders stay in Flask\n\nStatus: superseded\n\n`create_order` handles orders.\n",
}

func writeSpecLinksRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for p, c := range specLinksRepo {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func findItem(items []Item, kind, name string) (Item, bool) {
	for _, it := range items {
		if it.Kind == kind && it.Name == name {
			return it, true
		}
	}
	return Item{}, false
}

func TestSymbolAndContextShowTheDocumentsThatNameIt(t *testing.T) {
	parallelTest(t)
	reg, g, _, cfg := sweepIndex(t, writeSpecLinksRepo(t))
	_, door := sweepConnect(t, reg, g, cfg)

	res := callTool(t, door, "graphlume", map[string]any{"action": "symbol", "name": "GetUser"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	items := structured(t, res.StructuredContent).Items
	adr, ok := findItem(items, "decision", "Serve users from Go")
	if !ok {
		t.Fatalf("symbol GetUser does not show the ADR naming it:\n%s", resultText(res))
	}
	if adr.Path != "docs/adr/0001-users-in-go.md" || adr.Confidence != "high" || adr.Source != "documentation" ||
		!strings.Contains(adr.Excerpt, "status: accepted") || !strings.Contains(adr.Excerpt, "date: 2024-01-02") {
		t.Errorf("ADR item = %+v", adr)
	}
	op, ok := findItem(items, "api_operation", "GET /users/{id}")
	if !ok || op.Path != "api/openapi.yaml" || op.Confidence != "high" || !strings.Contains(op.Excerpt, "operationId: getUser") {
		t.Errorf("symbol GetUser does not show the operation it serves: %+v\n%s", op, resultText(res))
	}

	// A name two definitions share is a low link: left out at the default
	// floor, shown when low is asked for.
	res = callTool(t, door, "graphlume", map[string]any{"action": "symbol", "name": "save_all"})
	if _, ok := findItem(structured(t, res.StructuredContent).Items, "decision", "Serve users from Go"); ok {
		t.Errorf("a low ADR link is shown at the default floor:\n%s", resultText(res))
	}
	res = callTool(t, door, "graphlume", map[string]any{"action": "symbol", "name": "save_all", "min_confidence": "low"})
	if _, ok := findItem(structured(t, res.StructuredContent).Items, "decision", "Serve users from Go"); !ok {
		t.Errorf("a low ADR link is not shown when low is asked for:\n%s", resultText(res))
	}

	// The response schema maps to the Go type.
	res = callTool(t, door, "graphlume", map[string]any{"action": "symbol", "name": "User"})
	if op, ok := findItem(structured(t, res.StructuredContent).Items, "api_operation", "GET /users/{id}"); !ok ||
		!strings.Contains(op.Why, "response schema") {
		t.Errorf("symbol User does not show the operation whose schema it is: %+v\n%s", op, resultText(res))
	}

	res = callTool(t, door, "graphlume", map[string]any{"action": "context", "query": "change create_order"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	if _, ok := findItem(structured(t, res.StructuredContent).Items, "decision", "Orders stay in Flask"); !ok {
		t.Errorf("context for create_order does not show the ADR naming it:\n%s", resultText(res))
	}
}

func TestEndpointsReportsSpecDrift(t *testing.T) {
	parallelTest(t)
	reg, g, _, cfg := sweepIndex(t, writeSpecLinksRepo(t))
	_, door := sweepConnect(t, reg, g, cfg)

	res := callTool(t, door, "graphlume", map[string]any{"action": "endpoints"})
	if res.IsError {
		t.Fatal(resultText(res))
	}
	r := structured(t, res.StructuredContent)
	health, ok := findItem(r.Items, "spec_operation", "GET /health")
	if !ok || health.Path != "api/openapi.yaml" || !strings.Contains(health.Why, "no route") {
		t.Errorf("the unserved spec operation is not listed: %+v\n%s", health, resultText(res))
	}
	if all, ok := findItem(r.Items, "endpoint", "GET /all"); !ok || !strings.Contains(all.Why, "not in the OpenAPI spec") {
		t.Errorf("the undocumented route is not marked: %+v", all)
	}
	if users, ok := findItem(r.Items, "endpoint", "GET /users/{id}"); !ok || strings.Contains(users.Why, "OpenAPI") {
		t.Errorf("a documented route is marked: %+v", users)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "1 operation(s) in the OpenAPI spec have no route") {
		t.Errorf("notes: %q", r.Notes)
	}
}
