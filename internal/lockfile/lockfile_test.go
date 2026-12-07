package lockfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTryLockExistingNeverCreates: a probe of a lock file that is gone says
// so and leaves no file behind; one that exists locks as TryLock does.
func TestTryLockExistingNeverCreates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	if _, err := TryLockExisting(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("TryLockExisting on a missing file: %v, want ErrNotExist", err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("TryLockExisting created the file: %v", err)
	}
	a, err := TryLock(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryLockExisting(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("TryLockExisting on a held lock: %v, want ErrLocked", err)
	}
	if err := a.Unlock(); err != nil {
		t.Fatal(err)
	}
	b, err := TryLockExisting(p)
	if err != nil {
		t.Fatalf("TryLockExisting on a free lock: %v", err)
	}
	_ = b.Unlock()
}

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
