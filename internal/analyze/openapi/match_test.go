package openapi

import (
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

const schemaSpec = `openapi: 3.0.0
servers:
  - url: https://api.example.com/v1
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
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Order"
      responses:
        "201":
          content:
            application/json:
              schema:
                type: array
                items:
                  $ref: '#/components/schemas/Order'
components:
  schemas:
    User: {type: object}
    Order: {type: object}
`

func TestParseReadsSchemasEndLineAndBase(t *testing.T) {
	ops, err := Parse([]byte(schemaSpec))
	if err != nil || len(ops) != 2 {
		t.Fatalf("%v %+v", err, ops)
	}
	orders, users := ops[0], ops[1]
	if users.Path != "/users/{id}" || users.Base != "/v1" || users.Line != 6 || users.EndLine != 13 {
		t.Errorf("users op = %+v", users)
	}
	if want := []Schema{{Name: "User", Role: RoleResponse, Line: 13}}; !reflect.DeepEqual(users.Schemas, want) {
		t.Errorf("users schemas = %+v", users.Schemas)
	}
	want := []Schema{{Name: "Order", Role: RoleRequest, Line: 21}, {Name: "Order", Role: RoleResponse, Line: 29}}
	if !reflect.DeepEqual(orders.Schemas, want) {
		t.Errorf("orders schemas = %+v", orders.Schemas)
	}
	sw, err := Parse([]byte(`{"swagger":"2.0","basePath":"/api/","paths":{"/a":{"post":{"parameters":[{"in":"body","schema":{"$ref":"#/definitions/A"}}]}}}}`))
	if err != nil || len(sw) != 1 || sw[0].Base != "/api" || len(sw[0].Schemas) != 1 || sw[0].Schemas[0].Name != "A" || sw[0].Schemas[0].Role != RoleRequest {
		t.Fatalf("swagger: %v %+v", err, sw)
	}
}

func TestDocRoundTrip(t *testing.T) {
	ops, _ := Parse([]byte(schemaSpec))
	for _, op := range ops {
		base, schemas := DecodeDoc(EncodeDoc(op))
		if base != op.Base || len(schemas) != len(op.Schemas) {
			t.Fatalf("round trip of %+v: %q %+v", op, base, schemas)
		}
		for i := range schemas {
			if schemas[i].Name != op.Schemas[i].Name || schemas[i].Role != op.Schemas[i].Role {
				t.Errorf("schema %d: %+v vs %+v", i, schemas[i], op.Schemas[i])
			}
		}
	}
	if b, s := DecodeDoc("anything else"); b != "" || s != nil {
		t.Errorf("free text decodes to nothing: %q %+v", b, s)
	}
}

func TestTemplateFoldsEveryParameterSpelling(t *testing.T) {
	want := "/users/{}/orders/{}"
	for _, p := range []string{"/users/{id}/orders/{oid}", "/users/:id/orders/:oid", "/users/<int:id>/orders/<oid>",
		"/users/[id]/orders/[oid]", "/users/{id}/orders/{oid}/", "/users/{id:[0-9]+}/orders/{oid...}"} {
		if got := Template(p); got != want {
			t.Errorf("Template(%q) = %q, want %q", p, got, want)
		}
	}
	if Template("/") != "/" || Template("") != "/" {
		t.Errorf("root: %q %q", Template("/"), Template(""))
	}
}

func TestMatchGradesExactAndTemplate(t *testing.T) {
	op := Operation{Method: "GET", Path: "/users/{id}", Base: "/v1"}
	routes := []Route{
		{ID: 1, Method: "GET", Path: "/users/{id}"},
		{ID: 2, Method: "GET", Path: "/users/:userId"},
		{ID: 3, Method: "POST", Path: "/users/{id}"},
		{ID: 4, Method: "GET", Path: "/v1/users/{id}"},
		{ID: 5, Method: "ANY", Path: "/users/{id}"},
		{ID: 6, Method: "GET", Path: "/users"},
	}
	got := Match(op, routes)
	want := []RouteMatch{
		{Route: routes[0], Confidence: model.ConfidenceHigh, Exact: true},
		{Route: routes[1], Confidence: model.ConfidenceMedium},
		{Route: routes[3], Confidence: model.ConfidenceHigh, Exact: true},
		{Route: routes[4], Confidence: model.ConfidenceMedium},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Match = %+v\nwant %+v", got, want)
	}
}

func TestDriftListsBothSides(t *testing.T) {
	ops := []Operation{{Method: "GET", Path: "/users/{id}"}, {Method: "GET", Path: "/health"}}
	routes := []Route{{ID: 1, Method: "GET", Path: "/users/:id"}, {ID: 2, Method: "GET", Path: "/all"}}
	specOnly, codeOnly := Drift(ops, routes)
	if len(specOnly) != 1 || specOnly[0].Path != "/health" {
		t.Errorf("spec only = %+v", specOnly)
	}
	if len(codeOnly) != 1 || codeOnly[0].ID != 2 {
		t.Errorf("code only = %+v", codeOnly)
	}
	if s, c := Drift(nil, routes); s != nil || c != nil {
		t.Errorf("no spec, no drift: %+v %+v", s, c)
	}
}
