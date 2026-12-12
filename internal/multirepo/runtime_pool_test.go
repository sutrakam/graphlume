package multirepo

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// sizedBuilder builds runtimes of a fixed estimated size per repo and records
// which ones are open.
type sizedBuilder struct {
	mu     sync.Mutex
	sizes  map[string]int64
	open   map[string]bool
	builds atomic.Int32
}

func (b *sizedBuilder) build(_ context.Context, repo string) (*Runtime, error) {
	b.builds.Add(1)
	b.mu.Lock()
	b.open[repo] = true
	size := b.sizes[repo]
	b.mu.Unlock()
	return &Runtime{Value: repo, Bytes: size, Close: func() {
		b.mu.Lock()
		b.open[repo] = false
		b.mu.Unlock()
	}}, nil
}

func (b *sizedBuilder) isOpen(repo string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.open[repo]
}

func TestPoolEvictsByBytes(t *testing.T) {
	b := &sizedBuilder{
		sizes: map[string]int64{"a": 40, "b": 40, "c": 40, "tiny1": 1, "tiny2": 1},
		open:  map[string]bool{},
	}
	p := NewPool(RuntimePoolConfig{MaxBytes: 100}, b.build)
	defer p.Close()
	ctx := context.Background()

	use := func(repo string) {
		t.Helper()
		rt, release, err := p.Acquire(ctx, repo)
		if err != nil {
			t.Fatalf("acquire %s: %v", repo, err)
		}
		if rt.Repo != repo || rt.Value != repo {
			t.Fatalf("acquire %s returned runtime %q/%v", repo, rt.Repo, rt.Value)
		}
		release()
	}

	use("a")
	use("b")
	if got := p.Bytes(); got != 80 {
		t.Fatalf("Bytes after a,b = %d, want 80", got)
	}
	use("a") // a is now the most recently used
	use("c") // 120 > 100: the least recently used (b) goes
	if b.isOpen("b") {
		t.Fatal("b should have been evicted as least recently used")
	}
	if !b.isOpen("a") || !b.isOpen("c") {
		t.Fatal("a and c should stay open")
	}
	if got := p.Bytes(); got != 80 {
		t.Fatalf("Bytes after eviction = %d, want 80", got)
	}

	// Small runtimes fit beside large ones: the bound is bytes, not a count.
	use("tiny1")
	use("tiny2")
	if p.Len() != 4 || !b.isOpen("a") || !b.isOpen("c") {
		t.Fatalf("four runtimes of 82 bytes fit a 100-byte budget; open = %d", p.Len())
	}

	// A runtime in use is never evicted, even when over budget.
	rtA, releaseA, err := p.Acquire(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	_ = rtA
	use("b") // a pinned; c and the tinies are the candidates
	if !b.isOpen("a") {
		t.Fatal("a pinned runtime was evicted")
	}
	if b.isOpen("c") {
		t.Fatal("c should have been evicted to make room for b")
	}
	releaseA()
	releaseA() // idempotent
	if got := p.Bytes(); got > 100 {
		t.Fatalf("Bytes after release = %d, want at most 100", got)
	}

	before := b.builds.Load()
	use("a")
	if b.builds.Load() != before {
		t.Fatal("a cached runtime was rebuilt")
	}
}

func TestPerRepoCallCap(t *testing.T) {
	b := &sizedBuilder{sizes: map[string]int64{"a": 1, "b": 1}, open: map[string]bool{}}
	p := NewPool(RuntimePoolConfig{MaxBytes: 100}, b.build)
	defer p.Close()
	if got := p.cfg.MaxCallsPerRepo; got != 4 {
		t.Fatalf("default per-repo call cap = %d, want 4", got)
	}
	ctx := context.Background()

	var releases []func()
	for i := 0; i < 4; i++ {
		_, release, err := p.Acquire(ctx, "a")
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		releases = append(releases, release)
	}

	// Another repository is not held back by a's cap.
	_, releaseB, err := p.Acquire(ctx, "b")
	if err != nil {
		t.Fatalf("b blocked by a's cap: %v", err)
	}
	releaseB()

	// A fifth call on a waits; with a deadline it gives up.
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	_, _, err = p.Acquire(short, "a")
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("fifth call on a: err = %v, want deadline exceeded", err)
	}

	// A fifth call proceeds once one of the four releases.
	got := make(chan error, 1)
	go func() {
		_, release, err := p.Acquire(ctx, "a")
		if err == nil {
			release()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("fifth call returned before a release: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	releases[0]()
	releases[0]() // a second release must not free a second slot
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("fifth call after release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fifth call did not proceed after a release")
	}
	if n := p.Calls("a"); n != 3 {
		t.Fatalf("calls in flight on a = %d, want 3", n)
	}
	for _, r := range releases[1:] {
		r()
	}
	if n := p.Calls("a"); n != 0 {
		t.Fatalf("calls in flight on a = %d, want 0", n)
	}
}

// TestPoolKeepsOneOversizedRuntime: a runtime larger than the whole budget
// stays open while it is the most recently used, so a repository bigger than
// MaxBytes is not rebuilt on every call; using another repository evicts it.
func TestPoolKeepsOneOversizedRuntime(t *testing.T) {
	b := &sizedBuilder{sizes: map[string]int64{"huge": 500, "small": 10}, open: map[string]bool{}}
	p := NewPool(RuntimePoolConfig{MaxBytes: 100}, b.build)
	defer p.Close()
	ctx := context.Background()
	for range 3 {
		_, release, err := p.Acquire(ctx, "huge")
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	if n := b.builds.Load(); n != 1 {
		t.Fatalf("the oversized runtime was built %d times over 3 calls, want 1", n)
	}
	_, release, err := p.Acquire(ctx, "small")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if b.isOpen("huge") {
		t.Fatal("the oversized runtime stayed open after another repository was used")
	}
}

// TestEstimateIndexBytesIsCapped: an index larger on disk than a runtime
// keeps resident (the reader's memory map and page cache) counts only that.
func TestEstimateIndexBytesIsCapped(t *testing.T) {
	db := t.TempDir() + "/index.db"
	f, err := os.Create(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxIndexResidentBytes * 4); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got := EstimateIndexBytes(db); got != maxIndexResidentBytes {
		t.Fatalf("estimate %d for a %d-byte index, want the cap %d", got, maxIndexResidentBytes*4, maxIndexResidentBytes)
	}
}

// Hold keeps a runtime open without taking a call slot: holders beyond
// MaxCallsPerRepo do not stop a call, and a held runtime is not evicted.
func TestPoolHoldTakesNoCallSlot(t *testing.T) {
	b := &sizedBuilder{sizes: map[string]int64{"a": 60, "b": 60}, open: map[string]bool{}}
	p := NewPool(RuntimePoolConfig{MaxBytes: 100, MaxCallsPerRepo: 1}, b.build)
	defer p.Close()
	ctx := context.Background()

	var holds []func()
	for range 3 {
		_, release, err := p.Hold(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		holds = append(holds, release)
	}
	if n := p.Calls("a"); n != 0 {
		t.Errorf("holds took %d call slots, want 0", n)
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, release, err := p.Acquire(callCtx, "a")
	if err != nil {
		t.Fatalf("a call while a is held: %v", err)
	}
	release()

	_, release, err = p.Acquire(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if !b.isOpen("a") {
		t.Error("a held runtime was evicted")
	}
	for _, r := range holds {
		r()
	}
	holds[0]() // a second release does nothing
	if _, release, err = p.Acquire(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	release()
	if b.isOpen("a") {
		t.Error("a runtime no longer held stayed open over the budget")
	}
	if n := p.Calls("a"); n != 0 {
		t.Errorf("released holds left %d call slots taken", n)
	}
}
