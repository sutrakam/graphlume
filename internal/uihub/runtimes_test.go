package uihub

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeBuilds struct {
	mu     sync.Mutex
	built  map[string]int
	closed map[string]int
	fail   map[string]error
	gate   chan struct{}
	h      func(id string) http.Handler
}

func newFakeBuilds() *fakeBuilds {
	return &fakeBuilds{built: map[string]int{}, closed: map[string]int{}, fail: map[string]error{}}
}

func (f *fakeBuilds) build(_ context.Context, p Project) (http.Handler, func(), error) {
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[p.ID]; err != nil {
		return nil, nil, err
	}
	f.built[p.ID]++
	h := http.Handler(http.NotFoundHandler())
	if f.h != nil {
		h = f.h(p.ID)
	}
	return h, func() { f.mu.Lock(); f.closed[p.ID]++; f.mu.Unlock() }, nil
}

func (f *fakeBuilds) counts(id string) (built, closed int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.built[id], f.closed[id]
}

type clock struct{ now atomic.Int64 }

func (c *clock) Now() time.Time      { return time.Unix(0, c.now.Load()) }
func (c *clock) add(d time.Duration) { c.now.Add(int64(d)) }
func acquire(t *testing.T, r *Runtimes, id string) func() {
	t.Helper()
	_, release, err := r.Acquire(context.Background(), Project{ID: id}, filepath.Join(t.TempDir(), "none"))
	if err != nil {
		t.Fatalf("acquire %s: %v", id, err)
	}
	return release
}

func TestRuntimesBuildOnceForConcurrentFirstRequests(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	f.gate = make(chan struct{})
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, release, err := r.Acquire(context.Background(), Project{ID: "a"}, "")
			if err != nil {
				t.Error(err)
				return
			}
			release()
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(f.gate)
	wg.Wait()
	if built, _ := f.counts("a"); built != 1 {
		t.Fatalf("built %d times, want 1", built)
	}
}

func TestRuntimesEvictLeastRecentlyUsedAtCap(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	r := NewRuntimes(context.Background(), f.build, Config{Max: 2, Idle: time.Hour})
	for _, id := range []string{"a", "b", "c"} {
		acquire(t, r, id)()
	}
	if _, closed := f.counts("a"); closed != 1 {
		t.Errorf("a closed %d, want 1 (least recently used)", closed)
	}
	if r.Len() != 2 || !r.Open("b") || !r.Open("c") {
		t.Errorf("open: len %d b %v c %v", r.Len(), r.Open("b"), r.Open("c"))
	}
}

func TestRuntimesNeverCloseABusyRuntime(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	r := NewRuntimes(context.Background(), f.build, Config{Max: 1, Idle: time.Hour})
	holdA := acquire(t, r, "a")
	acquire(t, r, "b")()
	if _, closed := f.counts("a"); closed != 0 {
		t.Fatal("a busy runtime was closed")
	}
	holdA()
	if r.Len() != 1 {
		t.Errorf("after release len = %d, want the cap of 1", r.Len())
	}
}

func TestRuntimesEvictIdle(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	c := &clock{}
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Minute, Now: c.Now})
	acquire(t, r, "a")()
	hold := acquire(t, r, "b")
	c.add(2 * time.Minute)
	if n := r.EvictIdle(); n != 1 {
		t.Fatalf("evicted %d, want 1 (b is busy)", n)
	}
	if _, closed := f.counts("a"); closed != 1 {
		t.Error("idle a was not closed")
	}
	hold()
}

func TestRuntimesRetireClosesOnLastRelease(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	hold := acquire(t, r, "a")
	r.Retire("a")
	if _, closed := f.counts("a"); closed != 0 {
		t.Fatal("retire closed a runtime still serving")
	}
	hold()
	if _, closed := f.counts("a"); closed != 1 {
		t.Fatal("the last release did not close a retired runtime")
	}
	acquire(t, r, "a")()
	if built, _ := f.counts("a"); built != 2 {
		t.Errorf("built %d, want a rebuild after retire", built)
	}
}

func TestRuntimesFailedBuildIsNotCached(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	f.fail["a"] = errors.New("schema mismatch")
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	if _, _, err := r.Acquire(context.Background(), Project{ID: "a"}, ""); err == nil {
		t.Fatal("a failed build returned a handler")
	}
	f.mu.Lock()
	delete(f.fail, "a")
	f.mu.Unlock()
	acquire(t, r, "a")()
	if built, _ := f.counts("a"); built != 1 {
		t.Errorf("built %d, want 1 after the fix", built)
	}
}

func TestRuntimesRebuildWhenIndexReplaced(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	db := filepath.Join(t.TempDir(), "index.db")
	if err := os.WriteFile(db, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	get := func() {
		_, release, err := r.Acquire(context.Background(), Project{ID: "a"}, db)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	get()
	get()
	if built, _ := f.counts("a"); built != 1 {
		t.Fatalf("built %d before replacement, want 1", built)
	}
	tmp := db + ".new"
	if err := os.WriteFile(tmp, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, db); err != nil {
		t.Fatal(err)
	}
	get()
	if built, closed := f.counts("a"); built != 2 || closed != 1 {
		t.Errorf("after replacement built %d closed %d, want 2 and 1", built, closed)
	}
}

func TestRuntimesClosedRefusesNewWork(t *testing.T) {
	t.Parallel()
	f := newFakeBuilds()
	r := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	acquire(t, r, "a")()
	r.Close()
	if _, closed := f.counts("a"); closed != 1 {
		t.Error("Close did not close an idle runtime")
	}
	if _, _, err := r.Acquire(context.Background(), Project{ID: "b"}, ""); !errors.Is(err, ErrClosed) {
		t.Errorf("err = %v, want ErrClosed", err)
	}
}
