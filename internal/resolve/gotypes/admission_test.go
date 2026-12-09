package gotypes

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/governor"
)

// TestMain points the go/types admission at a budget of the test's own, so a
// test run never reserves from the machine-wide budget in the user's home.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "gotypes-governor-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	admitGoTypes = governor.Budget{Dir: dir}.Admit
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// fakeBudget is an in-process budget that records the most bytes, and the
// most reservations, held at once.
type fakeBudget struct {
	mu         sync.Mutex
	size       uint64
	used       uint64
	held       int
	peakBytes  uint64
	peakHeld   int
	kinds      map[string]int
	overBudget int
}

func (b *fakeBudget) admit(kind string, n uint64) (func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.kinds == nil {
		b.kinds = map[string]int{}
	}
	b.kinds[kind]++
	if b.used+n > b.size {
		b.overBudget++
		return nil, fmt.Errorf("%w: test", governor.ErrOverBudget)
	}
	b.used += n
	b.held++
	b.peakBytes = max(b.peakBytes, b.used)
	b.peakHeld = max(b.peakHeld, b.held)
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			b.used -= n
			b.held--
			b.mu.Unlock()
		})
	}, nil
}

// TestGoTypesConcurrencyBounded: the packages checked at once are as many as
// the memory budget admits, at file bytes x 12 each, whatever the worker
// count; a budget too small for even one package still lets the check finish,
// one package at a time; and what is found is the serial run's.
func TestGoTypesConcurrencyBounded(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, workersTree())
	serial := run(t, root, "", workers(1))

	// The largest single task's estimate: a budget of exactly that admits
	// one task at a time at least, and two only when they fit together.
	l := &loader{}
	var biggest uint64
	for _, f := range []string{"base/base.go", "top/top.go", "right/right.go", "left/left.go"} {
		biggest = max(biggest, l.estimate([]string{root + "/" + f}))
	}
	if biggest == 0 {
		t.Fatal("no estimate for the tree's files")
	}

	for _, tc := range []struct {
		name string
		size uint64
	}{
		{"one package's worth", biggest},
		{"smaller than any package", 1},
	} {
		b := &fakeBudget{size: tc.size}
		got := run(t, root, "", func(o *Options) {
			o.workers = 16
			o.admit = b.admit
		})
		sameRun(t, tc.name, serial, got)
		if b.kinds["gotypes"] == 0 {
			t.Fatalf("%s: no gotypes reservation was asked for (kinds %v)", tc.name, b.kinds)
		}
		if b.peakBytes > tc.size {
			t.Fatalf("%s: %d bytes reserved at once, budget %d", tc.name, b.peakBytes, tc.size)
		}
		if b.overBudget == 0 {
			t.Fatalf("%s: 16 workers never met the budget; the bound was not exercised", tc.name)
		}
	}

	// A budget that fits everything leaves the workers alone.
	b := &fakeBudget{size: 1 << 40}
	sameRun(t, "unbounded", serial, run(t, root, "", func(o *Options) {
		o.workers = 16
		o.admit = b.admit
	}))
	if b.overBudget != 0 {
		t.Fatalf("a budget that fits everything refused %d reservations", b.overBudget)
	}
}

// TestGoTypesEstimate: a package's estimate is its files' bytes times 12.
func TestGoTypesEstimate(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"a.go": "package a\n", "b.go": "package a // b\n"})
	l := &loader{}
	got := l.estimate([]string{root + "/a.go", root + "/b.go", root + "/missing.go"})
	if want := uint64(len("package a\n")+len("package a // b\n")) * gotypesBytesPerSourceByte; got != want {
		t.Fatalf("estimate = %d, want %d", got, want)
	}
	if gotypesBytesPerSourceByte != 12 {
		t.Fatalf("bytes per source byte = %d, want 12", gotypesBytesPerSourceByte)
	}
	l.overlay = map[string][]byte{root + "/a.go": []byte("package a; var x = 1\n")}
	if got, want := l.estimate([]string{root + "/a.go"}), uint64(len("package a; var x = 1\n"))*12; got != want {
		t.Fatalf("overlay estimate = %d, want %d", got, want)
	}
}
