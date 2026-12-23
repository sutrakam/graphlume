package openapi

import (
	"fmt"
	"strings"
	"testing"
)

const specYAML = `openapi: 3.0.0
paths:
  /users/{id}:
    parameters: []
    get:
      operationId: getUser
    delete:
      operationId: delete_user
  /health:
    get: {}
`

func TestOpenAPIRoutes(t *testing.T) {
	ops, err := Parse([]byte(specYAML))
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 3 {
		t.Fatalf("got %d ops: %+v", len(ops), ops)
	}
	want := []struct{ m, p, id string }{
		{"GET", "/health", ""}, {"DELETE", "/users/{id}", "delete_user"}, {"GET", "/users/{id}", "getUser"}}
	for i, w := range want {
		o := ops[i]
		if o.Method != w.m || o.Path != w.p || o.OperationID != w.id || o.Source != "spec" || o.Line == 0 {
			t.Errorf("op %d = %+v, want %+v", i, o, w)
		}
	}
	js := `{"swagger":"2.0","paths":{"/a":{"post":{"operationId":"makeA"}}}}`
	ops, err = Parse([]byte(js))
	if err != nil || len(ops) != 1 || ops[0].Method != "POST" || ops[0].OperationID != "makeA" {
		t.Fatalf("json: %+v %v", ops, err)
	}
	if _, err := Parse([]byte(`{"name":"x"}`)); err == nil {
		t.Error("a non-spec document must be refused")
	}
	for p, want := range map[string]bool{"api/openapi.yaml": true, "Swagger.JSON": true, "openapi.yml": true, "openapi.txt": false, "myopenapi.json": false} {
		if IsSpecFile(p) != want {
			t.Errorf("IsSpecFile(%q) != %v", p, want)
		}
	}
}

func TestOperationIDBindsClientToHandler(t *testing.T) {
	ops, _ := Parse([]byte(specYAML))
	clients := []Ref{{"c1", "GetUser"}, {"c2", "DeleteUser"}, {"c3", "Health"}}
	handlers := []Ref{{"h1", "get_user"}, {"h2", "delete_user"}, {"h3a", "Health"}, {"h3b", "health"}}
	got := Bind(ops, clients, handlers)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].OperationID != "delete_user" || got[0].Client.ID != "c2" || got[0].Handler.ID != "h2" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].OperationID != "getUser" || got[1].Client.ID != "c1" || got[1].Handler.ID != "h1" {
		t.Errorf("second = %+v", got[1])
	}
}

func TestParseCapKeepsSortedOrder(t *testing.T) {
	var b strings.Builder
	b.WriteString("openapi: 3.0.0\npaths:\n")
	for i := MaxOperations + 5; i >= 0; i-- {
		fmt.Fprintf(&b, "  /p%06d:\n    get:\n      operationId: o%d\n", i, i)
	}
	ops, err := Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != MaxOperations || ops[0].Path != "/p000000" || ops[len(ops)-1].Path != fmt.Sprintf("/p%06d", MaxOperations-1) {
		t.Fatalf("cap not applied after sort: %d %s", len(ops), ops[0].Path)
	}
}

func TestParseNoPanicOnHostileInput(t *testing.T) {
	for _, in := range []string{"openapi: [", "&a [*a]", "{\"openapi\": \"3\", \"paths\": {\"/x\": {\"get\": *x}}", "\x00\xff{"} {
		_, _ = Parse([]byte(in))
	}
}
