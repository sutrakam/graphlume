package cli

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFairLockOffIsPlainLock(t *testing.T) {
	parallelTest(t)
	p := filepath.Join(t.TempDir(), "reindex.lock")
	l, err := acquireIndexLock(context.Background(), p, prioAgent, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if indexLockWaiters(p, false) {
		t.Error("waiters reported with fair_lock off")
	}
	_ = l.Unlock()
}

func TestFairLockOnQueuesAndYields(t *testing.T) {
	parallelTest(t)
	p := filepath.Join(t.TempDir(), "reindex.lock")
	holder, err := acquireIndexLock(context.Background(), p, prioBackground, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		l, err := acquireIndexLock(context.Background(), p, prioAgent, 5*time.Second, true)
		if err == nil {
			_ = l.Unlock()
		}
		got <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !indexLockWaiters(p, true) {
		if time.Now().After(deadline) {
			t.Fatal("the waiter never appeared")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = holder.Unlock()
	if err := <-got; err != nil {
		t.Fatalf("waiter: %v", err)
	}
}
