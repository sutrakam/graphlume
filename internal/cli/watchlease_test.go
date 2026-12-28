package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

// TestServeWatchTakesOverFromADeadWatcher: `serve --watch` found the
// repository watched, left it to that process for good, and nothing watched
// once that process ended.
func TestServeWatchTakesOverFromADeadWatcher(t *testing.T) {
	was := watchTakeoverPoll
	watchTakeoverPoll = 10 * time.Millisecond
	t.Cleanup(func() { watchTakeoverPoll = was })
	meta := t.TempDir()
	other, err := acquireWatchLease(meta)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tried, watching := make(chan struct{}, 1), make(chan struct{})
	stopped := errors.New("stopped by the test")
	done := make(chan error, 1)
	go func() {
		done <- watchWhenFree(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func() error {
			lease, err := acquireWatchLease(meta)
			if err != nil {
				select {
				case tried <- struct{}{}:
				default:
				}
				return err
			}
			defer func() { _ = lease.Unlock() }()
			close(watching)
			return stopped
		})
	}()
	<-tried
	select {
	case <-watching:
		t.Fatal("two watchers on one repository")
	case err := <-done:
		t.Fatalf("gave up on the lease: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	_ = other.Unlock()
	select {
	case err := <-done:
		// Any other end of the watcher is not tried again.
		if !errors.Is(err, stopped) {
			t.Fatalf("watchWhenFree = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nothing watches after the other watcher ended")
	}
}

func TestServeWatchStopsWaitingWithTheServer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- watchWhenFree(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func() error { return errAlreadyWatched })
	}()
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, errAlreadyWatched) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting for the lease after the server ended")
	}
}
