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

// File is the locked file itself, open for reading and writing, for a caller
// whose lock file is also its data: one open then both locks and writes it.
// It is closed by Unlock; the caller must not close it.
func (l *Lock) File() *os.File {
	if l == nil {
		return nil
	}
	return l.file
}
