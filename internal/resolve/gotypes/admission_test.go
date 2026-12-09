package gotypes

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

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
// count: a budget of one package's worth checks one at a time; a budget too
// small for even one package still lets the check finish, one at a time; a
// budget that fits everything checks several at once; and what is found is
// the serial run's.
func TestGoTypesConcurrencyBounded(t *testing.T) {
	// Every source file is padded to the same length, so every task's
	// estimate is the same: a budget of one estimate admits exactly one at a
	// time, never two.
	tree := workersTree()
	longest := 0
	for name, src := range tree {
		if strings.HasSuffix(name, ".go") {
			longest = max(longest, len(src))
		}
	}
	for name, src := range tree {
		if strings.HasSuffix(name, ".go") {
			tree[name] = src + "\n//" + strings.Repeat("x", longest-len(src)) + "\n"
		}
	}
	root := t.TempDir()
	writeTree(t, root, tree)
	serial := run(t, root, "", workers(1))

	l := &loader{}
	var biggest uint64
	for _, f := range []string{"base/base.go", "top/top.go", "right/right.go", "left/left.go"} {
		e := l.estimate([]string{root + "/" + f})
		if biggest != 0 && e != biggest {
			t.Fatalf("estimates differ: %d and %d", e, biggest)
		}
		biggest = e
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
		a := newAdmission(b.admit)
		got := run(t, root, "", func(o *Options) {
			o.workers = 16
			o.adm = a
		})
		sameRun(t, tc.name, serial, got)
		if b.kinds["gotypes"] == 0 {
			t.Fatalf("%s: no gotypes reservation was asked for (kinds %v)", tc.name, b.kinds)
		}
		if a.peak != 1 {
			t.Fatalf("%s: %d packages checked at once with 16 workers, want 1", tc.name, a.peak)
		}
		if b.peakHeld > 1 {
			t.Fatalf("%s: %d reservations held at once, want at most 1", tc.name, b.peakHeld)
		}
	}

	// A budget that fits everything leaves the workers alone: left and right
	// depend only on base, so with each package kept counted a while they are
	// checked side by side.
	b := &fakeBudget{size: 1 << 40}
	a := newAdmission(b.admit)
	a.linger = func() { time.Sleep(200 * time.Millisecond) }
	sameRun(t, "unbounded", serial, run(t, root, "", func(o *Options) {
		o.workers = 16
		o.adm = a
	}))
	if b.overBudget != 0 {
		t.Fatalf("a budget that fits everything refused %d reservations", b.overBudget)
	}
	if a.peak < 2 {
		t.Fatalf("a budget that fits everything checked %d packages at once, want more than 1", a.peak)
	}
	if b.peakHeld < 2 {
		t.Fatalf("a budget that fits everything held %d reservations at once, want more than 1", b.peakHeld)
	}
}

// TestGoTypesAdmissionWakesOnCancel: a package waiting for the budget goes
// ahead as soon as the check's context is cancelled, without waiting for a
// running package to end.
func TestGoTypesAdmissionWakesOnCancel(t *testing.T) {
	b := &fakeBudget{size: 10}
	a := newAdmission(b.admit)
	first := a.acquire(context.Background(), 10)
	defer first()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		a.acquire(ctx, 10)()
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("a package over budget went ahead while another ran")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the context did not wake the waiting package")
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

// TestGoTypesAdmissionSkipsEmptyAndAdmitsConcurrently: a package with nothing
// to check reserves nothing (the budget's file work is not paid for it), and
// two packages ask the budget at the same time rather than one behind the
// other's file I/O.
func TestGoTypesAdmissionSkipsEmptyAndAdmitsConcurrently(t *testing.T) {
	var calls int
	var mu sync.Mutex
	a := newAdmission(func(string, uint64) (func(), error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return func() {}, nil
	})
	a.acquire(context.Background(), 0)()
	if calls != 0 {
		t.Fatalf("a zero-byte package asked the budget %d times, want 0", calls)
	}

	inside := make(chan struct{}, 2)
	both := make(chan struct{})
	a = newAdmission(func(string, uint64) (func(), error) {
		inside <- struct{}{}
		select {
		case <-both:
		case <-time.After(2 * time.Second):
		}
		return func() {}, nil
	})
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.acquire(context.Background(), 10)()
		}()
	}
	for i := range 2 {
		select {
		case <-inside:
		case <-time.After(time.Second):
			t.Fatalf("only %d of 2 packages were asking the budget at once", i)
		}
	}
	close(both)
	wg.Wait()
}

// TestCheckWorkersFromOptions: a caller's worker count (resolve --workers)
// sets how many packages are checked at once, ahead of the environment.
func TestCheckWorkersFromOptions(t *testing.T) {
	env := func(string) string { return "7" }
	if n := checkWorkers(Options{Workers: 3}, env); n != 3 {
		t.Fatalf("checkWorkers = %d with Workers 3, want 3", n)
	}
	if n := checkWorkers(Options{}, env); n != 7 {
		t.Fatalf("checkWorkers = %d with no Workers, want the environment's 7", n)
	}
}
