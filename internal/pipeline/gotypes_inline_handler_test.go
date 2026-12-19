package pipeline

import (
	"context"
	"strings"
	"testing"
)

// A route handler written as a function literal is a definition of its own
// (an analyser gives it a symbol with columns). go/types places a call in the
// literal in the function around it; the resolver places it in the literal.
// Both now name the literal, so the call is one exact edge from the inline
// handler, not an exact edge from main beside a high one from the handler. A
// call in the route statement outside the literal stays main's.
func TestGoTypesInlineHandlerCallHasOneCaller(t *testing.T) {
	h := newHarness(t, map[string]string{
		"go.mod": "module example.com/inl\n\ngo 1.22\n",
		"main.go": `package main

import "net/http"

func helper() string { return "x" }

func wrap(h http.HandlerFunc) http.HandlerFunc { return h }

func main() {
	http.HandleFunc("/receive", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(helper()))
	})
	http.HandleFunc("/w", wrap(nil))
}
`,
	})
	ctx := context.Background()
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root})
	if out.Err != nil {
		t.Fatalf("go types: %v", out.Err)
	}
	if !out.Ran {
		t.Fatalf("go types did not run: %s", out.Reason)
	}
	if out.Check.Goroot == "" {
		t.Skip("no GOROOT can be found without running anything")
	}
	rows := h.edgesInto("helper")
	if len(rows) != 1 || !strings.HasPrefix(rows[0].src, "(inline handler line 10") || rows[0].confidence != "exact" {
		t.Errorf("calls of helper: %+v, want one exact edge from the inline handler", rows)
	}
	if rows := h.edgesInto("wrap"); !hasExact(rows, "main") || len(rows) != 1 {
		t.Errorf("calls of wrap: %+v, want one exact edge from main", rows)
	}
}
