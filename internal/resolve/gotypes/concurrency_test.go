package gotypes

import (
	"path/filepath"
	"reflect"
	"testing"
)

// workersTree has what the concurrent check must agree with the serial one
// on: a chain and a diamond of imports, in-package and external tests, an
// external test that imports a dependant of the package under test (which is
// then re-checked against the test-augmented package), implementations across
// packages and in a test fake, a type error in a file and its in-package test,
// a dot import of a missing package, a package that does not parse, a local
// interface method, and a second module, with its own build list, whose
// import paths sort between the first module's.
func workersTree() map[string]string {
	return map[string]string{
		"go.mod": "module example.com/w\n\ngo 1.22\n",
		"base/base.go": `package base

import "strings"

type Shape interface{ Area() int }

type Sq struct{ N int }

func (s Sq) Area() int { return s.N * s.N }

func Up(s string) string { return strings.ToUpper(s) }
`,
		"left/left.go": `package left

import "example.com/w/base"

type L struct{ base.Sq }

func Make() base.Shape { return base.Sq{N: 2} }

func Name() string { return base.Up("left") }
`,
		"right/right.go": `package right

import (
	"fmt"

	"example.com/w/base"
)

type R struct{ W int }

func (r *R) Area() int { return r.W }

func Show(s base.Shape) string { return fmt.Sprint(s.Area()) }

var Bad int = "not an int"
`,
		"right/right_test.go": `package right

import "testing"

type fake struct{}

func (fake) Area() int { return 0 }

func TestShow(t *testing.T) { _ = Show(fake{}); var x string = 1; _ = x }
`,
		"top/top.go": `package top

import (
	"example.com/w/left"
	"example.com/w/right"
)

func Run() string { return right.Show(left.Make()) + left.Name() }

func Local(x interface{ Do() int }) int { return x.Do() }
`,
		"top/top_ext_test.go": `package top_test

import (
	"testing"

	"example.com/w/right"
	"example.com/w/top"
)

func TestRun(t *testing.T) { _ = top.Run(); _ = right.Show(nil) }
`,
		"base/base_ext_test.go": `package base_test

import (
	"testing"

	"example.com/w/base"
	"example.com/w/left"
)

func TestUp(t *testing.T) { _ = base.Up(left.Name()) }
`,
		"dot/dot.go": `package dot

import . "example.com/missing/thing"

func D() int { return Thing() }
`,
		"broken/broken.go": "package broken\n\nfunc B() int { return 1 \n",
		"user/user.go": `package user

import "example.com/w/broken"

func U() int { return broken.B() }
`,
		// A second module: its paths sort between the first's ("example.com/m..."
		// before "example.com/w..."), and it has a build list of its own.
		"mod2/go.mod": "module example.com/m2\n\ngo 1.22\n",
		"mod2/a/a.go": `package a

import "strings"

type A struct{}

func (A) Area() int { return len(strings.Repeat("a", 2)) }
`,
		"mod2/b/b.go": `package b

import "example.com/m2/a"

func B() int { return a.A{}.Area() }
`,
	}
}

// sameRun fails unless two results are identical in everything a run's
// scheduling could change: same compares facts, implementations, type errors
// and statistics; Unjudged is compared here.
func sameRun(t *testing.T, what string, want, got *Result) {
	t.Helper()
	same(t, what, want, got)
	if !reflect.DeepEqual(want.Unjudged, got.Unjudged) {
		t.Fatalf("%s: unjudged differ\nwant %+v\n got %+v", what, want.Unjudged, got.Unjudged)
	}
}

func workers(n int) func(*Options) { return func(o *Options) { o.workers = n } }

// TestConcurrentCheckMatchesSerial is the proof that checking units at once
// changes nothing: the serial path (one worker, the units in order) against
// several concurrent runs, on the fixture project, on a tree built to exercise
// every shared structure, and on that tree checked with an index that holds
// only some of its files (so imported packages are made lazily).
func TestConcurrentCheckMatchesSerial(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, workersTree())
	partial := []string{"top/top.go", "top/top_ext_test.go", "right/right_test.go", "mod2/b/b.go", "dot/dot.go"}
	for _, tc := range []struct {
		name string
		root string
		mod  func(*Options)
	}{
		{"fixture", proj, nil},
		{"tree", root, nil},
		{"tree, partial index", root, func(o *Options) { o.Files = partial }},
	} {
		with := func(n int) func(*Options) {
			return func(o *Options) {
				if tc.mod != nil {
					tc.mod(o)
				}
				o.workers = n
			}
		}
		serial := run(t, tc.root, "", with(1))
		if len(serial.Files) == 0 {
			t.Fatalf("%s: the serial run found nothing", tc.name)
		}
		for _, n := range []int{2, 4, 16, 16, 16} {
			sameRun(t, tc.name, serial, run(t, tc.root, "", with(n)))
		}
		// And with the export cache, cold then warm.
		dir := t.TempDir()
		sameRun(t, tc.name+", cold cache", serial, run(t, tc.root, dir, with(8)))
		sameRun(t, tc.name+", warm cache", serial, run(t, tc.root, dir, with(8)))
	}
}

// TestConcurrentCheckMatchesSerialOnThisRepository is the same proof on real
// code: GraphLume's own source, with its dependencies and three modules.
func TestConcurrentCheckMatchesSerialOnThisRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("checks the whole repository several times")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root = snapshot(t, root)
	dir := t.TempDir()
	serial := run(t, root, dir, workers(1))
	if serial.Stats.Packages < 50 {
		t.Skipf("only %d packages", serial.Stats.Packages)
	}
	for i := 0; i < 2; i++ {
		par := run(t, root, dir, workers(0))
		t.Logf("serial %v, concurrent %v", serial.Stats.Elapsed, par.Stats.Elapsed)
		sameRun(t, "this repository", serial, par)
	}
}
