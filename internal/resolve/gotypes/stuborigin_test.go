package gotypes

import (
	"strings"
	"testing"
)

// callsAt returns what the check said of the calls named name on the line of
// rel that holds the marker comment.
func callsAt(t *testing.T, res *Result, src, rel, marker, name string) []Callee {
	t.Helper()
	line := 0
	for i, l := range strings.Split(src, "\n") {
		if strings.HasSuffix(l, "// "+marker) {
			line = i + 1
		}
	}
	if line == 0 {
		t.Fatalf("no marker %q", marker)
	}
	var out []Callee
	for _, f := range res.Files {
		if f.Path != rel {
			continue
		}
		for _, c := range f.Callees {
			if c.Line == line && c.Name == name {
				out = append(out, c)
			}
		}
	}
	return out
}

const stubMetrics = `package metrics

import "example.org/client/prom"

type Set struct {
	Hits  prom.Counter
	ByKey map[string]*prom.Counter
	Vec   *prom.CounterVec
}

type Embeds struct{ prom.Counter }

type Alias = prom.Counter

func New() (*prom.Counter, error) { return nil, nil }
`

const stubUse = `package app

import (
	"example.com/app/metrics"
	"example.org/client/prom"
)

type Repo struct{}

func (Repo) Inc() {}

type server struct{ m *metrics.Set }

var total = prom.NewCounter(prom.CounterOpts{Name: "x"})

type wrapped struct{ metrics.Embeds }

func Known(s *server, e metrics.Embeds, w *wrapped, a metrics.Alias, x any, fam *prom.Family) {
	prom.Inc()                                 // pkgfunc
	total.Inc()                                // var
	s.m.Hits.Inc()                             // field
	s.m.ByKey["a"].Inc()                       // index
	s.m.Vec.WithLabelValues("a").Inc()         // chain
	e.Inc()                                    // embedded
	w.Inc()                                    // embedded2
	a.Inc()                                    // alias
	c, _ := metrics.New()
	c.Inc()                                    // result
	for _, g := range fam.Members {
		g.Inc()                            // range
	}
	switch v := x.(type) {
	case *prom.Counter:
		v.Inc()                            // typeswitch
	case Repo:
		v.Inc()                            // typeswitchrepo
	}
	x.(prom.Counter).Inc()                     // assert
	func(p prom.Counter) { p.Inc() }(total)    // param
	prom.Label("a").Inc()                      // conversion
	prom.Parse([]string{"a"}[0]).Inc()         // indexarg
}

func NewRepo() *Repo { return nil }

func Unknown(b prom.Box[Repo], y undeclared) {
	b.Load().Inc()                             // generic
	prom.Must(NewRepo()).Inc()                 // inferred
	prom.Zero[Repo]().Inc()                    // typearg
	prom.Must(func() Repo { return Repo{} }).Inc() // inferredfunc
	y.Inc()                                    // undeclared
	Repo{}.Missing()                           // missing
	for _, r := range b { r.Inc() }            // genericrange
	b.Load()                                   // genericself
}

func Param[C prom.Constraint](c C) C { return c }

func Instance() {
	Param(Repo{}).Inc()                        // typeparam
}
`

// TestCallOnAStubbedTypeIsExternal: when a dependency is not on the machine
// its types are unknown, but whose types they are is not. A call whose receiver
// is of a stubbed package's type leaves the repository, and is reported so;
// a receiver that could be the repository's own (a generic of the dependency
// instantiated with a repository type, a name nothing declares) is not judged.
func TestCallOnAStubbedTypeIsExternal(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":             "module example.com/app\n\ngo 1.22\n\nrequire example.org/client v1.0.0\n",
		"metrics/metrics.go": stubMetrics,
		"app.go":             stubUse,
	})
	res := checkTree(t, root, map[string]string{"GOMODCACHE": t.TempDir()})
	if res.Stats.WithStubs != 2 {
		t.Fatalf("WithStubs = %d, want 2", res.Stats.WithStubs)
	}
	for _, m := range []string{
		"pkgfunc", "var", "field", "index", "chain", "embedded", "embedded2", "alias", "result",
		"range", "typeswitch", "assert", "param", "conversion", "indexarg",
	} {
		cs := callsAt(t, res, stubUse, "app.go", m, "Inc")
		if len(cs) != 1 || !cs[0].Known || !cs[0].External || cs[0].Dst != "" {
			t.Errorf("%s: %+v, want one known external call", m, cs)
		}
	}
	if cs := callsAt(t, res, stubUse, "app.go", "genericself", "Load"); len(cs) != 1 || !cs[0].External {
		t.Errorf("genericself: %+v, want external: the method is the dependency's own", cs)
	}
	for m, name := range map[string]string{
		"generic": "Inc", "inferred": "Inc", "typearg": "Inc", "inferredfunc": "Inc", "undeclared": "Inc",
		"missing": "Missing", "genericrange": "Inc", "typeparam": "Inc",
	} {
		cs := callsAt(t, res, stubUse, "app.go", m, name)
		if len(cs) != 1 || cs[0].External {
			t.Errorf("%s: %+v, want one call that is not called external", m, cs)
		}
	}
	if cs := callsAt(t, res, stubUse, "app.go", "typeswitchrepo", "Inc"); len(cs) != 1 || !strings.HasSuffix(cs[0].Dst, "Repo.Inc") {
		t.Errorf("typeswitchrepo: %+v, want the repository's method", cs)
	}
}

