package lockfile

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestTryLockExcludesAndReleases(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	a, err := TryLock(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLock(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("second TryLock: %v, want ErrLocked", err)
	}
	if err := a.Unlock(); err != nil {
		t.Fatal(err)
	}
	b, err := TryLock(p)
	if err != nil {
		t.Fatalf("after Unlock: %v", err)
	}
	_ = b.Unlock()
}

func TestLockWithinWaitsThenGivesUp(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	a, err := TryLock(p)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := Within(context.Background(), p, 100*time.Millisecond); !errors.Is(err, ErrLocked) {
		t.Fatalf("Within: %v, want ErrLocked", err)
	}
	if d := time.Since(start); d < 90*time.Millisecond {
		t.Errorf("gave up after %v, want about 100ms", d)
	}
	go func() { time.Sleep(50 * time.Millisecond); _ = a.Unlock() }()
	b, err := Within(context.Background(), p, 2*time.Second)
	if err != nil {
		t.Fatalf("Within after release: %v", err)
	}
	_ = b.Unlock()
}
