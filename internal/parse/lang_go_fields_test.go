package parse

import (
	"context"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestGoCallableFields checks which Go struct fields are flagged as fields a
// call may be made through (lang_go_fields.go).
func TestGoCallableFields(t *testing.T) {
	src := `package app

import "time"

type StrategyFunc func() int

type Cfg struct {
	Inline   func() int
	Named    StrategyFunc
	Wrapped  (func())
	Count    int
	Ptr      *Cfg
	Dur      time.Duration
	List     []StrategyFunc
	Lookup   map[string]int
}
`
	res, err := NewRegistry().ForFile("cfg.go").Parse(context.Background(), "cfg.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"Inline": true, "Named": true, "Wrapped": true,
		"Count": false, "Ptr": false, "Dur": false, "List": false, "Lookup": false}
	seen := map[string]bool{}
	for _, s := range res.Symbols {
		w, ok := want[s.Name]
		if !ok || s.Kind != "field" {
			continue
		}
		seen[s.Name] = true
		if s.Callable != w {
			t.Errorf("field %s: Callable = %v, want %v", s.Name, s.Callable, w)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("field %s not indexed", name)
		}
	}
}

// TestGoConstSpecNamesEveryName: `const a, b = 1, 2` declares two constants,
// grouped or not. The grammar marks the commas between the names with the
// name field too, and gotreesitter v0.59's query engine then matches a
// `name:` pattern on the first name only, so the query reads the names by
// position.
func TestGoConstSpecNamesEveryName(t *testing.T) {
	src := "package app\n\nconst phOpen, phClose, phEscape = '{', '}', '\\\\'\n\nconst (\n\tminBackoff, maxBackoff = 2, 5\n\tsep = \"/\"\n)\n\nconst typed, alsoTyped int = 1, 2\n\nvar a, b = 1, 2\n"
	res, err := NewRegistry().ForFile("c.go").Parse(context.Background(), "c.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := kindsByName(res)
	for _, name := range []string{"phOpen", "phClose", "phEscape", "minBackoff", "maxBackoff", "sep", "typed", "alsoTyped"} {
		if got[name] != "constant" {
			t.Errorf("%s = %q, want constant; got %v", name, got[name], got)
		}
	}
	for _, name := range []string{"a", "b"} {
		if got[name] != "variable" {
			t.Errorf("%s = %q, want variable", name, got[name])
		}
	}
	if _, ok := got["int"]; ok {
		t.Error("the stated type was read as a constant")
	}
}

// TestGoExplicitlyInstantiatedCall: `f[T](a, b)` calls f. gotreesitter v0.59
// reads it as a call of an index expression (Go's grammar cannot tell `f[T]`
// from `fs[i]`), so the operand is the call's name when the index is a name.
// A function value taken out of a slice or map by a literal is not a call of
// the container.
func TestGoExplicitlyInstantiatedCall(t *testing.T) {
	src := "package app\n\nfunc run() {\n\tcb.sw.Store(newWindow[pair](reset, 10))\n\tout := pkg.Make[pkg.T](a, b)\n\tfs[0](x)\n\tm[\"k\"](x)\n\t_ = out\n}\n"
	res, err := NewRegistry().ForFile("w.go").Parse(context.Background(), "w.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]Reference{}
	for _, r := range res.References {
		if r.Kind == "reference.call" {
			calls[r.Name] = r
		}
	}
	if r, ok := calls["newWindow"]; !ok || r.ReceiverKind != model.ReceiverBare {
		t.Errorf("newWindow = %+v (found %v), want a bare call", r, ok)
	}
	if r, ok := calls["Make"]; !ok || r.Receiver != "pkg" {
		t.Errorf("Make = %+v (found %v), want a call on pkg", r, ok)
	}
	for _, name := range []string{"fs", "m"} {
		if _, ok := calls[name]; ok {
			t.Errorf("%s is indexed by a literal and was recorded as a call", name)
		}
	}
}
