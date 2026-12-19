// Package lockfile is the cross-process advisory file lock (flock on Unix,
// LockFileEx on Windows). It imports nothing from this repository, so any
// package can take a lock; internal/acquire/fs re-exports it under its old
// names.
//
// The lock is tied to the open file, so the OS releases it when the holder
// exits however it exits: a crashed holder never leaves it stuck.
package lockfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrLocked is returned when another process holds the lock.
var ErrLocked = errors.New("file is locked by another process")

// pollEvery is how often Within retries.
const pollEvery = 25 * time.Millisecond

// Within takes the lock at path, retrying until d has passed. It returns
// ErrLocked when d passes first, and ctx's error when ctx ends first.
func Within(ctx context.Context, path string, d time.Duration) (*Lock, error) {
	deadline := time.Now().Add(d)
	for {
		l, err := TryLock(path)
		if err == nil || !errors.Is(err, ErrLocked) {
			return l, err
		}
		if !time.Now().Before(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollEvery):
		}
	}
}

// The locks this process holds, by absolute path. The OS lock excludes a
// second open of the file in the same process as it does another process,
// so code that needs a lock its caller may already hold asks Held first
// instead of waiting on itself.
var (
	heldMu sync.Mutex
	held   = map[string]int{}
)

func heldKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return filepath.Clean(path)
}

func noteHeld(path string) {
	heldMu.Lock()
	held[heldKey(path)]++
	heldMu.Unlock()
}

func noteReleased(path string) {
	k := heldKey(path)
	heldMu.Lock()
	if held[k] > 1 {
		held[k]--
	} else {
		delete(held, k)
	}
	heldMu.Unlock()
}

// Held reports whether this process holds the lock at path, taken by any of
// this package's functions and not yet released.
func Held(path string) bool {
	heldMu.Lock()
	defer heldMu.Unlock()
	return held[heldKey(path)] > 0
}

// File is the locked file itself, open for reading and writing, for a caller
// whose lock file is also its data: one open then both locks and writes it.
// It is closed by Unlock; the caller must not close it.
func (l *Lock) File() *os.File {
	if l == nil {
		return nil
	}
	return l.file
}
