package cli

import (
	"context"
	"os"
	"time"
)

// parentPollInterval is how often a stdio server checks that the process that
// started it is still alive.
const parentPollInterval = 5 * time.Second

// parentExitGrace is how long a clean shutdown gets after the parent is gone.
const parentExitGrace = 2 * time.Second

// exitProcess is os.Exit, replaceable by tests.
var exitProcess = os.Exit

// exitWhenParentDies cancels the returned context once the parent process is
// gone. Stdin EOF already ends a session, but a client that dies without
// closing the pipe (or a pipe inherited by a sibling) would leave the server
// running for ever; this is the second way out.
func exitWhenParentDies(ctx context.Context, interval time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	ppid := os.Getppid()
	gone := parentGone(ppid)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if gone() {
					cancel()
					// Cancelling does not always unblock the SDK's read of
					// stdin; an orphan must not wait on a pipe nobody writes.
					time.Sleep(parentExitGrace)
					exitProcess(0)
					return
				}
			}
		}
	}()
	return ctx, cancel
}