// TestStubOfARepositoryPathIsNotExternal: an import below a repository
// module's own path that could not be loaded says nothing about where the
// callee is.
func TestStubOfARepositoryPathIsNotExternal(t *testing.T) {
	l := &loader{mods: []*module{{file: modFile{Path: "example.com/app"}}}}
	for p, want := range map[string]bool{
		"example.com/app": false, "example.com/app/v2/x": false,
		"example.com/application": true, "example.org/dep": true, "fmt": true,
	} {
		if got := l.outsideRepo(p); got != want {
			t.Errorf("outsideRepo(%q) = %v, want %v", p, got, want)
		}
	}
}

const heldMetrics = `package metrics

import (
	"example.org/client/atomic"
	"example.org/client/prom"
)

type Set struct {
	Hits  prom.Counter
	Own   Local
	Sub   *Sub
	Named prom.Box[Set]
	Value prom.Gauge
	Mixed *Mixed
	ByKey map[Local]prom.Counter
	Make  func() (prom.Counter, Local)
}

type Mixed struct {
	prom.Counter
	Own Local
}

func (Set) Observe() {}

type Sub struct{ Deep prom.Counter }

type Local struct{}

func (Local) Inc() {}

type Shared struct{ Box atomic.Pointer[Set] }

type Defined atomic.Pointer[Set]
`

const heldUse = `package app

import (
	"example.com/app/metrics"
	"example.org/client/atomic"
	"example.org/client/prom"
)

type server struct {
	m     atomic.Pointer[metrics.Set]
	byKey atomic.Map[string, *metrics.Set]
	lists *atomic.Pointer[[]metrics.Set]
	many  []atomic.Pointer[metrics.Set]
	two   atomic.Map[other, metrics.Set]
}

type other struct{ Hits metrics.Local }

func Held(s *server, sh *metrics.Shared) {
	m := s.m.Load()
	m.Hits.Inc()                               // field
	defer func() { m.Hits.Inc() }()            // closure
	s.m.Load().Hits.Inc()                      // direct
	(*s.m.Load()).Hits.Inc()                   // deref
	m.Sub.Deep.Inc()                           // nested
	sub := m.Sub
	sub.Deep.Inc()                             // nestedvar
	v, ok := s.byKey.Load("a")
	_ = ok
	v.Hits.Inc()                               // tuple
	for _, e := range *s.lists.Load() {
		e.Hits.Inc()                       // ranged
	}
	s.many[0].Load().Hits.Inc()                // element
	sh.Box.Load().Hits.Inc()                   // otherpkg
	local := &atomic.Pointer[metrics.Set]{}
	local.Load().Hits.Inc()                    // local
}

func Open[T any](s *server, b prom.Box[T], n prom.Node[metrics.Set]) {
	m := s.m.Load()
	m.Own.Inc()                                // own
	m.Missing.Inc()                            // nofield
	m.Inc()                                    // itself
	m.Mixed.Own.Inc()                          // embedder
	for k := range m.ByKey {
		k.Inc()                            // mapkey
	}
	_, l := m.Make()
	l.Inc()                                    // funcresult
	s.two.Load().Hits.Inc()                    // ambiguous
	b.Load().Hits.Inc()                        // typeparam
	s.many[0].Hits.Inc()                       // elementfield
	n.Value.Observe()                          // containerfield
	n.Next().Value.Observe()                   // containerfield2
}

type Gauge struct{ Hits prom.Counter }

func Plain(b prom.Box[Gauge]) { b.Load().Hits.Inc() } // samepkg

func Shadow[Gauge any](b prom.Box[Gauge]) { b.Load().Hits.Inc() } // shadowed

type Of[T any] struct{}

func (Of[Gauge]) Shadow(b prom.Box[Gauge]) { b.Load().Hits.Inc() } // shadowedrecv

var loopA = loopB.Load()
var loopB = loopA.Load()

func Loop() { loopA.Hits.Inc() }                   // loop
`

// TestFieldOfWhatAStubbedGenericHolds: atomic.Pointer[Set] of a dependency that
// is not on the machine loses the Set it holds, and the type of a field read
// from it. The field is still declared in the repository, and one of a stubbed
// package's type is not the repository's. What cannot be told apart from the
// repository's own is not judged.
func TestFieldOfWhatAStubbedGenericHolds(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":             "module example.com/app\n\ngo 1.22\n\nrequire example.org/client v1.0.0\n",
		"metrics/metrics.go": heldMetrics,
		"app.go":             heldUse,
	})
	res := checkTree(t, root, map[string]string{"GOMODCACHE": t.TempDir()})
	for _, m := range []string{
		"field", "closure", "direct", "deref", "nested", "nestedvar", "tuple", "ranged", "element", "otherpkg", "local", "samepkg",
	} {
		cs := callsAt(t, res, heldUse, "app.go", m, "Inc")
		if len(cs) != 1 || !cs[0].Known || !cs[0].External || cs[0].Dst != "" {
			t.Errorf("%s: %+v, want one known external call", m, cs)
		}
	}
	for m, name := range map[string]string{
		"own": "Inc", "nofield": "Inc", "itself": "Inc", "ambiguous": "Inc", "elementfield": "Inc",
		"embedder": "Inc", "mapkey": "Inc", "funcresult": "Inc", "typeparam": "Inc",
		"containerfield": "Observe", "containerfield2": "Observe", "loop": "Inc", "shadowed": "Inc", "shadowedrecv": "Inc",
	} {
		cs := callsAt(t, res, heldUse, "app.go", m, name)
		if len(cs) != 1 || cs[0].External {
			t.Errorf("%s: %+v, want one call that is not called external", m, cs)
		}
	}
}
