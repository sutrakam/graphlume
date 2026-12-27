package gotypes

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestEveryUseOfAFieldIsAFact: a field is a symbol of the graph, and a read of
// it is a use like the use of a constant. Without these facts `references`
// listed only the assignments.
func TestEveryUseOfAFieldIsAFact(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"lib/lib.go": `package lib

type Base struct{ ID int }

type Command struct {
	Base
	Distance int
	Run      func()
	Opt      struct{ Deep int }
}

type Box[V any] struct{ Val V }
`,
		"app/app.go": `package app

import "example.com/app/lib"

type other struct{ Distance int }

func Read(c *lib.Command) int { return c.Distance }

func Write(c *lib.Command) {
	c.Distance = 2
	c.Distance += 3
	c.Distance++
}

func Build() lib.Command { return lib.Command{Distance: 1} }

func Point(c *lib.Command) *int { return &c.Distance }

func Call(c *lib.Command) { c.Run() }

func Nested(c *lib.Command) int { return c.Opt.Deep + c.ID }

func Generic(b lib.Box[int]) int { return b.Val }

func Unrelated(o other) int { Distance := o.Distance; return Distance }

func Index(m map[string]lib.Command, xs []*lib.Command) {
	xs[m["a"].Distance].Distance = 1
}
`,
	})
	res := checkTree(t, root, nil)
	got := useLines(res)
	for _, want := range []string{
		"app/app.go:7 Distance REFERENCES <- Read",
		"app/app.go:10 Distance WRITES <- Write",
		"app/app.go:11 Distance WRITES <- Write",
		"app/app.go:12 Distance WRITES <- Write",
		"app/app.go:15 Distance REFERENCES <- Build",
		"app/app.go:17 Distance REFERENCES <- Point",
		// A field that holds a function is used by the call; what is called is
		// not known, so it is no CALLS fact.
		"app/app.go:19 Run REFERENCES <- Call",
		"app/app.go:21 Deep REFERENCES <- Nested",
		"app/app.go:21 Opt REFERENCES <- Nested",
		"app/app.go:21 ID REFERENCES <- Nested",
		"app/app.go:23 Val REFERENCES <- Generic",
		"app/app.go:28 Distance WRITES <- Index",
		"app/app.go:28 Distance REFERENCES <- Index",
	} {
		if !has(got, want) {
			t.Errorf("missing fact %q in\n%v", want, got)
		}
	}
	defs := map[string]model.EntityKind{}
	for _, f := range res.Files {
		for _, d := range f.Defs {
			defs[d.FQN()] = d.Kind
		}
		for _, u := range f.Uses {
			if u.Obj.Name == "Distance" && u.Encl.Name == "Unrelated" && u.Obj.File != "app/app.go" {
				t.Errorf("the field of another struct was taken for lib.Command's: %+v", u)
			}
		}
		for _, c := range f.Callees {
			if c.Name == "Run" && c.Dst != "" {
				t.Errorf("a call through a field names the field as its callee: %+v", c)
			}
		}
	}
	if k := defs["go/types:lib/lib.go:7:Distance"]; k != model.KindField {
		t.Errorf("the used field has no definition of kind field: %q in %v", k, defs)
	}
}
