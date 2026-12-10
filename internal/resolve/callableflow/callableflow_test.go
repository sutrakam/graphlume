package callableflow

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
)

func siteSet(sites []Site) []string {
	out := make([]string, 0, len(sites))
	for _, s := range sites {
		out = append(out, fmt.Sprintf("%d:%s@%d", s.Line, s.Target, s.TargetLine))
	}
	sort.Strings(out)
	return out
}

func assertSites(t *testing.T, got []Site, want ...string) {
	t.Helper()
	sort.Strings(want)
	g := siteSet(got)
	if strings.Join(g, " ") != strings.Join(want, " ") {
		t.Fatalf("sites:\n got  %v\n want %v", g, want)
	}
}

// TestCallbackCallEdge: a function value that is passed to a parameter,
// assigned to a variable or stored in a field reaches the indirect call made
// through that parameter, variable or field. A direct call, and a call through
// a parameter no function value reaches, give no site.
func TestCallbackCallEdge(t *testing.T) {
	cases := []struct {
		lang string
		src  string
		want []string
	}{
		{"javascript", `function run(cb) {
  cb(1);
}
function onDone() {}
function onSave() {}
function onLoad() {}
function other(x) { x(); }
run(onDone);
const h = onSave;
h();
class W {
  constructor() { this.handler = onLoad; }
  fire() { this.handler(); }
}
onDone();
`, []string{"2:onDone@4", "10:onSave@5", "13:onLoad@6"}},
		{"typescript", `function run(cb: () => void): void {
  cb();
}
function onDone(): void {}
run(onDone);
`, []string{"2:onDone@4"}},
		{"python", `def run(cb):
    cb(1)

def on_done():
    pass

def on_save():
    pass

def on_load():
    pass

def other(x):
    x()

run(on_done)
h = on_save
h()

class W:
    def __init__(self):
        self.handler = on_load

    def fire(self):
        self.handler()

run(cb=on_done)
on_done()
`, []string{"2:on_done@4", "18:on_save@7", "25:on_load@10"}},
		{"go", `package p

func run(cb func(int)) {
	cb(1)
}

func onDone(int) {}
func onSave(int) {}
func onLoad(int) {}
func other(x func()) { x() }

type W struct{ handler func(int) }

func main() {
	run(onDone)
	h := onSave
	h(2)
	w := W{handler: onLoad}
	w.handler(3)
	onDone(4)
}
`, []string{"4:onDone@7", "17:onSave@8", "19:onLoad@9"}},
	}
	for _, c := range cases {
		t.Run(c.lang, func(t *testing.T) {
			got, err := Analyze(context.Background(), c.lang, []byte(c.src))
			if err != nil {
				t.Fatal(err)
			}
			assertSites(t, got, c.want...)
		})
	}
}

// TestCallbackForwardedThroughParameter: a parameter handed on to another
// function carries its values with it.
func TestCallbackForwardedThroughParameter(t *testing.T) {
	src := `def inner(fn):
    fn()

def outer(cb):
    inner(cb)

def target():
    pass

outer(target)
`
	got, err := Analyze(context.Background(), "python", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	assertSites(t, got, "2:target@7")
}

// TestCallableFlowCapNoPartial: a target set of MaxTargets is reported whole;
// one past it reports nothing for that location or anything it flows into,
// rather than an arbitrary subset; and a run past its work budget reports
// nothing at all for the file.
func TestCallableFlowCapNoPartial(t *testing.T) {
	build := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "def f%d():\n    pass\n", i)
		}
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "h = f%d\n", i)
		}
		b.WriteString("h()\ng = h\ng()\n")
		b.WriteString("def keep():\n    pass\nk = keep\nk()\n")
		return b.String()
	}

	atCap, err := Analyze(context.Background(), "python", []byte(build(MaxTargets)))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(atCap); n != 2*MaxTargets+1 {
		t.Fatalf("at the cap: want %d sites (h, g and k), got %d", 2*MaxTargets+1, n)
	}

	over, err := Analyze(context.Background(), "python", []byte(build(MaxTargets+1)))
	if err != nil {
		t.Fatal(err)
	}
	if len(over) != 1 || over[0].Target != "keep" {
		t.Fatalf("past the cap: want only the unrelated k() site, got %v", siteSet(over))
	}

	sites, err := AnalyzeBudget(context.Background(), "python", []byte(build(4)), 10)
	if !errors.Is(err, ErrBudget) {
		t.Fatalf("tiny budget: want ErrBudget, got %v", err)
	}
	if sites != nil {
		t.Fatalf("tiny budget: want no sites, got %v", siteSet(sites))
	}
}

// TestCallableFlowShadowedNameIsNotAFunction: a local that shadows a function's
// name is not that function's value.
func TestCallableFlowShadowedNameIsNotAFunction(t *testing.T) {
	src := `function a() {}
function run(cb) { cb(); }
function m(a) { run(a); }
`
	got, err := Analyze(context.Background(), "javascript", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	assertSites(t, got)
}

// TestCallableFlowUnsupportedLanguage: a language the analysis does not read
// gives nothing and no error.
func TestCallableFlowUnsupportedLanguage(t *testing.T) {
	got, err := Analyze(context.Background(), "ruby", []byte("def a; end\n"))
	if err != nil || got != nil {
		t.Fatalf("want nil, nil; got %v, %v", got, err)
	}
}
