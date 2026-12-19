package mcp

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// Server-scoped guards are each program's own: the route text names one chain
// per server, never one ordered list across them, and each item counts its
// place inside its own server.
func TestServerScopedGuardsAreChainsOfTheirOwn(t *testing.T) {
	gs := []registry.RouteGuard{
		{Ord: 0, Scope: registry.GuardScopeServer, Name: "unaryInterceptor", FilePath: "a/server/main.go", Line: 10},
		{Ord: 1, Scope: registry.GuardScopeServer, Name: "unaryInterceptor", FilePath: "b/server/main.go", Line: 12},
	}
	text := guardsText(gs)
	if strings.Contains(text, "in order: unaryInterceptor, unaryInterceptor") {
		t.Errorf("server guards read as one chain: %s", text)
	}
	for _, want := range []string{"2 servers", "unaryInterceptor [a/server]", "unaryInterceptor [b/server]"} {
		if !strings.Contains(text, want) {
			t.Errorf("guards text lacks %q: %s", want, text)
		}
	}
	items := guardItems(registry.Endpoint{Signature: "RPC /Echo/UnaryEcho", Guards: gs})
	for _, it := range items {
		if !strings.Contains(it.Why, "#1 in that server's order") || strings.Contains(it.Why, "#2") {
			t.Errorf("item %s:%d is not first in its own server's order: %s", it.Path, it.Line, it.Why)
		}
	}
	// Global guards keep one order.
	gs = []registry.RouteGuard{
		{Ord: 0, Scope: registry.GuardScopeGlobal, Name: "Logger", FilePath: "main.go"},
		{Ord: 1, Scope: registry.GuardScopeRoute, Name: "Auth", FilePath: "main.go"},
	}
	if got := guardsText(gs); got != "guards, in order: Logger, Auth" {
		t.Errorf("global guards text = %q", got)
	}
}
