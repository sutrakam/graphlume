package snapshot

import (
	"context"
	"sync"
	"testing"
	"time"
)

// fakeSource builds a generation's value as the list of change sets applied
// to it, so a test can see whether it was loaded or patched and from what.
type fakeSource struct {
	mu      sync.Mutex
	loads   int
	patches int
	changed map[int64][]int64 // since -> files; absent means unknown
	gate    chan struct{}     // when set, Patch waits on it
	started chan struct{}     // when set, Patch signals it on entry
}

func (f *fakeSource) Load(_ context.Context, run, seq int64) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	return []int64{-seq}, nil
}

func (f *fakeSource) Changed(_ context.Context, _ int64, since int64) ([]int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	files, ok := f.changed[since]
	return files, ok, nil
}

func (f *fakeSource) Patch(ctx context.Context, base []int64, _ int64, files []int64) ([]int64, error) {
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	f.patches++
	f.mu.Unlock()
	return append(append([]int64(nil), base...), files...), nil
}

func TestStoreLoadsThenPatches(t *testing.T) {
	ctx := context.Background()
	src := &fakeSource{changed: map[int64][]int64{1: {7, 8}}}
	s := New[[]int64](src)

	g1, err := s.At(ctx, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if g1.Patched || src.loads != 1 {
		t.Fatalf("first generation: patched=%v loads=%d, want a load", g1.Patched, src.loads)
	}
	g2, err := s.At(ctx, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !g2.Patched || src.patches != 1 || src.loads != 1 {
		t.Fatalf("second generation: patched=%v patches=%d loads=%d, want one patch", g2.Patched, src.patches, src.loads)
	}
	if got := g2.Value; len(got) != 3 || got[1] != 7 || got[2] != 8 {
		t.Fatalf("patched value %v, want the base plus files 7 and 8", got)
	}
	// Generation 1 is untouched: published generations are immutable.
	if len(g1.Value) != 1 {
		t.Fatalf("generation 1 changed to %v", g1.Value)
	}
	// Unknown changes since seq 2 fall back to a full load.
	if g3, err := s.At(ctx, 10, 3); err != nil || g3.Patched {
		t.Fatalf("unknown changes: patched=%v err=%v, want a load", g3.Patched, err)
	}
	// A new run is always loaded whole.
	if g4, err := s.At(ctx, 11, 0); err != nil || g4.Patched || g4.Run != 11 {
		t.Fatalf("new run: %+v err=%v, want a load of run 11", g4, err)
	}
}

// TestStoreAdvanceWaits: Advance, the update pass's call, builds the next
// generation even while readers are being answered from the current one,
// and returns once it is published.
func TestStoreAdvanceWaits(t *testing.T) {
	ctx := context.Background()
	src := &fakeSource{changed: map[int64][]int64{4: {3}}}
	s := New[[]int64](src)
	if _, err := s.At(ctx, 1, 4); err != nil {
		t.Fatal(err)
	}
	g, err := s.Advance(ctx, 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Patched || g.Seq != 5 || s.Current() != g {
		t.Fatalf("Advance: %+v, current %+v", g, s.Current())
	}
}

// TestSnapshotPatchesApplyInOrder: an older generation finishing after a
// newer one never replaces it, and a generation for an older run never
// replaces one for a newer run.
func TestSnapshotPatchesApplyInOrder(t *testing.T) {
	s := New[[]int64](&fakeSource{})
	g3 := &Generation[[]int64]{Run: 1, Seq: 3}
	g2 := &Generation[[]int64]{Run: 1, Seq: 2}
	if !s.publish(g3) {
		t.Fatal("first publish refused")
	}
	if s.publish(g2) {
		t.Fatal("generation 2 replaced generation 3")
	}
	if s.Current() != g3 {
		t.Fatalf("current is seq %d, want 3", s.Current().Seq)
	}
	if s.publish(&Generation[[]int64]{Run: 1, Seq: 3}) {
		t.Fatal("a second generation for the same sequence replaced the first")
	}
	old := &Generation[[]int64]{Run: 0, Seq: 9}
	if s.publish(old) {
		t.Fatal("an older run's generation replaced a newer run's")
	}
	g4 := &Generation[[]int64]{Run: 2, Seq: 0}
	if !s.publish(g4) || s.Current() != g4 {
		t.Fatal("a newer run's generation was refused")
	}

	// Racing builders: whichever order they finish in, the newest wins.
	ctx := context.Background()
	src := &fakeSource{changed: map[int64][]int64{}}
	for i := int64(0); i < 64; i++ {
		src.changed[i] = []int64{i}
	}
	r := New[[]int64](src)
	if _, err := r.At(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for seq := int64(1); seq <= 32; seq++ {
		wg.Add(1)
		go func(seq int64) {
			defer wg.Done()
			if _, err := r.Advance(ctx, 1, seq); err != nil {
				t.Error(err)
			}
		}(seq)
	}
	wg.Wait()
	cur := r.Current()
	if cur.Seq != 32 {
		t.Fatalf("after racing builders current is seq %d, want 32", cur.Seq)
	}
	// Each generation was built from the one before it: the values never go
	// backwards in the applied change sets.
	for i := 2; i < len(cur.Value); i++ {
		if cur.Value[i] <= cur.Value[i-1] {
			t.Fatalf("patches applied out of order: %v", cur.Value)
		}
	}
}

// TestReadersNeverBlockedByRebuild: while generation N+1 is being built,
// a reader asking for the newest sequence, N+1, is answered at once from
// generation N, and sees N+1 after the swap.
func TestReadersNeverBlockedByRebuild(t *testing.T) {
	ctx := context.Background()
	src := &fakeSource{changed: map[int64][]int64{1: {5}}}
	s := New[[]int64](src)
	g1, err := s.At(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	src.gate = make(chan struct{})
	src.started = make(chan struct{}, 1)

	done := make(chan *Generation[[]int64])
	go func() {
		g, err := s.Advance(ctx, 1, 2)
		if err != nil {
			t.Error(err)
		}
		done <- g
	}()
	<-src.started

	read := make(chan struct{})
	go func() {
		defer close(read)
		if g, err := s.At(ctx, 1, 2); err != nil || g != g1 {
			t.Errorf("a reader during the build got %+v, %v, want generation N", g, err)
		}
	}()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("a reader was blocked by the build of N+1")
	}

	close(src.gate)
	g2 := <-done
	if g2 == nil || g2.Seq != 2 || s.Current() != g2 {
		t.Fatalf("after the build current is %+v, want seq 2", s.Current())
	}
	if g, err := s.At(ctx, 1, 2); err != nil || g != g2 {
		t.Fatalf("a reader after the swap got %+v, %v, want N+1", g, err)
	}
}

// baseSource names the changes from the base value instead of its sequence.
type baseSource struct {
	fakeSource
	asked [][]int64
}

func (b *baseSource) ChangedSince(_ context.Context, base []int64, _ int64) ([]int64, bool, error) {
	b.asked = append(b.asked, base)
	return []int64{42}, true, nil
}

// TestStoreAsksABaseChangerWithTheBaseValue: a Source that names its
// changes from the published value is asked with it, and Changed is not.
func TestStoreAsksABaseChangerWithTheBaseValue(t *testing.T) {
	ctx := context.Background()
	src := &baseSource{}
	s := New[[]int64](src)
	if _, err := s.At(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	g, err := s.At(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Patched || len(src.asked) != 1 || len(src.asked[0]) != 1 || src.asked[0][0] != -1 {
		t.Fatalf("patched %v, asked with %v; want a patch asked with the base value [-1]", g.Patched, src.asked)
	}
	if got := g.Value; len(got) != 2 || got[1] != 42 {
		t.Fatalf("value %v, want the base patched with file 42", got)
	}
}

// TestAtDetachedOutlivesItsCaller: a caller that gives up returns at once,
// and the build it started is still published.
func TestAtDetachedOutlivesItsCaller(t *testing.T) {
	src := &fakeSource{changed: map[int64][]int64{1: {7}}, gate: make(chan struct{}), started: make(chan struct{}, 1)}
	s := New[[]int64](src)
	if _, err := s.At(context.Background(), 1, 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := s.AtDetached(ctx, 1, 2)
		done <- err
	}()
	<-src.started
	cancel()
	if err := <-done; err == nil {
		t.Fatal("a cancelled caller was not let go")
	}
	close(src.gate)
	deadline := time.Now().Add(5 * time.Second)
	for s.Current().Seq != 2 {
		if time.Now().After(deadline) {
			t.Fatal("the detached build was abandoned with its caller")
		}
		time.Sleep(time.Millisecond)
	}
}
