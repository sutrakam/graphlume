package auditfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	acqfs "github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
)

func TestBatcherKeepsEveryLineInOrderPerWriter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := NewBatcher(w)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				_, _ = fmt.Fprintf(b, "{\"w\":%d,\"n\":%d}\n", i, j)
			}
		}(i)
	}
	wg.Wait()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	dropped, _ := ReadDropped(path)
	if got := countLines(t, dir); got+int(dropped) != 2000 || dropped != 0 {
		t.Errorf("%d lines, %d dropped; want 2000, 0", got, dropped)
	}
	next := map[int]int{}
	raw, _ := os.ReadFile(path)
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var v struct{ W, N int }
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Fatalf("bad line %q: %v", l, err)
		}
		if v.N != next[v.W] {
			t.Fatalf("writer %d: got n=%d, want %d", v.W, v.N, next[v.W])
		}
		next[v.W]++
	}
}

// Several processes' batchers share one log: every line is written or counted.
func TestBatchersConcurrentEveryLineWrittenOrCounted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	var wg sync.WaitGroup
	bs := make([]*Batcher, 6)
	for i := range bs {
		w, err := Open(path, Options{MaxBytes: 32 << 10, MaxBackups: 1000, LockWait: 5 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		bs[i] = NewBatcher(w)
	}
	for i, b := range bs {
		wg.Add(1)
		go func(i int, b *Batcher) {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				_, _ = fmt.Fprintf(b, `{"w":%d,"n":%d,"pad":"%s"}`+"\n", i, j, strings.Repeat("x", 30))
			}
		}(i, b)
	}
	wg.Wait()
	// Every batcher is closed even when one fails, so none is still writing
	// into the directory when TempDir removes it.
	for _, b := range bs {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	}
	dropped, _ := ReadDropped(path)
	written := countLines(t, dir)
	t.Logf("written %d, dropped %d of 6000", written, dropped)
	if written+int(dropped) != 6000 {
		t.Errorf("written %d + dropped %d != 6000", written, dropped)
	}
}

// A writer that died mid-line leaves a torn tail; the next batch starts on a
// fresh line and every one of its lines is intact.
func TestWriteBatchAfterCrashedWriterMidBatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	if err := os.WriteFile(path, []byte("{\"ok\":1}\n{\"torn\":"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := NewBatcher(w)
	for j := 0; j < 3; j++ {
		_, _ = fmt.Fprintf(b, "{\"n\":%d}\n", j)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d lines, want 5: %q", len(lines), lines)
	}
	for _, l := range append(lines[:1:1], lines[2:]...) {
		if !json.Valid([]byte(l)) {
			t.Errorf("line %q is not whole", l)
		}
	}
	if json.Valid([]byte(lines[1])) {
		t.Errorf("the torn line should stay torn, on its own line: %q", lines[1])
	}
}

// The lock is held elsewhere for longer than LockWait: the batch is dropped,
// counted by lines, and Close records the count in the dropped file.
func TestBatcherCountsDroppedLinesAndFlushesOnClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	w, err := Open(path, Options{LockWait: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	held, err := acqfs.TryLock(LockPath(path))
	if err != nil {
		t.Fatal(err)
	}
	b := NewBatcher(w)
	for j := 0; j < 10; j++ {
		_, _ = fmt.Fprintf(b, "{\"n\":%d}\n", j)
	}
	deadline := time.Now().Add(5 * time.Second)
	for w.Dropped() < 10 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	_ = held.Unlock()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if w.Dropped() != 10 {
		t.Fatalf("Dropped = %d, want 10", w.Dropped())
	}
	if n, _ := ReadDropped(path); n != 10 {
		t.Errorf("dropped file = %d, want 10", n)
	}
	if got := countLines(t, dir); got != 0 {
		t.Errorf("%d lines written while the lock was held", got)
	}
}

func TestBatcherWriteAfterCloseIsCounted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, _ := Open(path, Options{})
	b := NewBatcher(w)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	_, _ = b.Write([]byte("{}\n"))
	if w.Dropped() != 1 {
		t.Errorf("Dropped = %d, want 1", w.Dropped())
	}
	if err := b.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestBatcherQueueOverflowIsCounted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	w, _ := Open(path, Options{LockWait: time.Millisecond})
	held, err := acqfs.TryLock(LockPath(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	b := NewBatcher(w)
	n := batchQueue*3 + 10
	for j := 0; j < n; j++ {
		_, _ = b.Write([]byte("{}\n"))
	}
	_ = held.Unlock()
	_ = b.Close()
	written := countLines(t, filepath.Dir(path))
	if written+int(w.Dropped()) != n {
		t.Errorf("written %d + dropped %d != %d", written, w.Dropped(), n)
	}
}

// TestBatcherCloseRecordsDropsPastABusyLock: a peer holds the lock for much
// longer than LockWait while a Batcher closes. Under -race and a loaded
// machine that is ordinary, and five LockWait-sized tries used to give up,
// losing the drop count. Close keeps trying for closeFlushWait.
func TestBatcherCloseRecordsDropsPastABusyLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	w, err := Open(path, Options{LockWait: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	b := NewBatcher(w)
	held, err := acqfs.TryLock(LockPath(path))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintln(b, `{"n":1}`)
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(150 * time.Millisecond)
		_ = held.Unlock()
	}()
	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	<-released
	dropped, _ := ReadDropped(path)
	if written := countLines(t, dir); written+int(dropped) != 1 {
		t.Fatalf("written %d + dropped %d != 1", written, dropped)
	}
}
