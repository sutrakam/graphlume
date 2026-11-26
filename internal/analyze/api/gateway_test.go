package api

import "testing"

// TestGatewayRouteTableEntriesAreRead: a gateway's prefix table becomes one
// call per entry, carrying the service it forwards to, whether the entry names
// the service as a string or only through its base URL's identifier.
func TestGatewayRouteTableEntriesAreRead(t *testing.T) {
	src := `package routing

func Default(cfg *Config) []Route {
	return []Route{
		{Prefix: "/api/users", ServiceName: "user-service", BaseURL: cfg.UserServiceURL},
		{Prefix: "/api/inventory", BaseURL: cfg.InventoryServiceURL},
		{
			PathPrefix: "/api/tasks",
			Upstream:   "task-service",
		},
		{Path: "/healthz", Handler: health},
	}
}
`
	calls := ExtractCalls("internal/routing/routing.go", []byte(src))
	want := map[string]string{"/api/users": "user-service", "/api/inventory": "inventory-service", "/api/tasks": "task-service"}
	got := map[string]string{}
	for _, c := range calls {
		if c.Client != ClientGateway {
			continue
		}
		got[c.Path] = c.Upstream
		if c.Caller != "Default" {
			t.Errorf("%s: caller %q, want Default", c.Path, c.Caller)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("entries %v, want %v", got, want)
	}
	for p, svc := range want {
		if got[p] != svc {
			t.Errorf("%s -> %q, want %q", p, got[p], svc)
		}
	}
}

// TestAStructWithAPathButNoUpstreamIsNotAGatewayEntry: a path alone says
// nothing about where requests go.
func TestAStructWithAPathButNoUpstreamIsNotAGatewayEntry(t *testing.T) {
	src := `package x

var cases = []struct{ Path string; Name string }{
	{Path: "/api/users", Name: "lists users"},
}
`
	for _, c := range ExtractCalls("x_test_cases.go", []byte(src)) {
		if c.Client == ClientGateway {
			t.Errorf("read %+v as a gateway entry", c)
		}
	}
}
