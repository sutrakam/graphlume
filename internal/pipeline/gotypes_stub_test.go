package pipeline

import (
	"context"
	"os"
	"testing"
)

// TestStubbedReceiverKeepsNoEdgeByName: the dependency that declares Counter is
// not on the machine. The resolver binds hits.Inc() to the only Inc in the
// repository; the type check saw hits declared as the dependency's type, so the
// edge is withdrawn, as it is when the dependency can be read. A call whose
// receiver could be the repository's own keeps its heuristic edge. Held reads the
// field through a repository type kept in a dependency's generic container, as
// prometheus's discovery/refresh does with atomic.Pointer[RefreshMetrics].
func TestStubbedReceiverKeepsNoEdgeByName(t *testing.T) {
	h := newHarness(t, map[string]string{
		"go.mod":    "module example.com/ext\n\ngo 1.22\n\nrequire example.org/client v1.0.0\n",
		"q/q.go":    "package q\n\ntype noop struct{}\n\nfunc (noop) Inc() {}\n",
		"p/m.go":    "package p\n\nimport \"example.org/client/prom\"\n\ntype metrics struct{ hits prom.Counter }\n",
		"p/call.go": "package p\n\nfunc Stubbed(m *metrics) {\n\tm.hits.Inc()\n}\n",
		"p/open.go": "package p\n\nimport \"example.org/client/prom\"\n\nfunc Open(b prom.Box[metrics]) {\n\tv := b.Load()\n\tv.Inc()\n}\n",
		"p/held.go": "package p\n\nimport \"example.org/client/prom\"\n\ntype holder struct{ box prom.Box[metrics] }\n\nfunc Held(h *holder) {\n\tv := h.box.Load()\n\tv.hits.Inc()\n}\n",
	})
	ctx := context.Background()
	if _, err := Resolve(ctx, h.reg, h.runID, ResolveOptions{}); err != nil {
		t.Fatal(err)
	}
	callers := func() map[string]bool {
		out := map[string]bool{}
		for _, r := range h.edgesInto("Inc") {
			out[r.src] = true
		}
		return out
	}
	if got := callers(); !got["Stubbed"] || !got["Open"] || !got["Held"] {
		t.Fatalf("before the type check callers of Inc = %v, want all three heuristic edges", got)
	}
	empty := t.TempDir()
	out := CheckGoTypes(ctx, h.reg, h.runID, GoTypesOptions{Root: h.root, Env: envWith(map[string]string{"GOMODCACHE": empty})})
	if out.Err != nil || !out.Ran {
		t.Fatalf("go types: ran=%v err=%v %s", out.Ran, out.Err, out.Reason)
	}
	if out.Check.WithStubs == 0 {
		t.Fatal("the dependency was not stubbed")
	}
	if got := callers(); got["Stubbed"] || got["Held"] || !got["Open"] {
		t.Fatalf("after the type check callers of Inc = %v, want only Open", got)
	}
}

func envWith(over map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := over[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
}
